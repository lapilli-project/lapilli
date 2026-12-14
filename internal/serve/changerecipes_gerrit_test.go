package serve

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	"lapilli.dev/internal/ledger"
)

// gerrit.sh against a stand-in for Gerrit's REST API, a local bare
// repository that takes a push to refs/for/main as a ref, and lapilli serve
// itself. The stand-in reads a change's Change-Id from the commit pushed
// there, as Gerrit does from its footer.

// gerritChange is the one change the stand-in knows, number 7.
type gerritChange struct {
	t         *testing.T
	env       []string
	bare, url string
	mu        sync.Mutex
	// id and sha are the change's, once one is pushed or given.
	id, sha string
	owner   int // its owner's account: 0 the recipe's own
	status  string
	// later are the patch sets after the recipe's first.
	later []gerritPatch
	// noPrefix leaves Gerrit's )]}' line out.
	noPrefix bool
}

type gerritPatch struct {
	kind     string
	uploader int // 0 the recipe's own account
}

const gerritMe = 42

func (g *gerritChange) git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = g.bare, g.env
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// pushed takes the commit on refs/for/main as the change, if it says id.
func (g *gerritChange) pushed(id string) {
	body, err := g.git("log", "-1", "--format=%B", "refs/for/main", "--")
	if err != nil {
		return
	}
	paragraphs := strings.Split(body, "\n\n")
	if paragraphs[len(paragraphs)-1] != "Change-Id: "+id {
		return
	}
	g.id = id
	g.sha, _ = g.git("rev-parse", "refs/for/main")
}

