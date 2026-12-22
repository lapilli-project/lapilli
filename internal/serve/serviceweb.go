package serve

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
)

// Service accounts on the Roles page and in the API
// (docs/design/serviceaccounts.md): made, listed, given tokens, and
// removed by admins, and only where roles are kept.

func (s *Server) serviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /roles/service-accounts", s.admin(s.postService))
	mux.HandleFunc("POST /roles/service-accounts/{id}/delete", s.admin(s.deleteService))
	mux.HandleFunc("POST /roles/service-accounts/{id}/tokens", s.admin(s.postServiceToken))
	mux.HandleFunc("POST /roles/service-accounts/{id}/tokens/{token}/revoke", s.admin(s.revokeServiceToken))
	mux.HandleFunc("GET /api/v1/service-accounts", s.admin(s.apiServices))
	mux.HandleFunc("POST /api/v1/service-accounts", s.admin(s.apiPutService))
	mux.HandleFunc("DELETE /api/v1/service-accounts/{id}", s.admin(s.apiDelete(func(r *http.Request, id int64) error {
		if err := s.rolesOn(); err != nil {
			return err
		}
		return s.l.DeleteServiceAccount(r.Context(), id, s.user(r))
	})))
	mux.HandleFunc("POST /api/v1/service-accounts/{id}/tokens", s.admin(s.apiPutServiceToken))
	mux.HandleFunc("DELETE /api/v1/service-accounts/{id}/tokens/{token}", s.admin(s.apiRevokeServiceToken))
}

// tokenLine is a token as the page and the API show it.
type tokenLine struct {
	ledger.ServiceToken
	// Ended says its end has passed; Back that it was taken back.
	Ended bool `json:"ended,omitempty"`
}

// Back says the token was taken back.
func (k tokenLine) Back() bool { return !k.Revoked.IsZero() }

// Live says the token is taken: not ended, not taken back.
func (k tokenLine) Live() bool { return !k.Ended && !k.Back() }

// serviceLine is a service account as the page and the API show it.
type serviceLine struct {
	ledger.ServiceAccount
	Team   string      `json:"team,omitempty"`
	Ended  bool        `json:"ended,omitempty"`
	Tokens []tokenLine `json:"tokens"`
}

// freshToken is a token just made, shown the once.
type freshToken struct {
	Account string
	Token   string
	Ends    time.Time
	ID      int64
}

// Header is the line to send.
func (f freshToken) Header() string { return "Authorization: Bearer " + f.Token }

