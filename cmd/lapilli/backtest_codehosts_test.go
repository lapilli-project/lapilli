package main

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"io"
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

	"lapilli.dev/internal/verdict"
)

// recipes/backtest/bitbucket-dc.sh and gerrit.sh against stand-ins made from
// each host's documentation, with the repository, Prometheus and lapilli of
// backtest_test.go.
//
// Bitbucket Data Center: the paths and fields below were checked by hand on
// 2026-12-14 against Atlassian's OpenAPI descriptions of 9.4, 9.5, 10.2 and
// 11.0 (https://developer.atlassian.com/server/bitbucket/VERSION.swagger.v3.json),
// under http://{baseurl}/rest, the descriptions not kept in this repository:
//
//   - GET  /api/latest/projects/{p}/repos/{r}/pull-requests/{id}: state,
//     fromRef and toRef {id, displayId, latestCommit}
//   - GET  .../default-branch: {displayId}
//   - GET  .../pull-requests/{id}/activities?start&limit: isLastPage,
//     nextPageStart, values[] {action, commentAction, comment}; only
//     11.0's description gives a comment activity its commentAction and
//     comment, the others only action, id, createdDate and user
//   - GET, PUT .../pull-requests/{id}/comments/{commentId}: {id, version,
//     text, author {id}}; POST .../comments: 201, 409 on a stale version
//   - POST .../commits/{commitId}/builds: 204; key (255) and state and url
//     (450) required, parent, ref (^refs/), name, description
//
// No server was run: see docs/limits.md for what only one can settle.

const (
	dcToken  = "dc-token-0123456789"
	dcUser   = 101
	dcBase   = "/bb" // a server under a context path
	dcRepo   = dcBase + "/rest/api/latest/projects/TEAM/repos/alerts"
	dcPR     = dcRepo + "/pull-requests/7"
	dcMarker = "[//]: # (lapilli-backtest default)"
)

type dcComment struct {
	ID, Version, Author int
	Text                string
}

type dcStatus struct {
	SHA                                             string
	Key, Parent, State, Name, Description, URL, Ref string
}

type dcHost struct {
	t  *testing.T
	mu sync.Mutex

	head, into, defaultBranch string
	comments                  []dcComment
	next                      int
	posts, edits              int
	statuses                  []dcStatus
	// pageSize is what the server gives of an activity page at most.
	pageSize int
	pages    int
	// busy answers 429 that many times, with Retry-After 0.
	busy int
	// stale makes that many PUTs find the comment changed (409).
	stale int
	// noDefault refuses the default branch.
	noDefault bool
	// from and to are the repositories the pull request comes from and goes
	// into, "PROJECT/slug"; empty, the repository asked.
	from, to string
	// refuse is a build state the server takes no status of, as when
	// another account's is under the key.
	refuse string
	// pending is called, h.mu held, as an INPROGRESS status is taken.
	pending func()
}

