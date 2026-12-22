package serve

import (
	"context"
	"testing"

	"lapilli.dev/internal/ledger"
)

// A Grafana rule on a data source type lapilli doesn't know is replayed by
// serve's runs when the type is named (--grafana-promql-types), and a change
// to it is backtested and written through Grafana's API.
func TestServePromQLTypes(t *testing.T) {
	parallel(t)
	const fork = "example-promql-datasource"
	for _, named := range []bool{false, true} {
		ctx := context.Background()
		rs := grafanaRules()
		for _, r := range rs {
			model := r["data"].([]any)[0].(map[string]any)["model"].(map[string]any)
			model["datasource"] = map[string]any{"type": fork, "uid": "prom"}
		}
		g := &grafanaStandIn{t: t, rules: rs, provenance: map[string]string{}}
		s := grafanaServerWith(t, g, func(c *Config) {
			if named {
				c.GrafanaPromQLTypes = []string{fork}
			}
		})
		latest, ok, err := s.l.Latest(ctx)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		vs, err := s.parse(ctx, latest)
		if err != nil || len(vs) != 2 {
			t.Fatalf("%v %+v", err, vs)
		}
		for _, r := range vs {
			if (r.Unsupported == "") != named {
				t.Errorf("named %v: %s: %q", named, r.Name, r.Unsupported)
			}
		}
		if !named {
			continue
		}
		h := s.Handler()
		id := proposeFor(t, h, "15m")
		if p := state(t, s, id); p.Path != ledger.PathGrafana || proposalEvidence(p).Backtest == nil {
			t.Fatalf("the proposal: %+v", p)
		}
		approve(t, h, id, ana)
		s.jobs(ctx, false)
		if p := state(t, s, id); p.State != ledger.StateApplied || g.rules["abc"]["for"] != "15m" {
			t.Errorf("applied: %+v, Grafana has %v", p, g.rules["abc"]["for"])
		}
	}
}
