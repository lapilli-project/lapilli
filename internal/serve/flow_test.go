package serve

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// How a form answers (docs/design/ui.md, "One action first"): a mistake
// comes back as the page with what was typed and the mistake at its field;
// a write that worked says what it kept; a delete asks first, and the
// server checks the box.

// flowServer is a server with a team, a task and a quiet window, and its
// handler.
func flowServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	return s, s.Handler()
}

func mustBody(t *testing.T, code int, body string, want int, what string) {
	t.Helper()
	if code != want {
		t.Fatalf("%s: %d, want %d\n%s", what, code, want, body)
	}
}

func TestTaskFormComesBack(t *testing.T) {
	parallel(t)
	_, h := flowServer(t)
	// A task with no title comes back as the tasks' page, what was typed
	// still in its fields and the mistake at its field.
	code, body, _ := post(t, h, "/tasks", url.Values{"title": {""}, "kind": {"tune"}, "assignee": {"sam"}, "body": {"typed details"}, "due": {"2026-11-20"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "task without a title")
	for _, want := range []string{`aria-invalid="true"`, `aria-describedby="err-title"`, `id="err-title"`, `notice status-bad`, `value="sam"`, `>typed details</textarea>`, `value="2026-11-20"`, `id="add"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the task form that came back lacks %q:\n%s", want, body)
		}
	}
	// A date that isn't one is at its field, with the title that was typed.
	code, body, _ = post(t, h, "/tasks", url.Values{"title": {"keep me"}, "kind": {"tune"}, "due": {"soon"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "task with a bad date")
	if !strings.Contains(body, `aria-describedby="err-due"`) || !strings.Contains(body, `value="keep me"`) {
		t.Errorf("a bad date:\n%s", body)
	}
	// Nothing was kept.
	_, list, _ := get(t, h, "/tasks?status=all")
	if strings.Contains(list, "keep me") {
		t.Errorf("a task that was refused is listed:\n%s", list)
	}

	// One that works lands on its page, saying so.
	code, body, hdr := post(t, h, "/tasks", url.Values{"title": {"tune it"}, "kind": {"tune"}}, "same-origin")
	mustBody(t, code, body, http.StatusSeeOther, "task")
	loc := hdr.Get("Location")
	if !strings.HasPrefix(loc, "/tasks/1?") || !strings.Contains(loc, "saved=task-added") {
		t.Fatalf("a task made lands on %q", loc)
	}
	_, page, _ := get(t, h, loc)
	if !strings.Contains(page, "notice status-ok") || !strings.Contains(page, "Task #1 added.") {
		t.Errorf("the task's page doesn't say it was added:\n%s", page)
	}
	// What says what is nothing else's: a word that isn't one says nothing.
	_, page, _ = get(t, h, "/tasks/1?saved=nonsense")
	if strings.Contains(page, "notice status-ok") {
		t.Errorf("an unknown saved word says something:\n%s", page)
	}

	// Changing it, its title emptied: the task's page, asked to edit.
	code, body, _ = post(t, h, "/tasks", url.Values{"id": {"1"}, "title": {""}, "kind": {"tune"}, "assignee": {"pat"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "task changed to no title")
	for _, want := range []string{`id="edit"`, `aria-describedby="err-title"`, `value="pat"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the edit form that came back lacks %q:\n%s", want, body)
		}
	}
	// Its status stays as it was, the edit form having none.
	post(t, h, "/tasks", url.Values{"id": {"1"}, "only": {"status"}, "status": {"doing"}}, "same-origin")
	code, _, _ = post(t, h, "/tasks", url.Values{"id": {"1"}, "title": {"tune it, now"}, "kind": {"tune"}}, "same-origin")
	if code != http.StatusSeeOther {
		t.Fatalf("an edit: %d", code)
	}
	_, page, _ = get(t, h, "/tasks/1")
	if !strings.Contains(page, "tune it, now") || !strings.Contains(page, `<span class="pill doing`) {
		t.Errorf("an edit of a task in progress changed its status:\n%s", page)
	}
}

func TestTaskPageOneWayForward(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, h := flowServer(t)
	id, err := s.l.PutTask(ctx, ledger.Task{Title: "write the runbook", Kind: "write", Rule: "Errors"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.l.PutTask(ctx, ledger.Task{Title: "a rule for it", Kind: "write", Incident: "INC-1"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	_, page, _ := get(t, h, "/tasks/"+itoa(id))
	for _, want := range []string{`<dl class="props">`, "<dt>Status</dt>", "<dt>Kind</dt>", "<dt>Rule</dt>", "<dt>Made by</dt>", "write a runbook", `<button>Start</button>`, `class="danger-zone"`} {
		if !strings.Contains(page, want) {
			t.Errorf("an open task's page lacks %q:\n%s", want, page)
		}
	}
	// The one forward step is the only filled button above the comments;
	// the status select is gone from the form.
	if strings.Contains(page, "Mark doing") || strings.Contains(page, `name="status"><option`) {
		t.Errorf("the old status buttons or select are still there:\n%s", page)
	}
	// A task of a new rule is not a runbook.
	_, page, _ = get(t, h, "/tasks/"+itoa(id2))
	if !strings.Contains(page, "write a rule") || strings.Contains(page, "write a runbook") {
		t.Errorf("a task to write a rule says it is a runbook:\n%s", page)
	}
	// Each step has its own button.
	for status, want := range map[string]string{"doing": `<button>Done</button>`, "done": `<button>Reopen</button>`, "dropped": `<button>Reopen</button>`} {
		post(t, h, "/tasks", url.Values{"id": {itoa(id)}, "only": {"status"}, "status": {status}}, "same-origin")
		_, page, _ = get(t, h, "/tasks/"+itoa(id))
		if !strings.Contains(page, want) {
			t.Errorf("a task %s has no %s:\n%s", status, want, page)
		}
	}
}

func TestDeleteAsksFirst(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, h := flowServer(t)
	o := s.cfg.Options
	tid, err := s.l.PutTeam(ctx, ledger.Team{Name: "payments", Rules: "^Errors$"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.l.PutTask(ctx, ledger.Task{Title: "t", Kind: "tune", TeamID: tid}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	win, err := s.l.PutWindow(ctx, ledger.Window{Title: "w", Start: now.Add(-5 * 3600e9), End: now.Add(-3 * 3600e9), TeamID: tid}, "ana", o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.PutComment(ctx, ledger.Comment{On: "task", Key: "1", Body: "c"}, "ana"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, path, page string
		gone             func() bool
	}{
		{"task", "/tasks/" + itoa(task) + "/delete", "/tasks/" + itoa(task), func() bool { _, err := s.l.TaskByID(ctx, task); return err != nil }},
		{"window", "/windows/" + itoa(win) + "/delete", "/windows/" + itoa(win), func() bool { _, err := s.l.WindowByID(ctx, win); return err != nil }},
		{"team", "/teams/" + itoa(tid) + "/delete", "/teams?edit=" + itoa(tid), func() bool { _, err := s.teamByID(ctx, tid); return err != nil }},
	} {
		// Without the box ticked, the page comes back at its danger zone,
		// and nothing is deleted.
		code, body, _ := post(t, h, c.path, url.Values{}, "same-origin")
		mustBody(t, code, body, http.StatusBadRequest, c.name+" deleted unasked")
		for _, want := range []string{`class="danger-zone"`, `aria-describedby="err-ack"`, `notice status-bad`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page that came back lacks %q:\n%s", c.name, want, body)
			}
		}
		if c.gone() {
			t.Errorf("%s was deleted without the box ticked", c.name)
		}
		// Its page asks first: what goes with it, the box, the button.
		_, page, _ := get(t, h, c.page)
		for _, want := range []string{`<details class="confirm"`, `class="ack"`, `type="checkbox" name="ack" value="1" required`, `<button class="danger">`} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: the page lacks %q:\n%s", c.name, want, page)
			}
		}
	}
	// What goes with a team is counted from the data.
	_, page, _ := get(t, h, "/teams?edit="+itoa(tid))
	if !strings.Contains(page, "Its quiet window is judged again") || !strings.Contains(page, "rule loses its owner") {
		t.Errorf("a team's danger zone doesn't say what goes with it:\n%s", page)
	}
	_, page, _ = get(t, h, "/tasks/"+itoa(task))
	if !strings.Contains(page, "The task and its comment are deleted.") {
		t.Errorf("a task's danger zone doesn't say what goes with it:\n%s", page)
	}
	for _, c := range []struct {
		path, saved string
		gone        func() bool
	}{
		{"/tasks/" + itoa(task) + "/delete", "task-deleted", func() bool { _, err := s.l.TaskByID(ctx, task); return err != nil }},
		{"/windows/" + itoa(win) + "/delete", "window-deleted", func() bool { _, err := s.l.WindowByID(ctx, win); return err != nil }},
		{"/teams/" + itoa(tid) + "/delete", "team-deleted", func() bool { _, err := s.teamByID(ctx, tid); return err != nil }},
	} {
		code, body, hdr := post(t, h, c.path, url.Values{"ack": {"1"}}, "same-origin")
		mustBody(t, code, body, http.StatusSeeOther, "delete with the box ticked")
		if !strings.Contains(hdr.Get("Location"), "saved="+c.saved) {
			t.Errorf("%s lands on %q", c.path, hdr.Get("Location"))
		}
		if !c.gone() {
			t.Errorf("%s: still there", c.path)
		}
	}
}

func TestWindowFormComesBack(t *testing.T) {
	parallel(t)
	_, h := flowServer(t)
	code, body, _ := post(t, h, "/windows", url.Values{"title": {"deploy"}, "start": {"2026-11-03T10:00"}, "end": {"2026-11-03T09:00"}, "rules": {"^Checkout"}, "every": {""}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a window that ends before it starts")
	for _, want := range []string{`value="deploy"`, `value="^Checkout"`, `aria-describedby="hint-rules"`, `id="err-end"`, `value="2026-11-03T10:00"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the window form that came back lacks %q:\n%s", want, body)
		}
	}
	// An example is under a field, never in it.
	if strings.Contains(body, `placeholder="`) && strings.Contains(body, `placeholder="^Checkout"`) {
		t.Errorf("an example is a placeholder:\n%s", body)
	}
	// A time that isn't one, and a date that isn't: both said.
	code, body, _ = post(t, h, "/windows", url.Values{"title": {"x"}, "start": {"later"}, "end": {"2026-11-03T09:00"}, "until": {"never"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a window with two mistakes")
	if !strings.Contains(body, `id="err-start"`) || !strings.Contains(body, `id="err-until"`) {
		t.Errorf("both mistakes are said at their fields:\n%s", body)
	}
	// One that works says what it did, and asks to be edited on its page.
	code, body, hdr := post(t, h, "/windows", url.Values{"title": {"deploy"}, "start": {"2026-11-03T09:00"}, "end": {"2026-11-03T10:00"}}, "same-origin")
	mustBody(t, code, body, http.StatusSeeOther, "a window")
	_, page, _ := get(t, h, hdr.Get("Location"))
	if !strings.Contains(page, "Quiet window added; its firings are judged again.") {
		t.Errorf("the window's page doesn't say it was added:\n%s", page)
	}
	if !strings.Contains(page, `href="/windows/1?edit=1#edit"`) {
		t.Errorf("the window's page has no Edit:\n%s", page)
	}
	_, page, _ = get(t, h, "/windows/1?edit=1")
	if !strings.Contains(page, `id="edit"`) || !strings.Contains(page, `name="title"`) {
		t.Errorf("the window's edit form:\n%s", page)
	}
	// A change with a mistake comes back on its own page, asked to edit.
	code, body, _ = post(t, h, "/windows", url.Values{"id": {"1"}, "title": {""}, "start": {"2026-11-03T09:00"}, "end": {"2026-11-03T10:00"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a window changed to no title")
	if !strings.Contains(body, `id="edit"`) || !strings.Contains(body, `id="err-title"`) {
		t.Errorf("the edit form that came back:\n%s", body)
	}
	// And a preview that can't be, the same.
	code, body, _ = post(t, h, "/windows", url.Values{"title": {"x"}, "start": {"2026-11-03T10:00"}, "end": {"2026-11-03T09:00"}, "preview": {"1"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a preview that can't be")
}

func TestTeamAndReportAndRoleForms(t *testing.T) {
	parallel(t)
	s, h := flowServer(t)
	ctx := context.Background()
	// A team with a time zone that isn't one: its other fields stay.
	code, body, _ := post(t, h, "/teams", url.Values{"name": {"payments"}, "rules": {"^Errors"}, "tz": {"Mars/Base"}, "note": {"typed note"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a team with a time zone that isn't one")
	for _, want := range []string{`aria-describedby="hint-tz err-tz"`, `value="Mars/Base"`, `value="typed note"`, `value="^Errors"`, `id="add"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the team form that came back lacks %q:\n%s", want, body)
		}
	}
	// An example is a hint under the field, never in an empty one.
	if strings.Contains(body, `placeholder="payments"`) || strings.Contains(body, `placeholder="^Checkout"`) {
		t.Errorf("the team form has a placeholder:\n%s", body)
	}
	code, _, hdr := post(t, h, "/teams", url.Values{"name": {"payments"}, "rules": {"^Errors"}}, "same-origin")
	if code != http.StatusSeeOther || !strings.Contains(hdr.Get("Location"), "saved=team-added") {
		t.Fatalf("a team: %d %v", code, hdr)
	}
	_, page, _ := get(t, h, hdr.Get("Location"))
	if !strings.Contains(page, "Team added.") || !strings.Contains(page, `href="/teams?edit=1#edit"`) {
		t.Errorf("the teams' page:\n%s", page)
	}
	// A team's name taken: at its name; its edit form, the same.
	code, body, _ = post(t, h, "/teams", url.Values{"name": {"PAYMENTS"}, "rules": {"^X"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a team's name taken")
	if !strings.Contains(body, `id="err-name"`) {
		t.Errorf("a name taken is said at the name:\n%s", body)
	}
	code, body, _ = post(t, h, "/teams", url.Values{"id": {"1"}, "name": {"payments"}, "rules": {""}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a team that owns nothing")
	if !strings.Contains(body, `id="edit"`) {
		t.Errorf("the edit form that came back:\n%s", body)
	}

	// A role: the same name twice is at its name; taking it away asks first.
	s.cfg.Admins = []string{"ana@example.com"}
	s.cfg.UserHeader = "X-Forwarded-Email"
	if _, err := s.l.PutGrant(ctx, ledger.Grant{Who: "user:pat"}, "ana"); err != nil {
		t.Fatal(err)
	}
	gs, _ := s.l.Grants(ctx)
	if len(gs) != 1 {
		t.Fatalf("grants %v", gs)
	}
	rh := s.Handler()
	code, body, _ = post(t, rh, "/roles", url.Values{"kind": {"user"}, "name": {"pat"}, "team": {"0"}}, "same-origin")
	if code != http.StatusBadRequest || !strings.Contains(body, `id="err-name"`) || !strings.Contains(body, `value="pat"`) {
		t.Errorf("a role given twice: %d\n%s", code, body)
	}
	code, body, _ = post(t, rh, "/roles/"+itoa(gs[0].ID)+"/delete", url.Values{}, "same-origin")
	if code != http.StatusBadRequest || !strings.Contains(body, `class="danger-zone"`) {
		t.Errorf("a role taken away unasked: %d\n%s", code, body)
	}
	if g, _ := s.l.Grants(ctx); len(g) != 1 {
		t.Errorf("a role was taken away without the box ticked: %v", g)
	}
	code, _, hdr = post(t, rh, "/roles/"+itoa(gs[0].ID)+"/delete", url.Values{"ack": {"1"}}, "same-origin")
	if code != http.StatusSeeOther || !strings.Contains(hdr.Get("Location"), "saved=role-taken") {
		t.Errorf("a role taken away: %d %v", code, hdr)
	}
}

func TestReportPageEditsAndDeletes(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := flowServer(t)
	s.cfg.ReportDests = map[string]string{"ops": "/dev/null"}
	h := s.Handler()
	id, err := s.l.PutScheduled(ctx, ledger.Scheduled{Name: "daily", Schedule: "daily@09:00", Sections: []string{"summary"}, Dests: []string{"ops"}, Enabled: true}, "ana", now)
	if err != nil {
		t.Fatal(err)
	}
	// The list's edit is a link to the report's own page, which has an
	// Edit button in its header and the form at #edit.
	_, page, _ := get(t, h, "/reports")
	if !strings.Contains(page, `href="/reports/`+itoa(id)+`?edit=1#edit"`) {
		t.Errorf("the reports' list doesn't link to the report's edit:\n%s", page)
	}
	if code, _, hdr := get(t, h, "/reports?edit="+itoa(id)); code != http.StatusSeeOther || !strings.Contains(hdr.Get("Location"), "/reports/"+itoa(id)+"?edit=1") {
		t.Errorf("an old edit link: %d %v", code, hdr)
	}
	_, page, _ = get(t, h, "/reports/"+itoa(id)+"?edit=1")
	for _, want := range []string{`id="edit"`, `name="schedule"`, `class="danger-zone"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the report's edit page lacks %q:\n%s", want, page)
		}
	}
	code, body, _ := post(t, h, "/reports/"+itoa(id)+"/delete", url.Values{}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a report deleted unasked")
	if _, err := s.reportByID(ctx, id); err != nil {
		t.Errorf("the report was deleted without the box ticked: %v", err)
	}
	code, body, hdr := post(t, h, "/reports/"+itoa(id)+"/delete", url.Values{"ack": {"1"}}, "same-origin")
	mustBody(t, code, body, http.StatusSeeOther, "a report deleted")
	if !strings.Contains(hdr.Get("Location"), "saved=report-deleted") {
		t.Errorf("lands on %q", hdr.Get("Location"))
	}
}

func TestProposalDropAsksWhy(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := flowServer(t)
	s.cfg.Changes = true
	h := s.Handler()
	pid, err := s.l.Propose(ctx, ledger.Proposal{MadeBy: "ana", Rule: "Errors", Kind: ledger.KindFor, Path: ledger.PathGit, Before: "Errors ()\nfor: 2m\n", After: "Errors ()\nfor: 15m\n"})
	if err != nil {
		t.Skipf("a proposal can't be made here: %v", err)
	}
	path := "/proposals/" + itoa(pid) + "/drop"
	// No reason, no box: the page comes back at its danger zone, saying
	// both, and the proposal is still waiting.
	code, body, _ := post(t, h, path, url.Values{}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a proposal dropped unasked")
	for _, want := range []string{`class="danger-zone"`, `id="err-reason"`, `id="err-ack"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the proposal's page that came back lacks %q:\n%s", want, body)
		}
	}
	if q, _ := s.l.ProposalByID(ctx, pid); q.State != ledger.StateProposed {
		t.Errorf("a proposal dropped unasked is %s", q.State)
	}
	// A reason alone isn't enough, and what was said stays.
	code, body, _ = post(t, h, path, url.Values{"reason": {"no longer wanted"}}, "same-origin")
	mustBody(t, code, body, http.StatusBadRequest, "a proposal dropped with no box")
	if !strings.Contains(body, "no longer wanted") || strings.Contains(body, `id="err-reason"`) {
		t.Errorf("the reason typed is lost, or said missing:\n%s", body)
	}
	code, body, _ = post(t, h, path, url.Values{"reason": {"no longer wanted"}, "ack": {"1"}}, "same-origin")
	mustBody(t, code, body, http.StatusSeeOther, "a proposal dropped")
	if q, _ := s.l.ProposalByID(ctx, pid); q.State != ledger.StateDropped {
		t.Errorf("a proposal dropped is %s", q.State)
	}
}

func TestProposalPageActionsAndComments(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := flowServer(t)
	s.cfg.Changes = true
	h := s.Handler()
	pid, err := s.l.Propose(ctx, ledger.Proposal{MadeBy: "ana", Rule: "Errors", Kind: ledger.KindFor, Path: ledger.PathGit, Before: "Errors ()\nexpr: x\nfor: 2m\n", After: "Errors ()\nexpr: x\nfor: 15m\n"})
	if err != nil {
		t.Skipf("a proposal can't be made here: %v", err)
	}
	_, page, _ := get(t, h, "/proposals/"+itoa(pid))
	// Its actions are together, in the approval; dropping is apart.
	approval := page[strings.Index(page, `id="approval"`):]
	approval = approval[:strings.Index(approval, "</section>")]
	if !strings.Contains(approval, "Make it a task") {
		t.Errorf("the task isn't made in the approval:\n%s", approval)
	}
	if strings.Contains(page[:strings.Index(page, `id="change"`)], "Drop it") {
		t.Errorf("Drop it is still above the change:\n%s", page)
	}
	zone := page[strings.Index(page, `class="danger-zone"`):]
	if !strings.Contains(zone, `name="reason"`) || !strings.Contains(zone, `<button class="danger">Drop it</button>`) {
		t.Errorf("the danger zone:\n%s", zone)
	}
	// No empty group: the header of the diff is the rule's name alone.
	if strings.Contains(page, "Errors ()") {
		t.Errorf("a group header with nothing in it:\n%s", page)
	}
	// Numbers in the margin and tinted lines, and the switches drawn as
	// segmented controls.
	for _, want := range []string{`data-ln="`, `class="seg"`, `class="del"`, `class="ins"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the change lacks %q:\n%s", want, page)
		}
	}
	// A comment on a proposal is kept by the comments' store, and shown.
	code, body, _ := post(t, h, "/comments", url.Values{"on": {"proposal"}, "key": {itoa(pid)}, "body": {"check the window first"}, "back": {"/proposals/" + itoa(pid)}}, "same-origin")
	mustBody(t, code, body, http.StatusSeeOther, "a comment on a proposal")
	_, page, _ = get(t, h, "/proposals/"+itoa(pid))
	if !strings.Contains(page, "check the window first") {
		t.Errorf("the comment isn't on the proposal's page:\n%s", page)
	}
	// The list says the values.
	_, list, _ := get(t, h, "/proposals")
	if !strings.Contains(list, `class="pchange"`) {
		t.Errorf("the list's change column doesn't say the values:\n%s", list)
	}
}

func TestNewRuleFormKeepsWhatWasTyped(t *testing.T) {
	parallel(t)
	_, h := flowServer(t)
	rule := "alert: Hand\nexpr: up == 0\nfor: nonsense"
	code, body, _ := post(t, h, "/proposals", url.Values{"kind": {"add"}, "place": {"nowhere"}, "rule": {rule}, "expectations": {"rule: Hand"}, "reason": {"because"}}, "same-origin")
	if code != http.StatusBadRequest {
		t.Fatalf("a rule added to a place there isn't: %d\n%s", code, body)
	}
	if !regexp.MustCompile(`(?s)<textarea[^>]*name="rule"[^>]*>alert: Hand`).MatchString(body) && !strings.Contains(body, "alert: Hand") {
		t.Errorf("what was typed in the rule's field is lost:\n%s", body)
	}
}

// The pages the forms are changed on, each language and accessibility
// among the checks every page gets.
func init() {
	pagePaths = append(pagePaths, "/tasks/1?edit=1", "/windows/1?edit=1", "/reports/1?edit=1", "/reports/digest?edit=1", "/marked/1?edit=1", "/roles?take=1",
		"/tasks?saved=task-added%3A1")
}
