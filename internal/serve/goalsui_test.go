package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/ledger"
)

// goalUIServer is a server with a team payments (pat is its editor), a
// team search, an editor of every team (ed), an admin (boss), and two goals
// the file declares: critical-caught, everyone's, and paged, payments's.
func goalUIServer(t *testing.T, change func(*Config)) (*Server, http.Handler) {
	t.Helper()
	s, _, _ := bulkServer(t, change)
	declare(t, s, "goals:\n  - {name: critical-caught, measure: critical.share_caught, at_least: 0.8}\n"+
		"  - {name: paged, team: payments, measure: critical.firings, critical: [critical, page], at_most: 40}\n")
	return s, s.Handler()
}

// goalAPIAs sends JSON as who, from the same site.
func goalAPIAs(t *testing.T, h http.Handler, method, path, who, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if who != "" {
		r.Header.Set("X-Forwarded-Email", who)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// formAs posts a form as who, from the same site, in lang.
func formAs(t *testing.T, h http.Handler, path string, form url.Values, who, lang string) (int, string, http.Header) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if who != "" {
		r.Header.Set("X-Forwarded-Email", who)
	}
	if lang != "" {
		r.Header.Set("Accept-Language", lang)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String(), w.Header()
}

// The API as the reports' is, by the name a goal is known by: who may make,
// change and delete which, and the codes: a team's editors their team's
// alone, before and after; an editor of every team any team's but not
// everyone's or each team's; an admin any; a declared goal 409; a name
// taken 400; one that isn't there 404; numbers as JSON numbers kept as
// written.
func TestGoalsAPIWrite(t *testing.T) {
	_, h := goalUIServer(t, nil)
	const boss, ed, pat, viewer = "boss@example.com", "ed@example.com", "pat@example.com", "viewer@example.com"
	for _, c := range []struct {
		name, who, method, path, body string
		want                          int
	}{
		{"a viewer makes none", viewer, "POST", "/api/v1/goals", `{"name":"v","measure":"firings","at_most":10}`, http.StatusForbidden},
		{"no one signed in", "", "POST", "/api/v1/goals", `{"name":"v","measure":"firings","at_most":10}`, http.StatusForbidden},
		{"a team's editor makes their team's", pat, "POST", "/api/v1/goals", `{"name":"pay-firings","team":"payments","measure":"firings","at_most":100}`, http.StatusCreated},
		{"not everyone's", pat, "POST", "/api/v1/goals", `{"name":"pat-all","measure":"firings","at_most":100}`, http.StatusForbidden},
		{"not each team's", pat, "POST", "/api/v1/goals", `{"name":"pat-each","team":"*","measure":"firings","at_most":100}`, http.StatusForbidden},
		{"not another team's", pat, "POST", "/api/v1/goals", `{"name":"pat-search","team":"search","measure":"firings","at_most":100}`, http.StatusForbidden},
		{"theirs, changed", pat, "PUT", "/api/v1/goals/pay-firings", `{"team":"payments","measure":"firings","at_most":80}`, http.StatusOK},
		{"moved to another team", pat, "PUT", "/api/v1/goals/pay-firings", `{"team":"search","measure":"firings","at_most":80}`, http.StatusForbidden},
		{"moved to everyone", pat, "PUT", "/api/v1/goals/pay-firings", `{"measure":"firings","at_most":80}`, http.StatusForbidden},
		{"an editor of every team: search's", ed, "POST", "/api/v1/goals", `{"name":"search-firings","team":"search","measure":"firings","at_most":100}`, http.StatusCreated},
		{"not everyone's", ed, "POST", "/api/v1/goals", `{"name":"ed-all","measure":"firings","at_most":100}`, http.StatusForbidden},
		{"pat can't change search's", pat, "PUT", "/api/v1/goals/search-firings", `{"team":"search","measure":"firings","at_most":1}`, http.StatusForbidden},
		{"pat can't delete search's", pat, "DELETE", "/api/v1/goals/search-firings", ``, http.StatusForbidden},
		{"an admin: everyone's", boss, "POST", "/api/v1/goals", `{"name":"all-firings","measure":"firings","at_most":1000}`, http.StatusCreated},
		{"each team's", boss, "POST", "/api/v1/goals", `{"name":"each-firings","team":"*","measure":"firings","at_most":1000}`, http.StatusCreated},
		{"a name taken, made", boss, "POST", "/api/v1/goals", `{"name":"all-firings","measure":"firings","at_most":1}`, http.StatusBadRequest},
		{"a name the file has", boss, "POST", "/api/v1/goals", `{"name":"paged","measure":"firings","at_most":1}`, http.StatusBadRequest},
		{"a declared goal, changed", boss, "PUT", "/api/v1/goals/paged", `{"team":"payments","measure":"critical.firings","at_most":1}`, http.StatusConflict},
		{"a declared goal, deleted", boss, "DELETE", "/api/v1/goals/critical-caught", ``, http.StatusConflict},
		{"not renamed", boss, "PUT", "/api/v1/goals/all-firings", `{"name":"other","measure":"firings","at_most":1}`, http.StatusBadRequest},
		{"one that isn't there, changed", boss, "PUT", "/api/v1/goals/nope", `{"measure":"firings","at_most":1}`, http.StatusNotFound},
		{"deleted", boss, "DELETE", "/api/v1/goals/nope", ``, http.StatusNotFound},
		{"a share past 1", boss, "POST", "/api/v1/goals", `{"name":"bad","measure":"precision","at_least":80}`, http.StatusBadRequest},
		{"two bounds", boss, "POST", "/api/v1/goals", `{"name":"bad","measure":"firings","at_least":1,"at_most":2}`, http.StatusBadRequest},
		{"a field no goal has", boss, "POST", "/api/v1/goals", `{"name":"bad","measure":"firings","at_most":2,"colour":"red"}`, http.StatusBadRequest},
		{"a team that isn't there", boss, "POST", "/api/v1/goals", `{"name":"bad","team":"nobody","measure":"firings","at_most":2}`, http.StatusBadRequest},
		{"a severity with a line break", boss, "POST", "/api/v1/goals", `{"name":"bad","measure":"critical.firings","critical":["a\nb"],"at_most":2}`, http.StatusBadRequest},
		{"the others read", viewer, "GET", "/api/v1/goals", ``, http.StatusOK},
		{"one", viewer, "GET", "/api/v1/goals/paged", ``, http.StatusOK},
		{"one that isn't there", viewer, "GET", "/api/v1/goals/nope", ``, http.StatusNotFound},
		{"theirs, deleted", pat, "DELETE", "/api/v1/goals/pay-firings", ``, http.StatusNoContent},
	} {
		if code, body := goalAPIAs(t, h, c.method, c.path, c.who, c.body); code != c.want {
			t.Errorf("%s: %s %s as %s: %d %s, want %d", c.name, c.method, c.path, c.who, code, body, c.want)
		}
	}
	// Numbers are JSON numbers, kept plainly (0.80 as 0.8), and read back so.
	if code, body := goalAPIAs(t, h, "POST", "/api/v1/goals", boss, `{"name":"share","measure":"precision","at_least":0.80,"team":"search"}`); code != http.StatusCreated ||
		!strings.Contains(body, `"at_least": 0.8`) || strings.Contains(body, `"at_least": 0.80`) || strings.Contains(body, `"at_least": "`) {
		t.Errorf("a number as written: %d %s", code, body)
	}
	code, body := goalAPIAs(t, h, "GET", "/api/v1/goals", viewer, "")
	var all []map[string]any
	if err := json.Unmarshal([]byte(body), &all); code != 200 || err != nil {
		t.Fatalf("%d %s %v", code, body, err)
	}
	declared := map[string]bool{}
	for _, g := range all {
		declared[g["name"].(string)] = g["declared"].(bool)
	}
	if !declared["paged"] || !declared["critical-caught"] || declared["share"] || declared["each-firings"] {
		t.Errorf("declared: %v", declared)
	}
}

// A goal is refused in the file and in the form in the same words: the
// file with its line, the form at its field, in the reader's language.
func TestGoalsFormRefusedAsTheFileIs(t *testing.T) {
	s, h := goalUIServer(t, nil)
	_, err := ParseConfig([]byte("goals:\n  - {name: bad, measure: precision, at_least: 80}\n"), time.UTC)
	if err == nil || !strings.Contains(err.Error(), "at_least of precision is a share, from 0 to 1, such as 0.8") {
		t.Fatalf("the file: %v", err)
	}
	form := url.Values{"name": {"bad"}, "team": {"0"}, "measure": {"precision"}, "bound": {"at_least"}, "value": {"80"}, "each": {"week"}}
	code, body, _ := formAs(t, h, "/goals", form, "boss@example.com", "")
	if code != http.StatusBadRequest || !strings.Contains(body, "At_least of precision is a share, from 0 to 1, such as 0.8.") ||
		!strings.Contains(body, `id="err-value"`) || !strings.Contains(body, `value="80"`) {
		t.Errorf("the form: %d, no mistake at its field, with what was typed", code)
	}
	code, body, _ = formAs(t, h, "/goals", form, "boss@example.com", "ko")
	want := tr("ko", "%s of %s is a share, from 0 to 1, such as 0.8", "at_least", "precision")
	want = strings.ToUpper(want[:1]) + want[1:]
	if code != http.StatusBadRequest || !strings.Contains(body, want) || !strings.Contains(want, "비율") {
		t.Errorf("in Korean: %d, want %q", code, want)
	}
	if _, e := s.l.GoalByName(context.Background(), "bad"); e == nil {
		t.Error("a goal refused was kept")
	}
	// Each of the other mistakes beside its field.
	for _, c := range []struct {
		field string
		form  url.Values
	}{
		{"bound", url.Values{"name": {"b1"}, "team": {"0"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {""}, "each": {"week"}}},
		{"name", url.Values{"name": {"Bad Name"}, "team": {"0"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"3"}, "each": {"week"}}},
		{"measure", url.Values{"name": {"b2"}, "team": {"0"}, "measure": {"nothing"}, "bound": {"at_most"}, "value": {"3"}, "each": {"week"}}},
		{"by", url.Values{"name": {"b3"}, "team": {"0"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"3"}, "by": {"1"}, "each": {"week"}}},
		{"critical", url.Values{"name": {"b4"}, "team": {"0"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"3"}, "critical": {"page"}, "each": {"week"}}},
		{"each", url.Values{"name": {"b5"}, "team": {"0"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"3"}, "each": {"deploy"}}},
		{"stones", url.Values{"name": {"b6"}, "team": {"0"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"3"}, "stones": {"lapilli"}, "each": {"week"}}},
	} {
		code, body, _ := formAs(t, h, "/goals", c.form, "boss@example.com", "")
		if code != http.StatusBadRequest || !strings.Contains(body, `id="err-`+c.field+`"`) {
			t.Errorf("%s: %d, no mistake at its field", c.field, code)
		}
	}
}

// The forms: made, shown, changed (its name fixed), deleted with its box
// ticked; refused from another site, with --read-only, from a viewer, and
// for another team.
func TestGoalsForms(t *testing.T) {
	s, h := goalUIServer(t, nil)
	ctx := context.Background()
	make1 := url.Values{"name": {"search-quiet"}, "team": {"search"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"50"}, "each": {"week"}}
	// The team is picked by its id.
	ts, _ := s.l.Teams(ctx)
	var pay, search int64
	for _, x := range ts {
		switch x.Name {
		case "payments":
			pay = x.ID
		case "search":
			search = x.ID
		}
	}
	make1.Set("team", fmt.Sprint(search))
	if code, _, _ := postAs(t, h, "/goals", make1, "boss@example.com", "cross-site"); code != http.StatusForbidden {
		t.Errorf("from another site: %d", code)
	}
	if code, _, _ := postAs(t, h, "/goals", make1, "viewer@example.com", "same-origin"); code != http.StatusForbidden {
		t.Errorf("a viewer: %d", code)
	}
	if code, _, _ := postAs(t, h, "/goals", make1, "pat@example.com", "same-origin"); code != http.StatusForbidden {
		t.Errorf("another team's editor: %d", code)
	}
	code, _, hd := postAs(t, h, "/goals", make1, "boss@example.com", "same-origin")
	if code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), "/goals/search-quiet?saved=goal-added") {
		t.Fatalf("made: %d %s", code, hd.Get("Location"))
	}
	g, err := s.l.GoalByName(ctx, "search-quiet")
	if err != nil || g.Declared || g.TeamID != search || g.AtMost != "50" {
		t.Errorf("kept: %+v %v", g, err)
	}
	// Its page, with the notice; changed through the form, name fixed.
	if code, body := getAs(t, h, hd.Get("Location"), "boss@example.com"); code != 200 || !strings.Contains(body, "Goal added.") || !strings.Contains(body, "boss@example.com") {
		t.Errorf("its page: %d", code)
	}
	edit := url.Values{"edit": {"1"}, "name": {"search-quiet"}, "team": {fmt.Sprint(search)}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"60"}, "each": {"week"}}
	if code, _, hd := postAs(t, h, "/goals", edit, "ed@example.com", "same-origin"); code != http.StatusSeeOther || !strings.Contains(hd.Get("Location"), "saved=goal") {
		t.Errorf("changed: %d", code)
	}
	if g, _ := s.l.GoalByName(ctx, "search-quiet"); g.AtMost != "60" {
		t.Errorf("changed: %+v", g)
	}
	// A refused change comes back as the goal's own page, editing.
	edit.Set("value", "-3")
	code, body, _ := formAs(t, h, "/goals", edit, "boss@example.com", "")
	if code != http.StatusBadRequest || !strings.Contains(body, `id="edit"`) || !strings.Contains(body, `id="err-value"`) || !strings.Contains(body, `<code>search-quiet</code>`) {
		t.Errorf("a refused change: %d", code)
	}
	// Moved to payments by pat: not theirs before.
	edit.Set("value", "70")
	edit.Set("team", fmt.Sprint(pay))
	if code, _, _ := postAs(t, h, "/goals", edit, "pat@example.com", "same-origin"); code != http.StatusForbidden {
		t.Errorf("another team's editor, a goal moved to theirs: %d", code)
	}
	// A declared goal through the form: 409.
	declared := url.Values{"edit": {"1"}, "name": {"paged"}, "team": {fmt.Sprint(pay)}, "measure": {"critical.firings"}, "bound": {"at_most"}, "value": {"1"}, "each": {"week"}}
	if code, _, _ := postAs(t, h, "/goals", declared, "boss@example.com", "same-origin"); code != http.StatusConflict {
		t.Errorf("a declared goal: %d", code)
	}
	if code, _, _ := postAs(t, h, "/goals/paged/delete", url.Values{"ack": {"1"}}, "boss@example.com", "same-origin"); code != http.StatusConflict {
		t.Errorf("deleting a declared goal: %d", code)
	}
	// Deleted: with the box ticked alone.
	if code, body, _ := formAs(t, h, "/goals/search-quiet/delete", url.Values{}, "boss@example.com", ""); code != http.StatusBadRequest || !strings.Contains(body, `id="danger"`) {
		t.Errorf("deleted with no box ticked: %d", code)
	}
	if _, err := s.l.GoalByName(ctx, "search-quiet"); err != nil {
		t.Errorf("deleted with no box ticked: %v", err)
	}
	if code, _, hd := postAs(t, h, "/goals/search-quiet/delete", url.Values{"ack": {"1"}}, "boss@example.com", "same-origin"); code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), "/goals?saved=goal-deleted") {
		t.Errorf("deleted: %d %s", code, hd.Get("Location"))
	}
	if _, err := s.l.GoalByName(ctx, "search-quiet"); err == nil {
		t.Error("not deleted")
	}
	// A goal named task: its own page, its form, beside the button that makes a task.
	task := url.Values{"name": {"task"}, "team": {"0"}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"5"}, "each": {"week"}}
	if code, _, _ := postAs(t, h, "/goals", task, "boss@example.com", "same-origin"); code != http.StatusSeeOther {
		t.Errorf("a goal named task: %d", code)
	}
	if code, body := getAs(t, h, "/goals/task?edit=1", "boss@example.com"); code != 200 || !strings.Contains(body, `id="edit"`) {
		t.Errorf("its page: %d", code)
	}

	ro, roh := goalUIServer(t, func(c *Config) { c.ReadOnly = true })
	_ = ro
	if code, _, _ := postAs(t, roh, "/goals", make1, "boss@example.com", "same-origin"); code != http.StatusForbidden {
		t.Errorf("--read-only: %d", code)
	}
	if code, _ := goalAPIAs(t, roh, "POST", "/api/v1/goals", "boss@example.com", `{"name":"x","measure":"firings","at_most":1}`); code != http.StatusForbidden {
		t.Errorf("--read-only, API: %d", code)
	}
}

