package serve

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"lapilli.dev/internal/incident"
)

// requestLog keeps what a stand-in was asked, in order.
type requestLog struct {
	mu   sync.Mutex
	urls []string
}

func (a *requestLog) add(r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.urls = append(a.urls, r.URL.String())
}

func (a *requestLog) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.urls)
}

// shellsToTry are sh, and dash where it is installed.
func shellsToTry() []string {
	if _, err := exec.LookPath("dash"); err == nil {
		return []string{"sh", "dash"}
	}
	return []string{"sh"}
}

// tryRecipe runs a recipe and gives what it wrote, said, and how it ended.
func tryRecipe(shell, script string, env ...string) (string, string, error) {
	cmd := exec.Command(shell, recipes+script)
	cmd.Env = append(os.Environ(), env...)
	var out, said strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &said
	err := cmd.Run()
	return out.String(), said.String(), err
}

// serviceNow stands in for an instance's Table API: two pages, the first
// saying by its Link header, whose address is another's, that there is a next.
func serviceNow(t *testing.T, auth string, a *requestLog) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.add(r)
		if r.Header.Get("Authorization") != auth || r.URL.Path != "/api/now/table/incident" {
			http.Error(w, `{"error": {"message": "no"}}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-Total-Count", "5")
		if r.URL.Query().Get("sysparm_offset") == "0" {
			w.Header().Set("Link", `<https://elsewhere.invalid/api/now/table/incident?sysparm_offset=100>;rel="next",<https://elsewhere.invalid/x>;rel="last"`)
			w.Write(fixture(t, "servicenow-1.json"))
			return
		}
		w.Header().Set("Link", `<https://elsewhere.invalid/x>;rel="first"`)
		w.Write(fixture(t, "servicenow-2.json"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestServiceNowRecipe(t *testing.T) {
	parallel(t)
	needTools(t)
	// ana@example.com:snow secret, spaces and all.
	const basic = "Basic YW5hQGV4YW1wbGUuY29tOnNub3cgc2VjcmV0"
	label := func(s string) map[string][]string { return map[string][]string{"service": {s}} }
	for _, shell := range shellsToTry() {
		var a requestLog
		srv := serviceNow(t, basic, &a)
		// The account's time zone isn't this machine's either.
		out, said, err := tryRecipe(shell, "servicenow.sh", "TZ=Asia/Seoul", "SERVICENOW_URL="+srv.URL+"/", "SERVICENOW_USER=ana@example.com",
			"SERVICENOW_PASSWORD_FILE="+tokenFile(t, "snow secret"), "SINCE=2026-10-01", "SERVICENOW_QUERY=priority=1^ORpriority=2")
		if err != nil {
			t.Fatalf("%s: %v\n%s", shell, err, said)
		}
		wantIncidents(t, loadIncidents(t, out),
			incident.Incident{ID: "SNOW-127.0.0.1-INC0010001", Title: "Checkout errors", Start: utc("2026-10-28T03:01:00Z"), End: utc("2026-10-28T03:40:00Z"), Labels: label("checkout")},
			// No resolved_at: closed_at; no business_service: cmdb_ci.
			incident.Incident{ID: "SNOW-127.0.0.1-INC0010002", Title: "Payments slow", Start: utc("2026-10-29T10:00:00Z"), End: utc("2026-10-29T11:00:00Z"), Labels: label("payments-db")},
			incident.Incident{ID: "SNOW-127.0.0.1-INC0010004", Title: "Search down", Start: utc("2026-10-30T23:59:59Z"), Labels: label("search")})
		if want := "servicenow.sh: left out 1 canceled incidents\n"; said != want {
			t.Errorf("%s: said %q, want %q", shell, said, want)
		}
		urls := a.all()
		if len(urls) != 2 {
			t.Fatalf("%s: asked %v", shell, urls)
		}
		for i, u := range urls {
			r := httptest.NewRequest("GET", u, nil).URL.Query()
			if r.Get("sysparm_query") != "opened_at>=2026-09-30 00:00:00^priority=1^ORpriority=2^ORDERBYopened_at^ORDERBYsys_id" ||
				r.Get("sysparm_display_value") != "all" || r.Get("sysparm_limit") != "100" || r.Get("sysparm_offset") != strconv.Itoa(100*i) ||
				r.Get("sysparm_fields") != "sys_id,number,short_description,state,opened_at,resolved_at,closed_at,business_service,cmdb_ci" {
				t.Errorf("%s: request %d: %s", shell, i, u)
			}
		}
	}

	// A token, fields of the instance's own, and more labels.
	var a requestLog
	srv := serviceNow(t, "Bearer snow-token", &a)
	got, said := runRecipeSaid(t, "servicenow.sh", "SERVICENOW_URL="+srv.URL, "SERVICENOW_TOKEN_FILE="+tokenFile(t, "snow-token"),
		"SERVICENOW_START_FIELD=u_outage_start, opened_at", "SERVICENOW_END_FIELD=resolved_at", "SERVICENOW_LABELS=team=assignment_group,priority=priority,who=u_nobody")
	all := func(s, team string) map[string][]string {
		return map[string][]string{"service": {s}, "team": {team}, "priority": {"1 - Critical"}}
	}
	wantIncidents(t, got,
		incident.Incident{ID: "SNOW-127.0.0.1-INC0009999", Title: "Older", Start: utc("2026-09-30T23:00:00Z"), End: utc("2026-09-30T23:30:00Z"), Labels: all("checkout", "team-a")},
		incident.Incident{ID: "SNOW-127.0.0.1-INC0010001", Title: "Checkout errors", Start: utc("2026-10-28T02:50:00Z"), End: utc("2026-10-28T03:40:00Z"), Labels: all("checkout", "team-a")},
		incident.Incident{ID: "SNOW-127.0.0.1-INC0010002", Title: "Payments slow", Start: utc("2026-10-29T10:00:00Z"), Labels: all("payments-db", "team-b")},
		incident.Incident{ID: "SNOW-127.0.0.1-INC0010004", Title: "Search down", Start: utc("2026-10-30T22:00:00Z"), Labels: all("search", "team-a")})
	if !strings.Contains(said, "no incident has the field u_nobody") {
		t.Errorf("said %q", said)
	}
	// A service of one's own in place of the default's.
	got = runRecipe(t, "servicenow.sh", "SERVICENOW_URL="+srv.URL, "SERVICENOW_TOKEN_FILE="+tokenFile(t, "snow-token"), "SERVICENOW_LABELS=service=assignment_group", "SINCE=2026-10-30T00:00:00+09:00")
	if len(got) != 1 || fmt.Sprint(got[0].Labels) != "map[service:[team-a]]" {
		t.Errorf("service from assignment_group: %+v", got)
	}
}

// What an instance might answer that it shouldn't: each either stops the
// script with nothing written, or is left out and counted; none is said.
func TestServiceNowRecipeHostileAnswers(t *testing.T) {
	parallel(t)
	needTools(t)
	run := func(answer http.HandlerFunc, env ...string) (string, string, error) {
		srv := httptest.NewServer(answer)
		defer srv.Close()
		return tryRecipe("sh", "servicenow.sh", append([]string{"SERVICENOW_URL=" + srv.URL, "SERVICENOW_TOKEN_FILE=" + tokenFile(t, "snow-token")}, env...)...)
	}
	say := func(status int, body string, header ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for i := 0; i+1 < len(header); i += 2 {
				w.Header().Set(header[i], header[i+1])
			}
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}
	}
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		says   string
	}{
		"refused":           {say(401, `{"error": {"message": "User Not Authenticated"}}`), "ServiceNow answered 401"},
		"a redirect":        {say(302, "", "Location", "https://elsewhere.invalid/"), "ServiceNow answered 302"},
		"a page":            {say(200, "<html>hibernating</html>"), "not a list of incidents"},
		"result no list":    {say(200, `{"result": "secret-in-answer"}`), "not a list of incidents"},
		"two answers":       {say(200, `{"result": []} {"result": []}`), "not a list of incidents"},
		"no answer":         {say(200, ""), "not a list of incidents"},
		"records no object": {say(200, `{"result": ["secret-in-answer"]}`), "not a list of incidents"},
		"the same page": {say(200, `{"result": [{"sys_id": {"value": "a"}}]}`, "Link", `<x>;rel="next"`),
			"the API gave the same page again"},
		"nothing of what it counted": {say(200, `{"result": []}`, "X-Total-Count", "12"), "counted 12 incidents and gave none"},
		"too large":                  {say(200, `{"result": [], "x": "`+strings.Repeat("a", 16<<20)+`"}`), "(63)"}, // curl's own cap, on an answer that says its length
		"every one skipped": {say(200, `{"result": [{"sys_id": {"value": "a"}, "opened_at": {"value": "secret-in-answer"}}]}`),
			"every incident found was skipped"},
	} {
		out, said, err := run(c.answer)
		if err == nil || out != "" || !strings.Contains(said, c.says) || strings.Contains(said, "secret-in-answer") || strings.Contains(said, "snow-token") {
			t.Errorf("%s: %v, wrote %.200q, said %.500q", name, err, out, said)
		}
	}
	// Pages without end, each new: MAX_PAGES.
	n := 0
	out, said, err := run(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Link", `<x>;rel="next"`)
		fmt.Fprintf(w, `{"result": [{"sys_id": {"value": "s%d"}}]}`, n)
	}, "MAX_PAGES=3")
	if err == nil || out != "" || n != 3 || !strings.Contains(said, "more than 3 pages") {
		t.Errorf("no end of pages: %v, %d requests, said %q", err, n, said)
	}

	// Ids, a number shared, and values past bounds.
	long := strings.Repeat("é", 200)
	rows := []map[string]any{}
	for i, number := range []string{"INC1", "INC1", "a b\u001b]0;x", "", "$(reboot)"} {
		rows = append(rows, map[string]any{
			"sys_id": map[string]string{"value": "s" + strconv.Itoa(i)}, "number": map[string]string{"value": number},
			"opened_at": map[string]string{"value": "2026-10-28 03:01:00"}, "short_description": map[string]string{"value": long, "display_value": long},
			"business_service": map[string]string{"display_value": strings.Repeat("x", 300)},
		})
	}
	rows = append(rows, map[string]any{"sys_id": map[string]string{"value": "../.."}, "number": map[string]string{"value": "x/y"},
		"opened_at": map[string]string{"value": "2026-10-28 03:01:00"}})
	rows = append(rows, map[string]any{"sys_id": map[string]string{"value": "t1"}, "opened_at": map[string]string{"value": "2026-02-30 03:01:00"}},
		map[string]any{"sys_id": map[string]string{"value": "t2"}, "opened_at": map[string]string{"value": "2026-10-28"}},
		map[string]any{"sys_id": map[string]string{"value": "t3"}, "opened_at": map[string]string{"value": "2026-10-28 05:00:00"}, "resolved_at": map[string]string{"value": "2026-10-28 04:00:00"}})
	body, _ := json.Marshal(map[string]any{"result": rows})
	out, said, err = run(say(200, string(body)))
	if err != nil {
		t.Fatalf("%v\n%s", err, said)
	}
	var ids []string
	for _, i := range loadIncidents(t, out) {
		ids = append(ids, i.ID)
		if len([]rune(i.Title)) > 120 || len(i.Labels) != 0 {
			t.Errorf("%s: title of %d, labels %v", i.ID, len([]rune(i.Title)), i.Labels)
		}
	}
	if want := "SNOW-127.0.0.1-INC1 SNOW-127.0.0.1-s2 SNOW-127.0.0.1-s3 SNOW-127.0.0.1-s4 SNOW-127.0.0.1-t3"; strings.Join(ids, " ") != want {
		t.Errorf("ids %v, want %s\n%s", ids, want, said)
	}
	for _, want := range []string{"left out 1 incidents whose number another has", "no number or sys_id that reads as one (1)",
		"the start field opened_at holds something other than a time (1)", "the start field opened_at holds a date and no time (1)",
		"the end field resolved_at is before the start field opened_at (1)", "over 256 bytes"} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in %q", want, said)
		}
	}
	if strings.ContainsAny(said, "\x1b$") {
		t.Errorf("said what an incident holds: %q", said)
	}
}

