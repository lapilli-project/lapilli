package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// apiHdr is api with the headers of the answer as a client gets them: those
// sent with the status, not the recorder's live map, which shows one set
// after it.
func apiHdr(h http.Handler, method, path, body string, hdr map[string]string) (int, string, http.Header) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-Email", "bo@example.com")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String(), w.Result().Header
}

// Every route that makes something answers 201 in JSON: the type is set
// before the status is written, as a header set after it isn't sent.
func TestAPICreatedIsJSON(t *testing.T) {
	parallel(t)
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	raw := ""
	if err := s.look(context.Background(), &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(context.Background(), true)
	h := s.Handler()
	for _, c := range []struct{ path, body string }{
		{"/api/v1/incidents", `{"id": "INC-9", "title": "Checkout down", "start": "2026-11-02T06:01:00Z", "end": "2026-11-02T06:40:00Z"}`},
		{"/api/v1/teams", `{"name": "search", "rules": "^Search"}`},
		{"/api/v1/windows", `{"title": "reindex", "start": "2026-11-01T04:00:00Z", "end": "2026-11-01T12:00:00Z"}`},
		{"/api/v1/tasks", `{"title": "tune Errors", "rule": "Errors"}`},
		{"/api/v1/comments", `{"on": "rule", "key": "Errors", "body": "pages on every deploy"}`},
		{"/api/v1/goals", `{"name": "firings-a-week", "measure": "firings", "at_most": 50}`},
		{"/api/v1/marked", `{"title": "deploy", "kind": "launch", "start": "2026-11-01T04:00:00Z", "end": "2026-11-01T05:00:00Z"}`},
	} {
		code, body, hd := apiHdr(h, "POST", c.path, c.body, nil)
		if code != http.StatusCreated {
			t.Errorf("POST %s: %d %s", c.path, code, body)
			continue
		}
		if ct := hd.Get("Content-Type"); ct != "application/json" {
			t.Errorf("POST %s: Content-Type %q", c.path, ct)
		}
		if hd.Get("Location") == "" {
			t.Errorf("POST %s: no Location", c.path)
		}
	}
}

// A comment a tracker's job posts is 201 in JSON too.
func TestTrackerCommentCreatedIsJSON(t *testing.T) {
	parallel(t)
	s := trackerServer(t, nil)
	h := s.IncidentsHandler()
	code, body, hd := apiHdr(h, "POST", "/api/v1/tasks/1/comments",
		`{"text":"Looks right.","author":"someone","ref":"1001","at":"2026-11-02T00:00:00Z"}`,
		map[string]string{"Authorization": "Bearer " + trTasksTok, "X-Forwarded-Email": "ana@example.com"})
	if code != http.StatusCreated || hd.Get("Content-Type") != "application/json" {
		t.Errorf("%d %q %s", code, hd.Get("Content-Type"), body)
	}
}

// A thing not there is told by what it was, not as "no such incident"
// (a team's editor's refusal is TestTeamEditorRefusalWords).
func TestAPIWordsOfRefusals(t *testing.T) {
	parallel(t)
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	h := s.Handler()
	for _, c := range []struct{ method, path, body, says string }{
		{"GET", "/api/v1/tasks/999", "", "no such task"},
		{"PATCH", "/api/v1/tasks/999", `{"status": "done"}`, "no such task"},
		{"DELETE", "/api/v1/tasks/999", "", "no such task"},
		{"GET", "/api/v1/windows/999", "", "no such quiet window"},
		{"GET", "/api/v1/marked/999", "", "no such marked window"},
		{"GET", "/api/v1/reports/999", "", "no such report"},
		{"GET", "/api/v1/teams/999", "", "no such team"},
		{"GET", "/api/v1/comments/999", "", "no such comment"},
		{"GET", "/api/v1/proposals/999", "", "no such proposal"},
		{"GET", "/api/v1/expectations/drafts/999", "", "no such draft"},
		{"DELETE", "/api/v1/incidents/INC-404", "", "no such incident"},
	} {
		code, body, hd := apiHdr(h, c.method, c.path, c.body, nil)
		if code != http.StatusNotFound || !strings.Contains(body, `"`+c.says+`"`) || hd.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s: %d %s", c.method, c.path, code, body)
		}
	}
	for _, p := range []string{"/api/v1/tasks/999", "/api/v1/windows/999"} {
		if _, body, _ := apiHdr(h, "GET", p, "", nil); strings.Contains(body, "incident") {
			t.Errorf("%s: %s", p, body)
		}
	}
}

