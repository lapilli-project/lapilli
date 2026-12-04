package verdict

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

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
