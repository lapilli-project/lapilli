package serve

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// weeks is how many weeks the overview and the rules' sparklines show.
const weeks = 12

func noisy(firings, white int, o verdict.Options) bool {
	n, p := o.NoisyFirings, o.NoisyPrecision
	if n == 0 {
		n = verdict.NoisyFirings
	}
	if p == 0 {
		p = verdict.NoisyPrecision
	}
	return firings > 0 && firings >= n && float64(white)/float64(firings) < p
}

// tallies are each rule's stones in each of the last n weeks.
type tallies struct {
	weeks []int64                          // Mondays, the earliest first
	by    map[int64]map[int64]ledger.Tally // week to rule id to stones
	// everyone is by, before only kept one team's rules.
	everyone map[int64]map[int64]ledger.Tally
	rules    map[int64]ledger.RuleRow
	names    map[string]int64 // rule ids by name, made when first needed
	o        verdict.Options
	// firstWeek is the Monday of the week the ledger's first firing fell
	// in; ok false with no firing.
	firstWeek int64
	firstOK   bool
	// to is when the span its weeks are over ends, zero for now; over
	// says its last week is over, a week before this one (talliesTo).
	to   time.Time
	over bool
	// kept says, of each week, whether its record is kept, by rec, of the
	// incidents recs that keep it, read with the tallies; keptAll, by
	// everyone's, before only kept one team's, team. mid is the ledger's
	// Midnight, at when they were read (record.go).
	kept, keptAll map[int64]bool
	recs          []ledger.Incident
	rec           verdict.Record
	team          *ledger.Team
	// keeps is which of the incidents keep the record, nil for all: a
	// team's, by what it owns (keep).
	keeps func(ledger.Incident) bool
	mid   func(int64) time.Time
	at    time.Time
	// parts are the tallies apart by the signals the firings' alerts are
	// tied to (ledger.WeeksBy), as read, nil when by was read summed; jby
	// is by of the firings judged (keep), and jeveryone everyone's, before
	// only kept one team's.
	parts     []ledger.Tally
	jby       map[int64]map[int64]ledger.Tally
	jeveryone map[int64]map[int64]ledger.Tally
	// ub and ueveryone are, of each rule's firings in each week, how many
	// were useful and not useful, as what was done about them and the
	// week's record say (docs/design/responses.md): a firing of unknown use
	// that caught nothing is not useful where its record judges it. Every
	// firing is counted, judged or not, as what was done about it is known
	// without the record.
	ub        map[int64]map[int64]ledger.Tally
	ueveryone map[int64]map[int64]ledger.Tally
	// inputs are what the ledger keeps responses to be found from: with
	// any, what was done about the firings is counted and shown.
	inputs ledger.ResponseInputs
	// epFrom is the Monday from which on the ledger has counted the
	// weeks' episodes, read with the tallies; epSome, that it hasn't
	// counted them all (episodesCounted).
	epFrom int64
	epSome bool
	// recL is rec without the incidents "This was real" wrote, which
	// judge the record as Lapilli would have (docs/design/judging.md,
	// "How reports count them"); rec itself with none.
	recL verdict.Record
	// split are the weeks whose days are judged apart, as the record isn't
	// the same on every day of them (splitDays): their parts are each
	// day's, not the week's.
	split map[int64]bool
	// classes are what judges each day (classOf), worked out once for the
	// record in effect.
	classes map[int64]string
	// cut says its counts are those inside a kind of marked window, or
	// outside it (markedOnly): what isn't counted by kind isn't shown
	// beside them. ub stays the whole weeks', by which --noisy-by useful
	// finds a rule noisy. uncut is by before it, or before only the rules
	// with firings during deploys were kept.
	cut   bool
	uncut map[int64]map[int64]ledger.Tally
}

// shown reports whether what was done about the firings is counted and shown
// (ledger.ResponseInputs.Shown).
func (t *tallies) shown() bool { return !t.cut && t.inputs.Shown(t.o) }

// episodesCounted reports whether the ledger has counted the episodes of
// week w (docs/design/judging.md, item 2): not yet, after an upgrade or a
// change of zone, until its walk from the newest week back gets there.
func (t *tallies) episodesCounted(w int64) bool { return !t.epSome || w >= t.epFrom }

// whole are, of the weeks ws, those the ledger has whole: not the week
// under way, the last t has, nor the one its first firing fell in, which
// it holds only part of. What "weeks with a re-fire" are counted of,
// everywhere (docs/design/noc.md).
func (t *tallies) whole(ws []int64) []int64 {
	var out []int64
	for _, w := range ws {
		if t.firstOK && w > t.firstWeek && (w < t.weeks[len(t.weeks)-1] || t.over) {
			out = append(out, w)
		}
	}
	return out
}

// refireWeeks are, of the whole weeks among ws, how many had a firing of
// the rules in that re-fired, of how many.
func (t *tallies) refireWeeks(ws []int64, in func(id int64) bool) (with, of int) {
	for _, w := range t.whole(ws) {
		of++
		for id, x := range t.by[w] {
			if x.Refired > 0 && in(id) {
				with++
				break
			}
		}
	}
	return with, of
}

func (s *Server) tallies(ctx context.Context, n int) (*tallies, error) {
	return s.talliesTo(ctx, n, ledger.Week(s.l.Day(s.now())))
}

// talliesTo are the tallies of the n weeks to the week starting last: when
// it is over, a week before this one, they are over the span to its end.
func (s *Server) talliesTo(ctx context.Context, n int, last int64) (*tallies, error) {
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	now := last
	t := &tallies{by: map[int64]map[int64]ledger.Tally{}, o: o}
	if last < ledger.Week(s.l.Day(s.now())) {
		t.to, t.over = s.l.Midnight(last+7), true
	}
	for i := n - 1; i >= 0; i-- {
		w := now - int64(7*i)
		t.weeks = append(t.weeks, w)
		t.by[w] = map[int64]ledger.Tally{}
	}
	if err := s.fillTallies(ctx, t, t.weeks[0], now); err != nil {
		return nil, err
	}
	if t.rules, err = s.l.RuleTableBy(ctx, s.cfg.Options.SeverityLabels); err != nil {
		return nil, err
	}
	first, _, err := s.l.Bounds(ctx)
	if err != nil {
		return nil, err
	}
	if !first.IsZero() {
		t.firstWeek, t.firstOK = ledger.Week(s.l.Day(first)), true
	}
	return t, s.readRecord(ctx, t)
}

// until is when the span t's weeks are over ends: its end, or now.
func (t *tallies) until(now time.Time) time.Time {
	if t.over {
		return t.to
	}
	return now
}

// last is 1 when t's last week is over, and is the last whole week; 0
// when it is under way, and the last whole week the one before.
func (t *tallies) last() int {
	if t.over {
		return 1
	}
	return 0
}

// id is a rule's id, by its name.
func (t *tallies) id(name string) int64 {
	if t.names == nil {
		t.names = map[string]int64{}
		for id, r := range t.rules {
			t.names[r.Name] = id
		}
	}
	return t.names[name]
}

// noisy reports whether a rule was noisy in a week: never in a week whose
// record isn't kept.
func (t *tallies) noisy(week, rule int64) bool {
	if t.o.NoisyBy == verdict.NoisyByUseful {
		u := t.ub[week][rule]
		return noisy(u.Useful+u.NotUseful, u.Useful, t.o)
	}
	x := t.judged(week, rule)
	return noisy(x.Firings, x.White, t.o)
}

// noisyOver reports whether a rule was noisy over weeks together, by the test
// every surface asks (verdict.RuleNoisy): of the firings judged and those
// that caught something, summed over them, or, by what was done about them,
// the useful and not useful.
func (t *tallies) noisyOver(weeks []int64, id int64, judged, white int) bool {
	var c *verdict.RuleResponses
	if t.o.NoisyBy == verdict.NoisyByUseful {
		c = &verdict.RuleResponses{}
		for _, w := range weeks {
			u := t.ub[w][id]
			c.Useful += u.Useful
			c.NotUseful += u.NotUseful
		}
	}
	return verdict.RuleNoisy(t.o, noisyAt(t.o), judged, white, c)
}

// noisyAll reports whether a rule was noisy in a week, as everyone's rules
// were tallied, before only kept one team's: one of another team's, which
// the tallies of a team's alone don't have, too.
func (t *tallies) noisyAll(week, rule int64) bool {
	if t.everyone == nil {
		return t.noisy(week, rule)
	}
	if t.o.NoisyBy == verdict.NoisyByUseful {
		u := t.ueveryone[week][rule]
		return noisy(u.Useful+u.NotUseful, u.Useful, t.o)
	}
	x := t.jeveryone[week][rule]
	return noisy(x.Firings, x.White, t.o)
}

// stateAll is state, judged against everyone's rules: as the incidents
// page judges them, with a team picked or not.
func (t *tallies) stateAll(in ledger.Incident, week int64) string {
	if in.Unreplayed {
		return "unreplayed"
	}
	if len(in.CaughtBy) == 0 {
		return "missed"
	}
	for _, c := range in.CaughtBy {
		if !t.noisyAll(week, t.id(c.Rule)) {
			return "caught"
		}
	}
	return "noisy"
}

// state is whether an incident was caught, caught only by rules noisy that
// week, missed, or before what was replayed ("unreplayed": started before
// the ledger's first replayed time, so not missed).
func (t *tallies) state(in ledger.Incident, week int64) string {
	if in.Unreplayed {
		return "unreplayed"
	}
	if len(in.CaughtBy) == 0 {
		return "missed"
	}
	for _, c := range in.CaughtBy {
		if !t.noisy(week, t.id(c.Rule)) {
			return "caught"
		}
	}
	return "noisy"
}

type spark struct {
	X, WhiteY, WhiteH, BlackY, BlackH float64
	UnjudgedY, UnjudgedH              float64
	Title                             string
	// white, black and unjudged are the week's stones, black those judged,
	// for drawing it on the rules list's own scale (trendOf).
	white, black, unjudged int
}

// sparkOf is rule id's stones by week, over t's weeks, as its spark draws
// and says them: what caught something, what caught nothing, judged, and,
// apart, what was counted, not judged, as its numbers count them
// (tallies.unjudged).
func (s *Server) sparkOf(l string, t *tallies, id int64) []spark {
	most := 1
	for _, w := range t.weeks {
		most = max(most, t.by[w][id].Firings)
	}
	out := make([]spark, 0, len(t.weeks))
	for i, w := range t.weeks {
		x := t.by[w][id]
		u := t.unjudged(w, id)
		un := u.Firings - u.White
		const h = 18.0
		wh, bh, uh := h*float64(x.White)/float64(most), h*float64(x.Black()-un)/float64(most), h*float64(un)/float64(most)
		title := tr(l, "%s: %d caught something, %d caught nothing", s.l.Midnight(w).In(s.cfg.Loc).Format("01-02"), x.White, x.Black()-un)
		if un > 0 {
			title += ", " + tr(l, "%d not judged", un)
		}
		out = append(out, spark{X: float64(i) * 6, WhiteY: h - wh, WhiteH: wh, BlackY: h - wh - bh, BlackH: bh,
			UnjudgedY: h - wh - bh - uh, UnjudgedH: uh, Title: title, white: x.White, black: x.Black() - un, unjudged: un})
	}
	return out
}

type ruleLine struct {
	// Responses is what was done about its firings over the weeks shown,
	// counted as the report counts them, with Actionable its useful firings
	// over those useful or not (docs/design/responses.md); nil until pages,
	// changes or deploys are kept.
	Responses                              *verdict.RuleResponses
	Name, Severity, Group                  string
	Team, Status                           string // from teams and the rule's note
	Firings, White, Black, Refired, Streak int
	// WhiteDepends are of its White firings those white only by the service
	// graph (--depends): no labels or link caught anything.
	WhiteDepends int
	Excused      int
	Precision    string
	Noisy        bool
	// NoRecord says it fired over weeks whose record isn't kept: its
	// precision isn't known, and it isn't noisy; Unrecorded, that it fired
	// as often as a noisy rule fires, with no record to judge it by.
	NoRecord, Unrecorded bool
	// NoRecordSignal says its entry ties it only to signals that keep no
	// record (record: false): reading those never judges its firings, only
	// an incident written down or a window of them in the two weeks before.
	NoRecordSignal bool
	// NoisyFirings and NoisyShare are the bar for noisy in effect: that
	// many judged firings or more, with under that share caught
	// (verdict.NoisyAt, as --noisy-firings and --noisy-precision say it).
	NoisyFirings int
	NoisyShare   string
	// Unjudged are its firings in weeks with no record: in Firings and
	// Black, and in no precision (deploysUnjudged, of those during deploys).
	Unjudged        int
	deploysUnjudged int
	// BlackJudged are, of Black, those judged (Nothing), and PrecisionRatio
	// is Precision as a number from 0 to 1 (nil when it is "–"): given by
	// the API alone.
	BlackJudged    *int     `json:",omitempty"`
	PrecisionRatio *float64 `json:",omitempty"`
	// PrecisionInterval is the range PrecisionRatio could be in, 95%, from
	// how many firings were judged: low and high, 0 to 1. The API alone
	// gives it, where PrecisionRatio is given.
	PrecisionInterval *verdict.Interval `json:",omitempty"`
	// Unrecord is what the last digest said its firings were, of a week
	// with no record: in place of a suggestion. FiredOn, that most of them
	// came from what another team owns than the one its alerts go to.
	Unrecord                *unrecordedView
	FiredOn                 *firedOnView
	Spark                   []spark
	Suggestion, Unsupported string
	// KeepSuggestion is the keep_firing_for the last digest would suggest,
	// beside Suggestion, the longer for: a rule may have both.
	KeepSuggestion string
	// Longer and Held are the two as the digest worked them out, for the
	// cards that draw them.
	Longer, Held *verdict.Suggestion `json:"-"`
	// Source is where a rule's firings were recorded before they were
	// copied in: one not replayed.
	Source string
	// What the rule adds to the others, over the weeks shown: see
	// verdict.Credit.
	Incidents, First, Alone int
	Spare                   bool
	// SomeRules says only some rules are judged (--rule), so what one adds to
	// the others can't be said.
	SomeRules bool
	// AsleepBlack and OffHoursBlack are the firings that caught nothing while
	// people slept, and off hours, over the weeks shown.
	AsleepBlack, OffHoursBlack int
	// What its notifications came to, over the weeks shown.
	pagedLine
	// Differs says its replay has differed from what really fired over the
	// last week (docs/design/fidelity.md).
	Differs bool
	// Content is how many problems what it says has, by kind
	// (docs/design/content.md).
	Content contentCount
	// Proposed says a change to it is proposed and not yet finished with.
	Proposed bool
	// RefiredShare is the share of its firings that re-fired, and
	// RefiredWeeks how many of the whole weeks among those shown, RefiredOf,
	// had one (tallies.whole).
	RefiredShare            string
	RefiredWeeks, RefiredOf int
	// Deploys are its firings that came during a deploy, DeploysCaught
	// those of them that caught something, and Without its precision
	// leaving them out.
	Deploys, DeploysCaught int
	Without                string
	// Episodes are its firings counted as episodes over the weeks shown
	// (docs/design/judging.md, item 2): EpisodesWhite those with a white
	// firing, EpisodesUnjudged those not judged, EpisodesPrecision their
	// precision, NoisyEpisodes whether it is noisy by them, by the same
	// thresholds, which decides nothing; EpisodesCounted, that the ledger
	// has counted the episodes of every week shown.
	Episodes, EpisodesWhite, EpisodesUnjudged int
	EpisodesPrecision                         string
	NoisyEpisodes, EpisodesCounted            bool
	// People's verdicts on its firings over the weeks shown
	// (docs/design/judging.md, item 3): Unrelated, those white as Lapilli
	// judged them that a person said were unrelated; ActionYes and
	// ActionNo, the answers to needed action; Real, those white only by
	// what "This was real" wrote; PrecisionByLapilli, its precision as
	// Lapilli's own judging would have it, "" when people's word didn't
	// move it. NotJudged says its rule entry judges it by nothing
	// (judged: false), and NotJudgedEntry which entry, from 1.
	Unrelated, ActionYes, ActionNo, Real int
	PrecisionByLapilli                   string
	// byLapilli are the counts of PrecisionByLapilli, white of judged, for the
	// API, which says it in whole percents.
	byLapilli      [2]int
	NotJudged      bool
	NotJudgedEntry int
	// Late are, of its firings that caught nothing over the weeks shown,
	// those that came after an incident they agree with was over, its
	// condition having held in it: its alert, too late (ledger.LateOf).
	// LateCut says more firings came near the ends of incidents than one
	// read looks at: Late may be fewer than they are.
	Late    int
	LateCut bool
	// WhiteOwnMetric are, of its White firings over the weeks shown, those
	// judged only by an impact signal that reads a metric it reads too
	// (docs/design/ownmetric.md), and OwnMetric the names of those metrics,
	// sorted: given by a rule's own page, the API and MCP's rule, not by the
	// page of the rules.
	WhiteOwnMetric int      `json:",omitempty"`
	OwnMetric      []string `json:",omitempty"`
	// StillFiring, of a rule with alerts on --long-firing or longer at the
	// ledger's last run, judged or not, is how many of them are and the
	// one on longest (docs/design/longfirings.md); nil for none.
	StillFiring *stillFiring `json:",omitempty"`
}

// NoisyApart reports whether it is noisy by its firings and not by its
// episodes, or by its episodes and not its firings: what its page says.
func (l ruleLine) NoisyApart() bool { return l.EpisodesCounted && l.Noisy != l.NoisyEpisodes }

// Nothing are, of Black, those judged: black stones, not Unjudged.
func (l ruleLine) Nothing() int { return l.Black - l.Unjudged }

// pct is a share as a page shows it: "–" for none.
func pct(n, of int) string {
	if of == 0 {
		return "–"
	}
	return pctAt(n, of, 0)
}

// plainPct is a share as the REST API has always written it: the whole
// percent, with no "<1%" nor ">99%", which are a page's words.
func plainPct(n, of int) string {
	if of == 0 {
		return "–"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(n)/float64(of))
}

// hoursCache keeps when each rule's firings came, week by week and by each
// of the hours rules are counted by, each week as read at a generation of
// the ledger: it stands until the ledger says that week's firings changed.
type hoursCache struct {
	sync.Mutex
	by map[hoursAt]hoursWeek
}

// hoursAt is a week, and the key of the hours it was counted by.
type hoursAt struct {
	week  int64
	hours string
	rules string // of these rules only, when not every rule's
	days  bool   // counted by day (daysHours), not by week
}

type hoursWeek struct {
	gen int64
	by  map[int64]ledger.HourTally // by rule id
	// byDay is the same by day, then rule id, of a week counted by day.
	byDay map[int64]map[int64]ledger.HourTally
}

