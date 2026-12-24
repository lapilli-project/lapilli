package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// errorsGrafana stands in for a Grafana 13.3 keeping Errors logged, on an
// Elasticsearch data source: ten errors in the windows ending in the ten
// minutes from errorsAt, one else, and its history saying the rule fired
// then. It takes a rule's PUT.
type errorsGrafana struct {
	mu       sync.Mutex
	searches int
	// windows are the distinct evaluations asked, by query and window's
	// end: searches also count those asked again to check a batch.
	windows map[string]bool
	rule    map[string]any
	writes  []string
	// settings counts the reads of the frontend settings.
	settings int
	// noSettings and fail answer the frontend settings, or every search,
	// with an error.
	noSettings, fail bool
	// more are rules kept beside rule, asked for the port's tests.
	more []any
	// groups are rule groups kept beside theirs, and failQuery a query
	// whose searches alone fail.
	groups    []any
	failQuery string
	// hideWritten fails a read of the rule once it was written.
	hideWritten bool
	// ruleCode, when set, answers a read of the rule alone.
	ruleCode int
}

const errorsPage = "/rules/Errors%20logged?tab=proposals"

var errorsAt = now.Add(-48 * time.Hour)

func newErrorsGrafana() *errorsGrafana {
	step := func(ref, uid string, from int, model map[string]any) map[string]any {
		model["refId"] = ref
		return map[string]any{"refId": ref, "datasourceUid": uid, "relativeTimeRange": map[string]any{"from": from, "to": 0}, "model": model}
	}
	return &errorsGrafana{rule: map[string]any{"uid": "errlog", "title": "Errors logged", "condition": "C", "for": "0s", "data": []any{
		step("A", "es", 300, map[string]any{"query": "status:500", "timeField": "@timestamp",
			"metrics":    []any{map[string]any{"id": "1", "type": "count"}},
			"bucketAggs": []any{map[string]any{"id": "2", "type": "date_histogram", "settings": map[string]any{"interval": "1m"}}}}),
		step("B", "__expr__", 0, map[string]any{"type": "reduce", "expression": "A", "reducer": "sum"}),
		step("C", "__expr__", 0, map[string]any{"type": "threshold", "expression": "B",
			"conditions": []any{map[string]any{"evaluator": map[string]any{"type": "gt", "params": []any{5}}}}}),
	}}}
}

func (g *errorsGrafana) set(f func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f()
}

func (g *errorsGrafana) searched() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.searches
}

