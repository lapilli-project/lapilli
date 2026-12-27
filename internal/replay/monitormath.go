package replay

// Datadog's metric monitors on arithmetic between metrics, worked out from
// each metric's own points as an account did (docs/design/datadog.md,
// "Arithmetic").

import (
	"context"
	"math"
	"slices"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// mathRun is what a replay of arithmetic reads: each of its metrics, by
// group.
type mathRun struct {
	mr *monitorRun
	of []*measuredRun
	// zero says a group with no value of one of them has 0, wherever anything
	// of the query has a point, as every one is a count or a rate. With a gauge
	// among them there is nothing where any has none.
	zero bool
	// counts says every one is a count or a rate.
	counts bool
	// rolls says a metric has a .rollup(): the window is then of whole minutes.
	rolls bool
	// grid is, with a default_zero(), the interval a group has a value at, 0
	// where it has no other, and gridded the times of the last window asked
	// for (in).
	grid    time.Duration
	gridded []time.Time
	// tops are the top()s of the query.
	tops []*topRun
	// kinds are the metrics' types, and st what steps works on.
	kinds []string
	st    []mathValue
	// times are those at which any group of any metric has a point: where
	// Datadog fills the others in.
	times []time.Time
	vals  []float64
	has   []bool
}

// measuredRun is one of the metrics. One read as it was before the window (Ago)
// has its points that much later, at the times they are compared with.
type measuredRun struct {
	rules.MonitorQuery
	// planned is the query as its requests were planned, before its metric's
	// type said it is a distribution (Own): they are asked so, to be shared.
	planned rules.MonitorQuery
	// whole says it is grouped by the query's every key: a group is there
	// while one of these has a value. What it was before one of the others says
	// so of counts and rates alone, which are 0 where they have none; before
	// then says it is of such a time.
	whole, before bool
	// fill and fillFor are how its groups are filled in, and for how long.
	fill    string
	fillFor time.Duration
	// keeps says an interval is filled in while it is recent, and is then as Datadog
	// kept it (kept): lapses, that it kept none of those.
	keeps, lapses bool
	groups        map[string]*measuredGroup
	to            time.Time // read up to
	// starts are, of one with a .rollup(), when its intervals with a value in
	// any group begin.
	starts []time.Time
	// step and ahead are, of one with a .rollup(), how its intervals that aren't
	// over are read (unfinished), and begun, where they are, the times any group
	// has a point at: one with none yet isn't there.
	step, ahead time.Duration
	begun       []time.Time
	// none says no group has a value of it in the window of the evaluation at
	// at: every group then has 0.
	none bool
	at   time.Time
	// beside are the metrics of the query, itself among them, whose intervals the
	// window picked.
	beside []*measuredRun
	// always says a default_zero() has its intervals be there with no point in
	// any group.
	always bool
}

// measuredGroup are the points of one group of a metric.
type measuredGroup struct {
	points []prom.Sample
	// own are, of a metric filled in, the times of the group's own points, and
	// known the newest an evaluation knows: up to it a value is on the line
	// from one to the next, and after it the last is held.
	own   []time.Time
	known time.Time
	at    time.Time // the evaluation it was brought to
	// recent is, of a metric that keeps its intervals, from when on they are filled in.
	recent time.Time
	// win is, where each metric's window is aggregated by itself, that of its
	// values before fed.
	win window
	fed time.Time
	// within are, of a metric with a .rollup(), the points its intervals are of
	// (unfinished).
	within []prom.Sample
	// parts are what a top() ranks the group by, a minute at a time.
	parts map[*topRun][]rankedPart
}

// knowsRolled is how long after a whole minute the points are that a query with
// a .rollup() is evaluated on: its window ends at the minute, while an account
// evaluates it at some second of the next, half a minute in on average, with
// the points of 55 seconds more.
const knowsRolled = 85 * time.Second

// minutes is start and end as a query with a .rollup() has its window: Datadog
// reads the intervals that begin in it once its end is brought down to a whole
// minute, the newest of them of the points there are by then.
func (x *mathRun) minutes(start, end time.Time) (time.Time, time.Time) {
	if !x.rolls {
		return start, end
	}
	back := end.Sub(end.Truncate(time.Minute))
	return start.Add(-back), end.Add(-back)
}

// mathPiece is how many points of each group a request asks for: a day at the
// finest interval.
const mathPiece = 8640

func newMathRun(mr *monitorRun, kinds []string) *mathRun {
	x := &mathRun{mr: mr, zero: true, kinds: kinds}
	x.rolls = slices.ContainsFunc(mr.m.Query.Of, func(m rules.Measured) bool { return m.Roll != nil })
	for i, q := range mr.m.Query.Metrics() {
		x.of = append(x.of, &measuredRun{MonitorQuery: q, planned: q.Planned(), whole: len(q.By) == len(mr.m.Query.By), groups: map[string]*measuredGroup{}})
		x.zero = x.zero && (q.Mod != "" || kinds[i] == "count")
	}
	// With a timeshift() around it all, now is as long before.
	now := time.Duration(math.MaxInt64)
	for _, q := range x.of {
		if q.whole {
			now = min(now, q.Ago)
		}
	}
	for _, q := range x.of {
		q.beside = x.of
		q.before = q.Ago > now
		q.whole = q.whole && (!q.before || x.zero || onGrid(mr.m.Query))
		q.fill, q.fillFor = q.Filled()
		q.step, q.ahead = unfinished(q.MonitorQuery, apart(mr.m))
		q.keeps, q.lapses = kept(q.MonitorQuery, mr.m.Frequency())
	}
	for i, s := range mr.m.Query.Math {
		if s.Op == "top" {
			x.tops = append(x.tops, &topRun{MathStep: s, of: mr.m.Query.Math[i-1].Of})
		}
	}
	x.counts = x.zero
	// A metric alone is as one with no .rollup(): there, or not.
	x.zero = x.zero && len(x.of) > 1
	x.vals, x.has = make([]float64, len(x.of)), make([]bool, len(x.of))
	if onGrid(mr.m.Query) {
		x.grid = mr.m.Query.Grid()
		for _, q := range x.of {
			q.always = true
		}
	}
	return x
}

// onGrid reports whether the query has a value at every interval, by a
// default_zero(). With .as_count() a window is aggregated whole, and one with
// nothing in it is no data for all that.
func onGrid(q rules.MonitorQuery) bool { return q.Zeroed() && !q.Counted() }

// zeroKeeps is how long before its window a default_zero() has a group: with a
// value then and none since it is 0, and with none it isn't there.
const zeroKeeps = 5 * time.Minute

// knowsBefore is how much further on what a metric was before is read, for the
// point after a group's last: between points further apart its last value is
// held at the end of what is read, not on the line to the next.
const knowsBefore = time.Hour

// mathRange is what a replay reads of a metric for the evaluations of p: of
// one filled in, as far on as they know. What it was before is known further on,
// to the next point of a group, and to one that soon after the window (gone).
func mathRange(q rules.MonitorQuery, p [2]time.Time, delay time.Duration) [2]time.Time {
	p[0], p[1] = p[0].Add(-q.Ago), p[1].Add(-q.Ago)
	if !q.Unfilled() || q.Roll != nil {
		p[1] = p[1].Add(min(q.Ago, knowsBefore))
	} else {
		p[1] = p[1].Add(min(q.Ago, knows))
	}
	switch {
	case q.Roll != nil:
		p[1] = p[1].Add(delay + knowsRolled)
	case !q.Unfilled():
		p[1] = p[1].Add(delay + knows)
	}
	if q.Roll != nil {
		p[0] = onClock(p[0], q.Roll.Every)
		p[1] = onClock(p[1].Add(q.Roll.Every-1), q.Roll.Every)
	}
	return p
}

// onClock is t brought down to the start of an interval of every, which are
// counted from the Unix epoch (Truncate counts from the year 1).
func onClock(t time.Time, every time.Duration) time.Time {
	n := t.UnixNano() % int64(every)
	if n < 0 {
		n += int64(every)
	}
	return t.Add(-time.Duration(n))
}

// apart is how often m is evaluated, on the clock, or a minute where what it does goes
// by when a group's points themselves were: that it is new, or was silent for hours.
func apart(m *rules.Monitor) time.Duration {
	if m.NewGroupDelay > time.Minute || m.Timeout > 0 {
		return time.Minute
	}
	return m.Frequency()
}

// unfinished is how the intervals of q's .rollup() that aren't over at an evaluation
// are read, where those are at whole numbers of apart: of points step apart, 0 where
// every interval is over, up to ahead after it.
//
// A window of a day or more is evaluated every 10 or 30 minutes. Its intervals are over
// by then, or some whole tens of minutes in, and what those come to is enough: but for an
// average of more than one, which may hold more points one than another. What comes in
// after the evaluation's minute is little of such an interval, and is left out.
func unfinished(q rules.MonitorQuery, apart time.Duration) (step, ahead time.Duration) {
	if q.Roll == nil {
		return 0, 0
	}
	every := q.Roll.Every
	if apart = gcd(apart, q.Ago); apart >= 10*time.Minute {
		switch step := gcd(every, apart); {
		case step == every:
			return 0, 0
		case q.Roll.How != "avg" || every == 2*step:
			return step, 0
		}
	}
	// The last to begin before a whole minute does so this long before one.
	if every-gcd(every, time.Minute) > knowsRolled {
		return rules.Finest, knowsRolled
	}
	return 0, knowsRolled
}

// staysFilled is how far back from an evaluation, wherever its window ends, Datadog works
// intervals out again. Those before are as they were kept, piece by piece.
const staysFilled = time.Hour

// kept reports whether q's intervals are filled in for staysFilled alone, and then as
// Datadog kept them: those as long as what is filled in. One is filled in from the
// interval before it, which has to be in the piece it is kept with, and a piece is what
// came to be that old between two evaluations. Evaluated each minute, every, it is one
// interval: none stays filled in. Over a day, evaluated every 10 minutes, it is two, and
// which of them goes by the minute an account evaluates the monitor at. The API answers
// the monitor's query with what was kept for it, or fills them all in where it isn't.
func kept(q rules.MonitorQuery, every time.Duration) (keeps, lapses bool) {
	_, after := q.Filled()
	keeps = !q.Unfilled() && q.Roll != nil && q.Roll.Every == rules.FillFor && after == rules.FillFor
	return keeps, keeps && every <= q.Roll.Every
}

// gcd is the greatest time both are a whole number of; that of 0 is the other.
func gcd(a, b time.Duration) time.Duration {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// mathAsks are what is asked of q for the range r, evaluated so far apart
// (unfinished): what it comes to, a metric's own points where others are filled in, and
// the points its intervals are of where one may not be over, with what they are level
// with (Within).
func mathAsks(q rules.MonitorQuery, r [2]time.Time, every, apart time.Duration) (values askedRange, own, within, level *askedRange) {
	if q.Roll != nil {
		every = q.Roll.Every
	}
	values = askedRange{expr: q.Inner(every), start: r[0], end: r[1], step: every}
	if !q.Unfilled() {
		own = &askedRange{expr: rules.OwnPoints(values.expr), start: r[0], end: r[1], step: every}
	}
	if step, _ := unfinished(q, apart); step > 0 {
		points, all := q.Within(step)
		within = &askedRange{expr: points, start: r[0], end: r[1], step: step}
		if all != "" {
			level = &askedRange{expr: all, start: r[0], end: r[1], step: step}
		}
	}
	return values, own, within, level
}

// read reads the metrics as far as the evaluations in p need them.
func (x *mathRun) read(ctx context.Context, h History, p [2]time.Time) error {
	mr := x.mr
	for _, q := range x.of {
		r := mathRange(q.planned, p, mr.delay)
		if r[0].Before(q.to) {
			r[0] = q.to
		}
		if !r[0].Before(r[1]) {
			continue
		}
		q.to = r[1]
		values, own, within, level := mathAsks(q.planned, r, mr.every, apart(mr.m))
		if own != nil && q.Unfilled() {
			values, own, level = *own, nil, nil // its own points are all it has
		}
		ask := func(a askedRange) ([]prom.Series, error) {
			got, err := h.QueryRange(ctx, a.expr, a.start, a.end, a.step)
			return times(later(got, q.Ago), q.Per()), err
		}
		got, err := ask(values)
		if err != nil {
			return err
		}
		ts := timesOf(got, int(r[1].Sub(r[0])/values.step))
		x.times = append(x.times, ts...)
		if q.Roll != nil {
			q.starts = append(q.starts, ts...)
		}
		if err := x.add(q, got); err != nil {
			return err
		}
		if own != nil {
			if got, err = ask(*own); err != nil {
				return err
			}
			for _, s := range got {
				if g := q.groups[sse.PairKey(s.Labels)]; g != nil {
					for _, s := range s.Samples {
						g.own = append(g.own, s.T)
					}
				}
			}
		}
		if within != nil {
			if got, err = ask(*within); err != nil {
				return err
			}
			if level != nil {
				all, err := ask(*level)
				if err != nil {
					return err
				}
				levelled(got, all)
			}
			q.begun = append(q.begun, timesOf(got, int(r[1].Sub(r[0])/within.step))...)
			for _, s := range got {
				if g := q.groups[sse.PairKey(s.Labels)]; g != nil {
					g.within = append(g.within, s.Samples...)
				}
			}
		}
	}
	slices.SortFunc(x.times, time.Time.Compare)
	x.times = slices.CompactFunc(x.times, time.Time.Equal)
	return nil
}

// later is series with their points so long after they were.
func later(series []prom.Series, by time.Duration) []prom.Series {
	if by == 0 {
		return series
	}
	out := make([]prom.Series, len(series))
	for i, s := range series {
		out[i] = prom.Series{Labels: s.Labels, Samples: make([]prom.Sample, len(s.Samples))}
		for j, p := range s.Samples {
			out[i].Samples[j] = prom.Sample{T: p.T.Add(by), V: p.V}
		}
	}
	return out
}

// levelled gives own's points all's values, where it has them.
func levelled(own, all []prom.Series) {
	by := make(map[string][]prom.Sample, len(all))
	for _, s := range all {
		by[sse.PairKey(s.Labels)] = s.Samples
	}
	for _, s := range own {
		ps := by[sse.PairKey(s.Labels)]
		for i, p := range s.Samples {
			for len(ps) > 0 && ps[0].T.Before(p.T) {
				ps = ps[1:]
			}
			if len(ps) > 0 && ps[0].T.Equal(p.T) {
				s.Samples[i].V = ps[0].V
			}
		}
	}
}

func (x *mathRun) add(q *measuredRun, series []prom.Series) error {
	for _, s := range series {
		if !grouped(s.Labels, q.By) {
			continue
		}
		k := sse.PairKey(s.Labels)
		g := q.groups[k]
		if g == nil {
			g = &measuredGroup{win: window{agg: q.TimeAgg}}
			q.groups[k] = g
		}
		for _, p := range s.Samples {
			if n := len(g.points); n > 0 && !p.T.After(g.points[n-1].T) {
				return errOrder
			}
			g.points = append(g.points, p)
		}
		if q.whole && len(s.Samples) > 0 {
			x.mr.group(k, s.Labels, s.Samples[0].T)
		}
	}
	return nil
}

// series is how many series are read of the metrics, a metric's own points
// among them: as many as hold the same at the interval of the rest.
func (x *mathRun) series() int {
	n := 0
	for _, q := range x.of {
		if q.Roll != nil {
			n += 2*len(q.groups)*int(x.mr.every/rules.Finest)/int(q.Roll.Every/rules.Finest) + 1
			if q.step > 0 {
				n += len(q.groups) * int(x.mr.every/rules.Finest) / int(q.step/rules.Finest)
			}
			continue
		}
		n += len(q.groups)
		if !q.Unfilled() {
			n += len(q.groups)
		}
	}
	return n
}

// keys has g know its metrics' groups.
func (x *mathRun) keys(g *monitorGroup) {
	if g.of != nil {
		return
	}
	g.of = make([]string, len(x.of))
	for i, q := range x.of {
		g.of[i] = sse.PairKey(project(g.labels, q.By))
	}
}

// seen has g know of its points before start, no evaluation's window having
// held them: since when it is there, and until when it was.
func (x *mathRun) seen(g *monitorGroup, start time.Time) {
	x.keys(g)
	if len(x.tops) > 0 {
		return // it is there while it is among the top
	}
	from := g.looked
	if g.last.After(from) {
		from = g.last
	}
	if !from.Before(start) {
		return
	}
	var ts []time.Time
	for i, q := range x.of {
		p := q.groups[g.of[i]]
		if !q.whole || p == nil || q.before {
			continue
		}
		if q.step > 0 {
			for _, s := range p.within[after(p.within, from):max(after(p.within, from), after(p.within, start))] {
				ts = append(ts, s.T)
			}
			continue
		}
		for _, s := range p.points[after(p.points, from):after(p.points, start)] {
			ts = append(ts, s.T)
		}
	}
	slices.SortFunc(ts, time.Time.Compare)
	for _, t := range ts {
		g.newest(t)
	}
}

// done lets go of what no window from start on holds.
func (x *mathRun) done(start time.Time) {
	if x.rolls {
		start = start.Truncate(time.Minute)
	}
	if x.grid > 0 {
		start = start.Add(-zeroKeeps)
	}
	if x.topsShifted() {
		start = start.Add(-topsBack)
	}
	for _, g := range x.mr.groups {
		x.seen(g, start)
	}
	i, _ := slices.BinarySearchFunc(x.times, start, time.Time.Compare)
	x.times = slices.Clone(x.times[i:])
	for _, q := range x.of {
		if i, _ := slices.BinarySearchFunc(q.starts, start, time.Time.Compare); i > 0 {
			q.starts = slices.Clone(q.starts[i:])
		}
		if i, _ := slices.BinarySearchFunc(q.begun, start, time.Time.Compare); i > 0 {
			q.begun = slices.Clone(q.begun[i:])
		}
		for k, g := range q.groups {
			g.trim(q, start)
			if len(g.points) == 0 && len(g.own) == 0 {
				delete(q.groups, k)
			}
		}
	}
}

// trim takes out the points no value from start on comes of.
func (g *measuredGroup) trim(q *measuredRun, start time.Time) {
	start = start.Add(-q.fillFor)
	if i := after(g.points, start); i > 0 {
		g.points = slices.Clone(g.points[i:])
	}
	if i, _ := slices.BinarySearchFunc(g.own, start, time.Time.Compare); i > 0 {
		g.own = slices.Clone(g.own[i:])
	}
	if i := after(g.within, start); i > 0 {
		g.within = slices.Clone(g.within[i:])
	}
}

// after is where the points at t or later begin.
func after(ps []prom.Sample, t time.Time) int {
	i, _ := slices.BinarySearchFunc(ps, t, func(p prom.Sample, t time.Time) int { return p.T.Compare(t) })
	return i
}

// size is how much is held of the metrics, in samples.
func (x *mathRun) size() int {
	n := len(x.times)
	for _, q := range x.of {
		n += len(q.starts) + len(q.begun)
		for _, g := range q.groups {
			n += 4 + len(g.points) + len(g.own) + len(g.within) + g.win.len()
			for _, ps := range g.parts {
				n += 2 * len(ps)
			}
		}
	}
	return n
}

// bring has g know what the evaluation at e does.
func (g *measuredGroup) bring(q *measuredRun, e time.Time) {
	e = e.Add(q.Ago) // as its points are
	if g.at.Equal(e) {
		return
	}
	g.at = e
	if q.keeps {
		g.recent = onClock(e.Add(-q.Ago), q.Roll.Every).Add(q.Ago - staysFilled)
	}
	if q.Roll != nil {
		over := e.Add(q.ahead - q.Roll.Every)
		g.known = over
		if !q.Unfilled() {
			i, _ := slices.BinarySearchFunc(g.own, over.Add(1), time.Time.Compare)
			if i < len(g.own) && len(g.sofar(q, g.own[i])) > 0 {
				i++
			}
			g.known = time.Time{}
			if i > 0 {
				g.known = g.own[i-1]
			}
		}
		return
	}
	if q.Unfilled() {
		g.known = e
		return
	}
	if i, _ := slices.BinarySearchFunc(g.own, e.Add(knows), time.Time.Compare); i > 0 {
		g.known = g.own[i-1]
	}
}

// sofar are the points of the interval of a .rollup() that begins at t that
// the evaluation g was brought to knows.
func (g *measuredGroup) sofar(q *measuredRun, t time.Time) []prom.Sample {
	a, b := after(g.within, t), after(g.within, g.at.Add(q.ahead))
	return g.within[a:max(a, b)]
}

// meets reports whether q may have a value at t: where any of its groups is there,
// or, at intervals picked by the window, any of a metric's whose are as its own.
func (q *measuredRun) meets(t, e time.Time) bool {
	if !q.Roll.Picked {
		return q.there(t, e)
	}
	return onClock(t.Add(-q.Ago), q.Roll.Every).Equal(t.Add(-q.Ago)) && slices.ContainsFunc(q.beside, func(o *measuredRun) bool { return o.there(t, e) })
}

// there reports whether any group has a point in the interval of a .rollup()
// that begins at t, by what the evaluation at e knows.
func (q *measuredRun) there(t, e time.Time) bool {
	if _, on := slices.BinarySearchFunc(q.starts, t, time.Time.Compare); !on {
		return false
	}
	known := e.Add(q.ahead)
	if q.step == 0 || !t.Add(q.Roll.Every).After(known) {
		return true
	}
	i, _ := slices.BinarySearchFunc(q.begun, t, time.Time.Compare)
	return i < len(q.begun) && q.begun[i].Before(known)
}

// newest has g know p's points in the interval, or at the time, t: from the
// first of them known, to the last. What it was before counts as one of now, as
// it has a value of it: an account didn't end a firing of a group with nothing
// else for longer than its timeout_h.
func (p *measuredGroup) newest(q *measuredRun, g *monitorGroup, t time.Time) {
	if q.Roll == nil {
		g.newest(t)
		return
	}
	if q.step == 0 {
		g.newest(t)
		g.newest(t.Add(q.Roll.Every - rules.Finest))
		return
	}
	ps := p.sofar(q, t)
	ps = ps[:after(ps, t.Add(q.Roll.Every))]
	if len(ps) == 0 {
		g.newest(t) // filled in there
		return
	}
	g.newest(ps[0].T)
	g.newest(ps[len(ps)-1].T.Add(q.step - rules.Finest))
}

// final is until when g's values are what they will be at every evaluation
// after the one it was brought to.
func (g *measuredGroup) final(q *measuredRun) time.Time {
	t := g.knownTo(q)
	if q.keeps && !t.Before(g.recent) {
		return g.recent.Add(-1) // what is filled in from there on won't be later
	}
	return t
}

// knownTo is final by what is known of its points alone.
func (g *measuredGroup) knownTo(q *measuredRun) time.Time {
	if q.Roll == nil {
		return g.known
	}
	over := g.at.Add(q.ahead - q.Roll.Every)
	if !over.Before(g.known) {
		return g.known
	}
	if !q.Unfilled() {
		// The newest it knows isn't over, and those up to it are on the line
		// to it.
		if i, _ := slices.BinarySearchFunc(g.own, g.known, time.Time.Compare); i > 0 {
			return g.own[i-1]
		}
		return time.Time{}
	}
	return over
}

// rolled is what the points of an interval that isn't over come to.
func (g *measuredGroup) rolled(q *measuredRun, t time.Time, ps []prom.Sample) float64 {
	v := ps[0].V
	for _, p := range ps[1:] {
		switch q.Roll.How {
		case "min":
			v = min(v, p.V)
		case "max":
			v = max(v, p.V)
		default:
			v += p.V
		}
	}
	switch q.Roll.How {
	case "avg":
		v /= float64(len(ps))
	}
	if q.Mod == "as_rate" {
		// Each point was read as a second's of the interval it is of. A sum is
		// over as much of the interval as has passed, any other over it all.
		over := q.Roll.Every
		if q.Roll.How == "sum" {
			over = (g.at.Add(q.ahead).Sub(t) + rules.Finest - 1).Truncate(rules.Finest)
		}
		v *= float64(q.step) / float64(over)
	}
	return v
}

// value is g's at t, as the evaluation it was brought to has it.
func (g *measuredGroup) value(q *measuredRun, t time.Time) (float64, bool) {
	if g == nil {
		return 0, false
	}
	if q.Roll != nil && (q.always && !onClock(t, q.Roll.Every).Equal(t) || !q.always && !q.meets(t, g.at)) {
		return 0, false
	}
	if q.step > 0 && t.Add(q.Roll.Every).After(g.at.Add(q.ahead)) {
		if ps := g.sofar(q, t); len(ps) > 0 {
			return g.rolled(q, t, ps), true
		}
		if q.Unfilled() || g.known.IsZero() || !g.known.Before(t) || t.Sub(g.known) > q.fillFor {
			return 0, false
		}
		if q.fill == "zero" {
			return 0, true
		}
		if ps := g.sofar(q, g.known); len(ps) > 0 && g.known.Add(q.Roll.Every).After(g.at.Add(q.ahead)) {
			return g.rolled(q, g.known, ps), true
		}
		j := after(g.points, g.known.Add(1))
		if j == 0 {
			return 0, false
		}
		return g.points[j-1].V, true
	}
	if q.Unfilled() {
		if i := after(g.points, t); i < len(g.points) && g.points[i].T.Equal(t) {
			return g.points[i].V, true
		}
		return 0, false
	}
	// Its own last point by then.
	i, on := slices.BinarySearchFunc(g.own, t, time.Time.Compare)
	if !on {
		if i--; i < 0 {
			return 0, false
		}
	}
	last := g.own[i]
	if last.After(g.known) {
		last = g.known
	}
	switch {
	case t.Sub(last) > q.fillFor:
		return 0, false
	case !on && q.keeps && t.Before(g.recent):
		if i := after(g.points, t); !q.lapses && i < len(g.points) && g.points[i].T.Equal(t) {
			return g.points[i].V, true
		}
		return 0, false
	case t.After(last) && q.fill == "zero":
		return 0, true
	case q.fill == "last":
		// As read, where each of its sources is held by itself.
		if t.After(g.known) {
			t = g.known
		}
		if i := after(g.points, t.Add(1)); i > 0 {
			return g.points[i-1].V, true
		}
		return 0, false
	case t.After(g.known):
		t = g.known
	}
	if v, ok := g.toward(q, last, t); ok {
		return v, true
	}
	j := after(g.points, t)
	switch {
	case j < len(g.points) && g.points[j].T.Equal(t):
		return g.points[j].V, true
	case j == 0:
		return 0, false
	case j == len(g.points):
		return g.points[j-1].V, true
	}
	a, b := g.points[j-1], g.points[j]
	return a.V + (b.V-a.V)*float64(t.Sub(a.T))/float64(b.T.Sub(a.T)), true
}

// toward is g's value at t on the line from its own at last to the newest it
// knows, when that is an interval that isn't over: its value is what there is of
// it so far, where the points read are on the line to what it came to.
func (g *measuredGroup) toward(q *measuredRun, last, t time.Time) (float64, bool) {
	if q.step == 0 || !t.After(last) || !t.Before(g.known) || !g.known.Add(q.Roll.Every).After(g.at.Add(q.ahead)) {
		return 0, false
	}
	if i, _ := slices.BinarySearchFunc(g.own, g.known, time.Time.Compare); i == 0 || !g.own[i-1].Equal(last) {
		return 0, false
	}
	i := after(g.points, last)
	ps := g.sofar(q, g.known)
	if len(ps) == 0 || i == len(g.points) || !g.points[i].T.Equal(last) {
		return 0, false
	}
	a, b := g.points[i].V, g.rolled(q, g.known, ps)
	return a + (b-a)*float64(t.Sub(last))/float64(g.known.Sub(last)), true
}

// in are the times in [from, to) that any metric has a point at.
func (x *mathRun) in(from, to time.Time) []time.Time {
	if x.grid > 0 {
		return x.every(from, to)
	}
	a, _ := slices.BinarySearchFunc(x.times, from, time.Time.Compare)
	b, _ := slices.BinarySearchFunc(x.times, to, time.Time.Compare)
	return x.times[a:max(a, b)]
}

// every are the times in [from, to) of the grid.
func (x *mathRun) every(from, to time.Time) []time.Time {
	from = onClock(from.Add(x.grid-1), x.grid)
	n := int((to.Sub(from) + x.grid - 1) / x.grid)
	if n <= 0 {
		return nil
	}
	if have := x.gridded; len(have) > 0 && !from.Before(have[0]) {
		// Of a window asked for before, by another group.
		if i := int(from.Sub(have[0]) / x.grid); i+n <= len(have) {
			return have[i : i+n]
		}
	}
	x.gridded = make([]time.Time, n)
	for i := range x.gridded {
		x.gridded[i] = from.Add(time.Duration(i) * x.grid)
	}
	return x.gridded
}

// some reports whether g has a value at one of the times in [start, end).
func (x *mathRun) some(q *measuredRun, g *measuredGroup, start, end time.Time) bool {
	if g == nil {
		return false
	}
	if q.Roll != nil {
		return slices.ContainsFunc(x.in(start, end), func(t time.Time) bool { _, ok := g.value(q, t); return ok })
	}
	if q.Unfilled() {
		i := after(g.points, start)
		return i < len(g.points) && g.points[i].T.Before(end)
	}
	i, _ := slices.BinarySearchFunc(g.own, end, time.Time.Compare)
	if i == 0 {
		return false
	}
	last := g.own[i-1]
	if last.After(g.known) {
		last = g.known
	}
	if !last.Before(start) {
		return true
	}
	till := last.Add(q.fillFor + 1)
	if till.After(end) {
		till = end
	}
	return len(x.in(start, till)) > 0
}

// windowOf is a group's window at the evaluation at e, from start to end.
func (x *mathRun) windowOf(g *monitorGroup, e, start, end time.Time) heldWindow {
	mr := x.mr
	start, end = x.minutes(start, end)
	x.seen(g, start)
	g.looked = end
	of := make([]*measuredGroup, len(x.of))
	w := heldWindow{every: mr.every, empty: true, spent: true}
	for i, q := range x.of {
		p := q.groups[g.of[i]]
		of[i] = p
		if p != nil {
			p.bring(q, e)
		}
		if q.whole && p != nil {
			w.spent = w.spent && after(p.points, start) == len(p.points)
			w.empty = w.empty && !x.some(q, p, start, end)
		}
	}
	if w.empty && x.grid == 0 && (mr.m.Query.Counted() || !x.zero) {
		return w
	}
	for _, s := range x.tops {
		if !x.among(s, e, start, end)[g.of[s.of]] {
			w.out, w.empty = !w.empty, true
			return w
		}
	}
	if mr.m.Query.Counted() {
		x.apart(g, of, &w, e, start, end)
	} else if x.grid > 0 {
		x.zeroed(g, of, &w, e, start, end)
	} else {
		x.each(g, of, &w, e, start, end)
	}
	switch {
	case math.IsNaN(w.v):
		// 0/0 is as no data.
		w.v, w.some, w.empty = 0, false, true
	case math.IsInf(w.v, 0):
		w.v, w.some, w.divided = 0, false, true
	}
	return w
}

// gone reports whether no group of q has a value from start to end.
func (x *mathRun) gone(q *measuredRun, e, start, end time.Time) bool {
	if q.at.Equal(e) {
		return q.none
	}
	q.at, q.none = e, true
	if q.Roll != nil {
		// One that begins after the window is there to be read, though not in it.
		end = e.Add(q.ahead)
	} else if q.Ago > 0 {
		end = end.Add(min(q.Ago, knows)) // as is a point that soon after it, of what was before
	}
	for _, g := range q.groups {
		g.bring(q, e)
		if x.some(q, g, start, end) {
			q.none = false
			break
		}
	}
	return q.none
}

// apart works the arithmetic out of what each metric's window comes to by
// itself: what Datadog does with .as_count().
func (x *mathRun) apart(g *monitorGroup, of []*measuredGroup, w *heldWindow, e, start, end time.Time) {
	missing := false
	for i, q := range x.of {
		x.vals[i] = 0
		if x.some(q, of[i], start, end) {
			x.vals[i] = x.alone(q, of[i], start, end)
		} else {
			missing = missing || !x.zero && !x.gone(q, e, start, end)
		}
	}
	if missing {
		w.empty = true
		return
	}
	for i, q := range x.of {
		if of[i] != nil && q.whole {
			if t, ok := x.last(q, of[i], start, end); ok {
				of[i].newest(q, g, t)
			}
		}
	}
	w.v, w.some, w.full = x.mr.m.Query.Value(x.vals), true, true
}

// alone is what g's window from start to end comes to.
func (x *mathRun) alone(q *measuredRun, g *measuredGroup, start, end time.Time) float64 {
	if g.fed.Before(start) {
		g.fed = start
	}
	if q.Unfilled() && q.Roll == nil {
		for j := after(g.points, g.fed); j < len(g.points) && g.points[j].T.Before(end); j++ {
			g.win.add(g.points[j])
		}
		g.fed = end
		g.win.drop(start)
		v, _ := g.win.value(0, 0)
		return v
	}
	at := func(t time.Time) (float64, bool) { return g.value(q, t) }
	g.fed = x.feed(&g.win, g.fed, g.final(q).Add(1), end, at)
	g.win.drop(start)
	win := x.held(&g.win, g.fed, end, at)
	v, _ := win.value(0, 0)
	return v
}

// feed adds to win its values from fed on, before known and end, and is how
// far it came.
func (x *mathRun) feed(win *window, fed, known, end time.Time, at func(time.Time) (float64, bool)) time.Time {
	if known.After(end) {
		known = end
	}
	if !known.After(fed) {
		return fed
	}
	for _, t := range x.in(fed, known) {
		if v, ok := at(t); ok {
			win.add(prom.Sample{T: t, V: v})
		}
	}
	return known
}

// held is win with its values from fed to end, which are others at the next
// evaluation.
func (x *mathRun) held(win *window, fed, end time.Time, at func(time.Time) (float64, bool)) window {
	if !fed.Before(end) {
		return *win
	}
	w := window{agg: win.agg, bucket: win.bucket, sum: win.sum, vals: slices.Clone(win.vals[win.head:]), best: slices.Clone(win.best)}
	x.feed(&w, fed, end, end, at)
	return w
}

// last is the newest time in [start, end) g has a value at.
func (x *mathRun) last(q *measuredRun, g *measuredGroup, start, end time.Time) (time.Time, bool) {
	ts := x.in(start, end)
	for i := len(ts) - 1; i >= 0; i-- {
		if _, ok := g.value(q, ts[i]); ok {
			return ts[i], true
		}
	}
	return time.Time{}, false
}

// each works it out at each time in the window, and the window's aggregator
// over that. Where one has no value (but for zero), or it divides by zero,
// there is none. With zero a group is there from its first point until 24 hours
// after its last, as an account had one that stopped at 0.
func (x *mathRun) each(g *monitorGroup, of []*measuredGroup, w *heldWindow, e, start, end time.Time) {
	if w.empty && g.last.IsZero() {
		return // not there yet: once it is, it is 0 at the times before too
	}
	var gone uint64
	till := end // from here on not all is known
	for i, q := range x.of {
		if !x.zero && x.gone(q, e, start, end) {
			gone |= 1 << i
		}
		if p := of[i]; p != nil && (!q.Unfilled() || q.Roll != nil) {
			if t := p.final(q); t.Before(till) {
				till = t.Add(1)
			}
		} else if q.Roll != nil {
			if t := e.Add(q.Ago + q.ahead - q.Roll.Every); t.Before(till) {
				till = t.Add(1)
			}
		}
	}
	if g.gone != gone {
		// Another reading of every time in it.
		g.win, g.done, g.gone = window{agg: g.win.agg, bucket: g.win.bucket}, time.Time{}, gone
		g.divided = time.Time{}
	}
	var divided time.Time // the last it divided by zero at
	at := func(t time.Time) (float64, bool) {
		if !x.begun(t, e) {
			return 0, false
		}
		some := false
		for i, q := range x.of {
			v, ok := of[i].value(q, t)
			if !ok && !x.zero && gone&(1<<i) == 0 {
				return 0, false
			}
			x.vals[i], some = v, some || ok && q.whole
			x.has[i] = ok && q.whole
		}
		if some {
			for i, q := range x.of {
				if x.has[i] {
					of[i].newest(q, g, t)
				}
			}
		} else if !g.last.IsZero() && t.Sub(g.last) >= newGroupAfter {
			return 0, false
		}
		v := x.mr.m.Query.Value(x.vals)
		if math.IsInf(v, 0) {
			divided = t
		}
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	if g.done.Before(start) {
		g.done = start
	}
	g.done = x.feed(&g.win, g.done, till, end, at)
	g.win.drop(start)
	if !divided.IsZero() {
		g.divided = divided
	}
	win := x.held(&g.win, g.done, end, at)
	if divided.IsZero() {
		divided = g.divided
	}
	w.full = !x.mr.m.RequireFullWindow || x.full(win, start, end)
	w.v, w.some = win.value(0, 0)
	w.divided = !w.some && !divided.IsZero() && !divided.Before(start)
	w.empty = !w.some && !w.divided
}

// full is window.full of a window that may be of a .rollup()'s intervals: the
// first that begins in it is there, or one within its first bucket is.
func (x *mathRun) full(win window, start, end time.Time) bool {
	first := start.Add(win.bucket - 1)
	long := false
	for _, q := range x.of {
		if q.Roll == nil || q.before {
			continue
		}
		long = true
		// Its intervals are as long after the clock's as it was before.
		if t := onClock(start.Add(q.Roll.Every-1-q.Ago), q.Roll.Every).Add(q.Ago); t.After(first) {
			first = t
		}
		win.bucket = max(win.bucket, q.Roll.Every)
	}
	if !long {
		every := x.mr.every
		if x.grid > 0 {
			every = x.grid
		}
		return win.full(start, end, every, nil)
	}
	if win.len() == 0 || win.vals[win.head].T.After(first) {
		return false
	}
	return int(end.Sub(start)/win.bucket)-win.filled(start.UnixNano()%int64(win.bucket)) <= 3
}

// begun reports whether anything of the query is there at t by the evaluation at
// e: with nothing but .rollup()s, whose interval none has a point in yet, not.
func (x *mathRun) begun(t, e time.Time) bool {
	for _, q := range x.of {
		if q.Roll == nil || q.there(t, e.Add(q.Ago)) {
			return true
		}
	}
	return false
}

// project is what labels say of keys.
func project(labels map[string]string, keys []string) map[string]string {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := labels[k]; ok {
			out[k] = v
		}
	}
	return out
}

// mathValue is what a step of arithmetic with a default_zero() in it comes to.
type mathValue struct {
	v  float64
	ok bool
}

// zeroed is each, with a default_zero() in the query: at every interval of the
// grid a group is there it has a value, 0 where what is in the default_zero()
// has none, from before it began too.
func (x *mathRun) zeroed(g *monitorGroup, of []*measuredGroup, w *heldWindow, e, start, end time.Time) {
	var gone uint64
	till, there := end, false // from here on not all is known
	for i, q := range x.of {
		if x.gone(q, e, start.Add(-zeroKeeps), end) {
			gone |= 1 << i
		}
		to := end
		if q.Ago > 0 {
			// What it was that soon after the window is known already, and an
			// account had a group of it there, at 0, in the minute before.
			to = end.Add(min(q.Ago, knows))
		}
		x.has[i] = x.some(q, of[i], start.Add(-zeroKeeps), to)
		there = there || x.has[i] && q.whole
		if p := of[i]; p != nil {
			if t := p.final(q); t.Before(till) {
				till = t.Add(1)
			}
		}
	}
	if !there || !x.joined(gone) {
		g.win, g.done, g.gone = window{agg: g.win.agg, bucket: g.win.bucket}, time.Time{}, 0
		w.empty = true
		return
	}
	if g.gone != gone {
		g.win, g.done, g.gone = window{agg: g.win.agg, bucket: g.win.bucket}, time.Time{}, gone
		g.divided = time.Time{}
	}
	var divided, last time.Time
	at := func(t time.Time) (float64, bool) {
		last = t
		for i, q := range x.of {
			x.vals[i], x.has[i] = of[i].value(q, t)
			if x.has[i] && q.whole {
				of[i].newest(q, g, t)
			}
			x.has[i] = x.has[i] || gone&(1<<i) != 0 || x.countlike(i)
		}
		v, ok := x.come()
		if ok && math.IsInf(v, 0) {
			divided = t
		}
		return v, ok && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	if g.done.Before(start) {
		g.done = start
	}
	g.done = x.feed(&g.win, g.done, till, end, at)
	g.win.drop(start)
	if !divided.IsZero() {
		g.divided = divided
	}
	win := x.held(&g.win, g.done, end, at)
	if divided.IsZero() {
		divided = g.divided
	}
	w.v, w.some = win.value(0, 0)
	w.full = !x.mr.m.RequireFullWindow || x.full(win, start, end)
	w.divided = !w.some && !divided.IsZero() && !divided.Before(start)
	w.empty = !w.some && !w.divided
	if w.some && !last.IsZero() {
		g.newest(last.Add(max(0, x.grid-rules.Finest))) // its zeros are data
	}
}

// countlike reports whether the metric at i is a count or a rate, which is 0
// where it has nothing.
func (x *mathRun) countlike(i int) bool {
	return x.of[i].Mod != "" || x.kinds[i] == "count"
}

// come is what the arithmetic comes to of vals, and whether it has a value.
func (x *mathRun) come() (float64, bool) {
	q := x.mr.m.Query
	n := len(q.Of)
	if q.Change == nil {
		return x.steps(x.vals, x.has)
	}
	is, on := x.steps(x.vals[:n], x.has[:n])
	was, before := x.steps(x.vals[n:], x.has[n:])
	if q.Change.Percent {
		return (is - was) / was * 100, on && before
	}
	return is - was, on && before
}

func (x *mathRun) steps(vals []float64, has []bool) (float64, bool) {
	st := x.st[:0]
	for _, s := range x.mr.m.Query.Math {
		n := len(st)
		switch s.Op {
		case "of":
			v := mathValue{vals[s.Of], has[s.Of]}
			if !v.ok {
				v.v = 0
			}
			st = append(st, v)
		case "n":
			st = append(st, mathValue{s.N, true})
		case "neg":
			st[n-1].v = -st[n-1].v
		case "zero":
			if v := st[n-1].v; !st[n-1].ok || math.IsNaN(v) || math.IsInf(v, 0) {
				st[n-1] = mathValue{0, true}
			}
		default:
			a, b := st[n-2], st[n-1]
			switch s.Op {
			case "+":
				a.v += b.v
			case "-":
				a.v -= b.v
			case "*":
				a.v *= b.v
			case "/":
				a.v /= b.v
			}
			a.ok = a.ok && b.ok
			st = append(st[:n-2], a)
		}
	}
	x.st = st
	return st[0].v, st[0].ok
}

// joined reports whether the group is there, by which metrics it is there for
// (has) and which no group is (gone): in arithmetic of two sides it is where
// either has it when both are counts, rates or default_zero()s, and else where
// both do. What it was before counts as what it is does.
func (x *mathRun) joined(gone uint64) bool {
	type side struct{ there, zero, any bool }
	var st []side
	n := len(x.mr.m.Query.Of)
	for _, s := range x.mr.m.Query.Math {
		k := len(st)
		switch s.Op {
		case "of":
			on, none := x.has[s.Of], gone&(1<<s.Of) != 0
			if x.mr.m.Query.Change != nil {
				on, none = on || x.has[n+s.Of], none && gone&(1<<(n+s.Of)) != 0
			}
			st = append(st, side{there: on, zero: x.countlike(s.Of), any: none})
		case "n":
			st = append(st, side{any: true, zero: true})
		case "neg":
		case "zero":
			st[k-1].zero = true
		default:
			a, b := st[k-2], st[k-1]
			switch {
			case a.any:
				a = side{there: b.there, zero: a.zero && b.zero, any: b.any}
			case b.any:
				a.zero = a.zero && b.zero
			case a.zero && b.zero:
				a.there = a.there || b.there
			default:
				a = side{there: a.there && b.there}
			}
			st = append(st[:k-2], a)
		}
	}
	return st[0].there
}
