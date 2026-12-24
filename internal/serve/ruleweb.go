package serve

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/schedule"
	"lapilli.dev/internal/verdict"
)

// The rule's page (docs/design/ui.md): a header with its badges, what to
// check about it and what can be done; five numbers over the page's period,
// each beside as long a span before it when the ledger holds one; its last
// 84 days, a cell a day; and its sections in six tabs, ?tab=.

// ruleTabs are the tabs of a rule's page, in order, each named by a text
// translated in the context "rule tab" (trIn), apart from the same words
// in the sidebar. The overview, named Summary, is the one a page shows
// without tab=, or with one it doesn't have.
var ruleTabs = []struct{ id, name string }{
	{"overview", "Rule summary"}, {"firings", "Firings"}, {"versions", "Versions"}, {"proposals", "Proposals"}, {"sweep", "Number and for"}, {"expectations", "Expectations"},
	{"activity", "Activity"},
}

// ruleTabOf is the tab a rule's page is asked for: one it has, or else the
// overview. What was asked is compared, never shown.
func ruleTabOf(q url.Values) string {
	v := q.Get("tab")
	for _, t := range ruleTabs {
		if t.id == v {
			return v
		}
	}
	return "overview"
}

// ruleWeeksOf is how many weeks a rule's page shows: weeks= 1 or 4, or else
// twelve, as it always has.
func ruleWeeksOf(q url.Values) int {
	switch q.Get("weeks") {
	case "1":
		return 1
	case "4":
		return 4
	}
	return weeks
}

// readsOf are, for the pages that read only some of their query, the
// query as each reads it: what else a page was asked is nothing to it, and
// mustn't make it worked out again, nor be said back on it.
var readsOf = map[string]func(url.Values) string{"rule": ruleQuery, "proposal": proposalQuery}

// proposalQuery is a proposal's page's query as the page reads it: its
// diff's options, and the page context it carries on its links, the team
// and the weeks, each as it is taken, in one order. Anything else, or
// another order, is the same page, cached once.
func proposalQuery(q url.Values) string {
	out := url.Values{}
	diff, context := diffOptsOf(q).params()
	if diff != "" {
		out.Set("diff", diff)
	}
	if context != "" {
		out.Set("context", context)
	}
	switch w := q.Get("weeks"); w {
	case "1", "4", "12":
		out.Set("weeks", w)
	}
	if vs, ok := q["team"]; ok {
		out.Set("team", vs[0])
	}
	return out.Encode()
}

// ruleQuery is a rule's page's query as the page reads it: its tab, the
// response its firings are picked by, its weeks, its team (all teams, empty) and edit=note, and, on its versions
// tab, how its diffs are shown, in one order.
func ruleQuery(q url.Values) string {
	out := url.Values{}
	t := ruleTabOf(q)
	if t != "overview" {
		out.Set("tab", t)
	}
	// A "for" to begin the form to propose one with, and the incident it
	// would have caught, from a missed incident's page.
	if f := q.Get("for"); t == "proposals" && f != "" {
		if d, err := ParseDuration(f); err == nil && d > 0 && d <= 7*24*time.Hour {
			out.Set("for", verdict.Duration(d))
			if id := q.Get("incident"); id != "" && len(id) <= maxIncidentID && ledger.Plain(id) {
				out.Set("incident", id)
			}
		}
	}
	if t == "versions" {
		diff, context := diffOptsOf(q).params()
		if diff != "" {
			out.Set("diff", diff)
		}
		if context != "" {
			out.Set("context", context)
		}
	}
	// The firings tab's latest firings picked by what was done about them.
	if r := responseAsked(q); t == "firings" && r != "" {
		out.Set("response", r)
	}
	switch w := q.Get("weeks"); w {
	case "1", "4", "12":
		out.Set("weeks", w)
	}
	if vs, ok := q["team"]; ok {
		out.Set("team", vs[0])
	}
	if q.Get("edit") == "note" {
		out.Set("edit", "note")
	}
	return out.Encode()
}

// ruleTab is a tab of a rule's page: Param its tab=, "" for the overview;
// Count, when Counted, how many it holds.
type ruleTab struct {
	ID, Name, Param  string
	Count            int
	Counted, Current bool
	// Bad says its count is of something broken: expectations broken.
	Bad bool
}

