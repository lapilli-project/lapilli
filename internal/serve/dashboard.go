package serve

import (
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
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The overview is a dashboard of the last twelve weeks, read from the weekly
// tallies and the weeks' incidents: what a person opens on Monday.

// weekView is one week: its stones, and its incidents by what caught them.
type weekView struct {
	Start                        time.Time
	Firings, White, Black, Noisy int
	// WhiteDepends are of its White firings those white only by the service
	// graph (--depends).
	WhiteDepends                         int
	Excused                              int
	Incidents, Caught, NoisyOnly, Missed int
	// Unreplayed are incidents that started before the first replayed time:
	// in Incidents, and not missed.
	Unreplayed       int
	Delays           []time.Duration // to the first catch by a rule that isn't noisy
	Asleep           int             // firings that caught nothing while people slept; notifications for them, once there are any
	Uncounted        bool            // Asleep isn't counted: a week before the first notification
	Changed, Current bool
	// Days is how many of the seven days of a week still going have begun, today
	// included: what "so far" says of it; 7 for a whole week.
	Days int
	// NoisyFirings are the firings of its noisy rules, of its Firings.
	NoisyFirings int
	// NotReplayed says it ended before the first time a run replayed the
	// rules from, or replaying was tried and none has: nothing in it is known, and it is drawn as
	// not known, never as nothing.
	NotReplayed bool
	// NoRecord says it had firings and no record to judge them by: no
	// incident on in it, or in the two weeks before it. Its
	// precision isn't known, and no rule was noisy in it.
	NoRecord bool
	// NoDay says it had firings and no day of it, nor the two weeks before
	// the day, had an incident: what the notices say of a week with no
	// record. A week with some days kept and firings of others not judged
	// says it per firing.
	NoDay bool
	// Kept says an incident written down in it or the two weeks before
	// keeps its record: what caught nothing in it was for nothing.
	Kept bool
	// Quiet says a quiet window was over it: one excused a firing, or
	// one covers some of it; DeployMark, its firings during deploys: the
	// marks on the charts, when they are asked for (marksOf).
	Quiet      bool
	DeployMark int
	// Refired are its firings that re-fired; Deploys those that came
	// during a deploy, DeploysCaught those of them that caught something.
	Refired, Deploys, DeploysCaught int
	// Unjudged are its firings that caught nothing and had no record: of
	// their day (by week, of their week), or by the signals tied to them
	// (docs/design/signals.md); counted, not judged; deploysUnjudged, those
	// of them during deploys.
	Unjudged, deploysUnjudged int
	// unjudgedSignal are those of Unjudged of rules an entry ties only to
	// signals that keep no record (record: false).
	unjudgedSignal int
	// Pages are its firings whose page was answered (acknowledged, or
	// resolved by a person) or not, and Unanswered those nobody
	// acknowledged before their alert manager resolved them: the overview's
	// "Pages nobody answered", once responses show.
	Pages, Unanswered int
}

// NotJudged are, of Black, those counted and not judged, with no record to
// judge them by: a week's whole with none kept, or, with named signals,
// those the signals tied to them don't judge (Unjudged). Nothing are the
// rest of Black, judged: black stones.
func (w weekView) NotJudged() int {
	if !w.Kept {
		return w.Black
	}
	return w.Unjudged
}

func (w weekView) Nothing() int { return w.Black - w.NotJudged() }

// Without is the week's precision leaving out the firings during deploys;
// "–" with no record to judge them by.
func (w weekView) Without() string {
	if w.NoRecord {
		return "–"
	}
	return pct(w.White-w.DeploysCaught, w.Firings-w.Unjudged-w.Deploys+w.deploysUnjudged)
}

func (w weekView) precision() (float64, bool) {
	if w.NotReplayed || w.Firings == 0 || w.NoRecord || w.Firings == w.Unjudged {
		return 0, false
	}
	return float64(w.White) / float64(w.Firings-w.Unjudged), true
}

// Precision is the week's precision for the table, as the precision chart
// draws it; "–" with no firings, or no record to judge them by.
func (w weekView) Precision() string {
	p, ok := w.precision()
	if !ok {
		return "–"
	}
	return shareText(p, 0)
}

// median is the week's median time to catch, ok false with none caught.
func (w weekView) median() (time.Duration, bool) {
	if len(w.Delays) == 0 {
		return 0, false
	}
	d := slices.Sorted(slices.Values(w.Delays))
	if n := len(d); n%2 == 1 {
		return d[n/2], true
	} else {
		return (d[n/2-1] + d[n/2]) / 2, true
	}
}

// precisionBasis says what a week's precision is judged against: the
// incidents written down for it, or that there are none.
func precisionBasis(l string, n int) (text string, none bool) {
	if n == 0 {
		return tr(l, "No incident written down that week"), true
	}
	return trCount(l, n, 0, "Against 1 incident written down that week", "Against %d incidents written down that week", n), false
}

// tile is a headline number for the last whole week, beside the week
// before, with its twelve weeks drawn small.
type tile struct {
	Label, Value, Of, Delta string
	// Note says, under the value, what is left out of it, when something is.
	Note string
	// Better and Worse color the delta: whether the change is good news.
	Better, Worse bool
	Spark         string // an SVG path, 96 by 24
	DotX, DotY    float64
	Has           bool   // the sparkline has a point to end on
	Values        string // the sparkline's, the oldest first, for those who can't see it
	// Href is the list that makes its number, over the same week, More
	// what it is; key, the tile's label, untranslated.
	Href, More string
	key        string
	// Under says the number is under the noisy line, in words, with its
	// sign drawn beside it; "" when it isn't, or isn't known.
	Under string
	// Basis says what the number is judged against, when it depends on
	// something written down: the incidents of the week, as the table counts
	// them, linked to the list; BasisNone that there are none.
	Basis, BasisHref string
	BasisNone        bool
}

// geometry of the column charts
const (
	chartW, chartH = 560.0, 200.0
	plotL, plotR   = 44.0, 10.0
	plotT, plotB   = 12.0, 28.0
	gap            = 2.0 // between stacked segments
	maxColumn      = 24.0
	sparkW, sparkH = 96.0, 24.0
	heatCells      = 12
	heatRows       = 12
	actionsShown   = 8
	// itemsShown and heatShown are how many of the items to look at and of
	// the rules where the noise is lead the overview, the rest in a disclosure.
	itemsShown = 3
	heatShown  = 6
	// actionsKept is how many actions are made into items, a bound on the
	// work of a set of many noisy rules.
	actionsKept          = 120
	missedShownInActions = 3
	// expectShownInActions is how many expectations broken it lists, the
	// rest in one line.
	expectShownInActions = 5
	// unrecordedShown is how many rules that fired often with no record
	// what to look at names.
	unrecordedShown = 5
)

type tick struct {
	Y     float64
	Label string
}

type segment struct {
	Class, Path, Title string
}

type column struct {
	X, W, Mid float64
	Segments  []segment
	Label     string
	Changed   bool
	Current   bool
	// Days are, of a week still going, the days of it begun.
	Days int
	Alt  bool // every other week, left unlabelled on a narrow screen
	// NotReplayed says no run replayed its week: drawn as "–", not as
	// nothing.
	NotReplayed bool
	Title       string
	// Deploys are its firings during deploys, and Quiet says a quiet
	// window was over it: marks the chart draws when they are asked for.
	// Band is where its week is, BandW how wide.
	Deploys     int
	Quiet       bool
	Band, BandW float64
}

// Mark is where the mark of a deploy is drawn, a triangle pointing down;
// Dot, the rules' change.
func (c column) Mark() string {
	return fmt.Sprintf("M%.1f 1.5H%.1fL%.1f 8.5Z", c.Mid+2.5, c.Mid+11.5, c.Mid+7)
}

// HitX and HitW are where the column is hit by the pointer: its whole
// band, the room between the bars too (Band and BandW leave a unit at
// each side), so that the others fade while the pointer is anywhere in
// the chart and not only while it is over a bar.
func (c column) HitX() float64 { return hundredth(c.Band - 1) }
func (c column) HitW() float64 { return hundredth(c.BandW + 2) }

// hundredth rounds a place on a chart, so that its last digits don't differ
// from one processor to another.
func hundredth(x float64) float64 { return math.Round(x*100) / 100 }

func (c column) Dot() float64 {
	if c.Deploys > 0 {
		return c.Mid - 7
	}
	return c.Mid
}

type columnChart struct {
	Columns []column
	Ticks   []tick
	Base    float64
	// Changed, Deploys and Quiet say a week has that mark, which the
	// legend then names; Unjudged, a week has firings counted, not judged.
	Changed, Deploys, Quiet, Unjudged bool
	// Days are the days begun of the week still going, which is drawn
	// lighter and dashed, as partial.
	Days int
}

type point struct {
	X, Y  float64
	Title string
}

type lineChart struct {
	Path      string
	Points    []point
	Ticks     []tick
	Labels    []column // for the week labels only
	End       point
	EndLabel  string
	Base      float64
	HasPoints bool
	// Fired says a week drawn had firings: with no point, none of them
	// judged, as against none at all.
	Fired bool
	// Partial is the line from the last whole week to the week still going,
	// PartialPoint its end; Noisy is the noisy line, drawn across at NoisyY
	// and named by NoisyLabel; Days, the days begun of the week still going.
	Partial      string
	PartialPoint *point
	HasNoisy     bool
	NoisyY       float64
	NoisyLabel   string
	Days         int
}

type heatCell struct {
	Class, Title string
	// Partial says it is of the week still going: left out of the colour
	// scale, and drawn dashed.
	Partial bool
	Black   int // what the cell's shade shows, for those who can't see it
}

// heatHead is a week's heading over the heatmap.
type heatHead struct {
	Label   string
	Partial bool
}

type heatRow struct {
	Name  string
	Cells []heatCell
	Black int
	// Episodes are its firings of the four weeks counted as episodes
	// (docs/design/judging.md, item 2); Counted, that the ledger has
	// counted them.
	Episodes int
	Counted  bool
}

// action is something to look at, and the task it would make, or the
// one open about it. A goal missed (Goal) makes its task through its own
// form, of its team (GoalTeam, GoalTeamID) and the week of Monday Week,
// or, of a goal over a period, the occurrence (its key, Occurrence).
type action struct {
	Text, Detail, Href string
	// Name is what the row's link says when it isn't the rule; Reason is why
	// it is there, Window the time it speaks of, Do what to do about it:
	// the columns of What to look at.
	Name, Reason, Window, Do string
	// DetailHTML is Detail with a selector set as code, when it has one.
	DetailHTML                  template.HTML
	Kind, Rule, Incident, Title string
	Goal, GoalTeam, Week        string
	Occurrence                  string
	// About is what the digest leaves out of its list, which it says in
	// lines of its own: "missed" for an incident no alert caught (or the
	// count of more), "impact" for the impact windows to decide.
	About string
	// Expect and ExpectWeek are, of an expectation broken, the row its
	// task is made of: its expectation's hash and week, as days.
	Expect, ExpectWeek string
	// Still says it is of a rule still firing after --long-firing
	// (docs/design/longfirings.md): no task is made of it yet.
	Still      bool
	GoalTeamID int64
	Task       int64
	// May says the reader may make the task; else Why is why, WhyOf the
	// team it names, and WhyID the id of the sentence that says it, said
	// by the first shown item whose control is disabled for it (Said:
	// sayWhys).
	May               bool
	Why, WhyOf, WhyID string
	Said              bool
	// Longer is the backtest of a suggestion's line; Count, the firings
	// its reason counts, which a card draws as stones.
	Longer *verdict.Suggestion `json:"-"`
	Count  int                 `json:"-"`
	// CountHref is where the firings counted are.
	CountHref string `json:"-"`
	// Noisy says it is of a noisy rule with no longer "for" to suggest: the
	// line a keep_firing_for may stand for.
	Noisy bool `json:"-"`
}

// TaskOff is, when the reader may make none of the tasks What to look at
// offers, and all for one reason, that reason: said once under the list,
// in place of a disabled button on each line. nil when they may make some,
// or the reasons differ (a team's editor, another team's rule), as a
// button on each line then says which.
func (d dashboard) TaskOff() *pageAction {
	var off *pageAction
	for _, a := range d.Actions {
		if a.Kind == "" || a.Task != 0 {
			continue
		}
		if a.May {
			return nil
		}
		o := a.Off()
		if off != nil && (off.Why != o.Why || off.WhyOf != o.WhyOf) {
			return nil
		}
		if off == nil {
			off = &o
		}
	}
	return off
}

// Off is the task it would make, disabled, with why: the first disabled
// for a reason says it, the rest are tied to it.
func (a action) Off() pageAction {
	return pageAction{Label: "Make it a task", ID: a.WhyID, Why: a.Why, WhyOf: a.WhyOf, Quiet: true, Again: !a.Said}
}

type dashboard struct {
	// UnownedMissed are the weeks' missed incidents no team owns, left out
	// of a team's numbers: said on its overview, with a way to own them.
	UnownedMissed int
	// UnownedWeeks is how many weeks they were counted over.
	UnownedWeeks int `json:"-"`
	// TeamNoRules says the team picked owns no rule yet.
	TeamNoRules bool
	// MovedVerdicts are people's verdicts to look at again: those the
	// reader may say again, and, to an admin, how many of them are older
	// than 14 days (docs/design/judging.md, "Through judging again").
	MovedVerdicts  *movedCount
	Empty, Backlog bool
	// Board is the last seven days, hour by hour, drawn first
	// (docs/design/board.md); nil with nothing in the ledger.
	Board    *boardView
	Cursor   time.Time
	Run      *ledger.Run
	From, To time.Time // the last whole week
	// SoFar is what the week under way has so far, said first when the last
	// whole week is mostly before the first backtest, and so mostly not known.
	SoFar string
	// NoRecord says the last whole week had firings and no record to
	// judge them by: the page says so once, above its tiles, and the
	// tiles it leaves unknown say only that.
	NoRecord bool
	// SomeUnjudged and OfFirings say, of a last whole week with some days
	// kept, how many of its firings came on days with no record: counted,
	// not judged.
	SomeUnjudged, OfFirings int
	// NoSignal of NoSignalOf say how many of its firings are of rules an
	// entry ties only to signals that keep no record: reading those never judges them.
	NoSignal, NoSignalOf int
	Tiles                []tile
	// TilesFirst are the tiles the page leads with, and TilesRest the rest,
	// drawn smaller: the same tiles, in their order.
	TilesFirst, TilesRest []tile
	// Headline is a sentence of the week's numbers, when it is judged and
	// has noisy rules.
	Headline template.HTML
	// Replay says what the replay doesn't reach: "none" when replaying was
	// tried (ReplayTried) and no run has
	// replayed a rule, "before" when the last whole week ended before the
	// first time replayed from, "part" when it began before it; From is
	// that time.
	Replay     string
	ReplayFrom time.Time
	// The latest run that replays the rules, as far as it did: Failed of
	// Of rules in effect couldn't be replayed, the first rule's why, at
	// When.
	ReplayFailed, ReplayOf int
	ReplayWhy              string
	ReplayWhen             time.Time
	failedNames            map[string]bool
	Items                  []lookItem
	ItemsRest              []lookItem
	// Status is whether all is well, of the last whole week; Fixes, the
	// first items as the cards of What to fix first; After, the latest
	// changes to rules that were measured (docs/design/fix-first.md).
	Status weekStatus `json:"-"`
	// health is the run the Backtest card speaks of: the latest that
	// backtests the rules, or waits to.
	health *ledger.Run
	// unownedLately says an incident no team owns was missed since the last
	// whole week began, with a team picked.
	unownedLately bool
	Fixes         []fixCard     `json:"-"`
	Sheet         *sheetView    `json:"-"`
	After         []afterChange `json:"-"`
	// ByNothing says some rule entry judges its rules by nothing: the
	// stones' legend says those not judged may be so for that.
	ByNothing bool
	Stones    columnChart
	Precision lineChart
	Incidents columnChart
	Heat      []heatRow
	HeatRest  []heatRow
	HeatWeeks []heatHead
	HeatLeft  bool // weeks with no record left out of it
	Actions   []action
	Weeks     []weekView // the latest first, for the table
	Review    *reviewView
	Team      teamFilter
	// Marks are the marks on the charts, as asked (marks=).
	Marks marksView
	// Check is the replay beside what really fired over the last whole
	// week, with the rules that differ; nil when that isn't checked.
	Check       *weekCheck
	Tasks       []taskLine // open, the latest changed first
	Outcomes    []outcomeLine
	OutcomesAll bool // a team is picked, and the outcomes are everyone's
	// Goals is the last whole week's goals, for the team in effect, or
	// everyone's; nil with none declared of them.
	Goals    *goalsCard
	ReadOnly bool
	// Deploys says the ledger keeps deploys.
	Deploys bool
	// SetUp are the steps of setting up that are not done yet; nil when all
	// are.
	SetUp *setUp
	// Marked is the latest occurrence of a marked window on, or ended, in
	// the weeks shown, with its firings inside and the weeks before
	// (docs/design/marked.md); nil for none.
	Marked *occLine
}

// outcomeLine is a line of the outcomes card, Warn when it asks for a look.
type outcomeLine struct {
	Text string
	Warn bool
}

// setUp are the steps of a new deployment not done yet: the teams the
// rules' labels suggest and none made, no incident from any source, the
// weekly digest on and going nowhere, changes on with no one to approve them.
// Each is said until it is done.
type setUp struct {
	Teams     int
	Incidents bool
	Digest    bool
	// Approvers says changes are on and no one is named to approve them.
	Approvers bool
}

// setUpOf says which steps are not done, nil when all are.
func (s *Server) setUpOf(ctx context.Context, o *owners) (*setUp, error) {
	u := &setUp{Teams: s.suggestTeams(o).Make, Approvers: s.approversIn().No == "roles"}
	incs, err := s.l.Incidents(ctx, s.now().AddDate(-5, 0, 0), s.now().Add(24*time.Hour), false)
	if err != nil {
		return nil, err
	}
	u.Incidents = len(incs) == 0
	d, err := s.digestNow(ctx)
	if err != nil {
		return nil, err
	}
	known, to := s.reportDests(), 0
	for _, x := range d.Dests {
		if slices.Contains(known, x) {
			to++
		}
	}
	u.Digest = d.On && to == 0
	if u.Teams == 0 && !u.Incidents && !u.Digest && !u.Approvers {
		return nil, nil
	}
	return u, nil
}

func (s *Server) overview(r *http.Request) (any, error) {
	ctx := r.Context()
	l := lang(r)
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return nil, err
	}
	v := dashboard{}
	if v.Cursor, err = s.l.Cursor(ctx); err != nil {
		return nil, err
	}
	v.Empty = v.Cursor.IsZero()
	v.Backlog = !v.Empty && s.now().Sub(v.Cursor) > 2*s.cfg.Every+s.cfg.Settle
	if runs, err := s.l.Runs(ctx, 12); err != nil {
		return nil, err
	} else if len(runs) > 0 {
		v.Run = &s.runsFor(runs[:1], s.role(r) == admin, l)[0]
		v.health = backtestRun(runs)
		if err := s.replayOf(ctx, &v, replayRun(runs), s.role(r) == admin, l); err != nil {
			return nil, err
		}
	}
	o, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	if v.SetUp, err = s.setUpOf(ctx, o); err != nil {
		return nil, err
	}
	if v.Empty {
		return v, nil
	}
	v.ReadOnly = s.cfg.ReadOnly
	var team *ledger.Team
	v.Team, team = s.teamFilter(o, r.URL.Query().Get("team"))
	if team != nil {
		if err := s.only(ctx, t, o, *team); err != nil {
			return nil, err
		}
	}

	from := s.l.Midnight(t.weeks[0])
	incs, err := s.l.Incidents(ctx, from, s.now().Add(24*time.Hour), true)
	if err != nil {
		return nil, err
	}
	vs, err := s.l.Versions(ctx, from, s.now(), false)
	if err != nil {
		return nil, err
	}
	first, _, err := s.l.Bounds(ctx)
	if err != nil {
		return nil, err
	}

	replayedFrom, err := s.l.ReplayedFrom(ctx)
	if err != nil {
		return nil, err
	}
	// Nothing replayed is said only when replaying was tried: with no
	// backfill or hourly run at all (firings only copied in, or the
	// impact signal alone), a week is drawn as it was, 0 being 0.
	tried, err := s.l.ReplayTried(ctx)
	if err != nil {
		return nil, err
	}
	byWeek := map[int64]*weekView{}
	var ws []*weekView
	for _, w := range t.weeks {
		wv := &weekView{Start: s.l.Midnight(w), Current: w == t.weeks[len(t.weeks)-1], Days: 7}
		if wv.Current {
			wv.Days = max(1, min(7, int(s.now().Sub(wv.Start)/(24*time.Hour))+1))
		}
		// A week that ended before the first replay, or with none, is
		// not known, not empty.
		// A week with firings in it was replayed, or its firings copied in.
		wv.NotReplayed = replayedFrom.IsZero() && tried || !replayedFrom.IsZero() && !wv.Start.AddDate(0, 0, 7).After(replayedFrom)
		for id, x := range t.by[w] {
			wv.Firings += x.Firings
			wv.White += x.White
			wv.WhiteDepends += x.WhiteDepends
			wv.Excused += x.Excused
			wv.Refired += x.Refired
			wv.Deploys += x.Deploy
			wv.DeploysCaught += x.DeployWhite
			wv.Pages += x.RespAcknowledged + x.RespUnanswered
			wv.Unanswered += x.RespUnanswered
			if t.noisy(w, id) {
				wv.Noisy++
				wv.NoisyFirings += x.Firings
			}
			// Of a week judged in part, by day or by the signals tied to
			// its firings, those not judged.
			u := t.unjudged(w, id)
			wv.Unjudged += u.Firings - u.White
			if t.o.Signals.KeepsNoRecordOnly(t.rules[id].Name) {
				wv.unjudgedSignal += u.Firings - u.White
			}
			wv.deploysUnjudged += u.Deploy - u.DeployWhite
		}
		wv.Black = wv.Firings - wv.White
		wv.NotReplayed = wv.NotReplayed && wv.Firings == 0
		wv.Kept = t.kept[w]
		wv.NoRecord = wv.Firings > 0 && (!wv.Kept || wv.Unjudged == wv.Firings)
		wv.NoDay = wv.Firings > 0 && !wv.Kept
		if t.o.Signals.Named() {
			// Judged by the signals tied to each firing: no record only
			// when none of them was judged.
			wv.Kept = t.keptAny(w)
			wv.NoRecord = wv.Firings > 0 && wv.Unjudged == wv.Firings
			wv.NoDay = wv.NoRecord
		}
		byWeek[w] = wv
		ws = append(ws, wv)
	}
	for _, ver := range vs {
		if !ver.Since.IsZero() {
			if wv := byWeek[ledger.Week(s.l.Day(ver.Since))]; wv != nil {
				wv.Changed = true
			}
		}
	}
	hours, err := s.byHours(ctx, t)
	if err != nil {
		return nil, err
	}
	for w, by := range hours {
		if wv := byWeek[w]; wv != nil {
			for id, x := range by {
				if _, ok := t.by[w][id]; ok { // the team's rules, when a team is picked
					wv.Asleep += x.AsleepBlack
				}
			}
		}
	}
	if team != nil {
		v.TeamNoRules = !slices.ContainsFunc(slices.Collect(maps.Values(o.rule)), func(id int64) bool { return id == team.ID })
	}
	missed, undecided := s.missedUndecided(t, o, team, incs)
	var read time.Time
	if v.Backlog {
		read = v.Cursor
	}
	if v.Board, err = s.board(ctx, l, t, o, team, incs, replayedFrom, read, tried); err != nil {
		return nil, err
	}
	for _, in := range incs {
		w := ledger.Week(s.l.Day(in.Start))
		if team != nil && in.Counts && !o.ownedByAny(in) && byWeek[w] != nil && t.stateAll(in, w) == "missed" {
			v.UnownedMissed++
			v.UnownedWeeks = len(byWeek)
			v.unownedLately = v.unownedLately || w >= t.weeks[len(t.weeks)-2]
		}
		if !in.Counts || (team != nil && !o.ownsIncident(*team, in)) {
			continue
		}
		wv := byWeek[w]
		if wv == nil {
			continue
		}
		wv.Incidents++
		// Judged against everyone's rules, as the incidents page judges
		// them: one of the team's caught only by another team's noisy rule
		// was caught only by a noisy rule.
		switch t.stateAll(in, w) {
		case "caught":
			wv.Caught++
			for _, c := range in.CaughtBy {
				if !t.noisyAll(w, t.id(c.Rule)) {
					wv.Delays = append(wv.Delays, c.Delay)
					break
				}
			}
		case "noisy":
			wv.NoisyOnly++
		case "unreplayed":
			wv.Unreplayed++
		default:
			wv.Missed++
		}
	}

	// The last whole week, beside the week before.
	last, before := ws[len(ws)-2], ws[len(ws)-3]
	v.From, v.To = last.Start, ws[len(ws)-1].Start
	// A last whole week that is mostly before the first backtest is known in
	// less than half: the page leads with what is known, the week so far.
	if cur := ws[len(ws)-1]; !replayedFrom.IsZero() && replayedFrom.After(last.Start.AddDate(0, 0, 3).Add(12*time.Hour)) && !cur.NotReplayed &&
		(cur.Firings > 0 || cur.Incidents > 0) {
		v.SoFar = soFarText(l, cur)
	}
	sc := o.schedules(t.o.Hours)
	asleep, sleeps := sc.asleepNote(l, t, team, s.cfg.Loc), sc.asleepHours(l, t, team, s.cfg.Loc)
	// Once notifications come, woken for nothing counts them: a
	// notification, unlike a firing, is a person woken.
	since := ""
	if first, ok, err := s.woken(ctx, t, o, team, byWeek); err != nil {
		return nil, err
	} else if ok && asleep != "" {
		since = first.In(s.cfg.Loc).Format("2006-01-02")
		asleep = tr(l, "notifications, counted since %s", since)
		if s.notifies() {
			// Pages, which ring a phone, not every notification: recorded
			// where they were, worked out where none were.
			if p, err := s.notified(ctx); err == nil {
				asleep = tr(l, "pages, %s, counted since %s", tr(l, basisPhrase(p.basisOverall())), since)
			}
		}
	}
	if v.Deploys, err = s.l.HasDeploys(ctx); err != nil {
		return nil, err
	}
	// Firings of rules judged only by signals that keep no record are
	// said apart: reading their signals never judges them.
	other := last.Unjudged - last.unjudgedSignal
	v.NoRecord = last.NoDay && (last.unjudgedSignal == 0 || other > 0)
	if !last.NoDay && other > 0 {
		v.SomeUnjudged, v.OfFirings = other, last.Firings
	}
	if last.unjudgedSignal > 0 {
		v.NoSignal, v.NoSignalOf = last.unjudgedSignal, last.Firings
	}
	var extra []extraTile
	if t.shown() {
		extra = append(extra, extraTile{label: "Pages nobody answered", of: tr(l, "of %d pages", last.Pages),
			val: func(w *weekView) (float64, bool) { return float64(w.Unanswered), true }, href: "/firings?response=unanswered", more: "The firings nobody answered"})
	}
	switch {
	case replayedFrom.IsZero():
		if tried {
			v.Replay = "none"
		}
	case last.NotReplayed:
		v.Replay = "before"
	case replayedFrom.After(last.Start):
		v.Replay = "part"
	}
	v.ReplayFrom = replayedFrom
	if !last.NotReplayed && !last.NoRecord && last.Noisy > 0 && last.Firings > 0 {
		v.Headline = headline(l, last)
	}
	v.Tiles = s.tiles(l, ws, last, before, asleep, sleeps, since, v.Deploys, func() (int, int) {
		return t.refireWeeks(t.weeks, func(int64) bool { return true }) // the team's, when one is picked
	}, extra...)
	if s.checking() {
		// Only a week checked to its end: one checked in part says less than
		// it seems to.
		to, err := s.l.CheckedTo(ctx)
		if err != nil {
			return nil, err
		}
		if !to.Before(v.To) {
			in := func(rule string) bool { return team == nil || o.rule[rule] == team.ID }
			all, err := s.l.CheckTotal(ctx, v.From, v.To, in)
			if err != nil {
				return nil, err
			}
			cs, err := s.l.Checks(ctx, v.From, v.To)
			if err != nil {
				return nil, err
			}
			v.Check = weekCheckOf(all, cs, s.differs(), in)
		}
	}
	drill(v.Tiles, last.Start.In(s.cfg.Loc).Format("2006-01-02"))
	if _, ok := last.precision(); ok {
		// The precision is judged against the incidents written down for
		// the week, the same count the weeks' table gives.
		for i := range v.Tiles {
			if v.Tiles[i].key == "Precision" {
				v.Tiles[i].BasisHref = "/incidents?week=" + last.Start.In(s.cfg.Loc).Format("2006-01-02")
				v.Tiles[i].Basis, v.Tiles[i].BasisNone = precisionBasis(l, last.Incidents)
			}
		}
	}
	if p, ok := last.precision(); ok && p < noisyAt(t.o).Precision {
		for i := range v.Tiles {
			if v.Tiles[i].key == "Precision" {
				v.Tiles[i].Under = tr(l, "under the noisy line, %s", percentOf(noisyAt(t.o).Precision))
				// A rise to a level under the noisy line isn't good news.
				v.Tiles[i].Better = false
			}
		}
	}
	v.TilesFirst, v.TilesRest = splitTiles(v.Tiles)
	if v.Marks, err = s.marksOf(ctx, r.URL.Query(), t, o, team, ws, v.Deploys); err != nil {
		return nil, err
	}
	if v.Marked, err = s.markedTile(ctx, t, team, l); err != nil {
		return nil, err
	}
	v.ByNothing = t.o.Signals.NotJudgedRules()
	v.Stones = stonesChart(l, ws, s.cfg.Loc, v.ByNothing)
	v.Precision = precisionChart(l, ws, s.cfg.Loc, noisyAt(t.o).Precision)
	v.Incidents = incidentsChart(l, ws, s.cfg.Loc)
	for i := len(ws) - 1; i >= 0; i-- {
		if !first.IsZero() && !ws[i].Start.Before(s.l.Midnight(ledger.Week(s.l.Day(first)))) {
			v.Weeks = append(v.Weeks, *ws[i])
		}
	}

	lines, silent, err := s.ruleLines(ctx, l, t, 4)
	if err != nil {
		return nil, err
	}
	v.Heat, v.HeatWeeks, v.HeatLeft = s.heat(l, t, lines)
	// Six rules lead; the rest are in a disclosure.
	if len(v.Heat) > heatShown {
		v.Heat, v.HeatRest = v.Heat[:heatShown], v.Heat[heatShown:]
	}
	reviews, err := s.reviews(ctx, "", 1)
	if err != nil {
		return nil, err
	}
	if len(reviews) > 0 {
		v.Review = &reviews[0]
	}
	if team != nil {
		silent = slices.DeleteFunc(silent, func(name string) bool { return o.rule[name] != team.ID })
	}
	open, err := s.openTasks(ctx, team)
	if err != nil {
		return nil, err
	}
	v.Tasks = s.taskLines(o, open)
	look, err := s.lookActions(ctx, l, lookIn{t: t, o: o, team: team, lines: lines, silent: silent, missed: missed, undecided: undecided,
		replayedFrom: replayedFrom, v: v, open: open})
	if err != nil {
		return nil, err
	}
	v.Goals, v.Actions = look.goals, look.actions
	s.mayTask(r, o, v.Actions)
	// Those about one rule are one item; the page shows eight of them.
	v.Items = groupActions(v.Actions)
	v.Items = v.Items[:min(len(v.Items), actionsShown)]
	sayWhys(v.Items)
	v.Actions = v.Actions[:0:0]
	for _, it := range v.Items {
		v.Actions = append(v.Actions, it.Lines...)
	}
	// Three items lead; the rest are in a disclosure.
	if len(v.Items) > itemsShown {
		v.Items, v.ItemsRest = v.Items[:itemsShown], v.Items[itemsShown:]
	}
	if len(v.Tasks) > 6 {
		v.Tasks = v.Tasks[:6]
	}
	out, err := s.outcomes(ctx)
	if err != nil {
		return nil, err
	}
	v.Outcomes, v.OutcomesAll = outcomeLines(l, out), team != nil
	v.After = s.afterChanges(l, o, team, out)
	waits, err := s.unfinished(ctx)
	if err != nil {
		return nil, err
	}
	v.Fixes = fixCards(l, v.Items, lines, look.span, waits)
	if v.Sheet, err = s.sheet(ctx, l, &v, sheetIn{t: t, o: o, team: team, incs: incs, last: last,
		replayedFrom: replayedFrom, tried: tried}); err != nil {
		return nil, err
	}
	if s.role(r) < editor {
		for i, c := range v.Fixes {
			if c.ProposeFor != "" {
				v.Fixes[i].TeamPropose, _ = s.teamProposes(r, c.Rule)
			}
		}
	}
	v.Status = s.statusOf(l, &v, last, missed, t.o, replayedFrom.IsZero() && tried)
	if v.MovedVerdicts, err = s.movedCount(r); err != nil {
		return nil, err
	}
	return v, nil
}

