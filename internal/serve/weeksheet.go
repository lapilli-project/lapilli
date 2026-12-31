package serve

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The overview's sheet (docs/design/one-scale.md): the last whole week on one
// scale, with the hours asleep and the incidents in each track, and under
// each item's name the firings of its rule, now and with the change.

const (
	// stackGap is how close, as a part of the week, two stones may be before
	// they are stacked: the middle row, then above, then below.
	stackGap = 0.021
	// sheetSlots are the four hours of a week, which the grouped form draws.
	sheetSlots = 42
)

// The stones' rows, the order they are filled in, as heights of a track.
var sheetRowsY = [3]string{"50%", "22%", "78%"}

// sheetDay is a day of the week: where it begins and its middle, of 100%.
type sheetDay struct {
	X, Mid      string
	Short, Date string
}

// sheetSpan is a stretch of the week, as its place and width.
type sheetSpan struct{ X, W string }

// sheetBand is an incident on in the week: From and To, its edges, and
// whether it began before the week (no left edge) or went on after it.
type sheetBand struct {
	Kind          string
	From, To, W   string
	Before, After bool
}

// sheetGround is what every track of the sheet draws under its stones.
type sheetGround struct {
	Nights []sheetSpan
	// Unread are the parts of the week no run has read: not known, which
	// isn't quiet.
	Unread []sheetSpan
	Bands  []sheetBand
}

// sheetStone is a firing, or, grouped, those of one kind in four hours: its
// kind ("w" caught, "b" caught nothing, "u" not judged), its place, and its size
// in the grouped form.
type sheetStone struct {
	X, Y, Class, Size string
	// N and Title are, of a grouped stone, its firings and their number in
	// words.
	N     int
	Title string
}

// sheetTrack is one track of an item: its label and number beside it, what
// it is called, where it links and its stones.
type sheetTrack struct {
	Label, N string
	// After is of the track with the change; Began, of one of bands alone,
	// whose N is when the incident began.
	After, Began bool
	Name, Href   string
	Stones       []sheetStone
	Ground       *sheetGround
	// Firings is how many the stones are.
	Firings int
}

// sheetPattern is a pattern of the week's firings of an item's rule.
type sheetPattern struct {
	What template.HTML
	// Link is its firings; Add, what a reader who may write may do about
	// it, in their place.
	Link readLink
	Add  *readLink
}

// sheetWeek is what an item's row draws of the week.
type sheetWeek struct {
	Tracks []sheetTrack
	// Numbers says the backtest's numbers are said in words, as no track
	// with the change is drawn: of another week, or kept before the firings
	// after it were.
	Numbers bool
	// Grouped says the tracks are drawn by four hours.
	Grouped bool
	Pattern *sheetPattern
}

// Began says one of the row's tracks already says that time, as "Began" and
// the time beside it.
func (w *sheetWeek) Began(at string) bool {
	return slices.ContainsFunc(w.Tracks, func(t sheetTrack) bool { return t.Began && t.N == at })
}

// sheetView is what the sheet's rows share: the days over them and the
// legend.
type sheetView struct {
	Days []sheetDay
	// Key is the legend: the kinds the sheet has, and no others.
	Key []boardKey
}

// pct is a part of the week, of 100%.
func pct100(f float64) string { return strconv.FormatFloat(f*100, 'f', 3, 64) + "%" }

// weekScale is the week [from, to) as a scale of 0 to 1, by the time that
// passed.
type weekScale struct{ from, to time.Time }

// at is where t is on the scale, kept within it.
func (w weekScale) at(t time.Time) float64 {
	f := float64(t.Sub(w.from)) / float64(w.to.Sub(w.from))
	return min(1, max(0, f))
}

func (w weekScale) span(a, b time.Time) sheetSpan {
	return sheetSpan{pct100(w.at(a)), pct100(w.at(b) - w.at(a))}
}