// tabsOf are a rule's page's tabs, the one shown current, each counted
// where a count means something: its firings over the period, its
// versions, its proposals not finished with, its tasks and comments.
func tabsOf(v *ruleView) []ruleTab {
	open := 0
	for _, p := range v.Proposals {
		if slices.Contains(ledger.Unfinished(), p.State) {
			open++
		}
	}
	counts := map[string]int{"firings": v.Firings, "versions": len(v.Changes), "proposals": open, "activity": len(v.Tasks) + len(v.Comments.List)}
	if v.Expect != nil {
		counts["expectations"] = len(v.Expect.Lines)
	}
	var out []ruleTab
	for _, t := range ruleTabs {
		x := ruleTab{ID: t.id, Name: t.name, Current: t.id == v.Tab}
		if t.id != "overview" {
			x.Param = t.id
			x.Count, x.Counted = counts[t.id], t.id != "sweep"
			x.Bad = t.id == "expectations" && v.Expect != nil && v.Expect.Broken > 0
		}
		out = append(out, x)
	}
	return out
}

// ruleActions are a rule's page's actions, in its header: propose a change
// (the proposals tab's forms), add a task (about it, for its team), edit
// its note (the overview's form, open). Those the reader may not use are
// disabled, drawn by the off template, and those disabled for the same
// reason share the one saying it, said after the last of them (again for
// those before it).
func ruleActions(p page, v ruleView) []pageAction {
	edits := !p.Status.ReadOnly || v.TeamID > 0 && slices.Contains(p.Status.Teams, v.TeamID)
	// Proposing is a team's editor's too, of the rules their team owns
	// (teamProposes, as POST /proposals asks it).
	as := []pageAction{mainAction(p, "Propose a change", !p.Status.ReadOnly || v.TeamPropose, "editor", ""),
		mainAction(p, "Add a task", edits, "editor", ""), mainAction(p, "Edit the note", edits, "editor", ""),
		mainAction(p, "Add a quiet window for this rule", edits, "editor", "")}
	// A team's editor, of another team's rule: whose editors may.
	for i := range as {
		if as[i].Why == "Editors only" && len(p.Status.Teams) > 0 && v.TeamID > 0 && v.Team != "" {
			as[i].Why, as[i].WhyOf = "Only %s's editors", v.Team
		}
	}
	to := []string{p.Link(v.Path+"#propose", "tab", "proposals"),
		p.Link("/tasks", "rule", v.Name, "kind", "tune", "title", tr(p.Lang, "Tune %s", v.Name), "for_team", v.Team),
		p.Link(v.Path+"#note", "edit", "note"),
		p.Link(cmp.Or(v.WindowFor, windowFor(v.Name, v.Team, nil)))}
	if v.Datadog {
		as, to = as[1:], to[1:] // a change to a monitor isn't proposed
	}
	ids, last := map[string]string{}, map[string]int{}
	for i := range as {
		// On the proposals tab the form there is the one filled action.
		as[i].Quiet = i > 0 || v.Tab == "proposals" || v.Tab == "overview" && v.FixProposes(p.Status.ReadOnly)
		why := as[i].Why + "\x00" + as[i].WhyOf
		if as[i].Why == "" {
			as[i].Href = to[i]
			continue
		}
		if _, ok := ids[why]; !ok {
			ids[why] = fmt.Sprintf("rule-why-%d", len(ids)+1)
		}
		as[i].ID, as[i].Again = ids[why], true
		last[why] = i
	}
	for _, i := range last {
		as[i].Again = false
	}
	return as
}

// windowFor is the quiet windows page, its form open and filled in for a
// rule: its name, its team's and its labels, as many as the form takes
// (windowDraftFor).
func windowFor(rule, team string, labels map[string]string) string {
	q := url.Values{"for_rule": {rule}}
	if team != "" {
		q.Set("for_team", team)
	}
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		// The form splits its labels on spaces and commas, and has no
		// quoting: a label with either can't be written there, and is left out.
		if labels[k] != "" && !strings.ContainsAny(k+labels[k], " ,\t\n") && len(q["for_label"]) < 5 {
			q.Add("for_label", k+"="+labels[k])
		}
	}
	return "/windows?" + q.Encode() + "#add"
}

// ruleCond is something to check about a rule, as its header lists them:
// Kind says what, N and Text what that needs.
type ruleCond struct {
	Kind string // facts, differs, unreplayed, unseen, alarm, untied, recorded, stale
	N    int
	Text string
}

// condsIn is what a rule's conditions are worked out from, as the rules
// list and its page each have it: the problems of fact in what it says;
// whether its replay differs from what really fired; why it isn't
// replayed, and how it is replayed only in part; its alarm's tie, for a
// cloud's alarm; where it is recorded, for one copied in; and how many of
// its proposals not finished with were made against a version of it no
// longer in effect.
type condsIn struct {
	Facts       int
	Differs     bool
	Unsupported string
	Unseen      []string
	Tie         *tieView
	Source      string
	Stale       int
}

