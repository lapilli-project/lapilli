package serve

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/datadog"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// Datadog's monitors read with --alarms and replayed against --datadog's
// metric history (docs/design/datadog.md, step 2), through a stand-in site.

const ddSite = "https://api.datadoghq.com"

// ddStand is a stand-in site: a monitor on checkout.latency by service,
// whose checkout is over its threshold from 06:00 to 06:30 on the day before
// now, as INC-1 asks, and a composite monitor, which isn't replayed.
type ddStand struct {
	more  []map[string]any // monitors beside ddMonitors
	mu    sync.Mutex
	asked []string
}

var ddMonitors = []map[string]any{
	{"id": 101, "name": "Checkout latency", "type": "metric alert", "multi": true, "priority": 2,
		"query":   "avg(last_5m):avg:checkout.latency{*} by {service} > 5",
		"message": "Checkout is slow.", "tags": []any{"team:shop"},
		"creator": map[string]any{"email": "maker@example.com"}, "overall_state": "OK",
		"options": map[string]any{"thresholds": map[string]any{"critical": 5}}},
	{"id": 102, "name": "Checkout and search", "type": "composite", "query": "101 && 103", "options": map[string]any{}},
}

func (s *ddStand) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, r.Method+" "+r.URL.Path)
	answer := func(v any) (*http.Response, error) {
		b, err := json.Marshal(v)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(string(b)))}, err
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/monitor":
		return answer(slices.Concat(ddMonitors, s.more))
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/metrics/"):
		return answer(map[string]any{"type": "gauge"})
	}
	var body struct {
		Data struct {
			Attributes struct {
				From, To, Interval int64
				Queries            []struct{ Query string }
			}
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return nil, err
	}
	a := body.Data.Attributes
	count := strings.Contains(a.Queries[0].Query, "'count'")
	over := time.Date(2026, 11, 2, 6, 0, 0, 0, time.UTC)
	var times []int64
	var values []any
	for t := a.From; t < a.To; t += a.Interval {
		times = append(times, t)
		at := time.UnixMilli(t)
		switch {
		case count:
			values = append(values, a.Interval/10000)
		case !at.Before(over) && at.Before(over.Add(30*time.Minute)):
			values = append(values, 9)
		default:
			values = append(values, 1)
		}
	}
	return answer(map[string]any{"data": map[string]any{"type": "timeseries_response", "attributes": map[string]any{
		"series": []any{map[string]any{"group_tags": []any{"service:checkout"}, "query_index": 0}},
		"times":  times, "values": []any{values}}}})
}

