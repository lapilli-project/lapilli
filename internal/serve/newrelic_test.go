package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/alarmtest"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// New Relic's NRQL conditions read with --alarms and replayed against
// --newrelic's account (docs/design/newrelic.md, step 2), through a
// stand-in NerdGraph.

const (
	nrAccountURL = "https://api.newrelic.com/graphql?account=42"
	nrKey        = "NRAK-TESTKEY0123456789"
)

// nrCondition is a static condition of a policy: critical above 5 for five
// windows of a minute.
func nrCondition(id, name, query string, more map[string]any) map[string]any {
	c := map[string]any{"id": id, "name": name, "type": "STATIC", "enabled": true, "policyId": "900",
		"nrql":   map[string]any{"query": query, "dataAccountId": 42},
		"signal": map[string]any{"aggregationWindow": 60, "aggregationMethod": "EVENT_FLOW", "aggregationDelay": 120, "fillOption": "NONE"},
		"terms": []any{
			map[string]any{"priority": "CRITICAL", "operator": "ABOVE", "threshold": 5, "thresholdDuration": 300, "thresholdOccurrences": "ALL"},
		},
		"expiration": map[string]any{}}
	for k, v := range more {
		c[k] = v
	}
	return c
}

// nrStand is a stand-in account 42: a condition on Transaction, faceted by
// service, whose checkout is over its threshold from 06:00 to 06:30 on the
// day before now, as INC-1 asks, and whose search is over it for ten
// minutes, an hour of each of the days before; and an anomaly condition,
// which isn't replayed.
func nrStand() *alarmtest.NewRelic {
	day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	return &alarmtest.NewRelic{Key: nrKey, Account: 42,
		Conditions: []map[string]any{
			nrCondition("111", "Checkout latency", "SELECT average(duration) FROM Transaction FACET service", nil),
			nrCondition("222", "Latency anomaly", "SELECT average(duration) FROM Transaction FACET service", map[string]any{"type": "BASELINE"}),
		},
		Data: map[string][]alarmtest.NewRelicSignal{"Transaction": {
			{Facet: "checkout", At: func(at time.Time) (any, int) {
				if !at.Before(day.Add(6*time.Hour)) && at.Before(day.Add(6*time.Hour+30*time.Minute)) {
					return 9.0, 4
				}
				return 1.0, 4
			}},
			{Facet: "search", At: func(at time.Time) (any, int) {
				if h := at.Hour(); at.Minute() < 10 && h >= 1 && h <= 20 && !at.Before(day) && at.Before(day.Add(24*time.Hour)) {
					return 8.0, 4
				}
				return 1.0, 4
			}},
		}},
	}
}

