package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"lapilli.dev/internal/verdict"
)

// The runners that aren't a code host's own CI (docs/design/runners.md):
// lib.sh's runner_defaults, each against the variables its documentation
// names, with a stand-in for the host. Nothing here runs a real runner.

// otherRules is a second rule file's: what the target branch changes on
// its own, which no report of a pull request should list.
func otherRules(forDur string) string {
	return strings.ReplaceAll(strings.ReplaceAll(shopRules(forDur), "CheckoutErrors", "OtherErrors"), "Quiet", "Silent")
}

// runnerRepo is a pull request (branch pr) changing CheckoutErrors, made
// from main before main changed OtherErrors, with origin the repository
// itself, fetched: nothing is checked out as any CI would yet.
func runnerRepo(t *testing.T) *prRepo {
	t.Helper()
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "alerts/other.yaml": otherRules("5m"), "incidents.yaml": "incidents: []\n"})
	repo.git("checkout", "--quiet", "-b", "pr")
	repo.write(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	repo.git("commit", "--quiet", "-am", "change the rules")
	repo.git("checkout", "--quiet", "main")
	repo.write(map[string]string{"alerts/other.yaml": otherRules("2h")})
	repo.git("commit", "--quiet", "-am", "main moves on")
	repo.git("remote", "add", "origin", repo.dir)
	repo.git("fetch", "--quiet", "origin")
	repo.git("checkout", "--quiet", "--detach", "pr")
	return repo
}

// jenkinsMerge checks out the pull request as a multibranch job's merge
// strategy does: the head, then the target merged into it.
func jenkinsMerge(repo *prRepo) {
	repo.git("checkout", "--quiet", "--detach", "pr")
	repo.git("merge", "--quiet", "--no-ff", "--no-edit", "main")
}

var (
	jenkinsVars = []string{"JENKINS_URL=https://jenkins.example.com/", "CHANGE_ID=7", "CHANGE_TARGET=main", "BRANCH_NAME=PR-7"}
	// Buildkite's own examples write the pipeline's repository and a pull
	// request's in two forms of the one repository.
	buildkiteVars = []string{"BUILDKITE=true", "BUILDKITE_PULL_REQUEST=7", "BUILDKITE_PULL_REQUEST_BASE_BRANCH=main",
		"BUILDKITE_REPO=git@github.com:o/r.git", "BUILDKITE_PULL_REQUEST_REPO=git://github.com/o/r.git"}
)

// newRunnerRun is a recipe run with no PR given: the runner's to say.
func newRunnerRun(t *testing.T, h backtestHost, repo *prRepo) *recipeRun {
	t.Helper()
	rr := newRecipeRun(t, h, repo)
	rr.env = slices.DeleteFunc(rr.env, func(e string) bool { return e == "PR=7" })
	return rr
}

func with(base []string, more ...string) []string {
	return append(append([]string{}, base...), more...)
}

// onlyThePullRequests says whether the comment holds the pull request's
// change and not the target's own.
func onlyThePullRequests(t *testing.T, body string) {
	t.Helper()
	if !strings.Contains(body, "`CheckoutErrors`") || strings.Contains(body, "`OtherErrors`") {
		t.Errorf("the comment isn't of the pull request's change alone:\n%s", body)
	}
}

// Jenkins' merge has the head for its first parent, the reverse of
// GitHub's: without the layer the target's own changes are the report,
// with it the pull request's.
func TestBacktestRunnerJenkinsReversedMerge(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	for _, h := range backtestHosts[:2] {
		t.Run(h.kind, func(t *testing.T) {
			parallel(t)
			repo := runnerRepo(t)
			jenkinsMerge(repo)
			args := []string{"--prometheus", prom.URL}

			before := newRunnerRun(t, h, repo)
			if out, err := before.run([]string{"PATHS=alerts", "PR=7"}, args...); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if body := before.body(); !strings.Contains(body, "`OtherErrors`") || strings.Contains(body, "`CheckoutErrors`") {
				t.Errorf("without the runner's variables the report should be of the target's changes, the bug:\n%s", body)
			}

			rr := newRunnerRun(t, h, repo)
			out, err := rr.run(with(jenkinsVars, "PATHS=alerts", "FAIL_ON_ERROR=true", "GIT_COMMIT="+repo.git("rev-parse", "HEAD")), args...)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !strings.Contains(out, h.script+": Jenkins: pull request 7 into main, compared from where they parted") {
				t.Errorf("didn't say what it took:\n%s", out)
			}
			onlyThePullRequests(t, rr.body())
		})
	}
}

