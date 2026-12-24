package serve

// Answers kept from a notification's link until its firing is recorded.

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/ledger"
)

// notYet is a link to a firing of Errors that started as the alert arrived,
// a minute past serve's clock, not recorded yet.
func notYet(labels map[string]string) (firing.Firing, string) {
	f := firing.Firing{Rule: "Errors", Labels: labels, Start: now.Add(time.Minute)}
	q := url.Values{"start": {strconv.FormatInt(f.Start.Unix(), 10)}, "l.alertname": {"Errors"}}
	for k, v := range labels {
		q.Set("l."+k, v)
	}
	return f, "/firing?" + q.Encode()
}

// recordRun is a run that replayed up to to and found fs.
func recordRun(t *testing.T, s *Server, to time.Time, fs ...firing.Firing) {
	t.Helper()
	ctx := context.Background()
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	from := now.Add(-time.Hour)
	if err := s.l.Record(ctx, ledger.Found{From: from, To: to, Firings: fs, Run: ledger.Run{Kind: "run", Started: to, Finished: to}}, o); err != nil {
		t.Fatal(err)
	}
}

func checkout() map[string]string {
	return map[string]string{"service": "checkout", "severity": "page"}
}

func answerForm(link, action, note string) url.Values {
	return url.Values{"link": {link}, "action": {action}, "action_note": {note}}
}

func TestLinkAnswerKeptAndAttached(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f, link := notYet(checkout())
	code, body, head := postAs(t, h, "/firing/answer", answerForm(link, "yes", "restarted it"), vEditor, "same-origin")
	to := head.Get("Location")
	if code != http.StatusSeeOther || !strings.HasPrefix(to, "/firing?") {
		t.Fatalf("%d to %q: %.300s", code, to, body)
	}
	pageSays(t, h, to, vEditor, "Lapilli keeps your answer until it records the firing, then attaches it.")
	// Opened again, the page has the answer and its note; another's has not.
	pageSays(t, h, link, vEditor, `value="yes" aria-pressed="true"`, `value="no" aria-pressed="false"`, `value="restarted it"`)
	if body := pageSays(t, h, link, vAdmin, `value="yes" aria-pressed="false"`); strings.Contains(body, "restarted it") {
		t.Error("another person's page has the answer")
	}
	if got := s.l.LinkAnswerCounts(); got != (ledger.LinkAnswerCounts{Kept: 1}) {
		t.Errorf("counts: %+v", got)
	}

	recordRun(t, s, now.Add(2*time.Hour), f)
	a := linkAPI(t, h, strings.TrimPrefix(link, "/firing"), vViewer)
	if a.State != "found" || a.Firing.Verdict == nil || a.Firing.Verdict.Action == nil {
		t.Fatalf("after the run: %+v", a)
	}
	got := a.Firing.Verdict.Action
	if got.Answer != "yes" || got.By != vEditor || got.Note != "restarted it" || !got.At.Equal(now) {
		t.Errorf("attached: %+v", got)
	}
	if c := s.l.LinkAnswerCounts(); c != (ledger.LinkAnswerCounts{Kept: 1, Attached: 1}) {
		t.Errorf("counts: %+v", c)
	}
	_, metrics := getAs(t, h, "/metrics", vViewer)
	for _, want := range []string{`lapilli_serve_link_answers_total{outcome="kept"} 1`, `lapilli_serve_link_answers_total{outcome="attached"} 1`, `lapilli_serve_link_answers_total{outcome="lapsed"} 0`} {
		if !strings.Contains(metrics, want) {
			t.Errorf("/metrics has no %s", want)
		}
	}
	// The use counted: one firing answered from a link, and the kept answer
	// one edit, not two.
	out, err := s.outcomes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if out.Use.FromLinks != 1 || out.Use.FromLinksPeople != 1 || out.Use.Edits != 1 {
		t.Errorf("use: %+v", out.Use)
	}
}

