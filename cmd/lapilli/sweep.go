package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// sweepFors are the "for"s a sweep tries beside the rule's own, those that
// are a whole number of the rule's evaluations.
var sweepFors = []time.Duration{0, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// validSweep refuses --sweep RULE with what it doesn't go with: the reports
// of the other questions, which write something else, and what it needs,
// rules replayed as one version and what went wrong to judge them by.
func (f *verdictFlags) validSweep() error {
	if f.sweep == "" {
		return nil
	}
	for _, no := range []struct {
		on   bool
		flag string
	}{{len(f.compare) > 0, "--compare"}, {f.alerts, "--alerts"}, {f.firings != "", "--firings"}, {f.markdown, "--markdown"}, {f.csv, "--csv"},
		{f.metrics, "--metrics"}, {f.expect != "" || f.expectBefore != "", "--expect"}, {f.draft != "", "--draft-expectations"},
		{f.push != "", "--push"}, {f.slackFile != "", "--slack-webhook-file"}, {f.rulesHistory != "", "--rules-history"},
		{slices.ContainsFunc(f.rules, func(rf ruleFile) bool { return !rf.from.IsZero() }), "--rules FILE@TIME"},
		{f.checkReplay, "--check-replay"}, {f.checkContent, "--check-content"}, {f.redact, "--redact"}} {
		if no.on {
			return fmt.Errorf("--sweep tries the number and the \"for\" of one rule over the period: it doesn't go with %s", no.flag)
		}
	}
	if f.incidents == "" && !f.anyImpact() {
		return errors.New("--sweep judges what each number and \"for\" would have done against what went wrong: give the incidents, --incidents FILE or --impact PROMQL")
	}
	return nil
}

// sweepForOf are the "for"s a sweep of r tries at step: its own and those of
// sweepFors that are a whole number of its evaluations, shortest first.
func sweepForOf(r rules.Rule, step time.Duration) []time.Duration {
	every := replay.Every(r, step)
	out := []time.Duration{r.For}
	for _, d := range sweepFors {
		if d%every == 0 && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// runSweep is lapilli verdict --sweep: the rule it names, replayed with
// each of several numbers and "for"s over the period, each judged against
// the incidents. It prints its own errors, and returns the exit status.
func runSweep(ctx context.Context, f *verdictFlags, h history, versions []replay.Version, incs []incident.Incident, loc *time.Location, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "lapilli verdict: --sweep %s: %s\n", verdict.Clean(f.sweep), verdict.Clean(err.Error()))
		return 1
	}
	if len(versions) != 1 {
		return fail(errors.New("it needs the rules as one version: --rules without @TIME, --loaded-rules, --grafana, --ruler or --loki-rules"))
	}
	var named []rules.Rule
	for _, r := range versions[0].Rules {
		if r.Name == f.sweep {
			named = append(named, r)
		}
	}
	switch {
	case len(named) == 0:
		// Rules that share a name are told apart: HighErrors [shop/api].
		var apart []string
		for _, r := range versions[0].Rules {
			if strings.HasPrefix(r.Name, f.sweep+" [") {
				apart = append(apart, r.Name)
			}
		}
		if len(apart) > 0 {
			return fail(fmt.Errorf("no alert rule has that name, but %d share it and are told apart: give one of %s", len(apart), strings.Join(apart, ", ")))
		}
		return fail(errors.New("no alert rule has that name"))
	case len(named) > 1:
		return fail(fmt.Errorf("%d rules have that name: --sweep names one", len(named)))
	case named[0].Unsupported != "":
		return fail(fmt.Errorf("the rule can't be replayed: %s", named[0].Unsupported))
	}
	r := named[0]
	in := verdict.SweepInput{Rule: r, Incidents: incs, Options: f.opts}
	fors := sweepForOf(r, f.step)
	numbers := []float64{0}
	b, why, ok := verdict.SweepBound(r)
	var bound *rules.Bound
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
	in.Options.Signals = indexSignals(f.opts.Signals, versions, nil)
	// Each pair is judged as it is fired, and its firings let go of: a sweep
	// holds one pair's at once, and not the 81 that a wide rule's would be.
	judge := verdict.NewSweepJudge(in)
	if r.Graph != nil {
		// A Grafana rule's "for" is in its states: each is a replay of its
		// own, the rule alone with that "for" and by Run, as lapilli
		// verdict replays it (it asks from before the period by the "for"
		// and the keep_firing_for), so a row is what verdict says. One at
		// a time, to hold one's firings.
		for _, d := range fors {
			rd := r
			rd.For = d
			ran, fs := replay.Run(ctx, h, []replay.Version{{Rules: []rules.Rule{rd}}}, f.opts.From, f.opts.To, f.step, 1)
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
			if len(ran) != 1 || ran[0].Unsupported != "" {
				why := "it wasn't replayed"
				if len(ran) == 1 {
					why = ran[0].Unsupported
				}
				return fail(fmt.Errorf("the rule can't be replayed with a \"for\" of %s: %s", d, why))
			}
			judge.Add(0, d, fs)
		}
	} else {
		err := replay.Sweep(ctx, h, r, bound, numbers, fors, f.opts.From, f.opts.To, f.step, func(k replay.SweepKey, fs []firing.Firing) { judge.Add(k.Number, k.For, fs) })
		if err != nil {
			return fail(err)
		}
	}
	rep := judge.Report()
	var werr error
	if f.json {
		werr = verdict.JSON(stdout, rep)
	} else {
		werr = verdict.SweepText(stdout, rep, loc)
	}
	if werr != nil {
		return fail(werr)
	}
	return 0
}
