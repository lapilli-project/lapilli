package serve

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
)

// Goals made in the UI (docs/design/goals.md, "Goals made in the UI"): the
// Goals page's form, a goal's own page, and the API. An admin makes any
// goal, everyone's, each team's or a team's; an editor a team's; a team's
// editors their team's, as a report is. No one changes a declared goal
// here, and MCP writes none.

func (s *Server) goalRoutes(mux *http.ServeMux, page func(string, func(*http.Request) (any, error)) http.HandlerFunc) {
	mux.HandleFunc("GET /goals/{name}", page("goalone", s.goalPage))
	mux.HandleFunc("POST /goals", s.goalWrite(s.postGoal))
	mux.HandleFunc("POST /goals/{name}/delete", s.goalWrite(s.deleteGoal))

	mux.HandleFunc("GET /api/v1/goals", s.cached(s.apiGoals))
	mux.HandleFunc("GET /api/v1/goals/{name}", s.cached(s.apiGoal))
	mux.HandleFunc("POST /api/v1/goals", s.goalWrite(s.apiPutGoal))
	mux.HandleFunc("PUT /api/v1/goals/{name}", s.goalWrite(s.apiPutGoal))
	mux.HandleFunc("DELETE /api/v1/goals/{name}", s.goalWrite(s.apiDeleteGoal))
}

// goalWrite is a handler that changes the goals, by the roles a report's
// are: an admin's, any; an editor's, a team's; a team's editor's, their
// team's. The ledger refuses the rest in the write itself, a goal of
// everyone's or of each team's (which hold every team to one bound) among
// them.
func (s *Server) goalWrite(h http.HandlerFunc) http.HandlerFunc { return s.reportWrite(h) }

// goalPicks is what the reader may pick in a goal's form: whom it is for
// (everyone's and each team's, for an admin; the teams they edit, for who
// isn't).
func (s *Server) goalPicks(r *http.Request, own *owners) teamPick {
	if s.role(r) == admin {
		return teamPick{Teams: own.teams, Everyone: true}
	}
	var p teamPick
	edits := s.editsTeams(r)
	for _, t := range own.teams {
		if s.role(r) == editor || slices.Contains(edits, t.ID) {
			p.Teams = append(p.Teams, t)
		}
	}
	return p
}

// mayChangeGoal reports whether the reader may change a goal made in the
// UI: an admin any; who isn't, a team's, of a team they may pick.
func mayChangeGoal(p teamPick, g ledger.Goal) bool {
	if g.Declared {
		return false
	}
	if p.Everyone {
		return true
	}
	return g.TeamID > 0 && !g.EveryTeam && slices.ContainsFunc(p.Teams, func(t ledger.Team) bool { return t.ID == g.TeamID })
}

// goalDraft is a goal's form, as kept or, when it comes back, as typed
// (Back): the fields under the file's names, one bound and its number.
type goalDraft struct {
	Back formBack
	// Edit says it changes the goal of Name, whose name is fixed; the form
	// adds one without it.
	Edit bool
	Name string
	// Team is "0" for everyone's, "*" for each team's, or a team's id.
	Team                      string
	Measure, Bound, Value, By string
	Critical, Each            string
	Stones                    bool
	// Default are the severities a goal left naming none counts.
	Default  setApart
	Pick     teamPick
	Kinds    []string
	Measures []goalMeasureOption
	// Most are how many goals the UI keeps, and how many of a team's its
	// editors make.
	Most, MostTeam int
}

// goalMeasureOption is a measure the form offers, with its name and what
// it says it is.
type goalMeasureOption struct{ Value, Text string }

// goalDraftOf is a goal's form as it is kept.
func (s *Server) goalDraftOf(l string, g *ledger.Goal, pick teamPick, kinds []string) goalDraft {
	d := goalDraft{Pick: pick, Kinds: kinds, Each: "week", Bound: "at_least", Team: "0", Most: ledger.MaxGoals, MostTeam: ledger.MaxTeamGoals, Default: severitiesHTML(s.l.Critical())}
	if len(pick.Teams) == 1 && !pick.Everyone {
		d.Team = strconv.FormatInt(pick.Teams[0].ID, 10)
	}
	for _, m := range ledger.GoalMeasureNames {
		d.Measures = append(d.Measures, goalMeasureOption{m, goalMeasureText(l, m)})
	}
	if g == nil {
		return d
	}
	d.Edit, d.Name, d.Measure, d.Each, d.By, d.Stones = true, g.Name, g.Measure, g.Each, g.By, g.Stones == ledger.StonesLapilli
	d.Team = strconv.FormatInt(g.TeamID, 10)
	if g.EveryTeam {
		d.Team = "*"
	}
	d.Bound, _ = g.Bound()
	switch d.Bound {
	case "at_least":
		d.Value = g.AtLeast
	case "at_most":
		d.Value = g.AtMost
	}
	d.Critical = strings.Join(g.Critical, ", ")
	if !slices.Contains(d.Kinds, g.Each) && g.Each != "week" {
		d.Kinds = append(slices.Clone(d.Kinds), g.Each)
	}
	return d
}

