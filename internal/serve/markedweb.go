package serve

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The marked windows' page, under Monitoring beside Incidents, and API
// (docs/design/marked.md, "Where it shows"): what was happening, read with
// the incidents, not a change to the verdict. Each occurrence, the latest
// first, with its firings and incidents inside its kind, beside the four
// weeks before it, outside its kind.

func (s *Server) markedRoutes(mux *http.ServeMux, page func(string, func(*http.Request) (any, error)) http.HandlerFunc) {
	mux.HandleFunc("GET /marked", page("marked", s.markedPage))
	mux.HandleFunc("GET /marked/{id}", page("markedone", s.markedOnePage))
	mux.HandleFunc("POST /marked", s.teamWrite(s.postMarked))
	mux.HandleFunc("POST /marked/{id}/delete", s.teamWrite(s.deleteMarked))
	mux.HandleFunc("GET /api/v1/marked", s.cached(s.apiMarked))
	mux.HandleFunc("GET /api/v1/marked/{id}", s.cached(s.apiMarkedOne))
	mux.HandleFunc("POST /api/v1/marked", s.teamWrite(s.apiPutMarked))
	mux.HandleFunc("PUT /api/v1/marked/{id}", s.teamWrite(s.apiPutMarked))
	mux.HandleFunc("DELETE /api/v1/marked/{id}", s.teamWrite(s.apiDelete(func(r *http.Request, id int64) error {
		o, err := s.options(r.Context())
		if err != nil {
			return err
		}
		defer s.poke() // to carry on marking what is left
		return s.l.DeleteMarked(r.Context(), id, s.user(r), o)
	})))
}

// markedShown are how many occurrences a page lists at most, the latest
// first, and the weeks back and ahead it lists them over.
const (
	markedShown  = 100
	markedBack   = 12 * 7 * 24 * time.Hour
	markedAhead  = 4 * 7 * 24 * time.Hour
	markedBefore = 4 // the whole weeks before an occurrence it is set beside
)

// markedCount is an occurrence's firings inside its kind, or the weeks
// before outside it: those that caught something, re-fired, and the rules
// noisy there; Precision of those judged, "–" with none; and the incidents
// and impact windows, caught, caught only by noisy rules, or missed.
type markedCount struct {
	Firings, Caught, Refired, Noisy int
	Precision                       string
	Incidents, Impacts              markedIncidents
	// judged are the firings judged, of Firings.
	judged int
	// Episodes are those whose first firing is counted here, by its
	// marks (docs/design/judging.md, item 2), EpisodesCaught those with a
	// white firing, episodesJudged those judged; episodesCounted, that the
	// ledger has counted the episodes of every week they are of.
	Episodes, EpisodesCaught int
	episodesJudged           int
	episodesCounted          bool
}

type markedIncidents struct {
	Total, Caught, NoisyOnly, Missed int
	// Unreplayed started before the first replayed time: in Total, not missed.
	Unreplayed int
	// Lead is the median lead, as a page says it: "" for none caught.
	Lead  string
	leads []time.Duration
}

// occLine is an occurrence as the pages list it.
type occLine struct {
	markedOcc
	Kind, Title, Team, Labels string
	// On says it is on now; Ahead, that it hasn't started.
	On, Ahead bool
	// Inside are its own, Before the four whole weeks before its first,
	// outside its kind; Shared says another occurrence of its kind is on
	// one of its days, counted with it.
	Inside, Before markedCount
	Shared         bool
	// Firings is Alert history of its first day, its kind's.
	Firings string
}

// markedRows, when set, is told how many rows of tallies and incidents
// markedLines read: for TestMarkedPagesScale, which holds them.
var markedRows func(n int)