func ddClient(t *testing.T, st http.RoundTripper) *datadog.Client {
	t.Helper()
	c, err := datadog.New(datadog.Options{Base: ddSite, UserAgent: "lapilli-test", PerHour: 36000000, Transport: st,
		Keys: datadog.Keys{APIKeyFile: tokenFile(t, "test-api-key-0123456789"), AppKeyFile: tokenFile(t, "test-app-key-0123456789")},
		Now:  func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ddServer is a server reading Datadog's monitors through a stand-in, with
// no Prometheus: only the monitors are replayed.
func ddServer(t *testing.T, st *ddStand) *Server {
	t.Helper()
	dd := ddClient(t, st)
	s, _ := serverWith(t, nil, func(c *Config) {
		c.RulesPath, c.Impact, c.ImpactFor = "", "", 0
		c.UserHeader, c.Editors, c.Admins = "X-Forwarded-Email", []string{"*"}, []string{ana}
		c.Alarms = []AlarmsAt{{Source: "datadog-prod", URL: ddSite}}
		c.AlarmsEvery = -1
		c.Datadog = dd
		c.IncidentsListen, c.FiringsToken = "127.0.0.1:0", tokenFile(t, firingsTok)
		c.CheckReplay = true
		keepRecord(c)
	})
	raw := ""
	if err := s.look(context.Background(), &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(context.Background(), true)
	return s
}

func ddReport(t *testing.T, s *Server) map[string][]verdict.RuleResult {
	t.Helper()
	code, body, _ := get(t, s.Handler(), "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z")
	var rep verdict.Report
	if err := json.Unmarshal([]byte(body), &rep); code != 200 || err != nil {
		t.Fatalf("%d %v\n%s", code, err, body)
	}
	got := map[string][]verdict.RuleResult{}
	for _, r := range rep.Rules {
		got[r.Rule] = append(got[r.Rule], r)
	}
	return got
}

// A composite of monitors that are replayed is replayed and judged too, two
// minutes on, and asks for nothing they don't.
func TestDatadogCompositeInServe(t *testing.T) {
	parallel(t)
	quiet := map[string]any{"id": 105, "name": "Checkout quiet", "type": "metric alert", "query": "avg(last_5m):avg:checkout.latency{*} by {service} < 0.5",
		"options": map[string]any{"thresholds": map[string]any{"critical": 0.5}}}
	alone, st := &ddStand{more: []map[string]any{quiet}}, &ddStand{more: []map[string]any{
		{"id": 104, "name": "Checkout, not quiet", "type": "composite", "query": "101 && !(105)", "options": map[string]any{}}, quiet}}
	ddServer(t, alone)
	got := ddReport(t, ddServer(t, st))
	if c := got["Checkout, not quiet"]; len(c) != 1 || !c[0].Replayed || c[0].Firings != 1 || c[0].White != 1 || c[0].Unsupported != "" {
		t.Errorf("the composite: %+v", c)
	}
	if len(alone.asked) == 0 || len(st.asked) != len(alone.asked) {
		t.Errorf("%d requests with it, %d without", len(st.asked), len(alone.asked))
	}
}

// A composite's monitors are called in a run as the rules are, told apart where
// two share a name: what fired before is found under that.
func TestDatadogCompositePartsNamed(t *testing.T) {
	parallel(t)
	s := ddServer(t, &ddStand{more: []map[string]any{
		{"id": 104, "name": "Both", "type": "composite", "query": "101 && 105", "options": map[string]any{}},
		{"id": 105, "name": "Checkout latency", "type": "metric alert", "query": "avg(last_5m):avg:checkout.latency{*} by {service} > 7",
			"options": map[string]any{"thresholds": map[string]any{"critical": 7}}}}})
	vs, err := s.versions(context.Background(), now.Add(-48*time.Hour), now)
	if err != nil || len(vs) == 0 {
		t.Fatal(len(vs), err)
	}
	named := map[string]bool{}
	var parts []string
	for _, r := range vs[len(vs)-1].Rules {
		named[r.Name] = true
		if r.Name == "Both" {
			for _, p := range r.Parts() {
				parts = append(parts, p.Name)
			}
		}
	}
	if len(parts) != 2 || parts[0] == parts[1] || !named[parts[0]] || !named[parts[1]] {
		t.Errorf("built of %q, of the rules %v", parts, named)
	}
}

// The monitors are replayed in a run and judged as any rule is, the one
// that isn't replayed listed with why; only the three reads are asked.
func TestDatadogReplayedInServe(t *testing.T) {
	parallel(t)
	st := &ddStand{}
	s := ddServer(t, st)
	got := ddReport(t, s)
	m := got["Checkout latency"]
	if len(m) != 1 || !m[0].Replayed || m[0].Firings != 1 || m[0].White != 1 || m[0].Unsupported != "" {
		t.Errorf("the replayed monitor: %+v", m)
	}
	if c := got["Checkout and search"]; len(c) != 1 || c[0].Replayed || !strings.Contains(c[0].Unsupported, "built of monitor 103, which isn't among those read") {
		t.Errorf("the composite monitor: %+v", c)
	}
	_, docs, err := s.readRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if strings.Contains(string(d.Data), "maker@example.com") || strings.Contains(string(d.Data), "overall_state") {
			t.Errorf("a document kept holds more than the monitor's definition: %s", d.Data)
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, a := range st.asked {
		if a != "GET /api/v1/monitor" && a != "GET /api/v1/metrics/checkout.latency" && a != "POST /api/v2/query/timeseries" {
			t.Errorf("asked %s", a)
		}
	}
}

// Every page of a monitor renders; nothing on them proposes a change, and
// one asked for is refused, while its threshold is swept and its history
// replayed wherever rules are.
func TestDatadogNothingProposed(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := ddServer(t, &ddStand{})
	h := s.Handler()
	for _, path := range []string{"/", "/rules", "/rules/Checkout%20latency", "/rules/Checkout%20latency?tab=proposals", "/rules/Checkout%20latency?tab=sweep",
		"/rules/Checkout%20latency?tab=versions", "/rules/Checkout%20and%20search", "/incidents/INC-1", "/runs", "/sources"} {
		code, body, _ := get(t, h, path)
		if code != http.StatusOK {
			t.Errorf("%s: %d %s", path, code, zzMsg(body))
		}
		if strings.Contains(body, `action="/proposals" class="grid"`) || strings.Contains(body, "#propose") {
			t.Errorf("%s: proposes a change to a monitor", path)
		}
	}
	page := plain(getIn(t, h, "/rules/Checkout%20latency", "en"))
	if !strings.Contains(page, notYetDatadogChange) || strings.Contains(page, "Propose a change") {
		t.Errorf("the rule page:\n%.1500s", page)
	}
	for _, kind := range []string{ledger.KindThreshold, ledger.KindDelete, kindRetire} {
		_, err := s.propose(ctx, ask{Rule: "Checkout latency", Kind: kind, Value: 2}, "ed@example.com", false, false)
		if err == nil || err.Error() != notYetDatadogChange {
			t.Errorf("a %s proposal: %v", kind, err)
		}
	}
	rep, rule, err := s.sweepRule(ctx, "Checkout latency", false, false)
	if err != nil {
		t.Fatal(err)
	}
	view := sweepViewOf(rep, rule)
	for _, row := range view.Rows {
		if row.ProposeNumber || row.ProposeFor {
			t.Errorf("a sweep's row proposes: %+v", row)
		}
	}
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	current, err := s.parse(ctx, latest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := changedRule(current, incidentChange{Rule: "Checkout latency", Expr: "up == 0"}); err == nil || err.Error() != notYetDatadogChange {
		t.Errorf("an incident's change: %v", err)
	}
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	current = slices.DeleteFunc(slices.Clone(current), func(r rules.Rule) bool { return r.Name != "Checkout latency" })
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	cmp, err := s.replayCompared(ctx, s.h, 1, nil, current, 0, from, from.Add(12*time.Hour), time.Minute, o)
	if err != nil || len(cmp.After.Rules) != 1 || cmp.After.Rules[0].Firings != 1 {
		t.Errorf("a comparison: %v %+v", err, cmp)
	}
}

// The history copied in under a monitor's ID is one rule with a monitor
// that isn't replayed, and is not counted beside one that is.
func TestDatadogHistoryTied(t *testing.T) {
	parallel(t)
	s := ddServer(t, &ddStand{})
	var lines strings.Builder
	for id, name := range map[int]string{101: "Checkout latency", 102: "Checkout and search"} {
		lines.WriteString(`{"rule":"` + name + `","labels":{"alarm_id":"` + strconv.Itoa(id) +
			`","service":"checkout"},"start":"2026-11-02T06:00:00Z","end":"2026-11-02T06:30:00Z"}` + "\n")
	}
	copyFirings(t, s, "datadog-prod", "2026-11-01T00:00:00Z", "2026-11-03T00:00:00Z", lines.String())
	s.jobs(context.Background(), false)
	got := ddReport(t, s)
	if c := got["Checkout and search"]; len(c) != 1 || c[0].Firings != 1 || c[0].Replayed {
		t.Errorf("the composite monitor and its history are one rule, of one firing: %+v", c)
	}
	n := 0
	for _, r := range got["Checkout latency"] {
		if r.Replayed {
			n += r.Firings
		}
	}
	if n != 1 {
		t.Errorf("the replayed monitor counts its replay alone: %+v", got["Checkout latency"])
	}
}

// An --alarms of Datadog's needs --datadog's client, and there is one at
// most.
func TestDatadogAlarmsRefused(t *testing.T) {
	parallel(t)
	s := &Server{cfg: Config{Alarms: []AlarmsAt{{Source: "datadog-prod", URL: ddSite}}}}
	if err := s.newAlarms(context.Background()); err == nil || !strings.Contains(err.Error(), "--datadog") {
		t.Errorf("without a client: %v", err)
	}
	s = &Server{cfg: Config{Datadog: ddClient(t, &ddStand{}), Alarms: []AlarmsAt{{Source: "a", URL: ddSite}, {Source: "b", URL: ddSite}}}}
	if err := s.newAlarms(context.Background()); err == nil || !strings.Contains(err.Error(), "one source") {
		t.Errorf("two sources: %v", err)
	}
}
