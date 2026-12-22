package serve

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
)

// askAs sends a form as someone, from this site, with more headers.
func formWith(h http.Handler, path string, form url.Values, who string, header map[string]string) (int, string) {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("X-Forwarded-Email", who)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// rolesAudit is a server whose people are the ones a roles audit walks: boss,
// an admin; ed, an editor of every team; sam, an editor of search; pat, an
// editor of payments (as bulkServer has him); cy, an approver who edits nothing; vi, who may look.
func rolesAudit(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	ctx := context.Background()
	s, _, search := bulkServer(t, func(c *Config) {
		c.Changes, c.ChangesToken = true, tokenFile(t, changesToken)
		c.Approvers = []string{"user:" + cy, "user:boss@example.com"}
	})
	if _, err := s.l.PutGrant(ctx, ledger.Grant{Who: "user:sam@example.com", TeamID: search}, "boss"); err != nil {
		t.Fatal(err)
	}
	return s, s.Handler()
}

// A team's editor is told what they may, by the same check the write uses:
// the header's "Propose a change" is a link on their team's rule and
// disabled, naming the team, on another's; the account menu says which team
// they edit, and approver when they are one; a refusal names the team, who
// to ask, and the way back.
func TestTeamEditorIsToldWhatTheyMay(t *testing.T) {
	parallel(t)
	s, h := rolesAudit(t)
	_ = s
	propose := `Propose a change</a>`
	_, body := getAs(t, h, "/rules/SearchErrors", "sam@example.com")
	if !strings.Contains(body, propose) || strings.Contains(body, `disabled aria-describedby="rule-why-1">Propose a change`) {
		t.Errorf("an editor of search can't propose a change to a rule of search's:\n%s", between(body, `class="rule-actions"`, "</p>"))
	}
	if !strings.Contains(body, `<li class="role">editor of search</li>`) {
		t.Errorf("the account menu doesn't say sam edits search:\n%s", between(body, `class="role"`, "</li>"))
	}
	_, body = getAs(t, h, "/rules/SearchErrors", "pat@example.com")
	if strings.Contains(body, propose) || !strings.Contains(body, "Only <bdi>search</bdi>&#39;s editors") || !strings.Contains(body, `<li class="role">editor of payments</li>`) {
		t.Errorf("an editor of payments isn't told only search's editors may propose to its rule:\n%s", between(body, `class="rule-actions"`, "</p>"))
	}
	// The write agrees: sam's is let through, pat's is refused, naming the
	// team and who to ask, and linking back to where they were.
	form := url.Values{"rule": {"SearchErrors"}, "kind": {"for"}, "for": {"15m"}}
	if code, body, _ := ui(t, h, http.MethodPost, "/proposals", "sam@example.com", "same-origin", form); code == http.StatusForbidden {
		t.Errorf("proposing as the editor of its team: %d\n%s", code, body)
	}
	form.Set("back", "/rules/SearchErrors?tab=proposals")
	code, body := formWith(h, "/proposals", form, "pat@example.com", nil)
	for _, want := range []string{"Only an editor of search, or an admin, can change this.", "Ask an admin: boss@example.com.", `href="/rules/SearchErrors?tab=proposals">Back to where you were`} {
		if code != http.StatusForbidden || !strings.Contains(body, want) {
			t.Errorf("the refusal (%d) doesn't say %q:\n%s", code, want, between(body, "<h1>", "</main>"))
		}
	}
	// Whoever is an approver says so in the menu.
	_, body = getAs(t, h, "/", cy)
	if !strings.Contains(body, `<li class="role">viewer, approver</li>`) {
		t.Errorf("an approver who edits nothing isn't one in the menu:\n%s", between(body, `class="role"`, "</li>"))
	}
}

// A firing said real is an editor of every team's: a team's editor is told
// so, not "Editors only" while the rest of the row works.
func TestTeamEditorRealIsEveryTeams(t *testing.T) {
	parallel(t)
	s, h := rolesAudit(t)
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	keep(t, s, day, day.Add(24*time.Hour), []firing.Firing{{Rule: "SearchErrors", Start: day.Add(8 * time.Hour), End: day.Add(9 * time.Hour), Labels: map[string]string{"service": "search"}}})
	_, body := getAs(t, h, "/firings?day=2026-11-01&team=", "sam@example.com")
	if strings.Contains(body, `>Editors only<`) || !strings.Contains(body, "Editors of every team only") {
		t.Errorf("a team's editor isn't told that saying a firing real is for editors of every team:\n%s", body)
	}
}

// An approver may comment on a proposal they may approve, with no editor's
// role; whoever may not is refused. The page says who may approve it, by
// name, to anyone; and the sidebar's count of proposals to approve is of
// those the reader may approve: not a viewer's, nor a signed-out reader's,
// nor the proposer's own.
func TestApproverCommentsAndCounts(t *testing.T) {
	parallel(t)
	const dee = "dee@example.com"
	s, _ := changesServer(t, func(c *Config) { c.Editors = []string{bo} })
	h := s.Handler()
	id := proposeAs(t, h, bo, "15m")
	_, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), cy, "", nil)
	if !strings.Contains(page, `<form method="post" action="/comments"`) {
		t.Errorf("an approver has no box to comment on a proposal:\n%s", between(page, `id="comments"`, "</section>"))
	}
	comment := url.Values{"on": {"proposal"}, "key": {itoa(id)}, "body": {"Read the backtest: fine by me."}}
	if code, body, _ := ui(t, h, http.MethodPost, "/comments", cy, "same-origin", comment); code != http.StatusSeeOther {
		t.Errorf("an approver commenting on a proposal: %d\n%s", code, body)
	}
	for _, c := range []struct {
		who  string
		form url.Values
	}{
		{dee, comment},
		{"", comment},
		{cy, url.Values{"on": {"rule"}, "key": {"Errors"}, "body": {"x"}}},
	} {
		if code, _, _ := ui(t, h, http.MethodPost, "/comments", c.who, "same-origin", c.form); code != http.StatusForbidden {
			t.Errorf("%q commenting on %s: %d, not refused", c.who, c.form.Get("on"), code)
		}
	}
	if _, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), dee, "", nil); strings.Contains(page, `<form method="post" action="/comments"`) ||
		!strings.Contains(page, "Waiting for an approver: ana@example.com, cy@example.com") {
		t.Errorf("a viewer has a comment box, or isn't told whom to ask:\n%s", between(page, `id="approval"`, "</section>"))
	}
	// The count: bo's own proposal is ana's and cy's to approve, and no one
	// else's, bo's included.
	count := func(who string) string {
		_, body, _ := ui(t, h, http.MethodGet, "/", who, "", nil)
		return between(between(body, `href="/proposals"`, "</a>"), `<span class="count"`, "</span>")
	}
	for who, want := range map[string]string{ana: ` aria-hidden="true">1`, cy: ` aria-hidden="true">1`, bo: "", dee: "", "": ""} {
		if got := count(who); got != want {
			t.Errorf("%q sees %q to approve, not %q", who, got, want)
		}
	}
	// Approved, it waits for no one.
	if code, body := approve(t, h, id, cy); code != http.StatusSeeOther {
		t.Fatalf("approving: %d\n%s", code, body)
	}
	if got := count(ana); got != "" {
		t.Errorf("ana sees %q to approve of one approved", got)
	}
}

