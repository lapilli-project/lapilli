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
	// times are those at which any group of any metric has a point: where
	// Datadog fills the others in.
	times []time.Time
	vals  []float64
}

// measuredRun is one of the metrics.
type measuredRun struct {
	rules.MonitorQuery
	// whole says it is grouped by the query's every key: a group is there
	// while one of these has a value.
	whole  bool
	groups map[string]*measuredGroup
	to     time.Time // read up to
	// none says no group has a value of it in the window of the evaluation at
	// at: every group then has 0.
	none bool
	at   time.Time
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
	// win is, where each metric's window is aggregated by itself, that of its
	// values before fed.
	win window
	fed time.Time
}

// mathPiece is how many points of each group a request asks for: a day at the
// finest interval.
const mathPiece = 8640

func newMathRun(mr *monitorRun, kinds []string) *mathRun {
	x := &mathRun{mr: mr, zero: true}
	for i, q := range mr.m.Query.Metrics() {
		x.of = append(x.of, &measuredRun{MonitorQuery: q, whole: len(q.By) == len(mr.m.Query.By), groups: map[string]*measuredGroup{}})
		x.zero = x.zero && (q.Mod != "" || kinds[i] == "count")
	}
	x.vals = make([]float64, len(x.of))
	return x
}

// mathRange is what a replay reads of a metric for the evaluations of p: of
// one filled in, as far on as they know.
func mathRange(q rules.MonitorQuery, p [2]time.Time, delay time.Duration) [2]time.Time {
	if !q.Unfilled() {
		p[1] = p[1].Add(delay + knows)
	}
	return p
}

// read reads the metrics as far as the evaluations in p need them.
func (x *mathRun) read(ctx context.Context, h History, p [2]time.Time) error {
	mr := x.mr
	for _, q := range x.of {
		r := mathRange(q.MonitorQuery, p, mr.delay)
		if r[0].Before(q.to) {
			r[0] = q.to
		}
		if !r[0].Before(r[1]) {
			continue
		}
		q.to = r[1]
		inner := q.Inner(mr.every)
		got, err := h.QueryRange(ctx, inner, r[0], r[1], mr.every)
		if err != nil {
			return err
		}
		x.times = append(x.times, timesOf(got, int(r[1].Sub(r[0])/mr.every))...)
		if err := x.add(q, got); err != nil {
			return err
		}
		if q.Unfilled() {
			continue
		}
		if got, err = h.QueryRange(ctx, rules.OwnPoints(inner), r[0], r[1], mr.every); err != nil {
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
	slices.SortFunc(x.times, time.Time.Compare)
	x.times = slices.CompactFunc(x.times, time.Time.Equal)
	return nil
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
// among them.
func (x *mathRun) series() int {
	n := 0
	for _, q := range x.of {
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
		if !q.whole || p == nil {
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
	for _, g := range x.mr.groups {
		x.seen(g, start)
	}
	i, _ := slices.BinarySearchFunc(x.times, start, time.Time.Compare)
	x.times = slices.Clone(x.times[i:])
	for _, q := range x.of {
		for k, g := range q.groups {
			g.trim(start)
			if len(g.points) == 0 && len(g.own) == 0 {
				delete(q.groups, k)
			}
		}
	}
}

// trim takes out the points no value from start on comes of.
func (g *measuredGroup) trim(start time.Time) {
	start = start.Add(-fillFor)
	if i := after(g.points, start); i > 0 {
		g.points = slices.Clone(g.points[i:])
	}
	if i, _ := slices.BinarySearchFunc(g.own, start, time.Time.Compare); i > 0 {
		g.own = slices.Clone(g.own[i:])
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
		for _, g := range q.groups {
			n += 4 + len(g.points) + len(g.own) + g.win.len()
		}
	}
	return n
}

// bring has g know what the evaluation at e does.
func (g *measuredGroup) bring(q *measuredRun, e time.Time) {
	if g.at.Equal(e) {
		return
	}
	g.at = e
	if q.Unfilled() {
		g.known = e
		return
	}
	if i, _ := slices.BinarySearchFunc(g.own, e.Add(knows), time.Time.Compare); i > 0 {
		g.known = g.own[i-1]
	}
}

// value is g's at t, as the evaluation it was brought to has it.
func (g *measuredGroup) value(q *measuredRun, t time.Time) (float64, bool) {
	if g == nil {
		return 0, false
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
	if t.Sub(last) > fillFor {
		return 0, false
	}
	if t.After(g.known) {
		t = g.known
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

// in are the times in [from, to) that any metric has a point at.
func (x *mathRun) in(from, to time.Time) []time.Time {
	a, _ := slices.BinarySearchFunc(x.times, from, time.Time.Compare)
	b, _ := slices.BinarySearchFunc(x.times, to, time.Time.Compare)
	return x.times[a:max(a, b)]
}

// some reports whether g has a value at one of the times in [start, end).
func (x *mathRun) some(q *measuredRun, g *measuredGroup, start, end time.Time) bool {
	if g == nil {
		return false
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
	till := last.Add(fillFor + 1)
	if till.After(end) {
		till = end
	}
	return len(x.in(start, till)) > 0
}

// windowOf is a group's window at the evaluation at e, from start to end.
func (x *mathRun) windowOf(g *monitorGroup, e, start, end time.Time) heldWindow {
	mr := x.mr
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
	if w.empty && (mr.m.Query.Counted() || !x.zero) {
		return w
	}
	if mr.m.Query.Counted() {
		x.apart(g, of, &w, e, start, end)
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
				g.newest(t)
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
	if q.Unfilled() {
		for j := after(g.points, g.fed); j < len(g.points) && g.points[j].T.Before(end); j++ {
			g.win.add(g.points[j])
		}
		g.fed = end
		g.win.drop(start)
		v, _ := g.win.value(0, 0)
		return v
	}
	at := func(t time.Time) (float64, bool) { return g.value(q, t) }
	g.fed = x.feed(&g.win, g.fed, g.known.Add(1), end, at)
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
	var gone uint64
	till := end // from here on not all is known
	for i, q := range x.of {
		if !x.zero && x.gone(q, e, start, end) {
			gone |= 1 << i
		}
		if p := of[i]; p != nil && !q.Unfilled() && p.known.Before(till) {
			till = p.known.Add(1)
		}
	}
	if g.gone != gone {
		// Another reading of every time in it.
		g.win, g.done, g.gone = window{agg: g.win.agg, bucket: g.win.bucket}, time.Time{}, gone
		g.divided = time.Time{}
	}
	var divided time.Time // the last it divided by zero at
	at := func(t time.Time) (float64, bool) {
		some := false
		for i, q := range x.of {
			v, ok := of[i].value(q, t)
			if !ok && !x.zero && gone&(1<<i) == 0 {
				return 0, false
			}
			x.vals[i], some = v, some || ok && q.whole
		}
		if some {
			g.newest(t)
		} else if g.last.IsZero() || t.Before(g.since) || t.Sub(g.last) >= newGroupAfter {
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
	w.full = !x.mr.m.RequireFullWindow || win.full(start, end, x.mr.every, nil)
	w.v, w.some = win.value(0, 0)
	w.divided = !w.some && !divided.IsZero() && !divided.Before(start)
	w.empty = !w.some && !w.divided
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
