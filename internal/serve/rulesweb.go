package serve

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// The rules list (docs/design/ui.md): each rule's numbers, with badges on
// three axes (how it did, whether its backtest can be trusted, what people
// mean to do with it) and what is under way; facets to pick by, counted;
// the search box; a chip for each filter in effect.

// ruleRow is a rule as the list shows it: its line, and what it is on
// each axis.
type ruleRow struct {
	ruleLine
	// Perf is how it did over the weeks shown: noisy, unrecorded (none of
	// its firings judged, or as many unjudged as a noisy rule fires: no
	// record to judge them by), nothing (some judged and none caught
	// anything, too few of them to be noisy), ok (judged, and not noisy),
	// silent (no firing) or spare (another rule caught what it caught, as
	// soon).
	Perf string
	// Trust are what its stones can't be taken for granted for: differs
	// (replayed otherwise than it really fired), unreplayed, recorded
	// (copied in, its condition unknown).
	Trust []string
	// Has is what is under way: proposal, facts (problems of fact in what
	// it says).
	Has []string
	// Expect is what it is held to (docs/design/expectations.md): broken
	// and held, held, or none.
	Expect []string
	// Facts is how many problems of fact what it says has; Checks, how
	// many things to check its page lists, these among them (condsOf).
	Facts, Checks int
	// Woken are the notifications for its firings that caught nothing
	// that came while people slept, in the weeks shown, by when each came,
	// as the overview's "woken for nothing" counts them; WokenUnjudged,
	// those of them in weeks with no record, not known to be for nothing.
	Woken, WokenUnjudged int
	// Chips are the labels label: picks it by, but its severity, which
	// has a column of its own: rowChips of them, and More, the rest.
	Chips, More []labelChip
	// TeamBy is how its team was found, as its page says it (ownHow):
	// note, pattern or labels; "" with no team.
	TeamBy string
	// TeamPat is the pattern that found its team, when it was by the name's.
	TeamPat string
	// labels are those it fires with, for label:; sev and group, its
	// severity and group, from them and the rules in effect where the
	// ledger hasn't them.
	labels     map[string]string
	sev, group string
	// N is its place on the page, for what a phone draws of it again; Bars,
	// its 12 weeks; Gauge, its precision as a width of 100; Next, what to do
	// about it; NoPerf, that its group says its state.
	N     int
	Bars  []trendBar
	Gauge int
	// Judged says some of its firings were judged, so that it has a gauge.
	Judged bool
	Next   []ruleNext
	NoPerf bool
	// Days is its two weeks of days, drawn in place of the bars.
	Days *rowDays
	// cut says the list is kept to a marked kind or to what is outside it;
	// noSweep, that its number and for can't be tried (a New Relic
	// condition).
	cut, noSweep bool
}

// facetOption is a value of a facet: Label a text to translate, or, Raw,
// the value as the rules have it (a severity).
type facetOption struct {
	Value, Label string
	Raw          bool
	Count        int
	Checked      bool
}

// facet is a group of options, each a value of Param: OR within it, AND
// across facets.
type facet struct {
	Param, Name string
	Options     []facetOption
	// Instant says the facet is drawn as Links, each the list picked by one
	// value alone, not as boxes in the form.
	Instant bool
	Links   []facetLink
}

// facetLink is an instant facet's value as a link: Label a text to
// translate, Count how many items it picks.
type facetLink struct {
	Label, Href string
	Raw         bool
	Current     bool
	Count       int
}

// chip is a filter in effect, and the same URL without it. Group is a text
// to translate; Value, too, unless Raw.
type chip struct {
	Group, Value string
	Raw          bool
	Href         string
}

type rulesList struct {
	rulesView
	// Rows are the rules shown; Quiet, the rules that didn't fire among
	// those picked, listed below them unless Performance picks them;
	// QuietOlder says some of those fired before the weeks shown.
	Rows  []ruleRow
	Quiet []ruleRow
	// Finding is the heading; Groups, Rows as their sections; AllCols says
	// every column is shown, and ColsHref is the page with the others.
	Finding finding
	// OnTab says the list is picked by one of the links over it, which says
	// so, and how many, in place of a chip, with no filter beside it but
	// the team; NoisyMeans, on Noisy's, what noisy means, under
	// the heading, which has said the rest of that group's.
	OnTab      bool
	NoisyMeans string
	Groups     []ruleGroup
	// Days heads the column of two weeks of days, nil where the twelve
	// weeks' bars are drawn; Key is what its stones are, and Bunched says
	// some row is drawn by kind. Cols is how many columns the table has.
	Days     *daysHead
	Key      []boardKey
	Bunched  bool
	Cols     int
	AllCols  bool
	ColsHref string
	// QuietSince is the day the rules replayed from, when it is later than
	// the weeks shown begin: they are said not to have fired since it, not in
	// twelve weeks.
	QuietSince string
	QuietOlder bool
	// Shown and Total are how many rules are shown, of how many there are
	// for the team and the weeks. Rows are a page of the Shown (rulesPerPage
	// of them, in the order asked, from the page= asked for); Page is that
	// page's number, Pages how many there are, From and Upto the first and
	// the last of Shown on it, and Prev and Next the links to the pages
	// either side, empty at the ends.
	Shown, Total            int
	Page, Pages, From, Upto int
	Prev, Next              string
	Facets                  []facet
	Chips                   []chip
	// Q is the search box: its words, labels and groups, and what it
	// didn't understand, Bad; Over, its words past maxWords, left out, and
	// TooLong, that it was too long to be read at all.
	Q         string
	Bad, Over []string
	TooLong   bool
	// SortLinks are the named orders, each the same page in it; Heads, the
	// orders the column headers give, by column (columnSorts and the
	// refired, deploys and actionable columns).
	SortLinks []sortLink
	Heads     map[string]sortHead
	// Hidden are the form's context: team, weeks, sort, and the week
	// asked for. Clear is the same page without a filter but the team and
	// the weeks.
	Hidden []field
	Clear  string
	Active bool
	Empty  *emptyView
	// Teamless is, where no team is kept, how many the labels suggest.
	Teamless *teamless
	// Legend is what each badge means, facet by facet.
	Legend []legendGroup
	// Bulk is the form that does something with the rules picked.
	Bulk bulkView
	// Week is the week shown, when one is asked for (week=), its Monday;
	// Sum, the rules shown, all told.
	Week string
	Sum  ruleSum
	// Kinds are the kinds of marked window, each with the list inside it
	// and outside it (deploys, inside alone).
	Kinds []kindLink
	// FiredOn are, with a team picked, the rules of other teams, or of no
	// team, most of whose firings in the last digest's week came from what
	// it owns.
	FiredOn []firedOnView
}