// A setting that could send the secret elsewhere, or is wrong, stops the
// script before anything is asked.
func TestServiceNowRecipeHostileSettings(t *testing.T) {
	parallel(t)
	needTools(t)
	var a requestLog
	srv := serviceNow(t, "Bearer snow-token", &a)
	token := tokenFile(t, "snow-token")
	host := strings.TrimPrefix(srv.URL, "http://")
	for name, env := range map[string][]string{
		"a user in the URL":     {"SERVICENOW_URL=http://u:pw@" + host},
		"a query in the URL":    {"SERVICENOW_URL=" + srv.URL + "/?x=1"},
		"plain http":            {"SERVICENOW_URL=http://example.service-now.com"},
		"a localhost lookalike": {"SERVICENOW_URL=http://localhost.example.com"},
		"another scheme":        {"SERVICENOW_URL=file:///etc/passwd"},
		"PLAIN_HTTP":            {"PLAIN_HTTP=yes"},
		"both kinds":            {"SERVICENOW_USER=ana", "SERVICENOW_PASSWORD_FILE=" + token},
		"a user with a colon":   {"SERVICENOW_TOKEN_FILE=", "SERVICENOW_USER=a:b", "SERVICENOW_PASSWORD_FILE=" + token},
		"no password":           {"SERVICENOW_TOKEN_FILE=", "SERVICENOW_USER=ana"},
		"two lines of token":    {"SERVICENOW_TOKEN_FILE=" + tokenFile(t, "snow-token\nX-Other: 1")},
		"a SINCE":               {"SINCE=2026-10-01^ORactive=true"},
		"a day that isn't":      {"SINCE=2026-02-30"},
		"two lines of query":    {"SERVICENOW_QUERY=a=1\nb=2"},
		"a new query":           {"SERVICENOW_QUERY=priority=1^NQpriority=2"},
		"a new query first":     {"SERVICENOW_QUERY=NQpriority=2"},
		"a sort":                {"SERVICENOW_QUERY=priority=1^ORDERBYnumber"},
		"a sort downwards":      {"SERVICENOW_QUERY=priority=1^ORDERBYDESCnumber"},
		"a sort alone":          {"SERVICENOW_QUERY=ORDERBYnumber"},
		"an OR first":           {"SERVICENOW_QUERY=ORpriority=2"},
		"a ^ first":             {"SERVICENOW_QUERY=^priority=2"},
		"a field":               {"SERVICENOW_START_FIELD=a&sysparm_limit=1"},
		"a label":               {"SERVICENOW_LABELS=a b=c"},
		"MAX_PAGES":             {"MAX_PAGES=1; reboot"},
	} {
		out, said, err := tryRecipe("sh", "servicenow.sh", append([]string{"SERVICENOW_URL=" + srv.URL, "SERVICENOW_TOKEN_FILE=" + token}, env...)...)
		if err == nil || out != "" || strings.Contains(said, "snow-token") || strings.Contains(said, "u:pw") {
			t.Errorf("%s: %v, wrote %q, said %q", name, err, out, said)
		}
	}
	if got := a.all(); len(got) != 0 {
		t.Errorf("asked %v", got)
	}
	// A query's &, # and space stay in the query.
	runRecipe(t, "servicenow.sh", "SERVICENOW_URL="+srv.URL, "SERVICENOW_TOKEN_FILE="+token, "SERVICENOW_QUERY=a=1&sysparm_limit=9 #x")
	q := httptest.NewRequest("GET", a.all()[0], nil).URL.Query()
	if q.Get("sysparm_limit") != "100" || !strings.HasPrefix(q.Get("sysparm_query"), "a=1&sysparm_limit=9 #x^ORDERBY") {
		t.Errorf("asked %v", q)
	}
}

