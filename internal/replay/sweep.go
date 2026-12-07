package replay

import (
	"context"
	"errors"
	"slices"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// A SweepKey is one pair of a sweep: a number of the rule's bound and a
// "for". The number is 0 for a sweep without a bound.
type SweepKey struct {
	Number float64
	For    time.Duration
}

// Sweep replays a Prometheus or Loki rule over [from, to] with each pair of
// a number for its bound b and a "for", asking for its history with the rule
// with the loosest number, so the history returns every value any number
// would hold for, each number keeping the samples it holds for. Without a
// bound (nil) the rule is asked as it is, and only the "for"s are tried.
// Each pair's firings are those a replay of the rule with that number and
// "for" gives (Run): it looks back as Run does, by that "for" and the rule's
// keep_firing_for, and fires as Run does.
//
// A replay looks back from the period's start by a number of seconds that is
// its own, and it asks the history at steps from there: when that isn't a
// whole number of steps (a "for" of 30s at a 1m step) its evaluations fall
// between those of a replay that looks back by another. The "for"s that
// fall on the same steps share one question to the history, from the
// earliest of their look-backs; that is one question when the rule's "for"
// and keep_firing_for are whole numbers of steps, as they are but for a
// rule's own, and one more for each other grid.
//
// A pair is handed to yield as soon as it is fired, and not kept: no more
// than one pair's firings are held at once, besides the series. yield must
// not keep the slice it is given past the pair if it is to stay so.
func Sweep(ctx context.Context, h History, r rules.Rule, b *rules.Bound, numbers []float64, fors []time.Duration, from, to time.Time, step time.Duration, yield func(SweepKey, []firing.Firing)) error {
	ctx = withOnSteps(ctx)
	if len(fors) == 0 || r.Unsupported != "" {
		return nil
	}
	if r.Graph != nil {
		return errors.New("a Grafana rule's numbers aren't swept: its \"for\" is in its states")
	}
	// The rule at every number is asked at one place (rules.OnePlace): where
	// one can't be moved back, all are asked at the second.
	variants := []rules.Rule{r}
	if b != nil {
		for _, n := range numbers {
			variants = append(variants, r.WithBound(*b, n))
		}
	}
	r, _ = rules.NewOnePlace(variants).Of(r)
	ask, loosest := r, 0.0
	if b == nil {
		numbers = []float64{0}
	} else {
		if len(numbers) == 0 {
			return nil
		}
		// The number that holds most is the lowest where a lower one does.
		loosest = slices.Min(numbers)
		if !b.Lowers() {
			loosest = slices.Max(numbers)
		}
		ask = r.WithBound(*b, loosest)
	}
	// Each "for" is replayed as Run replays it: from where its own look-back
	// ends, on the steps from there.
	type look struct {
		d  time.Duration
		st stint
		lo time.Time
	}
	var grids [][]look
	byGrid := map[int64]int{}
	for _, d := range fors {
		st, _ := asRun(r, from, to, step, d)
		lo, _ := st.span(step)
		g := ((lo.UnixNano() % int64(step)) + int64(step)) % int64(step)
		i, ok := byGrid[g]
		if !ok {
			i = len(grids)
			byGrid[g] = i
			grids = append(grids, nil)
		}
		grids[i] = append(grids[i], look{d: d, st: st, lo: lo})
	}
	for _, grid := range grids {
		start := slices.MinFunc(grid, func(a, b look) int { return a.lo.Compare(b.lo) }).lo
		series, err := Condition(ctx, h, ask, start, to, step)
		if err != nil {
			return err
		}
		if err := wide(h, ask, series); err != nil {
			return err
		}
		merged := map[string]*prom.Series{}
		mergeSeries(merged, series)
		series = mergedSeries(merged)
		for _, n := range numbers {
			// Each number's "for"s are judged in memory, the history
			// already read: a sweep given up on stops here.
			if err := ctx.Err(); err != nil {
				return err
			}
			rn, held := r, series
			if b != nil {
				rn = r.WithBound(*b, n)
				held = holding(series, *b, n)
			}
			for _, l := range grid {
				// What Run asks for: from this "for"'s own look-back, a
				// placed group's evaluations that much later.
				cut := l.lo
				if off, ok := placed(rn, step); ok {
					cut = cut.Add(off)
				}
				rd := rn
				rd.For = l.d
				st := l.st
				st.Rule = rd
				run := []stint{st}
				fs := fire(rd, since(held, cut), step, fireAt(run, step), to)
				yield(SweepKey{n, l.d}, st.trim(fs, step))
			}
		}
	}
	return nil
}

// since keeps of each series the samples from t on, and the series that
// keep any.
func since(series []prom.Series, t time.Time) []prom.Series {
	out := make([]prom.Series, 0, len(series))
	for _, s := range series {
		i, _ := slices.BinarySearchFunc(s.Samples, t, func(smp prom.Sample, t time.Time) int { return smp.T.Compare(t) })
		if i < len(s.Samples) {
			out = append(out, prom.Series{Labels: s.Labels, Samples: s.Samples[i:]})
		}
	}
	return out
}

// holding keeps of each series the samples whose value b's condition holds
// for with its number at n, and the series that keep any.
func holding(series []prom.Series, b rules.Bound, n float64) []prom.Series {
	var out []prom.Series
	for _, s := range series {
		var kept []prom.Sample
		for _, smp := range s.Samples {
			if b.Whole(n, smp.V) {
				kept = append(kept, smp)
			}
		}
		if len(kept) > 0 {
			out = append(out, prom.Series{Labels: s.Labels, Samples: kept})
		}
	}
	return out
}
