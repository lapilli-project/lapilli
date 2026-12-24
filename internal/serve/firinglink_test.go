package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// linkTo is a firing's link as a template writes it: its start, and every
// label it carries with its alert's name, and one the replay never adds.
func linkTo(path string, f ledger.Firing) string {
	q := url.Values{"start": {strconv.FormatInt(f.Start.Unix(), 10)}, "l.alertname": {f.Rule}, "l.prometheus": {"monitoring/k8s"}}
	for k, v := range f.Labels {
		q.Set("l."+k, v)
	}
	return path + "?" + q.Encode()
}

// linkAPI is GET /api/v1/firing's answer to a link, as who.
func linkAPI(t *testing.T, h http.Handler, query, who string) apiLink {
	t.Helper()
	code, body := getAs(t, h, "/api/v1/firing"+query, who)
	var out apiLink
	if code != http.StatusOK {
		t.Fatalf("%s: %d %s", query, code, body)
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// pageSays fails for each text the page as who doesn't hold.
func pageSays(t *testing.T, h http.Handler, path, who string, want ...string) string {
	t.Helper()
	code, body := getAs(t, h, path, who)
	if code != http.StatusOK {
		t.Fatalf("%s: %d %.400s", path, code, body)
	}
	body = html.UnescapeString(body)
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("%s as %s: no %q", path, who, w)
		}
	}
	return body
}

// The link of a firing opens its page, with the question and what Lapilli
// judged, and the API says the same.
func TestFiringLinkFound(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	white, black := errorsFiring(t, s), searchFiring(t, s)
	link := linkTo("/firing", white)
	body := pageSays(t, h, link, vEditor, "Did this need someone to act?", "Needed action", "Didn't need action",
		"Unrelated to what it caught", "INC-9", "checkout down", "What Lapilli judged", "This rule over four weeks")
	if strings.Contains(body, "This was real") {
		t.Error("\"This was real\" offered on a firing that caught something")
	}
	pageSays(t, h, linkTo("/firing", black), vEditor, "This was real", "caught nothing written down")
	a := linkAPI(t, h, linkTo("", white), vEditor)
	if a.State != "found" || a.Firing == nil || a.Firing.Rule != "Errors" || a.Firing.Stone != "caught" ||
		len(a.Firing.Incidents) != 2 || a.Firing.Incidents[0].ID != "INC-9" || a.Firing.Verdict != nil || a.RecordedUntil == nil {
		t.Errorf("api: %+v %+v", a, a.Firing)
	}
	// A team's editor of the rule answers; "unrelated" is an editor's of
	// every team.
	body = pageSays(t, h, link, vTeam, "Needed action")
	if strings.Contains(body, `name="unrelated"`) || strings.Contains(body, "/real\"") {
		t.Error("a team's editor offered more than \"needed action\"")
	}
	for who, why := range map[string]string{vViewer: "Your role reads; an editor answers here.",
		vOther: "Another team's rule: an editor of that team, or of every team, answers here."} {
		body = pageSays(t, h, link, who, why)
		if strings.Contains(body, `name="action"`) {
			t.Errorf("%s offered the answer", who)
		}
	}
}

// The form posts to the firing's own route and comes back to the link, with
// "Saved" and the answer pressed.
func TestFiringLinkAnswers(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f := errorsFiring(t, s)
	_, body := getAs(t, h, linkTo("/firing", f), vTeam)
	path := fmt.Sprintf("/firings/%d/verdict", f.ID)
	forms := postForms(body, path)
	if len(forms) != 1 {
		t.Fatalf("%d forms post to %s", len(forms), path)
	}
	forms[0].Set("action", "yes")
	forms[0].Set("action_note", "restarted it")
	code, got, head := postAs(t, h, path, forms[0], vTeam, "same-origin")
	to := head.Get("Location")
	if code != http.StatusSeeOther || !strings.HasPrefix(to, "/firing?") {
		t.Fatalf("%d to %q: %.300s", code, to, got)
	}
	if v := verdictOn(t, s, f); v.Action != "yes" || v.ActionBy != vTeam || v.ActionNote != "restarted it" {
		t.Errorf("kept: %+v", v)
	}
	pageSays(t, h, to, vTeam, "Saved for Errors", `aria-pressed="true">Needed action`, `value="restarted it"`)
	if a := linkAPI(t, h, strings.TrimPrefix(to, "/firing"), vTeam); a.State != "found" || a.Firing.Verdict == nil || a.Firing.Verdict.Action.Answer != "yes" {
		t.Errorf("api after: %+v", a)
	}
	// Another site's page can't post it.
	if code, _, _ := postAs(t, h, path, forms[0], vTeam, "cross-site"); code != http.StatusForbidden {
		t.Errorf("cross-site post: %d", code)
	}
}

