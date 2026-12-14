package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// countsFirings is why --incident refuses what works out who a period's
// firings reached, or when: one incident's view doesn't show them.
const countsFirings = "they count a period's firings and pages, which one incident's view doesn't show"

// validIncident checks --incident: it picks an incident from --incidents,
// and shows it as text or JSON, so what shows a period's rules, or goes
// somewhere else, is refused.
func (f *verdictFlags) validIncident() error {
	if f.incident == "" {
		return nil
	}
	for _, no := range []struct {
		on   bool
		flag string
		why  string
	}{
		{f.incidents == "", "--incidents", "the incident is picked from the file of incidents written down: give --incidents FILE"},
		{f.checkReplay || f.checkContent, "--check-replay and --check-content", "they judge nothing against an incident"},
		{f.markdown && len(f.compare) == 0, "--markdown", "a report of one incident is read at its retro, as text, or as --json; with --compare it is the comparison's, with a section for the incident"},
		{f.csv, "--csv", "a table of firings has no place for one incident"},
		{f.metrics, "--metrics", "metrics count a period's rules, not one incident"},
		{f.push != "", "--push", "it sends metrics, which count a period's rules, not one incident"},
		{f.slackFile != "", "--slack-webhook-file", "it sends a period's verdict, not one incident's"},
		{f.draft != "", "--draft-expectations", "expectations hold rules over weeks, and the hours of one incident say nothing of them"},
		{f.expect != "" || f.expectBefore != "" || f.failExpect || f.expectRequired, "--expect, --expect-before, --fail-expectations and --fail-no-expectation", "expectations hold rules over weeks, not one incident"},
		{f.redact, "--redact", "an incident's id and title are what the report is about"},
		{f.sweep != "", "--sweep", "a sweep tries one rule's numbers and \"for\"s over weeks, not the hours of one incident"},
		{f.byWeek, "--by-week", "one incident's hours fall in one week"},
		{f.sweepChanged, "--sweep-changed", "a sweep tries a rule's numbers and \"for\"s over weeks, not the hours of one incident"},
		{f.sweepGrid, "--sweep-grid", "a sweep tries a rule's numbers and \"for\"s over weeks, not the hours of one incident"},
		{f.room && len(f.compare) > 0, "--room with --compare", "a comparison's room is of the incidents the changed rules still catch over a period, which one incident's hours don't show"},
		{f.changedOnly, "--changed-only", "it judges only the rules that differ, so a rule left alone that catches the incident would go unseen: the hours of one incident are cheap to replay whole"},
		{f.amConfig != "" || f.amConfigBefore != "", "--alertmanager-config and --alertmanager-config-before", countsFirings},
		{f.work != "" || f.sleep != "" || f.shifts != "", "--work-hours, --sleep-hours and --shifts", countsFirings},
		{f.onCall != nil, "--on-call", countsFirings},
		{f.responses != "", "--responses", countsFirings},
		{f.rollouts || f.deploys != "", "--rollouts and --deploys", countsFirings},
	} {
		if no.on {
			if no.flag == "--incidents" {
				return fmt.Errorf("--incident needs %s: %s", no.flag, no.why)
			}
			return fmt.Errorf("--incident doesn't go with %s: %s", no.flag, no.why)
		}
	}
	return nil
}

// readOneIncident reads --incidents and finds the incident --incident
// names. Without --from, --to and --since, the period becomes the
// incident and the longest lead and an hour around it, aligned to --step
// and no later than now (the rules are known later, and widen its end:
// widenIncidentPeriod); with one, the incident must start in it. It
// returns every incident read: they are all judged, so a firing about
// another in the same hours isn't black for this one.
func (f *verdictFlags) readOneIncident(at time.Time) ([]incident.Incident, error) {
	incs, err := incident.Load(f.incidents)
	if err != nil {
		return nil, err
	}
	var in incident.Incident
	found := false
	for _, x := range incs {
		if x.ID == f.incident {
			in, found = x, true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("--incident %s: no incident with that id in %s", verdict.Clean(f.incident), f.incidents)
	}
	f.incidentStart = in.Start
	if f.from.IsZero() && !f.sinceSet {
		// The period is aligned to the steps as a normal one is, so a
		// rule is evaluated at the same moments as in a run over weeks.
		now := at.Truncate(f.step)
		if !in.Start.Before(now) {
			return nil, fmt.Errorf("--incident %s starts at %s, which is after %s, where the period would end (now, at a step): nothing to replay",
				verdict.Clean(f.incident), in.Start.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339))
		}
		f.opts.From = in.Start.Add(-f.opts.MaxLead() - time.Hour).Truncate(f.step)
		f.incidentEnd, f.incidentDerived = in.EndOr(f.opts.UnknownLen), true
		f.widenIncidentPeriod(now, time.Hour)
		return incs, nil
	}
	if in.Start.Before(f.opts.From) || !in.Start.Before(f.opts.To) {
		return nil, fmt.Errorf("--incident %s starts at %s, outside the period %s → %s: move the period, or leave --from, --to and --since out and it is the incident's",
			verdict.Clean(f.incident), in.Start.UTC().Format(time.RFC3339), f.opts.From.UTC().Format(time.RFC3339), f.opts.To.UTC().Format(time.RFC3339))
	}
	return incs, nil
}

// widenIncidentPeriod ends a period of the incident's own pad after its
// end, up to a whole step, and no later than now (a step's start).
func (f *verdictFlags) widenIncidentPeriod(now time.Time, pad time.Duration) {
	f.opts.To = verdict.IncidentTo(f.incidentEnd, pad, f.step, now)
}

// incidentPad is verdict.IncidentPad: how long after an incident's end its
// period goes on.
func incidentPad(step time.Duration, sets ...[]rules.Rule) time.Duration {
	return verdict.IncidentPad(step, sets...)
}

// showIncident writes the verdict on the one incident, as text or JSON:
// before and after a change when cmp is, else rep's.
func (f *verdictFlags) showIncident(w io.Writer, rep *verdict.Report, cmp *verdict.Comparison, loc *time.Location) error {
	if cmp != nil {
		v, ok := verdict.ViewIncidentChange(cmp, f.incident, f.incidentStart)
		if !ok {
			return errors.New("--incident " + verdict.Clean(f.incident) + ": not among the incidents judged")
		}
		if f.json {
			return verdict.JSON(w, v)
		}
		return v.Text(w, loc)
	}
	v, ok := verdict.ViewIncident(rep, f.incident, f.incidentStart)
	if !ok {
		return errors.New("--incident " + verdict.Clean(f.incident) + ": not among the incidents judged")
	}
	if f.json {
		return verdict.JSON(w, v)
	}
	return v.Text(w, loc)
}

// incidentLost reports whether the change loses the incident --incident
// shows, as --fail-missed holds it: by its id and start, not another
// incident of the same hours.
func (f *verdictFlags) incidentLost(cmp *verdict.Comparison) bool {
	return slices.ContainsFunc(cmp.Missed, func(m verdict.IncidentChange) bool {
		return m.ID == f.incident && m.Start.Equal(f.incidentStart) && !m.Candidate
	})
}
