package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"

	"lapilli.dev/internal/verdict"
)

// ownServer is a server whose rule Errors (errors > 5) fires for checkout,
// over INC-1, and for search twenty times, each over a window of an impact
// signal whose expression reads errors too: the twenty are judged only by a
// signal that reads a metric the rule reads too. change sets the signals.
func ownServer(t *testing.T, change func(*Config)) *Server {
	t.Helper()
	ctx := context.Background()
	s, _ := server(t, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		keepRecord(c)
		if change != nil {
			change(c)
		}
	})
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	s.ready.Store(true)
	return s
}

const ownSentence = "20 of its 21 catches were judged only by an impact signal that reads a metric this rule reads too (<bdi>errors</bdi>): were that metric wrong, both could be."

// A rule's page says, under its precision, how many of its catches were
// judged only by an impact signal that reads a metric it reads too, and what
// to do; its JSON and MCP's rule have the fields; no other page says it.
func TestOwnMetricRulePageSingleSignal(t *testing.T) {
	parallel(t)
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	h := s.Handler()
	_, body, _ := get(t, h, "/rules/Errors")
	if !strings.Contains(body, "<summary>20 of them judged only by a signal that shares its metric ") || !strings.Contains(body, ownSentence) || !strings.Contains(body, "Dismiss a window that wasn&#39;t an incident, or tie the rule to a signal on another metric.") {
		t.Fatalf("the rule's page doesn't say it:\n%s", around(body, "impact signal"))
	}
	if !strings.Contains(body, `href="/incidents?source=impact"`) || !strings.Contains(body, `/settings?tab=criteria#incident-criteria`) {
		t.Errorf("the links to where it is done:\n%s", around(body, "impact signal"))
	}
	// Nothing on the overview, the rules list or the incidents' page.
	for _, path := range []string{"/", "/rules", "/incidents"} {
		if _, b, _ := get(t, h, path); strings.Contains(b, "reads a metric") || strings.Contains(b, "own_metric") {
			t.Errorf("%s says it", path)
		}
	}
	// The rule's line in the rules' JSON.
	_, js, _ := get(t, h, "/api/v1/rules")
	var v struct {
		Lines []struct {
			Name           string
			White          int
			WhiteOwnMetric int
			OwnMetric      []string
		}
	}
	if err := json.Unmarshal([]byte(js), &v); err != nil || len(v.Lines) != 1 || v.Lines[0].WhiteOwnMetric != 20 || len(v.Lines[0].OwnMetric) != 1 || v.Lines[0].OwnMetric[0] != "errors" || v.Lines[0].White != 21 {
		t.Errorf("the rule's JSON: %v %+v\n%s", err, v, js)
	}
}

// The rules' JSON inside a kind of marked window, or outside it, counts a
// part of the weeks' catches: it doesn't give the whole weeks' count beside
// them.
func TestOwnMetricNotOfMarked(t *testing.T) {
	parallel(t)
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	for path, want := range map[string]bool{"/api/v1/rules": true, "/api/v1/rules?weeks=12": true, "/api/v1/rules?outside=loadtest": false} {
		code, js, _ := get(t, s.Handler(), path)
		if code != 200 || !strings.Contains(js, `"White": 21`) || strings.Contains(js, `"WhiteOwnMetric": 20`) != want || strings.Contains(js, "WhiteOwnMetric") != want {
			t.Errorf("%s: %d, want it said %v\n%s", path, code, want, js)
		}
	}
}

