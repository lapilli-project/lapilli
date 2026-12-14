package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// --grafana-searches searches what --grafana reads, which stands in the
// place of --rules, where Datadog's monitors come from: the two are refused
// together, as --grafana and --datadog are, and neither is asked anything.
func TestSearchesNotWithDatadog(t *testing.T) {
	alone(t)
	d := &ddStand{}
	datadogTransport = d
	t.Cleanup(func() { datadogTransport = nil })
	g := &searchGrafana{}
	srv := httptest.NewServer(g)
	defer srv.Close()
	base := slices.Concat([]string{"verdict", "--prometheus", "http://p", "--grafana-searches", "10"}, ddKeys(t))
	monitors := write(t, "monitors.json", ddMonitors)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--rules", monitors}, "--grafana-searches replays the rules --grafana reads"},
		{[]string{"--rules", monitors, "--grafana", srv.URL}, "say where the firings come from"},
		{[]string{"--grafana", srv.URL}, "--datadog replays the monitors among --rules"},
	} {
		var stdout, stderr strings.Builder
		if code := run(slices.Concat(base, c.args), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%q: exit %d, want 2 and %q\n%s", c.args, code, c.want, stderr.String())
		}
	}
	if d.posts+d.gets != 0 || len(g.others) != 0 {
		t.Errorf("asked: %d of Datadog, %q of Grafana", d.posts+d.gets, g.others)
	}
}

