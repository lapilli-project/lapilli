package verdict

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
)

// A Grafana rule whose replay was in Grafana's Error says how often and why,
// in text and in JSON, and a redacted report keeps how often and not why.
func TestGrafanaErrorsSaid(t *testing.T) {
	rs := []rules.Rule{
		{Name: "Quotient", Graph: &rules.Graph{}, Errored: &rules.Errored{Count: 37, Why: `its condition gives two results labelled {pod="a"}`}},
		{Name: "Calm", Graph: &rules.Graph{}},
	}
	rep := Judge(rs, nil, nil, Options{})
	var text bytes.Buffer
	if err := Text(&text, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	want := `Quotient: Grafana's evaluation errs at 37 evaluations: its condition gives two results labelled {pod="a"}`
	if !strings.Contains(text.String(), want) || strings.Contains(text.String(), "Calm: Grafana's") {
		t.Errorf("text lacks %q:\n%s", want, text.String())
	}
	j, err := json.Marshal(rep)
	if err != nil || !strings.Contains(string(j), `"grafana_errors":{"count":37,"why":"its condition gives two results labelled {pod=\"a\"}"}`) {
		t.Errorf("json: %v %s", err, j)
	}
	one := GrafanaErrors{Count: 1, Why: "x"}
	if one.Text() != "Grafana's evaluation errs at 1 evaluation: x" {
		t.Errorf("%q", one.Text())
	}
}

// A Grafana rule whose reduces over one kind's range queries were worked out
// on the replay's steps, past the bound on Grafana's points, says so beside
// the rule: in a report's text and JSON, and in a check of the replay.
func TestOnStepsSaid(t *testing.T) {
	rs := []rules.Rule{
		{Name: "Many", Graph: &rules.Graph{}, OnSteps: rules.OnStepsBound},
		{Name: "Few", Graph: &rules.Graph{}},
	}
	rep := Judge(rs, nil, nil, Options{})
	var text bytes.Buffer
	if err := Text(&text, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "worked out on the replay's steps, not on Grafana's points:\n  Many: Grafana's points passed the bound") || strings.Contains(text.String(), "Few: Grafana's points") {
		t.Errorf("text lacks it:\n%s", text.String())
	}
	if j, err := json.Marshal(rep); err != nil || !strings.Contains(string(j), `"on_steps":"Grafana's points passed the bound`) || strings.Count(string(j), `"on_steps"`) != 1 {
		t.Errorf("json: %v %s", err, j)
	}
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	c := CheckReplay(context.Background(), rs, nil, nil, from, from.Add(time.Hour), time.Minute)
	var out bytes.Buffer
	CheckText(&out, c, time.UTC)
	c2 := CheckReplay(context.Background(), rs, []firing.Firing{{Rule: "Many", Start: from.Add(time.Minute)}}, nil, from, from.Add(time.Hour), time.Minute)
	CheckText(&out, c2, time.UTC)
	if !strings.Contains(out.String(), "on Grafana's points, in 1 rule:\n  Many: Grafana's points passed the bound") || strings.Contains(out.String(), "Few: Grafana's points") {
		t.Errorf("check:\n%s", out.String())
	}
}
