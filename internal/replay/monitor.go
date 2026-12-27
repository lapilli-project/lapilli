package replay

// Datadog's metric monitors, evaluated on their metric's points as
// Datadog documents it (docs/design/datadog.md): a window aggregated at
// each evaluation, a state per group, no "for".

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// Datadog is the history Datadog's monitors are replayed against. Its
// QueryRange gives the points of expr, a monitor's inner query, at every
// step from start up to, not including, end, each at its interval's start:
// series labelled by their group's tags.
type Datadog interface {
	History
	// MetricType is the type Datadog's metadata gives a metric, and how often it
	// is sent, 0 where it doesn't say.
	MetricType(ctx context.Context, metric string) (typ string, sent time.Duration, err error)
	MaxSamples() int
}

// WithDatadog is h, the history of the rules written in PromQL and LogQL,
// with Datadog beside it, for its monitors. Without it, a monitor fails.
func WithDatadog(h History, dd Datadog) History {
	if dd == nil {
		return h
	}
	w := besides(h)
	w.dd = dd
	return w
}

var errNoDatadog = errors.New("it is a Datadog monitor, and there is no Datadog to ask (--datadog)")

// notReplayed is a rule the history says can't be replayed, for a reason
// of the rule's own.
type notReplayed struct{ why string }

func (e *notReplayed) Error() string { return e.why }

// NewGroupAfter is how long a group must have had no point to be new
// again, as Datadog's new_group_delay counts.
const newGroupAfter = 24 * time.Hour

// monitorLookback is how much of the metric is read before the first
// evaluation: whole days covering the window and a day, which tells a new
// group from one seen.
func monitorLookback(m *rules.Monitor, delay time.Duration) time.Duration {
	const day = 24 * time.Hour
	need := max(m.Query.Window, newGroupAfter) + delay
	return (need + day - 1) / day * day
}

// monitorEvals are the first and last evaluations in [from, to], on the
// monitor's frequency from the Unix epoch.
func monitorEvals(m *rules.Monitor, from, to time.Time) (first, last time.Time) {
	f := m.Frequency()
	first = from.Truncate(f)
	if first.Before(from) {
		first = first.Add(f)
	}
	return first, to.Truncate(f)
}

// monitorPieces are the ranges of a monitor's metric a replay of the
// evaluations in [from, to] asks for, each at most a chunk of points, from
// lookback before from: monitors of one period and interval ask for the
// same ones.
func monitorPieces(r rules.Rule, from, to time.Time) (every time.Duration, pieces [][2]time.Time) {
	m := r.Monitor
	every = m.Points(r.Late, r.Points)
	delay, _ := m.Delay(r.Late)
	_, last := monitorEvals(m, from, to)
	lo := from.Add(-monitorLookback(m, delay)).Truncate(every)
	hi := last.Add(-delay).Truncate(every)
	size := chunk * every
	b := lo.Add(size)
	if len(m.Query.Math) > 0 {
		if every == rules.Finest {
			size = mathPiece * every
		}
		first := size
		if m.Query.Window >= 24*time.Hour {
			// Fewer points of each group than a day at the finest: those that
			// come later than the first piece aren't counted before a piece is asked.
			size = max(size, chunk*coarsest(m))
		}
		// The short one first: how many groups it has says how much of the
		// others to ask at once.
		if part := hi.Sub(lo) % size; part > 0 {
			first = min(first, part)
		}
		b = lo.Add(first)
	}
	for a := lo; a.Before(hi); a, b = b, b.Add(size) {
		if b.After(hi) {
			b = hi
		}
		pieces = append(pieces, [2]time.Time{a, b})
	}
	return every, pieces
}

// coarsest is the interval every metric of m is read at, or at a longer one.
func coarsest(m *rules.Monitor) time.Duration {
	least := time.Duration(math.MaxInt64)
	for _, q := range m.Query.Metrics() {
		if q = q.Planned(); q.Roll == nil {
			return rules.Finest
		}
		if step, _ := unfinished(q, apart(m)); step > 0 {
			least = min(least, step)
		}
		least = min(least, q.Roll.Every)
	}
	return least
}

// ofKinds is r with its query's metrics' types said (MonitorQuery.OfKinds).
func ofKinds(r rules.Rule, kinds []string, sent []time.Duration) rules.Rule {
	m := *r.Monitor
	m.Query = m.Query.OfKinds(kinds, sent)
	r.Monitor = &m
	return r
}

// typed is r as it will ask h, where that goes by its metrics' types: told
// beforehand, so that monitors of one query share its answer. A type that can't
// be had is left for the replay to say so. The client keeps each, so none is asked
// twice.
func typed(ctx context.Context, h History, r rules.Rule) rules.Rule {
	if r.Monitor == nil {
		return r
	}
	dd, ok := datadogOf(h)
	if !ok {
		return r
	}
	if c := r.Monitor.Composite; c != nil {
		m, of := *r.Monitor, *c
		of.Of = slices.Clone(c.Of)
		for i := range of.Of {
			of.Of[i] = typed(ctx, h, of.Of[i])
		}
		m.Composite, r.Monitor = &of, &m
		return r
	}
	if !r.Monitor.Query.Typed() {
		return r
	}
	var kinds []string
	var sent []time.Duration
	for _, q := range r.Monitor.Query.Metrics() {
		kind, each, err := dd.MetricType(ctx, q.Metric)
		if err != nil {
			return r
		}
		kinds, sent = append(kinds, kind), append(sent, each)
	}
	return ofKinds(r, kinds, sent)
}

// times is series with each value so many times itself.
func times(series []prom.Series, by float64) []prom.Series {
	if by == 1 {
		return series
	}
	out := make([]prom.Series, len(series))
	for i, s := range series {
		out[i] = prom.Series{Labels: s.Labels, Samples: slices.Clone(s.Samples)}
		for j := range out[i].Samples {
			out[i].Samples[j].V *= by
		}
	}
	return out
}

// monitorRanges are what a replay of r's evaluations in [from, to] asks.
func monitorRanges(r rules.Rule, from, to time.Time) []askedRange {
	if c := r.Monitor.Composite; c != nil {
		var out []askedRange
		for _, of := range c.Of {
			out = append(out, monitorRanges(of, from, to)...)
		}
		return out
	}
	if r.Monitor.Query.Ranked() {
		rank := newRankRun(r)
		_, pieces := monitorPieces(rank.rule, from, to)
		var out []askedRange
		for _, p := range pieces {
			out = append(out, rank.asks(p)...)
		}
		return out
	}
	r = ofKinds(r, nil, nil)
	every, pieces := monitorPieces(r, from, to)
	if q := r.Monitor.Query; len(q.Math) > 0 {
		var out []askedRange
		delay, _ := r.Monitor.Delay(r.Late)
		for _, m := range q.Metrics() {
			var to time.Time
			for _, p := range pieces {
				if p = mathRange(m.Planned(), p, delay); p[0].Before(to) {
					p[0] = to
				}
				if to = p[1]; !p[0].Before(p[1]) {
					continue
				}
				values, own, within, level := mathAsks(m.Planned(), p, every, apart(r.Monitor))
				if own != nil && m.Unfilled() {
					values, own, level = *own, nil, nil // as mathRun.read
				}
				out = append(out, values)
				if own != nil {
					out = append(out, *own)
				}
				if within != nil {
					out = append(out, *within)
				}
				if level != nil {
					out = append(out, *level)
				}
			}
		}
		return out
	}
	expr := r.Monitor.Query.Inner(every)
	out := make([]askedRange, len(pieces))
	for i, p := range pieces {
		out[i] = askedRange{expr: expr, start: p[0], end: p[1], step: every}
	}
	if h, ok := monitorHours(every, pieces); ok {
		for _, expr := range counts(r.Monitor, every) {
			out = append(out, askedRange{expr: expr, start: h[0], end: h[1], step: tally(every)})
		}
	}
	return out
}