func (g *gerritChange) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("lapilli:host-token-0123456789")) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	reply := func(v any) {
		if !g.noPrefix {
			io.WriteString(w, ")]}'\n")
		}
		json.NewEncoder(w).Encode(v)
	}
	path := r.URL.EscapedPath()
	const change = "/a/changes/team-a%2Falerts~"
	switch {
	case r.Method == http.MethodGet && path == "/a/accounts/self":
		reply(map[string]any{"_account_id": gerritMe, "username": "lapilli"})
	case r.Method == http.MethodGet && strings.HasPrefix(path, change+"main~"):
		id := strings.TrimPrefix(path, change+"main~")
		if g.sha == "" {
			g.pushed(id)
		}
		if g.id != id || g.sha == "" {
			http.Error(w, "Not found: "+id, http.StatusNotFound)
			return
		}
		if _, err := g.git("update-ref", "refs/changes/07/7/1", g.sha); err != nil {
			g.t.Error(err)
		}
		reply(map[string]any{"project": "team-a/alerts", "branch": "main", "change_id": id, "_number": 7, "status": cmp.Or(g.status, "NEW"),
			"owner": map[string]any{"_account_id": cmp.Or(g.owner, gerritMe)}, "current_revision": g.sha,
			"revisions": map[string]any{g.sha: map[string]any{"_number": 1, "ref": "refs/changes/07/7/1"}}})
	case r.Method == http.MethodGet && path == change+"7":
		revisions, current := map[string]any{}, ""
		for i, p := range append([]gerritPatch{{kind: "REWORK"}}, g.later...) {
			current = strconv.Itoa(i + 1)
			revisions[current] = map[string]any{"_number": i + 1, "kind": p.kind, "uploader": map[string]any{"_account_id": cmp.Or(p.uploader, gerritMe)}}
		}
		reply(map[string]any{"_number": 7, "status": cmp.Or(g.status, "NEW"), "current_revision": current, "revisions": revisions})
	default:
		g.t.Errorf("gerrit: %s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}
}

// gerritSetup is a repository, a stand-in in front of it, and a run of
// gerrit.sh.
type gerritSetup struct {
	s    *Server
	host *gerritChange
	env  []string
	bare string
	url  string // the stand-in's
	// lost, once, is Lapilli not taking what the recipe tells it.
	lost bool
}

func newGerritSetup(t *testing.T, s *Server, files map[string]string) *gerritSetup {
	t.Helper()
	needTools(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	env := gitEnv(t)
	bare := remote(t, env, files)
	host := &gerritChange{t: t, env: env, bare: bare}
	hs := httptest.NewServer(host)
	t.Cleanup(hs.Close)
	host.url = hs.URL
	return &gerritSetup{s: s, host: host, env: env, bare: bare, url: hs.URL}
}

func (g *gerritSetup) run(t *testing.T, more ...string) (string, error) {
	t.Helper()
	inner := g.s.IncidentsHandler()
	lapilli := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.lost && r.Method == http.MethodPatch {
			g.lost = false
			http.Error(w, "gone away", http.StatusBadGateway)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer lapilli.Close()
	cmd := exec.Command(cmp.Or(os.Getenv("RECIPE_SH"), "sh"), changeRecipes+"gerrit.sh")
	cmd.Env = append(append(g.env, "LAPILLI_URL="+lapilli.URL, "LAPILLI_TOKEN_FILE="+tokenFile(t, changesToken), "CLONE="+g.bare, "RULES_PATHS=alerts",
		"GERRIT_URL="+g.url, "GERRIT_PROJECT=team-a/alerts", "GERRIT_USER=lapilli", "GERRIT_TOKEN_FILE="+tokenFile(t, "host-token-0123456789"),
		"GIT_EMAIL=lapilli@example.com"), more...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// refs are the refs for review and branches of Lapilli's the repository
// holds.
func (g *gerritSetup) refs(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(gitIn(t, g.env, g.bare, "for-each-ref", "--format=%(refname)", "refs/for", "refs/heads/lapilli"))
}

// changeIDOf is the Change-Id a branch of Lapilli's has: the account's token
// and the branch's name hashed, which only who holds the token can make.
func changeIDOf(t *testing.T, g *gerritSetup, branch string) string {
	t.Helper()
	cmd := exec.Command("git", "hash-object", "--stdin")
	cmd.Env, cmd.Stdin = g.env, strings.NewReader("host-token-0123456789\n"+branch)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return "I" + string(out[:40])
}

// approvedChange is serve with one rule's change approved and ready.
func approvedChange(t *testing.T) (*Server, int64) {
	t.Helper()
	s, _ := changesServer(t, nil)
	h := s.Handler()
	id := proposeFor(t, h, "15m")
	approve(t, h, id, ana)
	s.jobs(context.Background(), false)
	return s, id
}

// A change is a commit pushed to refs/for/main, never a branch: its
// Change-Id the branch's name hashed, its committer the address given, its
// dates the base's; its link the change's page; merged or abandoned, Lapilli
// is told.
func TestChangeRecipeGerrit(t *testing.T) {
	parallel(t)
	for _, end := range []string{"MERGED", "ABANDONED"} {
		t.Run(end, func(t *testing.T) {
			s, id := approvedChange(t)
			g := newGerritSetup(t, s, map[string]string{"alerts/shop.yaml": ruleFile})
			if out, err := g.run(t); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			p := state(t, s, id)
			if p.State != ledger.StateOpened || p.Link != g.url+"/c/team-a/alerts/+/7" {
				t.Fatalf("opened: %s %q", p.State, p.Link)
			}
			if got := g.refs(t); got != "refs/for/main" {
				t.Errorf("pushed: %q", got)
			}
			branch := "lapilli/" + s.ledgerID + "/proposal-" + itoa(id)
			said := gitIn(t, g.env, g.bare, "log", "-1", "--format=%an <%ae>|%cn <%ce>|%at %ct|%B", "refs/for/main")
			base := strings.TrimSpace(gitIn(t, g.env, g.bare, "log", "-1", "--format=%ct", "main"))
			who := "Lapilli <lapilli@example.com>"
			if !strings.HasPrefix(said, who+"|"+who+"|"+base+" "+base+"|") {
				t.Errorf("who and when: %q, the base at %s", said, base)
			}
			if !strings.HasSuffix(strings.TrimSpace(said), "\n\nChange-Id: "+changeIDOf(t, g, branch)) {
				t.Errorf("the message ends otherwise:\n%s", said)
			}
			if got := gitIn(t, g.env, g.bare, "show", "refs/for/main:alerts/shop.yaml"); got != p.Document {
				t.Errorf("the change's file:\n%s", got)
			}
			if got := gitIn(t, g.env, g.bare, "show", "main:alerts/shop.yaml"); got != ruleFile {
				t.Errorf("main changed:\n%s", got)
			}
			if out, err := g.run(t); err != nil || state(t, s, id).State != ledger.StateOpened {
				t.Fatalf("open still: %v\n%s", err, out)
			}
			g.host.status = end
			if out, err := g.run(t); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			want := map[string]string{"MERGED": ledger.StateMerged, "ABANDONED": ledger.StateDropped}[end]
			if p := state(t, s, id); p.State != want {
				t.Errorf("%s: %s", end, p.State)
			}
		})
	}
}

// A run that stopped before telling Lapilli finds its change by the same
// Change-Id and pushes nothing; where Gerrit didn't find it, the commit
// pushed again is the same one.
func TestChangeRecipeGerritAgain(t *testing.T) {
	parallel(t)
	for _, found := range []bool{true, false} {
		t.Run("found "+strconv.FormatBool(found), func(t *testing.T) {
			s, id := approvedChange(t)
			g := newGerritSetup(t, s, map[string]string{"alerts/shop.yaml": ruleFile})
			g.lost = true
			if out, err := g.run(t); err == nil {
				t.Fatalf("Lapilli not told, and the job passed:\n%s", out)
			}
			first := strings.TrimSpace(gitIn(t, g.env, g.bare, "rev-parse", "refs/for/main"))
			gitIn(t, g.env, g.bare, "update-ref", "-d", "refs/for/main")
			if !found {
				g.host.id, g.host.sha = "", ""
			}
			if out, err := g.run(t); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if p := state(t, s, id); p.State != ledger.StateOpened || !strings.HasSuffix(p.Link, "/+/7") {
				t.Fatalf("opened: %s %q", p.State, p.Link)
			}
			if found {
				if got := g.refs(t); got != "" {
					t.Errorf("pushed again: %q", got)
				}
			} else if again := strings.TrimSpace(gitIn(t, g.env, g.bare, "rev-parse", "refs/for/main")); again != first {
				t.Errorf("another commit pushed: %s, first %s", again, first)
			}
		})
	}
}

// A change with the proposal's Change-Id that another account owns, open,
// merged or abandoned, or an open one of the account's that holds something
// else, is never pushed to, and Lapilli is told it failed; one of the
// account's own merged or abandoned is never pushed to, and is told as
// opened.
func TestChangeRecipeGerritNeverPushesOver(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name, status, reason string
		owner                int
		want                 string
	}{
		{name: "another's", owner: 7, want: ledger.StateFailed, reason: "belongs to another account"},
		{name: "another tree", want: ledger.StateFailed, reason: "holds another change already"},
		{name: "merged", status: "MERGED", want: ledger.StateOpened},
		{name: "abandoned", status: "ABANDONED", want: ledger.StateOpened},
		{name: "another's merged", status: "MERGED", owner: 7, want: ledger.StateFailed, reason: "belongs to another account"},
		{name: "another's abandoned", status: "ABANDONED", owner: 7, want: ledger.StateFailed, reason: "belongs to another account"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, id := approvedChange(t)
			g := newGerritSetup(t, s, map[string]string{"alerts/shop.yaml": ruleFile})
			g.host.id = changeIDOf(t, g, "lapilli/"+s.ledgerID+"/proposal-"+itoa(id))
			g.host.sha = strings.TrimSpace(gitIn(t, g.env, g.bare, "rev-parse", "main"))
			g.host.status, g.host.owner = c.status, c.owner
			if out, err := g.run(t); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if p := state(t, s, id); p.State != c.want || !strings.Contains(p.Reason, c.reason) {
				t.Errorf("%s: %s %q", c.name, p.State, p.Reason)
			}
			if got := g.refs(t); got != "" {
				t.Errorf("pushed: %q", got)
			}
		})
	}
}

// A change merged with code another account uploaded is not the proposal
// merged: Lapilli is told it failed. A patch set that changes no code, as a
// submit that rebases adds under the submitter, is no other's code.
func TestChangeRecipeGerritMergedAnothers(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name  string
		later []gerritPatch
		want  string
	}{
		{"another's patch set", []gerritPatch{{kind: "REWORK", uploader: 7}}, ledger.StateFailed},
		{"another's, rebased since", []gerritPatch{{kind: "REWORK", uploader: 7}, {kind: "TRIVIAL_REBASE"}}, ledger.StateFailed},
		{"a kind unsaid", []gerritPatch{{uploader: 7}}, ledger.StateFailed},
		{"rebased on submit", []gerritPatch{{kind: "TRIVIAL_REBASE", uploader: 7}}, ledger.StateMerged},
		{"picked on submit", []gerritPatch{{kind: "TRIVIAL_REBASE_WITH_MESSAGE_UPDATE", uploader: 7}, {kind: "NO_CODE_CHANGE", uploader: 7}, {kind: "NO_CHANGE", uploader: 7}}, ledger.StateMerged},
		{"the account's own", []gerritPatch{{kind: "REWORK"}}, ledger.StateMerged},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, id := approvedChange(t)
			g := newGerritSetup(t, s, map[string]string{"alerts/shop.yaml": ruleFile})
			if out, err := g.run(t); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			g.host.mu.Lock()
			g.host.status, g.host.later = "MERGED", c.later
			g.host.mu.Unlock()
			if out, err := g.run(t); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			p := state(t, s, id)
			if p.State != c.want || c.want == ledger.StateFailed && !strings.Contains(p.Reason, "another account uploaded") {
				t.Errorf("%s %q", p.State, p.Reason)
			}
		})
	}
}