// The proposals list says what each row changed, as the page of the rule in
// effect would: an applied change keeps its old value ("2m → 15m", from its
// diff, the rule it was made against no longer in effect), and an undo says
// which change it undoes.
func TestProposalListKeepsHistory(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := changesServer(t, nil)
	h, port := s.Handler(), s.IncidentsHandler()
	id := proposeFor(t, h, "15m")
	file := filepath.Join(dir, "shop.yaml")
	if code, body := approve(t, h, id, ana); code != http.StatusSeeOther {
		t.Fatalf("approving: %d %s", code, body)
	}
	s.jobs(ctx, false)
	for _, st := range []string{"opened", "merged"} {
		if code, body := recipe(t, port, http.MethodPatch, "/api/v1/changes/"+itoa(id), changesToken, map[string]string{"state": st, "link": "https://git.example/shop/pull/7"}); code != 200 {
			t.Fatalf("%s: %d %s", st, code, body)
		}
	}
	p := state(t, s, id)
	os.WriteFile(file, []byte(p.Document), 0o644)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	if p = state(t, s, id); p.State != ledger.StateApplied {
		t.Fatalf("read back: %+v", p)
	}
	_, list, _ := ui(t, h, http.MethodGet, "/proposals?state=all", ana, "", nil)
	if want := `&#34;for&#34; <bdi>2m</bdi> → <bdi>15m</bdi>`; !strings.Contains(list, want) {
		t.Errorf("an applied change doesn't keep its old value:\n%s", between(list, "<tbody>", "</tbody>"))
	}
	key := keyFor(t, h, id, ana, "undo")
	code, _, hd := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/undo", ana, "same-origin", url.Values{"key": {key}, "read": {"1"}})
	if code != http.StatusSeeOther {
		t.Fatalf("undo: %d", code)
	}
	_, list, _ = ui(t, h, http.MethodGet, "/proposals?state=all", ana, "", nil)
	if strings.Contains(list, "undoing #0") || !strings.Contains(list, "undoing #"+itoa(id)) {
		t.Errorf("an undo (%s) doesn't say which change it undoes:\n%s", hd.Get("Location"), between(list, "<tbody>", "</tbody>"))
	}
}