// What each reader sees: the declared badge on declared goals alone, each
// name a link to its page; a goal's page with who kept it last, Edit and
// Delete for who may, drawn off with why for who may not; the Goals page's
// Add a goal likewise.
func TestGoalsUIPages(t *testing.T) {
	s, h := goalUIServer(t, nil)
	ctx := context.Background()
	if err := s.l.PutGoal(ctx, ledger.Goal{Name: "made-here", Measure: "firings", AtMost: "99"}, "boss@example.com", true); err != nil {
		t.Fatal(err)
	}
	_, body := getAs(t, h, "/goals", "boss@example.com")
	rows := func(name string) string {
		i := strings.Index(body, `<code>`+name+`</code>`)
		if i < 0 {
			t.Fatalf("no row of %s", name)
		}
		j := strings.Index(body[i:], "</th>")
		return body[i : i+j]
	}
	if !strings.Contains(rows("critical-caught"), "badge declared") || !strings.Contains(rows("paged"), "badge declared") || strings.Contains(rows("made-here"), "declared") {
		t.Errorf("the badge: declared %q, made here %q", rows("critical-caught"), rows("made-here"))
	}
	for _, name := range []string{"critical-caught", "paged", "made-here"} {
		if !strings.Contains(body, `<a href="/goals/`+name+`"><code>`+name+`</code></a>`) {
			t.Errorf("%s isn't a link to its page", name)
		}
	}
	if strings.Contains(body, `id="add"`) || !strings.Contains(body, `href="/goals?add=1#add">Add a goal</a>`) {
		t.Error("an admin's page shows the form before it is asked for, or no add button")
	}
	_, body = getAs(t, h, "/goals?add=1", "boss@example.com")
	if !strings.Contains(body, `id="add"`) || !strings.Contains(body, `<option value="*">`) || !strings.Contains(body, `name="measure"`) {
		t.Error("an admin's page has no form to add a goal, each team's among them")
	}
	// A viewer: no form, the action off with why.
	_, vbody := getAs(t, h, "/goals", "viewer@example.com")
	if strings.Contains(vbody, `id="add"`) || !strings.Contains(vbody, "Add a goal") || !strings.Contains(vbody, "Editors only") {
		t.Error("a viewer's page: the form is there, or the action isn't off with why")
	}
	// A team's editor: their team alone, no everyone's.
	_, pbody := getAs(t, h, "/goals?add=1", "pat@example.com")
	if !strings.Contains(pbody, `id="add"`) || strings.Contains(pbody, `<option value="*">`) || strings.Contains(pbody, `<option value="0">`) || strings.Contains(pbody, ">search</option>") {
		t.Error("a team's editor is offered more, or less, than their team")
	}
	// One goal's page.
	code, one := getAs(t, h, "/goals/made-here", "boss@example.com")
	if code != 200 || !strings.Contains(one, "boss@example.com") || !strings.Contains(one, `href="/goals/made-here?edit=1#edit"`) || !strings.Contains(one, `id="danger"`) {
		t.Errorf("an admin's page of a goal: %d", code)
	}
	if _, v := getAs(t, h, "/goals/made-here", "viewer@example.com"); strings.Contains(v, `id="danger"`) || strings.Contains(v, "?edit=1") || !strings.Contains(v, "Edit") || !strings.Contains(v, "Admins only") {
		t.Error("a viewer's page of a goal is drawn with Edit on, or Delete, or without why")
	}
	if _, p := getAs(t, h, "/goals/made-here", "pat@example.com"); strings.Contains(p, `id="danger"`) || strings.Contains(p, "?edit=1") || !strings.Contains(p, "Admins only") {
		t.Error("a team's editor changes everyone's goal")
	}
	_, decl := getAs(t, h, "/goals/paged", "boss@example.com")
	if !strings.Contains(decl, "badge declared") || strings.Contains(decl, `id="danger"`) || strings.Contains(decl, "?edit=1") || !strings.Contains(decl, "Declared in config") ||
		!strings.Contains(decl, "config") {
		t.Error("a declared goal's page")
	}
	if _, theirs := getAs(t, h, "/goals/paged", "pat@example.com"); strings.Contains(theirs, "?edit=1") {
		t.Error("pat edits a declared goal")
	}
	if code, _ := getAs(t, h, "/goals/nope", "boss@example.com"); code != http.StatusNotFound {
		t.Errorf("a goal that isn't there: %d", code)
	}
	// A team's own goal: its editor edits it.
	if err := s.l.PutGoal(ctx, ledger.Goal{Name: "pay-own", Measure: "firings", AtMost: "99", TeamID: teamOf(t, s, "payments").ID}, "pat@example.com", true); err != nil {
		t.Fatal(err)
	}
	if _, p := getAs(t, h, "/goals/pay-own", "pat@example.com"); !strings.Contains(p, `href="/goals/pay-own?edit=1#edit"`) || !strings.Contains(p, `id="danger"`) {
		t.Error("a team's editor can't change their team's goal")
	}
	if _, p := getAs(t, h, "/goals/pay-own?edit=1", "pat@example.com"); !strings.Contains(p, `id="edit"`) || strings.Contains(p, `<option value="*">`) {
		t.Error("the edit form of their team's goal")
	}
	// The pages, in each language.
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	defer func() {
		missing.Lock()
		for k := range missing.m {
			lang, msg, _ := strings.Cut(k, "\x00")
			t.Errorf("%s has no translation for %q", lang, msg)
		}
		missing.Unlock()
	}()
	for _, l := range Langs() {
		for _, p := range []string{"/goals", "/goals/made-here", "/goals/made-here?edit=1", "/goals/paged", "/goals/pay-own?edit=1",
			"/goals?saved=goal-deleted", "/goals/made-here?saved=goal-added", "/goals/made-here?saved=goal"} {
			r := httptest.NewRequest(http.MethodGet, p, nil)
			r.Header.Set("Accept-Language", l)
			r.Header.Set("X-Forwarded-Email", "boss@example.com")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Errorf("%s %s: %d", l, p, w.Code)
			}
		}
	}
}