func (s *Server) serviceLines(r *http.Request) ([]serviceLine, error) {
	as, err := s.l.ServiceAccounts(r.Context())
	if err != nil {
		return nil, err
	}
	ks, err := s.l.ServiceTokens(r.Context())
	if err != nil {
		return nil, err
	}
	o, err := s.owners(r.Context())
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := make([]serviceLine, 0, len(as))
	for _, a := range as {
		l := serviceLine{ServiceAccount: a, Team: o.byID[a.TeamID].Name, Ended: !a.Expires.IsZero() && !a.Expires.After(now), Tokens: []tokenLine{}}
		for _, k := range ks {
			if k.AccountID == a.ID {
				l.Tokens = append(l.Tokens, tokenLine{ServiceToken: k, Ended: !k.Expires.IsZero() && !k.Expires.After(now)})
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// serviceDanger is where a service account is removed: what it loses.
func (s *Server) serviceDanger(r *http.Request, l serviceLine) dangerView {
	lg := lang(r)
	return dangerView{Title: "Remove this service account", Action: fmt.Sprintf("/roles/service-accounts/%d/delete", l.ID), Button: "Remove it",
		Ack: "I know its tokens stop working at once", Back: s.backFor(r, "delete"),
		Facts: []string{tr(lg, "%s is removed, and every token it has stops working at once.", l.Name),
			tr(lg, "What it wrote stays in the activity log under its name.")}}
}

// serviceFail is the page the form to make a service account comes back as,
// or, with remove the account asked to remove, the roles' own.
func (s *Server) serviceFail(remove int64) formPage {
	fp := formPage{name: "roles", view: s.rolesPage, path: "/roles", form: "service", anchor: "#service-form",
		labels: map[string]string{"sname": "Name", "srole": "Role", "send": "Ends", "ack": "Confirm"},
		rules: []fieldRule{{"is a service account already", "sname"}, {"a service account's name", "sname"}, {"service accounts at most", "sname"},
			{"no such team", "srole"}, {"a viewer looks at every team", "srole"}, {"its end is in the past", "send"}, {"the end is a date", "send"}},
		order: []string{"sname", "srole", "send"}}
	if remove != 0 {
		fp.path, fp.form, fp.anchor = fmt.Sprintf("/roles?remove=%d", remove), "delete", "#danger"
	}
	return fp
}

// endOf is when a role or an account ends, from a date (its last day is its
// own: it ends as the next begins, in the server's zone) or an RFC 3339
// time; zero for none.
func (s *Server) endOf(v string) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	day, err := time.ParseInLocation("2006-01-02", v, s.cfg.Loc)
	if err != nil {
		return time.Time{}, bad("the end is a date, such as 2026-12-31")
	}
	return day.AddDate(0, 0, 1), nil
}

// roleOfForm reads the role a form gives: viewer, or editor:TEAM (0 for
// every team).
func roleOfForm(v string) (role string, team int64) {
	role, t, _ := strings.Cut(v, ":")
	team, _ = strconv.ParseInt(t, 10, 64)
	return role, team
}

func (s *Server) postService(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	err := s.rolesOn()
	if err == nil {
		role, team := roleOfForm(r.PostFormValue("srole"))
		a := ledger.ServiceAccount{Name: r.PostFormValue("sname"), Role: role, TeamID: team}
		if a.Expires, err = s.endOf(r.PostFormValue("send")); err == nil {
			_, err = s.l.PutServiceAccount(r.Context(), a, s.user(r))
		}
	}
	if err != nil {
		s.formFail(w, r, s.serviceFail(0), fieldErr{Err: err})
		return
	}
	s.wrote(w, r, "/roles#service-accounts", "service-made", 0)
}

func (s *Server) deleteService(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		s.formFail(w, r, s.serviceFail(pathID(r)), errNotAcked)
		return
	}
	err := s.rolesOn()
	if err == nil {
		err = s.l.DeleteServiceAccount(r.Context(), pathID(r), s.user(r))
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/roles#service-accounts", "service-removed", 0)
}

// tokenEnd is when a token ends, for the days a form or a request gives: 7,
// 30, 90 or 365; never for 0 where never is asked for.
func (s *Server) tokenEnd(days int, never bool) (time.Time, error) {
	switch {
	case never:
		return time.Time{}, nil
	case days == 7 || days == 30 || days == 90 || days == 365:
		return s.now().AddDate(0, 0, days), nil
	}
	return time.Time{}, bad("a token ends in 7, 30, 90 or 365 days, or never")
}

// postServiceToken makes a token and shows it, once, on a page that is not
// kept (no-store): the roles' page, with the token at its top.
func (s *Server) postServiceToken(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	days, _ := strconv.Atoi(r.PostFormValue("days"))
	never := r.PostFormValue("days") == "never"
	if r.PostFormValue("days") == "" {
		days = 90
	}
	end, err := s.tokenEnd(days, never)
	var token string
	var k ledger.ServiceToken
	if err == nil {
		err = s.rolesOn()
	}
	if err == nil {
		token, k, err = s.l.MakeServiceToken(r.Context(), pathID(r), end, s.user(r))
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	v, err := s.rolesPage(r)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	rv := v.(rolesView)
	for _, l := range rv.Services {
		if l.ID == k.AccountID {
			rv.Fresh = &freshToken{Account: l.Name, Token: token, Ends: k.Expires, ID: k.ID}
		}
	}
	s.render(w, r, "roles", rv)
}

func (s *Server) revokeServiceToken(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	err := s.rolesOn()
	if err == nil {
		tk, _ := strconv.ParseInt(r.PathValue("token"), 10, 64)
		err = s.l.RevokeServiceToken(r.Context(), pathID(r), tk, s.user(r))
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/roles#service-accounts", "token-taken-back", 0)
}

func (s *Server) apiServices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ls, err := s.serviceLines(r)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"kept": s.rolesKept(), "accounts": ls})
}

// apiServiceIn is what a request to make a service account says.
type apiServiceIn struct {
	Name    string    `json:"name"`
	Role    string    `json:"role"`
	TeamID  int64     `json:"team_id"`
	Expires time.Time `json:"expires"`
}

func (s *Server) apiPutService(w http.ResponseWriter, r *http.Request) {
	if err := s.rolesOn(); err != nil {
		s.oops(w, r, err)
		return
	}
	var in apiServiceIn
	if err := readJSON(r, &in); err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.PutServiceAccount(r.Context(), ledger.ServiceAccount{Name: in.Name, Role: in.Role, TeamID: in.TeamID, Expires: in.Expires}, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	ls, err := s.serviceLines(r)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	for _, l := range ls {
		if l.ID == id {
			answer(w, r, fmt.Sprintf("/api/v1/service-accounts/%d", id), l)
			return
		}
	}
	s.oops(w, r, ledger.ErrNotFound)
}

// apiTokenIn is what a request to make a token says: its end in days (7, 30,
// 90 or 365; 90 when it says none), or never.
type apiTokenIn struct {
	Days  *int `json:"days"`
	Never bool `json:"never"`
}

// apiTokenOut is a token just made: the only time it is given.
type apiTokenOut struct {
	ledger.ServiceToken
	Account string `json:"account"`
	Token   string `json:"token"`
	Header  string `json:"header"`
}

func (s *Server) apiPutServiceToken(w http.ResponseWriter, r *http.Request) {
	if err := s.rolesOn(); err != nil {
		s.oops(w, r, err)
		return
	}
	// A body of nothing makes the usual token, 90 days.
	var in apiTokenIn
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		s.oops(w, r, bad("want JSON: %v", err))
		return
	}
	days := 90
	if in.Days != nil {
		days = *in.Days
	}
	end, err := s.tokenEnd(days, in.Never)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	token, k, err := s.l.MakeServiceToken(r.Context(), pathID(r), end, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	name := ""
	if as, err := s.l.ServiceAccounts(r.Context()); err == nil {
		for _, a := range as {
			if a.ID == k.AccountID {
				name = a.Name
			}
		}
	}
	answer(w, r, fmt.Sprintf("/api/v1/service-accounts/%d/tokens/%d", k.AccountID, k.ID),
		apiTokenOut{ServiceToken: k, Account: name, Token: token, Header: "Authorization: Bearer " + token})
}

func (s *Server) apiRevokeServiceToken(w http.ResponseWriter, r *http.Request) {
	if err := s.rolesOn(); err != nil {
		s.oops(w, r, err)
		return
	}
	tk, _ := strconv.ParseInt(r.PathValue("token"), 10, 64)
	if err := s.l.RevokeServiceToken(r.Context(), pathID(r), tk, s.user(r)); err != nil {
		s.oops(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