// markedLines are the occurrences of ms meeting [from, to] for team (nil
// for everyone), the latest first, markedShown at most (cut says more),
// each with its firings and incidents inside its kind and the weeks
// before outside it: read from the days and weeks of the kinds and of
// everything, and the incidents, once for all of them.
func (s *Server) markedLines(ctx context.Context, ms []ledger.Marked, from, to time.Time, team *ledger.Team, lg string) ([]occLine, bool, error) {
	own, err := s.owners(ctx)
	if err != nil {
		return nil, false, err
	}
	x := &markedSpan{s: s, own: own, ms: ms}
	var occs []markedOcc
	for _, os := range x.occurrences(from, to, team) {
		occs = append(occs, os...)
	}
	slices.SortFunc(occs, func(a, b markedOcc) int { return b.Start.Compare(a.Start) })
	cut := len(occs) > markedShown
	occs = occs[:min(len(occs), markedShown)]
	if len(occs) == 0 {
		return nil, false, nil
	}
	now := s.now()
	d1, d2 := s.l.Day(occs[len(occs)-1].Start), s.l.Day(now)
	for _, o := range occs {
		d2 = max(d2, s.l.Day(o.End))
	}
	d, err := s.readMarked(ctx, x, d1, d2, team)
	if err != nil {
		return nil, false, err
	}
	if markedRows != nil {
		markedRows(d.rows)
	}
	var out []occLine
	for _, o := range occs {
		l := occLine{markedOcc: o, Kind: o.M.Kind, Title: o.M.Title, Labels: ledger.MarkedText(*o.M), On: !now.Before(o.Start) && !now.After(o.End),
			Ahead: now.Before(o.Start)}
		if o.M.TeamID > 0 {
			l.Team = own.byID[o.M.TeamID].Name
		}
		l.Firings = (firingsAsk{day: s.l.Day(o.Start), kind: o.M.Kind}).url(s.l)
		l.Inside, l.Before, l.Shared = d.count(o, team)
		finishLeads(lg, &l.Inside, &l.Before)
		out = append(out, l)
	}
	return out, cut, nil
}

// markedData is what the counts of occurrences are worked out from, read
// once for all of them: the tallies of the weeks from the four before the
// first's to the last's, with their record; the kinds' days and weeks, by
// rule; and the incidents of those weeks, by the week each started in.
type markedData struct {
	x      *markedSpan
	t      *tallies
	w1, w2 int64
	byDay  map[int64][]ledger.MarkedTally
	// Each rule's firings of a kind in a week, and, of them, those that
	// caught nothing and had no record by the signals tied to them.
	byWeek   map[int64]map[int64]map[string]ledger.MarkedTally
	unjudged map[int64]map[int64]map[string]int
	// unjudgedEp is unjudged, of the episodes whose first firing is
	// marked with the kind.
	unjudgedEp map[int64]map[int64]map[string]int
	incs       map[int64][]ledger.Incident
	at         verdict.NoisyAt
	// ex are every window meeting the weeks read, whichever its caller
	// lists; all, their occurrences, by kind, of everyone's (0) and each
	// team's windows, worked out as first asked: what "outside its kind"
	// leaves out of an occurrence's weeks before, so that an occurrence
	// counts alike whatever else is read with it.
	ex  *markedSpan
	all map[int64]map[string][]markedOcc
	// rows are how many rows of tallies and incidents were read.
	rows int
}

