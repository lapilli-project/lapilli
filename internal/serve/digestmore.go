package serve

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// What the weekly digest says of firings copied in from elsewhere and of
// notifications as they were sent, and the notice when a source goes
// quiet: so what Slack and the webhook get covers them too.

// sourceQuiet is how long a source may go without a write before it is
// told of, when --source-quiet doesn't say.
const sourceQuiet = 26 * time.Hour

// copiedIn is a source as the digest tells of it: its firings in the
// week, and whether it has gone quiet.
type copiedIn struct {
	Name    string    `json:"name"`
	Firings int       `json:"firings"`
	Written time.Time `json:"written"`
	Quiet   bool      `json:"quiet"`
}

// copied are the sources firings are copied in from, with their rules'
// firings in the report.
func (s *Server) copied(ctx context.Context, rep *verdict.Report) ([]copiedIn, error) {
	srcs, err := s.l.Sources(ctx)
	if err != nil || len(srcs) == 0 {
		return nil, err
	}
	out := make([]copiedIn, 0, len(srcs))
	for _, src := range srcs {
		c := copiedIn{Name: src.Name, Written: src.Written, Quiet: s.quiet(src)}
		for _, r := range rep.Rules {
			if r.Source == src.Name {
				c.Firings += r.Firings + r.Excused
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// quiet reports whether nothing has been copied in from a source for
// longer than --source-quiet.
func (s *Server) quiet(src ledger.Source) bool {
	return s.now().Sub(src.Written) > s.quietAfter()
}

// sourcesLine says where firings were copied in from, and which source has
// gone quiet; "" for none.
func (s *Server) sourcesLine(cs []copiedIn) string {
	if len(cs) == 0 {
		return ""
	}
	l := s.cfg.Lang
	var items, quiet []string
	for _, c := range cs {
		items = append(items, trCount(l, c.Firings, 1, "%s, 1 firing", "%s, %d firings", c.Name, c.Firings))
		if c.Quiet {
			quiet = append(quiet, tr(l, "Nothing has been copied in from %s since %s.", c.Name, c.Written.In(s.cfg.Loc).Format("2006-01-02 15:04")))
		}
	}
	line := tr(l, "Firings copied in from elsewhere, judged with the rest: %s.", strings.Join(items, "; "))
	if len(quiet) > 0 {
		line += " " + strings.Join(quiet, " ")
	}
	return line
}

// sentLine is what the notifications sent in the week came to, for the
// rules in the report.
type sentLine struct {
	Notifications int            `json:"notifications"`
	Rules         int            `json:"rules"`
	Repeats       int            `json:"repeats"`
	Asleep        int            `json:"asleep"`
	ForNothing    int            `json:"for_nothing"`
	Untied        int            `json:"untied"`
	ByReceiver    map[string]int `json:"by_receiver"`
	// Most are the rules that sent the most for firings that caught
	// nothing, the most first, five at most.
	Most []sentFor `json:"most_for_nothing"`
	// NoRecord says no incident was written down to judge the span's
	// firings by: those that caught nothing aren't known to be for nothing;
	// Unjudged, that some of them had none, as over a span that isn't the
	// ledger's weeks.
	NoRecord bool `json:"no_record,omitempty"`
	Unjudged bool `json:"unjudged,omitempty"`
	// ByNothing says some of them are of rules an entry judges by
	// nothing (judged: false), which Unjudged counts too, as it always
	// has: the line says so, not that they had no incident (bundle 67).
	ByNothing bool `json:"by_nothing,omitempty"`
	// BySignal says some of them are of rules an entry ties only to
	// signals that keep no record (record: false), which Unjudged counts
	// too: reading those signals never judges a firing, an incident or a
	// window of them does.
	BySignal bool `json:"by_no_record_signal,omitempty"`
	// noIncident is Unjudged less those: some had no incident to judge
	// them by. The line says why from it; the numbers keep Unjudged's
	// meaning.
	noIncident bool
	// PagedNoOne are the span's firings no notification told of, muted
	// by a silence, an inhibition or either, or not (docs/design/mutes.md):
	// given once the ledger keeps a mute.
	PagedNoOne *ledger.Unpaged `json:"paged_no_one,omitempty"`
	// CountedFrom, of a span that starts before the twelve weeks the
	// notifications are read for (shownFrom), is when those weeks start:
	// what is counted above, and what paged no one, is from then on; none,
	// with before, of a span that ends by then. Zero otherwise.
	CountedFrom time.Time `json:"counted_from,omitzero"`
	before      bool
	// Pages are the pages that went in the span, recorded or worked out
	// from the alert manager's configuration, where lapilli serve works the
	// notifications out (docs/design/routing.md).
	Pages *sentPages `json:"pages,omitempty"`
	// loc is the zone CountedFrom is said in: the ledger's, or a report's.
	loc *time.Location
}

// sentPages are the pages of a span: Pages in all, Recorded and WorkedOut
// those of each basis, for Rules rules; Asleep those while people slept,
// ForNothing those for firings that caught nothing (or weren't useful), and
// Most the rules with the most of those, five at most. Basis says which
// Pages are.
type sentPages struct {
	// Unknown says some of the span's hours weren't worked out, or the
	// work stopped or failed: no page is counted.
	Unknown    bool      `json:"unknown,omitempty"`
	Pages      int       `json:"pages"`
	Rules      int       `json:"rules"`
	Recorded   int       `json:"recorded"`
	WorkedOut  int       `json:"worked_out"`
	Asleep     int       `json:"asleep"`
	ForNothing int       `json:"for_nothing"`
	Basis      string    `json:"basis"`
	Most       []sentFor `json:"most_for_nothing"`
}

type sentFor struct {
	Rule string `json:"rule"`
	N    int    `json:"notifications"`
}

// sentRead counts the spans sent works out: for tests that a digest reads
// its notifications, and the firings that paged no one, once.
var sentRead atomic.Int64

// sent is what the notifications that came in [from, to) came to, for the
// rules in the report, counted asleep by each rule's team's hours; nil
// when none had come by to.
func (s *Server) sent(ctx context.Context, rep *verdict.Report, from, to time.Time) (*sentLine, error) {
	sentRead.Add(1)
	p, err := s.notified(ctx)
	if err != nil || !p.any() || !p.countedFrom().Before(to) {
		return nil, err
	}
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	own, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	sc := own.schedules(o.Hours)
	in := make(map[string]bool, len(rep.Rules))
	for _, r := range rep.Rules {
		in[r.Rule] = true
	}
	out := &sentLine{ByReceiver: map[string]int{}, NoRecord: rep.NoRecord, loc: s.cfg.Loc}
	if from.Before(p.from) {
		out.CountedFrom, out.before = p.from, !p.from.Before(to)
	}
	out.Unjudged = slices.ContainsFunc(rep.Rules, func(r verdict.RuleResult) bool { return r.Unjudged > 0 })
	out.noIncident, out.ByNothing = unjudgedWhy(rep.Rules)
	out.BySignal = rep.UnjudgedNoRecordSignal > 0 || slices.ContainsFunc(rep.Rules, func(r verdict.RuleResult) bool { return r.UnjudgedNoRecordSignal > 0 })
	if out.BySignal && !out.noIncident {
		out.NoRecord = false // said by BySignal: what judges them is an incident or a window
	}
	for rule, x := range p.lines(from, to, sc.of) {
		if !in[rule] {
			continue
		}
		out.Rules++
		out.Notifications += x.Notifications
		out.Repeats += x.Repeats
		out.Asleep += x.NotifiedAsleep
		out.ForNothing += x.ForNothing
		out.Untied += x.Untied
		for k, v := range x.ByReceiver {
			out.ByReceiver[k] += v
		}
		if x.ForNothing > 0 {
			out.Most = append(out.Most, sentFor{rule, x.ForNothing})
		}
	}
	slices.SortFunc(out.Most, func(a, b sentFor) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Rule, b.Rule)) })
	out.Most = out.Most[:min(len(out.Most), 5)]
	if s.notifies() {
		pg := &sentPages{}
		for rule, x := range p.pageLines(from, to, sc.of) {
			if !in[rule] {
				continue
			}
			pg.Rules++
			pg.Pages += x.Paged
			pg.Recorded += x.PagedRecorded
			pg.WorkedOut += x.PagedWorkedOut
			pg.Asleep += x.PagedAsleep
			pg.ForNothing += x.PagedNothing
			if x.PagedNothing > 0 {
				pg.Most = append(pg.Most, sentFor{rule, x.PagedNothing})
			}
		}
		slices.SortFunc(pg.Most, func(a, b sentFor) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Rule, b.Rule)) })
		pg.Most = pg.Most[:min(len(pg.Most), 5)]
		pg.Basis = pagedBasis(pg.Recorded, pg.WorkedOut)
		if pg.Pages > 0 {
			out.Pages = pg
		}
		if p.routed && !p.known(from, to) {
			// Some of the hours weren't worked out: their pages are not
			// known, and none is given.
			out.Pages = &sentPages{Unknown: true}
		}
	}
	// The firings that paged no one, of the weeks the notifications read
	// tell of (docs/design/mutes.md).
	if from := later(from, p.from); p.mutes && from.Before(to) {
		u, err := s.l.Unpaged(ctx, from, to, func(rule string) bool { return in[rule] }, p.toldOf, p.counted, p.within, s.now())
		if err != nil {
			return nil, err
		}
		out.PagedNoOne = &u
	}
	return out, nil
}

