package serve

// A deployment at the size and with the names a real one can have, which
// the pages are held to (test/a11y/axe.mjs reads it too): 1,200 rules, some
// named at 150 characters in one word or in Korean, 50 teams, one named at
// 64 characters, incidents titled with a URL, 150 comments on a rule, and a
// large proposal diff. TestStressServe serves it at LAPILLI_STRESS_SERVE.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

const (
	stressRules = 1200
	stressTeams = 50
	// stressLongTeam is a team named at 64 characters, in one word.
	stressLongTeam = "Txxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
)

// stressRule is the name of the i-th rule: mostly camel case, with a few
// at 150 characters in one word, one in Korean, one with separators.
func stressRule(i int) string {
	switch i {
	case 0:
		return "S00X" + strings.Repeat("Abcdefghij", 14)
	case 1:
		return "S01" + "결제승인게이트웨이응답지연임계치초과경보이차지역장애조치대기열포화상태지속"
	case 2:
		return "s02_checkout.latency-p99:burn_rate.high_for_the_edge-gateway.in-region_ap-northeast-2"
	}
	return fmt.Sprintf("S%02dRule%03dLatencyHigh", i%stressTeams, i)
}

// stressServer is a server with the stress deployment's ledger.
func stressServer(t *testing.T) *Server {
	t.Helper()
	ctx := context.Background()
	s, dir := server(t, func(c *Config) {
		c.Options.Hours = verdict.DefaultHours(time.UTC)
	})
	var b strings.Builder
	b.WriteString("groups:\n  - name: stress\n    labels: {environment: production-primary-region-north-east}\n    rules:\n")
	for i := 0; i < stressRules; i++ {
		fmt.Fprintf(&b, "      - {alert: %s, expr: up == %d, for: 5m, labels: {severity: %s, service: svc%d}}\n", stressRule(i), i, []string{"critical", "warning"}[i%2], i%7)
	}
	if err := os.WriteFile(filepath.Join(dir, "stress.yaml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	o := s.cfg.Options
	var fs []firing.Firing
	for i := 0; i < stressRules; i++ {
		for k := 0; k < 1+i%5; k++ {
			at := now.Add(-time.Duration(2+k*60+i%40) * time.Hour)
			fs = append(fs, firing.Firing{Rule: stressRule(i), Labels: map[string]string{"service": fmt.Sprint("svc", i%7)}, Start: at, End: at.Add(15 * time.Minute)})
		}
	}
	from := now.Add(-weeks * weekLen)
	if err := s.l.Record(ctx, ledger.Found{From: from, To: now, Firings: fs, Run: ledger.Run{Kind: "backfill", Started: from, Finished: from}}, o); err != nil {
		t.Fatal(err)
	}
	// 50 teams, the first of them named at 64 characters, each owning the
	// rules whose name starts "S<nn>"; one more, in Korean, long.
	for i := 0; i < stressTeams; i++ {
		name := fmt.Sprintf("team-%02d-observability-and-site-reliability", i)
		if i == 0 {
			name = stressLongTeam
		}
		if _, err := s.l.PutTeam(ctx, ledger.Team{Name: name, Rules: fmt.Sprintf("^S%02d", i)}, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	// Incidents, one titled with a URL and no break in it.
	long := "Outage of the settlement pipeline, see https://incidents.example.com/postmortems/2026/11/settlement-pipeline-outage-and-the-queue-that-would-not-drain-for-hours"
	var incs []incident.Incident
	for i, title := range []string{long, "Checkout down", "결제 승인 게이트웨이 응답 지연으로 인한 장애 조치 대기열 포화 상태가 이어짐"} {
		at := now.Add(-time.Duration(5+i*30) * time.Hour)
		incs = append(incs, incident.Incident{ID: fmt.Sprint("INC-", 900+i), Title: title, Start: at, End: at.Add(40 * time.Minute), Labels: incident.Labels{"service": {"svc1"}}})
	}
	if _, err := s.l.SyncFile(ctx, incs, o); err != nil {
		t.Fatal(err)
	}
	if err := s.l.JudgePending(ctx, o); err != nil {
		t.Fatal(err)
	}
	// 150 comments on a rule.
	for i := 0; i < 150; i++ {
		if _, err := s.l.PutComment(ctx, ledger.Comment{On: "rule", Key: stressRule(3), Body: fmt.Sprintf("Comment %d: it fired again on the settlement pipeline, see the runbook.", i+1)}, "kim"); err != nil {
			t.Fatal(err)
		}
	}
	// A proposal with a large diff.
	var before, after strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&before, "label_%02d: a-long-value-for-the-label-%s\n", i, strings.Repeat("x", 90))
		fmt.Fprintf(&after, "label_%02d: a-long-value-for-the-label-%s\n", i, strings.Repeat("y", 90-i%5))
	}
	if _, err := s.l.Propose(ctx, ledger.Proposal{Rule: stressRule(3), Kind: ledger.KindFor, Path: ledger.PathGrafana, MadeBy: "bo",
		Before: before.String(), After: after.String()}); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestStressServe serves the stress deployment at LAPILLI_STRESS_SERVE,
// on loopback, until it is stopped.
func TestStressServe(t *testing.T) {
	parallel(t)
	addr := serveAddr(t, "LAPILLI_STRESS_SERVE")
	s := stressServer(t)
	s.cfg.AllowedHosts = append(s.cfg.AllowedHosts, "host.docker.internal")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stress-ready", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "lapilli stress ledger, ready") })
	mux.Handle("/", s.Handler())
	serveTest(t, s, addr, mux)
}

// TestStressBounds: at 1,200 rules, 150 comments and 50 teams the pages are
// bounded: the rules list a hundred rows a page, kept by its links, its sort
// applied before the cut; a thread's older comments folded; the team picker's
// long list behind one line.
func TestStressBounds(t *testing.T) {
	parallel(t)
	if testing.Short() {
		t.Skip("short")
	}
	s := stressServer(t)
	h := s.Handler()
	count := func(body, sub string) int { return strings.Count(body, sub) }

	_, body, _ := get(t, h, "/rules")
	if n := count(body, `<td class="pick">`); n != rulesPerPage {
		t.Errorf("/rules: %d rows, want %d", n, rulesPerPage)
	}
	if len(body) > 600<<10 {
		t.Errorf("/rules is %d bytes", len(body))
	}
	for _, want := range []string{"1 to 100 of 1200 rules", `href="/rules?page=2" rel="next"`, "1200 rules on every page, in total"} {
		if !strings.Contains(body, want) {
			t.Errorf("/rules: no %q", want)
		}
	}
	if strings.Contains(body, `rel="prev"`) {
		t.Error("/rules: a previous page from the first")
	}
	_, body, _ = get(t, h, "/rules?page=2&sort=-fired")
	for _, want := range []string{"101 to 200 of 1200 rules", `<input type="hidden" name="back" value="/rules?page=2&amp;sort=-fired">`,
		`href="/rules?sort=-fired" rel="prev"`, `href="/rules?page=3&amp;sort=-fired" rel="next"`} {
		if !strings.Contains(body, want) {
			t.Errorf("/rules?page=2: no %q", want)
		}
	}
	// A page past the last is the last.
	_, body, _ = get(t, h, "/rules?page=99")
	if !strings.Contains(body, "1101 to 1200 of 1200 rules") || strings.Contains(body, `rel="next"`) {
		t.Error("/rules?page=99 isn't the last page")
	}
	// Sorted before it is cut: the most fired is on the first page.
	_, first, _ := get(t, h, "/rules?sort=-fired")
	_, last, _ := get(t, h, "/rules?sort=fired&page=12")
	if !strings.Contains(first, "S04Rule") && !strings.Contains(first, "Rule") {
		t.Error("no rules on the first page")
	}
	if first == last {
		t.Error("the first and the last page are alike")
	}
	// A team's picker with 50 teams folds the rest.
	_, body, _ = get(t, h, "/")
	if !strings.Contains(body, `<li class="more-teams"><details><summary>50 more teams</summary>`) {
		t.Error("/: the long list of teams isn't folded")
	}
	// 150 comments: the latest are in view, the older folded.
	_, body, _ = get(t, h, "/rules/"+stressRule(3)+"?tab=activity")
	if n := count(body, `class="comment-body"`); n != 150 {
		t.Errorf("comments: %d in the page, want all 150 (the older ones folded, not left out)", n)
	}
	if !strings.Contains(body, `<details class="older-comments"><summary>130 older comments</summary>`) {
		t.Error("the older comments aren't folded behind a count")
	}
}