// New Relic's conditions come by --alarms beside --grafana's rules, so
// --newrelic goes with --grafana-searches: each rule is replayed against its
// own, and each API's requests are counted as its own.
func TestSearchesWithNewRelic(t *testing.T) {
	alone(t)
	s, _, key := nrStand(t)
	s.Conditions = []map[string]any{{"id": "111", "name": "checkout errors", "type": "STATIC", "enabled": true, "policyId": "900",
		"nrql":   map[string]any{"query": "SELECT average(errors) FROM Transaction FACET host"},
		"signal": map[string]any{"aggregationWindow": 60, "aggregationDelay": 120},
		"terms":  []any{map[string]any{"priority": "CRITICAL", "operator": "ABOVE", "threshold": 5, "thresholdDuration": 300, "thresholdOccurrences": "ALL"}}}}
	newHistory = func(context.Context, *verdictFlags) (history, error) { return errorsHistory{}, nil }
	now = func() time.Time { return t0.Add(48 * time.Hour) }
	g := &searchGrafana{}
	srv := httptest.NewServer(g)
	defer srv.Close()
	counted := map[string]int64{}
	watched = func(_ *replay.Progress, c *prom.Counts) {
		for _, api := range prom.APIs {
			counted[api] = c.Of(api).Answers["2xx"]
		}
	}

	var stdout, stderr strings.Builder
	code := run([]string{"verdict", "--json", "--tz", "UTC", "--progress=false",
		"--from", t0.Add(-2 * time.Hour).Format(time.RFC3339), "--to", t0.Add(3 * time.Hour).Format(time.RFC3339),
		"--incidents", write(t, "incidents.yaml", nrIncidents),
		"--grafana", srv.URL, "--grafana-token-file", write(t, "token", "glsa_viewer\n"), "--prometheus", "http://p",
		"--grafana-searches", "1000",
		"--newrelic", nrURL, "--newrelic-key-file", key, "--alarms", "nr=" + nrURL}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
	var rep searchReport
	if err := json.Unmarshal([]byte(stdout.String()), &rep); err != nil {
		t.Fatal(err)
	}
	fired := map[string]int{}
	for _, r := range rep.Rules {
		if r.Replayed {
			fired[r.Rule] += r.Firings
		}
	}
	if len(rep.Rules) != 2 || fired["Errors logged"] == 0 || fired["checkout errors"] == 0 {
		t.Errorf("fired %v of %+v\n%s", fired, rep.Rules, stderr.String())
	}
	posts := 0
	for _, asked := range g.others {
		if asked == "POST /api/ds/query" {
			posts++
		}
	}
	if posts == 0 || counted["grafana"] < int64(posts) || counted["newrelic"] == 0 || counted["datadog"] != 0 {
		t.Errorf("counted %v, of %d searches", counted, posts)
	}
}

// Without --grafana, a Grafana rule on Elasticsearch is listed, not
// replayed, beside a Datadog monitor: from a file of its own, or from the
// Terraform plan that holds both, its query is sent to neither Datadog nor
// the Prometheus, and the monitor's to Datadog alone.
func TestSearchedRuleBesideMonitor(t *testing.T) {
	const esModel = `{"refId":"A","query":"status:500","timeField":"@timestamp","metrics":[{"id":"1","type":"count"}],"bucketAggs":[{"id":"2","type":"date_histogram","settings":{"interval":"1m"}}]}`
	data := func(ref, uid, model string) map[string]any {
		return map[string]any{"ref_id": ref, "datasource_uid": uid, "model": model,
			"relative_time_range": []any{map[string]any{"from": 300, "to": 0}}}
	}
	plan, err := json.Marshal(map[string]any{"format_version": "1.0", "planned_values": map[string]any{"root_module": map[string]any{"resources": []any{
		map[string]any{"mode": "managed", "type": "grafana_rule_group", "name": "shop", "address": "grafana_rule_group.shop",
			"values": map[string]any{"name": "shop", "folder_uid": "ops", "interval_seconds": 60, "rule": []any{map[string]any{
				"name": "Errors logged", "condition": "C", "for": "0s", "data": []any{
					data("A", "es", esModel),
					data("B", "__expr__", `{"refId":"B","type":"reduce","expression":"A","reducer":"sum"}`),
					data("C", "__expr__", `{"refId":"C","type":"threshold","expression":"B","conditions":[{"evaluator":{"type":"gt","params":[5]}}]}`),
				}}}}},
		map[string]any{"mode": "managed", "type": "datadog_monitor", "name": "latency", "address": "datadog_monitor.latency",
			"values": map[string]any{"name": "Checkout latency", "type": "query alert", "require_full_window": false,
				"query": "max(last_1m):avg:checkout.latency{env:prod} by {host} > 5", "monitor_thresholds": []any{map[string]any{"critical": "5"}}}},
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	for what, files := range map[string][]string{
		"two files": {write(t, "grafana.yaml", searchedRules), write(t, "monitors.json", ddMonitors)},
		"one plan":  {write(t, "plan.json", string(plan))},
	} {
		t.Run(what, func(t *testing.T) {
			alone(t)
			newHistory = realHistory
			var mu sync.Mutex
			var asked []string
			prometheus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.ParseForm()
				mu.Lock()
				asked = append(asked, r.URL.Path+" "+r.Form.Get("query"))
				mu.Unlock()
				io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
			}))
			t.Cleanup(prometheus.Close)
			d := &ddStand{}
			args := []string{"--json", "--prometheus", prometheus.URL, "--incidents", write(t, "incidents.yaml", `incidents:
  - {id: INC-1, title: Slow, start: "2026-11-01T02:10:00Z", end: "2026-11-01T02:50:00Z"}
`)}
			for _, f := range files {
				args = append(args, "--rules", f)
			}
			code, out, errs := ddRun(t, d, append(ddKeys(t), args...)...)
			if code != 0 {
				t.Fatalf("exit %d\n%s", code, errs)
			}
			var rep searchReport
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatal(err, out)
			}
			got := map[string]bool{}
			for _, r := range rep.Rules {
				got[r.Rule] = r.Replayed
				if r.Rule == "Errors logged" && (r.Replayed || r.Unsupported == "" || r.SearchedBy != "") {
					t.Errorf("the Elasticsearch rule: %+v", r)
				}
			}
			if len(rep.Rules) != 2 || !got["Checkout latency"] {
				t.Errorf("rules: %+v\n%s", rep.Rules, errs)
			}
			if d.posts == 0 || slices.ContainsFunc(d.hosts, func(h string) bool { return h != "api.datadoghq.com" }) {
				t.Errorf("Datadog: %d posts to %q", d.posts, d.hosts)
			}
			if slices.ContainsFunc(append(asked, d.queries...), func(q string) bool { return strings.Contains(q, "status:500") }) ||
				slices.ContainsFunc(asked, func(q string) bool { return strings.Contains(q, "checkout.latency") }) {
				t.Errorf("sent to the wrong reader: Prometheus %q, Datadog %q", asked, d.queries)
			}
		})
	}
}