// text says it in a line, in --lang's language: nothing for none.
func (x *sentLine) text(l string) string {
	if x == nil {
		return ""
	}
	var parts []string
	if x.Notifications > 0 {
		parts = append(parts, x.sentText(l))
	}
	if x.Pages != nil {
		parts = append(parts, x.Pages.text(l, x.NoRecord || x.Unjudged || x.ByNothing, x.BySignal))
	}
	if u := x.PagedNoOne; u != nil && u.Total() > 0 {
		line := tr(l, "Firings that paged no one: %d muted by a silence, %d inhibited by another alert, %d with no mute told of.", u.Silence, u.Inhibition, u.Nothing)
		if u.Either > 0 {
			line = tr(l, "Firings that paged no one: %d muted by a silence, %d inhibited by another alert, %d muted by a silence or an inhibition, %d with no mute told of.",
				u.Silence, u.Inhibition, u.Either, u.Nothing)
		}
		if u.Partial {
			line += " " + tr(l, "The firings or their mutes were too many to look through: some firings weren't counted.")
		}
		parts = append(parts, line)
	}
	// From when, of a span longer ago than the notifications are read for.
	if !x.CountedFrom.IsZero() {
		loc := x.loc
		if loc == nil {
			loc = time.UTC
		}
		when := x.CountedFrom.In(loc).Format("2006-01-02 15:04")
		if x.before {
			return tr(l, "Notifications are read for the last twelve weeks, from %s on: none of the span's are counted.", when)
		}
		if len(parts) == 0 {
			parts = append(parts, tr(l, "No notifications were taken for the span."))
		}
		parts = append(parts, tr(l, "Counted from %s on: notifications are read for the last twelve weeks.", when))
	}
	return strings.Join(parts, " ")
}

