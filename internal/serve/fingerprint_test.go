package serve

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
)

// alwaysOne answers every query with one series at 1, at every step.
type alwaysOne struct{}

func (alwaysOne) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s := prom.Series{Labels: map[string]string{"service": "shop"}}
	for t := start; !t.After(end); t = t.Add(step) {
		s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
	}
	return []prom.Series{s}, nil
}

const fingerprintRule = `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: Shop
    interval: 10s
    rules:
      - uid: slow
        title: Shop slow
        condition: C
        for: 30s
        noDataState: OK
        execErrState: OK
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: "up"}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: last}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [%s]}}]}}
`

// The fingerprint a replay compares versions of a Grafana rule by is of
// the Grafana as it is now, for every version it replays, the stored
// ones too: where the Grafana says 13.4 or later, a new threshold carries
// the rule's alert across; says 13.3 or nothing, it starts it afresh.
func TestServeReplaysVersionsByTheGrafanasFingerprint(t *testing.T) {
	for _, c := range []struct {
		what, settings string
		carried        bool
	}{
		{"13.4", `{"buildInfo":{"version":"13.4.0"}}`, true},
		{"13.3", `{"buildInfo":{"version":"13.3.2"}}`, false},
		{"unknown", ``, false},
	} {
		t.Run(c.what, func(t *testing.T) {
			var threshold atomic.Value
			var settingsAsked atomic.Int64
			threshold.Store("0")
			grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/provisioning/alert-rules/export":
					fmt.Fprintf(w, fingerprintRule, threshold.Load())
				case "/api/frontend/settings":
					settingsAsked.Add(1)
					if c.settings == "" {
						http.NotFound(w, r)
						return
					}
					fmt.Fprint(w, c.settings)
				default:
					http.NotFound(w, r)
				}
			}))
			defer grafana.Close()
			s, _ := serverWith(t, alwaysOne{}, func(cfg *Config) {
				cfg.RulesPath, cfg.Grafana, cfg.Loaded = "", grafana.URL, false
				cfg.Incidents, cfg.Impact = "", ""
			})
			ctx := context.Background()
			t0 := time.Date(2026, 11, 3, 11, 0, 0, 0, time.UTC)
			s.now = func() time.Time { return t0 }
			raw := ""
			if err := s.look(ctx, &raw); err != nil {
				t.Fatal(err)
			}
			// The threshold is edited five minutes in.
			threshold.Store("0.5")
			s.now = func() time.Time { return t0.Add(5 * time.Minute) }
			if err := s.look(ctx, &raw); err != nil {
				t.Fatal(err)
			}
			to := t0.Add(10 * time.Minute)
			// A replay or a page that reads the ledger never asks the
			// Grafana its version: it is read where the rules are.
			asked := settingsAsked.Load()
			vs, err := s.versions(ctx, t0, to)
			s.versions(ctx, t0, to)
			if n := settingsAsked.Load() - asked; n != 0 {
				t.Errorf("the Grafana was asked its version %d times by a replay", n)
			}
			if err != nil || len(vs) != 2 {
				t.Fatalf("%d versions, %v", len(vs), err)
			}
			var rv []replay.Version
			for _, v := range vs {
				rv = append(rv, replay.Version{From: v.Since, Rules: v.Rules})
			}
			if rv[0].From.After(t0) {
				rv[0].From = t0
			}
			_, fs := replay.Run(ctx, alwaysOne{}, rv, t0, to, 10*time.Second, 1)
			// Carried across, the alert is one firing, on since the first
			// evaluation's for; started afresh, the edit ends it and it
			// is pending again for 30s.
			if got := len(fs); (got == 1) != c.carried {
				t.Errorf("%d firings: %+v, carried %v wanted", got, fs, c.carried)
			}
		})
	}
}