// byHours is when each rule's firings came in each of the weeks t has, by
// the hours of the rule's team, or the server's: by week, then rule id. It
// is nil without hours to count by. A run changes the last week or two, so
// only those are counted again.
func (s *Server) byHours(ctx context.Context, t *tallies) (map[int64]map[int64]ledger.HourTally, error) {
	own, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	sc := own.schedules(t.o.Hours)
	if sc.none() {
		return nil, nil
	}
	// The hours the rules go by, each counted once however many go by it:
	// the server's a stretch of hours at a time for every rule, a team's by
	// reading the firings of its rules that fired that week, so that many
	// teams' hours cost no more than reading the firings once.
	server := ""
	if sc.server != nil {
		server = ledger.HoursKey(sc.server)
	}
	hours := map[string]*verdict.Hours{}
	keys := make(map[int64]string, len(t.rules))
	for id, r := range t.rules {
		if h := sc.of(r.Name); h != nil {
			k := ledger.HoursKey(h)
			hours[k], keys[id] = h, k
		}
	}
	out := make(map[int64]map[int64]ledger.HourTally, len(t.weeks))
	for _, w := range t.weeks {
		fired := map[string][]int64{}
		for id := range t.by[w] {
			if k, ok := keys[id]; ok {
				fired[k] = append(fired[k], id)
			}
		}
		mixed := map[int64]ledger.HourTally{}
		for k, ids := range fired {
			var by map[int64]ledger.HourTally
			var err error
			if k != server {
				slices.Sort(ids)
			}
			switch {
			case t.split[w] && !t.o.Signals.Named():
				// A week judged by day: the days judged only, as the
				// firings that caught nothing on the others are counted,
				// not judged, and woke no one for nothing.
				by, err = s.judgedHours(ctx, t, w, k, hours[k], map[bool][]int64{true: nil, false: ids}[k == server])
			case k == server:
				by, err = s.weekHours(ctx, w, k, hours[k], nil)
			default:
				by, err = s.weekHours(ctx, w, k, hours[k], ids)
			}
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				if x, ok := by[id]; ok {
					mixed[id] = x
				}
			}
		}
		out[w] = mixed
	}
	s.hours.Lock()
	for at := range s.hours.by {
		if at.week < t.weeks[0]-7*weeks || hours[at.hours] == nil {
			delete(s.hours.by, at) // long gone from every page, or no rule's hours now
		}
	}
	s.hours.Unlock()
	return out, nil
}

// judgedHours is when each rule's firings came on the days of week w the
// record is kept of, by hours h whose key is k: of every rule, or of the
// rules ids only. The week's days are read once, as weekHours reads the
// week, and the days judged summed.
func (s *Server) judgedHours(ctx context.Context, t *tallies, w int64, k string, h *verdict.Hours, ids []int64) (map[int64]ledger.HourTally, error) {
	at := hoursAt{week: w, hours: k, days: true}
	if ids != nil {
		at.rules = fmt.Sprint(ids)
	}
	s.hours.Lock()
	c, ok := s.hours.by[at]
	s.hours.Unlock()
	if !ok || c.gen < s.l.Changed(w) {
		gen := s.l.Gen()
		by, err := s.l.ByHoursDays(ctx, w, w+7, h, ids)
		if err != nil {
			return nil, err
		}
		c = hoursWeek{gen: gen, byDay: by}
		s.hours.Lock()
		if s.hours.by == nil {
			s.hours.by = map[hoursAt]hoursWeek{}
		}
		s.hours.by[at] = c
		s.hours.Unlock()
	}
	sum := map[int64]ledger.HourTally{}
	for d := w; d < w+7; d++ {
		if a, b := t.unit(d); !t.rec.Kept(a, b) {
			continue
		}
		for id, x := range c.byDay[d] {
			y := sum[id]
			y.OffHours, y.OffHoursBlack, y.Asleep, y.AsleepBlack = y.OffHours+x.OffHours, y.OffHoursBlack+x.OffHoursBlack, y.Asleep+x.Asleep, y.AsleepBlack+x.AsleepBlack
			sum[id] = y
		}
	}
	return sum, nil
}

// weekHours is when each rule's firings came in a week, by hours h whose key
// is k, kept until the ledger says the week's firings changed: of every rule,
// or of the rules ids only.
func (s *Server) weekHours(ctx context.Context, w int64, k string, h *verdict.Hours, ids []int64) (map[int64]ledger.HourTally, error) {
	at := hoursAt{week: w, hours: k}
	if ids != nil {
		at.rules = fmt.Sprint(ids)
	}
	s.hours.Lock()
	c, ok := s.hours.by[at]
	s.hours.Unlock()
	if ok && c.gen >= s.l.Changed(w) {
		return c.by, nil
	}
	gen := s.l.Gen()
	var by map[int64]map[int64]ledger.HourTally
	var err error
	if ids == nil {
		by, err = s.l.ByHours(ctx, w, w+7, h)
	} else {
		by, err = s.l.ByHoursOf(ctx, w, w+7, h, ids)
	}
	if err != nil {
		return nil, err
	}
	s.hours.Lock()
	if s.hours.by == nil {
		s.hours.by = map[hoursAt]hoursWeek{}
	}
	for old := range s.hours.by {
		if old.week == w && old.hours == k && old.rules != "" && old != at {
			delete(s.hours.by, old) // the rules that fired that week, before more did
		}
	}
	s.hours.by[at] = hoursWeek{gen: gen, by: by[w]}
	s.hours.Unlock()
	return by[w], nil
}

// creditCache keeps what each rule adds, worked out once for each version of
// the ledger and each span of weeks: the overview, the rules, every rule's page
// and the digest ask for it.
type creditCache struct {
	sync.Mutex
	gen int64
	by  map[[2]int64]map[string]verdict.RuleResult // the last week and n
}

// credit is what each rule adds to the others over the last n weeks: against
// every rule's catches, whichever team's rules are shown, since another
// team's rule catching an incident as soon is as good.
func (s *Server) credit(ctx context.Context, t *tallies, n int) (map[string]verdict.RuleResult, error) {
	gen, key := s.l.Gen(), [2]int64{t.weeks[len(t.weeks)-1], int64(n)}
	s.creds.Lock()
	if s.creds.gen == gen && s.creds.by[key] != nil {
		out := s.creds.by[key]
		s.creds.Unlock()
		return out, nil
	}
	s.creds.Unlock()
	out, err := s.workCredit(ctx, t, n)
	if err != nil {
		return nil, err
	}
	s.creds.Lock()
	if s.creds.gen != gen || s.creds.by == nil {
		s.creds.gen, s.creds.by = gen, map[[2]int64]map[string]verdict.RuleResult{}
	}
	s.creds.by[key] = out
	s.creds.Unlock()
	return out, nil
}

// addUseful adds a week's useful and not useful firings of a rule to its
// counts.
func addUseful(c *verdict.RuleResponses, u ledger.Tally) *verdict.RuleResponses {
	if c == nil {
		c = &verdict.RuleResponses{}
	}
	c.Useful += u.Useful
	c.NotUseful += u.NotUseful
	return c
}

func (s *Server) workCredit(ctx context.Context, t *tallies, n int) (map[string]verdict.RuleResult, error) {
	by := t.by
	if t.everyone != nil {
		by = t.everyone
	}
	recent := t.weeks[len(t.weeks)-n:]
	sums := map[int64]*verdict.RuleResult{}
	for _, w := range recent {
		for id, x := range by[w] {
			r := sums[id]
			if r == nil {
				row := t.rules[id]
				r = &verdict.RuleResult{Rule: row.Name, Severity: row.Severity, Unsupported: row.Unsupported}
				sums[id] = r
			}
			r.Firings += x.Firings
			r.White += x.White
			r.WhiteByDependency += x.WhiteDepends
			u := t.unjudgedAll(w, id)
			r.Unjudged += u.Firings - u.White
			if t.o.NoisyBy == verdict.NoisyByUseful {
				ue := t.ub
				if t.ueveryone != nil {
					ue = t.ueveryone
				}
				r.Responses = addUseful(r.Responses, ue[w][id])
			}
		}
	}
	rs := make([]verdict.RuleResult, 0, len(sums))
	noisyRule := make(map[string]bool, len(sums))
	at := noisyAt(t.o)
	for _, r := range sums {
		r.Noisy = verdict.RuleNoisy(t.o, at, r.Firings-r.Unjudged, r.White, r.Responses)
		r.Responses = nil // only what noisy needed
		noisyRule[r.Rule] = r.Noisy
		rs = append(rs, *r)
	}
	incs, err := s.l.Incidents(ctx, s.l.Midnight(recent[0]), t.until(s.now()), false)
	if err != nil {
		return nil, err
	}
	results := make([]verdict.IncidentResult, len(incs))
	for i, in := range incs {
		for j := range in.CaughtBy {
			in.CaughtBy[j].Noisy = noisyRule[in.CaughtBy[j].Rule]
		}
		results[i] = verdict.IncidentResult{Incident: in.Incident, CaughtBy: in.CaughtBy}
	}
	// What can still fire is what the rules in effect now hold, and every
	// recorded rule: its source may send more.
	var inEffect func(string) bool
	if latest, ok, err := s.l.Latest(ctx); err != nil {
		return nil, err
	} else if ok {
		names := make(map[string]bool, len(latest.Names))
		for _, name := range latest.Names {
			names[name] = true
		}
		for _, r := range t.rules {
			if r.Source != "" {
				names[r.Name] = true
			}
		}
		inEffect = func(rule string) bool { return names[rule] }
	}
	rep := verdict.Report{Rules: rs, Incidents: results, SomeRules: t.o.SomeRules}
	rep.Credit(inEffect, t.o.SeverityOrder)
	out := make(map[string]verdict.RuleResult, len(rs))
	for _, r := range rs {
		out[r.Rule] = r
	}
	return out, nil
}

