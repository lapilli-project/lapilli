package replay

import (
	"context"
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// A reduce over Prometheus and Loki points together (docs/design/loki.md,
// "A reduce over Prometheus and Loki points together"): Grafana pairs the
// points of the two by time, each asked at its own step, so each source is
// asked once for a batch of evaluations on its own grid, and at each
// evaluation the steps under the reduce are worked out on the points its
// window holds.

// pairedSource is a range query a paired reduce reads, as the replay asks
// it.
type pairedSource struct {
	rules.PairedSource
	expr string
	// side is the Loki data source it is asked of, by uid; "" for the
	// history the rule is replayed against (Prometheus).
	side string
	// lag is how long before an evaluation its window ends: the end of its
	// time range, or --late when that is longer.
	lag time.Duration
}

// down is the latest time on the source's grid at or before t: Prometheus's
// is the multiples of its step less its utcOffsetSec (AlignTimeRange), Loki's
// the multiples of its step since the epoch.
func (s pairedSource) down(t time.Time) time.Time {
	step, off := int64(s.Step), int64(s.Offset)
	return time.Unix(0, floorDiv(t.UnixNano()+off, step)*step-off).UTC()
}

// up is the earliest time on the source's grid at or after t.
func (s pairedSource) up(t time.Time) time.Time {
	d := s.down(t)
	if d.Before(t) {
		d = d.Add(s.Step)
	}
	return d
}

// window is the first and last time on the grid of the points the source's
// range holds for the evaluation at at: Grafana asks from T-F to T-O, and
// Prometheus aligns both ends down, Loki's frontend the start down and the
// end up.
func (s pairedSource) window(at time.Time) (lo, hi time.Time) {
	lo = s.down(at.Add(-s.lag - s.Window))
	if s.Loki {
		return lo, s.up(at.Add(-s.lag))
	}
	return lo, s.down(at.Add(-s.lag))
}

// pairedReduces are the refs of the paired reduces the rule's condition
// reads, sorted.
func pairedReduces(g *rules.Graph) []string {
	if g == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	var walk func(string)
	walk = func(ref string) {
		if seen[ref] {
			return
		}
		seen[ref] = true
		st, ok := g.Steps[ref]
		if !ok {
			return
		}
		if st.Reduce != nil && len(st.Reduce.Paired) > 0 {
			out = append(out, ref)
		}
		for _, u := range st.Uses() {
			walk(u)
		}
	}
	walk(g.Cond)
	sort.Strings(out)
	return out
}

// pairedSourcesOf are the range queries the rule's paired reduces read,
// each once, sorted by ref.
func pairedSourcesOf(r rules.Rule) []pairedSource {
	g := r.Graph
	var out []pairedSource
	seen := map[string]bool{}
	for _, ref := range pairedReduces(g) {
		for _, p := range g.Steps[ref].Reduce.Paired {
			if seen[p.Ref] {
				continue
			}
			seen[p.Ref] = true
			out = append(out, pairedSource{PairedSource: p, expr: g.Queries[p.Ref], side: g.Aside[p.Ref], lag: max(p.End, r.Late)})
		}
	}
	slices.SortFunc(out, func(a, b pairedSource) int {
		switch {
		case a.Ref < b.Ref:
			return -1
		case a.Ref > b.Ref:
			return 1
		}
		return 0
	})
	return out
}

// pairedRead is one source's range for a batch of evaluations: the points
// from lo to hi on its grid.
type pairedRead struct {
	src    int // its index among the rule's pairedSources
	lo, hi time.Time
}

// pairedBatch is the evaluations of a chunk read from one set of ranges,
// those from first to last, a range for each source.
type pairedBatch struct {
	first, last time.Time
	reads       []pairedRead
}

// reduceGap is how many of the finest step a gap between one evaluation's
// window and the next's is, from which they are not asked in one range.
const reduceGap = 1000

// pairedBatches are the batches of the evaluations in a chunk of the
// replay's steps (on says which of its steps are evaluations): the
// evaluations within a span of reducePoints points at the finest of the
// paired steps, so a range holds about reducePoints points a series beyond a
// window, however far apart the evaluations are (a group's interval longer
// than the step puts fewer of them in a batch); and not across a gap of
// reduceGap points or more between one evaluation's window and the next's. It is what Condition asks
// and what Plan counts.
func pairedBatches(srcs []pairedSource, c [2]time.Time, step time.Duration, on func(time.Time) bool) []pairedBatch {
	if len(srcs) == 0 {
		return nil
	}
	finest := srcs[0].Step
	for _, s := range srcs {
		finest = min(finest, s.Step)
	}
	span := time.Duration(math.MaxInt64)
	if finest < span/reducePoints {
		span = time.Duration(reducePoints) * finest
	}
	var evals []time.Time
	for at := c[0]; !at.After(c[1]); at = at.Add(step) {
		if on(at) {
			evals = append(evals, at)
		}
	}
	var out []pairedBatch
	// ends is when the latest of the sources' windows for an evaluation
	// ends, and starts when the earliest begins.
	ends := func(at time.Time) time.Time {
		var out time.Time
		for _, s := range srcs {
			if _, hi := s.window(at); hi.After(out) {
				out = hi
			}
		}
		return out
	}
	starts := func(at time.Time) time.Time {
		out := time.Unix(0, math.MaxInt64)
		for _, s := range srcs {
			if lo, _ := s.window(at); lo.Before(out) {
				out = lo
			}
		}
		return out
	}
	for i := 0; i < len(evals); {
		j := i + 1
		for j < len(evals) && evals[j].Sub(evals[i]) < span &&
			// A new batch where the next window starts a gap after the last
			// one ends (a rule every hour with a minute's window), so the
			// points between, which none reads, aren't asked.
			starts(evals[j]).Sub(ends(evals[j-1])) < reduceGap*finest {
			j++
		}
		b := pairedBatch{first: evals[i], last: evals[j-1]}
		i = j
		for k, s := range srcs {
			lo, _ := s.window(b.first)
			_, hi := s.window(b.last)
			b.reads = append(b.reads, pairedRead{src: k, lo: lo, hi: hi})
		}
		out = append(out, b)
	}
	return out
}

// evalGrid says which of a replay's steps are evaluations of a Grafana rule
// replayed from from: those from where its alerts are worked out, as often
// as its group is.
func evalGrid(r rules.Rule, from time.Time, step time.Duration, warm bool) func(time.Time) bool {
	every := Every(r, step)
	phase := from.UnixNano() % int64(step)
	start := grafanaStart(r, from, step, warm).Add(warmup(r.Graph, step))
	return func(at time.Time) bool {
		return !at.Before(start) && (at.UnixNano()-phase)%int64(every) == 0
	}
}

// heldSeries is one series of a source's batch: its points as the math sees
// them, times in milliseconds.
type heldSeries struct {
	labels map[string]string
	key    string
	t      []int64
	v      []float64
}

// A pairedHolder holds, for one replay of a rule, the points of its paired
// sources for the batch of evaluations it is at: the ranges of a batch are
// asked together when an evaluation passes the last of the one before, and
// what the batch before held is let go.
type pairedHolder struct {
	srcs    []pairedSource
	byRef   map[string]int
	hist    func(ref string) History
	batches []pairedBatch
	cur     int
	held    map[string][]heldSeries
	// fallsBack says the rule has its steps to fall back to when a batch's
	// answers are past --max-samples.
	fallsBack bool
}

// newPairedHolder is the holder of r's paired sources, asked through hist;
// nil when it has none.
func newPairedHolder(r rules.Rule, hist func(ref string) History) *pairedHolder {
	srcs := pairedSourcesOf(r)
	if len(srcs) == 0 {
		return nil
	}
	p := &pairedHolder{srcs: srcs, byRef: map[string]int{}, hist: hist, fallsBack: onePoints(r.Graph) && !twoKinds(r.Graph)}
	for i, s := range srcs {
		p.byRef[s.Ref] = i
	}
	return p
}

// is reports whether ref is one of the paired sources.
func (p *pairedHolder) is(ref string) bool {
	if p == nil {
		return false
	}
	_, ok := p.byRef[ref]
	return ok
}

// chunk starts the holder on a chunk of the replay's steps.
func (p *pairedHolder) chunk(c [2]time.Time, step time.Duration, on func(time.Time) bool) {
	p.batches, p.cur, p.held = pairedBatches(p.srcs, c, step, on), -1, nil
}

// ensure has the points of the batch the evaluation at at is in.
func (p *pairedHolder) ensure(ctx context.Context, at time.Time) error {
	for p.cur+1 < len(p.batches) && (p.cur < 0 || at.After(p.batches[p.cur].last)) {
		p.cur++
		if err := p.load(ctx, p.batches[p.cur]); err != nil {
			if p.fallsBack && prom.OverSamples(err) {
				// The batch's answers are past --max-samples: past the bound
				// on points, as the math's is, for a rule that has its steps.
				return &pastBound{at: at, err: err, samples: true}
			}
			return err
		}
	}
	return nil
}

// load asks a batch's ranges together, and holds their points in place of
// the last batch's.
func (p *pairedHolder) load(ctx context.Context, b pairedBatch) error {
	p.held = nil
	got := make([][]prom.Series, len(b.reads))
	errs := make([]error, len(b.reads))
	var wg sync.WaitGroup
	for i, rd := range b.reads {
		wg.Go(func() {
			s := p.srcs[rd.src]
			got[i], errs[i] = p.hist(s.Ref).QueryRange(ctx, s.expr, rd.lo, rd.hi, s.Step)
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	held := map[string][]heldSeries{}
	for i, rd := range b.reads {
		ref := p.srcs[rd.src].Ref
		for _, s := range got[i] {
			h := heldSeries{labels: s.Labels, key: key(s.Labels), t: make([]int64, len(s.Samples)), v: make([]float64, len(s.Samples))}
			for j, x := range s.Samples {
				h.t[j], h.v[j] = x.T.UnixMilli(), x.V
			}
			held[ref] = append(held[ref], h)
		}
		got[i] = nil
	}
	p.held = held
	return nil
}

// span is the points of a series within the source's window at at.
func (p *pairedHolder) span(s pairedSource, h heldSeries, at time.Time) (i, j int) {
	lo, hi := s.window(at)
	l, u := lo.UnixMilli(), hi.UnixMilli()
	i = sort.Search(len(h.t), func(k int) bool { return h.t[k] >= l })
	j = i + sort.Search(len(h.t)-i, func(k int) bool { return h.t[i+k] > u })
	return i, j
}

// has reports whether a series of the source has a point in its window at
// at: the source returned something to Grafana then, and not otherwise.
func (p *pairedHolder) has(ref string, at time.Time) bool {
	s := p.srcs[p.byRef[ref]]
	for _, h := range p.held[ref] {
		if i, j := p.span(s, h, at); j > i {
			return true
		}
	}
	return false
}

// cut is the source's series as Grafana's query for the window at at returns
// them: each with its points in the window, those with none left out.
func (p *pairedHolder) cut(ref string, at time.Time) sse.Set {
	s := p.srcs[p.byRef[ref]]
	var out sse.Set
	for _, h := range p.held[ref] {
		if i, j := p.span(s, h, at); j > i {
			out = append(out, sse.Item{Labels: h.labels, Key: h.key, Pts: &sse.Samples{T: h.t[i:j], V: h.v[i:j]}})
		}
	}
	return out
}

// reduce works a paired reduce out at the evaluation at at: the steps under
// it, math and thresholds, on the series of its sources, with a memo of
// their own, and each series reduced as Grafana reduces it. A step it doesn't
// work out on series (an instant query, a reduce, classic conditions) is a
// number, read through other.
func (p *pairedHolder) reduce(rd *rules.Reduce, g *rules.Graph, at time.Time, run *sse.Run, other func(string) sse.Set) (sse.Set, error) {
	memo := map[string]sse.Set{}
	var inner error
	var series func(ref string) sse.Set
	series = func(ref string) sse.Set {
		if s, ok := memo[ref]; ok {
			return s
		}
		var s sse.Set
		st, isStep := g.Steps[ref]
		switch {
		case p.is(ref):
			s = p.cut(ref, at)
		case isStep && st.Threshold != nil:
			th := st.Threshold
			in := series(th.Input)
			// Each item it makes is counted against the bound, as a
			// threshold's are at the replay's step; its points also, below.
			if err := run.Charge(len(in), "threshold "+ref, len(in)); err != nil {
				if inner == nil {
					inner = err
				}
				return nil
			}
			for _, it := range in {
				if it.Pts == nil {
					s = append(s, sse.Item{Labels: it.Labels, Key: it.Key, V: th.Value(it.V)})
					continue
				}
				// A point of none stays none.
				pts, err := run.Map(it.Pts, th.Value, len(in))
				if err != nil {
					if inner == nil {
						inner = err
					}
					return nil
				}
				s = append(s, sse.Item{Labels: it.Labels, Key: it.Key, Pts: pts})
			}
		case isStep && st.Math != nil:
			var err error
			if s, err = sse.EvalIn(st.Math, func(r string) (sse.Set, bool) { return series(r), true }, run); err != nil {
				if inner == nil {
					inner = err
				}
				s = nil
			}
		default:
			s = other(ref)
		}
		memo[ref] = s
		return s
	}
	in := series(rd.Input)
	if inner != nil {
		return nil, inner
	}
	if err := run.Charge(len(in), "reduce of "+rd.Input, len(in)); err != nil {
		return nil, err
	}
	var out sse.Set
	for _, it := range in {
		if it.Pts == nil {
			// A number passes through a reduce, its mode applied.
			if v, ok := passNumber(rd.Mode, rd.Replace, it.V); ok {
				out = append(out, sse.Item{Labels: it.Labels, Key: it.Key, V: v})
			}
			continue
		}
		// A series dropNN leaves no point is a result with no value (none),
		// not one left out: its states are NoData for it alone.
		out = append(out, sse.Item{Labels: it.Labels, Key: it.Key, V: reduced(rd.Fn, rd.Mode, rd.Replace, it.Pts.V)})
	}
	return out, nil
}

// pairedOnly are the refs of the paired sources that nothing but a paired
// reduce reads: not asked at the replay's step as the others are.
func pairedOnly(g *rules.Graph) map[string]bool {
	out := map[string]bool{}
	for _, ref := range pairedReduces(g) {
		for _, p := range g.Steps[ref].Reduce.Paired {
			out[p.Ref] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	for _, ref := range queriesUnder(g, g.Cond) {
		delete(out, ref)
	}
	return out
}
