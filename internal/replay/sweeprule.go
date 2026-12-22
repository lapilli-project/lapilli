package replay

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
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
// Grafana rule's pairs are each a replay of their own (grafanaSweep). Bound,
// Why and Runs of in are set here. Its errors are those of the replay, or of
// the context, said as lapilli verdict says them after "--sweep RULE:".
func SweepRule(ctx context.Context, h History, in verdict.SweepInput, step time.Duration) (*verdict.SweepReport, error) {
	in.Bound, in.Why, in.Runs, in.Numbers, in.Held = nil, "", nil, nil, nil
	if in.KeepOnly {
		// Only its keep_firing_for moved: no grid around its number and
		// "for".
		judge := verdict.NewSweepJudge(in)
		sweepKeeps(ctx, h, in, judge, step)
		return judge.Report(), nil
	}
	if in.Rule.Graph != nil {
		return grafanaSweep(ctx, h, in, step)
	}
	r := in.Rule
	fors := SweepFors(r, step)
	numbers := []float64{0}
	b, why, ok := verdict.SweepBound(r)
	var bound *rules.Bound
	if ok {
		bound, numbers = &b, b.Sweep()
		in.Bound = bound
	} else {
		in.Why = why
	}
	numbers, fors = withBefore(in, numbers, fors)
	for _, n := range numbers {
		for _, d := range fors {
			in.Runs = append(in.Runs, verdict.SweepRun{Number: n, For: d})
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
		sweepKeeps(ctx, h, in, judge, step)
	} else {
		err := Sweep(ctx, h, r, bound, numbers, fors, from, to, step, func(k SweepKey, fs []firing.Firing) {
			if keep == nil || keep[k] {
				judge.Add(k.Number, k.For, fs)
			}
		})
		if err != nil {
			return nil, err
		}
		sweepKeeps(ctx, h, in, judge, step)
	}
	return judge.Report(), nil
}

// keepsOf are the keep_firing_fors a sweep of r tries at step: its own,
// each of verdict.KeepSteps that is at least one evaluation, and the keep it
// had before a change; shortest first.
func keepsOf(r rules.Rule, before *time.Duration, step time.Duration) []time.Duration {
	every := Every(r, step)
	out := []time.Duration{r.KeepFiringFor}
	for _, k := range verdict.KeepSteps {
		if k >= every && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if before != nil && !slices.Contains(out, *before) {
		out = append(out, *before)
	}
	slices.Sort(out)
	return out
}

// sweepKeeps replays the rule with its own number and "for" and each of its
// keeps (keepsOf), judges them as the grid's pairs are, and hands them to
// judge; after the grid, within the same context. Where it can't, judge is
// told why: the rule's source has no keep_firing_for to set, or the time ran
// out, which the grid's report stands past.
func sweepKeeps(ctx context.Context, h History, in verdict.SweepInput, judge *verdict.SweepJudge, step time.Duration) {
	r := in.Rule
	switch {
	case in.NoKeep:
		return
	case !r.KeepSettable():
		if r.KeepByHand() {
			judge.NotKept(verdict.SweepKeepByHand)
		} else {
			judge.NotKept(verdict.SweepKeepNoSource)
		}
		return
	}
	late := func(err error) bool {
		return ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, prom.ErrPastDeadline)
	}
	if ctx.Err() != nil {
		judge.NotKept(verdict.SweepKeepTime)
		return
	}
	keeps := keepsOf(r, in.BeforeKeep, step)
	from, to := in.Options.From, in.Options.To
	if r.Graph == nil {
		// One more query of the history, for all of them.
		fired, err := WithKeepFiringFor(ctx, h, r, keeps, from, to, step)
		if err != nil {
			if late(err) {
				judge.NotKept(verdict.SweepKeepTime)
			} else {
				judge.NotKept(verdict.SweepKeepFailed)
			}
			return
		}
		for _, k := range keeps {
			judge.AddKeep(k, fired[k])
		}
		return
	}
	// A Grafana rule's keeps are a replay each: its own first, then the
	// others, so that where time runs out, and the sweep is partial, those
	// judged so far stand.
	order := slices.Clone(keeps)
	slices.SortStableFunc(order, func(a, b time.Duration) int {
		own := func(k time.Duration) int {
			if k == r.KeepFiringFor {
				return 0
			}
			return 1
		}
		return cmp.Compare(own(a), own(b))
	})
	done := 0
	for _, k := range order {
		fired, err := WithKeepFiringFor(ctx, h, r, []time.Duration{k}, from, to, step)
		if err != nil || ctx.Err() != nil {
			switch {
			case done > 0 && in.Partial && late(err):
				judge.NotKept(verdict.SweepKeepPart)
			case late(err):
				judge.NotKept(verdict.SweepKeepTime)
			default:
				judge.NotKept(verdict.SweepKeepFailed)
			}
			if !in.Partial {
				judge.DropKeeps()
			}
			return
		}
		judge.AddKeep(k, fired[k])
		done++
	}
}

// withBefore adds the number and the "for" a rule had before a change to
// those tried, so that the rule before is a row.
func withBefore(in verdict.SweepInput, numbers []float64, fors []time.Duration) ([]float64, []time.Duration) {
	if in.Before == nil {
		return numbers, fors
	}
	if b := in.Bound; b != nil && !slices.Contains(numbers, in.Before.Number) {
		numbers = append(numbers, in.Before.Number)
		slices.Sort(numbers)
		if !b.Lowers() {
			slices.Reverse(numbers)
		}
	}
	if !slices.Contains(fors, in.Before.For) {
		fors = append(fors, in.Before.For)
		slices.Sort(fors)
	}
	return numbers, fors
}

// grafanaSweep is SweepRule of a Grafana rule. Its number is in its
// expression and its "for" in its states: each pair is a replay of its own,
// the rule alone with that number and "for" and by Run, as lapilli verdict
// replays it (it asks from before the period by the "for" and the
// keep_firing_for), so a row is what verdict says, one at a time, to hold one
// pair's firings. So it tries a cross, not the grid: its own "for" with each
// number, and its own numbers with each "for"; or, with in.Grid, every
// number with every "for". A condition with several numbers has each moved
// alone, the others held (verdict.SweepNumbers).
func grafanaSweep(ctx context.Context, h History, in verdict.SweepInput, step time.Duration) (*verdict.SweepReport, error) {
	r := in.Rule
	fors := SweepFors(r, step)
	nums, held, more := verdict.SweepNumbers(r)
	in.Held, in.HeldMore = held, more
	// The numbers tried for each, its own among them; one list, of the one
	// number (or of none), for a condition that has one.
	var lists [][]float64
	var own []float64
	if nums == nil {
		b, why, ok := verdict.SweepBound(r)
		values := []float64{0}
		if ok {
			in.Bound = &b
			var left []verdict.SweepHeld
			values, left = verdict.SweepValues(r, b)
			in.Held = append(in.Held, left...)
		} else {
			in.Why = why
		}
		values, fors = withBefore(in, values, fors)
		lists = [][]float64{values}
	} else {
		in.Numbers = nums
		bs := r.Bounds()
		for i, n := range nums {
			own = append(own, n.Value)
			var values []float64
			if n.WhyNot == "" {
				var left []verdict.SweepHeld
				values, left = verdict.SweepValues(r, bs[i])
				for _, l := range left {
					if !slices.Contains(in.Held, l) {
						in.Held = append(in.Held, l)
					}
				}
			}
			lists = append(lists, values)
		}
		if in.Before != nil && len(in.BeforeNumbers) != len(nums) {
			in.Before = nil
		}
		_, fors = withBefore(in, nil, fors)
	}
	// The pairs, as a cross or the grid.
	pairs := func(grid bool) []verdict.SweepRun {
		var out []verdict.SweepRun
		add := func(run verdict.SweepRun) {
			if !slices.ContainsFunc(out, func(x verdict.SweepRun) bool {
				return x.Number == run.Number && x.For == run.For && slices.Equal(x.Numbers, run.Numbers)
			}) {
				out = append(out, run)
			}
		}
		if nums == nil {
			values := lists[0]
			switch {
			case grid || in.Bound == nil:
				for _, n := range values {
					for _, d := range fors {
						add(verdict.SweepRun{Number: n, For: d})
					}
				}
			default:
				for _, n := range values {
					add(verdict.SweepRun{Number: n, For: r.For})
				}
				for _, d := range fors {
					add(verdict.SweepRun{Number: in.Bound.Value, For: d})
				}
				if in.Before != nil {
					add(verdict.SweepRun{Number: in.Before.Number, For: in.Before.For})
				}
			}
			return out
		}
		for i, values := range lists {
			for _, v := range values {
				if v == own[i] {
					continue
				}
				at := slices.Clone(own)
				at[i] = v
				if !grid {
					add(verdict.SweepRun{Number: v, Numbers: at, For: r.For})
					continue
				}
				for _, d := range fors {
					add(verdict.SweepRun{Number: v, Numbers: at, For: d})
				}
			}
		}
		for _, d := range fors {
			add(verdict.SweepRun{Numbers: own, For: d})
		}
		if b := in.Before; b != nil && !slices.ContainsFunc(out, func(x verdict.SweepRun) bool { return x.For == b.For && slices.Equal(x.Numbers, in.BeforeNumbers) }) {
			add(verdict.SweepRun{Numbers: in.BeforeNumbers, For: b.For})
		}
		return out
	}
	swept := in.Bound != nil || slices.ContainsFunc(nums, func(n verdict.SweepNumber) bool { return n.WhyNot == "" })
	in.Cross = swept && !in.Grid
	in.Runs = pairs(in.Grid)
	if in.Cross {
		in.GridReplays = len(pairs(true))
		// A grid that is the cross, a rule with one "for" alone, is the grid.
		if in.GridReplays == len(in.Runs) {
			in.Cross, in.GridReplays = false, 0
		}
	}
	// What is nearest the rule as it is: the pairs kept where there is room
	// for only some, and those replayed first where time may run out.
	rank := func() []int {
		if nums == nil {
			must, steps := pairScore(in, lists[0], in.Bound != nil)
			return ranked(in, must, steps, nil, fors)
		}
		must, steps, unchanged := severalScore(in, lists)
		return ranked(in, must, steps, unchanged, fors)
	}
	if in.MaxPairs > 0 && len(in.Runs) > in.MaxPairs {
		in.Runs, in.LeftOut = nearest(in, rank())
	}
	in.Replays = len(in.Runs)
	order := make([]int, len(in.Runs))
	for i := range order {
		order[i] = i
	}
	if in.Partial {
		order = rank()
	}
	bs := r.Bounds()
	judge := verdict.NewSweepJudge(in)
	from, to := in.Options.From, in.Options.To
	asItIs := false
	for _, k := range order {
		run := in.Runs[k]
		rd := r
		switch {
		case nums != nil:
			values := map[int]float64{}
			for i, v := range run.Numbers {
				if v != own[i] {
					values[bs[i].At] = v
				}
			}
			rd = rd.WithNumbers(values)
		case in.Bound != nil:
			rd = rd.WithBound(*in.Bound, run.Number)
		}
		rd.For = run.For
		ran, fs := Run(ctx, h, []Version{{Rules: []rules.Rule{rd}}}, from, to, step, 1)
		finished := len(ran) == 1 && ran[0].Unsupported == ""
		// Out of time: with in.Partial the rows judged so far are the
		// answer, when the rule as it is, replayed first, is among them.
		late := errors.Is(ctx.Err(), context.DeadlineExceeded) || len(ran) == 1 && ran[0].Unsupported == Unfinished
		if in.Partial && late && !finished {
			if !asItIs {
				return nil, context.DeadlineExceeded
			}
			judge.LeaveOut()
			break
		}
		if err := ctx.Err(); err != nil && !(in.Partial && late) {
			return nil, err
		}
		if !finished {
			why := "it wasn't replayed"
			if len(ran) == 1 {
				why = ran[0].Unsupported
			}
			return nil, fmt.Errorf("the rule can't be replayed with a \"for\" of %s: %s", run.For, why)
		}
		judge.AddRun(k, fs)
		asItIs = true
	}
	sweepKeeps(ctx, h, in, judge, step)
	return judge.Report(), nil
}

// severalScore is pairScore for a condition with several numbers, each
// number's steps counted among its own list. unchanged is 0 for a pair that
// moves a number the change moved, and 1 for another, so that what room there
// is goes to the changed number first.
func severalScore(in verdict.SweepInput, lists [][]float64) (must func(verdict.SweepRun) bool, steps, unchanged func(verdict.SweepRun) int) {
	own := func(i int) float64 { return in.Numbers[i].Value }
	steps = func(run verdict.SweepRun) int {
		n := 0
		for i, v := range run.Numbers {
			if v != own(i) {
				n += abs(slices.Index(lists[i], v) - slices.Index(lists[i], own(i)))
			}
		}
		return n
	}
	must = func(run verdict.SweepRun) bool {
		now := run.For == in.Rule.For && steps(run) == 0
		b := in.Before
		return now || b != nil && run.For == b.For && slices.Equal(run.Numbers, in.BeforeNumbers)
	}
	unchanged = func(run verdict.SweepRun) int {
		for i, v := range run.Numbers {
			if in.Before != nil && v != own(i) && in.BeforeNumbers[i] != own(i) {
				return 0
			}
		}
		return 1
	}
	return must, steps, unchanged
}

// pairScore says of a pair whether it is always kept, the rule as it is and
// in.Before, and how many steps of the number it is from the rule's own among
// the numbers.
func pairScore(in verdict.SweepInput, numbers []float64, swept bool) (must func(verdict.SweepRun) bool, steps func(verdict.SweepRun) int) {
	nowN := 0
	if swept && in.Bound != nil {
		nowN = slices.Index(numbers, in.Bound.Value)
	}
	must = func(run verdict.SweepRun) bool {
		own := run.For == in.Rule.For && (!swept || in.Bound == nil || run.Number == in.Bound.Value)
		before := in.Before != nil && run.For == in.Before.For && (!swept || run.Number == in.Before.Number)
		return own || before
	}
	steps = func(run verdict.SweepRun) int {
		if !swept {
			return 0
		}
		return abs(slices.Index(numbers, run.Number) - nowN)
	}
	return must, steps
}

// nearestPairs are the in.MaxPairs pairs of in.Runs nearest the rule as it
// is: by how many steps of the number it is from the rule's own among the
// numbers, then how many steps of the "for" among the "for"s, the rule as it
// is and in.Before always among them; in the order of in.Runs. left is how
// many it left out. numbers and fors are those tried, in order.
func nearestPairs(in verdict.SweepInput, numbers []float64, fors []time.Duration, swept bool) (kept []verdict.SweepRun, left int) {
	must, steps := pairScore(in, numbers, swept)
	return nearest(in, ranked(in, must, steps, nil, fors))
}

// ranked are the places of in.Runs, those that must be first and then by the
// fewest steps of the number, by tie, when given, and by the fewest steps of
// the "for" from the rule's.
func ranked(in verdict.SweepInput, must func(verdict.SweepRun) bool, steps, tie func(verdict.SweepRun) int, fors []time.Duration) []int {
	nowF := slices.Index(fors, in.Rule.For)
	type scored struct{ first, number, tie, step, at int }
	all := make([]scored, len(in.Runs))
	for i, run := range in.Runs {
		x := scored{first: 1, number: steps(run), step: abs(slices.Index(fors, run.For) - nowF), at: i}
		if must(run) {
			x.first = 0
		}
		if tie != nil {
			x.tie = tie(run)
		}
		all[i] = x
	}
	slices.SortStableFunc(all, func(a, b scored) int {
		return cmp.Or(a.first-b.first, a.number-b.number, a.tie-b.tie, a.step-b.step)
	})
	out := make([]int, len(all))
	for i, x := range all {
		out[i] = x.at
	}
	return out
}

// nearest are the in.MaxPairs first of in.Runs as order ranks them, in the
// order of in.Runs; left is how many it left out. Those that must be are
// ranked first, and callers give room for two at least.
func nearest(in verdict.SweepInput, order []int) (kept []verdict.SweepRun, left int) {
	pick := map[int]bool{}
	for _, at := range order[:min(in.MaxPairs, len(order))] {
		pick[at] = true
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