// An answer said on the firing's page from a link is counted as one too.
func TestLinkAnswerFromThePageCounted(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f, link := notYet(checkout())
	recordRun(t, s, now.Add(2*time.Hour), f)
	// The page was read before the run: the answer goes to the firing.
	code, body, _ := postAs(t, h, "/firing/answer", answerForm(link, "no", ""), vEditor, "same-origin")
	if code != http.StatusSeeOther {
		t.Fatalf("%d: %.300s", code, body)
	}
	a := linkAPI(t, h, strings.TrimPrefix(link, "/firing"), vViewer)
	if a.Firing == nil || a.Firing.Verdict == nil || a.Firing.Verdict.Action.Answer != "no" {
		t.Fatalf("said at once: %+v", a)
	}
	out, err := s.outcomes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if out.Use.FromLinks != 1 {
		t.Errorf("use: %+v", out.Use)
	}
}

func TestLinkAnswerLaterPageAnswerWins(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f, link := notYet(checkout())
	if code, body, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", ""), vEditor, "same-origin"); code != http.StatusSeeOther {
		t.Fatalf("%d: %.300s", code, body)
	}
	// Another person answers on the page, later, before the kept one is
	// attached: the firing recorded under another cursor is judged again.
	recordRun(t, s, now.Add(2*time.Hour), f)
	s.now = func() time.Time { return now.Add(time.Minute) }
	if code, body, _ := apiAs(t, h, http.MethodPut, "/api/v1/verdicts", map[string]any{"rule": "Errors", "labels": checkout(), "start": f.Start, "action": "no"}, vAdmin, "", ""); code != http.StatusOK {
		t.Fatalf("%d: %s", code, body)
	}
	a := linkAPI(t, h, strings.TrimPrefix(link, "/firing"), vViewer)
	if a.Firing == nil || a.Firing.Verdict.Action.Answer != "no" {
		t.Errorf("the later answer should win: %+v", a.Firing)
	}
}

