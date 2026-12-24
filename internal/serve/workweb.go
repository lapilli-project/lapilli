package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"lapilli.dev/internal/ledger"
)

// The pages and API for what people keep: teams, notes on rules, quiet
// windows, tasks and comments.

func (s *Server) workRoutes(mux *http.ServeMux, page func(string, func(*http.Request) (any, error)) http.HandlerFunc) {
	mux.HandleFunc("GET /teams", page("teams", s.teamsPage))
	mux.HandleFunc("GET /windows", page("windows", s.windowsPage))
	mux.HandleFunc("GET /windows/{id}", page("window", s.windowPage))
	mux.HandleFunc("GET /tasks", page("tasks", s.tasksPage))
	mux.HandleFunc("GET /tasks/{id}", page("task", s.taskPage))

	mux.HandleFunc("POST /teams", s.admin(s.postTeam))
	mux.HandleFunc("POST /teams/{id}/delete", s.admin(s.deleteTeam))
	mux.HandleFunc("POST /teams/suggested", s.admin(s.postSuggested))
	mux.HandleFunc("POST /notes", s.teamWrite(s.postNote))
	mux.HandleFunc("POST /windows", s.teamWrite(s.postWindow))
	mux.HandleFunc("POST /windows/{id}/delete", s.teamWrite(s.deleteWindow))
	mux.HandleFunc("POST /tasks", s.teamWrite(s.postTask))
	mux.HandleFunc("POST /tasks/{id}/delete", s.teamWrite(s.deleteTask))
	mux.HandleFunc("POST /comments", s.commentWrite(s.postComment))
	mux.HandleFunc("POST /comments/{id}/delete", s.commentWrite(s.deleteComment))

	mux.HandleFunc("GET /api/v1/teams", s.cached(s.apiTeams))
	mux.HandleFunc("GET /api/v1/teams/{id}", s.cached(s.apiTeam))
	mux.HandleFunc("GET /api/v1/windows/{id}", s.cached(s.apiWindow))
	mux.HandleFunc("GET /api/v1/comments/{id}", s.cached(s.apiComment))
	mux.HandleFunc("POST /api/v1/teams", s.admin(s.apiPutTeam))
	mux.HandleFunc("PUT /api/v1/teams/{id}", s.admin(s.apiPutTeam))
	mux.HandleFunc("DELETE /api/v1/teams/{id}", s.admin(s.apiDelete(func(r *http.Request, id int64) error {
		defer s.poke() // to judge a team's windows again
		return s.l.DeleteTeam(r.Context(), id, s.user(r))
	})))
	mux.HandleFunc("GET /api/v1/notes", s.cached(s.apiNotes))
	mux.HandleFunc("PUT /api/v1/notes", s.teamWrite(s.apiPutNote))
	mux.HandleFunc("GET /api/v1/windows", s.cached(s.apiWindows))
	mux.HandleFunc("POST /api/v1/windows", s.teamWrite(s.apiPutWindow))
	mux.HandleFunc("PUT /api/v1/windows/{id}", s.teamWrite(s.apiPutWindow))
	mux.HandleFunc("DELETE /api/v1/windows/{id}", s.teamWrite(s.apiDelete(func(r *http.Request, id int64) error {
		o, err := s.options(r.Context())
		if err != nil {
			return err
		}
		defer s.poke() // to carry on judging what is left
		return s.l.DeleteWindow(r.Context(), id, s.user(r), o)
	})))
	mux.HandleFunc("GET /api/v1/tasks", s.cached(s.apiTasks))
	mux.HandleFunc("GET /api/v1/tasks/{id}", s.cached(s.apiTask))
	mux.HandleFunc("POST /api/v1/tasks", s.teamWrite(s.apiPutTask))
	mux.HandleFunc("PUT /api/v1/tasks/{id}", s.teamWrite(s.apiPutTask))
	mux.HandleFunc("PATCH /api/v1/tasks/{id}", s.teamWrite(s.apiPatchTask))
	mux.HandleFunc("DELETE /api/v1/tasks/{id}", s.teamWrite(s.apiDelete(func(r *http.Request, id int64) error { return s.l.DeleteTask(r.Context(), id, s.user(r)) })))
	mux.HandleFunc("GET /api/v1/comments", s.cached(s.apiComments))
	mux.HandleFunc("POST /api/v1/comments", s.teamWrite(s.apiPutComment))
	mux.HandleFunc("PUT /api/v1/comments/{id}", s.teamWrite(s.apiPutComment))
	mux.HandleFunc("DELETE /api/v1/comments/{id}", s.teamWrite(s.apiDelete(func(r *http.Request, id int64) error {
		if err := s.commentInScope(r, id, "", ""); err != nil {
			return err
		}
		return s.l.DeleteComment(r.Context(), id, s.user(r))
	})))
}

// The views.

type teamLine struct {
	ledger.Team
	Labels string
	Rules  int    // rules it owns
	Open   int    // its open tasks
	Hours  string // its own hours, "" for the server's
}

type teamsView struct {
	Lines  []teamLine
	Edit   *teamLine
	Server string // the server's hours
	// Suggested are the teams the rules' labels suggest; Made, what making
	// them did, from the query.
	Suggested teamSuggestions
	Made      *teamsMade
	// Declared says some of them --config declares; Alike are the teams a
	// ledger held from before whose names differ only in letter case.
	Declared bool
	Alike    [][]string
	// Draft is the form to add a team, or to change the one asked for, as
	// kept or as typed; Danger is where it is deleted.
	Draft  teamDraft
	Danger dangerView
}

// teamDraft is a team's form: each field as the form takes it.
type teamDraft struct {
	ID                                                           int64
	Name, Rules, Labels, Note, WorkHours, SleepHours, TZ, Shifts string
	// Back is what the form came back with, when it was sent with a
	// mistake.
	Back formBack
}

