package rules

import (
	"testing"
	"time"

	"lapilli.dev/internal/nrql"
)

func TestKeepSettable(t *testing.T) {
	azure := func(rc string) Rule {
		rs, err := Parse([]byte(`{"type": "Microsoft.AlertsManagement/prometheusRuleGroups", "name": "g",
  "properties": {"clusterName": "aks-1", "rules": [{"alert": "Errors", "expression": "errors > 5",
    "resolveConfiguration": ` + rc + `}]}}`))
		if err != nil || len(rs) != 1 {
			t.Fatalf("%+v %v", rs, err)
		}
		return rs[0]
	}
	prom, err := Parse([]byte("groups:\n- name: g\n  rules:\n  - alert: Down\n    expr: up == 0\n    keep_firing_for: 5m\n"))
	if err != nil || len(prom) != 1 {
		t.Fatalf("%+v %v", prom, err)
	}
	for name, c := range map[string]struct {
		r    Rule
		want bool
	}{
		"a Prometheus rule":     {prom[0], true},
		"an Azure rule":         {azure(`{"autoResolved": true, "timeToResolve": "PT10M"}`), true},
		"an Azure rule by hand": {azure(`{"autoResolved": false}`), false},
		"a Grafana rule":        {Rule{Name: "G", Graph: &Graph{}}, true},
		"an Amazon alarm":       {Rule{Name: "A", Expr: "x", Cloud: "cloudwatch", KeepFiringFor: time.Minute}, true},
		"a Loki ruler's rule":   {Rule{Name: "L", Expr: "x", Logs: LokiRuler}, false},
		"a Loki rule file's":    {Rule{Name: "L", Expr: "x", Logs: LokiRuler, LokiFile: true}, false},
		"a Grafana Loki rule":   {Rule{Name: "L", Graph: &Graph{}, Logs: "uid"}, true},
		"a Datadog monitor":     {Rule{Name: "D", Cloud: CloudDatadog, Monitor: &Monitor{}}, false},
		"a New Relic condition": {Rule{Name: "N", Cloud: CloudNewRelic, NRQL: &nrql.Condition{}}, false},
		"a Google Cloud policy": {Rule{Name: "G", Expr: "x", Cloud: "google", KeepFiringFor: time.Minute}, false},
		"an unsupported rule":   {Rule{Name: "U", Expr: "x", Unsupported: NoQuery}, false},
	} {
		if got := c.r.KeepSettable(); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
