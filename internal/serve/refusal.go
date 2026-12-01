package serve

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"lapilli.dev/internal/ledger"
)

// What a refusal tells (docs/design/ui.md, "Who may"): a reader refused a
// change is told whose it is, who can make it, and is sent back to where
// they were, not to the overview.

// askMost is how many names a refusal gives of those to ask.
const askMost = 5

// namesOf are the names a role list gives, as a person reads them: a
// person's own name, "group:NAME" as the group, and nothing for everyone
// ("*"), whom no one is asked of. At most askMost, and how many more.
func namesOf(list []string) (names []string, more int) {
	for _, x := range list {
		x = strings.TrimPrefix(x, "user:")
		if x == "" || x == "*" || strings.HasPrefix(x, "*@") && len(x) == 2 {
			continue
		}
		if !slices.Contains(names, x) {
			names = append(names, x)
		}
	}
	if len(names) > askMost {
		names, more = names[:askMost], len(names)-askMost
	}
	return names, more
}

// said is names as a sentence's list, with how many more there are.
func said(lang string, names []string, more int) string {
	out := strings.Join(names, ", ")
	if more > 0 {
		out += ", " + tr(lang, "and %d more", more)
	}
	return out
}

// editorsOf are the names of a team's editors the ledger gives a role to,
// and the --editors lists' (who edit every team's).
func (s *Server) editorsOf(r *http.Request, team int64) []string {
	var out []string
	for _, g := range s.grants(r.Context()) {
		if g.TeamID == team {
			out = append(out, g.Who)
		}
	}
	return append(out, s.cfg.Editors...)
}

// refusedTeam is the team a refused write was for, when the request says it
// by a rule, a task or a proposal: its owner as the pages work it out.
func (s *Server) refusedTeam(r *http.Request) (ledger.Team, bool) {
	o, err := s.owners(r.Context())
	if err != nil {
		return ledger.Team{}, false
	}
	rule := parsedValue(r, "rule")
	if r.URL != nil {
		rest := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if id, err := strconv.ParseInt(r.PathValue("id"), 10, 64); err == nil && len(rest) > 0 {
			switch rest[0] {
			case "proposals":
				if p, err := s.l.ProposalByID(r.Context(), id); err == nil {
					rule = p.Rule
				}
			case "tasks":
				if t, err := s.l.TaskByID(r.Context(), id); err == nil {
					if t.TeamID > 0 {
						x, ok := o.byID[t.TeamID]
						return x, ok
					}
					rule = t.Rule
				}
			}
		}
	}
	if rule == "" {
		return ledger.Team{}, false
	}
	id := o.rule[rule]
	x, ok := o.byID[id]
	return x, ok && id > 0
}

// parsedValue is a posted field of a form already read, and "" when none
// was: a refusal never reads a body itself, as the one who is refused may
// have sent anything.
func parsedValue(r *http.Request, name string) string {
	if r.PostForm == nil {
		return ""
	}
	return r.PostForm.Get(name)
}

// wasAt is where the reader was before a refused write, a path on this
// server: the form's own "back". The Referer isn't used: the server sends
// Referrer-Policy: no-referrer, so a browser never gives it.
func wasAt(r *http.Request) string {
	if b := parsedValue(r, "back"); b != "" {
		return safeBack(b, "")
	}
	return ""
}

// refusal says more of a refusal for a role: who can make the change, and
// where to go back to. text is the refusal in the reader's language, as it
// reads when nothing more is known.
func (s *Server) refusal(lang string, r *http.Request, err error, text string) (string, []string, []errLink) {
	var no forbidden
	yourTeam := errors.Is(err, ledger.ErrNotYourTeam)
	if !yourTeam && !(errors.As(err, &no) && !no.closed) {
		return text, nil, nil
	}
	// Of a stranger, no one is named: a refusal is shown to whoever asked.
	if s.cfg.ReadOnly || strings.HasPrefix(r.URL.Path, "/api/") || s.user(r) == "anonymous" {
		return text, nil, nil
	}
	var help []string
	asAdmin := s.role(r) == admin
	admins, adminsMore := namesOf(s.cfg.Admins)
	switch team, ok := s.refusedTeam(r); {
	case yourTeam && ok:
		text = tr(lang, "Only an editor of %s, or an admin, can change this.", team.Name)
		eds, more := namesOf(s.editorsOf(r, team.ID))
		if len(eds) > 0 && !asAdmin {
			help = append(help, tr(lang, "Ask an editor of %s: %s.", team.Name, said(lang, eds, more)))
		}
	case yourTeam:
		text = tr(lang, "Only an editor of the team whose it is, or an admin, can change this.")
	}
	if !asAdmin && len(admins) > 0 {
		help = append(help, tr(lang, "Ask an admin: %s.", said(lang, admins, adminsMore)))
	}
	var links []errLink
	if at := wasAt(r); at != "" {
		links = append(links, errLink{at, "Back to where you were"})
	}
	if asAdmin && s.rolesKept() {
		links = append(links, errLink{"/roles", "Roles: who may change what"})
	}
	if len(links) > 0 {
		links = append(links, errLink{"/", "Back to the overview"})
	}
	return text, help, links
}

// roleLabel is what the account menu calls the reader's role: their role,
// the teams they edit when they edit no more, and approver when they
// approve what is proposed.
func (s *Server) roleLabel(lang string, r *http.Request, role role) string {
	label := tr(lang, role.String())
	if teams := s.editsTeams(r); len(teams) > 0 {
		var names []string
		if o, err := s.owners(r.Context()); err == nil {
			for _, id := range teams {
				if t, ok := o.byID[id]; ok {
					names = append(names, t.Name)
				}
			}
		}
		label = tr(lang, "editor of %s", strings.Join(names, ", "))
	}
	if s.approver(r) {
		label += ", " + tr(lang, "approver")
	}
	return label
}