func (s *Server) teamsPage(r *http.Request) (any, error) {
	ctx := r.Context()
	o, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	open, err := s.l.OpenTasks(ctx)
	if err != nil {
		return nil, err
	}
	opts, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	lg := lang(r)
	sc := o.schedules(opts.Hours)
	v := teamsView{Server: hoursLine(lg, opts.Hours), Suggested: s.suggestTeams(o), Made: teamsMadeOf(r.URL.Query(), o, s.user(r))}
	if v.Alike, err = s.l.LikeNames(ctx); err != nil {
		return nil, err
	}
	for _, t := range o.teams {
		l := teamLine{Team: t, Labels: labelText(t.Labels)}
		if h := sc.team[t.ID]; h != nil {
			l.Hours = hoursLine(lg, h)
		}
		for _, id := range o.rule {
			if id == t.ID {
				l.Rules++
			}
		}
		l.Open = open[t.ID]
		v.Declared = v.Declared || t.Declared
		v.Lines = append(v.Lines, l)
		if r.URL.Query().Get("edit") == strconv.FormatInt(t.ID, 10) {
			v.Edit = &v.Lines[len(v.Lines)-1]
		}
	}
	v.Draft = teamDraft{Back: s.backFor(r, "team")}
	if e := v.Edit; e != nil {
		v.Draft = teamDraft{ID: e.ID, Name: e.Name, Rules: e.Team.Rules, Labels: e.Labels, Note: e.Note, WorkHours: e.WorkHours, SleepHours: e.SleepHours,
			TZ: e.TZ, Shifts: e.Shifts, Back: v.Draft.Back}
		v.Danger = s.teamDanger(r, *e)
	}
	return v, nil
}

// teamDanger is where a team is deleted: what goes with it, counted.
func (s *Server) teamDanger(r *http.Request, t teamLine) dangerView {
	ctx, lg := r.Context(), lang(r)
	d := dangerView{Title: "Delete this team", Action: fmt.Sprintf("/teams/%d/delete", t.ID), Button: "Delete this team",
		Ack: "I want to delete this team and what goes with it", Back: s.backFor(r, "delete")}
	// What it stops or loses: counted as the ledger deletes it.
	var facts []string
	add := func(n int, one, many string) {
		if n > 0 {
			facts = append(facts, plural(lg, n, one, many))
		}
	}
	far := s.now().Add(100 * 365 * 24 * time.Hour)
	if ws, err := s.l.Windows(ctx, time.Unix(0, 0), far); err == nil {
		n := 0
		for _, w := range ws {
			if w.TeamID == t.ID {
				n++
			}
		}
		add(n, "Its quiet window is judged again, and excuses nothing.", "Its %d quiet windows are judged again, and excuse nothing.")
	}
	if ms, err := s.l.MarkedMeeting(ctx, time.Unix(0, 0), far); err == nil {
		n := 0
		for _, m := range ms {
			if m.TeamID == t.ID {
				n++
			}
		}
		add(n, "Its marked window stops marking anything.", "Its %d marked windows stop marking anything.")
	}
	if rs, err := s.l.Scheduleds(ctx); err == nil {
		n := 0
		for _, x := range rs {
			if x.TeamID == t.ID {
				n++
			}
		}
		add(n, "Its report is not sent any more.", "Its %d reports are not sent any more.")
	}
	if gs, err := s.l.Grants(ctx); err == nil {
		n := 0
		for _, g := range gs {
			if g.TeamID == t.ID {
				n++
			}
		}
		add(n, "Its editor loses the role.", "Its %d editors lose the role.")
	}
	if as, err := s.l.ServiceAccounts(ctx); err == nil {
		n := 0
		for _, a := range as {
			if a.TeamID == t.ID {
				n++
			}
		}
		add(n, "Its service account is removed, with its tokens.", "Its %d service accounts are removed, with their tokens.")
	}
	add(t.Rules, "Its rule loses its owner.", "Its %d rules lose their owner.")
	if len(facts) == 0 {
		facts = append(facts, tr(lg, "Nothing else goes with it."))
	}
	d.Facts = facts
	return d
}

// teamFail is the page a team's form comes back as: the list's, asked for
// the one to change, or the form to add one.
func (s *Server) teamFail(id int64) formPage {
	fp := formPage{name: "teams", view: s.teamsPage, path: "/teams", form: "team", anchor: "#add", labels: teamLabels, rules: teamFieldRules}
	if id != 0 {
		fp.path, fp.anchor = fmt.Sprintf("/teams?edit=%d", id), "#edit"
	}
	return fp
}

var teamLabels = map[string]string{"name": "Name", "rules": "Rules whose names match", "labels": "Or whose labels have", "note": "Note",
	"work_hours": "Working hours", "sleep_hours": "Hours asleep", "tz": "Time zone", "shifts": "Shifts", "ack": "Confirm"}

var teamFieldRules = []fieldRule{{"a team's name", "name"}, {"there is a team called", "name"}, {"owns rules by a name pattern", "rules"}, {"rule pattern", "rules"},
	{"labels", "labels"}, {"label", "labels"}, {"time zone", "tz"}, {"working hours", "work_hours"}, {"hours asleep", "sleep_hours"}, {"shifts", "shifts"},
	{"the ledger keeps", "name"}}

// teamPick is the teams a form lets the reader pick: every team, and
// everyone, for an editor; their own, for a team's editor.
type teamPick struct {
	Teams    []ledger.Team
	Everyone bool
}

func (s *Server) teamPick(r *http.Request, o *owners) teamPick {
	if s.role(r) >= editor {
		return teamPick{o.teams, true}
	}
	var p teamPick
	edits := s.editsTeams(r)
	for _, t := range o.teams {
		if slices.Contains(edits, t.ID) {
			p.Teams = append(p.Teams, t)
		}
	}
	return p
}

type windowsView struct {
	Lines []windowLine
	Now   time.Time
	// TeamOf names each window's team.
	TeamOf map[int64]string
	Pick   teamPick
	// Draft is the form to add one, as typed when Preview shows what it
	// would do.
	Draft   windowDraft
	Preview *windowPreview
}

func (s *Server) windowsPage(r *http.Request) (any, error) {
	now := s.now()
	ws, err := s.l.Windows(r.Context(), now.Add(-4*7*24*time.Hour), now.Add(366*24*time.Hour))
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(ws)-1; i < j; i, j = i+1, j-1 {
		ws[i], ws[j] = ws[j], ws[i]
	}
	o, err := s.owners(r.Context())
	if err != nil {
		return nil, err
	}
	// The team picked in the bar: its own windows, and everyone's.
	if _, team := s.teamFilter(o, r.URL.Query().Get("team")); team != nil {
		ws = slices.DeleteFunc(ws, func(w ledger.Window) bool { return w.TeamID != team.ID && w.TeamID != 0 })
	}
	pick := s.teamPick(r, o)
	lines := make([]windowLine, len(ws))
	for i, w := range ws {
		lines[i] = windowLine{Window: w, When: windowWhenOf(lang(r), w, s.cfg.Loc, now)}
	}
	return windowsView{Lines: lines, Now: now, TeamOf: teamNames(o), Pick: pick, Draft: s.windowDraftFor(r, o, pick)}, nil
}