// A report says it too, in the report and in each rule, with the metrics of
// each firing; nothing is read without the option, and redact= aliases the
// names.
func TestOwnMetricReportAndRedact(t *testing.T) {
	parallel(t)
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	h := s.Handler()
	var rep verdict.Report
	_, body, _ := get(t, h, "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z")
	if err := json.Unmarshal([]byte(body), &rep); err != nil || rep.WhiteOwnMetric != 20 || len(rep.Rules) != 1 || rep.Rules[0].WhiteOwnMetric != 20 {
		t.Fatalf("report: %v %d\n%s", err, rep.WhiteOwnMetric, body)
	}
	own := 0
	for _, j := range rep.Firings {
		if len(j.OwnMetric) == 1 && j.OwnMetric[0] == "errors" {
			own++
		}
	}
	if own != 20 {
		t.Errorf("%d firings with their metrics, want 20", own)
	}
	_, red, _ := get(t, h, "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z&redact=true")
	var hid verdict.Report
	if err := json.Unmarshal([]byte(red), &hid); err != nil || hid.WhiteOwnMetric != 20 {
		t.Fatalf("redacted: %v %d", err, hid.WhiteOwnMetric)
	}
	aliased := 0
	for _, j := range hid.Firings {
		for _, m := range j.OwnMetric {
			if m == "errors" {
				t.Errorf("a metric's name given in a redacted report: %v", j.OwnMetric)
			}
			aliased++
		}
	}
	if aliased != 20 || strings.Contains(red, `"errors"`) {
		t.Errorf("%d metrics aliased, want 20, in\n%.300s", aliased, red)
	}
	// With no firings asked for, the counts alone.
	_, bare, _ := get(t, h, "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z&firings=false")
	var counts verdict.Report
	if err := json.Unmarshal([]byte(bare), &counts); err != nil || counts.WhiteOwnMetric != 20 || len(counts.Firings) != 0 || strings.Contains(bare, "own_metric\":") && strings.Contains(bare, `"own_metric": [`) {
		t.Errorf("without firings: %v %d", err, counts.WhiteOwnMetric)
	}
}

// With no signal in effect, nothing is said and a report is what it was.
func TestOwnMetricNoSignal(t *testing.T) {
	parallel(t)
	s := ownServer(t, func(c *Config) { c.Impact = "" })
	h := s.Handler()
	_, body, _ := get(t, h, "/rules/Errors")
	_, rep, _ := get(t, h, "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z")
	if strings.Contains(body, "reads a metric") || strings.Contains(rep, "own_metric") {
		t.Errorf("said with no signal")
	}
}

// around is the lines of a page that hold text, for a message.
func around(body, text string) string {
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, text) {
			out = append(out, l[:min(len(l), 1200)])
		}
	}
	return strings.Join(out, "\n")
}

// ownServerWith is ownServer, with before called on the server once it is
// made and before it reads anything, to set what the Settings page does.
func ownServerWith(t *testing.T, change func(*Config), before func(*Server)) *Server {
	t.Helper()
	ctx := context.Background()
	s, _ := server(t, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		keepRecord(c)
		if change != nil {
			change(c)
		}
	})
	if before != nil {
		before(s)
	}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	s.ready.Store(true)
	return s
}

// ownPage is what the rule page says of Errors.
func ownPage(t *testing.T, s *Server) string {
	t.Helper()
	_, body, _ := get(t, s.Handler(), "/rules/Errors")
	if !strings.Contains(body, "impact signal that reads a metric this rule reads too") {
		return ""
	}
	return around(body, "impact signal that reads") + "\n" + around(body, "Dismiss a window")
}

