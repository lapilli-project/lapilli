package serve

import (
	"cmp"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// Lists that are read at a glance, and an incident that says what to change
// (docs/design/lists.md): the heading that is the finding, the rules list's
// groups, bars and next steps, and the incidents list's rows.

// finding is a heading that says what a list shows: the words, the part of
// them in brackets in its kind's colour.
type finding struct {
	Kind string // ok, warn, bad, unknown; "" for a plain heading
	Text template.HTML
}

// findingOf is a finding in the reader's language: key's brackets mark the
// part in the kind's colour. Its arguments are numbers alone, so that no
// text of anyone's is read as a mark.
func findingOf(l, kind, key string, args ...any) finding {
	text := template.HTMLEscapeString(tr(l, key, args...))
	text = strings.ReplaceAll(text, "[", `<span class="mark">`)
	text = strings.ReplaceAll(text, "]", `</span>`)
	return finding{Kind: kind, Text: template.HTML(text)}
}

// rulesFinding is the rules list's heading, of all the team's rules in the
// period, whatever the filters pick: how many are noisy; else that none is,
// which is ok only when every rule that fired was judged, and each that
// didn't was backtested.
func rulesFinding(l string, all []ruleRow, noRecord, teamless bool) finding {
	noisy, unjudged := 0, 0
	for _, r := range all {
		if r.Noisy {
			noisy++
		}
		if r.Firings > 0 && (r.Unjudged > 0 || r.NoRecord || r.Unrecorded) || r.Firings == 0 && r.Unsupported != "" {
			unjudged++
		}
	}
	switch {
	case noRecord || teamless:
		return findingOf(l, "unknown", "The precision of the rules [isn't known]")
	case noisy == 1 && len(all) == 1:
		return findingOf(l, "warn", "[The one rule is noisy]")
	case noisy == 1:
		return findingOf(l, "warn", "[1] of %d rules [is noisy]", len(all))
	case noisy > 1:
		return findingOf(l, "warn", "[%d] of %d rules [are noisy]", noisy, len(all))
	case unjudged == 1:
		return findingOf(l, "unknown", "No rule is noisy, but [1 rule wasn't judged in full]")
	case unjudged > 1:
		return findingOf(l, "unknown", "No rule is noisy, but [%d rules weren't judged in full]", unjudged)
	}
	return findingOf(l, "ok", "[No rule is noisy]")
}

// incidentsFinding is the incidents list's: of those judged, how many were
// missed, else caught only by noisy rules; with some not judged, or one
// missed that no team owns, it isn't ok.
func incidentsFinding(l string, j summaryIncidents, unowned int) finding {
	switch {
	case j.Total == 0:
		return finding{}
	case j.Missed == 1 && j.Total == 1:
		return findingOf(l, "bad", "[The one incident was missed]")
	case j.Missed == 1:
		return findingOf(l, "bad", "[1] of %d incidents [was missed]", j.Total)
	case j.Missed > 1:
		return findingOf(l, "bad", "[%d] of %d incidents [were missed]", j.Missed, j.Total)
	case j.NoisyOnly == 1 && j.Total == 1:
		return findingOf(l, "warn", "[The one incident was caught only by noisy rules]")
	case j.NoisyOnly == 1:
		return findingOf(l, "warn", "[1] of %d incidents [was caught only by noisy rules]", j.Total)
	case j.NoisyOnly > 1:
		return findingOf(l, "warn", "[%d] of %d incidents [were caught only by noisy rules]", j.NoisyOnly, j.Total)
	case j.Unreplayed == 1:
		return findingOf(l, "unknown", "No incident was missed, but [1 couldn't be judged]")
	case j.Unreplayed > 1:
		return findingOf(l, "unknown", "No incident was missed, but [%d couldn't be judged]", j.Unreplayed)
	case unowned > 0:
		return findingOf(l, "unknown", "No incident of this team's was missed")
	}
	return findingOf(l, "ok", "[No incident was missed]")
}

// The rules list's states, in the order its groups are in.
var ruleStates = []struct {
	perf, sign, name, means string
}{
	{"noisy", "●", "Noisy", "They fire, and hardly any of it is an incident"},
	{"unrecorded", "?", "Not judged", "No incident is written down to judge them by"},
	{"nothing", "⚠\uFE0E", "Caught nothing", "They fired a little, and caught no incident"},
	{"long", "⧗", "Still firing", "An alert has been on since before the period"},
	{"ok", "○", "OK", "They fire, and aren't noisy"},
	{"spare", "⧉", "Spare", "Other rules catch what they catch, as soon"},
	{"silent", "–", "Didn't fire", "No firing in the period"},
}

// stateOf is a row's state as the list groups it: its verdict, but a rule
// with no new firing whose alert is still on isn't one that didn't fire.
func stateOf(r ruleRow) string {
	if r.Perf == "silent" && r.StillFiring != nil {
		return "long"
	}
	return r.Perf
}

func stateRank(perf string) int {
	for i, x := range ruleStates {
		if x.perf == perf {
			return i
		}
	}
	return len(ruleStates)
}

// ruleGroup is a section of the rules list: the rows of a state on the page
// shown, and Count, how many the whole list has of it. With a column's
// order chosen the list is one group with no name.
type ruleGroup struct {
	Perf, Class, Sign, Name, Means string
	Count                          int
	Rows                           []ruleRow
}

// groupRules are the rows shown by their state; counts, how many of each the
// whole list has.
func groupRules(rows []ruleRow, counts map[string]int) []ruleGroup {
	var out []ruleGroup
	for _, r := range rows {
		if n := len(out); n == 0 || out[n-1].Perf != stateOf(r) {
			perf := stateOf(r)
			x := ruleStates[min(stateRank(perf), len(ruleStates)-1)]
			out = append(out, ruleGroup{Perf: perf, Class: statusClass("perf", perf), Sign: x.sign, Name: x.name, Means: x.means, Count: counts[perf]})
		}
		out[len(out)-1].Rows = append(out[len(out)-1].Rows, r)
	}
	return out
}

// extraSorts are the orders of columns "More columns" adds: a list in one of
// them shows them.
var extraSorts = []string{"caught", "nothing", "episodes", "refired", "deploys", "incidents", "actionable"}

// trendBar is a week of a rule's 12-week bars: what caught something at the
// foot, over it what caught nothing and what wasn't judged; Now, a week of
// the period shown.
type trendBar struct {
	I, X                 int
	Yes, No, Unjudged    int // heights
	YesY, NoY, UnjudgedY int
	Now                  bool
	Title                string
}

const trendHigh = 36

// trendOf is a rule's bars, on a scale of its own: the most of 10 and its
// busiest week.
func trendOf(sp []spark, shown int) []trendBar {
	most := 10
	for _, w := range sp {
		most = max(most, w.white+w.black+w.unjudged)
	}
	out := make([]trendBar, len(sp))
	for i, w := range sp {
		b := trendBar{I: i, X: i * 18, Now: i >= len(sp)-shown, Title: w.Title}
		// Each part can be seen, a pixel apart; the tallest gives way when
		// they would come out of the top.
		var hs [3]int
		sum, tall := -1, 0
		for j, n := range []int{w.white, w.black, w.unjudged} {
			if n > 0 {
				hs[j] = max(3, (n*trendHigh+most/2)/most)
				sum += hs[j] + 1
			}
			if hs[j] > hs[tall] {
				tall = j
			}
		}
		hs[tall] -= max(0, sum-trendHigh)
		y := trendHigh
		part := func(h int) (int, int) {
			if h == 0 {
				return 0, 0
			}
			y -= h
			top := y
			y--
			return top, h
		}
		b.YesY, b.Yes = part(hs[0])
		b.NoY, b.No = part(hs[1])
		b.UnjudgedY, b.Unjudged = part(hs[2])
		out[i] = b
	}
	return out
}

// ruleNext is what a row of the rules list says to do next: a change
// suggested or the proposal that waits; else, of a fact of the rule's own,
// where to look (Fact).
type ruleNext struct {
	// Fact is what was found, with no change worked out: late, deploys,
	// refired, checks, needed, spare, try or firings; "" for a change or a
	// proposal. N and Of are its counts.
	Fact  string
	N, Of int

	// Proposal is the one not finished with, 0 for a suggestion.
	Proposal int64
	// Keep says the suggestion is of a keep_firing_for; From and To are what
	// it is and would be, "" for none; For, the "for" the form begins with.
	Keep          bool
	From, To, For string
	Before, After int
	// NotKnown says it caught no incident then; Later, the most one would be
	// caught later.
	NotKnown bool
	Later    string
}

// neededWeeks is how many weeks of firings, all judged to have caught
// nothing, make a noisy rule one to ask of whether it is still needed.
const neededWeeks = 4

// nextFact is where to look at a rule no change is suggested for, by the
// first of its own facts that says; nil for a rule with nothing to do. Why
// none is suggested isn't kept, so it isn't said. A list kept to a marked
// kind, or to what is outside it, has its weeks cut to those firings and not
// every count (ruleRow.cut): it says nothing of whole weeks.
func nextFact(r ruleRow) *ruleNext {
	judged := r.Nothing()
	weeks, caught := 0, false
	for _, w := range r.Spark {
		caught = caught || w.white > 0
		if w.black > 0 && w.unjudged == 0 {
			weeks++
		}
	}
	// Those during a deploy that caught nothing, of those judged.
	deploys := r.Deploys - r.DeploysCaught - r.deploysUnjudged
	switch {
	case !r.cut && 2*r.Late > r.Firings:
		return &ruleNext{Fact: "late", N: r.Late}
	case !r.cut && r.Noisy && 2*deploys > judged:
		return &ruleNext{Fact: "deploys", N: deploys, Of: judged}
	case r.Noisy && 2*r.Refired > r.Firings:
		return &ruleNext{Fact: "refired", N: r.Refired, Of: r.Firings}
	case r.Checks > 0:
		return &ruleNext{Fact: "checks", N: r.Checks}
	case r.Spare:
		return &ruleNext{Fact: "spare"}
	case !r.Noisy:
		return nil
	case !r.cut && !caught && weeks >= neededWeeks:
		return &ruleNext{Fact: "needed", N: weeks}
	case r.noSweep:
		return &ruleNext{Fact: "firings"}
	}
	return &ruleNext{Fact: "try"}
}

func nextSteps(r ruleRow, waiting int64) []ruleNext {
	l := r.ruleLine
	if waiting != 0 {
		return []ruleNext{{Proposal: waiting}}
	}
	var out []ruleNext
	for _, x := range []struct {
		s    *verdict.Suggestion
		keep bool
	}{{l.Longer, false}, {l.Held, true}} {
		if x.s == nil {
			continue
		}
		b := fixTestOf(x.s, x.keep, "")
		n := ruleNext{Keep: x.keep, From: b.From, To: b.To, Before: b.Before, After: b.After, NotKnown: b.Incidents == 0, Later: b.Later}
		if !x.keep {
			n.For = b.To
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		if n := nextFact(r); n != nil {
			out = append(out, *n)
		}
	}
	return out
}

// incidentRow is an incident as the list draws it.
type incidentRow struct {
	incidentLine
	Kind, Sign, Word string
	// Long is how long it lasted, "" with no end written down.
	Long string
	// Span, Alert and Held are drawn on the row's own scale, in percents of
	// the cell: the incident from 25 to 90, the first alert from when it
	// fired to when it resolved (Edge when its end isn't known), and, for a
	// missed one, how long the condition held. Alert and Held are nil with
	// nothing to draw.
	Span        cellBar
	Alert, Held *cellBar
	// Since is how long after its start the first alert came, in words.
	Since string
	// AlertOn says the alert is still on, or its end isn't kept.
	AlertOn bool
	// Change is, of a missed one, what would have caught it.
	Change string
	// I is its place on the page, for what a phone draws of it again.
	I int
}

// cellBar is a bar in a cell, in percents of its width.
type cellBar struct {
	X, W float64
}

// The places of an incident's start and end in its row's cell.
const (
	cellStart = 25.0
	cellEnd   = 90.0
)

func cellBarOf(from, to float64) cellBar {
	from, to = min(100, max(0, from)), min(100, max(0, to))
	// A bar too short to see is drawn as a dot, inside the cell.
	w := max(to-from, 1.5)
	from = min(from, 100-w)
	return cellBar{X: float64(int(from*10+.5)) / 10, W: float64(int(w*10+.5)) / 10}
}

// sinceStart says when an alert came, after an incident's start or before.
func sinceStart(l string, after time.Duration) string {
	switch {
	case after > 0:
		return tr(l, "%s after it started", strings.TrimPrefix(verdict.Delay(after), "+"))
	case after < 0:
		return tr(l, "%s before it started", strings.TrimPrefix(verdict.Delay(-after), "+"))
	}
	return tr(l, "as it started")
}

// cameAt is sinceStart as a sentence says when something happened, where
// sinceStart names it in a cell or after a label: a language whose two
// differ has its own words.
func cameAt(l string, after time.Duration) string {
	switch {
	case after > 0:
		return fmt.Sprintf(trIn(l, "came", "%s after it started"), strings.TrimPrefix(verdict.Delay(after), "+"))
	case after < 0:
		return fmt.Sprintf(trIn(l, "came", "%s before it started"), strings.TrimPrefix(verdict.Delay(-after), "+"))
	}
	return trIn(l, "came", "as it started")
}

// incidentState is an incident's state as a sign, a word and a kind.
func incidentState(status string) (kind, sign, word string) {
	switch status {
	case "caught":
		return "ok", "✓", "caught"
	case "noisy":
		return "warn", "◐", "only noisy rules caught it"
	case "missed":
		return "bad", "✕", "missed"
	case "unreplayed":
		return "unknown", "?", "before what was backtested"
	case "covered":
		return "unknown", "–", "covered by one written down"
	}
	return "unknown", "–", status
}

// incidentRows are the lines as the list draws them, the latest first, as
// the lines come. ends are when the first alerts resolved (FiringEnds).
func incidentRows(l string, lines []incidentLine, ends map[ledger.RuleStart]time.Time, unknown time.Duration) []incidentRow {
	out := make([]incidentRow, 0, len(lines))
	for _, x := range lines {
		r := incidentRow{incidentLine: x}
		r.Kind, r.Sign, r.Word = incidentState(x.Status)
		long := x.EndOr(unknown).Sub(x.Start)
		if !x.End.IsZero() {
			r.Long = verdict.Duration(x.End.Sub(x.Start))
		}
		if long <= 0 {
			long = cmp.Or(unknown, time.Hour)
		}
		at := func(t time.Time) float64 {
			return cellStart + (cellEnd-cellStart)*t.Sub(x.Start).Seconds()/long.Seconds()
		}
		r.Span = cellBar{X: cellStart, W: cellEnd - cellStart}
		switch {
		case x.End.IsZero():
			r.Span.W = 100 - cellStart
		case !x.End.After(x.Start):
			r.Span.W = .5
		}
		if x.FirstRule != "" {
			start := x.Start.Add(-x.lead)
			r.Since = sinceStart(l, -x.lead)
			end, ok := ends[ledger.RuleStart{Rule: x.FirstRule, Start: start.Unix()}]
			to := 100.0
			if r.AlertOn = !ok || end.IsZero(); !r.AlertOn {
				to = at(end)
			}
			b := cellBarOf(at(start), to)
			r.Alert = &b
		}
		if nm := x.near; x.Status == "missed" && nm != nil {
			if nm.Value != nil {
				vc := *nm.Value
				vc.Of = verdict.Clean(vc.Of)
				r.Change = tr(l, "with %s it would have fired %s", vc.Changed(), sinceShort(l, nm.Delay))
			} else {
				r.Change = tr(l, `with "for" %s it would have fired %s`, verdict.Duration(nm.NewFor), sinceShort(l, nm.Delay))
			}
		}
		if nm := x.near; x.Status == "missed" && nm != nil && nm.Held > 0 {
			from := x.Start.Add(nm.From)
			b := cellBarOf(at(from), at(from.Add(nm.Held)))
			r.Held = &b
		}
		out = append(out, r)
	}
	return out
}

// incidentsList is the incidents page as the browser gets it: incidentsPage,
// which the API and MCP read too, with its rows drawn.
func (s *Server) incidentsList(r *http.Request) (any, error) {
	got, err := s.incidentsPage(r)
	if err != nil {
		return nil, err
	}
	v := got.(incidentsView)
	var at []ledger.RuleStart
	for _, x := range v.Lines {
		if x.FirstRule != "" {
			at = append(at, ledger.RuleStart{Rule: x.FirstRule, Start: x.Start.Add(-x.lead).Unix()})
		}
	}
	ends, err := s.l.FiringEnds(r.Context(), at)
	if err != nil {
		return nil, err
	}
	o, err := s.options(r.Context())
	if err != nil {
		return nil, err
	}
	unowned := 0
	if v.Team.Name != "" {
		unowned = v.UnownedMissed
	}
	v.Finding = incidentsFinding(lang(r), v.Judged, unowned)
	v.Rows = incidentRows(lang(r), v.Lines, ends, o.UnknownLen)
	v.ByWeek = s.incidentWeeks(v.Rows)
	v.Key = incidentKey(lang(r), v.Rows)
	return v, nil
}

// pct360 is a place on the timeline's axis, 360 units wide, in percents.
func pct360(x float64) string {
	return strconv.FormatFloat(float64(int(x/timelineW*1000+.5))/10, 'f', -1, 64) + "%"
}

// pctText is a number of percents, as an SVG attribute takes it.
func pctText(x float64) string { return fmt.Sprintf("%g%%", x) }

// nearCard is a near miss as an incident's card says it: the change, when
// the changed rule would have fired, why nothing did, and what the change
// would have brought that week.
type nearCard struct {
	// From and To are what the change is from and to: two "for"s, or two
	// comparisons, which ByValue says. At is when it would have fired, from
	// the incident's start.
	From, To string
	ByValue  bool
	At       string
	Why      string
	// Week says the week's firings with the change were worked out: Before
	// and After of them, Nothing of the After catching nothing and
	// Unjudged of them not judged.
	Week                             bool
	Before, After, Nothing, Unjudged int
	// Waiting is the rule's proposal not finished with, the one at a time.
	Waiting int64
}

func nearCardOf(l string, nm verdict.NearMiss) nearCard {
	c := nearCard{From: verdict.Duration(nm.For), To: verdict.Duration(nm.NewFor),
		At: cameAt(l, nm.Delay)}
	switch {
	case nm.Value != nil:
		vc := *nm.Value
		vc.Of = verdict.Clean(vc.Of)
		c.ByValue, c.From, c.To = true, vc.Compared(), vc.Changed()
		switch {
		case vc.Reached != nil && vc.Of == "":
			c.Why = tr(l, "Its value came to %s, short of its threshold of %s %s, so it didn't fire.", verdict.Number(*vc.Reached), vc.Op, verdict.Number(vc.Bound))
		case vc.Reached != nil:
			c.Why = tr(l, "The value of %s came to %s, short of %s, so it didn't fire.", vc.Of, verdict.Number(*vc.Reached), vc.Compared())
		default:
			c.Why = tr(l, "Its condition %s didn't hold, so it didn't fire.", vc.Compared())
		}
	case nm.Late:
		c.Why = tr(l, `Its condition held from %s, but with its "for" of %s it fired at %s, after the incident.`,
			verdict.Delay(nm.From), verdict.Duration(nm.For), verdict.Delay(nm.Fired))
	default:
		c.Why = tr(l, `Its condition held for %s, from %s, short of its "for" of %s, so it didn't fire.`,
			verdict.Duration(nm.Held), verdict.Delay(nm.From), verdict.Duration(nm.For))
	}
	if a := nm.After; a != nil {
		c.Week, c.Before, c.After = true, nm.Before.Firings, a.Firings
		c.Nothing, c.Unjudged = max(0, a.Black-a.Unjudged), a.Unjudged
	}
	return c
}