// The states of a monitor's group.
type monitorState uint8

const (
	stateOK monitorState = iota
	stateWarn
	stateAlert
	stateNoData
	stateGone // of a trail: Datadog has let go of the group
)

// monitorGroup is a group as a replay follows it.
type monitorGroup struct {
	labels map[string]string
	// points are those read and not yet past every window, in time order:
	// those before next are in the window or before it, the rest after.
	points []prom.Sample
	next   int
	win    window
	// newests are, of a percentile()'s points, each of a whole window, when
	// the newest value in it was: one for each of points.
	newests []time.Time
	// slow are when it is read at rules.Finest (slowTimes); own are then
	// the times of its own points, the others' being filled in: those from
	// known on, the newest an evaluation has known, whose value is value.
	// fine says the last evaluation was in one.
	slow  stretches
	fine  bool
	fed   bool // a point of its own has been
	own   []time.Time
	known time.Time
	value float64
	// read is the time of the newest point read: the next is after it.
	read time.Time
	// last is the newest point fed, and since when the group has been new:
	// its first after newGroupAfter without one.
	last, since time.Time
	state       monitorState
	firing      bool
	// resolved says timeout_h resolved it: evaluated afresh at its next
	// point.
	resolved bool
	// judged says an evaluation has given it a state.
	judged bool
	out    []prom.Sample
	// assumed says it starts firing for another's sake (held0), until an
	// evaluation of its own: one gone before any was never seen to.
	assumed bool
	// entered is, with a top(), the evaluation the group is new from: that it
	// was among them at first, or after a day without; among is the last it was.
	entered, among time.Time
	// Of arithmetic: of are the keys of its metrics' groups, done how far win
	// has the times of, gone the metrics read as 0 in it, and divided the last
	// time of those it divided by zero at.
	// looked is the end of the last window evaluated.
	of      []string
	looked  time.Time
	done    time.Time
	gone    uint64
	divided time.Time
}

// window holds the points of the last window, aggregated as they come and
// go: a sum, and the points a minimum or maximum may yet be.
type window struct {
	agg   string
	vals  []prom.Sample
	head  int
	sum   float64
	moved int
	best  []prom.Sample
	// bucket is what a full window is counted in (require_full_window);
	// counts are of the buckets with a point, kept as points come and go,
	// one for each place in a bucket a window has started at: ten at most,
	// as evaluations are whole minutes apart. scanned is the points read to
	// begin them.
	bucket  time.Duration
	counts  []bucketCount
	scanned int
	// weigh says how many of the finest intervals a point is of, where they
	// aren't alike: an average's points weigh so, and of is their sum.
	weigh func(time.Time) float64
	of    float64
}

// put adds v, of a point at t, to the sum, or with by -1 takes it out.
func (w *window) put(t time.Time, v, by float64) {
	if w.weigh != nil && w.agg == "avg" {
		n := w.weigh(t)
		w.of += by * n
		v *= n
	}
	w.sum += by * v
}

// bucketCount is how many buckets have a point, of buckets that start phase
// nanoseconds after a whole one.
type bucketCount struct {
	phase int64
	n     int
}

// at is the bucket of t, of buckets that start at phase.
func (w *window) at(t time.Time, phase int64) int64 {
	return (t.UnixNano() - phase) / int64(w.bucket)
}

func (w *window) add(p prom.Sample) {
	for i := range w.counts {
		c := &w.counts[i]
		if w.len() == 0 || w.at(w.vals[len(w.vals)-1].T, c.phase) != w.at(p.T, c.phase) {
			c.n++
		}
	}
	w.vals = append(w.vals, p)
	w.put(p.T, p.V, 1)
	w.moved++
	if w.agg == "min" || w.agg == "max" {
		for len(w.best) > 0 && !w.beats(w.best[len(w.best)-1].V, p.V) {
			w.best = w.best[:len(w.best)-1]
		}
		w.best = append(w.best, p)
	}
}

// beats reports whether a stays the minimum or maximum beside a later b.
func (w *window) beats(a, b float64) bool {
	if w.agg == "max" {
		return a > b
	}
	return a < b
}

// drop takes out the points before from.
func (w *window) drop(from time.Time) {
	most := 0.0
	for w.head < len(w.vals) && w.vals[w.head].T.Before(from) {
		most = max(most, math.Abs(w.vals[w.head].V))
		w.put(w.vals[w.head].T, w.vals[w.head].V, -1)
		for i := range w.counts {
			// The last point of its bucket to go.
			c := &w.counts[i]
			if w.head+1 == len(w.vals) || w.at(w.vals[w.head+1].T, c.phase) != w.at(w.vals[w.head].T, c.phase) {
				c.n--
			}
		}
		w.moved++
		w.head++
	}
	for len(w.best) > 0 && w.best[0].T.Before(from) {
		w.best = w.best[1:]
	}
	if w.head > len(w.vals)/2 && w.head > 64 {
		w.vals = append(w.vals[:0:0], w.vals[w.head:]...)
		w.head = 0
	}
	// A running sum drifts: added again from its points now and then, and where
	// what is left may be no more than that.
	if w.moved > 4*len(w.vals)+1024 || most > 0 && math.Abs(w.sum) <= 1e-9*most {
		w.resum()
	}
}

// resum adds the sum up again from its points.
func (w *window) resum() {
	w.sum, w.of, w.moved = 0, 0, 0
	for _, p := range w.vals[w.head:] {
		w.put(p.T, p.V, 1)
	}
}

func (w *window) len() int { return len(w.vals) - w.head }

// value is the aggregate of the window and of held more points after its own,
// each of v; false when it has none.
func (w *window) value(held int, v float64) (float64, bool) {
	switch {
	case w.len()+held == 0:
		return 0, false
	case w.agg == "sum":
		return w.sum + v*float64(held), true
	case w.agg == "avg" && w.weigh != nil:
		return (w.sum + v*float64(held)) / (w.of + float64(held)), true
	case w.agg == "avg":
		return (w.sum + v*float64(held)) / float64(w.len()+held), true
	case len(w.best) == 0:
		return v, held > 0
	case held > 0 && !w.beats(w.best[0].V, v):
		return v, true
	}
	return w.best[0].V, true
}

// full reports whether the window from from to to, which holds the points
// of that time and no other but those held after them, is full: its first
// bucket with a point and no more than three without one.
func (w *window) full(from, to time.Time, every time.Duration, held []time.Time) bool {
	if w.weigh == nil && w.len()+len(held) == int(to.Sub(from)/every) {
		return true // a point at every interval
	}
	if w.len()+len(held) == 0 {
		return false
	}
	phase := from.UnixNano() % int64(w.bucket)
	n := int(to.Sub(from) / w.bucket)
	first, last, filled := int64(-1), int64(-1), 0
	if w.len() > 0 {
		first, last, filled = w.at(w.vals[w.head].T, phase), w.at(w.vals[len(w.vals)-1].T, phase), w.filled(phase)
	}
	for _, t := range held {
		if b := w.at(t, phase); b != last {
			last = b
			filled++
			if first < 0 {
				first = b
			}
		}
	}
	return first == w.at(from, phase) && n-filled <= 3
}

// filled is how many buckets starting at phase have a point, counted from the
// points the first time and kept from then on.
func (w *window) filled(phase int64) int {
	for _, c := range w.counts {
		if c.phase == phase {
			return c.n
		}
	}
	c := bucketCount{phase: phase}
	for i := w.head; i < len(w.vals); i++ {
		if i == w.head || w.at(w.vals[i-1].T, phase) != w.at(w.vals[i].T, phase) {
			c.n++
		}
	}
	w.scanned += w.len()
	w.counts = append(w.counts, c)
	return c.n
}

