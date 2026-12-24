package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The pull request watch (recipes/watch/, docs/design/hooks.md): each
// head not yet backtested runs the host's backtest script, unchanged,
// through a stand-in for serve's backtest port, against a stand-in for the
// host's API and git over http on loopback. Rounds are counted
// (ONCE, ROUNDS) and ends are waited for by what was said, never by time.

const watchRecipes = "../../recipes/watch/"

const (
	watchRepoID = 1234
	watchToken  = "host-token-0123456789"
	watchBot    = "lapilli-bot"
)

// watchPull is a pull request of the stand-in's.
type watchPull struct {
	number           int
	head, base       string
	headRepo, baseID int
	draft            bool
	// src is the source branch ("pr" when empty), flow Gitea's (1 for a
	// pull request pushed to refs/for/).
	src  string
	flow int
	// body is the size of the pull request's description, in bytes.
	body int
	// raw, when set, is listed in place of the rest.
	raw string
}

type watchStatus struct {
	sha, state, context, text, url, creator string
	at                                      time.Time
}

// watchHost is a stand-in for GitHub: the pulls list, with an ETag, a
// head's statuses, a pull request's comments, and an App's installation
// tokens.
type watchHost struct {
	t *testing.T

	mu       sync.Mutex
	pulls    []watchPull
	statuses []watchStatus
	comments map[int][]hostComment
	nextID   int
	requests []string
	// limit answers the list with the rate limit's 403.
	limit bool
	// onStatus is called, h.mu held, as a status is set.
	onStatus func(watchStatus)
	// key verifies an App's JWT; expires is the installation token's
	// expiry, from now; mints what was asked.
	key     *rsa.PublicKey
	expires time.Duration
	mints   []map[string]any
	// The merge queue (step 4): POST /graphql (and a server of one's own's
	// /api/graphql) answers gqlBody with gqlCode (200 when 0) and keeps
	// each request's body in gqls; GET .../git/matching-refs/... answers
	// the body refsBody holds for the path after /repos/o/r/, or [].
	gqlBody  string
	gqlCode  int
	gqls     []string
	refsBody map[string]string
	// refsLink is the Link header of the refs' answer, when set.
	refsLink string
}

func newWatchHost(t *testing.T) *watchHost {
	return &watchHost{t: t, comments: map[int][]hostComment{}, expires: time.Hour}
}

func (h *watchHost) set(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f()
}

func (h *watchHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests = append(h.requests, r.Method+" "+r.URL.Path)
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	if strings.HasPrefix(r.URL.Path, "/app/installations/") {
		h.mint(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+watchToken {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodPost && (r.URL.Path == "/graphql" || r.URL.Path == "/api/graphql") {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		h.gqls = append(h.gqls, string(body))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(max(h.gqlCode, 200))
		io.WriteString(w, h.gqlBody)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/s/pulls" {
		// A second repository, with no pull request, for the doorbell's tests.
		reply(200, []any{})
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/repos/o/r/")
	if !ok {
		h.t.Errorf("%s %s", r.Method, r.URL)
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(rest, "/")
	page := func(n int) (int, int) {
		size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		p, _ := strconv.Atoi(r.URL.Query().Get("page"))
		// A list of pull requests may be asked for in smaller pages.
		if size < 1 || size > 100 || size != 100 && rest != "pulls" || p < 1 {
			h.t.Errorf("listed without paging: %s", r.URL)
			return 0, 0
		}
		return min((p-1)*size, n), min(p*size, n)
	}
	switch {
	case r.Method == http.MethodGet && rest == "pulls":
		if h.limit {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
			reply(403, map[string]string{"message": "API rate limit exceeded"})
			return
		}
		if q := r.URL.Query(); q.Get("state") != "open" || q.Get("sort") != "updated" || q.Get("direction") != "desc" {
			h.t.Errorf("the pulls listed as %s", r.URL.RawQuery)
		}
		from, to := page(len(h.pulls))
		list := []any{}
		for _, p := range h.pulls[from:to] {
			if p.raw != "" {
				list = append(list, json.RawMessage(p.raw))
				continue
			}
			list = append(list, map[string]any{"number": p.number, "draft": p.draft, "title": "Title " + strconv.Itoa(p.number) + " $(touch /tmp/pwned)",
				"body": strings.Repeat("x", p.body),
				"head": map[string]any{"sha": p.head, "ref": "branch-name", "repo": map[string]any{"id": p.headRepo}},
				"base": map[string]any{"ref": p.base, "repo": map[string]any{"id": p.baseID, "default_branch": "main"}}})
		}
		b, _ := json.Marshal(list)
		etag := fmt.Sprintf(`W/"%x"`, sha256.Sum256(b))
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Write(b)
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "commits" && parts[2] == "statuses":
		var all []any
		for i := len(h.statuses) - 1; i >= 0; i-- {
			if s := h.statuses[i]; s.sha == parts[1] {
				all = append(all, map[string]any{"state": s.state, "context": s.context, "description": s.text,
					"created_at": s.at.UTC().Format(time.RFC3339), "creator": map[string]any{"login": s.creator}})
			}
		}
		from, to := page(len(all))
		reply(200, append([]any{}, all[from:to]...))
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "git/matching-refs/"):
		body, ok := h.refsBody[rest]
		if !ok {
			body = "[]"
		}
		w.Header().Set("Content-Type", "application/json")
		if h.refsLink != "" {
			w.Header().Set("Link", h.refsLink)
		}
		io.WriteString(w, body)
	case r.Method == http.MethodPost && len(parts) == 2 && parts[0] == "statuses":
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		s := watchStatus{parts[1], in["state"], in["context"], in["description"], in["target_url"], watchBot, time.Now()}
		h.statuses = append(h.statuses, s)
		if h.onStatus != nil {
			h.onStatus(s)
		}
		reply(201, map[string]any{"id": len(h.statuses)})
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "issues" && parts[2] == "comments":
		n, _ := strconv.Atoi(parts[1])
		list := []any{}
		from, to := page(len(h.comments[n]))
		for _, c := range h.comments[n][from:to] {
			list = append(list, map[string]any{"id": c.ID, "body": c.Body, "user": map[string]any{"login": c.Author}})
		}
		reply(200, list)
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "issues" && parts[2] == "comments":
		n, _ := strconv.Atoi(parts[1])
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		h.nextID++
		h.comments[n] = append(h.comments[n], hostComment{ID: h.nextID, Author: watchBot, Body: in["body"]})
		reply(201, map[string]any{"id": h.nextID})
	case r.Method == http.MethodPatch && len(parts) == 3 && parts[0] == "issues" && parts[1] == "comments":
		id, _ := strconv.Atoi(parts[2])
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		for n := range h.comments {
			for i := range h.comments[n] {
				if h.comments[n][i].ID == id {
					h.comments[n][i].Body = in["body"]
					reply(200, map[string]any{"id": id})
					return
				}
			}
		}
		http.NotFound(w, r)
	default:
		h.t.Errorf("%s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}
}

// mint answers an installation token to a JWT the App's key signed.
func (h *watchHost) mint(w http.ResponseWriter, r *http.Request) {
	jwt, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.Split(jwt, ".")
	if !ok || len(parts) != 3 || h.key == nil || r.URL.Path != "/app/installations/99/access_tokens" || r.Method != http.MethodPost {
		h.t.Errorf("a token asked: %s %s", r.Method, r.URL)
		w.WriteHeader(401)
		return
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || rsa.VerifyPKCS1v15(h.key, crypto.SHA256, sum[:], sig) != nil {
		h.t.Error("the JWT's signature isn't the App's")
		w.WriteHeader(401)
		return
	}
	var head, claims map[string]any
	for i, to := range []*map[string]any{&head, &claims} {
		b, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil || json.Unmarshal(b, to) != nil {
			h.t.Errorf("the JWT's part %d: %q", i, parts[i])
		}
	}
	iat, _ := claims["iat"].(float64)
	exp, _ := claims["exp"].(float64)
	if head["alg"] != "RS256" || claims["iss"] != "Iv1.client" || exp-iat != 600 {
		h.t.Errorf("the JWT: %v %v", head, claims)
	}
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	h.mints = append(h.mints, body)
	w.WriteHeader(201)
	json.NewEncoder(w).Encode(map[string]any{"token": watchToken, "expires_at": time.Now().Add(h.expires).UTC().Format(time.RFC3339)})
}

// gitHost serves bare repositories under dir over http, to the token
// alone, as git http-backend does; it keeps each request's Authorization.
type gitHost struct {
	url, dir string
	handler  http.Handler
	mu       sync.Mutex
	auths    []string
	requests int
}

func newGitHost(t *testing.T, user string) *gitHost {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("no git")
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("no git-http-backend")
	}
	g := &gitHost{dir: t.TempDir()}
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + g.dir, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+watchToken))
	g.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.requests++
		g.auths = append(g.auths, r.Header.Get("Authorization"))
		g.mu.Unlock()
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		h.ServeHTTP(w, r)
	})
	s := httptest.NewServer(g.handler)
	t.Cleanup(s.Close)
	g.url = s.URL
	return g
}

func (g *gitHost) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.requests
}

// publish pushes repo's branches to the bare repository name, and head to
// ref in it.
func (g *gitHost) publish(repo *prRepo, name string, refs ...string) {
	repo.t.Helper()
	bare := filepath.Join(g.dir, name)
	if _, err := os.Stat(bare); err != nil {
		os.MkdirAll(filepath.Dir(bare), 0o755)
		repo.git("clone", "--quiet", "--bare", repo.dir, bare)
	}
	repo.git(append([]string{"push", "--quiet", "--force", bare}, refs...)...)
}

// watchSetup is the watch, and what it is run with: a repository whose
// pull request 7 slows a rule, published over http.
type watchSetup struct {
	t          *testing.T
	host       *watchHost
	git        *gitHost
	srv        *serveStandIn
	repo       *prRepo
	head, dir  string
	configFile string
	env        []string
}

func watchShell() string {
	if s := os.Getenv("RECIPE_SH"); s != "" {
		return s
	}
	return "sh"
}

func newWatchSetup(t *testing.T) *watchSetup {
	t.Helper()
	needRecipeTools(t)
	w := &watchSetup{t: t, host: newWatchHost(t), git: newGitHost(t, "x-access-token"), srv: newServeStandIn(t), dir: t.TempDir()}
	w.repo = newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "README.md": "x\n"})
	w.repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	w.head = w.repo.git("rev-parse", "pr")
	w.git.publish(w.repo, "o/r.git", "main", "pr:refs/pull/7/head")
	w.host.set(func() {
		w.host.pulls = []watchPull{{number: 7, head: w.head, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}
	})
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))

	hs := httptest.NewServer(w.host)
	t.Cleanup(hs.Close)
	tok := filepath.Join(w.dir, "token")
	os.WriteFile(tok, []byte(watchToken+"\n"), 0o600)
	serveTok := filepath.Join(w.dir, "serve-token")
	os.WriteFile(serveTok, []byte(servePlain+"\n"), 0o600)
	w.configFile = filepath.Join(w.dir, "repositories.json")
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`)
	w.env = append(append([]string{}, w.repo.env...), "HOME="+w.repo.home, "WORK_DIR="+filepath.Join(w.dir, "work"), "WATCH_SH="+watchShell(),
		"LAPILLI_SERVE="+w.srv.url, "LAPILLI_SERVE_TOKEN_FILE="+serveTok, "WATCH_CONFIG="+w.configFile, "SERVE_POLL=0",
		"GITHUB_API="+hs.URL, "GITHUB_URL="+w.git.url, "GITHUB_TOKEN_FILE="+tok, "GITHUB_LOGIN="+watchBot, "ONCE=true")
	return w
}

func (w *watchSetup) config(s string) {
	if err := os.WriteFile(w.configFile, []byte(s), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// start starts the watch of host's script; wait gives what it said.
func (w *watchSetup) start(script string, settings ...string) (*exec.Cmd, func() (string, error)) {
	w.t.Helper()
	path, err := filepath.Abs(watchRecipes + script)
	if err != nil {
		w.t.Fatal(err)
	}
	cmd := exec.Command(watchShell(), path)
	cmd.Dir = w.dir
	cmd.Env = append(append([]string{}, w.env...), settings...)
	log := filepath.Join(w.t.TempDir(), "watch.log")
	f, err := os.Create(log)
	if err != nil {
		w.t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	return cmd, func() (string, error) {
		err := cmd.Wait()
		f.Close()
		b, _ := os.ReadFile(log)
		return string(b), err
	}
}

func (w *watchSetup) run(settings ...string) string {
	w.t.Helper()
	_, wait := w.start("github.sh", settings...)
	out, err := wait()
	if err != nil {
		w.t.Fatalf("the watch: %v\n%s", err, out)
	}
	return out
}

func (w *watchSetup) lastStatuses() []watchStatus {
	w.host.mu.Lock()
	defer w.host.mu.Unlock()
	return slices.Clone(w.host.statuses)
}

func (w *watchSetup) body(pr int) []hostComment {
	w.host.mu.Lock()
	defer w.host.mu.Unlock()
	return slices.Clone(w.host.comments[pr])
}

func (w *watchSetup) requests() []string {
	w.host.mu.Lock()
	defer w.host.mu.Unlock()
	r := w.host.requests
	w.host.requests = nil
	return r
}

// A new head is backtested by github.sh: the comment and the status are
// what github.sh writes run as GitHub Actions runs it, for the same
// commits. The next round asks nothing but the list, answered 304.
func TestWatchBacktestsANewHead(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)

	// The same pull request as a CI job sees it.
	ci := serveRun(t, backtestHosts[0], w.repo, w.srv)
	event := filepath.Join(t.TempDir(), "event.json")
	os.WriteFile(event, []byte(`{"pull_request":{"number":7,"head":{"sha":"`+w.head+`"},"base":{"ref":"main"}},"repository":{"default_branch":"main"}}`), 0o600)
	w.repo.git("checkout", "--quiet", "--detach", w.head)
	w.repo.git("update-ref", "refs/remotes/origin/main", "main")
	if out, err := ci.run([]string{"STATUS=true", "PATHS=alerts", "GITHUB_ACTIONS=true", "GITHUB_EVENT_NAME=pull_request", "GITHUB_EVENT_PATH=" + event, "GITHUB_BASE_REF=main",
		"GITHUB_LOGIN=" + watchBot, "STATUS_URL=https://ci.example.com/runs"}, "--since", "14d"); err != nil {
		t.Fatalf("the CI job: %v\n%s", err, out)
	}
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))

	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d"}]}`)
	out := w.run("STATUS_URL=https://ci.example.com/runs")
	posted := w.body(7)
	ciPosted := ci.host.mine()
	// The stand-in's account for the CI job is the same bot.
	var ciBody string
	ci.host.set(func(h *commentHost) {
		for _, c := range h.comments {
			ciBody = c.Body
		}
	})
	if len(posted) != 1 || posted[0].Body != ciBody || ciBody == "" {
		t.Fatalf("the watch's comment isn't the CI job's (%d, %d):\n%v\n%q\n%s", len(posted), len(ciPosted), posted, ciBody, out)
	}
	got := w.lastStatuses()
	var ciStatuses []hostStatus
	ci.host.set(func(h *commentHost) { ciStatuses = slices.Clone(h.statuses) })
	if len(got) != 2 || len(ciStatuses) != 2 {
		t.Fatalf("statuses %v, the CI job's %v\n%s", got, ciStatuses, out)
	}
	for i, s := range got {
		c := ciStatuses[i]
		if s.sha != c.SHA || s.state != c.State || s.context != c.Context || s.text != c.Text || s.url != c.URL || s.sha != w.head {
			t.Errorf("status %d: %v, the CI job's %v", i, s, c)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Title 7") || strings.Contains(line, "branch-name") {
			t.Errorf("a title or a branch's name in the log: %s", line)
		}
	}
	if !strings.Contains(out, "[1234#7] ") || !strings.Contains(out, "the backtest script ended (0)") {
		t.Errorf("the log: %s", out)
	}

	w.requests()
	git := w.git.count()
	out = w.run()
	if r := w.requests(); !slices.Equal(r, []string{"GET /repos/o/r/pulls"}) || w.git.count() != git {
		t.Errorf("a round after: asked %v, git %d\n%s", r, w.git.count()-git, out)
	}
	if posts, _, _ := w.srv.counts(); posts != 1 {
		t.Errorf("serve was sent %d", posts)
	}
}

