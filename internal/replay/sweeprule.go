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
	if r.Monitor != nil {
		// A Datadog monitor has no "for": only its number is swept.
		return []time.Duration{0}
	}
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
	// The number and the "for" the rule had before a change are tried too,
	// so that the rule before is a row.
	if in.Before != nil {
		if bound != nil && !slices.Contains(numbers, in.Before.Number) {
			numbers = append(numbers, in.Before.Number)
			slices.Sort(numbers)
			if !bound.Lowers() {
				slices.Reverse(numbers)
			}
		}
		if !slices.Contains(fors, in.Before.For) {
			fors = append(fors, in.Before.For)
			slices.Sort(fors)
		}
	}
	if r.Graph != nil && bound != nil {
		// A Grafana rule's number is in its expression and its "for" in its
		// states: each pair is a replay of its own, so it is a cross, not the
		// grid: its own "for" with each number, and its own number with each
		// "for". The rule before a change is a row of its own, with the number
		// and the "for" it had.
		in.Cross = true
		add := func(n float64, d time.Duration) {
			if !slices.ContainsFunc(in.Runs, func(x verdict.SweepRun) bool { return x.Number == n && x.For == d }) {
				in.Runs = append(in.Runs, verdict.SweepRun{Number: n, For: d})
			}
		}
		for _, n := range numbers {
			add(n, r.For)
		}
		for _, d := range fors {
			add(bound.Value, d)
		}
		if in.Before != nil {
			add(in.Before.Number, in.Before.For)
		}
	} else {
		for _, n := range numbers {
			for _, d := range fors {
				in.Runs = append(in.Runs, verdict.SweepRun{Number: n, For: d})
			}
		}
	}
	// Held to the pairs nearest the rule as it is, and the history asked
	// for no number or "for" of the others.
	var keep map[SweepKey]bool
	if in.MaxPairs > 0 && len(in.Runs) > in.MaxPairs {
		in.Runs, in.LeftOut = nearestPairs(in, numbers, fors, bound != nil)
		keep = map[SweepKey]bool{}
		numbers, fors = nil, nil
		for _, run := range in.Runs {
			keep[SweepKey{run.Number, run.For}] = true
			if !slices.Contains(numbers, run.Number) {
				numbers = append(numbers, run.Number)
			}
			if !slices.Contains(fors, run.For) {
				fors = append(fors, run.For)
			}
		}
	}
	// Each pair is judged as it is fired, and its firings let go of: a sweep
	// holds one pair's at once, and not the 81 that a wide rule's would be.
	judge := verdict.NewSweepJudge(in)
	from, to := in.Options.From, in.Options.To
	if r.Monitor != nil {
		// A monitor's number decides what recovers it too, so each is a
		// replay of the rule with it. They are run together: each reads the
		// same metric, asked of Datadog once.
		var sets [][]Version
		for _, run := range in.Runs {
			rd := r
			if bound != nil {
				rd = rd.WithBound(*bound, run.Number)
			}
			sets = append(sets, []Version{{Rules: []rules.Rule{rd}}})
		}
		ran, fired := RunEach(ctx, h, sets, from, to, step, 1)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for i, run := range in.Runs {
			if len(ran[i]) != 1 || ran[i][0].Unsupported != "" {
				why := "it wasn't replayed"
				if len(ran[i]) == 1 {
					why = ran[i][0].Unsupported
				}
				return nil, fmt.Errorf("the monitor can't be replayed at %g: %s", run.Number, why)
			}
			judge.Add(run.Number, run.For, fired[i])
		}
	} else if r.Graph != nil {
		// A Grafana rule's "for" is in its states and its number in its
		// expression: each pair is a replay of its own, the rule alone with
		// that number and "for" and by Run, as lapilli verdict replays it (it
		// asks from before the period by the "for" and the keep_firing_for),
		// so a row is what verdict says. One at a time, to hold one's
		// firings.
		for _, run := range in.Runs {
			d := run.For
			rd := r
			if bound != nil {
				rd = rd.WithBound(*bound, run.Number)
			}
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
			judge.Add(run.Number, d, fs)
		}
	} else {
		err := Sweep(ctx, h, r, bound, numbers, fors, from, to, step, func(k SweepKey, fs []firing.Firing) {
			if keep == nil || keep[k] {
				judge.Add(k.Number, k.For, fs)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return judge.Report(), nil
}

// nearestPairs are the in.MaxPairs pairs of in.Runs nearest the rule as it
// is: by how many steps of the number it is from the rule's own among the
// numbers, then how many steps of the "for" among the "for"s, the rule as it
// is and in.Before always among them; in the order of in.Runs. left is how
// many it left out. numbers and fors are those tried, in order.
func nearestPairs(in verdict.SweepInput, numbers []float64, fors []time.Duration, swept bool) (kept []verdict.SweepRun, left int) {
	nowN, nowF := 0, slices.Index(fors, in.Rule.For)
	if swept && in.Bound != nil {
		nowN = slices.Index(numbers, in.Bound.Value)
	}
	must := func(run verdict.SweepRun) bool {
		own := run.For == in.Rule.For && (!swept || in.Bound == nil || run.Number == in.Bound.Value)
		before := in.Before != nil && run.For == in.Before.For && (!swept || run.Number == in.Before.Number)
		return own || before
	}
	type scored struct {
		run          verdict.SweepRun
		number, step int
		at           int
	}
	var all []scored
	for i, run := range in.Runs {
		n := 0
		if swept {
			n = abs(slices.Index(numbers, run.Number) - nowN)
		}
		all = append(all, scored{run, n, abs(slices.Index(fors, run.For) - nowF), i})
	}
	var rest []scored
	room := in.MaxPairs
	pick := map[int]bool{}
	for _, x := range all {
		if must(x.run) {
			pick[x.at] = true
			room--
		} else {
			rest = append(rest, x)
		}
	}
	slices.SortStableFunc(rest, func(a, b scored) int {
		if a.number != b.number {
			return a.number - b.number
		}
		return a.step - b.step
	})
	for _, x := range rest {
		if room <= 0 {
			break
		}
		pick[x.at] = true
		room--
	}
	for i, run := range in.Runs {
		if pick[i] {
			kept = append(kept, run)
		}
	}
	return kept, len(in.Runs) - len(kept)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