// compare is a monitor's comparison of v with a threshold.
func compareMonitor(op string, v, t float64) bool {
	switch op {
	case ">":
		return v > t
	case ">=":
		return v >= t
	case "<":
		return v < t
	case "<=":
		return v <= t
	case "==":
		return v == t
	case "!=":
		return v != t
	}
	return false
}

// recovered reports whether v recovers from a threshold: past its recovery
// threshold, when it has one; otherwise once the condition no longer
// holds.
func recovered(op string, v, t float64, recovery *float64) bool {
	if recovery == nil {
		return !compareMonitor(op, v, t)
	}
	switch op {
	case ">":
		return v <= *recovery
	case ">=":
		return v < *recovery
	case "<":
		return v >= *recovery
	case "<=":
		return v > *recovery
	}
	return !compareMonitor(op, v, t)
}

// next is a group's state after an evaluation whose window came to v.
func nextState(m *rules.Monitor, s monitorState, v float64) monitorState {
	op := m.Query.Op
	critical := compareMonitor(op, v, m.Critical)
	warning := m.Warning != nil && compareMonitor(op, v, *m.Warning)
	switch {
	case critical:
		return stateAlert
	case s == stateAlert:
		switch {
		case !recovered(op, v, m.Critical, m.CriticalRecovery):
			return stateAlert
		case warning:
			return stateWarn
		case m.Warning != nil && m.WarningRecovery != nil && !recovered(op, v, *m.Warning, m.WarningRecovery):
			// Between the warning threshold and its recovery, coming down
			// from Alert: not documented, and Warn on a real account.
			return stateWarn
		}
		return stateOK
	case s == stateWarn:
		if m.Warning == nil || recovered(op, v, *m.Warning, m.WarningRecovery) {
			return stateOK
		}
		return stateWarn
	case warning:
		return stateWarn
	}
	return stateOK
}

// monitorRun is a replay of a monitor's evaluations.
type monitorRun struct {
	m            *rules.Monitor
	every, delay time.Duration
	values       bool
	// own says the metric is a distribution, of whose groups Datadog fills
	// none in. What is asked is as of any other: its type isn't known when the
	// requests are planned, and it answers alike.
	own bool
	// rank is what the points are worked out by, of a percentile().
	rank *rankRun
	// zero says an evaluation with no point is one of 0.
	zero          bool
	none          float64 // what the query comes to of zeros
	groups        map[string]*monitorGroup
	held, maxHeld int
	// let are the firings, or values, of groups let go of (evaluate), by
	// their key.
	let map[string]*prom.Series
	// parked are the groups that went quiet while firing: not evaluated, as
	// nothing but a point of theirs could change them, and firing until
	// then. at is the last evaluation worked out; quiet says one was parked.
	parked map[string]*monitorGroup
	at     time.Time
	quiet  bool
	// slow are when groups are read at rules.Finest, by their key, and times,
	// with any, those at which a group of the query has a point.
	slow  map[string]stretches
	times []time.Time
	// ownTo is how far the slow groups' own points are read, and ahead are
	// those of groups with no point to evaluate yet, by their key.
	ownTo time.Time
	ahead map[string][]time.Time
	// held0 are the notified tags (notify_by) firing before the replay, by
	// their key: a group of theirs with a point before heldTill starts so.
	held0    map[string]bool
	heldTill time.Time
	// math is what is read of arithmetic, in place of points and slow.
	math *mathRun
	// trails are, for a composite, the states its groups went through, by
	// their key; nil for any other replay.
	trails map[string]*trail
}

// fillFor is how long after a group's own point Datadog fills in for it, at
// the times other groups have points, and knows is how long after an
// evaluation's time a point may come and still be known to it: both as a real
// account did (docs/design/datadog.md, "Metrics that report seldom").
const (
	fillFor = 5 * time.Minute
	knows   = time.Minute
)

// known brings a slow group to an evaluation at e, whose window ends at end:
// g.known is its newest own point the evaluation knew. Up to it the group's
// points are what Datadog filled in on the line from one to the next; after
// it the next wasn't known, and its value was held: at the times given, in
// the window from start.
func (mr *monitorRun) known(g *monitorGroup, e, start, end time.Time) (held []time.Time) {
	i := 0
	for i < len(g.own) && g.own[i].Before(e.Add(knows)) {
		g.known = g.own[i]
		i++
	}
	g.own = g.own[i:]
	if mr.own || g.known.IsZero() || !g.known.Before(end) {
		return nil
	}
	from := g.known.Add(1)
	if from.Before(start) {
		from = start
	}
	a, _ := slices.BinarySearchFunc(mr.times, from, time.Time.Compare)
	b := a
	for b < len(mr.times) && mr.times[b].Before(end) && mr.times[b].Sub(g.known) <= fillFor {
		b++
	}
	return mr.times[a:b]
}

// heldSince is the value of a sample that says its group fired at every
// evaluation from the sample before it to its own; of any other, a firing's
// sample, it is 1.
const heldSince = 2

// park takes a firing group that went quiet out of the evaluations: its
// firing so far is kept as where it began and how far it is held.
func (mr *monitorRun) park(key string, g *monitorGroup) {
	// Where the run its last sample ends began.
	gap := mr.m.Frequency() + mr.m.Frequency()/2
	i := len(g.out) - 1
	for i > 0 && (g.out[i].V == heldSince || g.out[i].T.Sub(g.out[i-1].T) <= gap) {
		i--
	}
	if last := g.out[len(g.out)-1].T; len(g.out)-i > 2 {
		mr.held -= len(g.out) - i - 2
		g.out = append(slices.Clone(g.out[:i+1]), prom.Sample{T: last, V: heldSince})
	}
	if mr.parked == nil {
		mr.parked = map[string]*monitorGroup{}
	}
	mr.parked[key], mr.quiet = g, true
	delete(mr.groups, key)
}

// heldTo says, of a parked group, that it fired through the last evaluation
// worked out.
func (mr *monitorRun) heldTo(g *monitorGroup) {
	if last := g.out[len(g.out)-1]; mr.at.After(last.T) {
		if last.V == heldSince {
			g.out[len(g.out)-1].T = mr.at
			return
		}
		g.out = append(g.out, prom.Sample{T: mr.at, V: heldSince})
		mr.held++
	}
}

// weight is what a group itself holds, in samples' worth of memory (a
// sample is 32 bytes): itself and its labels.
func (g *monitorGroup) weight() int {
	size := 64
	for k, v := range g.labels {
		size += len(k) + len(v) + 96
	}
	return 1 + size/32
}

// heldWindow is what a group's window holds at an evaluation.
type heldWindow struct {
	v          float64
	some, full bool
	// empty says no point is in it, and spent that none read is still to come.
	empty, spent bool
	// out says the points in it are of a group that isn't among a top().
	out bool
	// divided says there are, but that they came to a division by zero.
	divided bool
	// every is the interval of the group's newest point.
	every time.Duration
}