// ruleLines are each rule's stones over the last n weeks, the noisiest
// first, and the rules that never fired.
func (s *Server) ruleLines(ctx context.Context, l string, t *tallies, n int) ([]ruleLine, []string, error) {
	reader := l // l is each rule's line below
	sugg, err := s.suggestions(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	keeps, err := s.keepSuggestions(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	unrec, unrecWeek, err := s.unrecordedWeek(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	on, onWeek, err := s.firedOnWeek(ctx)
	if err != nil {
		return nil, nil, err
	}
	sum := map[int64]*ruleLine{}
	recent := t.weeks[len(t.weeks)-n:]
	counted := t.episodesCounted(recent[0])
	// As Lapilli's own judging would have them, by the parts the record
	// judges: each rule's caught and judged.
	type byLapilli struct{ white, judged int }
	lapilli := map[int64]*byLapilli{}
	for _, x := range t.parts {
		if x.At < recent[0] || x.At > recent[len(recent)-1] {
			continue
		}
		_, white, judged := t.byLapilli(x)
		b := lapilli[x.Rule]
		if b == nil {
			b = &byLapilli{}
			lapilli[x.Rule] = b
		}
		b.white += min(white, judged)
		b.judged += judged
	}
	for _, w := range recent {
		for id, x := range t.by[w] {
			l := sum[id]
			if l == nil {
				r := t.rules[id]
				l = &ruleLine{Name: r.Name, Severity: r.Severity, Group: r.Group, Unsupported: r.Unsupported, Source: r.Source}
				sum[id] = l
			}
			l.Firings += x.Firings
			l.White += x.White
			l.WhiteDepends += x.WhiteDepends
			l.Refired += x.Refired
			l.Excused += x.Excused
			l.Deploys += x.Deploy
			l.DeploysCaught += x.DeployWhite
			// Firings with no record: counted, not judged.
			u := t.unjudged(w, id)
			l.Unjudged += u.Firings - u.White
			l.deploysUnjudged += u.Deploy - u.DeployWhite
			l.Episodes += x.Episodes
			l.EpisodesWhite += x.EpisodesWhite
			l.EpisodesUnjudged += u.Episodes - u.EpisodesWhite
			l.Unrelated += x.Unrelated
			l.Real += x.RealWhite
			l.ActionYes += x.ActionYes
			l.ActionNo += x.ActionNo
			if t.shown() {
				c := l.Responses
				if c == nil {
					c = &verdict.RuleResponses{}
					l.Responses = c
				}
				c.Changed += x.RespChanged
				c.Routine += x.RespRoutine
				c.Acknowledged += x.RespAcknowledged
				c.Unanswered += x.RespUnanswered
				c.None += x.Firings - x.RespChanged - x.RespRoutine - x.RespAcknowledged - x.RespUnanswered
				u, nu := t.usefulOf(w, id)
				c.Useful += u
				c.NotUseful += nu
			}
		}
	}
	credit, err := s.credit(ctx, t, n)
	if err != nil {
		return nil, nil, err
	}
	// Those of its black firings that came after an incident was over,
	// over the weeks shown: to the end of the last, which holds nothing
	// past now.
	// Neither they nor the hours are counted by kind of marked window.
	var late ledger.Late
	var hours map[int64]map[int64]ledger.HourTally
	if !t.cut {
		if late, err = s.lateOf(ctx, s.l.Midnight(recent[0]), s.l.Midnight(recent[len(recent)-1]+7), t.o); err != nil {
			return nil, nil, err
		}
		if hours, err = s.byHours(ctx, t); err != nil {
			return nil, nil, err
		}
	}
	for _, w := range recent {
		for id, x := range hours[w] {
			if l := sum[id]; l != nil {
				l.AsleepBlack += x.AsleepBlack
				l.OffHoursBlack += x.OffHoursBlack
			}
		}
	}
	var out []ruleLine
	at := noisyAt(t.o)
	for id, l := range sum {
		c := credit[l.Name]
		l.Incidents, l.First, l.Alone, l.Spare, l.SomeRules = c.Incidents, c.First, c.Alone, c.Spare, t.o.SomeRules
		l.Late, l.LateCut = late.Rules[l.Name], late.Cut
		l.Black = l.Firings - l.White
		judged := l.Firings - l.Unjudged
		if c := l.Responses; c != nil {
			if n := c.Useful + c.NotUseful; n > 0 {
				p := float64(c.Useful) / float64(n)
				c.Actionable = &p
			}
		}
		// By what was done about its firings, a rule with no record may be
		// noisy too.
		l.Noisy = t.noisyOver(recent, id, judged, l.White)
		l.NoisyFirings, l.NoisyShare = at.Firings, percentOf(at.Precision)
		l.NoRecord = l.Firings > 0 && judged == 0
		l.Unrecorded = !l.Noisy && l.Unjudged >= at.Firings
		l.Precision = pctAt(l.White, judged, at.Precision)
		l.RefiredShare = pct(l.Refired, l.Firings)
		// refireWeeks for this rule alone, a week at a time rather than
		// every rule's each week: two thousand rules cost what forty do.
		for _, w := range t.whole(recent) {
			l.RefiredOf++
			if t.by[w][id].Refired > 0 {
				l.RefiredWeeks++
			}
		}
		l.Without = pct(l.White-l.DeploysCaught, judged-(l.Deploys-l.deploysUnjudged))
		if l.Unrelated+l.Real > 0 {
			if b := lapilli[id]; b != nil {
				l.PrecisionByLapilli = pct(b.white, b.judged)
				l.byLapilli = [2]int{b.white, b.judged}
			}
		}
		l.NoRecordSignal = l.Unjudged > 0 && t.o.Signals.KeepsNoRecordOnly(l.Name)
		if l.NotJudged = t.o.NotJudged(l.Name); l.NotJudged {
			l.NotJudgedEntry = notJudgedEntry(t.o, l.Name)
		}
		// Its episodes beside its firings, once counted: noisy by them
		// is shown, and decides nothing.
		if l.EpisodesCounted = counted; counted {
			ej := l.Episodes - l.EpisodesUnjudged
			l.EpisodesPrecision = pct(l.EpisodesWhite, ej)
			l.NoisyEpisodes = verdict.IsNoisy(ej, l.EpisodesWhite, at)
		} else {
			l.Episodes, l.EpisodesWhite, l.EpisodesUnjudged = 0, 0, 0
		}
		// Weeks running it has been noisy, up to the last whole week.
		for i := len(t.weeks) - 2 + t.last(); i >= 0 && t.noisy(t.weeks[i], id); i-- {
			l.Streak++
		}
		l.Spark = s.sparkOf(reader, t, id)
		if x, ok := sugg[l.Name]; ok {
			l.Suggestion, l.Longer = suggestText(reader, x), &x
		}
		if x, ok := keeps[l.Name]; ok {
			l.KeepSuggestion, l.Held = keepText(reader, x), &x
		}
		if u, ok := unrec[l.Name]; ok && l.Unjudged > 0 {
			l.Unrecord = unrecordedViewOf(u, unrecWeek)
		}
		if x, ok := on[l.Name]; ok {
			l.FiredOn = &firedOnView{x, onWeek}
		}
		out = append(out, *l)
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a], out[b]
		// Caught nothing as the ● column shows it, judged, then with those
		// not judged: with no record, by all that caught nothing, as before.
		if x.Nothing() != y.Nothing() {
			return x.Nothing() > y.Nothing()
		}
		if x.Black != y.Black {
			return x.Black > y.Black
		}
		if x.Firings != y.Firings {
			return x.Firings > y.Firings
		}
		return x.Name < y.Name
	})
	var silent []string
	if latest, ok, err := s.l.Latest(ctx); err != nil {
		return nil, nil, err
	} else if ok {
		// Fired at all in the twelve weeks kept, not only in the n shown.
		fired := map[string]bool{}
		for _, w := range t.weeks {
			for id, x := range t.fired()[w] {
				if x.Firings+x.Excused > 0 {
					fired[t.rules[id].Name] = true
				}
			}
		}
		for _, name := range latest.Names {
			if name != "" && !fired[name] && !slices.Contains(silent, name) {
				silent = append(silent, name)
			}
		}
		// A rule that isn't replayed has no firings of its own to have. It
		// isn't silent; it is unknown: unless it is a cloud's alarm whose
		// history, copied in, is tied to it, and reaches back twelve weeks.
		// One turned off is silent.
		if len(silent) > 0 {
			all, names, err := s.named(ctx, latest.ID)
			if err != nil {
				return nil, nil, err
			}
			ties, err := s.l.Ties(ctx)
			if err != nil {
				return nil, nil, err
			}
			for i, r := range all {
				if ok, _, _, err := s.recordOK(ctx, names[i], r, ties); err != nil {
					return nil, nil, err
				} else if !ok {
					silent = slices.DeleteFunc(silent, func(n string) bool { return n == names[i] })
				}
			}
		}
		slices.Sort(silent)
	}
	if !t.cut { // notifications are the whole weeks'
		if err := s.pagedOf(ctx, t, n, out); err != nil {
			return nil, nil, err
		}
	}
	return out, silent, nil
}

// suggestions are the latest week's, by rule, while that week's record is
// kept as t's weeks are judged (suggestionsIn).
func (s *Server) suggestions(ctx context.Context, t *tallies) (map[string]verdict.Suggestion, error) {
	return byRuleOf(s.suggestionsIn(ctx, t))
}

// keepSuggestions are suggestions of the keep_firing_fors.
func (s *Server) keepSuggestions(ctx context.Context, t *tallies) (map[string]verdict.Suggestion, error) {
	return byRuleOf(s.keepSuggestionsIn(ctx, t))
}

func byRuleOf(ss []verdict.Suggestion, err error) (map[string]verdict.Suggestion, error) {
	out := map[string]verdict.Suggestion{}
	for _, x := range ss {
		out[x.Rule] = x
	}
	return out, err
}

// suggestText is a suggestion of a longer "for" in a line. With no incident
// caught, "still catching 0" would read as a promise: what it would miss
// isn't known.
func suggestText(l string, x verdict.Suggestion) string {
	if x.Incidents == 0 {
		return tr(l, `"for" %s → %s: fired %d → %d; it caught no incident then, so what this would miss isn't known`,
			verdict.Duration(x.For), verdict.Duration(x.NewFor), x.Before.Firings, x.After.Firings)
	}
	return tr(l, `"for" %s → %s: fired %d → %d, still catching %d`, verdict.Duration(x.For), verdict.Duration(x.NewFor),
		x.Before.Firings, x.After.Firings, x.Incidents)
}

// keepText is suggestText of a keep_firing_for.
func keepText(l string, x verdict.Suggestion) string {
	if x.Incidents == 0 {
		return tr(l, "keep_firing_for %s → %s: fired %d → %d; it caught no incident then, so what this would miss isn't known",
			verdict.Duration(x.KeepFiringFor), verdict.Duration(x.NewKeepFiringFor), x.Before.Firings, x.After.Firings)
	}
	return tr(l, "keep_firing_for %s → %s: fired %d → %d, still catching %d", verdict.Duration(x.KeepFiringFor), verdict.Duration(x.NewKeepFiringFor),
		x.Before.Firings, x.After.Firings, x.Incidents)
}

type rulesView struct {
	Weeks int
	// SpanFrom is the day the weeks shown start, as a period says so; ""
	// when one week is shown alone (Week, in the page).
	SpanFrom string `json:"-"`
	// NoisyBar and NoisyBarShare are the bar for noisy, said where its badge
	// is: that many firings in the period, and under that share caught,
	// whatever the period's length. TeamNoRules says the team picked owns no
	// rule yet.
	NoisyBar      int    `json:"-"`
	NoisyBarShare string `json:"-"`
	TeamNoRules   bool   `json:"-"`
	Team          teamFilter
	Lines         []ruleLine
	// Silent are the rules in effect that never fired in the twelve weeks
	// kept; DidntFire, those in effect that didn't fire in the weeks
	// shown, which are Silent and those that fired only before them.
	Silent    []string
	DidntFire []string
	// Facts are how many problems of fact what each rule says has, for the
	// rules that never fired as for the rest.
	Facts map[string]int
	// Sort is what the rules are in order of: "" for the noisiest first,
	// refired or deploys; Sorts, those offered.
	Sort  string
	Sorts []string
	// Deploys says the ledger keeps deploys: the firings during them have
	// a column. Responding says what was done about the firings is shown:
	// an Actionable column.
	Deploys    bool
	Responding bool `json:"-"`
	// NoRecord says the weeks shown had firings, and none of them a record:
	// no precision is known, and no rule is called noisy. Unkept is how many
	// of the weeks shown had firings and no record, when some had one.
	NoRecord bool `json:"no_record,omitempty"`
	Unkept   int  `json:"weeks_no_record,omitempty"`
	// PartUnjudged of PartOf are the firings of weeks with some days kept
	// that came on days with none: counted, not judged.
	PartUnjudged int `json:"part_not_judged,omitempty"`
	PartOf       int `json:"part_of,omitempty"`
	// NoSignal of NoSignalOf are the firings, not judged, of rules an
	// entry ties only to signals that keep no record (record: false), of
	// those shown: reading their signals never judges them, and none of the
	// weeks they came in is counted in Unkept or PartUnjudged for them.
	NoSignal   int `json:"not_judged_no_record_signal,omitempty"`
	NoSignalOf int `json:"no_record_signal_of,omitempty"`
	// LongFiring is --long-firing, 0 for off; StillFiring, the alerts on
	// that long or longer at the ledger's last run, judged or not, the
	// longest on first, of the team's rules: stillCap at most, StillFiringOf
	// how many there are (docs/design/longfirings.md). The state now, of
	// whatever weeks are shown.
	LongFiring    time.Duration        `json:",omitempty"`
	StillFiring   []verdict.LongFiring `json:",omitempty"`
	StillFiringOf int                  `json:",omitempty"`
}

// actionableText is a rule's actionable share as precision is shown, "–" when
// none of its firings is known to be useful or not.
func actionableText(c *verdict.RuleResponses) string {
	if c == nil || c.Actionable == nil {
		return "–"
	}
	return shareText(*c.Actionable, 0)
}

// actionableOf is a rule's share of useful firings, nil when none is known.
func actionableOf(c *verdict.RuleResponses) *float64 {
	if c == nil {
		return nil
	}
	return c.Actionable
}

// columnSorts are the orders a column's header gives, as sort=, those of
// columns every list has (the others, refired, deploys and actionable, are
// among a list's Sorts when it has the column): each
// starts where its numbers matter most (the most first, but the least
// precise and the least actionable first, the names from A); a leading "-"
// is the order reversed. The rules that have no number for it come last in
// either direction.
var columnSorts = []string{"name", "fired", "precision", "caught", "nothing", "incidents", "episodes"}

// sortOf is a sort= value as a known order, and whether it is reversed:
// ok is false for any other.
func sortOf(by string, named []string) (key string, rev, ok bool) {
	key = strings.TrimPrefix(by, "-")
	rev = key != by
	if key == "" {
		return "", rev, false
	}
	return key, rev, slices.Contains(named, key) || slices.Contains(columnSorts, key)
}

// sortRules puts the rules in order of what by says (columnSorts), or, for
// "", the noisiest first, as ruleLines has them.
func sortRules(lines []ruleLine, by string) {
	key, rev := strings.TrimPrefix(by, "-"), strings.HasPrefix(by, "-")
	if key == "name" {
		sort.SliceStable(lines, func(a, b int) bool {
			c := strings.Compare(strings.ToLower(lines[a].Name), strings.ToLower(lines[b].Name))
			return c < 0 != rev && c != 0
		})
		return
	}
	// n is a rule's number for the order and whether it has one; least says
	// the least comes first.
	var n func(ruleLine) (float64, bool)
	least := false
	switch key {
	case "fired":
		n = func(l ruleLine) (float64, bool) { return float64(l.Firings), true }
	case "precision":
		least = true
		n = func(l ruleLine) (float64, bool) {
			if l.Firings-l.Unjudged <= 0 {
				return 0, false
			}
			return float64(l.White) / float64(l.Firings-l.Unjudged), true
		}
	case "caught":
		n = func(l ruleLine) (float64, bool) { return float64(l.White), true }
	case "nothing":
		n = func(l ruleLine) (float64, bool) { return float64(l.Black - l.Unjudged), true }
	case "episodes":
		// A rule's episodes are counted, or it fired none to count.
		n = func(l ruleLine) (float64, bool) { return float64(l.Episodes), l.EpisodesCounted || l.Firings == 0 }
	case "refired":
		n = func(l ruleLine) (float64, bool) { return float64(l.Refired), true }
	case "deploys":
		n = func(l ruleLine) (float64, bool) { return float64(l.Deploys), true }
	case "incidents":
		n = func(l ruleLine) (float64, bool) { return float64(l.Incidents), true }
	case "actionable":
		least = true
		n = func(l ruleLine) (float64, bool) {
			if x := actionableOf(l.Responses); x != nil {
				return *x, true
			}
			return 0, false
		}
	default:
		return
	}
	sort.SliceStable(lines, func(a, b int) bool {
		x, xok := n(lines[a])
		y, yok := n(lines[b])
		switch {
		case xok != yok:
			return xok
		case !xok || x == y:
			return false
		}
		return (x < y) == (least != rev)
	})
}

// rulesData is the rules page's view, as the API gives it, and what the
// list works the rest out from: the tallies, kept to the team's, the
// owners, the rules a change is proposed to, and the last week's checks
// of the replay, with when one differs.
type rulesData struct {
	rulesView
	t        *tallies
	own      *owners
	proposed map[string]bool
	checks   map[string]ledger.Check
	differs  Differs
	// team is the team the rules are of, nil for all; lang, the reader's.
	team *ledger.Team
	lang string
	// meta is each rule's group and labels, as the rules in effect have
	// them (ruleMeta), read once for the lines and the list's rows.
	meta map[string]ruleMeta
}

func (s *Server) rulesPage(r *http.Request) (any, error) {
	d, err := s.rulesOf(r)
	if err != nil {
		return nil, err
	}
	return d.rulesView, nil
}

func (s *Server) rulesOf(r *http.Request) (rulesData, error) { return s.rulesOver(r, 0) }

// rulesOver is rulesOf, over the week starting week alone when it isn't 0:
// a Monday, as the ledger counts its days, of the twelve weeks kept.
func (s *Server) rulesOver(r *http.Request, week int64) (rulesData, error) {
	n := 4
	switch r.URL.Query().Get("weeks") {
	case "1":
		n = 1
	case "12":
		n = 12
	}
	var t *tallies
	var err error
	if week != 0 {
		n = 1
		t, err = s.talliesTo(r.Context(), weeks, week)
	} else {
		t, err = s.tallies(r.Context(), weeks)
	}
	if err != nil {
		return rulesData{}, err
	}
	o, err := s.owners(r.Context())
	if err != nil {
		return rulesData{}, err
	}
	f, team := s.teamFilter(o, r.URL.Query().Get("team"))
	if team != nil {
		if err := s.only(r.Context(), t, o, *team); err != nil {
			return rulesData{}, err
		}
	}
	// Inside a kind of marked window, or outside it: the rules' counts
	// are the kind's, or the rest (docs/design/marked.md).
	in, out := markedAsked(r.URL.Query())
	if err := s.markedOnly(r.Context(), t, n, in, out); err != nil {
		return rulesData{}, err
	}
	lines, silent, err := s.ruleLines(r.Context(), lang(r), t, n)
	if err != nil {
		return rulesData{}, err
	}
	if team != nil {
		silent = slices.DeleteFunc(silent, func(name string) bool { return o.rule[name] != team.ID })
	}
	s.annotate(o, lines)
	// A rule's severity is the ledger's, else its own label as the rules
	// in effect have it: the list's column, its facet and the API's lines
	// alike.
	meta, err := s.ruleMeta(r.Context())
	if err != nil {
		return rulesData{}, err
	}
	for i := range lines {
		lines[i].Severity = cmpOr(lines[i].Severity, rules.SeverityOf(meta[lines[i].Name].labels, s.cfg.Options.SeverityLabels))
	}
	cw, err := s.checksLastWeek(r.Context())
	if err != nil {
		return rulesData{}, err
	}
	d := s.differs()
	proposed, err := s.proposedRules(r.Context())
	if err != nil {
		return rulesData{}, err
	}
	for i := range lines {
		lines[i].Differs = cw[lines[i].Name].Differs(d.N, d.Ratio)
		lines[i].Proposed = proposed[lines[i].Name]
	}
	cf, err := s.contentFindings(r.Context())
	if err != nil {
		return rulesData{}, err
	}
	facts := map[string]int{}
	for name, fs := range cf {
		if c := countOf(fs); c.Facts > 0 {
			facts[name] = c.Facts
		}
	}
	for i := range lines {
		lines[i].Content = countOf(cf[lines[i].Name])
	}
	deploys, err := s.l.HasDeploys(r.Context())
	if err != nil {
		return rulesData{}, err
	}
	v := rulesView{Weeks: n, Team: f, Lines: lines, Silent: silent, Facts: facts, Deploys: deploys, Sorts: []string{"", "refired"}}
	at := noisyAt(t.o)
	v.NoisyBar, v.NoisyBarShare = at.Firings, percentOf(at.Precision)
	if team != nil {
		v.TeamNoRules = !slices.ContainsFunc(slices.Collect(maps.Values(o.rule)), func(id int64) bool { return id == team.ID })
	}
	if week == 0 {
		v.SpanFrom = s.l.Midnight(t.weeks[len(t.weeks)-n]).In(s.cfg.Loc).Format("2006-01-02")
	}
	for _, w := range t.weeks[len(t.weeks)-n:] {
		if !t.someUnjudged(w) {
			continue
		}
		// Those of rules an entry ties only to signals that keep no
		// record are said apart: reading their signals never judges them.
		unj, bySignal := 0, 0
		for id := range t.by[w] {
			u := t.unjudged(w, id)
			unj += u.Firings - u.White
			if t.o.Signals.KeepsNoRecordOnly(t.rules[id].Name) {
				bySignal += u.Firings - u.White
			}
		}
		v.NoSignal += bySignal
		if !t.keptAny(w) {
			if unj > bySignal {
				v.Unkept++ // no day of it kept
			}
			continue
		}
		// Some days kept: said per firing.
		for id, x := range t.by[w] {
			u := t.unjudged(w, id)
			if !t.o.Signals.KeepsNoRecordOnly(t.rules[id].Name) {
				v.PartUnjudged += u.Firings - u.White
			}
			v.PartOf += x.Firings
		}
	}
	if v.NoSignal > 0 {
		for _, l := range lines {
			v.NoSignalOf += l.Firings
		}
	}
	noneKept := true
	for _, w := range t.weeks[len(t.weeks)-n:] {
		noneKept = noneKept && !t.keptAny(w)
	}
	v.NoRecord = noneKept && slices.ContainsFunc(lines, func(l ruleLine) bool { return l.Firings > 0 }) &&
		!slices.ContainsFunc(lines, func(l ruleLine) bool { return l.Firings > l.Unjudged }) &&
		(v.NoSignal == 0 || slices.ContainsFunc(lines, func(l ruleLine) bool { return l.Unjudged > 0 && !t.o.Signals.KeepsNoRecordOnly(l.Name) }))
	if v.NoRecord {
		v.Unkept = 0
	}
	if deploys && !t.cut {
		v.Sorts = append(v.Sorts, "deploys")
	}
	if v.Responding = t.shown(); v.Responding {
		v.Sorts = append(v.Sorts, "actionable")
	}
	if by := r.URL.Query().Get("sort"); by != "" {
		if _, _, ok := sortOf(by, v.Sorts); ok {
			v.Sort = by
		}
	}
	sortRules(v.Lines, v.Sort)
	if v.DidntFire, err = s.didntFire(r.Context(), t, v.Lines, v.Silent); err != nil {
		return rulesData{}, err
	}
	v.LongFiring = s.cfg.LongFiring
	if v.StillFiring, v.StillFiringOf, err = s.stillOf(r.Context(), o, team); err != nil {
		return rulesData{}, err
	}
	by := stillByRule(v.StillFiring)
	for i := range v.Lines {
		v.Lines[i].StillFiring = by[v.Lines[i].Name]
	}
	return rulesData{v, t, o, proposed, cw, d, team, lang(r), meta}, nil
}

// annotate gives rule lines their teams and what is to become of them.
func (s *Server) annotate(o *owners, lines []ruleLine) {
	for i := range lines {
		lines[i].Team = o.teamOf(lines[i].Name)
		lines[i].Status = o.notes[lines[i].Name].Status
	}
}

type change struct {
	Since                   time.Time
	Expr, For, Keep, Labels string
	Gone                    bool
	// Diff is it beside the version before it, on a rule's page, for the
	// latest diffsShown versions; Whole, that it is the one before and
	// this one whole, too long to set beside line by line. First says
	// there is none before it in the weeks kept. labels are its labels,
	// which Labels writes out.
	Diff         []diffLine
	Diffed       bool
	Whole, First bool
	labels       map[string]string
}

type reviewView struct {
	At       time.Time
	From, To time.Time
	Rules    []verdict.RuleChange
	Incs     []verdict.IncidentChange
}

// reviews are the latest change reviews, those naming the rule when one is
// given.
func (s *Server) reviews(ctx context.Context, rule string, limit int) ([]reviewView, error) {
	rs, err := s.l.Results(ctx, "review", 50)
	if err != nil {
		return nil, err
	}
	var out []reviewView
	for _, r := range rs {
		var c verdict.Comparison
		if !s.decodeKept(r, &c) {
			continue
		}
		if rule != "" && !slices.ContainsFunc(c.Rules, func(rc verdict.RuleChange) bool { return rc.Rule == rule }) {
			continue
		}
		out = append(out, reviewView{r.At, c.From, c.To, c.Rules, c.Incidents})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// responseCount is a kind of response and how many of a rule's firings had it.
type responseCount struct {
	Kind    string
	N       int
	Current bool
}

// openTask is a task as a rule's page lists it.
type openTask struct {
	ID          int64
	Title, Kind string
}

type ruleView struct {
	ruleLine
	// Still are its alerts on at the ledger's last run, of any age, the
	// longest on first, stillOnPage at most; StillOf, how many there are;
	// LongFor, --long-firing, past which one is marked
	// (docs/design/longfirings.md).
	Still   []stillRow    `json:"-"`
	StillOf int           `json:"-"`
	LongFor time.Duration `json:"-"`
	// Fix is its first card, What to do first, on the summary, and Sheet its
	// days and legend (rulecard.go).
	Fix   *fixCard   `json:"-"`
	Sheet *sheetView `json:"-"`
	// WindowFor is the link that adds a quiet window for the rule, with
	// its name, team and labels in the form.
	WindowFor string
	// OpenTasks are the tasks open or being done about the rule: said in
	// its header, and in place of a button that would make another.
	OpenTasks []openTask
	// NearBy are the incidents it nearly caught over the period, by name,
	// and with what.
	NearBy []nearName
	// Rooms are the rooms kept for the incidents it caught, those looked
	// at: how far its for and numbers could have gone and still caught
	// each, as the rules stood, worked out with the weekly digest. Little
	// are those caught with little room, each with its room, for the page.
	Rooms  []verdict.Room `json:"-"`
	Little []roomName     `json:"-"`
	// LittleText says how many of Rooms are Little.
	LittleText string `json:"-"`
	// OwnMetricNames are OwnMetric as its page's sentence says them.
	OwnMetricNames string `json:"-"`
	// Signals are, with named impact signals, the rule entry that names
	// it, the signals it is judged against, and what its record waits for.
	Signals *ruleSignals
	// Kinds are the kinds of marked window it fired in over the weeks
	// shown, each inside beside outside.
	Kinds []ruleKind
	// Unseen says what its replay can't see (rules.Rule.Unseen).
	Unseen  []string
	Changes []change
	Reviews []reviewView
	Caught  []incidentLine
	// CaughtBy are the incidents it caught by their labels or a link, and
	// CaughtVia those it caught only by the service graph, apart
	// (docs/design/dependencies.md): what Caught lists, in two.
	CaughtBy, CaughtVia []incidentLine `json:"-"`
	// GraphOver says a judgement of some of the hours it fired in was made
	// with no service graph, for its incidents' windows had more edges than
	// are loaded.
	GraphOver bool `json:"-"`
	Latest    []firingLine
	// RuleLabels are the labels its rule gives every firing: its latest
	// firings leave them out, for each repeats them.
	RuleLabels map[string]string `json:"-"`
	// Responding says what was done about its firings is shown (a Response
	// column, the counts, a filter); ResponseKind is the response its latest
	// firings are picked by, "" for any; ResponseKinds, those it offers, each
	// with its count over the weeks shown; Here, its firings tab as asked.
	Responding    bool            `json:"-"`
	ResponseKind  string          `json:"-"`
	ResponseKinds []responseCount `json:"-"`
	Here          string          `json:"-"`
	Known         bool
	Note          ledger.Note
	Teams         []ledger.Team
	// TeamID is the team that owns it, 0 for none; Owned, how it was found.
	TeamID   int64
	Owned    ownedView
	Statuses []string
	Tasks    []taskLine
	Comments commentsView
	// Check is its replay beside what really fired, when that is checked.
	Check *ruleCheck
	// Says is what it says when it fires, as the rules read last have it,
	// and the problems found in it; nil when it isn't among them.
	Says *saysView
	// The changes proposed to it, and what a form would propose.
	ruleChanges
	// Tie is, for a cloud's alarm read with --alarms and not replayed, the
	// history tied to it, or why none is.
	Tie *tieView
	// Refires are its firings that re-fired, week by week, and its alerts
	// that re-fired most; nil when it hasn't fired.
	Refires *refiresView
	// Expect is what it is held to, as last checked (docs/design/
	// expectations.md); nil when it is held to nothing.
	Expect *expectView
	// Drafts are, on its expectations tab, the drafts of what it is held
	// to, and the history's draft of it (step 3).
	Drafts *draftsView

	// The page (docs/design/ui.md): its own path; the tab shown, and each;
	// the weeks it shows (1, 4 or 12), from From, and, when the ledger
	// holds as long a span before them, where that starts, Before.
	Path         string
	Tab          string
	Tabs         []ruleTab
	Period       int
	From, Before time.Time
	// Row is its badges; Conds, what to check; Facts, its header's line;
	// For, its for as the rules in effect have it.
	Row   ruleRow
	Conds []ruleCond
	Facts []ruleFact
	For   string
	// Panel is its five numbers, Strip its last 84 days.
	Panel rulePanel
	Strip *ruleStrip
	// Sweep is a sweep of its number and "for" (docs/design/servequestions.md):
	// on its tab, in the answer to "Sweep it", never kept.
	Sweep *sweepView `json:"-"`
	// Grafana says it is a Grafana rule: a sweep of it can ask for every
	// pair, each a replay of its own.
	Grafana bool `json:"-"`
	// NewRelic says it is a New Relic condition, whose sweep and change are
	// not yet (newrelictext.go).
	NewRelic bool `json:"-"`
	// Datadog says it is a Datadog monitor, which nothing proposes a change
	// to.
	Datadog bool `json:"-"`
	// EditNote opens the note's form (edit=note).
	EditNote bool
	// LastWeek is its replay beside what really fired over the last week,
	// which says whether it differs.
	LastWeek ledger.Check
}

// refiresView is a rule's re-fires over the twelve weeks shown.
type refiresView struct {
	Within string
	Weeks  []refireWeek // the latest first
	Worst  []ledger.Refired
}

type refireWeek struct {
	Week             string
	Firings, Refired int
	Shared           string
}

// tieView is an alarm's history as its page says it.
type tieView struct {
	Source string
	Since  time.Time
	// Out is, for a rule left out of its source's copies as of the latest
	// (ledger.LeaveOut), since when: it has no record from then.
	Out time.Time
	Why string
}

// tieViewOf is what a rule's page says of a cloud's alarm's tie.
func tieViewOf(x ledger.TieState) *tieView {
	v := &tieView{Source: x.Source, Why: x.Why}
	if x.Since > 0 {
		v.Since = time.Unix(x.Since, 0)
	}
	if x.Out > 0 {
		v.Out = time.Unix(x.Out, 0)
	}
	return v
}

// ruleCheck is a rule's replay beside what really fired, as its page shows
// it: over twelve weeks, and over the last week, which says whether it
// differs.
type ruleCheck struct {
	ledger.Check
	Share                  int // percent alike
	OnlyReplayed, OnlyReal int
	Week                   ledger.Check
	Misses                 []ledger.Miss
}

// checksLastWeek are the rules' replays beside what really fired over the
// last week; nil when that isn't checked.
func (s *Server) checksLastWeek(ctx context.Context) (map[string]ledger.Check, error) {
	if !s.checking() {
		return nil, nil
	}
	from, to := s.lastWeek()
	return s.l.Checks(ctx, from, to)
}

func (s *Server) rulePage(r *http.Request) (any, error) { return s.rule(r, true) }

// rule is what a rule's page shows. Only the page itself, html, has its
// header, its panel and its strip and, on its versions tab, each version
// beside the one before: MCP's rule tool reads the rest.
func (s *Server) rule(r *http.Request, html bool) (ruleView, error) {
	ctx := r.Context()
	name := r.PathValue("name")
	q := r.URL.Query()
	n := ruleWeeksOf(q)
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return ruleView{}, err
	}
	// Seen from a team's pages (?team=), a rule of that team is judged by
	// the incidents the team owns, as the rules list it was picked from
	// judges it: the same badge on both.
	o, err := s.owners(ctx)
	if err != nil {
		return ruleView{}, err
	}
	if team, ok := o.team(q.Get("team")); ok && o.rule[name] == team.ID {
		if err := s.only(ctx, t, o, team); err != nil {
			return ruleView{}, err
		}
	}
	lines, silent, err := s.ruleLines(ctx, lang(r), t, n)
	if err != nil {
		return ruleView{}, err
	}
	v := ruleView{ruleLine: ruleLine{Name: name, Precision: "–"}, Path: "/rules/" + url.PathEscape(name), Tab: ruleTabOf(q), Period: n,
		EditNote: q.Get("edit") == "note"}
	// With named impact signals, what it is judged against, and what its
	// record waits for (docs/design/signals.md, "Where it shows").
	if v.Signals, err = s.ruleSignalsOf(ctx, t.o, name); err != nil {
		return ruleView{}, err
	}
	id := t.id(name)
	if i := slices.IndexFunc(lines, func(l ruleLine) bool { return l.Name == name }); i >= 0 {
		v.ruleLine, v.Known = lines[i], true
	} else if rr, ok := t.rules[id]; ok && id != 0 {
		// One that didn't fire in the weeks shown says, as the list's
		// badges do, why it isn't replayed, and where it is recorded; one
		// that fired in the twelve weeks kept, before them, is known.
		v.Severity, v.Group, v.Unsupported, v.Source = rr.Severity, rr.Group, rr.Unsupported, rr.Source
		for _, w := range t.weeks {
			if x := t.by[w][id]; x.Firings+x.Excused > 0 {
				v.Known = true
			}
		}
	}
	v.Known = v.Known || slices.Contains(silent, name)
	// Its catches judged only by a signal that reads a metric it reads too,
	// over the weeks shown, when it caught any.
	shown := []ruleLine{v.ruleLine}
	s.ownLines(ctx, s.l.Midnight(t.weeks[len(t.weeks)-n]), s.l.Midnight(t.weeks[len(t.weeks)-1]+7), t.o, shown)
	v.ruleLine = shown[0]
	v.OwnMetricNames = ownMetricNames(lang(r), v.OwnMetric)
	// Its alerts still on, of any age, those on --long-firing or longer
	// marked, and in its badges: the state now, whatever weeks are shown
	// (docs/design/longfirings.md).
	if v.Still, v.StillOf, err = s.stillOfRule(ctx, name); err != nil {
		return ruleView{}, err
	}
	v.LongFor = s.cfg.LongFiring
	if v.StillFiring, err = s.stillOfOne(ctx, name); err != nil {
		return ruleView{}, err
	}
	// Each kind of marked window it fired in over the weeks shown, inside
	// beside outside (docs/design/marked.md).
	if v.Kinds, err = s.ruleKinds(ctx, t, id, n, v.ruleLine); err != nil {
		return ruleView{}, err
	}
	var vs []version
	var last *rules.Rule
	if s.replaying() {
		// The versions over the strip's days; its versions over the twelve
		// weeks shown are those from the one in effect when they began.
		if vs, err = s.versions(ctx, s.l.Midnight(s.l.Day(s.now())-stripDays+1), s.now()); err != nil {
			return ruleView{}, err
		}
		k := 0
		for i := range vs {
			if !vs[i].Since.After(s.l.Midnight(t.weeks[0])) {
				k = i
			}
		}
		for _, ver := range vs[k:] {
			i := slices.IndexFunc(ver.Rules, func(x rules.Rule) bool { return x.Name == name })
			var cur *rules.Rule
			if i >= 0 {
				cur = &ver.Rules[i]
				v.Known = true
				if v.Group == "" {
					v.Group = cur.Group
				}
			}
			switch {
			case cur == nil && last != nil:
				v.Changes = append(v.Changes, change{Since: ver.Since, Gone: true})
			case cur != nil && (last == nil || last.Exactly() != cur.Exactly()):
				// As it fires: its labels with its group's, a change to
				// which is a version.
				c := describe(*cur, ver.Since)
				c.labels = cur.AlertLabels()
				c.Labels = labelsText(c.labels)
				v.Changes = append(v.Changes, c)
			}
			last = cur
		}
		for i := range v.Changes {
			if i == 0 {
				v.Changes[i].First = true
			} else if html && v.Tab == "versions" && i >= len(v.Changes)-diffsShown {
				// The latest versions' alone: the page doesn't grow with
				// every version kept.
				c := &v.Changes[i]
				c.Diff, c.Whole = versionDiff(v.Changes[i-1], *c)
				c.Diffed = true
			}
		}
		slices.Reverse(v.Changes)
		if last != nil {
			for _, u := range last.Unseen() {
				v.Unseen = append(v.Unseen, tr(lang(r), "Backtested in part: %s.", unseenText(lang(r), u)))
			}
			v.For = verdict.Duration(last.For)
			v.Grafana = last.Graph != nil
			v.NewRelic = last.NRQL != nil
			v.Datadog = last.Monitor != nil
		}
	}
	if !v.Known {
		return ruleView{}, ledger.ErrNotFound
	}
	from := s.l.Midnight(t.weeks[len(t.weeks)-n])
	if id != 0 && v.Firings > 0 {
		v.Refires = &refiresView{Within: verdict.Duration(t.o.RefireWithin)}
		for i := len(t.weeks) - 1; i >= len(t.weeks)-n; i-- {
			x := t.by[t.weeks[i]][id]
			v.Refires.Weeks = append(v.Refires.Weeks, refireWeek{Week: s.l.Midnight(t.weeks[i]).In(s.cfg.Loc).Format("2006-01-02"),
				Firings: x.Firings, Refired: x.Refired, Shared: pct(x.Refired, x.Firings)})
		}
		if v.Refired > 0 {
			if v.Refires.Worst, err = s.l.RefiredOf(ctx, name, from, s.now().Add(time.Hour), 5); err != nil {
				return ruleView{}, err
			}
		}
	}
	if len(s.alarms) > 0 || s.cfg.JudgedHistory != nil {
		x, ok, err := s.l.TieOf(ctx, name)
		if err != nil {
			return ruleView{}, err
		}
		if ok {
			v.Tie = tieViewOf(x)
		}
	}
	st, err := s.content(ctx)
	if err != nil {
		return ruleView{}, err
	}
	if says, ok := st.says[name]; ok {
		v.Says = saysViewOf(says, st.findings[name], s.cfg.RunbookAnnotations, s.cfg.TextAnnotations, s.cfg.RunbookBase)
		v.Says.Unchecked = st.unchecked[name]
		v.Content = countOf(st.findings[name])
	}
	if v.Reviews, err = s.reviews(ctx, name, 10); err != nil {
		return ruleView{}, err
	}
	if v.Expect, err = s.expectViewOf(ctx, lang(r), name); err != nil {
		return ruleView{}, err
	}
	if html && v.Tab == "expectations" {
		if v.Drafts, err = s.draftsViewOf(r, name, o.rule[name], o.byID[o.rule[name]].Name); err != nil {
			return ruleView{}, err
		}
	}
	caught, err := s.l.CaughtBy(ctx, name, 20)
	if err != nil {
		return ruleView{}, err
	}
	keptRooms, err := s.roomsKept(ctx)
	if err != nil {
		return ruleView{}, err
	}
	for _, in := range caught {
		l := s.incidentLine(lang(r), in, t)
		if l.Status == "caught" {
			if l.CaughtBarely = caughtBarely(in.CaughtBy, keptRooms[in.ID]); l.CaughtBarely != nil {
				l.Barely = *l.CaughtBarely
			}
		}
		// Caught by an alert its tool linked to it (docs/design/links.md).
		l.Linked = slices.ContainsFunc(in.CaughtBy, func(c verdict.Catch) bool { return c.Rule == name && c.Linked })
		for _, c := range in.CaughtBy {
			if c.Rule == name && c.Loose {
				l.Loose, l.NoLabel = true, strings.Join(c.LackedOr(t.o.Match), ", ")
			}
			if c.Rule == name && c.Dependency != nil {
				l.Via, l.Path = verdict.DependsText(c.Dependency), c.Dependency
			}
		}
		v.Caught = append(v.Caught, l)
		if l.Via != "" {
			v.CaughtVia = append(v.CaughtVia, l)
		} else {
			v.CaughtBy = append(v.CaughtBy, l)
		}
	}
	if t.o.Depends != nil {
		if v.GraphOver, err = s.l.EdgesOver(ctx, time.Unix(0, 0), s.now().Add(time.Hour)); err != nil {
			return ruleView{}, err
		}
	}
	// What was done about its firings, once the ledger keeps what it is
	// found from: the response asked for picks its latest firings.
	v.Responding = t.shown()
	v.Here = v.Path + "?tab=firings"
	if v.Responding {
		if v.ResponseKind = responseAsked(q); v.ResponseKind != "" {
			v.Here += "&response=" + v.ResponseKind
		}
		c := v.Responses
		if c == nil {
			c = &verdict.RuleResponses{}
		}
		for _, k := range ledger.ResponseKinds {
			n := map[string]int{verdict.ResponseChanged: c.Changed, verdict.ResponseAcknowledged: c.Acknowledged, verdict.ResponseUnanswered: c.Unanswered,
				verdict.ResponseRoutine: c.Routine, verdict.ResponseNone: c.None}[k]
			v.ResponseKinds = append(v.ResponseKinds, responseCount{Kind: k, N: n, Current: k == v.ResponseKind})
		}
	}
	fs, err := s.l.Firings(ctx, ledger.FiringQuery{From: time.Unix(0, 0), To: s.now().Add(time.Hour), Rule: name, Response: v.ResponseKind, Limit: 50})
	if err != nil {
		return ruleView{}, err
	}
	for _, f := range fs {
		v.Latest = append(v.Latest, s.firingLine(f))
	}
	if html {
		meta, err := s.ruleMeta(ctx)
		if err != nil {
			return ruleView{}, err
		}
		v.RuleLabels = meta[name].labels
	}
	if err := s.episodesOf(ctx, v.Latest); err != nil {
		return ruleView{}, err
	}
	// What people said of them, and may say (docs/design/judging.md,
	// item 3).
	if err := s.saidOn(r, v.Latest); err != nil {
		return ruleView{}, err
	}
	if n := len(fs); n > 0 {
		// Judged as the rule's numbers are: by the incidents that keep its
		// page's record, the team's when it is seen from the team's.
		j, err := s.judgeOver(ctx, fs[n-1].Start, s.now(), t.o, t.keeps)
		if err != nil {
			return ruleView{}, err
		}
		judged(v.Latest, j, t.o)
		if v.Responding {
			if err := s.respondedOn(ctx, v.Latest, j, t.o); err != nil {
				return ruleView{}, err
			}
		}
	}
	if err := s.notifiedFirings(ctx, v.Latest); err != nil {
		return ruleView{}, err
	}
	v.Team, v.TeamID, v.Note, v.Teams, v.Statuses = o.teamOf(name), o.rule[name], o.notes[name], o.teams, ledger.Statuses
	v.Owned = s.ownedOf(o, name)
	v.Status = v.Note.Status
	ts, err := s.l.Tasks(ctx, ledger.TaskQuery{Rule: name, Limit: 50})
	if err != nil {
		return ruleView{}, err
	}
	v.Tasks = s.taskLines(o, ts)
	if v.Comments, err = s.commentsView(r, "rule", name); err != nil {
		return ruleView{}, err
	}
	if err := s.ruleChangesOf(r, &v); err != nil {
		return ruleView{}, err
	}
	if s.checking() {
		all, err := s.l.Checks(ctx, from, s.now())
		if err != nil {
			return ruleView{}, err
		}
		cw, err := s.checksLastWeek(ctx)
		if err != nil {
			return ruleView{}, err
		}
		d := s.differs()
		v.LastWeek = cw[name]
		v.Differs = v.LastWeek.Differs(d.N, d.Ratio)
		if c, ok := all[name]; ok && c.Either() > 0 {
			v.Check = &ruleCheck{Check: c, Share: int(math.Round(c.Share() * 100)), OnlyReplayed: c.Replayed - c.Alike,
				OnlyReal: c.Real - c.Alike, Week: cw[name]}
			if v.Check.Misses, err = s.l.CheckMisses(ctx, name); err != nil {
				return ruleView{}, err
			}
		}
	}
	// How much room it had in the incidents it caught, as kept with the
	// digest, over the weeks shown.
	if v.Rooms, err = s.roomsOf(ctx, name, from); err != nil {
		return ruleView{}, err
	}
	if !html {
		return v, nil
	}
	// Its severity as the list has it: the ledger's, or its labels'.
	sev := v.Severity
	// Its own labels, as far as they are known: those of the rules in
	// effect, or, of one recorded elsewhere, those all its alerts have.
	var own map[string]string
	if last != nil {
		own = last.AlertLabels()
		sev = cmpOr(sev, rules.SeverityOf(own, s.cfg.Options.SeverityLabels))
	} else if v.Source != "" || v.Tie != nil {
		shared, err := s.l.SharedLabels(ctx)
		if err != nil {
			return ruleView{}, err
		}
		own = shared[name]
	}
	s.ruleHeader(&v, sev)
	if err := s.glance(ctx, &v, t, vs, own); err != nil {
		return ruleView{}, err
	}
	if v.Tab == "overview" {
		if err := s.ruleCard(ctx, lang(r), &v, t, o, q.Get("team")); err != nil {
			return ruleView{}, err
		}
	}
	v.Little = littleRooms(lang(r), v.Rooms)
	v.LittleText = trCount(lang(r), len(v.Rooms), 1, "Caught with little room: %d of the 1 incident it caught that was looked at",
		"Caught with little room: %d of the %d incidents it caught that were looked at", len(v.Little), len(v.Rooms))
	return v, nil
}

// ruleHeader is what a rule's page says at its top: its badges, what to
// check, the facts of it (its severity, sev), and its tabs.
func (s *Server) ruleHeader(v *ruleView, sev string) {
	v.Proposed = slices.ContainsFunc(v.Proposals, func(p proposalLine) bool { return slices.Contains(ledger.Unfinished(), p.State) })
	// What it says is to check with the rest, not as a badge of its own.
	v.Row = rowOf(v.ruleLine, 0)
	// A broken expectation is in its badges as in the list's.
	if v.Expect != nil && v.Expect.Broken > 0 {
		v.Row.Expect = []string{"broken", "held"}
	}
	v.Conds = condsOf(v.condsIn())
	v.Tabs = tabsOf(v)
	// Its runbook: the one a person gave its note in Lapilli, or else the
	// one whoever writes the rules named, said to be the rule's, its host
	// beside it.
	runbook := ruleFact{Key: "runbook", Value: v.Note.Runbook}
	if runbook.Value == "" && v.Says != nil && v.Says.RunbookLink != "" {
		runbook = ruleFact{Key: "rulebook", Value: v.Says.RunbookLink}
		if u, err := url.Parse(runbook.Value); err == nil {
			runbook.Host = u.Host
		}
	}
	for _, f := range []ruleFact{{Key: "team", Value: v.Team}, {Key: "severity", Value: sev}, {Key: "for", Value: v.For}, {Key: "group", Value: v.Group}, runbook} {
		if f.Value != "" {
			v.Facts = append(v.Facts, f)
		}
	}
}

func describe(r rules.Rule, since time.Time) change {
	c := change{Since: since, For: verdict.Duration(r.For)}
	if r.KeepFiringFor > 0 {
		c.Keep = verdict.Duration(r.KeepFiringFor)
	}
	switch {
	case r.Graph != nil:
		var qs []string
		for _, ref := range slices.Sorted(maps.Keys(r.Graph.Queries)) {
			qs = append(qs, ref+": "+r.Graph.Queries[ref])
		}
		c.Expr = strings.Join(qs, "\n")
	default:
		c.Expr = r.Expr
	}
	c.labels = r.Labels
	c.Labels = labelsText(r.Labels)
	return c
}

// diffsShown is how many of a rule's latest versions its versions tab sets
// beside the one before each.
const diffsShown = 20

// labelsText is a rule's labels as k=v, in order.
func labelsText(l map[string]string) string {
	var ls []string
	for _, k := range slices.Sorted(maps.Keys(l)) {
		ls = append(ls, k+"="+l[k])
	}
	return strings.Join(ls, " ")
}

type incidentLine struct {
	ledger.Incident
	// Status is caught, noisy (only noisy rules caught it) or missed; or
	// why an impact window doesn't count: covered, confirmed, dismissed.
	Status string
	// First is the rule its state rests on, with its delay: of one
	// caught, the first to catch it of the rules that weren't noisy that
	// week, the rule its Lead is of; of one caught only by noisy rules,
	// the first of those. Earlier is, of one caught, a noisy rule that
	// caught it before First did, the first of them, said apart so that
	// it doesn't read as the catch; and Catches are all that caught it,
	// in order, each with whether it was noisy that week.
	First   string
	Earlier string
	// FirstRule and FirstDelay are First apart, for a page's link to the rule.
	FirstRule, FirstDelay string `json:"-"`
	Catches               []catchLine
	// Linked says, on a rule's page, that the rule caught it by an alert
	// its tool linked to it.
	Linked bool `json:"-"`
	// Loose says, on a rule's page, that the rule caught it with firings
	// that lack a label of --match the incident has; NoLabel names it.
	Loose   bool   `json:"-"`
	NoLabel string `json:"-"`
	// Via says, on a rule's page, that the rule caught it by the service
	// graph alone, as catchLine's Via says it, and Path its services.
	Via  string   `json:"-"`
	Path []string `json:"-"`
	// lead is, of one caught, how long before its start First fired.
	lead time.Duration
	Mine bool // written in the UI, so it can be changed there
	// Lead is, for one caught, how long before its start the first alert
	// of a rule that isn't noisy came, or after; Nearly, for one that
	// wasn't, the rule that nearly caught it, and NearlyMore how many more
	// did.
	Lead       string
	Nearly     string
	NearlyMore int
	// near is that near miss, for the list to draw how long it held.
	near *verdict.NearMiss
	// CaughtBarely is, of one caught, whether each rule that caught it
	// (the noisy ones apart) had little room, by the rooms kept with the
	// weekly digest (docs/design/room.md); nil when none was looked at, or
	// with --rooms=false. Barely is it for a page.
	CaughtBarely *bool `json:"caught_barely,omitempty"`
	Barely       bool  `json:"-"`
	// Kinds are the kinds of marked window it started during.
	Kinds []string
	// With are, of a named signal's window, the other signals' windows on
	// at some time in it, withMost at most; WithMore how many more.
	With     []withWindow
	WithMore int
	// FiredAfter are the rules that didn't catch it but fired once it was
	// over, their condition having held in it, each by its first such
	// firing (ledger.Late.Fired); After, of one nothing caught, as its line
	// says them, and Afters, as its page lists them: each by how long after
	// its end.
	FiredAfter []verdict.Catch
	After      string
	Afters     []afterLine
	// LateCut says more firings came near the ends of incidents than one
	// read looks at: one nothing caught may have had an alert after its
	// end not named.
	LateCut bool
}

// afterLine is a rule that fired once an incident was over, by how long
// after its end.
type afterLine struct {
	Rule, After string
}

// impactTitle is the title an impact window is found with.
const impactTitle = "user impact (--impact)"

// shownTitle is an incident's title as shown in a language where only its
// title is at hand (a backtest's or a trial's list): the unnamed signal's
// windows are kept with impactTitle, said without the flag
// (docs/design/ui.md); any other title as it was written.
func shownTitle(lang, title string) string {
	if title == impactTitle {
		return tr(lang, "user impact")
	}
	return title
}

// shown is an incident as shown in a language: an impact window's title is
// the UI's own, so it is translated, a named signal's with its name.
func shown(lang string, in ledger.Incident) ledger.Incident {
	switch {
	case in.Title == impactTitle:
		// A window, or the incident confirmed of one, which keeps its
		// title (docs/design/ui.md).
		in.Title = shownTitle(lang, in.Title)
	case in.Origin == "impact" && in.Signal != "" && in.Title == "user impact ("+in.Signal+")":
		in.Title = tr(lang, "user impact (%s)", in.Signal)
	}
	return in
}

// withWindow is another signal's window on at the same time as one, as
// its line and its page say it (docs/design/signals.md, "Windows: each
// signal's own"): its signal, its span, and on its page what caught it.
type withWindow struct {
	ID, Signal string
	Start, End time.Time
	State      string
	Caught     []string
	// Status is, on its page, as the Incidents page says a window's:
	// caught, noisy, missed, covered (by one written down), or what was
	// decided of it.
	Status string
}

// withMost is how many other signals' windows a line names; the rest are
// counted.
const withMost = 3

// windowsWith gives each named window of lines the other signals' windows
// of ws on at some time in it, withMost named, the first to start, and the
// rest counted. By signal, each one's windows sorted once: how many are on
// in a span is two binary searches, and the first ones on found down a
// tree of the latest each range of them lasts to, so that a page of many
// windows over many weeks isn't each line against each window.
func windowsWith(lines []incidentLine, ws []ledger.Incident) {
	by := map[string][]ledger.Incident{}
	var names []string
	for _, w := range ws {
		if w.Signal == "" {
			continue
		}
		if _, ok := by[w.Signal]; !ok {
			names = append(names, w.Signal)
		}
		by[w.Signal] = append(by[w.Signal], w)
	}
	slices.Sort(names)
	idx := make(map[string]*spans, len(names))
	for _, n := range names {
		idx[n] = newSpans(by[n])
	}
	for i := range lines {
		in := &lines[i]
		if in.Origin != "impact" || in.Signal == "" {
			continue
		}
		var first []ledger.Incident
		total := 0
		for _, n := range names {
			if n == in.Signal {
				continue
			}
			sp := idx[n]
			total += sp.count(in.Start, in.End)
			first = append(first, sp.first(in.Start, in.End, withMost)...)
		}
		slices.SortFunc(first, byStart)
		for _, w := range first[:min(len(first), withMost)] {
			in.With = append(in.With, withWindow{ID: w.ID, Signal: w.Signal, Start: w.Start, End: w.End, State: w.State})
		}
		in.WithMore = total - len(in.With)
	}
}

func byStart(x, y ledger.Incident) int {
	return cmp.Or(x.Start.Compare(y.Start), strings.Compare(x.ID, y.ID))
}

// spans are one signal's windows, to say which are on at some time in [a,
// b]: those that start by b and end at a or later. A window that ends
// before it starts, which the ledger doesn't keep, is looked at of its own.
type spans struct {
	ws   []ledger.Incident // by start
	ends []time.Time       // sorted
	// last is a tree over ws: last[1] the latest any ends, last[size+i]
	// ws[i]'s end, each node the later of its two.
	last []time.Time
	size int
	odd  []ledger.Incident
}

func newSpans(ws []ledger.Incident) *spans {
	sp := &spans{}
	for _, w := range ws {
		if w.End.Before(w.Start) {
			sp.odd = append(sp.odd, w)
		} else {
			sp.ws = append(sp.ws, w)
		}
	}
	slices.SortFunc(sp.ws, byStart)
	sp.size = 1
	for sp.size < len(sp.ws) {
		sp.size *= 2
	}
	sp.last = make([]time.Time, 2*sp.size)
	for i, w := range sp.ws {
		sp.ends = append(sp.ends, w.End)
		sp.last[sp.size+i] = w.End
	}
	slices.SortFunc(sp.ends, time.Time.Compare)
	for i := sp.size - 1; i >= 1; i-- {
		sp.last[i] = sp.last[2*i]
		if sp.last[2*i+1].After(sp.last[i]) {
			sp.last[i] = sp.last[2*i+1]
		}
	}
	return sp
}

func on(w ledger.Incident, a, b time.Time) bool { return !w.Start.After(b) && !w.End.Before(a) }

// by is how many windows start by b.
func (sp *spans) by(b time.Time) int {
	return sort.Search(len(sp.ws), func(i int) bool { return sp.ws[i].Start.After(b) })
}

// count is how many are on in [a, b]: those that start by b, less those
// that end before a, each of which starts before a, so by b.
func (sp *spans) count(a, b time.Time) int {
	n := 0
	if !b.Before(a) {
		n = sp.by(b) - sort.Search(len(sp.ends), func(i int) bool { return !sp.ends[i].Before(a) })
	}
	for _, w := range sp.odd {
		if on(w, a, b) {
			n++
		}
	}
	return n
}

// first are the most first to start of those on in [a, b].
func (sp *spans) first(a, b time.Time, most int) []ledger.Incident {
	var out []ledger.Incident
	if !b.Before(a) {
		j := sp.by(b)
		for lo := 0; len(out) < most; {
			i := sp.from(1, 0, sp.size, lo, j, a)
			if i < 0 {
				break
			}
			out = append(out, sp.ws[i])
			lo = i + 1
		}
	}
	for _, w := range sp.odd {
		if on(w, a, b) {
			out = append(out, w)
		}
	}
	return out
}

// from is the first i in [lo, hi) whose window ends at a or later, or -1,
// looked for under node, which holds [nlo, nhi).
func (sp *spans) from(node, nlo, nhi, lo, hi int, a time.Time) int {
	if nhi <= lo || nlo >= hi || sp.last[node].Before(a) {
		return -1
	}
	if nhi-nlo == 1 {
		return nlo
	}
	mid := (nlo + nhi) / 2
	if i := sp.from(2*node, nlo, mid, lo, hi, a); i >= 0 {
		return i
	}
	return sp.from(2*node+1, mid, nhi, lo, hi, a)
}

// catchLine is a rule that caught an incident, as its page lists it.
type catchLine struct {
	verdict.Catch
	Noisy bool // noisy the week the incident started
	// NoLabel names the labels of --match a Loose catch lacks, as the mark
	// says them.
	NoLabel string
	// Via is the way a Dependency catch reached the incident through the
	// service graph, as the page says it: "checkout → payments-db".
	Via string `json:"-"`
}

// hopsOf is a path through the service graph as a page writes it, each
// service its own <bdi> so that one written right to left, or with a mark
// that reorders, can't move the arrows between them: <code><bdi>checkout</bdi>
// → <bdi>payments-db</bdi></code>.
func hopsOf(path []string) template.HTML {
	return template.HTML("<code>" + verdict.DependsHops(path) + "</code>")
}

// incidentLine is an incident as it is listed, judged by t as of the week
// it started in, against everyone's rules, as the incidents page judges
// it: a rule's page kept to a team's tallies (tallies.only) says the same
// of it.
func (s *Server) incidentLine(lang string, in ledger.Incident, t *tallies) incidentLine {
	w := ledger.Week(s.l.Day(in.Start))
	state := t.stateAll(in, w)
	in = shown(lang, in)
	l := incidentLine{Incident: in, Status: state, Mine: in.Origin == "ui"}
	if in.Origin == "impact" && !in.Counts {
		switch in.State {
		case "":
			l.Status = "covered"
		default:
			l.Status = in.State
		}
	}
	first := -1
	for i, c := range in.CaughtBy {
		noisy := t.noisyAll(w, t.id(c.Rule))
		l.Catches = append(l.Catches, catchLine{Catch: c, Noisy: noisy, NoLabel: strings.Join(c.LackedOr(t.o.Match), ", "), Via: verdict.DependsText(c.Dependency)})
		if first < 0 && (!noisy || state != "caught") {
			first = i
		}
	}
	if first >= 0 {
		c := in.CaughtBy[first]
		l.First, l.lead = c.Rule+" "+verdict.Delay(c.Delay), -c.Delay
		l.FirstRule, l.FirstDelay = c.Rule, verdict.Delay(c.Delay)
		if first > 0 {
			e := in.CaughtBy[0]
			l.Earlier = e.Rule + " " + verdict.Delay(e.Delay)
		}
	}
	return l
}

// firedAfter gives an incident's line the rules that fired once it was
// over, from late, and, when nothing caught it, says them.
func (s *Server) firedAfter(l string, line *incidentLine, late ledger.Late, o verdict.Options) {
	if !line.Counts {
		return
	}
	line.FiredAfter, line.LateCut = late.Fired[line.ID], late.Cut
	if line.Status != "missed" {
		return
	}
	line.After = afterText(l, line.Incident, line.FiredAfter, o.UnknownLen)
	end := line.EndOr(o.UnknownLen).Sub(line.Start)
	for _, c := range line.FiredAfter {
		line.Afters = append(line.Afters, afterLine{Rule: c.Rule, After: verdict.Delay(c.Delay - end)})
	}
}

type incidentsView struct {
	Weeks int
	// SpanFrom is the day the weeks shown start, as a period says so; ""
	// for the one week asked for (Week).
	SpanFrom string `json:"-"`
	// Days is 7 when the list is of the incidents on in the last 7 days
	// (days=7), those the overview's board draws and counts.
	Days  int `json:"-"`
	Lines []incidentLine
	Match string
	Now   time.Time
	// Team and Source are what the incidents are picked by: a team's (one
	// of its rules caught it, or it has a value of a label the team owns
	// by), and written down or found by --impact.
	Team   teamFilter
	Source string
	// Judged are those judged against, as Lines picks them: how many each
	// way, and the median lead.
	Judged summaryIncidents
	Lead   string
	// UnownedMissed is how many missed incidents no team owns, which a
	// team's page leaves out, said when a team is picked.
	UnownedMissed int `json:"-"`
	// State is what those listed are, when asked (state=): caught, noisy
	// (caught only by noisy rules), missed, or unreplayed (before what was
	// replayed). Week is the week shown, when
	// one is asked for (week=), its Monday.
	State, Week string
	// Signal is the named impact signal whose windows are listed, when
	// asked (signal=, with source=impact); Signals, the signals to pick
	// from: those in effect, then those the windows shown have.
	Signal  string
	Signals []string
	// LateCut says more firings came near the ends of the incidents than
	// one read looks at (ledger.Late.Cut).
	LateCut bool
	// Add says the form to write one down is open: the page was asked with
	// add=1.
	Add bool
	// DefStart and DefEnd are what the form to write one down starts with
	// when it is asked for with start and end (a pattern of the overview's
	// board sends its span): times as a datetime-local field has them.
	DefStart, DefEnd string `json:"-"`
	// Facets are the links the list is picked by, Chips the filters in
	// effect, Clear the list with none, and Of how many incidents the
	// team, week, origin and signal pick, before what they were caught by.
	Facets []facet `json:"-"`
	Chips  []chip  `json:"-"`
	Clear  string  `json:"-"`
	Of     int     `json:"-"`
	// Back is the form to write one down, as it came back with mistakes.
	Back formBack `json:"-"`
	// Finding is the list's heading, and Rows its lines as it draws them
	// (incidentsList).
	Finding finding       `json:"-"`
	Rows    []incidentRow `json:"-"`
	// ByWeek are Rows under the week each started in, and Key the legend of
	// their timelines.
	ByWeek []incidentWeek `json:"-"`
	Key    []boardKey     `json:"-"`
}

// leadText says how long before an incident's start its first alert came,
// or after.
func leadText(l string, d time.Duration) string {
	if d > 0 {
		return tr(l, "%s before", strings.TrimPrefix(verdict.Delay(d), "+"))
	}
	if d < 0 {
		return tr(l, "%s after", strings.TrimPrefix(verdict.Delay(-d), "+"))
	}
	return tr(l, "at its start")
}

func (s *Server) incidentsPage(r *http.Request) (any, error) {
	ctx := r.Context()
	l := lang(r)
	q := r.URL.Query()
	n := 4
	switch q.Get("weeks") {
	case "1":
		n = 1
	case "12":
		n = 12
	}
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return nil, err
	}
	from, to := s.l.Midnight(t.weeks[len(t.weeks)-n]), s.now().Add(24*time.Hour)
	week := s.weekOf(q)
	if week != 0 {
		n, from, to = 1, s.l.Midnight(week), s.l.Midnight(week+7)
	}
	days := week == 0 && q.Get("days") == "7"
	if days {
		from = s.l.Midnight(t.weeks[0]) // as the overview reads them
	}
	incs, err := s.l.Incidents(ctx, from, to, true)
	if err != nil {
		return nil, err
	}
	if days {
		since, now := s.boardFrom(), s.now()
		incs = slices.DeleteFunc(incs, func(in ledger.Incident) bool { return !onBoard(in, since, now, t.o) })
	}
	own, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	near, err := s.nearMisses(ctx)
	if err != nil {
		return nil, err
	}
	rooms, err := s.roomsKept(ctx)
	if err != nil {
		return nil, err
	}
	// The rules that fired after each was over, from the start of its first
	// week to the end of its last, which holds nothing past now.
	late, err := s.lateOf(ctx, from, s.l.Midnight(ledger.Week(s.l.Day(to.Add(-time.Second)))+7), t.o)
	if err != nil {
		return nil, err
	}
	v := incidentsView{Weeks: n, Match: strings.Join(t.o.Match, ", "), Now: s.now(), LateCut: late.Cut}
	switch {
	case week != 0:
		v.Week = from.In(s.cfg.Loc).Format("2006-01-02")
	case days:
		v.Days = boardDays
	default:
		v.SpanFrom = from.In(s.cfg.Loc).Format("2006-01-02")
	}
	v.Add = q.Get("add") == "1"
	if v.Add {
		for k, to := range map[string]*string{"start": &v.DefStart, "end": &v.DefEnd} {
			if _, err := time.Parse(localTime, q.Get(k)); err == nil {
				*to = q.Get(k)
			}
		}
	}
	v.Back = s.backFor(r, "incident-add")
	if st := q.Get("state"); st == "caught" || st == "noisy" || st == "missed" || st == "unreplayed" {
		v.State = st
	}
	var team *ledger.Team
	v.Team, team = s.teamFilter(own, q.Get("team"))
	if src := q.Get("source"); src == "impact" || src == "written" {
		v.Source = src
	}
	// Named signals: each one's windows apart, picked by signal=.
	if t.o.Signals.Named() {
		for _, x := range t.o.Signals.List {
			v.Signals = append(v.Signals, x.Name)
		}
		for _, in := range incs {
			if in.Origin == "impact" && in.Signal != "" && !slices.Contains(v.Signals, in.Signal) {
				v.Signals = append(v.Signals, in.Signal)
			}
		}
		if sg := q.Get("signal"); v.Source == "impact" && slices.Contains(v.Signals, sg) {
			v.Signal = sg
		}
	}
	var windows []ledger.Incident
	var leads []time.Duration
	for _, in := range incs {
		if in.Origin == "impact" && in.Signal != "" {
			windows = append(windows, in)
		}
		if team != nil && !own.ownsIncident(*team, in) {
			if in.Counts && !own.ownedByAny(in) && (v.Source == "" || (v.Source == "impact") == (in.Origin == "impact")) &&
				s.incidentLine(l, in, t).Status == "missed" {
				v.UnownedMissed++
			}
			continue
		}
		if (v.Source == "impact") != (in.Origin == "impact") && v.Source != "" {
			continue
		}
		if v.Signal != "" && in.Signal != v.Signal {
			continue
		}
		line := s.incidentLine(l, in, t)
		s.firedAfter(l, &line, late, t.o)
		if in.Counts {
			v.Judged.Total++
			switch line.Status {
			case "caught":
				v.Judged.Caught++
				line.Lead = leadText(l, line.lead)
				leads = append(leads, line.lead)
				if line.CaughtBarely = caughtBarely(line.CaughtBy, rooms[in.ID]); line.CaughtBarely != nil {
					line.Barely = *line.CaughtBarely
				}
			case "noisy":
				v.Judged.NoisyOnly++
			case "unreplayed":
				v.Judged.Unreplayed++
			default:
				v.Judged.Missed++
			}
			if line.Status != "caught" {
				if nms := near[in.ID]; len(nms) > 0 {
					line.Nearly, line.NearlyMore, line.near = nms[0].Rule, len(nms)-1, &nms[0]
				}
			}
		}
		v.Of++
		if v.State != "" && (!in.Counts || line.Status != v.State) {
			continue // the median lead and the counts are of every one
		}
		v.Lines = append(v.Lines, line)
	}
	if m := medianSeconds(leads); m != nil {
		v.Lead = leadText(l, time.Duration(*m)*time.Second)
	}
	windowsWith(v.Lines, windows)
	slices.Reverse(v.Lines)
	s.incidentFilters(s.pageContext(r), &v)
	return v, s.incidentKinds(ctx, v.Lines)
}

type incidentView struct {
	incidentLine
	Labels   string
	Match    string
	Tasks    []taskLine
	Comments commentsView
	Nearly   []nearLine
	// Rooms are, of one caught, how far each rule that caught it could have
	// changed and still caught it, as the rules stood, kept with the weekly
	// digest; Barely that every one that isn't noisy has little.
	Rooms []roomLine
	// Candidates are, of an incident nothing caught, the rules that carry
	// its labels and didn't fire for it (CandidatesMore, how many more),
	// and MayPropose whether the reader may propose a rule or a change:
	// an editor, or an editor of a team that owns it.
	Retro bool
	// Looked says the near misses of its week were worked out with it as it
	// is written down now, so that none kept means none was found.
	Looked         bool
	Candidates     []string
	CandidatesMore int
	MayPropose     bool
	// TeamName is the team the reader edits, and that owns it, when they are
	// an editor of that team alone: its tasks are that team's.
	TeamName string
	// MissedBy are the changes in effect whose rule, as it was, would have
	// caught it (changescheck.go).
	MissedBy []missedByChange
	// Timeline is when the rules fired around it.
	Timeline *timelineView
	// Long is how long it lasted, "" with no end written down; Since, when
	// the alert its state rests on came; Replaying, that this server reads
	// rules of its own, so that a change may be proposed.
	Long, Since string
	Replaying   bool
	// Signal is, of a named signal's window, or an incident a confirmation
	// of one wrote, its signal as it judges (docs/design/signals.md).
	Signal *signalOfView
	// Danger is where one written in the UI is deleted.
	Danger dangerView
	// Backtestable says the incident can be backtested with the rules in
	// effect now, MayBacktest that the reader may; Backtested is what one
	// asked for says (postIncidentBacktest), only in its response.
	Backtestable, MayBacktest bool
	Backtested                *incidentNow
}

// signalOfView is a named signal as a window's page says it: its "for",
// the labels its windows are matched on, the rule entries that keep their
// rules from its windows, and the other signals' windows at the time, each
// with what caught it; Together, that some of those are undecided, to be
// dismissed with it. Gone, a signal not in effect: its windows keep no
// rule's record, and only the rules with no entry catch them.
type signalOfView struct {
	Name, For, Match string
	Gone             bool
	KeptFrom         []string
	With             []withWindow
	Together         bool
}

// nearLine is a rule that nearly caught an incident, as a person reads it.
type nearLine struct {
	Rule, Text, Cost string
	// NewFor is the "for" it would have fired with, "" when it is a
	// threshold's change; Team its team's name; May whether the reader may
	// propose the change or make a task about the rule (an editor, or an
	// editor of its team).
	NewFor, Team string
	May          bool
	// N is its place on the page. Gone says no rule of its name is in effect
	// now, and NowFor, when it is as short as NewFor or shorter, its "for"
	// now: either way there is nothing left to propose.
	N      int
	Gone   bool
	NowFor string
	// Datadog says the rule is a Datadog monitor, which nothing proposes a
	// change to.
	Datadog bool
	nearCard
}

// forsNow are the "for"s of the rules in effect by the names the ledger
// judges them under, when want; false when this server reads no rules of its
// own, or hasn't yet, so that nothing is known of them.
func (s *Server) forsNow(ctx context.Context, want bool) (map[string]time.Duration, map[string]bool, bool, error) {
	if !want || !s.replaying() {
		return nil, nil, false, nil
	}
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		return nil, nil, false, err
	}
	all, names, err := s.named(ctx, latest.ID)
	if err != nil {
		return nil, nil, false, err
	}
	out, monitors := map[string]time.Duration{}, map[string]bool{}
	for i, n := range names {
		out[n] = all[i].For
		if all[i].Monitor != nil {
			monitors[n] = true
		}
	}
	return out, monitors, true, nil
}

