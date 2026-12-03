package replay

import (
	"context"
	"fmt"
	"slices"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// sweepFors are the "for"s a sweep tries beside the rule's own, those that
// are a whole number of the rule's evaluations.
var sweepFors = []time.Duration{0, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// SweepFors are the "for"s a sweep of r tries at step: its own and those of
// a fixed list that are a whole number of its evaluations, shortest first.
func SweepFors(r rules.Rule, step time.Duration) []time.Duration {
	every := Every(r, step)
	out := []time.Duration{r.For}
	for _, d := range sweepFors {
		if d%every == 0 && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// SweepRule is what lapilli verdict --sweep does for one rule that can be
// replayed, and what lapilli serve's sweep does: in.Rule replayed with each
// number of its bound (when it has one, SweepBound) and each "for" over
// in.Options.From to To, each pair judged against in.Incidents as it is
// fired (verdict.SweepJudge), and so one pair's firings held at once. A
// Grafana rule's "for"s are each a replay of their own. Bound, Why and Runs
// of in are set here. Its errors are those of the replay, or of the context,
// said as lapilli verdict says them after "--sweep RULE:".
func SweepRule(ctx context.Context, h History, in verdict.SweepInput, step time.Duration) (*verdict.SweepReport, error) {
	r := in.Rule
	fors := SweepFors(r, step)
	numbers := []float64{0}
	b, why, ok := verdict.SweepBound(r)
	var bound *rules.Bound
	in.Bound, in.Why, in.Runs = nil, "", nil
	if ok {
		bound, numbers = &b, b.Sweep()
		in.Bound = bound
	} else {
		in.Why = why
	}
	for _, n := range numbers {
		for _, d := range fors {
			in.Runs = append(in.Runs, verdict.SweepRun{Number: n, For: d})
		}
	}
	// Each pair is judged as it is fired, and its firings let go of: a sweep
	// holds one pair's at once, and not the 81 that a wide rule's would be.
	judge := verdict.NewSweepJudge(in)
	from, to := in.Options.From, in.Options.To
	if r.Graph != nil {
		// A Grafana rule's "for" is in its states: each is a replay of its
		// own, the rule alone with that "for" and by Run, as lapilli
		// verdict replays it (it asks from before the period by the "for"
		// and the keep_firing_for), so a row is what verdict says. One at
		// a time, to hold one's firings.
		for _, d := range fors {
			rd := r
			rd.For = d
			ran, fs := Run(ctx, h, []Version{{Rules: []rules.Rule{rd}}}, from, to, step, 1)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if len(ran) != 1 || ran[0].Unsupported != "" {
				why := "it wasn't replayed"
				if len(ran) == 1 {
					why = ran[0].Unsupported
				}
				return nil, fmt.Errorf("the rule can't be replayed with a \"for\" of %s: %s", d, why)
			}
			judge.Add(0, d, fs)
		}
	} else {
		err := Sweep(ctx, h, r, bound, numbers, fors, from, to, step, func(k SweepKey, fs []firing.Firing) { judge.Add(k.Number, k.For, fs) })
		if err != nil {
			return nil, err
		}
	}
	return judge.Report(), nil
}
