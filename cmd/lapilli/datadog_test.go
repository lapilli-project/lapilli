package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ddStand stands in for Datadog's two endpoints, as its API documentation
// shows them answering; no account was read. Its one group, host h1, is at 9
// for the hours named and at 1 otherwise.
type ddStand struct {
	mu          sync.Mutex
	from, until time.Time // high
	posts, gets int
	hosts       []string
	// high is the value from from to until; 9 when 0.
	high float64
	// refuse is how many queries are answered HTTP 429 first.
	refuse int
	// queries are the queries' bodies, as sent.
	queries []string
}

func (d *ddStand) RoundTrip(r *http.Request) (*http.Response, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hosts = append(d.hosts, r.URL.Host)
	answer := func(v any) (*http.Response, error) {
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"},
			"X-Ratelimit-Name": {"q"}, "X-Ratelimit-Limit": {"4000000000"}, "X-Ratelimit-Period": {"1"}}, Body: io.NopCloser(bytes.NewReader(b))}, nil
	}
	if r.URL.Path == "/api/v1/monitor" {
		return answer(json.RawMessage(ddMonitors))
	}
	if r.Method == http.MethodGet {
		d.gets++
		return answer(map[string]any{"type": "gauge"})
	}
	if d.refuse > 0 {
		d.refuse--
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"1"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}
	d.posts++
	var body struct {
		Data struct {
			Attributes struct {
				From, To, Interval int64
				Queries            []struct{ Query string }
			}
		}
	}
	sent, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(sent, &body)
	}
	if err != nil {
		return nil, err
	}
	d.queries = append(d.queries, string(sent))
	a := body.Data.Attributes
	times, values := []int64{}, []float64{}
	for t := a.From; t < a.To; t += a.Interval {
		v := 1.0
		if at := time.UnixMilli(t); !at.Before(d.from) && at.Before(d.until) {
			if v = d.high; v == 0 {
				v = 9
			}
		}
		if strings.Contains(a.Queries[0].Query, "'count'") {
			v = 360 // a point every ten seconds
		}
		times, values = append(times, t), append(values, v)
	}
	return answer(map[string]any{"data": map[string]any{"type": "timeseries_response", "attributes": map[string]any{
		"series": []any{map[string]any{"group_tags": []string{"host:h1"}, "query_index": 0}}, "times": times, "values": [][]float64{values}}}})
}

const ddMonitors = `[{"id": 7, "name": "Checkout latency", "type": "query alert", "priority": 2, "tags": ["team:a"],
 "query": "max(last_1m):avg:checkout.latency{env:prod} by {host} > 5", "message": "slow",
 "options": {"thresholds": {"critical": 5}}}]`

