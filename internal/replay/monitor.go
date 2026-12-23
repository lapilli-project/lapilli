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
	// MetricType is the type Datadog's metadata gives a metric.
	MetricType(ctx context.Context, metric string) (string, error)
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
	hi := last.Add(-delay)
	for a := lo; a.Before(hi); a = a.Add(chunk * every) {
		b := a.Add(chunk * every)
		if b.After(hi) {
			b = hi.Truncate(every)
		}
		if a.Before(b) {
			pieces = append(pieces, [2]time.Time{a, b})
		}
	}
	return every, pieces
}

// monitorRanges are what a replay of r's evaluations in [from, to] asks.
func monitorRanges(r rules.Rule, from, to time.Time) []askedRange {
	every, pieces := monitorPieces(r, from, to)
	expr := r.Monitor.Query.Inner(every)
	out := make([]askedRange, len(pieces))
	for i, p := range pieces {
		out[i] = askedRange{expr: expr, start: p[0], end: p[1], step: every}
	}
	if h, ok := monitorHours(every, pieces); ok {
		for _, expr := range hourly(r.Monitor) {
			out = append(out, askedRange{expr: expr, start: h[0], end: h[1], step: time.Hour})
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
)

// monitorGroup is a group as a replay follows it.
type monitorGroup struct {
	labels map[string]string
	// points are those read and not yet past every window, in time order:
	// those before next are in the window or before it, the rest after.
	points []prom.Sample
	next   int
	win    window
	// slow says it is read at rules.Finest (slowGroups); own are then the
	// times of its own points, the others' being filled in: those from
	// known on, the newest an evaluation has known, whose value is value.
	slow  bool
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
	out      []prom.Sample
	// assumed says it starts firing for another's sake (held0), until an
	// evaluation of its own: one gone before any was never seen to.
	assumed bool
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
	w.sum += p.V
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
	for w.head < len(w.vals) && w.vals[w.head].T.Before(from) {
		w.sum -= w.vals[w.head].V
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
	// A running sum drifts: added again from its points now and then.
	if w.moved > 4*len(w.vals)+1024 {
		w.sum, w.moved = 0, 0
		for _, p := range w.vals[w.head:] {
			w.sum += p.V
		}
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
	if w.len()+len(held) == int(to.Sub(from)/every) {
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
	// zero says an evaluation with no point is one of 0.
	zero          bool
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
	// slow are the groups read at rules.Finest, by their key, and times,
	// with any, those at which a group of the query has a point.
	slow  map[string]bool
	times []time.Time
	// ownTo is how far the slow groups' own points are read, and ahead are
	// those of groups with no point to evaluate yet, by their key.
	ownTo time.Time
	ahead map[string][]time.Time
	// held0 are the notified tags (notify_by) firing before the replay, by
	// their key: a group of theirs with a point before heldTill starts so.
	held0    map[string]bool
	heldTill time.Time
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
	if g.known.IsZero() || !g.known.Before(end) {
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
		every := mr.every
		var held []time.Time
		if g.slow {
			every, held = rules.Finest, mr.known(g, e, start, end)
		}
		newest := func(t time.Time) {
			if g.last.IsZero() || t.Sub(g.last) >= newGroupAfter {
				g.since = t
			}
			if t.After(g.last) {
				g.last, g.resolved = t, false
			}
		}
		for g.next < len(g.points) && g.points[g.next].T.Before(end) && !(g.slow && g.points[g.next].T.After(g.known)) {
			p := g.points[g.next]
			newest(p.T)
			g.value = p.V
			g.win.add(p)
			g.next++
		}
		if len(held) > 0 {
			newest(held[len(held)-1])
		}
		// Filled in after the newest known, and no window's any more.
		for g.slow && g.next < len(g.points) && g.points[g.next].T.Before(start) {
			g.next++
		}
		g.win.drop(start)
		// An empty window holds nothing, and points all fed nothing: freed,
		// so that a group gone quiet costs no more than its labels.
		if g.win.len() == 0 {
			g.win = window{agg: g.win.agg, bucket: g.win.bucket}
		}
		switch {
		case g.next == len(g.points):
			g.points, g.next = nil, 0
		case g.next > len(g.points)/2 && g.next > 64:
			g.points = append(g.points[:0:0], g.points[g.next:]...)
			g.next = 0
		}
		// Let go of, as Datadog drops a group without data after 24 hours
		// ("Configure Monitors", "Group retention time"): one that isn't
		// firing is new again at its next point anyway (newGroupAfter), so
		// nothing but what it gave is kept. A firing one is held, as only
		// OK ends a firing.
		if !g.firing && g.points == nil && len(g.own) == 0 && g.win.len()+len(held) == 0 && !g.last.IsZero() && end.Sub(g.last) >= newGroupAfter {
			mr.letGo(key, g)
			continue
		}
		// A firing one quiet as long is parked, once what else could end it
		// or change it without a point has: it isn't resolved (timeout_h),
		// and No Data, which what a value does after depends on, has come.
		if g.firing && m.Timeout == 0 && (m.NoData == 0 || g.state == stateNoData) && len(g.out) > 0 &&
			g.points == nil && len(g.own) == 0 && g.win.len()+len(held) == 0 && end.Sub(g.last) >= newGroupAfter {
			mr.park(key, g)
			continue
		}
		if g.last.IsZero() {
			continue // nothing of it yet
		}
		// Since the data stopped: from the end of the newest interval.
		silent := end.Sub(g.last.Add(every))
		if !mr.values {
			if m.Timeout > 0 && silent >= m.Timeout && g.firing {
				g.state, g.firing, g.resolved = stateOK, false, true
			}
			if m.NoData > 0 && silent >= m.NoData && g.win.len()+len(held) == 0 {
				g.state = stateNoData // a firing stays until OK
			}
		}
		// Counts make a full window however few: an interval without one is a
		// count of none.
		full := !m.RequireFullWindow || m.Query.Counted() || g.win.full(start, end, every, held)
		v, some := g.win.value(len(held), g.value)
		if g.assumed && !some {
			g.state, g.firing, g.assumed = stateOK, false, false
		}
		switch {
		case some:
		case mr.zero:
			v, some, full = 0, true, true
		case mr.values:
		case m.OnMissing == "resolve":
			g.state, g.firing = stateOK, false
		case m.OnMissing == "show_no_data":
			g.state = stateNoData // a firing stays until OK
		}
		if some && full && !g.resolved && !(delay > 0 && end.Sub(g.since) < delay) {
			if mr.values {
				if emit && !math.IsNaN(v) && !math.IsInf(v, 0) {
					g.out = append(g.out, prom.Sample{T: e, V: v})
					mr.held++
				}
			} else {
				s := nextState(m, g.state, v)
				g.state, g.firing, g.assumed = s, s != stateOK, false
			}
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
	for _, at := range mr.ahead {
		n += len(at)
	}
	for _, g := range mr.groups {
		n += g.weight() + len(g.points) - g.next + g.win.len() + len(g.own)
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

// add keeps a piece's series with their groups: those without a value for
// every key the query groups by are no group of the monitor's. A group's
// points come in time order, as its windows are read: any that don't are
// refused.
func (mr *monitorRun) add(series []prom.Series) error {
	for _, s := range series {
		if slices.ContainsFunc(mr.m.Query.By, func(k string) bool { return s.Labels[k] == "" || s.Labels[k] == noTag }) {
			continue
		}
		k := sse.PairKey(s.Labels)
		g := mr.groups[k]
		if g == nil {
			// Back with points: evaluated again from where the replay is.
			if g = mr.parked[k]; g != nil {
				mr.heldTo(g)
				delete(mr.parked, k)
				mr.groups[k] = g
			}
		}
		if g == nil {
			g = &monitorGroup{labels: maps.Clone(s.Labels), win: window{agg: mr.m.Query.TimeAgg, bucket: mr.m.Bucket()}}
			mr.groups[k] = g
			if len(s.Samples) > 0 && s.Samples[0].T.Before(mr.heldTill) && mr.held0[sse.PairKey(mr.m.Notified(s.Labels))] {
				g.state, g.firing, g.assumed = stateAlert, true, true
			}
		}
		g.slow = mr.slow[k]
		for _, p := range s.Samples {
			if !p.T.After(g.read) {
				return &notReplayed{"its metric's points for one group don't come in time order"}
			}
			g.read = p.T
		}
		g.points = append(g.points, s.Samples...)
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
	r[0] = pieces[0][0].Add(time.Hour - 1).Truncate(time.Hour)
	r[1] = pieces[len(pieces)-1][1].Add(time.Hour - 1).Truncate(time.Hour)
	return r, r[0].Before(r[1])
}

// hourly are the queries monitorHours is asked: how many of the finest
// intervals each group had a point of its own in, by the hour, and how many
// any had, when it isn't of one group.
func hourly(m *rules.Monitor) []string {
	if m.Query.Unfilled() {
		return nil // nothing is filled in, so there is nothing to know
	}
	own := m.Query.OwnByHour()
	if all := rules.Ungrouped(own); all != own {
		return []string{own, all}
	}
	return []string{own}
}

// slowGroups are, by their key, the groups to read at rules.Finest, from what
// hourly's queries answer. Datadog fills a group in where any other has a
// point, but within an interval of every, at every ten seconds. Where the
// groups' points together are every ten seconds that is the same, and slow is
// a group that reports less often than an evaluation knows ahead (knows), as
// its value is held where the interval's is on the line to its next. Where
// they aren't, slow is one with a point in half of the finest intervals or
// fewer: a 0 before a 100 came as 12.5. A sum counts each point filled in, so
// it has one with any missing but for a few. An interval over a minute is of
// a window of a day or more, whose edges are little of it: but for a sum,
// slow is one with no point in a quarter of them. Two such hours are let
// pass, as a group's first and last are, unless it has no other, they are its
// last two, or one is the hour the reading ends in, at end, and it is judged by
// as much of that as had passed.
func slowGroups(m *rules.Monitor, own, all []prom.Series, every time.Duration, end time.Time) map[string]bool {
	const hour = float64(time.Hour / rules.Finest)
	// passed is how much of the hour from t had, by the reading's end.
	passed := func(t time.Time) float64 { return min(1, float64(end.Sub(t))/float64(time.Hour)) }
	dense := map[time.Time]bool{}
	for _, s := range all {
		for _, p := range s.Samples {
			dense[p.T] = p.V >= 0.95*hour*passed(p.T)
		}
	}
	slow := map[string]bool{}
	for _, s := range own {
		n, last := 0, 0
		for i, p := range s.Samples {
			most := hour / 2
			switch {
			case m.Query.TimeAgg == "sum" && !dense[p.T]:
				most = 0.95 * hour
			case every > time.Minute:
				most = 0.75 * float64(time.Hour/every)
			case dense[p.T]:
				most = 0.9 * float64(time.Hour/knows)
			}
			ended := !p.T.Add(time.Hour).Before(end)
			if p.V <= most*passed(p.T) {
				n++
				if i >= len(s.Samples)-2 {
					last++
				}
				if ended && end.Sub(p.T) >= 10*time.Minute {
					last = 2
				}
			}
		}
		if n > 2 || last == 2 || n > 0 && n == len(s.Samples) {
			slow[sse.PairKey(s.Labels)] = true
		}
	}
	return slow
}

// judge finds the slow groups of what the pieces read.
func (mr *monitorRun) judge(ctx context.Context, h History, pieces [][2]time.Time) error {
	r, ok := monitorHours(mr.every, pieces)
	if !ok || mr.m.Query.Unfilled() {
		return nil
	}
	var got [2][]prom.Series
	for i, expr := range hourly(mr.m) {
		var err error
		if got[i], err = h.QueryRange(ctx, expr, r[0], r[1], time.Hour); err != nil {
			return err
		}
	}
	all := got[1]
	if all == nil {
		all = got[0]
	}
	mr.slow = slowGroups(mr.m, got[0], all, mr.every, pieces[len(pieces)-1][1])
	return nil
}

// finePart is how many points one request for the slow groups may come to,
// under what an answer of Datadog's is read to.
const finePart = 4_000_000

// parts are a piece of so many groups in parts that at rules.Finest hold no
// more than half of --max-samples.
func (mr *monitorRun) parts(groups int, p [2]time.Time) [][2]time.Time {
	size := time.Duration(min(mr.maxHeld/2, finePart)/groups) * rules.Finest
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

// addSlow reads the slow groups' points in p at rules.Finest, with what
// Datadog fills in, and the times of their own, as far on as an evaluation in
// p knows.
func (mr *monitorRun) addSlow(ctx context.Context, h History, p [2]time.Time) error {
	inner := mr.m.Query.Inner(rules.Finest)
	got, err := h.QueryRange(ctx, inner, p[0], p[1], rules.Finest)
	if err != nil {
		return err
	}
	mr.times = append(mr.times, timesOf(got, int(p[1].Sub(p[0])/rules.Finest))...)
	got = slices.DeleteFunc(slices.Clone(got), func(s prom.Series) bool { return !mr.slow[sse.PairKey(s.Labels)] })
	if err := mr.add(got); err != nil {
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
		if k := sse.PairKey(s.Labels); mr.slow[k] {
			for _, x := range s.Samples {
				mr.ahead[k] = append(mr.ahead[k], x.T)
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
	target, err := historyFor(h, r)
	if err != nil {
		return nil, err
	}
	dd, ok := datadogOf(target)
	if !ok {
		return nil, errNoDatadog
	}
	m := r.Monitor
	kind, err := dd.MetricType(ctx, m.Query.Metric)
	if err != nil {
		return nil, err
	}
	every, pieces := monitorPieces(r, from, to)
	delay, _ := m.Delay(r.Late)
	first, last := monitorEvals(m, from, to)
	mr := &monitorRun{m: m, every: every, delay: delay, values: values,
		zero:   m.OnMissing == "default" && (m.Query.Mod != "" || kind == "count"),
		groups: map[string]*monitorGroup{}, maxHeld: dd.MaxSamples()}
	if mr.maxHeld <= 0 {
		mr.maxHeld = prom.DefaultMaxSamples
	}
	e := first
	if warm && len(pieces) > 0 {
		// The state at the period's start, from what was read before it.
		e, _ = monitorEvals(m, pieces[0][0].Add(delay+m.Query.Window), from)
		if e.After(first) {
			e = first
		}
	}
	if err := mr.judge(ctx, target, pieces); err != nil {
		return nil, err
	}
	if warm && !values && len(pieces) > 0 {
		mr.holdFiring(r, firingOf(ctx, r.Name), pieces[0][0], e, first)
	}
	expr := m.Query.Inner(every)
	for _, p := range pieces {
		series, err := target.QueryRange(ctx, expr, p[0], p[1], every)
		if err != nil {
			return nil, err
		}
		isSlow := func(s prom.Series) bool { return mr.slow[sse.PairKey(s.Labels)] }
		parts, slow := [][2]time.Time{p}, len(mr.slow) > 0 && slices.ContainsFunc(series, isSlow)
		if slow {
			parts = mr.parts(len(series), p)
			series = slices.DeleteFunc(slices.Clone(series), isSlow)
		}
		if err := mr.add(series); err != nil {
			return nil, err
		}
		for _, p := range parts {
			if slow {
				if err := mr.addSlow(ctx, target, p); err != nil {
					return nil, err
				}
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
	return notified(m, mr.series(), values), nil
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
		mr.groups[k] = &monitorGroup{labels: group, win: window{agg: r.Monitor.Query.TimeAgg, bucket: r.Monitor.Bucket()},
			slow: mr.slow[k], last: lo, state: stateAlert, firing: true}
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
