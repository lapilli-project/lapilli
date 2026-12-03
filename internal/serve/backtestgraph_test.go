package serve

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/verdict"
)

// A catch made through the service graph says so in what a pull request's
// backtest is given back, in the comment and in the report, and not by which
// services: nor does the report give the labels, linked alerts, signal or
// title of an incident that fail_missed found lost to the graph, whatever
// the entry says of titles.
func TestBacktestResultNamesNoServiceOfTheGraph(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	t0 := time.Date(2026, 11, 2, 6, 0, 0, 0, time.UTC)
	in := incident.Incident{ID: "INC-1", Title: "payroll-secret-title", Start: t0, End: t0.Add(30 * time.Minute),
		Labels: incident.Labels{"service": {"payroll-db"}}, Signal: "payroll-signal",
		Alerts: []incident.Alert{{Rule: "PayrollAlert", Labels: map[string]string{"team": "payroll-team"}}}}
	dep := []string{"checkout", "payroll-db"}
	rep := func(cs ...verdict.Catch) *verdict.Report {
		return &verdict.Report{From: t0.Add(-time.Hour), To: t0.Add(time.Hour), Incidents: []verdict.IncidentResult{{Incident: in, CaughtBy: cs}}, Settings: &verdict.Settings{}}
	}
	for _, titles := range []bool{false, true} {
		cmp := verdict.Compare(rep(verdict.Catch{Rule: "Errors"}), rep(verdict.Catch{Rule: "Latency", Dependency: dep}), []string{"Errors", "Latency"}, 0)
		pr := &prepared{loc: time.UTC, failMissed: true, reasons: map[string]bool{}}
		out, why := s.backtestResult(context.Background(), cmp, pr, nil, verdict.Options{}, titles)
		if why != "" {
			t.Fatal(why)
		}
		var got struct {
			Markdown string          `json:"markdown"`
			Report   json.RawMessage `json:"report"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got.Markdown, "INC-1") || !strings.Contains(string(got.Report), "missed_by_dependency") {
			t.Fatalf("no graph catch held as missed:\n%s\n%s", got.Markdown, got.Report)
		}
		if !strings.Contains(string(got.Report), verdict.ThroughGraph) {
			t.Errorf("the report doesn't say a catch was through the graph: %s", got.Report)
		}
		everything := got.Markdown + string(got.Report)
		for _, secret := range []string{"checkout", "payroll-db", "payroll-signal", "PayrollAlert", "payroll-team"} {
			if strings.Contains(everything, secret) {
				t.Errorf("titles %v: %q is given back:\n%s\n%s", titles, secret, got.Markdown, got.Report)
			}
		}
		if has := strings.Contains(everything, "payroll-secret-title"); has != titles {
			t.Errorf("titles %v: the title is given back: %v", titles, has)
		}
	}
}
