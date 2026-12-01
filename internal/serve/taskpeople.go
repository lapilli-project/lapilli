package serve

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"lapilli.dev/internal/ledger"
)

// Who a task can be given to, and the ones that are the reader's
// (docs/design/ui.md, "Tasks"): the assignee is free text, but a name
// that isn't the one a person signs in with reaches no one, so the form
// offers the names the ledger knows (the roles' flags, those given a role,
// and those who have made a change), and the list can be picked down to
// what is the reader's.

// maxPeople is how many names the form offers.
const maxPeople = 200

// knownPeople are the people's names a form offers beside a field for one:
// users the roles' flags name, those given a role in the UI, and those who
// have made a change, each person once by the name they sign in with
// ("sam@example.com", not also "sam"), sorted. Groups, domains and "everyone"
// are not people. Empty where nobody signs in: no name there is one.
func (s *Server) knownPeople(ctx context.Context) []string {
	if !s.namesPeople() {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(x string) {
		x = strings.TrimPrefix(x, "user:")
		if x == "" || x == "*" || x == "anonymous" || strings.Contains(x, ":") || strings.HasPrefix(x, "@") || seen[x] || len(x) > ledger.MaxName {
			return
		}
		seen[x] = true
		out = append(out, x)
	}
	for _, list := range [][]string{s.cfg.Admins, s.cfg.Editors, s.cfg.Approvers} {
		for _, x := range list {
			add(x)
		}
	}
	if gs, err := s.l.Grants(ctx); err == nil {
		for _, g := range gs {
			if name, ok := strings.CutPrefix(g.Who, "user:"); ok {
				add(name)
			}
		}
	}
	if as, err := s.l.Actors(ctx, maxPeople); err == nil {
		for _, x := range as {
			add(x)
		}
	}
	// One person is one name: the one they sign in with, with its "@",
	// where the flags or the log wrote the part before it alone too.
	full := map[string]bool{}
	for _, x := range out {
		if local, _, ok := strings.Cut(x, "@"); ok {
			full[strings.ToLower(local)] = true
		}
	}
	out = slices.DeleteFunc(out, func(x string) bool { return !strings.Contains(x, "@") && full[strings.ToLower(x)] })
	slices.Sort(out)
	return out[:min(len(out), maxPeople)]
}

// isMine says a task is the reader's: assigned to the name they signed in
// with, as it is written or as the part before its "@".
func isMine(assignee, user string) bool {
	if assignee == "" || user == "" || user == "anonymous" {
		return false
	}
	if strings.EqualFold(assignee, user) {
		return true
	}
	local, _, ok := strings.Cut(user, "@")
	return ok && strings.EqualFold(assignee, local)
}

// tasksOrder sorts tasks by due date, the soonest first, those with none
// last, as the list is asked to (sort=due).
func tasksOrder(ts []taskLine) {
	slices.SortStableFunc(ts, func(a, b taskLine) int {
		switch {
		case a.Due.IsZero() && b.Due.IsZero():
			return 0
		case a.Due.IsZero():
			return 1
		case b.Due.IsZero():
			return -1
		}
		return a.Due.Compare(b.Due)
	})
}

// taskLinks are the links that change how the tasks list is picked and
// ordered, each the list as asked with one thing changed.
type taskLinks struct {
	// Mine and Due say the list is picked down to the reader's, and put
	// in order of due date.
	Mine, Due bool
	// CanMine says the reader has a name to be assigned by.
	CanMine                             bool
	AllHref, MineHref, NewHref, DueHref string
}

func (s *Server) taskLinksOf(r *http.Request) taskLinks {
	q := r.URL.Query()
	l := taskLinks{Mine: q.Get("mine") == "1", Due: q.Get("sort") == "due", CanMine: s.namesPeople() && s.user(r) != "anonymous"}
	with := func(k, v string) string {
		u := url.Values{}
		for key, vs := range q {
			if key != k && key != "saved" && key != "sref" && key != "sfiring" {
				u[key] = vs
			}
		}
		if v != "" {
			u.Set(k, v)
		}
		to := "/tasks"
		if len(u) > 0 {
			to += "?" + u.Encode()
		}
		return s.pageContext(r).Link(to)
	}
	l.AllHref, l.MineHref = with("mine", ""), with("mine", "1")
	l.NewHref, l.DueHref = with("sort", ""), with("sort", "due")
	return l
}

// openTaskFor is the open task (open or being done) that sees to what a
// suggestion is about already: one about its incident, or about its rule
// (a task to tune a rule doesn't see to whether to retire it, as the
// overview says). ok is false for none.
func (s *Server) openTaskFor(ctx context.Context, rule, incident, kind string) (t ledger.Task, ok bool, err error) {
	var found []ledger.Task
	open := []string{"open", "doing"}
	switch {
	case incident != "":
		found, err = s.l.Tasks(ctx, ledger.TaskQuery{Status: open, Incident: incident, Limit: 20})
	case rule != "":
		found, err = s.l.Tasks(ctx, ledger.TaskQuery{Status: open, Rule: rule, Limit: 50})
	}
	if err != nil {
		return t, false, err
	}
	for _, x := range found {
		if incident != "" || kind != "retire" || x.Kind == "retire" {
			return x, true, nil
		}
	}
	return t, false, nil
}