// readMarked reads what the occurrences of x's windows whose days run from
// d1 to d2 are counted from, and every window meeting those weeks. With
// only, its tallies are of the rules the team owns, judged by the
// incidents it owns, as a page with the team picked reads them; without,
// everyone's, as the summary reads a team's row.
func (s *Server) readMarked(ctx context.Context, x *markedSpan, d1, d2 int64, only *ledger.Team) (*markedData, error) {
	w1, w2 := ledger.Week(d1)-7*markedBefore, ledger.Week(d2)
	t, err := s.talliesOver(ctx, w1, w2)
	if err != nil {
		return nil, err
	}
	ms, err := s.l.MarkedMeeting(ctx, s.l.Midnight(w1), s.l.Midnight(w2+7).Add(-time.Second))
	if err != nil {
		return nil, err
	}
	if only != nil {
		if err := s.only(ctx, t, x.own, *only); err != nil {
			return nil, err
		}
	}
	days, err := s.l.MarkedDaysBy(ctx, d1, d2)
	if err != nil {
		return nil, err
	}
	d := &markedData{x: x, t: t, w1: w1, w2: w2, byDay: map[int64][]ledger.MarkedTally{}, byWeek: map[int64]map[int64]map[string]ledger.MarkedTally{},
		unjudged: map[int64]map[int64]map[string]int{}, unjudgedEp: map[int64]map[int64]map[string]int{}, incs: map[int64][]ledger.Incident{},
		at: noisyAt(t.o), all: map[int64]map[string][]markedOcc{},
		ex: &markedSpan{s: s, own: x.own, ms: ms}}
	for _, m := range days {
		d.byDay[m.At] = append(d.byDay[m.At], m)
	}
	weeks, err := s.markedWeeksBy(ctx, t, w1, w2)
	if err != nil {
		return nil, err
	}
	for _, m := range weeks {
		if d.byWeek[m.At] == nil {
			d.byWeek[m.At], d.unjudged[m.At], d.unjudgedEp[m.At] = map[int64]map[string]ledger.MarkedTally{}, map[int64]map[string]int{}, map[int64]map[string]int{}
		}
		if d.byWeek[m.At][m.Rule] == nil {
			d.byWeek[m.At][m.Rule], d.unjudged[m.At][m.Rule], d.unjudgedEp[m.At][m.Rule] = map[string]ledger.MarkedTally{}, map[string]int{}, map[string]int{}
		}
		k := d.byWeek[m.At][m.Rule][m.Kind]
		k.At, k.Rule, k.Kind = m.At, m.Rule, m.Kind
		k.Firings += m.Firings
		k.White += m.White
		k.Refired += m.Refired
		k.Episodes += m.Episodes
		k.EpisodesWhite += m.EpisodesWhite
		d.byWeek[m.At][m.Rule][m.Kind] = k
		if !t.judgedPart(m.On(), m.Rule, m.Signals) {
			d.unjudged[m.At][m.Rule][m.Kind] += m.Firings - m.White
			d.unjudgedEp[m.At][m.Rule][m.Kind] += m.Episodes - m.EpisodesWhite
		}
	}
	incs, err := s.l.Incidents(ctx, s.l.Midnight(w1), s.l.Midnight(w2+7), false)
	if err != nil {
		return nil, err
	}
	for _, in := range incs {
		w := ledger.Week(s.l.Day(in.Start))
		d.incs[w] = append(d.incs[w], in)
	}
	d.rows = len(days) + len(weeks) + len(incs)
	for _, w := range t.weeks {
		d.rows += len(t.by[w])
	}
	return d, nil
}

// occs are the occurrences of the weeks read that apply to team, by kind.
func (d *markedData) occs(team *ledger.Team) map[string][]markedOcc {
	id := teamIDOf(team)
	if os, ok := d.all[id]; ok {
		return os
	}
	os := d.ex.occurrences(d.x.s.l.Midnight(d.w1), d.x.s.l.Midnight(d.w2+7), team)
	d.all[id] = os
	return os
}