// windowOf brings a group's window to the evaluation at e, whose window is from
// start to end.
func (mr *monitorRun) windowOf(g *monitorGroup, e, start, end time.Time) heldWindow {
	m := mr.m
	if mr.math != nil {
		return mr.math.windowOf(g, e, start, end)
	}
	every := mr.every
	var held []time.Time
	slow := g.slow.has(end.Add(-1))
	switch {
	case slow:
		if !g.fine && g.fed && g.known.Before(g.last) {
			// From an interval of every's: known to its end.
			g.known = g.last
			if !g.slow.has(g.last) {
				g.known = g.last.Add(mr.every - rules.Finest)
			}
		}
		every, held = rules.Finest, mr.known(g, e, start, end)
	case len(g.own) > 0:
		i, _ := slices.BinarySearchFunc(g.own, end, time.Time.Compare)
		g.own = g.own[i:]
	}
	g.fine = slow
	for g.next < len(g.points) && g.points[g.next].T.Before(end) && !(slow && g.points[g.next].T.After(g.known)) {
		p := g.points[g.next]
		if g.newests != nil {
			g.newest(g.newests[g.next])
		} else {
			g.newest(p.T)
		}
		g.value, g.fed = p.V, true
		if m.Query.TimeAgg == "sum" && !g.slow.has(p.T) {
			g.value *= float64(rules.Finest) / float64(mr.every) // one of those it adds up
		}
		g.win.add(p)
		g.next++
	}
	if len(held) > 0 {
		g.newest(held[len(held)-1])
	}
	// Filled in after the newest known, and no window's any more.
	for slow && g.next < len(g.points) && g.points[g.next].T.Before(start) {
		g.next++
	}
	g.win.drop(start)
	// An empty window holds nothing, and points all fed nothing: freed,
	// so that a group gone quiet costs no more than its labels.
	if g.win.len() == 0 {
		g.win = window{agg: g.win.agg, bucket: g.win.bucket, weigh: g.win.weigh}
	}
	switch {
	case g.next == len(g.points):
		g.points, g.newests, g.next = nil, nil, 0
	case g.next > len(g.points)/2 && g.next > 64:
		g.points = append(g.points[:0:0], g.points[g.next:]...)
		if g.newests != nil {
			g.newests = append(g.newests[:0:0], g.newests[g.next:]...)
		}
		g.next = 0
	}
	if g.slow.has(g.last) {
		every = rules.Finest
	}
	w := heldWindow{every: every, empty: g.win.len()+len(held) == 0}
	w.spent = w.empty && g.points == nil && len(g.own) == 0
	// Counts make a full window however few: an interval without one is a
	// count of none.
	w.full = !m.RequireFullWindow || m.Query.Counted() || g.win.full(start, end, every, held)
	w.v, w.some = g.win.value(len(held), g.value)
	return w
}

// newest has g's newest point be at t.
func (g *monitorGroup) newest(t time.Time) {
	if g.last.IsZero() || t.Sub(g.last) >= newGroupAfter {
		g.since = t
	}
	if t.After(g.last) {
		g.last, g.resolved = t, false
	}
}

// evaluate works out, of each group, the evaluation at e.
func (mr *monitorRun) evaluate(e time.Time, emit bool) error {
	m := mr.m
	end := e.Add(-mr.delay)
	start := end.Add(-m.Query.Window)
	delay := m.NewGroupDelay
	if m.HostDelayed() {
		delay = max(delay, m.HostDelay)
	}
	for key, g := range mr.groups {
		w := mr.windowOf(g, e, start, end)
		// Let go of, as Datadog drops a group without data after 24 hours
		// ("Configure Monitors", "Group retention time"): one that isn't
		// firing is new again at its next point anyway (newGroupAfter), so
		// nothing but what it gave is kept. A firing one is held, as only
		// OK ends a firing.
		if !g.firing && w.spent && !g.last.IsZero() && end.Sub(g.last) >= newGroupAfter {
			mr.letGo(key, g)
			mr.note(key, g, e, stateGone)
			continue
		}
		// A firing one quiet as long is parked, once what else could end it
		// or change it without a point has: it isn't resolved (timeout_h),
		// and No Data, which what a value does after depends on, has come.
		if g.firing && m.Timeout == 0 && (m.NoData == 0 || g.state == stateNoData) && len(g.out) > 0 &&
			w.spent && end.Sub(g.last) >= newGroupAfter {
			mr.park(key, g)
			continue
		}
		if w.out && !g.last.IsZero() && end.Sub(g.last) >= newGroupAfter {
			// As one without data that long, but that it may be back with a
			// point there already: so it stays.
			if !g.firing {
				mr.note(key, g, e, stateGone)
				continue
			}
			mr.quiet = true
		}
		if g.last.IsZero() {
			if g.assumed && w.out {
				g.state, g.firing, g.assumed = stateOK, false, false
			}
			if w.spent && mr.math != nil && len(mr.math.tops) > 0 {
				delete(mr.groups, key) // never among the top; its next point has it back
			}
			continue // nothing of it yet
		}
		// Since the data stopped: from the end of the newest interval.
		silent := end.Sub(g.last.Add(w.every))
		if !mr.values {
			if m.Timeout > 0 && silent >= m.Timeout && g.firing {
				g.state, g.firing, g.resolved = stateOK, false, true
			}
			if m.NoData > 0 && silent >= m.NoData && w.empty {
				g.state = stateNoData // a firing stays until OK
			}
		}
		v, some, full := w.v, w.some, w.full
		if g.assumed && !some && !w.divided {
			g.state, g.firing, g.assumed = stateOK, false, false
		}
		switch {
		case some || w.divided:
		case mr.zero:
			v, some, full = mr.none, !math.IsNaN(mr.none) && !math.IsInf(mr.none, 0), true
		case mr.values:
		case m.OnMissing == "resolve":
			g.state, g.firing = stateOK, false
		case m.OnMissing == "show_no_data":
			g.state = stateNoData // a firing stays until OK
		}
		young := delay > 0 && end.Sub(g.since) < delay
		if mr.math != nil && len(mr.math.tops) > 0 && (some || w.divided) {
			if !g.firing && (g.among.IsZero() || e.Sub(g.among) >= newGroupAfter) {
				g.entered = e
			}
			g.among = e
			young = delay > 0 && e.Sub(g.entered) <= delay
		}
		if some && full && !g.resolved && !young {
			if mr.values {
				if emit && !math.IsNaN(v) && !math.IsInf(v, 0) {
					g.out = append(g.out, prom.Sample{T: e, V: v})
					mr.held++
				}
			} else {
				s := nextState(m, g.state, v)
				g.state, g.firing, g.assumed, g.judged = s, s != stateOK, false, true
			}
		}
		if g.judged || g.state != stateOK {
			mr.note(key, g, e, g.state)
		}
		if emit && !mr.values && g.firing {
			g.out = append(g.out, prom.Sample{T: e, V: 1})
			mr.held++
		}
		if mr.held > mr.maxHeld {
			return &notReplayed{"it fires at more evaluations, over its groups, than one rule is read with (--max-samples): replay a shorter range (--since), or with a larger --max-samples"}
		}
	}
	mr.at = e
	return nil
}

// letGo takes a group out, keeping what it gave.
func (mr *monitorRun) letGo(key string, g *monitorGroup) {
	delete(mr.groups, key)
	if len(g.out) == 0 {
		return
	}
	if s := mr.let[key]; s != nil {
		s.Samples = append(s.Samples, g.out...)
		return
	}
	if mr.let == nil {
		mr.let = map[string]*prom.Series{}
	}
	mr.let[key] = &prom.Series{Labels: g.labels, Samples: g.out}
}

// series are what every group gave, those let go of among them, in the
// order of their keys.
func (mr *monitorRun) series() []prom.Series {
	all := map[string]*prom.Series{}
	maps.Copy(all, mr.let)
	for _, g := range mr.parked {
		mr.heldTo(g)
	}
	groups := maps.Clone(mr.groups)
	maps.Copy(groups, mr.parked)
	for k, g := range groups {
		switch s := all[k]; {
		case len(g.out) == 0:
		case s == nil:
			all[k] = &prom.Series{Labels: g.labels, Samples: g.out}
		default:
			s.Samples = append(s.Samples, g.out...)
		}
	}
	var out []prom.Series
	for _, k := range slices.Sorted(maps.Keys(all)) {
		out = append(out, *all[k])
	}
	return out
}