// text says what the pages came to, in a line: which they are, recorded or
// worked out, and the rules with the most for nothing.
func (x *sentPages) text(l string, unsure, bySignal bool) string {
	if x.Unknown {
		return tr(l, "Pages: not known, some of these hours weren't worked out.")
	}
	line := tr(l, "Pages, %s: %d, for %d rules; %d while people slept, %d for firings that caught nothing.", tr(l, basisPhrase(x.Basis)), x.Pages, x.Rules, x.Asleep, x.ForNothing)
	if unsure {
		line = tr(l, "Pages, %s: %d, for %d rules; %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing.", tr(l, basisPhrase(x.Basis)), x.Pages, x.Rules, x.Asleep, x.ForNothing)
	}
	if bySignal {
		line = tr(l, "Pages, %s: %d, for %d rules; %d while people slept, %d for firings not judged by an incident written down or a signal that keeps a record.", tr(l, basisPhrase(x.Basis)), x.Pages, x.Rules, x.Asleep, x.ForNothing)
	}
	if len(x.Most) > 0 {
		var names []string
		for _, m := range x.Most {
			names = append(names, fmt.Sprintf("%s (%d)", verdict.Clean(m.Rule), m.N))
		}
		line += " " + tr(l, "The most pages for those firings: %s.", strings.Join(names, ", "))
	}
	return line
}