func TestStatuspageRecipe(t *testing.T) {
	parallel(t)
	needTools(t)
	want := []incident.Incident{
		{ID: "STATUSPAGE-p4g31d000000-kctbh9vrtdw1", Title: "Checkout errors", Start: utc("2026-10-28T03:01:00Z"), End: utc("2026-10-28T03:40:00Z"),
			Labels: map[string][]string{"service": {"checkout", "api"}, "impact": {"major"}}},
		// No started_at: created_at. Open: no end.
		{ID: "STATUSPAGE-p4g31d000000-kctbh9vrtdw3", Title: "Elevated latency", Start: utc("2026-10-29T03:00:00Z"),
			Labels: map[string][]string{"impact": {"none"}}},
	}
	const said = "statuspage.sh: left out 1 scheduled maintenances\n"
	var a requestLog
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.add(r)
		auth = append(auth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/pages/p4g31d000000/incidents":
			if p := r.URL.Query().Get("page"); p != "" && p != "1" {
				fmt.Fprint(w, `[]`)
				return
			}
			w.Write(fixture(t, "statuspage-1.json"))
		case "/api/v2/incidents.json":
			w.Write(fixture(t, "statuspage-public.json"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, shell := range shellsToTry() {
		for _, env := range [][]string{
			{"STATUSPAGE_API=" + srv.URL, "STATUSPAGE_PAGE_ID=p4g31d000000", "STATUSPAGE_TOKEN_FILE=" + tokenFile(t, "sp-key")},
			{"STATUSPAGE_PUBLIC_URL=" + srv.URL + "/"},
		} {
			path, _ := fakeSleep(t)
			out, got, err := tryRecipe(shell, "statuspage.sh", append(env, "SINCE=2026-10-01", "TZ=Asia/Seoul", path)...)
			if err != nil || got != said {
				t.Fatalf("%s, %v: %v, said %q", shell, env, err, got)
			}
			wantIncidents(t, loadIncidents(t, out), want...)
		}
	}
	n := len(shellsToTry())
	var wantURLs, wantAuth []string
	for range n {
		for _, page := range []string{"", "&page=1", "&page=2"} {
			wantURLs = append(wantURLs, "/v1/pages/p4g31d000000/incidents?limit=100"+page)
			wantAuth = append(wantAuth, "OAuth sp-key")
		}
		wantURLs = append(wantURLs, "/api/v2/incidents.json")
		wantAuth = append(wantAuth, "")
	}
	if !slices.Equal(a.all(), wantURLs) || !slices.Equal(auth, wantAuth) {
		t.Errorf("asked %v with %q", a.all(), auth)
	}
}

// statusPage is n incidents of a status page, from the from-th, newest first.
func statusPage(from, n int) string {
	var s []string
	for i := from; i < from+n; i++ {
		s = append(s, fmt.Sprintf(`{"id": "i%d", "name": "n", "status": "resolved", "created_at": "2026-10-28T03:00:00Z", "resolved_at": "2026-10-28T04:00:00Z"}`, i))
	}
	return "[" + strings.Join(s, ",") + "]"
}

// Every page is read whether the API numbers them from 0 or from 1, and one
// given over and over, or a limit, stops with nothing written; a 420 or 429
// is waited out.
func TestStatuspageRecipePages(t *testing.T) {
	parallel(t)
	needTools(t)
	run := func(answer http.HandlerFunc, env ...string) (string, string, error) {
		srv := httptest.NewServer(answer)
		defer srv.Close()
		return tryRecipe("sh", "statuspage.sh", append([]string{"STATUSPAGE_API=" + srv.URL, "STATUSPAGE_PAGE_ID=abc", "STATUSPAGE_TOKEN_FILE=" + tokenFile(t, "sp-key")}, env...)...)
	}
	for first := range 2 {
		path, slept := fakeSleep(t)
		asks := 0
		out, said, err := run(func(w http.ResponseWriter, r *http.Request) {
			asks++
			switch asks {
			case 1:
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(420)
				return
			case 2:
				w.WriteHeader(429)
				return
			}
			p := first
			if v := r.URL.Query().Get("page"); v != "" {
				p, _ = strconv.Atoi(v)
			}
			// Two full pages and one of 5; a page below the first is it.
			p = max(p-first, 0)
			w.Write([]byte(statusPage(100*p, min(100, max(205-100*p, 0)))))
		}, path)
		if err != nil {
			t.Fatalf("from %d: %v\n%s", first, err, said)
		}
		if got := len(loadIncidents(t, out)); got != 205 {
			t.Errorf("from %d: %d incidents of 205", first, got)
		}
		// Three pages with incidents and the empty one after; numbered from 1,
		// the first is given twice.
		wantSleeps := "7 5 1 1 1"
		if first == 1 {
			wantSleeps = "7 5 1 1 1 1"
		}
		if got := sleeps(t, slept); got != wantSleeps {
			t.Errorf("from %d: slept %q, want %q", first, got, wantSleeps)
		}
	}
	path, _ := fakeSleep(t)
	for name, c := range map[string]struct {
		body string
		code int
		says string
		env  []string
	}{
		"the same page":     {statusPage(0, 100), 200, "the same page again", nil},
		"a limit":           {statusPage(0, 100), 200, "more than 1 pages", []string{"MAX_PAGES=1"}},
		"always too many":   {"", 429, "still says too many requests after 5 waits", nil},
		"no list":           {`{"error": "secret-in-answer"}`, 200, "not a list of incidents", nil},
		"refused":           {"secret-in-answer", 401, "the API answered 401", nil},
		"every one skipped": {`[{"id": "a", "status": "resolved", "created_at": "secret-in-answer"}]`, 200, "every incident found was skipped", nil},
	} {
		out, said, err := run(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.code)
			// The list that ends, so that what is in it is what is judged.
			if name == "every one skipped" && r.URL.Query().Get("page") != "" {
				fmt.Fprint(w, `[]`)
				return
			}
			fmt.Fprint(w, c.body)
		}, append(c.env, path)...)
		if err == nil || out != "" || !strings.Contains(said, c.says) || strings.Contains(said, "secret-in-answer") || strings.Contains(said, "sp-key") {
			t.Errorf("%s: %v, wrote %.200q, said %.500q", name, err, out, said)
		}
	}
}

// The pages together are read whole at the end, so they are held to
// MAX_BYTES, whatever their number.
func TestIncidentRecipesTotalBytes(t *testing.T) {
	parallel(t)
	needTools(t)
	for script, c := range map[string]struct {
		url  string
		page func(p int) string
		env  []string
	}{
		"servicenow.sh": {"SERVICENOW_URL", func(p int) string {
			return fmt.Sprintf(`{"result": [{"sys_id": {"value": "%d"}, "x": "%s"}]}`, p, strings.Repeat("a", 4000))
		}, []string{"SERVICENOW_TOKEN_FILE=" + tokenFile(t, "snow-token")}},
		"statuspage.sh": {"STATUSPAGE_API", func(p int) string {
			return fmt.Sprintf(`[{"id": "a%d", "x": "%s"}]`, p, strings.Repeat("a", 4000))
		}, []string{"STATUSPAGE_PAGE_ID=abc", "STATUSPAGE_TOKEN_FILE=" + tokenFile(t, "sp-key")}},
	} {
		asks := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asks++
			w.Header().Set("Link", `<x>;rel="next"`)
			fmt.Fprint(w, c.page(asks))
		}))
		path, _ := fakeSleep(t)
		out, said, err := tryRecipe("sh", script, append(c.env, c.url+"="+srv.URL, "MAX_BYTES=10000", "MAX_PAGES=20", path)...)
		srv.Close()
		if err == nil || out != "" || !strings.Contains(said, "more than 10000 bytes in all") || asks != 3 {
			t.Errorf("%s: %v, %d asks, wrote %.200q, said %.500q", script, err, asks, out, said)
		}
	}
}