// within refuses what a rule's groups, and what they hold, come to past
// --max-samples.
func (mr *monitorRun) within() error {
	n := mr.held + len(mr.times)
	if mr.math != nil {
		n += mr.math.size()
	}
	for _, at := range mr.ahead {
		n += len(at)
	}
	for _, g := range mr.groups {
		n += g.weight() + len(g.points) - g.next + len(g.newests) + g.win.len() + len(g.own)
	}
	for _, g := range mr.parked {
		n += g.weight()
	}
	if n > mr.maxHeld {
		return &notReplayed{"its metric holds more points, over its groups, than one rule is read with (--max-samples): replay a shorter range (--since), or with a larger --max-samples"}
	}
	return nil
}

// noTag is the value Datadog answers for a group whose points have no tag
// of a key: a tag's own value is lower case.
const noTag = "N/A"

var errOrder = &notReplayed{"its metric's points for one group don't come in time order"}

// grouped reports whether labels have a value for every one of keys.
func grouped(labels map[string]string, keys []string) bool {
	return !slices.ContainsFunc(keys, func(k string) bool { return labels[k] == "" || labels[k] == noTag })
}

// group is the group of labels, whose key is k, with points from first on.
func (mr *monitorRun) group(k string, labels map[string]string, first time.Time) *monitorGroup {
	g := mr.groups[k]
	if g != nil {
		return g
	}
	// Back with points: evaluated again from where the replay is.
	if g = mr.parked[k]; g != nil {
		mr.heldTo(g)
		delete(mr.parked, k)
		mr.groups[k] = g
		return g
	}
	g = &monitorGroup{labels: maps.Clone(labels), win: window{agg: mr.m.Query.TimeAgg, bucket: mr.m.Bucket()}}
	mr.groups[k] = g
	if !first.IsZero() && first.Before(mr.heldTill) && mr.held0[sse.PairKey(mr.m.Notified(labels))] {
		g.state, g.firing, g.assumed = stateAlert, true, true
	}
	return g
}

// add keeps a piece's series with their groups: those without a value for
// every key the query groups by are no group of the monitor's. A group's
// points come in time order, as its windows are read: any that don't are
// refused.
func (mr *monitorRun) add(series []prom.Series) error {
	for _, s := range series {
		if !grouped(s.Labels, mr.m.Query.By) {
			continue
		}
		k := sse.PairKey(s.Labels)
		var first time.Time
		if len(s.Samples) > 0 {
			first = s.Samples[0].T
		}
		g := mr.group(k, s.Labels, first)
		mr.readSlow(g, k)
		for _, p := range s.Samples {
			if !p.T.After(g.read) {
				return errOrder
			}
			g.read = p.T
		}
		g.points = append(g.points, s.Samples...)
		if mr.rank != nil {
			g.newests = append(g.newests, mr.rank.newests[k]...)
		}
	}
	return nil
}

// monitorHours is the range a monitor's groups are judged slow or not by, the
// hours of what is read of it, the last whole or not: a group may be new in
// it. False when there is none.
func monitorHours(every time.Duration, pieces [][2]time.Time) (r [2]time.Time, ok bool) {
	if len(pieces) == 0 {
		return r, false
	}
	r[0] = pieces[0][0].Truncate(time.Hour)
	r[1] = pieces[len(pieces)-1][1].Add(time.Hour - 1).Truncate(time.Hour)
	return r, r[0].Before(r[1])
}

// counts are the queries monitorHours is asked: how many of the finest
// intervals each group had a point of its own in, by tally, and how many
// any had, when it isn't of one group.
func counts(m *rules.Monitor, every time.Duration) []string {
	if m.Query.Unfilled() {
		return nil // nothing is filled in, so there is nothing to know
	}
	own := m.Query.OwnCounts(tally(every))
	if all := rules.Ungrouped(own); all != own {
		return []string{own, all}
	}
	return []string{own}
}

// stretches are times apart from one another, in order: each from its first to
// before its second.
type stretches [][2]time.Time

// has reports whether t is in one of them.
func (ss stretches) has(t time.Time) bool {
	i, found := slices.BinarySearchFunc(ss, t, func(s [2]time.Time, t time.Time) int { return s[0].Compare(t) })
	return found || i > 0 && t.Before(ss[i-1][1])
}

// and is ss with [a, b), which begins no earlier than the last of them.
func (ss stretches) and(a, b time.Time) stretches {
	if n := len(ss); n > 0 && !a.After(ss[n-1][1]) {
		if b.After(ss[n-1][1]) {
			ss[n-1][1] = b
		}
		return ss
	}
	return append(ss, [2]time.Time{a, b})
}

// readSlow has g, of key k, read as mr.slow says.
func (mr *monitorRun) readSlow(g *monitorGroup, k string) {
	g.slow = mr.slow[k]
	if len(g.slow) > 0 && mr.every > rules.Finest && g.win.weigh == nil {
		g.win.weigh = func(t time.Time) float64 {
			if g.slow.has(t) {
				return 1
			}
			return float64(mr.every / rules.Finest)
		}
		g.win.resum() // of points already in it
	}
}

// tally is the interval a monitor's groups' points are counted by, to tell when
// they are slow: short enough to show a pause, but for a window of a day or
// more, whose edges are little of it.
func tally(every time.Duration) time.Duration {
	if every > time.Minute {
		return time.Hour
	}
	return 5 * time.Minute
}