// Where the target already holds the head, Jenkins checks out the target's
// commit: a status without STATUS_SHA would go there, so none is set and
// the run is refused. Without one, nothing changed.
func TestBacktestRunnerJenkinsFastForward(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	repo.git("checkout", "--quiet", "main")
	repo.git("merge", "--quiet", "--no-ff", "--no-edit", "pr")
	repo.git("fetch", "--quiet", "origin")
	repo.git("checkout", "--quiet", "--detach", "main")
	args := []string{"--prometheus", prom.URL}

	rr := newRunnerRun(t, backtestHosts[1], repo)
	out, err := rr.run(with(jenkinsVars, "PATHS=alerts", "STATUS=true"), args...)
	if err == nil || !strings.Contains(out, "Jenkins doesn't say the pull request's head commit: give STATUS_SHA") {
		t.Errorf("a status with no head: %v\n%s", err, out)
	}
	if _, n := rr.host.lastStatus(); n != 0 || len(rr.host.comments) != 0 {
		t.Errorf("%d statuses, %d comments after a refusal", n, len(rr.host.comments))
	}

	if out, err = rr.run(with(jenkinsVars, "PATHS=alerts", "FAIL_ON_ERROR=true"), args...); err != nil || len(rr.host.comments) != 0 {
		t.Errorf("nothing left to change: %v, %d comments\n%s", err, len(rr.host.comments), out)
	}
}

// The head strategy checks out the head alone, and fetches only it: the
// target is fetched from origin and compared from where they parted.
func TestBacktestRunnerJenkinsHeadStrategy(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	dir := filepath.Join(t.TempDir(), "clone")
	clone := exec.Command("git", "clone", "--quiet", "--single-branch", "--branch", "pr", repo.dir, dir)
	clone.Env = repo.env
	if out, err := clone.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cloned := &prRepo{t: t, dir: dir, env: repo.env, home: repo.home}
	rr := newRunnerRun(t, backtestHosts[1], cloned)
	out, err := rr.run(with(jenkinsVars, "PATHS=alerts", "FAIL_ON_ERROR=true", "STATUS=true", "STATUS_SHA="+cloned.git("rev-parse", "HEAD")), "--prometheus", prom.URL)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	onlyThePullRequests(t, rr.body())
	if s, _ := rr.host.lastStatus(); s.SHA != cloned.git("rev-parse", "HEAD") || s.State != "success" {
		t.Errorf("the status: %+v\n%s", s, out)
	}
}

