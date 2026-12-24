package serve

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
)

// searchedPort is a server with the pull request port on, keeping g's rules,
// with --grafana-searches most and --grafana-searches-per-rule perRule (none
// for 0), its searches paced at pace.
func searchedPort(t *testing.T, g *errorsGrafana, most, perRule int, pace *prom.Pace) *btSet {
	t.Helper()
	return searchedPortThrough(t, g, most, perRule, pace, nil)
}

// searchedPortThrough is searchedPort, Grafana as serves answers it, its
// config changed by more.
func searchedPortThrough(t *testing.T, serves http.Handler, most, perRule int, pace *prom.Pace, more func(*Config)) *btSet {
	t.Helper()
	ts := searchedTestServer(t, serves)
	tok := tokenFile(t, "glsa_viewer")
	return btServer(t, nil, "", func(c *Config) {
		if more != nil {
			defer more(c)
		}
		c.RulesPath, c.Grafana, c.GrafanaToken = "", ts, tok
		c.JudgedHistory = &source.GrafanaHistory{URL: ts, TokenFile: tok, Agent: "test"}
		if most > 0 {
			c.Searches = &Searches{Most: most, PerRule: perRule, New: func(pluginOf func(string) string, warn func(string)) replay.Searcher {
				return &source.GrafanaSearch{Base: ts, TokenFile: tok, Agent: "test", PluginOf: pluginOf, Warn: warn,
					Limit: func(string) *prom.Limiter { return prom.NewLimiterPaced(pace) }}
			}}
		}
	})
}

// errorsFile is g's rule as a pull request's file holds it, changed.
func errorsFile(g *errorsGrafana, change func(rule map[string]any)) string {
	g.mu.Lock()
	b, _ := json.Marshal(g.rule)
	g.mu.Unlock()
	var rule map[string]any
	json.Unmarshal(b, &rule)
	if change != nil {
		change(rule)
	}
	out, _ := json.Marshal(map[string]any{"apiVersion": 1, "groups": []any{map[string]any{"orgId": 1, "name": "shop", "folder": "Ops", "interval": "1m", "rules": []any{rule}}}})
	return string(out)
}

func ruleData(rule map[string]any, i int) map[string]any {
	return rule["data"].([]any)[i].(map[string]any)
}

func ruleModel(rule map[string]any, i int) map[string]any {
	return ruleData(rule, i)["model"].(map[string]any)
}

func threshold(n int) func(map[string]any) {
	return func(r map[string]any) {
		ruleModel(r, 2)["conditions"].([]any)[0].(map[string]any)["evaluator"].(map[string]any)["params"] = []any{n}
	}
}

func both(fs ...func(map[string]any)) func(map[string]any) {
	return func(r map[string]any) {
		for _, f := range fs {
			f(r)
		}
	}
}

// The port searches a change that asks what a rule in effect asks, once for
// both sides, in its lane; and says nothing of the data source but its kind.
func TestBacktestPortSearches(t *testing.T) {
	parallel(t)
	g := newErrorsGrafana()
	pace := prom.NewPace(1000)
	b := searchedPort(t, g, 100_000, 100_000, pace)
	md, rep := b.done(t, b.plain, btBody(errorsFile(g, nil), errorsFile(g, threshold(20)), map[string]any{"days": 3, "room": true, "sweep": true}))
	var n int
	g.set(func() { n = len(g.windows) })
	// A minute each over three days and what is looked back over, once.
	if n < 3*1440 || n > 3*1440+90 {
		t.Errorf("%d evaluations asked", n)
	}
	if got := g.searched(); got > n+n/10 {
		t.Errorf("%d searches for %d evaluations: once for both sides", got, n)
	}
	rules, _ := rep["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("rules: %v\n%s", rules, md)
	}
	rc := rules[0].(map[string]any)
	before, after := rc["before"].(map[string]any), rc["after"].(map[string]any)
	if before["firings"] != float64(1) || after["firings"] != float64(0) || before["unsupported"] != nil || after["unsupported"] != nil {
		t.Errorf("%v %v", before, after)
	}
	if !strings.Contains(md, "Searched through Grafana's query API: `Errors logged` (`Elasticsearch`).") || strings.Contains(md, "12.9.7") {
		t.Errorf("what it searched with:\n%s", md)
	}
	b.s.btPort.lanesMu.Lock()
	lane := b.s.btPort.searchLanes[pace]
	b.s.btPort.lanesMu.Unlock()
	if lane == nil || lane.Pace() == pace || lane.Pace().Rate() != 250 || pace.Reserved() != 0.25 {
		t.Errorf("the lane: %v, reserved %v", lane, pace.Reserved())
	}
	if l := b.s.btPort.asked.Of("grafana"); len(l.Answers) == 0 || l.Answers["2xx"]+l.Answers["ok"] == 0 {
		t.Errorf("not counted: %+v", l)
	}
}