func TestAbsentKinds(t *testing.T) {
	parallel(t)
	for path, want := range map[string]string{
		"/api/v1/tasks/1":                "no such task",
		"/api/v1/tasks/1/comments":       "no such task",
		"/api/v1/tasks/1/comments/2":     "no such task or comment",
		"/api/v1/changes/3":              "no such proposal",
		"/api/v1/changes/expectations/3": "no such draft",
		"/api/v1/expectations/drafts/3":  "no such draft",
		"/api/v1/roles/3":                "no such role",
		"/api/v1/something/else":         "",
		"/api/v1/incidents/INC-1/decide": "no such incident",
	} {
		if got := absentKind(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

// A refusal says which role the change takes: an admin's, an editor's, or,
// for a reader who is a team's editor, that of every team.
func TestForbiddenSaysTheRole(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		f    forbidden
		want string
	}{
		{forbidden{need: admin}, "only an admin can change this"},
		{forbidden{need: admin, team: true}, "only an admin can change this"},
		{forbidden{need: editor}, "only an editor can change this"},
		{forbidden{need: editor, team: true}, "only an editor of every team, or an admin, can change this"},
	} {
		if got := c.f.Error(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.f, got, c.want)
		}
	}
}

// A form posted to a thing that isn't there says what it was, in the
// reader's language, as the API does: not "no such incident".
func TestFormNotFoundWords(t *testing.T) {
	parallel(t)
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	h := s.Handler()
	for _, c := range []struct{ path, en, ko string }{
		{"/tasks/999/delete", "no such task", "그런 작업이 없어요"},
		{"/windows/999/delete", "no such quiet window", "그런 메인터넌스 윈도우가 없어요"},
		{"/marked/999/delete", "no such marked window", "그런 이벤트 구간이 없어요"},
		{"/reports/999/delete", "no such report", "그런 정기 리포트가 없어요"},
		{"/teams/999/delete", "no such team", "그런 팀이 없어요"},
	} {
		for lang, want := range map[string]string{"en": c.en, "ko": c.ko} {
			r := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader("ack=1"))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("X-Forwarded-Email", "bo@example.com")
			r.Header.Set("Accept-Language", lang)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			body := w.Body.String()
			if w.Code != http.StatusNotFound || !strings.Contains(body, want) || strings.Contains(body, "no such incident") || strings.Contains(body, "그런 인시던트가 없어요") {
				t.Errorf("%s (%s): %d, no %q in\n%s", c.path, lang, w.Code, want, body)
			}
		}
	}
}

// A team's editor refused a change that is no one team's is told what it
// takes, by the API and by the forms: an editor of every team, or an admin.
func TestTeamEditorRefusalWords(t *testing.T) {
	parallel(t)
	s, pay, _ := rolesServer(t, nil)
	h := s.Handler()
	if code, body := callAs(t, h, "POST", "/api/v1/roles", "boss@example.com", "", `{"who": "user:pat@example.com", "team_id": `+itoa(pay)+`}`, ""); code != http.StatusCreated {
		t.Fatalf("a team's editor: %d %s", code, body)
	}
	const team = "only an editor of every team, or an admin, can change this"
	for _, c := range []struct{ who, method, path, says string }{
		{"pat@example.com", "POST", "/api/v1/incidents", team},
		{"pat@example.com", "DELETE", "/api/v1/incidents/INC-1", team},
		{"pat@example.com", "DELETE", "/api/v1/teams/1", "only an admin can change this"},
		{"vic@example.com", "POST", "/api/v1/incidents", "only an editor can change this"},
	} {
		code, body := callAs(t, h, c.method, c.path, c.who, "", `{"id":"INC-9","title":"x","start":"2026-11-02T06:01:00Z"}`, "")
		if code != http.StatusForbidden || !strings.Contains(body, c.says) {
			t.Errorf("%s %s %s: %d %s", c.who, c.method, c.path, code, body)
		}
	}
	for _, p := range []string{"/expectations/drafts/1/drop", "/proposals/1/drop"} {
		r := httptest.NewRequest("POST", p, strings.NewReader("x=1"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-Email", "pat@example.com")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
		if w.Code == http.StatusForbidden && strings.Contains(w.Body.String(), "only an editor can change this") {
			t.Errorf("%s: a team's editor told only an editor: %s", p, w.Body)
		}
	}
}
