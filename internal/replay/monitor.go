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
	delay, _ := m.Delay(r.Late, r.Points)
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

// value is the window's aggregate; false when it has none.
func (w *window) value() (float64, bool) {
	switch {
	case w.len() == 0:
		return 0, false
	case w.agg == "sum":
		return w.sum, true
	case w.agg == "avg":
		return w.sum / float64(w.len()), true
	case len(w.best) == 0:
		return 0, false
	}
	return w.best[0].V, true
}

// full reports whether the window from from to to, which holds the points
// of that time and no other, is full: its first bucket with a point and no
// more than three without one.
func (w *window) full(from, to time.Time, every time.Duration) bool {
	if w.len() == int(to.Sub(from)/every) {
		return true // a point at every interval
	}
	if w.len() == 0 {
		return false
	}
	phase := from.UnixNano() % int64(w.bucket)
	n := int(to.Sub(from) / w.bucket)
	return w.at(w.vals[w.head].T, phase) == w.at(from, phase) && n-w.filled(phase) <= 3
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
	m             *rules.Monitor
	every, delay  time.Duration
	values        bool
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
		for g.next < len(g.points) && g.points[g.next].T.Before(end) {
			p := g.points[g.next]
			if g.last.IsZero() || p.T.Sub(g.last) >= newGroupAfter {
				g.since = p.T
			}
			g.last, g.resolved = p.T, false
			g.win.add(p)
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
		if !g.firing && g.points == nil && g.win.len() == 0 && !g.last.IsZero() && end.Sub(g.last) >= newGroupAfter {
			mr.letGo(key, g)
			continue
		}
		// A firing one quiet as long is parked, once what else could end it
		// or change it without a point has: it isn't resolved (timeout_h),
		// and No Data, which what a value does after depends on, has come.
		if g.firing && m.Timeout == 0 && (m.NoData == 0 || g.state == stateNoData) && len(g.out) > 0 &&
			g.points == nil && g.win.len() == 0 && end.Sub(g.last) >= newGroupAfter {
			mr.park(key, g)
			continue
		}
		if g.last.IsZero() {
			continue // nothing of it yet
		}
		// Since the data stopped: from the end of the newest interval.
		silent := end.Sub(g.last.Add(mr.every))
		if !mr.values {
			if m.Timeout > 0 && silent >= m.Timeout && g.firing {
				g.state, g.firing, g.resolved = stateOK, false, true
			}
			if m.NoData > 0 && silent >= m.NoData && g.win.len() == 0 {
				g.state = stateNoData // a firing stays until OK
			}
		}
		full := !m.RequireFullWindow || g.win.full(start, end, mr.every)
		v, some := g.win.value()
		if some && full && !g.resolved && !(delay > 0 && end.Sub(g.since) < delay) {
			if mr.values {
				if emit && !math.IsNaN(v) && !math.IsInf(v, 0) {
					g.out = append(g.out, prom.Sample{T: e, V: v})
					mr.held++
				}
			} else {
				s := nextState(m, g.state, v)
				g.state, g.firing = s, s != stateOK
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
	n := mr.held
	for _, g := range mr.groups {
		n += g.weight() + len(g.points) - g.next + g.win.len()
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
		}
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
	if kind == "count" {
		return nil, &notReplayed{"its metric " + m.Query.Metric + " is a count, whose empty windows Datadog may read as zero: not replayed"}
	}
	every, pieces := monitorPieces(r, from, to)
	delay, _ := m.Delay(r.Late, r.Points)
	first, last := monitorEvals(m, from, to)
	mr := &monitorRun{m: m, every: every, delay: delay, values: values,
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
	expr := m.Query.Inner(every)
	for _, p := range pieces {
		series, err := target.QueryRange(ctx, expr, p[0], p[1], every)
		if err != nil {
			return nil, err
		}
		if err := mr.add(series); err != nil {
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
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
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
	return mr.series(), nil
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