// nearLooked says whether an incident's near misses were worked out: as it
// was last written down, and with the ledger's firings past its end.
func (s *Server) nearLooked(ctx context.Context, in ledger.Incident, unknown time.Duration) (bool, error) {
	x, ok, err := s.nearSeen(ctx, ledger.Week(s.l.Day(in.Start)))
	if err != nil || !ok || x.Failed != "" || x.Cursor < in.EndOr(unknown).Unix() {
		return false, err
	}
	if x.Incidents == nil {
		return in.Updated.Unix() <= x.Updated, nil
	}
	at, had := x.Incidents[in.ID]
	return had && at == in.Updated.Unix(), nil
}

// nearMisses are the rules that nearly caught each incident, over the
// twelve weeks kept: for each week, as last worked out, by the weekly digest
// or for an incident written down since.
func (s *Server) nearMisses(ctx context.Context) (map[string][]verdict.NearMiss, error) {
	rs, err := s.l.ByPeriod(ctx, "near_misses", s.l.Midnight(ledger.Week(s.l.Day(s.now()))-7*weeks))
	if err != nil {
		return nil, err
	}
	out := map[string][]verdict.NearMiss{}
	seen := map[string]bool{}
	for _, r := range rs { // the latest week first
		var nms []verdict.NearMiss
		if !s.decodeKept(r, &nms) {
			continue
		}
		got := map[string]bool{}
		for _, nm := range nms {
			if !seen[nm.Incident] {
				out[nm.Incident] = append(out[nm.Incident], nm)
				got[nm.Incident] = true
			}
		}
		for id := range got {
			seen[id] = true
		}
	}
	return out, nil
}