// condsOf are what to check about a rule, in the order its header lists
// them; the rules list's badge, "n to check", counts them.
func condsOf(c condsIn) []ruleCond {
	var out []ruleCond
	if c.Facts > 0 {
		out = append(out, ruleCond{Kind: "facts", N: c.Facts})
	}
	if c.Differs {
		out = append(out, ruleCond{Kind: "differs"})
	}
	if c.Unsupported != "" {
		out = append(out, ruleCond{Kind: "unreplayed", Text: c.Unsupported})
	}
	for _, u := range c.Unseen {
		out = append(out, ruleCond{Kind: "unseen", Text: u})
	}
	switch {
	case c.Tie != nil && c.Tie.Source == ledger.GrafanaSource:
		out = append(out, ruleCond{Kind: "grafana"})
	case c.Tie != nil && c.Tie.Source != "":
		out = append(out, ruleCond{Kind: "alarm"})
	case c.Tie != nil:
		out = append(out, ruleCond{Kind: "untied", Text: c.Tie.Why})
	case c.Source != "":
		out = append(out, ruleCond{Kind: "recorded", Text: c.Source})
	}
	if c.Stale > 0 {
		out = append(out, ruleCond{Kind: "stale", N: c.Stale})
	}
	return out
}

// condsIn is what its page has of a rule's conditions.
func (v *ruleView) condsIn() condsIn {
	// The latest twenty proposals hold any unfinished one: the ledger keeps
	// one unfinished proposal a rule at a time, so the rules list, which
	// reads every unfinished proposal, counts the same.
	stale := 0
	for _, p := range v.Proposals {
		if p.Stale && slices.Contains(ledger.Unfinished(), p.State) {
			stale++
		}
	}
	return condsIn{Facts: v.Content.Facts, Differs: v.Differs, Unsupported: v.Unsupported, Unseen: v.Unseen, Tie: v.Tie, Source: v.Source, Stale: stale}
}

// ruleFact is a line of what a rule's header says of it: its team,
// severity, for, group and runbook, each when known. Key says which.
type ruleFact struct {
	Key, Value string
	// Host is, for a runbook named by the rule itself (rulebook) rather
	// than in its note, the host its link goes to.
	Host string
}

// moved is how a number changed from as long a span before, when On. Up
// says more is better: its colour and its word follow it. Pt says it is a
// share's, in points. Plain says it is neither better nor worse, only
// counted: firings with no record to judge them by.
type moved struct {
	On            bool
	By            int
	Up, Pt, Plain bool
	// Neutral says the change is told and not called better or worse: a rise
	// in a precision still under the noisy line isn't good news.
	Neutral bool
}

// Amount is the change without its sign: 3, 2, 0. The page says which
// way it went in words.
func (m moved) Amount() string { return strconv.Itoa(max(m.By, -m.By)) }

// Class is better or worse, or "" for no change.
func (m moved) Class() string {
	switch {
	case m.By == 0, m.Plain, m.Neutral:
		return ""
	case (m.By > 0) == m.Up:
		return "better"
	}
	return "worse"
}

// sharePct is n of all as a whole percent; false with none.
func sharePct(n, all int) (int, bool) {
	if all == 0 {
		return 0, false
	}
	// Rounded as pct rounds it, so a change is that of the shares shown.
	return int(math.RoundToEven(100 * float64(n) / float64(all))), true
}

// rulePanel is a rule's five numbers over the page's period, each, in By,
// beside as long a span before it when the ledger holds that.
type rulePanel struct {
	Precision   string
	PrecisionBy moved // in points
	// PrecisionUnder says the precision is under the noisy line.
	PrecisionUnder bool
	// Few says under fewJudgedUnder of its firings could be judged over
	// the weeks shown, so that its precision could be anywhere from FewLow
	// to FewHigh percent: told quietly beside it, FewJudged being how many
	// were judged. Not when the precision isn't known at all.
	Few                        bool
	FewJudged, FewLow, FewHigh int
	// Firings are those judged; Black of them caught nothing, Unjudged of
	// those with no record to judge them by; Excused, more, a quiet window
	// excused.
	Firings, Black, Unjudged, Excused int
	FiringsBy                         moved
	// Incidents it caught, and Near, those it nearly caught.
	Incidents, Near int
	IncidentsBy     moved
	// Notified says notifications are counted for it: Notifications sent,
	// Asleep and OffHours of them while people slept, and off hours.
	Notified                        bool
	Notifications, Asleep, OffHours int
	NotificationsBy                 moved
	// Backtest is the share of its firings, of Either, alike in its replay
	// and in what really fired; "–" when that isn't checked.
	Backtest   string
	Either     int
	BacktestBy moved // in points
	// PrecisionState and BacktestState are those two's states, which
	// colour their cards (docs/design/fix-first.md).
	PrecisionState, BacktestState string
}

// stripDays is how many days a rule's strip shows: twelve weeks.
const stripDays = 84

// Nothing are, of Black, those judged: black stones.
func (p rulePanel) Nothing() int { return p.Black - p.Unjudged }

