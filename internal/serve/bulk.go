package serve

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"lapilli.dev/internal/ledger"
)

// Many at once (docs/design/ui.md): a form on the rules list that makes a
// task for each rule picked, or sets their team or what is to become of
// them, and one on the firings that writes each one picked down as real.
// Each item is the write the same form makes for one, with its checks,
// in turn: what one by one would refuse is refused, and counted, and the
// changes log has a line for each.

// maxBulk is how many items one bulk write takes.
const maxBulk = 100

func (s *Server) bulkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /rules/bulk", s.teamWrite(s.bulkRules))
	mux.HandleFunc("POST /firings/real", s.write(s.bulkReal))
}

// bulkKinds are what a bulk write does, as its result says: a task for
// each rule, a team for each, a disposition for each, an incident from
// each firing, a proposal for each rule, an answer to "needed action" of
// each firing.
var bulkKinds = []string{"task", "team", "status", "real", "propose", "action"}

// bulkResult is what a bulk write did, as the page it goes back to says it
// once: how many were done; of the rest, how many weren't the reader's
// team's, how many were refused for what they are, and how many because
// only editors may do it (a team's editor's "Set the team"), or only
// admins (Admins: a rule's team moved while --config declares the
// boundaries of change, ledger.ErrRuleTeam), how many, of
// firings, had caught something already; and, when an error of another
// kind stopped it, the one that failed and how many weren't tried after
// it. None says nothing was picked; Kind is what was done. A bulk
// proposal's says, too, how many were refused for the hour's proposals
// made (Limit), as not replayed (Unreplayed), not in effect (Absent), as
// having that for already (Same), as having no suggested for (NoSuggest),
// and which proposals it made (Made), to link to them (Href); Tries, how
// many weren't read as the reader had asked for as many as they may in an
// hour; Late, how many weren't tried as the time for the request was up.
type bulkResult struct {
	Kind                                   string
	Done, Theirs, Refused, Already, Failed int
	Untried, Editors, Admins               int
	Limit, Unreplayed, Absent, Same        int
	NoSuggest, Tries, Late                 int
	None                                   bool
	Made                                   []int64
	Href                                   string
}

// bulkParams are the parameters a bulk write's result is said by.
var bulkParams = []string{"bulk", "done", "theirs", "refused", "already", "failed", "untried", "editors", "admins",
	"limit", "unreplayed", "absent", "same", "nosuggest", "tries", "late", "made", "saved"}

// bulkOf is the result a page was sent back with, read within bounds:
// nil when there is none, or what is there isn't one.
func bulkOf(q url.Values) *bulkResult {
	if !slices.Contains(bulkKinds, q.Get("bulk")) {
		return nil
	}
	n := func(k string) (int, bool) {
		v := q.Get(k)
		if v == "" {
			return 0, true
		}
		x, err := strconv.Atoi(v)
		return x, err == nil && x >= 0 && x <= maxBulk
	}
	b := bulkResult{Kind: q.Get("bulk")}
	var ok [15]bool
	b.Done, ok[0] = n("done")
	b.Theirs, ok[1] = n("theirs")
	b.Refused, ok[2] = n("refused")
	b.Already, ok[3] = n("already")
	b.Failed, ok[4] = n("failed")
	b.Untried, ok[5] = n("untried")
	b.Editors, ok[6] = n("editors")
	b.Limit, ok[7] = n("limit")
	b.Unreplayed, ok[8] = n("unreplayed")
	b.Absent, ok[9] = n("absent")
	b.Same, ok[10] = n("same")
	b.NoSuggest, ok[11] = n("nosuggest")
	b.Tries, ok[12] = n("tries")
	b.Late, ok[13] = n("late")
	b.Admins, ok[14] = n("admins")
	all := b.Done + b.Theirs + b.Refused + b.Already + b.Failed + b.Untried + b.Editors + b.Admins + b.Limit + b.Unreplayed + b.Absent + b.Same + b.NoSuggest + b.Tries + b.Late
	if slices.Contains(ok[:], false) || all > maxBulk {
		return nil
	}
	// The proposals made, each once, as many as were made at most: a
	// bulk proposal's alone.
	for _, v := range q["made"] {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 || b.Kind != "propose" || len(b.Made) == maxPropose {
			return nil
		}
		if !slices.Contains(b.Made, id) {
			b.Made = append(b.Made, id)
		}
	}
	if len(b.Made) > b.Done {
		return nil
	}
	b.None = all == 0
	return &b
}