// A search no rule in effect asks is asked by nobody: the rule is left out on
// both sides, with why, whatever the request says of the rule in effect.
func TestBacktestPortSearchesOnlyInEffect(t *testing.T) {
	parallel(t)
	g := newErrorsGrafana()
	// A second rule in effect, on another data source.
	other := newErrorsGrafana().rule
	other["uid"], other["title"] = "other", "Other errors"
	ruleData(other, 0)["datasourceUid"] = "es2"
	ruleModel(other, 0)["query"] = "status:503"
	g.more = []any{other}
	b := searchedPort(t, g, 100_000, 100_000, nil)
	query := func(r map[string]any) { ruleModel(r, 0)["query"] = "user:ana AND status:500" }
	changes := map[string]func(map[string]any){
		"query": query,
		"refId": func(r map[string]any) {
			ruleData(r, 0)["refId"], ruleModel(r, 0)["refId"] = "Z", "Z"
			ruleModel(r, 1)["expression"] = "Z"
		},
		"metric": func(r map[string]any) {
			ruleModel(r, 0)["metrics"] = []any{map[string]any{"id": "1", "type": "max", "field": "amount"}}
		},
		"aggregation": func(r map[string]any) {
			ruleModel(r, 0)["bucketAggs"] = append([]any{map[string]any{"id": "3", "type": "terms", "field": "user"}}, ruleModel(r, 0)["bucketAggs"].([]any)...)
		},
		"time field":    func(r map[string]any) { ruleModel(r, 0)["timeField"] = "seen_at" },
		"longer window": func(r map[string]any) { ruleData(r, 0)["relativeTimeRange"] = map[string]any{"from": 3600, "to": 0} },
		"interval": func(r map[string]any) {
			ruleModel(r, 0)["bucketAggs"] = []any{map[string]any{"id": "2", "type": "date_histogram", "settings": map[string]any{"interval": "10s"}}}
		},
		"other index": func(r map[string]any) { ruleData(r, 0)["datasourceUid"] = "es2" },
		// The type is Grafana's word, not the file's.
		"said to be PromQL": both(query, func(r map[string]any) {
			ruleModel(r, 0)["datasource"] = map[string]any{"type": "prometheus"}
		}),
	}
	check := func(name, before, after string) {
		t.Helper()
		md, rep := b.done(t, b.plain, btBody(before, after, map[string]any{"days": 3}))
		if !strings.Contains(md, "isn't one a rule in effect asks") {
			t.Errorf("%s:\n%s", name, md)
		}
		for _, x := range rep["rules"].([]any) {
			for _, side := range []string{"before", "after"} {
				r, _ := x.(map[string]any)[side].(map[string]any)
				if r != nil && r["unsupported"] == nil {
					t.Errorf("%s: %s is replayed: %v", name, side, r)
				}
			}
		}
		if n := g.searched(); n != 0 {
			t.Fatalf("%s: %d searches: %v", name, n, g.windows)
		}
	}
	for name, c := range changes {
		check(name, errorsFile(g, nil), errorsFile(g, c))
	}
	// A before that lies about the rule in effect.
	check("a lying before", errorsFile(g, query), errorsFile(g, both(query, threshold(20))))
	// A data source no rule in effect reads is refused, as without the flag.
	code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(errorsFile(g, nil),
		errorsFile(g, func(r map[string]any) { ruleData(r, 0)["datasourceUid"] = "es3" }), nil))
	if code != http.StatusBadRequest || !strings.Contains(m["error"].(string), "no rule in effect reads") || g.searched() != 0 {
		t.Errorf("another data source: %d %v", code, m)
	}
}