// A fork's pull request is never backtested with a gate or a status.
// Without one it says so and goes on: the templates skip forks before it.
func TestBacktestRunnerForks(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	args := []string{"--prometheus", prom.URL}
	for _, c := range []struct {
		name string
		vars []string
		said string
	}{
		{"jenkins", with(jenkinsVars, "CHANGE_FORK=someone"), "CHANGE_FORK is set"},
		{"buildkite", with(buildkiteVars, "BUILDKITE_PULL_REQUEST_REPO=https://x-token:s3cr3t@github.com/someone/r.git"),
			"BUILDKITE_PULL_REQUEST_REPO, github.com/someone/r, isn't the pipeline's repository, BUILDKITE_REPO, github.com/o/r"},
		{"buildkite, a path in other case", with(buildkiteVars, "BUILDKITE_PULL_REQUEST_REPO=git://github.com/O/r.git"),
			"github.com/O/r, isn't the pipeline's repository"},
		{"buildkite, unreadable", with(buildkiteVars, "BUILDKITE_PULL_REQUEST_REPO=not a url s3cr3t"), "can't both be read"},
		{"buildkite, no repository named", with(buildkiteVars, "BUILDKITE_PULL_REQUEST_REPO="), "can't both be read"},
		{"circleci", []string{"CIRCLECI=true", "CIRCLE_PR_NUMBER=7", "PR=7", "TARGET_BRANCH=main"}, "CIRCLE_PR_NUMBER is set"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			for _, gate := range []string{"FAIL_ON_ERROR=true", "STATUS=true", "FAIL_MISSED=1", "FAIL_ROOM=true", "FAIL_ON_EXPECTATIONS=true", "FAIL_NO_EXPECTATION=true"} {
				rr := newRunnerRun(t, backtestHosts[0], repo)
				out, err := rr.run(with(c.vars, "PATHS=alerts", gate), args...)
				if err == nil || !strings.Contains(out, c.said) || !strings.Contains(out, "it isn't backtested with a gate or STATUS") || strings.Contains(out, "s3cr3t") {
					t.Errorf("%s: %v\n%s", gate, err, out)
				}
				if _, n := rr.host.lastStatus(); n != 0 || len(rr.host.comments) != 0 {
					t.Errorf("%s: %d statuses, %d comments", gate, n, len(rr.host.comments))
				}
			}
			rr := newRunnerRun(t, backtestHosts[0], repo)
			out, err := rr.run(with(c.vars, "PATHS=alerts", "STATUS=false", "FAIL_ON_ERROR=false"), args...)
			if err != nil || !strings.Contains(out, c.said) || strings.Contains(out, "s3cr3t") || rr.host.posts != 1 {
				t.Errorf("with no gate: %v, %d posts\n%s", err, rr.host.posts, out)
			}
		})
	}
}

// One repository written in Buildkite's two forms, or any other, reads as
// one; another owner, another host and what can't be read don't, and no
// password a URL holds is written.
func TestBacktestRunnerRepositoryURLs(t *testing.T) {
	parallel(t)
	lib, err := os.ReadFile(backtestRecipes + "lib.sh")
	if err != nil {
		t.Fatal(err)
	}
	repoID := regexp.MustCompile(`(?ms)^repo_id\(\) \{\n.*?^\}\n`).Find(lib)
	if repoID == nil {
		t.Fatal("lib.sh has no repo_id")
	}
	shell := os.Getenv("RECIPE_SH")
	if shell == "" {
		shell = "sh"
	}
	if _, err := exec.LookPath(shell); err != nil {
		t.Skipf("no %s", shell)
	}
	read := func(url string) (string, bool) {
		cmd := exec.Command(shell, "-c", string(repoID)+`repo_id "$1"`, "sh", url)
		out, err := cmd.Output()
		return string(out), err == nil
	}
	const one = "github.com/acme-inc/my-project"
	for _, url := range []string{
		"git@github.com:acme-inc/my-project.git",
		"github.com:acme-inc/my-project",
		"ssh://git@github.com/acme-inc/my-project.git",
		"ssh://git@github.com:22/acme-inc/my-project.git",
		"git+ssh://git@GitHub.com:2222/acme-inc/my-project.git/",
		"git://github.com/acme-inc/my-project.git",
		"https://github.com/acme-inc/my-project",
		"https://x-access-token:s3cr3t@github.com/acme-inc/my-project.git",
		"https://user:p@ss@GITHUB.COM/acme-inc/my-project.git/",
	} {
		if got, ok := read(url); !ok || got != one {
			t.Errorf("%s: %q, %v, want %q", url, got, ok, one)
		}
	}
	for url, want := range map[string]string{
		"git@github.com:someone/my-project.git":       "github.com/someone/my-project",
		"git@github.com:Acme-Inc/my-project.git":      "github.com/Acme-Inc/my-project",
		"https://git.example.com/acme-inc/my-project": "git.example.com/acme-inc/my-project",
		"https://git.example.com:8443/g/sub/p.git":    "git.example.com:8443/g/sub/p",
	} {
		if got, ok := read(url); !ok || got != want || got == one {
			t.Errorf("%s: %q, %v, want %q", url, got, ok, want)
		}
	}
	for _, url := range []string{
		"", "my-project", "/srv/git/my-project.git", "file:///srv/git/my-project.git", "https://github.com", "https://github.com/",
		"git@github.com:", "https://user:pa/ss@github.com/acme-inc/my-project", "https://user:12/ss@github.com/acme-inc/my-project",
		"ssh://git@github.com:port/acme-inc/my-project", "git@github.com:acme-inc/my project", "$(id):x/y", "https://github.com/acme-inc/x;y",
	} {
		if got, ok := read(url); ok || got != "" {
			t.Errorf("%q read as %q", url, got)
		}
	}
}