// ddRun runs lapilli verdict with the stand-in, over a day in which h1 was
// high from 02:00 to 03:00.
func ddRun(t *testing.T, d *ddStand, args ...string) (int, string, string) {
	t.Helper()
	alone(t)
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	d.from, d.until = day.Add(2*time.Hour), day.Add(3*time.Hour)
	now = func() time.Time { return day.Add(48 * time.Hour) }
	datadogTransport = d
	t.Cleanup(func() { datadogTransport = nil })
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"verdict", "--tz", "UTC", "--progress=false", "--from", "2026-11-01T00:00:00Z", "--to", "2026-11-02T00:00:00Z"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func ddKeys(t *testing.T) []string {
	return []string{"--datadog", "https://api.datadoghq.com", "--datadog-api-key-file", write(t, "api", "0123456789abcdef\n"),
		"--datadog-app-key-file", write(t, "app", "fedcba9876543210\n"), "--datadog-max-rate", "3600000"}
}

func TestDatadogVerdict(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", `incidents:
  - {id: INC-1, title: Slow, start: "2026-11-01T02:10:00Z", end: "2026-11-01T02:50:00Z"}
`)
	d := &ddStand{}
	code, out, errs := ddRun(t, d, append(ddKeys(t), "--rules", rules, "--incidents", inc)...)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, errs)
	}
	for _, want := range []string{"Checkout latency", "INC-1", "Datadog monitors are replayed on their metrics"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in\n%s", want, out)
		}
	}
	// The period and the day before it, and how often its groups report, each
	// and together: four requests, said before, and one
	// for the metric's type.
	if d.posts != 4 || d.gets != 1 || !strings.Contains(errs, "asks Datadog for their metrics 4 times") {
		t.Errorf("%d posts, %d gets\n%s", d.posts, d.gets, errs)
	}
	for _, h := range d.hosts {
		if h != "api.datadoghq.com" {
			t.Errorf("asked %s", h)
		}
	}
	if strings.Contains(out+errs, "fedcba9876543210") {
		t.Error("a key is in what is written")
	}

	// A sweep asks the metric no more than a replay does.
	d = &ddStand{}
	code, out, errs = ddRun(t, d, append(ddKeys(t), "--rules", rules, "--incidents", inc, "--sweep", "Checkout latency")...)
	if code != 0 || !strings.Contains(out, "> 5") || d.posts != 4 {
		t.Errorf("exit %d, %d posts\n%s%s", code, d.posts, out, errs)
	}

	// --compare tells a monitor's new threshold from the old.
	changed := write(t, "changed.json", strings.ReplaceAll(strings.ReplaceAll(ddMonitors, "> 5", "> 10"), `"critical": 5`, `"critical": 10`))
	d = &ddStand{}
	code, out, errs = ddRun(t, d, append(ddKeys(t), "--rules", rules, "--compare", changed, "--incidents", inc)...)
	if code != 0 || !strings.Contains(out, "Checkout latency") || strings.Contains(out, "Nothing that decides") || d.posts != 4 {
		t.Errorf("exit %d, %d posts\n%s%s", code, d.posts, out, errs)
	}
}

// A composite's monitors may be in another file, or left out by --rule, on
// either side of --compare.
func TestDatadogCompositeAcrossFiles(t *testing.T) {
	m, c := write(t, "monitors.json", ddMonitors), write(t, "composites.json", `[{"id": 9, "name": "Both", "type": "composite", "query": "7 && 7"}]`)
	inc := write(t, "incidents.yaml", `incidents:
  - {id: INC-1, title: Slow, start: "2026-11-01T02:10:00Z", end: "2026-11-01T02:50:00Z"}
`)
	changed := write(t, "changed.json", strings.ReplaceAll(strings.ReplaceAll(ddMonitors, "> 5", "> 10"), `"critical": 5`, `"critical": 10`))
	for name, args := range map[string][]string{
		"two files": {"--rules", m, "--rules", c}, "the other first": {"--rules", c, "--rules", m},
		"--rule": {"--rules", c, "--rules", m, "--rule", "^Both$"}, "--compare": {"--rules", m, "--rules", c, "--compare", changed, "--compare", c, "--rule", "^Both$"},
	} {
		code, out, errs := ddRun(t, &ddStand{}, append(append(ddKeys(t), "--incidents", inc), args...)...)
		if code != 0 || !strings.Contains(out, "Both") || strings.Contains(out+errs, "among those read") || name == "--compare" && strings.Contains(out, "Nothing that decides") {
			t.Errorf("%s: exit %d\n%s%s", name, code, out, errs)
		}
	}
}

// A monitor an incident came close to is a near miss, and a change to its
// threshold is swept beside the comparison.
func TestDatadogNearAndSweepChanged(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Slow, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	code, out, errs := ddRun(t, &ddStand{high: 4.5}, append(ddKeys(t), "--rules", rules, "--incidents", inc)...)
	if code != 0 || !strings.Contains(out, "4.5") || !strings.Contains(out, "Checkout latency") {
		t.Errorf("near miss: exit %d\n%s%s", code, out, errs)
	}
	changed := write(t, "changed.json", strings.ReplaceAll(strings.ReplaceAll(ddMonitors, "> 5", "> 10"), `"critical": 5`, `"critical": 10`))
	code, out, errs = ddRun(t, &ddStand{}, append(ddKeys(t), "--rules", rules, "--compare", changed, "--incidents", inc, "--sweep-changed")...)
	if code != 0 || !strings.Contains(out, "Checkout latency") || !strings.Contains(out, "← the change") || !strings.Contains(out, "← before the change") {
		t.Errorf("sweep changed: exit %d\n%s%s", code, out, errs)
	}
}

// A monitor's room is its threshold's alone: it has no "for" to lengthen.
func TestDatadogRoom(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Slow, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	code, out, errs := ddRun(t, &ddStand{}, append(ddKeys(t), "--rules", rules, "--incidents", inc, "--room", "--json")...)
	var rep struct {
		Rooms []struct {
			ByFor    any `json:"by_for"`
			ByNumber []struct {
				Bound, Most float64
			} `json:"by_number"`
		} `json:"rooms"`
	}
	if err := json.Unmarshal([]byte(out), &rep); code != 0 || err != nil {
		t.Fatalf("exit %d %v\n%s%s", code, err, out, errs)
	}
	if len(rep.Rooms) != 1 || rep.Rooms[0].ByFor != nil || len(rep.Rooms[0].ByNumber) != 1 ||
		rep.Rooms[0].ByNumber[0].Bound != 5 || rep.Rooms[0].ByNumber[0].Most <= 5 {
		t.Errorf("%s", out)
	}
}

// What is said before a run counts the types asked too, and names only what
// the run takes to ask less.
func TestDatadogSaid(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Slow, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	changed := write(t, "changed.json", strings.ReplaceAll(strings.ReplaceAll(ddMonitors, "> 5", "> 6"), `"critical": 5`, `"critical": 6`))
	base := []string{"--rules", rules, "--incidents", inc}
	for _, c := range []struct {
		args      []string
		has, hasn string
	}{
		{nil, "--extras-timeout 0 skips them", "--sweep-changed"},
		{[]string{"--room"}, "ask as many again or more", "--extras-timeout"},
		{[]string{"--compare", changed}, "their metrics' types 1 times", "--extras-timeout"},
		{[]string{"--compare", changed, "--room"}, "ask as many again or more", "--extras-timeout"},
		{[]string{"--extras-timeout", "0"}, "their metrics' types 1 times", "as many again"},
	} {
		_, _, errs := ddRun(t, &ddStand{}, append(append(ddKeys(t), base...), c.args...)...)
		if !strings.Contains(errs, c.has) || strings.Contains(errs, c.hasn) {
			t.Errorf("%v: want %q and not %q in\n%s", c.args, c.has, c.hasn, errs)
		}
	}
}

// With no rate given a run goes at half the limit the answers say, and
// says so.
func TestDatadogNoRate(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Slow, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	keys := ddKeys(t)
	d := &ddStand{}
	code, _, errs := ddRun(t, d, append(keys[:len(keys)-2], "--rules", rules, "--incidents", inc)...)
	if code != 0 || d.posts == 0 || !strings.Contains(errs, "at half the rate limit Datadog's answers say, or 600 an hour") {
		t.Errorf("exit %d, %d queries:\n%s", code, d.posts, errs)
	}
}

// Datadog's 429s are said as Datadog's, not as the history's.
func TestDatadogTooMany(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Slow, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	code, _, errs := ddRun(t, &ddStand{refuse: 1}, append(ddKeys(t), "--rules", rules, "--incidents", inc)...)
	if code != 0 || !strings.Contains(errs, "Datadog answered 1 requests with HTTP 429") || !strings.Contains(errs, "--datadog-max-rate keeps") || strings.Contains(errs, "the history answered") {
		t.Errorf("exit %d\n%s", code, errs)
	}
}

// A monitor's firings with no record are told as a monitor's.
func TestDatadogUnrecorded(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Other, start: \"2026-11-01T20:00:00Z\", end: \"2026-11-01T21:00:00Z\"}\n")
	_, out, errs := ddRun(t, &ddStand{}, append(ddKeys(t), "--rules", rules, "--incidents", inc, "--noisy-firings", "1", "--json")...)
	var rep struct {
		Unrecorded []struct{ Monitor bool } `json:"unrecorded"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil || len(rep.Unrecorded) != 1 || !rep.Unrecorded[0].Monitor {
		t.Errorf("%v\n%s%s", err, out, errs)
	}
}

// Without --datadog nothing is asked of Datadog and monitors aren't read, as
// before Lapilli read them.
func TestNoDatadogAsBefore(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	dir := t.TempDir()
	rules := []byte("groups:\n  - name: g\n    rules:\n      - {alert: CheckoutErrors, expr: errors > 5}\n")
	if err := os.WriteFile(filepath.Join(dir, "rules.yaml"), rules, 0o600); err != nil {
		t.Fatal(err)
	}
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: x, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	d := &ddStand{}
	args := []string{"--prometheus", "http://p", "--rules", dir, "--incidents", inc, "--json"}
	code, before, errsBefore := ddRun(t, d, args...)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, errsBefore)
	}
	if err := os.WriteFile(filepath.Join(dir, "monitors.json"), []byte(ddMonitors), 0o600); err != nil {
		t.Fatal(err)
	}
	code, after, errs := ddRun(t, d, args...)
	if code != 0 || strings.Contains(after, "Checkout latency") || d.posts+d.gets != 0 {
		t.Errorf("exit %d, asked %d\n%s%s", code, d.posts+d.gets, after, errs)
	}
	var a, b struct{ Rules, Incidents any }
	if json.Unmarshal([]byte(before), &a) != nil || json.Unmarshal([]byte(after), &b) != nil || fmt.Sprint(a) != fmt.Sprint(b) {
		t.Errorf("the verdict changed:\n%s\n%s", before, after)
	}
}