// What a pull request is, and what it says of itself, keeps it out before
// anything is fetched: a fork's, one whose repository is gone, one into a
// branch not named, a draft when drafts are left out, and each field that
// isn't as the host's reference has it, its value never in the log or a
// URL.
func TestWatchLeavesOut(t *testing.T) {
	parallel(t)
	head := strings.Repeat("a", 40)
	pull := func(number, headSHA, base, headRepo, draft string) string {
		return `{"number":` + number + `,"draft":` + draft + `,"head":{"sha":` + headSHA + `,"repo":` + headRepo +
			`},"base":{"ref":` + base + `,"repo":{"id":1234,"default_branch":"main"}}}`
	}
	q := strconv.Quote
	mine := `{"id":1234}`
	for name, c := range map[string]struct {
		pull, setting, count string
	}{
		"a fork":                       {pull("7", q(head), q("main"), `{"id":99}`, "false"), "", "1 of forks"},
		"a head repository gone":       {pull("7", q(head), q("main"), "null", "false"), "", "1 of forks"},
		"a head repository not one":    {pull("7", q(head), q("main"), `"o/r"`, "false"), "", "1 of forks"},
		"a branch not named":           {pull("7", q(head), q("main"), mine, "false"), "BRANCHES=release other", "0 of forks"},
		"a draft":                      {pull("7", q(head), q("main"), mine, "true"), "DRAFTS=false", "0 of forks"},
		"a number with letters":        {pull(`"7;id"`, q(head), q("main"), mine, "false"), "", "1 not as"},
		"a number too great":           {pull("2147483648", q(head), q("main"), mine, "false"), "", "1 not as"},
		"a head of 39":                 {pull("7", q(head[:39]), q("main"), mine, "false"), "", "1 not as"},
		"a head in capitals":           {pull("7", q(strings.Repeat("A", 40)), q("main"), mine, "false"), "", "1 not as"},
		"a head with a line break":     {pull("7", `"`+head+`\n"`, q("main"), mine, "false"), "", "1 not as"},
		"a branch with a space":        {pull("7", q(head), q("ma in"), mine, "false"), "", "1 not as"},
		"a branch with ;":              {pull("7", q(head), q("main;id"), mine, "false"), "", "1 not as"},
		"a branch with $(":             {pull("7", q(head), q("$(id)"), mine, "false"), "", "1 not as"},
		"a branch with a line break":   {pull("7", q(head), `"main\nid"`, mine, "false"), "", "1 not as"},
		"a branch with two dots":       {pull("7", q(head), q("a..b"), mine, "false"), "", "1 not as"},
		"a branch starting with -":     {pull("7", q(head), q("-x"), mine, "false"), "", "1 not as"},
		"a branch of 201":              {pull("7", q(head), q(strings.Repeat("b", 201)), mine, "false"), "", "1 not as"},
		"a draft that isn't a boolean": {pull("7", q(head), q("main"), mine, `"no"`), "", "1 not as"},
		"not an object":                {`"pull"`, "", "1 not as"},
		"no head":                      {`{"number":7,"base":{"ref":"main","repo":{"id":1234,"default_branch":"main"}},"draft":false}`, "", "1 not as"},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			w.host.set(func() { w.host.pulls = []watchPull{{raw: c.pull}} })
			var settings []string
			if c.setting != "" {
				settings = []string{c.setting}
			}
			out := w.run(settings...)
			if r := w.requests(); !slices.Equal(r, []string{"GET /repos/o/r/pulls"}) || w.git.count() != 0 {
				t.Errorf("asked %v, git %d\n%s", r, w.git.count(), out)
			}
			if posts, _, _ := w.srv.counts(); posts != 0 {
				t.Errorf("serve was sent %d", posts)
			}
			if !strings.Contains(out, c.count) {
				t.Errorf("no %q in the log: %s", c.count, out)
			}
			if strings.Contains(out, "id\n") || strings.Contains(out, "$(") || strings.Contains(out, "ma in") || strings.Contains(out, "bbbb") {
				t.Errorf("a field in the log: %s", out)
			}
		})
	}
	t.Run("a repository of another id", func(t *testing.T) {
		parallel(t)
		w := newWatchSetup(t)
		w.host.set(func() { w.host.pulls[0].baseID = 5 })
		_, wait := w.start("github.sh")
		out, err := wait()
		if err == nil || !strings.Contains(out, "a repository of another id") || w.git.count() != 0 {
			t.Errorf("err %v, git %d: %s", err, w.git.count(), out)
		}
	})
}