// goalFail is the page a goal's form comes back as: the list's, for one to
// add; the goal's own, asked to edit, for one to change.
func (s *Server) goalFail(name string) formPage {
	fp := formPage{name: "goals", view: s.goalsPage, path: "/goals", form: "goal", anchor: "#add", labels: goalLabels, rules: goalRules, order: goalFields}
	// A name no goal can have has no page of its own to come back as.
	if name != "" && ledger.CheckGoalName(name) == nil {
		fp.name, fp.view, fp.path, fp.anchor = "goalone", s.goalPage, "/goals/"+url.PathEscape(name)+"?edit=1", "#edit"
		fp.pathID, fp.pathKey = name, "name"
	}
	return fp
}

var goalFields = []string{"name", "team", "measure", "bound", "value", "by", "critical", "each", "stones"}

var goalLabels = map[string]string{"name": "Name", "team": "For whom", "measure": "Measure", "bound": "Bound", "value": "Number", "by": "Slack (by)",
	"critical": "Counted as critical", "each": "Checked for each", "stones": "Judged by", "ack": "Confirm"}

var goalRules = []fieldRule{{"a goal's name", "name"}, {"a goal called", "name"}, {"goals the UI keeps", "name"}, {"the UI keeps", "name"}, {"goals at most", "name"},
	{"a team's editors make", "team"}, {"there is no team", "team"}, {"no team", "team"},
	{"critical is", "critical"}, {"severities", "critical"}, {"a severity", "critical"}, {"in use:", "critical"},
	{"stones", "stones"}, {"Lapilli's stones", "stones"},
	{"want one of", "measure"}, {"a goal has one bound", "bound"}, {"no_worse_than is before", "bound"}, {"by is", "by"},
	{"is a share", "value"}, {"is a count", "value"}, {"is a number", "value"},
	{"each", "each"}, {"marked window", "each"}, {"no_worse_than", "each"}}

// goalFromForm is the goal a form sends, and what is wrong in it; edit says
// it changes the goal of that name.
func goalFromForm(r *http.Request) (g ledger.Goal, isNew bool, errs []fieldErr) {
	g.Name = strings.TrimSpace(r.PostFormValue("name"))
	isNew = r.PostFormValue("edit") != "1"
	switch team := strings.TrimSpace(r.PostFormValue("team")); team {
	case "*":
		g.EveryTeam = true
	case "", "0":
	default:
		id, err := strconv.ParseInt(team, 10, 64)
		if err != nil || id < 0 {
			errs = append(errs, fieldErr{"team", ledger.ErrInvalid{Format: "there is no team %d", Args: []any{id}}})
		}
		g.TeamID = id
	}
	g.Measure = strings.TrimSpace(r.PostFormValue("measure"))
	value, by := strings.TrimSpace(r.PostFormValue("value")), strings.TrimSpace(r.PostFormValue("by"))
	switch r.PostFormValue("bound") {
	case "at_least":
		g.AtLeast = value
	case "at_most":
		g.AtMost = value
	case "no_worse_than":
		g.NoWorseThan = "before"
	}
	g.By = by
	for _, c := range strings.FieldsFunc(r.PostFormValue("critical"), func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if c = strings.TrimSpace(c); c != "" {
			g.Critical = append(g.Critical, c)
		}
	}
	g.Each = strings.TrimSpace(r.PostFormValue("each"))
	if r.PostFormValue("stones") == ledger.StonesLapilli {
		g.Stones = ledger.StonesLapilli
	}
	return g, isNew, errs
}