// Said with the signals as they are set: a named signal, the one with no
// name read from --impact, or either as the Settings page sets it.
func TestOwnMetricSignalsInEffect(t *testing.T) {
	parallel(t)
	named := func(c *Config) {
		c.Impact = ""
		c.Signals = []ledger.SignalDef{{Name: "errs", Expr: "errors > 1", For: 5 * time.Minute, Record: true}}
	}
	for name, tc := range map[string]struct {
		change func(*Config)
		before func(*Server)
		tab    string
	}{
		"a named signal":                 {change: named, tab: "signals"},
		"the single signal, by --impact": {change: func(c *Config) { c.Impact = "errors > 1" }, tab: "criteria"},
		"the single signal, set on the Settings page": {change: func(c *Config) { c.Impact = "impact" },
			before: func(s *Server) {
				if err := s.l.SetSettings(context.Background(), map[string]string{"impact": "errors > 1"}, "ana"); err != nil {
					t.Fatal(err)
				}
			}, tab: "criteria"},
		"a named signal, set on the Settings page": {change: func(c *Config) { c.Impact = "" },
			before: func(s *Server) {
				u := uiSignal{Expr: "errors > 1", For: "5m", Record: true}
				if err := s.l.SetSettings(context.Background(), map[string]string{signalKey + "errs": u.text()}, "ana"); err != nil {
					t.Fatal(err)
				}
			}, tab: "signals"},
	} {
		t.Run(name, func(t *testing.T) {
			s := ownServerWith(t, tc.change, tc.before)
			page := ownPage(t, s)
			if !strings.Contains(page, ownSentence) || !strings.Contains(page, "tab="+tc.tab) {
				t.Errorf("the rule's page:\n%s", page)
			}
		})
	}
	// A signal that reads another metric: nothing is said.
	s := ownServerWith(t, func(c *Config) { c.Impact = "impact" }, nil)
	if got := ownPage(t, s); got != "" {
		t.Errorf("a signal on another metric:\n%s", got)
	}
}