// A head kept from a lost record is looked up on the host: done where a
// status of the watch's own says a verdict; run again, RETRIES times at
// most, where one says it judged nothing or has been pending too long; one
// of another account counts for nothing.
func TestWatchAfterARestart(t *testing.T) {
	parallel(t)
	old, fresh := time.Now().Add(-2*time.Hour), time.Now()
	st := func(state, text, creator string, at time.Time) watchStatus {
		return watchStatus{state: state, context: "lapilli/backtest", text: text, creator: creator, at: at}
	}
	died := "the job ended before the backtest did: its log says why"
	failed := "the backtest failed, which fails no job without FAIL_ON_ERROR: the comment says why"
	for name, c := range map[string]struct {
		statuses []watchStatus
		run      bool
	}{
		"a success":                  {[]watchStatus{st("success", "backtested: 1 changed, 0 added, 0 removed", watchBot, old)}, false},
		"a failure that judged":      {[]watchStatus{st("failure", "the change leaves 1 incidents a rule caught", watchBot, old)}, false},
		"nothing changed":            {[]watchStatus{st("success", "nothing that decides when a rule fires changed", watchBot, old)}, false},
		"a pending too long":         {[]watchStatus{st("pending", "the backtest is running", watchBot, old)}, true},
		"a pending under way":        {[]watchStatus{st("pending", "the backtest is running", watchBot, fresh)}, false},
		"another account's":          {[]watchStatus{st("success", "backtested", "somebody", fresh)}, true},
		"a job that ended":           {[]watchStatus{st("failure", died, watchBot, old)}, true},
		"a job that ended lately":    {[]watchStatus{st("failure", died, watchBot, fresh)}, false},
		"a backtest that failed":     {[]watchStatus{st("success", failed, watchBot, old)}, true},
		"a gate that couldn't judge": {[]watchStatus{st("failure", "the expectations couldn't be judged: the comment says why", watchBot, old)}, true},
		"run RETRIES times": {[]watchStatus{st("failure", died, watchBot, old), st("failure", died, watchBot, old),
			st("success", failed, watchBot, old)}, false},
		"killed RETRIES times": {[]watchStatus{st("pending", "x", watchBot, old), st("pending", "x", watchBot, old), st("pending", "x", watchBot, old)}, false},
		"run twice":            {[]watchStatus{st("failure", died, watchBot, old), st("failure", died, watchBot, old)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			for _, s := range c.statuses {
				s.sha = w.head
				w.host.set(func() { w.host.statuses = append(w.host.statuses, s) })
			}
			out := w.run()
			posts, _, _ := w.srv.counts()
			if ran := posts == 1; ran != c.run {
				t.Errorf("serve was sent %d, want run %v\n%s", posts, c.run, out)
			}
		})
	}
}

// A run that leaves no status waits STALE once before another, not STALE
// from each look: with STALE a second it is run again, RETRIES times, and
// then left.
func TestWatchRunLeavingNoStatus(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	runs := filepath.Join(t.TempDir(), "runs")
	sh := filepath.Join(t.TempDir(), "sh")
	os.WriteFile(sh, []byte("#!/bin/sh\necho run >>'"+runs+"'\nexit 1\n"), 0o700)
	cmd, wait := w.start("github.sh", "ONCE=false", "POLL=0", "WATCH_POLL_MIN=0", "SERVE_WAIT=0s", "STALE=1s", "RETRIES=2", "WATCH_SH="+sh)
	// Three runs, then the word that it is left: ended by that word.
	log := cmd.Stdout.(*os.File).Name()
	for {
		b, _ := os.ReadFile(log)
		if strings.Contains(string(b), "judged nothing") || strings.Count(string(b), "backtesting") > 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cmd.Process.Signal(syscall.SIGTERM)
	out, err := wait()
	b, _ := os.ReadFile(runs)
	if err != nil || strings.Count(string(b), "run") != 3 {
		t.Errorf("%v: %d runs\n%s", err, strings.Count(string(b), "run"), out)
	}
}

// A pull request whose base changes is backtested again, its status named
// for the branch.
func TestWatchBaseChanged(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.run()
	w.repo.git("branch", "release", "main")
	w.git.publish(w.repo, "o/r.git", "release")
	w.host.set(func() { w.host.pulls[0].base = "release" })
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))
	out := w.run()
	got := w.lastStatuses()
	if posts, _, _ := w.srv.counts(); posts != 1 || len(got) != 4 || got[3].context != "lapilli/backtest (into release)" || got[3].state != "success" {
		t.Errorf("serve was sent %d, statuses %v\n%s", posts, got, out)
	}
}

// A head that moves while its run waits: the run is sent TERM, which
// cancels serve's backtest, and the new head is backtested.
func TestWatchSupersedes(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	var newHead string
	var mu sync.Mutex
	deleted, moved := false, false
	// Serve's stand-in keeps the first backtest waiting until it is
	// cancelled; the head moves at its first GET.
	inner := w.srv
	outer := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodDelete {
			deleted = true
		}
		if r.Method == http.MethodGet && !deleted {
			if !moved {
				moved = true
				w.repo.git("checkout", "--quiet", "pr")
				w.repo.write(map[string]string{"alerts/shop.yaml": shopRules("3h")})
				w.repo.git("commit", "--quiet", "-am", "more")
				head := w.repo.git("rev-parse", "HEAD")
				w.git.publish(w.repo, "o/r.git", "+pr:refs/pull/7/head")
				w.host.set(func() { newHead, w.host.pulls[0].head = head, head })
			}
			rw.WriteHeader(202)
			fmt.Fprint(rw, `{"state":"waiting","position":1}`)
			return
		}
		inner.ServeHTTP(rw, r)
	}))
	t.Cleanup(outer.Close)
	inner.answers(nil, []serveAnswer{serveDone(serveMarkdown(changedSummary))})

	started := make(chan *os.Process, 1)
	w.host.set(func() {
		w.host.onStatus = func(s watchStatus) {
			if s.state == "success" && s.sha == newHead {
				p := <-started
				p.Signal(syscall.SIGTERM)
				started <- p
			}
		}
	})
	cmd, wait := w.start("github.sh", "ONCE=false", "POLL=0", "WATCH_POLL_MIN=0", "SERVE_POLL=1", "LAPILLI_SERVE="+outer.URL)
	started <- cmd.Process
	out, err := wait()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	_, _, deletes := inner.counts()
	got := w.lastStatuses()
	var old, last []string
	for _, s := range got {
		if s.sha == w.head {
			old = append(old, s.state+" "+s.text)
		} else {
			last = append(last, s.state)
		}
	}
	if deletes != 1 || len(old) != 2 || !strings.HasPrefix(old[1], "failure the job ended before") || !slices.Equal(last, []string{"pending", "success"}) {
		t.Errorf("deletes %d, the old head's %v, the new's %v\n%s", deletes, old, last, out)
	}
	if !strings.Contains(out, "cancelled, as its head or its base moved") {
		t.Errorf("the log: %s", out)
	}
}

// ONLY_RULES leaves out a head that changes no file of the rules, and sets
// it no status.
func TestWatchOnlyRules(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.repo.git("checkout", "--quiet", "-B", "docs", "main")
	w.repo.write(map[string]string{"README.md": "more\n"})
	w.repo.git("commit", "--quiet", "-am", "docs")
	docs := w.repo.git("rev-parse", "HEAD")
	w.git.publish(w.repo, "o/r.git", "docs:refs/pull/8/head")
	w.host.set(func() {
		w.host.pulls = append(w.host.pulls, watchPull{number: 8, head: docs, base: "main", headRepo: watchRepoID, baseID: watchRepoID})
	})
	out := w.run("ONLY_RULES=true", "PARALLEL=1")
	got := w.lastStatuses()
	if posts, _, _ := w.srv.counts(); posts != 1 || len(got) != 2 || got[0].sha != w.head || len(w.body(8)) != 0 {
		t.Errorf("serve was sent %d, statuses %v\n%s", posts, got, out)
	}
	if !strings.Contains(out, "pull request 8 at "+docs+" changes no file of the rules") {
		t.Errorf("the log: %s", out)
	}
}

// A clone past MAX_CLONE_BYTES is removed and its repository left.
func TestWatchCloneTooBig(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	out := w.run("MAX_CLONE_BYTES=1")
	if posts, _, _ := w.srv.counts(); posts != 0 || !strings.Contains(out, "past MAX_CLONE_BYTES") {
		t.Errorf("serve was sent %d\n%s", posts, out)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "work", "e0", "repo.git")); !os.IsNotExist(err) {
		t.Errorf("the clone is kept: %v", err)
	}
}

// A rate limit ends the round, and nothing more is asked until the reset.
func TestWatchRateLimit(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.host.set(func() { w.host.limit = true })
	out := w.run("ONCE=false", "ROUNDS=3", "POLL=0", "WATCH_POLL_MIN=0")
	if r := w.requests(); len(r) != 1 || !strings.Contains(out, "rate limit (403)") {
		t.Errorf("asked %v\n%s", r, out)
	}
}

// shim puts a program before the real one that writes down its arguments
// and environment.
func shim(t *testing.T, env []string, name string) ([]string, func() (string, string)) {
	t.Helper()
	real, err := exec.LookPath(name)
	if err != nil {
		t.Skip("no " + name)
	}
	dir := t.TempDir()
	argv, envs := filepath.Join(dir, "argv"), filepath.Join(dir, "env")
	os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nfor a; do printf '%s\\n' \"$a\"; done >>\""+argv+"\"\nenv >>\""+envs+"\"\nexec \""+real+"\" \"$@\"\n"), 0o700)
	for i, kv := range env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			env[i] = "PATH=" + dir + string(os.PathListSeparator) + p
		}
	}
	return env, func() (string, string) {
		a, _ := os.ReadFile(argv)
		e, _ := os.ReadFile(envs)
		return string(a), string(e)
	}
}