// sheetDays are the seven days of the week that begins on the day number
// week.
func (s *Server) sheetDays(l string, sc weekScale, week int64) []sheetDay {
	var out []sheetDay
	for i := range int64(7) {
		a, b := s.l.Midnight(week+i), s.l.Midnight(week+i+1)
		lt := a.In(s.cfg.Loc)
		out = append(out, sheetDay{X: pct100(sc.at(a)), Mid: pct100((sc.at(a) + sc.at(b)) / 2), Short: weekdayShort(l, lt.Weekday()), Date: lt.Format("01-02")})
	}
	return out
}

// nightsOf are the stretches of the week asleep by h, each quarter of an
// hour taken at its real time, so that a week the clocks change in is
// right; none with no hours of sleep.
func nightsOf(h *verdict.Hours, sc weekScale) []sheetSpan {
	if h == nil || !h.Sleeps() {
		return nil
	}
	var out []sheetSpan
	var began time.Time
	flush := func(end time.Time) {
		if !began.IsZero() {
			out = append(out, sc.span(began, end))
			began = time.Time{}
		}
	}
	for t := sc.from; t.Before(sc.to); t = t.Add(ledger.Quarter) {
		if h.Of(t.Add(ledger.Quarter/2)) != verdict.Asleep {
			flush(t)
		} else if began.IsZero() {
			began = t
		}
	}
	flush(sc.to)
	return out
}

// bandGap is how close, as a part of the week, two bands of one kind are
// drawn as one: two hours of seven days, some 7 px of a 600 px track, less
// than a band's edges are drawn apart, so that they couldn't be told apart.
// It also bounds what a track is written with: at most 85 bands of a kind.
const bandGap = 1.0 / 84

// bandsOf are the incidents on in the week, judged and owned as the board
// has them, those of one kind that meet, or nearly, as one band, and the
// missed last, so that they are drawn over the rest; and how many incidents
// there are of each kind.
func (s *Server) bandsOf(t *tallies, o *owners, team *ledger.Team, incs []ledger.Incident, sc weekScale) ([]sheetBand, map[string]int) {
	now := s.now()
	by := map[string][]bandSpan{}
	counts := map[string]int{}
	for _, x := range incs {
		if !x.Counts || team != nil && !o.ownsIncident(*team, x) || !x.Start.Before(sc.to) || !onBoard(x, sc.from, now, t.o) {
			continue
		}
		kind := capCaught
		switch t.stateAll(x, ledger.Week(s.l.Day(x.Start))) {
		case "missed":
			kind = capMissed
		case "noisy":
			kind = capNoisy
		case "unreplayed":
			kind = capUnknown
		}
		end := boardEnd(x, t.o)
		counts[kind]++
		by[kind] = append(by[kind], bandSpan{a: sc.at(x.Start), b: sc.at(end), before: x.Start.Before(sc.from), after: end.After(sc.to)})
	}
	var out []sheetBand
	for _, k := range capOrder {
		for _, b := range mergeSpans(by[k]) {
			out = append(out, sheetBand{Kind: k, From: pct100(b.a), To: pct100(b.b), W: pct100(b.b - b.a), Before: b.before, After: b.after})
		}
	}
	return out, counts
}

// bandSpan is a band on the week's scale; before and after say it goes on
// past that end of the week.
type bandSpan struct {
	a, b          float64
	before, after bool
}

// mergeSpans are spans by where they begin, those that overlap, touch or are
// within bandGap of one another as one.
func mergeSpans(spans []bandSpan) []bandSpan {
	slices.SortFunc(spans, func(x, y bandSpan) int { return cmp.Compare(x.a, y.a) })
	var out []bandSpan
	for _, x := range spans {
		if n := len(out) - 1; n >= 0 && x.a-out[n].b <= bandGap {
			out[n].b = max(out[n].b, x.b)
			out[n].before, out[n].after = out[n].before || x.before, out[n].after || x.after
			continue
		}
		out = append(out, x)
	}
	return out
}

// quarterStones is a quarter of an hour's firings, where on the week's scale
// and by what each caught, in the order they are drawn in.
type quarterStones struct {
	at float64
	n  [3]int // caught, nothing, not judged
}

var stoneKinds = [3]string{"w", "b", "u"}

func (q quarterStones) total() int { return q.n[0] + q.n[1] + q.n[2] }