// Past a cap over the request's period a rule is left out, never shortened; a
// failed search says nothing of what Grafana answered; off, it is as before.
func TestBacktestPortSearchesCapsAndFailures(t *testing.T) {
	parallel(t)
	for flag, caps := range map[string][2]int{"--grafana-searches": {3000, 100_000}, "--grafana-searches-per-rule": {100_000, 3000}} {
		g := newErrorsGrafana()
		b := searchedPort(t, g, caps[0], caps[1], nil)
		md, _ := b.done(t, b.plain, btBody(errorsFile(g, nil), errorsFile(g, threshold(20)), map[string]any{"days": 3}))
		if !strings.Contains(md, "it would search past "+flag+" over the period: 2 whole days at most would fit") || g.searched() != 0 {
			t.Errorf("%s: %d searches:\n%s", flag, g.searched(), md)
		}
		// Which that many days then are.
		md, rep := b.done(t, b.plain, btBody(errorsFile(g, nil), errorsFile(g, threshold(20)), map[string]any{"days": 2}))
		if strings.Contains(md, "would search past") || g.searched() == 0 {
			t.Errorf("%s: two days: %v\n%s", flag, rep, md)
		}
	}
	g := newErrorsGrafana()
	g.fail = true
	b := searchedPort(t, g, 100_000, 100_000, nil)
	md, rep := b.done(t, b.plain, btBody(errorsFile(g, nil), errorsFile(g, threshold(20)), map[string]any{"days": 1}))
	js, _ := json.Marshal(rep)
	if g.searched() == 0 || !strings.Contains(md, "a search failed") || strings.Contains(md+string(js), "index not found") {
		t.Errorf("a failed search:\n%s\n%s", md, js)
	}
	g = newErrorsGrafana()
	b = searchedPort(t, g, 0, 0, nil)
	code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(errorsFile(g, nil), errorsFile(g, threshold(20)), nil))
	if code != http.StatusBadRequest || !strings.Contains(m["error"].(string), "no rule in effect reads") || g.searched() != 0 {
		t.Errorf("off: %d %v", code, m)
	}
}