// diffFor reads the "for" a diff takes away, in a rule file's or Grafana's.
func TestDiffFor(t *testing.T) {
	parallel(t)
	for diff, want := range map[string]time.Duration{
		"@@\n-        for: 5m\n+        for: 15m\n":                  5 * time.Minute,
		"@@\n- for: 1h30m\n+ for: 15m\n":                             90 * time.Minute,
		`@@` + "\n" + `-  "for": "10m",` + "\n+  \"for\": \"1m\",\n": 10 * time.Minute,
		"@@\n+        for: 15m\n":                                    0,
		"@@\n-        for: soon\n":                                   0,
		"":                                                           0,
	} {
		got, ok := diffFor(diff)
		if got != want || ok != (want > 0) {
			t.Errorf("%q: %v %v, want %v", diff, got, ok, want)
		}
	}
}

// nothingHistory is history that answers every query with no series.
type nothingHistory struct{ replay.History }

func (nothingHistory) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]prom.Series, error) {
	return nil, nil
}

// A backtest whose metrics history returned nothing doesn't say, as fact,
// that neither version fired when the ledger has firings of the rule over
// its span: it says the history returned nothing, and the next step: Backtest
// again, to an editor; to an approver who can't, that an editor can.
func TestBacktestOfNothingSaysWhatTheLedgerHas(t *testing.T) {
	parallel(t)
	s, _ := changesServer(t, func(c *Config) { c.Editors = []string{bo} })
	s.h = nothingHistory{History: s.h}
	s.approveUntold = false // as it is served
	day := s.l.Midnight(s.l.Day(now.Add(-3 * 24 * time.Hour)))
	var fs []firing.Firing
	for i := 0; i < 3; i++ {
		at := day.Add(time.Duration(i) * 2 * time.Hour)
		fs = append(fs, firing.Firing{Rule: "Errors", Start: at, End: at.Add(10 * time.Minute), Labels: map[string]string{"service": "checkout"}})
	}
	keep(t, s, day, day.Add(24*time.Hour), fs)
	h := s.Handler()
	id := proposeFor(t, h, "15m")
	for _, c := range []struct{ who, want string }{
		{bo, `<button class="quiet-button">Backtest again</button>`},
		{cy, `An editor can backtest it again`},
	} {
		_, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), c.who, "", nil)
		if !strings.Contains(page, "The metrics history returned nothing for this expression from") || !strings.Contains(page, "though the ledger has 21 firings of the rule over it: check the data source&#39;s retention.") ||
			strings.Contains(page, "Neither version fired") || !strings.Contains(page, c.want) {
			t.Errorf("%s: the backtest of nothing isn't worded as what it is, with %q:\n%s", c.who, c.want, between(page, `id="backtest"`, "</section>"))
		}
	}
}