// A GitHub App's token is minted for the configured repositories alone,
// narrowed to what the watch does, again only with less than ten minutes
// left; no token or key is on a command line, and the key's path is in no
// environment of what the watch runs.
func TestWatchAppToken(t *testing.T) {
	parallel(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		expires time.Duration
		mints   func(int) bool
	}{
		{"an hour", time.Hour, func(n int) bool { return n == 1 }},
		{"under ten minutes", 5 * time.Minute, func(n int) bool { return n > 1 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			if _, err := exec.LookPath("openssl"); err != nil {
				t.Skip("no openssl")
			}
			w := newWatchSetup(t)
			w.host.set(func() { w.host.key, w.host.expires = &key.PublicKey, c.expires })
			keyFile := filepath.Join(t.TempDir(), "app-private-key.pem")
			os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600)
			env := slices.DeleteFunc(w.env, func(kv string) bool { return strings.HasPrefix(kv, "GITHUB_TOKEN_FILE=") })
			env = append(env, "GITHUB_APP_CLIENT_ID=Iv1.client", "GITHUB_APP_INSTALLATION_ID=99", "GITHUB_APP_KEY_FILE="+keyFile)
			scriptEnv := filepath.Join(t.TempDir(), "script-env")
			sh := filepath.Join(t.TempDir(), "sh")
			os.WriteFile(sh, []byte("#!/bin/sh\nenv >>'"+scriptEnv+"'\nexec "+watchShell()+" \"$@\"\n"), 0o700)
			env = append(env, "WATCH_SH="+sh)
			env, curls := shim(t, env, "curl")
			env, gits := shim(t, env, "git")
			w.env = env
			out := w.run()
			w.host.mu.Lock()
			mints := w.host.mints
			w.host.mu.Unlock()
			if !c.mints(len(mints)) {
				t.Errorf("%d tokens minted\n%s", len(mints), out)
			}
			want := `{"permissions":{"contents":"read","pull_requests":"write","statuses":"write"},"repository_ids":[1234]}`
			if len(mints) > 0 {
				if b, _ := json.Marshal(mints[0]); string(b) != want {
					t.Errorf("asked %s", b)
				}
			}
			if posts, _, _ := w.srv.counts(); posts != 1 || len(w.body(7)) != 1 {
				t.Errorf("serve was sent %d\n%s", posts, out)
			}
			argv, envs := curls()
			gargv, genvs := gits()
			argv, envs = argv+gargv, envs+genvs
			if argv == "" || strings.Contains(argv, watchToken) || strings.Contains(argv, servePlain) || strings.Contains(envs, watchToken) || strings.Contains(envs, servePlain) {
				t.Error("a token on a command line or in an environment")
			}
			pemText, _ := os.ReadFile(keyFile)
			line := strings.Split(string(pemText), "\n")[1]
			if strings.Contains(argv, line) || strings.Contains(envs, line) {
				t.Error("the key on a command line or in an environment")
			}
			// What the backtest script itself is run with.
			given, err := os.ReadFile(scriptEnv)
			if err != nil || !strings.Contains(string(given), "GITHUB_TOKEN_FILE=") {
				t.Fatalf("the script's environment: %v %s", err, given)
			}
			for _, secret := range []string{keyFile, "GITHUB_APP_", watchToken, servePlain, "WATCH_CONFIG=", "WORK_DIR="} {
				if strings.Contains(string(given), secret) {
					t.Errorf("the script is given %q:\n%s", secret, given)
				}
			}
			if strings.Contains(out, watchToken) {
				t.Error("the token in the log")
			}
		})
	}
}

// What the watch can't run, and a configuration it can't take, fail at its
// start.
func TestWatchSettings(t *testing.T) {
	parallel(t)
	many := []string{}
	for i := range 101 {
		many = append(many, fmt.Sprintf(`{"repository":"o/r%d","id":%d,"PATHS":"a"}`, i, i+1))
	}
	entry := func(more string) string {
		return `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"` + more + `}]}`
	}
	for name, c := range map[string]struct{ config, setting, say string }{
		"RENDER":           {entry(`,"RENDER":"helm template x"`), "", "RENDER: the watch runs nothing a commit holds"},
		"RENDER_PREPARE":   {entry(`,"RENDER_PREPARE":"x"`), "", "RENDER_PREPARE: the watch runs nothing"},
		"PROMTOOL":         {entry(`,"PROMTOOL":"promtool"`), "", "PROMTOOL: the watch runs nothing"},
		"RENDER set":       {entry(""), "RENDER=cat", "RENDER: the watch runs nothing"},
		"too big":          {entry(`,"EXPECT":"` + strings.Repeat("a", 70000) + `"`), "", "more than 64 KiB"},
		"101 repositories": {`{"repositories":[` + strings.Join(many, ",") + `]}`, "", "want 1 to 100 repositories"},
		"none":             {`{"repositories":[]}`, "", "want 1 to 100 repositories"},
		"not JSON":         {"repositories:", "", "not JSON"},
		"a misspelt gate":  {entry(`,"FAIL_ON_EXPECTATION":true`), "", "not a setting the watch takes"},
		"a gate as words":  {entry(`,"FAIL_MISSED":"yes"`), "", "want true or false"},
		"a line break":     {entry(`,"EXPECT":"a\nRENDER=x"`), "", "no control character"},
		"twice":            {`{"repositories":[{"repository":"o/r","id":1,"PATHS":"a"},{"repository":"O/r","id":1,"PATHS":"b"}]}`, "", "named twice"},
		"no id":            {`{"repositories":[{"repository":"o/r","PATHS":"a"}]}`, "", "want repository and id"},
		"a bad repository": {`{"repositories":[{"repository":"o/r/x","id":1,"PATHS":"a"}]}`, "", "isn't written as"},
		"no PATHS":         {`{"repositories":[{"repository":"o/r","id":1}]}`, "", "PATHS: say where the rules are"},
		"POLL":             {entry(""), "POLL=10", "POLL 10: want a number from 30"},
		"PARALLEL":         {entry(""), "PARALLEL=4", "PARALLEL 4: want a number from 1 to 3"},
		"STALE":            {entry(""), "STALE=10m", "want longer than SERVE_WAIT"},
		"RETRIES":          {entry(""), "RETRIES=6", "RETRIES 6"},
		"MAX_PULLS":        {entry(""), "MAX_PULLS=0", "MAX_PULLS 0"},
		"STATUS_URL":       {entry(""), "STATUS_URL=ftp://x", "STATUS_URL"},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			w.config(c.config)
			var settings []string
			if c.setting != "" {
				settings = []string{c.setting}
			}
			_, wait := w.start("github.sh", settings...)
			out, err := wait()
			if err == nil || !strings.Contains(out, c.say) || len(w.requests()) != 0 {
				t.Errorf("err %v, want %q: %s", err, c.say, out)
			}
		})
	}
}

// A repository's EXPECT_REQUIRED is FAIL_NO_EXPECTATION now: the backtest
// script is given the new name alone, and the watch says once, as it starts,
// how many repositories use the old; both keys, differing, refuse the file.
func TestWatchRenamedKey(t *testing.T) {
	parallel(t)
	const old = "WATCH_CONFIG: EXPECT_REQUIRED is FAIL_NO_EXPECTATION now"
	t.Run("the old key", func(t *testing.T) {
		parallel(t)
		w := newWatchSetup(t)
		w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","EXPECT":"expect.yaml","EXPECT_REQUIRED":true}]}`)
		seen := filepath.Join(w.dir, "seen")
		wrapper := filepath.Join(w.dir, "wrapper")
		os.WriteFile(wrapper, []byte("#!/bin/sh\nenv >>\""+seen+"\"\nexec \""+watchShell()+"\" \"$@\"\n"), 0o700)
		out := w.run("WATCH_SH=" + wrapper)
		b, _ := os.ReadFile(seen)
		if !strings.Contains("\n"+string(b), "\nFAIL_NO_EXPECTATION=true\n") || strings.Contains(string(b), "EXPECT_REQUIRED") {
			t.Errorf("the backtest script's environment:\n%s\n%s", b, out)
		}
		if strings.Count(out, old+" (1 repository); EXPECT_REQUIRED will go in a major release") != 1 {
			t.Errorf("the watch's log:\n%s", out)
		}
	})
	t.Run("two repositories", func(t *testing.T) {
		parallel(t)
		w := newWatchSetup(t)
		w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"a","EXPECT_REQUIRED":false},{"repository":"o/s","id":1235,"EXPECT_REQUIRED":false}]}`)
		_, wait := w.start("github.sh")
		out, err := wait()
		if err == nil || strings.Count(out, old+" (2 repositories); EXPECT_REQUIRED will go in a major release") != 1 {
			t.Errorf("%v\n%s", err, out)
		}
	})
	t.Run("both alike", func(t *testing.T) {
		parallel(t)
		w := newWatchSetup(t)
		w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","EXPECT_REQUIRED":false,"FAIL_NO_EXPECTATION":false}]}`)
		if out := w.run(); strings.Count(out, old+" (1 repository)") != 1 {
			t.Errorf("the watch's log:\n%s", out)
		}
	})
	t.Run("a value of another type", func(t *testing.T) {
		parallel(t)
		w := newWatchSetup(t)
		w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","EXPECT_REQUIRED":"true"}]}`)
		_, wait := w.start("github.sh")
		out, err := wait()
		if err == nil || !strings.Contains(out, "WATCH_CONFIG: repository 1: EXPECT_REQUIRED: want true or false") || strings.Contains(out, "FAIL_NO_EXPECTATION") || len(w.requests()) != 0 {
			t.Errorf("%v\n%s", err, out)
		}
	})
	t.Run("both differing", func(t *testing.T) {
		parallel(t)
		w := newWatchSetup(t)
		w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","EXPECT_REQUIRED":true,"FAIL_NO_EXPECTATION":false}]}`)
		_, wait := w.start("github.sh")
		out, err := wait()
		if err == nil || !strings.Contains(out, "WATCH_CONFIG: repository 1: EXPECT_REQUIRED and FAIL_NO_EXPECTATION are both given, and differ: EXPECT_REQUIRED is FAIL_NO_EXPECTATION now; keep FAIL_NO_EXPECTATION") ||
			len(w.requests()) != 0 {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

// forks returns n pull requests of a fork's, numbered from 100, each with a
// description of body bytes.
func forks(n, body int) []watchPull {
	var f []watchPull
	for i := range n {
		f = append(f, watchPull{number: 100 + i, head: strings.Repeat("f", 40), base: "main", headRepo: 99, baseID: watchRepoID, body: body})
	}
	return f
}

// What a fork's author writes doesn't turn the watch off: a page past what
// is read of an answer is asked for again in smaller pages, and one still
// past it at the smallest is left, the next read all the same.
func TestWatchBigPages(t *testing.T) {
	parallel(t)
	for name, c := range map[string]struct {
		forks []watchPull
		say   string
	}{
		"halved":  {forks(99, 200<<10), "asked again at 50 a page"},
		"skipped": {forks(5, 4<<20), "that page is skipped"},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			w.host.set(func() { w.host.pulls = append(c.forks, w.host.pulls...) })
			out := w.run()
			if posts, _, _ := w.srv.counts(); posts != 1 || !strings.Contains(out, c.say) {
				t.Errorf("serve was sent %d, want %q\n%.3000s", posts, c.say, out)
			}
		})
	}
}

// Forks' pull requests don't count toward MAX_PULLS: however many are
// newer, the repository's own are listed, and the list is complete.
func TestWatchForksCrowdNothingOut(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.host.set(func() { w.host.pulls = append(forks(3, 0), w.host.pulls...) })
	out := w.run("MAX_PULLS=2")
	if posts, _, _ := w.srv.counts(); posts != 1 || !strings.Contains(out, "3 of forks") || strings.Contains(out, "past MAX_PULLS") {
		t.Errorf("serve was sent %d\n%s", posts, out)
	}
}

// The list is read newest first, and what it holds is backtested oldest
// first.
func TestWatchOldestFirst(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.repo.git("checkout", "--quiet", "-B", "newer", "pr")
	w.repo.write(map[string]string{"README.md": "newer\n"})
	w.repo.git("commit", "--quiet", "-am", "newer")
	newer := w.repo.git("rev-parse", "HEAD")
	w.git.publish(w.repo, "o/r.git", "newer:refs/pull/8/head")
	w.host.set(func() {
		w.host.pulls = append([]watchPull{{number: 8, head: newer, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}, w.host.pulls...)
	})
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))
	out := w.run("PARALLEL=1")
	got := w.lastStatuses()
	if len(got) == 0 || got[0].sha != w.head {
		t.Errorf("first backtested: %v\n%s", got, out)
	}
}