// MissedSince says an incident on the board was missed after the week the
// overview shows: the board is then open.
func (d dashboard) MissedSince() bool {
	return d.Board != nil && slices.ContainsFunc(d.Board.MissedAt, func(at time.Time) bool { return !at.Before(d.To) })
}

// movedCount is how many of people's verdicts are to be looked at again,
// as the reader of r may say them again: an admin, every one, and how
// many of them are older than 14 days; an editor, those of the last 14
// days'; anyone else, none. Nil for none.
type movedCount struct{ Recent, Old int }

func (s *Server) movedCount(r *http.Request) (*movedCount, error) {
	role := s.role(r)
	if role < editor && len(s.editsTeams(r)) == 0 {
		return nil, nil
	}
	vs, old, err := s.l.MovedVerdicts(r.Context(), ledger.MaxMovedShown, s.now().Add(-ledger.VerdictAge))
	if err != nil {
		return nil, err
	}
	c := movedCount{Recent: len(vs) - old}
	if role == admin {
		c.Old = old
	}
	if c.Recent+c.Old == 0 {
		return nil, nil
	}
	return &c, nil
}

// outcomeLines are the outcomes in short, for the overview.
func outcomeLines(l string, out *outcomes) []outcomeLine {
	var lines []outcomeLine
	e, u := out.Effect, out.Use
	switch {
	case e.Fewer > 0:
		lines = append(lines, outcomeLine{Text: trCount(l, e.Fewer, 0, "1 fewer firing since the rule changes than at their rates before", "%d fewer firings since the rule changes than at their rates before", e.Fewer)})
	case e.Fewer < 0:
		lines = append(lines, outcomeLine{Text: trCount(l, -e.Fewer, 0, "1 more firing since the rule changes than at their rates before", "%d more firings since the rule changes than at their rates before", -e.Fewer)})
	}
	if e.Measured > 0 {
		lines = append(lines, outcomeLine{Text: trCount(l, e.Measured, 1, "%d of 1 change measured came out as predicted", "%d of %d changes measured came out as predicted", e.AsPredicted, e.Measured)})
	}
	if out.Record.Quiet {
		lines = append(lines, outcomeLine{Text: tr(l, "No incident written down in two weeks or more: check they are still being written down."), Warn: true})
	}
	if u.Suggested > 0 {
		lines = append(lines, outcomeLine{Text: trCount(l, u.Suggested, 1, "%d of 1 suggestion acted on", "%d of %d suggestions acted on", u.ActedOn, u.Suggested)})
	}
	switch {
	case u.People > 0 && u.Edits == 1:
		lines = append(lines, outcomeLine{Text: tr(l, "1 edit in four weeks, by 1 person")})
	case u.People > 0:
		lines = append(lines, outcomeLine{Text: trCount(l, u.People, 1, "%d edits in four weeks, by 1 person", "%d edits in four weeks, by %d people", u.Edits, u.People)})
	default:
		lines = append(lines, outcomeLine{Text: trCount(l, u.Edits, 0, "1 edit in four weeks", "%d edits in four weeks", u.Edits)})
	}
	return lines
}