// count is an occurrence's firings and incidents for team (nil for
// everyone), of the rules it owns and the incidents it owns: inside its
// kind, on the days it covers; before, over the four whole weeks before
// its first, outside its kind; and whether another occurrence of its kind
// is on one of its days, counted with it.
func (d *markedData) count(o markedOcc, team *ledger.Team) (inside, before markedCount, shared bool) {
	s, t, own := d.x.s, d.t, d.x.own
	mine := func(id int64) bool { return team == nil || own.rule[t.rules[id].Name] == team.ID }
	// Inside: the kind's firings on the days it covers, by rule.
	inRules := map[int64][3]int{}
	judged := 0
	var ep [3]int // episodes, caught, judged
	for day := s.l.Day(o.Start); day <= s.l.Day(o.End); day++ {
		for _, m := range d.byDay[day] {
			if m.Kind != o.M.Kind || !mine(m.Rule) {
				continue
			}
			c := inRules[m.Rule]
			inRules[m.Rule] = [3]int{c[0] + m.Firings, c[1] + m.White, c[2] + m.Refired}
			ep[0], ep[1] = ep[0]+m.Episodes, ep[1]+m.EpisodesWhite
			if t.judgedDay(day, m.Rule, m.Signals) {
				judged += m.Firings
				ep[2] += m.Episodes
			} else {
				judged += m.White
				ep[2] += m.EpisodesWhite
			}
		}
	}
	inWeeks := map[int64]bool{}
	for day := s.l.Day(o.Start); day <= s.l.Day(o.End); day++ {
		inWeeks[ledger.Week(day)] = true
	}
	inside = markedTotals(inRules, judged, d.noisyIn(t, slices.Sorted(maps.Keys(inWeeks))))
	inside.Episodes, inside.EpisodesCaught, inside.episodesJudged = ep[0], ep[1], ep[2]
	inside.episodesCounted = t.episodesCounted(ledger.Week(s.l.Day(o.Start)))
	// Another of its kind on one of its days is counted with it.
	all := d.occs(team)[o.M.Kind]
	for _, p := range all {
		if (p.M.ID != o.M.ID || !p.Start.Equal(o.Start)) && s.l.Day(p.Start) <= s.l.Day(o.End) && s.l.Day(p.End) >= s.l.Day(o.Start) {
			shared = true
		}
	}
	// Before: the four whole weeks before its first, outside its kind.
	first := ledger.Week(s.l.Day(o.Start))
	beRules := map[int64][3]int{}
	judged = 0
	ep = [3]int{}
	for w := first - 7*markedBefore; w < first; w += 7 {
		for id, x := range t.by[w] {
			if !mine(id) {
				continue
			}
			m := d.byWeek[w][id][o.M.Kind]
			n, white := x.Firings-m.Firings, x.White-m.White
			c := beRules[id]
			beRules[id] = [3]int{c[0] + n, c[1] + white, c[2] + x.Refired - m.Refired}
			// Outside its kind: the rule's firings judged, less those
			// of the kind.
			u := t.unjudged(w, id)
			judged += n - (u.Firings - u.White - d.unjudged[w][id][o.M.Kind])
			// And its episodes, by their first firings' marks.
			en := x.Episodes - m.Episodes
			ep[0], ep[1] = ep[0]+en, ep[1]+x.EpisodesWhite-m.EpisodesWhite
			ep[2] += en - (u.Episodes - u.EpisodesWhite - d.unjudgedEp[w][id][o.M.Kind])
		}
	}
	var beWeeks []int64
	for w := first - 7*markedBefore; w < first; w += 7 {
		beWeeks = append(beWeeks, w)
	}
	before = markedTotals(beRules, judged, d.noisyIn(t, beWeeks))
	before.Episodes, before.EpisodesCaught, before.episodesJudged = ep[0], ep[1], ep[2]
	before.episodesCounted = t.episodesCounted(first - 7*markedBefore)
	// The incidents: those during it, and those of the weeks before
	// during none of its kind.
	bFrom, bTo := s.l.Midnight(first-7*markedBefore), s.l.Midnight(first)
	for w := first - 7*markedBefore; w <= ledger.Week(s.l.Day(o.End)); w += 7 {
		for _, in := range d.incs[w] {
			if team != nil && !own.ownsIncident(*team, in) {
				continue
			}
			switch {
			case d.x.during(in, []markedOcc{o}):
				countIncident(&inside, in, t, w)
			case !in.Start.Before(bFrom) && in.Start.Before(bTo) && !d.x.during(in, all):
				countIncident(&before, in, t, w)
			}
		}
	}
	return inside, before, shared
}

// noisyIn is the test of whether a rule is noisy in a period of weeks: of
// the firings it has in it, judged and that caught something, as they are,
// by what they caught; by what was done about the firings (--noisy-by
// useful), those of the weeks whole, as the days of a marked window carry
// no count of them, as the other pages decide it.
func (d *markedData) noisyIn(t *tallies, weeks []int64) func(id int64, firings, caught int) bool {
	return func(id int64, firings, caught int) bool {
		if t.o.NoisyBy != verdict.NoisyByUseful {
			return verdict.IsNoisy(firings, caught, d.at)
		}
		return t.noisyOver(weeks, id, firings, caught)
	}
}

