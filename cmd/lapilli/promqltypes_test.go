package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// lapilli verdict replays a Grafana rule on a data source type it doesn't
// know only when --grafana-promql-types names it, and refuses a type that is
// read another way.
func TestVerdictPromQLTypes(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return errorsHistory{}, nil }
	now = func() time.Time { return t0 }
	const fork = "example-promql-datasource"
	rules := write(t, "rules.yaml", strings.Replace(gErrorsRule, "model: {refId: A, expr: errors,",
		"model: {refId: A, datasource: {type: "+fork+"}, expr: errors,", 1))
	incidents := write(t, "incidents.yaml", "incidents: []\n")
	args := []string{"verdict", "--rules", rules, "--prometheus", "http://p", "--incidents", incidents, "--tz", "UTC", "--json"}
	for _, c := range []struct {
		flags    []string
		replayed bool
	}{
		{nil, false},
		{[]string{"--grafana-promql-types", "other-datasource"}, false},
		{[]string{"--grafana-promql-types", "other-datasource," + fork}, true},
		{[]string{"--grafana-promql-types=" + fork, "--grafana-promql-types=other-datasource"}, true},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append(args, c.flags...), &stdout, &stderr)
		var rep struct {
			Rules []struct {
				Rule, Unsupported string
				Firings           int
				Replayed          bool
			} `json:"rules"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("%v: exit %d: %v: %s", c.flags, code, err, stderr.String())
		}
		if len(rep.Rules) != 1 || rep.Rules[0].Replayed != c.replayed || (rep.Rules[0].Firings == 1) != c.replayed {
			t.Errorf("%v: %+v", c.flags, rep.Rules)
			continue
		}
		if !c.replayed && !strings.Contains(rep.Rules[0].Unsupported, "a "+fork+" data source: only PromQL and LogQL are replayed") {
			t.Errorf("%v: %q", c.flags, rep.Rules[0].Unsupported)
		}
	}
	for value, says := range map[string]string{
		"loki": "LogQL", "elasticsearch": "searched", "grafana-opensearch-datasource": "searched", "grafana": "no data source",
		"__expr__": "no data source", "__ml__": "no data source", "-100": "no data source", "Prom QL": "plugin's id",
		" , ": "comma-separated", fork + ",loki": "LogQL",
	} {
		var stdout, stderr bytes.Buffer
		if code := run(append(args, "--grafana-promql-types="+value), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), says) {
			t.Errorf("%q: exit %d: %s", value, code, stderr.String())
		}
	}
}