// tiles are the headline numbers.
// asleep is what the tile of firings while people slept counts, hours when
// people sleep alone, which a tile that doesn't know whether they caught
// anything says in place of it.
// extraTile is a tile the overview has once something is kept: its label,
// its number for a week, what it is of, and the list that makes it.
type extraTile struct {
	label, of  string
	val        func(*weekView) (float64, bool)
	href, more string
}

func (s *Server) tiles(l string, ws []*weekView, last, before *weekView, asleep, hours, since string, deploys bool, refired func() (int, int), extra ...extraTile) []tile {
	var out []tile
	add := func(label string, val func(*weekView) (float64, bool), show func(float64) string, delta func(a, b float64) (bool, string), better int, of string) {
		x := tile{Label: tr(l, label), Value: "–", Of: of, key: label}
		inner := val
		val = func(w *weekView) (float64, bool) {
			if w.NotReplayed {
				return 0, false
			}
			return inner(w)
		}
		if last.NotReplayed {
			x.Of = tr(l, "not backtested")
		}
		if a, ok := val(last); ok {
			x.Value = noPlus(show(a))
			// A change is one between the numbers shown: two that show
			// the same are "as the week before", neither better nor worse.
			if b, ok := val(before); ok && show(a) != show(b) {
				up, amount := delta(a, b)
				x.Delta = upFrom(l, up, amount, noPlus(show(b)))
				if label == "Time to catch" {
					// A time is said before or after the incident began,
					// so the change is later or earlier, and the week
					// before is said with its own side.
					x.Delta = tr(l, "Earlier by %[1]s (the week before: %[2]s)", amount, show(b))
					if up {
						x.Delta = tr(l, "Later by %[1]s (the week before: %[2]s)", amount, show(b))
					}
				}
				x.Better = better != 0 && (a-b)*float64(better) > 0
				x.Worse = better != 0 && (a-b)*float64(better) < 0
			} else if ok {
				x.Delta = tr(l, "as the week before")
			}
		}
		var ys []float64
		var has []bool
		var vals []string
		for _, w := range ws[:len(ws)-1] { // whole weeks
			y, ok := val(w)
			ys = append(ys, y)
			has = append(has, ok)
			if ok {
				vals = append(vals, noPlus(show(y)))
			} else {
				vals = append(vals, "–")
			}
		}
		if weeksKnown(has) >= trendWeeks {
			x.Spark, x.DotX, x.DotY, x.Has = sparkline(ys, has)
		}
		x.Values = strings.Join(vals, ", ")
		out = append(out, x)
	}
	pct := func(f float64) string { return shareText(f, 0) }
	count := func(f float64) string { return numText(l, int(f)) }
	// With no record, what isn't known says so, in short: the notice
	// above the tiles says why, once.
	caught, unjudged := tr(l, "of firings caught something"), ""
	if last.Unjudged > 0 {
		caught = tr(l, "of the firings judged caught something")
	}
	if last.NoRecord {
		caught = tr(l, "not known: no record")
		unjudged = caught
	}
	if last.WhiteDepends > 0 && !last.NoRecord {
		caught = tr(l, "of firings caught something, %d of them only by the service graph", last.WhiteDepends)
	}
	add("Precision", func(w *weekView) (float64, bool) { return w.precision() }, pct,
		func(a, b float64) (bool, string) { return ptChange(l, a, b) }, +1, caught)
	excused := ""
	if last.Excused > 0 {
		excused = tr(l, "%d more excused by quiet windows", last.Excused)
	}
	add("Firings", func(w *weekView) (float64, bool) { return float64(w.Firings), true }, count,
		func(a, b float64) (bool, string) { return countChange(a, b) }, 0, excused)
	add("Incidents missed", func(w *weekView) (float64, bool) { return float64(w.Missed), true }, count,
		countChange, -1, tr(l, "of %d", last.Incidents))
	// A median below nothing is of firings that came before the incident
	// began: its minus is kept ("-5m"), and the tile says which way it lies.
	caughtBy := tr(l, "median, by a rule that isn't noisy")
	if d, ok := last.median(); ok && d < 0 {
		caughtBy = tr(l, "median, before the incident began, by a rule that isn't noisy")
	}
	add("Time to catch", func(w *weekView) (float64, bool) {
		d, ok := w.median()
		return d.Seconds(), ok
	}, func(f float64) string { return leadText(l, -time.Duration(f)*time.Second) },
		func(a, b float64) (bool, string) {
			// Of the times as shown: each cut to the unit it is shown in
			// (whole minutes from an hour on, as verdict.Delay does, else
			// whole seconds), then taken from the other.
			shown := func(f float64) time.Duration {
				v := time.Duration(f) * time.Second
				if v >= time.Hour || v <= -time.Hour {
					return v.Truncate(time.Minute)
				}
				return v
			}
			d := shown(a) - shown(b)
			return d > 0, unsigned(verdict.Delay(d))
		}, -1, caughtBy)
	add("Noisy rules", func(w *weekView) (float64, bool) { return float64(w.Noisy), !w.NoRecord }, count,
		countChange, -1, unjudged)
	if asleep != "" {
		// With no record, whether a firing woke people for nothing isn't
		// known, as its precision isn't: a week with none shows no number,
		// and says how many came while people slept. A week of
		// notifications alone, for a firing begun before it, is one too.
		unknown := func(w *weekView) bool { return !w.Kept && w.Asleep > 0 }
		switch {
		case last.Uncounted:
			if last.NoRecord {
				asleep = tr(l, "firings while people slept, %s, with no incident written down to judge them by", hours)
			}
		case unknown(last) && last.NoRecord && since != "" && s.notifies():
			asleep = trCount(l, last.Asleep, 0, "not known: no record; 1 page came while people slept that week (counted since %s)", "not known: no record; %d pages came while people slept that week (counted since %s)", last.Asleep, since)
		case unknown(last) && last.NoRecord && since != "":
			asleep = trCount(l, last.Asleep, 0, "not known: no record; 1 notification came while people slept that week (counted since %s)", "not known: no record; %d notifications came while people slept that week (counted since %s)", last.Asleep, since)
		case unknown(last) && last.NoRecord:
			asleep = tr(l, "not known: no record; %d came while people slept (%s)", last.Asleep, hours)
		case unknown(last) && since != "" && s.notifies():
			asleep = trCount(l, last.Asleep, 0, "not known: no incident written down to judge its firings by; 1 page came while people slept that week (counted since %s)", "not known: no incident written down to judge their firings by; %d pages came while people slept that week (counted since %s)", last.Asleep, since)
		case unknown(last) && since != "":
			asleep = trCount(l, last.Asleep, 0, "not known: no incident written down to judge its firings by; 1 notification came while people slept that week (counted since %s)", "not known: no incident written down to judge their firings by; %d notifications came while people slept that week (counted since %s)", last.Asleep, since)
		case unknown(last):
			asleep = tr(l, "not known: no incident written down to judge them by; %d came while people slept (%s)", last.Asleep, hours)
		}
		add("Woken for nothing", func(w *weekView) (float64, bool) { return float64(w.Asleep), !w.Uncounted && !unknown(w) }, count,
			countChange, -1, asleep)
	}
	// Re-fires: how many, and in how many of the whole weeks shown, for a
	// team that keeps to none a week.
	weeksOf := ""
	if with, of := refired(); of > 0 {
		weeksOf = tr(l, "%d of the last %d whole weeks had one", with, of)
	}
	// More re-fires are told, not called worse: an alert that re-fires may
	// be one that really went off again, a restart say (docs/design/ui.md).
	add("Refired", func(w *weekView) (float64, bool) { return float64(w.Refired), true }, count,
		countChange, 0, weeksOf)
	if deploys {
		add("During deploys", func(w *weekView) (float64, bool) { return float64(w.Deploys), true }, count,
			countChange, 0, tr(l, "firings; precision %s without them", last.Without()))
	}
	// What was done about the firings: the pages nobody answered, fewer being
	// better, linked to the alert history picked by it.
	for _, e := range extra {
		add(e.label, e.val, count, countChange, -1, e.of)
		out[len(out)-1].Href, out[len(out)-1].More = e.href, e.more
	}
	return out
}