// The Change-Id can't be made from what a change shows: it is not the hash
// of the branch's name alone, whose parts every change of Lapilli's says.
func TestChangeRecipeGerritChangeIDNeedsTheToken(t *testing.T) {
	parallel(t)
	s, id := approvedChange(t)
	g := newGerritSetup(t, s, map[string]string{"alerts/shop.yaml": ruleFile})
	if out, err := g.run(t); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	branch := "lapilli/" + s.ledgerID + "/proposal-" + itoa(id)
	cmd := exec.Command("git", "hash-object", "--stdin")
	cmd.Env, cmd.Stdin = g.env, strings.NewReader(branch)
	public, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	body := gitIn(t, g.env, g.bare, "log", "-1", "--format=%B", "refs/for/main", "--")
	if strings.Contains(body, "I"+string(public[:40])) || !strings.Contains(body, "Change-Id: "+changeIDOf(t, g, branch)) {
		t.Errorf("the commit's Change-Id:\n%s", body)
	}
}

// Refused before anything is asked: BASE a ref, no committer's address, a
// server over plain http; an answer without Gerrit's first line pushes
// nothing.
func TestChangeRecipeGerritRefuses(t *testing.T) {
	parallel(t)
	s, id := approvedChange(t)
	g := newGerritSetup(t, s, map[string]string{"alerts/shop.yaml": ruleFile})
	for _, c := range []struct{ setting, want string }{
		{"BASE=refs/meta/config", "want a branch's name, not a ref"},
		{"GIT_EMAIL=", "an email address registered to the account"},
		{"GERRIT_URL=http://review.example.com", "want https"},
		{"GERRIT_PROJECT=../alerts", "want the project's name"},
	} {
		if out, err := g.run(t, c.setting); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: %v\n%s", c.setting, err, out)
		}
	}
	g.host.noPrefix = true
	g.host.id = changeIDOf(t, g, "lapilli/"+s.ledgerID+"/proposal-"+itoa(id))
	g.host.sha = strings.TrimSpace(gitIn(t, g.env, g.bare, "rev-parse", "main"))
	out, err := g.run(t)
	if err == nil || !strings.Contains(out, "isn't Gerrit's answer") {
		t.Errorf("no prefix: %v\n%s", err, out)
	}
	if p := state(t, s, id); p.State != ledger.StateReady || g.refs(t) != "" {
		t.Errorf("no prefix: %s, pushed %q", p.State, g.refs(t))
	}
}