func (s *Server) postGoal(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	g, isNew, errs := goalFromForm(r)
	name := ""
	if !isNew {
		name = g.Name
	}
	if !isNew {
		if err := ledger.CheckGoalName(name); err != nil {
			errs = append(errs, fieldErr{"name", err})
		}
	}
	fp := s.goalFail(name)
	if len(errs) > 0 {
		s.formFail(w, r, fp, errs...)
		return
	}
	if err := s.l.PutGoal(r.Context(), g, s.user(r), isNew); err != nil {
		s.formFail(w, r, fp, fieldErr{Err: err})
		return
	}
	saved := "goal-added"
	if !isNew {
		saved = "goal"
	}
	s.wrote(w, r, "/goals/"+g.Name, saved, 0)
}

func (s *Server) deleteGoal(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	name := r.PathValue("name")
	if !acked(r) {
		s.formFail(w, r, s.goalFail(name).deleting(), errNotAcked)
		return
	}
	if err := s.l.DeleteGoal(r.Context(), name, s.user(r)); err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/goals", "goal-deleted", 0)
}

// goalOneView is a goal's own page: what it is, who last changed it, its
// rows (the Goals page's, of this goal alone), and the forms to change it.
type goalOneView struct {
	Tables                                goalsView
	Name, TeamName, Measure, Target, Kind string
	Critical                              setApart
	EveryTeam, Declared, Stones           bool
	// FileSkipped says the config file's goal of this name is skipped, the
	// UI's being for another team.
	FileSkipped bool
	// Changed says who last kept it, and when (ChangedKnown: the log
	// holds it); Updated is when it was kept.
	ChangedBy    string
	ChangedAt    time.Time
	ChangedKnown bool
	// Edit says the form to change it replaces its top; May, that the
	// reader may change it.
	Edit, May bool
	Form      goalDraft
	Danger    dangerView
}

func (s *Server) goalPage(r *http.Request) (any, error) {
	ctx := r.Context()
	name := r.PathValue("name")
	g, err := s.l.GoalByName(ctx, name)
	if err != nil {
		return nil, err
	}
	l := lang(r)
	rows, err := s.goalsOf(r, name)
	if err != nil {
		return nil, err
	}
	own, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	v := goalOneView{Tables: rows, Name: g.Name, Measure: goalMeasureText(l, g.Measure), Target: goalTarget(l, g), EveryTeam: g.EveryTeam,
		Declared: g.Declared, Stones: g.Stones == ledger.StonesLapilli, Kind: g.Each, ChangedAt: g.Updated}
	v.FileSkipped = !g.Declared && s.fileSkippedGoals()[g.Name]
	if g.TeamID > 0 {
		v.TeamName = own.byID[g.TeamID].Name
	}
	if ledger.GoalMeasures[g.Measure].Critical {
		v.Critical = severitiesHTML(g.CriticalOf(s.l.Critical()))
	}
	if by, at, ok, err := s.l.GoalChangedBy(ctx, name); err != nil {
		return nil, err
	} else if ok {
		v.ChangedBy, v.ChangedAt, v.ChangedKnown = by, at, true
	}
	pick := s.goalPicks(r, own)
	v.May = mayChangeGoal(pick, g)
	v.Edit = r.URL.Query().Get("edit") == "1"
	kinds, err := s.l.MarkedKinds(ctx)
	if err != nil {
		return nil, err
	}
	v.Form = s.goalDraftOf(l, &g, pick, kinds)
	v.Form.Back = s.backFor(r, "goal")
	v.Danger = dangerView{Title: "Delete this goal", Action: s.pageContext(r).Link("/goals/" + g.Name + "/delete"), Button: "Delete this goal",
		Ack: "I want to delete this goal", Back: s.backFor(r, "delete"),
		Facts: []string{tr(l, "The goal is deleted, and no week is checked against it. Its tasks stay, with its name; what was told of it isn't told again if it is made again.")}}
	return v, nil
}

// goalAPI is a goal as the API says it: the file's fields under the file's
// names, its numbers as numbers kept as written, and whom it is for by its
// team's name ("" for everyone's, "*" for each team's).
type goalAPI struct {
	Name        string      `json:"name"`
	Team        string      `json:"team"`
	Measure     string      `json:"measure"`
	AtLeast     json.Number `json:"at_least,omitempty"`
	AtMost      json.Number `json:"at_most,omitempty"`
	NoWorseThan string      `json:"no_worse_than,omitempty"`
	By          json.Number `json:"by,omitempty"`
	Critical    []string    `json:"critical,omitempty"`
	Each        string      `json:"each"`
	Stones      string      `json:"stones,omitempty"`
	// Declared says --config declares it: changed in the file alone.
	Declared bool      `json:"declared"`
	Updated  time.Time `json:"updated,omitzero"`
}