// noPlus is a number as shown without the plus a time's has: "4m", not
// "+4m". A time below nothing keeps its minus: a median of firings that
// came before the incident began, as the tile says.
func noPlus(s string) string { return strings.TrimPrefix(s, "+") }

// unsigned is an amount without its sign, the change's direction being
// said in words.
func unsigned(s string) string { return strings.TrimLeft(s, "+-") }

// upFrom is how a headline number's change is said (docs/design/ui.md,
// "How a change reads"): its amount first, what it was second, so that a
// language can order them as it does.
func upFrom(l string, up bool, amount, was string) string {
	if up {
		return tr(l, "Up %[1]s from %[2]s the week before", amount, was)
	}
	return tr(l, "Down %[1]s from %[2]s the week before", amount, was)
}

// upBy is the same without what it was, for a number that says so
// beside itself.
func upBy(l string, up bool, amount string) string {
	if up {
		return tr(l, "Up %s", amount)
	}
	return tr(l, "Down %s", amount)
}

// ptChange is how far a share went, in points, from b to a: of the whole
// percents shown ("%.0f%%" rounds half to even), so the change is that
// between the two shares as they read, never 0 pt between two that
// differ. Whether it went up, and the amount unsigned.
func ptChange(l string, a, b float64) (bool, string) {
	n := math.RoundToEven(100*a) - math.RoundToEven(100*b)
	return n > 0, tr(l, "%s pt", fmt.Sprintf("%.0f", math.Abs(n)))
}

