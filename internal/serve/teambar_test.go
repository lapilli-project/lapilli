package serve

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// The team picked in the bar holds on every page that has one: alert
// history, quiet windows, reports, search and the activity log show the
// team's own, and say so in the bar; Outcomes, which isn't per team, says
// that in text where the picker would be.
func TestTeamPickedHolds(t *testing.T) {
	parallel(t)
	if testing.Short() {
		t.Skip("short")
	}
	ctx := context.Background()
	s := pagesServer(t)
	if _, err := s.l.PutTeam(ctx, ledger.Team{Name: "other", Rules: "^Flapping"}, "ana"); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	body := func(path string) string {
		t.Helper()
		code, b, _ := get(t, h, path)
		if code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
		return b
	}
	rulesIn := func(b string) map[string]bool {
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`href="/rules/([^"?#&]+)`).FindAllStringSubmatch(b, -1) {
			out[m[1]] = true
		}
		return out
	}
	// The bar offers the team on each, with the one picked shown.
	for _, p := range []string{"/firings?day=2026-11-02", "/windows", "/activity", "/search", "/reports"} {
		sep := "&"
		if !strings.Contains(p, "?") {
			sep = "?"
		}
		if b := body(p + sep + "team=payments"); !strings.Contains(b, `<span class="bar-k">Team</span> <span class="picked">payments</span>`) {
			t.Errorf("%s: the bar doesn't show the team picked", p)
		}
	}
	// The firings: those of the rules the team owns.
	all := rulesIn(body("/firings?day=2026-11-02"))
	if !all["Errors"] || len(all) < 2 {
		t.Fatalf("the firings of all teams: %v", all)
	}
	if got := rulesIn(body("/firings?day=2026-11-02&team=payments")); len(got) != 1 || !got["Errors"] {
		t.Errorf("payments' firings: %v", got)
	}
	if got := rulesIn(body("/firings?day=2026-11-02&team=other")); got["Errors"] {
		t.Errorf("another team's firings have Errors': %v", got)
	}
	// A page of no day is the team's last day with firings.
	if got := rulesIn(body("/firings?team=payments")); len(got) != 1 || !got["Errors"] {
		t.Errorf("payments' latest firings: %v", got)
	}
	// Quiet windows: a team's own, and everyone's.
	if b := body("/windows?team=payments"); !strings.Contains(b, "cron") || !strings.Contains(b, "monthly") || !strings.Contains(b, "All teams</td>") {
		t.Errorf("payments' windows:\n%s", b)
	}
	if b := body("/windows"); !strings.Contains(b, "cron") || !strings.Contains(b, "monthly") {
		t.Errorf("all windows")
	}
	// Reports.
	if b := body("/reports?team=payments"); !strings.Contains(b, "payments weekly") || strings.Contains(b, "gone daily") {
		t.Errorf("payments' reports")
	}
	if b := body("/reports"); !strings.Contains(b, "payments weekly") || !strings.Contains(b, "gone daily") {
		t.Errorf("all reports")
	}
	// Search: the rules, incidents and teams of the team.
	if b := body("/search?q=Flapping&team=payments"); !strings.Contains(b, "Nothing found in <bdi>payments</bdi>.") {
		t.Errorf("a search for another team's rule:\n%s", b)
	}
	if code, _, hd := get(t, h, "/search?q=Flapping&team=other"); code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), "/rules/Flapping") {
		t.Errorf("a search for the team's own rule: %d %v", code, hd)
	}
	// The activity log: a team's changes only.
	if all, mine, other := strings.Count(body("/activity"), "<tr"), strings.Count(body("/activity?team=payments"), "<tr"), strings.Count(body("/activity?team=other"), "<tr"); mine >= all || other >= mine {
		t.Errorf("the activity's rows: %d of all, %d of payments', %d of another's", all, mine, other)
	}
	// Outcomes isn't per team: text, not a picker.
	b := body("/outcomes?team=payments")
	if !strings.Contains(b, `<span class="fixed"><span class="bar-k">Team</span> <span class="picked">All teams (this page isn&#39;t per team)</span></span>`) ||
		strings.Contains(b, `class="picker"`) {
		t.Errorf("outcomes' bar:\n%s", b[:min(len(b), 4000)])
	}
}

// Notifications are kept only from when they were first recorded: a rule's
// page says since when beside the count, and none is shown where they
// cover under half of the weeks.
func TestNotificationCoverSaid(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	from, to := now.Add(-28*24*time.Hour), now
	for _, c := range []struct {
		name  string
		since time.Time
		want  string
		thin  bool
	}{
		{"all of it", from.Add(-time.Hour), "", false},
		{"none kept", time.Time{}, "", false},
		{"most of it", from.Add(24 * time.Hour), from.Add(24 * time.Hour).Format("2006-01-02"), false},
		{"half", from.Add(14 * 24 * time.Hour), from.Add(14 * 24 * time.Hour).Format("2006-01-02"), false},
		{"under half", from.Add(15 * 24 * time.Hour), from.Add(15 * 24 * time.Hour).Format("2006-01-02"), true},
	} {
		if got, thin := s.notifiedCover(c.since, from, to); got != c.want || thin != c.thin {
			t.Errorf("%s: %q %v", c.name, got, thin)
		}
	}
}