// slowTimes are, by their key, the intervals of tally in which groups are to be
// read at rules.Finest, from what counts' queries answer: each judged by itself
// and those beside it, so that it comes out the same whatever period is read.
// Datadog fills a group in where any other has a point, but within an interval
// of every, at every ten seconds. Where the groups' points together are every
// ten seconds that is the same, and a group is slow while it reports less often
// than an evaluation knows ahead (knows), as its value is held where the
// interval's is on the line to its next. Where they aren't, it is with a point
// in half of the finest intervals or fewer: a 0 before a 100 came as 12.5. A sum
// counts each point filled in, so there it is with any missing but for a few. An
// interval over a minute is of a window of a day or more: but for a sum, it is
// slow with no point in a quarter of them.
//
// And a group is slow where it paused, in the intervals it stopped and came back
// in: those with none between them, and those with half the points of one
// beside, or two together short of as much and a little. The interval it began
// in and the one it ended in have fewer of themselves, and are as those beside
// them are, but for such a sum; but not one the reading ends in, at end, which is
// judged by as much of it as had passed.
//
// Unfilled, an average is of a group's own points alone, however many of the
// finest intervals have one: it is slow with any missing.
func slowTimes(m *rules.Monitor, own, all []prom.Series, every time.Duration, end time.Time, unfilled bool) map[string][]time.Time {
	each := tally(every)
	most := float64(each / rules.Finest)
	// passed is how much of the interval from t had, by the reading's end.
	passed := func(t time.Time) float64 { return min(1, float64(end.Sub(t))/float64(each)) }
	// about is, of ps, the share of the finest intervals with a point in the
	// i-th and, of short ones, those beside it, as one alone holds few.
	about := func(ps []prom.Sample, i int, whole func(int) bool) float64 {
		n, of := 0.0, 0.0
		for j := max(i-1, 0); j <= min(i+1, len(ps)-1); j++ {
			d := ps[j].T.Sub(ps[i].T).Abs()
			if d > each || !whole(j) || j != i && each == time.Hour && whole(i) {
				continue
			}
			n, of = n+ps[j].V, of+most*passed(ps[j].T)
		}
		if of == 0 {
			return ps[i].V / (most * passed(ps[i].T))
		}
		return n / of
	}
	dense := map[time.Time]bool{}
	for _, s := range all {
		ps := upTo(s.Samples, end)
		for i, p := range ps {
			dense[p.T] = about(ps, i, func(int) bool { return true }) >= 0.95
		}
	}
	slow := map[string][]time.Time{}
	for _, s := range own {
		ps := upTo(s.Samples, end)
		is := make([]bool, len(ps))
		whole := func(i int) bool {
			if i == len(ps)-1 {
				return !ps[i].T.Add(each).Before(end) && end.Sub(ps[i].T) >= min(each/2, 10*time.Minute)
			}
			return i > 0
		}
		next := func(i int) bool { return i >= 0 && i+1 < len(ps) && ps[i+1].T.Sub(ps[i].T) == each }
		lost := func(i int) float64 {
			if !whole(i) {
				return 0
			}
			v := ps[i].V / passed(ps[i].T)
			best := v
			if next(i-1) && whole(i-1) {
				best = max(best, ps[i-1].V)
			}
			if next(i) && whole(i+1) {
				best = max(best, ps[i+1].V) // more than had passed may be in it
			}
			return 1 - v/best
		}
		for i, p := range ps {
			few, share := 0.5, about(ps, i, whole)
			switch {
			case m.Query.TimeAgg == "sum" && !dense[p.T]:
				// Those it began and ended in too: filled in to a whole one.
				few, share = 0.95, min(share, p.V/(most*passed(p.T)))
			case every > time.Minute:
				few = 0.75 * float64(rules.Finest) / float64(every)
			case dense[p.T]:
				few = 0.9 * float64(rules.Finest) / float64(knows)
			}
			if unfilled && m.Query.TimeAgg == "avg" && every <= time.Minute {
				few = 0.99
			}
			if share <= few {
				is[i] = true
			}
			if i+1 < len(ps) && !next(i) {
				is[i], is[i+1] = true, true // none in those between
			}
			if every > time.Minute {
				continue
			}
			if l := lost(i); l >= 0.5 {
				is[i] = true
			} else if next(i) && l > 0 {
				if n := lost(i + 1); n > 0 && l+n >= 0.6 {
					is[i], is[i+1] = true, true
				}
			}
		}
		for i, p := range ps {
			if is[i] {
				k := sse.PairKey(s.Labels)
				slow[k] = append(slow[k], p.T)
				if i+1 == len(ps) || every > time.Minute {
					continue
				}
				// What was held after the last point before a pause is, in every
				// window that has it, until the next is known.
				for t := p.T.Add(each); t.Before(ps[i+1].T) && t.Sub(p.T) < each+fillFor+m.Query.Window; t = t.Add(each) {
					slow[k] = append(slow[k], t)
				}
			}
		}
	}
	return slow
}

// upTo are the points before end, of points in time order.
func upTo(ps []prom.Sample, end time.Time) []prom.Sample {
	i, _ := slices.BinarySearchFunc(ps, end, func(p prom.Sample, t time.Time) int { return p.T.Compare(t) })
	return ps[:i]
}

// around is how long before and after a slow interval is read as it is: a pause
// may begin at the end of the one before, and what is filled in goes on for
// fillFor.
const around = 10 * time.Minute

// judge finds when groups are slow, in what the pieces read.
func (mr *monitorRun) judge(ctx context.Context, h History, pieces [][2]time.Time) error {
	r, ok := monitorHours(mr.every, pieces)
	if !ok || mr.m.Query.Unfilled() {
		return nil
	}
	var got [2][]prom.Series
	for i, expr := range counts(mr.m, mr.every) {
		var err error
		if got[i], err = h.QueryRange(ctx, expr, r[0], r[1], tally(mr.every)); err != nil {
			return err
		}
	}
	all := got[1]
	if all == nil {
		all = got[0]
	}
	lo, hi := pieces[0][0], pieces[len(pieces)-1][1]
	mr.slow = map[string]stretches{}
	each := tally(mr.every)
	for k, at := range slowTimes(mr.m, got[0], all, mr.every, hi, mr.own) {
		var ss stretches
		for _, t := range at {
			a, b := t.Add(-around).Truncate(mr.every), t.Add(each+around+mr.every-1).Truncate(mr.every)
			if a.Before(lo) {
				a = lo
			}
			if b.After(hi) {
				b = hi
			}
			if a.Before(b) {
				ss = ss.and(a, b)
			}
		}
		if len(ss) > 0 {
			mr.slow[k] = ss
		}
	}
	return nil
}

// finePart is how many points one request for the slow groups may come to,
// under what an answer of Datadog's is read to.
const finePart = 4_000_000

// parts are a piece of so many groups in parts that, with a point at each
// step, hold no more than half of --max-samples.
func (mr *monitorRun) parts(groups int, p [2]time.Time, step time.Duration) [][2]time.Time {
	size := time.Duration(min(mr.maxHeld/2, finePart)/max(groups, 1)) * step
	size = max(size/mr.every, 1) * mr.every
	var out [][2]time.Time
	for a := p[0]; a.Before(p[1]); a = a.Add(size) {
		b := a.Add(size)
		if b.After(p[1]) {
			b = p[1]
		}
		out = append(out, [2]time.Time{a, b})
	}
	return out
}

// slowParts are p cut where the first of series begins being read at
// rules.Finest and the last ends, each with whether it is between them: read at
// once, however many groups pause however often, as each request counts against
// the rate limit and a point asked for nothing doesn't.
func (mr *monitorRun) slowParts(series []prom.Series, p [2]time.Time) (parts [][2]time.Time, slow []bool) {
	a, b := p[1], p[0]
	for _, s := range series {
		for _, x := range mr.slow[sse.PairKey(s.Labels)] {
			if !x[0].Before(p[1]) || !x[1].After(p[0]) {
				continue
			}
			if x[0].Before(a) {
				a = x[0]
			}
			if x[1].After(b) {
				b = x[1]
			}
		}
	}
	if !a.Before(b) {
		return [][2]time.Time{p}, []bool{false}
	}
	if a.Before(p[0]) {
		a = p[0]
	}
	if b.After(p[1]) {
		b = p[1]
	}
	if p[0].Before(a) {
		parts, slow = append(parts, [2]time.Time{p[0], a}), append(slow, false)
	}
	for _, x := range mr.parts(len(series), [2]time.Time{a, b}, rules.Finest) {
		parts, slow = append(parts, x), append(slow, true)
	}
	if b.Before(p[1]) {
		parts, slow = append(parts, [2]time.Time{b, p[1]}), append(slow, false)
	}
	return parts, slow
}

// within are the points of series in p.
func within(series []prom.Series, p [2]time.Time) []prom.Series {
	var out []prom.Series
	for _, s := range series {
		at := func(t time.Time) int {
			i, _ := slices.BinarySearchFunc(s.Samples, t, func(p prom.Sample, t time.Time) int { return p.T.Compare(t) })
			return i
		}
		if a, b := at(p[0]), at(p[1]); a < b {
			out = append(out, prom.Series{Labels: s.Labels, Samples: s.Samples[a:b]})
		}
	}
	return out
}

