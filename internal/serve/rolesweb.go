package serve

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"lapilli.dev/internal/ledger"
)

// The roles admins give in the UI (docs/design/serveops.md): an editor's,
// of every team or of one, on top of the flags. Only admins see who holds
// a role, and give or take one away.
func (s *Server) rolesRoutes(mux *http.ServeMux, page func(string, func(*http.Request) (any, error)) http.HandlerFunc) {
	mux.HandleFunc("GET /roles", page("roles", s.rolesPage))
	mux.HandleFunc("POST /roles", s.admin(s.postRole))
	mux.HandleFunc("POST /roles/{id}/delete", s.admin(s.deleteRole))
	s.serviceRoutes(mux)
	mux.HandleFunc("GET /api/v1/roles", s.cached(s.apiRoles))
	mux.HandleFunc("POST /api/v1/roles", s.admin(s.apiPutRole))
	mux.HandleFunc("DELETE /api/v1/roles/{id}", s.admin(s.apiDelete(func(r *http.Request, id int64) error {
		if err := s.rolesOn(); err != nil {
			return err
		}
		return s.l.DeleteGrant(r.Context(), id, s.user(r))
	})))
}

// errRolesOff is a role given where roles aren't kept in the ledger.
var errRolesOff = bad("roles are given in the UI only with --admins and --user-header: without them there is no one to give them, or everyone may change everything")

func (s *Server) rolesOn() error {
	if !s.rolesKept() {
		return errRolesOff
	}
	return nil
}

// roleLine is a role given in the UI, as the page shows it.
type roleLine struct {
	ledger.Grant
	Team string `json:"team,omitempty"`
	// Ended says its end has passed: it is not applied, and stays listed
	// until an admin takes it away.
	Ended bool `json:"ended,omitempty"`
}

type rolesView struct {
	Kept bool // roles can be given here
	// The flags' lists, which the UI doesn't change, and who may approve
	// a change in effect.
	Admins, Editors []string
	Approvers       approversIn
	Lines           []roleLine
	Teams           []ledger.Team
	// Services are the service accounts, with their tokens; Remove the one
	// asked to remove; Fresh the token just made, shown this once.
	Services []serviceLine
	Remove   *serviceLine
	Fresh    *freshToken
	// MostServices is how many service accounts the ledger keeps at most.
	MostServices int
	Most         int
	// Declared says some of them --config declares.
	Declared bool
	// Back is what the form to give a role came back with; Danger is where
	// the role asked to take away is, with Take its line.
	Back formBack
	// BackService is what the form to make a service account came back with.
	BackService formBack
	Take        *roleLine
	Danger      dangerView
}

// roleLines are the roles given in the UI, with their teams' names.
func (s *Server) roleLines(r *http.Request) ([]roleLine, []ledger.Team, error) {
	gs, err := s.l.Grants(r.Context())
	if err != nil {
		return nil, nil, err
	}
	o, err := s.owners(r.Context())
	if err != nil {
		return nil, nil, err
	}
	out := []roleLine{}
	now := s.now()
	for _, g := range gs {
		out = append(out, roleLine{Grant: g, Team: o.byID[g.TeamID].Name, Ended: g.Ended(now)})
	}
	return out, o.teams, nil
}

func (s *Server) rolesPage(r *http.Request) (any, error) {
	if s.role(r) < admin {
		return nil, forbidden{need: admin}
	}
	lines, teams, err := s.roleLines(r)
	if err != nil {
		return nil, err
	}
	v := rolesView{Kept: s.rolesKept(), Admins: s.cfg.Admins, Editors: s.cfg.Editors, Approvers: s.approversIn(), Lines: lines, Teams: teams,
		Most: ledger.MaxGrants, MostServices: ledger.MaxServiceAccounts, Declared: slices.ContainsFunc(lines, func(l roleLine) bool { return l.Declared }), Back: s.backFor(r, "role"), BackService: s.backFor(r, "service")}
	if v.Kept {
		if v.Services, err = s.serviceLines(r); err != nil {
			return nil, err
		}
		// The account asked to remove: what goes with it, said.
		if id := r.URL.Query().Get("remove"); id != "" {
			for i, l := range v.Services {
				if strconv.FormatInt(l.ID, 10) == id {
					v.Remove = &v.Services[i]
					v.Danger = s.serviceDanger(r, l)
				}
			}
		}
	}
	// The role asked to take away: what it gives goes with it, said.
	if id := r.URL.Query().Get("take"); id != "" && v.Kept {
		for i, l := range lines {
			if strconv.FormatInt(l.ID, 10) == id && !l.Declared {
				v.Take = &lines[i]
				v.Danger = s.roleDanger(r, l)
			}
		}
	}
	return v, nil
}

