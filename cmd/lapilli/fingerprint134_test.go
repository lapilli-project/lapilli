package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
)

// everyStepAtOne answers every query with one series at 1, at every step.
type everyStepAtOne struct{}

func (everyStepAtOne) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s := prom.Series{Labels: map[string]string{"service": "shop"}}
	for t := start; !t.After(end); t = t.Add(step) {
		s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
	}
	return []prom.Series{s}, nil
}

// Rules given as versions (--rules FILE@TIME) beside a Grafana that says
// it is 13.4 or later (--check-grafana; --grafana is one version, and not given with --rules) are replayed by the
// fingerprint of 13.4: a threshold edited between two versions carries the
// alert across. Says 13.3, or says nothing, they restart it.
func TestVerdictVersionsTakeTheGrafanasFingerprint(t *testing.T) {
	parallel(t)
	file := func(threshold string) string {
		return fmt.Sprintf(`apiVersion: 1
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
`, threshold)
	}
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	os.WriteFile(first, []byte(file("0")), 0o644)
	os.WriteFile(second, []byte(file("0.5")), 0o644)
	t0 := time.Date(2026, 11, 3, 11, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		what, flag, settings string
		carried              bool
	}{
		{"13.4 by --check-grafana", "--check-grafana", `{"buildInfo":{"version":"13.4.0"}}`, true},
		{"13.3", "--check-grafana", `{"buildInfo":{"version":"13.3.2"}}`, false},
		{"unreadable", "--check-grafana", ``, false},
	} {
		grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/frontend/settings" || c.settings == "" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, c.settings)
		}))
		f, err := parseVerdictFlags([]string{"--rules", first, "--rules", second + "@" + t0.Add(5*time.Minute).Format(time.RFC3339),
			"--prometheus", "http://x", "--check-replay", c.flag, grafana.URL})
		if err != nil {
			grafana.Close()
			t.Fatalf("%s: %v", c.what, err)
		}
		f.opts.From, f.opts.To = t0, t0.Add(10*time.Minute)
		vs, err := loadVersions(f)
		if err != nil || len(vs) != 2 {
			grafana.Close()
			t.Fatalf("%s: %d versions, %v", c.what, len(vs), err)
		}
		f.useFingerprint134(context.Background(), vs)
		grafana.Close()
		_, fs := replay.Run(context.Background(), everyStepAtOne{}, vs, t0, t0.Add(10*time.Minute), 10*time.Second, 1)
		if got := len(fs); (got == 1) != c.carried {
			t.Errorf("%s: %d firings, carried across %v wanted: %+v", c.what, got, c.carried, fs)
		}
	}
}