func (g *errorsGrafana) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch r.URL.Path {
	case "/api/v1/provisioning/alert-rules/export":
		json.NewEncoder(w).Encode(map[string]any{"apiVersion": 1, "groups": append([]any{map[string]any{"orgId": 1, "name": "shop", "folder": "Ops", "interval": "1m", "rules": append([]any{g.rule}, g.more...)}}, g.groups...)})
	case "/api/v1/provisioning/alert-rules/errlog":
		if r.Method == http.MethodGet && g.ruleCode != 0 {
			http.Error(w, "no", g.ruleCode)
			return
		}
		if r.Method == http.MethodGet && g.hideWritten && len(g.writes) > 0 {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			g.writes = append(g.writes, string(b))
			var put map[string]any
			json.Unmarshal(b, &put)
			g.rule = put
		}
		json.NewEncoder(w).Encode(g.rule)
	case "/api/v1/provisioning/alert-rules":
		json.NewEncoder(w).Encode([]any{g.rule})
	case "/api/datasources/uid/es":
		io.WriteString(w, `{"uid": "es", "type": "elasticsearch", "jsonData": {}}`)
	case "/api/datasources/uid/es2":
		io.WriteString(w, `{"uid": "es2", "type": "elasticsearch", "jsonData": {}}`)
	case "/api/frontend/settings":
		// The searches' reads, not the history's.
		if strings.HasPrefix(r.UserAgent(), "lapilli/") {
			g.settings++
		}
		if g.noSettings {
			// Not a 5xx, which would be asked again.
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		io.WriteString(w, `{"buildInfo":{"version":"13.3.0"},"unifiedAlerting":{"alertStateHistoryBackend":"annotations"},"datasources":{"logs":{"uid":"es","type":"elasticsearch","meta":{"info":{"version":"12.9.7"}}},"logs2":{"uid":"es2","type":"elasticsearch","meta":{"info":{"version":"12.9.7"}}}}}`)
	case "/api/annotations":
		var from, to int64
		fmt.Sscan(r.URL.Query().Get("from"), &from)
		fmt.Sscan(r.URL.Query().Get("to"), &to)
		note := func(id int, name, prev, next string, at time.Time) map[string]any {
			return map[string]any{"id": id, "alertName": name, "prevState": prev, "newState": next, "time": at.UnixMilli(),
				"tags": []string{"alertname:" + name, "grafana_folder:Ops"}}
		}
		out := []map[string]any{}
		for _, n := range []map[string]any{ // newest first
			note(3, "Errors logged", "Alerting", "Normal", errorsAt.Add(11*time.Minute)),
			note(2, "Errors logged", "Normal", "Alerting", errorsAt.Add(time.Minute)),
			note(1, "Old", "Normal", "Pending", now.Add(-100*24*time.Hour)),
		} {
			if ms := n["time"].(int64); ms >= from && ms <= to {
				out = append(out, n)
			}
		}
		json.NewEncoder(w).Encode(out)
	case "/api/ds/query":
		g.search(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (g *errorsGrafana) search(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Queries []struct {
			RefID, Query string
			TimeRange    *struct{ From, To string }
		}
		From, To string
	}
	json.NewDecoder(r.Body).Decode(&body)
	g.searches += len(body.Queries)
	var out []string
	for _, q := range body.Queries {
		if g.fail || g.failQuery != "" && q.Query == g.failQuery {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"results":{%q:{"status":400,"error":"index not found"}}}`, q.RefID)
			return
		}
		to := body.To
		if q.TimeRange != nil {
			to = q.TimeRange.To
		}
		at, _ := strconv.ParseInt(to, 10, 64)
		if g.windows == nil {
			g.windows = map[string]bool{}
		}
		g.windows[q.Query+" "+to] = true
		v := 1
		if d := time.UnixMilli(at).Sub(errorsAt); d >= 0 && d < 10*time.Minute {
			v = 10
		}
		out = append(out, fmt.Sprintf(`%q:{"status":200,"frames":[{"schema":{"fields":[{"name":"time","type":"time"},{"name":"Value","type":"number"}]},"data":{"values":[[%d],[%d]]}}]}`, q.RefID, at, v))
	}
	fmt.Fprintf(w, `{"results":{%s}}`, strings.Join(out, ","))
}

// searchedServer is a server keeping g's rules, with --grafana-searches most
// and --grafana-searches-per-rule perRule; 0 for both is without them.
func searchedServer(t *testing.T, g *errorsGrafana, most, perRule int, more ...func(*Config)) *Server {
	t.Helper()
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	tok := tokenFile(t, "glsa_viewer")
	s, _ := changesServer(t, func(c *Config) {
		c.RulesPath, c.Grafana, c.GrafanaToken = "", ts.URL, tok
		c.ChangesGrafanaToken = tokenFile(t, "grafana-writes-0123456789")
		c.JudgedHistory = &source.GrafanaHistory{URL: ts.URL, TokenFile: tok, Agent: "test"}
		if most > 0 {
			c.Searches = &Searches{Most: most, PerRule: perRule, New: func(pluginOf func(string) string, warn func(string)) replay.Searcher {
				return &source.GrafanaSearch{Base: ts.URL, TokenFile: tok, Agent: "test", PluginOf: pluginOf, Warn: warn,
					Limit: func(string) *prom.Limiter { return nil }}
			}}
		}
		for _, f := range more {
			f(c)
		}
	})
	return s
}

func proposeErrors(t *testing.T, h http.Handler, form url.Values) (int64, int, string) {
	t.Helper()
	form.Set("rule", "Errors logged")
	code, body, hd := ui(t, h, http.MethodPost, "/proposals", bo, "same-origin", form)
	id, _ := strconv.ParseInt(strings.TrimPrefix(hd.Get("Location"), "/proposals/"), 10, 64)
	return id, code, body
}

var longerFor = url.Values{"kind": {"for"}, "for": {"15m"}}

// Without --grafana-searches, a rule on Elasticsearch isn't backtested, and
// nothing is searched.
func TestServeSearchesOff(t *testing.T) {
	parallel(t)
	g := newErrorsGrafana()
	s := searchedServer(t, g, 0, 0)
	h := s.Handler()
	_, code, body := proposeErrors(t, h, maps.Clone(longerFor))
	if code != http.StatusBadRequest || !strings.Contains(body, "backtested") {
		t.Errorf("proposed: %d %s", code, body)
	}
	_, page, _ := ui(t, h, http.MethodGet, errorsPage, bo, "", nil)
	if strings.Contains(page, `value="threshold"`) {
		t.Error("a threshold is offered")
	}
	if _, _, err := s.sweepRule(context.Background(), "Errors logged", true, false); err == nil {
		t.Error("swept")
	}
	if g.searched() != 0 {
		t.Errorf("%d searches", g.searched())
	}
}

// With --grafana-searches the runs search nothing; a proposal and a sweep
// search, once for both sides, say the two counts of firings, and an
// approved "for" is written with that alone changed.
func TestServeSearches(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	g := newErrorsGrafana()
	s := searchedServer(t, g, 100_000, 100_000)
	h := s.Handler()
	s.jobs(ctx, true)
	s.jobs(ctx, false)
	if s.status.errWhat != "" {
		t.Fatalf("a round failed: %s: %s", s.status.errWhat, s.status.err)
	}
	_, page, _ := ui(t, h, http.MethodGet, errorsPage, bo, "", nil)
	for _, want := range []string{`value="threshold"`, `value="for"`} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the rule's page", want)
		}
	}
	if _, about, _ := ui(t, h, http.MethodGet, "/rules/Errors%20logged", bo, "", nil); !strings.Contains(about, "says it fired") {
		t.Error("the rule's page doesn't say it is judged from Grafana's history")
	}
	if g.searched() != 0 {
		t.Fatalf("the runs and the page searched %d times", g.searched())
	}

	id, code, body := proposeErrors(t, h, maps.Clone(longerFor))
	if code != http.StatusSeeOther {
		t.Fatalf("proposing: %d %s", code, body)
	}
	p := state(t, s, id)
	bt := proposalEvidence(p).Backtest
	// One evaluation a minute of the period and of what the longer "for"
	// looks back over, asked once for both sides; a batch's check may ask a
	// few of them again.
	want, n := int(bt.To.Sub(bt.From)/time.Minute), 0
	g.set(func() { n = len(g.windows) })
	if n < want || n > want+90 || g.searched() > n+n/10 {
		t.Errorf("%d evaluations in %d searches, want about %d: once for both sides", n, g.searched(), want)
	}
	if bt.Before.Firings != 1 || bt.After.Firings != 0 || p.Path != ledger.PathGrafana {
		t.Errorf("backtest: %+v %+v, %s", bt.Before, bt.After, p.Path)
	}
	if x := bt.Searched; x == nil || x.Days != 0 || x.Found == nil || *x.Found != 1 || *x.Real != 1 {
		t.Errorf("searched: %+v", x)
	}
	_, page, _ = ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
	if !strings.Contains(page, "the replay of the rule as it is: 1; Grafana&#39;s history: 1.") {
		t.Errorf("the counts aren't on the page")
	}
	if got, _ := json.Marshal(proposalBacktestOf(proposalLine{Proposal: p})); !strings.Contains(string(got), `"replayed_firings":1,"history_firings":1`) {
		t.Errorf("agents aren't told: %s", got)
	}

	// Approved, it is backtested again and written: the "for" alone.
	before, _ := json.Marshal(g.rule)
	approve(t, h, id, ana)
	s.jobs(ctx, false)
	if p = state(t, s, id); p.State != ledger.StateApplied {
		t.Fatalf("applied: %s %q", p.State, p.Reason)
	}
	if len(g.writes) != 1 {
		t.Fatalf("writes: %q", g.writes)
	}
	var was, put map[string]any
	json.Unmarshal(before, &was)
	json.Unmarshal([]byte(g.writes[0]), &put)
	if put["for"] != "15m" {
		t.Errorf("for: %v", put["for"])
	}
	delete(was, "for")
	delete(put, "for")
	if a, b := fmt.Sprint(was), fmt.Sprint(put); a != b {
		t.Errorf("more changed:\n%s\n%s", a, b)
	}

	// A threshold is backtested, and left for a person to make (the "for"
	// put back, so that the rule fires again).
	g.set(func() { g.rule["for"] = "0s" })
	searches := g.searched()
	form := url.Values{"kind": {"threshold"}, "value": {"20"}}
	_, page, _ = ui(t, h, http.MethodGet, errorsPage, bo, "", nil)
	at := thresholdAt.FindStringSubmatch(page)
	if at == nil {
		t.Fatal("no threshold form")
	}
	form.Set("bound", at[1])
	id, code, body = proposeErrors(t, h, form)
	if code != http.StatusSeeOther {
		t.Fatalf("threshold: %d %s", code, body)
	}
	p = state(t, s, id)
	if bt = proposalEvidence(p).Backtest; bt.Before.Firings != 1 || bt.After.Firings != 0 || g.searched() == searches || p.Path != ledger.PathNone {
		t.Errorf("threshold: %+v %+v %s", bt.Before, bt.After, p.Path)
	}

	searches = g.searched()
	rep, rule, err := s.sweepRule(ctx, "Errors logged", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if g.searched() == searches || rule.Unsupported != "" || rep.Searched == nil || rep.Searched.Found == nil {
		t.Errorf("sweep: %d searches, %+v", g.searched()-searches, rep.Searched)
	}
	code, body, _ = ui(t, h, http.MethodPost, "/rules/Errors%20logged/sweep", bo, "same-origin", url.Values{})
	if code != http.StatusOK || !strings.Contains(body, "the replay of the rule as it is") {
		t.Errorf("the sweep's page: %d %s", code, body[max(strings.Index(body, "<main"), 0):])
	}
}

var thresholdAt = regexp.MustCompile(`name="bound" value="([^"]*)"`)

// A period past the caps is shortened, and said; one no day of which fits,
// a search that fails and settings that can't be read refuse the proposal;
// a rule edited since its proposal is not written.
func TestServeSearchesRefused(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	g := newErrorsGrafana()
	s := searchedServer(t, g, 100_000, 3000)
	h := s.Handler()
	id, code, body := proposeErrors(t, h, maps.Clone(longerFor))
	if code != http.StatusSeeOther {
		t.Fatalf("proposing: %d %s", code, body)
	}
	bt := proposalEvidence(state(t, s, id)).Backtest
	if x := bt.Searched; x == nil || x.Days != 2 || x.Flag != "--grafana-searches-per-rule" || bt.To.Sub(bt.From) != 48*time.Hour {
		t.Errorf("shortened: %+v, %s", x, bt.To.Sub(bt.From))
	}
	_, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
	if !strings.Contains(page, "shortened to its last 2 days, as many as --grafana-searches-per-rule") {
		t.Error("the shortening isn't said")
	}
	// A sweep fits its longest "for" too.
	rep, _, err := s.sweepRule(ctx, "Errors logged", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if x := rep.Searched; x == nil || x.Days != 1 || rep.To.Sub(rep.From) != 24*time.Hour {
		t.Errorf("sweep shortened: %+v, %s", x, rep.To.Sub(rep.From))
	}
	approve(t, h, id, ana)
	g.set(func() { g.rule["labels"] = map[string]any{"team": "shop"} })
	s.jobs(ctx, false)
	if p := state(t, s, id); p.State == ledger.StateApplied || len(g.writes) != 0 {
		t.Errorf("an edited rule was written: %s %q", p.State, g.writes)
	}
	g.set(func() { delete(g.rule, "labels") })

	none := func(what string, form url.Values, want string) {
		t.Helper()
		ps, _ := s.l.Proposals(ctx, ledger.ProposalQuery{Limit: 100})
		_, code, body := proposeErrors(t, h, form)
		after, _ := s.l.Proposals(ctx, ledger.ProposalQuery{Limit: 100})
		if code == http.StatusSeeOther || !strings.Contains(body, want) || len(after) != len(ps) {
			t.Errorf("%s: %d %s", what, code, body[max(strings.Index(body, "<main"), 0):])
		}
	}
	form := url.Values{"kind": {"for"}, "for": {"10m"}}
	s.cfg.Searches.PerRule = 100
	searches := g.searched()
	none("no day fits", maps.Clone(form), "not even a day of it can be searched")
	if _, _, err := s.sweepRule(ctx, "Errors logged", true, false); err == nil || !strings.Contains(err.Error(), "not even a day") {
		t.Errorf("swept past the cap: %v", err)
	}
	if g.searched() != searches {
		t.Error("searched though nothing fits")
	}
	s.cfg.Searches.PerRule = 100_000
	g.set(func() { g.fail = true })
	none("a search fails", maps.Clone(form), "index not found")
	g.set(func() { g.fail, g.noSettings = false, true })
	s.searchRead.m = nil
	none("no settings", maps.Clone(form), "settings couldn&#39;t be read")
	g.set(func() { g.noSettings = false })
	s.searchRead.m = nil
	// Past what was copied in, the two counts aren't said.
	s.now = func() time.Time { return now.Add(30 * time.Hour) }
	id, code, body = proposeErrors(t, h, url.Values{"kind": {"for"}, "for": {"20m"}})
	if code != http.StatusSeeOther {
		t.Fatalf("proposing again: %d %s", code, body)
	}
	if x := proposalEvidence(state(t, s, id)).Backtest.Searched; x == nil || x.Found != nil || x.Real != nil || x.Note != "" {
		t.Errorf("not covered: %+v", x)
	}
	s.now = func() time.Time { return now }
}

// Proposing is by those who may, and each proposal that would search takes
// a try, as any rule's does.
func TestServeSearchesAsAny(t *testing.T) {
	parallel(t)
	// No day fits: each proposal is refused after its try was taken.
	s := searchedServer(t, newErrorsGrafana(), 100_000, 100)
	h := s.Handler()
	form := maps.Clone(longerFor)
	form.Set("rule", "Errors logged")
	if code, _, _ := ui(t, h, http.MethodPost, "/proposals", "", "same-origin", form); code == http.StatusSeeOther {
		t.Errorf("no one proposed: %d", code)
	}
	for i := range 3 {
		if _, code, _ := proposeErrors(t, h, maps.Clone(longerFor)); code != http.StatusBadRequest {
			t.Errorf("proposal %d: %d", i, code)
		}
	}
	s.tries.Lock()
	defer s.tries.Unlock()
	if n := len(s.tries.at[triesKey(bo, false)]); n != 3 {
		t.Errorf("%d tries of 3 proposals", n)
	}
}

// An approved change waits out a Grafana that couldn't be read, and is
// refused by a search that failed, which isn't asked again.
func TestServeSearchesApproved(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	for _, what := range []string{"settings", "search"} {
		g := newErrorsGrafana()
		s := searchedServer(t, g, 100_000, 100_000)
		h := s.Handler()
		id, code, body := proposeErrors(t, h, maps.Clone(longerFor))
		if code != http.StatusSeeOther {
			t.Fatalf("%s: proposing: %d %s", what, code, body)
		}
		approve(t, h, id, ana)
		g.set(func() { g.noSettings, g.fail = what == "settings", what == "search" })
		s.searchRead.m = nil
		searches := g.searched()
		s.jobs(ctx, false)
		g.set(func() { g.noSettings, g.fail = false, false })
		if what == "settings" {
			// It waits, said once, on its page too.
			if p := state(t, s, id); p.State != ledger.StateApproved || p.Reason != unreadNote || g.searched() != searches || len(g.writes) != 0 {
				t.Fatalf("%s: %s %q, %d searches", what, p.State, p.Reason, g.searched()-searches)
			}
			steps := historyOf(t, s, id)
			g.set(func() { g.noSettings = true })
			s.searchRead.m = nil
			s.jobs(ctx, false)
			g.set(func() { g.noSettings = false })
			if again := historyOf(t, s, id); !slices.Equal(again, steps) {
				t.Errorf("said again the next round: %q, then %q", steps, again)
			}
			if want := "✓ approved waits: Grafana couldn't be read " + unreadNote; html.UnescapeString(steps[len(steps)-1]) != want {
				t.Errorf("history: %q, want %q", steps, want)
			}
			for lang, want := range map[string]string{"en": "waits: Grafana couldn't be read", "ko": "대기 중: Grafana를 읽지 못했어요"} {
				r := httptest.NewRequest(http.MethodGet, "/proposals/"+itoa(id), nil)
				r.Header.Set("Accept-Language", lang)
				r.Header.Set("X-Forwarded-Email", ana)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				body := w.Body.String()
				if text := html.UnescapeString(body); !strings.Contains(text, want) || !strings.Contains(text, stepReason(lang, unreadNote)) {
					t.Errorf("%s: the page doesn't say it waits for Grafana: %s", lang, zzMsg(body))
				}
			}
			s.jobs(ctx, false)
			if p := state(t, s, id); p.State != ledger.StateApplied || p.Reason != readNote || len(g.writes) != 1 {
				t.Errorf("%s answering again: %s %q", what, p.State, p.Reason)
			}
			continue
		}
		p := state(t, s, id)
		if p.State != ledger.StateRefused || !strings.Contains(p.Reason, "index not found") || len(g.writes) != 0 {
			t.Fatalf("%s: %s %q", what, p.State, p.Reason)
		}
		searches = g.searched()
		s.jobs(ctx, false)
		s.jobs(ctx, true)
		if g.searched() != searches {
			t.Errorf("%s: searched again", what)
		}
	}
}

// An approved change whose rule can't be read just before it is written, as
// Grafana or a ruler fails for a while, waits: nothing is sent or counted,
// and it is said once; it is sent, once, when it can be read again. Turned
// away, it fails.
func TestUnreachedWaits(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	for _, x := range []struct {
		path string
		code int
		want string
	}{
		{"grafana", http.StatusServiceUnavailable, ledger.StateApproved},
		{"grafana", http.StatusTooManyRequests, ledger.StateApproved},
		{"grafana", http.StatusForbidden, ledger.StateFailed},
		{"ruler", http.StatusBadGateway, ledger.StateApproved},
		{"ruler", http.StatusForbidden, ledger.StateFailed},
	} {
		what := fmt.Sprintf("%s answering %d", x.path, x.code)
		var s *Server
		var id int64
		var set func(code int)
		var writes func() int
		if x.path == "grafana" {
			g := newErrorsGrafana()
			s = searchedServer(t, g, 100_000, 100_000)
			var code int
			var body string
			if id, code, body = proposeErrors(t, s.Handler(), maps.Clone(longerFor)); code != http.StatusSeeOther {
				t.Fatalf("%s: proposing: %d %s", what, code, body)
			}
			set = func(code int) { g.set(func() { g.ruleCode = code }) }
			writes = func() (n int) { g.set(func() { n = len(g.writes) }); return n }
		} else {
			m := mimirRuler(t, "/prometheus/config/v1/rules")
			var failing, wrote atomic.Int64
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					wrote.Add(1)
				} else if c := failing.Load(); c != 0 {
					http.Error(w, "no", int(c))
					return
				}
				m.ServeHTTP(w, r)
			})
			s, _ = rulerServer(t, "http://mimir:8080"+m.base, h, []string{"shop"}, func(c *Config) {
				c.RulerToken, c.ChangesRulerToken = tokenFile(t, m.readToken), tokenFile(t, m.writeToken)
			})
			id = proposeRule(t, s.Handler(), "Errors [shop/api]", "for", url.Values{"for": {"15m"}})
			set = func(code int) { failing.Store(int64(code)) }
			writes = func() int { return int(wrote.Load()) }
		}
		approve(t, s.Handler(), id, ana)
		set(x.code)
		s.jobs(ctx, false)
		p := state(t, s, id)
		if p.State != x.want || writes() != 0 {
			t.Fatalf("%s: %s %q, %d writes", what, p.State, p.Reason, writes())
		}
		if x.want == ledger.StateFailed {
			if !strings.Contains(p.Reason, itoa(int64(x.code))) {
				t.Errorf("%s: failed, saying %q", what, p.Reason)
			}
			continue
		}
		steps := historyOf(t, s, id)
		if n, err := s.l.Carried(ctx, now.Add(-24*time.Hour), ""); err != nil || n != 0 || p.Reason != unreachedNote {
			t.Errorf("%s: %q, counted %d times: %v", what, p.Reason, n, err)
		}
		if want := "✓ approved waits: where it is written couldn't be read " + unreachedNote; html.UnescapeString(steps[len(steps)-1]) != want {
			t.Errorf("%s: history: %q, want %q", what, steps, want)
		}
		s.jobs(ctx, false)
		if again := historyOf(t, s, id); !slices.Equal(again, steps) {
			t.Errorf("%s: said again the next round: %q, then %q", what, steps, again)
		}
		set(0)
		s.jobs(ctx, false)
		if p := state(t, s, id); p.State != ledger.StateApplied || p.Reason != reachedNote || writes() != 1 {
			t.Errorf("%s, then as before: %s %q, %d writes", what, p.State, p.Reason, writes())
		}
	}
}