// windowDraftFor is the form to add a quiet window, filled in from the
// query where a page sends one for a rule: for_rule, its team for_team
// (a name), and for_label (name=value, as many as its labels), so that
// nobody types a rule's name as a pattern. Only what the reader may pick,
// and what the form takes, is put in.
func (s *Server) windowDraftFor(r *http.Request, o *owners, pick teamPick) windowDraft {
	d := windowDraft{Pick: pick, Back: s.backFor(r, "window")}
	q := r.URL.Query()
	if rule := q.Get("for_rule"); rule != "" && utf8.ValidString(rule) {
		if pat := "^" + regexp.QuoteMeta(rule) + "$"; len(pat) <= 200 {
			d.Rules = pat
		}
	}
	if name := q.Get("for_team"); name != "" {
		for _, t := range pick.Teams {
			if t.Name == name {
				d.Team = t.ID
			}
		}
	}
	var ls []string
	for _, kv := range q["for_label"] {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" && v != "" && !strings.ContainsAny(kv, " ,\t\n") && len(ls) < 5 {
			ls = append(ls, kv)
		}
	}
	d.Labels = strings.Join(ls, " ")
	return d
}

// teamNames are the teams' names by id.
func teamNames(o *owners) map[int64]string {
	m := map[int64]string{}
	for _, t := range o.teams {
		m[t.ID] = t.Name
	}
	return m
}

type excusedLine struct {
	firingLine
	Team string
}

type windowView struct {
	ledger.Window
	Labels    string
	UntilText string
	// Excused are the firings it excused, each with its rule's team, as
	// the pages work owners out.
	Excused  []excusedLine
	TeamName string
	Pick     teamPick
	// When is its schedule in words, and whether it is quiet now; Summary,
	// what it excused, counted; ExcusedMore, that the list was cut.
	When    windowWhen
	Summary excusedSummary
	// ExcusedRest are the firings it excused past the first excusedShown,
	// which the page folds away.
	ExcusedRest []excusedLine
	// Draft is the form to change it: as it is kept, or as typed when
	// Preview shows what it would do.
	Draft   windowDraft
	Preview *windowPreview
	// Edit says the form to change it replaces the top of the page; Danger
	// is where it is deleted.
	Edit   bool
	Danger dangerView
}

func (s *Server) windowPage(r *http.Request) (any, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, ledger.ErrNotFound
	}
	return s.windowViewOf(r, id)
}

// windowViewOf is a quiet window's page.
func (s *Server) windowViewOf(r *http.Request, id int64) (windowView, error) {
	w, err := s.l.WindowByID(r.Context(), id)
	if err != nil {
		return windowView{}, err
	}
	o, err := s.owners(r.Context())
	if err != nil {
		return windowView{}, err
	}
	v := windowView{Window: w, Labels: labelText(w.Labels), TeamName: o.byID[w.TeamID].Name, Pick: s.teamPick(r, o)}
	if !w.Until.IsZero() {
		v.UntilText = w.Until.In(s.cfg.Loc).Format("2006-01-02")
	}
	v.Draft = draftOf(w, s.cfg.Loc, v.Pick)
	v.Draft.Back = s.backFor(r, "window")
	v.Edit = r.URL.Query().Get("edit") == "1"
	v.When = windowWhenOf(lang(r), w, s.cfg.Loc, s.now())
	// Those it excused, the latest first: of a repeating window, over each
	// repeat so far.
	fs, err := s.l.Firings(r.Context(), ledger.FiringQuery{From: w.Start, To: w.Through(s.now()).Add(time.Second), Excused: true, Limit: 500})
	if err != nil {
		return windowView{}, err
	}
	for _, f := range fs {
		if w.Excuses(f.Firing) { // and not only another window overlapping it
			v.Excused = append(v.Excused, excusedLine{s.firingLine(f), o.teamOf(f.Rule)})
		}
	}
	lg := lang(r)
	v.Summary = excusedSummaryOf(v.Excused, len(fs) >= 500)
	if len(v.Excused) > excusedShown {
		v.Excused, v.ExcusedRest = v.Excused[:excusedShown], v.Excused[excusedShown:]
	}
	v.Danger = dangerView{Title: "Delete this quiet window", Action: s.pageContext(r).Link(fmt.Sprintf("/windows/%d/delete", id)), Button: "Delete this quiet window",
		Ack: "I want to delete this quiet window", Back: s.backFor(r, "delete"), Facts: []string{windowFact(lg, v.Summary.Firings)}}
	return v, nil
}

// windowFact is what goes with a quiet window that is deleted: the
// firings it excused are judged again.
func windowFact(lg string, excused int) string {
	if excused == 0 {
		return tr(lg, "The window is deleted. It has excused no firing.")
	}
	return plural(lg, excused, "The window is deleted, and the firing it excused is judged again.", "The window is deleted, and the %d firings it excused are judged again.")
}

// excusedShown is how many of the firings a window excused its page lists
// at once.
const excusedShown = 15

// excusedSummary counts the firings a quiet window excused: how many,
// from how many rules, how many of them caught an incident, and the latest.
type excusedSummary struct {
	Firings, Rules, Caught int
	Latest                 time.Time
	// Cut says the list was cut at the most read, so there may be more.
	Cut bool
}

func excusedSummaryOf(lines []excusedLine, cut bool) excusedSummary {
	rules := map[string]bool{}
	x := excusedSummary{Firings: len(lines), Cut: cut}
	for _, l := range lines {
		rules[l.Rule] = true
		if l.White {
			x.Caught++
		}
		if l.Start.After(x.Latest) {
			x.Latest = l.Start
		}
	}
	x.Rules = len(rules)
	return x
}

type taskLine struct {
	ledger.Task
	Team    string
	DueText string // the day it is due, in the UI's zone
	Overdue bool
}

// taskForm is the form to make or change a task.
type taskForm struct {
	// Action is where it is sent: /tasks, with the page context, which the
	// task's page it goes to after keeps.
	Action   string
	Task     ledger.Task
	Due      string
	Teams    []ledger.Team
	Everyone bool // a task of no team may be picked
	Kinds    []string
	// People are the names offered beside the assignee, which may still be
	// any text.
	People []string
	// Back is what the form came back with, when it was sent with a
	// mistake.
	Back formBack
}

func (s *Server) taskForm(t ledger.Task, pick teamPick, people []string) taskForm {
	f := taskForm{Task: t, Teams: pick.Teams, Everyone: pick.Everyone, Kinds: ledger.Kinds, People: people}
	if !t.Due.IsZero() {
		f.Due = t.Due.In(s.cfg.Loc).Format("2006-01-02")
	}
	return f
}