// A draft of expectations accepted goes the same way: a change for review,
// no branch.
func TestChangeRecipeGerritDraft(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, d := draftRecipeServer(t)
	g := newGerritSetup(t, s, map[string]string{"alerts/shop.yaml": ruleFile, "alerts/expectations.yaml": theirExpectations})
	if out, err := g.run(t, "EXPECT_FILE=alerts/expectations.yaml"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got, _ := s.l.DraftByID(ctx, d.ID)
	if got.PR != ledger.DraftOpened || got.Link != g.url+"/c/team-a/alerts/+/7" {
		t.Fatalf("opened: %+v", got)
	}
	branch := "lapilli/" + s.ledgerID + "/expectations-" + strconv.FormatInt(d.ID, 10)
	if said := gitIn(t, g.env, g.bare, "log", "-1", "--format=%B", "refs/for/main"); !strings.Contains(said, "Change-Id: "+changeIDOf(t, g, branch)) {
		t.Errorf("the message:\n%s", said)
	}
	if file := gitIn(t, g.env, g.bare, "show", "refs/for/main:alerts/expectations.yaml"); file != d.Document {
		t.Errorf("the change's file:\n%s", file)
	}
	g.host.status = "MERGED"
	if out, err := g.run(t, "EXPECT_FILE=alerts/expectations.yaml"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, _ := s.l.DraftByID(ctx, d.ID); got.PR != ledger.DraftMerged {
		t.Errorf("merged: %+v", got)
	}
}
