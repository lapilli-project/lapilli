package verdict

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// --severity-labels: the severity shown, counted and kept under --redact
// is read from the labels named.
func TestSeverityLabels(t *testing.T) {
	judge := func(value string, names []string) *Report {
		known := []rules.Rule{{Name: "CheckoutErrors", Labels: map[string]string{"priority": value}}}
		fs := []firing.Firing{{Rule: "CheckoutErrors", Labels: map[string]string{"priority": value, "tier": "payments"}, Start: t0.Add(time.Hour), End: t0.Add(2 * time.Hour)}}
		incs := []incident.Incident{{ID: "INC-1", Start: t0.Add(time.Hour), Labels: incident.Labels{"priority": {value}, "tier": {"payments"}}}}
		o := opts()
		o.SeverityLabels = names
		return Judge(known, fs, incs, o)
	}
	named := []string{"priority"}
	if got := judge("P1", nil).Rules[0].Severity; got != "" {
		t.Errorf("by default: %q", got)
	}
	r := judge("P1", named)
	if got := r.Rules[0].Severity; got != "P1" {
		t.Errorf("rule's: %q", got)
	}
	if !slices.Equal(r.Settings.SeverityLabels, named) || judge("P1", nil).Settings.SeverityLabels != nil {
		t.Errorf("settings: %v", r.Settings.SeverityLabels)
	}
	// Of firings alone, with no rules read.
	o := opts()
	o.SeverityLabels = named
	if got := Judge(nil, []firing.Firing{{Rule: "CheckoutErrors", Labels: map[string]string{"priority": "P2"}, Start: t0.Add(time.Hour), End: t0.Add(2 * time.Hour)}}, nil, o).Rules[0].Severity; got != "P2" {
		t.Errorf("a firing's: %q", got)
	}

	// Counted by each side's own labels, a side with no settings by
	// severity.
	before, after := judge("P1", nil), judge("P2", named)
	before.Settings = nil
	before.Firings[0].Labels = map[string]string{"severity": "page"}
	got := severityCounts(before, after)
	if len(got) != 2 || got[0] != (severityCount{"P2", 0, 1}) || got[1] != (severityCount{"page", 1, 0}) {
		t.Errorf("counts: %+v", got)
	}

	// With --redact, the named labels' values stay, on both sides, though
	// only one side's settings name them; the rest are aliased.
	before, after = judge("P1", nil), judge("P1", named)
	c := NewRedactor(nil).Comparison(&Comparison{Before: before, After: after})
	for side, rep := range map[string]*Report{"before": c.Before, "after": c.After} {
		f := rep.Firings[0]
		if f.Labels["priority"] != "P1" || f.Labels["tier"] == "payments" || rep.Rules[0].Severity != before.Rules[0].Severity && side == "before" {
			t.Errorf("%s: %v", side, f.Labels)
		}
		if in := rep.Incidents[0].Labels; !slices.Equal(in["priority"], []string{"P1"}) || slices.Contains(in["tier"], "payments") {
			t.Errorf("%s, the incident's: %v", side, in)
		}
	}
	red := NewRedactor(nil).Report(judge("P1", nil))
	if got := red.Firings[0].Labels["priority"]; got == "P1" {
		t.Errorf("a label not named stayed: %q", got)
	}
	var b bytes.Buffer
	if err := JSON(&b, c.After); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"severity_labels"`) {
		t.Errorf("no severity_labels:\n%s", b.String())
	}
}