func TestDatadogFlags(t *testing.T) {
	rules := write(t, "monitors.json", ddMonitors)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: x, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	keys := ddKeys(t)
	with := func(a ...string) []string {
		return append(append([]string{"--rules", rules, "--incidents", inc}, keys...), a...)
	}
	for want, args := range map[string][]string{
		"one of Datadog's sites":               with("--datadog", "https://api.example.com"),
		"goes with --datadog":                  {"--rules", rules, "--incidents", inc, "--datadog-step", "10s"},
		"want 10s":                             with("--datadog-step", "5s"),
		"requests an hour":                     with("--datadog-max-rate", "0"),
		"--datadog-api-key-file":               {"--rules", rules, "--incidents", inc, "--datadog", "https://api.datadoghq.com"},
		"--datadog replays Datadog's monitors": append([]string{"--firings", inc, "--incidents", inc}, keys...),
	} {
		code, _, errs := ddRun(t, &ddStand{}, args...)
		if code != 2 || !strings.Contains(errs, want) {
			t.Errorf("%v: exit %d, %q, want %q", args, code, errs, want)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run(append([]string{"serve", "--rules", rules, "--prometheus", "http://p"}, keys...), &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "--alarms SOURCE=URL, the same URL as --datadog's") {
		t.Errorf("serve: exit %d, %q", code, stderr.String())
	}
}

// The replay's firings and datadog.sh's, of one monitor, are tied: one rule
// name, the same labels, by the monitor's ID.
func TestDatadogCheckReplay(t *testing.T) {
	for _, tool := range []string{"sh", "curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("needs " + tool)
		}
	}
	event := func(id, status, at string) map[string]any {
		return map[string]any{"id": id, "type": "event", "attributes": map[string]any{"timestamp": at, "attributes": map[string]any{
			"monitor_id": 7, "priority": "2", "status": status, "monitor_groups": []string{"host:h1"},
			"monitor": map[string]any{"id": 7, "name": "Checkout latency", "templated_name": "Checkout latency", "tags": []string{"team:a"}}}}}
	}
	events := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			event("1", "error", "2026-11-01T02:01:00Z"), event("2", "ok", "2026-11-01T03:01:00Z")}, "meta": map[string]any{}})
	}))
	defer events.Close()
	cmd := exec.Command("sh", "../../recipes/firings/datadog.sh")
	cmd.Env = append(os.Environ(), "DATADOG_API="+events.URL, "DATADOG_API_KEY_FILE="+write(t, "api", "key1\n"),
		"DATADOG_APP_KEY_FILE="+write(t, "app", "app1\n"), "DATADOG_TOKEN_FILE=", "SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-02T00:00:00Z")
	recorded, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	history := write(t, "history.jsonl", string(recorded))
	code, out, errs := ddRun(t, &ddStand{}, append(ddKeys(t), "--rules", write(t, "monitors.json", ddMonitors), "--check-replay", "--check-firings", history, "--json")...)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errs)
	}
	var check struct{ Replayed, Real, Alike int }
	if err := json.Unmarshal([]byte(out), &check); err != nil || check.Replayed != 1 || check.Real != 1 || check.Alike != 1 {
		t.Errorf("%v\n%s\n%s", err, recorded, out)
	}
}