func nearText(l string, nm verdict.NearMiss) nearLine {
	x := nearLine{Rule: nm.Rule, Text: tr(l, `its condition held for %s, from %s, under its "for" of %s: with %s it would have fired at %s`,
		verdict.Duration(nm.Held), verdict.Delay(nm.From), verdict.Duration(nm.For), verdict.Duration(nm.NewFor), verdict.Delay(nm.Delay))}
	switch {
	case nm.Value != nil:
		// The expression compared is a rule's own text, a bidi override
		// among it: shown, not acted on.
		vc := *nm.Value
		vc.Of = verdict.Clean(vc.Of)
		v := &vc
		switch {
		case v.Reached != nil && v.Of == "":
			x.Text = tr(l, `its value came to %s, short of its threshold of %s %s: with %s it would have fired at %s`,
				verdict.Number(*v.Reached), v.Op, verdict.Number(v.Bound), v.Op+" "+verdict.Number(v.New), verdict.Delay(nm.Delay))
		case v.Reached != nil:
			x.Text = tr(l, `the value of %s came to %s, short of %s: with %s it would have fired at %s`,
				v.Of, verdict.Number(*v.Reached), v.Compared(), v.Changed(), verdict.Delay(nm.Delay))
		default:
			x.Text = tr(l, `in place of %s, with %s it would have fired at %s`, v.Compared(), v.Changed(), verdict.Delay(nm.Delay))
		}
	case nm.Late:
		x.Text = tr(l, `its condition held from %s, so with its "for" of %s it fired at %s, after the incident: with %s it would have fired at %s`,
			verdict.Delay(nm.From), verdict.Duration(nm.For), verdict.Delay(nm.Fired), verdict.Duration(nm.NewFor), verdict.Delay(nm.Delay))
	}
	if nm.After != nil {
		x.Cost = trCount(l, nm.After.Firings, 0, "That week it would have fired once instead of %d, %d of them catching nothing.", "That week it would have fired %d times instead of %d, %d of them catching nothing.", nm.After.Firings, nm.Before.Firings, nm.After.Black)
	}
	return x
}