func goalAPIOf(g ledger.Goal, own *owners) goalAPI {
	a := goalAPI{Name: g.Name, Measure: g.Measure, AtLeast: json.Number(g.AtLeast), AtMost: json.Number(g.AtMost), NoWorseThan: g.NoWorseThan,
		By: json.Number(g.By), Critical: g.Critical, Each: g.Each, Stones: g.Stones, Declared: g.Declared, Updated: g.Updated}
	switch {
	case g.EveryTeam:
		a.Team = "*"
	case g.TeamID > 0:
		a.Team = own.byID[g.TeamID].Name
	}
	return a
}

// noGoal is a goal that isn't there, said as a goal (the ledger's own
// ErrNotFound says an incident), and still a not found.
type noGoal struct{}

func (noGoal) Error() string        { return "no such goal" }
func (noGoal) Is(target error) bool { return target == ledger.ErrNotFound }

// ofGoal words err as a goal's where it says one isn't there.
func ofGoal(err error) error {
	if errors.Is(err, ledger.ErrNotFound) {
		return noGoal{}
	}
	return err
}

func (s *Server) apiGoals(w http.ResponseWriter, r *http.Request) {
	gs, err := s.l.Goals(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	own, err := s.owners(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	out := []goalAPI{}
	for _, g := range gs {
		out = append(out, goalAPIOf(g, own))
	}
	writeJSON(w, out)
}

func (s *Server) apiGoal(w http.ResponseWriter, r *http.Request) {
	g, err := s.l.GoalByName(r.Context(), strings.TrimSpace(r.PathValue("name")))
	if err != nil {
		s.oops(w, r, ofGoal(err))
		return
	}
	own, err := s.owners(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, goalAPIOf(g, own))
}

// apiPutGoal makes a goal (POST) or changes the one the path names (PUT),
// whose name is fixed: a body that names another is refused.
func (s *Server) apiPutGoal(w http.ResponseWriter, r *http.Request) {
	var in goalAPI
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		s.oops(w, r, bad("want JSON of a goal: %v", err))
		return
	}
	in.Name = strings.TrimSpace(in.Name) // a name is trimmed once, as the path's is
	own, err := s.owners(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	g := ledger.Goal{Name: in.Name, Measure: in.Measure, AtLeast: string(in.AtLeast), AtMost: string(in.AtMost), NoWorseThan: in.NoWorseThan,
		By: string(in.By), Critical: in.Critical, Each: in.Each, Stones: in.Stones}
	switch in.Team {
	case "":
	case "*":
		g.EveryTeam = true
	default:
		t, ok := own.team(in.Team)
		if !ok {
			s.oops(w, r, ledger.ErrInvalid{Format: "there is no team called %s", Args: []any{in.Team}})
			return
		}
		g.TeamID = t.ID
	}
	isNew := r.Method == http.MethodPost
	if !isNew {
		name := strings.TrimSpace(r.PathValue("name"))
		if g.Name != "" && g.Name != name {
			s.oops(w, r, bad("a goal's name is fixed once made: %s can't be renamed %s", name, g.Name))
			return
		}
		g.Name = name
	}
	if err := s.l.PutGoal(r.Context(), g, s.user(r), isNew); err != nil {
		s.oops(w, r, ofGoal(err))
		return
	}
	// By the name as it was kept: the ledger trims it.
	got, err := s.l.GoalByName(r.Context(), strings.TrimSpace(g.Name))
	if err != nil {
		s.oops(w, r, ofGoal(err))
		return
	}
	answer(w, r, "/api/v1/goals/"+got.Name, goalAPIOf(got, own))
}

func (s *Server) apiDeleteGoal(w http.ResponseWriter, r *http.Request) {
	if err := s.l.DeleteGoal(r.Context(), strings.TrimSpace(r.PathValue("name")), s.user(r)); err != nil {
		s.oops(w, r, ofGoal(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// severitiesHTML is severities as the pages list them: each in a <bdi> of
// its own, as a severity is an editor's text and may run either way, and
// joined by ", " (a severity holds no comma).
func severitiesHTML(cs []string) setApart {
	var b strings.Builder
	for i, c := range cs {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("<bdi>" + template.HTMLEscapeString(c) + "</bdi>")
	}
	return setApart(b.String())
}
