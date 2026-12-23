package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// --severity-order: the rule's page, the lists and the API's report call a
// rule spare for one of a louder severity by that order alone.
func TestSeverityOrderSpare(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name  string
		order []string
		spare bool
	}{
		{"not given", nil, false},
		{"given", []string{"page", "ticket"}, true},
		{"the other way", []string{"ticket", "page"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			s, rules := server(t, func(cfg *Config) {
				cfg.Backfill = 28 * 24 * time.Hour
				cfg.Options.NoisyFirings = 1000
				cfg.Options.SeverityOrder = c.order
			})
			os.WriteFile(filepath.Join(rules, "more.yaml"), []byte("groups:\n  - name: more\n    rules:\n      - {alert: Errors2, expr: errors > 1, for: 2m, labels: {severity: ticket}}\n"), 0o644)
			ctx := context.Background()
			raw := ""
			if err := s.look(ctx, &raw); err != nil {
				t.Fatal(err)
			}
			s.jobs(ctx, true)
			h := s.Handler()
			for _, in := range []string{"I-1", "I-2"} {
				if code, body := api(t, h, "PUT", "/api/v1/incidents/"+in, `{"title": "x", "start": "2026-11-02T06:01:00Z", "labels": {"service": ["checkout"]}}`); code != http.StatusOK {
					t.Fatalf("incident: %d %s", code, body)
				}
			}
			spared, err := s.spareRules(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(spared, "Errors2"); got != c.spare || slices.Contains(spared, "Errors") {
				t.Errorf("spare rules: %v", spared)
			}
			if _, body, _ := get(t, h, "/rules/Errors2"); strings.Contains(body, "at the same severity or above") != c.spare {
				t.Errorf("/rules/Errors2: spare %v not said so", c.spare)
			}
			code, body, _ := get(t, h, "/api/v1/report?from=2026-11-02&to=2026-11-03")
			var rep struct {
				Rules []struct {
					Rule  string
					Spare bool
				} `json:"rules"`
				Settings struct {
					SeverityOrder []string `json:"severity_order"`
				} `json:"settings"`
			}
			if err := json.Unmarshal([]byte(body), &rep); code != 200 || err != nil {
				t.Fatalf("%d %v %s", code, err, body)
			}
			got := map[string]bool{}
			for _, r := range rep.Rules {
				got[r.Rule] = r.Spare
			}
			if got["Errors2"] != c.spare || got["Errors"] || !slices.Equal(rep.Settings.SeverityOrder, c.order) {
				t.Errorf("report: spare %v, order %v", got, rep.Settings.SeverityOrder)
			}
		})
	}
}