// roleDanger is where a role is taken away: what the holder loses.
func (s *Server) roleDanger(r *http.Request, l roleLine) dangerView {
	lg := lang(r)
	fact := tr(lg, "%s is no longer an editor of every team.", l.Who)
	if l.TeamID != 0 {
		fact = tr(lg, "%s is no longer an editor of %s.", l.Who, l.Team)
	}
	return dangerView{Title: "Take this role away", Action: fmt.Sprintf("/roles/%d/delete", l.ID), Button: "Take this role away",
		Ack: "I know they can't change these any more", Back: s.backFor(r, "delete"),
		Facts: []string{fact, tr(lg, "They can sign in and read as before, and the role can be given again.")}}
}

// roleFail is the page the form to give a role comes back as, or, with take
// the role asked to take away, the roles' own.
func (s *Server) roleFail(take int64) formPage {
	fp := formPage{name: "roles", view: s.rolesPage, path: "/roles", form: "role", anchor: "#give", labels: map[string]string{"kind": "To", "name": "Name, as the sign-in proxy gives it", "team": "Role", "end": "Ends", "ack": "Confirm"},
		rules: []fieldRule{{"has that role already", "name"}, {"no such team", "team"}, {"roles at most", "name"}, {"the UI gives", "team"}, {"its end is in the past", "end"}, {"a name Lapilli keeps", "name"}}}
	if take != 0 {
		fp.path, fp.form, fp.anchor = fmt.Sprintf("/roles?take=%d", take), "delete", "#danger"
	}
	return fp
}

// grantFrom reads a role to give: who, as user:NAME or group:NAME, and
// the team, 0 for every team.
func grantFrom(kind, name string, team int64) ledger.Grant {
	return ledger.Grant{Who: kind + ":" + strings.TrimSpace(name), TeamID: team}
}

func (s *Server) postRole(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	err := s.rolesOn()
	if err == nil {
		g := grantFrom(r.PostFormValue("kind"), r.PostFormValue("name"), formInt(r, "team"))
		if g.Expires, err = s.endOf(r.PostFormValue("end")); err == nil {
			_, err = s.l.PutGrant(r.Context(), g, s.user(r))
		}
	}
	if err != nil {
		s.formFail(w, r, s.roleFail(0), fieldErr{Err: err})
		return
	}
	s.wrote(w, r, "/roles", "role-given", 0)
}

func (s *Server) deleteRole(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		s.formFail(w, r, s.roleFail(pathID(r)), errNotAcked)
		return
	}
	err := s.rolesOn()
	if err == nil {
		err = s.l.DeleteGrant(r.Context(), pathID(r), s.user(r))
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/roles", "role-taken", 0)
}

func (s *Server) apiRoles(w http.ResponseWriter, r *http.Request) {
	if s.role(r) < admin {
		s.oops(w, r, forbidden{need: admin})
		return
	}
	lines, _, err := s.roleLines(r)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"kept": s.rolesKept(), "flags": map[string][]string{"admins": orNoneOf(s.cfg.Admins),
		"editors": orNoneOf(s.cfg.Editors), "approvers": orNoneOf(s.cfg.Approvers)}, "given": lines})
}

func (s *Server) apiPutRole(w http.ResponseWriter, r *http.Request) {
	if err := s.rolesOn(); err != nil {
		s.oops(w, r, err)
		return
	}
	var g ledger.Grant
	if err := readJSON(r, &g); err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PutGrant(r.Context(), ledger.Grant{Who: g.Who, Role: g.Role, TeamID: g.TeamID, Expires: g.Expires}, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	lines, _, err := s.roleLines(r)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	for _, l := range lines {
		if l.ID == id {
			answer(w, r, fmt.Sprintf("/api/v1/roles/%d", id), l)
			return
		}
	}
	s.oops(w, r, ledger.ErrNotFound)
}
