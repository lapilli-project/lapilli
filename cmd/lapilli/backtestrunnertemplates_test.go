package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The templates of recipes/backtest/ci/: each one's shell is taken out of
// its file and run as the runner would run it, with the variables its
// documentation names, stand-ins for the CLIs it calls, and a stand-in
// GitHub. The Jenkinsfile and settings.kts are also checked by what they
// hold. Nothing here runs a real runner.

const runnerTemplates = backtestRecipes + "ci/"

func template(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(runnerTemplates + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func templateYAML(t *testing.T, name string, into any) {
	t.Helper()
	if err := yaml.Unmarshal([]byte(template(t, name)), into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// fill replaces each old, new pair, failing where the old isn't there.
func fill(t *testing.T, s string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(s, pairs[i]) {
			t.Fatalf("no %q in:\n%s", pairs[i], s)
		}
		s = strings.ReplaceAll(s, pairs[i], pairs[i+1])
	}
	return s
}

// templateRun runs a template's script in the pull request's checkout,
// with the recipes copied to ci/backtest/ as the templates expect, env
// added to the run's (the template's own first, then the runner's), and
// stand-ins on PATH.
func templateRun(t *testing.T, repo *prRepo, script string, env ...string) (*recipeRun, string, error) {
	t.Helper()
	rr := newRunnerRun(t, backtestHosts[0], repo)
	dir := filepath.Join(repo.dir, "ci", "backtest")
	os.MkdirAll(dir, 0o755)
	for _, f := range []string{"lib.sh", "safe-path.sh", "github.sh"} {
		b, err := os.ReadFile(backtestRecipes + f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	for name, body := range map[string]string{
		"apk": "#!/bin/sh\nexit 0\n",
		// The secret, and an ID token: what each was asked is kept.
		"buildkite-agent": `#!/bin/sh
case "$*" in
  'secret get BACKTEST_TOKEN') echo host-token-0123456789 ;;
  'oidc request-token --audience '*) printf '%s\n' "$*" >>"$STANDIN_ASKED"; echo "$STANDIN_ID_TOKEN" ;;
  *) exit 2 ;;
esac
`,
		"circleci": `#!/bin/sh
[ "$1 $2 $3 $4" = 'run oidc get --claims' ] || exit 2
printf '%s\n' "$*" >>"$STANDIN_ASKED"
echo "$STANDIN_ID_TOKEN"
`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shell := os.Getenv("RECIPE_SH")
	if shell == "" {
		shell = "sh"
	}
	script = strings.ReplaceAll(script, "/bin/sh ci/backtest/", shell+" ci/backtest/")
	cmd := exec.Command(shell, "-e", "-c", script)
	cmd.Dir = repo.dir
	cmd.Env = append(append([]string{}, rr.env...), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Env = append(cmd.Env, env...)
	rr.host.set(func(*commentHost) {})
	out, err := cmd.CombinedOutput()
	rr.host.set(func(*commentHost) {})
	return rr, string(out), err
}

func envList(m map[string]string) []string {
	var env []string
	for k, v := range m {
		env = append(env, k+"="+v)
	}
	return env
}

func TestBacktestRunnerTemplates(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	const token = "BACKTEST_TOKEN=host-token-0123456789"
	prometheus := "PROMETHEUS_URL=" + prom.URL

	type run struct {
		name   string
		script func(t *testing.T) (string, []string)
		// comment says a comment is posted; else none is, and the run
		// succeeds, saying said.
		comment bool
		said    string
		fails   bool
		status  bool
	}
	circle := func(pr string, vars ...string) func(t *testing.T) (string, []string) {
		return func(t *testing.T) (string, []string) {
			var c struct {
				Jobs map[string]struct {
					Steps []yaml.Node
				}
			}
			templateYAML(t, "circleci/config.yml", &c)
			var step struct {
				Run struct {
					Command     string
					Environment map[string]string
				}
			}
			if err := c.Jobs["backtest"].Steps[1].Decode(&step); err != nil {
				t.Fatal(err)
			}
			e := step.Run.Environment
			for k, v := range map[string]string{"PR": "<< pipeline.event.github.pull_request.number >>", "TARGET_BRANCH": "<< pipeline.event.github.pull_request.base.ref >>"} {
				if e[k] != v {
					t.Errorf("%s: %q", k, e[k])
				}
			}
			e["PR"], e["TARGET_BRANCH"], e["GITHUB_REPO"] = pr, "main", "o/r"
			if pr == "" {
				e["TARGET_BRANCH"] = ""
			}
			return step.Run.Command, append(append(envList(e), prometheus, token, "CIRCLECI=true"), vars...)
		}
	}
	buildkite := func(vars ...string) func(t *testing.T) (string, []string) {
		return func(t *testing.T) (string, []string) {
			var p struct {
				Steps []struct {
					If, Command string
					Env         map[string]string
				}
			}
			templateYAML(t, "buildkite/pipeline.yml", &p)
			s := p.Steps[0]
			// Buildkite's own flag of a fork, as its conditionals page
			// names it: the two repository URLs differ for one repository.
			if s.If != "build.pull_request.id != null && build.pull_request.repository.fork != true" {
				t.Errorf("if: %q", s.If)
			}
			s.Env["GITHUB_REPO"] = "o/r"
			return fill(t, s.Command, "$$", "$"), append(append(envList(s.Env), prometheus), vars...)
		}
	}
	cloudBuild := func(t *testing.T) (string, []string) {
		var p struct {
			Steps []struct {
				Args, Env []string
				SecretEnv []string `yaml:"secretEnv"`
			}
		}
		templateYAML(t, "cloudbuild/cloudbuild.yaml", &p)
		s := p.Steps[0]
		var env []string
		for _, kv := range s.Env {
			kv = strings.NewReplacer("$_PR_NUMBER", "7", "$_BASE_BRANCH", "main", "example/monitoring", "o/r").Replace(kv)
			env = append(env, kv)
		}
		return fill(t, s.Args[1], "$$", "$"), append(env, prometheus, token)
	}
	codeBuild := func(vars ...string) func(t *testing.T) (string, []string) {
		return func(t *testing.T) (string, []string) {
			var p struct {
				Env struct {
					Variables map[string]string
				}
				Phases struct {
					Build struct{ Commands []string }
				}
			}
			templateYAML(t, "codebuild/buildspec.yml", &p)
			p.Env.Variables["GITHUB_REPO"] = "o/r"
			return p.Phases.Build.Commands[0], append(append(envList(p.Env.Variables), prometheus, token), vars...)
		}
	}
	tekton := func(head, status string) func(t *testing.T) (string, []string) {
		return func(t *testing.T) (string, []string) {
			var p struct {
				Spec struct {
					Steps []struct {
						Script string
						Env    []struct{ Name, Value string }
					}
				}
			}
			templateYAML(t, "tekton/task.yaml", &p)
			tok := filepath.Join(t.TempDir(), "token")
			os.WriteFile(tok, []byte("host-token-0123456789"), 0o600)
			params := map[string]string{"$(params.pr)": "7", "$(params.target-branch)": "main", "$(params.head)": head,
				"$(params.status)": status, "$(params.repository)": "o/r", "$(params.prometheus-url)": prom.URL}
			s := p.Spec.Steps[0]
			env := []string{}
			for _, e := range s.Env {
				if v, ok := params[e.Value]; ok {
					e.Value = v
				} else if strings.Contains(e.Value, "$(") {
					t.Errorf("an unknown param: %s", e.Value)
				}
				if e.Name == "GITHUB_TOKEN_FILE" {
					e.Value = tok
				}
				env = append(env, e.Name+"="+e.Value)
			}
			if strings.Contains(s.Script, "$(params.") {
				t.Errorf("a param written into the script:\n%s", s.Script)
			}
			return s.Script, env
		}
	}
	teamCity := func(t *testing.T) (string, []string) {
		kts := template(t, "teamcity/settings.kts")
		m := regexp.MustCompile(`(?s)scriptContent = """\n(.*?)\n\s*"""\.trimIndent\(\)`).FindStringSubmatch(kts)
		if m == nil {
			t.Fatal("no scriptContent")
		}
		// TeamCity writes a parameter's value into the script's text where
		// %name% stands, so what a pull request names (its target) reaches
		// the script as a variable alone, from an env. parameter.
		if strings.Contains(m[1], "%teamcity.pullRequest.") {
			t.Errorf("a parameter written into the script:\n%s", m[1])
		}
		env := []string{token, "TEAMCITY_VERSION=2026.11"}
		for name, p := range map[string]struct{ ref, value string }{
			"PR":            {"%teamcity.pullRequest.number%", "7"},
			"TARGET_BRANCH": {"%teamcity.pullRequest.target.branch%", "main"},
		} {
			if !strings.Contains(kts, `param("env.`+name+`", "`+p.ref+`")`) {
				t.Errorf("no env.%s parameter of %s", name, p.ref)
			}
			env = append(env, name+"="+p.value)
		}
		return fill(t, m[1], "${'$'}", "$", "example/monitoring", "o/r", "https://prometheus.example.com", prom.URL), env
	}

	repo := runnerRepo(t)
	head := repo.git("rev-parse", "pr")
	bk := with(buildkiteVars, "BUILDKITE_COMMIT="+head)
	cb := []string{"CODEBUILD_BUILD_ID=shop:1", "CODEBUILD_WEBHOOK_TRIGGER=pr/7", "CODEBUILD_WEBHOOK_BASE_REF=refs/heads/main"}
	for _, c := range []run{
		{name: "circleci", script: circle("7", "CIRCLE_SHA1="+head, "CIRCLE_PULL_REQUEST=https://github.com/o/r/pull/7"), comment: true},
		{name: "circleci, a fork", script: circle("7", "CIRCLE_PR_NUMBER=7"), said: "a fork's pull request: not backtested"},
		{name: "circleci, a push", script: circle(""), said: "not a pull request's build"},
		{name: "circleci, a pull request without pipeline values", script: circle("", "CIRCLE_PULL_REQUEST=https://github.com/o/r/pull/7"), fails: true,
			said: "want the pull request's number"},
		{name: "buildkite", script: buildkite(bk...), comment: true},
		{name: "cloud build", script: cloudBuild, comment: true},
		{name: "codebuild", script: codeBuild(cb...), comment: true},
		{name: "codebuild, a branch's build", script: codeBuild("CODEBUILD_BUILD_ID=shop:1", "CODEBUILD_WEBHOOK_TRIGGER=branch/main"), said: "not a pull request's build"},
		{name: "tekton", script: tekton("", "false"), comment: true},
		{name: "tekton, a status", script: tekton(head, "true"), comment: true, status: true},
		{name: "teamcity", script: teamCity, comment: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			script, env := c.script(t)
			rr, out, err := templateRun(t, repo, script, env...)
			if (err != nil) != c.fails || !strings.Contains(out, c.said) {
				t.Fatalf("%v, want %q\n%s", err, c.said, out)
			}
			if strings.Contains(out, "host-token") {
				t.Errorf("the token is in the log:\n%s", out)
			}
			if got := len(rr.host.mine()); (got == 1) != c.comment {
				t.Fatalf("%d comments\n%s", got, out)
			}
			if c.comment {
				onlyThePullRequests(t, rr.body())
			}
			s, n := rr.host.lastStatus()
			if c.status && (s.SHA != head || s.State != "success") || !c.status && n != 0 {
				t.Errorf("%d statuses, the last %+v\n%s", n, s, out)
			}
		})
	}

	// Through lapilli serve, with the ID token each asks its runner's CLI
	// for, of serve's audience.
	for _, c := range []struct {
		name   string
		script func(t *testing.T) (string, []string)
		asked  string
	}{
		{"circleci", circle("7", "CIRCLE_SHA1="+head, "CIRCLE_PULL_REQUEST=https://github.com/o/r/pull/7"), `run oidc get --claims {"aud":"%s"}`},
		{"buildkite", buildkite(bk...), "oidc request-token --audience %s"},
	} {
		t.Run(c.name+", through serve", func(t *testing.T) {
			srv := newServeStandIn(t)
			srv.token = "eyJhbGciOiJSUzI1NiJ9.eyJhdWQiOiJodHRwczovL2xhcGlsbGktY2kuZXhhbXBsZS5jb20ifQ.c2lnbmF0dXJl"
			srv.answers(nil, []serveAnswer{serveDone(serveMarkdown(changedSummary))})
			asked := filepath.Join(t.TempDir(), "asked")
			script, env := c.script(t)
			rr, out, err := templateRun(t, repo, script, append(env, "LAPILLI_SERVE="+srv.url, "SERVE_POLL=0",
				"STANDIN_ID_TOKEN="+srv.token, "STANDIN_ASKED="+asked)...)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if b, _ := os.ReadFile(asked); string(b) != fmt.Sprintf(c.asked, srv.url)+"\n" {
				t.Errorf("asked for %q", b)
			}
			if strings.Contains(out, srv.token) || strings.Contains(out, "host-token") {
				t.Errorf("a token is in the log:\n%s", out)
			}
			if posts, _, _ := srv.counts(); posts != 1 || len(rr.host.mine()) != 1 {
				t.Errorf("%d POSTs, %d comments\n%s", posts, len(rr.host.mine()), out)
			}
		})
	}
}

// Every template: no status of its own asked, no trace of the shell, the
// recipes run by /bin/sh's path, and the token from a file. Jenkins' and
// TeamCity's by what they hold.
func TestBacktestRunnerTemplatesHold(t *testing.T) {
	parallel(t)
	files := []string{"jenkins/Jenkinsfile", "circleci/config.yml", "buildkite/pipeline.yml", "teamcity/settings.kts",
		"cloudbuild/cloudbuild.yaml", "codebuild/buildspec.yml", "tekton/task.yaml"}
	comment := regexp.MustCompile(`(?m)^\s*(#|//).*$`)
	for _, name := range files {
		body := comment.ReplaceAllString(template(t, name), "")
		if strings.Contains(body, "set -x") || !strings.Contains(body, "/bin/sh ci/backtest/") && !strings.Contains(body, "/bin/sh ci/backtest/github.sh") {
			t.Errorf("%s: set -x, or not run by /bin/sh", name)
		}
		if name != "tekton/task.yaml" && strings.Contains(body, "STATUS=") {
			t.Errorf("%s asks for a status", name)
		}
		dir := strings.Split(name, "/")[0]
		readme := template(t, dir+"/README.md")
		if !strings.Contains(readme, "no backtest and\nno status") && !strings.Contains(strings.ReplaceAll(readme, "\n", " "), "no backtest and no status") {
			t.Errorf("%s/README.md doesn't say a fork's pull request gets no backtest and no status", dir)
		}
	}
	jenkins := template(t, "jenkins/Jenkinsfile")
	for _, want := range []string{
		"when { allOf { changeRequest(); expression { !env.CHANGE_FORK } } }",
		"withCredentials([file(credentialsId: 'backtest-token', variable: 'GITEA_TOKEN_FILE')])",
		`sh 'TARGET_BRANCH="$CHANGE_TARGET" /bin/sh ci/backtest/gitea.sh --prometheus "$PROMETHEUS_URL" --since 14d'`,
	} {
		if !strings.Contains(jenkins, want) {
			t.Errorf("the Jenkinsfile lacks %q", want)
		}
	}
	// A Groovy string with ${} would put a secret in the command Jenkins logs.
	if regexp.MustCompile(`(?m)^\s*sh\s+"`).MatchString(jenkins) {
		t.Error(`the Jenkinsfile's sh is a Groovy string`)
	}
	if !strings.Contains(template(t, "teamcity/settings.kts"), `password("env.BACKTEST_TOKEN"`) {
		t.Error("TeamCity's token isn't a password parameter")
	}
}

// Every runner's template installs one release, and not one from before
// the runner layer: an older one's scripts don't read the runner's
// variables. The release is the one CHANGELOG.md lists the layer under;
// until it is released, any newer than the last.
func TestBacktestRunnerTemplatesVersion(t *testing.T) {
	// The setting as each file writes it: with = or : , or as a Tekton
	// env's name and value.
	pin := regexp.MustCompile(`LAPILLI_VERSION(?: ?[:=] ?|\n\s*value: )['"]?v([0-9]+\.[0-9]+\.[0-9]+)`)
	dirs, err := os.ReadDir(runnerTemplates)
	if err != nil {
		t.Fatal(err)
	}
	var version string
	for _, d := range dirs {
		files, err := os.ReadDir(runnerTemplates + d.Name())
		if err != nil {
			t.Fatal(err)
		}
		pins := 0
		for _, f := range files {
			if f.Name() == "README.md" {
				continue
			}
			for _, m := range pin.FindAllStringSubmatch(template(t, d.Name()+"/"+f.Name()), -1) {
				pins++
				if version == "" {
					version = m[1]
				}
				if m[1] != version {
					t.Errorf("%s/%s pins v%s, another template v%s", d.Name(), f.Name(), m[1], version)
				}
			}
		}
		if pins == 0 {
			t.Errorf("%s: no template pins LAPILLI_VERSION", d.Name())
		}
	}

	b, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	const entry = "Pull request backtests on other CI runners"
	heading := regexp.MustCompile(`(?m)^## \[([^\]]+)\]`)
	before, _, found := strings.Cut(string(b), entry)
	if !found {
		t.Fatalf("CHANGELOG.md has no %q", entry)
	}
	headings := heading.FindAllStringSubmatch(before, -1)
	if len(headings) == 0 {
		t.Fatalf("CHANGELOG.md: %q is under no heading", entry)
	}
	release, unreleased := headings[len(headings)-1][1], false
	if release == "Unreleased" {
		unreleased = true
		for _, h := range heading.FindAllStringSubmatch(string(b), -1) {
			if h[1] != "Unreleased" {
				release = h[1]
				break
			}
		}
	}
	number := func(v string) []int {
		var n []int
		for _, part := range strings.Split(v, ".") {
			i, err := strconv.Atoi(part)
			if err != nil {
				t.Fatalf("not a version: %q", v)
			}
			n = append(n, i)
		}
		return n
	}
	switch c := slices.Compare(number(version), number(release)); {
	case unreleased && c <= 0:
		t.Errorf("the templates pin v%s: the runner layer isn't released yet, and the last release is v%s", version, release)
	case c < 0:
		t.Errorf("the templates pin v%s: the runner layer came in v%s", version, release)
	}
}