// The period ends at the last evaluation the copies of Grafana's history
// hold, when that is a day before at most, and a firing on when it begins, or
// that starts as it ends, is counted on both sides.
func TestServeSearchesCopiesEnd(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := searchedServer(t, newErrorsGrafana(), 100_000, 100_000)
	_, end, err := s.l.CoverageOf(ctx, ledger.GrafanaSource, "Errors logged")
	if err != nil || end.IsZero() {
		t.Fatalf("copies: %v %v", end, err)
	}
	s.now = func() time.Time { return end.Add(s.cfg.Settle + 40*time.Minute) }
	id, code, body := proposeErrors(t, s.Handler(), maps.Clone(longerFor))
	if code != http.StatusSeeOther {
		t.Fatalf("proposing: %d %s", code, body)
	}
	bt := proposalEvidence(state(t, s, id)).Backtest
	if x := bt.Searched; !bt.To.Equal(end.Add(-time.Second).Truncate(s.cfg.Step)) || x.Found == nil || *x.Found != 1 || *x.Real != 1 {
		t.Errorf("to %s, copies to %s: %+v", bt.To, end, x)
	}
	rep, _, err := s.sweepRule(ctx, "Errors logged", true, false)
	if err != nil || !rep.To.Equal(bt.To) || rep.Searched.Real == nil {
		t.Errorf("sweep: %v %+v", err, rep)
	}
	// Grafana's history has it firing from a minute after errorsAt.
	for to, want := range map[time.Time]int{errorsAt: 0, errorsAt.Add(time.Minute): 1} {
		if x, err := s.searchedNote(ctx, "Errors logged", errorsAt.Add(-time.Hour), to, 0, "", want); err != nil || x.Real == nil || *x.Real != want {
			t.Errorf("ending at %s: %+v %v, want %d", to, x, err, want)
		}
	}
	// What the copies end at isn't in them.
	if x, err := s.searchedNote(ctx, "Errors logged", errorsAt, end, 0, "", 1); err != nil || x.Real != nil {
		t.Errorf("ending with the copies: %+v %v", x, err)
	}

	// A day that begins with the rule firing.
	s = searchedServer(t, newErrorsGrafana(), 100_000, 1500)
	s.now = func() time.Time { return errorsAt.Add(5*time.Minute + 24*time.Hour + s.cfg.Settle) }
	id, code, body = proposeErrors(t, s.Handler(), maps.Clone(longerFor))
	if code != http.StatusSeeOther {
		t.Fatalf("proposing: %d %s", code, body)
	}
	bt = proposalEvidence(state(t, s, id)).Backtest
	if x := bt.Searched; !bt.From.Equal(errorsAt.Add(5*time.Minute)) || x.Found == nil || *x.Found != 1 || *x.Real != 1 {
		t.Errorf("on at the start, from %s: %+v", bt.From, x)
	}
}

