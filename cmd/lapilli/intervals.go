package main

import "fmt"

// validIntervals refuses --intervals with what prints no precision to give
// a range: a sweep, one incident, a table of firings, metrics and what
// sends them, and the checks.
func (f *verdictFlags) validIntervals() error {
	if !f.intervals {
		return nil
	}
	for _, no := range []struct {
		on   bool
		flag string
	}{{f.sweep != "", "--sweep"}, {f.incident != "", "--incident"}, {f.csv, "--csv"}, {f.metrics, "--metrics"}, {f.push != "", "--push"},
		{f.slackFile != "", "--slack-webhook-file"}, {f.checkReplay, "--check-replay"}, {f.checkContent, "--check-content"}} {
		if no.on {
			return fmt.Errorf("--intervals gives the precision in a report its range: it doesn't go with %s, which shows no precision", no.flag)
		}
	}
	return nil
}