// addSlow reads the points in p at rules.Finest of the groups that are slow
// then, with what Datadog fills in, and the times of their own, as far on as an
// evaluation in p knows. Of the others, and of those when they aren't, it adds
// series, what is read of p at every.
func (mr *monitorRun) addSlow(ctx context.Context, h History, p [2]time.Time, series []prom.Series) error {
	inner := mr.m.Query.Inner(rules.Finest)
	got, err := h.QueryRange(ctx, inner, p[0], p[1], rules.Finest)
	if err != nil {
		return err
	}
	mr.times = append(mr.times, timesOf(got, int(p[1].Sub(p[0])/rules.Finest))...)
	all := map[string]*prom.Series{}
	take := func(from []prom.Series, slow bool) {
		for _, s := range from {
			k := sse.PairKey(s.Labels)
			ss := mr.slow[k]
			if !slow && len(ss) == 0 {
				all[k] = &prom.Series{Labels: s.Labels, Samples: s.Samples}
				continue
			}
			for _, x := range s.Samples {
				if ss.has(x.T) == slow {
					if all[k] == nil {
						all[k] = &prom.Series{Labels: s.Labels}
					}
					all[k].Samples = append(all[k].Samples, x)
				}
			}
		}
	}
	take(series, false)
	take(got, true)
	both := make([]prom.Series, 0, len(all))
	for k, s := range all {
		if len(mr.slow[k]) > 0 {
			slices.SortStableFunc(s.Samples, func(a, b prom.Sample) int { return a.T.Compare(b.T) })
		}
		both = append(both, *s)
	}
	if err := mr.add(both); err != nil {
		return err
	}
	from, to := p[0], p[1].Add(mr.delay+knows)
	if from.Before(mr.ownTo) {
		from = mr.ownTo
	}
	own, err := h.QueryRange(ctx, rules.OwnPoints(inner), from, to, rules.Finest)
	if err != nil {
		return err
	}
	mr.ownTo = to
	if mr.ahead == nil {
		mr.ahead = map[string][]time.Time{}
	}
	for _, s := range own {
		k := sse.PairKey(s.Labels)
		if ss := mr.slow[k]; len(ss) > 0 {
			for _, x := range s.Samples {
				if ss.has(x.T) || ss.has(x.T.Add(-mr.delay-knows)) {
					mr.ahead[k] = append(mr.ahead[k], x.T)
				}
			}
		}
	}
	for k, at := range mr.ahead {
		if g := mr.groups[k]; g != nil {
			g.own = append(g.own, at...)
			delete(mr.ahead, k)
		}
	}
	return nil
}

// timesOf are the times any of the series has a point at, of all there are.
func timesOf(series []prom.Series, all int) []time.Time {
	at := map[time.Time]bool{}
	for _, s := range series {
		if len(s.Samples) >= all {
			clear(at) // it has every one
		}
		for _, p := range s.Samples {
			at[p.T] = true
		}
		if len(s.Samples) >= all {
			break
		}
	}
	return slices.SortedFunc(maps.Keys(at), time.Time.Compare)
}

// monitorCondition is, of a monitor, the evaluations in [from, to] at which
// each group was firing (Warn or Alert, until OK); with values, the
// window's aggregate at each. With warm, its state is carried in from the
// metric read before from; without, it starts afresh at from.
func monitorCondition(ctx context.Context, h History, r rules.Rule, from, to time.Time, values, warm bool) ([]prom.Series, error) {
	if r.Monitor.Composite != nil {
		if values {
			return nil, nil // it has none
		}
		return compositeCondition(ctx, h, r, from, to, warm)
	}
	mr, err := replayMonitor(ctx, h, r, from, to, values, warm, false)
	if err != nil {
		return nil, err
	}
	return notified(r.Monitor, mr.series(), values), nil
}

// replayMonitor is a monitor's evaluations in [from, to], worked out; with
// trails, its groups' states are kept too.
func replayMonitor(ctx context.Context, h History, r rules.Rule, from, to time.Time, values, warm, trails bool) (*monitorRun, error) {
	target, err := historyFor(h, r)
	if err != nil {
		return nil, err
	}
	dd, ok := datadogOf(target)
	if !ok {
		return nil, errNoDatadog
	}
	m := r.Monitor
	metrics := m.Query.Metrics()
	kinds, sent := make([]string, len(metrics)), make([]time.Duration, len(metrics))
	for i, q := range metrics {
		if kinds[i], sent[i], err = dd.MetricType(ctx, q.Metric); err != nil {
			return nil, err
		}
	}
	if err := m.Query.ByKinds(kinds, sent); err != nil {
		return nil, &notReplayed{err.Error()}
	}
	var rank *rankRun
	if m.Query.Ranked() {
		if values {
			return nil, &notReplayed{"what a percentile() came to isn't known, only whether it was over a threshold"}
		}
		rank = newRankRun(r)
		r = rank.rule
	}
	r = ofKinds(r, kinds, sent)
	own := len(r.Monitor.Query.Math) == 0 && kinds[0] == rules.Distribution
	for i, q := range metrics {
		if q.Adds(kinds[i]) {
			kinds[i] = "count" // 0 where there are none
		}
	}
	m = r.Monitor
	every, pieces := monitorPieces(r, from, to)
	delay, _ := m.Delay(r.Late)
	first, last := monitorEvals(m, from, to)
	mr := &monitorRun{m: m, every: every, delay: delay, values: values, rank: rank,
		own:    own,
		zero:   m.OnMissing == "default" && (m.Query.Mod != "" || kinds[0] == "count"),
		groups: map[string]*monitorGroup{}, maxHeld: dd.MaxSamples()}
	if trails {
		mr.trails = map[string]*trail{}
	}
	if mr.maxHeld <= 0 {
		mr.maxHeld = prom.DefaultMaxSamples
	}
	if len(m.Query.Math) > 0 {
		mr.math = newMathRun(mr, kinds)
		mr.none = m.Query.Value(make([]float64, len(metrics)))
		// A count's group that isn't among a top(), or has no data, isn't 0.
		mr.zero = m.OnMissing == "default" && mr.math.counts && len(mr.math.tops) == 0
	}
	e := first
	if warm && len(pieces) > 0 {
		// The state at the period's start, from what was read before it.
		reads := pieces[0][0].Add(delay + m.Query.Window)
		if mr.math != nil && mr.math.topsShifted() {
			reads = reads.Add(topsBack)
		}
		e, _ = monitorEvals(m, reads, from)
		if e.After(first) {
			e = first
		}
	}
	if mr.math == nil {
		if err := mr.judge(ctx, target, pieces); err != nil {
			return nil, err
		}
	}
	if warm && !values && len(pieces) > 0 {
		mr.holdFiring(r, firingOf(ctx, r.Name), pieces[0][0], e, first)
	}
	expr, per := m.Query.Inner(every), m.Query.Per()
	for _, p := range pieces {
		var series []prom.Series
		var parts [][2]time.Time
		var slow []bool
		if mr.math == nil {
			if rank != nil {
				series, err = rank.read(ctx, target, p)
			} else {
				series, err = target.QueryRange(ctx, expr, p[0], p[1], every)
				series = times(series, per)
			}
			if err != nil {
				return nil, err
			}
			parts, slow = mr.slowParts(series, p)
		} else {
			parts = mr.parts(mr.math.series(), p, every)
			slow = make([]bool, len(parts))
		}
		for i, p := range parts {
			switch {
			case mr.math != nil:
				err = mr.math.read(ctx, target, p)
			case len(parts) == 1 && !slow[i]:
				err = mr.add(series)
			case slow[i]:
				err = mr.addSlow(ctx, target, p, within(series, p))
			default:
				err = mr.add(within(series, p))
			}
			if err != nil {
				return nil, err
			}
			if err := mr.within(); err != nil {
				return nil, err
			}
			// The evaluations whose windows end within what has been read.
			for ; !e.After(last) && !e.Add(-delay).After(p[1]); e = e.Add(m.Frequency()) {
				if err := mr.evaluate(e, !e.Before(first)); err != nil {
					return nil, err
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Of the times, those a window still to come may hold.
			if i, _ := slices.BinarySearchFunc(mr.times, e.Add(-delay-m.Query.Window), time.Time.Compare); i > 0 {
				mr.times = slices.Clone(mr.times[i:])
			}
			if mr.math != nil {
				mr.math.done(e.Add(-delay - m.Query.Window))
			}
		}
	}
	for ; !e.After(last); e = e.Add(m.Frequency()) {
		if err := mr.evaluate(e, !e.Before(first)); err != nil {
			return nil, err
		}
	}
	if mr.quiet && !values {
		noteVanished(ctx)
	}
	return mr, nil
}

// notified are the series as the monitor notifies (notify_by): those of the
// groups whose notified tags are alike as one, which fires while any of them
// does. With values, for near misses and room, it is at each evaluation the
// one nearest to firing, or furthest past it.
func notified(m *rules.Monitor, series []prom.Series, values bool) []prom.Series {
	if len(m.NotifyBy) == 0 {
		return series
	}
	type merged struct {
		labels map[string]string
		vals   map[time.Time]float64
		spans  [][2]time.Time
	}
	below := strings.HasPrefix(m.Query.Op, "<")
	gap := m.Frequency() + m.Frequency()/2
	all := map[string]*merged{}
	for _, s := range series {
		l := m.Notified(s.Labels)
		k := sse.PairKey(l)
		g := all[k]
		if g == nil {
			g = &merged{labels: l, vals: map[time.Time]float64{}}
			all[k] = g
		}
		for i, x := range s.Samples {
			if values {
				if v, ok := g.vals[x.T]; !ok || below && x.V < v || !below && x.V > v {
					g.vals[x.T] = x.V
				}
				continue
			}
			if n := len(g.spans) - 1; i > 0 && (x.V == heldSince || x.T.Sub(g.spans[n][1]) <= gap) {
				g.spans[n][1] = x.T
			} else {
				g.spans = append(g.spans, [2]time.Time{x.T, x.T})
			}
		}
	}
	out := make([]prom.Series, 0, len(all))
	for _, k := range slices.Sorted(maps.Keys(all)) {
		g := all[k]
		s := prom.Series{Labels: g.labels}
		for _, t := range slices.SortedFunc(maps.Keys(g.vals), time.Time.Compare) {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: g.vals[t]})
		}
		slices.SortFunc(g.spans, func(a, b [2]time.Time) int { return a[0].Compare(b[0]) })
		for i := 0; i < len(g.spans); {
			a, b := g.spans[i][0], g.spans[i][1]
			for i++; i < len(g.spans) && g.spans[i][0].Sub(b) <= gap; i++ {
				if g.spans[i][1].After(b) {
					b = g.spans[i][1]
				}
			}
			s.Samples = append(s.Samples, prom.Sample{T: a, V: 1})
			if b.After(a) {
				s.Samples = append(s.Samples, prom.Sample{T: b, V: heldSince})
			}
		}
		out = append(out, s)
	}
	return out
}