// An incident's backtest searches the rules in effect that fit the caps; one
// past them, or whose search fails, is judged as without the flag.
func TestIncidentBacktestSearches(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	run := func(most, perRule int, fail bool) (*errorsGrafana, *Server, *incidentBacktest) {
		t.Helper()
		g := newErrorsGrafana()
		s := searchedServer(t, g, most, perRule)
		s.jobs(ctx, false)
		if _, err := s.l.Put(ctx, incident.Incident{ID: "ES-1", Start: errorsAt.Add(2 * time.Minute), End: errorsAt.Add(30 * time.Minute)}, "ana", s.cfg.Options); err != nil {
			t.Fatal(err)
		}
		g.set(func() { g.fail = fail })
		b, err := s.backtestIncident(ctx, "ES-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		return g, s, b
	}
	_, _, off := run(0, 0, false)
	if off.Searched != nil || len(off.Unreplayed) != 1 || len(off.View.CaughtBy) != 0 {
		t.Fatalf("off: %+v %v %v", off.Searched, off.Unreplayed, off.View.CaughtBy)
	}
	g, s, b := run(100_000, 100_000, false)
	// Grafana's history of the rule is in the ledger, a firing a minute
	// after the replay's. The backtest has the replay's alone: it has none
	// of a rule's history, without the flag either (off catches nothing).
	if n, err := s.l.RuleFiringsOn(ctx, ledger.GrafanaSource, "Errors logged", errorsAt, errorsAt.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("history: %d %v", n, err)
	}
	rs := latestRules(t, s)
	found := s.searchIncident(ctx, rs, errorsAt.Add(-time.Hour), errorsAt.Add(time.Hour), time.Minute)
	ran, fired := replay.RunEach(ctx, nil, [][]replay.Version{{{Rules: rs}}}, errorsAt.Add(-time.Hour), errorsAt.Add(time.Hour), time.Minute, 1)
	if len(fired[0]) != 0 {
		t.Errorf("fired without searching: %v", fired[0])
	}
	found.into(ran[0], &fired[0])
	if len(fired[0]) != 1 || !fired[0][0].Start.Equal(errorsAt) {
		t.Errorf("fired: %v", fired[0])
	}
	if len(b.View.CaughtBy) != 1 || b.View.CaughtBy[0].Delay != -2*time.Minute || len(b.View.FiredAfter) != 0 {
		t.Errorf("caught: %+v %+v", b.View.CaughtBy, b.View.FiredAfter)
	}
	if b.Searched == nil || b.Searched.Rules != 1 || len(b.Searched.PastCap) != 0 || len(b.Unreplayed) != 0 ||
		len(b.View.CaughtBy) != 1 || b.View.CaughtBy[0].Rule != "Errors logged" || g.searched() == 0 {
		t.Errorf("searched: %+v %v %+v", b.Searched, b.Unreplayed, b.View)
	}
	code, page, _ := ui(t, s.Handler(), http.MethodPost, "/incidents/ES-1/backtest", ana, "same-origin", nil)
	if code != http.StatusOK || !strings.Contains(page, "Rules searched through Grafana&#39;s query API: 1.") {
		t.Errorf("the page: %d %s", code, page[max(strings.Index(page, `id="backtest"`), 0):])
	}
	for flag, caps := range map[string][2]int{searchesFlag: {10, 100_000}, perRuleFlag: {100_000, 10}} {
		g, _, b := run(caps[0], caps[1], false)
		if b.Searched == nil || b.Searched.Rules != 0 || b.Searched.PastCap[flag] != 1 || !slices.Equal(b.Unreplayed, off.Unreplayed) || g.searched() != 0 {
			t.Errorf("%s: %+v %v, %d searches", flag, b.Searched, b.Unreplayed, g.searched())
		}
	}
	g, _, b = run(100_000, 100_000, true)
	// It says the search failed, not that such a rule is never replayed.
	if b.Searched != nil || len(b.Unreplayed) != 1 || !strings.Contains(b.Unreplayed[0], "index not found") || g.searched() == 0 {
		t.Errorf("failed: %+v %v", b.Searched, b.Unreplayed)
	}
	// Nor of one the time ran out for.
	found = s.searchIncident(ctx, rs, errorsAt.Add(-time.Hour), errorsAt.Add(time.Hour), time.Nanosecond)
	if len(found.ran) != 0 || found.said == nil || found.said.OutOfTime != 1 {
		t.Errorf("out of time: %+v", found)
	}
	s.searchRead.m = nil
	if _, err := s.searchedSources(ctx, rs[0].GrafanaUIDs()); err != nil {
		t.Fatal(err)
	}
	found = s.searchIncident(ctx, rs, errorsAt.Add(-time.Hour), errorsAt.Add(time.Hour), time.Nanosecond)
	ran, fired = replay.RunEach(ctx, nil, [][]replay.Version{{{Rules: rs}}}, errorsAt.Add(-time.Hour), errorsAt.Add(time.Hour), time.Minute, 1)
	found.into(ran[0], &fired[0])
	if ran[0][0].Unsupported != replay.Unfinished {
		t.Errorf("out of time, its data sources known: %q", ran[0][0].Unsupported)
	}
}

// latestRules are the rules in effect.
func latestRules(t *testing.T, s *Server) []rules.Rule {
	t.Helper()
	v, _, err := s.l.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rs, err := s.parse(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// searchedIncident is a server keeping g's rules with an incident ES-1 over
// its errors.
func searchedIncident(t *testing.T, g *errorsGrafana, most, perRule int) *Server {
	t.Helper()
	ctx := context.Background()
	s := searchedServer(t, g, most, perRule)
	s.jobs(ctx, false)
	if _, err := s.l.Put(ctx, incident.Incident{ID: "ES-1", Start: errorsAt.Add(2 * time.Minute), End: errorsAt.Add(30 * time.Minute)}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	return s
}

// errorsRuleTitled is g's rule under another uid and title, searching query.
func errorsRuleTitled(uid, title, query string) map[string]any {
	r := newErrorsGrafana().rule
	r["uid"], r["title"] = uid, title
	ruleModel(r, 0)["query"] = query
	return r
}

// Two searched rules of one title: told apart by their groups, the one whose
// search fails has nothing of the other's; not told apart, both are left.
func TestIncidentBacktestSearchesSharedTitles(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	for _, fails := range []string{"status:500", "status:502"} {
		g := newErrorsGrafana()
		g.groups = []any{map[string]any{"orgId": 1, "name": "cart", "folder": "Ops", "interval": "1m", "rules": []any{errorsRuleTitled("cart", "Errors logged", "status:502")}}}
		s := searchedIncident(t, g, 100_000, 100_000)
		g.set(func() { g.failQuery = fails })
		b, err := s.backtestIncident(ctx, "ES-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		kept, left := "Errors logged [Ops/cart]", "Errors logged [Ops/shop]"
		if fails == "status:502" {
			kept, left = left, kept
		}
		if b.Searched == nil || b.Searched.Rules != 1 || len(b.View.CaughtBy) != 1 || b.View.CaughtBy[0].Rule != kept ||
			len(b.Unreplayed) != 1 || !strings.HasPrefix(b.Unreplayed[0], left+" (") {
			t.Errorf("%s fails: %+v %+v %q", fails, b.Searched, b.View.CaughtBy, b.Unreplayed)
		}
	}
	g := newErrorsGrafana()
	g.more = []any{errorsRuleTitled("again", "Errors logged", "status:502")}
	s := searchedIncident(t, g, 100_000, 100_000)
	g.set(func() { g.failQuery = "status:502" })
	b, err := s.backtestIncident(ctx, "ES-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.Searched != nil || len(b.View.CaughtBy) != 0 || len(b.Unreplayed) == 0 || g.searched() != 0 {
		t.Errorf("one name: %+v %+v %q, %d searches", b.Searched, b.View.CaughtBy, b.Unreplayed, g.searched())
	}
}

// An agent's backtest of an incident says how many rules were searched.
func TestIncidentBacktestSearchesToAgent(t *testing.T) {
	parallel(t)
	for perRule, want := range map[int]incidentSearched{100_000: {Rules: 1}, 10: {PastCap: map[string]int{perRuleFlag: 1}}} {
		s := searchedIncident(t, newErrorsGrafana(), 100_000, perRule)
		_, out, err := s.toolIncident(context.Background(), nil, incidentAskedIn{ID: "ES-1"})
		if err != nil {
			t.Fatal(err)
		}
		if x := out.Searched; x == nil || x.Rules != want.Rules || !maps.Equal(x.PastCap, want.PastCap) {
			t.Errorf("%d: %+v", perRule, x)
		}
	}
}

// Grafana not read: the port refuses a request that needs it, to be asked
// again, and takes one of PromQL rules as ever; an incident's backtest is as
// without the flag.
func TestSearchesGrafanaUnread(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	g := newErrorsGrafana()
	b := searchedPort(t, g, 100_000, 100_000, nil)
	g.set(func() { g.noSettings = true })
	b.s.searchRead.m = nil
	code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(errorsFile(g, nil), errorsFile(g, threshold(20)), nil))
	if code == http.StatusAccepted || m["error"] != unreadSearches || g.searched() != 0 {
		t.Errorf("the port: %d %v", code, m)
	}
	md, _ := b.done(t, b.plain, btBody(ruleFile, changedRules, map[string]any{"days": 3}))
	if !strings.Contains(md, "`MoreErrors`") || strings.Contains(md, "Grafana") || g.searched() != 0 {
		t.Errorf("PromQL rules:\n%s", md)
	}

	off := searchedIncident(t, newErrorsGrafana(), 0, 0)
	want, err := off.backtestIncident(ctx, "ES-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	g = newErrorsGrafana()
	s := searchedIncident(t, g, 100_000, 100_000)
	g.set(func() { g.noSettings = true })
	s.searchRead.m = nil
	got, err := s.backtestIncident(ctx, "ES-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal([]any{want.View, want.Unreplayed, want.Searched})
	z, _ := json.Marshal([]any{got.View, got.Unreplayed, got.Searched})
	if string(a) != string(z) || g.searched() != 0 {
		t.Errorf("the incident:\n%s\n%s", a, z)
	}
}

// A searched rule that nearly caught an incident is said to have, from what
// its replay kept: no search past the cap, which holds only that.
func TestIncidentBacktestSearchesNearMiss(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	run := func(most int) (*errorsGrafana, *incidentBacktest) {
		g := newErrorsGrafana()
		threshold(11)(g.rule)
		s := searchedIncident(t, g, most, 100_000)
		b, err := s.backtestIncident(ctx, "ES-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		return g, b
	}
	g, _ := run(100_000)
	var asked int
	g.set(func() { asked = len(g.windows) })
	g, b := run(asked)
	var n int
	g.set(func() { n = len(g.windows) })
	if b.Searched == nil || b.Searched.Rules != 1 || len(b.View.CaughtBy) != 0 || len(b.View.NearMisses) != 1 ||
		b.View.NearMisses[0].Rule != "Errors logged" || n != asked || g.searched() > asked+asked/10 {
		t.Errorf("%+v %+v: %d windows of %d, %d searches", b.Searched, b.View.NearMisses, n, asked, g.searched())
	}
}

// searchHeld is g's Grafana with its searches counted: in are those in
// flight, most the most there were at once and all every one. With hang, one
// is answered only when its caller has given it up, and asked says one came.
type searchHeld struct {
	g             *errorsGrafana
	mu            sync.Mutex
	in, most, all int
	hang          bool
	asked         chan struct{}
}

func (h *searchHeld) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/ds/query" {
		h.g.ServeHTTP(w, r)
		return
	}
	h.mu.Lock()
	h.in, h.all = h.in+1, h.all+1
	h.most = max(h.most, h.in)
	hang := h.hang
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.in--
		h.mu.Unlock()
	}()
	if hang {
		// The server sees its caller gone once the body is read.
		io.Copy(io.Discard, r.Body)
		select {
		case h.asked <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return
	}
	time.Sleep(time.Millisecond) // so that those sent at once are here at once
	h.g.ServeHTTP(w, r)
}

// The lane's cap on requests at once holds the searches, however many rules
// are replayed at once.
func TestBacktestPortSearchesAtOnce(t *testing.T) {
	parallel(t)
	g := newErrorsGrafana()
	g.more = []any{errorsRuleTitled("two", "Two", "status:502"), errorsRuleTitled("three", "Three", "status:503"), errorsRuleTitled("four", "Four", "status:504")}
	held := &searchHeld{g: g}
	b := searchedPortThrough(t, held, 100_000, 100_000, nil, nil)
	b.s.btPort.parallel = 4 // the cap, 1, is then all that holds them
	file := func(n int) string {
		var all []any
		for _, r := range append([]any{g.rule}, g.more...) {
			var one map[string]any
			json.Unmarshal([]byte(errorsFile(&errorsGrafana{rule: r.(map[string]any)}, threshold(n))), &one)
			all = append(all, one["groups"].([]any)[0].(map[string]any)["rules"].([]any)...)
		}
		out, _ := json.Marshal(map[string]any{"apiVersion": 1, "groups": []any{map[string]any{"orgId": 1, "name": "shop", "folder": "Ops", "interval": "1m", "rules": all}}})
		return string(out)
	}
	md, _ := b.done(t, b.plain, btBody(file(5), file(20), map[string]any{"days": 1}))
	held.mu.Lock()
	defer held.mu.Unlock()
	if held.all < 4 || held.most != 1 {
		t.Errorf("%d searches, %d at once:\n%s", held.all, held.most, md)
	}
}

// A backtest cancelled, or out of --backtest-timeout, while it searches ends
// as another does, and asks nothing more.
func TestBacktestPortSearchesStopped(t *testing.T) {
	was := backtestPoll
	backtestPoll = 10 * time.Millisecond
	t.Cleanup(func() { backtestPoll = was })
	for _, how := range []string{"cancelled", "out of time"} {
		g := newErrorsGrafana()
		held := &searchHeld{g: g, asked: make(chan struct{}, 1)}
		b := searchedPortThrough(t, held, 100_000, 100_000, nil, func(c *Config) {
			if how == "out of time" {
				c.BacktestTimeout = 3 * time.Second
			}
		})
		held.mu.Lock()
		held.hang = true
		held.mu.Unlock()
		code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(errorsFile(g, nil), errorsFile(g, threshold(20)), map[string]any{"days": 1}))
		if code != http.StatusAccepted {
			t.Fatalf("POST: %d %v", code, m)
		}
		id, key := m["id"].(string), m["key"].(string)
		ran := make(chan ledger.Backtest)
		go func() { ran <- laneOnce(t, b.s) }()
		<-held.asked
		if how == "cancelled" {
			if code, _, _ := btAsk(t, b.h, "DELETE", "/v1/backtests/"+id, key, nil); code != 204 {
				t.Errorf("DELETE: %d", code)
			}
		}
		got := <-ran
		switch {
		case how == "cancelled" && got.State != ledger.BacktestCancelled:
			t.Errorf("cancelled: %+v", got)
		case how == "out of time" && (got.State != ledger.BacktestFailed || !strings.Contains(got.Error, "didn't finish within --backtest-timeout")):
			t.Errorf("out of time: %+v", got)
		}
		held.mu.Lock()
		all := held.all
		held.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		held.mu.Lock()
		if held.all != all || held.in != 0 {
			t.Errorf("%s: asking still: %d then %d, %d in flight", how, all, held.all, held.in)
		}
		held.mu.Unlock()
	}
}

// An incident's backtest takes first the rules Grafana's history has a
// firing of that agrees with it, then those whose labels agree, say nothing
// and contradict: they are searched when --grafana-searches holds one alone,
// and the rules not replayed stay as they were.
func TestIncidentBacktestSearchOrder(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	rule := func(uid, title, query, service string) map[string]any {
		r := errorsRuleTitled(uid, title, query)
		if service != "" {
			r["labels"] = map[string]any{"service": service}
		}
		return r
	}
	in := incident.Incident{ID: "ES-1", Start: errorsAt.Add(2 * time.Minute), End: errorsAt.Add(30 * time.Minute),
		Labels: incident.Labels{"service": {"shop"}}}
	// Each set in the order Grafana gives, the one to be searched last.
	for name, c := range map[string]struct {
		rules    []any
		searched string
	}{
		"labels agree": {[]any{rule("pay", "Payments", "q:pay", "payments"), rule("plain", "Plain", "q:plain", ""),
			rule("shop", "Shop", "q:shop", "shop")}, "q:shop"},
		"saying nothing before contradicting": {[]any{rule("pay", "Payments", "q:pay", "payments"),
			rule("tmpl", "Templated", "q:tmpl", "{{ $labels.service }}")}, "q:tmpl"},
		// Grafana's history, which has no service, has it firing then.
		"history first": {[]any{rule("shop", "Shop", "q:shop", "shop"), rule("errlog", "Errors logged", "q:errors", "payments")}, "q:errors"},
	} {
		g := newErrorsGrafana()
		g.rule, g.more = c.rules[0].(map[string]any), c.rules[1:]
		s := searchedServer(t, g, 100_000, 100_000, func(cfg *Config) { cfg.Parallel, cfg.Options.Match = 1, []string{"service"} })
		s.jobs(ctx, false)
		if _, err := s.l.Put(ctx, in, "ana", s.cfg.Options); err != nil {
			t.Fatal(err)
		}
		// What one rule takes: all three ask as many.
		rs := latestRules(t, s)
		var one []rules.Rule
		for _, r := range rs[:1] {
			can, err := s.asBacktested(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			one = append(one, can)
		}
		from, to := s.incidentHours(ledger.Incident{Incident: in}, s.cfg.Options, rs, rs)
		n, _ := replay.SearchCount([][]rules.Rule{one}, from, to, s.cfg.Step)
		s.cfg.Searches.Most = n
		b, err := s.backtestIncident(ctx, "ES-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		var asked []string
		g.set(func() {
			for w := range g.windows {
				if q := w[:strings.LastIndex(w, " ")]; !slices.Contains(asked, q) {
					asked = append(asked, q)
				}
			}
		})
		if !slices.Equal(asked, []string{c.searched}) || b.Searched == nil || b.Searched.Rules != 1 || b.Searched.PastCap[searchesFlag] != len(c.rules)-1 {
			t.Errorf("%s: asked %v, %+v", name, asked, b.Searched)
		}
		// Named in the rules' order still.
		var want, got []string
		for _, r := range rs {
			if can, err := s.asBacktested(ctx, r); err != nil || can.Graph.Searched["A"].Model["query"] != c.searched {
				want = append(want, r.Name)
			}
		}
		for _, u := range b.Unreplayed {
			got = append(got, u[:strings.Index(u, " (")])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: not replayed %v, want %v", name, got, want)
		}
	}
}

// Without the history the labels still order them, and the backtest goes on;
// without --grafana-searches the rules are as they are.
func TestSearchOrder(t *testing.T) {
	parallel(t)
	var logs strings.Builder
	s := searchedServer(t, newErrorsGrafana(), 10, 10, func(cfg *Config) { cfg.Options.Match = []string{"service"} })
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	rs := []rules.Rule{
		{Name: "pay", Labels: map[string]string{"service": "payments"}},
		{Name: "plain"},
		{Name: "shop", GroupLabels: map[string]string{"service": "shop"}},
		{Name: "plain too", Labels: map[string]string{"team": "shop"}},
	}
	in := incident.Incident{Start: errorsAt, Labels: incident.Labels{"service": {"shop"}}}
	names := func(rs []rules.Rule) (out []string) {
		for _, r := range rs {
			out = append(out, r.Name)
		}
		return out
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	want := []string{"shop", "plain", "plain too", "pay"}
	if got := names(s.searchOrder(gone, rs, in, s.cfg.Options)); !slices.Equal(got, want) || !strings.Contains(logs.String(), "without Grafana's history") {
		t.Errorf("%v, want %v: %s", got, want, logs.String())
	}
	if !slices.Equal(names(rs), []string{"pay", "plain", "shop", "plain too"}) {
		t.Errorf("the rules given were reordered: %v", names(rs))
	}
	// The incident's own match, as a signal's window has one.
	in.Match = []string{}
	if got := names(s.searchOrder(context.Background(), rs, in, s.cfg.Options)); !slices.Equal(got, names(rs)) {
		t.Errorf("no label matched on: %v", got)
	}
	s.cfg.Searches, in.Match = nil, nil
	if got := names(s.searchOrder(context.Background(), rs, in, s.cfg.Options)); !slices.Equal(got, names(rs)) {
		t.Errorf("off: %v", got)
	}
}

// --grafana-searches-time is how long an incident's backtest searches for,
// and it says how many rules the time ran out for.
func TestIncidentBacktestSearchesTime(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	g := newErrorsGrafana()
	s := searchedIncident(t, g, 100_000, 100_000)
	// The data sources known, so that the time runs out on the searches.
	if _, err := s.searchedSources(ctx, []string{"es"}); err != nil {
		t.Fatal(err)
	}
	s.cfg.Searches.Time = time.Nanosecond
	b, err := s.backtestIncident(ctx, "ES-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if x := b.Searched; x == nil || x.Rules != 0 || x.OutOfTime != 1 || len(b.Unreplayed) != 1 {
		t.Errorf("%+v %v", x, b.Unreplayed)
	}
	code, page, _ := ui(t, s.Handler(), http.MethodPost, "/incidents/ES-1/backtest", ana, "same-origin", nil)
	if code != http.StatusOK || !strings.Contains(page, "Rules the time to search ran out for: 1 (<code class=\"nb\">--grafana-searches-time</code> sets it).") ||
		strings.Contains(page, "Rules searched through") {
		t.Errorf("the page: %d %s", code, page[max(strings.Index(page, `id="backtest"`), 0):])
	}
}