// bulkBack is where a bulk write goes back to: the page it came from,
// back, when it is a page of path on this server, else path, with what was
// done said in its query.
func bulkBack(back, path, kind string, b bulkResult) string {
	u, err := url.Parse(safeBack(back, path))
	if err != nil || u.Path != path {
		u = &url.URL{Path: path}
	}
	q := u.Query()
	for _, k := range bulkParams {
		q.Del(k)
	}
	q.Set("bulk", kind)
	for k, n := range map[string]int{"done": b.Done, "theirs": b.Theirs, "refused": b.Refused, "already": b.Already, "failed": b.Failed, "untried": b.Untried, "editors": b.Editors, "admins": b.Admins,
		"limit": b.Limit, "unreplayed": b.Unreplayed, "absent": b.Absent, "same": b.Same, "nosuggest": b.NoSuggest, "tries": b.Tries, "late": b.Late} {
		if n > 0 {
			q.Set(k, strconv.Itoa(n))
		}
	}
	for _, id := range b.Made {
		q.Add("made", strconv.FormatInt(id, 10))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// picked are the values a form picked, each once as it is without the
// spaces around it, at most maxBulk of them (ok false past that), the empty
// ones left out.
func picked(vs []string) ([]string, bool) {
	var out []string
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			if len(out) == maxBulk {
				return nil, false
			}
			out = append(out, v)
		}
	}
	return out, true
}

// bulkCount adds a write's outcome to a result: done, the reader's team's
// not, or refused for what it is (what the ledger refuses as invalid, or
// what isn't there), and the rest go on. An error of another kind (the
// writers' turn waited for too long, a database that stopped answering,
// a lead lost) would be the same for the rest: it is counted failed, and
// logged once, as an error page would log it, and stop reports true: the
// write stops there, and goes back to the list it came from, which says
// how many weren't tried. A bulk write never ends on an error page.
func (s *Server) bulkCount(b *bulkResult, r *http.Request, err error) (stop bool) {
	var inv ledger.ErrInvalid
	switch {
	case err == nil:
		b.Done++
	case errors.Is(err, ledger.ErrNotYourTeam):
		b.Theirs++
	case errors.Is(err, ledger.ErrRuleTeam):
		b.Admins++
	case errors.As(err, &inv), errors.Is(err, ledger.ErrNotFound), errors.Is(err, ledger.ErrFiringChanged), errors.Is(err, ledger.ErrTooOld),
		errors.Is(err, ledger.ErrSaidUnrelated):
		// What it is (a firing changed since the page was read, older than
		// an editor's 14 days, said unrelated): refused, the rest go on.
		b.Refused++
	default:
		b.Failed++
		if !errors.Is(err, context.Canceled) {
			s.log.Error("serving", "path", r.URL.Path, "err", err)
		}
		return true
	}
	return false
}

