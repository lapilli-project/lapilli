package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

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
	case named[0].NRQL != nil:
		return fail(errors.New("a New Relic condition's numbers aren't tried yet"))
	case named[0].Unsupported != "":
		return fail(fmt.Errorf("the rule can't be replayed: %s", named[0].Unsupported))
	}
	r := named[0]
	in := verdict.SweepInput{Rule: r, Incidents: incs, Options: f.opts, Grid: f.sweepGrid}
	in.Options.Signals = indexSignals(f.opts.Signals, versions, nil)
	rep, err := replay.SweepRule(ctx, h, in, f.step)
	if err != nil {
		return fail(err)
	}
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