// stonesOfQuarters are the quarters of a rule's judged counts, by time.
func stonesOfQuarters(by map[time.Time]ledger.QuarterCount, sc weekScale) []quarterStones {
	var out []quarterStones
	for _, at := range slices.SortedFunc(maps.Keys(by), time.Time.Compare) {
		c := by[at]
		q := quarterStones{at: sc.at(at.Add(ledger.Quarter / 2)), n: [3]int{c.White, c.Black, c.Unjudged}}
		if q.total() > 0 {
			out = append(out, q)
		}
	}
	return out
}

// stonesOfAfter are stonesOfQuarters of a suggestion's firings after it.
func stonesOfAfter(qs []verdict.QuarterAfter, sc weekScale) []quarterStones {
	var out []quarterStones
	for _, c := range qs {
		at := time.Unix(c.At, 0)
		if at.Before(sc.from) || !at.Before(sc.to) || c.Caught+c.Nothing+c.Unjudged == 0 {
			continue
		}
		out = append(out, quarterStones{at: sc.at(at.Add(ledger.Quarter / 2)), n: [3]int{c.Caught, c.Nothing, c.Unjudged}})
	}
	return out
}

// stillBefore says the firings read now are those a suggestion was tried on,
// as far as it holds them: as many, and as many caught, caught nothing and
// not judged (its Black has the unjudged among them).
func stillBefore(now []quarterStones, before verdict.RuleResult) bool {
	var n [3]int
	for _, q := range now {
		for k := range n {
			n[k] += q.n[k]
		}
	}
	return n[0]+n[1]+n[2] == before.Firings && n == [3]int{before.White, before.Black - before.Unjudged, before.Unjudged}
}

// stackStones draws a stone for each firing, two closer than stackGap one over
// the other; ok is false when a fourth row would be needed.
func stackStones(qs []quarterStones) (out []sheetStone, ok bool) {
	last := [3]float64{-1, -1, -1}
	for _, q := range qs {
		for k, n := range q.n {
			for range n {
				row := slices.IndexFunc(last[:], func(at float64) bool { return q.at-at >= stackGap })
				if row < 0 {
					return nil, false
				}
				last[row] = q.at
				out = append(out, sheetStone{X: pct100(q.at), Y: sheetRowsY[row], Class: stoneKinds[k]})
			}
		}
	}
	return out, true
}

// grouped draws a stone for each kind in each four hours, in three sizes (1,
// 2 to 9, 10 or more), with no digits in it: its count is its title.
func grouped(l string, qs []quarterStones) []sheetStone {
	var slots [sheetSlots][3]int
	for _, q := range qs {
		i := min(sheetSlots-1, int(q.at*sheetSlots))
		for k, n := range q.n {
			slots[i][k] += n
		}
	}
	var out []sheetStone
	for i, c := range slots {
		row := 0
		for k, n := range c {
			if n == 0 {
				continue
			}
			st := sheetStone{X: pct100((float64(i) + .5) / sheetSlots), Y: sheetRowsY[row], Class: stoneKinds[k], Size: "s1"}
			switch {
			case n >= 10:
				st.Size = "s3"
			case n >= 2:
				st.Size = "s2"
			}
			st.N, st.Title = n, trCount(l, n, 0, "1 firing", "%d firings", n)
			out = append(out, st)
			row++
		}
	}
	return out
}

// countWords says firings by what they caught, as an hour of the board does.
func countWords(l string, qs []quarterStones) (int, string) {
	var n [3]int
	for _, q := range qs {
		for k := range n {
			n[k] += q.n[k]
		}
	}
	total := n[0] + n[1] + n[2]
	parts := []string{trCount(l, total, 0, "1 firing", "%d firings", total)}
	if n[0] > 0 {
		parts = append(parts, trCount(l, n[0], 0, "1 caught something", "%d caught something", n[0]))
	}
	if n[1] > 0 {
		parts = append(parts, trCount(l, n[1], 0, "1 caught nothing", "%d caught nothing", n[1]))
	}
	if n[2] > 0 {
		parts = append(parts, tr(l, "%d not judged", n[2]))
	}
	return total, strings.Join(parts, ", ")
}