// One large push costs its own pull request alone: the fetch is bounded
// while it runs, the head is left and not fetched again, a restart of the
// process included, and the repository's others are backtested.
func TestWatchBigPush(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	blob := make([]byte, 3<<20)
	rand.Read(blob)
	w.repo.git("checkout", "--quiet", "-B", "big", "main")
	w.repo.write(map[string]string{"alerts/shop.yaml": shopRules("3h"), "blob": string(blob)})
	w.repo.git("add", "blob")
	w.repo.git("commit", "--quiet", "-am", "big")
	big := w.repo.git("rev-parse", "HEAD")
	w.git.publish(w.repo, "o/r.git", "big:refs/pull/8/head")
	// Newest first, so that the big one is taken first.
	w.host.set(func() {
		w.host.pulls = append(w.host.pulls, watchPull{number: 8, head: big, base: "main", headRepo: watchRepoID, baseID: watchRepoID})
	})
	// What bounds each fetch, as git's process sees it.
	limits := filepath.Join(t.TempDir(), "limits")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\ncase \" $* \" in *' fetch '*) ulimit -f >>'"+limits+"' ;; esac\nexec '"+real+"' \"$@\"\n"), 0o700)
	for i, kv := range w.env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			w.env[i] = "PATH=" + dir + string(os.PathListSeparator) + p
		}
	}
	out := w.run("MAX_CLONE_BYTES=2097152", "PARALLEL=1")
	posts, _, _ := w.srv.counts()
	if posts != 1 || len(w.body(7)) != 1 || len(w.body(8)) != 0 || !strings.Contains(out, "past MAX_CLONE_BYTES") {
		t.Errorf("serve was sent %d\n%s", posts, out)
	}
	b, _ := os.ReadFile(limits)
	for _, l := range strings.Fields(string(b)) {
		if n, err := strconv.Atoi(l); err != nil || n > 2097152/512 {
			t.Errorf("a fetch bounded at %q\n%s", l, out)
		}
	}
	if len(b) == 0 {
		t.Error("no fetch seen")
	}
	asked := w.git.count()
	out = w.run("MAX_CLONE_BYTES=2097152")
	if w.git.count() != asked {
		t.Errorf("the big head fetched again: git %d more\n%s", w.git.count()-asked, out)
	}
	// With more room, it is taken.
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))
	out = w.run("MAX_CLONE_BYTES=33554432")
	if len(w.body(8)) != 1 {
		t.Errorf("with more room, not backtested\n%s", out)
	}
}

// Every description lib.sh writes for a gate that couldn't judge, cut to
// what a status holds, is read back as a run that judged nothing, and every
// verdict's as one that did.
func TestWatchReadsEveryUnjudgedText(t *testing.T) {
	parallel(t)
	lib, err := os.ReadFile("../../recipes/backtest/lib.sh")
	if err != nil {
		t.Fatal(err)
	}
	words, err := filepath.Abs("../../recipes/backtest/status-words.sh")
	if err != nil {
		t.Fatal(err)
	}
	judged := func(state, text string) bool {
		if len(text) > 140 {
			text = text[:140]
		}
		return exec.Command(watchShell(), "-c", `. "$1" && status_judged "$2" "$3"`, "sh", words, state, text).Run() == nil
	}
	// The descriptions a gate gives: unmet, a change's expectations, and
	// lost, its incidents.
	vars := regexp.MustCompile(`\$\([a-z_]+\)|\$\{[^}]*\}|\$[a-z_]+`)
	unjudged, verdicts := 0, 0
	for _, m := range regexp.MustCompile(`(?m)^\s*(?:unmet|lost)="([^"$]*(?:\$\([a-z_]+\)|\$[a-z_]+)[^"]*)"`).FindAllStringSubmatch(string(lib), -1) {
		if strings.HasPrefix(m[1], "${lost") {
			continue // two of the others, joined
		}
		text := vars.ReplaceAllString(m[1], "1234567")
		if strings.Contains(text, "judged") || strings.Contains(text, "be told") {
			unjudged++
			if judged("failure", text) {
				t.Errorf("read as a verdict: %q", text)
			}
		} else {
			verdicts++
			if !judged("failure", text) {
				t.Errorf("read as nothing judged: %q", text)
			}
		}
	}
	if unjudged < 6 || verdicts < 3 {
		t.Errorf("%d texts of nothing judged and %d verdicts found in lib.sh", unjudged, verdicts)
	}
}

// A backtest that fails fails the status: FAIL_ON_ERROR is true unless a
// repository says false, so that a required status doesn't pass a change
// nothing was judged of.
func TestWatchFailOnErrorDefault(t *testing.T) {
	parallel(t)
	for name, c := range map[string]struct{ setting, state string }{
		"by default": {"", "failure"},
		"said false": {`,"FAIL_ON_ERROR":false`, "success"},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"` + c.setting + `}]}`)
			// Serve refuses it: the backtest failed.
			w.srv.answers([]serveAnswer{{400, nil, `{"error":"no"}`}}, nil)
			out := w.run()
			got := w.lastStatuses()
			if len(got) != 2 || got[1].state != c.state || !strings.HasPrefix(got[1].text, "the backtest failed") {
				t.Errorf("statuses %v\n%s", got, out)
			}
		})
	}
}

// A target branch deleted and another made under its name, x then x/y,
// doesn't stand in the fetch's way.
func TestWatchBranchNameUnderAnother(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.repo.git("branch", "x", "main")
	w.git.publish(w.repo, "o/r.git", "x")
	w.host.set(func() { w.host.pulls[0].base = "x" })
	w.run()
	bare := filepath.Join(w.git.dir, "o/r.git")
	w.repo.git("-C", bare, "branch", "-D", "x")
	w.repo.git("branch", "-D", "x")
	w.repo.git("branch", "x/y", "main")
	w.git.publish(w.repo, "o/r.git", "x/y")
	w.host.set(func() { w.host.pulls[0].base = "x/y" })
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))
	out := w.run()
	got := w.lastStatuses()
	if posts, _, _ := w.srv.counts(); posts != 1 || len(got) != 4 || got[3].context != "lapilli/backtest (into x/y)" {
		t.Errorf("serve was sent %d, statuses %v\n%s", posts, got, out)
	}
}

// gitShim puts a git before the real one that notes each fetch and gc, its
// bounds on memory and on a file, and its arguments, and, while the file
// kill (a fetch) or kill-gc is there, kills the process whose id is in pid as
// it starts; while kill-stop is, a fetch stops it as a pod is stopped: TERM,
// and KILL once its grace is past; while kill-self holds a signal's name, a
// fetch dies of it, as git does that the system or a file's bound kills.
func gitShim(t *testing.T, w *watchSetup) (log, kill, pid string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	log, kill, pid = filepath.Join(dir, "calls"), filepath.Join(dir, "kill"), filepath.Join(dir, "pid")
	die := func(file string) string {
		return "if [ -e '" + file + "' ]; then rm '" + file + "'; while [ ! -s '" + pid + "' ]; do sleep 0.05; done; kill -9 \"$(cat '" + pid + "')\"; exit 1; fi"
	}
	note := "printf '%s\\n' \"$(ulimit -v) $(ulimit -f) $*\" >>'" + log + "'"
	os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\ncase \" $* \" in\n*' fetch '*) "+note+"; "+die(kill)+"; "+
		"[ ! -e '"+kill+"-self' ] || kill -\"$(cat '"+kill+"-self')\" $$; "+
		"if [ -e '"+kill+"-stop' ]; then rm '"+kill+"-stop'; while [ ! -s '"+pid+"' ]; do sleep 0.05; done; p=\"$(cat '"+pid+"')\"; kill -TERM \"$p\"; sleep 10; kill -9 \"$p\"; exit 1; fi ;;\n"+
		"*' gc '*) "+note+"; "+die(kill+"-gc")+" ;;\nesac\nexec '"+real+"' \"$@\"\n"), 0o700)
	for i, kv := range w.env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			w.env[i] = "PATH=" + dir + string(os.PathListSeparator) + p
		}
	}
	return log, kill, pid
}

// pushHead makes a commit over the pull request's and has the host list it as
// pull request 7's head.
func pushHead(w *watchSetup) string {
	w.repo.git("checkout", "--quiet", "-B", "next", "pr")
	w.repo.write(map[string]string{"alerts/shop.yaml": shopRules("3h")})
	w.repo.git("commit", "--quiet", "-am", "next")
	next := w.repo.git("rev-parse", "HEAD")
	w.git.publish(w.repo, "o/r.git", next+":refs/pull/7/head")
	w.host.set(func() { w.host.pulls[0].head = next })
	return next
}

// The clone's repacking is bounded as a fetch is, and runs in the
// foreground.
func TestWatchGCBounded(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	log, _, _ := gitShim(t, w)
	w.run()
	pushHead(w)
	out := w.run()
	b, _ := os.ReadFile(log)
	var gc string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, " gc ") {
			gc = l
		}
	}
	f := strings.Fields(gc)
	if len(f) < 2 || f[1] == "unlimited" {
		t.Fatalf("gc's file bound: %q\n%s", gc, out)
	}
	for _, want := range []string{"pack.threads=1", "pack.windowMemory=", "gc.autoDetach=false"} {
		if !strings.Contains(gc, want) {
			t.Errorf("gc without %s: %q", want, gc)
		}
	}
}

