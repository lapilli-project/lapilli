package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/verdict"
)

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
		{f.markdown, "--markdown", "a report of one incident is read at its retro, as text, or as --json"},
		{f.csv, "--csv", "a table of firings has no place for one incident"},
		{f.metrics, "--metrics", "metrics count a period's rules, not one incident"},
		{f.push != "", "--push", "it sends metrics, which count a period's rules, not one incident"},
		{f.slackFile != "", "--slack-webhook-file", "it sends a period's verdict, not one incident's"},
		{f.draft != "", "--draft-expectations", "expectations hold rules over weeks, and the hours of one incident say nothing of them"},
		{f.expect != "" || f.expectBefore != "" || f.failExpect || f.expectRequired, "--expect, --expect-before, --fail-expectations and --fail-no-expectation", "expectations hold rules over weeks, not one incident"},
		{f.redact, "--redact", "an incident's id and title are what the report is about"},
		{f.sweep != "", "--sweep", "a sweep tries one rule's numbers and \"for\"s over weeks, not the hours of one incident"},
		{f.byWeek, "--by-week", "one incident's hours fall in one week"},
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
// incident and the longest lead and an hour around it, no later than now;
// with one, the incident must start in it. It returns every incident
// read: they are all judged, so a firing about another in the same hours
// isn't black for this one.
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
	if f.from.IsZero() && !f.sinceSet {
		f.opts.From = in.Start.Add(-f.opts.MaxLead() - time.Hour)
		f.opts.To = in.EndOr(f.opts.UnknownLen).Add(time.Hour)
		if now := at.Truncate(f.step); f.opts.To.After(now) {
			f.opts.To = now
		}
		if !f.opts.To.After(f.opts.From) {
			return nil, fmt.Errorf("--incident %s starts at %s, which is after now: nothing to replay", verdict.Clean(f.incident), in.Start.UTC().Format(time.RFC3339))
		}
		return incs, nil
	}
	if in.Start.Before(f.opts.From) || !in.Start.Before(f.opts.To) {
		return nil, fmt.Errorf("--incident %s starts at %s, outside the period %s → %s: move the period, or leave --from, --to and --since out and it is the incident's",
			verdict.Clean(f.incident), in.Start.UTC().Format(time.RFC3339), f.opts.From.UTC().Format(time.RFC3339), f.opts.To.UTC().Format(time.RFC3339))
	}
	return incs, nil
}

// showIncident writes the verdict on the one incident, as text or JSON:
// before and after a change when cmp is, else rep's.
func (f *verdictFlags) showIncident(w io.Writer, rep *verdict.Report, cmp *verdict.Comparison, loc *time.Location) error {
	if cmp != nil {
		v, ok := verdict.ViewIncidentChange(cmp, f.incident)
		if !ok {
			return errors.New("--incident " + verdict.Clean(f.incident) + ": not among the incidents judged")
		}
		if f.json {
			return verdict.JSON(w, v)
		}
		return v.Text(w, loc)
	}
	v, ok := verdict.ViewIncident(rep, f.incident)
	if !ok {
		return errors.New("--incident " + verdict.Clean(f.incident) + ": not among the incidents judged")
	}
	if f.json {
		return verdict.JSON(w, v)
	}
	return v.Text(w, loc)
}