// A value that isn't what it should be is left out, and said: what needed
// it is then asked of the job.
func TestBacktestRunnerBadValues(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	jenkinsMerge(repo)
	// A tag and no branch of the name, and a tag named as the branch is.
	repo.git("tag", "release", "pr")
	repo.git("tag", "main", "pr")
	args := []string{"--prometheus", prom.URL}
	codeBuild := []string{"CODEBUILD_BUILD_ID=shop:1", "CODEBUILD_WEBHOOK_TRIGGER=pr/7"}
	for _, c := range []struct {
		name  string
		vars  []string
		fails bool
		said  []string
	}{
		{"a pull request with a leading zero", with(jenkinsVars, "CHANGE_ID=07"), true,
			[]string{"Jenkins names a pull request that isn't a number", "want the pull request's number"}},
		{"a pull request that is a command", with(jenkinsVars, "CHANGE_ID=7;id"), true, []string{"want the pull request's number"}},
		{"a target with a space", with(jenkinsVars, "CHANGE_TARGET=ma in", "FAIL_ON_ERROR=true"), true,
			[]string{"Jenkins names a branch the pull request goes into that isn't taken", "judge the pull request against"}},
		{"a target that is an option", with(jenkinsVars, "CHANGE_TARGET=--upload-pack=id", "FAIL_ON_ERROR=true"), true, []string{"isn't taken"}},
		{"a target of 256 characters", with(jenkinsVars, "CHANGE_TARGET="+strings.Repeat("a", 256), "FAIL_ON_ERROR=true"), true, []string{"isn't taken"}},
		{"no target", with(jenkinsVars, "CHANGE_TARGET=", "FAIL_ON_ERROR=true"), true, []string{"Jenkins names no branch", "judge the pull request against"}},
		{"a target that only a tag is named", with(jenkinsVars, "CHANGE_TARGET=release", "FAIL_ON_ERROR=true"), true,
			[]string{"the branch release isn't in the clone"}},
		{"a head that is a name", with(buildkiteVars, "BUILDKITE_COMMIT=HEAD"), false, []string{"Buildkite names a head commit that isn't a full hash"}},
		{"a base ref that is a tag's", with(codeBuild, "CODEBUILD_WEBHOOK_BASE_REF=refs/tags/x", "FAIL_ON_ERROR=true"), true,
			[]string{"CODEBUILD_WEBHOOK_BASE_REF isn't a branch"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rr := newRunnerRun(t, backtestHosts[1], repo)
			out, err := rr.run(with(c.vars, "PATHS=alerts"), args...)
			if (err != nil) != c.fails {
				t.Errorf("failed: %v\n%s", err, out)
			}
			for _, want := range c.said {
				if !strings.Contains(out+rr.commentsText(), want) {
					t.Errorf("didn't say %q:\n%s", want, out)
				}
			}
		})
	}
	// The branch, never the tag of its name.
	rr := newRunnerRun(t, backtestHosts[1], repo)
	if out, err := rr.run(with(jenkinsVars, "PATHS=alerts", "FAIL_ON_ERROR=true"), args...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	onlyThePullRequests(t, rr.body())
}

func (rr *recipeRun) commentsText() string {
	var b strings.Builder
	for _, c := range rr.host.mine() {
		b.WriteString(c.Body)
	}
	return b.String()
}

// Buildkite, CircleCI, CodeBuild and TeamCity, each with the checkout its
// documentation says, or the job gives what the runner doesn't say.
func TestBacktestRunners(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	head, main := repo.git("rev-parse", "pr"), repo.git("rev-parse", "main")
	args := []string{"--prometheus", prom.URL}
	circle := []string{"CIRCLECI=true", "PR=7", "TARGET_BRANCH=main"}
	codeBuild := []string{"CODEBUILD_BUILD_ID=shop:1", "CODEBUILD_WEBHOOK_TRIGGER=pr/7", "CODEBUILD_WEBHOOK_BASE_REF=refs/heads/main"}
	teamCity := []string{"TEAMCITY_VERSION=2026.11", "PR=7"}
	for _, c := range []struct {
		name   string
		vars   []string
		status string // the commit the status is on, "" for none asked
		said   string
	}{
		{"buildkite", with(buildkiteVars, "BUILDKITE_COMMIT="+head), head, "Buildkite: pull request 7 into main, compared from where they parted, its head " + head},
		{"circleci", with(circle, "CIRCLE_SHA1="+head), head, "CircleCI: pull request 7, the target as the job gives it, its head " + head},
		{"codebuild", codeBuild, head, "CodeBuild: pull request 7 into main, compared from where they parted"},
		{"teamcity", with(teamCity, "TARGET_BRANCH=main"), head, "TeamCity: pull request 7, the target as the job gives it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			rr := newRunnerRun(t, backtestHosts[0], repo)
			out, err := rr.run(with(c.vars, "PATHS=alerts", "FAIL_ON_ERROR=true", "STATUS=true"), args...)
			if err != nil || !strings.Contains(out, c.said) {
				t.Fatalf("%v, want %q\n%s", err, c.said, out)
			}
			onlyThePullRequests(t, rr.body())
			if s, _ := rr.host.lastStatus(); s.SHA != c.status || s.State != "success" {
				t.Errorf("the status: %+v\n%s", s, out)
			}
		})
	}
	for _, c := range []struct {
		name string
		vars []string
		said string
	}{
		// The checkout isn't the head the runner names.
		{"buildkite, another commit", with(buildkiteVars, "BUILDKITE_COMMIT="+main), "neither the pull request's head"},
		{"circleci, another commit", with(circle, "CIRCLE_SHA1="+main), "neither the pull request's head"},
		// The pull request is one of several, chosen at random.
		{"circleci, no PR of the job's", []string{"CIRCLECI=true", "CIRCLE_PULL_REQUEST=https://github.com/o/r/pull/7", "TARGET_BRANCH=main"}, "want the pull request's number"},
		{"buildkite, not a pull request", []string{"BUILDKITE=true", "BUILDKITE_PULL_REQUEST=false", "BUILDKITE_PULL_REQUEST_BASE_BRANCH=main"}, "want the pull request's number"},
		{"codebuild, a branch's build", []string{"CODEBUILD_BUILD_ID=shop:1", "CODEBUILD_WEBHOOK_TRIGGER=branch/main"}, "want the pull request's number"},
		{"teamcity, no target", teamCity, "that parent is the pull request's own commit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			rr := newRunnerRun(t, backtestHosts[0], repo)
			out, err := rr.run(with(c.vars, "PATHS=alerts", "FAIL_ON_ERROR=true"), args...)
			if err == nil || !strings.Contains(out+rr.commentsText(), c.said) || strings.Contains(rr.commentsText(), verdict.SummaryLine) {
				t.Errorf("%v, want %q\n%s", err, c.said, out)
			}
		})
	}
}