// Judged is how many of the firings its precision is of.
func (p rulePanel) Judged() int { return p.Firings - p.Unjudged }

// stripDay is a day of a rule's strip: its stones, which Kind sums up
// (caught: one caught something; nothing: some caught nothing, judged;
// unjudged: some caught nothing with no record to judge them by, and none
// judged; excused: only some a quiet window excused; none: no firing),
// whether the
// rule changed, how many of its firings came during a deploy of what it is
// about, and whether a quiet window was over it. X is where it is drawn.
type stripDay struct {
	Day  string
	Kind string
	ledger.Span
	Changed bool
	Deploys int
	Quiet   bool
	X       int
}

// dayKind sums a day's stones up.
func dayKind(sp ledger.Span) string {
	switch {
	case sp.White > 0:
		return "caught"
	case sp.Black() > sp.Unjudged:
		return "nothing"
	case sp.Unjudged > 0:
		return "unjudged"
	case sp.Excused > 0:
		return "excused"
	}
	return "none"
}

// The strip is drawn a day every stripStep units: the marks above, in
// rows (a version, a deploy, a quiet window), the day's cell below.
const stripStep = 10

// Cell is where the day's cell is drawn; Hole, the middle of it.
func (d stripDay) Cell() int { return d.X + 1 }
func (d stripDay) Hole() int { return d.X + 5 }

// Version is the mark of a version of the rule, a diamond.
func (d stripDay) Version() string {
	return fmt.Sprintf("M%d 0.5L%d 4L%d 7.5L%d 4Z", d.X+5, d.X+8, d.X+5, d.X+2)
}

// Deploy is the mark of a deploy, a triangle pointing down.
func (d stripDay) Deploy() string {
	return fmt.Sprintf("M%d 9L%d 9L%d 14Z", d.X+1, d.X+9, d.X+5)
}

// ruleStrip is a rule's last 84 days, the earliest first.
type ruleStrip struct {
	Days []stripDay
	// Width is the drawing's; Changed, Deploys and Quiet say some day has
	// that mark, which the legend then names; Unjudged, some day's
	// firings were counted, not judged.
	Width                             int
	Changed, Deploys, Quiet, Unjudged bool
	// Unknown says some day is before the ledger held the rule's firings:
	// drawn apart, as not known, and never as a day with no firing.
	Unknown bool
}

// Latest are the days, the latest first, as the table lists them.
func (s *ruleStrip) Latest() []stripDay {
	out := slices.Clone(s.Days)
	slices.Reverse(out)
	return out
}