// sheetIn is what the sheet is drawn from, beside its cards: the overview's,
// or the one of a rule's page.
type sheetIn struct {
	// From and to are the week drawn, the last whole one; cursor, how far
	// the last run read.
	from, to, cursor time.Time
	// byNothing says the one rule drawn is judged by nothing, so that its
	// grey stones say that and not that they are yet to be judged.
	byNothing bool
	// notReplayed says the week ended before the first replay.
	notReplayed bool
	// held, of a rule's page, is what the ledger holds of its one rule
	// where that isn't what the runs replay: nil for the runs'.
	held *ruleHeld
	t    *tallies
	o    *owners
	team *ledger.Team
	incs []ledger.Incident
	// replayedFrom is the first time read, zero with none; tried says
	// backtesting was.
	replayedFrom time.Time
	tried        bool
}

// ruleHeld is what the ledger holds of a rule's firings, of one copied in
// or a cloud's alarm, or of nothing: no span for one not backtested or with
// no history.
type ruleHeld struct {
	// spans are what is held, earliest first: a gap between two copies is
	// held of neither.
	spans [][2]time.Time
	// why is what the track of a week it holds none of says: not
	// backtested, or not known.
	why string
}

// unread are the parts of the week the ledger holds nothing of the rule in.
func (h *ruleHeld) unread(sc weekScale) []sheetSpan {
	var out []sheetSpan
	at := sc.from
	for _, sp := range h.spans {
		if !sp[1].After(at) || !sp[0].Before(sc.to) {
			continue
		}
		if sp[0].After(at) {
			out = append(out, sc.span(at, sp[0]))
		}
		at = sp[1]
	}
	if at.Before(sc.to) {
		out = append(out, sc.span(at, sc.to))
	}
	return out
}

