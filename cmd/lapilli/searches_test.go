package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

const searchedRules = `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: Ops
    interval: 1m
    rules:
      - uid: errlog
        title: Errors logged
        condition: C
        for: 0s
        data:
          - {refId: A, datasourceUid: es, relativeTimeRange: {from: 300, to: 0}, model: {refId: A, query: "status:500", timeField: "@timestamp", metrics: [{id: "1", type: count}], bucketAggs: [{id: "2", type: date_histogram, settings: {interval: 1m}}]}}
          - {refId: B, datasourceUid: __expr__, model: {refId: B, type: reduce, expression: A, reducer: sum}}
          - {refId: C, datasourceUid: __expr__, model: {refId: C, type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`

// searchGrafana stands in for a Grafana 13.3 with an Elasticsearch data
// source: ten errors in the windows ending from t0−30m to t0−20m, one else.
// fail answers every search with an error that quotes its query, and
// failQuery those of that query alone.
type searchGrafana struct {
	mu       sync.Mutex
	searches int
	// windows are the evaluations searched, each once: a query and its
	// window's end. The searches beyond them check the batches.
	windows map[string]bool
	others  []string
	fail    bool
	// failQuery is the query whose searches fail.
	failQuery string
	scopes    string
}

func (g *searchGrafana) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.others = append(g.others, r.Method+" "+r.URL.Path)
	g.mu.Unlock()
	switch r.URL.Path {
	case "/api/v1/provisioning/alert-rules/export":
		io.WriteString(w, searchedRules)
	case "/api/datasources/uid/es":
		io.WriteString(w, `{"uid": "es", "type": "elasticsearch", "jsonData": {}}`)
	case "/api/frontend/settings":
		io.WriteString(w, `{"buildInfo":{"version":"13.3.0"},"unifiedAlerting":{"alertStateHistoryBackend":"annotations"},"datasources":{"logs":{"uid":"es","type":"elasticsearch","meta":{"info":{"version":"12.9.7"}}}}}`)
	case "/api/annotations":
		// A change long before, so the history reaches back past the
		// period.
		fmt.Fprintf(w, `[{"id": 1, "alertName": "Old", "prevState": "Normal", "newState": "Pending", "time": %d, "tags": ["alertname:Old", "grafana_folder:Ops"]}]`, t0.Add(-9*24*time.Hour).UnixMilli())
	case "/api/v1/provisioning/alert-rules":
		io.WriteString(w, `[{"id": 1, "uid": "errlog", "title": "Errors logged"}]`)
	case "/api/access-control/user/permissions":
		io.WriteString(w, `{"datasources:query":[`+g.scopes+`]}`)
	case "/api/ds/query":
		g.search(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (g *searchGrafana) search(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Queries []struct {
			RefID     string
			Query     string
			TimeRange *struct{ From, To string }
		}
		From, To string
	}
	b, _ := io.ReadAll(r.Body)
	if r.Method != http.MethodPost || json.Unmarshal(b, &body) != nil || r.Header.Get("Authorization") != "Bearer glsa_viewer" {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	g.mu.Lock()
	g.searches += len(body.Queries)
	fail := g.fail
	g.mu.Unlock()
	var out []string
	for _, q := range body.Queries {
		to := body.To
		if q.TimeRange != nil {
			to = q.TimeRange.To
		}
		at, _ := strconv.ParseInt(to, 10, 64)
		g.mu.Lock()
		if g.windows == nil {
			g.windows = map[string]bool{}
		}
		g.windows[q.Query+" "+to] = true
		g.mu.Unlock()
		if fail || q.Query != "" && q.Query == g.failQuery {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"results":{%q:{"status":400,"error":"cannot parse %s"}}}`, q.RefID, q.Query)
			return
		}
		v := 1
		if d := time.UnixMilli(at).Sub(t0); d >= -30*time.Minute && d < -20*time.Minute {
			v = 10
		}
		out = append(out, fmt.Sprintf(`%q:{"status":200,"frames":[{"schema":{"fields":[{"name":"time","type":"time"},{"name":"Value","type":"number"}]},"data":{"values":[[%d],[%d]]}}]}`, q.RefID, at, v))
	}
	fmt.Fprintf(w, `{"results":{%s}}`, strings.Join(out, ","))
}

func (g *searchGrafana) asked(what string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Contains(g.others, what)
}

type searchReport struct {
	Rules []struct {
		Rule, Source, Unsupported string
		SearchedBy                string   `json:"searched_by"`
		Unseen                    []string `json:"unseen"`
		Firings                   int
		Replayed                  bool
	} `json:"rules"`
}

// --grafana-searches replays the rules on Elasticsearch by searching them
// through Grafana, and marks them so; without it nothing changes: no search
// is asked, and the report is the one there was.
func TestVerdictGrafanaSearches(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return errorsHistory{}, nil }
	now = func() time.Time { return t0 }
	g := &searchGrafana{}
	srv := httptest.NewServer(g)
	defer srv.Close()
	token := write(t, "token", "glsa_viewer\n")
	incidents := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Errors, start: 2026-11-01T23:30:00Z, end: 2026-11-01T23:40:00Z}\n")
	args := []string{"verdict", "--incidents", incidents, "--grafana", srv.URL, "--grafana-token-file", token, "--prometheus", "http://p", "--tz", "UTC", "--since", "2h"}
	verdictOf := func(more ...string) (searchReport, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(append(slices.Clone(args), more...), &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		var rep searchReport
		if slices.Contains(more, "--json") {
			if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
				t.Fatal(err)
			}
		}
		return rep, stdout.String(), stderr.String()
	}

	rep, plain, _ := verdictOf("--json")
	if _, zero, _ := verdictOf("--json", "--grafana-searches", "0"); zero != plain {
		t.Errorf("--grafana-searches 0 changes the report:\n%s\n%s", plain, zero)
	}
	if g.searches != 0 || g.asked("POST /api/ds/query") {
		t.Fatal("searched without --grafana-searches")
	}
	if len(rep.Rules) != 1 || rep.Rules[0].Replayed || rep.Rules[0].SearchedBy != "" {
		t.Errorf("off: %+v", rep.Rules)
	}

	rep, _, said := verdictOf("--json", "--grafana-searches", "1000")
	if r := rep.Rules[0]; !r.Replayed || r.Unsupported != "" || r.Firings != 1 || r.SearchedBy != "Elasticsearch plugin 12.9.7" || !slices.Contains(r.Unseen, "search") {
		t.Errorf("on: %+v", r)
	}
	if g.searches == 0 || !strings.Contains(said, "searched through Grafana 13.3.0") {
		t.Errorf("%d searches, said %s", g.searches, said)
	}
	_, text, _ := verdictOf("--grafana-searches", "1000")
	for _, want := range []string{"search Elasticsearch or OpenSearch", "Searched through Grafana's query API: Errors logged"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}

	// A rule the cap leaves out, or whose search fails, is judged from
	// Grafana's alert state history, with why.
	rep, _, _ = verdictOf("--json", "--grafana-searches", "1000", "--grafana-searches-per-rule", "5")
	if r := rep.Rules[0]; r.Replayed || r.Source != "grafana" || !strings.Contains(r.Unsupported, "past --grafana-searches-per-rule 5") {
		t.Errorf("capped: %+v", r)
	}
	g.fail = true
	rep, _, _ = verdictOf("--json", "--grafana-searches", "1000")
	if r := rep.Rules[0]; r.Replayed || r.Source != "grafana" || !strings.Contains(r.Unsupported, "cannot parse status:500") {
		t.Errorf("failed: %+v", r)
	}
	_, redacted, _ := verdictOf("--json", "--grafana-searches", "1000", "--redact")
	if strings.Contains(redacted, "status:500") {
		t.Errorf("the query is in a redacted report:\n%s", redacted)
	}
}

func TestSearchFlags(t *testing.T) {
	parallel(t)
	for _, tc := range []struct{ args, want string }{
		{"--prometheus http://p --rules r.yaml --grafana-searches 10", "goes with --grafana"},
		{"--grafana http://grafana.example.com --grafana-searches 10", "https, or a loopback"},
		{"--grafana https://g.example.com --grafana-searches-per-rule 10", "goes with --grafana-searches"},
		{"--grafana https://g.example.com --grafana-searches -1", "want a number of evaluations"},
		{"--grafana https://g.example.com --grafana-searches 10 --grafana-searches-per-rule 0", "want a number of evaluations"},
		{"--grafana https://g.example.com --compare a --grafana-searches 10", "with --rules"},
		{"--rules a --compare b --prometheus http://p --grafana https://g.example.com", "--rules and --grafana both say"},
		{"--rules a --compare b --prometheus http://p --grafana https://g.example.com --grafana-searches 0", "--rules and --grafana both say"},
		{"--rules a --compare b --prometheus http://p --grafana https://g.example.com --grafana-searches 10 --grafana-history", "none are read from it"},
		{"--rules a --compare b --prometheus http://p --grafana https://g.example.com --grafana-searches 10 --paging-receivers pager", "policies aren't read"},
	} {
		if _, err := parseVerdictFlags(strings.Fields(tc.args)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.args, err, tc.want)
		}
	}
	var errOut bytes.Buffer
	if code := run([]string{"serve", "--grafana", "https://g.example.com", "--prometheus", "http://p", "--grafana-searches", "10"}, io.Discard, &errOut); code != 2 || !strings.Contains(errOut.String(), "serve doesn't take --grafana-searches") {
		t.Errorf("serve: %d %s", code, errOut.String())
	}
	// preflight reads serve's flags, and serve takes no --compare.
	errOut.Reset()
	if code := run(strings.Fields("preflight --offline --rules a --compare b --prometheus http://p --grafana https://g.example.com --grafana-searches 10"), io.Discard, &errOut); code != 2 || !strings.Contains(errOut.String(), "doesn't take --compare") {
		t.Errorf("preflight: %d %s", code, errOut.String())
	}
}

// lapilli preflight says what verdict would search and asks each search
// once, sending only what is on its list; without the flag it says and asks
// nothing of it.
func TestPreflightGrafanaSearches(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return errorsHistory{}, nil }
	g := &searchGrafana{scopes: `"datasources:uid:es"`}
	srv := httptest.NewServer(g)
	defer srv.Close()
	token := write(t, "token", "glsa_viewer\n")
	args := []string{"--grafana", srv.URL, "--grafana-token-file", token, "--prometheus", srv.URL + "/prom", "--queries"}
	_, _, out := pfReport(t, args...)
	if strings.Contains(out, "lapilli verdict searches") || g.searches != 0 || g.asked("GET /api/access-control/user/permissions") {
		t.Errorf("without the flag: %d searches\n%s", g.searches, out)
	}
	rep, _, out := pfReport(t, append(slices.Clone(args), "--grafana-searches", "100000", "--grafana-searches-per-rule", "100000")...)
	items := pfItems(rep)
	if why, _ := items["rules.replayable"]["why"].(string); !strings.Contains(why, "lapilli verdict searches 1 rule on Elasticsearch and OpenSearch") || !strings.Contains(why, "Errors logged (") {
		t.Errorf("replayable: %v", items["rules.replayable"])
	}
	if it := items["queries.grafana"]; it["state"] != "ok" {
		t.Errorf("queries: %v", it)
	}
	if it := items["history.grafana"]; it["state"] != "ok" {
		t.Errorf("permissions: %v", it)
	}
	if asked := rep["asked"].(map[string]any); asked["refused"] != nil && asked["refused"] != 0.0 {
		t.Errorf("refused: %v\n%s", asked, out)
	}
	if g.searches != 1 {
		t.Errorf("%d searches", g.searches)
	}

	g.scopes = `"datasources:uid:other"`
	rep, code, _ := pfReport(t, append(slices.Clone(args), "--grafana-searches", "100000")...)
	if it := pfItems(rep)["history.grafana"]; code != 1 || it["state"] != "problem" || !strings.Contains(it["why"].(string), "no datasources:query on es") {
		t.Errorf("denied: %d %v", code, it)
	}
}

// hostileGrafana serves a rule file that names twenty made-up data sources,
// one of them a real Prometheus, before es and pg1, a database whose rule's model claims to be Elasticsearch, and
// keeps the body of every search.
type hostileGrafana struct {
	mu     sync.Mutex
	rules  string
	pg1    int    // the status /api/datasources/uid/pg1 answers
	listed string // the type the frontend settings say es is
	bodies []string
}

func (g *hostileGrafana) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/v1/provisioning/alert-rules/export":
		io.WriteString(w, g.rules)
	case r.URL.Path == "/api/datasources/uid/a00":
		io.WriteString(w, `{"uid": "a00", "type": "prometheus"}`)
	case r.URL.Path == "/api/datasources/uid/es":
		io.WriteString(w, `{"uid": "es", "type": "elasticsearch"}`)
	case r.URL.Path == "/api/datasources/uid/pg1" && g.pg1 == 200:
		io.WriteString(w, `{"uid": "pg1", "type": "postgres"}`)
	case r.URL.Path == "/api/datasources/uid/pg1":
		http.Error(w, "no", g.pg1)
	case r.URL.Path == "/api/frontend/settings":
		listed := g.listed
		if listed == "" {
			listed = "elasticsearch"
		}
		fmt.Fprintf(w, `{"buildInfo":{"version":"13.3.0"},"datasources":{"logs":{"uid":"es","type":%q},"db":{"uid":"pg1","type":"postgres"}}}`, listed)
	case r.URL.Path == "/api/access-control/user/permissions":
		io.WriteString(w, `{"datasources:query":["datasources:*"]}`)
	case r.URL.Path == "/api/ds/query":
		b, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.bodies = append(g.bodies, string(b))
		g.mu.Unlock()
		io.WriteString(w, `{"results":{"A":{"status":200,"frames":[]}}}`)
	default:
		http.NotFound(w, r)
	}
}

func (g *hostileGrafana) searched(t *testing.T, uid string) int {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, b := range g.bodies {
		if strings.Contains(b, `"uid":"`+uid+`"`) {
			n++
		}
	}
	return n
}

func hostileRules() string {
	rule := func(uid, ds, model string) string {
		return fmt.Sprintf(`      - uid: %s
        title: %s
        condition: C
        for: 0s
        data:
          - {refId: A, datasourceUid: %s, relativeTimeRange: {from: 300, to: 0}, model: %s}
          - {refId: B, datasourceUid: __expr__, model: {refId: B, type: reduce, expression: A, reducer: sum}}
          - {refId: C, datasourceUid: __expr__, model: {refId: C, type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`, uid, uid, ds, model)
	}
	out := "apiVersion: 1\ngroups:\n  - orgId: 1\n    name: shop\n    folder: Ops\n    interval: 1m\n    rules:\n"
	for i := range 20 {
		out += rule(fmt.Sprintf("made-up-%02d", i), fmt.Sprintf("a%02d", i), `{refId: A, expr: up}`)
	}
	out += rule("wipe", "pg1", `{refId: A, datasource: {type: elasticsearch}, rawSql: "DELETE FROM t", metrics: [{id: "1", type: count}]}`)
	out += rule("errlog", "es", `{refId: A, query: "status:500", metrics: [{id: "1", type: count}], bucketAggs: [{id: "2", type: date_histogram, settings: {interval: 1m}}]}`)
	return out
}

// No rule file makes preflight or verdict search a data source Grafana
// didn't say is one that is searched, however many it names before it and
// whatever its lookup answers.
func TestHostileSearchRules(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return errorsHistory{}, nil }
	now = func() time.Time { return t0 }
	token := write(t, "token", "glsa_viewer\n")
	incidents := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Errors, start: 2026-11-01T23:30:00Z, end: 2026-11-01T23:40:00Z}\n")
	for name, g := range map[string]*hostileGrafana{
		"pg1 is a database":    {pg1: 200},
		"pg1 is forbidden":     {pg1: 403},
		"pg1's lookup is busy": {pg1: 429},
		"es is re-pointed":     {pg1: 200, listed: "postgres"},
	} {
		g.rules = hostileRules()
		srv := httptest.NewServer(g)
		grafana := []string{"--grafana", srv.URL, "--grafana-token-file", token, "--prometheus", srv.URL + "/prom", "--grafana-searches", "100000", "--grafana-searches-per-rule", "100000"}
		rep, _, out := pfReport(t, append(slices.Clone(grafana), "--queries")...)
		if asked := rep["asked"].(map[string]any); asked["refused"] != nil && asked["refused"] != 0.0 {
			t.Errorf("%s: preflight refused: %v\n%s", name, asked, out)
		}
		var stdout, stderr bytes.Buffer
		run(append([]string{"verdict", "--incidents", incidents, "--tz", "UTC", "--since", "1h", "--rule", "wipe|errlog"}, grafana...), &stdout, &stderr)
		if n := g.searched(t, "pg1"); n != 0 {
			t.Errorf("%s: %d searches of the database: %s", name, n, g.bodies[0])
		}
		// es, after twenty others, is searched by both; not once it is
		// something else.
		if n := g.searched(t, "es"); (n < 2) != (g.listed != "") {
			t.Errorf("%s: %d searches of es\n%s\n%s", name, n, out, stderr.String())
		}
		srv.Close()
	}
}

// The default --grafana-searches-per-rule holds a rule evaluated every minute
// over the default --since, its for's look-back with it.
func TestDefaultSearchesPerRuleHoldsTheDefaultWeek(t *testing.T) {
	f, err := parseVerdictFlags([]string{"--grafana", "https://g.example.com", "--prometheus", "http://p", "--impact", "up == 0", "--grafana-searches", "1000000"})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := rules.Parse([]byte(strings.Replace(searchedRules, "for: 0s", "for: 1h", 1)))
	if err != nil {
		t.Fatal(err)
	}
	rules.Replaying{Searches: true, Kinds: map[string]string{"es": rules.KindElasticsearch}}.Apply(rs)
	to := t0.Truncate(f.step)
	p := replay.SearchPlans(rs, to.Add(-f.since), to, f.step, f.grafanaSearches, f.grafanaSearchesPerRule)
	if len(p) != 1 || p[0].LeftOut != "" || p[0].Evaluations <= int(f.since/time.Minute)+60 {
		t.Errorf("%d evaluations, left out %q", p[0].Evaluations, p[0].LeftOut)
	}
}
