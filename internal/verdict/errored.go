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
func (e GrafanaErrors) Text() string {
	n := "1 evaluation"
	if e.Count != 1 {
		n = fmt.Sprintf("%d evaluations", e.Count)
	}
	return fmt.Sprintf("Grafana's evaluation errs at %s: %s", n, e.Why)
}

// grafanaErrs writes the rules replayed whose evaluation Grafana ends in
// an Error at times, and why: what their execErrState did there.
func grafanaErrs(w io.Writer, rs []RuleResult) {
	said := false
	for _, rr := range rs {
		if rr.GrafanaErrors == nil || rr.Unsupported != "" {
			continue
		}
		if !said {
			fmt.Fprintf(w, "\nGrafana rules whose evaluation errs, replayed as their execErrState says:\n")
			said = true
		}
		fmt.Fprintf(w, "  %s: %s\n", Clean(rr.Rule), Clean(rr.GrafanaErrors.Text()))
	}
}

// onSteps writes the rules replayed whose reduces over one kind's range
// queries went past the bound on Grafana's points, and were worked out on
// the replay's steps: what they say is of those, not of Grafana's points.
func onSteps(w io.Writer, rs []RuleResult) {
	said := false
	for _, rr := range rs {
		if rr.OnSteps == "" || rr.Unsupported != "" {
			continue
		}
		if !said {
			fmt.Fprintf(w, "\nGrafana rules worked out on the replay's steps, not on Grafana's points:\n")
			said = true
		}
		fmt.Fprintf(w, "  %s: %s\n", Clean(rr.Rule), Clean(rr.OnSteps))
	}
}