type tasksView struct {
	Team  teamFilter
	Lines []taskLine
	Form  taskForm // to make one
	// Pick is the status facet, counted (docs/design/ui.md); Total, how
	// many tasks the team has, all of them.
	Pick  pickView
	Total int
	// Links pick the list down to the reader's tasks and put it in order of
	// due date.
	Links taskLinks
}

// taskFacets are the tasks list's facet: its status, the open ones (open
// and being done) unless asked; an older link's all, done or dropped as
// it was, and any other, doing among them, the open ones, as it was.
var taskFacets = []pickFacet{{param: "status", name: "Status", values: []string{"open", "done", "dropped"}, labels: []string{"open", "done", "dropped"},
	def: []string{"open"}, aliases: map[string][]string{"": {"open"}}, instant: true}}

func (s *Server) taskLines(o *owners, ts []ledger.Task) []taskLine {
	var out []taskLine
	today := s.l.Midnight(s.l.Day(s.now()))
	for _, t := range ts {
		l := taskLine{Task: t, Team: o.byID[t.TeamID].Name, Overdue: !t.Due.IsZero() && t.Due.Before(today) && (t.Status == "open" || t.Status == "doing")}
		if !t.Due.IsZero() {
			l.DueText = t.Due.In(s.cfg.Loc).Format("2006-01-02")
		}
		out = append(out, l)
	}
	return out
}

func (s *Server) tasksPage(r *http.Request) (any, error) {
	ctx := r.Context()
	o, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	var v tasksView
	tq := ledger.TaskQuery{Limit: 300}
	p := picksOf(q, taskFacets)
	for _, st := range p["status"] {
		if st == "open" {
			tq.Status = append(tq.Status, "open", "doing")
		} else if !slices.Contains(tq.Status, st) {
			tq.Status = append(tq.Status, st)
		}
	}
	var team *ledger.Team
	v.Team, team = s.teamFilter(o, q.Get("team"))
	if team != nil {
		tq.TeamID = team.ID
	}
	// Each status counted for the team, all of them, in one read.
	n, err := s.l.TasksByStatus(ctx, tq.TeamID)
	if err != nil {
		return nil, err
	}
	counts := map[string]map[string]int{"status": {"open": n["open"] + n["doing"], "doing": n["doing"], "done": n["done"], "dropped": n["dropped"]}}
	for _, x := range n {
		v.Total += x
	}
	v.Pick = facetView("/tasks", s.pageContext(r), taskFacets, p, counts)
	v.Links = s.taskLinksOf(r)
	// Mine and by due date are asked of the ledger, before its limit: the
	// reader's tasks are the 300 of theirs, not those among the 300 changed
	// last.
	if v.Links.Mine {
		user := s.user(r)
		tq.Assignees = []string{user}
		if local, _, ok := strings.Cut(user, "@"); ok {
			tq.Assignees = append(tq.Assignees, local)
		}
	}
	tq.ByDue = v.Links.Due
	ts, err := s.l.Tasks(ctx, tq)
	if err != nil {
		return nil, err
	}
	v.Lines = s.taskLines(o, ts)
	if v.Links.Mine {
		user := s.user(r)
		v.Lines = slices.DeleteFunc(v.Lines, func(t taskLine) bool { return !isMine(t.Assignee, user) })
	}
	if v.Links.Due {
		tasksOrder(v.Lines)
	}
	nt := ledger.Task{Rule: q.Get("rule"), Incident: q.Get("incident"), Kind: q.Get("kind"), Title: q.Get("title")}
	// A rule's page names its team to put in the form, for_team: not the
	// team the page is shown for (team), which is the reader's and which
	// the form leaves as it is.
	switch ft, ok := o.team(q.Get("for_team")); {
	case ok:
		nt.TeamID = ft.ID
	case nt.Rule != "":
		nt.TeamID = o.rule[nt.Rule] // its own team's, or none, whatever team is looked at
	case team != nil:
		nt.TeamID = team.ID
	}
	v.Form = s.taskForm(nt, s.teamPick(r, o), s.knownPeople(ctx))
	v.Form.Action = s.pageContext(r).Link("/tasks")
	v.Form.Back = s.backFor(r, "task")
	return v, nil
}

type taskView struct {
	taskLine
	Form     taskForm
	Comments commentsView
	// Edit says the form to change it replaces the top of the page; Next
	// is the one step forward it offers; Danger, where it is dropped or
	// deleted.
	Edit   bool
	Next   taskStep
	Danger dangerView
	// Proposal is the proposal it was made from, with its pull request's
	// link: the task's own link is its tracker's.
	Proposal      *ledger.Proposal
	ProposalBadge stateBadge
}

func (s *Server) taskPage(r *http.Request) (any, error) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, ledger.ErrNotFound
	}
	t, err := s.l.TaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	o, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	v := taskView{taskLine: s.taskLines(o, []ledger.Task{t})[0], Form: s.taskForm(t, s.teamPick(r, o), s.knownPeople(ctx)), Edit: r.URL.Query().Get("edit") == "1"}
	v.Form.Action = s.pageContext(r).Link("/tasks")
	v.Form.Back = s.backFor(r, "task")
	v.Next = nextStep(t.Status)
	if p, err := s.l.ProposalOfTask(ctx, id); err == nil {
		v.Proposal, v.ProposalBadge = &p, badgeWith(p.State, s.noRecipe() && forRecipe(p))
	} else if !errors.Is(err, ledger.ErrNotFound) {
		return nil, err
	}
	if v.Comments, err = s.commentsView(r, "task", fmt.Sprint(id)); err != nil {
		return nil, err
	}
	lg := lang(r)
	v.Danger = dangerView{Title: "Delete this task", Action: s.pageContext(r).Link(fmt.Sprintf("/tasks/%d/delete", id)), Button: "Delete this task",
		Ack: "I want to delete this task and its comments", Back: s.backFor(r, "delete"), Facts: []string{taskFact(lg, len(v.Comments.List))}}
	return v, nil
}

// taskStep is the one step forward a task offers: the status it goes to,
// and what the button says.
type taskStep struct{ Status, Label string }

func nextStep(status string) taskStep {
	switch status {
	case "open":
		return taskStep{"doing", "Start"}
	case "doing":
		return taskStep{"done", "Done"}
	}
	return taskStep{"open", "Reopen"}
}