// markedTotals sums each rule's firings, those that caught something and
// re-fired, of which judged were judged; the noisy are those of judged
// firings enough, and too few caught.
func markedTotals(rules map[int64][3]int, judged int, noisy func(id int64, firings, caught int) bool) markedCount {
	var c markedCount
	for id, r := range rules {
		c.Firings += r[0]
		c.Caught += r[1]
		c.Refired += r[2]
		if noisy(id, r[0], r[1]) {
			c.Noisy++
		}
	}
	c.Precision, c.judged = pct(c.Caught, judged), judged
	return c
}

// countIncident counts an incident in c, by its state in its week.
func countIncident(c *markedCount, in ledger.Incident, t *tallies, w int64) {
	sum := &c.Incidents
	if in.Origin == "impact" {
		sum = &c.Impacts
	}
	sum.Total++
	switch t.state(in, w) {
	case "caught":
		sum.Caught++
		for _, cb := range in.CaughtBy {
			if !t.noisy(w, t.id(cb.Rule)) {
				sum.leads = append(sum.leads, -cb.Delay)
				break
			}
		}
	case "noisy":
		sum.NoisyOnly++
	case "unreplayed":
		sum.Unreplayed++
	default:
		sum.Missed++
	}
}

// finishLeads says each count's median lead.
func finishLeads(lg string, cs ...*markedCount) {
	for _, c := range cs {
		for _, sum := range []*markedIncidents{&c.Incidents, &c.Impacts} {
			if m := medianSeconds(sum.leads); m != nil {
				sum.Lead = leadText(lg, time.Duration(*m)*time.Second)
			}
			sum.leads = nil
		}
	}
}

// talliesOver are the tallies of the weeks from Monday w1 to Monday w2,
// with their record, as the summary reads them.
func (s *Server) talliesOver(ctx context.Context, w1, w2 int64) (*tallies, error) {
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	t := &tallies{by: map[int64]map[int64]ledger.Tally{}, o: o}
	for w := w1; w <= w2; w += 7 {
		t.weeks = append(t.weeks, w)
		t.by[w] = map[int64]ledger.Tally{}
	}
	if err := s.fillTallies(ctx, t, w1, w2); err != nil {
		return nil, err
	}
	if t.rules, err = s.l.RuleTable(ctx); err != nil {
		return nil, err
	}
	return t, s.readRecord(ctx, t)
}

// markedWindowLine is a window as the page lists it.
type markedWindowLine struct {
	ledger.Marked
	Team   string
	Labels string
}

type markedView struct {
	// Kinds are the kinds, each with its occurrences, the latest first.
	Kinds []markedKindView
	Cut   bool
	// Windows are the windows kept with an occurrence in the weeks shown,
	// or ahead.
	Windows []markedWindowLine
	Team    string
	// Draft is the form to keep one.
	Draft markedDraft
	// Has says the ledger keeps any.
	Has bool
	// Add says the form is asked for open (add=1). Empty is what the page
	// says with nothing to list, and EmptyAdd the same with its one action,
	// for those who may add one.
	Add      bool
	Empty    emptyView
	EmptyAdd emptyView
}

type markedKindView struct {
	Kind  string
	Lines []occLine
}

// markedDraft is a marked window's form.
type markedDraft struct {
	ID                                                int64
	Kind, Title, Start, End, Every, On, Until, Labels string
	Team                                              int64
	Pick                                              teamPick
	Kinds                                             []string
	// Back is what the form came back with, when it was sent with a
	// mistake.
	Back formBack
}

