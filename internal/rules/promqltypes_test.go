package rules

import (
	"maps"
	"strings"
	"testing"
	"time"
)

const forkGrafana = `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: prod
    interval: 1m
    rules:
      - uid: fork
        title: Errors
        condition: B
        data:
          - refId: A
            datasourceUid: pm
            model: {datasource: {type: example-promql-datasource, uid: pm}, expr: 'rate(errors[$__rate_interval])'}
          - refId: B
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [1]}}]}
`

// A rule on a data source type lapilli doesn't know is left out, saying how
// to take it, unless the type is named (--grafana-promql-types): then it is
// read as one on prometheus is.
func TestPromQLTypes(t *testing.T) {
	const fork = "example-promql-datasource"
	read := func(p Replaying, file string) Rule {
		t.Helper()
		rs, err := Parse([]byte(file))
		if err != nil {
			t.Fatal(err)
		}
		p.Apply(rs)
		return rs[0]
	}
	want := "its condition reads a " + fork + " data source: only PromQL and LogQL are replayed (if its queries are PromQL, --grafana-promql-types " + fork + ")"
	if got := read(Replaying{}, forkGrafana).Unsupported; got != want {
		t.Errorf("without: %q", got)
	}
	prometheus := read(Replaying{}, strings.ReplaceAll(forkGrafana, fork, "prometheus"))
	for name, p := range map[string]Replaying{
		"the model's type": {PromQLTypes: []string{fork}},
		"Grafana's type":   {PromQLTypes: []string{fork}, Kinds: map[string]string{"pm": fork}},
	} {
		r := read(p, forkGrafana)
		if r.Unsupported != "" || r.Logs != "" || !maps.Equal(r.Graph.Queries, prometheus.Graph.Queries) {
			t.Errorf("%s: %q %q %v", name, r.Unsupported, r.Logs, r.Graph)
		}
	}
	// Its data source's own scrape interval is put in, as prometheus's is.
	r := read(Replaying{PromQLTypes: []string{fork}, DataSources: DataSources{"pm": time.Minute}}, forkGrafana)
	if r.Unsupported != "" || r.Graph.Queries["A"] != "rate(errors[4m0s])" {
		t.Errorf("scrape: %q %v", r.Unsupported, r.Graph)
	}
	// Beside Loki, as prometheus beside Loki.
	beside := strings.Replace(forkGrafana, `          - refId: B
            datasourceUid: __expr__
            model: {type: threshold, expression: A,`, `          - refId: C
            datasourceUid: lk
            model: {datasource: {type: loki, uid: lk}, expr: 'sum(count_over_time({app="shop"}[5m]))'}
          - refId: B
            datasourceUid: __expr__
            model: {type: math, expression: '$A + $C > 1'}
          - refId: D
            datasourceUid: __expr__
            model: {type: threshold, expression: B,`, 1)
	beside = strings.Replace(beside, "condition: B", "condition: D", 1)
	a, b := read(Replaying{PromQLTypes: []string{fork}}, beside), read(Replaying{}, strings.ReplaceAll(beside, fork, "prometheus"))
	if a.Unsupported != "" || !a.Graph.Together || !b.Graph.Together || !maps.Equal(a.Graph.Queries, b.Graph.Queries) || a.Logs != b.Logs {
		t.Errorf("beside Loki: %q %+v", a.Unsupported, a.Graph)
	}
	// A Loki condition with such a query beside it, which it doesn't read,
	// is a rule on Prometheus too, as with prometheus's, though it was read
	// as Loki's alone first.
	outside := strings.Replace(forkGrafana, "type: example-promql-datasource, uid: pm}, expr: 'rate(errors[$__rate_interval])'",
		"type: loki, uid: pm}, expr: 'sum(count_over_time({app=\"shop\"}[5m]))'", 1)
	outside = strings.Replace(outside, `          - refId: B
`, `          - refId: C
            datasourceUid: other
            model: {datasource: {type: example-promql-datasource, uid: other}, expr: 'up'}
          - refId: B
`, 1)
	if r := read(Replaying{}, outside); r.Unsupported != "" || r.Logs != "pm" {
		t.Fatalf("outside, without: %q %+v", r.Unsupported, r.Graph)
	}
	if r := read(Replaying{PromQLTypes: []string{fork}}, outside); r.Unsupported != "" || r.Logs != "" || !r.Graph.Together || r.Graph.Other["C"] != "" {
		t.Errorf("outside: %q %q %+v", r.Unsupported, r.Logs, r.Graph)
	}
}

func TestCheckPromQLType(t *testing.T) {
	for _, ok := range []string{"example-promql-datasource", "prometheus", "my_plugin.v2", strings.Repeat("a", 100)} {
		if err := CheckPromQLType(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for bad, says := range map[string]string{
		"": "plugin's id", "Prometheus": "plugin's id", "a b": "plugin's id", strings.Repeat("a", 101): "plugin's id",
		"loki": "LogQL", "elasticsearch": "searched", "grafana-opensearch-datasource": "searched",
		"grafana": "no data source", "__expr__": "no data source", "__ml__": "no data source", "-100": "no data source",
	} {
		if err := CheckPromQLType(bad); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, kind := range []string{"mysql", "loki", "elasticsearch", "cloudwatch"} {
		if got := howToTake(kind); got != "" {
			t.Errorf("%s: %q", kind, got)
		}
	}
}