// taskFact is what goes with a task that is deleted.
func taskFact(lg string, comments int) string {
	if comments == 0 {
		return tr(lg, "The task is deleted. It has no comments.")
	}
	return plural(lg, comments, "The task and its comment are deleted.", "The task and its %d comments are deleted.")
}

// commentsView is what was said about something, and a form to say more.
type commentsView struct {
	On, Key, Back string
	List          []ledger.Comment
	Me            string
	ReadOnly      bool
	Loc           *time.Location
	// Saved is what a comment written says, once it lands here.
	Saved string
}

// Count is how many comments there are.
func (v commentsView) Count() int { return len(v.List) }

// commentsShown is how many comments are in view, the latest: the older
// are folded behind a line that counts them, so that a thread of a
// hundred is a page, not a day's reading.
const commentsShown = 20

// Older are the comments before the latest commentsShown, oldest first;
// Latest, the rest, in the same order.
func (v commentsView) Older() []ledger.Comment {
	return v.List[:max(len(v.List)-commentsShown, 0)]
}

func (v commentsView) Latest() []ledger.Comment {
	return v.List[max(len(v.List)-commentsShown, 0):]
}

// commentItem is a comment with the thread it is in, for its template.
type commentItem struct {
	V commentsView
	C ledger.Comment
}

// Item is c, in this thread.
func (v commentsView) Item(c ledger.Comment) commentItem { return commentItem{v, c} }

func (s *Server) commentsView(r *http.Request, on, key string) (commentsView, error) {
	cs, err := s.l.Comments(r.Context(), on, key)
	ro := s.role(r) < editor
	// A team's editor comments on what is their team's.
	if teams := s.editsTeams(r); ro && len(teams) > 0 {
		ro = s.commentInScope(r.WithContext(ledger.WithTeams(r.Context(), teams)), 0, on, key) != nil
	}
	// An approver comments on the proposals they may approve.
	if ro && on == "proposal" {
		ro = !s.approverComments(r, on, key)
	}
	return commentsView{On: on, Key: key, Back: unsaid(r.URL), List: cs, Me: s.user(r), ReadOnly: ro, Loc: s.cfg.Loc, Saved: savedComment(lang(r), r.URL.Query())}, err
}

// The forms.

func formInt(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.PostFormValue(name), 10, 64)
	return n
}

// written answers a form: back where it came from, or to the error.
func (s *Server) written(w http.ResponseWriter, r *http.Request, err error, to string) {
	if err != nil {
		s.oops(w, r, err)
		return
	}
	back(w, r, safeBack(to, "/"))
}

// wroteComment answers a comment form: back to the page, at its comments,
// saying what was done; or to the error.
func (s *Server) wroteComment(w http.ResponseWriter, r *http.Request, err error, saved string) {
	if err != nil {
		s.oops(w, r, err)
		return
	}
	to, _, _ := strings.Cut(r.PostFormValue("back"), "#")
	s.wrote(w, r, to+"#comments", saved, 0)
}

func (s *Server) postTeam(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	id := formInt(r, "id")
	fp := s.teamFail(id)
	var errs []fieldErr
	labels, err := parseLabels(r.PostFormValue("labels"))
	if err != nil {
		errs = append(errs, fieldErr{"labels", err})
	} else if err := s.checkShifts(r.PostFormValue("shifts")); err != nil {
		errs = append(errs, fieldErr{"shifts", err})
	}
	if len(errs) > 0 {
		s.formFail(w, r, fp, errs...)
		return
	}
	tid, err := s.l.PutTeam(r.Context(), ledger.Team{ID: id, Name: r.PostFormValue("name"),
		Rules: strings.TrimSpace(r.PostFormValue("rules")), Labels: labels, Note: strings.TrimSpace(r.PostFormValue("note")),
		WorkHours: r.PostFormValue("work_hours"), SleepHours: r.PostFormValue("sleep_hours"), TZ: r.PostFormValue("tz"),
		Shifts: r.PostFormValue("shifts")}, s.user(r))
	s.poke() // who owns a rule may have changed: a team's windows are judged again
	if err != nil {
		s.formFail(w, r, fp, fieldErr{Err: err})
		return
	}
	_ = tid
	saved := "team-added"
	if id != 0 {
		saved = "team"
	}
	s.wrote(w, r, "/teams", saved, 0)
}

func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		fp := s.teamFail(id)
		fp.form, fp.anchor = "delete", "#danger"
		s.formFail(w, r, fp, errNotAcked)
		return
	}
	err := s.l.DeleteTeam(r.Context(), id, s.user(r))
	s.poke()
	if err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/teams", "team-deleted", 0)
}

func (s *Server) postNote(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	rule := r.PostFormValue("rule")
	n := ledger.Note{Rule: rule, TeamID: formInt(r, "team"), Status: r.PostFormValue("status"),
		Runbook: strings.TrimSpace(r.PostFormValue("runbook")), Note: strings.TrimSpace(r.PostFormValue("note"))}
	err := s.ruleInScope(r, rule)
	if err == nil {
		err = s.l.PutNote(r.Context(), n, s.user(r))
		s.poke() // who owns a rule may have changed: a team's windows are judged again
	}
	s.written(w, r, err, "/rules/"+url.PathEscape(rule))
}

// windowFail is the page a quiet window's form comes back as: the list's,
// for one to add, the window's own, asked to edit, for one to change.
func (s *Server) windowFail(id int64) formPage {
	fp := formPage{name: "windows", view: s.windowsPage, path: "/windows", form: "window", anchor: "#add", labels: windowLabels, rules: windowRules}
	if id != 0 {
		fp.name, fp.view, fp.path, fp.anchor = "window", s.windowPage, fmt.Sprintf("/windows/%d?edit=1", id), "#edit"
		fp.pathID = strconv.FormatInt(id, 10)
	}
	return fp
}

var windowLabels = map[string]string{"title": "Title", "start": "Start", "end": "End", "every": "Repeats", "on": "On (every month: 15, last, first sat; by cron: 0 2 * * 6)",
	"until": "Until (when it repeats; for good when empty)", "team": "Team", "rules": "Rules whose names match (all when empty)",
	"labels": "Firings whose labels have (all when empty)", "ack": "Confirm"}

var windowRules = []fieldRule{{"needs a title", "title"}, {"title is one line", "title"}, {"a title is", "title"}, {"needs a start", "end"}, {"lasts 31 days", "end"},
	{"repeats every day", "every"}, {"shorter than how often", "end"}, {"repeats until", "until"}, {"schedule is 100", "on"}, {"29th to the 31st", "on"},
	{"cron fields", "on"}, {"starts at a time its schedule", "start"}, {"no such team", "team"}, {"team's editors keep", "team"}, {"labels ", "labels"}, {"label", "labels"}}