// A rule's page doesn't ask a Grafana that didn't answer again for a while;
// a backtest asked for does.
func TestServeSearchesPageWaits(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	g := newErrorsGrafana()
	g.noSettings = true
	s := searchedServer(t, g, 100_000, 100_000)
	f, err := s.current(ctx, "Errors logged", false)
	if err != nil {
		t.Fatal(err)
	}
	reads := func() (n int) { g.set(func() { n = g.settings }); return n }
	view := func(after time.Duration) {
		s.now = func() time.Time { return now.Add(after) }
		if searched(s.pageRule(ctx, f.rule)) {
			t.Fatal("searched with no settings")
		}
	}
	start := reads()
	view(0)
	first := reads()
	if view(searchFailed / 2); first == start || reads() != first {
		t.Errorf("two views asked %d and then %d times", first-start, reads()-first)
	}
	proposeErrors(t, s.Handler(), maps.Clone(longerFor))
	asked := reads()
	if asked == first {
		t.Error("a proposal didn't ask")
	}
	if view(searchFailed + time.Second); reads() == asked {
		t.Error("a later view didn't ask")
	}
}

// Nothing Lapilli does of its own accord searches: the review of a version's
// changes, what it proposes, and backtesting a stale proposal again. Not
// parallel: it changes semantics.
func TestServeSearchesNeverOnItsOwn(t *testing.T) {
	ctx := context.Background()
	g := newErrorsGrafana()
	s := searchedServer(t, g, 100_000, 100_000)
	id, code, body := proposeErrors(t, s.Handler(), maps.Clone(longerFor))
	if code != http.StatusSeeOther {
		t.Fatalf("proposing: %d %s", code, body)
	}
	searches := g.searched()

	was := semantics
	semantics++
	t.Cleanup(func() { semantics = was })
	ls, err := s.linesNow(ctx, []ledger.Proposal{state(t, s, id)})
	if err != nil || ls[0].StaleWhy == nil || !ls[0].StaleWhy.Auto {
		t.Fatalf("not stale: %v", err)
	}
	if err := s.backtestStale(ctx); err != nil {
		t.Fatal(err)
	}
	if got := proposalEvidence(state(t, s, id)).Semantics; got != was {
		t.Errorf("backtested again: %d", got)
	}
	if _, err := s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateDropped, ana, ledger.Step{}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.propose(ctx, ask{Rule: "Errors logged", Kind: ledger.KindFor, For: 10 * time.Minute}, ledger.Proposer, false, true); err == nil {
		t.Error("Lapilli proposed it")
	}

	reviews := func() int {
		rs, err := s.l.Results(ctx, "review", 5)
		if err != nil {
			t.Fatal(err)
		}
		return len(rs)
	}
	before := reviews()
	g.set(func() {
		c := g.rule["data"].([]any)[2].(map[string]any)["model"].(map[string]any)["conditions"].([]any)[0].(map[string]any)
		c["evaluator"].(map[string]any)["params"] = []any{6}
	})
	s.now = func() time.Time { return now.Add(2 * time.Minute) }
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	if reviews() == before {
		t.Fatal("no change was reviewed")
	}
	if n := g.searched() - searches; n != 0 {
		t.Errorf("%d searches of its own", n)
	}
}