// glance works out a rule's panel and its strip. Its stones by day, over
// the strip and the span before the period, are read once
// (ledger.RuleSpans); the notifications are those the pages hold; its
// replay beside what really fired, before the period, the incidents it
// nearly caught, its deploys and quiet windows, each one read. vs are the
// versions of the rules over the strip's days, the earliest first; own,
// its labels, as far as they are known.
func (s *Server) glance(ctx context.Context, v *ruleView, t *tallies, vs []version, own map[string]string) error {
	v.WindowFor = windowFor(v.Name, v.Team, own)
	ts, err := s.l.Tasks(ctx, ledger.TaskQuery{Status: []string{"open", "doing"}, Rule: v.Name, Limit: 10})
	if err != nil {
		return err
	}
	for _, t := range ts {
		v.OpenTasks = append(v.OpenTasks, openTask{t.ID, t.Title, t.Kind})
	}
	name := v.Name
	now := s.now()
	today := s.l.Day(now)
	first := today - stripDays + 1
	from := s.l.Midnight(t.weeks[len(t.weeks)-v.Period])
	v.From = from
	// The span before the period is as long as the period, to now, and ends
	// where it starts. A number is set beside it only when what the number
	// comes from holds all of it, and none of it was pruned (--keep).
	before := from.Add(-now.Sub(from))
	kept := s.cfg.Keep <= 0 || !before.Before(now.Add(-s.cfg.Keep))
	held, err := s.holds(ctx, v, before)
	if err != nil {
		return err
	}
	if kept && held {
		v.Before = before
	}
	cuts := make([]time.Time, 0, stripDays+2)
	for d := first; d <= today+1; d++ {
		cuts = append(cuts, s.l.Midnight(d))
	}
	if !v.Before.IsZero() {
		// The span before, cut at each Monday before the strip's days too,
		// so that each of its spans is of one week at most, judged by its
		// own record below.
		at := []time.Time{v.Before}
		for w := ledger.Week(s.l.Day(v.Before)) + 7; s.l.Midnight(w).Before(cuts[0]); w += 7 {
			at = append(at, s.l.Midnight(w))
		}
		for _, c := range at {
			if i, ok := slices.BinarySearchFunc(cuts, c, time.Time.Compare); !ok {
				cuts = slices.Insert(cuts, i, c)
			}
		}
	}
	// Of each span, those that caught nothing with no record to judge
	// them by are counted, not judged, as the rule's numbers count them:
	// by the incidents that keep its page's record, each firing by its
	// week, or by the signals tied to it. A day's are drawn apart, and the
	// span before's are in no precision.
	judge, err := s.judgeOver(ctx, cuts[0], now, t.o, t.keeps)
	if err != nil {
		return err
	}
	spans, err := s.l.RuleSpansJudged(ctx, name, cuts, judge.spansOf(name))
	if err != nil {
		return err
	}
	if len(spans) < len(cuts)-1 {
		spans = append(spans, make([]ledger.Span, len(cuts)-1-len(spans))...) // a rule the ledger hasn't
	}
	sum := func(lo, hi time.Time) ledger.Span {
		var x ledger.Span
		for i, sp := range spans {
			if !cuts[i].Before(lo) && !cuts[i+1].After(hi) {
				x.Firings += sp.Firings
				x.White += sp.White
				x.Excused += sp.Excused
				x.Caught += sp.Caught
				x.Unjudged += sp.Unjudged
			}
		}
		return x
	}
	strip := &ruleStrip{Width: stripDays * stripStep}
	known, err := s.knownFrom(ctx, v)
	if err != nil {
		return err
	}
	for i := 0; i < stripDays; i++ {
		day := first + int64(i)
		sp := sum(s.l.Midnight(day), s.l.Midnight(day+1))
		kind := dayKind(sp)
		// A day before the ledger held this rule's firings, with none in
		// it, is not known: not a day it didn't fire.
		if kind == "none" && !known.IsZero() && !s.l.Midnight(day+1).After(known) {
			kind = "unknown"
			strip.Unknown = true
		}
		strip.Days = append(strip.Days, stripDay{Day: s.l.Midnight(day).In(s.cfg.Loc).Format("2006-01-02"),
			Kind: kind, Span: sp, X: i * stripStep})
		strip.Unjudged = strip.Unjudged || sp.Unjudged > 0
	}
	v.Strip = strip

	p := rulePanel{Precision: v.Precision, Firings: v.Firings, Black: v.Black, Unjudged: v.Unjudged, Excused: v.Excused, Incidents: v.Incidents,
		Notified: v.Notified, Notifications: v.Notifications, Asleep: v.NotifiedAsleep, OffHours: v.NotifiedOffHours, Backtest: "–"}
	if !v.Before.IsZero() {
		// With none judged, now or in the span before, there is no
		// precision to set beside another.
		p.PrecisionBy, p.FiringsBy, p.IncidentsBy = besides(v.ruleLine, sum(v.Before, from))
	}
	if v.NearBy, err = s.nearNames(ctx, name, from); err != nil {
		return err
	}
	p.Near = len(v.NearBy)
	if v.Notified && kept {
		pg, err := s.notified(ctx)
		if err != nil {
			return err
		}
		// The notifications' own record: from the first kept, and the
		// pages hold those of the twelve weeks shown.
		if !pg.first.IsZero() && !pg.first.After(before) && !before.Before(s.shownFrom()) {
			o, err := s.owners(ctx)
			if err != nil {
				return err
			}
			n := 0
			if x := pg.lines(before, from, o.schedules(t.o.Hours).of)[name]; x != nil {
				n = x.Notifications
			}
			p.NotificationsBy = moved{On: true, By: v.Notifications - n}
		}
	}
	if c := v.Check; c != nil {
		p.Backtest, p.Either = fmt.Sprintf("%d%%", c.Share), c.Either()
		// A replay is checked a whole day at a time, to yesterday: as many
		// whole days before the period as it has.
		if days := today - s.l.Day(from); !v.Before.IsZero() && days > 0 {
			cs, err := s.l.Checks(ctx, s.l.Midnight(s.l.Day(from)-days), from)
			if err != nil {
				return err
			}
			if b, ok := cs[name]; ok && b.Either() > 0 {
				p.BacktestBy = moved{On: true, By: c.Share - int(math.Round(b.Share()*100)), Up: true, Pt: true}
			}
		}
	}
	if j := v.Firings - v.Unjudged; j > 0 && float64(v.White)/float64(j) < noisyAt(t.o).Precision {
		p.PrecisionUnder, p.PrecisionBy.Neutral = true, true
	}
	if j := v.Firings - v.Unjudged; j > 0 && j < fewJudgedUnder && !v.NoRecord && !v.NotJudged {
		if low, high, ok := verdict.PrecisionInterval(v.White, j); ok {
			p.Few, p.FewJudged = true, j
			p.FewLow, p.FewHigh = int(math.Round(100*low)), int(math.Round(100*high))
		}
	}
	p.PrecisionState, p.BacktestState = stateUnknown, stateUnknown
	if j := v.Firings - v.Unjudged; j > 0 && !v.NoRecord {
		p.PrecisionState = stateOK
		if p.PrecisionUnder && v.Firings >= noisyAt(t.o).Firings {
			p.PrecisionState = stateWarn
		} else if p.PrecisionUnder {
			// Under the line, on too few firings to call it noisy.
			p.PrecisionState = ""
		}
	}
	if p.Either > 0 {
		p.BacktestState = stateOK
		if v.Differs {
			p.BacktestState = stateWarn
		}
	}
	v.Panel = p
	return s.marks(ctx, v, vs, own, first)
}