// sheet draws the week of the cards' items: it sets each card's Week, and
// gives the days and the legend they share.
func (s *Server) sheet(ctx context.Context, l string, fixes []fixCard, in sheetIn) (*sheetView, error) {
	sc := weekScale{in.from, in.to}
	week := s.l.Day(in.from)
	bands, incidents := s.bandsOf(in.t, in.o, in.team, in.incs, sc)
	ground := &sheetGround{Bands: bands}
	schedules := in.o.schedules(in.t.o.Hours)
	hours := schedules.server
	if in.team != nil {
		hours = schedules.forTeam(in.team)
	}
	ground.Nights = nightsOf(hours, sc)
	// What no run has read of the week: before the first backtest, and after
	// what the last run read.
	switch {
	case in.held != nil:
		ground.Unread = in.held.unread(sc)
	case in.replayedFrom.IsZero() && in.tried, in.notReplayed:
		ground.Unread = []sheetSpan{sc.span(in.from, in.to)}
	default:
		if !in.replayedFrom.IsZero() && in.replayedFrom.After(in.from) {
			ground.Unread = append(ground.Unread, sc.span(in.from, in.replayedFrom))
		}
		if in.cursor.Before(in.to) {
			ground.Unread = append(ground.Unread, sc.span(maxTime(in.cursor, in.from), in.to))
		}
	}

	rows, err := s.quartersOf(ctx, in.from, in.to)
	if err != nil {
		return nil, err
	}
	rules := map[string]bool{}
	for _, c := range fixes {
		if c.Rule != "" {
			rules[c.Rule] = true
		}
	}
	counts, err := s.l.JudgeQuartersByRule(ctx, rows, in.from, in.to, in.t.o, teamKeeps(in.o, in.team), func(rule string) bool { return rules[rule] })
	if err != nil {
		return nil, err
	}
	table, err := s.l.RuleTable(ctx)
	if err != nil {
		return nil, err
	}
	units := map[string][]readUnit{}
	for _, r := range rows {
		if name := table[r.Rule].Name; !r.Excused && rules[name] {
			units[name] = append(units[name], readUnit{Rule: name, At: r.At, N: r.N, Refired: r.Refired})
		}
	}
	// The week the digest's firings after a change are of.
	spans := map[bool][2]time.Time{}
	for keep, kind := range map[bool]string{false: "suggestions", true: "keep_suggestions"} {
		rs, err := s.l.Results(ctx, kind, 1)
		if err != nil {
			return nil, err
		}
		if len(rs) > 0 {
			spans[keep] = [2]time.Time{rs[0].From, rs[0].To}
		}
	}

	unread := len(ground.Unread) == 1 && ground.Unread[0] == sc.span(in.from, in.to)
	seen := map[string]bool{}
	for i := range fixes {
		c := &fixes[i]
		w := &sheetWeek{Numbers: c.Test != nil}
		c.Week = w
		switch {
		case c.Rule != "":
			now := stonesOfQuarters(counts[c.Rule], sc)
			qs := [][]quarterStones{now}
			// The change's track stands beside the live one only while that
			// one still is what the change was tried on: a quiet window, a
			// verdict or an incident added since the digest moves it.
			if t := c.Test; t != nil && t.sugg != nil && t.sugg.AfterQuarters != nil && stillBefore(now, t.sugg.Before) {
				if sp := spans[t.Keep]; sp[0].Equal(in.from) && sp[1].Equal(in.to) {
					if after := stonesOfAfter(t.sugg.AfterQuarters, sc); totalOf(after) == t.After {
						qs, w.Numbers = append(qs, after), false
					}
				}
			}
			// Both of an item's tracks are drawn alike.
			drawn := make([][]sheetStone, len(qs))
			for k, x := range qs {
				var ok bool
				if drawn[k], ok = stackStones(x); !ok {
					w.Grouped = true
				}
			}
			for k, x := range qs {
				if w.Grouped {
					drawn[k] = grouped(l, x)
				}
				n, words := countWords(l, x)
				if in.byNothing {
					u := 0
					for _, q := range x {
						u += q.n[2]
					}
					words = strings.Replace(words, tr(l, "%d not judged", u), tr(l, "%d judged by nothing", u), 1)
				}
				tk := sheetTrack{N: strconv.Itoa(n), Firings: n, Stones: drawn[k], Ground: ground, Href: s.ruleFirings(c.Rule, in.from, in.to)}
				name := tr(l, "The firings of %s", c.Rule)
				switch {
				case k == 1:
					tk.Label, tk.After = trIn(l, "sheet", "After"), true
					name += ", " + tr(l, "with the change:") + " " + words
				case len(qs) > 1:
					tk.Label = tr(l, "Now")
					name += ", " + tr(l, "as it is:") + " " + words
				default:
					tk.Label = tr(l, "Firings")
					name += ": " + words
				}
				if unread && n == 0 {
					// Nothing was read: not none.
					why := "not backtested"
					if in.held != nil {
						why = in.held.why
					}
					tk.N, name = "–", tr(l, "The firings of %s", c.Rule)+": "+tr(l, why)
				}
				// What is drawn behind the stones, which the image's name
				// says too: the incidents on in the week, by kind.
				for _, kind := range []string{capCaught, capNoisy, capUnknown, capMissed} {
					if n := incidents[kind]; n > 0 {
						name += "; " + capLabel(l, kind) + ": " + strconv.Itoa(n)
					}
				}
				tk.Name = name
				w.Tracks = append(w.Tracks, tk)
				for _, st := range tk.Stones {
					seen[st.Class] = true
				}
			}
			w.Pattern = s.sheetPattern(l, c.Rule, units[c.Rule], in, c.Test != nil)
		case c.Lead.Incident != "":
			// An incident missed, with no rule: the bands alone.
			j := slices.IndexFunc(in.incs, func(x ledger.Incident) bool { return x.ID == c.Lead.Incident })
			if j >= 0 && in.incs[j].Start.Before(in.to) && onBoard(in.incs[j], in.from, s.now(), in.t.o) {
				x := shown(l, in.incs[j])
				at := x.Start.In(s.cfg.Loc).Format("01-02 15:04")
				w.Tracks = []sheetTrack{{Label: trIn(l, "sheet", "Began"), N: at, Began: true, Ground: ground, Href: c.Href,
					Name: tr(l, "Incident missed") + ": " + x.ID + " " + x.Title + ", " + at}}
			}
		}
	}

	view := &sheetView{Days: s.sheetDays(l, sc, week)}
	for _, k := range []struct{ kind, class, label string }{{"w", "k-w", "caught something"}, {"b", "k-b", "caught nothing"}, {"u", "k-u", "not judged"}} {
		if seen[k.kind] {
			if k.kind == "u" && in.byNothing {
				k.label = "judged by nothing"
			}
			view.Key = append(view.Key, boardKey{k.class, tr(l, k.label)})
		}
	}
	drawn := slices.ContainsFunc(fixes, func(c fixCard) bool { return c.Week != nil && len(c.Week.Tracks) > 0 })
	if !drawn {
		view.Days = nil
		return view, nil
	}
	kinds := map[string]bool{}
	for _, b := range ground.Bands {
		kinds[b.Kind] = true
	}
	for _, k := range []struct{ kind, class string }{{capCaught, "k-c"}, {capNoisy, "k-n"}, {capUnknown, "k-x"}, {capMissed, "k-m"}} {
		if kinds[k.kind] {
			view.Key = append(view.Key, boardKey{k.class, capLabel(l, k.kind)})
		}
	}
	if len(ground.Nights) > 0 {
		label := tr(l, "Hours asleep")
		if hours.Shifts == nil {
			// As the tile of firings while people slept says it, with the
			// zone where it isn't the one the days above are in.
			span := strings.ReplaceAll(hours.SleepText(), "-", "–")
			if hours.Loc != nil && hours.Loc.String() != s.cfg.Loc.String() {
				span = tr(l, "%s in %s", span, hours.Loc.String())
			}
			label += " " + span
		}
		view.Key = append(view.Key, boardKey{"k-z", label})
	}
	if len(ground.Unread) > 0 {
		view.Key = append(view.Key, boardKey{"k-h", tr(l, "not known")})
	}
	return view, nil
}

