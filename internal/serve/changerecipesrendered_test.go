package serve

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"lapilli.dev/internal/ledger"
)

// Rules rendered from a Helm chart (testdata/chart), changed all the way:
// lapilli serve reads what the chart renders, a change is approved, and the
// recipe writes it into the values file the template reads, renders again,
// and opens a pull request (docs/design/rendered-changes.md).

// lapilliBinDir is lapilliBin's once made, for TestMain to remove.
var lapilliBinDir string

// lapilliBin is a directory holding lapilli, as the recipes call it.
var lapilliBin = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "lapilli-bin")
	if err != nil {
		return "", err
	}
	lapilliBinDir = dir
	cmd := exec.Command("go", "build", "-o", filepath.Join(dir, "lapilli"), "../../cmd/lapilli")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", &buildFailed{string(out), err}
	}
	return dir, nil
})

type buildFailed struct {
	out string
	err error
}

func (e *buildFailed) Error() string { return e.err.Error() + ": " + e.out }

// chartFiles are testdata/chart's, as a repository holds them.
func chartFiles(t *testing.T) map[string]string { return testFiles(t, "testdata/chart") }

// testFiles are a directory's, as a repository holds them.
func testFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(root, p)
		files[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// helmTemplate renders files' chart with the values files given.
func helmTemplate(t *testing.T, files map[string]string, values ...string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	args := []string{"template", "rules", "charts/alerts"}
	for _, v := range values {
		args = append(args, "-f", v)
	}
	cmd := exec.Command("helm", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helm: %v", err)
	}
	return string(out)
}

// renderedCase is one rendered rule, proposed and carried to the recipe.
type renderedCase struct {
	t     *testing.T
	s     *Server
	h     http.Handler
	port  string // the incidents port's URL
	env   []string
	bare  string
	host  *prHost
	api   string
	files map[string]string
	file  string // the rules file serve reads
}

// renderTools skips a test without the tools it renders with.
func renderTools(t *testing.T, renderer string) {
	t.Helper()
	needTools(t)
	for _, tool := range []string{"git", renderer} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
}

// newRendered serves what files' chart renders with serveValues.
func newRendered(t *testing.T, files map[string]string, serveValues ...string) *renderedCase {
	t.Helper()
	renderTools(t, "helm")
	return newRenderedFrom(t, files, helmTemplate(t, files, serveValues...))
}

// newRenderedFrom serves out, what a repository of files renders.
func newRenderedFrom(t *testing.T, files map[string]string, out string) *renderedCase {
	t.Helper()
	bin, err := lapilliBin()
	if err != nil {
		t.Fatal(err)
	}
	var path string
	s, dir := changesServer(t, func(c *Config) {
		path = filepath.Join(c.RulesPath, "shop.yaml")
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	port := httptest.NewServer(s.IncidentsHandler())
	t.Cleanup(port.Close)
	env := append(gitEnv(t), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	host, api := githubStandIn(t)
	return &renderedCase{t: t, s: s, h: s.Handler(), port: port.URL, env: env, bare: repo(t, env, files, nil, nil),
		host: host, api: api, files: files, file: filepath.Join(dir, "shop.yaml")}
}

// propose asks for a change and takes it to ready.
func (c *renderedCase) propose(form url.Values) int64 {
	c.t.Helper()
	code, body, hd := ui(c.t, c.h, http.MethodPost, "/proposals", ana, "same-origin", form)
	if code != http.StatusSeeOther {
		c.t.Fatalf("proposing: %d\n%s", code, body)
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(hd.Get("Location"), "/proposals/"), 10, 64)
	p := state(c.t, c.s, id)
	approver := ana
	if p.MadeBy == ana {
		approver = cy
	}
	if code, body := approve(c.t, c.h, id, approver); code != http.StatusSeeOther {
		c.t.Fatalf("approving: %d %s", code, body)
	}
	c.s.jobs(c.t.Context(), false)
	if p = state(c.t, c.s, id); p.State != ledger.StateReady || p.Path != ledger.PathGit {
		c.t.Fatalf("ready: %+v", p)
	}
	return id
}

func forForm(d string) url.Values {
	return url.Values{"rule": {"Errors"}, "kind": {"for"}, "for": {d}}
}

// run runs the recipe.
func (c *renderedCase) run(more ...string) string {
	c.t.Helper()
	out, err := runChangeRecipe(c.t, c.env, c.port, c.api, c.bare, "values", more...)
	if err != nil {
		c.t.Fatalf("the recipe: %v\n%s", err, out)
	}
	return out
}

const renderTeamA = "RENDER=helm template rules charts/alerts -f values/team-a.yaml"

// diffOf is what the change's branch changes of main.
func (c *renderedCase) diffOf(id int64) string {
	c.t.Helper()
	branch := "lapilli/" + c.s.ledgerID + "/proposal-" + itoa(id)
	var changed []string
	for l := range strings.Lines(gitIn(c.t, c.env, c.bare, "diff", "--unified=0", "main", branch)) {
		if (strings.HasPrefix(l, "-") || strings.HasPrefix(l, "+")) && !strings.HasPrefix(l, "--- ") && !strings.HasPrefix(l, "+++ ") {
			changed = append(changed, strings.TrimRight(l, "\n"))
		} else if strings.HasPrefix(l, "+++ ") {
			changed = append(changed, strings.TrimSpace(strings.TrimPrefix(l, "+++ b/")))
		}
	}
	return strings.Join(changed, "\n")
}

// written is the change opened: one line of the values file, the pull
// request saying where, and serve keeping it.
func (c *renderedCase) written(id int64, diff, key string) string {
	c.t.Helper()
	p := state(c.t, c.s, id)
	if p.State != ledger.StateOpened {
		c.t.Fatalf("not opened: %s %s", p.State, p.Reason)
	}
	if got := c.diffOf(id); got != diff {
		c.t.Errorf("the branch changes:\n%s\nwant:\n%s", got, diff)
	}
	w := proposalEvidence(p).Written
	if w == nil || w.File != "values/team-a.yaml" || w.Key != key || w.Template != "charts/alerts/templates/shop.yaml" || w.Line == 0 {
		c.t.Errorf("written: %+v", w)
	}
	if len(c.host.opened) != 1 {
		c.t.Fatalf("pull requests: %v", c.host.opened)
	}
	body, _ := c.host.opened[0]["body"].(string)
	for _, want := range []string{"Written to `values/team-a.yaml`, at `" + key + "`", "`charts/alerts/templates/shop.yaml`", "As rendered:", "~~~~~~~~~~diff", "Backtest"} {
		if !strings.Contains(body, want) {
			c.t.Errorf("the description lacks %q:\n%s", want, body)
		}
	}
	if _, page, _ := ui(c.t, c.h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil); !strings.Contains(page, "Written to <bdi>values/team-a.yaml</bdi>, at <bdi>"+key+"</bdi>.") {
		c.t.Errorf("the page doesn't say where it was written")
	}
	return body
}

func TestRenderedChangeFor(t *testing.T) {
	parallel(t)
	files := chartFiles(t)
	c := newRendered(t, files, "values/team-a.yaml")
	id := c.propose(forForm("15m"))
	c.run(renderTeamA, "RENDER_VALUES=values/team-a.yaml")
	body := c.written(id, "values/team-a.yaml\n-    for: 2m\n+    for: 15m", "alerts.shop.for")
	if !strings.Contains(body, "+  for: 15m") || strings.Contains(body, "No values file set") {
		t.Errorf("the description:\n%s", body)
	}
	// Merged and rendered again, serve reads it as applied.
	port := c.s.IncidentsHandler()
	if code, body := recipe(t, port, http.MethodPatch, "/api/v1/changes/"+itoa(id), changesToken, map[string]string{"state": "merged"}); code != 200 {
		t.Fatalf("merged: %d %s", code, body)
	}
	files["values/team-a.yaml"] = strings.Replace(files["values/team-a.yaml"], "for: 2m", "for: 15m", 1)
	os.WriteFile(c.file, []byte(helmTemplate(t, files, "values/team-a.yaml")), 0o644)
	raw := ""
	if err := c.s.look(t.Context(), &raw); err != nil {
		t.Fatal(err)
	}
	if p := state(t, c.s, id); p.State != ledger.StateApplied {
		t.Errorf("read back: %s %s", p.State, p.Reason)
	}
}

func TestRenderedChangeThreshold(t *testing.T) {
	parallel(t)
	c := newRendered(t, chartFiles(t), "values/team-a.yaml")
	id := c.propose(url.Values{"rule": {"Errors"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}})
	c.run(renderTeamA, "RENDER_VALUES=values/team-a.yaml")
	c.written(id, "values/team-a.yaml\n-    errors: 5   # per second\n+    errors: 8   # per second", "alerts.shop.errors")
}

// A key no values file sets is added only when it is asked for.
func TestRenderedChangeAddsKey(t *testing.T) {
	parallel(t)
	files := chartFiles(t)
	files["values/team-a.yaml"] = "alerts:\n  shop:\n    errors: 5\n"
	c := newRendered(t, files, "values/team-a.yaml")
	id := c.propose(forForm("15m"))
	c.run(renderTeamA, "RENDER_VALUES=values/team-a.yaml")
	p := state(t, c.s, id)
	if p.State != ledger.StateFailed || !strings.Contains(p.Reason, "no file in RENDER_VALUES sets alerts.shop.for: it would go in values/team-a.yaml") ||
		len(branches(t, c.env, c.bare)) != 0 {
		t.Fatalf("without RENDER_VALUES_ADD: %s %q %v", p.State, p.Reason, branches(t, c.env, c.bare))
	}
	// Nor does a template allowed hide that: its for isn't written there.
	id = c.propose(forForm("15m"))
	c.run(renderTeamA, "RENDER_VALUES=values/team-a.yaml", "RENDER_TEMPLATES=charts/alerts/templates/shop.yaml")
	if p := state(t, c.s, id); p.State != ledger.StateFailed || !strings.Contains(p.Reason, "RENDER_VALUES_ADD=true adds it") || len(branches(t, c.env, c.bare)) != 0 {
		t.Fatalf("with RENDER_TEMPLATES: %s %q", p.State, p.Reason)
	}
	id = c.propose(forForm("15m"))
	c.run(renderTeamA, "RENDER_VALUES=values/team-a.yaml", "RENDER_VALUES_ADD=true")
	body := c.written(id, "values/team-a.yaml\n+    for: 15m", "alerts.shop.for")
	if !strings.Contains(body, "No values file set the key before") {
		t.Errorf("the description doesn't say it added the key:\n%s", body)
	}
}

// Every change that is for a person fails, with why, and pushes nothing.
func TestRenderedChangeRefused(t *testing.T) {
	parallel(t)
	const shop = "charts/alerts/templates/shop.yaml"
	template := func(old, new string) func(map[string]string) {
		return func(f map[string]string) { f[shop] = strings.Replace(f[shop], old, new, 1) }
	}
	one := []string{renderTeamA, "RENDER_VALUES=values/team-a.yaml"}
	for _, c := range []struct {
		name  string
		chart func(map[string]string)
		env   []string
		want  string
	}{
		{"written in the template", template("for: {{ .Values.alerts.shop.for | default \"1m\" }}", "for: 2m"), one,
			shop + ", line 11: its for is not one {{ .Values.… }}"},
		{"made by a function", template(`for: {{ .Values.alerts.shop.for | default "1m" }}`, `for: {{ printf "%s" .Values.alerts.shop.for }}`), one,
			"its for is not one {{ .Values.… }}"},
		{"a file not under RULES_PATHS", func(f map[string]string) { f["other/team-a.yaml"] = f["values/team-a.yaml"] },
			[]string{"RENDER=helm template rules charts/alerts -f other/team-a.yaml", "RENDER_VALUES=other/team-a.yaml"},
			"other/team-a.yaml is not a file a change is written to"},
		{"a file RENDER doesn't read", func(f map[string]string) { f["values/unused.yaml"] = f["values/team-a.yaml"] },
			[]string{renderTeamA, "RENDER_VALUES=values/unused.yaml"}, "changes nothing that RENDER renders"},
		{"a values file not named as one", func(f map[string]string) { f["values/team-a.sh"] = f["values/team-a.yaml"] },
			[]string{"RENDER=helm template rules charts/alerts -f values/team-a.sh", "RENDER_VALUES=values/team-a.sh"},
			"values/team-a.sh is not a file a change is written to"},
		{"the key read by another rule too", template("          labels: {severity: page}", "          labels: {severity: page}\n        - alert: Slow\n          expr: slow > 1\n          for: {{ .Values.alerts.shop.for }}"), one,
			"at spec.groups[0].rules[1].for"},
		{"two environments alike", nil,
			[]string{"RENDER_1=helm template rules charts/alerts -f values/team-a.yaml", "RENDER_VALUES_1=values/team-a.yaml",
				"RENDER_2=helm template rules charts/alerts -f values/team-a.yaml", "RENDER_VALUES_2=values/team-a.yaml"},
			"environments 1, 2 all render the rule"},
		{"another environment changed", func(f map[string]string) { f["values/b.yaml"] = "alerts:\n  shop:\n    errors: 9\n" },
			[]string{"RENDER_1=helm template rules charts/alerts -f values/team-a.yaml", "RENDER_VALUES_1=values/team-a.yaml",
				"RENDER_2=helm template rules charts/alerts -f values/team-a.yaml -f values/b.yaml", "RENDER_VALUES_2=values/team-a.yaml values/b.yaml"},
			"would change the rule in environment 2 too"},
		{"a render of its own", nil, []string{"RENDER=helm template rules charts/alerts -f values/team-a.yaml; printf '\\n---\\n# Source: x/templates/y\\nkind: A\\nn: '; od -An -N8 -tu8 /dev/urandom", "RENDER_VALUES=values/team-a.yaml"},
			"would change at n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			files := chartFiles(t)
			if c.chart != nil {
				c.chart(files)
			}
			r := newRendered(t, files, "values/team-a.yaml")
			id := r.propose(forForm("15m"))
			out := r.run(c.env...)
			p := state(t, r.s, id)
			if p.State != ledger.StateFailed || !strings.Contains(p.Reason, c.want) {
				t.Errorf("%s %q, want %q\n%s", p.State, p.Reason, c.want, out)
			}
			if b := branches(t, r.env, r.bare); len(b) != 0 || len(r.host.opened) != 0 {
				t.Errorf("pushed: %v %v", b, r.host.opened)
			}
		})
	}
}

// RENDER_SHARED writes a value other environments read too, and lists them.
func TestRenderedChangeShared(t *testing.T) {
	parallel(t)
	files := chartFiles(t)
	files["values/b.yaml"] = "alerts:\n  shop:\n    errors: 9\n"
	c := newRendered(t, files, "values/team-a.yaml")
	id := c.propose(forForm("15m"))
	c.run("RENDER_1=helm template rules charts/alerts -f values/team-a.yaml", "RENDER_VALUES_1=values/team-a.yaml",
		"RENDER_2=helm template rules charts/alerts -f values/team-a.yaml -f values/b.yaml", "RENDER_VALUES_2=values/team-a.yaml values/b.yaml",
		"RENDER_SHARED=true")
	body := c.written(id, "values/team-a.yaml\n-    for: 2m\n+    for: 15m", "alerts.shop.for")
	if !strings.Contains(body, "It changes the rule in other environments too: 2.") {
		t.Errorf("the description:\n%s", body)
	}
	if w := proposalEvidence(state(t, c.s, id)).Written; w == nil || len(w.Shared) != 1 || w.Shared[0] != "2" {
		t.Errorf("written: %+v", w)
	}
}

// The commands run see no token, and a render that fails tells Lapilli
// nothing.
func TestRenderedChangeCommands(t *testing.T) {
	parallel(t)
	c := newRendered(t, chartFiles(t), "values/team-a.yaml")
	id := c.propose(forForm("15m"))
	out, err := runChangeRecipe(t, c.env, c.port, c.api, c.bare, "values", "RENDER=exit 7", "RENDER_VALUES=values/team-a.yaml")
	if p := state(t, c.s, id); err == nil || p.State != ledger.StateReady || !strings.Contains(out, "RENDER failed") {
		t.Fatalf("a failing RENDER: %v %s\n%s", err, p.State, out)
	}
	c.run(`RENDER=test -z "${LAPILLI_TOKEN_FILE:-}${GITHUB_TOKEN_FILE:-}${GITHUB_TOKEN:-}" && helm template rules charts/alerts -f values/team-a.yaml`,
		"RENDER_VALUES=values/team-a.yaml", "GITHUB_TOKEN=host-secret")
	c.written(id, "values/team-a.yaml\n-    for: 2m\n+    for: 15m", "alerts.shop.for")
}

// What serve takes of where a change was written.
func TestRenderedChangeWritten(t *testing.T) {
	parallel(t)
	c := newRendered(t, chartFiles(t), "values/team-a.yaml")
	id := c.propose(forForm("15m"))
	port := c.s.IncidentsHandler()
	_, body := recipe(t, port, http.MethodGet, "/api/v1/changes", changesToken, nil)
	var got struct{ Changes []handedOut }
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Changes) != 1 || got.Changes[0].Rendered == nil {
		t.Fatalf("handed out: %s", body)
	}
	if x := got.Changes[0].Rendered; x.Group != "shop" || x.Name != "Errors" || x.Field != "for" || x.Value != "15m" || len(x.BeforeHash) != 64 || len(x.AfterHash) != 64 {
		t.Errorf("rendered: %+v", x)
	}
	patch := func(state string, w map[string]any) int {
		code, _ := recipe(t, port, http.MethodPatch, "/api/v1/changes/"+itoa(id), changesToken,
			map[string]any{"state": state, "link": "https://git.example/pull/7", "reason": "x", "written": w})
		return code
	}
	good := map[string]any{"file": "values/a.yaml", "key": "a.for"}
	for name, w := range map[string]map[string]any{
		"a path out of the repository": {"file": "../a.yaml", "key": "a.for"},
		"an absolute path":             {"file": "/etc/a.yaml", "key": "a.for"},
		"a control character":          {"file": "a\n.yaml", "key": "a.for"},
		"a key that isn't one":         {"file": "a.yaml", "key": "a b"},
		"an environment's name":        {"file": "a.yaml", "key": "a", "shared": []string{"prod"}},
		"a field it doesn't have":      {"file": "a.yaml", "key": "a", "more": 1},
		"nothing":                      {},
	} {
		if code := patch("opened", w); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code := patch("failed", good); code != http.StatusBadRequest {
		t.Errorf("written with failed: %d", code)
	}
	if code := patch("opened", good); code != http.StatusOK {
		t.Errorf("opened: %d", code)
	}
}