// A missed incident's page ends in something to do: "for" 3m is proposed on
// the rule that nearly caught it (the form of the rule's proposals tab,
// begun with it, that remembers the incident), the rule says by name what it
// nearly caught, a task about it is its rule's team's, a team's editor acts
// on their team's, and where nothing fired the rules about it are listed,
// with a new rule proposed for it.
func TestMissedIncidentRetro(t *testing.T) {
	parallel(t)
	if testing.Short() {
		t.Skip("short")
	}
	ctx := context.Background()
	s := demoServer(t)
	s.cfg.UserHeader, s.cfg.Admins = "X-Forwarded-Email", []string{"boss@example.com"}
	teams, err := s.l.Teams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var search, platform int64
	for _, tm := range teams {
		switch tm.Name {
		case "search":
			search = tm.ID
		case "platform":
			platform = tm.ID
		}
	}
	for who, team := range map[string]int64{"sam@example.com": search, "pia@example.com": platform} {
		if _, err := s.l.PutGrant(ctx, ledger.Grant{Who: "user:" + who, TeamID: team}, "boss"); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()
	propose := `<input type="hidden" name="from" value="near miss"><input type="hidden" name="incident" value="INC-110"><input type="hidden" name="for" value="3m"><button>Propose it<span class="vh">: <bdi>SearchErrors</bdi></span></button>`
	task := `href="/tasks?incident=INC-110&amp;kind=tune&amp;rule=SearchErrors&amp;team=search&amp;title=Make&#43;SearchErrors&#43;catch&#43;INC-110#add">Make a task<span class="vh">: make SearchErrors catch INC-110</span></a>`
	for _, who := range []string{"boss@example.com", "sam@example.com"} {
		_, body := getAs(t, h, "/incidents/INC-110", who)
		if !strings.Contains(body, propose) || !strings.Contains(body, task) {
			t.Errorf("%s: the missed incident doesn't offer to propose the for, or a task of the rule's team:\n%s", who, between(body, `class="v-do"`, "</div>"))
		}
	}
	for _, who := range []string{"pia@example.com", "vi@example.com"} {
		_, body := getAs(t, h, "/incidents/INC-110", who)
		if strings.Contains(body, propose) || !strings.Contains(body, `disabled aria-describedby="near-why-0">Propose it`) {
			t.Errorf("%s: proposing a change to another team's rule isn't disabled:\n%s", who, between(body, `class="v-do"`, "</div>"))
		}
	}
	// The link goes where the form is begun, and keeps the incident.
	_, body := getAs(t, h, "/rules/SearchErrors?tab=proposals&for=3m&incident=INC-110", "sam@example.com")
	for _, want := range []string{`name="for" required maxlength="20" value="3m"`, `name="from" value="near miss"><input type="hidden" name="incident" value="INC-110"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the proposals tab isn't begun with the for and its incident: no %s", want)
		}
	}
	// The rule says what it nearly caught, by name, and has its team though
	// it never fired.
	_, body = getAs(t, h, "/rules/SearchErrors", "boss@example.com")
	if !strings.Contains(body, `1 nearly caught: <a href="/incidents/INC-110"><bdi>INC-110</bdi></a>, with for 3m`) || !strings.Contains(body, `<span class="k">Team</span> <bdi>search</bdi>`) {
		t.Errorf("the rule doesn't say what it nearly caught, or whose it is:\n%s", between(body, `class="rule-facts"`, "</ul>"))
	}
	// Where nothing fired: the rules about it, and a new rule for it, to
	// whoever may; no team in the demo owns it (by a label), so no team's
	// editor does.
	for _, c := range []struct {
		who string
		may bool
	}{{"boss@example.com", true}, {"pia@example.com", false}, {"vi@example.com", false}} {
		_, body := getAs(t, h, "/incidents/INC-105", c.who)
		if !strings.Contains(body, `<a href="/rules/DNSErrors"><bdi>DNSErrors</bdi></a>`) {
			t.Errorf("%s: INC-105 doesn't list the rules about it", c.who)
		}
		if has := strings.Contains(body, `href="/proposals/new?incident=INC-105">Propose a rule that catches INC-105</a>`); has != c.may {
			t.Errorf("%s: may propose a rule for INC-105: %v, not %v", c.who, has, c.may)
		}
	}
}

// TestRolesServe serves the demo's ledger as five people, each under a path
// of their own (/boss, /sam, /pia, /cy, /vi: an admin, the editor of search,
// the editor of platform, an approver and one who may look), to look at what
// each is told; it runs only with LAPILLI_ROLES_SERVE=127.0.0.1:PORT, and
// is stopped by killing the test.
func TestRolesServe(t *testing.T) {
	parallel(t)
	addr := serveAddr(t, "LAPILLI_ROLES_SERVE")
	ctx := context.Background()
	s := demoServer(t)
	s.cfg.AllowedHosts = append(s.cfg.AllowedHosts, "host.docker.internal")
	s.cfg.UserHeader, s.cfg.Admins, s.cfg.Changes = "X-Forwarded-Email", []string{"boss@example.com"}, true
	s.cfg.Approvers = []string{"user:cy@example.com", "user:boss@example.com"}
	teams, err := s.l.Teams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tm := range teams {
		who := map[string]string{"search": "sam@example.com", "platform": "pia@example.com"}[tm.Name]
		if who == "" {
			continue
		}
		if _, err := s.l.PutGrant(ctx, ledger.Grant{Who: "user:" + who, TeamID: tm.ID}, "boss"); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /roles-ready", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "roles ready\n") })
	for _, who := range []string{"boss", "sam", "pia", "cy", "vi"} {
		mux.Handle("/"+who+"/", http.StripPrefix("/"+who, namedAs(s.Handler(), who+"@example.com")))
	}
	mux.Handle("/", s.Handler()) // the static files, and whoever no one named
	serveTest(t, s, addr, mux)
}

// bodyCounter gives n bytes of a form's value and counts what was read.
type bodyCounter struct {
	left, read int
}

func (c *bodyCounter) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, io.EOF
	}
	n := min(len(p), c.left)
	for i := range p[:n] {
		p[i] = 'a'
	}
	c.left -= n
	c.read += n
	return n, nil
}

// Someone refused a write is refused without their body read: a viewer's or
// a stranger's POST of 8 MB to a comment, a task or a proposal is answered
// 403 having read no more than the limit (1 MB), and a refusal of an
// editor of another team's, who is let to the handler, reads no more
// either.
func TestRefusedWriteReadsNoMoreThanTheLimit(t *testing.T) {
	parallel(t)
	s, h := rolesAudit(t)
	_ = s
	const huge = 8 << 20
	for _, who := range []string{"", "vi@example.com", "pat@example.com"} {
		for _, path := range []string{"/comments", "/tasks", "/proposals"} {
			body := &bodyCounter{left: huge}
			r := httptest.NewRequest(http.MethodPost, path, io.MultiReader(strings.NewReader("rule=SearchErrors&on=rule&key=SearchErrors&title=x&junk="), body))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			if who != "" {
				r.Header.Set("X-Forwarded-Email", who)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden && w.Code != http.StatusBadRequest {
				t.Errorf("%q posting 8 MB to %s: %d, want a refusal", who, path, w.Code)
			}
			if body.read > 1<<20 {
				t.Errorf("%q posting to %s: %d bytes of the body read, over the 1 MB limit", who, path, body.read)
			}
		}
	}
}

// A comment is deleted by the path's ID alone: an approver who may comment on
// a proposal can't delete their own comment of something else by sending the ID of
// one on a proposal in the form.
func TestDeleteCommentIsOfThePathsID(t *testing.T) {
	parallel(t)
	s, _ := changesServer(t, func(c *Config) { c.Editors = []string{bo} })
	h := s.Handler()
	id := proposeAs(t, h, bo, "15m")
	mine := url.Values{"on": {"proposal"}, "key": {itoa(id)}, "body": {"fine by me"}}
	if code, body, _ := ui(t, h, http.MethodPost, "/comments", cy, "same-origin", mine); code != http.StatusSeeOther {
		t.Fatalf("an approver commenting on a proposal: %d\n%s", code, body)
	}
	// cy wrote this while they edited, and edits no more.
	if _, err := s.l.PutComment(context.Background(), ledger.Comment{On: "rule", Key: "Errors", Body: "a rule's"}, cy); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	props, err := s.l.Comments(ctx, "proposal", itoa(id))
	rules, err2 := s.l.Comments(ctx, "rule", "Errors")
	if err != nil || err2 != nil || len(props) != 1 || len(rules) != 1 {
		t.Fatalf("comments: %v %v, %v %v", props, err, rules, err2)
	}
	onProposal, onRule := props[0].ID, rules[0].ID
	code, _, _ := ui(t, h, http.MethodPost, "/comments/"+itoa(onRule)+"/delete", cy, "same-origin", url.Values{"id": {itoa(onProposal)}})
	if code != http.StatusForbidden {
		t.Errorf("an approver deleting a comment on a rule by sending a proposal comment's id: %d, not refused", code)
	}
	if left, _ := s.l.Comments(ctx, "rule", "Errors"); len(left) != 1 {
		t.Errorf("%d comments left on the rule, it was deleted", len(left))
	}
}

// Mine and the order by due date are asked of the ledger before its limit of
// 300: a reader's oldest task, and the soonest due among many, are on the
// page though 310 others were changed since.
func TestMineAndDueSeeBeyondTheNewest300(t *testing.T) {
	parallel(t)
	s, h := rolesAudit(t)
	ctx := context.Background()
	put := func(title, who string, due time.Time) {
		t.Helper()
		if _, err := s.l.PutTask(ctx, ledger.Task{Title: title, Kind: "tune", Status: "open", Assignee: who, Due: due}, "boss"); err != nil {
			t.Fatal(err)
		}
	}
	put("zz-sams-oldest", "Sam", time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	put("zz-soonest-due", "ed", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	for i := range 310 {
		put("other-"+itoa(int64(i)), "ed", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	}
	_, body := getAs(t, h, "/tasks?team=&mine=1", "sam@example.com")
	if !strings.Contains(body, "zz-sams-oldest") || strings.Contains(body, "other-") {
		t.Errorf("Mine doesn't list sam's oldest task, or lists another's:\n%s", between(body, "<main", "</main>"))
	}
	_, body = getAs(t, h, "/tasks?team=&sort=due", "sam@example.com")
	if !strings.Contains(body, "zz-soonest-due") || strings.Index(body, "zz-soonest-due") > strings.Index(body, "zz-sams-oldest") {
		t.Errorf("sorting by due date doesn't put the soonest due first, beyond the newest 300")
	}
}

// A team's editor makes a task of their team's proposal, as they may add a
// task about its rule: the button is a form, and the write is let through; an
// editor of another team is shown it disabled, naming the team, and refused
// under a heading in words. A page refused says it can't be opened.
func TestTeamEditorMakesTheirProposalATask(t *testing.T) {
	parallel(t)
	_, h := rolesAudit(t)
	form := url.Values{"rule": {"SearchErrors"}, "kind": {"for"}, "for": {"15m"}}
	code, body, hd := ui(t, h, http.MethodPost, "/proposals", "sam@example.com", "same-origin", form)
	if code != http.StatusSeeOther {
		t.Fatalf("proposing: %d\n%s", code, body)
	}
	page := hd.Get("Location")
	_, body, _ = ui(t, h, http.MethodGet, page, "sam@example.com", "", nil)
	if !strings.Contains(body, `action="`+page+`/task"`) || strings.Contains(body, "Editors only") {
		t.Errorf("an editor of search can't make search's proposal a task:\n%s", between(body, `Make it a task`, "</div>"))
	}
	_, body, _ = ui(t, h, http.MethodGet, page, "pat@example.com", "", nil)
	if strings.Contains(body, `action="`+page+`/task"`) || !strings.Contains(body, "Only <bdi>search</bdi>&#39;s editors") {
		t.Errorf("an editor of payments is not told only search's editors make it a task:\n%s", between(body, `Make it a task`, "</div>"))
	}
	code, body, _ = ui(t, h, http.MethodPost, page+"/task", "pat@example.com", "same-origin", url.Values{})
	if code != http.StatusForbidden || !strings.Contains(body, "<h1>Not allowed</h1>") {
		t.Errorf("an editor of payments making search's proposal a task: %d\n%s", code, between(body, "<h1>", "</main>"))
	}
	if code, body, _ = ui(t, h, http.MethodPost, page+"/task", "sam@example.com", "same-origin", url.Values{}); code != http.StatusSeeOther {
		t.Errorf("an editor of search making search's proposal a task: %d\n%s", code, body)
	}
	_, body, _ = ui(t, h, http.MethodGet, page, "sam@example.com", "", nil)
	if !strings.Contains(body, `href="/tasks/`) {
		t.Errorf("the proposal has no task after it:\n%s", between(body, `Task #`, "</div>"))
	}
	code, body, _ = ui(t, h, http.MethodGet, "/roles", "cy@example.com", "", nil)
	if code != http.StatusForbidden || !strings.Contains(body, "only an admin can open this page") || strings.Contains(body, "can change this") {
		t.Errorf("a viewer opening the roles page: %d\n%s", code, between(body, "<h1>", "</main>"))
	}
}

// A reader who may approve a proposal is told "You can approve it.", with the
// others who can after it, and is left out of the names; one who may not is
// told whom to ask.
func TestApproverIsToldTheyMayApprove(t *testing.T) {
	parallel(t)
	s, _ := changesServer(t, func(c *Config) { c.Editors = []string{bo} })
	h := s.Handler()
	id := proposeAs(t, h, bo, "15m")
	if p := approval(t, h, id, cy); !strings.Contains(p, "You can approve it. Others who can: ana@example.com</p>") || strings.Contains(p, "Waiting for an approver") {
		t.Errorf("an approver isn't told they may approve it:\n%s", p)
	}
	if p := approval(t, h, id, "dee@example.com"); !strings.Contains(p, "Waiting for an approver: ana@example.com, cy@example.com</p>") || strings.Contains(p, "You can approve it") {
		t.Errorf("one who may not approve it isn't told whom to ask:\n%s", p)
	}
}

// A task form with several mistakes tells them in the order of the form's
// fields, and the notice and the page's title give how many, in the reader's
// language, with the singular for one.
func TestTaskFormMistakesAreInTheFormsOrderAndCounted(t *testing.T) {
	parallel(t)
	_, h := flowServer(t)
	post := func(lang string, form url.Values) string {
		r := httptest.NewRequest(http.MethodPost, "/tasks", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d\n%s", lang, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	// A bad date, a bad link and no title: the form has the title first, the
	// date, then the link.
	body := post("en", url.Values{"kind": {"tune"}, "due": {"soon"}, "link": {"ftp://x.example/y"}})
	list := between(body, `id="form-errors"`, "</ul>")
	at := func(s string) int { return strings.Index(list, s) }
	if !(at(">Title<") >= 0 && at(">Title<") < at(">Due<") && at(">Due<") < at(">Issue in a tracker<")) {
		t.Errorf("the mistakes are not in the order of the form:\n%s", list)
	}
	if !strings.Contains(between(body, `id="notice"`, "</p>"), "Nothing was saved. 3 mistakes: ") || !strings.Contains(body, "<title>Error: 3 mistakes · ") {
		t.Errorf("the notice and the title don't give the count:\n%s", between(body, "<title>", "</title>"))
	}
	body = post("en", url.Values{"kind": {"tune"}, "title": {"x"}, "link": {"ftp://x.example/y"}})
	if !strings.Contains(body, "<title>Error: 1 mistake · ") {
		t.Errorf("one mistake isn't said in the singular:\n%s", between(body, "<title>", "</title>"))
	}
	if body = post("ko", url.Values{"kind": {"tune"}, "due": {"soon"}, "link": {"ftp://x.example/y"}}); !strings.Contains(body, "아무것도 저장하지 않았어요. 오류 3개: ") || strings.Contains(body, "저장되지 않았어요") {
		t.Errorf("Korean says it two ways, or gives no count:\n%s", between(body, `id="notice"`, "</p>"))
	}
}

// The task form offers each person once, by the name they sign in with, and
// says "pick one" only where it offers names.
func TestTaskAssigneeOffersEachPersonOnce(t *testing.T) {
	parallel(t)
	_, h := rolesAudit(t)
	_, body := getAs(t, h, "/tasks", "sam@example.com")
	list := between(body, `<datalist id="f-people">`, "</datalist>")
	if !strings.Contains(list, `"boss@example.com"`) || strings.Contains(list, `"boss"`) {
		t.Errorf("boss is not offered once, by the name they sign in with:\n%s", list)
	}
	if !strings.Contains(body, "pick one, or type another") {
		t.Errorf("the hint doesn't say to pick one, with names offered")
	}
	s, _ := changesServer(t, nil)
	s.cfg.UserHeader, s.cfg.Editors, s.cfg.Admins, s.cfg.EveryoneAdmin = "", nil, nil, true
	s.in = nil
	if _, body, _ = ui(t, s.Handler(), http.MethodGet, "/tasks", "", "", nil); strings.Contains(body, "pick one") || !strings.Contains(body, "A name as people sign in with it, so that it reaches them.") {
		t.Errorf("with no names to offer, the hint says to pick one:\n%s", between(body, `id="f-assignee"`, "</p>"))
	}
}

// The quiet window's form is filled in from a rule's page with the labels it
// can read: the form splits labels on spaces and commas, so a label with
// either is left out, from the link and from the form alike.
func TestQuietWindowPrefillLeavesOutWhatTheFormCantRead(t *testing.T) {
	parallel(t)
	to := windowFor("SearchErrors", "search", map[string]string{"service": "search", "zones": "a,b", "env": "prod stage", "tier": "web"})
	u, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query()["for_label"]; len(got) != 2 || got[0] != "service=search" || got[1] != "tier=web" {
		t.Errorf("the link carries %v, not the two labels the form can read", got)
	}
	_, h := rolesAudit(t)
	_, body := getAs(t, h, "/windows?for_rule=SearchErrors&for_label=service%3Dsearch&for_label=zones%3Da%2Cb", "boss@example.com")
	if !strings.Contains(body, `service=search"`) || strings.Contains(body, "zones=a,b") {
		t.Errorf("the form's labels:\n%s", between(body, `name="labels"`, ">"))
	}
}
