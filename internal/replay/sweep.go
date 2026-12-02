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
// a number for its bound b and a "for", asking for its history once: the
// rule with the loosest number, so the history returns every value any
// number would hold for, each number keeping the samples it holds for.
// Without a bound (nil) the rule is asked as it is, and only the "for"s are
// tried. Each pair's firings are those a replay of the rule with that number
// and "for" gives (WithFor, Run).
func Sweep(ctx context.Context, h History, r rules.Rule, b *rules.Bound, numbers []float64, fors []time.Duration, from, to time.Time, step time.Duration) (map[SweepKey][]firing.Firing, error) {
	if len(fors) == 0 || r.Unsupported != "" {
		return nil, nil
	}
	if r.Graph != nil {
		return nil, errors.New("a Grafana rule's numbers aren't swept: its \"for\" is in its states")
	}
	ask, loosest := r, 0.0
	if b == nil {
		numbers = []float64{0}
	} else {
		if len(numbers) == 0 {
			return nil, nil
		}
		// The number that holds most is the lowest where a lower one does.
		loosest = slices.Min(numbers)
		if !b.Lowers() {
			loosest = slices.Max(numbers)
		}
		ask = r.WithBound(*b, loosest)
	}
	st, early := asRun(r, from, to, step, slices.Max(fors))
	start := from.Add(-slices.Max(fors))
	if early {
		start, _ = st.span(step)
	}
	series, err := Condition(ctx, h, ask, start, to, step)
	if err != nil {
		return nil, err
	}
	if err := wide(h, ask, series); err != nil {
		return nil, err
	}
	out := map[SweepKey][]firing.Firing{}
	for _, n := range numbers {
		rn, held := r, series
		if b != nil {
			rn = r.WithBound(*b, n)
			held = holding(series, *b, n)
		}
		for _, d := range fors {
			rd := rn
			rd.For = d
			if early {
				// As Run does: from the last evaluation before the period.
				floor := st.floor(step)
				at := func(pending time.Time) time.Time {
					if t := pending.Add(d); t.After(floor) {
						return t
					}
					return floor
				}
				out[SweepKey{n, d}] = st.trim(fire(rd, held, step, at, to), step)
				continue
			}
			// As a replay does, an alert pending since before the period
			// fires at its start at the earliest.
			fireAt := func(pending time.Time) time.Time {
				if t := pending.Add(d); t.After(from) {
					return t
				}
				return from
			}
			out[SweepKey{n, d}] = fire(rd, held, step, fireAt, to)
		}
	}
	return out, nil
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