// countChange is how far a count went, from b to a, as the counts read:
// a number of them, not a share of b.
func countChange(a, b float64) (bool, string) {
	n := math.RoundToEven(a) - math.RoundToEven(b)
	return n > 0, fmt.Sprintf("%.0f", math.Abs(n))
}

// trendWeeks is the whole weeks in a row a tile's trend needs: with one or two it
// is a dot or a line between two, which the change under the number says.
const trendWeeks = 3

// weeksKnown is the most weeks in a row with a value: a line is drawn
// through those alone, and stops at a week that isn't known.
func weeksKnown(has []bool) int {
	n, most := 0, 0
	for _, ok := range has {
		if n++; !ok {
			n = 0
		}
		most = max(most, n)
	}
	return most
}

// Trends says some tile draws its trend, which the lede then explains.
func (v dashboard) Trends() bool {
	return slices.ContainsFunc(v.Tiles, func(t tile) bool { return t.Spark != "" })
}

// sparkline draws the values that are there as a line, and where it ends.
func sparkline(ys []float64, has []bool) (string, float64, float64, bool) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for i, y := range ys {
		if has[i] {
			lo, hi = min(lo, y), max(hi, y)
		}
	}
	if math.IsInf(lo, 1) {
		return "", 0, 0, false
	}
	// The scale starts at zero: 5 to 7 isn't a doubling. Times below nothing
	// (before the incident began) keep theirs.
	lo = min(lo, 0)
	if hi <= lo {
		hi = lo + 1
	}
	var b strings.Builder
	var x, y float64
	pen := "M"
	for i, v := range ys {
		if !has[i] {
			pen = "M"
			continue
		}
		x = 2 + float64(i)*(sparkW-4)/float64(max(len(ys)-1, 1))
		y = 2 + (sparkH-4)*(1-(v-lo)/(hi-lo))
		fmt.Fprintf(&b, "%s%.1f %.1f ", pen, x, y)
		pen = "L"
	}
	return strings.TrimSpace(b.String()), x, y, has[len(has)-1]
}