// A window confirmed as an incident, one dismissed, are no catch judged
// only by a signal: the firing that caught the first has a person's
// incident to be borne out by, the second none at all.
func TestOwnMetricConfirmedAndDismissed(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	ins, err := s.l.Incidents(ctx, now.Add(-72*time.Hour), now, true)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, in := range ins {
		if in.Origin == "impact" && len(in.Labels["service"]) == 1 && in.Labels["service"][0] == "search" {
			keys = append(keys, in.ID)
		}
	}
	if len(keys) != 20 {
		t.Fatalf("%d windows of search", len(keys))
	}
	if _, err := s.l.Decide(ctx, keys[0], "confirmed", "", "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.Decide(ctx, keys[1], "dismissed", "", "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	want := "18 of its 20 catches were judged only by an impact signal that reads a metric this rule reads too (<bdi>errors</bdi>): were that metric wrong, both could be."
	if got := ownPage(t, s); !strings.Contains(got, want) {
		t.Errorf("want 18 of 20 (one confirmed, one dismissed):\n%s", got)
	}
	// Every window confirmed: nothing is said.
	for _, k := range keys[2:] {
		if _, err := s.l.Decide(ctx, k, "confirmed", "", "ana", s.cfg.Options); err != nil {
			t.Fatal(err)
		}
	}
	if got := ownPage(t, s); got != "" {
		t.Errorf("every window confirmed, yet:\n%s", got)
	}
}

// What is kept: by the ledger's generation (a write drops it), by the signals
// and by the rules in effect; and every version's documents are parsed once.
func TestOwnMetricKept(t *testing.T) {
	// Not in parallel with others: it counts what is parsed, in all.
	ctx := context.Background()
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	from, to := now.Add(-7*24*time.Hour), now.Add(time.Hour)
	ask := func() ledger.OwnRule { return s.ownOf(ctx, from, to, o, "Errors")["Errors"] }
	was, parses := ownWorked.Load(), namedReads.Load()
	x := ask()
	if x.White != 20 || len(x.Names) != 1 {
		t.Fatalf("%+v", x)
	}
	if ownWorked.Load()-was != 1 || namedReads.Load()-parses > 1 {
		t.Errorf("first: %d reads, %d parses", ownWorked.Load()-was, namedReads.Load()-parses)
	}
	parses = namedReads.Load()
	for range 3 {
		ask()
	}
	if ownWorked.Load()-was != 1 {
		t.Errorf("asked again with nothing changed: %d reads", ownWorked.Load()-was)
	}
	// Another rule's is its own, not what was kept of this one.
	if other := s.ownOf(ctx, from, to, o, "Nobody"); len(other) != 0 || ownWorked.Load()-was != 2 {
		t.Errorf("another rule: %+v after %d reads", other, ownWorked.Load()-was)
	}
	was++
	// A write to the ledger is a new generation: worked out again, but the
	// versions' documents aren't parsed again.
	if err := s.l.SetSettings(ctx, map[string]string{"lead": "10m"}, "ana"); err != nil {
		t.Fatal(err)
	}
	ask()
	if ownWorked.Load()-was != 2 {
		t.Errorf("after a write: %d reads, want 2", ownWorked.Load()-was)
	}
	if namedReads.Load() != parses {
		t.Errorf("the documents were parsed again: %d times", namedReads.Load()-parses)
	}
	// The signals changed, the ledger's generation not: not the same answer.
	gen := s.l.Gen()
	s.cfg.Impact = "errors > 2"
	ask()
	if s.l.Gen() != gen || ownWorked.Load()-was != 3 {
		t.Errorf("with the signal changed: gen %d→%d, %d reads, want 3", gen, s.l.Gen(), ownWorked.Load()-was)
	}
	// The rules changed.
	before := ownWorked.Load()
	vs, err := s.versions(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	_, _, key1 := s.ownFrom(ctx, from, to)
	if err := os.WriteFile(filepath.Join(s.cfg.RulesPath, "shop.yaml"), []byte(strings.Replace(ruleFile, "for: 2m", "for: 3m", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	if vs2, _ := s.versions(ctx, from, to); len(vs2) <= len(vs) {
		t.Fatalf("no new version: %d, %d", len(vs), len(vs2))
	}
	if _, _, key2 := s.ownFrom(ctx, from, to); key1 == key2 {
		t.Error("the rules changed and what the answer is kept by didn't")
	}
	ask()
	if ownWorked.Load() != before+1 {
		t.Errorf("after the rules changed: %d reads", ownWorked.Load()-before)
	}
}

// What is kept is bounded.
func TestOwnMetricKeptBounded(t *testing.T) {
	ctx := context.Background()
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	o, _ := s.options(ctx)
	defer func(n int) { ownKept = n }(ownKept)
	ownKept = 2
	for i := range 6 {
		s.ownOf(ctx, now.Add(-time.Duration(8+i)*24*time.Hour), now.Add(time.Hour), o, "Errors")
	}
	s.owns.Lock()
	defer s.owns.Unlock()
	if n := len(s.owns.by); n == 0 || n > 2 {
		t.Errorf("kept %d counts, want some and at most 2", n)
	}
}

// Versions whose recording rules say the same keep them once: a history is
// mostly versions of alerting rules.
func TestOwnMetricRecordingsShared(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := server(t, func(c *Config) { c.Impact = "errors > 1" })
	raw := ""
	for _, x := range [][2]string{{"5m", "2m"}, {"5m", "3m"}, {"10m", "4m"}} {
		if err := os.WriteFile(filepath.Join(dir, "shop.yaml"), fmt.Appendf(nil, `groups:
  - name: shop
    rules:
      - record: job:errors:rate
        expr: rate(errors[%s])
      - alert: ByRecording
        expr: job:errors:rate > 5
        for: %s
`, x[0], x[1]), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
	}
	vs, err := s.versions(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || len(vs) < 3 {
		t.Fatalf("%d versions: %v", len(vs), err)
	}
	vs = vs[len(vs)-3:]
	if a, b, c := vs[0].recorded, vs[1].recorded, vs[2].recorded; a == nil || a != b || a == c {
		t.Errorf("the recording rules kept: %p, %p with the same, %p with others", a, b, c)
	}
}

// tooManyRecorded is a file that reads, but not with its recording rules
// collected: each is charged its group's labels.
func tooManyRecorded() string {
	var b strings.Builder
	b.WriteString("groups:\n- name: recorded\n  labels:\n")
	for i := range 3000 {
		fmt.Fprintf(&b, "    label_%04d: value_%04d\n", i, i)
	}
	b.WriteString("  rules:\n")
	for i := range 3000 {
		fmt.Fprintf(&b, "  - record: job:r%04d:rate5m\n    expr: rate(r%04d[5m])\n", i, i)
	}
	b.WriteString("- name: alerts\n  rules:\n  - alert: Errors\n    expr: errors > 5\n    for: 2m\n")
	return b.String()
}

// A version whose documents read, but not with their recording rules
// collected (they count towards what a file may make), is read without
// them: its rules are what they were, and the log says it once.
func TestOwnMetricRecordingsFail(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := server(t, func(c *Config) { c.Impact = "errors > 1" })
	var logs logBuffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	if err := os.WriteFile(filepath.Join(dir, "shop.yaml"), []byte(tooManyRecorded()), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		vs, err := s.versions(ctx, now.Add(-time.Hour), now.Add(time.Hour))
		if err != nil || len(vs) == 0 {
			t.Fatalf("%d versions: %v", len(vs), err)
		}
		v := vs[len(vs)-1]
		if len(v.Rules) != 1 || v.Rules[0].Name != "Errors" || v.recorded != nil || v.recorded.Reads() != nil {
			t.Errorf("%d rules, recordings %v", len(v.Rules), v.recorded)
		}
	}
	if n := strings.Count(logs.String(), "the recording rules of a version of the rules weren't read"); n != 1 {
		t.Errorf("told %d times:\n%.2000s", n, logs.String())
	}
	if fn := s.withOwn(ctx, verdict.Options{}, now.Add(-time.Hour), now).OwnMetric; fn == nil || len(fn("Errors", "")) != 1 {
		t.Error("the rule's own expression isn't read without the recordings")
	}
}

// A recorded series is the metrics its recording rule reads, from the
// recording rules in the versions' documents.
func TestOwnMetricThroughRecordings(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, rules := server(t, func(c *Config) { c.Impact = "errors > 1" })
	os.WriteFile(filepath.Join(rules, "shop.yaml"), []byte(`groups:
  - name: shop
    rules:
      - record: job:errors:rate5m
        expr: rate(errors[5m])
      - alert: ByRecording
        expr: job:errors:rate5m > 5
        for: 2m
      - alert: Other
        expr: up == 0
`), 0o644)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	fn := s.withOwn(ctx, verdict.Options{}, now.Add(-time.Hour), now).OwnMetric
	if fn == nil {
		t.Fatal("no function")
	}
	if got := fn("ByRecording", ""); len(got) != 1 || got[0] != "errors" {
		t.Errorf("a rule on a recorded series: %v, want errors", got)
	}
	if got := fn("Other", ""); len(got) != 0 {
		t.Errorf("a rule on another metric: %v", got)
	}
}

// A cut read is logged and says nothing, not a part.
func TestOwnMetricCutLogged(t *testing.T) {
	ctx := context.Background()
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	var logs logBuffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	o, _ := s.options(ctx)
	defer func(n int) { ledger.OwnRows = n }(ledger.OwnRows)
	ledger.OwnRows = 5
	if x := s.ownOf(ctx, now.Add(-7*24*time.Hour), now.Add(time.Hour), o, "Errors")["Errors"]; x.White != 0 {
		t.Errorf("a cut read says %+v", x)
	}
	if !strings.Contains(logs.String(), "than one read looks at") {
		t.Errorf("not logged:\n%s", logs.String())
	}
	if got := ownPage(t, s); got != "" {
		t.Errorf("the page says it of a cut read:\n%s", got)
	}
}

// MCP's rule has the fields.
func TestOwnMetricMCPRule(t *testing.T) {
	parallel(t)
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	look := connect(t, ts.URL, "ana@example.com")
	var r ruleDetailOut
	if failed, text := call(t, look, "rule", map[string]any{"name": "Errors"}, &r); failed || r.Rule.WhiteOwnMetric != 20 || len(r.Rule.OwnMetric) != 1 || r.Rule.OwnMetric[0] != "errors" || r.Rule.White != 21 {
		t.Errorf("rule: %s %+v", text, r.Rule)
	}
	// Not in the list of rules.
	var rs rulesOut
	if failed, text := call(t, look, "rules", nil, &rs); failed || len(rs.Rules) != 1 || rs.Rules[0].WhiteOwnMetric != 0 {
		t.Errorf("rules: %s %+v", text, rs)
	}
}

// ownDigest is the digest's text for the span the firings are in, and its
// report, of everyone or of a team.
func ownDigest(t *testing.T, s *Server, team string) (string, *verdict.Report) {
	t.Helper()
	ctx := context.Background()
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	from, to := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	if team == "" {
		rep, err := s.digestReport(ctx, from, to, o)
		if err != nil {
			t.Fatal(err)
		}
		text, err := s.digestText(ctx, rep, nil, from, to, nil)
		if err != nil {
			t.Fatal(err)
		}
		return text, rep
	}
	own, err := s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tm, ok := own.team(team)
	if !ok {
		t.Fatalf("no team %s", team)
	}
	judged, err := s.digestReportFor(ctx, from, to, o, &tm)
	if err != nil {
		t.Fatal(err)
	}
	part := teamReport(judged, own, tm, o.Hours)
	text, err := s.digestText(ctx, part, nil, from, to, &tm)
	if err != nil {
		t.Fatal(err)
	}
	return text, part
}

// The weekly digest says it in one line, with the lines about precision and
// before the table, in its language; with none such catch it is what it was.
func TestOwnMetricDigest(t *testing.T) {
	parallel(t)
	line := "20 of the 21 catches were judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be."
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	text, rep := ownDigest(t, s, "")
	if rep.WhiteOwnMetric != 20 || strings.Count(text, line) != 1 {
		t.Fatalf("the digest (%d):\n%s", rep.WhiteOwnMetric, text)
	}
	if i, j := strings.Index(text, line), strings.Index(text, "RULE"); j >= 0 && i > j {
		t.Errorf("the line is after the rules' table:\n%s", text)
	}
	if strings.Contains(text, "Every catch of") {
		t.Errorf("every catch of the rule wasn't:\n%s", text)
	}
	// Nothing, with no such catch: the same digest as a server with no
	// signal says.
	none := ownServer(t, func(c *Config) { c.Impact = "impact" })
	if text, rep := ownDigest(t, none, ""); rep.WhiteOwnMetric != 0 || strings.Contains(text, "reads a metric") {
		t.Errorf("said with no such catch:\n%s", text)
	}
	// What is told of the digest: its number, and its text.
	about := digestAbout(rep, text, "", nil)
	if about["white_own_metric"] != 20 || !strings.Contains(about["text"].(string), line) || !strings.Contains(about["slack_text"].(string), line) {
		t.Errorf("about: %v", about["white_own_metric"])
	}
	if a := digestAbout(&verdict.Report{}, "", "", nil); a["white_own_metric"] != nil {
		t.Errorf("a digest with none has the field: %v", a)
	}
	// Bounded, whatever the names.
	long := &verdict.Report{WhiteOwnMetric: 1, Rules: []verdict.RuleResult{{Rule: strings.Repeat("R", 20000), White: 1, WhiteOwnMetric: 1}}}
	if n := ownMetricLine("en", long); len(n) > ownMetricMost+4 || !strings.HasSuffix(n, "…") {
		t.Errorf("a line of %d bytes: %.50q", len(n), n)
	}
}

// And in the digest's other languages.
func TestOwnMetricDigestLanguages(t *testing.T) {
	parallel(t)
	for lang, want := range map[string]string{
		"ko": "정탐 21건 중 20건은 규칙이 읽는 지표를 함께 읽는 영향 지표만으로 판정했어요. 그 지표가 틀렸다면 규칙과 영향 지표가 함께 틀렸을 수 있어요.",
		"ja": "検知 21 件のうち 20 件は、ルールも読んでいるメトリクスを読む影響指標だけで判定しました。そのメトリクスが誤っていれば、両方が誤っている可能性があります。",
		"es": "20 de las 21 detecciones se juzgaron solo con una señal de impacto que lee una métrica que la regla también lee: si esa métrica fuera incorrecta, ambas podrían serlo.",
	} {
		t.Run(lang, func(t *testing.T) {
			s := ownServer(t, func(c *Config) { c.Impact = "errors > 1"; c.Lang = lang })
			text, _ := ownDigest(t, s, "")
			if strings.Count(text, want) != 1 || strings.Contains(text, "%!") {
				t.Errorf("the digest in %s:\n%s", lang, text)
			}
		})
	}
}

// A team's digest counts its own rules alone, not everyone's.
func TestOwnMetricTeamDigest(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, rules := server(t, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		keepRecord(c)
		c.Impact = "errors > 1"
		c.Backfill = 10 * 24 * time.Hour
	})
	os.WriteFile(filepath.Join(rules, "more.yaml"), []byte("groups:\n  - name: more\n    rules:\n      - {alert: Errors2, expr: errors > 1, for: 2m}\n"), 0o644)
	h := s.Handler()
	for _, team := range []string{`{"name": "shop", "rules": "^Errors$"}`, `{"name": "other", "rules": "^Errors2$"}`} {
		if code, body := api(t, h, "POST", "/api/v1/teams", team); code != 201 {
			t.Fatalf("team: %d %s", code, body)
		}
	}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	_, all := ownDigest(t, s, "")
	text, shop := ownDigest(t, s, "shop")
	byRule := map[string]int{}
	for _, r := range all.Rules {
		byRule[r.Rule] = r.WhiteOwnMetric
	}
	if byRule["Errors"] == 0 || byRule["Errors2"] == 0 || all.WhiteOwnMetric != byRule["Errors"]+byRule["Errors2"] {
		t.Fatalf("everyone's: %v of %d", byRule, all.WhiteOwnMetric)
	}
	if shop.WhiteOwnMetric != byRule["Errors"] || len(shop.Rules) != 1 {
		t.Errorf("shop's report counts %d, want %d, its own", shop.WhiteOwnMetric, byRule["Errors"])
	}
	if !strings.Contains(text, fmt.Sprintf("%d of the 21 catches", byRule["Errors"])) {
		t.Errorf("shop's digest:\n%s", text)
	}
	if a := digestAbout(shop, text, "shop", nil); a["white_own_metric"] != byRule["Errors"] {
		t.Errorf("shop's about: %v", a["white_own_metric"])
	}
}

// The report's CSV ends with the metrics, as lapilli verdict's does.
func TestOwnMetricCSV(t *testing.T) {
	parallel(t)
	s := ownServer(t, func(c *Config) { c.Impact = "errors > 1" })
	_, csv, _ := get(t, s.Handler(), "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z&format=csv")
	lines := strings.Split(strings.TrimSpace(csv), "\n")
	if !strings.HasSuffix(lines[0], ","+verdict.OwnMetricCSVColumn) || strings.Count(csv, `"[""errors""]"`)+strings.Count(csv, `["errors"]`) < 20 {
		t.Errorf("the CSV:\n%.600s", csv)
	}
	none := ownServer(t, func(c *Config) { c.Impact = "impact" })
	_, csv, _ = get(t, none.Handler(), "/api/v1/report?from=2026-10-31T00:00:00Z&to=2026-11-03T12:00:00Z&format=csv")
	if strings.Contains(strings.SplitN(csv, "\n", 2)[0], verdict.OwnMetricCSVColumn) {
		t.Errorf("a column with none:\n%.300s", csv)
	}
}