// ruleSum is the rules shown, all told: the overview's tiles link to the
// list whose sum each is.
type ruleSum struct {
	Firings, White, Black, Refired, Deploys, Excused int
	// Useful and NotUseful are the firings known to be, and not to be,
	// useful (verdict.RuleResponses), Actionable their share, once responses
	// show.
	Useful, NotUseful int
	Actionable        string
	// Unjudged are those in weeks with no record, in no precision.
	Unjudged                   int
	AsleepBlack, OffHoursBlack int
	Precision                  string
	// Episodes are the rules' firings counted as episodes; EpisodesCounted,
	// that the ledger has counted every week's shown.
	Episodes        int
	EpisodesCounted bool
	// Notified says notifications are kept: Notifications, Repeats; and
	// Woken, those for firings that caught nothing while people slept,
	// as the overview counts them (woken), WokenUnjudged those of them in
	// weeks with no record. Uncounted says the weeks shown were over
	// before the first notification came: none is counted, as the tile
	// says "–".
	Notified, Uncounted                          bool
	Notifications, Repeats, Woken, WokenUnjudged int
	// CountedSince and Thin say the notifications are kept only from after
	// the weeks shown began, and under half of them (pagedLine).
	CountedSince string
	Thin         bool
	// pagesLine are the rules' pages over the weeks shown, recorded or
	// worked out (routedview.go), where pages are counted.
	pagesLine
}

// Nothing are, of Black, those judged: black stones, not Unjudged.
func (x ruleSum) Nothing() int { return x.Black - x.Unjudged }

// legendGroup is a facet's badges, in the list's legend: each its sign,
// its name as the facet names it, and a line on what it means.
type legendGroup struct {
	Name  string
	Items []legendItem
}

type legendItem struct {
	Class, Sign, Label, Means string
}

// badgeMeans are, by facet and value, each badge's class and sign, as the
// badges partial draws them, and what it means; a value with none has no
// badge (Undecided). Its status colour is statusKinds', by the same key.
var badgeMeans = map[string][3]string{
	"perf/noisy":       {"perf-noisy", "●", "Fired often over the weeks shown, and few of its firings caught something; with weeks, how many weeks running."},
	"perf/nothing":     {"perf-nothing", "⚠\uFE0E", "Fired a few times, under the noisy bar, and none of the firings judged caught an incident: not noisy yet, and not OK."},
	"perf/unrecorded":  {"perf-unrecorded", "?", "Fired often over the weeks shown, with no incident written down to judge it by: whether its firings mattered isn't known."},
	"perf/ok":          {"perf-ok", "○", "Fired over the weeks shown, and isn't noisy."},
	"perf/silent":      {"perf-silent", "–", "No firing in the weeks shown."},
	"perf/spare":       {"perf-spare", "⧉", "Another rule caught every incident it caught, as soon, at the same severity or above."},
	"perf/long":        {"long", "⧗", "An alert of it has stayed on past the time set, judged or not: how long the longest has."},
	"trust/differs":    {"trust", "≠", "Over the last week checked, its backtest differed from what really fired."},
	"trust/unreplayed": {"trust", "◌", "Lapilli can't backtest it; its page says why."},
	"trust/recorded":   {"trust", "⇣", "Copied in from where it fired: what it fired is known, not its condition."},
	"status/keep":      {"pill keep", "✓", "Its note says to keep it as it is."},
	"status/tune":      {"pill tune", "±", "Its note says to tune it."},
	"status/retire":    {"pill retire", "⊘", "Its note says to retire it."},
	"has/proposal":     {"prog", "✎", "A change to it is proposed and not finished with."},
	"has/facts":        {"check", "⚠\uFE0E", "Its alert text has problems of fact; the badge, “n to check”, counts them with whatever else its page lists to check."},
	"expect/broken":    {"expect", "✕", "An expectation it is held to is broken: a budget in the week so far or the last whole week, a catch, or a scenario."},
}