func (s *Server) markedPage(r *http.Request) (any, error) {
	ctx := r.Context()
	now := s.now()
	o, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	var team *ledger.Team
	if c := s.pageContext(r); c.Team != "" {
		if t, ok := o.team(c.Team); ok {
			team = &t
		}
	}
	ms, err := s.l.MarkedMeeting(ctx, now.Add(-markedBack), now.Add(markedAhead))
	if err != nil {
		return nil, err
	}
	lines, cut, err := s.markedLines(ctx, ms, now.Add(-markedBack), now.Add(markedAhead), team, lang(r))
	if err != nil {
		return nil, err
	}
	v := markedView{Cut: cut, Team: o.teamName(team)}
	by := map[string][]occLine{}
	for _, l := range lines {
		by[l.Kind] = append(by[l.Kind], l)
	}
	for _, k := range slices.Sorted(maps.Keys(by)) {
		v.Kinds = append(v.Kinds, markedKindView{k, by[k]})
	}
	for _, m := range ms {
		if !applies(m, team) && !(team == nil && m.TeamID < 0) {
			continue
		}
		l := markedWindowLine{Marked: m, Labels: ledger.MarkedText(m)}
		if m.TeamID > 0 {
			l.Team = o.byID[m.TeamID].Name
		}
		v.Windows = append(v.Windows, l)
	}
	slices.SortStableFunc(v.Windows, func(a, b markedWindowLine) int { return b.Start.Compare(a.Start) })
	if v.Has, err = s.l.HasMarked(ctx); err != nil {
		return nil, err
	}
	kinds, err := s.l.MarkedKinds(ctx)
	if err != nil {
		return nil, err
	}
	v.Draft = markedDraft{Pick: s.teamPick(r, o), Kinds: kinds, Back: s.backFor(r, "marked")}
	// A form sent with a mistake comes back open, with what was typed.
	v.Add = r.URL.Query().Get("add") == "1" || v.Draft.Back.On
	v.Empty = emptyView{Kind: "first", Title: "No marked window yet", Text: "Mark a sale, a launch or a campaign: what fires during it is read inside its kind and outside it."}
	if v.Has {
		v.Empty = emptyView{Kind: "done", Title: "No occurrence in the last twelve weeks, or in the next four."}
	}
	v.EmptyAdd = v.Empty
	v.EmptyAdd.Links = []emptyLink{{"Add a marked window", s.pageContext(r).Link("/marked#add", "add", 1)}}
	return v, nil
}

// teamName is a team's name, "" for everyone.
func (o *owners) teamName(t *ledger.Team) string {
	if t == nil {
		return ""
	}
	return t.Name
}

type markedOneView struct {
	ledger.Marked
	Team, Labels, UntilText string
	Lines                   []occLine
	Cut                     bool
	// Incidents are those that started during one of its occurrences.
	Incidents []ledger.Incident
	Draft     markedDraft
	// Edit says the form to change it replaces the top of the page; Danger
	// is where it is deleted.
	Edit   bool
	Danger dangerView
	// Theirs says the marked file or an expression keeps it: changed
	// there.
	Theirs bool
}

func (s *Server) markedOnePage(r *http.Request) (any, error) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, ledger.ErrNotFound
	}
	m, err := s.l.MarkedByID(ctx, id)
	if err != nil {
		return nil, err
	}
	o, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	v := markedOneView{Marked: m, Labels: ledger.MarkedText(m), Theirs: m.Origin == ledger.OriginFile || m.Origin == ledger.OriginExpr}
	if m.TeamID > 0 {
		v.Team = o.byID[m.TeamID].Name
	}
	if !m.Until.IsZero() {
		v.UntilText = m.Until.In(s.cfg.Loc).Format("2006-01-02")
	}
	// Its occurrences, from its start (or the weeks shown) to ahead.
	now := s.now()
	from := now.Add(-markedBack)
	if m.Start.After(from) {
		from = m.Start
	}
	if v.Lines, v.Cut, err = s.markedLines(ctx, []ledger.Marked{m}, from, now.Add(markedAhead), nil, lang(r)); err != nil {
		return nil, err
	}
	if len(v.Lines) > 0 {
		x := &markedSpan{s: s, own: o, ms: []ledger.Marked{m}}
		first := v.Lines[len(v.Lines)-1].Start
		incs, err := s.l.Incidents(ctx, first, v.Lines[0].End.Add(time.Second), false)
		if err != nil {
			return nil, err
		}
		var os []markedOcc
		for _, l := range v.Lines {
			os = append(os, l.markedOcc)
		}
		for _, in := range incs {
			if x.during(in, os) {
				v.Incidents = append(v.Incidents, in)
			}
		}
	}
	kinds, err := s.l.MarkedKinds(ctx)
	if err != nil {
		return nil, err
	}
	v.Draft = markedDraftOf(m, s.cfg.Loc, s.teamPick(r, o), kinds)
	v.Draft.Back = s.backFor(r, "marked")
	v.Edit = r.URL.Query().Get("edit") == "1"
	v.Danger = dangerView{Title: "Delete this marked window", Action: s.pageContext(r).Link(fmt.Sprintf("/marked/%d/delete", id)), Button: "Delete this marked window",
		Ack: "I want to delete this marked window", Back: s.backFor(r, "delete"),
		Facts: []string{tr(lang(r), "The window is deleted; what was read inside its kind is read again without it.")}}
	return v, nil
}