func TestFiringLinkStates(t *testing.T) {
	parallel(t)
	s := verdictServer(t, nil)
	h := s.Handler()
	f := errorsFiring(t, s)
	start := strconv.FormatInt(f.Start.Unix(), 10)

	// A label left out: listed, each with its own link, which opens it.
	q := "?l.alertname=Errors&start=" + start
	a := linkAPI(t, h, q, vViewer)
	if a.State != "several" || len(a.Candidates) == 0 || a.Firing != nil {
		t.Fatalf("several: %+v", a)
	}
	pageSays(t, h, "/firing"+q, vViewer, "Started ")
	for _, c := range a.Candidates {
		u, err := url.Parse(c.URL)
		if err != nil || u.Path != "/firing" {
			t.Fatalf("link %q: %v", c.URL, err)
		}
		if got := linkAPI(t, h, "?"+u.RawQuery, vViewer); got.State != "found" || got.Firing.Labels["service"] != c.Labels["service"] {
			t.Errorf("%s: %+v", c.URL, got)
		}
	}

	// Not recorded yet: the link's own labels, marked off, and when to come
	// back.
	q = "?l.alertname=Errors&l.service=checkout&start=" + strconv.FormatInt(now.Add(time.Minute).Unix(), 10)
	if a := linkAPI(t, h, q, vViewer); a.State != "not_recorded" || a.RecordedUntil == nil {
		t.Errorf("not recorded: %+v", a)
	}
	body := pageSays(t, h, "/firing"+q, vEditor, "Lapilli hasn't recorded this alert's firing yet.", "This link's labels", "service=")
	// "Needed action" alone is offered, to be kept.
	if !strings.Contains(body, `action="/firing/answer"`) || strings.Contains(body, `name="unrelated"`) || strings.Contains(body, "This was real") {
		t.Error("the page of a firing not recorded yet should offer needed action alone")
	}
	if body := pageSays(t, h, "/firing"+q, vViewer, "Your role reads; an editor answers here."); strings.Contains(body, `name="action"`) {
		t.Error("an answer offered to a viewer")
	}

	// Far from any firing.
	q = "?l.alertname=Errors&l.service=checkout&l.severity=page&start=" + strconv.FormatInt(f.Start.Add(10*time.Minute).Unix(), 10)
	if a := linkAPI(t, h, q, vViewer); a.State != "none" || len(a.Candidates) == 0 {
		t.Errorf("none: %+v", a)
	}
	pageSays(t, h, "/firing"+q, vViewer, "Lapilli has no firing of this rule", "The nearest firings with these labels", "--check-replay")

	// A rule the ledger doesn't have, and an empty link: nothing of the
	// link is on the page.
	for _, q := range []string{"?l.alertname=Call+555-0100&l.note=ring+now&start=" + start, "?rule=Call+555-0100", ""} {
		body := pageSays(t, h, "/firing"+q, vViewer, "This link doesn't point at a firing Lapilli has.")
		if strings.Contains(body, "Call 555") || strings.Contains(body, "ring now") {
			t.Errorf("%s: the link's words are on the page", q)
		}
		if a := linkAPI(t, h, q, vViewer); a.State != "none" || a.Firing != nil || len(a.Candidates) != 0 {
			t.Errorf("%s: api %+v", q, a)
		}
	}
}