// A watch killed while it repacked a clone removes the clone when it starts,
// and parks no head for it.
func TestWatchKilledWhileRepacking(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	_, kill, pidFile := gitShim(t, w)
	w.run()
	next := pushHead(w)
	os.WriteFile(kill+"-gc", nil, 0o600)
	cmd, wait := w.start("github.sh")
	os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	if out, err := wait(); err == nil {
		t.Fatalf("not killed:\n%s", out)
	}
	out := w.run()
	got := w.lastStatuses()
	if posts, _, _ := w.srv.counts(); posts != 2 || len(got) == 0 || got[len(got)-1].sha != next || !strings.Contains(out, "stopped while repacking") {
		t.Errorf("serve was sent %d, %v\n%s", posts, got, out)
	}
}

func fetchesOf(log, ref string) int {
	b, _ := os.ReadFile(log)
	return strings.Count(string(b), "+"+ref+":")
}

// A watch killed while it fetched a head, as a container out of memory is,
// doesn't fetch that head again when it starts: the others go on.
func TestWatchKilledWhileFetching(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	log, kill, pidFile := gitShim(t, w)
	os.WriteFile(kill, nil, 0o600)
	cmd, wait := w.start("github.sh")
	os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	if out, err := wait(); err == nil {
		t.Fatalf("not killed:\n%s", out)
	}
	out := w.run()
	if posts, _, _ := w.srv.counts(); posts != 0 || fetchesOf(log, "refs/pull/7/head") != 1 || !strings.Contains(out, "stopped while fetching") {
		t.Errorf("serve was sent %d, fetched %d times\n%s", posts, fetchesOf(log, "refs/pull/7/head"), out)
	}
}

// A fetch's memory is bounded where the shell can bound it (ulimit -v).
func TestWatchFetchMemoryBound(t *testing.T) {
	parallel(t)
	if exec.Command(watchShell(), "-c", "ulimit -v 4194304").Run() != nil {
		t.Skip("this shell sets no ulimit -v here")
	}
	w := newWatchSetup(t)
	log, _, _ := gitShim(t, w)
	out := w.run("MAX_FETCH_MEMORY=2147483648")
	b, _ := os.ReadFile(log)
	if posts, _, _ := w.srv.counts(); posts != 1 || !strings.HasPrefix(string(b), "2097152 ") {
		t.Errorf("serve was sent %d, the fetch %q\n%s", posts, b, out)
	}
}

// A head that doesn't fit while a run reads the clone is not fetched again
// each round: once no run of its repository is busy, once more.
func TestWatchBigPushWhileARunReads(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	blob := make([]byte, 3<<20)
	rand.Read(blob)
	w.repo.git("checkout", "--quiet", "-B", "big", "main")
	w.repo.write(map[string]string{"blob": string(blob)})
	w.repo.git("add", "blob")
	w.repo.git("commit", "--quiet", "-m", "big")
	big := w.repo.git("rev-parse", "HEAD")
	w.git.publish(w.repo, "o/r.git", "big:refs/pull/8/head")
	// Newest first: 7 is taken first, and its run held by serve.
	w.host.set(func() {
		w.host.pulls = append([]watchPull{{number: 8, head: big, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}, w.host.pulls...)
	})
	log, _, _ := gitShim(t, w)
	var mu sync.Mutex
	release := false
	inner := w.srv
	outer := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		held := r.Method == http.MethodGet && !release
		mu.Unlock()
		if held {
			rw.WriteHeader(202)
			fmt.Fprint(rw, `{"state":"waiting","position":1}`)
			return
		}
		inner.ServeHTTP(rw, r)
	}))
	t.Cleanup(outer.Close)
	inner.answers(nil, []serveAnswer{serveDone(serveMarkdown(changedSummary))})
	cmd, wait := w.start("github.sh", "ONCE=false", "POLL=0", "WATCH_POLL_MIN=0", "SERVE_POLL=1", "MAX_CLONE_BYTES=2097152", "LAPILLI_SERVE="+outer.URL)
	lists := func() int {
		w.host.mu.Lock()
		defer w.host.mu.Unlock()
		n := 0
		for _, r := range w.host.requests {
			if r == "GET /repos/o/r/pulls" {
				n++
			}
		}
		return n
	}
	for fetchesOf(log, "refs/pull/8/head") == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	for from := lists(); lists() < from+4; {
		time.Sleep(10 * time.Millisecond)
	}
	while := fetchesOf(log, "refs/pull/8/head")
	mu.Lock()
	release = true
	mu.Unlock()
	said := cmd.Stdout.(*os.File).Name()
	for {
		b, _ := os.ReadFile(said)
		if strings.Contains(string(b), "left until a new push") || fetchesOf(log, "refs/pull/8/head") > 6 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cmd.Process.Signal(syscall.SIGTERM)
	out, err := wait()
	if err != nil || while != 1 || fetchesOf(log, "refs/pull/8/head") > 3 {
		t.Errorf("%v: fetched %d times while a run read the clone, %d in all\n%s", err, while, fetchesOf(log, "refs/pull/8/head"), out)
	}
}

// The list's answers aren't kept: what a fork's author writes in a
// description doesn't fill the work directory.
func TestWatchListKeepsFields(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.host.set(func() { w.host.pulls = append(forks(12, 1<<20), w.host.pulls...) })
	out := w.run()
	var kept int64
	filepath.WalkDir(filepath.Join(w.dir, "work", "e0"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), "page") {
			i, _ := d.Info()
			kept += i.Size()
		}
		return nil
	})
	if posts, _, _ := w.srv.counts(); posts != 1 || kept == 0 || kept > 64<<10 {
		t.Errorf("serve was sent %d, %d bytes of pages kept\n%.3000s", posts, kept, out)
	}
}

// A round reads MAX_PAGES pages of the list at most, and says the list isn't
// complete.
func TestWatchMaxPages(t *testing.T) {
	parallel(t)
	for name, c := range map[string]struct {
		env           []string
		posts, listed int
	}{
		"past the cap":   {[]string{"MAX_PAGES=2"}, 0, 2},
		"within the cap": {nil, 1, 3},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			w.host.set(func() { w.host.pulls = append(forks(250, 0), w.host.pulls...) })
			out := w.run(c.env...)
			w.host.mu.Lock()
			listed := 0
			for _, r := range w.host.requests {
				if r == "GET /repos/o/r/pulls" {
					listed++
				}
			}
			w.host.mu.Unlock()
			if posts, _, _ := w.srv.counts(); posts != c.posts || listed != c.listed || strings.Contains(out, "MAX_PAGES") != (c.posts == 0) {
				t.Errorf("serve was sent %d, %d pages read\n%.3000s", posts, listed, out)
			}
		})
	}
}

// What is read of a list is held to MAX_BYTES in all, as MAX_PAGES holds its
// pages: past it the list isn't complete, and the pull request past it is
// not backtested.
func TestWatchMaxBytes(t *testing.T) {
	parallel(t)
	for name, c := range map[string]struct {
		env           []string
		posts, listed int
	}{
		"past the cap":   {[]string{"MAX_BYTES=3000000"}, 0, 2},
		"within the cap": {nil, 1, 3},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			w.host.set(func() { w.host.pulls = append(forks(250, 20<<10), w.host.pulls...) })
			out := w.run(c.env...)
			w.host.mu.Lock()
			listed := 0
			for _, r := range w.host.requests {
				if r == "GET /repos/o/r/pulls" {
					listed++
				}
			}
			w.host.mu.Unlock()
			if posts, _, _ := w.srv.counts(); posts != c.posts || listed != c.listed || strings.Contains(out, "MAX_BYTES") != (c.posts == 0) {
				t.Errorf("serve was sent %d, %d pages read\n%.3000s", posts, listed, out)
			}
		})
	}
	// A head's statuses are held to it too, and judge nothing past it.
	t.Run("statuses", func(t *testing.T) {
		parallel(t)
		w := newWatchSetup(t)
		w.host.set(func() {
			for range 250 {
				w.host.statuses = append(w.host.statuses, watchStatus{sha: w.head, state: "success", context: "other/ci", text: strings.Repeat("x", 20<<10), creator: "someone", at: time.Now()})
			}
		})
		out := w.run("MAX_BYTES=3000000")
		if posts, _, _ := w.srv.counts(); posts != 0 || !strings.Contains(out, "are more than MAX_BYTES, 3000000 bytes, together") {
			t.Errorf("serve was sent %d\n%.3000s", posts, out)
		}
	})
	for _, bad := range []string{"0", "1x", "1234567890123456789"} {
		w := newWatchSetup(t)
		_, wait := w.start("github.sh", "MAX_BYTES="+bad)
		if out, err := wait(); err == nil || !strings.Contains(out, "MAX_BYTES "+bad+": want a number of bytes") {
			t.Errorf("%q: %v\n%s", bad, err, out)
		}
	}
}

// Bitbucket's full hashes are kept by pull request, short hash and when it
// was last updated: a round that finds them the same asks for no branch,
// and one updated, a commit of the same 12 digits pushed over, is asked
// for afresh.
func TestWatchBitbucketHashCache(t *testing.T) {
	parallel(t)
	k := watchHostKindOf("bitbucket")
	w, stand := newHostWatch(t, k)
	branches := func() int {
		stand.mu.Lock()
		defer stand.mu.Unlock()
		n := 0
		for _, r := range stand.requests {
			if strings.Contains(r, "/refs/branches/") {
				n++
			}
		}
		return n
	}
	stand.set(func() { stand.updated = "2026-12-01T10:00:00.000000+00:00" })
	w.runHost(k)
	first := branches()
	out := w.runHost(k)
	if got := branches(); first != 1 || got != 1 {
		t.Errorf("branches asked %d, then %d in all\n%s", first, got, out)
	}
	other := w.head[:12] + strings.Repeat("0", len(w.head)-12)
	stand.set(func() {
		stand.branches["pr"] = other
		stand.updated = "2026-12-01T10:05:00.000000+00:00"
	})
	out = w.runHost(k)
	_, err := os.Stat(filepath.Join(w.dir, "work", "e0", "state", "7."+other))
	if got := branches(); got != 2 || err != nil {
		t.Errorf("branches asked %d in all\n%s", got, out)
	}
}

// A head pushed back to one already done is run again: the one comment says
// the head in between, not the one there now. And the comment names the
// commit it describes.
func TestWatchPushedBack(t *testing.T) {
	parallel(t)
	for name, c := range map[string]struct {
		env   []string
		forks int
	}{
		"the whole list":   {nil, 0},
		"a list cut short": {[]string{"MAX_PAGES=1"}, 100},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			w.repo.git("checkout", "--quiet", "-B", "second", "pr")
			w.repo.write(map[string]string{"alerts/shop.yaml": shopRules("3h")})
			w.repo.git("commit", "--quiet", "-am", "second")
			second := w.repo.git("rev-parse", "HEAD")
			w.host.set(func() { w.host.pulls = append(w.host.pulls, forks(c.forks, 0)...) })
			says := func(head, out string) {
				t.Helper()
				b := w.body(7)
				if len(b) != 1 || !strings.Contains(b[0].Body, "Commit `"+head[:12]+"`") {
					t.Errorf("want the comment of %s: %v\n%.3000s", head[:12], b, out)
				}
			}
			push := func(head string) string {
				w.git.publish(w.repo, "o/r.git", head+":refs/pull/7/head")
				w.host.set(func() { w.host.pulls[0].head = head })
				return w.run(c.env...)
			}
			says(w.head, w.run(c.env...))
			says(second, push(second))
			says(w.head, push(w.head))
			if posts, _, _ := w.srv.counts(); posts != 3 {
				t.Errorf("serve was sent %d", posts)
			}
		})
	}
}

