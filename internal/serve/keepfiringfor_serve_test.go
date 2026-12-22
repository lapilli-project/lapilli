package serve

import (
	"context"
	"encoding/json"
	"html"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/verdict"
)

// flapping is a history whose "errors" is on for ten minutes in every
// twenty, for twenty-four periods from the 28th of October, as a condition
// does that comes and goes around its number: the rule fires, resolves and
// fires again.
type flapping struct{ *history }

func (f flapping) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if expr != "errors > 5" {
		return f.history.QueryRange(ctx, expr, start, end, step)
	}
	s := prom.Series{Labels: map[string]string{"service": "search"}}
	first := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	for t := start; !t.After(end); t = t.Add(step) {
		d := t.Sub(first)
		if d >= 0 && d < 24*20*time.Minute && d%(20*time.Minute) < 10*time.Minute {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
	}
	return []prom.Series{s}, nil
}

var _ replay.History = flapping{}

// keepDigest is a server whose week of 26 October the digest has worked out
// over a flapping rule.
func keepDigest(t *testing.T, change func(*Config)) *Server {
	t.Helper()
	ctx := context.Background()
	s, _ := serverWith(t, flapping{&history{}}, func(c *Config) {
		c.Backfill = 10 * 24 * time.Hour
		c.Impact = ""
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
	return s
}

// The digest works out a keep_firing_for for a rule that fires again and
// again, and keeps it as a result of its own, beside the longer "for"s,
// which it leaves as they were.
func TestDigestKeepsAKeepFiringFor(t *testing.T) {
	ctx := context.Background()
	s := keepDigest(t, nil)
	from := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	r, ok, err := s.l.ForPeriod(ctx, "keep_suggestions", from)
	if err != nil || !ok {
		t.Fatalf("no keep suggestions kept: %v", err)
	}
	var ks []verdict.Suggestion
	if err := r.Decode(&ks); err != nil {
		t.Fatal(err)
	}
	if len(ks) != 1 || ks[0].Rule != "Errors" || ks[0].KeepFiringFor != 0 || ks[0].NewKeepFiringFor != 10*time.Minute ||
		ks[0].NewFor != ks[0].For || 2*ks[0].After.Firings > ks[0].Before.Firings {
		t.Fatalf("keep suggestions: %+v, want a keep_firing_for of 10m for Errors, its own for kept", ks)
	}
	r, ok, err = s.l.ForPeriod(ctx, "suggestions", from)
	if err != nil || !ok {
		t.Fatalf("no suggestions kept: %v", err)
	}
	var ss []verdict.Suggestion
	if err := r.Decode(&ss); err != nil {
		t.Fatal(err)
	}
	for _, x := range ss {
		if x.NewKeepFiringFor != 0 || x.KeepFiringFor != 0 {
			t.Errorf("a keep among the longer fors: %+v", x)
		}
	}

	// The week's report has it, the digest's section says it, and the
	// webhook's JSON gives it.
	rep, err := s.digestReport(ctx, from, from.Add(7*24*time.Hour), s.cfg.Options)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.KeepSuggestions) != 1 || rep.KeepSuggestions[0].NewKeepFiringFor != 10*time.Minute {
		t.Errorf("the week's report: %+v", rep.KeepSuggestions)
	}
	b, err := json.Marshal(digestAbout(rep, "", "", nil))
	if err != nil || !strings.Contains(string(b), `"keep_firing_for_suggestions":[{"rule":"Errors","for":"2m","new_for":"2m","keep_firing_for":"0s","new_keep_firing_for":"10m"`) {
		t.Errorf("the digest's JSON: %s %v", b, err)
	}
	line, nums, err := s.suggestionsSection(ctx, from, from.Add(7*24*time.Hour), func(string) bool { return true }, nil)
	if err != nil || !strings.Contains(line, "keep_firing_for 0s → 10m (") || !strings.Contains(line, "→ 1 firing)") {
		t.Errorf("the digest's section: %q %v", line, err)
	}
	if got, _ := json.Marshal(nums.(map[string]any)["keep_firing_for_suggestions"]); !strings.Contains(string(got), `"new_keep_firing_for":"10m"`) {
		t.Errorf("the section's numbers: %s", got)
	}
	// A section for the team that owns none of it has none.
	if line, _, err := s.suggestionsSection(ctx, from, from.Add(7*24*time.Hour), func(string) bool { return false }, nil); err != nil || strings.Contains(line, "keep_firing_for") {
		t.Errorf("a section of other rules: %q %v", line, err)
	}
	s.cfg.Lang = "ko"
	if line, _, err := s.suggestionsSection(ctx, from, from.Add(7*24*time.Hour), func(string) bool { return true }, nil); err != nil ||
		!strings.Contains(line, "keep_firing_for를 두면") || !strings.Contains(line, "keep_firing_for 0s → 10m (알림 ") {
		t.Errorf("the section in Korean: %q %v", line, err)
	}
}

// A rule's line has its keep_firing_for beside the longer "for": the
// rules page shows both, as two lines, and MCP gives each in a field of
// its own.
func TestRuleLineHasBothSuggestions(t *testing.T) {
	s := keepDigest(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	ctx := context.Background()
	t0, err := s.tallies(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	ls, _, err := s.ruleLines(ctx, "en", t0, 4)
	if err != nil {
		t.Fatal(err)
	}
	var l *ruleLine
	for i := range ls {
		if ls[i].Name == "Errors" {
			l = &ls[i]
		}
	}
	if l == nil || l.KeepSuggestion != "keep_firing_for 0s → 10m: fired 24 → 1; it caught no incident then, so what this would miss isn't known" || l.Suggestion == "" || strings.Contains(l.Suggestion, "keep_firing_for") {
		t.Fatalf("the rule's line: %+v", l)
	}
	body := httptestGet(s, "/rules", "en")
	if !strings.Contains(body, "<b>keep_firing_for 10m<") || !strings.Contains(body, "<span>Fired 24 → 1</span>") ||
		!strings.Contains(body, "it caught no incident then, so what this would miss isn&#39;t known") || !strings.Contains(body, "<b>for 2m →") {
		t.Errorf("the rules page:\n%s", body)
	}
	// The rule's first card has a longer "for" too: the keep is said under it.
	if !strings.Contains(httptestGet(s, "/rules/Errors", "en"), "keep_firing_for 0s → 10m: fired 24 → 1; it caught no incident then, so what this would miss isn&#39;t known") {
		t.Errorf("the rule's page has no keep_firing_for")
	}
	if ko := httptestGet(s, "/rules", "ko"); !strings.Contains(ko, "<b>keep_firing_for 10m<") || !strings.Contains(ko, "<span>알림 24 → 1</span>") {
		t.Errorf("the rules page in Korean:\n%s", ko)
	}

	s.cfg.MCPCompare = "editors"
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	look := connect(t, srv.URL, "viewer@example.com")
	var rs rulesOut
	if failed, text := call(t, look, "rules", nil, &rs); failed || len(rs.Rules) != 1 ||
		rs.Rules[0].KeepSuggestion != "keep_firing_for 0s → 10m: fired 24 → 1; it caught no incident then, so what this would miss isn't known" || !strings.Contains(rs.Rules[0].Suggestion, `"for" 2m →`) {
		t.Errorf("rules: %s %+v", text, rs.Rules)
	}
	// With no longer "for" for it, its page says the keep alone.
	if err := s.l.AddResult(ctx, "suggestions", now.Add(time.Minute), time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		[]verdict.Suggestion{}); err != nil {
		t.Fatal(err)
	}
	if p := httptestGet(s, "/rules/Errors", "en"); !strings.Contains(p, "What to do first") || !strings.Contains(p, "Set keep_firing_for: 10m") || !strings.Contains(p, "it caught no incident then, so what this would miss isn&#39;t known") {
		t.Errorf("the page of a rule with only a keep: no keep first")
	}
}

// What a pull request's backtest says of a change leaves out the digest's
// keep_firing_fors, as it leaves out its longer fors.
func TestBacktestLaneLeavesOutKeepSuggestions(t *testing.T) {
	c := &verdict.Comparison{}
	c.Before = &verdict.Report{KeepSuggestions: []verdict.Suggestion{{Rule: "A"}}, Suggestions: []verdict.Suggestion{{Rule: "A"}}}
	c.After = &verdict.Report{KeepSuggestions: []verdict.Suggestion{{Rule: "A"}}}
	b, err := reportForPullRequest(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "keep_firing_for_suggestions") || strings.Contains(string(b), `"suggestions"`) {
		t.Errorf("the lane's report: %s", b)
	}
}

// A run that mostly fired again soon says last week's keep_firing_for
// backtest of its rule where there is one, in preference to a longer "for",
// and the longer "for" where there is none or the run isn't mostly refired.
func TestReadRunSaysTheKeepBacktest(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	run := func(refiredMost bool) readFound {
		return readFound{Kind: readRun, Rules: []string{"Loop"}, Firings: 17, RefiredMost: refiredMost,
			From: rdFrom.Add(10 * time.Hour), To: rdFrom.Add(14 * time.Hour), Units: []readUnit{rdUnit("Loop", 0, 10, 0, 17, 15)}}
	}
	longer := []verdict.Suggestion{{Rule: "Loop", For: 5 * time.Minute, NewFor: 15 * time.Minute, Before: verdict.RuleResult{Firings: 17}, After: verdict.RuleResult{Firings: 6}, Incidents: 1}}
	keep := []verdict.Suggestion{{Rule: "Loop", For: 5 * time.Minute, NewFor: 5 * time.Minute, NewKeepFiringFor: 30 * time.Minute,
		Before: verdict.RuleResult{Firings: 17}, After: verdict.RuleResult{Firings: 2}, Incidents: 1}}
	say := func(l string, f readFound, sugg, keep []verdict.Suggestion) string {
		return html.UnescapeString(tagRE.ReplaceAllString(string(s.sayRead(l, f, 1, nil, sugg, keep, s.cfg.Options).Backtest), ""))
	}
	if got := say("en", run(true), longer, keep); got != "Last week's backtest: Loop with keep_firing_for 0s → 30m fired 17 → 2, still catching 1." {
		t.Errorf("both: %q", got)
	}
	if got := say("en", run(true), longer, nil); got != "Last week's backtest: Loop with for 5m → 15m fired 17 → 6, still catching 1." {
		t.Errorf("no keep: %q", got)
	}
	if got := say("en", run(false), longer, keep); !strings.Contains(got, "with for 5m → 15m") {
		t.Errorf("a run not mostly refired: %q", got)
	}
	if got := say("en", run(false), nil, keep); got != "" {
		t.Errorf("a run not mostly refired, with only a keep: %q", got)
	}
	keep[0].Incidents = 0
	if got := say("en", run(true), longer, keep); got != "Last week's backtest: Loop with keep_firing_for 0s → 30m fired 17 → 2; it caught no incident then, so what this would miss isn't known." {
		t.Errorf("no incidents: %q", got)
	}
	keep[0].Incidents = 1
	// Of the rule that fired most, as the longer "for" is.
	other := readFound{Kind: readRun, Rules: []string{"Loop", "Other"}, Firings: 20, RefiredMost: true, From: rdFrom, To: rdFrom.Add(time.Hour),
		Units: []readUnit{rdUnit("Loop", 0, 10, 0, 3, 2), rdUnit("Other", 0, 10, 0, 17, 15)}}
	both := append(slices.Clone(keep), verdict.Suggestion{Rule: "Other", NewKeepFiringFor: 10 * time.Minute, Before: verdict.RuleResult{Firings: 17}, After: verdict.RuleResult{Firings: 1}})
	if got := say("en", other, nil, both); !strings.HasPrefix(got, "Last week's backtest: Other with keep_firing_for 0s → 10m") {
		t.Errorf("of the rule that fired most: %q", got)
	}
	// In each language.
	for lang, want := range map[string]string{
		"ko": "지난주 백테스트: Loop에 keep_firing_for를 0s → 30m로 두면 알림 17 → 2, 탐지하던 1건은 그대로예요.",
		"ja": "先週のバックテスト: Loop に keep_firing_for を 0s → 30m に置くと発火は 17 → 2 件、検知していた 1 件はそのままです。",
		"es": "Backtest de la semana pasada: Loop con keep_firing_for 0s → 30m se disparó 17 → 2, y sigue detectando 1.",
	} {
		if got := say(lang, run(true), longer, keep); got != want {
			t.Errorf("%s: %q", lang, got)
		}
	}
}

// The board's pattern says the keep_firing_for backtest of last week's
// digest alone, as it does the longer "for"'s: an older week's is left out.
func TestReadsKeepBacktestOfLastWeekOnly(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	if v := boardOf(t, s, "/"); v.Reads[0].Kind != readRun || v.Reads[0].Backtest != "" {
		t.Fatalf("the demo's run says %q", v.Reads[0].Backtest)
	}
	week := s.l.Midnight(ledger.Week(s.l.Day(now)))
	add := func(from time.Time) {
		t.Helper()
		if err := s.l.AddResult(context.Background(), "keep_suggestions", now.Add(time.Minute), from, from.Add(7*24*time.Hour),
			[]verdict.Suggestion{{Rule: "IndexerCrashLooping", NewKeepFiringFor: 30 * time.Minute, Before: verdict.RuleResult{Firings: 17}, After: verdict.RuleResult{Firings: 3}, Incidents: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	add(week.Add(-14 * 24 * time.Hour))
	if v := boardOf(t, s, "/"); v.Reads[0].Backtest != "" {
		t.Errorf("an older week's keep said as last week's: %s", v.Reads[0].Backtest)
	}
	add(week.Add(-7 * 24 * time.Hour))
	if v := boardOf(t, s, "/"); !strings.Contains(string(v.Reads[0].Backtest), "with keep_firing_for <bdi>0s</bdi> → <bdi>30m</bdi> fired 17 → 3") {
		t.Errorf("last week's keep: %s", v.Reads[0].Backtest)
	}
}
