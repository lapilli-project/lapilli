package firing

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The recipes for Datadog's monitors and New Relic's alert conditions, run
// against servers standing in for their APIs, answering as their
// documentation shows.

// keyFiles writes each key to a file of its own, a line ending it, and
// gives their paths.
func keyFiles(t *testing.T, keys ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, k := range keys {
		p := filepath.Join(dir, fmt.Sprintf("key-%d", i))
		if err := os.WriteFile(p, []byte(k+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func TestDatadogRecipe(t *testing.T) {
	needTools(t)
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		auth := r.Header.Get("DD-API-KEY") + " " + r.Header.Get("DD-APPLICATION-KEY")
		if b := r.Header.Get("Authorization"); b != "" {
			auth = b
		}
		mu.Lock()
		asked = append(asked, auth)
		mu.Unlock()
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/events" || q.Get("filter[query]") != "@monitor.id:*" ||
			q.Get("sort") != "timestamp" || q.Get("page[limit]") != "1000" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		// From a day before SINCE, to know which monitors were on already,
		// to now, in milliseconds.
		if q.Get("filter[from]") != "1793404800000" {
			t.Errorf("filter[from] %q", q.Get("filter[from]"))
		}
		if _, err := strconv.ParseInt(q.Get("filter[to]"), 10, 64); err != nil {
			t.Errorf("filter[to] %q", q.Get("filter[to]"))
		}
		page := "datadog-1.json"
		if q.Get("page[cursor]") == "page-2" {
			page = "datadog-2.json"
		}
		b, _ := os.ReadFile(recipes + "testdata/" + page)
		w.Write(b)
	}))
	defer srv.Close()
	keys := keyFiles(t, "key1", "app1", "tok1")
	shop := map[string]string{"alarm_id": "1001", "severity": "P2", "env": "prod", "team": "shop"}
	with := func(l map[string]string, k, v string) map[string]string {
		m := map[string]string{k: v}
		for k, v := range l {
			m[k] = v
		}
		return m
	}
	for _, auth := range [][]string{
		{"DATADOG_TOKEN_FILE=", "DATADOG_API_KEY_FILE=" + keys[0], "DATADOG_APP_KEY_FILE=" + keys[1]},
		{"DATADOG_TOKEN_FILE=" + keys[2]},
	} {
		got := runRecipe(t, "datadog.sh", append(auth, "DATADOG_API="+srv.URL, "SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z")...)
		// Queue backlog triggered the day before and notified again in the
		// period: on already, left out. One group's firing is from its first
		// error, notified again, to its ok, whose time is in RFC 3339 only;
		// the other's from its warn, through its error, to its ok. The
		// monitor's name is the one before its template variables are
		// filled in. The group's service, not the monitor's tag; a tag of
		// no value, and one over 256 bytes, left out. Disk full is still
		// on, its priority a legacy one; CPU high's event names two hosts,
		// so neither; Login errors triggered after UNTIL.
		wantFirings(t, got,
			Firing{Rule: "Checkout 5xx on {{service.name}}", Labels: with(shop, "service", "checkout"),
				Start: ts("2026-11-02T03:10:00.25Z"), End: ts("2026-11-02T03:40:00Z")},
			Firing{Rule: "Checkout 5xx on {{service.name}}", Labels: with(shop, "service", "cart"),
				Start: ts("2026-11-03T05:00:00Z"), End: ts("2026-11-03T05:30:00Z")},
			Firing{Rule: "Disk full", Labels: map[string]string{"alarm_id": "4004"}, Start: ts("2026-11-04T01:00:00Z")},
			Firing{Rule: "CPU high", Labels: map[string]string{"alarm_id": "6006", "severity": "P5"},
				Start: ts("2026-11-05T00:00:00Z"), End: ts("2026-11-05T00:05:00Z")})
	}
	if want := []string{"key1 app1", "key1 app1", "Bearer tok1", "Bearer tok1"}; strings.Join(asked, ",") != strings.Join(want, ",") {
		t.Errorf("signed in as %q, want %q", asked, want)
	}
}

// An event of a monitor with no priority says 5, as one of P5 does, and its
// monitor 0: no severity. As an account wrote them on 2026-12-22.
func TestDatadogNoPriority(t *testing.T) {
	event := func(id int, monitor string) string {
		return fmt.Sprintf(`{"id": "e%d", "type": "event", "attributes": {"timestamp": "2026-11-02T03:58:35Z", "attributes": {
			"monitor": {"id": %d, "name": "M%d", "templated_name": "M%d"%s}, "monitor_groups": ["node:a"], "monitor_id": %d,
			"priority": "5", "status": "error", "timestamp": 1793591915000}}}`, id, id, id, id, monitor, id)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"data": [%s, %s]}`, event(1, `, "priority": 0`), event(2, `, "priority": 5`))
	}))
	defer srv.Close()
	got := runRecipe(t, "datadog.sh", "DATADOG_TOKEN_FILE="+keyFiles(t, "tok1")[0], "DATADOG_API="+srv.URL,
		"SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z")
	wantFirings(t, got,
		Firing{Rule: "M1", Labels: map[string]string{"alarm_id": "1", "node": "a"}, Start: ts("2026-11-02T03:58:35Z")},
		Firing{Rule: "M2", Labels: map[string]string{"alarm_id": "2", "node": "a", "severity": "P5"}, Start: ts("2026-11-02T03:58:35Z")})
}

// A group that goes to No Data writes an event of status error, as an Alert
// does: it fires nothing, and ends no firing.
func TestDatadogNoDataEvent(t *testing.T) {
	event := func(id int, group, at, status, state string) string {
		return fmt.Sprintf(`{"id": "e%d", "type": "event", "attributes": {"attributes": {
			"monitor": {"id": 7, "name": "M", "templated_name": "M", "priority": 0, "transition": {"destination_state": "%s"}},
			"monitor_groups": ["node:%s"], "monitor_id": 7, "status": "%s", "timestamp": %d}}}`, id, state, group, status, ts(at).UnixMilli())
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"data": [%s]}`, strings.Join([]string{
			event(1, "a", "2026-11-02T03:00:00Z", "error", "No Data"),
			event(2, "b", "2026-11-02T03:00:00Z", "error", "Alert"),
			event(3, "b", "2026-11-02T03:20:00Z", "error", "No Data"),
			event(4, "a", "2026-11-02T03:30:00Z", "ok", "OK"),
			event(5, "b", "2026-11-02T03:40:00Z", "ok", "OK")}, ","))
	}))
	defer srv.Close()
	got := runRecipe(t, "datadog.sh", "DATADOG_TOKEN_FILE="+keyFiles(t, "tok1")[0], "DATADOG_API="+srv.URL,
		"SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z")
	wantFirings(t, got,
		Firing{Rule: "M", Labels: map[string]string{"alarm_id": "7", "node": "b"}, Start: ts("2026-11-02T03:00:00Z"), End: ts("2026-11-02T03:40:00Z")})
}

