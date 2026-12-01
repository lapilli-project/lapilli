package serve

import (
	"errors"
	"net/http/httptest"

	"encoding/json"
	"lapilli.dev/internal/incident"
	"path/filepath"
	"slices"
	"time"

	"fmt"
	"lapilli.dev/internal/rules"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// A one-team editor's search is over every team's, unless a team is asked
// for; when the team asked for has nothing, it says so and offers every
// team's.
func TestSearchIsNotInTheDefaultTeam(t *testing.T) {
	parallel(t)
	s, pay, _ := rolesServer(t, nil)
	if _, err := s.l.PutGrant(t.Context(), ledger.Grant{Who: "user:pat@example.com", TeamID: pay}, "boss"); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	// Search: a rule of the search team, no rule of payments'.
	_, body, _ := ui(t, h, http.MethodGet, "/search?q=Search", "pat@example.com", "", nil)
	if strings.Contains(body, "Nothing found") {
		t.Errorf("pat's search for another team's rule found nothing:\n%s", body)
	}
	_, body, _ = ui(t, h, http.MethodGet, "/search?q=Search&team=payments", "pat@example.com", "", nil)
	if !strings.Contains(body, "Nothing found in <bdi>payments</bdi>.") || !strings.Contains(body, `href="/search?q=Search&amp;team="`) || !strings.Contains(body, "Search all teams") {
		t.Errorf("a team asked for, nothing in it:\n%s", body)
	}
}

// A bulk write's way back keeps within what a page takes of a query,
// however many rules it names and however long (in bytes) their names are;
// the counts stay.
func TestBulkBackIsBounded(t *testing.T) {
	parallel(t)
	b := bulkResult{Kind: "task", Done: 4, Failed: 8, Refused: 8, Theirs: 8, Admins: 8, Absent: 8, Unreplayed: 8, NoSuggest: 8, Editors: 8, Same: 8}
	long := strings.Repeat("規", 200)
	for _, k := range namedKinds {
		for i := 0; i < maxNamed; i++ {
			b.name(k, fmt.Sprintf("%s%d", long, i))
		}
	}
	got := bulkBack("/rules", "/rules", "task", b)
	u, err := url.Parse(got)
	if err != nil || len(u.RawQuery) > maxQuery {
		t.Fatalf("%d bytes of query, over %d: %v", len(u.RawQuery), maxQuery, err)
	}
	r := bulkOf(u.Query())
	if r == nil || r.Failed != 8 || r.Same != 8 || r.Done != 4 {
		t.Fatalf("what it says: %+v", r)
	}
	if len(r.Names["failed"]) == 0 {
		t.Error("the first names were dropped, not the last")
	}
}

// Lowering --approvals doesn't approve a change whose backtest can't tell
// what it does: it is held, as approving it by hand is.
func TestPromoteHoldsABacktestThatCantTell(t *testing.T) {
	parallel(t)
	ctx := t.Context()
	s, _ := changesServer(t, nil)
	s.approveUntold = false // as it is served
	five := 5 * time.Minute
	ev, _ := json.Marshal(evidence{Semantics: semantics, Edit: &rules.Edit{Name: "Errors", For: &five}, For: five,
		Backtest: &backtest{From: now.Add(-84 * 24 * time.Hour), To: now}})
	id, err := s.l.Propose(ctx, ledger.Proposal{Rule: "Errors", Kind: ledger.KindFor, Path: ledger.PathGrafana, MadeBy: bo,
		Before: "Errors ()\nfor: 0s\n", After: "Errors ()\nfor: 5m\n", Evidence: ev})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.Approve(ctx, id, ana, 5, time.Time{}); err != nil {
		t.Fatal(err)
	}
	held, err := s.heldPromotable(ctx)
	if err != nil || !slices.Contains(held, id) {
		t.Fatalf("held: %v %v", held, err)
	}
	if n, err := s.l.Promote(ctx, 1, held); err != nil || n != 0 {
		t.Errorf("promoted %d: %v", n, err)
	}
	s.approveUntold = true
	if held, err = s.heldPromotable(ctx); err != nil || slices.Contains(held, id) {
		t.Errorf("held, though told so: %v %v", held, err)
	}
}

// A team picked in the bar keeps the windows and reports that are for
// everyone, and says so ("All teams"); another team's are left out.
func TestTeamFilterKeepsEveryonesWindowsAndReports(t *testing.T) {
	parallel(t)
	ctx := t.Context()
	s, pay, search := rolesServer(t, func(c *Config) { c.ReportDests = map[string]string{"ops": filepath.Join(t.TempDir(), "ops")} })
	o := s.cfg.Options
	for _, w := range []ledger.Window{{Title: "everyones-window", TeamID: 0}, {Title: "pay-window", TeamID: pay}, {Title: "search-window", TeamID: search}} {
		w.Start, w.End = now.Add(-time.Hour), now.Add(time.Hour)
		if _, err := s.l.PutWindow(ctx, w, "boss", o); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []ledger.Scheduled{{Name: "everyones-report"}, {Name: "pay-report", TeamID: pay}, {Name: "search-report", TeamID: search}} {
		r.Schedule, r.Sections, r.Dests, r.Enabled = "daily@09:00", []string{"content"}, []string{"ops"}, true
		if _, err := s.l.PutScheduled(ctx, r, "boss", now.Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()
	for _, c := range []struct{ path, everyones, pay, search string }{
		{"/windows", "everyones-window", "pay-window", "search-window"},
		{"/reports", "everyones-report", "pay-report", "search-report"},
	} {
		_, body, _ := ui(t, h, http.MethodGet, c.path+"?team=payments", "boss@example.com", "", nil)
		if !strings.Contains(body, c.everyones) || !strings.Contains(body, c.pay) || strings.Contains(body, c.search) || !strings.Contains(body, "All teams</td>") {
			t.Errorf("%s?team=payments: everyone's %v, payments' %v, search's %v, labelled %v", c.path, strings.Contains(body, c.everyones),
				strings.Contains(body, c.pay), strings.Contains(body, c.search), strings.Contains(body, "All teams</td>"))
		}
	}
}

// When --approvals was raised after Lapilli approved a change by policy,
// the card counts the people's approvals alone: Lapilli is a line of its
// own, not one more person.
func TestPolicyApprovalIsNotCountedWithPeople(t *testing.T) {
	parallel(t)
	ctx := t.Context()
	s, _ := changesServer(t, nil)
	h := s.Handler()
	id := proposeFor(t, h, "15m")
	if _, err := s.l.Approve(ctx, id, cy, 5, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateApproved, ledger.Proposer, ledger.Step{}); err != nil {
		t.Fatal(err)
	}
	s.cfg.Approvals = 2
	_, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
	i := strings.Index(body, `id="approval"`)
	c := body[i : i+strings.Index(body[i:], "</section>")]
	if !strings.Contains(c, "1 of 2 approvals") || !strings.Contains(c, "Approved by Lapilli, by policy") {
		t.Errorf("the card:\n%s", c)
	}
}

// Deleting an incident asks first, as every delete does: the page has its
// danger zone, and without the box ticked the server refuses.
func TestDeleteAnIncidentAsksFirst(t *testing.T) {
	parallel(t)
	ctx := t.Context()
	s, h := flowServer(t)
	id, err := s.l.Put(ctx, incident.Incident{ID: "INC-DEL", Title: "to go", Start: now.Add(-48 * time.Hour), End: now.Add(-47 * time.Hour)}, "ana", s.cfg.Options)
	if err != nil {
		t.Fatal(err)
	}
	_, page, _ := get(t, h, "/incidents/"+id)
	for _, want := range []string{`class="danger-zone"`, `<details class="confirm"`, `type="checkbox" name="ack" value="1" required`, `<button class="danger">`, "I want to delete this incident"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	code, body, _ := post(t, h, "/incidents/"+id+"/delete", url.Values{}, "same-origin")
	if code != http.StatusBadRequest || !strings.Contains(body, `class="danger-zone"`) || !strings.Contains(body, `aria-describedby="err-ack"`) {
		t.Errorf("without the box: %d\n%s", code, body)
	}
	if _, err := s.l.IncidentByID(ctx, id); err != nil {
		t.Errorf("deleted without the box ticked: %v", err)
	}
	if code, _, _ := post(t, h, "/incidents/"+id+"/delete", url.Values{"ack": {"1"}}, "same-origin"); code != http.StatusSeeOther {
		t.Errorf("with the box: %d", code)
	}
	if _, err := s.l.IncidentByID(ctx, id); !errors.Is(err, ledger.ErrNotFound) {
		t.Errorf("not deleted: %v", err)
	}
}

// An address no page is at says Not found in its breadcrumb, under no group.
func TestUnknownAddressCrumb(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	code, body, _ := get(t, s.Handler(), "/nope")
	i := strings.Index(body, `<nav class="crumbs`)
	if i < 0 {
		t.Fatal("no breadcrumb")
	}
	nav := body[i : i+strings.Index(body[i:], "</nav>")]
	if code != http.StatusNotFound || strings.Contains(nav, "Monitoring") || strings.Contains(nav, "Overview") || !strings.Contains(nav, "Not found") {
		t.Errorf("%d: %s", code, nav)
	}
}

// Prometheus, as the hourly runs read it, is read as far as the latest run
// reached, not as far back as it began: a run begun hours ago for a period
// up to now has read it up to now. One that reached no further than hours
// ago is quiet, and the frame says what is missing, in plain words, on
// every page but Data sources, which leads with it itself; and the counts
// of sources there add up to the sources.
func TestHistorySourceJudgedByWhatTheRunReached(t *testing.T) {
	parallel(t)
	ctx := t.Context()
	s, _ := server(t, nil)
	o := s.cfg.Options
	now := s.now()
	run := func(started, to time.Time) {
		t.Helper()
		if err := s.l.Record(ctx, ledger.Found{From: to.Add(-time.Hour), To: to,
			Run: ledger.Run{Kind: "backfill", Started: started, Finished: started, From: to.Add(-time.Hour), To: to}}, o); err != nil {
			t.Fatal(err)
		}
	}
	prom := func() sourceItem {
		t.Helper()
		items, err := s.sourceList(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(items, func(it sourceItem) bool { return it.ID == "prometheus" })
		if i < 0 {
			t.Fatalf("no Prometheus among %d sources", len(items))
		}
		s.judgeSource(&items[i], now, nil)
		return items[i]
	}
	run(now.Add(-10*time.Hour), now)
	if it := prom(); it.Down || it.State != "ok" || !it.LastOK.Equal(now) || it.Name != "Prometheus (read by the hourly runs)" {
		t.Errorf("a run begun long ago that reached now: %+v", it)
	}
	// A new ledger, whose only run reached hours ago.
	s2, _ := server(t, nil)
	if err := s2.l.Record(ctx, ledger.Found{From: now.Add(-11 * time.Hour), To: now.Add(-10 * time.Hour),
		Run: ledger.Run{Kind: "backfill", Started: now.Add(-10 * time.Hour), Finished: now.Add(-10 * time.Hour), From: now.Add(-11 * time.Hour), To: now.Add(-10 * time.Hour)}}, o); err != nil {
		t.Fatal(err)
	}
	h := s2.Handler()
	_, body, _ := get(t, h, "/rules")
	if !strings.Contains(body, "The hourly runs haven&#39;t read Prometheus since ") || !strings.Contains(body, "backtests and firings after it are missing.") ||
		strings.Contains(body, "as the runs ask it") || strings.Contains(body, "bound") {
		t.Errorf("the frame:\n%s", body)
	}
	_, body, _ = get(t, h, "/sources")
	if strings.Contains(body, `<section class="statuses"`) {
		t.Errorf("the frame notice on Data sources:\n%s", body)
	}
	if !strings.Contains(body, "What is wrong") {
		t.Error("Data sources doesn't lead with what is wrong")
	}
	v, err := s2.sourcesPage(httptest.NewRequest(http.MethodGet, "/sources", nil))
	if err != nil {
		t.Fatal(err)
	}
	sv := v.(sourcesPageView)
	if n := sv.OK + sv.Failing + sv.Quiet + sv.Pending + sv.Down; n != len(sv.Items) || sv.Down == 0 {
		t.Errorf("%d sources counted as %d working, %d failing, %d quiet, %d waiting, %d down", len(sv.Items), sv.OK, sv.Failing, sv.Quiet, sv.Pending, sv.Down)
	}
}

// A form's mistake is a sentence: a capital, a full stop, in the reader's
// language, at its field on a line of its own apart from the field's hint.
func TestFormMistakeIsASentenceAtItsField(t *testing.T) {
	parallel(t)
	_, h := flowServer(t)
	for lang, want := range map[string]string{"en": "Nothing was saved. 1 mistake: A task&#39;s link is an http or https URL", "ko": "아무것도 저장하지 않았어요."} {
		form := url.Values{"title": {"tune it"}, "kind": {"tune"}, "link": {"ftp://x.example/y"}}
		r := httptest.NewRequest(http.MethodPost, "/tasks", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != http.StatusBadRequest || !strings.Contains(body, `id="err-link"`) {
			t.Fatalf("%s: %d\n%s", lang, w.Code, body)
		}
		i := strings.Index(body, `id="err-link"`)
		line := body[strings.LastIndex(body[:i], "<p"):i]
		if !strings.Contains(line, `class="field-note field-error-line"`) {
			t.Errorf("%s: the mistake is not on a line of its own: %s", lang, line)
		}
		if lang == "en" {
			if !strings.Contains(body, want) {
				t.Errorf("en: no %q:\n%s", want, body)
			}
			end := body[i:]
			if !strings.Contains(end[:strings.Index(end, "</strong>")], "A task&#39;s link is an http or https URL, up to 2048 bytes.") {
				t.Errorf("en: the mistake isn't a sentence: %s", end[:200])
			}
		} else if !strings.Contains(body, want) {
			t.Errorf("%s: no %q", lang, want)
		}
	}
	for in, want := range map[string]string{"a task's link is bad": "A task's link is bad.", "Already.": "Already.", "": "", "링크가 잘못됐어요": "링크가 잘못됐어요."} {
		if got := sentence(in); got != want {
			t.Errorf("sentence(%q) = %q, want %q", in, got, want)
		}
	}
}

// An error that changes nothing the pages show says what didn't happen; one
// in reading or judging says the pages may be out of date, and in Korean
// says it in words.
func TestFrameErrorLead(t *testing.T) {
	parallel(t)
	s := newPlain(t)
	s.fail("the weekly digest", errors.New("the weekly digest: sending to Slack: no such host"))
	_, body, _ := get(t, s.Handler(), "/rules")
	if !strings.Contains(body, "The weekly digest wasn&#39;t sent. What these pages show is not affected.") || strings.Contains(body, "may be out of date") {
		t.Errorf("a digest that wasn't sent:\n%s", body)
	}
	s = newPlain(t)
	s.fail("reading the rules", errors.New("the rules: no such file"))
	r := httptest.NewRequest(http.MethodGet, "/rules", nil)
	r.Header.Set("Accept-Language", "ko")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if b := w.Body.String(); !strings.Contains(b, "바로잡을 때까지") || strings.Contains(b, "문제가 생긴 작업") {
		t.Errorf("ko: a problem in reading:\n%s", b)
	}
}

// Each danger zone's box says what its action does, not one line for all.
func TestDangerZonesHaveAcksOfTheirOwn(t *testing.T) {
	parallel(t)
	ctx := t.Context()
	s, h := flowServer(t)
	tid, err := s.l.PutTeam(ctx, ledger.Team{Name: "payments", Rules: "^Errors$"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	task, _ := s.l.PutTask(ctx, ledger.Task{Title: "t", Kind: "tune", TeamID: tid}, "ana")
	win, _ := s.l.PutWindow(ctx, ledger.Window{Title: "w", Start: now.Add(-5 * time.Hour), End: now.Add(-3 * time.Hour), TeamID: tid}, "ana", s.cfg.Options)
	for path, want := range map[string]string{
		"/tasks/" + itoa(task):     "I want to delete this task and its comments",
		"/windows/" + itoa(win):    "I want to delete this quiet window",
		"/teams?edit=" + itoa(tid): "I want to delete this team and what goes with it",
	} {
		if _, page, _ := get(t, h, path); !strings.Contains(page, want) || strings.Contains(page, "I know it can&#39;t be undone") {
			t.Errorf("%s: no %q", path, want)
		}
	}
}
