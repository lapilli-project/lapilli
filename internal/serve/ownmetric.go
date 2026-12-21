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

// ownCache keeps the counts ownOf worked out, by the ledger's generation, the
// span, the rules, and the signals and versions they were worked out from.
type ownCache struct {
	sync.Mutex
	gen int64
	by  map[ownCountKey]map[string]ledger.OwnRule
}

type ownCountKey struct {
	from, to int64
	rules    string
	// what is the signals and the versions in effect over the span.
	what string
}

// ownWorked counts the reads of the ledger ownOf made, not those it answered
// from what it kept, for tests.
var ownWorked atomic.Int64

// ownKept is how many counts are kept at most; replaced in tests.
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

// ownFrom is what tells which metrics a rule and a signal both read over
// [from, to): the signals in effect and the versions of the rules, and both
// as one text. No signals when none is in effect, or when either can't be
// read: a remark never stops a page, the digest or a run.
func (s *Server) ownFrom(ctx context.Context, from, to time.Time) (map[string]string, []version, string) {
	signals, err := s.ownSignals(ctx)
	var vs []version
	if err == nil && len(signals) > 0 {
		vs, err = s.versions(ctx, from, to)
	}
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("the impact signals or the rules in effect weren't read: no catch is said to have been judged by a signal on a metric the rule reads too", "err", err)
		}
		return nil, nil, ""
	}
	var what strings.Builder
	for _, name := range slices.Sorted(maps.Keys(signals)) {
		fmt.Fprintf(&what, "%q=%q;", name, signals[name])
	}
	for _, v := range vs {
		fmt.Fprintf(&what, "%d:%s;", v.ID, v.Digest)
	}
	return signals, vs, what.String()
}

// ownMetric is verdict.Options.OwnMetric of the signals and the versions:
// the metrics a rule's condition and a signal's expression both read. Nil
// with none of either.
func ownMetric(signals map[string]string, vs []version) func(rule, signal string) []string {
	sets := make([]rules.OwnSet, len(vs))
	for i, v := range vs {
		sets[i] = rules.OwnSet{Reads: v.recorded.Reads(), Rules: v.Rules}
	}
	return rules.OwnMetricFunc(sets, signals)
}

// withOwn is o with OwnMetric, for a report that says it (ledger.ReportFor):
// of the rules in effect over [from, to) and the signals in effect.
func (s *Server) withOwn(ctx context.Context, o verdict.Options, from, to time.Time) verdict.Options {
	signals, vs, _ := s.ownFrom(ctx, from, to)
	o.OwnMetric = ownMetric(signals, vs)
	return o
}

// ownOf is how many of the white firings of [from, to) of the rules named
// were judged only by an impact signal that reads a metric the rule reads
// too, and the metrics, by rule, judged with o: kept by the ledger's
// generation and the span, as lateOf keeps what it works out. A ledger that
// can't be read says none.
func (s *Server) ownOf(ctx context.Context, from, to time.Time, o verdict.Options, names ...string) map[string]ledger.OwnRule {
	if len(names) == 0 {
		return nil
	}
	signals, vs, what := s.ownFrom(ctx, from, to)
	if len(signals) == 0 {
		return nil
	}
	slices.Sort(names)
	gen, key := s.l.Gen(), ownCountKey{from.Unix(), to.Unix(), strings.Join(names, "\x00"), what}
	s.owns.Lock()
	if s.owns.gen == gen {
		if x, ok := s.owns.by[key]; ok {
			s.owns.Unlock()
			return x
		}
	}
	s.owns.Unlock()
	o.OwnMetric = ownMetric(signals, vs)
	ownWorked.Add(1)
	got, err := s.l.OwnMetricOf(ctx, from, to, o, ledger.OwnRulesOf(o, names), false)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("the catches judged by a signal on a metric the rule reads too weren't worked out", "err", err)
		}
		return nil
	}
	s.ownCut(got.Cut, from, to)
	s.owns.Lock()
	if s.owns.gen != gen || s.owns.by == nil || len(s.owns.by) >= ownKept {
		s.owns.gen, s.owns.by = gen, map[ownCountKey]map[string]ledger.OwnRule{}
	}
	s.owns.by[key] = got.Rules
	s.owns.Unlock()
	return got.Rules
}

// ownLines puts into lines, rules' over [from, to), how many of each one's
// catches were judged only by an impact signal that reads a metric the rule
// reads too, and the metrics. The rules list's page doesn't say it.
func (s *Server) ownLines(ctx context.Context, from, to time.Time, o verdict.Options, lines []ruleLine) {
	var names []string
	for _, l := range lines {
		if l.White > 0 {
			names = append(names, l.Name)
		}
	}
	own := s.ownOf(ctx, from, to, o, names...)
	for i := range lines {
		if x := own[lines[i].Name]; x.White > 0 {
			lines[i].WhiteOwnMetric, lines[i].OwnMetric = x.White, x.Names
		}
	}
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