// markedFail is the page a marked window's form comes back as.
func (s *Server) markedFail(id int64) formPage {
	fp := formPage{name: "marked", view: s.markedPage, path: "/marked", form: "marked", anchor: "#add", labels: markedLabelsOf, rules: markedRules}
	if id != 0 {
		fp.name, fp.view, fp.path, fp.anchor = "markedone", s.markedOnePage, fmt.Sprintf("/marked/%d?edit=1", id), "#edit"
		fp.pathID = strconv.FormatInt(id, 10)
	}
	return fp
}

var markedLabelsOf = map[string]string{"kind": "Kind", "title": "Title", "start": "Start", "end": "End", "every": "Repeats",
	"on": "On (every month: 15, last, first sat; by cron: 0 2 * * 6)", "until": "Until (when it repeats; for good when empty)", "team": "Team",
	"labels": "Of what it is about (all when empty)", "ack": "Confirm"}

var markedRules = []fieldRule{{"a kind of marked window", "kind"}, {"isn't a kind of marked window", "kind"}, {"kinds of marked window at most", "kind"},
	{"needs a title", "title"}, {"title is one line", "title"}, {"a title is", "title"}, {"needs a start", "end"}, {"lasts 31 days", "end"}, {"times are from 1970", "start"},
	{"no later than a year", "start"}, {"label", "labels"}, {"no such team", "team"}, {"repeats every day", "every"}, {"shorter than how often", "end"},
	{"repeats until", "until"}, {"schedule is 100", "on"}, {"starts at a time its schedule", "start"}, {"kinds of marked window", "kind"}}

// markedDraftOf is a window's form, as kept.
func markedDraftOf(m ledger.Marked, loc *time.Location, pick teamPick, kinds []string) markedDraft {
	d := markedDraft{ID: m.ID, Kind: m.Kind, Title: m.Title, Every: m.Every, On: m.On, Team: m.TeamID, Pick: pick, Kinds: kinds}
	if len(m.Labels) > 0 {
		var ls []string
		for _, k := range slices.Sorted(maps.Keys(m.Labels)) {
			ls = append(ls, k+"="+m.Labels[k])
		}
		d.Labels = strings.Join(ls, " ")
	}
	if !m.Start.IsZero() {
		d.Start, d.End = m.Start.In(loc).Format("2006-01-02T15:04"), m.End.In(loc).Format("2006-01-02T15:04")
	}
	if !m.Until.IsZero() {
		d.Until = m.Until.In(loc).Format("2006-01-02")
	}
	return d
}

// markedLabels reads a marked window's labels from a form: service=search,
// one value each.
func markedLabels(v string) (map[string]string, error) {
	ls, err := parseLabels(v)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	for k, vs := range ls {
		if len(vs) > 1 {
			return nil, bad("labels %q: a marked window's label has one value", v)
		}
		if out == nil {
			out = map[string]string{}
		}
		out[k] = vs[0]
	}
	return out, nil
}

