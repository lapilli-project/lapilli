package serve

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// A catch judged only by an impact signal that reads a metric the rule reads
// too (docs/design/ownmetric.md): lapilli serve says it in two places on
// screen, a rule's page and the weekly digest, and where it answers the same
// data to machines (/api/v1/report, a rule's JSON, MCP's rule). The ledger
// works it out as it is read (ledger.OwnMetricOf), from the rules in effect
// over the span, the impact signals in effect and the recording rules the
// versions' documents hold; nothing is kept in the ledger and no stone
// changes.

// ownCache keeps what is worked out for it. reads are the recording rules of
// a version of the rules, read once: a version doesn't change, so a page
// load doesn't parse every version's documents again. by are the counts
// ownOfRule worked out, by the ledger's generation and the span, the rule,
// the signals and the versions they were worked out from.
type ownCache struct {
	sync.Mutex
	reads  map[string]*rules.Reads
	warned map[string]bool
	gen    int64
	by     map[ownReadKey]ledger.OwnRule
}

type ownReadKey struct {
	from, to int64
	rule     string
	// what is the signals and the versions in effect over the span.
	what string
}

// ownWorked counts the reads of the ledger ownOfRule made, not those it
// answered from what it kept, for tests.
var ownWorked atomic.Int64

// ownKept is how many versions' recording rules, and how many counts, are
// kept at most; replaced in tests.
var ownKept = 64

// ownCut logs, when cut, that more firings were near the windows of impact
// signals than one read looks at.
func (s *Server) ownCut(cut bool, from, to time.Time) {
	if cut {
		s.log.Warn("more firings were near the windows of impact signals than one read looks at: those past it aren't said to have been judged by a signal on a metric the rule reads too", "from", from, "to", to)
	}
}

// ownSignals are the impact signals in effect, their expressions by name:
// the named ones as the flags and the Settings page set them, or else the
// one with no name ("") as set there or by --impact, as the runs read them.
func (s *Server) ownSignals(ctx context.Context) (map[string]string, error) {
	set, err := s.l.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if n := s.signalsIn(set); n.named() {
		for _, d := range n.Defs {
			out[d.Name] = d.Expr
		}
	} else if c := s.criterionOf(set); c.Expr != "" {
		out[""] = c.Expr
	}
	return out, nil
}

// ownReads are the recording rules of a version, as the version's documents
// hold them: nil when they can't be read (the metrics are then those of the
// series as they are named), which stops nothing.
func (s *Server) ownReads(ctx context.Context, v version) *rules.Reads {
	k := fmt.Sprint(v.ID, "\x00", v.Digest, "\x00", s.fingerprint134())
	s.owns.Lock()
	r, ok := s.owns.reads[k]
	s.owns.Unlock()
	if ok {
		return r
	}
	var recs []rules.Recording
	if _, _, err := s.namedRec(ctx, v.ID, &recs); err != nil {
		s.owns.Lock()
		warned := s.owns.warned[k]
		if s.owns.warned == nil || len(s.owns.warned) >= ownKept {
			s.owns.warned = map[string]bool{}
		}
		s.owns.warned[k] = true
		s.owns.Unlock()
		if !warned {
			s.log.Warn("the recording rules of a version of the rules weren't read: a catch judged by a signal on a metric the rule reads too is said without them", "version", v.ID, "err", err)
		}
		return nil
	}
	r = rules.NewReads(recs)
	s.owns.Lock()
	if s.owns.reads == nil || len(s.owns.reads) >= ownKept {
		s.owns.reads = map[string]*rules.Reads{}
	}
	s.owns.reads[k] = r
	s.owns.Unlock()
	return r
}

// ownMetricFor is verdict.Options.OwnMetric for [from, to): the metrics a
// rule's condition and a signal's expression both read, of the versions of
// the rules in effect over the span and the signals in effect, and what
// those were worked out from, as one text. Nil when no signal is in effect
// or no version is, or either can't be read: a remark never stops a page,
// the digest or a run.
func (s *Server) ownMetricFor(ctx context.Context, from, to time.Time) (func(rule, signal string) []string, string) {
	signals, err := s.ownSignals(ctx)
	if err != nil {
		s.log.Warn("the impact signals weren't read: no catch is said to have been judged by a signal on a metric the rule reads too", "err", err)
		return nil, ""
	}
	if len(signals) == 0 {
		return nil, ""
	}
	vs, err := s.versions(ctx, from, to)
	if err != nil {
		s.log.Warn("the rules in effect weren't read: no catch is said to have been judged by a signal on a metric the rule reads too", "err", err)
		return nil, ""
	}
	sets := make([]rules.OwnSet, len(vs))
	var what strings.Builder
	for _, name := range slices.Sorted(maps.Keys(signals)) {
		fmt.Fprintf(&what, "%q=%q;", name, signals[name])
	}
	for i, v := range vs {
		sets[i] = rules.OwnSet{Reads: s.ownReads(ctx, v), Rules: v.Rules}
		fmt.Fprintf(&what, "%d:%s;", v.ID, v.Digest)
	}
	return rules.OwnMetricFunc(sets, signals), what.String()
}

