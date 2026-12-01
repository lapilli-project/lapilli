package serve

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// The firings page over a stretch of time, a row's verdict that lands back
// on its row, a quiet window's form filled in for a rule, a task not made
// twice from the same suggestion, and the activity log in sentences.

func TestFiringsRange(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	h := s.Handler()
	for _, q := range []string{"range=24h", "from=2026-11-02T00:00&to=2026-11-03T00:00", "from=2026-11-02T00:00&to=2026-11-03T00:00&woken=1", "day=2026-11-02&woken=1"} {
		code, body, _ := get(t, h, "/firings?"+q)
		if code != http.StatusOK {
			t.Errorf("%s: %d", q, code)
		}
		if strings.Contains(q, "from=") && !strings.Contains(body, "Alert history, 2026-11-02 00:00 – 2026-11-03 00:00") {
			t.Errorf("%s: its range isn't said", q)
		}
	}
	for _, q := range range2 {
		if code, _, _ := get(t, h, "/firings?"+q); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", q, code)
		}
	}
	// A day is as it was.
	if _, body, _ := get(t, h, "/firings?day=2026-11-02"); !strings.Contains(body, "Alert history, 2026-11-02") {
		t.Error("a day's title")
	}
}

var range2 = []string{"range=week", "from=x&to=y", "from=2026-11-03T00:00&to=2026-11-02T00:00", "from=2026-01-01T00:00&to=2026-11-01T00:00"}

func TestRowVerdictLandsOnItsRow(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	h := s.Handler()
	fs, err := s.l.Firings(context.Background(), ledger.FiringQuery{From: now.AddDate(-1, 0, 0), To: now.AddDate(0, 0, 1), Black: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var f ledger.Firing
	for _, x := range fs {
		if !x.White && !x.Excused {
			f = x
			break
		}
	}
	if f.ID == 0 {
		t.Skip("no firing that caught nothing")
	}
	back := "/firings?day=2026-11-02#firing-" + itoa(f.ID)
	ref := url.Values{"series": {itoa(f.Series)}, "start": {itoa(f.Start.Unix())}, "back": {back}, "action": {"yes"}}
	code, _, hd := post(t, h, "/firings/"+itoa(f.ID)+"/verdict", ref, "same-origin")
	loc := hd.Get("Location")
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/firings?") || !strings.Contains(loc, "saved=verdict") || !strings.HasSuffix(loc, "#firing-"+itoa(f.ID)) {
		t.Errorf("verdict: %d %s", code, loc)
	}
	ref.Del("action")
	code, _, hd = post(t, h, "/firings/"+itoa(f.ID)+"/real", ref, "same-origin")
	loc = hd.Get("Location")
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/firings?") || !strings.Contains(loc, "saved=real") || !strings.Contains(loc, "sref=") {
		t.Errorf("real: %d %s", code, loc)
	}
	_, body, _ := get(t, h, strings.SplitN(loc, "#", 2)[0])
	if !strings.Contains(body, `role="status"`) || !strings.Contains(body, ">View</a>") {
		t.Error("the notice, with a link to the incident, isn't on the list")
	}
}

func TestWindowFormFilledForARule(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	_, body, _ := get(t, s.Handler(), "/windows?for_rule=Errors&for_label=service%3Dsearch")
	for _, want := range []string{`value="^Errors$"`, `service=search`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s", want)
		}
	}
	if !strings.Contains(body, "doesn&#39;t silence alerts") {
		t.Error("the page doesn't say a quiet window doesn't silence alerts")
	}
}

func TestBackdatedWindow(t *testing.T) {
	parallel(t)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	w := ledger.Window{Start: from.Add(30 * 24 * time.Hour), End: from.Add(31 * 24 * time.Hour), Every: "week"}
	b, shifted := backdated(w, from, time.UTC)
	if !shifted || b.Start.After(from) || b.End.Sub(b.Start) != 24*time.Hour || b.Start.Weekday() != w.Start.Weekday() {
		t.Errorf("%v %v", shifted, b)
	}
	if _, shifted := backdated(ledger.Window{Start: from, End: from.Add(time.Hour)}, from, time.UTC); shifted {
		t.Error("a window that doesn't repeat is run backward")
	}
}

func TestSuggestedTaskNotMadeTwice(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	h := s.Handler()
	form := url.Values{"title": {"Tune Flapping"}, "kind": {"tune"}, "rule": {"Flapping"}, "suggested": {"1"}, "back": {"/rules/Flapping"}}
	_, _, hd := post(t, h, "/tasks", form, "same-origin")
	if !strings.Contains(hd.Get("Location"), "saved=task-added") {
		t.Fatalf("first: %s", hd.Get("Location"))
	}
	_, _, hd = post(t, h, "/tasks", form, "same-origin")
	if !strings.Contains(hd.Get("Location"), "saved=task-exists") {
		t.Errorf("second: %s", hd.Get("Location"))
	}
	ts, _ := s.l.Tasks(context.Background(), ledger.TaskQuery{Rule: "Flapping", Limit: 10})
	if len(ts) != 1 {
		t.Errorf("%d tasks", len(ts))
	}
	_, body, _ := get(t, h, "/rules/Flapping")
	if !strings.Contains(body, "Open tasks:") {
		t.Error("the rule's open tasks aren't in its header")
	}
}

func TestMineAndChangeSaid(t *testing.T) {
	parallel(t)
	if !isMine("kim", "kim@example.com") || !isMine("Kim@Example.com", "kim@example.com") || isMine("", "kim") || isMine("lee", "kim") {
		t.Error("isMine")
	}
	s := pagesServer(t)
	o, err := s.owners(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	e := ledger.LogEntry{What: `verdict on Errors {"pod":"a"} at 2026-11-02T23:08:00Z`, After: `{"action":"yes","action_by":"x"}`}
	if got, _ := s.changeSaid("en", o, e); got != "Marked a Errors firing from 11-02 23:08 as needing action" {
		t.Error(got)
	}
	e = ledger.LogEntry{What: "role given to user:pat", After: `{"who":"user:pat","role":"editor","team_id":0}`}
	if got, _ := s.changeSaid("en", o, e); got != "Gave pat the editor role of every team" {
		t.Error(got)
	}
	if got := readable(`{"a":1,"updated":"0001-01-01T00:00:00Z"}`); got != `{"a":1}` {
		t.Error(got)
	}
}