// What the log says of a goal, in each language: kept, deleted, taken over
// by the file, deleted as the file no longer declares it or as its team was
// deleted: each said in words and linked to the goal.
func TestGoalsActivity(t *testing.T) {
	for _, c := range []struct{ what, name string }{
		{"goal paged kept", "paged"},
		{"goal paged deleted", "paged"},
		{"goal paged deleted, as the file no longer declares it", "paged"},
		{"goal paged deleted, as team payments was deleted", "paged"},
		{"goal paged declared in config", "paged"},
		{"goal no-refire kept", "no-refire"},
	} {
		if a := aboutOf(ledger.LogEntry{What: c.what}); a.Kind != "goal" || a.Name != c.name {
			t.Errorf("%q is about %+v", c.what, a)
		}
		for _, l := range []string{"ko", "ja", "es"} {
			if got, english := whatIn(l, c.what); english || got == c.what {
				t.Errorf("%s: %q is left in English: %q", l, c.what, got)
			}
		}
	}
	s, h := goalUIServer(t, nil)
	ctx := context.Background()
	if err := s.l.PutGoal(ctx, ledger.Goal{Name: "made-here", Measure: "firings", AtMost: "99"}, "boss@example.com", true); err != nil {
		t.Fatal(err)
	}
	// The file takes it over; then no longer declares it nor the others.
	declare(t, s, "goals:\n  - {name: made-here, measure: firings, at_most: 99}\n  - {name: critical-caught, measure: critical.share_caught, at_least: 0.8}\n")
	_, body := getAs(t, h, "/activity?kind=goal", "boss@example.com")
	for _, want := range []string{`href="/goals/made-here"`, `href="/goals/paged"`, "goal paged deleted, as the file no longer declares it", "goal made-here declared in config"} {
		if !strings.Contains(body, want) && !strings.Contains(body, strings.ReplaceAll(want, `href="/goals/paged"`, `href="/goals/paged"`)) {
			t.Errorf("the log has no %s", want)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/activity?kind=goal", nil)
	r.Header.Set("Accept-Language", "ko")
	r.Header.Set("X-Forwarded-Email", "boss@example.com")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	ko := w.Body.String()
	if w.Code != 200 || strings.Contains(ko, `<bdi lang="en">`) || strings.Contains(ko, "no longer declares it") {
		i := strings.Index(ko, `<bdi lang="en">`)
		t.Errorf("in Korean: %d, with English left in: %q", w.Code, ko[max(0, i-200):min(len(ko), i+300)])
	}
}

// The export gives the goals made in the UI as the file takes them, and
// read back as --config it takes them over and changes nothing else.
func TestGoalsExportReadBack(t *testing.T) {
	s, h := goalUIServer(t, nil)
	ctx := context.Background()
	if err := s.l.PutGoal(ctx, ledger.Goal{Name: "made-here", Measure: "precision", AtLeast: "0.80", TeamID: teamOf(t, s, "search").ID, Stones: ledger.StonesLapilli}, "boss@example.com", true); err != nil {
		t.Fatal(err)
	}
	if err := s.l.PutGoal(ctx, ledger.Goal{Name: "each-one", Measure: "refired.firings", AtMost: "0", EveryTeam: true}, "boss@example.com", true); err != nil {
		t.Fatal(err)
	}
	before, _ := s.l.Goals(ctx)
	code, body := getAs(t, h, "/config.yaml", "boss@example.com")
	if code != 200 || !strings.Contains(body, "name: made-here") || !strings.Contains(body, "at_least: 0.8\n") || !strings.Contains(body, "team: search") ||
		!strings.Contains(body, "name: each-one") || !strings.Contains(body, `team: '*'`) && !strings.Contains(body, `team: "*"`) || strings.Contains(body, "which only --config declares") {
		t.Fatalf("the export: %d\n%s", code, body)
	}
	d, err := ParseConfig([]byte(body), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	r, skipped, err := s.l.Reconcile(ctx, d, ledger.Leave{}, s.cfg.Options)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("%v %v", skipped, err)
	}
	if r.Made != 0 || r.Deleted != 0 || r.Changed != 0 {
		t.Errorf("read back changed what it holds: %+v", r)
	}
	after, _ := s.l.Goals(ctx)
	for _, g := range after {
		if !g.Declared {
			t.Errorf("%s isn't the file's after it was read back", g.Name)
		}
	}
	if len(after) != len(before) {
		t.Fatalf("goals: %d, was %d", len(after), len(before))
	}
	for i := range after {
		a, b := after[i], before[i]
		a.Declared, a.Updated, b.Declared, b.Updated, a.ID, b.ID = false, time.Time{}, false, time.Time{}, 0, 0
		if fmt.Sprintf("%+v", a) != fmt.Sprintf("%+v", b) {
			t.Errorf("%s changed: %+v, was %+v", a.Name, a, b)
		}
	}
	if r, _, _ := s.l.Reconcile(ctx, d, ledger.Leave{}, s.cfg.Options); r.Any() {
		t.Errorf("read back again: %+v", r)
	}
}

// No MCP tool writes a goal: each only reads, and none is named for goals.
func TestGoalsMCPWritesNone(t *testing.T) {
	s, _ := goalUIServer(t, func(c *Config) { c.MCPCompare = "editors" })
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	for _, who := range []string{"boss@example.com", "ed@example.com", "viewer@example.com"} {
		res, err := connect(t, ts.URL, who).ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range res.Tools {
			if strings.Contains(strings.ToLower(x.Name), "goal") || x.Annotations == nil || !x.Annotations.ReadOnlyHint {
				t.Errorf("%s's tool %s writes, or is for goals", who, x.Name)
			}
		}
	}
}

// A goal's number is written to /config.yaml as a YAML number whatever form
// it is held in (a hexadecimal float tagged as an int made a file nothing
// could read): as the file wrote it when that is already a number, plainly
// otherwise.
func TestConfigExportGoalNumbers(t *testing.T) {
	parallel(t)
	for in, want := range map[string]float64{
		"40": 40, "0.80": 0.8, "1e+06": 1e6, "0x1p-2": 0.25, "+.5": 0.5, "00000.5": 0.5, "0.8e0": 0.8,
	} {
		out, err := yaml.Marshal(struct {
			N yNumber `yaml:"n"`
		}{yNumber(in)})
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		var back struct{ N any }
		if err := yaml.Unmarshal(out, &back); err != nil {
			t.Fatalf("%s: %q: %v", in, out, err)
		}
		var got float64
		switch v := back.N.(type) {
		case int:
			got = float64(v)
		case float64:
			got = v
		default:
			t.Errorf("%s written as %q, read as %T", in, out, back.N)
			continue
		}
		if got != want {
			t.Errorf("%s written as %q, read as %v, want %v", in, out, got, want)
		}
	}
}

// An edit sent with a name no goal can have (a path in it, a query) comes
// back as the form with the name's error, not an error page, and the page it
// comes back as is one that exists.
func TestGoalEditWithBadName(t *testing.T) {
	_, h := goalUIServer(t, nil)
	for _, name := range []string{"../x", "a b?edit=1#", "Upper", "a/b", "%2e%2e"} {
		form := url.Values{"edit": {"1"}, "name": {name}, "measure": {"firings"}, "bound": {"at_most"}, "value": {"60"}, "each": {"week"}}
		code, body, _ := postAs(t, h, "/goals", form, "boss@example.com", "same-origin")
		if code != http.StatusOK && code != http.StatusUnprocessableEntity && code != http.StatusBadRequest {
			t.Errorf("name %q: %d, want the form again", name, code)
			continue
		}
		if !strings.Contains(body, "lower-case letters") {
			t.Errorf("name %q: the page says nothing of the name:\n%.400s", name, body)
		}
	}
}

// A goal made in the UI of a name the config file declares for another team
// says so, on its page and in the Goals list: the file's goal is skipped,
// and rename one of them.
func TestGoalUIAndFileOfOneName(t *testing.T) {
	s, path := configServer(t, configFile, nil)
	h := s.Handler()
	if err := s.l.PutGoal(context.Background(), ledger.Goal{Name: "quiet", Measure: "firings", AtMost: "9", EveryTeam: true}, "boss@example.com", true); err != nil {
		t.Fatal(err)
	}
	if _, body := getAs(t, h, "/goals/quiet", "boss@example.com"); strings.Contains(body, "also declares a goal of this name") {
		t.Fatalf("said before the file declares it:\n%s", body)
	}
	writeConfig(t, path, configFile+"goals:\n  - {name: quiet, team: payments, measure: firings, at_most: 5}\n")
	readTwice(t, s)
	if e := s.configShown().ErrText("en"); !strings.Contains(e, "is the UI's, for another team") {
		t.Fatalf("the file's goal wasn't skipped: %q", e)
	}
	code, one := getAs(t, h, "/goals/quiet", "boss@example.com")
	if code != 200 || !strings.Contains(one, "also declares a goal of this name, for another team. It is skipped") {
		t.Errorf("the goal's page: %d\n%s", code, one)
	}
	if _, list := getAs(t, h, "/goals", "boss@example.com"); !strings.Contains(list, "the config file&#39;s goal of this name is skipped") {
		t.Errorf("the list says nothing:\n%s", list)
	}
	for _, l := range []string{"ko", "ja", "es"} {
		r := httptest.NewRequest("GET", "/goals/quiet", nil)
		r.Header.Set("Accept-Language", l)
		r.Header.Set("X-Forwarded-Email", "boss@example.com")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "also declares a goal") {
			t.Errorf("%s: left in English", l)
		}
	}
}