func (s *Server) postWindow(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	id := formInt(r, "id")
	fp := s.windowFail(id)
	var errs []fieldErr
	start, err := s.parseTime(r.PostFormValue("start"))
	if err != nil {
		errs = append(errs, fieldErr{"start", err})
	}
	end, err := s.parseTime(r.PostFormValue("end"))
	if err != nil {
		errs = append(errs, fieldErr{"end", err})
	}
	labels, err := parseLabels(r.PostFormValue("labels"))
	if err != nil {
		errs = append(errs, fieldErr{"labels", err})
	}
	var until time.Time
	if v := r.PostFormValue("until"); v != "" {
		day, err := dateDay(v)
		if err != nil {
			errs = append(errs, fieldBad("until", "until %q: want a date like 2026-12-31", v))
		} else {
			until = s.l.Midnight(day)
		}
	}
	if len(errs) > 0 {
		s.formFail(w, r, fp, errs...)
		return
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	x := ledger.Window{ID: id, Title: r.PostFormValue("title"), Start: start, End: end,
		Every: r.PostFormValue("every"), On: r.PostFormValue("on"), Until: until, TeamID: formInt(r, "team"),
		Rules: strings.TrimSpace(r.PostFormValue("rules")), Labels: labels}
	if r.PostFormValue("preview") == "1" {
		// What it would do, shown with the form as typed: nothing written.
		s.previewWindow(w, r, x, fp)
		return
	}
	id2, err := s.l.PutWindow(r.Context(), x, s.user(r), o)
	s.poke() // to carry on judging what is left
	if err != nil {
		s.formFail(w, r, fp, fieldErr{Err: err})
		return
	}
	saved := "window-added"
	if id != 0 {
		saved = "window"
	}
	s.wrote(w, r, fmt.Sprintf("/windows/%d", id2), saved, 0)
}

func (s *Server) deleteWindow(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		s.formFail(w, r, s.windowFail(id).deleting(), errNotAcked)
		return
	}
	o, err := s.options(r.Context())
	if err == nil {
		err = s.l.DeleteWindow(r.Context(), id, s.user(r), o)
		s.poke()
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/windows", "window-deleted", 0)
}

// taskFail is the page a task's form comes back as: the tasks' for one
// to add, the task's own, asked to edit, for one to change.
func (s *Server) taskFail(id int64) formPage {
	fp := formPage{name: "tasks", view: s.tasksPage, path: "/tasks", form: "task", anchor: "#add", labels: taskLabels, rules: taskRules,
		order: []string{"title", "kind", "rule", "incident", "team", "assignee", "due", "link", "body", "ack"}}
	if id != 0 {
		fp.name, fp.view, fp.path, fp.anchor = "task", s.taskPage, fmt.Sprintf("/tasks/%d?edit=1", id), "#edit"
		fp.pathID = strconv.FormatInt(id, 10)
	}
	return fp
}

var taskLabels = map[string]string{"title": "Title", "kind": "Kind", "rule": "Rule", "incident": "Incident", "team": "Team", "assignee": "Assignee",
	"due": "Due", "link": "Issue in a tracker", "body": "Details", "ack": "Confirm"}

var taskRules = []fieldRule{{"a task needs a title", "title"}, {"a title is", "title"}, {"kind ", "kind"}, {"an assignee", "assignee"}, {"a task's link", "link"},
	{"a link has no user", "link"}, {"no such team", "team"}, {"a task's text", "body"}, {"a rule's name", "rule"}, {"an incident's id", "incident"}}

func (s *Server) postTask(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	t := ledger.Task{ID: formInt(r, "id"), Title: strings.TrimSpace(r.PostFormValue("title")), Kind: r.PostFormValue("kind"), Rule: strings.TrimSpace(r.PostFormValue("rule")),
		Incident: strings.TrimSpace(r.PostFormValue("incident")), TeamID: formInt(r, "team"), Assignee: strings.TrimSpace(r.PostFormValue("assignee")),
		Status: r.PostFormValue("status"), Body: strings.TrimSpace(r.PostFormValue("body")), Link: strings.TrimSpace(r.PostFormValue("link"))}
	fp := s.taskFail(t.ID)
	if v := r.PostFormValue("due"); v != "" {
		day, err := dateDay(v)
		if err != nil {
			// The mistakes of the rest are told with it, all at once.
			errs := []fieldErr{fieldBad("due", "due %q: want a date like 2026-11-20", v)}
			if t.ID == 0 || r.PostFormValue("only") == "" {
				errs = append(errs, fieldErrsOf(ledger.CheckTask(t))...)
			}
			s.formFail(w, r, fp, errs...)
			return
		}
		t.Due = s.l.Midnight(day)
	}
	// A task made from a suggestion's button isn't made twice: where one is
	// open for what it is about, the reader is shown that.
	if t.ID == 0 && r.PostFormValue("suggested") == "1" {
		x, ok, err := s.openTaskFor(r.Context(), t.Rule, t.Incident, t.Kind)
		if err != nil {
			s.oops(w, r, err)
			return
		}
		if ok {
			to := r.PostFormValue("back")
			if to == "" {
				to = urlContext(r.URL.Query()).Link("/tasks")
			}
			s.wrote(w, r, to, "task-exists", x.ID)
			return
		}
	}
	// A new task about a rule is its team's, unless one is named.
	if t.ID == 0 && t.TeamID == 0 && t.Rule != "" {
		o, err := s.owners(r.Context())
		if err != nil {
			s.oops(w, r, err)
			return
		}
		t.TeamID = o.rule[t.Rule]
	}
	// The form that changes a task has no status: it stays as it is.
	if t.ID != 0 && t.Status == "" && r.PostFormValue("only") == "" {
		was, err := s.l.TaskByID(r.Context(), t.ID)
		if err != nil {
			s.oops(w, r, err)
			return
		}
		t.Status = was.Status
	}
	var id int64
	var err error
	only := r.PostFormValue("only") == "status" && t.ID != 0
	if only {
		// A status change alone keeps the rest as it is when written.
		patch, _ := json.Marshal(map[string]string{"status": t.Status})
		id, err = s.l.PatchTask(r.Context(), t.ID, patch, s.user(r))
	} else {
		id, err = s.l.PutTask(r.Context(), t, s.user(r))
	}
	if err != nil {
		s.formFail(w, r, fp, fieldErrsOf(err)...)
		return
	}
	saved := "task-added"
	if t.ID != 0 {
		saved = "task"
	}
	to := r.PostFormValue("back")
	if to == "" {
		// The task's page, with the team and period of the page the form
		// was on, which its target's URL has.
		s.wrote(w, r, urlContext(r.URL.Query()).Link(fmt.Sprintf("/tasks/%d", id)), saved, id)
		return
	}
	s.wrote(w, r, to, saved, id)
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		s.formFail(w, r, s.taskFail(id).deleting(), errNotAcked)
		return
	}
	if err := s.l.DeleteTask(r.Context(), id, s.user(r)); err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, urlContext(r.URL.Query()).Link("/tasks"), "task-deleted", id)
}

