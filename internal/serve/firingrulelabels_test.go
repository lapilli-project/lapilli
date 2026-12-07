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

// TestFiringOwnLabelsAndTimes: a rule's latest firings show each one's own
// labels, with a line saying the rule's are left out, and none of its own
// is a dash; a rule not in the rules shows all its labels and no line.
// Alert history on a day shows start and end as the time alone; on a
// range, and on a rule's page, the start keeps its date and an end on the
// same day is the time alone.
func TestFiringOwnLabelsAndTimes(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	ruleLabelled(t, s)
	h := s.Handler()
	cell := regexp.MustCompile(`<td class="labels">(.*?)</td>`)
	chip := regexp.MustCompile(`<span class="chip label"><bdi>(.*?)</bdi></span>`)
	labels := func(path string) (cells []string, body string) {
		_, body, _ = get(t, h, path)
		for _, m := range cell.FindAllStringSubmatch(body, -1) {
			var cs []string
			for _, c := range chip.FindAllStringSubmatch(m[1], -1) {
				cs = append(cs, strings.ReplaceAll(c[1], "<wbr>", ""))
			}
			if cs == nil {
				cs = []string{m[1]}
			}
			cells = append(cells, strings.Join(cs, " "))
		}
		return cells, body
	}
	const line = `Each firing&#39;s own labels: those its rule gives every firing are left out.`
	cells, body := labels("/rules/SlowRequests?tab=firings")
	slices.Sort(cells)
	want := []string{"destination_service_name=orders-backend destination_workload_namespace=orders service=orders-backend", "destination_service_name=search-backend destination_workload_namespace=search service=search-backend", "service=cart severity=critical"}
	if !slices.Equal(cells, want) {
		t.Errorf("SlowRequests's labels %q, want %q", cells, want)
	}
	if !strings.Contains(body, line) {
		t.Error("no line saying the rule's labels are left out")
	}
	if cells, _ = labels("/rules/PaymentsStopped?tab=firings"); !slices.Equal(cells, []string{"–"}) {
		t.Errorf("PaymentsStopped's labels %q, want a dash", cells)
	}
	cells, body = labels("/rules/Unlisted?tab=firings")
	if !slices.Equal(cells, []string{"a=1 b=2 c=3 d=4 e=5 f=6 g=7"}) || strings.Contains(body, line) {
		t.Errorf("Unlisted: %q, line %v", cells, strings.Contains(body, line))
	}

	_, body, _ = get(t, h, "/firings?day=2026-11-02")
	if !strings.Contains(body, `<td class="t">10:00</td><td class="t">10:20</td>`) || strings.Contains(body, `<td class="t">2026-11-02 10:00</td>`) {
		t.Error("a day's start and end aren't the time alone")
	}
	_, body, _ = get(t, h, "/firings?from=2026-11-02T00:00&to=2026-11-03T00:00")
	if !strings.Contains(body, `<td class="t">2026-11-02 10:00</td><td class="t">10:20</td>`) {
		t.Error("a range's start lost its date, or its end on the same day kept it")
	}
	_, body, _ = get(t, h, "/rules/SlowRequests?tab=firings")
	if !strings.Contains(body, `<th scope="row" class="t id">2026-11-02 10:00</th><td class="t">10:20</td>`) {
		t.Error("a rule's latest firing's end on its start's day isn't the time alone")
	}
}