func (s *Server) incidentPage(r *http.Request) (any, error) {
	ctx := r.Context()
	in, err := s.l.IncidentByID(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return nil, err
	}
	v := incidentView{incidentLine: s.incidentLine(lang(r), in, t), Labels: labelText(in.Labels), Match: strings.Join(t.o.Match, ", ")}
	if in.Counts {
		// Over the incident, so that the rules as they stood then and up to
		// the firings after its end judge them (withHeld).
		late, err := s.lateOf(ctx, in.Start, later(in.EndOr(t.o.UnknownLen), in.Start.Add(time.Second)), t.o)
		if err != nil {
			return nil, err
		}
		s.firedAfter(lang(r), &v.incidentLine, late, t.o)
	}
	o, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	ts, err := s.l.Tasks(ctx, ledger.TaskQuery{Incident: in.ID, Limit: 50})
	if err != nil {
		return nil, err
	}
	v.Tasks = s.taskLines(o, ts)
	var nms []verdict.NearMiss
	if v.Status != "caught" {
		near, err := s.nearMisses(ctx)
		if err != nil {
			return nil, err
		}
		nms = near[in.ID]
		waits, err := s.unfinished(ctx)
		if err != nil {
			return nil, err
		}
		fors, monitors, read, err := s.forsNow(ctx, len(nms) > 0)
		if err != nil {
			return nil, err
		}
		for i, nm := range nms {
			x := nearText(lang(r), nm)
			x.N = i
			x.Datadog = monitors[nm.Rule]
			if now, ok := fors[nm.Rule]; read && !ok {
				x.Gone = true
			} else if read && nm.Value == nil && now <= nm.NewFor {
				x.NowFor = verdict.Duration(now)
			}
			if nm.Value == nil {
				x.NewFor = verdict.Duration(nm.NewFor)
			}
			x.nearCard = nearCardOf(lang(r), nm)
			x.Waiting = waits[nm.Rule]
			x.Team = o.teamOf(nm.Rule)
			x.May = s.role(r) >= editor
			if !x.May {
				x.May, _ = s.teamProposes(r, nm.Rule)
			}
			v.Nearly = append(v.Nearly, x)
		}
	}
	if v.Status == "caught" {
		kept, err := s.roomsKept(ctx)
		if err != nil {
			return nil, err
		}
		v.Rooms = roomLinesOf(lang(r), kept[in.ID])
		if b := caughtBarely(v.CaughtBy, kept[in.ID]); b != nil {
			v.CaughtBarely, v.Barely = b, *b
		}
	}
	if v.MissedBy, err = s.changesMissing(ctx, in, t.o); err != nil {
		return nil, err
	}
	v.Replaying = s.replaying()
	if !in.End.IsZero() {
		v.Long = verdict.Duration(in.End.Sub(in.Start))
	}
	if v.FirstRule != "" {
		v.Since = sinceStart(lang(r), -v.lead)
	}
	v.MayPropose = s.role(r) >= editor
	for _, id := range s.editsTeams(r) {
		if t, ok := o.byID[id]; ok && o.ownsIncident(t, in) {
			v.MayPropose, v.TeamName = true, t.Name
			break
		}
	}
	no, err := s.incidentRefusal(ctx, in)
	if err != nil {
		return nil, err
	}
	v.Backtestable = no == nil
	v.MayBacktest = s.mayBacktestIncident(r, o, in)
	v.Backtested, _ = ctx.Value(incidentBacktestKey{}).(*incidentNow)
	// Missed, with nothing that nearly caught it, and one to write a rule
	// for: not a window found from user impact that no one has confirmed.
	v.Retro = v.Status == "missed" && in.Counts && len(v.Nearly) == 0 && (in.Origin != "impact" || in.State == "confirmed")
	if v.Retro {
		if v.Looked, err = s.nearLooked(ctx, in, t.o.UnknownLen); err != nil {
			return nil, err
		}
		if v.Candidates, v.CandidatesMore, err = s.candidates(ctx, o, in, t.o.Match); err != nil {
			return nil, err
		}
	}
	if v.Timeline, err = s.timeline(ctx, lang(r), in, t, nms); err != nil {
		return nil, err
	}
	one := []incidentLine{v.incidentLine}
	if err := s.incidentKinds(ctx, one); err != nil {
		return nil, err
	}
	v.Kinds = one[0].Kinds
	if in.Signal != "" {
		if v.Signal, err = s.signalOf(ctx, t, in); err != nil {
			return nil, err
		}
	}
	v.Danger = dangerView{Title: "Delete this incident", Action: s.pageContext(r).Link("/incidents/" + url.PathEscape(in.ID) + "/delete"), Button: "Delete this incident",
		Ack: "I want to delete this incident", Back: s.backFor(r, "delete"),
		Facts: []string{tr(lang(r), "The incident is deleted, and the firings it caught are judged again without it.")}}
	v.Comments, err = s.commentsView(r, "incident", in.ID)
	return v, err
}

// signalOf is the named signal of a window, or of what a confirmation of
// one wrote, as its page says it.
func (s *Server) signalOf(ctx context.Context, t *tallies, in ledger.Incident) (*signalOfView, error) {
	o := t.o
	v := &signalOfView{Name: in.Signal, Match: strings.Join(in.Match, ", "), Gone: true}
	if in.Match == nil {
		v.Match = strings.Join(o.Match, ", ")
	}
	if o.Signals != nil {
		for _, x := range o.Signals.List {
			if x.Name == in.Signal {
				v.Gone, v.For = false, verdict.Duration(x.For)
			}
		}
		// Of a signal not in effect, every entry keeps its rules from its
		// windows, those naming it too (docs/design/judging.md, item 5).
		for i, e := range o.Signals.Entries {
			if v.Gone || !slices.Contains(e.Signals, in.Signal) {
				what := e.Rules
				if what == "" {
					what = labelText(e.Labels)
				}
				v.KeptFrom = append(v.KeptFrom, fmt.Sprintf("#%d %s", i+1, what))
			}
		}
	}
	if in.Origin != "impact" {
		return v, nil
	}
	ws, err := s.l.ImpactWindowsMeeting(ctx, in.Start, in.End)
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		if w.Signal == "" || w.Signal == in.Signal {
			continue
		}
		x := withWindow{ID: w.ID, Signal: w.Signal, Start: w.Start, End: w.End, State: w.State}
		for _, c := range w.CaughtBy {
			x.Caught = append(x.Caught, c.Rule)
		}
		x.Status = s.incidentLine("en", w, t).Status
		v.With = append(v.With, x)
		v.Together = v.Together || w.State == "" && in.State == ""
	}
	return v, nil
}

func labelText(l incident.Labels) string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(l)) {
		for _, v := range l[k] {
			out = append(out, k+"="+v)
		}
	}
	return strings.Join(out, " ")
}

type firingLine struct {
	ledger.Firing
	Labels string
	// Notified is how many notifications told of it; Counted, whether they
	// were counted for its rule by the time it started, so that none says
	// it paged no one.
	Notified int
	Counted  bool
	// Routed is what the alert manager's routing is worked out to have done
	// with it, where it is worked out and none was recorded for it; nil
	// where not (routedview.go).
	Routed *routedShown
	// Muted is what muted it, a silence first (docs/design/mutes.md): what
	// the page says of it when no notification told of it.
	Muted []ledger.Mute
	// Unjudged says it caught nothing in a week with no record to judge it
	// by: counted, not judged, neither ○ nor ● (judged). ByNothing says
	// why, when it isn't for want of a record: its rule entry judges it
	// by nothing (judged: false), and its stone says so (bundle 66).
	Unjudged, ByNothing bool
	// EpisodeStart and EpisodeFirings are the episode it is of
	// (docs/design/judging.md, item 2): when its first firing started, and
	// how many firings it held; 0 firings when not counted (episodesOf).
	EpisodeStart   time.Time
	EpisodeFirings int
	// Said is what people said of it (docs/design/judging.md, item 3), nil
	// for nothing; MayUnrelated, that the reader may say it is unrelated
	// (an editor of every team, or an admin), MayAction, that they may
	// answer whether it needed action (a team's editor of its rule's team
	// too); Old, that it started more than 14 days ago, an admin's alone.
	Said                         *ledger.Verdict
	MayUnrelated, MayAction, Old bool
	// Response is what was done about it, and whether it was useful, with
	// the page it was sent as and the change on its target it rests on
	// (docs/design/responses.md); nil until pages, changes or deploys are
	// kept, and for a firing a quiet window excused.
	Response *verdict.FiringResponse
}

// MovedFormat is why what people said of it is to be looked at again, in
// English, "" for nothing: what the page translates, with MovedArg.
func (l firingLine) MovedFormat() string {
	if l.Said == nil {
		return ""
	}
	f, _ := ledger.MovedText(l.Said.Moved)
	return f
}

// MovedArg is MovedFormat's incident, "" for none.
func (l firingLine) MovedArg() string {
	if l.Said == nil {
		return ""
	}
	if _, args := ledger.MovedText(l.Said.Moved); len(args) > 0 {
		return fmt.Sprint(args[0])
	}
	return ""
}

// UnrelatedTo are the incidents it was said to be unrelated to, as a
// page lists them.
func (l firingLine) UnrelatedTo() string {
	if l.Said == nil {
		return ""
	}
	return strings.Join(l.Said.Keys(), ", ")
}

// HasUnrelated says a person said it is unrelated to something.
func (l firingLine) HasUnrelated() bool { return l.Said != nil && len(l.Said.Unrelated) > 0 }

// verdictArgs are what the verdict template takes: the page, and a line.
type verdictArgs struct {
	P    any
	F    firingLine
	Back string
	Loc  *time.Location
}

// saidOn gives each of lines what people said of it, and what the reader
// of r may say.
func (s *Server) saidOn(r *http.Request, lines []firingLine) error {
	ctx := r.Context()
	fs := make([]ledger.Firing, len(lines))
	for i, l := range lines {
		fs[i] = l.Firing
	}
	vs, err := s.l.VerdictsOf(ctx, fs)
	if err != nil {
		return err
	}
	role := s.role(r)
	teams := s.editsTeams(r)
	var own *owners
	if role < editor && len(teams) > 0 && !s.cfg.ReadOnly {
		if own, err = s.owners(ctx); err != nil {
			return err
		}
	}
	old := s.now().Add(-ledger.VerdictAge)
	for i := range lines {
		l := &lines[i]
		if v, ok := vs[l.ID]; ok {
			l.Said = &v
		}
		l.Old = l.Start.Before(old)
		if s.cfg.ReadOnly || l.Excused || l.Old && role != admin {
			continue
		}
		l.MayUnrelated = role >= editor
		l.MayAction = role >= editor || own != nil && slices.Contains(teams, own.rule[l.Rule])
	}
	return nil
}

// Ref is the firing as a form picks it: its id, its alert's series and its
// start (firingRef).
func (l firingLine) Ref() string { return pickRef(l.Firing) }

// episodesOf gives each of lines the episode it is of, as the ledger has
// counted it.
func (s *Server) episodesOf(ctx context.Context, lines []firingLine) error {
	fs := make([]ledger.Firing, len(lines))
	for i, f := range lines {
		fs[i] = f.Firing
	}
	eps, err := s.l.Episodes(ctx, fs)
	if err != nil {
		return err
	}
	for i := range lines {
		if e, ok := eps[lines[i].Episode]; ok {
			lines[i].EpisodeStart, lines[i].EpisodeFirings = e.Start, e.Firings
		}
	}
	return nil
}