// besides are a rule's precision, firings and incidents caught over the
// period beside those of the span before it, was: precision only when
// firings were judged in both, of those judged alone.
func besides(l ruleLine, was ledger.Span) (precision, firings, incidents moved) {
	now, okNow := sharePct(l.White, l.Firings-l.Unjudged)
	then, okThen := sharePct(was.White, was.Firings-was.Unjudged)
	// More firings are told, not called worse: they may be an alert that
	// really went off more (docs/design/ui.md, "The panel").
	return moved{On: okNow && okThen, By: now - then, Up: true, Pt: true}, moved{On: true, By: l.Firings - was.Firings, Plain: true},
		moved{On: true, By: l.Incidents - was.Caught, Up: true}
}

// knownFrom is when the ledger began to hold a rule's firings, as holds
// reads it: zero when that isn't known, or the rule is neither replayed nor
// copied in, so that no day is called unknown for it.
func (s *Server) knownFrom(ctx context.Context, v *ruleView) (time.Time, error) {
	src, since := v.Source, time.Time{}
	if v.Tie != nil {
		if v.Tie.Source == "" || v.Tie.Since.IsZero() {
			return time.Time{}, nil
		}
		src, since = v.Tie.Source, v.Tie.Since
	}
	from := time.Time{}
	if src != "" {
		f, _, err := s.l.CoverageOf(ctx, src, v.Name)
		if err != nil {
			return time.Time{}, err
		}
		from = f
	} else {
		f, err := s.l.RunsFrom(ctx)
		if err != nil {
			return time.Time{}, err
		}
		from = f
	}
	if from.IsZero() {
		return time.Time{}, nil
	}
	if since.After(from) {
		from = since
	}
	return from, nil
}

// holds reports whether the ledger holds a rule's firings over all of a
// span from at on, to now: for one it replays, the replay's runs; for one
// copied in, its source's copies without a gap from at, and still coming,
// not quiet past --source-quiet (a cloud's alarm's history from when its
// tie says too). A copy that stopped would read as a rule grown quieter;
// so would a period the rule alone was left out of the copies
// (ledger.LeaveOut), which is none of what they cover of it.
func (s *Server) holds(ctx context.Context, v *ruleView, at time.Time) (bool, error) {
	src := v.Source
	if v.Tie != nil {
		if v.Tie.Source == "" || v.Tie.Since.IsZero() || v.Tie.Since.After(at) {
			return false, nil
		}
		src = v.Tie.Source
	}
	if src != "" {
		from, to, err := s.l.CoverageOf(ctx, src, v.Name)
		if err != nil || from.IsZero() {
			return false, err
		}
		return !from.After(at) && s.now().Sub(to) <= s.quietAfter(), nil
	}
	began, err := s.l.RunsFrom(ctx)
	return err == nil && !began.IsZero() && !began.After(at), err
}

// Beside says some number is set beside the span before.
func (p rulePanel) Beside() bool {
	return p.PrecisionBy.On || p.FiringsBy.On || p.IncidentsBy.On || p.NotificationsBy.On || p.BacktestBy.On
}

// nearOf is how many incidents a rule nearly caught that started in the
// weeks from from on, as each week's near misses were last worked out.
func (s *Server) nearOf(ctx context.Context, rule string, from time.Time) (int, error) {
	ns, err := s.nearNames(ctx, rule, from)
	return len(ns), err
}

// nearName is an incident a rule nearly caught: the incident, and with
// what it would have: a "for" (For) or a threshold's change (By).
type nearName struct {
	Incident, For, By string
}

// nearNames are the incidents a rule nearly caught, as nearMisses reads
// them: for each incident, the week last worked out for it.
func (s *Server) nearNames(ctx context.Context, rule string, from time.Time) ([]nearName, error) {
	rs, err := s.l.ByPeriod(ctx, "near_misses", from)
	if err != nil {
		return nil, err
	}
	seen, out := map[string]bool{}, []nearName(nil)
	for _, r := range rs { // the latest week first, as nearMisses reads them
		var nms []verdict.NearMiss
		if !s.decodeKept(r, &nms) {
			continue
		}
		got := map[string]bool{}
		for _, nm := range nms {
			if !seen[nm.Incident] {
				got[nm.Incident] = true
				if nm.Rule == rule {
					x := nearName{Incident: nm.Incident, For: verdict.Duration(nm.NewFor)}
					if nm.Value != nil {
						x.For, x.By = "", nm.Value.Changed()
					}
					out = append(out, x)
				}
			}
		}
		for id := range got {
			seen[id] = true
		}
	}
	return out, nil
}