type firingKey struct{}

// WithFiring is ctx under which a monitor's replay starts from what was
// firing before it, by its rule's name, as the replays before it found: only
// OK ends a firing, and what began it may be older than the metric read
// before the period. Without it a group quiet, or between its threshold and
// its recovery one, for longer than that would start as OK.
func WithFiring(ctx context.Context, on map[string][]firing.Firing) context.Context {
	return context.WithValue(ctx, firingKey{}, on)
}

func firingOf(ctx context.Context, name string) []firing.Firing {
	on, _ := ctx.Value(firingKey{}).(map[string][]firing.Firing)
	return on[name]
}

// holdFiring starts as firing the groups of on that fired from the first
// evaluation worked out, warm, or before it, and still at first, the first
// of the period: what is read from lo on then says what becomes of them.
// Whether one was in Warn or Alert isn't known: in Alert, which comes down
// to Warn, or OK, at the same values as from Warn or nearly.
func (mr *monitorRun) holdFiring(r rules.Rule, on []firing.Firing, lo, warm, first time.Time) {
	for _, f := range on {
		if f.Start.After(warm) || !f.End.IsZero() && !f.End.After(first) {
			continue
		}
		group := map[string]string{}
		for _, k := range r.Monitor.Query.By {
			if v, ok := f.Labels[k]; ok {
				group[k] = v
			}
		}
		if len(r.Monitor.NotifyBy) > 0 {
			// Which of its groups fired isn't said: each there from the start
			// is taken to, and one that has recovered does at once. One silent
			// since before what is read isn't seen.
			if group = r.Monitor.Notified(group); maps.Equal(r.FiringLabels(group), f.Labels) {
				if mr.held0 == nil {
					mr.held0 = map[string]bool{}
				}
				mr.held0[sse.PairKey(group)], mr.heldTill = true, warm
			}
			continue
		}
		// Its labels may not say its group: a tag another label hides.
		if len(group) != len(r.Monitor.Query.By) || !maps.Equal(r.FiringLabels(group), f.Labels) {
			continue
		}
		k := sse.PairKey(group)
		if mr.groups[k] != nil {
			continue
		}
		g := &monitorGroup{labels: group, win: window{agg: r.Monitor.Query.TimeAgg, bucket: r.Monitor.Bucket()},
			last: lo, state: stateAlert, firing: true}
		mr.readSlow(g, k)
		mr.groups[k] = g
	}
}

// monitorFirings are a monitor's firings from its series: the evaluations it
// fired at, at its own frequency, and no "for"; a sample of heldSince holds
// the firing from the one before it. Firings still on at end have no End.
func monitorFirings(r rules.Rule, series []prom.Series, end time.Time) []firing.Firing {
	every := r.GroupEvery()
	gap := every + every/2
	var out []firing.Firing
	for _, s := range MonitorSeries(r, series) {
		if len(s.Samples) == 0 {
			continue
		}
		start, last := s.Samples[0].T, s.Samples[0].T
		flush := func(resolved time.Time) {
			l := maps.Clone(s.Labels)
			delete(l, "__name__")
			out = append(out, firing.Firing{Rule: r.Name, Labels: l, Start: start, End: resolved})
		}
		for _, x := range s.Samples[1:] {
			if x.V != heldSince && x.T.Sub(last) > gap {
				flush(last.Add(every))
				start = x.T
			}
			last = x.T
		}
		if r := last.Add(every); end.Sub(last) > gap && !end.Before(r) {
			flush(r)
		} else {
			flush(time.Time{})
		}
	}
	firing.Sort(out)
	return out
}

// vanishedKey is where a replay's context keeps whether a monitor's group
// went quiet while firing.
type vanishedKey struct{}

func noteVanished(ctx context.Context) {
	if v, ok := ctx.Value(vanishedKey{}).(*atomic.Bool); ok {
		v.Store(true)
	}
}

// datadogOf is the Datadog a monitor's history is: an asker's own, or the
// one WithDatadog put beside the others.
func datadogOf(h History) (Datadog, bool) {
	switch x := h.(type) {
	case *asker:
		return datadogOf(x.h)
	case *beside:
		if x.dd != nil {
			return x.dd, true
		}
	}
	dd, ok := h.(Datadog)
	return dd, ok
}

// MonitorSeries are a monitor's series with the labels its firings carry:
// the priority's severity, the group's tags, then the monitor's where the
// group's don't say, as datadog.jq orders them.
func MonitorSeries(r rules.Rule, series []prom.Series) []prom.Series {
	out := make([]prom.Series, len(series))
	for i, s := range series {
		out[i] = prom.Series{Labels: r.FiringLabels(s.Labels), Samples: s.Samples}
	}
	return out
}