func (s *Server) postComment(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	c := ledger.Comment{ID: formInt(r, "id"), On: r.PostFormValue("on"), Key: r.PostFormValue("key"), Body: r.PostFormValue("body")}
	err := s.commentInScope(r, c.ID, c.On, c.Key)
	if err == nil {
		_, err = s.l.PutComment(r.Context(), c, s.user(r))
	}
	saved := "comment"
	if c.ID != 0 {
		saved = "comment-saved"
	}
	s.wroteComment(w, r, err, saved)
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := s.commentInScope(r, id, "", "")
	if err == nil {
		err = s.l.DeleteComment(r.Context(), id, s.user(r))
	}
	s.wroteComment(w, r, err, "comment-deleted")
}

// The API.

func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return bad("want JSON: %v", err)
	}
	return nil
}

// pathID is the ID in the path; 0, which is no row, when it isn't one.
func pathID(r *http.Request) int64 {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}

// putID is the ID a PUT changes: ErrNotFound for none, as PUT doesn't
// make one.
func putID(r *http.Request) (int64, error) {
	if id := pathID(r); id > 0 {
		return id, nil
	}
	return 0, ledger.ErrNotFound
}

// answer writes what was made or changed: 201 with where it is, for a POST.
func answer(w http.ResponseWriter, r *http.Request, where string, v any) {
	code := http.StatusOK
	if r.Method == http.MethodPost {
		w.Header().Set("Location", where)
		code = http.StatusCreated
	}
	writeJSONAs(w, code, v)
}

func (s *Server) apiDelete(del func(*http.Request, int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := del(r, pathID(r)); err != nil {
			s.oops(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func orNoneOf[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func (s *Server) apiTeams(w http.ResponseWriter, r *http.Request) {
	ts, err := s.l.Teams(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, orNoneOf(ts))
}

func (s *Server) apiTeam(w http.ResponseWriter, r *http.Request) {
	t, err := s.teamByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, t)
}

// teamByID is the team with this ID, as the ledger keeps it.
func (s *Server) teamByID(ctx context.Context, id int64) (ledger.Team, error) {
	ts, err := s.l.Teams(ctx)
	if err != nil {
		return ledger.Team{}, err
	}
	for _, t := range ts {
		if t.ID == id {
			return t, nil
		}
	}
	return ledger.Team{}, ledger.ErrNotFound
}

func (s *Server) apiWindow(w http.ResponseWriter, r *http.Request) {
	x, err := s.l.WindowByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, windowBeside(x))
}

func (s *Server) apiComment(w http.ResponseWriter, r *http.Request) {
	c, err := s.l.CommentByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) apiPutTeam(w http.ResponseWriter, r *http.Request) {
	var t ledger.Team
	if err := readJSON(r, &t); err != nil {
		s.oops(w, r, err)
		return
	}
	t.ID = 0
	if r.Method == http.MethodPut {
		var err error
		if t.ID, err = putID(r); err != nil {
			s.oops(w, r, err)
			return
		}
	}
	if err := s.checkShifts(t.Shifts); err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PutTeam(r.Context(), t, s.user(r))
	s.poke()
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// The team as kept, as a quiet window's or a task's write answers:
	// its name trimmed, when and by whom.
	if t, err = s.teamByID(r.Context(), id); err != nil {
		s.oops(w, r, err)
		return
	}
	answer(w, r, fmt.Sprintf("/api/v1/teams/%d", id), t)
}

func (s *Server) apiNotes(w http.ResponseWriter, r *http.Request) {
	ns, err := s.l.Notes(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, ns)
}

func (s *Server) apiPutNote(w http.ResponseWriter, r *http.Request) {
	var n ledger.Note
	if err := readJSON(r, &n); err != nil {
		s.oops(w, r, err)
		return
	}
	if err := s.ruleInScope(r, n.Rule); err != nil {
		s.oops(w, r, err)
		return
	}
	err := s.l.PutNote(r.Context(), n, s.user(r))
	s.poke()
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, n)
}

// takeRepeatOn reads a window's repeat day as the API takes it: repeat_on,
// or on, its old name, not both. What is kept is On.
func takeRepeatOn(on, repeatOn *string) error {
	if *on != "" && *repeatOn != "" {
		return bad("on and repeat_on both given: on is the old name of repeat_on, give repeat_on")
	}
	if *repeatOn != "" {
		*on = *repeatOn
	}
	*repeatOn = ""
	return nil
}

// windowBeside gives a window as the API writes it: its repeat day as
// repeat_on, and as on, the old name, beside it.
func windowBeside(w ledger.Window) ledger.Window {
	w.RepeatOn = w.On
	return w
}

// markedBeside is windowBeside for a marked window.
func markedBeside(m ledger.Marked) ledger.Marked {
	m.RepeatOn = m.On
	return m
}

func (s *Server) apiWindows(w http.ResponseWriter, r *http.Request) {
	from, to, err := s.period(r, 400*24*time.Hour)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	ws, err := s.l.Windows(r.Context(), from, to)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	for i := range ws {
		ws[i] = windowBeside(ws[i])
	}
	writeJSON(w, orNoneOf(ws))
}

func (s *Server) apiPutWindow(w http.ResponseWriter, r *http.Request) {
	var x ledger.Window
	if err := readJSON(r, &x); err != nil {
		s.oops(w, r, err)
		return
	}
	if err := takeRepeatOn(&x.On, &x.RepeatOn); err != nil {
		s.oops(w, r, err)
		return
	}
	x.ID = 0
	if r.Method == http.MethodPut {
		var err error
		if x.ID, err = putID(r); err != nil {
			s.oops(w, r, err)
			return
		}
	}
	o, err := s.options(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PutWindow(r.Context(), x, s.user(r), o)
	s.poke()
	if err != nil {
		s.oops(w, r, err)
		return
	}
	got, err := s.l.WindowByID(r.Context(), id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	answer(w, r, fmt.Sprintf("/api/v1/windows/%d", id), windowBeside(got))
}

func (s *Server) apiTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tq := ledger.TaskQuery{Rule: q.Get("rule"), Incident: q.Get("incident"), Limit: 500}
	if v := q.Get("status"); v != "" {
		tq.Status = strings.Split(v, ",")
	}
	if v := q.Get("team"); v != "" {
		o, err := s.owners(r.Context())
		if err != nil {
			s.oops(w, r, err)
			return
		}
		t, ok := o.team(v)
		if !ok {
			s.oops(w, r, bad("no team called %q", v))
			return
		}
		tq.TeamID = t.ID
	}
	ts, err := s.l.Tasks(r.Context(), tq)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, orNoneOf(ts))
}

func (s *Server) apiTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.l.TaskByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, t)
}