func TestLinkAnswerLapses(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f, link := notYet(checkout())
	if code, body, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", ""), vEditor, "same-origin"); code != http.StatusSeeOther {
		t.Fatalf("%d: %.300s", code, body)
	}
	// A run that reaches the alert's time, and two evaluations and a little
	// past it, keeps the answer: the run after it may record it yet.
	recordRun(t, s, f.Start.Add(s.cfg.Settle))
	if c := s.l.LinkAnswerCounts(); c.Lapsed != 0 {
		t.Fatalf("lapsed early: %+v", c)
	}
	recordRun(t, s, f.Start.Add(s.cfg.Settle+s.cfg.Every+time.Hour))
	if c := s.l.LinkAnswerCounts(); c.Lapsed != 1 {
		t.Fatalf("not lapsed: %+v", c)
	}
	cs, err := s.l.ChangesSince(context.Background(), now.Add(-time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, c := range cs {
		said = append(said, c.What)
	}
	if !strings.Contains(strings.Join(said, "\n"), `no firing of it was recorded`) {
		t.Errorf("the activity log doesn't say why: %q", said)
	}
}

func TestLinkAnswerThroughTheAPI(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f, link := notYet(checkout())
	put := func(extra map[string]any) (int, string) {
		m := map[string]any{"rule": "Errors", "labels": checkout(), "start": f.Start}
		for k, v := range extra {
			m[k] = v
		}
		code, body, _ := apiAs(t, h, http.MethodPut, "/api/v1/verdicts", m, vEditor, "", "")
		return code, body
	}
	if code, body := put(map[string]any{"action": "yes"}); code != http.StatusNotFound {
		t.Errorf("without until_recorded: %d %s", code, body)
	}
	for _, extra := range []map[string]any{
		{"until_recorded": true},
		{"until_recorded": true, "action": ""},
		{"until_recorded": true, "action": "yes", "unrelated": true},
		{"until_recorded": true, "action": "yes", "unrelated_note": "x"},
	} {
		if code, body := put(extra); code != http.StatusBadRequest {
			t.Errorf("%v: %d %s", extra, code, body)
		}
	}
	code, body := put(map[string]any{"action": "no", "until_recorded": true})
	var kept apiKept
	if code != http.StatusAccepted || json.Unmarshal([]byte(body), &kept) != nil || !kept.Kept || !kept.LapsesAfter.After(f.Start) {
		t.Fatalf("kept: %d %s", code, body)
	}
	recordRun(t, s, now.Add(2*time.Hour), f)
	if a := linkAPI(t, h, strings.TrimPrefix(link, "/firing"), vViewer); a.Firing == nil || a.Firing.Verdict.Action.Answer != "no" {
		t.Errorf("attached: %+v", a.Firing)
	}
	// Recorded: the same call says it of the firing.
	if code, body := put(map[string]any{"action": "yes", "until_recorded": true}); code != http.StatusOK {
		t.Errorf("recorded: %d %s", code, body)
	}
}

func TestLinkAnswerRefused(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f, link := notYet(checkout())
	for who, site := range map[string]string{vViewer: "same-origin", vEditor: "cross-site"} {
		if code, _, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", ""), who, site); code != http.StatusForbidden {
			t.Errorf("%s, %s: %d", who, site, code)
		}
	}
	for _, form := range []url.Values{
		answerForm("/rules?x", "yes", ""),
		answerForm(link, "maybe", ""),
		answerForm(link, "yes", strings.Repeat("x", 501)),
		answerForm("/firing?l.alertname=Errors", "yes", ""),
	} {
		if code, body, _ := postAs(t, h, "/firing/answer", form, vEditor, "same-origin"); code == http.StatusSeeOther {
			t.Errorf("%v: taken: %.200s", form, body)
		}
	}
	if c := s.l.LinkAnswerCounts(); c.Kept != 0 {
		t.Errorf("kept: %+v", c)
	}
	// Each answer kept or changed is one of a person's writes in the hour.
	for i := range ledger.VerdictsAnHour {
		if code, body, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", strconv.Itoa(i)), vEditor, "same-origin"); code != http.StatusSeeOther {
			t.Fatalf("%d: %d %.200s", i, code, body)
		}
	}
	if code, _, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", ""), vEditor, "same-origin"); code != http.StatusTooManyRequests {
		t.Errorf("past the hour's writes: %d", code)
	}
	// One answer is kept, however often it changed, and attached once.
	recordRun(t, s, now.Add(2*time.Hour), f)
	if c := s.l.LinkAnswerCounts(); c.Kept != 1 || c.Attached != 1 {
		t.Errorf("attached: %+v", c)
	}
}

// A team's editor keeps an answer for their team's rules alone.
func TestLinkAnswerOfATeam(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f, link := notYet(checkout())
	// search's editor, of another team than Errors': the ledger refuses it.
	if code, _, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", ""), vOther, "same-origin"); code != http.StatusForbidden {
		t.Errorf("another team's rule: %d", code)
	}
	if body := pageSays(t, h, link, vOther, "Another team"); strings.Contains(body, `name="action"`) {
		t.Error("another team's editor is offered an answer")
	}
	if code, body, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", ""), vTeam, "same-origin"); code != http.StatusSeeOther {
		t.Fatalf("its own: %d %.200s", code, body)
	}
	recordRun(t, s, now.Add(2*time.Hour), f)
	if a := linkAPI(t, h, strings.TrimPrefix(link, "/firing"), vViewer); a.Firing == nil || a.Firing.Verdict == nil || a.Firing.Verdict.Action.By != vTeam {
		t.Errorf("attached: %+v", a.Firing)
	}
}

