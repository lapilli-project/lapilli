package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The watch on the hosts but GitHub: what each host's reference has of the
// open pull requests and of a head's statuses, beside the backtest
// recipes' stand-in (commentHost), which takes the comments and statuses
// the host's script posts.

const (
	azureRepoID     = "0a0a0a0a-0000-4000-8000-000000001234"
	bitbucketRepoID = "{0c0c0c0c-0000-4000-8000-000000001234}"
)

// readStatus is a status the stand-in gives back: one posted, with who
// set it and when, or one a test put there.
type readStatus struct {
	hostStatus
	creator string
	at      time.Time
}

// hostStand answers the watch for a host of kind: lists and statuses read,
// the rest passed on to the recipe's stand-in.
type hostStand struct {
	t        *testing.T
	comments *commentHost
	git      http.Handler

	mu       sync.Mutex
	pulls    []watchPull
	requests []string
	updated  string            // Bitbucket's updated_on of every pull request
	branches map[string]string // Gitea's and Bitbucket's: each branch's tip
	statuses []readStatus
	seen     int // of comments.statuses
}

func (h *hostStand) set(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f()
}

// take keeps what the script posted since last asked, set by the token's
// account now.
func (h *hostStand) take() {
	h.comments.set(func(c *commentHost) {
		for _, s := range c.statuses[h.seen:] {
			h.statuses = append(h.statuses, readStatus{s, hostMe[c.kind], time.Now()})
		}
		h.seen = len(c.statuses)
	})
}

func (h *hostStand) all() []readStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.take()
	return slices.Clone(h.statuses)
}

