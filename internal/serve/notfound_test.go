package serve

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A thing that isn't there is told by what it was, with where to look
// instead and the list it would be in; an address no page is at gets the
// same page, in the frame, and every one answers 404.
func TestNotFoundPages(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	h := s.Handler()
	for _, c := range []struct{ path, says, link, crumb string }{
		{"/rules/NoSuchRule", "No rule named NoSuchRule. It may have been renamed or deleted.", `href="/search?q=NoSuchRule"`, "Rules"},
		{"/rules/NoSuchRule", "", `href="/orphans"`, "Monitoring"},
		{"/proposals/999", "No proposal 999.", `href="/proposals"`, "Proposals"},
		{"/tasks/999", "No task 999.", `href="/tasks"`, "Tasks"},
		{"/windows/999", "No quiet window 999.", `href="/windows"`, "Quiet windows"},
		{"/marked/999", "No marked window 999.", `href="/marked"`, "Marked windows"},
		{"/reports/999", "No report 999.", `href="/reports"`, "Scheduled reports"},
		{"/incidents/zzz", "No incident zzz.", `href="/incidents"`, "Incidents"},
		{"/nope", "There is no page at /nope.", `href="/search"`, "Overview"},
		{"/teams/x", "There is no page at /teams/x.", `href="/"`, "Overview"},
	} {
		code, body, _ := get(t, h, c.path)
		if code != http.StatusNotFound {
			t.Errorf("%s: %d", c.path, code)
		}
		if strings.Contains(body, "no such incident") {
			t.Errorf("%s says no such incident", c.path)
		}
		for what, want := range map[string]string{"message": c.says, "link": c.link, "crumb": c.crumb, "crumb's end": `<span aria-current="page"><bdi>Not found</bdi></span>`, "the frame": `<nav class="crumbs`} {
			if want != "" && !strings.Contains(body, want) {
				t.Errorf("%s: no %s %q\n%s", c.path, what, want, body)
			}
		}
	}
	// A write to an address no page is at is no page either.
	r := httptest.NewRequest(http.MethodPost, "/nope", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("POST /nope: %d", w.Code)
	}
	// The API keeps its JSON.
	if code, body, hd := get(t, h, "/api/v1/nope"); code != http.StatusNotFound || !strings.HasPrefix(hd.Get("Content-Type"), "application/json") {
		t.Errorf("/api/v1/nope: %d %s %v", code, body, hd)
	}
}