// sentText says what the notifications sent came to.
func (x *sentLine) sentText(l string) string {
	line := tr(l, "Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing.",
		x.Notifications, x.Rules, x.Repeats, x.Asleep, x.ForNothing)
	switch {
	case x.BySignal:
		line = tr(l, "Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record.",
			x.Notifications, x.Rules, x.Repeats, x.Asleep, x.ForNothing)
	case x.NoRecord && x.ByNothing:
		line = tr(l, "Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing.",
			x.Notifications, x.Rules, x.Repeats, x.Asleep, x.ForNothing)
	case x.NoRecord:
		line = tr(l, "Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by.",
			x.Notifications, x.Rules, x.Repeats, x.Asleep, x.ForNothing)
	case x.noIncident && x.ByNothing:
		line = tr(l, "Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing.",
			x.Notifications, x.Rules, x.Repeats, x.Asleep, x.ForNothing)
	case x.ByNothing:
		line = tr(l, "Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or were judged by nothing.",
			x.Notifications, x.Rules, x.Repeats, x.Asleep, x.ForNothing)
	case x.noIncident:
		line = tr(l, "Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by.",
			x.Notifications, x.Rules, x.Repeats, x.Asleep, x.ForNothing)
	}
	if len(x.Most) > 0 {
		var names []string
		for _, m := range x.Most {
			names = append(names, fmt.Sprintf("%s (%d)", verdict.Clean(m.Rule), m.N))
		}
		if x.NoRecord || x.Unjudged || x.ByNothing || x.BySignal {
			line += " " + tr(l, "The most for those firings: %s.", strings.Join(names, ", "))
		} else {
			line += " " + tr(l, "The most for nothing: %s.", strings.Join(names, ", "))
		}
	}
	return line
}

// tellQuiet tells, once each time it happens, of a source nothing has been
// copied in from for longer than --source-quiet: the job copying from it
// may have stopped.
func (s *Server) tellQuiet(ctx context.Context) error {
	dests := s.toldTo()
	if len(dests) == 0 || s.cfg.FiringsToken == "" {
		return nil
	}
	srcs, err := s.l.Sources(ctx)
	if err != nil {
		return err
	}
	for _, src := range srcs {
		if !s.quiet(src) {
			continue
		}
		told := make([]ledger.Told, 0, len(dests))
		for _, d := range dests {
			told = append(told, ledger.Told{Dest: d, About: map[string]any{"source": src}})
		}
		// Once for each last write: written again and quiet again, told
		// again.
		if err := s.l.TellOnce(ctx, "quiet-told."+src.Name, fmt.Sprint(src.Written.Unix()), "source.quiet", told); err != nil {
			return err
		}
	}
	return nil
}

// aboutMore adds to what is told of a digest, everyone's (team nil) or a
// team's, the sources firings were copied in from (for everyone's), what
// the notifications sent came to, the re-fires, and the marked windows on
// in the week. sent is what the notifications came to, as sent worked it
// out for the digest's text: read once for both.
func (s *Server) aboutMore(ctx context.Context, about map[string]any, rep *verdict.Report, from, to time.Time, team *ledger.Team, sent *sentLine) error {
	if team == nil {
		cs, err := s.copied(ctx, rep)
		if err != nil {
			return err
		}
		if cs != nil {
			about["sources"] = cs
		}
		if s.checking() {
			checks, err := s.l.Checks(ctx, from, to)
			if err != nil {
				return err
			}
			if len(checks) > 0 {
				about["replay_check"] = checks
			}
		}
	}
	if sent != nil {
		about["notifications"] = sent
	}
	rf, err := s.refiresOf(ctx, rep, from, to)
	if err != nil {
		return err
	}
	about["refired"] = rf
	// The marked windows on in the week, when one was.
	if mk, err := s.markedOfReport(ctx, rep, from, to, team, s.cfg.Loc); err != nil {
		return err
	} else if mk != nil {
		about["marked"] = mk
	}
	return nil
}

// copiedTo is how far the ledger has firings copied in up to, with no runs:
// now, or the end of the last period written by the source that is
// furthest behind, of those not gone quiet.
func (s *Server) copiedTo(ctx context.Context) (time.Time, error) {
	srcs, err := s.l.Sources(ctx)
	if err != nil {
		return time.Time{}, err
	}
	to := s.now()
	for _, src := range srcs {
		if !s.quiet(src) && src.To.Before(to) {
			to = src.To
		}
	}
	return to, nil
}

// unjudgedWhy says whether some of rules' firings weren't judged for want
// of an incident (noRecord), and whether some were of rules an entry
// judges by nothing (byNothing): a rule's Unjudged counts both, its
// NotJudged the second alone.
func unjudgedWhy(rules []verdict.RuleResult) (noRecord, byNothing bool) {
	for _, r := range rules {
		noRecord = noRecord || r.Unjudged > r.NotJudged+r.UnjudgedNoRecordSignal
		byNothing = byNothing || r.NotJudged > 0
	}
	return noRecord, byNothing
}
