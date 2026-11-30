package serve

import (
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

func TestReportWords(t *testing.T) {
	parallel(t)
	for _, c := range []struct{ sched, span, want string }{
		{"weekly tue@10:00", "", "Tuesdays at 10:00, the week before"},
		{"daily@09:00", "", "Every day at 09:00, the day before"},
		{"monthly last@09:00", "", "On the last day of each month at 09:00, the month before"},
		{"monthly first sat@09:00", "", "On the first Saturday of each month at 09:00, the month before"},
		{"monthly 15@09:00", "", "On day 15 of each month at 09:00, the month before"},
		{"0 9 * * *", "7d", "Every day at 09:00, the 7 days before"},
		{"0 9 * * 1-5", "", "Weekdays at 09:00, the time since the one before"},
		{"*/30 * * * *", "24h", "On its cron schedule, the 24 hours before"},
	} {
		if got := reportWords("en", c.sched, c.span); got != c.want {
			t.Errorf("%q %q: %q, want %q", c.sched, c.span, got, c.want)
		}
	}
	if got := reportWords("ko", "weekly tue@10:00", ""); !strings.Contains(got, "화요일") {
		t.Errorf("ko: %q", got)
	}
}

func TestWindowWhen(t *testing.T) {
	parallel(t)
	utc := time.UTC
	w := ledger.Window{Title: "nodes", Start: time.Date(2026, 8, 8, 1, 0, 0, 0, utc), End: time.Date(2026, 8, 8, 3, 0, 0, 0, utc), Every: "week"}
	// 2026-08-08 is a Saturday; 2026-11-28 too.
	got := windowWhenOf("en", w, utc, time.Date(2026, 11, 30, 12, 0, 0, 0, utc))
	if got.Words != "Every Saturday 01:00–03:00" || got.Kind != "next" || got.Line != "Next: Sat 12-05 01:00" {
		t.Errorf("not now: %+v", got)
	}
	got = windowWhenOf("en", w, utc, time.Date(2026, 11, 28, 2, 0, 0, 0, utc))
	if got.Kind != "active" || got.Line != "Active now, until 03:00" {
		t.Errorf("now: %+v", got)
	}
	once := ledger.Window{Start: time.Date(2026, 8, 8, 1, 0, 0, 0, utc), End: time.Date(2026, 8, 8, 3, 0, 0, 0, utc)}
	got = windowWhenOf("en", once, utc, time.Date(2026, 11, 30, 12, 0, 0, 0, utc))
	if got.Words != "On 2026-08-08, 01:00–03:00" || got.Kind != "ended" || got.Line != "Ended 2026-08-08" {
		t.Errorf("once: %+v", got)
	}
}

func TestPreviewSummary(t *testing.T) {
	parallel(t)
	var daily, odd []previewStart
	for d := range 28 {
		s := time.Date(2026, 11, 4+d, 10, 0, 0, 0, time.UTC)
		daily = append(daily, previewStart{s, s.Add(time.Hour)})
	}
	if got := previewSummary("en", daily, time.UTC); got != "Daily 10:00–11:00, 28 times, 11-04 → 12-01" {
		t.Errorf("daily: %q", got)
	}
	for _, d := range []int{0, 1, 3, 7, 8} {
		s := time.Date(2026, 11, 4+d, 10, 0, 0, 0, time.UTC)
		odd = append(odd, previewStart{s, s.Add(time.Hour)})
	}
	if got := previewSummary("en", odd, time.UTC); got != "" {
		t.Errorf("irregular: %q", got)
	}
}

func TestSourceReasonAndActivityLinks(t *testing.T) {
	parallel(t)
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	it := sourceItem{Name: "Prometheus", Raw: true, State: "quiet", LastOK: now.Add(-12 * time.Hour), Bound: 2 * time.Hour}
	if got := sourceReason("en", it, now); got != "Prometheus: nothing since 2026-11-03 00:00, past its 2h bound" {
		t.Errorf("quiet: %q", got)
	}
	it = sourceItem{Name: "Rule files", Raw: true, State: "failing", Down: true, Failures: 3, LastFailed: now, LastError: "x"}
	if got := sourceReason("en", it, now); !strings.Contains(got, "down, its last 3 reads failed") || !strings.Contains(got, "never been read well") {
		t.Errorf("failing: %q", got)
	}
	lag := 30 * time.Second
	if (sourceItem{Lag: &lag, State: "ok"}).Behind() != 0 {
		t.Error("a lag of 30 seconds is said")
	}
	for what, want := range map[string]string{"note on Errors kept": "note on Errors saved", "task 3 made": "task 3 made"} {
		if got := shownWhat(what); got != want {
			t.Errorf("%q: %q", what, got)
		}
	}
	for _, c := range []struct {
		e    ledger.LogEntry
		want activityAbout
	}{
		{ledger.LogEntry{What: "task 4 made"}, activityAbout{Kind: "task", ID: 4}},
		{ledger.LogEntry{What: "proposal #7 approved"}, activityAbout{Kind: "proposal", ID: 7}},
		{ledger.LogEntry{What: "note on Errors kept"}, activityAbout{Kind: "rule", Name: "Errors"}},
		{ledger.LogEntry{What: "quiet window Nodes kept", After: `{"id":5}`}, activityAbout{Kind: "window", Name: "Nodes", ID: 5}},
		{ledger.LogEntry{What: "team search kept"}, activityAbout{Kind: "team", Name: "search"}},
	} {
		if got := aboutOf(c.e); got != c.want {
			t.Errorf("%q: %+v, want %+v", c.e.What, got, c.want)
		}
	}
}

// Settings is tabs, a part each, one of which is shown; labels each field
// by what it is with the flag after it, and keeps what only reads under
// Status; a window's page counts what it excused before it lists it.
func TestAdminPagesShape(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	h := s.Handler()
	_, body, _ := get(t, h, "/settings")
	for _, want := range []string{`<nav class="ruletabs"`, `href="/settings?tab=status"`, "Lead time before an incident", `<code class="flag">--lead</code>`,
		"Save the matching settings", `<select id="setting-linked-only" name="linked-only"`, `<h2 id="matching-h">Matching</h2>`} {
		if !strings.Contains(body, want) {
			t.Errorf("/settings lacks %q", want)
		}
	}
	_, body, _ = get(t, h, "/settings?tab=noise")
	if !strings.Contains(body, "Save the noise settings") {
		t.Error("the noise tab lacks its button")
	}
	_, body, _ = get(t, h, "/settings?tab=status")
	if !strings.Contains(body, `<h2 id="status-h">Status</h2>`) || !strings.Contains(body, `id="incident-sources"`) || !strings.Contains(body, `id="config"`) {
		t.Error("the incident sources and the declared configuration aren't on the Status tab")
	}
	form := map[string][]string{"title": {"nightly"}, "start": {"2026-11-03T02:00"}, "end": {"2026-11-03T03:00"}, "every": {"day"}}
	if code, b, _ := post(t, h, "/windows", form, "same-origin"); code != 303 {
		t.Fatalf("window: %d %s", code, b)
	}
	_, body, _ = get(t, h, "/windows/1")
	if !strings.Contains(body, "Every day 02:00–03:00") || !strings.Contains(body, "When it is quiet") {
		t.Errorf("the window's page:\n%s", body)
	}
}