// respondedOn gives each of lines what was done about it, once pages,
// changes or deploys are kept.
func (s *Server) respondedOn(ctx context.Context, lines []firingLine, j firingJudge, o verdict.Options) error {
	if len(lines) == 0 {
		return nil
	}
	in, err := s.l.ResponseInputs(ctx)
	if err != nil || !in.Shown(o) {
		return err
	}
	fs := make([]ledger.Firing, len(lines))
	for i, l := range lines {
		fs[i] = l.Firing
	}
	got, err := s.l.ResponsesOf(ctx, fs, o, s.now())
	if err != nil {
		return err
	}
	for i := range lines {
		f := &lines[i]
		resp, ok := got[f.ID]
		if !ok {
			continue
		}
		fr := ledger.ResponseOfJudged(resp, f.White, j(f.Rule, f.Start, f.Signals), f.Action())
		f.Response = &fr
	}
	return nil
}

// judged marks, of lines, those that caught nothing and that j doesn't
// judge, and of them those o's entries judge by nothing.
func judged(lines []firingLine, j firingJudge, o verdict.Options) {
	for i := range lines {
		f := &lines[i]
		f.Unjudged = !f.White && !f.Excused && !j(f.Rule, f.Start, f.Signals)
		f.ByNothing = f.Unjudged && o.NotJudged(f.Rule)
	}
}

func (s *Server) firingLine(f ledger.Firing) firingLine {
	var ls []string
	for _, k := range slices.Sorted(maps.Keys(f.Labels)) {
		ls = append(ls, k+"="+f.Labels[k])
	}
	return firingLine{Firing: f, Labels: strings.Join(ls, " ")}
}

// dateDay is the day a date names, as days since 1970-01-01, as the ledger
// counts its days. Read as a time in the zone, a date whose midnight the
// clocks skip (America/Santiago, 2026-09-06) is the hour before it, the
// day before: the day starts where the ledger says, s.l.Midnight.
func dateDay(date string) (int64, error) {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0, err
	}
	return civilDay(t), nil
}

type settingView struct {
	Key, Flag   string
	Label, Hint string // what the setting is called, and one line on it
	// More is the rest of what it says, behind "How it works".
	More        string
	CommandLine string
	Changed     bool
	Value       string // in effect
	By          string
	Updated     time.Time
}

type settingsView struct {
	Settings []settingView
	// Back is what the form of the settings came back with.
	Back formBack `json:"-"`
	// LinkedOnly is --linked-only as in effect: the flag's, until an admin
	// changes it on the Settings page or through POST /settings
	// (docs/design/links.md).
	LinkedOnly bool `json:"linked_only"`
	// MatchStrict is --match-strict, a flag where serve is started, not a
	// setting the UI changes.
	MatchStrict bool `json:"match_strict"`
	// LinkedOnlyJudging says every firing is still to be judged again with
	// --linked-only and --match-strict: the ledger's stones were last all
	// given by other values.
	LinkedOnlyJudging bool `json:"linked_only_judging"`
	// RecordBy is what a firing's record is kept by, "day" or, with
	// --record-by-week, "week", a flag as --linked-only is.
	RecordBy string `json:"record_by"`
	// Criteria are the incident criteria (criteria.go); Sources, where
	// incidents come from (sources.go), the page's alone.
	Criteria *criteriaView `json:"criteria,omitempty"`
	Sources  *sourcesView  `json:"-"`
	Changes  []ledger.Change
	Try      *tryView
	Notify   *notifyStatus `json:"-"` // the page's alone
	// Config is what the leader last made of --config; nil without it.
	Config *configShown `json:"config,omitempty"`
	// GivenBack is what a leader without --config gave back to the UI of
	// what a file declared, marked, for an admin; GivenBackN, how many,
	// for anyone.
	GivenBack  []givenBackView `json:"-"`
	GivenBackN int             `json:"-"`
	// Freezes are the change freezes --config declares (bounds.go);
	// BoundsNoTeam, the names it gives boundaries to that no team has;
	// BoundsUnread, that they can't be read.
	Freezes      []freezeView `json:"-"`
	BoundsNoTeam []string     `json:"-"`
	BoundsUnread bool         `json:"-"`
	// Tab is the part of the page shown (settingsTabs), Tabs the parts
	// there are: the page's alone.
	Tab  string        `json:"-"`
	Tabs []settingsTab `json:"-"`
}

// settingsTab is one part of the Settings page, a page load of its own, as
// a rule's page has its tabs: Param is its ?tab=, Name a text to translate.
type settingsTab struct {
	Param, Name string
	Current     bool
}

// settingsTabsOf are the parts the page has, in order, of what the
// deployment has: the incident criteria with the named impact signals
// beside them (or in their place, as the one with no name is no longer
// there to change), and the service graph, when the criteria are.
func settingsTabsOf(v *settingsView) []settingsTab {
	tabs := []settingsTab{{Param: "matching", Name: "Matching"}, {Param: "noise", Name: "Noise"}}
	if v.Criteria != nil {
		if len(v.Criteria.Named) > 0 {
			tabs = append(tabs, settingsTab{Param: "signals", Name: "Impact signals"})
		} else {
			tabs = append(tabs, settingsTab{Param: "criteria", Name: "Incident criteria"})
		}
		if v.Criteria.Depends != nil {
			tabs = append(tabs, settingsTab{Param: "graph", Name: "Service graph"})
		}
	}
	return append(tabs, settingsTab{Param: "changes", Name: "Changes to the rules"}, settingsTab{Param: "notifications", Name: "Notification channels"}, settingsTab{Param: "status", Name: "Status"})
}

// settingsTabFor is the part of the page a request is for: the one a try
// is of (a try of the incident criteria is on their part, whatever ?tab=
// says), else ?tab=, else the first. The criteria and the named signals
// are one tab or the other by what is in effect, so an old address of
// either, or a form that came back, finds the one there is.
func settingsTabFor(q url.Values, tabs []settingsTab) string {
	want := q.Get("tab")
	switch {
	case q.Get("impact-try") != "":
		want = "criteria"
	case q.Get("signal-try") != "" || q.Get("rules-try") != "":
		want = "signals"
	case q.Get("depends-try") != "":
		want = "graph"
	case q.Get("try") != "" && want != "matching" && want != "noise":
		want = "matching"
		for _, st := range settable {
			if strings.HasPrefix(st.key, "noisy-") && q.Has(st.key) && !q.Has("lead") && !q.Has("match") && !q.Has("refire") && !q.Has("linked-only") {
				want = "noise"
			}
		}
	}
	if want == "criteria" || want == "signals" {
		for _, t := range tabs {
			if t.Param == "criteria" || t.Param == "signals" {
				want = t.Param
			}
		}
	}
	for _, t := range tabs {
		if t.Param == want {
			return want
		}
	}
	return tabs[0].Param
}

// givenBackView is one given back without --config: what it is, a text to
// translate, its name, and its team's; and its kind and id, to keep it.
type givenBackView struct {
	What, Name, Team string
	Kind             string
	ID               int64
}

// givenBackWhat are the kinds of what is given back, as the page says them.
var givenBackWhat = map[string]string{ledger.KindTeam: "Team", ledger.KindWindow: "Quiet window", ledger.KindReport: "Report", ledger.KindGrant: "Role"}

func (s *Server) settingsView(ctx context.Context) (settingsView, error) {
	o, err := s.options(ctx)
	if err != nil {
		return settingsView{}, err
	}
	set, err := s.l.Settings(ctx)
	if err != nil {
		return settingsView{}, err
	}
	v := settingsView{LinkedOnly: o.LinkedOnly, MatchStrict: o.MatchStrict, RecordBy: o.Settings().RecordBy}
	// Until the round that judges every firing again with it is done, the
	// stones are those of the other value (jobs); not said of a replica
	// whose flag another's newer change has passed (linkedAgain).
	if _, v.LinkedOnlyJudging, err = s.linkedAgain(ctx, linkedText(o)); err != nil {
		return settingsView{}, err
	}
	for _, st := range settable {
		x := settingView{Key: st.key, Flag: st.flag, CommandLine: show(s.cfg.Options, st.key), Value: show(o, st.key),
			Label: settingTexts[st.key][0], Hint: settingTexts[st.key][1], More: settingTexts[st.key][2]}
		if c, ok := set[st.key]; ok {
			x.Changed, x.By, x.Updated = true, c.By, c.Updated
		}
		v.Settings = append(v.Settings, x)
	}
	if v.Criteria, err = s.criteriaView(ctx, set); err != nil {
		return v, err
	}
	if v.Changes, err = s.l.SettingChanges(ctx, 20); err != nil {
		return v, err
	}
	return v, nil
}

// settingsTriesAnHour are the tries of the settings on the last week a
// person may ask for in an hour: each judges seven days of firings again
// in the heavy turn, which reports, goals and the tries of the incident
// criteria wait for. Kept as those tries are (takeOf), in the ledger for
// every replica when replicas share it, but apart from them: a try of the
// incident criteria reads Prometheus, whose reads impactTriesAnHour is
// for, and this one reads the ledger alone, so trying a lead or a refire
// spends none of them, nor is refused for reading Prometheus too often.
const settingsTriesAnHour = 12

// errSettingsNotFromHere is a try of the settings not asked for from the
// Settings page, in a browser, on this site: a link from another site
// would hold the heavy turn for whoever follows it.
var errSettingsNotFromHere = bad("a try of the settings judges the last week again, so it is asked for from the Settings page, in a browser, on this site")

// errSettingsTries is a try of the settings past settingsTriesAnHour.
var errSettingsTries = bad("you have tried the settings on the last week as many times in the last hour as anyone may: each judges a week of firings again; try again later")

// hideSettingsAddresses says, in the errors the Settings page shows to
// someone who isn't an admin, the flag in place of each address serve was
// given (hideAddresses): why the service graph or the impact signals were
// last read or tried unsuccessfully names the history it asked.
func (s *Server) hideSettingsAddresses(v *settingsView) {
	hide := func(t *string) { *t = s.hideAddresses(*t, false) }
	again := func(a *againView) {
		if a != nil {
			a2 := *a
			hide(&a2.Err)
			*a = a2
		}
	}
	c := v.Criteria
	if c == nil {
		return
	}
	again(c.Again)
	for i := range c.Named {
		again(c.Named[i].Again)
	}
	for i := range c.Removed {
		again(c.Removed[i].Again)
	}
	if c.Tried != nil {
		hide(&c.Tried.Err)
	}
	if c.SignalsTried != nil {
		hide(&c.SignalsTried.Err)
	}
	if d := c.Depends; d != nil {
		hide(&d.Err)
		if d.Tried != nil {
			hide(&d.Tried.Err)
		}
	}
}

func (s *Server) settingsPage(r *http.Request) (any, error) {
	v, err := s.settingsView(r.Context())
	if err != nil {
		return nil, err
	}
	v.Config = s.configFor(r)
	v.Back = s.backFor(r, "settings")
	v.Tabs = settingsTabsOf(&v)
	v.Tab = settingsTabFor(r.URL.Query(), v.Tabs)
	for i := range v.Tabs {
		v.Tabs[i].Current = v.Tabs[i].Param == v.Tab
	}
	if v.Criteria != nil {
		v.Criteria.Back = s.backFor(r, "impact")
		if v.Criteria.Depends != nil {
			v.Criteria.Depends.Back = s.backFor(r, "depends")
		}
		// A signal's form or the rule entries that were refused come back
		// open, as typed: the PromQL typed isn't lost.
		if fb := s.backFor(r, "signal"); fb.Failed() {
			switch {
			case fb.Vals.Has("expr"):
				keepForm(v.Criteria, signalFormOf(fb.Vals.Get))
			case fb.Vals.Has("rules") && v.Criteria.Entries != nil:
				v.Criteria.Entries.Text, v.Criteria.Entries.Open = fb.Vals.Get("rules"), true
			}
		}
	}
	if err := s.boundsShown(r.Context(), &v); err != nil {
		return nil, err
	}
	gb, err := s.l.GivenBack(r.Context())
	if err != nil {
		return nil, err
	}
	v.GivenBackN = len(gb)
	if s.role(r) == admin {
		// Whom a role was given to is an admin's to read.
		for _, g := range gb {
			v.GivenBack = append(v.GivenBack, givenBackView{givenBackWhat[g.Kind], g.Name, g.Team, g.Kind, g.ID})
		}
	}
	if v.Notify, err = s.notifyStatus(r.Context(), lang(r)); err != nil {
		return nil, err
	}
	if v.Sources, err = s.sourcesOf(r.Context(), r); err != nil {
		return nil, err
	}
	switch q := r.URL.Query(); {
	case q.Get("impact-try") != "":
		// With named signals, there is no one criterion with no name to
		// try: an admin's tries aren't spent on what the page wouldn't
		// show.
		if len(v.Criteria.Named) > 0 {
			return nil, errBesideNamed
		}
		if err := s.tryImpact(r, v.Criteria); err != nil {
			return nil, err
		}
	case q.Get("signal-try") != "" || q.Get("rules-try") != "":
		if err := s.trySignals(r, v.Criteria); err != nil {
			return nil, err
		}
	case q.Get("depends-try") != "":
		if err := s.tryDepends(r, v.Criteria); err != nil {
			return nil, err
		}
	}
	if s.role(r) != admin {
		s.hideSettingsAddresses(&v)
	}
	// Only the try the chosen tab shows runs (settingsTabFor picks the tab
	// by the same order): a hand-made address with two asks runs one.
	if r.URL.Query().Get("try") == "" || (v.Tab != "matching" && v.Tab != "noise") {
		return v, nil
	}
	// A try judges the last seven days again, in the heavy turn: asked by
	// whoever may save the settings it tries, an admin, from the Settings
	// page on this site, settingsTriesAnHour a person.
	if s.role(r) != admin {
		return nil, s.forbidden(admin)
	}
	if !fromHere(r) {
		return nil, errSettingsNotFromHere
	}
	o, err := s.options(r.Context())
	if err != nil {
		return nil, err
	}
	tried := o
	for _, st := range settable {
		if val := strings.TrimSpace(r.URL.Query().Get(st.key)); val != "" {
			if err := apply(&tried, st.key, val); err != nil {
				return nil, bad("%s %s: %v", st.flag, val, err)
			}
		}
	}
	if !s.takeOf(r.Context(), &s.settingsTries, "settings-tries/", settingsTriesAnHour, s.user(r)) {
		return nil, errSettingsTries
	}
	to := s.now()
	done, err := s.heavyTurn(r.Context(), to.Add(-7*24*time.Hour), to)
	if err != nil {
		return nil, err
	}
	defer done()
	if v.Try, err = s.try(r.Context(), o, tried); err != nil {
		return nil, err
	}
	return v, nil
}

type tryView struct {
	From, To time.Time
	Settings []settingView
	Rules    []verdict.RuleChange
	Incs     []tryIncident
	Same     bool
	// Responding says some rule has an actionable share, one side or the
	// other: the preview has a column for it.
	Responding bool
}

type tryIncident struct {
	ID, Title  string
	Start      time.Time
	Was, Would string
}

// try judges the last seven days with other settings, without saving them,
// and sets the result beside the ledger's.
func (s *Server) try(ctx context.Context, o, tried verdict.Options) (*tryView, error) {
	to := s.now()
	from := to.Add(-7 * 24 * time.Hour)
	o.From, o.To = from, to
	tried.From, tried.To = from, to
	now, err := s.l.Report(ctx, from, to, o, false)
	if err != nil {
		return nil, err
	}
	fs, err := s.l.Firings(ctx, ledger.FiringQuery{From: from, To: to})
	if err != nil {
		return nil, err
	}
	plain := make([]firing.Firing, len(fs))
	for i, f := range fs {
		plain[i] = f.Firing
	}
	incs, err := s.recordAround(ctx, from, to, tried) // the record kept, as the ledger's
	if err != nil {
		return nil, err
	}
	for _, in := range now.Incidents {
		incs = append(incs, in.Incident)
	}
	// People's verdicts, as the ledger's stones keep them
	// (docs/design/judging.md, item 3).
	if tried.Verdicts, err = s.l.ReplayVerdicts(ctx, from, to); err != nil {
		return nil, err
	}
	o, tried = s.graphed(ctx, o, incs), s.graphed(ctx, tried, incs)
	would := verdict.Judge(nil, plain, incs, tried)
	// Found noisy by what was done about the firings, a rule is counted as the
	// ledger counts it: by the usefulness it keeps of each firing, under the
	// thresholds tried.
	if tried.NoisyBy == verdict.NoisyByUseful {
		kept, err := s.l.Report(ctx, from, to, tried, false)
		if err != nil {
			return nil, err
		}
		for _, r := range kept.Rules {
			if i := slices.IndexFunc(would.Rules, func(x verdict.RuleResult) bool { return x.Rule == r.Rule }); i >= 0 {
				would.Rules[i].Noisy, would.Rules[i].Responses = r.Noisy, r.Responses
			}
		}
	}
	v := &tryView{From: from, To: to}
	for _, st := range settable {
		v.Settings = append(v.Settings, settingView{Key: st.key, Flag: st.flag, Value: show(tried, st.key), CommandLine: show(o, st.key)})
	}
	var names []string
	for _, r := range now.Rules {
		names = append(names, r.Rule)
	}
	cmp := verdict.Compare(now, would, names, 0)
	for _, rc := range cmp.Rules {
		b, a := rc.Before, rc.After
		if b == nil || a == nil || b.White != a.White || b.Noisy != a.Noisy || b.Refired != a.Refired {
			v.Rules = append(v.Rules, rc)
			v.Responding = v.Responding || b != nil && b.Responses != nil || a != nil && a.Responses != nil
		}
	}
	state := func(ir verdict.IncidentResult, noisyRule map[string]bool) string {
		switch {
		case len(ir.CaughtBy) == 0:
			return "missed"
		case slices.ContainsFunc(ir.CaughtBy, func(c verdict.Catch) bool { return !noisyRule[c.Rule] }):
			return "caught"
		}
		return "noisy only"
	}
	nb, na := map[string]bool{}, map[string]bool{}
	for _, r := range now.Rules {
		nb[r.Rule] = r.Noisy
	}
	for _, r := range would.Rules {
		na[r.Rule] = r.Noisy
	}
	for i, in := range now.Incidents {
		if i >= len(would.Incidents) {
			break
		}
		was, wd := state(in, nb), state(would.Incidents[i], na)
		if was != wd {
			v.Incs = append(v.Incs, tryIncident{in.ID, in.Title, in.Start, was, wd})
		}
	}
	v.Same = len(v.Rules) == 0 && len(v.Incs) == 0
	return v, nil
}

type runsView struct {
	Runs    []ledger.Run
	Changes []ledger.Change
	Cursor  time.Time
	Counts  map[string]int
	Took    time.Duration
	// Sources are where firings are copied in from; Copying, that they can
	// be.
	Sources []ledger.Source
	Copying bool
	// Check is how the replay is set beside what really fired.
	Check *runsCheck
	// Stopped are the reports that stopped as their team was removed.
	Stopped []string
	// OnCall are the on-call schedules, as each was last read.
	OnCall []onCallRead
	// Config is what the leader last made of --config.
	Config *configShown
	// GoalTasksWait are the tasks for goals missed the leader's last
	// round left for the runs after (--goal-tasks makes 20 a run).
	GoalTasksWait int
	// Backtests are the pull request backtests kept, with
	// --backtest-listen: nil without it.
	Backtests *backtestsShown
}

// backtestsShown are the pull request backtests the Run history lists.
type backtestsShown struct{ Rows []backtestShown }

// backtestShown is a pull request backtest as the Run history lists it:
// when, the trust entry, the repository, how many rules differed, the
// queries it asked of the history, how long, and how it ended; no rule's
// name. Instant is one that ran and ended (done, failed, or cancelled as
// it ran) within the second it started, the ledger keeping whole seconds:
// said as under a second, not as nothing, which is one that hasn't ended,
// or never ran.
type backtestShown struct {
	Asked             time.Time
	Trust, Repository string
	Rules, Queries    int
	Took              time.Duration
	Instant           bool
	State             string
}