// Buildkite's merge refspec checks out a merge, and no head is taken: a
// status needs STATUS_SHA, the head Buildkite names beside it.
func TestBacktestRunnerBuildkiteMergeRefspec(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	head := repo.git("rev-parse", "pr")
	repo.git("checkout", "--quiet", "--detach", "main")
	repo.git("merge", "--quiet", "--no-ff", "--no-edit", "pr")
	vars := with(buildkiteVars, "BUILDKITE_PULL_REQUEST_USING_MERGE_REFSPEC=true", "BUILDKITE_PULL_REQUEST_HEAD_COMMIT="+head,
		"BUILDKITE_COMMIT="+head, "PATHS=alerts", "FAIL_ON_ERROR=true", "STATUS=true")
	args := []string{"--prometheus", prom.URL}

	rr := newRunnerRun(t, backtestHosts[0], repo)
	out, err := rr.run(vars, args...)
	if err == nil || !strings.Contains(out, "give STATUS_SHA, BUILDKITE_PULL_REQUEST_HEAD_COMMIT") {
		t.Errorf("no STATUS_SHA: %v\n%s", err, out)
	}
	if _, n := rr.host.lastStatus(); n != 0 {
		t.Errorf("%d statuses", n)
	}
	out, err = rr.run(with(vars, "STATUS_SHA="+head), args...)
	if err != nil || strings.Contains(out, "its head") {
		t.Fatalf("%v\n%s", err, out)
	}
	onlyThePullRequests(t, rr.body())
	if s, _ := rr.host.lastStatus(); s.SHA != head || s.State != "success" {
		t.Errorf("the status: %+v\n%s", s, out)
	}
}