func (h *hostStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.git != nil && strings.Contains(r.URL.Path, "/_git/") {
		h.git.ServeHTTP(w, r)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.take()
	kind := h.comments.kind
	path := r.URL.EscapedPath()
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	q := r.URL.Query()
	// The list, as each host's reference has it.
	var pulls []any
	for _, p := range h.pulls {
		if p.raw != "" {
			pulls = append(pulls, json.RawMessage(p.raw))
			continue
		}
		src := p.src
		if src == "" {
			src = "pr"
		}
		switch kind {
		case "gitea":
			pulls = append(pulls, map[string]any{"number": p.number, "draft": p.draft, "title": "Title $(id)", "flow": p.flow,
				"head": map[string]any{"sha": p.head, "ref": src, "repo_id": p.headRepo},
				"base": map[string]any{"ref": p.base, "repo_id": p.baseID, "repo": map[string]any{"default_branch": "main"}}})
		case "gitlab":
			pulls = append(pulls, map[string]any{"iid": p.number, "draft": p.draft, "title": "Title $(id)", "sha": p.head, "target_branch": p.base,
				"source_branch": "branch-name", "source_project_id": p.headRepo, "target_project_id": p.baseID})
		case "bitbucket":
			from := bitbucketRepoID
			if p.headRepo != p.baseID {
				from = "{0d0d0d0d-0000-4000-8000-000000000099}"
			}
			pulls = append(pulls, map[string]any{"id": p.number, "draft": p.draft, "title": "Title $(id)",
				"source":      map[string]any{"commit": map[string]any{"hash": p.head[:12]}, "branch": map[string]any{"name": src}, "repository": map[string]any{"uuid": from}},
				"destination": map[string]any{"branch": map[string]any{"name": p.base}, "repository": map[string]any{"uuid": bitbucketRepoID}},
				"updated_on":  h.updated})
		case "azure":
			v := map[string]any{"pullRequestId": p.number, "isDraft": p.draft, "title": "Title $(id)", "sourceRefName": "refs/heads/pr",
				"targetRefName": "refs/heads/" + p.base, "lastMergeSourceCommit": map[string]any{"commitId": p.head},
				"repository": map[string]any{"id": azureRepoID}}
			if p.headRepo != p.baseID {
				v["forkSource"] = map[string]any{"name": "refs/heads/pr"}
			}
			pulls = append(pulls, v)
		}
	}
	if pulls == nil {
		pulls = []any{}
	}
	// A head's statuses, or a pull request's, newest last: the watch
	// orders them itself.
	read := func(sha string) []any {
		out := []any{}
		for i, s := range h.statuses {
			if sha != "" && s.SHA != sha {
				continue
			}
			at := s.at.UTC().Format(time.RFC3339)
			creator, _ := strconv.Atoi(s.creator)
			switch kind {
			case "gitea":
				out = append(out, map[string]any{"id": i + 1, "status": s.State, "context": s.Context, "description": s.Text,
					"created_at": at, "creator": map[string]any{"login": s.creator}})
			case "gitlab":
				out = append(out, map[string]any{"id": i + 1, "status": s.State, "name": s.Context, "description": s.Text,
					"created_at": at, "started_at": at, "finished_at": at, "author": map[string]any{"id": creator}})
			case "azure":
				genre, name, _ := strings.Cut(s.Context, "/")
				it := 0
				h.comments.set(func(c *commentHost) { it = slices.Index(c.iterations, s.SHA) + 1 })
				if s.Iteration > 0 {
					it = s.Iteration
				}
				out = append(out, map[string]any{"id": i + 1, "state": s.State, "description": s.Text, "iterationId": it,
					"context": map[string]any{"genre": genre, "name": name}, "createdBy": map[string]any{"id": s.creator}, "creationDate": at})
			}
		}
		return out
	}
	azureRepo := "/org/my%20project/_apis/git/repositories/" + azureRepoID
	h.requests = append(h.requests, r.Method+" "+path)
	switch {
	case r.Method == http.MethodGet && kind == "bitbucket" && path == "/repositories/ws/repo":
		reply(map[string]any{"uuid": bitbucketRepoID, "mainbranch": map[string]any{"name": "main"}})
	case r.Method == http.MethodGet && kind == "bitbucket" && path == "/repositories/ws/repo/pullrequests":
		if q.Get("state") != "OPEN" || q.Get("page") != "1" || q.Get("sort") != "-updated_on" {
			h.t.Errorf("bitbucket: the pulls listed as %s", r.URL)
		}
		reply(map[string]any{"values": pulls})
	case r.Method == http.MethodGet && kind == "bitbucket" && strings.HasPrefix(path, "/repositories/ws/repo/refs/branches/"):
		name := strings.TrimPrefix(path, "/repositories/ws/repo/refs/branches/")
		tip, ok := h.branches[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		reply(map[string]any{"name": name, "target": map[string]any{"hash": tip}})
	case r.Method == http.MethodGet && kind == "gitea" && strings.HasPrefix(path, "/repos/o/r/branches/"):
		name := strings.TrimPrefix(path, "/repos/o/r/branches/")
		tip, ok := h.branches[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		reply(map[string]any{"name": name, "commit": map[string]any{"id": tip}})
	case r.Method == http.MethodGet && kind == "gitea" && path == "/repos/o/r/pulls":
		if q.Get("state") != "open" || q.Get("page") == "" || q.Get("sort") != "recentupdate" {
			h.t.Errorf("gitea: the pulls listed as %s", r.URL)
		}
		w.Header().Set("X-Total-Count", strconv.Itoa(len(pulls)))
		if q.Get("page") != "1" {
			pulls = []any{}
		}
		reply(pulls)
	case r.Method == http.MethodGet && kind == "gitea" && strings.HasPrefix(path, "/repos/o/r/commits/") && strings.HasSuffix(path, "/statuses"):
		out := read(strings.Split(path, "/")[5])
		if q.Get("page") != "1" {
			out = []any{}
		}
		reply(out)
	case r.Method == http.MethodGet && kind == "gitlab" && path == "/projects/1234":
		reply(map[string]any{"id": 1234, "path_with_namespace": "o/r", "default_branch": "main"})
	case r.Method == http.MethodGet && kind == "gitlab" && path == "/projects/1234/merge_requests":
		if q.Get("state") != "opened" || q.Get("order_by") != "updated_at" || q.Get("sort") != "desc" {
			h.t.Errorf("gitlab: merge requests listed as %s", r.URL)
		}
		reply(pulls)
	case r.Method == http.MethodGet && kind == "gitlab" && strings.HasPrefix(path, "/projects/1234/repository/commits/"):
		if q.Get("all") != "true" {
			h.t.Errorf("gitlab: statuses listed as %s", r.URL)
		}
		reply(read(strings.Split(path, "/")[5]))
	case r.Method == http.MethodGet && kind == "azure" && path == azureRepo:
		reply(map[string]any{"id": azureRepoID, "name": "rules", "project": map[string]any{"name": "my project"}, "defaultBranch": "refs/heads/main"})
	case r.Method == http.MethodGet && kind == "azure" && path == azureRepo+"/pullrequests":
		if q.Get("searchCriteria.status") != "active" || q.Get("$skip") != "0" {
			h.t.Errorf("azure: pull requests listed as %s", r.URL)
		}
		reply(map[string]any{"value": pulls, "count": len(pulls)})
	case r.Method == http.MethodGet && kind == "azure" && path == azureRepo+"/pullRequests/7/statuses":
		reply(map[string]any{"value": read("")})
	default:
		// The comments, the statuses posted, who the token is: the
		// recipe's stand-in's, which knows the repository by its path
		// (GitLab) or name (Azure DevOps).
		p := r.URL.Path
		p = strings.Replace(p, "/projects/1234/", "/projects/o%2Fr/", 1)
		p = strings.Replace(p, "/repositories/"+azureRepoID+"/", "/repositories/rules/", 1)
		r.URL.Path, r.URL.RawPath = p, ""
		if kind == "gitlab" {
			r.URL.RawPath = p
			r.URL.Path = strings.Replace(p, "o%2Fr", "o/r", 1)
		}
		h.comments.ServeHTTP(w, r)
	}
}

// watchHostKind is what differs between the hosts' watches.
type watchHostKind struct {
	kind, script, gitUser, config, repo, headRef string
	env                                          func(api, git, tok string) []string
	ci                                           func(head string) []string
}

var watchHostKinds = []watchHostKind{
	{"gitea", "gitea.sh", watchBot, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d"}]}`, "o/r.git", "refs/pull/7/head",
		func(api, git, tok string) []string {
			return []string{"GITEA_API=" + api, "GITEA_URL=" + git, "GITEA_TOKEN_FILE=" + tok, "GITEA_LOGIN=" + watchBot}
		}, nil},
	{"gitlab", "gitlab.sh", "oauth2", `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d"}]}`, "o/r.git", "refs/merge-requests/7/head",
		func(api, git, tok string) []string {
			return []string{"GITLAB_API=" + api, "GITLAB_URL=" + git, "GITLAB_TOKEN_FILE=" + tok}
		}, func(head string) []string {
			return []string{"CI_MERGE_REQUEST_IID=7", "CI_MERGE_REQUEST_SOURCE_BRANCH_SHA=" + head, "CI_COMMIT_SHA=" + head,
				"CI_MERGE_REQUEST_TARGET_BRANCH_NAME=main", "CI_DEFAULT_BRANCH=main"}
		}},
	{"bitbucket", "bitbucket.sh", "x-token-auth", `{"repositories":[{"repository":"ws/repo","id":"` + bitbucketRepoID + `","PATHS":"alerts","SINCE":"14d"}]}`,
		"ws/repo.git", "refs/heads/pr",
		func(api, git, tok string) []string {
			return []string{"BITBUCKET_API=" + api, "BITBUCKET_URL=" + git, "BITBUCKET_TOKEN_FILE=" + tok, "BITBUCKET_USER_UUID=" + hostMe["bitbucket"]}
		}, func(head string) []string {
			return []string{"BITBUCKET_PR_DESTINATION_BRANCH=main", "BITBUCKET_COMMIT=" + head}
		}},
	{"azure", "azure-devops.sh", "lapilli", `{"repositories":[{"project":"my project","repository":"rules","id":"` + azureRepoID + `","PATHS":"alerts","SINCE":"14d"}]}`,
		"org/my project/_git/rules", "refs/heads/pr",
		func(api, git, tok string) []string {
			return []string{"AZURE_DEVOPS_ORG_URL=" + api + "/org", "AZURE_DEVOPS_TOKEN_FILE=" + tok}
		}, func(head string) []string {
			return []string{"SYSTEM_PULLREQUEST_TARGETBRANCH=refs/heads/main", "SYSTEM_PULLREQUEST_SOURCECOMMITID=" + head}
		}},
}

func newHostWatch(t *testing.T, k watchHostKind) (*watchSetup, *hostStand) {
	t.Helper()
	w := newWatchSetup(t)
	w.git = newGitHost(t, k.gitUser)
	if k.kind == "azure" || k.kind == "bitbucket" {
		w.git.publish(w.repo, k.repo, "main", "pr")
	} else {
		w.git.publish(w.repo, k.repo, "main", "pr:"+k.headRef)
	}
	auth := ""
	for _, h := range backtestHosts {
		if h.kind == k.kind {
			auth = h.auth
		}
	}
	comments := &commentHost{t: t, kind: k.kind, auth: auth, iterations: []string{w.head}}
	stand := &hostStand{t: t, comments: comments, branches: map[string]string{"pr": w.head}, pulls: []watchPull{{number: 7, head: w.head, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}}
	if k.kind == "azure" {
		stand.git = w.git.handler
	}
	hs := httptest.NewServer(stand)
	t.Cleanup(hs.Close)
	comments.url = hs.URL
	gitURL := w.git.url
	w.config(k.config)
	tok := filepath.Join(w.dir, "token")
	w.env = slices.DeleteFunc(w.env, func(kv string) bool { return strings.HasPrefix(kv, "GITHUB_") })
	w.env = append(w.env, k.env(hs.URL, gitURL, tok)...)
	return w, stand
}

func (w *watchSetup) runHost(k watchHostKind, settings ...string) string {
	w.t.Helper()
	_, wait := w.start(k.script, settings...)
	out, err := wait()
	if err != nil {
		w.t.Fatalf("the watch: %v\n%s", err, out)
	}
	return out
}

// A new head is backtested by the host's script: the comment and the
// statuses are what that script writes in the host's CI for the same
// commits. The next round backtests nothing again.
func TestWatchHosts(t *testing.T) {
	parallel(t)
	for _, k := range watchHostKinds {
		t.Run(k.kind, func(t *testing.T) {
			parallel(t)
			w, stand := newHostWatch(t, k)

			var h backtestHost
			for _, b := range backtestHosts {
				if b.kind == k.kind {
					h = b
				}
			}
			ci := serveRun(t, h, w.repo, w.srv)
			ci.host.set(func(c *commentHost) { c.iterations = []string{w.head} })
			w.repo.git("checkout", "--quiet", "--detach", w.head)
			w.repo.git("update-ref", "refs/remotes/origin/main", "main")
			var ciEnv []string
			if k.kind == "gitea" {
				event := filepath.Join(t.TempDir(), "event.json")
				os.WriteFile(event, []byte(`{"pull_request":{"number":7,"head":{"sha":"`+w.head+`"},"base":{"ref":"main"}},"repository":{"default_branch":"main"}}`), 0o600)
				ciEnv = []string{"GITEA_ACTIONS=true", "GITHUB_EVENT_PATH=" + event, "GITHUB_BASE_REF=main"}
			} else {
				ciEnv = k.ci(w.head)
			}
			if out, err := ci.run(append(ciEnv, "STATUS=true", "PATHS=alerts"), "--since", "14d"); err != nil {
				t.Fatalf("the CI job: %v\n%s", err, out)
			}
			w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))

			out := w.runHost(k)
			var mine, theirs []hostComment
			mine, theirs = stand.comments.mine(), ci.host.mine()
			if len(mine) != 1 || len(theirs) != 1 || mine[0].Body != theirs[0].Body {
				t.Fatalf("the watch's comment isn't the CI job's:\n%v\n%v\n%s", mine, theirs, out)
			}
			var ciStatuses []hostStatus
			ci.host.set(func(c *commentHost) { ciStatuses = slices.Clone(c.statuses) })
			got := stand.all()
			if len(got) != 2 || len(ciStatuses) != 2 {
				t.Fatalf("statuses %v, the CI job's %v\n%s", got, ciStatuses, out)
			}
			for i, s := range got {
				c := ciStatuses[i]
				c.URL, c.Ref = s.URL, s.Ref
				if s.hostStatus != c {
					t.Errorf("status %d: %v, the CI job's %v", i, s.hostStatus, c)
				}
			}
			if strings.Contains(out, "Title") || strings.Contains(out, "branch-name") {
				t.Errorf("a title or a branch's name in the log: %s", out)
			}
			// Again, the record kept: nothing more.
			out = w.runHost(k)
			if posts, _, _ := w.srv.counts(); posts != 1 || len(stand.all()) != 2 {
				t.Errorf("serve was sent %d, statuses %d\n%s", posts, len(stand.all()), out)
			}
			// With the record lost, the host's status says done; Bitbucket's
			// names no one, so the head is backtested once more, and the
			// comment edited.
			os.RemoveAll(filepath.Join(w.dir, "work"))
			out += w.runHost(k)
			want := 1
			if k.kind == "bitbucket" {
				want = 2
			}
			if posts, _, _ := w.srv.counts(); posts != want || len(stand.all()) != 2*want || len(stand.comments.mine()) != 1 {
				t.Errorf("serve was sent %d, statuses %d\n%s", posts, len(stand.all()), out)
			}
		})
	}
}

// A fork's merge request is left alone on each host, before anything is
// fetched.
func TestWatchHostsForks(t *testing.T) {
	parallel(t)
	for _, k := range watchHostKinds {
		t.Run(k.kind, func(t *testing.T) {
			parallel(t)
			w, stand := newHostWatch(t, k)
			stand.set(func() { stand.pulls[0].headRepo = 99 })
			before := w.git.count()
			out := w.runHost(k)
			if posts, _, _ := w.srv.counts(); posts != 0 || w.git.count() != before || len(stand.comments.mine()) != 0 || !strings.Contains(out, "1 of forks") {
				t.Errorf("serve was sent %d, git %d\n%s", posts, w.git.count()-before, out)
			}
		})
	}
}

// After a restart each host's statuses decide: a verdict of the watch's
// account is done; a run that judged nothing, a pending too long and
// another account's status are run.
func TestWatchHostsAfterARestart(t *testing.T) {
	parallel(t)
	old := time.Now().Add(-2 * time.Hour)
	died := "the job ended before the backtest did: its log says why"
	for _, k := range watchHostKinds {
		if k.kind == "bitbucket" {
			continue // no status is read: TestWatchBitbucketRecord
		}
		words := map[string]string{"success": "success", "failure": "failure", "pending": "pending"}
		switch k.kind {
		case "gitlab":
			words = map[string]string{"success": "success", "failure": "failed", "pending": "running"}
		case "azure":
			words = map[string]string{"success": "succeeded", "failure": "failed", "pending": "pending"}
		}
		context := "lapilli/backtest"
		other := map[string]string{"gitea": "somebody", "gitlab": "7", "azure": "99999999-0000-4000-8000-000000000000"}[k.kind]
		for name, c := range map[string]struct {
			state, text, creator string
			at                   time.Time
			run                  bool
		}{
			"a success":           {"success", "backtested", hostMe[k.kind], old, false},
			"a failure":           {"failure", "the change leaves 1 incidents uncaught", hostMe[k.kind], old, false},
			"a job that ended":    {"failure", died, hostMe[k.kind], old, true},
			"ended lately":        {"failure", died, hostMe[k.kind], time.Now(), false},
			"a pending too long":  {"pending", "the backtest is running", hostMe[k.kind], old, true},
			"a pending under way": {"pending", "the backtest is running", hostMe[k.kind], time.Now(), false},
			"another account's":   {"success", "backtested", other, time.Now(), true},
		} {
			t.Run(k.kind+" "+name, func(t *testing.T) {
				parallel(t)
				w, stand := newHostWatch(t, k)
				stand.set(func() {
					stand.statuses = append(stand.statuses, readStatus{hostStatus{SHA: w.head, State: words[c.state], Context: context, Text: c.text}, c.creator, c.at})
				})
				out := w.runHost(k)
				if posts, _, _ := w.srv.counts(); (posts == 1) != c.run {
					t.Errorf("serve was sent %d, want run %v\n%s", posts, c.run, out)
				}
			})
		}
	}
}

// Fields of each host's list that aren't as its reference has them skip the
// pull request.
func TestWatchHostsFields(t *testing.T) {
	parallel(t)
	head := strings.Repeat("a", 40)
	raw := map[string]string{
		"gitea": `{"number":%N,"draft":false,"head":{"sha":%H,"repo_id":1234},"base":{"ref":%B,"repo_id":1234,"repo":{"default_branch":"main"}}}`,
		"bitbucket": `{"id":%N,"draft":false,"source":{"commit":{"hash":%H},"branch":{"name":"pr"},"repository":{"uuid":"` + bitbucketRepoID +
			`"}},"destination":{"branch":{"name":%B},"repository":{"uuid":"` + bitbucketRepoID + `"}}}`,
		"gitlab": `{"iid":%N,"draft":false,"sha":%H,"target_branch":%B,"source_project_id":1234,"target_project_id":1234}`,
		"azure":  `{"pullRequestId":%N,"isDraft":false,"lastMergeSourceCommit":{"commitId":%H},"targetRefName":%B,"sourceRefName":"refs/heads/pr","repository":{"id":"` + azureRepoID + `"}}`,
	}
	for _, k := range watchHostKinds {
		base := `"main"`
		if k.kind == "azure" {
			base = `"refs/heads/main"`
		}
		bad := strings.Replace(base, "main", "main;id", 1)
		// Bitbucket's commits are abbreviated, 7 at least.
		short := head[:39]
		if k.kind == "bitbucket" {
			short = head[:6]
		}
		for name, f := range map[string][3]string{
			"a number with letters": {`"7;id"`, strconv.Quote(head), base},
			"a head too short":      {"7", strconv.Quote(short), base},
			"a branch with ;":       {"7", strconv.Quote(head), bad},
		} {
			t.Run(k.kind+" "+name, func(t *testing.T) {
				parallel(t)
				w, stand := newHostWatch(t, k)
				stand.set(func() {
					stand.pulls = []watchPull{{raw: strings.NewReplacer("%N", f[0], "%H", f[1], "%B", f[2]).Replace(raw[k.kind])}}
				})
				before := w.git.count()
				out := w.runHost(k)
				if posts, _, _ := w.srv.counts(); posts != 0 || w.git.count() != before || !strings.Contains(out, "1 not as") || strings.Contains(out, ";id") {
					t.Errorf("serve was sent %d\n%s", posts, out)
				}
			})
		}
	}
}

// On Bitbucket, whose statuses name no one, a status of the watch's name
// already on a head, set by anyone, doesn't stop its backtest; and a run
// that judged nothing is run again, RETRIES times, by the watch's own
// record of what its run said.
func TestWatchBitbucketRecord(t *testing.T) {
	parallel(t)
	var k watchHostKind
	for _, x := range watchHostKinds {
		if x.kind == "bitbucket" {
			k = x
		}
	}
	for name, creator := range map[string]string{"the token's account": hostMe["bitbucket"], "another": "{0e0e0e0e-0000-4000-8000-000000000007}"} {
		t.Run("a success by "+name, func(t *testing.T) {
			parallel(t)
			w, stand := newHostWatch(t, k)
			stand.set(func() {
				stand.statuses = append(stand.statuses, readStatus{hostStatus{SHA: w.head, State: "SUCCESSFUL", Context: "lapilli/backtest", Text: "backtested"}, creator, time.Now()})
			})
			out := w.runHost(k)
			last := stand.all()
			if posts, _, _ := w.srv.counts(); posts != 1 || last[len(last)-1].State != "SUCCESSFUL" || len(last) != 3 {
				t.Errorf("serve was sent %d, statuses %v\n%s", posts, last, out)
			}
		})
	}
	t.Run("a run that judged nothing", func(t *testing.T) {
		parallel(t)
		w, stand := newHostWatch(t, k)
		// Serve refuses each: "the backtest failed", which judged nothing.
		w.srv.answers([]serveAnswer{{400, nil, `{"error":"no"}`}}, nil)
		cmd, wait := w.start(k.script, "ONCE=false", "POLL=0", "WATCH_POLL_MIN=0", "SERVE_WAIT=2s", "STALE=3s", "RETRIES=1")
		log := cmd.Stdout.(*os.File).Name()
		for {
			b, _ := os.ReadFile(log)
			if strings.Contains(string(b), "judged nothing") || strings.Count(string(b), ": backtesting") > 2 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cmd.Process.Signal(syscall.SIGTERM)
		out, err := wait()
		if posts, _, _ := w.srv.counts(); err != nil || posts != 2 || !strings.Contains(out, "2 runs judged nothing") {
			t.Errorf("%v: serve was sent %d, statuses %v\n%s", err, posts, stand.all(), out)
		}
	})
}

// A pull request whose source branch is gone is left out, and the others
// are backtested all the same.
func TestWatchBitbucketBranchGone(t *testing.T) {
	parallel(t)
	w, stand := newHostWatch(t, watchHostKindOf("bitbucket"))
	stand.set(func() {
		gone := stand.pulls[0]
		gone.number, gone.head, gone.src = 8, strings.Repeat("ab", 20), "gone"
		stand.pulls = append([]watchPull{gone}, stand.pulls...)
	})
	out := w.runHost(watchHostKindOf("bitbucket"))
	if posts, _, _ := w.srv.counts(); posts != 1 || !strings.Contains(out, "no branch of pull request 8") {
		t.Errorf("serve was sent %d, statuses %v\n%s", posts, stand.all(), out)
	}
}

// Bitbucket's list abbreviates a head to 12 digits, which two commits can
// share: a head is what its source branch is at each round, never what the
// same digits were once, so one force-pushed over a head that is done is
// taken as new.
func TestWatchBitbucketSameShortHash(t *testing.T) {
	parallel(t)
	w, stand := newHostWatch(t, watchHostKindOf("bitbucket"))
	w.runHost(watchHostKindOf("bitbucket"))
	other := w.head[:12] + strings.Repeat("0", 28)
	stand.set(func() {
		stand.pulls[0].head = other
		stand.branches["pr"] = other
	})
	before := w.git.count()
	out := w.runHost(watchHostKindOf("bitbucket"))
	if w.git.count() == before || !strings.Contains(out, "moved since the list") {
		t.Errorf("git %d more: the new head taken for the old\n%s", w.git.count()-before, out)
	}
}

// A kept work directory whose entry is now of another address is not used:
// the clone is made again.
func TestWatchKeptWorkOfAnother(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.run()
	other := newGitHost(t, "x-access-token")
	w.repo.git("checkout", "--quiet", "pr")
	w.repo.write(map[string]string{"alerts/shop.yaml": shopRules("3h")})
	w.repo.git("commit", "--quiet", "-am", "more")
	head := w.repo.git("rev-parse", "HEAD")
	other.publish(w.repo, "o/r.git", "main", "pr:refs/pull/7/head")
	w.host.set(func() { w.host.pulls[0].head = head })
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))
	out := w.run("GITHUB_URL=" + other.url)
	if posts, _, _ := w.srv.counts(); posts != 1 || other.count() == 0 {
		t.Errorf("serve was sent %d, the new address asked %d times\n%s", posts, other.count(), out)
	}
}

// A pull request Gitea or Forgejo lets someone open without write access
// (AGit, a push to refs/for/BRANCH) names the repository itself as its
// head's: it is left alone as a fork's, and so is any head that is no tip
// of a branch of the repository, which only someone who may push writes.
func TestWatchGiteaAGit(t *testing.T) {
	parallel(t)
	k := watchHostKindOf("gitea")
	for name, c := range map[string]struct {
		src    string
		flow   int
		branch string // the tip of branch "pr", when not the head
	}{
		"flow":                           {src: "refs/pull/7/head", flow: 1},
		"flow, under a branch's name":    {src: "pr", flow: 1},
		"no flow, a ref under refs/":     {src: "refs/pull/7/head"},
		"no flow, no branch of the name": {src: "somebody/topic"},
		"a branch at another commit":     {src: "pr", branch: strings.Repeat("c", 40)},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w, stand := newHostWatch(t, k)
			stand.set(func() {
				stand.pulls[0].src, stand.pulls[0].flow = c.src, c.flow
				if c.branch != "" {
					stand.branches["pr"] = c.branch
				}
			})
			before := w.git.count()
			out := w.runHost(k)
			if posts, _, _ := w.srv.counts(); posts != 0 || w.git.count() != before || len(stand.comments.mine()) != 0 || len(stand.all()) != 0 {
				t.Errorf("serve was sent %d, git %d, statuses %v\n%s", posts, w.git.count()-before, stand.all(), out)
			}
		})
	}
}

