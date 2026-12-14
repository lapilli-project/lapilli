package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
)

// One run with --datadog, --newrelic, --prometheus and --loki replays a rule
// of each kind, Prometheus's, Loki's, a Grafana file's, a Datadog monitor and
// a New Relic condition, each against its own history; without --prometheus,
// the two vendors' are replayed all the same, and the others listed with why.
func TestEveryKindTogether(t *testing.T) {
	alone(t)
	// (Another test may have left its stand-in history here.)
	newHistory = realHistory
	_, tr, key := nrStand(t)
	d := &ddStand{from: t0.Add(time.Hour), until: t0.Add(2 * time.Hour)}
	now = func() time.Time { return t0.Add(48 * time.Hour) }
	datadogTransport = d
	t.Cleanup(func() { datadogTransport = nil })
	counted := map[string]int64{}
	watched = func(_ *replay.Progress, c *prom.Counts) {
		for _, api := range prom.APIs {
			counted[api] = c.Of(api).Answers["2xx"]
		}
	}
	t.Cleanup(func() { watched = func(*replay.Progress, *prom.Counts) {} })

	// A Prometheus and a Loki that have 9 from 01:00 to 02:00 for the
	// queries of the rules written for them, and nothing else.
	history := func(path string, queries ...string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.ParseForm()
			result := []any{}
			q := r.Form.Get("query")
			for _, has := range queries {
				if r.URL.Path != path || !strings.Contains(q, has) {
					continue
				}
				start, _ := strconv.ParseInt(r.Form.Get("start"), 10, 64)
				end, _ := strconv.ParseInt(r.Form.Get("end"), 10, 64)
				step, _ := strconv.ParseFloat(r.Form.Get("step"), 64)
				var values [][]any
				for at := start; step > 0 && at <= end; at += int64(step) {
					if at >= t0.Add(time.Hour).Unix() && at < t0.Add(2*time.Hour).Unix() {
						values = append(values, []any{at, "9"})
					}
				}
				if len(values) > 0 {
					result = append(result, map[string]any{"metric": map[string]string{"service": "checkout"}, "values": values})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": result}})
		}))
		t.Cleanup(s.Close)
		return s
	}
	prometheus := history("/api/v1/query_range", "prom_errors", "graf_errors")
	loki := history("/loki/api/v1/query_range", "shop-logs")

	rules := []string{
		write(t, "prom.yaml", `groups:
  - name: shop
    rules:
      - alert: PromErrors
        expr: prom_errors > 5
        for: 5m
`),
		write(t, "grafana.yaml", `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: prod
    interval: 1m
    rules:
      - uid: g1
        title: GrafanaErrors
        condition: C
        for: 5m
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: graf_errors, instant: true, refId: A}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [5]}}], refId: C}
`),
		write(t, "monitors.json", ddMonitors),
		nrPlan(t, 5),
	}
	args := []string{"verdict", "--tz", "UTC", "--progress=false", "--from", "2026-11-02T00:00:00Z", "--to", "2026-11-02T06:00:00Z",
		"--newrelic", nrURL, "--newrelic-key-file", key}
	args = append(args, ddKeys(t)...)
	// A Loki ruler's rules are LogQL, replayed against --loki.
	args = append(args, "--loki", loki.URL, "--loki-rules", write(t, "loki.yaml", `groups:
  - name: shop
    rules:
      - alert: LogErrors
        expr: sum(count_over_time({app="shop-logs"} |= "error" [5m])) > 5
        for: 5m
`))
	for _, f := range rules {
		args = append(args, "--rules", f)
	}
	judged := []string{"--incidents", write(t, "incidents.yaml", `incidents:
  - {id: INC-1, title: Checkout down, start: "2026-11-02T01:10:00Z", end: "2026-11-02T01:50:00Z"}
`)}

	replayed := func(t *testing.T, more ...string) (map[string]int, map[string]string) {
		t.Helper()
		var stdout, stderr strings.Builder
		if code := run(slices.Concat(args, []string{"--json"}, judged, more), &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d\n%s", code, stderr.String())
		}
		var rep struct {
			Rules []struct {
				Rule        string
				Firings     int
				Replayed    bool
				Unsupported string
			}
		}
		if err := json.NewDecoder(io.Reader(strings.NewReader(stdout.String()))).Decode(&rep); err != nil {
			t.Fatal(err, stdout.String())
		}
		fired, not := map[string]int{}, map[string]string{}
		for _, r := range rep.Rules {
			if r.Unsupported != "" || !r.Replayed {
				not[r.Rule] = r.Unsupported
			} else {
				fired[r.Rule] += r.Firings
			}
		}
		return fired, not
	}

	fired, not := replayed(t, "--prometheus", prometheus.URL)
	for _, name := range []string{"PromErrors", "LogErrors", "GrafanaErrors", "Checkout latency", "checkout errors [severity=critical]"} {
		if fired[name] == 0 {
			t.Errorf("%s: no firing (%q)", name, not[name])
		}
	}
	// (The plan's anomaly condition is listed, with why.)
	if len(not) != 1 || not["checkout anomaly"] == "" {
		t.Errorf("not replayed: %q", not)
	}
	for _, api := range []string{"prometheus", "loki", "datadog", "newrelic"} {
		if counted[api] == 0 {
			t.Errorf("%s: no request counted", api)
		}
	}
	if d.posts == 0 || tr.Hosts["api.newrelic.com"] == 0 {
		t.Errorf("%d posts to Datadog, %v to New Relic", d.posts, tr.Hosts)
	}

	fired, not = replayed(t)
	if fired["Checkout latency"] == 0 || fired["checkout errors [severity=critical]"] == 0 || fired["LogErrors"] == 0 {
		t.Errorf("without --prometheus: %v", fired)
	}
	for _, name := range []string{"PromErrors", "GrafanaErrors"} {
		if not[name] == "" {
			t.Errorf("without --prometheus, %s isn't listed with why: %q", name, not)
		}
	}

	// --check-replay sets both vendors' histories beside their replays, with
	// no --prometheus. (The Loki rule keeps no series of what it fired.)
	history2 := write(t, "firings.jsonl", `{"rule":"Checkout latency","labels":{"monitor_id":"7","host":"h1","severity":"P2","team":"a"},"start":"2026-11-02T01:01:00Z","end":"2026-11-02T02:01:00Z"}
{"rule":"checkout errors","labels":{"alarm_id":"111","severity":"critical"},"start":"2026-11-02T01:07:00Z","end":"2026-11-02T01:20:00Z"}
`)
	vendors := append([]string{"verdict", "--tz", "UTC", "--progress=false", "--from", "2026-11-02T00:00:00Z", "--to", "2026-11-02T06:00:00Z",
		"--newrelic", nrURL, "--newrelic-key-file", key, "--rules", rules[2], "--rules", rules[3]}, ddKeys(t)...)
	for what, with := range map[string][]string{"every kind": slices.Concat(args, []string{"--prometheus", prometheus.URL}), "the vendors' alone": vendors} {
		var out, errs strings.Builder
		code := run(slices.Concat(with, []string{"--check-replay", "--check-firings", history2}), &out, &errs)
		// The monitor's firing and the condition's critical one are alike;
		// the condition's warning, and the Prometheus, Loki and Grafana
		// rules', which weren't recorded, are the replay's alone.
		want := "2 firings alike, 1 only in the replay, 0 only in what really fired"
		if what == "every kind" {
			want = "2 firings alike, 5 only in the replay, 0 only in what really fired"
		}
		if code != 0 || !strings.Contains(out.String(), want) {
			t.Errorf("%s: exit %d, want %q\n%s\n%s", what, code, want, out.String(), errs.String())
		}
	}

	// --grafana reads the rules from a Grafana, in the files' place, so it
	// goes with neither vendor's monitors from files.
	var stdout, stderr strings.Builder
	if code := run(slices.Concat(args, []string{"--grafana", "https://grafana.example.com", "--prometheus", prometheus.URL}), &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "--grafana") {
		t.Errorf("exit %d\n%s", code, stderr.String())
	}
}