// Inside a code host's own CI, its word stands: no runner's variable is
// read.
func TestBacktestRunnerHostsOwnCIWins(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	repo.git("checkout", "--quiet", "--detach", "main")
	repo.git("merge", "--quiet", "--no-ff", "--no-edit", "pr")
	jenkins := []string{"JENKINS_URL=https://jenkins.example.com/", "CHANGE_ID=99", "CHANGE_TARGET=elsewhere"}
	for _, c := range []struct {
		host backtestHost
		ci   []string
	}{
		{backtestHosts[0], []string{"GITHUB_ACTIONS=true", "GITHUB_EVENT_NAME=push"}},
		{backtestHosts[1], []string{"GITEA_ACTIONS=true"}},
		{backtestHosts[3], []string{"BITBUCKET_PR_DESTINATION_BRANCH=main"}},
	} {
		rr := newRunnerRun(t, c.host, repo)
		out, err := rr.run(with(append(c.ci, jenkins...), "PATHS=alerts", "PR=7", "TARGET_BRANCH=main"), "--prometheus", prom.URL)
		if err != nil || strings.Contains(out, "Jenkins") || rr.host.posts != 1 {
			t.Errorf("%s: %v, %d posts\n%s", c.host.kind, err, rr.host.posts, out)
		}
	}
}