// nrqlQuery is the query newrelic.sh asks NerdGraph, and the millisecond
// it pages from.
var nrqlQuery = regexp.MustCompile(`^\{ actor \{ account\(id: 1234567\) \{ nrql\(query: "SELECT \* FROM NrAiIncident WHERE event IN \('open', 'close', 'Open', 'Close'\) SINCE ([0-9]+) UNTIL ([0-9]+) ORDER BY timestamp ASC LIMIT 1000"\) \{ results \} \} \} \}$`)

// nerdGraph stands in for NerdGraph, answering each query with page, the
// results by the millisecond asked from.
func nerdGraph(t *testing.T, page func(since string) []any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query string `json:"query"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" || r.Header.Get("API-Key") != "NRAK-TEST" ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s %q", r.Method, r.URL.Path, r.Header.Get("API-Key"))
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		m := nrqlQuery.FindStringSubmatch(body.Query)
		if m == nil {
			t.Errorf("query %q", body.Query)
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"actor": map[string]any{"account": map[string]any{
			"nrql": map[string]any{"results": page(m[1])}}}}})
	}))
}

// results reads a page of NerdGraph's NRQL results from testdata.
func results(t *testing.T, name string) []any {
	t.Helper()
	var p struct {
		Data struct {
			Actor struct {
				Account struct {
					NRQL struct {
						Results []any `json:"results"`
					} `json:"nrql"`
				} `json:"account"`
			} `json:"actor"`
		} `json:"data"`
	}
	b, err := os.ReadFile(recipes + "testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p.Data.Actor.Account.NRQL.Results
}

func TestNewRelicRecipe(t *testing.T) {
	needTools(t)
	first, second := results(t, "newrelic-1.json"), results(t, "newrelic-2.json")
	srv := nerdGraph(t, func(since string) []any {
		switch since {
		case "1793487600000": // an hour before SINCE
			// A full page: the rest of it events of incidents opened
			// before, closing at its last millisecond.
			page := append([]any{}, first...)
			for i := len(page); i < 1000; i++ {
				page = append(page, map[string]any{"incidentId": fmt.Sprintf("before-%d", i), "event": "close", "timestamp": 1793591070000})
			}
			return page
		case "1793591070000": // the last page's last millisecond, read again
			return second
		}
		t.Errorf("since %s", since)
		return nil
	})
	defer srv.Close()
	keys := keyFiles(t, "NRAK-TEST")
	got := runRecipe(t, "newrelic.sh", "NEW_RELIC_API="+srv.URL+"/graphql", "NEW_RELIC_API_KEY_FILE="+keys[0],
		"NEW_RELIC_ACCOUNT_ID=1234567", "SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z")
	shop := map[string]string{"alarm_id": "685305", "severity": "critical", "policy": "Shop", "entity": "checkout-api",
		"service": "checkout", "team": "shop"}
	// Queue depth's first incident opened before SINCE: left out, though it
	// closed in the period. A tag of two lines is left out. Host not
	// reporting has no entity, so its target is named, and is still open.
	// The third opened half a second before its event was written: from
	// when it opened. The last opened before UNTIL, its event written after;
	// one opened after UNTIL is the next period's.
	wantFirings(t, got,
		Firing{Rule: "Checkout errors", Labels: shop, Start: ts("2026-11-02T03:10:00Z"), End: ts("2026-11-02T03:44:30Z")},
		Firing{Rule: "Host not reporting", Labels: map[string]string{"alarm_id": "701", "severity": "high", "policy": "Infra", "entity": "web-7"},
			Start: ts("2026-11-03T01:00:00Z")},
		Firing{Rule: "Checkout errors", Labels: shop, Start: ts("2026-11-04T08:59:59.5Z"), End: ts("2026-11-04T09:20:00Z")},
		Firing{Rule: "Queue depth", Labels: map[string]string{"alarm_id": "700", "severity": "high", "policy": "Data"},
			Start: ts("2026-11-07T23:59:59.9Z")})
}

// TestNewRelicRecipeEventSpellings: event written Open and Close, as
// NrAiIncident's attribute reference has it, and open and close, are read
// alike.
func TestNewRelicRecipeEventSpellings(t *testing.T) {
	needTools(t)
	srv := nerdGraph(t, func(string) []any {
		return []any{
			map[string]any{"incidentId": "a", "event": "Open", "timestamp": 1793589000000, "conditionName": "c"},
			map[string]any{"incidentId": "a", "event": "Close", "timestamp": 1793589600000},
			map[string]any{"incidentId": "b", "event": "open", "timestamp": 1793592600000, "conditionName": "c"},
			map[string]any{"incidentId": "b", "event": "close", "timestamp": 1793593200000},
		}
	})
	defer srv.Close()
	keys := keyFiles(t, "NRAK-TEST")
	got := runRecipe(t, "newrelic.sh", "NEW_RELIC_API="+srv.URL+"/graphql", "NEW_RELIC_API_KEY_FILE="+keys[0],
		"NEW_RELIC_ACCOUNT_ID=1234567", "SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z")
	wantFirings(t, got,
		Firing{Rule: "c", Labels: map[string]string{}, Start: ts("2026-11-02T03:10:00Z"), End: ts("2026-11-02T03:20:00Z")},
		Firing{Rule: "c", Labels: map[string]string{}, Start: ts("2026-11-02T04:10:00Z"), End: ts("2026-11-02T04:20:00Z")})
}

// TestVendorRecipesFailLoudly: an answer that is refused, or that can't be
// read, or might hold part of the history only, stops a recipe with
// nothing written, and what it says on stderr holds no key.
func TestVendorRecipesFailLoudly(t *testing.T) {
	needTools(t)
	keys := keyFiles(t, "key1", "app1", "NRAK-TEST")
	dd := []string{"DATADOG_TOKEN_FILE=", "DATADOG_API_KEY_FILE=" + keys[0], "DATADOG_APP_KEY_FILE=" + keys[1],
		"SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z"}
	nr := []string{"NEW_RELIC_API_KEY_FILE=" + keys[2], "NEW_RELIC_ACCOUNT_ID=1234567",
		"SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z"}
	event := func(ms int64) string {
		return fmt.Sprintf(`{"id": "e", "attributes": {"attributes": {"monitor_id": 1, "status": "error", "timestamp": %d}}}`, ms)
	}
	row := func(open int64) map[string]any {
		return map[string]any{"incidentId": "i", "event": "open", "timestamp": 1793589000000, "openTime": open, "conditionName": "c"}
	}
	full := func(ms int64) string {
		rows := make([]any, 1000)
		for i := range rows {
			rows[i] = map[string]any{"incidentId": fmt.Sprint(i), "event": "close", "timestamp": ms}
		}
		b, _ := json.Marshal(map[string]any{"data": map[string]any{"actor": map[string]any{"account": map[string]any{"nrql": map[string]any{"results": rows}}}}})
		return string(b)
	}
	nrql := func(rows ...any) string {
		b, _ := json.Marshal(map[string]any{"data": map[string]any{"actor": map[string]any{"account": map[string]any{"nrql": map[string]any{"results": rows}}}}})
		return string(b)
	}
	for _, c := range []struct {
		name, script string
		code         int
		answer       string
		env          []string
		says         string
	}{
		{"refused", "datadog.sh", 403, `{"errors": ["Forbidden"]}`, dd, "403"},
		{"warnings", "datadog.sh", 200, `{"data": [], "meta": {"warnings": [{"code": "unknown_index", "title": "One or several indexes are missing or invalid."}]}}`, dd, "in part only"},
		{"not events", "datadog.sh", 200, `{"data": "events"}`, dd, "isn't a list of events"},
		{"not JSON", "datadog.sh", 200, `<html>`, dd, "isn't a list of events"},
		{"same page", "datadog.sh", 200, `{"data": [` + event(1793589000000) + `], "meta": {"page": {"after": "again"}}}`, dd, "the same page again"},
		{"pages", "datadog.sh", 200, `{"data": [` + event(1793589000000) + `], "meta": {"page": {"after": "next"}}}`, append([]string{"MAX_PAGES=1"}, dd...), "more than 1 pages"},
		{"seconds", "datadog.sh", 200, `{"data": [` + event(1793589000) + `]}`, dd, "no time in milliseconds"},
		// What the API says is said as JSON: no escape reaches a terminal.
		{"escapes", "datadog.sh", 200, `{"data": [{"id": "e", "attributes": {"timestamp": "\u001b]0;owned\u0007",
			"attributes": {"monitor_id": 1, "status": "error"}}}]}`, dd, `not a time: "\u001b]0;owned\u0007"`},
		{"refused", "newrelic.sh", 403, `{"errors": [{"message": "Forbidden"}]}`, nr, "403"},
		{"errors", "newrelic.sh", 200, `{"data": {"actor": {"account": null}}, "errors": [{"message": "Invalid query"}]}`, nr, `NerdGraph says ["Invalid query"]`},
		{"no results", "newrelic.sh", 200, `{"data": {"actor": {"account": {"nrql": null}}}}`, nr, "no NRQL results"},
		{"not JSON", "newrelic.sh", 200, `<html>`, nr, "isn't JSON"},
		{"one millisecond", "newrelic.sh", 200, full(1793487600000), nr, "more than 1000 events in one millisecond"},
		{"pages", "newrelic.sh", 200, full(1793589000000), append([]string{"MAX_PAGES=1"}, nr...), "more than 1 pages"},
		{"seconds", "newrelic.sh", 200, nrql(row(1793589000)), nr, "no time in milliseconds"},
		{"an event that isn't a word", "newrelic.sh", 200, nrql(map[string]any{"incidentId": "a", "event": 5, "timestamp": 1793589000000}), nr, "an event that isn't NrAiIncident's"},
		{"escapes", "newrelic.sh", 200, nrql(map[string]any{"incidentId": "\u001b]0;owned\u0007", "event": "open", "timestamp": 1793589000000,
			"openTime": "soon", "conditionName": "c"}), nr, `incident "\u001b]0;owned\u0007": its openTime is no time`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.code)
			w.Write([]byte(c.answer))
		}))
		api := "DATADOG_API=" + srv.URL
		if c.script == "newrelic.sh" {
			api = "NEW_RELIC_API=" + srv.URL + "/graphql"
		}
		cmd := exec.Command("sh", recipes+c.script)
		cmd.Env = append(append(os.Environ(), api), c.env...)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		srv.Close()
		if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("%s %s: %v, wrote %q, said %q", c.script, c.name, err, stdout.String(), stderr.String())
		}
		if strings.ContainsAny(stderr.String(), "\x1b\x07") {
			t.Errorf("%s %s said a control character: %q", c.script, c.name, stderr.String())
		}
		for _, k := range []string{"key1", "app1", "NRAK-TEST"} {
			if strings.Contains(stderr.String(), k) {
				t.Errorf("%s %s said the key: %q", c.script, c.name, stderr.String())
			}
		}
	}
}

// TestVendorRecipesKeepKeysOutOfArguments: the keys go to curl on stdin,
// where ps doesn't show them, not among its arguments.
func TestVendorRecipesKeepKeysOutOfArguments(t *testing.T) {
	needTools(t)
	keys := keyFiles(t, "key1", "app1", "NRAK-TEST")
	for _, c := range []struct {
		script string
		env    []string
		stdin  string
	}{
		{"datadog.sh", []string{"DATADOG_TOKEN_FILE=", "DATADOG_API_KEY_FILE=" + keys[0], "DATADOG_APP_KEY_FILE=" + keys[1],
			"SINCE=2026-11-01T00:00:00Z"}, "DD-API-KEY: key1\nDD-APPLICATION-KEY: app1\n"},
		{"newrelic.sh", []string{"NEW_RELIC_API_KEY_FILE=" + keys[2], "NEW_RELIC_ACCOUNT_ID=1234567",
			"SINCE=2026-11-01T00:00:00Z"}, "API-Key: NRAK-TEST\n"},
	} {
		path, calls := fakeCLI(t, "curl", `cat >"$(dirname "$0")/stdin"; echo 'denied' >&2; exit 22`)
		cmd := exec.Command("sh", recipes+c.script)
		cmd.Env = append(append(os.Environ(), "PATH="+path), c.env...)
		out, err := cmd.Output()
		if err == nil || len(out) != 0 {
			t.Errorf("%s: curl failed, but %v, wrote %q", c.script, err, out)
		}
		args, _ := os.ReadFile(calls)
		stdin, _ := os.ReadFile(filepath.Join(filepath.Dir(calls), "stdin"))
		if len(args) == 0 || strings.Contains(string(args), "key1") || strings.Contains(string(args), "app1") || strings.Contains(string(args), "NRAK") {
			t.Errorf("%s: curl's arguments %q", c.script, args)
		}
		if string(stdin) != c.stdin {
			t.Errorf("%s: curl's stdin %q, want %q", c.script, stdin, c.stdin)
		}
	}
}

// TestVendorRecipesRefuse: what isn't a time, a site, an account, a region,
// https or a key is refused before the API is asked, and the refusal says
// why.
func TestVendorRecipesRefuse(t *testing.T) {
	needTools(t)
	keys := keyFiles(t, "key1", "app1", "NRAK-TEST", "two\nlines")
	dd := []string{"DATADOG_TOKEN_FILE=", "DATADOG_API_KEY_FILE=" + keys[0], "DATADOG_APP_KEY_FILE=" + keys[1]}
	nr := []string{"NEW_RELIC_API_KEY_FILE=" + keys[2], "NEW_RELIC_ACCOUNT_ID=1234567"}
	for _, c := range []struct {
		script string
		env    []string
		says   string
	}{
		{"datadog.sh", append([]string{"SINCE=2026-11-01"}, dd...), "is not a time"},
		{"datadog.sh", append([]string{"SINCE=2026-11-01T00:00:00Z\n&page[cursor]=x"}, dd...), "is not a time"},
		{"datadog.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "DATADOG_SITE=datadoghq.com/x"}, dd...), "is not a site"},
		{"datadog.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "DATADOG_SITE=datadoghq.com\nexample.com"}, dd...), "is not a site"},
		{"datadog.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "DATADOG_API=http://example.com"}, dd...), "is not https"},
		{"datadog.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "DATADOG_API=http://localhost:1@example.com"}, dd...), "before @, refused"},
		{"datadog.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "DATADOG_API=https://user:s3cret@api.datadoghq.com"}, dd...), "before @, refused"},
		{"datadog.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "MAX_PAGES=all"}, dd...), "MAX_PAGES"},
		{"datadog.sh", []string{"SINCE=2026-11-01T00:00:00Z", "DATADOG_TOKEN_FILE=" + keys[3]}, "doesn't hold a key"},
		{"datadog.sh", []string{"SINCE=2026-11-01T00:00:00Z", "DATADOG_TOKEN_FILE=", "DATADOG_API_KEY_FILE=" + keys[0], "DATADOG_APP_KEY_FILE=" + keys[3]}, "doesn't hold a key"},
		{"newrelic.sh", append([]string{"SINCE=2026-11-01"}, nr...), "is not a time"},
		{"newrelic.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "UNTIL=now"}, nr...), "is not a time"},
		{"newrelic.sh", []string{"SINCE=2026-11-01T00:00:00Z", "NEW_RELIC_API_KEY_FILE=" + keys[2], "NEW_RELIC_ACCOUNT_ID=1) { x"}, "is not an account id"},
		{"newrelic.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "NEW_RELIC_REGION=moon"}, nr...), "is us, eu or jp"},
		{"newrelic.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "NEW_RELIC_API=http://example.com/graphql"}, nr...), "is not https"},
		{"newrelic.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "NEW_RELIC_API=https://user:s3cret@api.newrelic.com/graphql"}, nr...), "before @, refused"},
		{"newrelic.sh", append([]string{"SINCE=2026-11-01T00:00:00Z", "MAX_PAGES=all"}, nr...), "MAX_PAGES"},
		{"newrelic.sh", []string{"SINCE=2026-11-01T00:00:00Z", "NEW_RELIC_ACCOUNT_ID=1234567", "NEW_RELIC_API_KEY_FILE=" + keys[3]}, "doesn't hold a key"},
	} {
		path, calls := fakeCLI(t, "curl", "echo '{}'")
		cmd := exec.Command("sh", recipes+c.script)
		cmd.Env = append(append(os.Environ(), "PATH="+path), c.env...)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		_, called := os.Stat(calls)
		if err == nil || stdout.Len() != 0 || called == nil || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("%s %q: %v, wrote %q, said %q, curl called: %v", c.script, c.env, err, stdout.String(), stderr.String(), called == nil)
		}
		if strings.Contains(stderr.String(), "lines") || strings.Contains(stderr.String(), "s3cret") {
			t.Errorf("%s %q said what the key file or the API's URL holds: %q", c.script, c.env, stderr.String())
		}
	}
}

// TestVendorRecipesWaitOut429: past a rate limit both APIs answer 429. Each
// recipe waits as the answer says (Datadog's X-RateLimit-Reset, the seconds
// until its limit resets, or a Retry-After), or else 5 seconds and twice as
// long each time; two minutes at most a wait, five waits a request and ten
// minutes in all a run, past which it stops with nothing written. sleep
// stands in, so the waits are counted, not waited.
func TestVendorRecipesWaitOut429(t *testing.T) {
	needTools(t)
	keys := keyFiles(t, "key1", "app1", "NRAK-TEST")
	dd := []string{"DATADOG_TOKEN_FILE=", "DATADOG_API_KEY_FILE=" + keys[0], "DATADOG_APP_KEY_FILE=" + keys[1],
		"SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z"}
	nr := []string{"NEW_RELIC_API_KEY_FILE=" + keys[2], "NEW_RELIC_ACCOUNT_ID=1234567",
		"SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z"}
	empty := map[string]string{"datadog.sh": `{"data": []}`,
		"newrelic.sh": `{"data": {"actor": {"account": {"nrql": {"results": []}}}}}`}
	// limited answers 429 with these headers, a map a request in turn.
	type limited []map[string]string
	for _, c := range []struct {
		name, script string
		answers      limited
		ok           bool
		sleeps       string
	}{
		{"as it says", "datadog.sh", limited{{"X-RateLimit-Limit": "1000", "X-RateLimit-Period": "60", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "7"},
			{"Retry-After": "3", "X-RateLimit-Reset": "9"}, {}, {"X-RateLimit-Reset": "soon"}}, true, "7 3 5 10"},
		{"as it says", "newrelic.sh", limited{{}, {}, {"Retry-After": "2"}, {"Retry-After": "Fri, 31 Dec 1999 23:59:59 GMT"}}, true, "5 10 2 20"},
		{"two minutes at most", "datadog.sh", limited{{"X-RateLimit-Reset": "86400"}, {"Retry-After": "99999999999999999999"}}, true, "120 120"},
		// Decimal, not octal, whatever zeros lead.
		{"leading zeros", "datadog.sh", limited{{"Retry-After": "08"}, {"X-RateLimit-Reset": "09"}, {"Retry-After": "000"}, {"Retry-After": "0000000000120"}}, true, "8 9 0 120"},
		{"leading zeros", "newrelic.sh", limited{{"Retry-After": "08"}, {"Retry-After": "09"}, {"Retry-After": "00"}}, true, "8 9 0"},
		{"five waits", "datadog.sh", limited{{}, {}, {}, {}, {}, {}}, false, "5 10 20 40 80"},
		{"five waits", "newrelic.sh", limited{{}, {}, {}, {}, {}, {}}, false, "5 10 20 40 80"},
	} {
		var mu sync.Mutex
		asked := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			n := asked
			asked++
			mu.Unlock()
			if n < len(c.answers) {
				for k, v := range c.answers[n] {
					w.Header().Set(k, v)
				}
				http.Error(w, `{"errors": ["Too many requests"]}`, http.StatusTooManyRequests)
				return
			}
			w.Write([]byte(empty[c.script]))
		}))
		path, calls := fakeCLI(t, "sleep", ":")
		env := append([]string{"PATH=" + path, "DATADOG_API=" + srv.URL}, dd...)
		if c.script == "newrelic.sh" {
			env = append([]string{"PATH=" + path, "NEW_RELIC_API=" + srv.URL + "/graphql"}, nr...)
		}
		cmd := exec.Command("sh", recipes+c.script)
		cmd.Env = append(os.Environ(), env...)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		srv.Close()
		slept, _ := os.ReadFile(calls)
		if got := strings.Join(strings.Fields(string(slept)), " "); got != c.sleeps {
			t.Errorf("%s %s: slept %q, want %q", c.script, c.name, got, c.sleeps)
		}
		if c.ok && (err != nil || stdout.Len() != 0) {
			t.Errorf("%s %s: %v, wrote %q, said %q", c.script, c.name, err, stdout.String(), stderr.String())
		}
		if !c.ok && (err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "still says too many requests after 5 waits")) {
			t.Errorf("%s %s: %v, wrote %q, said %q", c.script, c.name, err, stdout.String(), stderr.String())
		}
		// Each 429 and, once they stop, the answer; or the sixth 429.
		want := len(c.answers) + 1
		if !c.ok {
			want = 6
		}
		mu.Lock()
		if asked != want {
			t.Errorf("%s %s: asked %d times, want %d", c.script, c.name, asked, want)
		}
		mu.Unlock()
	}

	// Ten minutes in all a run: each page of Datadog's answered 429 first,
	// two minutes asked for, the sixth wait isn't waited.
	var mu sync.Mutex
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n := asked
		asked++
		mu.Unlock()
		if n%2 == 0 {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprintf(w, `{"data": [{"id": "e%d", "attributes": {"attributes": {"monitor_id": 1, "status": "error", "timestamp": 1793589000000}}}], "meta": {"page": {"after": "page-%d"}}}`, n, n)
	}))
	defer srv.Close()
	path, calls := fakeCLI(t, "sleep", ":")
	cmd := exec.Command("sh", recipes+"datadog.sh")
	cmd.Env = append(append(os.Environ(), "PATH="+path, "DATADOG_API="+srv.URL), dd...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	slept, _ := os.ReadFile(calls)
	if got := strings.Join(strings.Fields(string(slept)), " "); err == nil || stdout.Len() != 0 || got != "120 120 120 120 120" ||
		!strings.Contains(stderr.String(), "after 5 waits, 600 seconds in all") {
		t.Errorf("ten minutes in all: %v, slept %q, wrote %q, said %q", err, got, stdout.String(), stderr.String())
	}
}