// One complete list without a pull request, as one updated while the list was
// read can give, forgets nothing of it: two do.
func TestWatchStateGoneTwice(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.run()
	state := filepath.Join(w.dir, "work", "e0", "state", "7."+w.head)
	last := filepath.Join(w.dir, "work", "e0", "last", "7")
	there := func(want bool, when, out string) {
		t.Helper()
		_, a := os.Stat(state)
		_, b := os.Stat(last)
		if (a == nil) != want || (b == nil) != want {
			t.Errorf("%s: the state %v, the head last run %v\n%.3000s", when, a, b, out)
		}
	}
	var pulls []watchPull
	w.host.set(func() { pulls, w.host.pulls = w.host.pulls, nil })
	there(true, "missed once", w.run())
	w.host.set(func() { w.host.pulls = pulls })
	there(true, "listed again", w.run())
	w.host.set(func() { w.host.pulls = nil })
	there(true, "missed once after it was listed", w.run())
	there(false, "missed twice", w.run())
}

// A limit left, and said where the list is: a few forks' pull requests of
// megabytes newer than one of the repository's own, past what a page holds
// at its smallest, leave that page out, and it with it, whatever MAX_PAGES
// or BRANCHES say.
func TestWatchSkippedPageLimit(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.host.set(func() { w.host.pulls = append(forks(4, 4<<20), w.host.pulls...) })
	out := w.run("MAX_PAGES=100", "BRANCHES=main")
	if posts, _, _ := w.srv.counts(); posts != 0 || !strings.Contains(out, "that page is skipped") {
		t.Errorf("serve was sent %d\n%.3000s", posts, out)
	}
	b, err := os.ReadFile("../../recipes/watch/README.md")
	text := strings.Join(strings.Fields(string(b)), " ")
	for _, want := range []string{"One limit is left", "neither does `BRANCHES`"} {
		if err != nil || !strings.Contains(text, want) {
			t.Errorf("the README doesn't say %q: %v", want, err)
		}
	}
}

// A ulimit -v a shell takes and the system doesn't apply is said once, and no
// memory bound claimed.
func TestWatchMemoryBoundWithoutEffect(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	log, _, _ := gitShim(t, w)
	script, err := filepath.Abs(watchRecipes + "github.sh")
	if err != nil {
		t.Fatal(err)
	}
	// A shell whose ulimit takes -v and does nothing with it.
	cmd := exec.Command(watchShell(), "-c", `ulimit() { case $1 in -v) return 0 ;; *) command ulimit "$@" ;; esac; }; . "$0"`, script)
	cmd.Dir, cmd.Env = w.dir, w.env
	out, err := cmd.CombinedOutput()
	posts, _, _ := w.srv.counts()
	if err != nil || posts != 1 || strings.Count(string(out), "ulimit -v takes no effect") != 1 {
		b, _ := os.ReadFile(log)
		t.Errorf("%v: serve was sent %d\n%s\n%.300s", err, posts, out, b)
	}
}

// A watch stopped while it fetches, as a pod is at a rollout, clears the
// fetch's mark: the head fits, and is fetched when it starts again.
func TestWatchStoppedWhileFetching(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	_, kill, pidFile := gitShim(t, w)
	os.WriteFile(kill+"-stop", nil, 0o600)
	cmd, wait := w.start("github.sh")
	os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	stopped, err := wait()
	out := w.run()
	if posts, _, _ := w.srv.counts(); err != nil || posts != 1 || strings.Contains(out, "stopped while fetching") {
		t.Errorf("%v: serve was sent %d\n%s\n%s", err, posts, stopped, out)
	}
}

// A Bitbucket head resolved is resolved again after STALE, whatever the pull
// request's updated_on says.
func TestWatchBitbucketHashAges(t *testing.T) {
	parallel(t)
	k := watchHostKindOf("bitbucket")
	w, stand := newHostWatch(t, k)
	stand.set(func() { stand.updated = "2026-12-01T10:00:00.000000+00:00" })
	w.runHost(k)
	// What was resolved, made old.
	heads := filepath.Join(w.dir, "work", "e0", "heads")
	b, err := os.ReadFile(heads)
	f := strings.Fields(string(b))
	if err != nil || len(f) < 4 {
		t.Fatalf("%v: %q", err, b)
	}
	os.WriteFile(heads, []byte(strings.Join(f[:4], " ")+" 1\n"), 0o600)
	other := w.head[:12] + strings.Repeat("0", len(w.head)-12)
	stand.set(func() { stand.branches["pr"] = other })
	out := w.runHost(k)
	if _, err := os.Stat(filepath.Join(w.dir, "work", "e0", "state", "7."+other)); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

// A fetch the system kills, out of memory, or a file's bound stops, is one
// that doesn't fit: the head is left, not fetched again each round.
func TestWatchFetchKilled(t *testing.T) {
	parallel(t)
	for _, signal := range []string{"KILL", "XFSZ"} {
		t.Run(signal, func(t *testing.T) {
			parallel(t)
			w := newWatchSetup(t)
			log, kill, _ := gitShim(t, w)
			os.WriteFile(kill+"-self", []byte(signal), 0o600)
			out := w.run()
			os.Remove(kill + "-self")
			again := w.run()
			if posts, _, _ := w.srv.counts(); posts != 0 || fetchesOf(log, "refs/pull/7/head") != 1 || !strings.Contains(out, "past MAX_CLONE_BYTES or MAX_FETCH_MEMORY") {
				t.Errorf("serve was sent %d, fetched %d times\n%s\n%s", posts, fetchesOf(log, "refs/pull/7/head"), out, again)
			}
		})
	}
}

// A watch killed while git wrote its refs leaves their locks: they are
// removed when it starts, and the repository's next head is fetched.
func TestWatchLocksLeft(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.run()
	clone := filepath.Join(w.dir, "work", "e0", "repo.git")
	refs, err := filepath.Glob(filepath.Join(clone, "refs", "watch", "base", "*"))
	if err != nil || len(refs) != 1 {
		t.Fatalf("the base's ref: %v %v", refs, err)
	}
	locks := []string{filepath.Join(clone, "refs", "watch", "head.lock"), refs[0] + ".lock",
		filepath.Join(clone, "packed-refs.lock"), filepath.Join(clone, "shallow.lock")}
	for _, l := range locks {
		os.WriteFile(l, nil, 0o600)
	}
	os.WriteFile(filepath.Join(w.dir, "work", "e0", "fetching"), []byte("7 "+w.head+" main\n"), 0o600)
	next := pushHead(w)
	out := w.run()
	got := w.lastStatuses()
	if posts, _, _ := w.srv.counts(); posts != 2 || len(got) == 0 || got[len(got)-1].sha != next {
		t.Errorf("serve was sent %d, %v\n%s", posts, got, out)
	}
	for _, l := range locks {
		if _, err := os.Stat(l); err == nil {
			t.Errorf("%s is left", l)
		}
	}
}

// The doorbell's wakes (docs/design/hooks.md, "The doorbell"): the watch
// asks HOOKS_URL/wakes between rounds, and lists the repositories whose
// ids it names, each once in 10 seconds. A stand-in answers; the clock the
// watch reads is the test's (a date shim), moved by the stand-in as it
// answers; asks are counted (WATCH_WAKE_ASKS), never timed.

// wakeStep is one answer of the stand-in /wakes. at is the clock, in
// seconds after the first round, from this answer on (0: as it was).
type wakeStep struct {
	code int
	body string
	at   int
	// drop closes the connection with no answer.
	drop bool
}

type wakeStandIn struct {
	*httptest.Server
	t     *testing.T
	mu    sync.Mutex
	asks  int
	steps []wakeStep
	clock string
	t0    int64
	// onAsk is called before the answer to the nth ask is made.
	onAsk func(n int)
}

func (s *wakeStandIn) setClock(at int64) {
	tmp := s.clock + ".new"
	os.WriteFile(tmp, []byte(strconv.FormatInt(at, 10)+"\n"), 0o600)
	os.Rename(tmp, s.clock)
}

func (s *wakeStandIn) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asks
}

func (s *wakeStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/wakes" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" || r.ContentLength > 0 {
		s.t.Errorf("asked %s %s (authorization %q)", r.Method, r.URL, r.Header.Get("Authorization"))
	}
	s.mu.Lock()
	s.asks++
	n := s.asks
	step := wakeStep{code: 200}
	if n <= len(s.steps) {
		step = s.steps[n-1]
	}
	s.mu.Unlock()
	if s.onAsk != nil {
		s.onAsk(n)
	}
	if step.at != 0 {
		s.setClock(s.t0 + int64(step.at))
	}
	if step.drop {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if step.code == 0 {
		step.code = 200
	}
	w.WriteHeader(step.code)
	w.Write([]byte(step.body))
}

// wakeWatch is the watch of a repository (or two), with the doorbell's
// stand-in and a clock of its own.
type wakeWatch struct {
	*watchSetup
	wakes *wakeStandIn
}

const twoRepositories = `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"},{"repository":"o/s","id":5678,"PATHS":"alerts"}]}`

func newWakeWatch(t *testing.T, config string, steps ...wakeStep) *wakeWatch {
	t.Helper()
	w := newWatchSetup(t)
	w.config(config)
	// No pull request is open: what is counted is the lists.
	w.host.set(func() { w.host.pulls = nil })
	real, err := exec.LookPath("date")
	if err != nil {
		t.Skip("no date")
	}
	dir := t.TempDir()
	clock := filepath.Join(dir, "clock")
	s := &wakeStandIn{t: t, steps: steps, clock: clock, t0: time.Now().Unix()}
	s.setClock(s.t0)
	os.WriteFile(filepath.Join(dir, "date"), []byte("#!/bin/sh\nif [ \"$1\" = +%s ] && [ $# = 1 ]; then cat '"+clock+"'; exit 0; fi\nexec '"+real+"' \"$@\"\n"), 0o700)
	for i, kv := range w.env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			w.env[i] = "PATH=" + dir + string(os.PathListSeparator) + p
		}
	}
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	return &wakeWatch{watchSetup: w, wakes: s}
}

