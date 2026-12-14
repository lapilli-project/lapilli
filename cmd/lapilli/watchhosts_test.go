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
	"testing"
	"time"
)

// The watch on the hosts but GitHub: what each host's reference has of the
// open pull requests and of a head's statuses, beside the backtest
// recipes' stand-in (commentHost), which takes the comments and statuses
// the host's script posts.

const azureRepoID = "0a0a0a0a-0000-4000-8000-000000001234"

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
		switch kind {
		case "gitea":
			pulls = append(pulls, map[string]any{"number": p.number, "draft": p.draft, "title": "Title $(id)",
				"head": map[string]any{"sha": p.head, "repo_id": p.headRepo},
				"base": map[string]any{"ref": p.base, "repo_id": p.baseID, "repo": map[string]any{"default_branch": "main"}}})
		case "gitlab":
			pulls = append(pulls, map[string]any{"iid": p.number, "draft": p.draft, "title": "Title $(id)", "sha": p.head, "target_branch": p.base,
				"source_branch": "branch-name", "source_project_id": p.headRepo, "target_project_id": p.baseID})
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
				out = append(out, map[string]any{"id": i + 1, "state": s.State, "description": s.Text, "iterationId": it,
					"context": map[string]any{"genre": genre, "name": name}, "createdBy": map[string]any{"id": s.creator}, "creationDate": at})
			}
		}
		return out
	}
	azureRepo := "/org/my%20project/_apis/git/repositories/" + azureRepoID
	switch {
	case r.Method == http.MethodGet && kind == "gitea" && path == "/repos/o/r/pulls":
		if q.Get("state") != "open" || q.Get("page") == "" {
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
		if q.Get("state") != "opened" {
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
	if k.kind == "azure" {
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
	stand := &hostStand{t: t, comments: comments, pulls: []watchPull{{number: 7, head: w.head, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}}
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
			// Again, with the record lost: the host's status says done.
			out = w.runHost(k)
			os.RemoveAll(filepath.Join(w.dir, "work"))
			out += w.runHost(k)
			if posts, _, _ := w.srv.counts(); posts != 1 || len(stand.all()) != 2 {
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
		"gitea":  `{"number":%N,"draft":false,"head":{"sha":%H,"repo_id":1234},"base":{"ref":%B,"repo_id":1234,"repo":{"default_branch":"main"}}}`,
		"gitlab": `{"iid":%N,"draft":false,"sha":%H,"target_branch":%B,"source_project_id":1234,"target_project_id":1234}`,
		"azure":  `{"pullRequestId":%N,"isDraft":false,"lastMergeSourceCommit":{"commitId":%H},"targetRefName":%B,"sourceRefName":"refs/heads/pr","repository":{"id":"` + azureRepoID + `"}}`,
	}
	for _, k := range watchHostKinds {
		base := `"main"`
		if k.kind == "azure" {
			base = `"refs/heads/main"`
		}
		bad := strings.Replace(base, "main", "main;id", 1)
		for name, f := range map[string][3]string{
			"a number with letters": {`"7;id"`, strconv.Quote(head), base},
			"a head of 39":          {"7", strconv.Quote(head[:39]), base},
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
