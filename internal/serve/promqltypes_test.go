package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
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

// forkFile is a Grafana provisioning file of two rules on a data source of a
// type.
func forkFile(kind string) string {
	rule := func(uid, title string) string {
		return `      - uid: ` + uid + `
        title: ` + title + `
        condition: B
        for: 5m
        data:
          - refId: A
            relativeTimeRange: {from: 600, to: 0}
            datasourceUid: pm
            model: {datasource: {type: ` + kind + `, uid: pm}, expr: errors, instant: true, refId: A}
          - refId: B
            datasourceUid: __expr__
            model: {type: threshold, expression: A, refId: B, conditions: [{evaluator: {type: gt, params: [1]}}]}
`
	}
	return `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: prod
    interval: 1m
    rules:
` + rule("abc", "Errors") + rule("def", "Slow")
}

// A version of the rules' history is read with the types named, as the rules
// in effect are: one that changes no rule is no version, and has no hours
// replayed again.
func TestFollowPromQLTypes(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	for _, kind := range []string{"prometheus", "example-promql-datasource"} {
		hist := t.TempDir()
		add := func(at time.Time, more string) {
			v := filepath.Join(hist, at.Format("20060102T150405Z"))
			if err := os.MkdirAll(v, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(v, "rules.yaml"), []byte(forkFile(kind)+more), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		add(now.Add(-90*time.Hour), "")
		s, _ := server(t, func(c *Config) {
			c.RulesPath, c.RulesHistory, c.RulesSelect = "", hist, rules.Selector{}
			c.GrafanaPromQLTypes = []string{"example-promql-datasource"}
		})
		if err := s.history(ctx); err != nil {
			t.Fatal(err)
		}
		raw := ""
		for _, more := range []string{"", "# a comment\n"} {
			if more != "" {
				add(now.Add(-35*time.Hour), more)
			}
			if err := s.look(ctx, &raw); err != nil {
				t.Fatal(err)
			}
			vs, err := s.l.Versions(ctx, time.Unix(0, 0), now, false)
			if err != nil || len(vs) != 1 {
				t.Errorf("%s, %q: %d versions, want 1: %v", kind, more, len(vs), err)
			}
		}
	}
}

// A Grafana rule kept in a file, on a type named, is changed and deleted by
// a pull request, as one on prometheus is.
func TestFilePromQLTypes(t *testing.T) {
	parallel(t)
	for _, kind := range []string{"prometheus", "example-promql-datasource"} {
		file := filepath.Join(t.TempDir(), "rules.yaml")
		if err := os.WriteFile(file, []byte(forkFile(kind)), 0o644); err != nil {
			t.Fatal(err)
		}
		s, _ := server(t, func(c *Config) {
			c.RulesPath, c.RulesSelect = file, rules.Selector{}
			c.GrafanaPromQLTypes = []string{"example-promql-datasource"}
		})
		rs, docs, err := s.readRules(context.Background())
		if err != nil || len(rs) != 2 || rs[0].Unsupported != "" {
			t.Fatalf("%s: %v %+v", kind, err, rs)
		}
		r, d, long := rs[0], docs[0], 15*time.Minute
		want := r
		want.For = long
		for _, gone := range []bool{false, true} {
			e := rules.Edit{Group: r.Group, Name: r.Name, UID: r.UID, For: &long}
			if gone {
				e.For, e.Delete = nil, true
			}
			out, err := rules.EditDoc(d.Data, e)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := readsAsBy(s.parserOf(d.Logs), d.Data, out, r, want, gone); !ok {
				t.Errorf("%s, deleted %v: the change doesn't read back", kind, gone)
			}
		}
	}
}