func totalOf(qs []quarterStones) int {
	n := 0
	for _, q := range qs {
		n += q.total()
	}
	return n
}

// sheetPattern is the pattern the board's finder sees in the rule's firings of
// the week drawn, said without the rule's name, which the row has: every day
// at the same hour, else one run of firings; nil for neither. On a row with a
// backtest the daily one is left out: the change is what the row says.
func (s *Server) sheetPattern(l, rule string, units []readUnit, in sheetIn, tested bool) *sheetPattern {
	units = mergeUnits(units)
	cands := findDailies(units, s.cfg.Loc, s.l.Day, in.t.o.NotJudged)
	if len(cands) == 0 {
		cands = findRuns(units)
	} else if tested {
		return nil
	}
	if len(cands) == 0 {
		return nil
	}
	best := slices.MaxFunc(cands, func(a, b readFound) int { return a.Firings - b.Firings })
	q := url.Values{"rule": {rule}, "from": {askTime(best.From, s.cfg.Loc)}, "to": {askTime(best.To, s.cfg.Loc)}}
	p := &sheetPattern{Link: readLink{Text: tr(l, "Its firings"), Href: "/firings?" + q.Encode()}}
	if best.Kind != readDaily {
		from, to := clockWords(l, s.cfg.Loc, best.From, best.To)
		p.What = trBDI(l, "Fired %[1]d times, %[2]s to %[3]s.", best.Firings, from, to)
		return p
	}
	var hours []string
	for _, h := range best.Hours[:min(len(best.Hours), 6)] {
		hours = append(hours, fmt.Sprintf(trIn(l, "sheet", "%02d:00"), h))
	}
	if len(best.Hours) > len(hours) {
		hours = append(hours, "…")
	}
	if best.Days >= 7 {
		p.What = trBDI(l, "Fired every day, in the hour from %s.", strings.Join(hours, ", "))
	} else {
		p.What = trBDI(l, "Fired on %[1]d of the 7 days, in the hour from %[2]s.", best.Days, strings.Join(hours, ", "))
	}
	// The quiet window of a daily one, for a reader who may add it.
	r := s.sayRead(l, best, 1, nil, nil, nil, in.t.o)
	if i := slices.IndexFunc(r.Links, func(x readLink) bool { return x.Write }); i >= 0 {
		p.Add = &r.Links[i]
	}
	return p
}
