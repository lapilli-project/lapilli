package serve

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
)

// ruleLabelled gives s rules labelled as a real deployment's are, each
// with five to eight labels, a hint a sentence long among them, and a day,
// 2026-11-02, of their firings: those of one with the labels of the
// service it fired for too, and one of a rule not in the rules, with
// labels all its own.
func ruleLabelled(t *testing.T, s *Server) time.Time {
	t.Helper()
	ctx := context.Background()
	const rules = `groups:
  - name: noc
    labels: {team: infra}
    rules:
      - alert: SlowRequests
        expr: up == 2
        labels: {severity: warning, category: latency, component: mesh}
      - alert: SiteUnreachable
        expr: up == 3
        labels: {severity: critical, category: availability, component: edge, notify: platform, target: storefront,
          hint: "Check the load balancer's backends and both jump hosts, then page the vendor on call for the storefront"}
      - alert: PaymentsStopped
        expr: up == 4
        labels: {severity: critical, category: payment, component: payments-api}
`
	if err := os.WriteFile(filepath.Join(s.cfg.RulesPath, "noc.yaml"), []byte(rules), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	with := func(ls map[string]string, more map[string]string) map[string]string {
		out := map[string]string{"team": "infra"}
		for k, v := range ls {
			out[k] = v
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	slow := map[string]string{"severity": "warning", "category": "latency", "component": "mesh"}
	var fs []firing.Firing
	for i, svc := range []string{"orders-backend", "search-backend"} {
		at := day.Add(time.Duration(10+i) * time.Hour)
		fs = append(fs, firing.Firing{Rule: "SlowRequests", Start: at, End: at.Add(20 * time.Minute), Labels: with(slow, map[string]string{
			"destination_service_name": svc, "destination_workload_namespace": strings.TrimSuffix(svc, "-backend"), "service": svc})})
	}
	at := day.Add(12 * time.Hour)
	fs = append(fs,
		firing.Firing{Rule: "SiteUnreachable", Start: at, End: at.Add(12 * time.Minute), Labels: with(map[string]string{"severity": "critical", "category": "availability",
			"component": "edge", "notify": "platform", "target": "storefront",
			"hint": "Check the load balancer's backends and both jump hosts, then page the vendor on call for the storefront"}, nil)},
		firing.Firing{Rule: "PaymentsStopped", Start: at.Add(time.Hour), End: at.Add(80 * time.Minute), Labels: with(map[string]string{"severity": "critical",
			"category": "payment", "component": "payments-api"}, nil)},
		// A severity of its own: the rule says warning.
		firing.Firing{Rule: "SlowRequests", Start: at.Add(2 * time.Hour), End: at.Add(130 * time.Minute), Labels: with(slow, map[string]string{"severity": "critical", "service": "cart"})},
		// Not in the rules: its labels are all its own, five and "+2".
		firing.Firing{Rule: "Unlisted", Start: at.Add(3 * time.Hour), End: at.Add(190 * time.Minute), Labels: map[string]string{"a": "1", "b": "2", "c": "3", "d": "4", "e": "5", "f": "6", "g": "7"}},
	)
	keep(t, s, day, day.Add(24*time.Hour), fs)
	return day
}

// TestFiringRuleLabels: a firing's labels are under its rule's name, those
// its rule gives each of its firings alike behind a details, its own in a
// row, five of them and the rest behind "+N"; a label whose value isn't
// the rule's is its own; and the table has no column of labels.
func TestFiringRuleLabels(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	ruleLabelled(t, s)
	_, body, _ := get(t, s.Handler(), "/firings?day=2026-11-02")
	rows := map[string]string{}
	for _, m := range regexp.MustCompile(`(?s)<tr id="firing-\d+">(.*?)</tr>`).FindAllStringSubmatch(body, -1) {
		name := regexp.MustCompile(`<th scope="row" class="rule id firing-rule"><a href="[^"]*"><bdi>(.*?)</bdi>`).FindStringSubmatch(m[1])
		if name == nil {
			t.Fatalf("a row without its rule: %s", m[1])
		}
		key := strings.ReplaceAll(name[1], "<wbr>", "")
		if strings.Contains(m[1], "=<wbr>cart<") {
			key += " cart"
		} else if strings.Contains(m[1], "=<wbr>search-backend<") {
			key += " search"
		}
		rows[key] = m[1]
	}
	if len(rows) != 6 {
		t.Fatalf("%d rows: %v", len(rows), slices.Sorted(maps.Keys(rows)))
	}
	if strings.Contains(body, `<th scope="col">Labels</th>`) || strings.Contains(body, `<td class="labels">`) {
		t.Error("the labels still have a column")
	}
	// own are the labels drawn in the row; ruled, those behind the rule's details; more, those behind "+N".
	parts := func(row string) (own, ruled, more []string) {
		cell := row[strings.Index(row, `class="rule id firing-rule"`):]
		cell = cell[:strings.Index(cell, "</th>")]
		chip := regexp.MustCompile(`<bdi>([^<]*)=<wbr>([^<]*)</bdi>`)
		rest := cell
		if i := strings.Index(rest, `<details class="more-labels">`); i >= 0 {
			j := strings.Index(rest[i:], "</details>") + i
			for _, c := range chip.FindAllStringSubmatch(rest[i:j], -1) {
				more = append(more, c[1]+"="+c[2])
			}
			rest = rest[:i] + rest[j:]
		}
		if i := strings.Index(rest, `<details class="row-more rule-labels">`); i >= 0 {
			j := strings.Index(rest[i:], "</details>") + i
			for _, c := range chip.FindAllStringSubmatch(rest[i:j], -1) {
				ruled = append(ruled, c[1]+"="+c[2])
			}
			rest = rest[:i] + rest[j:]
		}
		for _, c := range chip.FindAllStringSubmatch(rest, -1) {
			own = append(own, c[1]+"="+c[2])
		}
		return own, ruled, more
	}
	for key, want := range map[string]struct{ own, ruled, more string }{
		"SlowRequests search": {"destination_service_name=search-backend destination_workload_namespace=search service=search-backend", "category=latency component=mesh severity=warning team=infra", ""},
		"SlowRequests cart":   {"service=cart severity=critical", "category=latency component=mesh team=infra", ""},
		"SiteUnreachable": {"", "category=availability component=edge hint=Check the load balancer&#39;s backends and both jump hosts, then page the vendor on call for the storefront " +
			"notify=platform severity=critical target=storefront team=infra", ""},
		"PaymentsStopped": {"", "category=payment component=payments-api severity=critical team=infra", ""},
		"Unlisted":        {"a=1 b=2 c=3 d=4 e=5", "", "f=6 g=7"},
	} {
		own, ruled, more := parts(rows[key])
		if got := strings.Join(own, " "); got != want.own {
			t.Errorf("%s: its own labels %q, want %q", key, got, want.own)
		}
		if got := strings.Join(ruled, " "); got != want.ruled {
			t.Errorf("%s: its rule's labels %q, want %q", key, got, want.ruled)
		}
		if got := strings.Join(more, " "); got != want.more {
			t.Errorf("%s: behind +N %q, want %q", key, got, want.more)
		}
	}
	if !strings.Contains(rows["PaymentsStopped"], `<summary>4 rule labels</summary>`) || !strings.Contains(rows["Unlisted"], `<span class="vh">2 more labels</span>`) {
		t.Error("the details don't say how many they hold")
	}
	// Each still picks the firings with it too, the rule's among them.
	if !strings.Contains(rows["PaymentsStopped"], `<a class="chip label" href="/firings?day=2026-11-02&amp;label=category%3Dpayment"><span class="vh">Only those with the label </span><bdi>category=<wbr>payment</bdi></a>`) {
		t.Errorf("a rule's label doesn't pick: %s", rows["PaymentsStopped"])
	}
}