// A service account's answer is kept under its name, and attached only while
// the account is there.
func TestLinkAnswerOfAServiceAccountsToken(t *testing.T) {
	parallel(t)
	for _, removed := range []bool{false, true} {
		s := verdictServer(t, nil)
		h := s.Handler()
		f, link := notYet(checkout())
		_, viewerToken := accountWith(t, s, "reader", ledger.ServiceViewer, 0, "root")
		id, token := accountWith(t, s, "ci-bot", ledger.ServiceEditor, 0, "root")
		body, err := json.Marshal(map[string]any{"rule": "Errors", "labels": checkout(), "start": f.Start, "action": "yes", "until_recorded": true})
		if err != nil {
			t.Fatal(err)
		}
		if code, got, _ := withToken(t, h, http.MethodPut, "/api/v1/verdicts", viewerToken, string(body), nil); code != http.StatusForbidden {
			t.Errorf("a viewer's account: %d %s", code, got)
		}
		if code, got, _ := withToken(t, h, http.MethodPut, "/api/v1/verdicts", token, string(body), nil); code != http.StatusAccepted {
			t.Fatalf("kept: %d %s", code, got)
		}
		if removed {
			if err := s.l.DeleteServiceAccount(context.Background(), id, "root"); err != nil {
				t.Fatal(err)
			}
		}
		recordRun(t, s, now.Add(2*time.Hour), f)
		a := linkAPI(t, h, strings.TrimPrefix(link, "/firing"), vViewer)
		if a.Firing == nil {
			t.Fatalf("not found: %+v", a)
		}
		attached := a.Firing.Verdict != nil && a.Firing.Verdict.Action != nil
		if attached == removed || attached && a.Firing.Verdict.Action.By != "sa:ci-bot" {
			t.Errorf("removed %v, attached %+v", removed, a.Firing.Verdict)
		}
		// A firing answered, by no person.
		if out, err := s.outcomes(context.Background()); err != nil || !removed && out.Use.FromLinks != 1 || out.Use.FromLinksPeople != 0 {
			t.Errorf("removed %v, use: %+v %v", removed, out.Use, err)
		}
	}
}

// A group's link says a time, not one firing's start: its page offers no
// answer to keep, says why and when the next run records, and the post is
// refused. So are a link to a time still ahead, and the API's.
func TestLinkAnswerNotOfferedWhereItCantTie(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	group := "/firing?at=" + strconv.FormatInt(now.Add(time.Minute).Unix(), 10) + "&l.alertname=Errors&l.service=checkout"
	ahead := "/firing?start=" + strconv.FormatInt(now.Add(time.Hour).Unix(), 10) + "&l.alertname=Errors&l.service=checkout"
	for link, why := range map[string]string{
		group: "Lapilli keeps no answer from this link, which doesn't name one firing by its start",
		ahead: "Lapilli keeps no answer for a time still ahead of its clock",
	} {
		page := pageSays(t, h, link, vEditor, "Lapilli hasn't recorded this alert's firing yet.")
		page = html.UnescapeString(page)
		if !strings.Contains(page, why) || strings.Contains(page, `action="/firing/answer"`) {
			t.Errorf("%s: %s", link, page)
		}
		code, body, _ := postAs(t, h, "/firing/answer", answerForm(link, "yes", ""), vEditor, "same-origin")
		if code != http.StatusConflict || !strings.Contains(html.UnescapeString(body), why) {
			t.Errorf("%s: %d %.300s", link, code, body)
		}
	}
	code, body, _ := apiAs(t, h, http.MethodPut, "/api/v1/verdicts",
		map[string]any{"rule": "Errors", "labels": checkout(), "start": now.Add(time.Hour), "action": "yes", "until_recorded": true}, vEditor, "", "")
	if code != http.StatusConflict {
		t.Errorf("the API, ahead: %d %s", code, body)
	}
	if c := s.l.LinkAnswerCounts(); c.Kept != 0 {
		t.Errorf("kept: %+v", c)
	}
}

// The reasons an answer ends for are said in every language.
func TestLinkAnswerReasonsTranslated(t *testing.T) {
	parallel(t)
	for _, why := range []string{
		"no firing of it was recorded",
		"recorded, but the link tied none or several of its firings",
		"not taken, the firing was answered since",
		"not kept, the rule is no longer of a team its writer edits",
		"not taken, the firing is older than its writer may answer",
		"not taken, its writer's role was taken away or ended since",
	} {
		what := "needed action said from a link on Errors{service=\"checkout\"} at 2026-11-03T12:00:00Z: " + why
		for _, l := range []string{"ko", "ja", "es"} {
			if got, english := whatIn(l, what); english || got == what || !strings.Contains(got, "2026-11-03T12:00:00Z") {
				t.Errorf("%s: %q: %q", l, why, got)
			}
		}
	}
}