// marks marks the strip's days, from the day first on: those the rule
// changed on (vs, the versions of the rules over them); those on which it
// fired during a deploy of what it is about, as the ledger judged each of
// its firings; and those a quiet window was over it: each day a window
// excused one of its firings, the ledger's own say, and each a window
// covers that applies to it by its own name, team and labels, own.
func (s *Server) marks(ctx context.Context, v *ruleView, vs []version, own map[string]string, first int64) error {
	days := v.Strip.Days
	from := s.l.Midnight(first)
	var last *rules.Rule
	for k, ver := range vs {
		var cur *rules.Rule
		if i := slices.IndexFunc(ver.Rules, func(x rules.Rule) bool { return x.Name == v.Name }); i >= 0 {
			cur = &ver.Rules[i]
		}
		if k > 0 && (cur == nil) != (last == nil) || cur != nil && last != nil && cur.Exactly() != last.Exactly() {
			if i := int(s.l.Day(ver.Since) - first); i >= 0 && i < len(days) && !ver.Since.Before(from) {
				days[i].Changed = true
			}
		}
		last = cur
	}
	deployed, err := s.l.RuleDeploys(ctx, v.Name, first, first+int64(len(days))-1)
	if err != nil {
		return err
	}
	for d, n := range deployed {
		days[d-first].Deploys = n
	}
	quiet := 0
	for i := range days {
		if days[i].Excused > 0 {
			days[i].Quiet = true
			quiet++
		}
	}
	ws, err := s.l.Windows(ctx, from, s.l.Midnight(first+int64(len(days))))
	if err != nil {
		return err
	}
	for _, w := range ws {
		if quiet == len(days) {
			break
		}
		if w.TeamID < 0 || !w.Applies(v.Name, own) {
			continue // before working out when it falls due
		}
		windowDays(w, s.l, first, len(days), func(i int) {
			if !days[i].Quiet {
				days[i].Quiet = true
				quiet++
			}
		})
	}
	for _, d := range days {
		v.Strip.Changed = v.Strip.Changed || d.Changed
		v.Strip.Deploys = v.Strip.Deploys || d.Deploys > 0
		v.Strip.Quiet = v.Strip.Quiet || d.Quiet
	}
	return nil
}

// dayLedger is what windowDays reads a day by: the ledger's zone, and its
// days and when each starts.
type dayLedger interface {
	Location() *time.Location
	Day(time.Time) int64
	Midnight(int64) time.Time
}

// windowDays marks each of the n days from first that a quiet window covers
// some time of, as the ledger's own Covers says: a day is i, from 0. One
// that doesn't repeat covers its own time. One every day or week covers,
// of each repeat, the part on its day and the period after it, as Covers
// sets a time beside the repeats of the periods it falls in. One by a
// schedule covers each repeat, from when it falls due to as long after:
// they are walked back from the last day's end, so what it costs is how
// many fall due over the days and one lookup back; past stripMost of them,
// each day asks for the last due by its end instead, a short way back for
// a schedule due so often.
func windowDays(w ledger.Window, l dayLedger, first int64, n int, mark func(i int)) {
	windowDaysTo(w, l, first, n, time.Time{}, mark)
}