func watchHostKindOf(kind string) watchHostKind {
	for _, k := range watchHostKinds {
		if k.kind == kind {
			return k
		}
	}
	panic(kind)
}

// On Azure DevOps a head pushed back is a new iteration, which a status
// policy that resets on new changes wants a status of: only a status of the
// pull request's current iteration says done.
func TestWatchAzureCurrentIteration(t *testing.T) {
	parallel(t)
	other := strings.Repeat("b", 40)
	for name, c := range map[string]struct {
		iterations []string // %s is the head
		on         int      // the iteration a success of the watch's is on
		run        bool
	}{
		"a success of an earlier iteration": {[]string{"head", other, "head"}, 1, true},
		"a success of the current one":      {[]string{"head", other, "head"}, 3, false},
		"the current one at another commit": {[]string{"head", other}, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			k := watchHostKindOf("azure")
			w, stand := newHostWatch(t, k)
			its := slices.Clone(c.iterations)
			for i := range its {
				if its[i] == "head" {
					its[i] = w.head
				}
			}
			stand.comments.set(func(h *commentHost) { h.iterations = its })
			stand.set(func() {
				stand.statuses = append(stand.statuses, readStatus{hostStatus{SHA: w.head, State: "succeeded", Context: "lapilli/backtest", Text: "backtested", Iteration: c.on}, hostMe["azure"], time.Now()})
			})
			out := w.runHost(k)
			if posts, _, _ := w.srv.counts(); (posts == 1) != c.run {
				t.Errorf("serve was sent %d, want run %v\n%s", posts, c.run, out)
			}
		})
	}
}