// RENDER runs without the runners' tokens and the variables that lead to
// them: CircleCI's ID token is for an audience others trust, Buildkite's
// agent token asks for any and its job API gives the job's environment,
// TeamCity's properties file holds the build's password, and on CodeBuild
// the container's credentials are the project's role. Off CodeBuild those
// last are left, as a job's RENDER may use its own role.
func TestBacktestRunnerRenderWithoutTokens(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	runners := []string{"CIRCLE_OIDC_TOKEN", "CIRCLE_OIDC_TOKEN_V2", "CIRCLE_OIDC_TOKEN_V3", "BUILDKITE_AGENT_ACCESS_TOKEN",
		"BUILDKITE_AGENT_JOB_API_SOCKET", "BUILDKITE_AGENT_JOB_API_TOKEN", "BUILDKITE_S3_ACCESS_KEY_ID", "BUILDKITE_S3_SECRET_ACCESS_KEY",
		"TEAMCITY_BUILD_PROPERTIES_FILE"}
	aws := []string{"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"}
	set := func(env []string, names []string) []string {
		for _, n := range names {
			env = append(env, n+"=x")
		}
		return env
	}
	// none fails RENDER, naming each variable it finds set.
	none := func(names []string) string {
		return "for v in " + strings.Join(names, " ") + `; do eval "[ -z \"\${$v+x}\" ]" || { echo "found $v" >&2; exit 1; }; done`
	}
	named := func(names []string) string { return "RENDER_ENV=" + strings.Join(names, " ") }
	for name, c := range map[string]struct {
		env    []string
		render string
	}{
		// Named in RENDER_ENV too, they stay out.
		"the runners'": {set(with(buildkiteVars, named(runners)), runners), none(runners)},
		"on CodeBuild": {set([]string{"CODEBUILD_BUILD_ID=shop:1", "CODEBUILD_WEBHOOK_TRIGGER=pr/7",
			"CODEBUILD_WEBHOOK_BASE_REF=refs/heads/main", named(aws)}, aws), none(aws)},
		// Elsewhere a job may give its own role to RENDER.
		"off CodeBuild": {set(with(buildkiteVars, named(aws)), aws), `test "$AWS_CONTAINER_CREDENTIALS_RELATIVE_URI" = x`},
	} {
		rr := newRunnerRun(t, backtestHosts[0], repo)
		out, err := rr.run(with(c.env, "FAIL_ON_ERROR=true", "RENDER="+c.render+" && cat alerts/shop.yaml"), "--prometheus", prom.URL)
		if err != nil || !strings.Contains(rr.body(), "`CheckoutErrors`") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}

// Under Buildkite's merge refspec, a gate or a status takes HEAD only when
// it is the merge of the head Buildkite names, or that head: a merge of
// another commit would be judged, and said of the head.
func TestBacktestRunnerBuildkiteMergeOfAnother(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := runnerRepo(t)
	head := repo.git("rev-parse", "pr")
	repo.git("checkout", "--quiet", "--detach", "main")
	repo.git("merge", "--quiet", "--no-ff", "--no-edit", "pr")
	merge := repo.git("rev-parse", "HEAD")
	refspec := with(buildkiteVars, "BUILDKITE_PULL_REQUEST_USING_MERGE_REFSPEC=true", "BUILDKITE_COMMIT="+head, "PATHS=alerts")
	args := []string{"--prometheus", prom.URL}
	const another = "0123456789012345678901234567890123456789"
	run := func(env ...string) (*recipeRun, string, error) {
		rr := newRunnerRun(t, backtestHosts[0], repo)
		out, err := rr.run(with(refspec, env...), args...)
		return rr, out, err
	}

	// A gate: refused where HEAD^2 isn't the head named, or none is.
	for name, named := range map[string]string{"another head": another, "none named": "", "not a full hash": head[:12]} {
		_, out, err := run("BUILDKITE_PULL_REQUEST_HEAD_COMMIT="+named, "FAIL_ON_ERROR=true")
		if err == nil || !strings.Contains(out, "isn't Buildkite's merge of the pull request's head") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
	// A status: a failure on STATUS_SHA, never a success.
	rr, out, err := run("BUILDKITE_PULL_REQUEST_HEAD_COMMIT="+another, "STATUS=true", "STATUS_SHA="+another)
	if s, n := rr.host.lastStatus(); err == nil || n != 1 || s.SHA != another || s.State != "failure" {
		t.Errorf("status: %v, %d, %+v\n%s", err, n, s, out)
	}
	// Without a gate the run goes on.
	if _, out, err := run("BUILDKITE_PULL_REQUEST_HEAD_COMMIT=" + another); err != nil {
		t.Errorf("no gate: %v\n%s", err, out)
	}
	// The merge of the head named, and that head itself, are taken.
	for name, at := range map[string]string{"the merge": merge, "the head": head} {
		repo.git("checkout", "--quiet", "--detach", at)
		if _, out, err := run("BUILDKITE_PULL_REQUEST_HEAD_COMMIT="+head, "FAIL_ON_ERROR=true"); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}