// A monitor's sweep is of one threshold and no "for", so --sweep-grid has
// nothing to add: the same rows and requests. The threshold swept is the one a
// firing starts at, the warning one, and --sweep-changed sets the number the
// change had beside its new one.
func TestDatadogSweepGrid(t *testing.T) {
	two := strings.ReplaceAll(ddMonitors, `"critical": 5`, `"critical": 20, "warning": 5`)
	two = strings.ReplaceAll(two, "> 5", "> 20")
	rules := write(t, "monitors.json", two)
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Slow, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	changed := write(t, "changed.json", strings.ReplaceAll(two, `"warning": 5`, `"warning": 8`))
	for _, args := range [][]string{
		{"--sweep", "Checkout latency"},
		{"--compare", changed, "--sweep-changed"},
	} {
		args = append([]string{"--rules", rules, "--incidents", inc}, args...)
		cross, grid := &ddStand{}, &ddStand{}
		code, out, errs := ddRun(t, cross, append(ddKeys(t), args...)...)
		if code != 0 {
			t.Fatalf("%v: exit %d\n%s%s", args, code, out, errs)
		}
		gcode, gout, gerrs := ddRun(t, grid, append(ddKeys(t), append(args, "--sweep-grid")...)...)
		if gcode != 0 || gout != out || grid.posts != cross.posts {
			t.Errorf("%v with --sweep-grid: exit %d, %d posts for %d\n%s\nwithout:\n%s%s", args, gcode, grid.posts, cross.posts, gout, out, gerrs)
		}
		// The warning threshold's numbers, not the critical one's (20).
		if strings.Contains(out, "cross") || !strings.Contains(out, "5.3") || strings.Contains(out, "\n20 ") {
			t.Errorf("%v: %s", args, out)
		}
	}
	// --compare's file is the rule before, warning 8; --rules has 5.
	_, out, _ := ddRun(t, &ddStand{}, append(ddKeys(t), "--rules", rules, "--incidents", inc, "--compare", changed, "--sweep-changed", "--sweep-grid")...)
	marked := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if row, mark, ok := strings.Cut(l, "← "); ok {
			marked[mark] = strings.Fields(row)[0]
		}
	}
	if marked["the change"] != "5" || marked["before the change"] != "8" {
		t.Errorf("%v\n%s", marked, out)
	}
}