// The public API's 50 don't reach back to SINCE: nothing is written, since a
// period with incidents missing would be judged as one without them.
func TestStatuspageRecipePublicReach(t *testing.T) {
	parallel(t)
	needTools(t)
	body := `{"page": {"id": "abc"}, "incidents": ` + statusPage(0, 50) + `}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
	defer srv.Close()
	out, said, err := tryRecipe("sh", "statuspage.sh", "STATUSPAGE_PUBLIC_URL="+srv.URL, "SINCE=2026-10-01")
	if err == nil || out != "" || !strings.Contains(said, "don't reach back to SINCE") {
		t.Errorf("%v, wrote %q, said %q", err, out, said)
	}
	for since, says := range map[string]string{"": "the 50 most recent incidents only", "2026-10-28T12:00:00+09:00": ""} {
		out, said, err := tryRecipe("sh", "statuspage.sh", "STATUSPAGE_PUBLIC_URL="+srv.URL, "SINCE="+since)
		if err != nil || len(loadIncidents(t, out)) != 50 || !strings.Contains(said, says) || says == "" && said != "" {
			t.Errorf("SINCE %q: %v, said %q", since, err, said)
		}
	}
}

func TestStatuspageRecipeHostileSettings(t *testing.T) {
	parallel(t)
	needTools(t)
	var a requestLog
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.add(r)
		fmt.Fprint(w, `[]`)
	}))
	defer srv.Close()
	token := tokenFile(t, "sp-key")
	base := []string{"STATUSPAGE_API=" + srv.URL, "STATUSPAGE_PAGE_ID=abc", "STATUSPAGE_TOKEN_FILE=" + token}
	for name, env := range map[string][]string{
		"both APIs":         {"STATUSPAGE_PUBLIC_URL=" + srv.URL},
		"a page id":         {"STATUSPAGE_PAGE_ID=abc/../../x?"},
		"no page id":        {"STATUSPAGE_PAGE_ID="},
		"plain http":        {"STATUSPAGE_API=http://status.example.com"},
		"a user in the URL": {"STATUSPAGE_API=https://u:pw@example.com"},
		"a public query":    {"STATUSPAGE_PAGE_ID=", "STATUSPAGE_TOKEN_FILE=", "STATUSPAGE_PUBLIC_URL=" + srv.URL + "?a=1"},
		"a public file":     {"STATUSPAGE_PAGE_ID=", "STATUSPAGE_TOKEN_FILE=", "STATUSPAGE_PUBLIC_URL=file:///etc/passwd"},
		"a header as token": {"STATUSPAGE_TOKEN_FILE=" + tokenFile(t, "sp-key\nX-Other: 1")},
		"a SINCE":           {"SINCE=yesterday"},
		"MAX_PAGES":         {"MAX_PAGES=ten"},
	} {
		out, said, err := tryRecipe("sh", "statuspage.sh", append(slices.Clone(base), env...)...)
		if err == nil || out != "" || strings.Contains(said, "sp-key") || strings.Contains(said, "u:pw") {
			t.Errorf("%s: %v, wrote %q, said %q", name, err, out, said)
		}
	}
	if got := a.all(); len(got) != 0 {
		t.Errorf("asked %v", got)
	}
	// curl takes [1-3] in an address as three; -g has it take it as it is.
	tryRecipe("sh", "statuspage.sh", "STATUSPAGE_PUBLIC_URL="+srv.URL+"/a[1-3]")
	if got := a.all(); len(got) != 1 {
		t.Errorf("an address with a range: asked %v", got)
	}
}

// A password is what its file holds: the spaces it ends in are part of it,
// and only the line's end is not.
func TestServiceNowRecipePasswordSpaces(t *testing.T) {
	parallel(t)
	needTools(t)
	for _, shell := range shellsToTry() {
		var a requestLog
		srv := serviceNow(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("ana: snow secret  ")), &a)
		_, said, err := tryRecipe(shell, "servicenow.sh", "SERVICENOW_URL="+srv.URL, "SERVICENOW_USER=ana",
			"SERVICENOW_PASSWORD_FILE="+tokenFile(t, " snow secret  \r"))
		if err != nil {
			t.Errorf("%s: %v, said %q", shell, err, said)
		}
	}
}

// Two instances number their incidents alike: the id says which, so one
// doesn't overwrite the other in serve. The stand-in is a proxy here, so
// that the recipe can be given an instance's own name.
func TestServiceNowRecipeIDsSayTheInstance(t *testing.T) {
	parallel(t)
	needTools(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sys := strings.Repeat("f", 32)
		fmt.Fprintf(w, `{"result": [{"sys_id": {"value": "a"}, "number": {"value": "INC0010001"}, "opened_at": {"value": "2026-10-28 03:01:00"}},
			{"sys_id": {"value": %q}, "number": {"value": %q}, "opened_at": {"value": "2026-10-28 04:01:00"}}]}`, sys, strings.Repeat("N", 48))
	}))
	defer srv.Close()
	ids := func(url string) []string {
		out, said, err := tryRecipe("sh", "servicenow.sh", "SERVICENOW_URL="+url, "SERVICENOW_TOKEN_FILE="+tokenFile(t, "snow-token"),
			"PLAIN_HTTP=true", "http_proxy="+srv.URL, "no_proxy=", "NO_PROXY=")
		if err != nil {
			t.Fatalf("%s: %v, said %q", url, err, said)
		}
		var got []string
		for _, i := range loadIncidents(t, out) {
			got = append(got, i.ID)
		}
		return got
	}
	// A number too long to go with the instance's name gives way to the sys_id.
	sys := strings.Repeat("f", 32)
	for url, instance := range map[string]string{
		"http://acme.service-now.com":     "acme",
		"http://ACME.Service-Now.com:80/": "acme",
		"http://acmetest.service-now.com": "acmetest",
		"http://support.example.com":      "support.example.com",
		"http://support.example.org":      "support.example.org",
	} {
		second := strings.Repeat("N", 48)
		if len("SNOW-"+instance+"-"+second) > 64 {
			second = sys
		}
		want := "SNOW-" + instance + "-INC0010001 SNOW-" + instance + "-" + second
		if got := strings.Join(ids(url), " "); got != want {
			t.Errorf("%s: ids %s, want %s", url, got, want)
		}
	}
	// Long names that start alike stay apart, and their ids still fit.
	a, b := ids("http://"+strings.Repeat("a", 40)+"-one.service-now.com"), ids("http://"+strings.Repeat("a", 40)+"-two.service-now.com")
	for n := range a {
		if a[n] == b[n] || len(a[n]) > 64 || len(b[n]) > 64 {
			t.Errorf("long names: %v and %v", a, b)
		}
	}
}

// One incident still open from long ago is in the public list whatever its
// age: it doesn't say how far back the 50 most recent reach, and neither
// does a check that failed.
func TestStatuspageRecipePublicReachOpen(t *testing.T) {
	parallel(t)
	needTools(t)
	open := `{"id": "old", "name": "n", "status": "investigating", "created_at": "2025-03-01T00:00:00Z"}`
	postmortem := `{"id": "old", "name": "n", "status": "postmortem", "created_at": "2026-09-01T00:00:00Z", "resolved_at": "2026-09-01T01:00:00Z"}`
	public := func(recent int, last string) string {
		return `{"page": {"id": "abc"}, "incidents": ` + strings.TrimSuffix(statusPage(0, recent), "]") + "," + last + "]}"
	}
	// The handler reads it on its own goroutine while the test sets it
	// between runs, with nothing in between that orders them.
	var body atomic.Value
	body.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body.Load()) }))
	defer srv.Close()
	run := func(env ...string) (string, string, error) {
		return tryRecipe("sh", "statuspage.sh", append([]string{"STATUSPAGE_PUBLIC_URL=" + srv.URL, "SINCE=2026-10-01"}, env...)...)
	}
	body.Store(public(49, open))
	out, said, err := run()
	if err == nil || out != "" || !strings.Contains(said, "don't reach back to SINCE") {
		t.Errorf("an open one of 2025: %v, wrote %d bytes, said %q", err, len(out), said)
	}
	// One with its postmortem written is resolved.
	body.Store(public(49, postmortem))
	if out, said, err = run(); err != nil || len(loadIncidents(t, out)) != 49 {
		t.Errorf("a postmortem before SINCE: %v, said %q", err, said)
	}
	// A jq that fails at the check writes nothing.
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "jq"), []byte("#!/bin/sh\ncase \"$*\" in *'--argjson since'*) exit 5 ;; esac\nexec "+jq+" \"$@\"\n"), 0o755)
	out, said, err = run("PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"))
	if err == nil || out != "" {
		t.Errorf("a failed check: %v, wrote %d bytes, said %q", err, len(out), said)
	}
}

// A page of the manage API shorter than asked for isn't taken for the last:
// only an empty one is.
func TestStatuspageRecipeShortPages(t *testing.T) {
	parallel(t)
	needTools(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := strconv.Atoi(r.URL.Query().Get("page"))
		p = max(p-1, 0)
		fmt.Fprint(w, statusPage(20*p, min(20, max(45-20*p, 0))))
	}))
	defer srv.Close()
	path, _ := fakeSleep(t)
	out, said, err := tryRecipe("sh", "statuspage.sh", "STATUSPAGE_API="+srv.URL, "STATUSPAGE_PAGE_ID=abc",
		"STATUSPAGE_TOKEN_FILE="+tokenFile(t, "sp-key"), path)
	if err != nil {
		t.Fatalf("%v, said %q", err, said)
	}
	if got := loadIncidents(t, out); len(got) != 45 {
		t.Errorf("%d incidents of 45", len(got))
	} else if !strings.HasPrefix(got[0].ID, "STATUSPAGE-abc-i") {
		t.Errorf("id %s", got[0].ID)
	}
}

// The public API's answer says which page it is; with no id that reads as
// one, nothing is written.
func TestStatuspageRecipePublicPageID(t *testing.T) {
	parallel(t)
	needTools(t)
	// The handler reads it on its own goroutine while the test sets it
	// between runs, with nothing in between that orders them.
	var body atomic.Value
	body.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body.Load()) }))
	defer srv.Close()
	for _, page := range []string{``, `"page": {"id": "a/b"},`, `"page": {"id": 7},`, `"page": "secret-in-answer",`, `"page": {"id": "` + strings.Repeat("a", 25) + `"},`} {
		body.Store(`{` + page + `"incidents": ` + statusPage(0, 1) + `}`)
		out, said, err := tryRecipe("sh", "statuspage.sh", "STATUSPAGE_PUBLIC_URL="+srv.URL)
		if err == nil || out != "" || !strings.Contains(said, "names no page id") || strings.Contains(said, "secret-in-answer") {
			t.Errorf("%s: %v, wrote %q, said %q", page, err, out, said)
		}
	}
}