// withOwn is o with OwnMetric, for a report that says it (ledger.ReportFor):
// of the rules in effect over [from, to) and the signals in effect.
func (s *Server) withOwn(ctx context.Context, o verdict.Options, from, to time.Time) verdict.Options {
	if o.OwnMetric != nil {
		return o
	}
	o.OwnMetric, _ = s.ownMetricFor(ctx, from, to)
	return o
}

// ownOfRule is how many of a rule's white firings of [from, to) were judged
// only by an impact signal that reads a metric the rule reads too, and the
// metrics, judged with o: kept by the ledger's generation and the span, as
// lateOf keeps what it works out. A ledger that can't be read says none.
func (s *Server) ownOfRule(ctx context.Context, from, to time.Time, o verdict.Options, rule string) ledger.OwnRule {
	own, what := s.ownMetricFor(ctx, from, to)
	if own == nil {
		return ledger.OwnRule{}
	}
	gen, key := s.l.Gen(), ownReadKey{from.Unix(), to.Unix(), rule, what}
	s.owns.Lock()
	if s.owns.gen == gen && s.owns.by != nil {
		if x, ok := s.owns.by[key]; ok {
			s.owns.Unlock()
			return x
		}
	}
	s.owns.Unlock()
	o.OwnMetric = own
	ownWorked.Add(1)
	got, err := s.l.OwnMetricOf(ctx, from, to, o, ledger.OwnRulesOf(o, []string{rule}), false)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("the catches judged by a signal on a metric the rule reads too weren't worked out", "rule", rule, "err", err)
		}
		return ledger.OwnRule{}
	}
	s.ownCut(got.Cut, from, to)
	x := got.Rules[rule]
	s.owns.Lock()
	if s.owns.gen != gen || s.owns.by == nil || len(s.owns.by) >= ownKept {
		s.owns.gen, s.owns.by = gen, map[ownReadKey]ledger.OwnRule{}
	}
	s.owns.by[key] = x
	s.owns.Unlock()
	return x
}

// ownMetricNames are the metrics of a rule's catches, as a sentence names
// them: three at most, then "and N more", as the report's note does.
func ownMetricNames(l string, names []string) string {
	ms := make([]string, len(names))
	for i, m := range names {
		ms[i] = verdict.Clean(m)
	}
	if more := len(ms) - 3; more > 0 {
		return tr(l, "%s and %d more", strings.Join(ms[:3], ", "), more)
	}
	return strings.Join(ms, ", ")
}

// ownLines puts into the lines of the rules list, as the API gives them,
// how many of each rule's catches over the weeks they are of were judged
// only by an impact signal that reads a metric the rule reads too, and the
// metrics: one read of the ledger for the lot, for the rules that caught
// anything. The list's page doesn't say it.
func (s *Server) ownLines(ctx context.Context, d rulesData, week int64, lines []ruleLine) {
	var names []string
	for _, l := range lines {
		if l.White > 0 {
			names = append(names, l.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	w := d.t.weeks
	from, to := s.l.Midnight(w[len(w)-d.Weeks]), s.l.Midnight(w[len(w)-1]+7)
	if week != 0 {
		from, to = s.l.Midnight(week), s.l.Midnight(week+7)
	}
	own, _ := s.ownMetricFor(ctx, from, to)
	if own == nil {
		return
	}
	o := d.t.o
	o.OwnMetric = own
	got, err := s.l.OwnMetricOf(ctx, from, to, o, ledger.OwnRulesOf(o, names), false)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("the catches judged by a signal on a metric the rule reads too weren't worked out", "err", err)
		}
		return
	}
	s.ownCut(got.Cut, from, to)
	for i := range lines {
		if r := got.Rules[lines[i].Name]; r.White > 0 {
			lines[i].WhiteOwnMetric, lines[i].OwnMetric = min(r.White, lines[i].White), r.Names
		}
	}
}