// runsCheck is how far the replay has been set beside what really fired,
// the series it is read from, those that held nothing over the last day
// checked, and alerts that really fired that no rule is named, over the
// last week.
type runsCheck struct {
	To     time.Time
	Series []string
	// Alarms are the --alarms sources whose copied history stands in for
	// a series, for the alarms of theirs Lapilli replays.
	Alarms    []string
	Empty     []string
	EmptyDay  time.Time
	Elsewhere []string
	// History is where Grafana keeps the alert state history read in
	// place of GRAFANA_ALERTS for EmptyDay ("" for none read), and
	// HistoryOff why it was of no use then (historyFrom, historyTooMany,
	// historyUnusable).
	History, HistoryOff string
}

func (s *Server) runsPage(r *http.Request) (any, error) {
	runs, err := s.l.Runs(r.Context(), 100)
	if err != nil {
		return nil, err
	}
	runs = s.runsFor(runs, s.role(r) == admin, lang(r))
	// Each person's verdicts of an hour as one line (docs/design/judging.md,
	// "Who, when, and the trail").
	cs, err := s.l.ChangesGrouped(r.Context(), 100)
	if err != nil {
		return nil, err
	}
	cs = s.changesSeen(r, cs)
	cursor, err := s.l.Cursor(r.Context())
	if err != nil {
		return nil, err
	}
	srcs, err := s.l.Sources(r.Context())
	if err != nil {
		return nil, err
	}
	// The leader's, on a replica that follows.
	st := s.shownStatus()
	v := runsView{runs, cs, cursor, st.Runs, st.Took, srcs, s.cfg.FiringsToken != "", nil, nil, s.onCallShown(st), s.configFor(r), 0, nil}
	if s.role(r) != admin {
		for i := range v.OnCall {
			v.OnCall[i].Err = s.hideAddresses(v.OnCall[i].Err, false)
		}
	}
	if s.btPort != nil {
		bs, err := s.l.Backtests(r.Context(), 50)
		if err != nil {
			return nil, err
		}
		v.Backtests = &backtestsShown{}
		for _, b := range bs {
			took, ran := time.Duration(0), !b.Started.IsZero() && !b.Ended.IsZero()
			if ran {
				took = b.Ended.Sub(b.Started)
			}
			instant := ran && took >= 0 && took < time.Second
			v.Backtests.Rows = append(v.Backtests.Rows, backtestShown{b.Asked, b.Trust, b.Repository, b.Rules, b.Made, took, instant, b.State})
		}
	}
	if v.Stopped, err = s.stoppedReports(r.Context()); err != nil {
		return nil, err
	}
	if st.Goals != nil {
		v.GoalTasksWait = st.Goals.Waiting
	}
	if s.checking() {
		c := &runsCheck{Series: s.cfg.CheckSeries}
		if len(c.Series) == 0 {
			c.Series = []string{alertsSeries, grafanaAlertsSeries}
			if s.cfg.History != nil && st.CheckHistory != "" {
				c.Series = []string{alertsSeries}
				c.History, c.HistoryOff = historyShown(st.CheckHistory), st.CheckHistoryOff
			}
		}
		for _, a := range s.cfg.Alarms {
			c.Alarms = append(c.Alarms, a.Source)
		}
		if c.To, err = s.l.CheckedTo(r.Context()); err != nil {
			return nil, err
		}
		c.Empty, c.EmptyDay = st.CheckEmpty, st.CheckDay
		el, err := s.l.CheckElsewhere(r.Context(), s.now().Add(-checkWeek), s.now())
		if err != nil {
			return nil, err
		}
		c.Elsewhere = slices.Sorted(maps.Keys(el))
		v.Check = c
	}
	return v, nil
}

// historyShown says where Grafana keeps its alert state history, as a
// page shows it.
func historyShown(where string) string {
	if where == source.HistoryLoki {
		return "Loki"
	}
	return "annotations"
}

// breakable is a name as the page shows it, with a <wbr> where a line may
// break between words: before an uppercase letter that follows a lowercase
// letter or a digit, and after _ - . : and /. The text is the same, so what
// a screen reader reads and what is copied is the plain name. Every segment
// is escaped, the <wbr> is the only markup added.
func breakable(name string) template.HTML {
	var b strings.Builder
	rs := []rune(name)
	from := 0
	flush := func(to int) {
		if to > from {
			b.WriteString(template.HTMLEscapeString(string(rs[from:to])))
			from = to
		}
	}
	for i, r := range rs {
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1])) {
			flush(i)
			b.WriteString("<wbr>")
		}
		if strings.ContainsRune("_-.:/", r) && i+1 < len(rs) {
			flush(i + 1)
			b.WriteString("<wbr>")
		}
	}
	flush(len(rs))
	return template.HTML(b.String())
}

var funcs = template.FuncMap{
	"static":    static,
	"icon":      icon,
	"breakable": breakable,
	"t":         func(msg string, args ...any) string { return tr("en", msg, args...) }, // each language's own, in pagesIn
	"tbdi":      func(msg string, args ...any) template.HTML { return trBDI("en", msg, args...) },
	"tin":       func(ctx, msg string) string { return trIn("en", ctx, msg) },
	"incTitle":  func(title string) string { return shownTitle("en", title) },
	"savedWhat": func(what string) template.HTML {
		t, _ := whatIn("en", what)
		return template.HTML(template.HTMLEscapeString(t))
	},
	// shown is a text as a page shows what it can't change: an expression,
	// a ruler's namespace, with what turns text around as U+FFFD.
	"shown": rules.Shown,
	// code is an argument tbdi sets as code, as the page sets the
	// selector or expression beside it.
	"code": func(s string) asCode { return asCode(s) },
	"hops": hopsOf,
	"who":  func(by string) string { return by }, // likewise
	// initial is the first letter of a name, upper-cased: an avatar's.
	"initial": func(name string) string {
		for _, r := range name {
			return strings.ToUpper(string(r))
		}
		return ""
	},
	"dur":   shownDur,
	"delay": verdict.Delay,
	// age is how long an alert has been on, as a person reads it (22d,
	// 3d 4h); alertLabels, the labels it is told apart by, as {k="v"}.
	"age":         verdict.Age,
	"alertLabels": verdict.ShownLabels,
	"path":        url.PathEscape,
	"join":        strings.Join,
	// joinKeys are the incidents a verdict was said to be unrelated to.
	"joinKeys":     func(v ledger.Verdict) string { return strings.Join(v.Keys(), ", ") },
	"movedText":    func(moved string) template.HTML { return movedText("en", moved) },
	"reason":       func(reason string) string { return reason },
	"why":          func(reason string) string { return reason },
	"notJudgedKey": notJudgedKey,
	"flagsAsCode":  flagsAsCode,
	// signalsOn says the signals a rule is judged against, each with the
	// labels it is matched on: probe (service).
	"signalsOn": func(on []ruleSignalOn) string {
		var out []string
		for _, x := range on {
			m := strings.Join(x.Match, ", ")
			if m == "" {
				m = "–"
			}
			out = append(out, x.Signal+" ("+m+")")
		}
		return strings.Join(out, ", ")
	},
	// labelsum is a window's or an incident's labels summed up, for the
	// "labelsum" template.
	"labelsum": labelsum,
	"at": func(loc *time.Location, t time.Time) string {
		if t.IsZero() {
			return "–"
		}
		return t.In(loc).Format("2006-01-02 15:04")
	},
	// atDay is a time with its date only where it isn't day's: on a page
	// of one day, a firing that began the day before keeps it; an end on
	// its start's day is the time alone.
	"atDay": func(loc *time.Location, t time.Time, day string) string {
		if t.IsZero() {
			return "–"
		}
		if t.In(loc).Format("2006-01-02") == day {
			return t.In(loc).Format("15:04")
		}
		return t.In(loc).Format("2006-01-02 15:04")
	},
	"day": func(loc *time.Location, t time.Time) string { return t.In(loc).Format("2006-01-02") },
	// endOf is when a role, an account or a token ends, as the page says
	// it: nothing for never.
	"endOf": func(loc *time.Location, t time.Time, ended bool) struct {
		When  string
		Ended bool
	} {
		if t.IsZero() {
			return struct {
				When  string
				Ended bool
			}{}
		}
		return struct {
			When  string
			Ended bool
		}{t.In(loc).Format("2006-01-02 15:04"), ended}
	},
	// bound is a week's boundary: its date, with the time when it isn't
	// midnight, so that a firing on the date a week ends isn't taken for
	// one of the next week's (as lapilli verdict --by-week writes it).
	"bound": func(loc *time.Location, t time.Time) string {
		if h, m, s := t.In(loc).Clock(); h+m+s != 0 || t.Nanosecond() != 0 {
			return t.In(loc).Format("2006-01-02 15:04")
		}
		return t.In(loc).Format("2006-01-02")
	},
	// n is a count as the page shows it, grouped in thousands (numText).
	"n": func(v any) string { return numText("en", v) },
	// span says what a period of n weeks is from the day it starts.
	"span": func(n int, from string) string { return spanText("en", n, from) },
	// unowned says how many missed incidents no team owns.
	"unowned": func(n, weeks int) string { return unownedNote("en", n, weeks) },
	// mul100 is a share as a number of percent.
	"mul100": func(f float64) float64 { return 100 * f },
	"input": func(loc *time.Location, t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.In(loc).Format("2006-01-02T15:04")
	},
	"pct": func(r *verdict.RuleResult) string {
		if r == nil {
			return "–"
		}
		p, ok := r.Precision()
		if !ok {
			return "–"
		}
		return shareText(p, 0)
	},
	"fired": func(r *verdict.RuleResult) int {
		if r == nil {
			return 0
		}
		return r.Firings
	},
	"caught": func(r *verdict.RuleResult) int {
		if r == nil {
			return 0
		}
		return r.White
	},
	"catches": func(cs []verdict.Catch) string {
		var out []string
		for _, c := range cs {
			x := c.Rule + " " + verdict.Delay(c.Delay)
			if c.Noisy {
				x += " (noisy)"
			}
			out = append(out, x)
		}
		if len(out) == 0 {
			return "nothing"
		}
		return strings.Join(out, ", ")
	},
	// windowForm is how a window repeats, for its form.
	"windowForm": func(back formBack, every, on string) struct {
		Back      formBack
		Every, On string
		Event     bool
	} {
		return struct {
			Back      formBack
			Every, On string
			Event     bool
		}{back, every, on, false}
	},
	// eventForm is the same for a marked window (an event), which says
	// it in an event's words.
	"eventForm": func(back formBack, every, on string) struct {
		Back      formBack
		Every, On string
		Event     bool
	} {
		return struct {
			Back      formBack
			Every, On string
			Event     bool
		}{back, every, on, true}
	},
	"everyText": func(every string) string {
		return map[string]string{"day": "every day", "week": "every week", "month": "every month", "cron": "by a cron expression"}[every]
	},
	"list": func(xs ...string) []string { return xs },
	// pickOf is the teams a form offers, and the one picked.
	"pickOf": func(p teamPick, team int64, back formBack) struct {
		Pick  teamPick
		Team  int64
		Back  formBack
		Event bool
	} {
		if back.On {
			team, _ = strconv.ParseInt(back.Vals.Get("team"), 10, 64)
		}
		return struct {
			Pick  teamPick
			Team  int64
			Back  formBack
			Event bool
		}{p, team, back, false}
	},
	// eventPick is pickOf for a marked window's form.
	"eventPick": func(p teamPick, team int64, back formBack) struct {
		Pick  teamPick
		Team  int64
		Back  formBack
		Event bool
	} {
		if back.On {
			team, _ = strconv.ParseInt(back.Vals.Get("team"), 10, 64)
		}
		return struct {
			Pick  teamPick
			Team  int64
			Back  formBack
			Event bool
		}{p, team, back, true}
	},
	// windowTeam is a window's team, as the windows show it.
	"windowTeam": func(team int64, names map[int64]string) struct {
		Name           string
		Removed, Event bool
	} {
		return struct {
			Name           string
			Removed, Event bool
		}{names[team], team < 0, false}
	},
	// eventTeam is windowTeam for a marked window.
	"eventTeam": func(team int64, names map[int64]string) struct {
		Name           string
		Removed, Event bool
	} {
		return struct {
			Name           string
			Removed, Event bool
		}{names[team], team < 0, true}
	},
	"teamMap": func(team int64, name string) map[int64]string { return map[int64]string{team: name} },
	// repeats is how a quiet window repeats, for the "repeats" template.
	"repeats": func(w ledger.Window, loc *time.Location) struct{ Every, On, Until string } {
		r := struct{ Every, On, Until string }{Every: w.Every, On: w.On}
		if !w.Until.IsZero() {
			r.Until = w.Until.In(loc).Format("2006-01-02")
		}
		return r
	},
	// inMissed are the incidents and impact windows an occurrence of a
	// marked window missed.
	"inMissed": func(c markedCount) int { return c.Incidents.Missed + c.Impacts.Missed },
	// markedRepeats is how a marked window repeats, as "repeats" says a
	// quiet window's.
	"markedRepeats": func(m ledger.Marked, loc *time.Location) struct{ Every, On, Until string } {
		r := struct{ Every, On, Until string }{Every: m.Every, On: m.On}
		if !m.Until.IsZero() {
			r.Until = m.Until.In(loc).Format("2006-01-02")
		}
		return r
	},
	"statusesBut": func(status string) []string {
		var out []string
		for _, st := range ledger.TaskStatuses {
			if st != status {
				out = append(out, st)
			}
		}
		return out
	},
	"has": func(xs []string, x string) bool { return slices.Contains(xs, x) },
	// sectionHint is a line on what a report section holds.
	"sectionHint": func(k string) string { return reportSectionHints[k] },
	// sectionName is a report section as a person reads it, a text to
	// translate.
	"sectionName": func(k string) string {
		if n, ok := reportSectionNames[k]; ok {
			return n
		}
		return k
	},
	// edits reports whether the reader may change what is a team's: an
	// editor anything, a team's editor what is their team's.
	"edits": func(st statusView, team int64) bool {
		return !st.ReadOnly || team > 0 && slices.Contains(st.Teams, team)
	},
	// editsAny reports whether the reader may change anything a team has.
	"editsAny": func(st statusView) bool { return !st.ReadOnly || len(st.Teams) > 0 },
	// diffText is a diff line's class, sign and text, for the template that
	// marks an inserted or a deleted line.
	"diffText": func(class, op, text string) struct{ Class, Op, Text string } {
		return struct{ Class, Op, Text string }{class, op, text}
	},
	// titled is the page with its title, as its h1 has it.
	"titled": func(p page, title string) page {
		p.Title = title
		return p
	},
	// sparkText is what a rule's sparkline shows, week by week, for those
	// who can't see it.
	"sparkText": func(weeks []spark) string {
		var out []string
		for _, w := range weeks {
			out = append(out, w.Title)
		}
		return strings.Join(out, "; ")
	},
	"kindText": kindText,
	// clockOf is when a change was made, the time alone on the day of the
	// firing it is about, else with the day; labelsText a change's target's
	// labels; respLabel what a kind of response is called.
	"clockOf": func(loc *time.Location, at, of time.Time) string {
		if at.In(loc).Format("2006-01-02") == of.In(loc).Format("2006-01-02") {
			return at.In(loc).Format("15:04")
		}
		return at.In(loc).Format("01-02 15:04")
	},
	"labelsText": labelsText,
	// ownLabels are a firing's labels that its rule doesn't give every
	// firing, by name, as chips: each name=value is kept whole where it
	// fits, and broken after its "=" where it doesn't.
	"ownLabels": func(l, rule map[string]string) []labelChip {
		var own []labelChip
		for _, k := range slices.Sorted(maps.Keys(l)) {
			if rv, ok := rule[k]; !ok || rv != l[k] {
				own = append(own, labelChip{Text: k + "=" + l[k]})
			}
		}
		return own
	},
	"respLabel": func(kind string) string { return responseLabel[kind] },
	// actionable is a rule's share of useful firings, as precision is shown.
	"actionable": actionableText,
	"wpct":       pctText,
	// navOf is the sidebar of a page, as the menu or the sidebar draws it.
	"navOf":      func(p page, kind string) navView { return navView{p, kind} },
	"navEntry":   func(n navView, i navItem) navEntry { return navEntry{n.P, i} },
	"mainAction": mainAction,
	// withHref is a main action that goes to href, where it has a link.
	"withHref": func(a pageAction, href string) pageAction {
		if a.Href != "" {
			a.Href = href
		}
		return a
	},
	"ctl":          func(p page, a action) lookCtl { return lookCtl{p, a, "text-button"} },
	"ctlAs":        func(p page, a *action, class string) lookCtl { return lookCtl{p, *a, class} },
	"drawFix":      drawFix,
	"drawRuleFix":  drawRuleFix,
	"incidentSays": incidentSays,
	"wbr":          wbr,
	"dated":        dated,
	"ruleActions":  ruleActions,
	"emptyOf": func(kind, title, text string) emptyView {
		return emptyView{Kind: kind, Title: title, Text: text}
	},
	// emptyIcon is an empty state with a page's icon.
	"emptyIcon": func(e emptyView, icon string) emptyView {
		e.Icon = icon
		return e
	},
	// on is what a template given a part of a page draws, with the page it
	// is on, for its links.
	"on": func(p page, v any) struct {
		P page
		V any
	} {
		return struct {
			P page
			V any
		}{p, v}
	},
	// status is the class that colours a state (statusKinds), and
	// stateBadge a proposal's state's badge, on any page that shows it.
	"status":     statusClass,
	"stateBadge": badgeOf,
	"draftBadge": draftBadge,
	"sign":       statusSign,
	// draftState is what checking a draft found of an item, met, broken
	// or not known, as an expectation's state is coloured.
	"draftState": func(state string) string {
		if state == verdict.ExpectUnknown {
			return "unknown"
		}
		return state
	},
	// allClear is an empty state that says all is well (ok, with its
	// sign): nothing to look at. Any other is said in no colour.
	"allClear": func(e emptyView) emptyView {
		e.Clear = true
		return e
	},
}

// notJudgedEntry is the place, from 1, of the rule entry that says rule is
// judged by nothing.
func notJudgedEntry(o verdict.Options, rule string) int { return o.Signals.EntryNumberAny(rule) }

// settingTexts are what each setting the UI changes is called, and a line
// on what it does, as the Settings page says them (texts to translate).
var settingTexts = map[string][3]string{
	"lead":            {"Lead time before an incident", "How early a firing still catches an incident, such as 15m.", "How long before an incident starts a firing still catches it, such as 15m."},
	"match":           {"Labels a firing and an incident must agree on", "Comma-separated label names, such as service; none for no labels.", ""},
	"refire":          {"Refire window", "How soon after resolving a firing counts as refired, such as 1h.", ""},
	"linked-only":     {"Alerts an incident lists", "", "Whether an incident that lists the alerts its tool linked to it is caught by those alone. Changing it judges every firing again, once."},
	"noisy-firings":   {"Firings before a rule can be noisy", "The fewest firings for a rule to be noisy.", "A rule is noisy when it fired this many times or more and under the share below caught anything."},
	"noisy-precision": {"Share that must catch something", "A rule is noisy when under this share of its firings caught anything, such as 20%.", ""},
	"noisy-by":        {"What a rule is found noisy by", "By the incidents its firings caught, or by what was done about them.", "Caught: the share of firings that caught an incident. Useful: the share that were useful, an incident caught or a change made to what the alert is about, not a page no one answered. Try it on the last week first: it can name other rules noisy."},
}