// A link past its bounds is refused before anything of the ledger is read,
// on the page and the API alike.
func TestFiringLinkMalformed(t *testing.T) {
	parallel(t)
	s, _ := server(t, counting)
	s.jobs(context.Background(), true)
	h := s.Handler()
	many := url.Values{}
	for i := range maxLinkLabels + 1 {
		many.Set("l.n"+strconv.Itoa(i), "v")
	}
	long := strings.Repeat("x", 2000)
	// Once, so that what a first request reads of the server's own is read.
	get(t, h, "/firing?at=x")
	get(t, h, "/api/v1/firing?at=x")
	for what, q := range map[string]string{
		"the whole past 8 KB":     "l.a=" + strings.Repeat("x", 500) + "&unknown=" + strings.Repeat("y", maxQuery),
		"a long rule":             "rule=" + long[:maxLinkRule+1],
		"a long alertname":        "l.alertname=" + long[:maxLinkRule+1],
		"65 labels":               many.Encode(),
		"a long name":             "l." + long[:maxLinkName+1] + "=v",
		"a long value":            "l.a=" + long[:maxLinkValue+1],
		"a label twice":           "l.a=1&l.a=2",
		"start twice":             "start=1&start=1",
		"a right-to-left mark":    "l.a=%E2%80%AEfdp",
		"a mark in a name":        "l.%E2%80%AE=1",
		"a zero-width space":      "rule=a%E2%80%8Bb",
		"a control character":     "l.a=x%0Ay",
		"not UTF-8":               "l.a=%ff",
		"a bad escape":            "l.a=%zz",
		"a bad source":            "source=A_B&rule=x",
		"start that isn't a time": "start=yesterday",
		"start past tomorrow":     "start=" + strconv.FormatInt(now.Add(25*time.Hour).Unix(), 10),
		"at past all time":        "at=99999999999999999999",
		"a start before 1970":     "at=-1",
	} {
		for _, path := range []string{"/firing?", "/api/v1/firing?"} {
			var code int
			var body string
			did := ledgerDid(t, s, func() { code, body, _ = get(t, h, path+q) })
			if code != http.StatusBadRequest {
				t.Errorf("%s: %s: %d %.200s", what, path, code, body)
			}
			if did.statements != 0 {
				t.Errorf("%s: %s: %d statements", what, path, did.statements)
			}
			if strings.Contains(body, "‮") {
				t.Errorf("%s: %s: the mark is in the answer", what, path)
			}
		}
	}
}

// Opening a link writes nothing, whatever it holds.
func TestFiringLinkWritesNothing(t *testing.T) {
	parallel(t)
	s := verdictServer(t, counting)
	h := s.Handler()
	f := errorsFiring(t, s)
	links := []string{linkTo("/firing", f), linkTo("/api/v1/firing", f), "/firing?l.alertname=Errors&start=" + strconv.FormatInt(f.Start.Unix(), 10),
		"/firing?l.alertname=Errors&start=" + strconv.FormatInt(now.Add(time.Hour).Unix(), 10), "/firing?l.alertname=Nothing", "/firing"}
	// Once, so that what a first read keeps is kept.
	for _, l := range links {
		getAs(t, h, l, vEditor)
	}
	for _, l := range links {
		did := ledgerDid(t, s, func() {
			if code, body := getAs(t, h, l, vEditor); code != http.StatusOK {
				t.Errorf("%s: %d %.200s", l, code, body)
			}
		})
		if did.rows > 0 {
			t.Errorf("%s: %d rows written", l, did.rows)
		}
	}
}

// A link too long to be carried through the sign-in comes back as /firing,
// which says so; a shorter one is carried whole.
func TestFiringLinkThroughSignIn(t *testing.T) {
	parallel(t)
	s, idp := oidcServer(t, nil)
	h := s.Handler()
	for _, c := range []struct{ link, next string }{
		{"/firing?l.alertname=Errors&start=1", "/firing?l.alertname=Errors&start=1"},
		{"/firing?l.alertname=Errors&l.a=" + strings.Repeat("x", maxNext), "/firing"},
	} {
		code, _, head := get(t, h, c.link)
		if want := extURL + "/auth/login?next=" + url.QueryEscape(c.next); code != http.StatusSeeOther || head.Get("Location") != want {
			t.Errorf("%.60s: %d to %.200s", c.link, code, head.Get("Location"))
		}
	}
	w := newBrowser(t, h).signIn(idp, "/firing?l.alertname=Errors&l.a="+strings.Repeat("x", maxNext), claimsOf("ed@example.com"))
	to := w.Header().Get("Location")
	if to != extURL+"/firing" && to != "/firing" {
		t.Fatalf("signed in to %q: %d", to, w.Code)
	}
	b := newBrowser(t, h)
	b.signIn(idp, "/firing", claimsOf("ed@example.com"))
	if got := html.UnescapeString(b.do("GET", "/firing", nil).Body.String()); !strings.Contains(got, "this link lost what it pointed at") {
		t.Errorf("the empty link says: %.300s", got)
	}
}