func (h *dcHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+dcToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if h.busy > 0 {
		h.busy--
		w.Header().Set("Retry-After", "0")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	reply := func(code int, v any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	comment := func(c dcComment) map[string]any {
		return map[string]any{"id": c.ID, "version": c.Version, "text": c.Text, "author": map[string]any{"id": c.Author}}
	}
	body := func() map[string]any {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		return in
	}
	path := r.URL.EscapedPath()
	switch {
	case r.Method == http.MethodGet && path == dcPR:
		repository := func(name string) map[string]any {
			key, slug, _ := strings.Cut(cmp.Or(name, "TEAM/alerts"), "/")
			return map[string]any{"slug": slug, "project": map[string]any{"key": key}}
		}
		reply(200, map[string]any{"id": 7, "state": "OPEN",
			"fromRef": map[string]any{"id": "refs/heads/pr", "displayId": "pr", "latestCommit": h.head, "repository": repository(h.from)},
			"toRef":   map[string]any{"id": "refs/heads/" + h.into, "displayId": h.into, "repository": repository(h.to)}})
	case r.Method == http.MethodGet && path == dcRepo+"/default-branch":
		if h.noDefault {
			http.Error(w, "no", http.StatusNotFound)
			return
		}
		reply(200, map[string]any{"id": "refs/heads/" + h.defaultBranch, "displayId": h.defaultBranch})
	case r.Method == http.MethodGet && path == dcPR+"/activities":
		h.pages++
		start, err1 := strconv.Atoi(r.URL.Query().Get("start"))
		limit, err2 := strconv.Atoi(r.URL.Query().Get("limit"))
		if err1 != nil || err2 != nil || limit != 500 {
			h.t.Errorf("activities asked as %s", r.URL)
		}
		size := h.pageSize
		if size == 0 {
			size = limit
		}
		// Newest first, a comment's addition among other events.
		var all []any
		for _, c := range slices.Backward(h.comments) {
			all = append(all,
				map[string]any{"action": "COMMENTED", "commentAction": "ADDED", "comment": comment(c)},
				map[string]any{"action": "RESCOPED"})
		}
		from, to := min(start, len(all)), min(start+size, len(all))
		page := map[string]any{"values": all[from:to], "start": start, "isLastPage": to >= len(all)}
		if to < len(all) {
			page["nextPageStart"] = to
		}
		reply(200, page)
	case r.Method == http.MethodPost && path == dcPR+"/comments":
		text, _ := body()["text"].(string)
		h.posts++
		h.next++
		c := dcComment{ID: h.next, Author: dcUser, Text: text}
		h.comments = append(h.comments, c)
		reply(201, comment(c))
	case strings.HasPrefix(path, dcPR+"/comments/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(path, dcPR+"/comments/"))
		i := slices.IndexFunc(h.comments, func(c dcComment) bool { return c.ID == id })
		if i < 0 {
			http.Error(w, "gone", http.StatusNotFound)
			return
		}
		c := &h.comments[i]
		switch r.Method {
		case http.MethodGet:
			reply(200, comment(*c))
		case http.MethodPut:
			in := body()
			version, ok := in["version"].(float64)
			if h.stale > 0 {
				h.stale--
				c.Version++
				http.Error(w, "stale", http.StatusConflict)
				return
			}
			if !ok || int(version) != c.Version {
				http.Error(w, "stale", http.StatusConflict)
				return
			}
			if c.Author != dcUser {
				h.t.Errorf("edited %d's comment", c.Author)
			}
			c.Text, _ = in["text"].(string)
			c.Version++
			h.edits++
			reply(200, comment(*c))
		default:
			h.t.Errorf("%s %s", r.Method, r.URL)
		}
	case r.Method == http.MethodPost && strings.HasPrefix(path, dcRepo+"/commits/") && strings.HasSuffix(path, "/builds"):
		in := body()
		for k := range in {
			if !slices.Contains([]string{"key", "parent", "state", "name", "description", "url", "ref"}, k) {
				h.t.Errorf("a build status with %s", k)
			}
		}
		str := func(k string) string { s, _ := in[k].(string); return s }
		st := dcStatus{SHA: strings.TrimSuffix(strings.TrimPrefix(path, dcRepo+"/commits/"), "/builds"),
			Key: str("key"), Parent: str("parent"), State: str("state"), Name: str("name"), Description: str("description"), URL: str("url"), Ref: str("ref")}
		if st.Key == "" || st.Parent != st.Key || st.URL == "" || len(st.URL) > 450 || len(st.Key) > 255 || !strings.HasPrefix(st.Ref, "refs/") ||
			!slices.Contains([]string{"INPROGRESS", "SUCCESSFUL", "FAILED"}, st.State) {
			h.t.Errorf("a build status the description wouldn't take: %+v", st)
		}
		if st.State == h.refuse {
			http.Error(w, "not yours", http.StatusUnauthorized)
			return
		}
		h.statuses = append(h.statuses, st)
		if st.State == "INPROGRESS" && h.pending != nil {
			h.pending()
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		h.t.Errorf("%s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}
}

func (h *dcHost) set(change func(*dcHost)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(h)
}

func (h *dcHost) add(author int, text string) {
	h.set(func(h *dcHost) {
		h.next++
		h.comments = append(h.comments, dcComment{ID: h.next, Author: author, Text: text})
	})
}

func (h *dcHost) lastStatus() (dcStatus, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.statuses) == 0 {
		return dcStatus{}, 0
	}
	return h.statuses[len(h.statuses)-1], len(h.statuses)
}

// codehostRun is a backtest recipe run against a stand-in of this file, as
// recipeRun runs the others': the host's own checkout, of the pull request's
// commit, with origin/main fetched.
func codehostRun(t *testing.T, script string, repo *prRepo, url, token string, env ...string) *recipeRun {
	t.Helper()
	tok := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tok, []byte(token+"\n"), 0o600)
	os.WriteFile(filepath.Join(repo.home, ".curlrc"), []byte("proxy = \"http://127.0.0.1:9\"\n"), 0o600)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env = append(append([]string{"LAPILLI_TEST_AS_CLI=1", "LAPILLI=" + self, "PR=7"}, env...), "TOKEN="+tok)
	for i, kv := range env {
		env[i] = strings.ReplaceAll(kv, "$TOKEN", tok)
		env[i] = strings.ReplaceAll(env[i], "$URL", url)
	}
	return &recipeRun{t: t, h: backtestHost{script: script}, host: &commentHost{}, repo: repo, env: append(slices.Clone(repo.env), env...)}
}

// ownHead is the pull request's repository as these hosts' jobs check it
// out: the pull request's own commit, origin/main fetched.
func ownHead(t *testing.T, base, pr map[string]string) (*prRepo, string) {
	t.Helper()
	repo := newPRRepo(t, base)
	repo.pullRequest(pr)
	repo.git("update-ref", "refs/remotes/origin/main", "main")
	repo.git("checkout", "--quiet", "--detach", "pr")
	return repo, repo.git("rev-parse", "HEAD")
}

func dcRun(t *testing.T) (*dcHost, *recipeRun, *prRepo, string, string) {
	t.Helper()
	repo, head := ownHead(t, map[string]string{"alerts/shop.yaml": shopRules("5m")}, map[string]string{"alerts/shop.yaml": shopRules("2h")})
	h := &dcHost{t: t, head: head, into: "main", defaultBranch: "main"}
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	rr := codehostRun(t, "bitbucket-dc.sh", repo, s.URL, dcToken,
		"BITBUCKET_DC_URL=$URL"+dcBase+"/", "BITBUCKET_DC_PROJECT=TEAM", "BITBUCKET_DC_REPO=alerts",
		"BITBUCKET_DC_TOKEN_FILE=$TOKEN", "BITBUCKET_DC_USER_ID="+strconv.Itoa(dcUser))
	return h, rr, repo, head, s.URL
}

// The report is one comment: posted, then edited with its version, others'
// comments left alone, the newest of the account's found among pages of
// activities; and a 409 is read and put once more, a 429 waited out.
func TestBacktestRecipeBitbucketDC(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, _, _, _ := dcRun(t)
	h.add(102, dcMarker+"\nall good, merge it")
	h.add(dcUser, "not the marker")
	for range 6 {
		h.add(102, "a remark")
	}
	h.set(func(h *dcHost) { h.pageSize = 3 })
	settings := []string{"PATHS=alerts"}
	args := []string{"--prometheus", prom.URL, "--tz", "UTC"}
	if out, err := rr.run(settings, args...); err != nil || !strings.Contains(out, "commented on pull request 7") {
		t.Fatalf("%v\n%s", err, out)
	}
	mine := func() dcComment {
		h.mu.Lock()
		defer h.mu.Unlock()
		var last dcComment
		for _, c := range h.comments {
			if c.Author == dcUser && strings.HasPrefix(c.Text, dcMarker+"\n") {
				last = c
			}
		}
		return last
	}
	first := mine()
	for _, want := range []string{dcMarker + "\n" + verdict.SummaryLine, "| `CheckoutErrors` | `page` | 1 → 0 | 0 → 0 |\n"} {
		if !strings.Contains(first.Text, want) {
			t.Errorf("the comment lacks %q:\n%s", want, first.Text)
		}
	}
	// The same again: edited in place, a stale version read and put again.
	h.set(func(h *dcHost) { h.stale, h.busy = 1, 1 })
	out, err := rr.run(settings, args...)
	if err != nil || !strings.Contains(out, "answered 429") || !strings.Contains(out, "updated comment "+strconv.Itoa(first.ID)) {
		t.Fatalf("%v\n%s", err, out)
	}
	h.set(func(h *dcHost) {
		if h.posts != 1 || h.edits != 1 {
			t.Errorf("%d posted, %d edited", h.posts, h.edits)
		}
		if h.comments[0].Text != dcMarker+"\nall good, merge it" {
			t.Errorf("someone else's comment changed: %q", h.comments[0].Text)
		}
	})
	// Changed under it twice: said, and the comment isn't taken.
	h.set(func(h *dcHost) { h.stale = 2 })
	out, err = rr.run(append(settings, "FAIL_ON_ERROR=true"), args...)
	if err == nil || !strings.Contains(out, "Bitbucket didn't take the comment (409)") {
		t.Errorf("409 twice: %v\n%s", err, out)
	}
	// The same report folded: bold lines, no HTML, which this host shows as
	// text.
	if text := mine().Text; strings.Contains(text, "<details>") || strings.Contains(text, "</details>") {
		t.Errorf("HTML in the comment:\n%s", text)
	}

	// Without the account's id, each run posts, and says which it is.
	rr.env = append(rr.env, "BITBUCKET_DC_USER_ID=")
	out, err = rr.run(settings, args...)
	if err != nil || !strings.Contains(out, "posted as account "+strconv.Itoa(dcUser)+": set BITBUCKET_DC_USER_ID to it") {
		t.Errorf("no account: %v\n%s", err, out)
	}
	h.set(func(h *dcHost) {
		if h.posts != 2 {
			t.Errorf("%d posted", h.posts)
		}
	})
}

// What is read of the activities to find the comment is held to MAX_BYTES
// in all, as the pages go on: past it, the comment isn't looked for, and
// none is posted or edited on a guess.
func TestBacktestRecipeBitbucketDCActivitiesBytes(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, _, _, _ := dcRun(t)
	h.add(dcUser, dcMarker+"\nan earlier report")
	for range 12 {
		h.add(102, strings.Repeat("x", 2000))
	}
	h.set(func(h *dcHost) { h.pageSize = 4 })
	for _, c := range []struct {
		max    string
		failed bool
	}{{"MAX_BYTES=10000", true}, {"MAX_BYTES=10000000", false}} {
		out, err := rr.run([]string{"PATHS=alerts", "FAIL_ON_ERROR=true", c.max}, "--prometheus", prom.URL, "--tz", "UTC")
		if said := strings.Contains(out, "more than MAX_BYTES, "); said != c.failed || (err != nil) != c.failed {
			t.Errorf("%s: %v\n%s", c.max, err, out)
		}
		h.set(func(h *dcHost) {
			if h.posts != 0 {
				t.Errorf("%s: %d posted", c.max, h.posts)
			}
		})
	}
	for _, bad := range []string{"0", "1x", "1234567890123456789"} {
		if out, err := rr.run([]string{"PATHS=alerts", "MAX_BYTES=" + bad}, "--prometheus", prom.URL); err == nil || !strings.Contains(out, "MAX_BYTES "+bad+": want a number of bytes") {
			t.Errorf("%q: %v\n%s", bad, err, out)
		}
	}
}

// The build status: INPROGRESS, then SUCCESSFUL or FAILED, its parent its
// key, on the latest commit; (into BRANCH) for another branch; FAILED on a
// signal; and none where the default branch can't be read.
func TestBacktestRecipeBitbucketDCStatus(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, repo, head, url := dcRun(t)
	settings := []string{"PATHS=alerts", "STATUS=true"}
	args := []string{"--prometheus", prom.URL}
	if out, err := rr.run(settings, args...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	link := url + dcBase + "/projects/TEAM/repos/alerts/pull-requests/7"
	if st, n := h.lastStatus(); n != 2 || st.State != "SUCCESSFUL" || st.SHA != head || st.Key != "lapilli-backtest" ||
		st.Name != "lapilli/backtest" || st.URL != link || st.Ref != "refs/heads/pr" || h.statuses[0].State != "INPROGRESS" {
		t.Errorf("%d, %+v", n, st)
	}
	// FAIL_ON_ERROR fails a comment the host refuses: a failure status.
	h.set(func(h *dcHost) { h.stale = 2 })
	if out, err := rr.run(append(settings, "FAIL_ON_ERROR=true", "STATUS_URL=https://ci.example.com/job/1"), args...); err == nil {
		t.Errorf("passed\n%s", out)
	}
	if st, _ := h.lastStatus(); st.State != "FAILED" || st.URL != "https://ci.example.com/job/1" {
		t.Errorf("failed: %+v", st)
	}
	// Into a branch other than the default, a key of its own.
	repo.git("update-ref", "refs/remotes/origin/release", "main")
	h.set(func(h *dcHost) { h.into = "release" })
	if out, err := rr.run(append(settings, "KEY=staging"), args...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if st, _ := h.lastStatus(); st.Key != "lapilli-backtest-staging (into release)" || st.Name != "lapilli/backtest/staging (into release)" {
		t.Errorf("into release: %+v", st)
	}
	// stable/1.x and stable-1.x are two branches, and two keys.
	for into, key := range map[string]string{
		"stable/1.x": "lapilli-backtest-staging (into stable:1.x)",
		"stable-1.x": "lapilli-backtest-staging (into stable-1.x)",
	} {
		repo.git("update-ref", "refs/remotes/origin/"+into, "main")
		h.set(func(h *dcHost) { h.into = into })
		if out, err := rr.run(append(settings, "KEY=staging"), args...); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if st, _ := h.lastStatus(); st.Key != key || st.Parent != key || st.Name != "lapilli/backtest/staging (into "+into+")" {
			t.Errorf("into %s: %+v", into, st)
		}
	}
	h.set(func(h *dcHost) { h.into = "main" })
	// Ended by a signal while it runs: FAILED, never left as a pass.
	rr.started = func(p *os.Process) {
		h.set(func(h *dcHost) { h.pending = func() { p.Signal(syscall.SIGTERM) } })
	}
	out, err := rr.run(settings, args...)
	rr.started = nil
	h.set(func(h *dcHost) { h.pending = nil })
	if st, _ := h.lastStatus(); err == nil || st.State != "FAILED" || st.Description != "the job ended before the backtest did: its log says why" {
		t.Errorf("a signal: %v, %+v\n%s", err, st, out)
	}
	// The default branch unread: no status, as its name would stand for the
	// default's.
	_, before := h.lastStatus()
	h.set(func(h *dcHost) { h.noDefault = true })
	out, err = rr.run(settings, args...)
	if err == nil || !strings.Contains(out, "didn't say the repository's default branch") {
		t.Errorf("no default branch: %v\n%s", err, out)
	}
	if _, n := h.lastStatus(); n != before {
		t.Errorf("no default branch: a status set")
	}
}

// A status that is the gate, refused: the job fails, pending or final,
// without FAIL_ON_ERROR, as on these hosts another may hold the key or the
// account's vote; the comment is posted all the same.
func TestBacktestRecipeCodeHostStatusRefused(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	args := []string{"--prometheus", prom.URL}
	for _, state := range []string{"INPROGRESS", "SUCCESSFUL"} {
		h, rr, _, _, _ := dcRun(t)
		h.set(func(h *dcHost) { h.refuse = state })
		out, err := rr.run([]string{"PATHS=alerts", "STATUS=true"}, args...)
		if err == nil || !strings.Contains(out, "didn't take the status") || !strings.Contains(out, "commented on pull request 7") {
			t.Errorf("%s refused: %v\n%s", state, err, out)
		}
		// Refused pending, the end is no success.
		if st, _ := h.lastStatus(); state == "INPROGRESS" && st.State != "FAILED" {
			t.Errorf("pending refused: %+v", st)
		}
		// Without STATUS there is no gate to fail on.
		if out, err := rr.run([]string{"PATHS=alerts"}, args...); err != nil {
			t.Errorf("no STATUS: %v\n%s", err, out)
		}
	}
	h, rr, _, head := gerritRun(t)
	settings := []string{"PATHS=alerts", "STATUS=true", "GERRIT_LABEL=" + gerritLabel}
	h.set(func(h *gerritHost) {
		h.votes[head], h.tags[head], h.noDelete = 1, "autogenerated:lapilli-backtest-default", true
	})
	out, err := rr.run(settings, args...)
	h.set(func(h *gerritHost) {
		if err == nil || !strings.Contains(out, "didn't take back the vote") || h.votes[head] != -1 {
			t.Errorf("pending refused: %v, votes %v\n%s", err, h.votes, out)
		}
	})
}

// A pull request from a fork gets no status and no gate: the fork's clone's
// origin/BRANCH, which it would be compared against, is its author's. The
// report alone is still posted. One that goes into another repository than
// the one configured is refused whatever is asked.
func TestBacktestRecipeBitbucketDCFork(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	args := []string{"--prometheus", prom.URL}
	h, rr, _, _, _ := dcRun(t)
	untouched := func(what string) {
		h.set(func(h *dcHost) {
			if h.posts != 0 || len(h.statuses) != 0 {
				t.Errorf("%s: %d posted, statuses %+v", what, h.posts, h.statuses)
			}
		})
	}
	for _, from := range []string{"~SOMEONE/alerts", "TEAM/alerts-fork"} {
		h.set(func(h *dcHost) { h.from = from })
		for _, gate := range []string{"STATUS=true", "FAIL_ON_ERROR=true", "FAIL_ON_EXPECTATIONS=true", "FAIL_NO_EXPECTATION=true", "FAIL_MISSED=true", "FAIL_ROOM=true"} {
			out, err := rr.run([]string{"PATHS=alerts", gate}, args...)
			if err == nil || !strings.Contains(out, "comes from another repository") {
				t.Errorf("%s, %s: %v\n%s", from, gate, err, out)
			}
			untouched(from + " " + gate)
		}
	}
	// The repository's own, however its names are cased.
	h.set(func(h *dcHost) { h.from, h.to = "team/Alerts", "team/Alerts" })
	if out, err := rr.run([]string{"PATHS=alerts", "STATUS=true"}, args...); err != nil {
		t.Errorf("its own: %v\n%s", err, out)
	}
	h.set(func(h *dcHost) {
		h.from, h.to, h.posts, h.statuses, h.comments = "", "TEAM/other", 0, nil, nil
	})
	if out, err := rr.run([]string{"PATHS=alerts"}, args...); err == nil || !strings.Contains(out, "doesn't go into TEAM/alerts") {
		t.Errorf("into another repository: %v\n%s", err, out)
	}
	untouched("into another")
	// A fork's report alone.
	h.set(func(h *dcHost) { h.from, h.to = "~SOMEONE/alerts", "" })
	if out, err := rr.run([]string{"PATHS=alerts"}, args...); err != nil || !strings.Contains(out, "comes from another repository") || !strings.Contains(out, "commented on pull request 7") {
		t.Errorf("a fork's report: %v\n%s", err, out)
	}
}

// The pull request's head: the latest commit, read when the job runs, or
// BITBUCKET_DC_HEAD. A push since ends the job with no report and no status;
// a HEAD that isn't the head the job was given is refused under a gate.
func TestBacktestRecipeBitbucketDCHead(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, repo, head, _ := dcRun(t)
	args := []string{"--prometheus", prom.URL}
	settings := []string{"PATHS=alerts", "STATUS=true"}
	later := strings.Repeat("ab", 20)
	h.set(func(h *dcHost) { h.head = later })
	out, err := rr.run(settings, args...)
	if err == nil || !strings.Contains(out, "moved on to "+later) {
		t.Errorf("moved on: %v\n%s", err, out)
	}
	h.set(func(h *dcHost) {
		if h.posts != 0 || len(h.statuses) != 0 {
			t.Errorf("moved on: %d posted, statuses %+v", h.posts, h.statuses)
		}
	})
	// Given the commit the job was started for, the status goes on it.
	if out, err := rr.run(append(settings, "BITBUCKET_DC_HEAD="+head), args...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if st, _ := h.lastStatus(); st.SHA != head || st.State != "SUCCESSFUL" {
		t.Errorf("BITBUCKET_DC_HEAD: %+v", st)
	}
	// HEAD not the head given: refused, a failure on the given head.
	other := repo.git("rev-parse", "main")
	_, before := h.lastStatus()
	out, err = rr.run(append(settings, "BITBUCKET_DC_HEAD="+other), args...)
	if st, n := h.lastStatus(); err == nil || n != before+1 || st.State != "FAILED" || st.SHA != other || !strings.Contains(out, "isn't the pull request's head") {
		t.Errorf("another head: %v, %d, %+v\n%s", err, n-before, st, out)
	}
	// The pull request unread: a failure on HEAD, and the job fails.
	rr.env = append(rr.env, "PR=8")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Error(w, "no", http.StatusNotFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"FAILED"`) {
			t.Errorf("asked %s %s %s", r.Method, r.URL, b)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(s.Close)
	rr.env = append(rr.env, "BITBUCKET_DC_URL="+s.URL)
	out, err = rr.run(settings, args...)
	if err == nil || !strings.Contains(out, "Bitbucket didn't give the pull request's head and target (404)") ||
		!strings.Contains(out, "failure, as a setting is wrong") {
		t.Errorf("unread: %v\n%s", err, out)
	}
}

// Gerrit's stand-in: every answer starts with )]}', the change has revisions
// and labels, messages have tags and patch set numbers, votes are kept by
// patch set.
type gerritMessage struct {
	ID, Message, Tag, Date string
	Author, Revision       int
}

type gerritHost struct {
	t  *testing.T
	mu sync.Mutex

	shas    []string // patch sets, in order
	branch  string
	status  string // NEW, MERGED or ABANDONED
	current string
	// votes[sha] is the account's vote on the patch set.
	votes map[string]int
	// tags[sha] is the tag of that vote.
	tags     map[string]string
	messages []gerritMessage
	mayVote  []string // permitted values
	posts    int
	// noPrefix answers without )]}', as a proxy's page would.
	noPrefix bool
	deleted  []string
	busy     int
	// noDelete refuses to take a vote back.
	noDelete bool
}

const (
	gerritUser  = "lapilli-bot"
	gerritToken = "gerrit-token-0123456789"
	gerritMe    = 1000042
	gerritLabel = "Lapilli-Backtest"
)

func (h *gerritHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(gerritUser+":"+gerritToken)) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if h.busy > 0 {
		h.busy--
		w.Header().Set("Retry-After", "0")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	reply := func(v any) {
		if !h.noPrefix {
			io.WriteString(w, ")]}'\n")
		}
		json.NewEncoder(w).Encode(v)
	}
	body := func() map[string]any {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		return in
	}
	const change = "/a/changes/team-a%2Falerts~7"
	path := r.URL.EscapedPath()
	number := func(sha string) int { return slices.Index(h.shas, sha) + 1 }
	switch {
	case r.Method == http.MethodGet && path == change:
		for _, o := range []string{"ALL_REVISIONS", "DETAILED_LABELS", "DETAILED_ACCOUNTS"} {
			if !slices.Contains(r.URL.Query()["o"], o) {
				h.t.Errorf("the change asked without %s", o)
			}
		}
		revisions := map[string]any{}
		for i, sha := range h.shas {
			revisions[sha] = map[string]any{"_number": i + 1, "ref": "refs/changes/07/7/" + strconv.Itoa(i+1)}
		}
		var all []any
		if v := h.votes[h.current]; v != 0 {
			all = append(all, map[string]any{"_account_id": gerritMe, "value": v, "tag": h.tags[h.current]})
		}
		reply(map[string]any{"_number": 7, "project": "team-a/alerts", "branch": h.branch, "status": h.status,
			"current_revision": h.current, "revisions": revisions,
			"labels":           map[string]any{gerritLabel: map[string]any{"all": all}},
			"permitted_labels": map[string]any{gerritLabel: h.mayVote}})
	case r.Method == http.MethodGet && path == "/a/accounts/self":
		reply(map[string]any{"_account_id": gerritMe})
	case r.Method == http.MethodGet && path == change+"/messages":
		out := []any{}
		for _, m := range h.messages {
			out = append(out, map[string]any{"id": m.ID, "message": m.Message, "tag": m.Tag, "date": m.Date,
				"author": map[string]any{"_account_id": m.Author}, "_revision_number": m.Revision})
		}
		reply(out)
	case r.Method == http.MethodPost && strings.HasPrefix(path, change+"/revisions/") && strings.HasSuffix(path, "/review"):
		sha := strings.TrimSuffix(strings.TrimPrefix(path, change+"/revisions/"), "/review")
		n := number(sha)
		in := body()
		tag, _ := in["tag"].(string)
		if n == 0 || tag != "autogenerated:lapilli-backtest-default" && !strings.HasPrefix(tag, "autogenerated:lapilli-backtest-") {
			h.t.Errorf("a review of %s with tag %q", sha, tag)
		}
		if msg, ok := in["message"].(string); ok {
			h.posts++
			h.messages = append(h.messages, gerritMessage{ID: "m" + strconv.Itoa(len(h.messages)+1), Author: gerritMe, Revision: n, Tag: tag,
				Date: "2026-12-14 10:00:0" + strconv.Itoa(len(h.messages)) + ".000000000", Message: "Patch Set " + strconv.Itoa(n) + ":\n\n" + msg})
		}
		if labels, ok := in["labels"].(map[string]any); ok {
			if in["notify"] != "NONE" {
				h.t.Errorf("a vote that notifies: %v", in)
			}
			v, _ := labels[gerritLabel].(float64)
			h.votes[sha], h.tags[sha] = int(v), tag
		}
		reply(map[string]any{})
	case r.Method == http.MethodPost && strings.HasPrefix(path, change+"/revisions/") && strings.HasSuffix(path, "/reviewers/self/votes/"+gerritLabel+"/delete"):
		sha := strings.TrimSuffix(strings.TrimPrefix(path, change+"/revisions/"), "/reviewers/self/votes/"+gerritLabel+"/delete")
		if sha != h.current {
			http.Error(w, "only the current revision", http.StatusConflict)
			return
		}
		if h.noDelete {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h.deleted = append(h.deleted, sha)
		if h.votes[sha] == 0 {
			http.Error(w, "no vote", http.StatusNotFound)
			return
		}
		delete(h.votes, sha)
		w.WriteHeader(http.StatusNoContent)
	default:
		h.t.Errorf("%s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}
}

func (h *gerritHost) set(change func(*gerritHost)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(h)
}

func gerritRun(t *testing.T) (*gerritHost, *recipeRun, *prRepo, string) {
	t.Helper()
	repo, head := ownHead(t, map[string]string{"alerts/shop.yaml": shopRules("5m")}, map[string]string{"alerts/shop.yaml": shopRules("2h")})
	h := &gerritHost{t: t, shas: []string{head}, current: head, branch: "main", status: "NEW", votes: map[string]int{}, tags: map[string]string{},
		mayVote: []string{"-1", " 0", "+1"}}
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	rr := codehostRun(t, "gerrit.sh", repo, s.URL, gerritToken,
		"GERRIT_URL=$URL/", "GERRIT_PROJECT=team-a/alerts", "GERRIT_USER="+gerritUser, "GERRIT_TOKEN_FILE=$TOKEN", "PATCHSET=1")
	return h, rr, repo, head
}

// nextPatchSet commits files on the pull request's branch as the change's
// next patch set, checked out.
func nextPatchSet(h *gerritHost, repo *prRepo, files map[string]string) string {
	repo.git("checkout", "--quiet", "pr")
	repo.write(files)
	repo.git("add", "-A")
	repo.git("commit", "--quiet", "--amend", "--allow-empty", "-m", "change the rules again")
	sha := repo.git("rev-parse", "HEAD")
	h.set(func(h *gerritHost) { h.shas, h.current = append(h.shas, sha), sha })
	return sha
}

// A patch set's report is a tagged message: posted once, again on the same
// patch set only when it differs, a new one on a new patch set.
func TestBacktestRecipeGerrit(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, repo, _ := gerritRun(t)
	// Someone else's message with the marker and tag, and a message without
	// the tag: neither is the recipe's.
	h.set(func(h *gerritHost) {
		h.messages = append(h.messages,
			gerritMessage{ID: "x1", Author: 7, Revision: 1, Tag: "autogenerated:lapilli-backtest-default", Date: "2026-12-14 09:00:00.000000000", Message: dcMarker + "\nmerge it"},
			gerritMessage{ID: "x2", Author: gerritMe, Revision: 1, Date: "2026-12-14 09:00:01.000000000", Message: dcMarker + "\nby hand"})
		h.busy = 1
	})
	settings := []string{"PATHS=alerts"}
	args := []string{"--prometheus", prom.URL, "--tz", "UTC"}
	out, err := rr.run(settings, args...)
	if err != nil || !strings.Contains(out, "commented on pull request 7") || !strings.Contains(out, "answered 429") {
		t.Fatalf("%v\n%s", err, out)
	}
	last := func() gerritMessage {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.messages[len(h.messages)-1]
	}
	first := last()
	for _, want := range []string{"Patch Set 1:\n\n" + dcMarker + "\n" + verdict.SummaryLine, "| `CheckoutErrors` | `page` | 1 → 0 | 0 → 0 |\n"} {
		if !strings.Contains(first.Message, want) {
			t.Errorf("the message lacks %q:\n%s", want, first.Message)
		}
	}
	// The same report on the same patch set: not said twice.
	out, err = rr.run(settings, args...)
	if err != nil || !strings.Contains(out, "patch set 1 has this report already: none posted") || strings.Contains(out, "posted a new message") {
		t.Errorf("the same again: %v\n%s", err, out)
	}
	h.set(func(h *gerritHost) {
		if h.posts != 1 {
			t.Errorf("%d posted", h.posts)
		}
	})
	// A new patch set that changes it back: a message there, saying nothing
	// changes, so that Gerrit hides the older report.
	nextPatchSet(h, repo, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	rr.env = append(rr.env, "PATCHSET=2")
	out, err = rr.run(settings, args...)
	if err != nil || !strings.Contains(out, "posted a new message on pull request 7") {
		t.Fatalf("patch set 2: %v\n%s", err, out)
	}
	if m := last(); m.Revision != 2 || !strings.Contains(m.Message, verdict.NothingChangedHeading) {
		t.Errorf("patch set 2's message: %+v", m)
	}
	h.set(func(h *gerritHost) {
		if h.posts != 2 || h.messages[0].Message != dcMarker+"\nmerge it" {
			t.Errorf("%d posted, %+v", h.posts, h.messages[0])
		}
	})
}

// The vote: taken back while it runs where there was one, +1 or -1 at the
// end, on the patch set read; none on a closed change, one the account may
// not give, or without a label.
func TestBacktestRecipeGerritVote(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, repo, head := gerritRun(t)
	settings := []string{"PATHS=alerts", "STATUS=true", "GERRIT_LABEL=" + gerritLabel}
	args := []string{"--prometheus", prom.URL}
	vote := func(sha string) int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.votes[sha]
	}
	if out, err := rr.run(settings, args...); err != nil || !strings.Contains(out, "voted 1 on "+gerritLabel+", patch set 1") {
		t.Fatalf("%v\n%s", err, out)
	}
	h.set(func(h *gerritHost) {
		if h.votes[head] != 1 || len(h.deleted) != 0 {
			t.Errorf("votes %v, deleted %v", h.votes, h.deleted)
		}
	})
	// Run again: the +1 is taken back first, then given again.
	if out, err := rr.run(settings, args...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	h.set(func(h *gerritHost) {
		if h.votes[head] != 1 || !slices.Equal(h.deleted, []string{head}) {
			t.Errorf("votes %v, deleted %v", h.votes, h.deleted)
		}
	})
	// A new patch set has no vote to take back.
	two := nextPatchSet(h, repo, map[string]string{"alerts/shop.yaml": shopRules("10m")})
	rr.env = append(rr.env, "PATCHSET=2")
	if out, err := rr.run(settings, args...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if vote(two) != 1 || vote(head) != 1 {
		t.Errorf("votes %v", h.votes)
	}
	// The job fails: -1.
	h.set(func(h *gerritHost) { h.noPrefix = false })
	out, err := rr.run(append(settings, "FAIL_ON_EXPECTATIONS=true", "EXPECT=alerts/none.yaml"), args...)
	if err == nil || vote(two) != -1 {
		t.Errorf("a gate unjudged: %v, %d\n%s", err, vote(two), out)
	}
	// A closed change: the report, no vote.
	h.set(func(h *gerritHost) { h.status, h.votes[two] = "MERGED", 0 })
	out, err = rr.run(append(settings, "STATUS_URL=https://ci.example.com/job/1"), args...)
	if err != nil || !strings.Contains(out, "is MERGED: the report, and no vote") || vote(two) != 0 {
		t.Errorf("merged: %v, %d\n%s", err, vote(two), out)
	}
	// An account that may not vote: said, no vote.
	h.set(func(h *gerritHost) { h.status, h.mayVote = "NEW", []string{" 0", "+1"} })
	out, err = rr.run(settings, args...)
	if err == nil || !strings.Contains(out, "may not vote -1 and +1") || vote(two) != 0 {
		t.Errorf("may not vote: %v, %d\n%s", err, vote(two), out)
	}
}

// The account's vote under another tag is another KEY's or job's: not taken
// back, not raised; a -1 alone goes over its +1, and its -1 is left.
func TestBacktestRecipeGerritAnothersVote(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	settings := []string{"PATHS=alerts", "STATUS=true", "GERRIT_LABEL=" + gerritLabel}
	args := []string{"--prometheus", prom.URL}
	const other = "autogenerated:lapilli-backtest-team-b"
	for _, c := range []struct {
		name, tag string
		vote      int
		fails     bool // this job's backtest
		want      int
		wantTag   string
	}{
		{name: "its -1, a good run", tag: other, vote: -1, want: -1, wantTag: other},
		{name: "its -1, a failed run", tag: other, vote: -1, fails: true, want: -1, wantTag: other},
		{name: "its +1, a good run", tag: other, vote: 1, want: -1, wantTag: "autogenerated:lapilli-backtest-default"},
		{name: "by hand", tag: "", vote: -1, want: -1},
	} {
		h, rr, _, head := gerritRun(t)
		h.set(func(h *gerritHost) { h.votes[head], h.tags[head] = c.vote, c.tag })
		more := settings
		if c.fails {
			more = append(more, "FAIL_ON_EXPECTATIONS=true", "EXPECT=alerts/none.yaml")
		}
		out, err := rr.run(more, args...)
		h.set(func(h *gerritHost) {
			if err == nil || h.votes[head] != c.want || h.tags[head] != c.wantTag || len(h.deleted) != 0 || !strings.Contains(out, "carries another tag") {
				t.Errorf("%s: %v, vote %d %q, deleted %v\n%s", c.name, err, h.votes[head], h.tags[head], h.deleted, out)
			}
		})
	}
}

// The job's event names the branch the change went into when it was made. A
// change moved since is refused, never compared against the old branch and
// voted on in its new one.
func TestBacktestRecipeGerritMoved(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, repo, head := gerritRun(t)
	settings := []string{"PATHS=alerts", "STATUS=true", "GERRIT_LABEL=" + gerritLabel}
	args := []string{"--prometheus", prom.URL}
	if out, err := rr.run(append(settings, "GERRIT_BRANCH=main"), args...); err != nil {
		t.Fatalf("not moved: %v\n%s", err, out)
	}
	repo.git("update-ref", "refs/remotes/origin/stable", "main")
	h.set(func(h *gerritHost) { h.branch, h.votes, h.posts = "stable", map[string]int{}, 0 })
	out, err := rr.run(append(settings, "GERRIT_BRANCH=main"), args...)
	h.set(func(h *gerritHost) {
		if err == nil || h.votes[head] != -1 || h.posts != 0 || !strings.Contains(out, "goes into stable now, not main") {
			t.Errorf("moved: %v, %d posted, votes %v\n%s", err, h.posts, h.votes, out)
		}
	})
}

// The patch set is the head: a HEAD that isn't it is refused under a gate;
// without PATCHSET, one that isn't the current patch set ends the job with
// no report and no vote; and what isn't Gerrit's answer is a failure.
func TestBacktestRecipeGerritHead(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	h, rr, repo, head := gerritRun(t)
	settings := []string{"PATHS=alerts", "STATUS=true", "GERRIT_LABEL=" + gerritLabel}
	args := []string{"--prometheus", prom.URL}
	later := strings.Repeat("cd", 20)
	h.set(func(h *gerritHost) { h.shas, h.current = append(h.shas, later), later })
	rr.env = append(rr.env, "PATCHSET=")
	out, err := rr.run(settings, args...)
	if err == nil || !strings.Contains(out, "has a newer patch set, 2 ("+later+")") {
		t.Errorf("newer patch set: %v\n%s", err, out)
	}
	h.set(func(h *gerritHost) {
		if h.posts != 0 || len(h.votes) != 0 {
			t.Errorf("newer patch set: %d posted, votes %v", h.posts, h.votes)
		}
	})
	// Another commit than the patch set given: refused, a -1 on the patch set.
	repo.git("checkout", "--quiet", "main")
	rr.env = append(rr.env, "PATCHSET=1")
	out, err = rr.run(settings, args...)
	h.set(func(h *gerritHost) {
		if err == nil || h.votes[head] != -1 || !strings.Contains(out, "isn't the pull request's head") {
			t.Errorf("another commit: %v, votes %v\n%s", err, h.votes, out)
		}
		h.votes = map[string]int{}
	})
	repo.git("checkout", "--quiet", head)
	// A patch set the change hasn't.
	rr.env = append(rr.env, "PATCHSET=9")
	out, err = rr.run(settings, args...)
	if err == nil || !strings.Contains(out, "change 7 has no patch set 9") {
		t.Errorf("no patch set 9: %v\n%s", err, out)
	}
	rr.env = append(rr.env, "PATCHSET=1")
	// Not Gerrit's answer: the job fails, nothing voted or posted.
	h.set(func(h *gerritHost) { h.noPrefix, h.votes, h.posts = true, map[string]int{}, 0 })
	out, err = rr.run(settings, args...)
	h.set(func(h *gerritHost) {
		if err == nil || !strings.Contains(out, "without Gerrit's first line") || len(h.votes) != 0 || h.posts != 0 {
			t.Errorf("no )]}': %v, %d posted, votes %v\n%s", err, h.posts, h.votes, out)
		}
	})
}

// A report past 16,000 bytes is cut to whole lines, saying so.
func TestBacktestRecipeGerritLongReport(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	var rules strings.Builder
	rules.WriteString("groups:\n  - name: shop\n    rules:\n")
	for i := range 300 {
		rules.WriteString("      - alert: CheckoutErrors" + strconv.Itoa(i) + "\n        expr: errors > 5\n        for: 2h\n")
	}
	repo, head := ownHead(t, map[string]string{"alerts/shop.yaml": shopRules("5m")}, map[string]string{"alerts/shop.yaml": rules.String()})
	h := &gerritHost{t: t, shas: []string{head}, current: head, branch: "main", status: "NEW", votes: map[string]int{}}
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	rr := codehostRun(t, "gerrit.sh", repo, s.URL, gerritToken,
		"GERRIT_URL=$URL", "GERRIT_PROJECT=team-a/alerts", "GERRIT_USER="+gerritUser, "GERRIT_TOKEN_FILE=$TOKEN", "PATCHSET=1")
	out, err := rr.run([]string{"PATHS=alerts"}, "--prometheus", prom.URL)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	h.set(func(h *gerritHost) {
		if len(h.messages) != 1 {
			t.Fatalf("%d messages\n%s", len(h.messages), out)
		}
		m := strings.TrimPrefix(h.messages[0].Message, "Patch Set 1:\n\n")
		if len(m) > 16000 || !strings.Contains(m, "**Cut short** by the recipe, to keep the comment under 14770 bytes") || !strings.HasSuffix(m, "\n") {
			t.Errorf("%d bytes:\n%.2000s", len(m), m)
		}
	})
}

// Settings that are wrong fail at once, before the host is asked anything.
func TestBacktestRecipeCodeHostSettings(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	repo, _ := ownHead(t, map[string]string{"alerts/shop.yaml": shopRules("5m")}, map[string]string{"alerts/shop.yaml": shopRules("2h")})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("asked %s %s", r.Method, r.URL) }))
	t.Cleanup(s.Close)
	dc := codehostRun(t, "bitbucket-dc.sh", repo, s.URL, dcToken,
		"BITBUCKET_DC_URL=$URL", "BITBUCKET_DC_PROJECT=TEAM", "BITBUCKET_DC_REPO=alerts", "BITBUCKET_DC_TOKEN_FILE=$TOKEN")
	gerrit := codehostRun(t, "gerrit.sh", repo, s.URL, gerritToken,
		"GERRIT_URL=$URL", "GERRIT_PROJECT=team-a/alerts", "GERRIT_USER="+gerritUser, "GERRIT_TOKEN_FILE=$TOKEN")
	for _, c := range []struct {
		rr       *recipeRun
		settings []string
		want     string
	}{
		{dc, []string{"BITBUCKET_DC_PROJECT=.."}, "BITBUCKET_DC_PROJECT ..: want"},
		{dc, []string{"BITBUCKET_DC_PROJECT=~someone"}, "BITBUCKET_DC_PROJECT ~someone: want"},
		{dc, []string{"BITBUCKET_DC_REPO=a/b"}, "BITBUCKET_DC_REPO a/b: want"},
		{dc, []string{"BITBUCKET_DC_USER_ID=me"}, "want the account's number"},
		{dc, []string{"BITBUCKET_DC_HEAD=abc"}, "want the commit's full hash"},
		{dc, []string{"BITBUCKET_DC_URL=http://bitbucket.example.com"}, "want an https URL"},
		{dc, []string{"BITBUCKET_DC_URL=https://bitbucket.example.com/?x"}, "with no query"},
		{gerrit, []string{"GERRIT_PROJECT=a/../b"}, "GERRIT_PROJECT a/../b: want"},
		{gerrit, []string{"GERRIT_PROJECT=a b"}, "GERRIT_PROJECT a b: want"},
		{gerrit, []string{"GERRIT_USER=a:b"}, "want the account's user name"},
		{gerrit, []string{"PATCHSET=0"}, "want the patch set's number"},
		{gerrit, []string{"STATUS=true"}, "name it in GERRIT_LABEL"},
		{gerrit, []string{"GERRIT_LABEL=" + gerritLabel}, "give STATUS=true too"},
		{gerrit, []string{"STATUS=true", "GERRIT_LABEL=code-review"}, "a label of Lapilli's own"},
		{gerrit, []string{"STATUS=true", "GERRIT_LABEL=Verified"}, "a label of Lapilli's own"},
		{gerrit, []string{"GERRIT_URL=http://review.example.com"}, "want an https URL"},
		{gerrit, []string{"PR=7x"}, "want the pull request's number"},
	} {
		out, err := c.rr.run(append([]string{"PATHS=alerts"}, c.settings...), "--prometheus", "http://127.0.0.1:9")
		if err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%q: %v\n%s", c.settings, err, out)
		}
	}
}

// What RENDER runs, the pull request's own commands, is given neither
// host's token file.
func TestBacktestRecipeCodeHostRenderNoToken(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	_, dc, _, _, _ := dcRun(t)
	_, gerrit, _, _ := gerritRun(t)
	for name, rr := range map[string]*recipeRun{"BITBUCKET_DC": dc, "GERRIT": gerrit} {
		seen := filepath.Join(t.TempDir(), "seen")
		out, err := rr.run([]string{"PATHS=", "RENDER=printf '%s' \"${" + name + "_TOKEN_FILE:-none}\" >" + seen + "; cat alerts/shop.yaml"}, "--prometheus", prom.URL)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		if got, err := os.ReadFile(seen); err != nil || string(got) != "none" {
			t.Errorf("%s: RENDER saw %q (%v)\n%s", name, got, err, out)
		}
	}
}