// legendOf is the badges' legend: the facets' values that have a badge,
// named as the facets name them; still firing only when long, as
// --long-firing is on.
func legendOf(long bool) []legendGroup {
	var out []legendGroup
	for _, f := range facetsOf {
		g := legendGroup{Name: f.name}
		for i, x := range f.values {
			if f.param == "perf" && x == "long" && !long {
				continue
			}
			if m, ok := badgeMeans[f.param+"/"+x]; ok {
				class := m[0] + " " + statusClass(f.param, x)
				if f.param != "perf" || x == "long" {
					class += " q"
				}
				g.Items = append(g.Items, legendItem{Class: class, Sign: m[1], Label: f.labels[i], Means: m[2]})
			}
		}
		if len(g.Items) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// kindLink is a kind of marked window, as the rules list picks it: the
// list during it, and outside it; In and Out, the one shown.
type kindLink struct {
	Kind, During, Outside string
	In, Out               bool
}

// sortLabels are the texts of the columns the list is sorted by, as their
// headers say them.
var sortLabels = map[string]string{"name": "Rule", "fired": "Fired", "precision": "Precision", "caught": "○ Caught", "nothing": "● Nothing",
	"refired": "Refired", "deploys": "During deploys", "incidents": "Incidents", "actionable": "Actionable", "episodes": "Episodes"}

// sortHead is a column header's link: the list in the order it gives, or,
// where the list is in it already, in the order reversed; Dir is the
// order the list is in by that column, as aria-sort says it, or "".
type sortHead struct {
	Href, Dir string
}

// sortLink is an order of the list: the same page in it.
type sortLink struct {
	By, Href string
	Current  bool
}

// rulesAsk is what the rules page was asked, read once from its URL: the
// context, the order, the facets' values and the search box's words used.
// The links the page makes to itself (a chip, an order) are made from it,
// each with one thing changed: never from the URL, which may hold more.
type rulesAsk struct {
	c     pageCtx
	sort  string
	picks picks
	words []qword
	// week is the week asked for, its Monday's date, or "".
	week string
	// during and outside are the kind of marked window asked for, the
	// counts inside it or outside it (docs/design/marked.md).
	during, outside string
	// page is the page of the list asked for, 2 and later: the first is
	// the one a link without page= goes to, so that every link that changes
	// what the list is (a filter, an order, the weeks) starts at it.
	page int
	// cols says every column is asked for (cols=all).
	cols bool
}

// rulesPerPage is how many rules a page of the list shows: the most one
// form may act on at once (bulkMax).
var rulesPerPage = maxBulk

// url is the rules page for what was asked; what it doesn't take isn't
// in it.
func (a rulesAsk) url() string {
	q := url.Values{}
	if a.page > 1 {
		q.Set("page", strconv.Itoa(a.page))
	}
	if a.c.TeamSet {
		q.Set("team", a.c.Team)
	}
	if a.c.Weeks != 0 {
		q.Set("weeks", strconv.Itoa(a.c.Weeks))
	}
	if a.sort != "" {
		q.Set("sort", a.sort)
	}
	if a.cols {
		q.Set("cols", "all")
	}
	if a.week != "" {
		q.Set("week", a.week)
	}
	if a.during != "" {
		q.Set("during", a.during)
	}
	if a.outside != "" {
		q.Set("outside", a.outside)
	}
	for _, f := range facetsOf {
		if vs := a.picks[f.param]; len(vs) > 0 {
			q[f.param] = vs
		}
	}
	if len(a.words) > 0 {
		q.Set("q", asWritten(a.words))
	}
	if len(q) == 0 {
		return "/rules"
	}
	return "/rules?" + q.Encode()
}

// The facets, in the order the list shows them.
var facetsOf = []struct {
	param, name string
	values      []string
	labels      []string
	// instant says it is drawn as links, one value at a time, over the
	// list; the others are in "More filters".
	instant bool
}{
	{"perf", "Performance", perfValues, []string{"Noisy", "Noisy by episodes", "Caught nothing", "No record", "OK", "Didn't fire", "Spare", "Still firing"}, true},
	{"severity", "Severity", nil, nil, false},
	{"trust", "Trust", trustValues, []string{"Differs", "Not backtested", "Recorded only"}, false},
	{"status", "Disposition", statusValues, []string{"keep", "tune", "retire", "Undecided"}, false},
	{"has", "Progress", hasValues, []string{"Proposed", "Problems to check"}, false},
	{"expect", "Expectations", expectValues, []string{"Broken", "Held to some", "Held to none"}, false},
}

// Notes are how many things its details line says of it (rulenotes), shown
// behind "n details" on its row. Its suggestion is shown under its name, not
// counted here.
func (r ruleRow) Notes() int {
	n := 0
	for _, on := range []bool{r.Notifications > 0 || r.Thin, r.Paged > 0, r.PagedUnknown, r.AsleepBlack > 0 || r.OffHoursBlack > 0,
		r.Woken > 0, r.WokenUnjudged > 0, r.Refired > 0, r.Excused > 0, r.Deploys > 0, r.Incidents > 0 && !r.SomeRules} {
		if on {
			n++
		}
	}
	return n
}

// values are a row's values in a facet.
func (r ruleRow) values(param string) []string {
	switch param {
	case "perf":
		// Noisy by its episodes beside its one judgment by firings: a
		// facet value of its own, picked with noisy:episodes.
		out := []string{r.Perf}
		if r.NoisyEpisodes {
			out = append(out, "noisy-episodes")
		}
		// Still firing after --long-firing, whatever else it did: picked
		// with perf=long. One that didn't fire in the weeks shown is that
		// alone, as its badges say: its "Didn't fire" is left out beside
		// "Firing 22d", and so it isn't counted or picked as one.
		if r.StillFiring != nil {
			if r.Perf == "silent" {
				out = out[:0]
			}
			out = append(out, "long")
		}
		return out
	case "severity":
		return []string{cmpOr(r.sev, "none")}
	case "trust":
		return r.Trust
	case "status":
		return []string{cmpOr(r.Status, "none")}
	case "has":
		return r.Has
	case "expect":
		return r.Expect
	}
	return nil
}

// picks are the values picked in each facet.
type picks map[string][]string

// in reports whether a row is among those picked in a facet: any value
// picked, OR; with none picked, any row, but in Performance, where a rule
// that didn't fire is listed apart unless picked.
func (p picks) in(r ruleRow, param string) bool {
	want := p[param]
	if len(want) == 0 {
		// One that woke people for nothing, a firing begun before the
		// weeks shown notified again in them, is listed with the rest; so
		// is one still firing after --long-firing.
		return param != "perf" || r.Perf != "silent" || r.Woken+r.WokenUnjudged > 0 || r.StillFiring != nil
	}
	return slices.ContainsFunc(r.values(param), func(v string) bool {
		return slices.ContainsFunc(want, func(w string) bool { return strings.EqualFold(v, w) })
	})
}

// without are the picks but one value of one facet.
func (p picks) without(param, value string) picks {
	out := maps.Clone(p)
	out[param] = slices.DeleteFunc(slices.Clone(p[param]), func(w string) bool { return w == value })
	return out
}

// but reports whether a row is among those picked in every facet but one.
func (p picks) but(r ruleRow, skip string) bool {
	for _, f := range facetsOf {
		if f.param != skip && !p.in(r, f.param) {
			return false
		}
	}
	return true
}

// textFilter is what the search box asks for: every word in the name,
// every label, every group.
type textFilter struct {
	words  []string
	labels [][2]string
	groups []string
}

func (f textFilter) match(r ruleRow) bool {
	name := strings.ToLower(r.Name)
	for _, w := range f.words {
		if !strings.Contains(name, w) {
			return false
		}
	}
	for _, kv := range f.labels {
		if v, ok := r.labels[kv[0]]; !ok || !strings.EqualFold(v, kv[1]) {
			return false
		}
	}
	for _, g := range f.groups {
		if !strings.EqualFold(r.group, g) {
			return false
		}
	}
	return true
}

// rulesList is the rules page. A search box with filters a facet has is
// sent to the URL that has them as parameters first.
func (s *Server) rulesList(r *http.Request) (any, error) {
	ctx := r.Context()
	c := s.pageContext(r)
	// The URL as it came: without the reader's own team, when it was taken
	// for them, so that the links made from it take it again.
	asked := r.URL.Query()
	if c.Mine {
		asked.Del("team")
	}
	if out, changed := canonical(asked, c.Teams); changed {
		return nil, redirect{"/rules?" + out.Encode()}
	}
	week := s.weekOf(asked)
	d, err := s.rulesOver(r, week)
	if err != nil {
		return nil, err
	}
	v := rulesList{rulesView: d.rulesView, Legend: legendOf(s.cfg.LongFiring > 0)}
	if week != 0 {
		v.Week = s.l.Midnight(week).In(s.cfg.Loc).Format("2006-01-02")
	}
	cursor, err := s.l.Cursor(ctx)
	if err != nil {
		return nil, err
	}
	meta := d.meta
	w, err := s.checkingOf(r)
	if err != nil {
		return nil, err
	}

	// Every rule there is for the team and the weeks: those that fired,
	// those in effect that never fired in the twelve weeks kept, and those
	// in effect that fired in them before the weeks shown.
	var all []ruleRow
	listed := map[string]bool{}
	for _, l := range d.Lines {
		all = append(all, s.row(l, d, meta, w))
		listed[l.Name] = true
	}
	older := map[string]bool{}
	for _, name := range d.DidntFire {
		// Of those that fired outside the kind asked for, when isn't said.
		older[name] = d.t.uncut == nil && !slices.Contains(d.Silent, name)
	}
	for _, name := range d.DidntFire {
		all = append(all, s.row(s.quietLine(name, d, meta), d, meta, w))
	}
	// Each rule's notifications for nothing while people slept, as the
	// overview counts them: by when each came, so a rule with some is
	// listed though no firing of it started in the weeks shown.
	woke, unjudged, err := s.wokenOver(ctx, d, &v)
	if err != nil {
		return nil, err
	}
	var more []ruleLine
	for i := range all {
		all[i].Woken, all[i].WokenUnjudged = woke[all[i].Name], unjudged[all[i].Name]
		delete(woke, all[i].Name)
		delete(unjudged, all[i].Name)
	}
	others := maps.Clone(woke)
	maps.Copy(others, unjudged)
	for _, name := range slices.Sorted(maps.Keys(others)) {
		more = append(more, s.quietLine(name, d, meta))
	}
	if len(more) > 0 {
		if err := s.pagedOf(ctx, d.t, d.Weeks, more); err != nil {
			return nil, err
		}
	}
	for _, l := range more {
		row := s.row(l, d, meta, w)
		row.Woken, row.WokenUnjudged = woke[l.Name], unjudged[l.Name]
		all = append(all, row)
	}
	// An alert on for days, judged or not, marks its rule, which is listed
	// with the rest though it didn't fire in the weeks shown, or isn't in
	// effect (docs/design/longfirings.md).
	still := stillByRule(v.StillFiring)
	for i := range all {
		all[i].StillFiring = still[all[i].Name]
		delete(still, all[i].Name)
	}
	for _, name := range slices.Sorted(maps.Keys(still)) {
		l := s.quietLine(name, d, meta)
		l.StillFiring = still[name]
		all = append(all, s.row(l, d, meta, w))
	}
	v.Total = len(all)

	// What is picked, read once: the facets' parameters, a severity in the
	// rules' own spelling, and the search box. Every link the page makes
	// is made from it, not from the URL.
	spell := map[string][]string{}
	for _, row := range all {
		sev := cmpOr(row.sev, "none")
		if l := strings.ToLower(sev); !slices.Contains(spell[l], sev) {
			spell[l] = append(spell[l], sev)
		}
	}
	a := rulesAsk{c: c, sort: v.Sort, picks: picks{}, week: v.Week, cols: asked.Get("cols") == "all"}
	v.AllCols = a.cols || slices.Contains(extraSorts, strings.TrimPrefix(v.Sort, "-"))
	a.during, a.outside = markedAsked(asked)
	for _, f := range facetsOf {
		for _, x := range asked[f.param] {
			if len(a.picks[f.param]) == maxValues {
				break
			}
			switch x = strings.TrimSpace(x); {
			case x == "":
				continue
			case f.values != nil:
				if x = strings.ToLower(x); !slices.Contains(f.values, x) {
					continue
				}
				// With --long-firing 0 nothing is still firing, and the
				// filter isn't offered: as a value it doesn't know.
				if f.param == "perf" && x == "long" && s.cfg.LongFiring <= 0 {
					continue
				}
			case !slices.Contains(spell[strings.ToLower(x)], x) && len(spell[strings.ToLower(x)]) == 1:
				// One severity, however it is written.
				x = spell[strings.ToLower(x)][0]
			}
			if !slices.Contains(a.picks[f.param], x) {
				a.picks[f.param] = append(a.picks[f.param], x)
			}
		}
	}
	p := a.picks
	st := searchOf(asked["q"])
	a.words = st.Words
	v.TooLong = st.TooLong
	var tf textFilter
	for _, t := range st.Words {
		switch {
		case t.Bad != "" || t.Key == "team" || t.Key == "severity" || t.Key == "is" || t.Key == "noisy" || t.Key == "status" || t.Key == "has" || t.Key == "during" || t.Key == "outside":
			// Understood tokens of these keys are parameters by now: what
			// is left wasn't understood.
			v.Bad = append(v.Bad, t.String())
		case t.Key == "label":
			k, val, _ := strings.Cut(t.Value, "=")
			tf.labels = append(tf.labels, [2]string{k, val})
		case t.Key == "group":
			tf.groups = append(tf.groups, t.Value)
		default:
			tf.words = append(tf.words, strings.ToLower(t.Value))
		}
	}
	for _, t := range st.Over {
		v.Over = append(v.Over, t.String())
	}
	v.Q = asWritten(st.Words)

	// The rows, the quiet ones, and each option's count: how many rules
	// picking it would show, with what the other facets pick.
	counts, anyState := map[string]map[string]int{}, 0
	for _, row := range all {
		if !tf.match(row) {
			continue
		}
		if p.but(row, "perf") {
			anyState++ // whatever its state: the "all" link's
		}
		for _, f := range facetsOf {
			if !p.but(row, f.param) {
				continue
			}
			if counts[f.param] == nil {
				counts[f.param] = map[string]int{}
			}
			for _, x := range row.values(f.param) {
				counts[f.param][strings.ToLower(x)]++
			}
		}
		switch {
		case p.but(row, "") && p.in(row, "perf"):
			v.Rows = append(v.Rows, row)
		case row.Perf == "silent" && len(p["perf"]) == 0 && p.but(row, "perf"):
			v.Quiet = append(v.Quiet, row)
			v.QuietOlder = v.QuietOlder || older[row.Name]
		}
	}
	if len(v.Quiet) > 0 {
		from, err := s.l.ReplayedFrom(ctx)
		if err != nil {
			return nil, err
		}
		if !from.IsZero() && from.After(s.l.Midnight(d.t.weeks[0])) {
			v.QuietSince = from.In(s.cfg.Loc).Format("2006-01-02")
		}
	}
	v.Finding = rulesFinding(lang(r), all, v.NoRecord, v.TeamNoRules)
	// In the order with none chosen, by state, then as they are: the
	// noisiest first. Before the list is cut into pages.
	states := map[string]int{}
	for _, row := range v.Rows {
		states[stateOf(row)]++
	}
	if v.Sort == "" {
		slices.SortStableFunc(v.Rows, func(x, y ruleRow) int { return stateRank(stateOf(x)) - stateRank(stateOf(y)) })
	}
	v.Shown = len(v.Rows)
	v.Sum.EpisodesCounted = true
	// How each row's team was found, under its name (docs/design/ui.md,
	// "Why a rule is a team's").
	if len(v.Rows) > 0 {
		w := d.own.walk()
		for i := range v.Rows {
			if v.Rows[i].Team != "" {
				h := w.how(v.Rows[i].Name)
				v.Rows[i].TeamBy = h.By
				if h.By == "pattern" {
					v.Rows[i].TeamPat = h.Pattern
				}
			}
		}
	}
	for _, row := range v.Rows {
		x := &v.Sum
		x.Episodes += row.Episodes
		// A rule that didn't fire is counted as nothing either way.
		x.EpisodesCounted = x.EpisodesCounted && (row.EpisodesCounted || row.Firings == 0)
		x.Firings += row.Firings
		x.White += row.White
		x.Unjudged += row.Unjudged
		x.Black += row.Black
		x.Refired += row.Refired
		x.Deploys += row.Deploys
		x.Excused += row.Excused
		x.AsleepBlack += row.AsleepBlack
		x.OffHoursBlack += row.OffHoursBlack
		x.Notifications += row.Notifications
		x.Repeats += row.Repeats
		x.Woken += row.Woken
		x.WokenUnjudged += row.WokenUnjudged
		x.Paged += row.Paged
		x.PagedRecorded += row.PagedRecorded
		x.PagedWorkedOut += row.PagedWorkedOut
		x.PagedAsleep += row.PagedAsleep
		x.PagedOffHours += row.PagedOffHours
		x.PagedNothing += row.PagedNothing
		x.PagedNothingAsleep += row.PagedNothingAsleep
		x.PagedOn = x.PagedOn || row.PagedOn
		x.PagedUnknown = x.PagedUnknown || row.PagedUnknown
		if c := row.Responses; c != nil {
			x.Useful += c.Useful
			x.NotUseful += c.NotUseful
		}
	}
	v.Sum.Precision = pct(v.Sum.White, v.Sum.Firings-v.Sum.Unjudged)
	v.Sum.Actionable = pct(v.Sum.Useful, v.Sum.Useful+v.Sum.NotUseful)
	for _, f := range facetsOf {
		fc := facet{Param: f.param, Name: f.name, Instant: f.instant}
		values, labels := f.values, f.labels
		if f.param == "severity" {
			severities := map[string]bool{}
			for _, ss := range spell {
				for _, x := range ss {
					severities[x] = true
				}
			}
			for _, x := range p["severity"] {
				severities[x] = true
			}
			values = slices.SortedFunc(maps.Keys(severities), func(a, b string) int {
				if (a == "none") != (b == "none") {
					return map[bool]int{true: 1, false: -1}[a == "none"]
				}
				return strings.Compare(a, b)
			})
		}
		for i, x := range values {
			if f.param == "perf" && x == "long" && s.cfg.LongFiring <= 0 {
				continue // --long-firing 0: nothing is still firing
			}
			o := facetOption{Value: x, Count: counts[f.param][strings.ToLower(x)],
				Checked: slices.ContainsFunc(p[f.param], func(w string) bool { return strings.EqualFold(w, x) })}
			switch {
			case labels != nil:
				o.Label = labels[i]
			case x == "none":
				o.Label = "No severity"
			default:
				o.Label, o.Raw = x, true
			}
			fc.Options = append(fc.Options, o)
		}
		if f.instant {
			one := func(vs []string) string {
				b := a
				b.picks = maps.Clone(p)
				b.picks[f.param] = vs
				return b.url()
			}
			fc.Links = []facetLink{{Label: "all", Href: one(nil), Current: len(p[f.param]) == 0, Count: anyState}}
			for _, o := range fc.Options {
				fc.Links = append(fc.Links, facetLink{Label: o.Label, Href: one([]string{o.Value}), Raw: o.Raw, Count: o.Count,
					Current: len(p[f.param]) == 1 && strings.EqualFold(p[f.param][0], o.Value)})
			}
		}
		if f.param == "perf" {
			fc.Links = ruleLinks(fc.Links, p[f.param], fc.Options)
		}
		v.Facets = append(v.Facets, fc)
	}

	// The chips, each the same page without its filter; the team's gives
	// all teams. Clear keeps the team, the weeks and the order.
	if c.Team != "" {
		b := a
		b.c.Team, b.c.TeamSet = "", true
		v.Chips = append(v.Chips, chip{Group: "Team", Value: c.Team, Raw: true, Href: b.url()})
	}
	// A picked week is the period bar's: its one control, not a chip too.
	// A kind of marked window: the counts inside it, or outside; each kind
	// a link to its, as a facet's options are.
	if a.during != "" || a.outside != "" {
		b := a
		b.during, b.outside = "", ""
		g := "During"
		if a.outside != "" {
			g = "Outside"
		}
		v.Chips = append(v.Chips, chip{Group: g, Value: a.during + a.outside, Raw: true, Href: b.url()})
	}
	kinds, err := s.l.MarkedKinds(ctx)
	if err != nil {
		return nil, err
	}
	for _, k := range kinds {
		b, o := a, a
		b.during, b.outside = k, ""
		o.during, o.outside = "", k
		v.Kinds = append(v.Kinds, kindLink{Kind: k, During: b.url(), Outside: o.url(), In: a.during == k, Out: a.outside == k})
	}
	if v.Deploys && len(kinds) > 0 {
		b := a
		b.during, b.outside = "deploy", ""
		v.Kinds = append(v.Kinds, kindLink{Kind: "deploy", During: b.url(), In: a.during == "deploy"})
	}
	v.Deploys = v.Deploys && !d.t.cut // not counted by kind: no column of noughts
	for _, fc := range v.Facets {
		for _, x := range p[fc.Param] {
			if i := slices.IndexFunc(fc.Options, func(o facetOption) bool { return o.Value == x }); i >= 0 {
				b := a
				b.picks = p.without(fc.Param, x)
				v.Chips = append(v.Chips, chip{Group: fc.Name, Value: fc.Options[i].Label, Raw: fc.Options[i].Raw, Href: b.url()})
			}
		}
	}
	var names []qword
	for _, t := range a.words {
		if t.Key == "" {
			names = append(names, t)
		}
	}
	if len(names) > 0 {
		b := a
		b.words = slices.DeleteFunc(slices.Clone(a.words), func(t qword) bool { return t.Key == "" })
		v.Chips = append(v.Chips, chip{Group: "Name has", Value: asWritten(names), Raw: true, Href: b.url()})
	}
	for i, t := range a.words {
		if t.Bad != "" || (t.Key != "label" && t.Key != "group") {
			continue
		}
		b := a
		b.words = slices.Delete(slices.Clone(a.words), i, i+1)
		g := map[string]string{"label": "Label", "group": "Group"}[t.Key]
		v.Chips = append(v.Chips, chip{Group: g, Value: t.Value, Raw: true, Href: b.url()})
	}
	for _, by := range v.Sorts {
		b := a
		b.sort = by
		v.SortLinks = append(v.SortLinks, sortLink{By: by, Href: b.url(), Current: by == v.Sort})
	}
	v.Heads = map[string]sortHead{}
	for _, k := range []string{"name", "fired", "precision", "caught", "nothing", "episodes", "refired", "deploys", "incidents", "actionable"} {
		b := a
		h := sortHead{}
		first := "ascending" // the order a column gives first: A to Z, the least precise
		if k != "name" && k != "precision" && k != "actionable" {
			first = "descending"
		}
		// With none chosen the list is by state, which no column says.
		switch v.Sort {
		case k:
			b.sort, h.Dir = "-"+k, first
		case "-" + k:
			b.sort, h.Dir = k, map[string]string{"ascending": "descending", "descending": "ascending"}[first]
		default:
			b.sort = k
		}
		h.Href = b.url()
		v.Heads[k] = h
	}
	v.Active = len(v.Chips) > 0 && !(len(v.Chips) == 1 && c.Team != "")
	// An order other than the noisiest first is a chip too, to go back
	// to it; it is no filter.
	if v.Sort != "" {
		key := strings.TrimPrefix(v.Sort, "-")
		g := "Sorted by"
		if key != v.Sort {
			g = "Sorted by, reversed"
		}
		b := a
		b.sort = ""
		v.Chips = append(v.Chips, chip{Group: g, Value: sortLabels[key], Href: b.url()})
	}
	// After Active: the link is a filter, though no chip says it again.
	for _, fc := range v.Facets {
		if i := slices.IndexFunc(fc.Links, func(x facetLink) bool { return x.Current }); i < 0 || !fc.Instant || len(p[fc.Param]) != 1 {
			continue
		}
		v.Chips = slices.DeleteFunc(v.Chips, func(x chip) bool { return x.Group == fc.Name })
		v.OnTab = !slices.ContainsFunc(v.Chips, func(x chip) bool { return x.Group != "Team" && !strings.HasPrefix(x.Group, "Sorted by") })
		if strings.EqualFold(p[fc.Param][0], "noisy") && v.Finding.Kind == "warn" {
			v.NoisyMeans = ruleStates[stateRank("noisy")].means
			if states["noisy"] == 1 {
				v.NoisyMeans = "It fires, and hardly any of it is an incident"
			}
		}
	}
	v.Clear = c.Link("/rules")
	if a.cols {
		b := rulesAsk{c: c, cols: true}
		v.Clear = b.url()
	}
	{
		// The other columns, keeping the filters, the order and the page;
		// an order by one of them is given up with them.
		b := a
		b.cols = !v.AllCols
		if v.AllCols && slices.Contains(extraSorts, strings.TrimPrefix(v.Sort, "-")) {
			b.sort, b.page = "", 0
		}
		v.ColsHref = b.url()
	}
	v.Hidden = c.hidden()
	if v.Sort != "" {
		v.Hidden = append(v.Hidden, field{"sort", v.Sort})
	}
	if a.week != "" {
		v.Hidden = append(v.Hidden, field{"week", a.week}) // its chip takes it away
	}
	if a.cols {
		v.Hidden = append(v.Hidden, field{"cols", "all"})
	}
	// A marked window picked when the form has no choice of them to say it.
	if len(v.Kinds) == 0 {
		if a.during != "" {
			v.Hidden = append(v.Hidden, field{"during", a.during})
		}
		if a.outside != "" {
			v.Hidden = append(v.Hidden, field{"outside", a.outside})
		}
	}
	// What the links over the list pick, which the form doesn't draw.
	for _, f := range facetsOf {
		// Performance is in the form too, as boxes: it says its own.
		if f.instant && f.param != "perf" {
			for _, x := range p[f.param] {
				v.Hidden = append(v.Hidden, field{f.param, x})
			}
		}
	}
	// The page is cut from the order asked for, after the sums and the
	// columns, which are of every rule listed, so that a page's numbers and
	// columns are what the list's are.
	v.Page, v.Pages = 1, (len(v.Rows)+rulesPerPage-1)/rulesPerPage
	if n, err := strconv.Atoi(asked.Get("page")); err == nil && n > 1 {
		v.Page = min(n, v.Pages)
	}
	if v.Pages > 1 {
		v.From, v.Upto = (v.Page-1)*rulesPerPage+1, min(v.Page*rulesPerPage, len(v.Rows))
		v.Rows = v.Rows[v.From-1 : v.Upto]
		for _, to := range []struct {
			n    int
			href *string
		}{{v.Page - 1, &v.Prev}, {v.Page + 1, &v.Next}} {
			if to.n >= 1 && to.n <= v.Pages {
				b := a
				b.page = to.n
				*to.href = b.url()
			}
		}
		a.page = v.Page
	}
	for i := range v.Rows {
		// A team=… label is the Team column's: not said twice.
		ls := v.Rows[i].labels
		if t, ok := ls["team"]; ok && v.Rows[i].Team != "" && strings.EqualFold(t, v.Rows[i].Team) {
			ls = maps.Clone(ls)
			delete(ls, "team")
		}
		v.Rows[i].Chips, v.Rows[i].More = a.chipsOf(ls)
	}
	waits, err := s.unfinished(ctx)
	if err != nil {
		return nil, err
	}
	for i := range v.Rows {
		row := &v.Rows[i]
		row.N, row.NoPerf = i, v.Sort == ""
		row.Bars = trendOf(row.Spark, v.Weeks)
		row.cut = a.during != "" || a.outside != ""
		row.Next = nextSteps(*row, waits[row.Name])
		if judged := row.Firings - row.Unjudged; judged > 0 {
			row.Judged = true
			if row.White > 0 {
				row.Gauge = max(2, row.White*100/judged)
			}
		}
	}
	// Two weeks of days: of the last two whole weeks over four, else of the
	// week shown and the one before. Twelve weeks and every column keep the
	// bars, which say whether it was always so; so does a list kept to a
	// marked kind, whose counts aren't kept by day.
	if !v.AllCols && v.Weeks != 12 && a.during == "" && a.outside == "" && len(v.Rows)+len(v.Quiet) > 0 {
		last := len(d.t.weeks) - 1
		if v.Weeks == 4 {
			last--
		}
		if v.Days, err = s.twoWeeks(ctx, lang(r), d.t, [2]int64{d.t.weeks[last-1], d.t.weeks[last]}, v.Rows); err != nil {
			return nil, err
		}
		v.Key = dayKey(lang(r), v.Rows)
		v.Bunched = slices.ContainsFunc(v.Rows, func(r ruleRow) bool { return r.Days.Grouped })
	}
	v.Groups = []ruleGroup{{Rows: v.Rows}}
	if v.Sort == "" {
		v.Groups = groupRules(v.Rows, states)
	}
	allTeams := a
	allTeams.c.Team, allTeams.c.TeamSet, allTeams.page = "", true, 0
	if d.team != nil {
		on, week, err := s.firedOnWeek(ctx)
		if err != nil {
			return nil, err
		}
		v.FiredOn = firedOnLines(on, week, d.team.Name)
	}
	v.Bulk = s.bulkFor(r, "team")
	v.Bulk.Back, v.Bulk.Teams = a.url(), d.own.teams
	v.Cols = daysColumns(&v)
	switch {
	case s.role(r) < editor && len(s.editsTeams(r)) == 0:
		// As POST /proposals: the bar says why, as for its other writes;
		// a team's editor proposes for their team's rules (bounds.go).
	case !s.replaying():
		v.Bulk.ProposeWhy = "Nothing to propose: this lapilli serve reads no rules of its own"
	default:
		v.Bulk.Propose = true
	}
	if res := v.Bulk.Result; res != nil && res.Kind == "propose" {
		// What it says it proposed is what the reader proposed, read
		// again, not what the address says: a link can't make it say more.
		if !s.madeBy(r, res) {
			v.Bulk.Result = nil
		} else if len(res.Made) > 0 {
			res.Href = c.Link(proposalsMade(res.Made))
		}
	}

	switch {
	case cursor.IsZero():
		v.Empty = &emptyView{Icon: "rules", Kind: "first", Title: "Nothing judged yet",
			Text: "The first run backtests the rules over the weeks before it started; this page fills in when it has. It can take a few minutes for a busy set of rules."}
	case v.Shown == 0 && (v.Active || len(v.Bad) > 0) && len(v.Quiet) == 0:
		// None at all: with some that didn't fire listed below, it is
		// that none of them fired.
		v.Empty = &emptyView{Icon: "rules", Kind: "notfound", Title: "No rule matches these filters.", Links: []emptyLink{{"Clear filters", v.Clear}}}
		if c.Team != "" {
			v.Empty.Links = append(v.Empty.Links, emptyLink{"The same filters, in all teams", allTeams.url()})
		}
	case v.Shown == 0:
		v.Empty = &emptyView{Icon: "rules", Kind: "notfound", Title: "No rule fired in these weeks."}
	}
	if len(v.Rows) > 0 { // what it says is of the table's Team column
		v.Teamless = s.teamlessOf(d.own)
	}
	return v, nil
}

// rowChips are how many of its labels a row of the rules list shows: the
// rest are behind "+N".
const rowChips = 5

// chipsOf are a row's labels as chips, by name, as label: matches them
// (textFilter): the labels it fires with, its group's included, as the
// rules in effect have them, or, of a rule recorded elsewhere, those all
// its alerts have (ruleMeta); but its severity, which has its column.
// Each is a link to the list as asked with label:NAME=VALUE in the search
// too, made from what was asked (rulesAsk), as a chip's link is: a
// canonical URL, which the page doesn't send on. One in the search
// already is drawn so, and isn't a link; nor is one the search couldn't
// take, reading what the link writes back as another filter or none
// (picksLabel), or a search past its words, its length, or a page past its
// query.
func (a rulesAsk) chipsOf(labels map[string]string) (shown, more []labelChip) {
	if len(labels) == 0 {
		return nil, nil
	}
	written := asWritten(a.words)
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		val := labels[k]
		if k == "severity" || val == "" {
			continue
		}
		c := labelChip{Text: k + "=" + val}
		w := qword{Key: "label", Value: c.Text}
		switch {
		case slices.ContainsFunc(a.words, func(t qword) bool { return t.Key == "label" && t.Bad == "" && sameLabel(t.Value, k, val) }):
			c.On = true
		case !picksLabel(w, k, val) || len(a.words) >= maxWords ||
			utf8.RuneCountInString(written)+1+utf8.RuneCountInString(w.String()) > maxSearch:
		default:
			b := a
			b.words = append(slices.Clone(a.words), w)
			if u := b.url(); len(u) <= maxQuery {
				c.Href = u
			}
		}
		if len(shown) < rowChips {
			shown = append(shown, c)
		} else {
			more = append(more, c)
		}
	}
	return shown, more
}

// picksLabel reports whether the search box reads w, as written, back as
// the filter of the label name=value and no other: not a value with a
// quote, or spaces around it, which it takes off, nor a name with "=",
// which it cuts the value at.
func picksLabel(w qword, name, value string) bool {
	ts := tokens(w.String())
	if len(ts) != 1 || ts[0].Key != "label" || ts[0].Bad != "" || ts[0].Value != w.Value {
		return false
	}
	k, v, _ := strings.Cut(ts[0].Value, "=")
	return k == name && v == value
}

// sameLabel reports whether a label: filter's value, NAME=VALUE, picks the
// label name=value, as textFilter matches it: the name as it is, the value
// in any case.
func sameLabel(filter, name, value string) bool {
	k, v, _ := strings.Cut(filter, "=")
	return k == name && strings.EqualFold(v, value)
}

// row is a rule's line as the list shows it; its badge of what to check
// counts what its page lists (condsOf), from what the list has, w.
func (s *Server) row(l ruleLine, d rulesData, meta map[string]ruleMeta, w checking) ruleRow {
	r := rowOf(l, max(l.Content.Facts, d.Facts[l.Name]))
	r.labels, r.noSweep = meta[l.Name].labels, meta[l.Name].noSweep
	r.sev, r.group = cmpOr(l.Severity, rules.SeverityOf(r.labels, s.cfg.Options.SeverityLabels)), cmpOr(l.Group, meta[l.Name].group)
	// Its severity as its page says it, and the facet: the ledger's, or
	// its labels' in the rules in effect.
	r.Severity = r.sev
	r.Checks = len(condsOf(condsIn{Facts: r.Facts, Differs: l.Differs, Unsupported: l.Unsupported, Unseen: meta[l.Name].unseen,
		Tie: w.ties[l.Name], Source: l.Source, Stale: w.stale[l.Name]}))
	switch {
	case w.broken[l.Name]:
		r.Expect = []string{"broken", "held"}
	case w.held[l.Name]:
		r.Expect = []string{"held"}
	default:
		r.Expect = []string{"none"}
	}
	return r
}

// checking is what the rules list has, besides each rule's line, of what
// to check about them: the clouds' alarms' ties, and how many of each
// rule's proposals not finished with were made against a version no
// longer in effect.
type checking struct {
	ties  map[string]*tieView
	stale map[string]int
	// held and broken are the rules held to an expectation, and those of
	// them with one broken (expectHeld).
	held, broken map[string]bool
}

// checkingOf is what the rules list reads, once, of what to check.
func (s *Server) checkingOf(r *http.Request) (checking, error) {
	w := checking{ties: map[string]*tieView{}, stale: map[string]int{}}
	if len(s.alarms) > 0 || s.cfg.JudgedHistory != nil {
		ties, err := s.l.Ties(r.Context())
		if err != nil {
			return w, err
		}
		for name, x := range ties {
			w.ties[name] = tieViewOf(x)
		}
	}
	ps, err := s.l.Proposals(r.Context(), ledger.ProposalQuery{States: ledger.Unfinished(), Limit: 1000})
	if err != nil {
		return w, err
	}
	lines, err := s.proposalLines(r, ps)
	if err != nil {
		return w, err
	}
	for _, p := range lines {
		if p.Stale {
			w.stale[p.Rule]++
		}
	}
	w.held, w.broken, err = s.expectHeld(r.Context())
	return w, err
}

// PerfClass is the status colour of how it did (statusKinds): unknown for
// a rule none of whose firings was judged (NoRecord), as no record gives no
// verdict, neither ok nor bad. Its Perf is "unrecorded" then (rowOf), drawn
// unknown too; this holds should that change.
func (r ruleRow) PerfClass() string {
	if r.NoRecord {
		return "status-unknown"
	}
	return statusClass("perf", r.Perf)
}

// rowOf is a rule's line on each axis, with facts problems of fact in what
// it says: the list's row, and the badges of its page.
func rowOf(l ruleLine, facts int) ruleRow {
	r := ruleRow{ruleLine: l, Facts: facts}
	switch {
	case l.Firings+l.Excused == 0:
		r.Perf = "silent"
	case l.Noisy:
		r.Perf = "noisy"
	// No record, no verdict: a rule none of whose firings was judged has
	// no record, however few they were; Unrecorded, firing as often as a
	// noisy rule, is what the overview's panel lists.
	case l.Unrecorded || l.NoRecord:
		r.Perf = "unrecorded"
	// Judged, and none of it caught anything: too few firings to be
	// noisy, but not OK either.
	case l.Firings-l.Unjudged > 0 && l.White == 0:
		r.Perf = "nothing"
	case l.Spare:
		r.Perf = "spare"
	default:
		r.Perf = "ok"
	}
	if l.Differs {
		r.Trust = append(r.Trust, "differs")
	}
	if l.Unsupported != "" {
		r.Trust = append(r.Trust, "unreplayed")
	}
	if l.Source != "" {
		r.Trust = append(r.Trust, "recorded")
	}
	if l.Proposed {
		r.Has = append(r.Has, "proposal")
	}
	if r.Facts > 0 {
		r.Has = append(r.Has, "facts")
	}
	return r
}

// quietLine is the line of a rule that didn't fire in the weeks shown: its
// numbers none, its twelve weeks drawn as they were, and whether its
// replay differed from what really fired over the last week, as a rule
// replayed to nothing that really fired did.
func (s *Server) quietLine(name string, d rulesData, meta map[string]ruleMeta) ruleLine {
	t := d.t
	l := ruleLine{Name: name, Precision: "–", RefiredShare: "–", Without: "–", SomeRules: t.o.SomeRules}
	id := t.id(name)
	if rr, ok := t.rules[id]; ok && id != 0 {
		l.Severity, l.Group, l.Unsupported, l.Source = rr.Severity, rr.Group, rr.Unsupported, rr.Source
	}
	l.Spark = s.sparkOf(d.lang, t, id)
	l.Severity, l.Group = cmpOr(l.Severity, rules.SeverityOf(meta[name].labels, s.cfg.Options.SeverityLabels)), cmpOr(l.Group, meta[name].group)
	l.Team, l.Status = d.own.teamOf(name), d.own.notes[name].Status
	l.Proposed = d.proposed[name]
	l.Differs = d.checks[name].Differs(d.differs.N, d.differs.Ratio)
	return l
}

// ruleMeta is what the rules in effect say of a rule: its group, and the
// labels it fires with.
type ruleMeta struct {
	group  string
	labels map[string]string
	// unseen are the ways the replay has it only in part.
	unseen []string
	// noSweep says it is a New Relic condition, which isn't swept yet.
	noSweep bool
}

// ruleMeta is what the latest version of the rules says of each, and, of a
// rule recorded elsewhere, the labels all its alerts have.
func (s *Server) ruleMeta(ctx context.Context) (map[string]ruleMeta, error) {
	out := map[string]ruleMeta{}
	shared, err := s.l.SharedLabels(ctx)
	if err != nil {
		return nil, err
	}
	for name, ls := range shared {
		out[name] = ruleMeta{labels: ls}
	}
	if s.replaying() {
		vs, err := s.versions(ctx, s.now(), s.now())
		if err != nil {
			return nil, err
		}
		if len(vs) > 0 {
			for _, r := range vs[len(vs)-1].Rules {
				out[r.Name] = ruleMeta{group: r.Group, labels: r.AlertLabels(), unseen: r.Unseen(), noSweep: r.NRQL != nil}
			}
		}
	}
	return out, nil
}

// wokenOver is, by rule, what the overview's "woken for nothing" counts
// over the weeks the list shows, of the team's rules: the notifications for
// firings that caught nothing that came while people slept, each in the
// week it came in; and apart, those in weeks with no record (unjudged),
// which aren't known to be for nothing. It notes on v that notifications
// are kept, and whether the weeks shown were over before the first came.
func (s *Server) wokenOver(ctx context.Context, d rulesData, v *rulesList) (woken, unjudged map[string]int, err error) {
	if d.t.cut { // notifications are the whole weeks'
		return nil, nil, nil
	}
	p, err := s.notified(ctx)
	if err != nil || !p.any() {
		return nil, nil, err
	}
	v.Sum.Notified = true
	v.Sum.PagedOn = s.notifies()
	v.Sum.CountedSince, v.Sum.Thin = s.notifiedCover(p.countedFrom(), s.l.Midnight(d.t.weeks[len(d.t.weeks)-d.Weeks]), s.l.Midnight(d.t.weeks[len(d.t.weeks)-1]+7))
	v.Sum.Uncounted = !s.l.Midnight(d.t.weeks[len(d.t.weeks)-1]+7).After(p.countedFrom()) ||
		s.notifies() && !p.known(s.l.Midnight(d.t.weeks[len(d.t.weeks)-d.Weeks]), s.l.Midnight(d.t.weeks[len(d.t.weeks)-1]+7))
	by := s.wokenBy(p, d.own.schedules(d.t.o.Hours))
	woken, unjudged = map[string]int{}, map[string]int{}
	for _, w := range d.t.weeks[len(d.t.weeks)-d.Weeks:] {
		for rule, n := range by[w] {
			if d.team == nil || d.own.rule[rule] == d.team.ID {
				// By day, with no named signal, each by its own day's
				// record, those of a week whose days are judged apart.
				if d.t.split[w] && !d.t.o.Signals.Named() {
					for _, u := range d.t.units(w) {
						a, b := d.t.unit(u)
						into := woken
						if !d.t.rec.Kept(a, b) {
							into = unjudged
						}
						into[rule] += p.wokenDay[u][rule]
					}
					continue
				}
				// Notifications are a rule's, not an alert's: of a week
				// some of whose firings had no record, as none had.
				into := woken
				if id := d.t.id(rule); !d.t.kept[w] && (!d.t.o.Signals.Named() || d.t.unjudged(w, id).Firings > 0 || d.t.by[w][id].Firings == 0 && !d.t.keptAny(w)) {
					into = unjudged
				}
				into[rule] += n
			}
		}
	}
	return woken, unjudged, nil
}
