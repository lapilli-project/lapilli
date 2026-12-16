package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// verdict, with rules given as versions and --check-grafana naming a Grafana
// that says it is 13.4.0, replays a threshold edited between them as one
// alert carried across; one that says 13.3.2, or nothing, as two. The
// command's own run reads the version.
func TestVerdictRunTakesTheGrafanasFingerprint(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return everyStepAtOne{}, nil }
	now = func() time.Time { return t0 }
	file := func(threshold string) string {
		return strings.Replace(strings.Replace(gErrorsRule, "for: 0s", "for: 2m", 1), "params: [5]", "params: ["+threshold+"]", 1)
	}
	first, second := write(t, "a.yaml", file("0")), write(t, "b.yaml", file("0.5"))
	for _, c := range []struct {
		what, settings, want string
	}{
		{"13.4", `{"buildInfo":{"version":"13.4.0"},"unifiedAlerting":{"alertStateHistoryBackend":"annotations"}}`, "1 only in the replay"},
		{"13.3", `{"buildInfo":{"version":"13.3.2"},"unifiedAlerting":{"alertStateHistoryBackend":"annotations"}}`, "2 only in the replay"},
		{"no version", `{"unifiedAlerting":{"alertStateHistoryBackend":"annotations"}}`, "2 only in the replay"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/frontend/settings":
				io.WriteString(w, c.settings)
			case "/api/annotations":
				// A change from before the period, of a rule not given: the
				// history reaches back that far.
				io.WriteString(w, fmt.Sprintf(`[{"id":1,"alertName":"Old","prevState":"Normal","newState":"Alerting","time":%d,"tags":["alertname:Old","grafana_folder:Ops"]}]`,
					t0.Add(-7*24*time.Hour-2*time.Hour).UnixMilli()))
			default:
				http.NotFound(w, r)
			}
		}))
		var stdout, stderr bytes.Buffer
		code := run([]string{"verdict", "--rules", first, "--rules", second + "@" + t0.Add(-24*time.Hour).Format(time.RFC3339), "--prometheus", "http://x",
			"--check-replay", "--check-grafana", srv.URL, "--tz", "UTC"}, &stdout, &stderr)
		srv.Close()
		if code != 0 || !strings.Contains(stdout.String(), c.want) {
			t.Errorf("%s: exit %d, no %q in:\n%s\n%s", c.what, code, c.want, stdout.String(), stderr.String())
		}
	}
}