// windowDaysTo is windowDays, of what a window covers up to until alone
// when it isn't zero: of a week under way, up to now.
func windowDaysTo(w ledger.Window, l dayLedger, first int64, n int, until time.Time, mark func(i int)) {
	from, to := l.Midnight(first), l.Midnight(first+int64(n))
	if !until.IsZero() && until.Before(to) {
		to = until.Add(time.Nanosecond)
	}
	long := w.End.Sub(w.Start)
	span := func(lo, hi time.Time) {
		if lo.Before(from) {
			lo = from
		}
		if !hi.Before(to) {
			hi = to.Add(-time.Nanosecond)
		}
		for d := l.Day(lo); !lo.After(hi) && d <= l.Day(hi); d++ {
			mark(int(d - first))
		}
	}
	loc := l.Location()
	switch w.Every {
	case "":
		span(w.Start, w.End)
	case "day", "week":
		per := int64(1)
		if w.Every == "week" {
			per = 7
		}
		s := w.Start.In(loc)
		c0 := civilDay(s)
		// Covers sets a time beside the repeats of its period and the one
		// before: repeat k covers what it lasts over of its period and the
		// next, from its period's first day's start, and from its start,
		// which a skipped midnight can put in the day before.
		lo := max(0, (l.Day(from)-c0)/per-1)
		for k := lo; k <= (l.Day(to)-c0)/per; k++ {
			at := s.AddDate(0, 0, int(k*per))
			if !w.Until.IsZero() && civilDay(at) > civilDay(w.Until.In(loc)) {
				break
			}
			span(latest(at, w.Start, l.Midnight(c0+k*per)), earliest(at.Add(long), l.Midnight(c0+(k+2)*per).Add(-time.Nanosecond)))
		}
	case "month", "cron":
		sch, ok := windowSchedule(w, loc)
		if !ok {
			return
		}
		// The last repeat starts by the end of Until's day, as Covers has it.
		upTo := func(t time.Time) time.Time {
			if !w.Until.IsZero() {
				u := w.Until.In(loc)
				if end := time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, loc).Add(-time.Nanosecond); t.After(end) {
					return end
				}
			}
			return t
		}
		floor := from.Add(-long)
		k := 0
		for at := sch.Last(upTo(to.Add(-time.Nanosecond)), loc); !at.IsZero() && !at.Before(w.Start) && !at.Before(floor); at = sch.Prev(at, loc) {
			if k++; k > stripMost {
				// Due more often than that: a day at a time.
				for d := first; d < first+int64(n) && l.Midnight(d).Before(to); d++ {
					start := l.Midnight(d)
					if at := sch.Last(upTo(earliest(l.Midnight(d+1), to).Add(-time.Nanosecond)), loc); !at.IsZero() && !at.Before(w.Start) && !at.Add(long).Before(start) {
						mark(int(d - first))
					}
				}
				return
			}
			span(at, at.Add(long))
		}
	}
}

// stripMost is how many repeats of a quiet window by a schedule a rule's
// strip walks, four a day; past that, it looks a day at a time.
const stripMost = 4 * stripDays

func latest(ts ...time.Time) time.Time {
	out := ts[0]
	for _, t := range ts[1:] {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func earliest(ts ...time.Time) time.Time {
	out := ts[0]
	for _, t := range ts[1:] {
		if t.Before(out) {
			out = t
		}
	}
	return out
}

// windowSchedule is when a window repeating every month, or by a cron
// expression, falls due, read as the ledger reads it: one every month on
// a day past the 28th, with no day given, has none.
func windowSchedule(w ledger.Window, loc *time.Location) (schedule.Schedule, bool) {
	on := strings.ToLower(strings.Join(strings.Fields(w.On), " "))
	if w.Every == "month" {
		s := w.Start.In(loc)
		if on == "" {
			if s.Day() > 28 {
				return schedule.Schedule{}, false
			}
			on = strconv.Itoa(s.Day())
		}
		on = fmt.Sprintf("monthly %s@%02d:%02d", on, s.Hour(), s.Minute())
	}
	sch, err := schedule.Parse(on, 0)
	return sch, err == nil && (w.Every == "month" || sch.Cron())
}

// civilDay is a time's date as a count of days, its clock left out.
func civilDay(t time.Time) int64 {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// diffLine is a line of a version beside the one before: Op is "-" for
// one taken out, "+" for one put in, " " for one the same.
type diffLine struct {
	Op, Text string
}

// versionText is a version of a rule as its diff compares it, a line each:
// its expression, for, keep_firing_for, and each of its labels, its value
// quoted, so that a value with spaces or an = in it is one label.
func versionText(c change) []string {
	var out []string
	for i, l := range strings.Split(c.Expr, "\n") {
		if i == 0 {
			out = append(out, "expr: "+l)
		} else {
			out = append(out, "      "+l)
		}
	}
	out = append(out, "for: "+c.For)
	if c.Keep != "" {
		out = append(out, "keep_firing_for: "+c.Keep)
	}
	for _, k := range slices.Sorted(maps.Keys(c.labels)) {
		name := k
		if !labelName.MatchString(k) {
			name = strconv.Quote(k)
		}
		out = append(out, "label: "+name+"="+strconv.Quote(c.labels[k]))
	}
	return out
}

// labelName is a label's name as Prometheus has them, written as it is.
var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// diffMost is how many lines a side a diff sets one beside the other line
// by line: a version beside the one before, a proposal's rule as it is
// and as proposed. Past it, the one is shown taken out, then the other put
// in, whole.
const diffMost = 400

// versionDiff is a version beside the one before it, line by line: the
// lines the same in both, and those taken out and put in, by their longest
// common run. One taken away is all taken out, one written again after,
// all put in. Whole says one side was past diffMost lines: the one before,
// taken out, then this one, put in.
func versionDiff(before, after change) ([]diffLine, bool) {
	var a, b []string
	if !before.Gone {
		a = versionText(before)
	}
	if !after.Gone {
		b = versionText(after)
	}
	return lineDiff(a, b)
}