// bulkRules is the rules list's bulk write: for each rule picked, the task
// its page's "Add a task" makes (to tune it, its team's), or its note with
// the team, or what is to become of it, set, the rest as it is: the
// note's form, with what the rule's page shows in it.
func (s *Server) bulkRules(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	rules, ok := picked(r.PostForm["rule"])
	if !ok {
		s.oops(w, r, bad("at most %d rules at a time: pick fewer", maxBulk))
		return
	}
	ctx := r.Context()
	do := r.PostFormValue("do")
	var team int64
	status := r.PostFormValue("status")
	switch do {
	case "propose":
		s.bulkPropose(w, r, rules)
		return
	case "task":
	case "team":
		team = formInt(r, "team")
		if team != 0 {
			if _, err := s.teamByID(ctx, team); err != nil {
				s.oops(w, r, bad("no such team"))
				return
			}
		}
	case "status":
		if status != "" && !slices.Contains(ledger.Statuses, status) {
			s.oops(w, r, bad("status %q: want keep, tune, retire or none", status))
			return
		}
	default:
		s.oops(w, r, bad("what to do with the rules picked: a task, a team, a disposition or a proposal"))
		return
	}
	o, err := s.owners(ctx)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	var res bulkResult
	if _, limited := scoped(r); limited && do == "team" {
		// Moving a rule into a team or out of one is an editor's, whichever
		// team's (ledger.PutNote): a team's editor's are refused, each,
		// for that, not as another team's.
		res.Editors = len(rules)
		back(w, r, bulkBack(r.PostFormValue("back"), "/rules", do, res))
		return
	}
	by, lg := s.user(r), lang(r)
	for i, rule := range rules {
		var err error
		switch do {
		case "task":
			// As "Add a task" on its page, and as the task's form takes it;
			// but a rule with a task to tune it still open has one already.
			if err = s.ruleInScope(r, rule); err != nil {
				break
			}
			var open bool
			if open, err = s.tuning(ctx, rule); err == nil && open {
				res.Already++
				continue
			}
			if err == nil {
				_, err = s.l.PutTask(ctx, ledger.Task{Title: tr(lg, "Tune %s", rule), Kind: "tune", Rule: rule, TeamID: o.rule[rule]}, by)
			}
		default:
			// Its note read just before it is written, as its form shows
			// it just before it is sent: a change made to another's
			// meanwhile is kept.
			if err = s.ruleInScope(r, rule); err != nil {
				break
			}
			var n ledger.Note
			if n, err = s.l.NoteOf(ctx, rule); err != nil {
				break
			}
			if do == "team" {
				n.TeamID = team
			} else {
				n.Status = status
			}
			err = s.l.PutNote(ctx, n, by)
		}
		if s.bulkCount(&res, r, err) {
			res.Untried = len(rules) - i - 1
			break
		}
	}
	if do != "task" && res.Done > 0 {
		s.poke() // who owns a rule may have changed: a team's windows are judged again
	}
	back(w, r, bulkBack(r.PostFormValue("back"), "/rules", do, res))
}

// tuning reports whether a rule has a task to tune it still open, or being
// done.
func (s *Server) tuning(ctx context.Context, rule string) (bool, error) {
	ts, err := s.l.Tasks(ctx, ledger.TaskQuery{Rule: rule, Status: []string{"open", "doing"}, Limit: 500})
	return slices.ContainsFunc(ts, func(t ledger.Task) bool { return t.Kind == "tune" }), err
}

// bulkReal is the firings' bulk write: each firing picked that caught
// nothing written down as an incident, as its own "This was real" does;
// one that has caught something by its turn, one picked before it among
// them, is left as it is, and counted.
func (s *Server) bulkReal(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	vs, ok := picked(r.PostForm["firing"])
	if !ok {
		s.oops(w, r, bad("at most %d firings at a time: pick fewer", maxBulk))
		return
	}
	var ids []ledger.FiringKey
	for _, v := range vs {
		k, err := firingRef(v)
		if err != nil {
			s.oops(w, r, err)
			return
		}
		ids = append(ids, k)
	}
	var res bulkResult
	for i, id := range ids {
		made, _, err := s.realOne(r, id)
		if err == nil && made == "" {
			res.Already++
			continue
		}
		if s.bulkCount(&res, r, err) {
			res.Untried = len(ids) - i - 1
			break
		}
	}
	back(w, r, bulkBack(r.PostFormValue("back"), "/firings", "real", res))
}

// bulkView is what a list's bulk form offers the reader: May, whether
// they may use it at all; Team, whether they may set a rule's team; Teams,
// the teams to pick from; Result, what the last bulk write did, said once.
// What they may not do is shown disabled, with why, as offOf says it: the
// server is read-only, no one is signed in, or editors only. Propose says
// they may propose for the rules picked, an editor's; ProposeWhy, why no
// one may, when it is no one's role.
type bulkView struct {
	May        bool
	Team       bool
	Propose    bool
	ProposeWhy string
	Teams      []ledger.Team
	Result     *bulkResult
	Back       string
}

// bulkFor is what a bulk form offers the reader of r: all to an editor;
// to a team's editor, what their team's rules are, not their team.
// writers says who may use it: "editor", or "team" for a team's editors too.
func (s *Server) bulkFor(r *http.Request, writers string) bulkView {
	var v bulkView
	switch role := s.role(r); {
	case role >= editor:
		v.May, v.Team = true, true
	case writers == "team" && len(s.editsTeams(r)) > 0:
		v.May = true
	}
	v.Result = bulkOf(r.URL.Query())
	return v
}