// run is the watch with one round, then asks until it has asked as many
// times as there are steps (or ASKS says), each pass of its loop asking.
func (k *wakeWatch) run(settings ...string) string {
	k.t.Helper()
	asks := strconv.Itoa(max(len(k.wakes.steps), 1))
	return k.watchSetup.run(append([]string{"HOOKS_URL=" + k.wakes.URL, "ONCE=false", "ROUNDS=1", "POLL=3600", "WATCH_WAKE_EVERY=0", "WATCH_WAKE_ASKS=" + asks}, settings...)...)
}

// lists counts the lists asked of each repository.
func (k *wakeWatch) lists() (r, s int) {
	k.host.mu.Lock()
	defer k.host.mu.Unlock()
	for _, q := range k.host.requests {
		switch q {
		case "GET /repos/o/r/pulls":
			r++
		case "GET /repos/o/s/pulls":
			s++
		}
	}
	return
}

// A watched id lists that repository alone, at once when the round's list
// is 10 seconds old; an id of two entries (one repository, two KEYs) lists
// both.
func TestWatchWakeListsTheRepositoryNamed(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, twoRepositories, wakeStep{body: "5678\n", at: 11})
	out := k.run()
	if r, s := k.lists(); r != 1 || s != 2 || k.wakes.count() != 1 {
		t.Errorf("lists of o/r %d (want 1), of o/s %d (want 2), asks %d\n%s", r, s, k.wakes.count(), out)
	}
	if !strings.Contains(out, "repository 5678: woken by the doorbell") || strings.Contains(out, "repository 1234: woken") {
		t.Errorf("the log: %s", out)
	}

	k = newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","KEY":"a"},{"repository":"o/r","id":1234,"PATHS":"alerts","KEY":"b"},{"repository":"o/s","id":5678,"PATHS":"alerts"}]}`,
		wakeStep{body: "1234\n", at: 11})
	out = k.run()
	if r, s := k.lists(); r != 4 || s != 1 {
		t.Errorf("an id of two entries: lists of o/r %d (want 4), of o/s %d (want 1)\n%s", r, s, out)
	}
}

// What /wakes answers is untrusted: an id not watched, a line past 64 bytes,
// one with a carriage return or a trailing space, a line that is a command
// substitution or a glob, a last line with no line feed (an id may be cut
// short), an empty line: nothing is listed, the lines are counted, and no
// word of them is in a command, a URL or the log.
func TestWatchWakeAnswerIsNotTrusted(t *testing.T) {
	parallel(t)
	pwned := filepath.Join(t.TempDir(), "pwned")
	// The id not watched is longer than any port, temporary name or time in
	// a command or the log, so that finding it there means it was taken.
	unwatched := "98765432109876543210"
	body := unwatched + "\n" + strings.Repeat("1", 65) + "\n1234\r\n1234 \n$(touch " + pwned + ")\n`touch " + pwned + "`\n*\n\n 1234\n-e 1234\n1234"
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`, wakeStep{body: body, at: 11}, wakeStep{body: "12\n", at: 30})
	env, curls := shim(t, k.env, "curl")
	k.env = env
	out := k.run()
	if r, _ := k.lists(); r != 1 {
		t.Errorf("listed %d times: want the round's alone\n%s", r, out)
	}
	if _, err := os.Stat(pwned); err == nil {
		t.Errorf("a line of the answer ran")
	}
	argv, envs := curls()
	for _, bad := range []string{"touch", "$(", "`", unwatched, "1234\r", strings.Repeat("1", 65)} {
		for name, text := range map[string]string{"the log": out, "a command": argv} {
			if strings.Contains(text, bad) {
				t.Errorf("%q is in %s:\n%s", bad, name, text)
			}
		}
	}
	for _, want := range []string{"/wakes", "--max-time\n5", "--max-filesize\n65536", "--proto\n=http", "--noproxy\n*"} {
		if !strings.Contains(argv, want) {
			t.Errorf("curl wasn't run with %q:\n%s", want, argv)
		}
	}
	if strings.Contains(envs, watchToken) && strings.Contains(argv, watchToken) {
		t.Errorf("the host's token is in a command")
	}
	// 10 complete lines, none of them an id (the unterminated one isn't a
	// line), said at once; the second answer's one, said at the end.
	if !strings.Contains(out, "held 10 line(s) that are no repository's id here: dropped") || !strings.Contains(out, "held 1 line(s)") {
		t.Errorf("the dropped lines weren't counted:\n%s", out)
	}
}

// A repository woken twice within 10 seconds of a list is listed when the 10
// seconds have passed: deferred, not dropped, and once however many wakes
// came. The clock is the test's.
func TestWatchWakeEachOnceInTenSeconds(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`,
		wakeStep{body: "1234\n", at: 3},  // 3 seconds after the round: deferred
		wakeStep{body: "1234\n", at: 9},  // again: still one wake
		wakeStep{body: "", at: 10},       // the round's list is 10 seconds old: listed
		wakeStep{body: "1234\n", at: 15}, // 5 seconds after that list: deferred
		wakeStep{body: "1234\n", at: 19}, // and again
		wakeStep{body: "", at: 20},       // 10 after that list is 20: not yet
		wakeStep{body: "", at: 21})       // listed
	var seen []int
	k.wakes.onAsk = func(n int) {
		r, _ := k.lists()
		seen = append(seen, r)
	}
	out := k.run()
	// The lists before each answer: the round's, one more once the clock
	// said 10, and one once it said 20.
	if want := []int{1, 1, 1, 2, 2, 2, 3}; !slices.Equal(seen, want) {
		t.Errorf("lists before each ask: %v, want %v\n%s", seen, want, out)
	}
	if r, _ := k.lists(); r != 3 {
		t.Errorf("listed %d times, want 3\n%s", r, out)
	}
}

// While the watch is paused (the host's rate limit), a wake lists nothing.
func TestWatchWakePaused(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`, wakeStep{body: "1234\n", at: 11}, wakeStep{body: "1234\n", at: 30})
	k.host.set(func() { k.host.limit = true })
	out := k.run()
	if r, _ := k.lists(); r != 1 || !strings.Contains(out, "rate limit (403)") {
		t.Errorf("listed %d times, want the round's alone, which was refused\n%s", r, out)
	}
}

// An answer past 64 KiB, a 500, a connection that fails: nothing is taken,
// and one log line says it for each change of state, not one every ask.
func TestWatchWakeFailing(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`,
		wakeStep{code: 500, body: "1234\n", at: 11},
		wakeStep{code: 500, body: "1234\n", at: 12},
		wakeStep{body: strings.Repeat("1234\n", 14000), at: 30},
		wakeStep{drop: true, at: 40},
		wakeStep{body: "", at: 50},
		wakeStep{body: strings.Repeat("1234\n", 14000) + "x", at: 60},
		wakeStep{drop: true, at: 70})
	out := k.run()
	if r, _ := k.lists(); r != 1 {
		t.Errorf("listed %d times, want the round's alone\n%s", r, out)
	}
	if n := strings.Count(out, "the doorbell's wakes were not taken"); n != 2 {
		t.Errorf("%d lines for a failing doorbell, want 2 (it failed twice)\n%s", n, out)
	}
	if n := strings.Count(out, "the doorbell answers again"); n != 1 {
		t.Errorf("%d lines for a doorbell that answered again, want 1\n%s", n, out)
	}
	if !strings.Contains(out, "not taken (500)") {
		t.Errorf("the log: %s", out)
	}
}

// A doorbell nothing listens at: one line, then nothing more however many
// asks; the rounds go on.
func TestWatchWakeRefusedConnection(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`, wakeStep{}, wakeStep{}, wakeStep{})
	out := k.run("HOOKS_URL=http://127.0.0.1:1")
	if n := strings.Count(out, "the doorbell's wakes were not taken (failed)"); n != 1 || k.wakes.count() != 0 {
		t.Errorf("%d lines for a refused connection, the stand-in asked %d times\n%s", n, k.wakes.count(), out)
	}
}

// Without HOOKS_URL nothing is asked, and the watch is as it was.
func TestWatchWithoutADoorbell(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`, wakeStep{body: "1234\n"})
	out := k.watchSetup.run("ONCE=true")
	if k.wakes.count() != 0 || strings.Contains(out, "doorbell") {
		t.Errorf("asked %d times\n%s", k.wakes.count(), out)
	}
	_, wait := k.start("github.sh", "ONCE=true", "WATCH_WAKE_ASKS=2")
	if out, err := wait(); err == nil || !strings.Contains(out, "there is no HOOKS_URL") {
		t.Errorf("WATCH_WAKE_ASKS without HOOKS_URL: %v\n%s", err, out)
	}
}

// HOOKS_URL is http or https, a host and a port, and nothing else.
func TestWatchWakeSettings(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`)
	for _, bad := range []string{"ftp://127.0.0.1:8086", "127.0.0.1:8086", "http://127.0.0.1", "http://127.0.0.1:8086/", "http://127.0.0.1:8086/wakes",
		"http://u:p@127.0.0.1:8086", "http://127.0.0.1:8086?x=1", "http://127.0.0.1:8086#x", "http://127.0.0.1:0", "http://127.0.0.1:65536", "http://127.0.0.1:99999999",
		"http://a b:8086", "http://x$(id):8086", "https://:8086"} {
		_, wait := k.start("github.sh", "HOOKS_URL="+bad, "WATCH_WAKE_ASKS=1")
		if out, err := wait(); err == nil || !strings.Contains(out, "HOOKS_URL") {
			t.Errorf("HOOKS_URL=%q was taken (%v):\n%s", bad, err, out)
		}
	}
	for _, bad := range []string{"WATCH_WAKE_EVERY=3", "WATCH_WAKE_EVERY=-1", "WATCH_WAKE_ASKS=0", "WATCH_WAKE_ASKS=x"} {
		_, wait := k.start("github.sh", "HOOKS_URL="+k.wakes.URL, bad)
		if out, err := wait(); err == nil || !strings.Contains(out, bad[:strings.Index(bad, "=")]) {
			t.Errorf("%s was taken (%v):\n%s", bad, err, out)
		}
	}
	for _, good := range []string{k.wakes.URL, "http://wakes.monitoring.svc:8086", "http://[::1]:8086", "https://wakes.example.com:8443"} {
		// Never asked: ONCE ends the watch after its round.
		out := k.watchSetup.run("HOOKS_URL="+good, "ONCE=true")
		if strings.Contains(out, "HOOKS_URL") {
			t.Errorf("HOOKS_URL=%q: %s", good, out)
		}
	}
}
