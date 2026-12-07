package verdict

import (
	"fmt"
	"io"
)

// GrafanaErrors is how many evaluations of a Grafana rule ended in
// Grafana's own Error in the replay, and why the first did.
type GrafanaErrors struct {
	Count int    `json:"count"`
	Why   string `json:"why"`
}

// Text says it, in English.
func (e GrafanaErrors) Text() string { return e.textIn(english) }

// textIn is Text said by say.
func (e GrafanaErrors) textIn(say Say) string {
	if e.Count == 1 {
		return say("Grafana's evaluation errs at 1 evaluation: %s", e.Why)
	}
	return say("Grafana's evaluation errs at %d evaluations: %s", e.Count, e.Why)
}

// grafanaErrs writes the rules replayed whose evaluation Grafana ends in
// an Error at times, and why: what their execErrState did there.
func grafanaErrs(w io.Writer, say Say, rs []RuleResult) {
	said := false
	for _, rr := range rs {
		if rr.GrafanaErrors == nil || rr.Unsupported != "" {
			continue
		}
		if !said {
			fmt.Fprintln(w, "\n"+say("Grafana rules whose evaluation errs, replayed as their execErrState says:"))
			said = true
		}
		fmt.Fprintf(w, "  %s: %s\n", Clean(rr.Rule), Clean(rr.GrafanaErrors.textIn(say)))
	}
}

// onSteps writes the rules replayed whose reduces over one kind's range
// queries went past the bound on Grafana's points, and were worked out on
// the replay's steps: what they say is of those, not of Grafana's points.
func onSteps(w io.Writer, say Say, rs []RuleResult) {
	said := false
	for _, rr := range rs {
		if rr.OnSteps == "" || rr.Unsupported != "" {
			continue
		}
		if !said {
			fmt.Fprintln(w, "\n"+say("Grafana rules worked out on the replay's steps, not on Grafana's points:"))
			said = true
		}
		fmt.Fprintf(w, "  %s: %s\n", Clean(rr.Rule), Clean(rr.OnSteps))
	}
}