func (s *Server) postMarked(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	fp := s.markedFail(formInt(r, "id"))
	m, errs := s.markedForm(r)
	if len(errs) > 0 {
		s.formFail(w, r, fp, errs...)
		return
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PutMarked(r.Context(), m, s.user(r), o)
	s.poke() // to carry on marking what is left
	if err != nil {
		s.formFail(w, r, fp, fieldErr{Err: err})
		return
	}
	saved := "marked-added"
	if m.ID != 0 {
		saved = "marked"
	}
	s.wrote(w, r, fmt.Sprintf("/marked/%d", id), saved, 0)
}

// markedForm is the window a form sends, and what is wrong in it.
func (s *Server) markedForm(r *http.Request) (ledger.Marked, []fieldErr) {
	var errs []fieldErr
	start, err := s.parseTime(r.PostFormValue("start"))
	if err != nil {
		errs = append(errs, fieldErr{"start", err})
	}
	end, err := s.parseTime(r.PostFormValue("end"))
	if err != nil {
		errs = append(errs, fieldErr{"end", err})
	}
	labels, err := markedLabels(r.PostFormValue("labels"))
	if err != nil {
		errs = append(errs, fieldErr{"labels", err})
	}
	m := ledger.Marked{ID: formInt(r, "id"), Kind: strings.TrimSpace(r.PostFormValue("kind")), Title: r.PostFormValue("title"), Start: start, End: end,
		Every: r.PostFormValue("every"), On: r.PostFormValue("on"), TeamID: formInt(r, "team"), Labels: labels}
	if v := r.PostFormValue("until"); v != "" {
		day, err := dateDay(v)
		if err != nil {
			errs = append(errs, fieldBad("until", "until %q: want a date like 2026-12-31", v))
		} else {
			m.Until = s.l.Midnight(day)
		}
	}
	return m, errs
}

func (s *Server) deleteMarked(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		s.formFail(w, r, s.markedFail(id).deleting(), errNotAcked)
		return
	}
	o, err := s.options(r.Context())
	if err == nil {
		err = s.l.DeleteMarked(r.Context(), id, s.user(r), o)
		s.poke()
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/marked", "marked-deleted", 0)
}

// apiMarked is GET /api/v1/marked?from=&to=: the marked windows with an
// occurrence meeting the period, 400 days at most, the last seven days by
// default, each with its occurrences in it.
func (s *Server) apiMarked(w http.ResponseWriter, r *http.Request) {
	from, to, err := s.period(r, 400*24*time.Hour)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	ms, err := s.l.MarkedMeeting(r.Context(), from, to)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	out := []markedAPI{}
	for _, m := range ms {
		os, _ := m.Occurrences(from, to, ledger.MarkedKindWeek*60)
		if len(os) == 0 {
			continue
		}
		out = append(out, markedAPI{Marked: markedBeside(m), Occurrences: os})
	}
	writeJSON(w, out)
}

// markedAPI is a marked window as the API gives it: with its occurrences
// in the period asked.
type markedAPI struct {
	ledger.Marked
	Occurrences []ledger.Occurrence `json:"occurrences,omitempty"`
}

func (s *Server) apiMarkedOne(w http.ResponseWriter, r *http.Request) {
	m, err := s.l.MarkedByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, markedBeside(m))
}

func (s *Server) apiPutMarked(w http.ResponseWriter, r *http.Request) {
	var m ledger.Marked
	if err := readJSON(r, &m); err != nil {
		s.oops(w, r, err)
		return
	}
	if err := takeRepeatOn(&m.On, &m.RepeatOn); err != nil {
		s.oops(w, r, err)
		return
	}
	m.ID = 0
	if r.Method == http.MethodPut {
		var err error
		if m.ID, err = putID(r); err != nil {
			s.oops(w, r, err)
			return
		}
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PutMarked(r.Context(), m, s.user(r), o)
	s.poke()
	if err != nil {
		s.oops(w, r, err)
		return
	}
	got, err := s.l.MarkedByID(r.Context(), id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	answer(w, r, fmt.Sprintf("/api/v1/marked/%d", id), markedBeside(got))
}