// nrServer is a server reading New Relic's conditions through a stand-in,
// whose history is none: only New Relic's conditions are replayed.
func nrServer(t *testing.T, st *alarmtest.NewRelic, more func(*Config)) *Server {
	t.Helper()
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte(nrKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := source.NewNerdGraph(nrAccountURL, keyFile, "lapilli-test")
	if err != nil {
		t.Fatal(err)
	}
	n.Transport, n.Now, n.PerMinute = &alarmtest.Transport{H: st}, func() time.Time { return now }, 1<<30
	n.Sleep = func(context.Context, time.Duration) error { return nil }
	s, _ := serverWith(t, nil, func(c *Config) {
		c.RulesPath, c.Impact, c.ImpactFor = "", "", 0
		c.UserHeader, c.Editors, c.Admins = "X-Forwarded-Email", []string{"*"}, []string{ana}
		c.Alarms = []AlarmsAt{{Source: "newrelic-prod", URL: nrAccountURL}}
		c.AlarmsEvery = -1
		c.NewRelic = n
		c.IncidentsListen, c.FiringsToken = "127.0.0.1:0", tokenFile(t, firingsTok)
		c.CheckReplay = true
		if more != nil {
			more(c)
		}
	})
	raw := ""
	if err := s.look(context.Background(), &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(context.Background(), true)
	return s
}

// The conditions are read every --alarms-every, replayed in a run and
// judged as any rule is: checkout's window caught INC-1, search's ten
// minutes caught nothing. The anomaly condition is listed, not replayed.
func TestNewRelicReplayedInServe(t *testing.T) {
	parallel(t)
	s := nrServer(t, nrStand(), func(c *Config) { keepRecord(c) })
	h := s.Handler()
	code, body, _ := get(t, h, "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z")
	var rep verdict.Report
	if err := json.Unmarshal([]byte(body), &rep); code != 200 || err != nil {
		t.Fatalf("%d %v\n%s", code, err, body)
	}
	got := map[string]verdict.RuleResult{}
	for _, r := range rep.Rules {
		got[r.Rule] = r
	}
	// Told apart from the anomaly's by nothing: its own name.
	if len(rep.Rules) != 2 {
		t.Fatalf("rules %+v", rep.Rules)
	}
	checkout := got["Checkout latency"]
	if checkout.Firings != 21 || checkout.White != 1 || !checkout.Noisy || checkout.Severity != "critical" || checkout.Unsupported != "" {
		t.Errorf("the replayed condition: %+v", checkout)
	}
	if a := got["Latency anomaly"]; a.Unsupported == "" || !strings.Contains(a.Unsupported, "anomaly") || a.Firings != 0 {
		t.Errorf("the anomaly condition: %+v", a)
	}
	if len(rep.Incidents) != 1 || rep.Incidents[0].ID != "INC-1" || len(rep.Incidents[0].CaughtBy) != 1 || rep.Incidents[0].CaughtBy[0].Rule != "Checkout latency" {
		t.Errorf("incidents %+v", rep.Incidents)
	}
}

// Every page of a New Relic rule renders, in English and in Korean, with
// what the replay can't see said in the reader's language.
func TestNewRelicPages(t *testing.T) {
	parallel(t)
	s := nrServer(t, nrStand(), func(c *Config) { keepRecord(c) })
	h := s.Handler()
	for _, path := range []string{"/", "/rules", "/rules/Checkout%20latency", "/rules/Checkout%20latency?tab=firings", "/rules/Checkout%20latency?tab=versions",
		"/rules/Checkout%20latency?tab=sweep", "/rules/Latency%20anomaly", "/incidents", "/incidents/INC-1", "/firings?day=2026-11-02", "/runs", "/sources"} {
		if code, body, _ := get(t, h, path); code != http.StatusOK {
			t.Errorf("%s: %d %s", path, code, zzMsg(body))
		}
	}
	_, en, _ := get(t, h, "/rules/Checkout%20latency")
	if !strings.Contains(plain(en), "it is a New Relic condition, replayed on its data as New Relic keeps it now") {
		t.Errorf("the page doesn't say how it is replayed:\n%s", plain(en))
	}
	_, anomaly, _ := get(t, h, "/rules/Latency%20anomaly")
	if !strings.Contains(plain(anomaly), "it is an anomaly condition, whose band is New Relic's own model of the signal") {
		t.Errorf("the anomaly condition's page:\n%s", plain(anomaly))
	}
	ko := plain(getIn(t, h, "/rules/Checkout%20latency", "ko"))
	if !strings.Contains(ko, "New Relic 조건이에요") || strings.Contains(ko, "it is a New Relic condition") {
		t.Errorf("the Korean page:\n%s", ko)
	}
	koAnomaly := plain(getIn(t, h, "/rules/Latency%20anomaly", "ko"))
	if !strings.Contains(koAnomaly, "이상 탐지 조건") || strings.Contains(koAnomaly, "it is an anomaly condition") {
		t.Errorf("the Korean anomaly page:\n%s", koAnomaly)
	}
}

// plain is a page's text, its tags and its entities gone.
func plain(body string) string {
	var out strings.Builder
	in := false
	for _, r := range body {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
			out.WriteByte(' ')
		case !in:
			out.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(strings.NewReplacer("&#39;", "'", "&amp;", "&", "&quot;", `"`).Replace(out.String())), " ")
}

var _ = slices.Contains[[]string]
var _ = ledger.ErrNotFound

// A New Relic condition's sweep, its change and its near misses are not yet:
// the page says so in each language, and a proposal or a sweep is refused
// with nothing written anywhere.
func TestNewRelicNotYet(t *testing.T) {
	parallel(t)
	s := nrServer(t, nrStand(), func(c *Config) { keepRecord(c) })
	h := s.Handler()
	for lang, want := range map[string][]string{
		"en": {"Not yet for New Relic's conditions: their near misses", "a change to one is made in New Relic"},
		"ko": {"New Relic 조건은 아직 지원하지 않아요. 탐지할 뻔한 경우", "변경은 New Relic에서 하고"},
	} {
		page := plain(getIn(t, h, "/rules/Checkout%20latency", lang))
		for _, w := range want {
			if !strings.Contains(page, w) {
				t.Errorf("%s: the rule page doesn't say %q", lang, w)
			}
		}
	}
	sweep := plain(getIn(t, h, "/rules/Checkout%20latency?tab=sweep", "ko"))
	if !strings.Contains(sweep, "임계값과 지속 시간을 훑어보지 않아요") || strings.Contains(sweep, "값 훑어보기") {
		t.Errorf("the sweep tab:\n%.600s", sweep)
	}
	if _, _, err := s.sweepRule(context.Background(), "Checkout latency", false, false); err == nil || !strings.Contains(err.Error(), "Not yet for New Relic") {
		t.Errorf("a sweep: %v", err)
	}
	if _, err := s.propose(context.Background(), ask{Rule: "Checkout latency", Kind: "threshold", Value: 2}, "ed@example.com", false, false); err == nil || !strings.Contains(err.Error(), "Not yet for New Relic") {
		t.Errorf("a proposal: %v", err)
	}
}

// The history copied in by recipes/firings/newrelic.sh is tied to its
// condition by its ID (alarm_id) and its priority (severity): a condition
// that isn't replayed is one rule with its history, which is its record; a
// condition that is replayed is judged by its replay, and its copied history
// is not counted a second time.
func TestNewRelicHistoryTied(t *testing.T) {
	parallel(t)
	s := nrServer(t, nrStand(), func(c *Config) { keepRecord(c) })
	ctx := context.Background()
	copyFirings(t, s, "newrelic-prod", "2026-11-01T00:00:00Z", "2026-11-03T00:00:00Z",
		`{"rule":"Latency anomaly","labels":{"alarm_id":"222","severity":"critical","service":"checkout"},"start":"2026-11-02T06:00:00Z","end":"2026-11-02T06:30:00Z"}`+"\n"+
			`{"rule":"Checkout latency","labels":{"alarm_id":"111","severity":"critical","service":"checkout"},"start":"2026-11-02T06:00:00Z","end":"2026-11-02T06:30:00Z"}`+"\n")
	s.jobs(ctx, false)
	h := s.Handler()
	_, body, _ := get(t, h, "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z")
	var rep verdict.Report
	if err := json.Unmarshal([]byte(body), &rep); err != nil {
		t.Fatalf("%v\n%s", err, body)
	}
	got := map[string][]verdict.RuleResult{}
	for _, r := range rep.Rules {
		got[r.Rule] = append(got[r.Rule], r)
	}
	if a := got["Latency anomaly"]; len(a) != 1 || a[0].Firings != 1 || a[0].Replayed {
		t.Errorf("the anomaly condition and its history are one rule, of one firing: %+v", a)
	}
	n := 0
	for _, r := range got["Checkout latency"] {
		if r.Replayed {
			n += r.Firings
		}
	}
	if n != 21 {
		t.Errorf("the replayed condition counts its replay, not its history too: %d firings in %+v", n, got["Checkout latency"])
	}
	_, page, _ := get(t, h, "/rules/Latency%20anomaly")
	if strings.Contains(plain(page), "it has no record, since no history is tied to it") || !strings.Contains(plain(page), "its history, copied in under newrelic-prod from 2026-11-01 on, is its record") {
		t.Errorf("the anomaly condition's page doesn't say its history is its record:\n%.1500s", plain(page))
	}
}

// The conditions are read again each --alarms-every, not each run: two
// reads inside it ask New Relic once, one after it asks again.
func TestNewRelicReadEvery(t *testing.T) {
	parallel(t)
	s := nrServer(t, nrStand(), func(c *Config) { c.AlarmsEvery = 10 * time.Minute })
	reads := func() int {
		_, docs := s.cfg.NewRelic.Transport.(*alarmtest.Transport).H.(*alarmtest.NewRelic).Asked()
		n := 0
		for _, d := range docs {
			if strings.Contains(d, "nrqlConditionsSearch") {
				n++
			}
		}
		return n
	}
	ctx := context.Background()
	first := reads()
	if first == 0 {
		t.Fatal("the conditions weren't read")
	}
	for range 2 {
		if _, err := s.alarms[0].Docs(ctx, s.alarmsEvery()); err != nil {
			t.Fatal(err)
		}
	}
	if got := reads(); got != first {
		t.Errorf("read again inside --alarms-every: %d reads after %d", got, first)
	}
	s.now = func() time.Time { return now.Add(11 * time.Minute) }
	if _, err := s.alarms[0].Docs(ctx, s.alarmsEvery()); err != nil {
		t.Fatal(err)
	}
	if got := reads(); got != first+1 {
		t.Errorf("not read again after --alarms-every: %d reads after %d", got, first)
	}
}

// The replay is paced by --newrelic-requests: at 120 a minute, the client
// waits its turn for each request past the first (counted, not timed).
func TestNewRelicPaced(t *testing.T) {
	parallel(t)
	var slept int
	s := nrServer(t, nrStand(), func(c *Config) {
		c.NewRelic.PerMinute = 120
		c.NewRelic.Sleep = func(context.Context, time.Duration) error { slept++; return nil }
	})
	_ = s
	nrqls, _ := s.cfg.NewRelic.Transport.(*alarmtest.Transport).H.(*alarmtest.NewRelic).Asked()
	if len(nrqls) < 2 || slept < len(nrqls)-1 {
		t.Errorf("%d NRQL requests, and the client waited %d times", len(nrqls), slept)
	}
}

// The conditions are replayed wherever rules are, not in the runs alone: in
// an incident's backtest, and in a change's, side by side.
func TestNewRelicReplayedWhereverRulesAre(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := nrServer(t, nrStand(), func(c *Config) { keepRecord(c) })
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	current, err := s.parse(ctx, latest)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	current = slices.DeleteFunc(slices.Clone(current), func(r rules.Rule) bool { return r.Name != "Checkout latency" })
	cmp, err := s.replayCompared(ctx, s.h, 1, nil, current, 0, from, from.Add(12*time.Hour), time.Minute, o)
	if err != nil || len(cmp.After.Rules) != 1 || !cmp.After.Rules[0].Replayed || cmp.After.Rules[0].Firings == 0 {
		t.Errorf("a change's backtest: %v %+v", err, cmp)
	}
	b, err := s.backtestIncident(ctx, "INC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(b)
	if err != nil || !strings.Contains(string(out), "Checkout latency") || strings.Contains(string(out), "no New Relic to ask") {
		t.Errorf("an incident's backtest: %v %s", err, out)
	}
}

// Every replay serve makes, and every step after one that asks a history, is given its New Relic and its Datadog
// (withOthers): one that isn't would leave each of their rules out.
func TestReplaysAreGivenNewRelic(t *testing.T) {
	parallel(t)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`(?:replay\.(?:Run|RunEach|SweepRule|Plan)|source\.(?:NearMisses|Rooms|RoomsOf|Suggest|SuggestKeep|CompareRooms|CompareSweeps|Unrecorded))\((?:\w+, )?([^\n]*)`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			n++
			if !strings.HasPrefix(m[1], "s.withOthers(") {
				t.Errorf("%s: %s", f, m[0])
			}
		}
	}
	if n < 21 {
		t.Errorf("found %d replays, want 21 at least", n)
	}
}