// An agent is told what a person is of a searched backtest, and takes tries
// as for any rule.
func TestServeSearchesAgents(t *testing.T) {
	parallel(t)
	g := newErrorsGrafana()
	s := searchedServer(t, g, 100_000, 100_000, func(c *Config) { c.MCPCompare, c.MCPPropose = "editors", "editors" })
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	agent := connect(t, ts.URL, bo)

	var swept verdict.SweepReport
	if failed, text := call(t, agent, "sweep", map[string]any{"rule": "Errors logged"}, &swept); failed || swept.Searched == nil || swept.Searched.Real == nil {
		t.Fatalf("sweep: %s %+v", text, swept.Searched)
	}
	tries := func() int {
		s.tries.Lock()
		defer s.tries.Unlock()
		return len(s.tries.at[triesKey(bo, true)])
	}
	swepts := tries()
	args := map[string]any{"rule": "Errors logged", "kind": "for", "for": "15m"}
	var out proposeOut
	if failed, text := call(t, agent, "propose", args, &out); failed {
		t.Fatalf("propose: %s", text)
	}
	var r ruleDetailOut
	if failed, text := call(t, agent, "rule", map[string]any{"name": "Errors logged"}, &r); failed || len(r.Proposals) != 1 ||
		r.Proposals[0].Backtest == nil || r.Proposals[0].Backtest.Searched == nil || r.Proposals[0].Backtest.Searched.Real == nil {
		t.Errorf("rule: %s %+v", text, r.Proposals)
	}
	if n := tries(); n != swepts+1 {
		t.Errorf("%d tries of the agent's after a proposal, %d before", n, swepts)
	}
	if _, err := s.l.Move(context.Background(), out.ID, []string{ledger.StateProposed}, ledger.StateDropped, ana, ledger.Step{}); err != nil {
		t.Fatal(err)
	}
	s.tries.limit = 1
	searches := g.searched()
	args["for"] = "20m"
	if failed, text := call(t, agent, "propose", args, &out); !failed || g.searched() != searches {
		t.Errorf("past the tries: %v %s", failed, text)
	}
}

// searchedTestServer is g served, its URL.
func searchedTestServer(t *testing.T, g http.Handler) string {
	t.Helper()
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts.URL
}