// niceTicks are round ticks from 0 up to at least top.
func niceTicks(top float64) (float64, []float64) {
	if top <= 0 {
		top = 1
	}
	step := math.Pow(10, math.Floor(math.Log10(top/4)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if top/(step*m) <= 4 {
			step *= m
			break
		}
	}
	end := math.Ceil(top/step) * step
	var out []float64
	for v := 0.0; v <= end+step/2; v += step {
		out = append(out, v)
	}
	return end, out
}

// columnPath is a column from the baseline up, its data end rounded.
func columnPath(x, w, bottom, top float64, round bool) string {
	if bottom-top < 0.5 {
		return ""
	}
	r := min(4.0, w/2, bottom-top)
	if !round {
		return fmt.Sprintf("M%.1f %.1fV%.1fH%.1fV%.1fZ", x, bottom, top, x+w, bottom)
	}
	return fmt.Sprintf("M%.1f %.1fV%.1fQ%.1f %.1f %.1f %.1fH%.1fQ%.1f %.1f %.1f %.1fV%.1fZ",
		x, bottom, top+r, x, top, x+r, top, x+w-r, x+w, top, x+w, top+r, bottom)
}

// stacked lays out a column chart of stacked parts, the first at the
// baseline.
func stacked(l string, ws []*weekView, loc *time.Location, parts func(*weekView) []int, classes, names []string) columnChart {
	most := 0
	for _, w := range ws {
		n := 0
		for _, v := range parts(w) {
			n += v
		}
		most = max(most, n)
	}
	end, ticks := niceTicks(float64(most))
	if most < 4 {
		// Counts this small are ticked one by one, not by fractions.
		end, ticks = float64(max(most, 1)), nil
		for v := 0; v <= max(most, 1); v++ {
			ticks = append(ticks, float64(v))
		}
	}
	plotW, plotH := chartW-plotL-plotR, chartH-plotT-plotB
	base := plotT + plotH
	band := plotW / float64(len(ws))
	cw := min(maxColumn, band*0.6)
	c := columnChart{Base: base}
	for _, v := range ticks {
		c.Ticks = append(c.Ticks, tick{Y: base - plotH*v/end, Label: compact(v)})
	}
	for i, w := range ws {
		x := plotL + band*float64(i) + (band-cw)/2
		col := column{X: x, W: cw, Mid: x + cw/2, Label: w.Start.In(loc).Format("01-02"), Changed: w.Changed, Current: w.Current,
			NotReplayed: w.NotReplayed, Title: tr(l, "not backtested"), Days: w.Days,
			Alt: (len(ws)-1-i)%2 == 1, Deploys: w.DeployMark, Quiet: w.Quiet, Band: plotL + band*float64(i) + 1, BandW: band - 2}
		ps := parts(w)
		top := len(ps) - 1
		for top >= 0 && ps[top] == 0 {
			top--
		}
		y := base
		for j, n := range ps {
			if n == 0 {
				continue
			}
			// Some week has firings not judged: the legend names them, and
			// the table has their column, however little of them is drawn.
			c.Unjudged = c.Unjudged || classes[j] == "unjudged"
			h := plotH * float64(n) / end
			lo := y
			if y < base {
				lo -= gap // the surface between two parts
			}
			hi := y - h
			if p := columnPath(x, cw, lo, hi, j == top); p != "" {
				class, title := classes[j], tr(l, "week of %s: %d %s", w.Start.In(loc).Format("2006-01-02"), n, tr(l, names[j]))
				if w.Current && w.Days > 0 {
					class += " partial"
					title += " " + tr(l, "(so far, %d of 7 days)", w.Days)
				}
				col.Segments = append(col.Segments, segment{class, p, title})
			}
			y = hi
		}
		if w.Current {
			c.Days = w.Days
		}
		c.Columns = append(c.Columns, col)
		c.Changed, c.Deploys, c.Quiet = c.Changed || col.Changed, c.Deploys || col.Deploys > 0, c.Quiet || col.Quiet
	}
	return c
}

func compact(v float64) string {
	switch {
	case v >= 10000:
		return fmt.Sprintf("%.0fK", v/1000)
	case v == math.Trunc(v):
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

func stonesChart(l string, ws []*weekView, loc *time.Location, byNothing bool) columnChart {
	return stacked(l, ws, loc, func(w *weekView) []int { return []int{w.White, w.Nothing(), w.NotJudged()} },
		[]string{"caught", "nothing", "unjudged"}, []string{"caught something", "caught nothing", notJudgedKey(byNothing)})
}

// notJudgedKey is the legend's name for the firings not judged: for want
// of a record, or, where some rule entry judges its rules by nothing, for
// that too.
func notJudgedKey(byNothing bool) string {
	if byNothing {
		return "not judged: no record, or judged by nothing"
	}
	return "not judged: no record"
}

func incidentsChart(l string, ws []*weekView, loc *time.Location) columnChart {
	return stacked(l, ws, loc, func(w *weekView) []int { return []int{w.Caught, w.NoisyOnly, w.Missed} },
		[]string{"caught", "warn", "bad"}, []string{"caught", "caught only by noisy rules", "missed"})
}

func precisionChart(l string, ws []*weekView, loc *time.Location, noisy float64) lineChart {
	top := 0.0
	for _, w := range ws {
		if p, ok := w.precision(); ok {
			top = max(top, p)
		}
	}
	// The axis reaches the noisy line, however low the weeks are: what a
	// week's precision is to be read against.
	end, ticks := niceTicks(100 * max(top, noisy))
	if end < 10 {
		end, ticks = 10, []float64{0, 5, 10}
	}
	plotW, plotH := chartW-plotL-plotR, chartH-plotT-plotB
	base := plotT + plotH
	band := plotW / float64(len(ws))
	c := lineChart{Base: base}
	if noisy > 0 {
		c.HasNoisy, c.NoisyY, c.NoisyLabel = true, base-plotH*100*noisy/end, tr(l, "noisy line, %s", percentOf(noisy))
	}
	for _, v := range ticks {
		c.Ticks = append(c.Ticks, tick{Y: base - plotH*v/end, Label: compact(v) + "%"})
	}
	var b strings.Builder
	pen := "M"
	var last *point // the last whole week's point
	for i, w := range ws {
		x := plotL + band*float64(i) + band/2
		c.Labels = append(c.Labels, column{X: x, Mid: x, Label: w.Start.In(loc).Format("01-02"), Current: w.Current, Alt: (len(ws)-1-i)%2 == 1,
			NotReplayed: w.NotReplayed, Title: tr(l, "not backtested")})
		c.Fired = c.Fired || w.Firings > 0
		if w.Current {
			c.Days = w.Days
		}
		p, ok := w.precision()
		if !ok {
			pen = "M"
			continue
		}
		y := base - plotH*100*p/end
		title := trCount(l, w.Firings, 2, "week of %s: %.0f%% of 1 firing caught something", "week of %s: %.0f%% of %d firings caught something", w.Start.In(loc).Format("2006-01-02"), 100*p, w.Firings)
		if w.Current {
			// The week still going is drawn apart: a dashed step from the
			// last whole week, and a hollow point, with no label of its own.
			title += " " + tr(l, "(so far, %d of 7 days)", w.Days)
			if last != nil && pen == "L" {
				c.Partial = fmt.Sprintf("M%.1f %.1f L%.1f %.1f", last.X, last.Y, x, y)
			}
			c.PartialPoint = &point{x, y, title}
			if !c.HasPoints {
				c.End, c.EndLabel, c.HasPoints = point{x, y, title}, shareText(p, 0), true
			}
			continue
		}
		fmt.Fprintf(&b, "%s%.1f %.1f ", pen, x, y)
		pen = "L"
		c.Points = append(c.Points, point{x, y, title})
		last = &c.Points[len(c.Points)-1]
		c.End, c.EndLabel = point{x, y, title}, shareText(p, 0)
		c.HasPoints = true
	}
	c.Path = strings.TrimSpace(b.String())
	return c
}

// heat is the noisiest rules of the last four weeks, their black stones
// week by week, in five steps of the one hue: those of weeks with a record
// alone, as with none a black stone caught nothing written down, which is
// no noise known. left says some weeks' were left out.
func (s *Server) heat(l string, t *tallies, lines []ruleLine) (rows []heatRow, labels []heatHead, left bool) {
	var days []string
	for i, w := range t.weeks {
		d := s.l.Midnight(w).In(s.cfg.Loc).Format("01-02")
		days = append(days, d)
		labels = append(labels, heatHead{Label: d, Partial: i == len(t.weeks)-1})
	}
	black := func(w, id int64) int { return t.judged(w, id).Black() }
	// The heatRows with the most black stones judged, whatever they had
	// besides with no record.
	for _, l := range lines {
		left = left || l.Unjudged > 0
		if judged := l.Black - l.Unjudged; judged > 0 {
			rows = append(rows, heatRow{Name: l.Name, Black: judged, Episodes: l.Episodes, Counted: l.EpisodesCounted})
		}
	}
	slices.SortStableFunc(rows, func(a, b heatRow) int { return b.Black - a.Black })
	rows = rows[:min(len(rows), heatRows)]
	ids := make([]int64, len(rows))
	// The scale is of the whole weeks: the week still going has had only
	// some of its days, and would set a scale its own firings can't reach.
	most := 1
	for i, r := range rows {
		ids[i] = t.id(r.Name)
		for _, w := range t.weeks[:len(t.weeks)-1] {
			most = max(most, black(w, ids[i]))
		}
	}
	for i := range rows {
		for j, w := range t.weeks {
			partial := j == len(t.weeks)-1
			x := t.by[w][ids[i]]
			if jx := t.judged(w, ids[i]); jx.Firings == 0 && x.Firings > 0 {
				rows[i].Cells = append(rows[i].Cells, heatCell{Class: "h0", Partial: partial,
					Title: tr(l, "%s, week of %s: %d fired with no incident written down to judge them by", rows[i].Name, days[j], x.Firings)})
				continue
			} else {
				x = jx // of a week judged in part, its judged firings
			}
			class := "h0"
			if n := x.Black(); n > 0 {
				// Five steps, by the square root: a few noisy weeks
				// shouldn't wash out the rest.
				class = fmt.Sprintf("h%d", 1+min(4, int(5*math.Sqrt(float64(min(n, most))/float64(most))-1e-9)))
			}
			title := tr(l, "%s, week of %s: %d caught nothing, %d caught something", rows[i].Name, days[j], x.Black(), x.White)
			if partial {
				title += " " + tr(l, "(so far)")
			}
			rows[i].Cells = append(rows[i].Cells, heatCell{Class: class, Title: title, Partial: partial, Black: x.Black()})
		}
	}
	return rows, labels, left
}

// actions are what to look at this week, the most telling first: the
// rules the last digest found firing often with no record to judge them
// by, those that went well past their bound most first; then, when the
// four weeks' record isn't kept (noRecord), that, as nothing else is
// judged.
func (s *Server) actions(l string, lines []ruleLine, silent []string, silentSince string, missed []ledger.Incident, undecided int, noRecord bool, suggestWindow string) []action {
	var out []action
	md := func(t time.Time) string { return t.In(s.cfg.Loc).Format("01-02") }
	fourWeeks := tr(l, "4 weeks")
	path := func(name string) string { return "/rules/" + url.PathEscape(name) }
	var unrec []*unrecordedView
	for _, x := range lines {
		if x.Unrecord != nil {
			unrec = append(unrec, x.Unrecord)
		}
	}
	slices.SortStableFunc(unrec, func(a, b *unrecordedView) int {
		if a.Clear != b.Clear {
			return b.Clear - a.Clear
		}
		if a.Firings != b.Firings {
			return b.Firings - a.Firings
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	for _, u := range unrec[:min(len(unrec), unrecordedShown)] {
		d := tr(l, "if they mattered, write them down; if not, fix what fires them")
		switch {
		case u.Events:
			d = tr(l, "each is an event its condition counts: if they mattered, write them down. A longer for would hide them.")
		case u.Clear > 0:
			d = tr(l, "%d went well past its bound, not a flicker at its edge: if they mattered, write them down. A longer for would hide them.", u.Clear)
		}
		out = append(out, action{Text: trCount(l, u.Firings, 1, "%s fired once with no incident written down", "%s fired %d times with no incident written down", u.Rule, u.Firings), Detail: d, Href: path(u.Rule),
			Kind: "tune", Rule: u.Rule, Title: tr(l, "Find out why %s fires", u.Rule), Count: u.Firings, CountHref: s.ruleFirings(u.Rule, u.Week, s.l.Midnight(s.l.Day(u.Week)+7)),
			Reason: trCount(l, u.Firings, 0, "fired once, with no incident written down", "fired %d times, none with an incident written down", u.Firings), Window: tr(l, "week of %s", md(u.Week)), Do: d})
	}
	if noRecord && slices.ContainsFunc(lines, func(x ruleLine) bool { return x.Firings > 0 }) {
		out = append(out, action{Text: tr(l, "No incident written down to judge the firings by"),
			Detail: tr(l, "in the last four weeks or the two before them: write incidents down, or mark the firings that were real."),
			Href:   "/incidents", Name: tr(l, "Incidents to judge by"), Reason: tr(l, "none written down, so no firing is judged"),
			Window: tr(l, "4 weeks and the 2 before"), Do: tr(l, "write incidents down, or mark the firings that were real")})
	}
	// What speaks of four weeks links to the rule's page over them.
	four := func(name string) string { return path(name) + "?weeks=4" }
	// A rule said above isn't said again.
	for _, x := range lines {
		if x.Suggestion != "" && x.Unrecord == nil {
			out = append(out, action{Text: tr(l, "Quiet %s", x.Name), Detail: x.Suggestion, Href: path(x.Name),
				Kind: "tune", Rule: x.Name, Title: tr(l, "Quiet %s", x.Name) + ": " + x.Suggestion,
				Reason: x.Suggestion, Window: suggestWindow, Do: tr(l, "quiet it with a longer for"), Longer: x.Longer})
		}
	}
	for _, x := range lines {
		if x.Noisy && x.Suggestion == "" && x.Unrecord == nil {
			d := trCount(l, x.Firings, 0, "fired once in four weeks, %d caught something", "fired %d times in four weeks, %d caught something", x.Firings, x.White)
			if x.Streak > 1 {
				d += tr(l, "; noisy %d weeks running", x.Streak)
			}
			out = append(out, action{Text: tr(l, "Look at %s", x.Name), Detail: d, Href: four(x.Name),
				Kind: "tune", Rule: x.Name, Title: tr(l, "Tune %s", x.Name),
				Reason: d, Window: fourWeeks, Do: tr(l, "look at what fires it, and tune it"), Count: x.Firings, CountHref: four(x.Name) + "&tab=firings", Noisy: true})
		}
	}
	sort.SliceStable(missed, func(a, b int) bool { return missed[a].Start.After(missed[b].Start) })
	for i, in := range missed {
		if i == missedShownInActions {
			out = append(out, action{Text: trCount(l, len(missed)-i, 0, "1 more incident no alert caught", "%d more incidents no alert caught", len(missed)-i), Detail: tr(l, "in the last four weeks"), Href: "/incidents",
				Name: tr(l, "Incidents no alert caught"), Reason: tr(l, "%d more", len(missed)-i), Window: fourWeeks, Do: tr(l, "open the list"), About: "missed"})
			break
		}
		in = shown(l, in)
		name := in.ID
		if in.Title != "" {
			name += " " + in.Title
		}
		out = append(out, action{Text: tr(l, "No alert caught %s", name), Detail: tr(l, "%s: whether to add a rule that catches it, or lower a threshold", in.Start.In(s.cfg.Loc).Format("2006-01-02 15:04")),
			Href: "/incidents/" + url.PathEscape(in.ID), Kind: "write", Incident: in.ID, Title: tr(l, "A rule for %s", in.ID),
			Name: name, Reason: tr(l, "no alert caught it"), Window: in.Start.In(s.cfg.Loc).Format("01-02 15:04"),
			Do: tr(l, "add a rule that catches it, or lower a threshold"), About: "missed"})
	}
	if undecided > 0 {
		out = append(out, action{Text: trCount(l, undecided, 0, "Decide on 1 impact window", "Decide on %d impact windows", undecided), Detail: tr(l, "confirm the real ones, dismiss the rest: the verdict sharpens either way"), Href: "/incidents",
			Name: tr(l, "Impact windows"), Reason: tr(l, "%d wait for a decision", undecided), Window: fourWeeks,
			Do: tr(l, "confirm the real ones, dismiss the rest: the verdict sharpens either way"), About: "impact"})
	}
	for _, x := range lines {
		if x.Spare {
			out = append(out, action{Text: tr(l, "Check %s still earns its place", x.Name),
				Detail: trCount(l, x.Incidents, 0, "caught 1 incident in four weeks; another rule caught it as soon, at the same severity or above", "caught %d incidents in four weeks; another rule caught each as soon, at the same severity or above", x.Incidents),
				Href:   four(x.Name), Kind: "retire", Rule: x.Name, Title: tr(l, "Consider retiring %s", x.Name),
				Reason: trCount(l, x.Incidents, 0, "caught 1 incident, and another rule caught it as soon, at the same severity or above", "caught %d incidents, and another rule caught each as soon, at the same severity or above", x.Incidents),
				Window: fourWeeks, Do: tr(l, "consider retiring it")})
		}
	}
	if n := len(silent); n > 0 {
		var text string
		switch {
		case silentSince != "" && n == 1:
			text = tr(l, "1 rule never fired since %s", silentSince)
		case silentSince != "":
			text = tr(l, "%d rules never fired since %s", n, silentSince)
		case n == 1:
			text = tr(l, "1 rule never fired in twelve weeks")
		default:
			text = tr(l, "%d rules never fired in twelve weeks", n)
		}
		window := tr(l, "12 weeks")
		if silentSince != "" {
			window = tr(l, "since %s", silentSince[5:])
		}
		out = append(out, action{Text: text, Detail: tr(l, "check they are still needed and still watch something that is there"), Href: "/rules?weeks=12",
			Name: tr(l, "Rules that never fired"), Reason: text, Window: window, Do: tr(l, "check they are still needed and still watch something that is there")})
	}
	// Grouped by rule and cut to what the page shows, by the caller.
	return out[:min(len(out), actionsKept)]
}

// weekCheck is the replay beside what really fired over a week, as the
// dashboard says it.
type weekCheck struct {
	Share, Either int
	Differ        []string
}

// weekCheckOf is a week's check of the rules in, all told, with those that
// differ; nil when none was checked.
func weekCheckOf(all ledger.Check, cs map[string]ledger.Check, d Differs, in func(string) bool) *weekCheck {
	if all.Either() == 0 {
		return nil
	}
	return &weekCheck{Share: int(math.Round(all.Share() * 100)), Either: all.Either(), Differ: ledger.Differing(cs, in, d.N, d.Ratio)}
}

// mayTask says, of each action that would make a task, whether the reader
// may: an editor any, a team's editor one about their team's rule; and,
// for one they may not, why. Which disabled control says it, and which
// ones point at it, is sayWhys's, once the items shown are known.
func (s *Server) mayTask(r *http.Request, o *owners, as []action) {
	role, teams := s.role(r), s.editsTeams(r)
	for i := range as {
		a := &as[i]
		if a.Kind == "" || a.Task != 0 {
			continue
		}
		team, of := o.rule[a.Rule], a.Rule != ""
		if a.Goal != "" {
			team, of = a.GoalTeamID, true
		}
		switch {
		case role >= editor, len(teams) > 0 && of && team > 0 && slices.Contains(teams, team):
			a.May = true
			continue
		case len(teams) > 0 && of && team > 0:
			a.Why, a.WhyOf = "Only %s's editors", o.byID[team].Name
		case len(teams) > 0:
			a.Why = "Editors only"
		default:
			a.Why = cmpOr(s.why(r), "Editors only")
		}
	}
}

// sayWhys says, of the items shown, why each disabled control is: the
// first disabled for a reason says it (Said), the rest point at it
// (WhyID). Only an item's Off action has a control, and only the items
// shown are drawn, so it is worked out after the grouping and the cut, not
// over the actions before them: a reason said by an action that isn't
// drawn is said by no one.
func sayWhys(items []lookItem) {
	ids := map[string]string{}
	for _, it := range items {
		a := it.Off()
		if a == nil {
			continue
		}
		key := a.Why + "\x00" + a.WhyOf
		if id, ok := ids[key]; ok {
			a.WhyID = id
		} else {
			a.WhyID, a.Said = fmt.Sprintf("look-why-%d", len(ids)+1), true
			ids[key] = a.WhyID
		}
	}
}

// headline is the week's numbers in a sentence: how many firings its noisy
// rules made, and the incidents missed, with the numbers in bold.
func headline(l string, w *weekView) template.HTML {
	b := func(n int) string { return "<strong>" + strconv.Itoa(n) + "</strong>" }
	var said string
	switch {
	case w.Firings == 1:
		said = tr(l, "%s noisy rule made the week's only firing", b(w.Noisy))
	case w.Noisy == 1:
		said = tr(l, "%s noisy rule made %s of the week's %s firings", b(w.Noisy), b(w.NoisyFirings), b(w.Firings))
	default:
		said = tr(l, "%s noisy rules made %s of the week's %s firings", b(w.Noisy), b(w.NoisyFirings), b(w.Firings))
	}
	switch {
	case w.Missed == 1:
		return template.HTML(tr(l, "%s; %s.", said, tr(l, "%s incident missed", b(w.Missed))))
	case w.Missed > 1:
		return template.HTML(tr(l, "%s; %s.", said, tr(l, "%s incidents missed", b(w.Missed))))
	}
	return template.HTML(tr(l, "%s.", said))
}

// firstTiles are the tiles a page leads with, in their order: Time to
// catch takes the place of Woken for nothing where notifications aren't
// kept.
var firstTiles = []string{"Incidents missed", "Precision", "Noisy rules", "Woken for nothing", "Time to catch"}

// splitTiles are the tiles in two tiers: those it leads with, and the rest,
// each in the order it had.
func splitTiles(ts []tile) (first, rest []tile) {
	woken := slices.ContainsFunc(ts, func(t tile) bool { return t.key == "Woken for nothing" })
	for _, k := range firstTiles {
		if k == "Time to catch" && woken {
			continue
		}
		if i := slices.IndexFunc(ts, func(t tile) bool { return t.key == k }); i >= 0 {
			first = append(first, ts[i])
		}
	}
	for _, t := range ts {
		if !slices.ContainsFunc(first, func(f tile) bool { return f.key == t.key }) {
			rest = append(rest, t)
		}
	}
	return first, rest
}

// replayOf says how much of the rules in effect the run, the latest that
// replays them, did: when some or all couldn't be replayed, how many, and
// the first one's why.
func (s *Server) replayOf(ctx context.Context, v *dashboard, run ledger.Run, adminReads bool, l string) error {
	if len(run.Failed) == 0 {
		return nil
	}
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		return err
	}
	run = s.runsFor([]ledger.Run{run}, adminReads, l)[0]
	seen := map[string]bool{}
	var names []string
	for _, n := range latest.Names {
		if n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	failed := map[string]bool{}
	first := ""
	for _, n := range names {
		if _, ok := run.Failed[n]; ok {
			failed[n] = true
			if first == "" {
				first = n
			}
		}
	}
	n := len(failed)
	if n == 0 {
		// Named another way than the rules in effect: counted as they are,
		// the first by name.
		n = min(len(run.Failed), len(names))
		first = slices.Sorted(maps.Keys(run.Failed))[0]
	}
	v.ReplayFailed, v.ReplayOf, v.ReplayWhen = n, len(names), run.Finished
	v.ReplayWhy = clip(run.Failed[first], 200)
	v.failedNames = failed
	return nil
}

// neverFired are the rules that never fired, said only over the time that
// was replayed: none when no run has, or the latest replayed none of the
// rules, or less than four weeks of it; without those the latest run
// couldn't replay. since is the day replayed from when that is later than
// the twelve weeks' start, "" when it isn't.
func (s *Server) neverFired(t *tallies, silent []string, v dashboard, from time.Time) ([]string, string) {
	if len(silent) == 0 || from.IsZero() || v.ReplayOf > 0 && v.ReplayFailed >= v.ReplayOf {
		return nil, ""
	}
	start, since := s.l.Midnight(t.weeks[0]), ""
	if from.After(start) {
		start, since = from, from.In(s.cfg.Loc).Format("2006-01-02")
	}
	if s.now().Sub(start) < 4*7*24*time.Hour {
		return nil, ""
	}
	return slices.DeleteFunc(slices.Clone(silent), func(n string) bool { return v.failedNames[n] }), since
}

// lookItem is a line of What to look at: one action, or, for a rule with
// two or more, Rule and all of them.
type lookItem struct {
	Rule  string
	Lines []action
}

// groupActions are the actions as items: those about one rule are one, at
// the place of the rule's first; the rest, with no rule (an incident, an
// impact window, a goal, rules never fired), stay each its own.
func groupActions(as []action) []lookItem {
	var out []lookItem
	at := map[string]int{}
	for _, a := range as {
		if a.Rule == "" || a.Goal != "" {
			out = append(out, lookItem{Lines: []action{a}})
			continue
		}
		if i, ok := at[a.Rule]; ok {
			out[i].Lines = append(out[i].Lines, a)
			continue
		}
		at[a.Rule] = len(out)
		out = append(out, lookItem{Lines: []action{a}})
	}
	for i := range out {
		if len(out[i].Lines) > 1 {
			out[i].Rule = out[i].Lines[0].Rule
		}
	}
	return out
}

// Form is the action of the item that makes its task, the first that may
// and has none open: one control to an item.
func (i lookItem) Form() *action {
	for k := range i.Lines {
		if a := &i.Lines[k]; a.Kind != "" && a.May && a.Task == 0 {
			return a
		}
	}
	return nil
}

// Off is the action whose control is disabled, with why, when none of the
// item's may make their task.
func (i lookItem) Off() *action {
	if i.Form() != nil {
		return nil
	}
	for k := range i.Lines {
		if a := &i.Lines[k]; a.Kind != "" && !a.May && a.Task == 0 {
			return a
		}
	}
	return nil
}

// lookRow is a row of What to look at: an action, and whether it is the one
// of its item that carries the control for the task (Form), or the disabled
// one (Off).
type lookRow struct {
	A         action
	Form, Off bool
	// Last is the last row of its item.
	Last bool
}

// Rows are the item's lines, as rows.
func (i lookItem) Rows() []lookRow {
	form, off := i.Form(), i.Off()
	var out []lookRow
	for k := range i.Lines {
		a := &i.Lines[k]
		out = append(out, lookRow{A: *a, Form: form == a, Off: off == a, Last: k == len(i.Lines)-1})
	}
	return out
}

// lookCtl is an action drawn with the page it is on, for its links.
type lookCtl struct {
	P page
	A action
	// Class is its button's: text-button in the list, filled or quiet on a
	// card.
	Class string
}

// WeekCols are the columns of the table of the weeks after the first.
func (d dashboard) WeekCols() int {
	n := 10
	if d.Stones.Unjudged {
		n++
	}
	if d.Deploys {
		n++
	}
	return n
}

// soFarText is what the week under way has so far, in a line: its firings
// and its incidents, the missed ones first said.
func soFarText(l string, w *weekView) string {
	parts := []string{trCount(l, w.Firings, 0, "1 firing", "%d firings", w.Firings)}
	switch {
	case w.Missed > 0:
		parts = append(parts, trCount(l, w.Missed, 0, "1 incident missed", "%d incidents missed", w.Missed))
	case w.Incidents > 0:
		parts = append(parts, trCount(l, w.Incidents, 0, "1 incident, none missed", "%d incidents, none missed", w.Incidents))
	}
	return tr(l, "This week so far (%d of 7 days): %s.", w.Days, strings.Join(parts, ", "))
}