func (s *Server) apiPutTask(w http.ResponseWriter, r *http.Request) {
	var t ledger.Task
	if err := readJSON(r, &t); err != nil {
		s.oops(w, r, err)
		return
	}
	t.ID = 0
	if r.Method == http.MethodPut {
		var err error
		if t.ID, err = putID(r); err != nil {
			s.oops(w, r, err)
			return
		}
	}
	id, err := s.l.PutTask(r.Context(), t, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	got, err := s.l.TaskByID(r.Context(), id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	answer(w, r, fmt.Sprintf("/api/v1/tasks/%d", id), got)
}

// apiPatchTask changes only the fields given: a tracker puts an issue's
// link back with {"link": ...}, leaving what was changed meanwhile.
func (s *Server) apiPatchTask(w http.ResponseWriter, r *http.Request) {
	var patch json.RawMessage
	if err := readJSON(r, &patch); err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PatchTask(r.Context(), pathID(r), patch, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	got, err := s.l.TaskByID(r.Context(), id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	answer(w, r, fmt.Sprintf("/api/v1/tasks/%d", id), got)
}

func (s *Server) apiComments(w http.ResponseWriter, r *http.Request) {
	cs, err := s.l.Comments(r.Context(), r.URL.Query().Get("on"), r.URL.Query().Get("key"))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, orNoneOf(cs))
}

func (s *Server) apiPutComment(w http.ResponseWriter, r *http.Request) {
	var c ledger.Comment
	if err := readJSON(r, &c); err != nil {
		s.oops(w, r, err)
		return
	}
	c.ID = 0
	if r.Method == http.MethodPut {
		var err error
		if c.ID, err = putID(r); err != nil {
			s.oops(w, r, err)
			return
		}
	}
	if err := s.commentInScope(r, c.ID, c.On, c.Key); err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PutComment(r.Context(), c, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// The comment as kept: when, and by whom.
	if c, err = s.l.CommentByID(r.Context(), id); err != nil {
		s.oops(w, r, err)
		return
	}
	answer(w, r, fmt.Sprintf("/api/v1/comments/%d", id), c)
}

// errCode is the HTTP status for an error from the ledger's writes.
func errCode(err error) (int, bool) {
	var inv ledger.ErrInvalid
	switch {
	case errors.As(err, &inv):
		return http.StatusBadRequest, true
	case errors.Is(err, ledger.ErrNotAuthor), errors.Is(err, ledger.ErrNotYourTeam), errors.Is(err, errTeamDest), errors.Is(err, ledger.ErrRuleTeam):
		return http.StatusForbidden, true
	case errors.Is(err, errBusy), errors.Is(err, errPagesBusy):
		return http.StatusServiceUnavailable, true
	case errors.Is(err, errNotApprover), errors.Is(err, errNotAForm), errors.Is(err, ledger.ErrOwnProposal), errors.Is(err, ledger.ErrOwnDraft):
		return http.StatusForbidden, true
	case errors.Is(err, ledger.ErrDraftsWaiting):
		return http.StatusConflict, true
	case errors.As(err, new(forbiddenSignIn)), errors.As(err, new(notLetIn)):
		return http.StatusForbidden, true
	case errors.Is(err, errBadState):
		return http.StatusBadRequest, true
	case errors.Is(err, errSignInDown):
		return http.StatusServiceUnavailable, true
	case errors.Is(err, errLongQuery):
		return http.StatusRequestURITooLong, true
	case errors.Is(err, ledger.ErrMoved), errors.Is(err, ledger.ErrApproved), errors.Is(err, ledger.ErrProposed), errors.As(err, new(frozenErr)):
		return http.StatusConflict, true
	case errors.Is(err, ledger.ErrFiringChanged), errors.Is(err, ledger.ErrSaidUnrelated), errors.Is(err, ledger.ErrCaughtNothing),
		errors.Is(err, ledger.ErrRealFiring), errors.Is(err, ledger.ErrLinkRecorded),
		errors.Is(err, ledger.ErrLinkNotExact), errors.Is(err, ledger.ErrLinkAhead):
		// What a firing is now (docs/design/judging.md, item 3).
		return http.StatusConflict, true
	case errors.Is(err, ledger.ErrTooOld), errors.Is(err, ledger.ErrUnrelatedRole):
		return http.StatusForbidden, true
	case errors.Is(err, ledger.ErrTooManyVerdicts), errors.Is(err, ledger.ErrTooManyLinkAnswers):
		return http.StatusTooManyRequests, true
	case errors.Is(err, ledger.ErrDeclared), errors.Is(err, ledger.ErrNamedByDeclared), errors.Is(err, ledger.ErrNotTheUIs):
		// --config's, or the marked file's: changed in the file alone.
		return http.StatusConflict, true
	case errors.Is(err, ledger.ErrTooManyProposals), errors.Is(err, errTooManyTries), errors.Is(err, ledger.ErrTooManyBacktests), errors.Is(err, ledger.ErrBacktestedJustNow):
		// Asked before the rule is read again (MayPropose): the hour's
		// proposals made, not a fault of the server's.
		return http.StatusTooManyRequests, true
	}
	return 0, false
}

// fieldErrsOf is the mistakes an error joins, each its own: a form tells
// every one at once, not the first alone.
func fieldErrsOf(err error) []fieldErr {
	if err == nil {
		return nil
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []fieldErr
		for _, e := range j.Unwrap() {
			out = append(out, fieldErrsOf(e)...)
		}
		return out
	}
	return []fieldErr{{Err: err}}
}
