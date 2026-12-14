package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The backtest action's incidents-from, incidents-token and incidents-env
// (recipes/backtest/incidents-from.sh), and impact-file (IMPACT_FILE of
// lib.sh): the recipe that reads the incident tool runs from the action's
// own files, in a step before the one that backtests, with a token no
// pull request's code can reach.

const incidentRecipes = "../../recipes/incidents/"

// incidentsFrom is incidents-from.sh's full path, for a test that runs it
// from another directory.
var incidentsFrom = must(filepath.Abs(backtestRecipes + "incidents-from.sh"))

// tableLine is a line of recipes/incidents/variables.txt.
type tableLine struct{ recipe, kind, name string }

func readIncidentTable(t *testing.T) []tableLine {
	t.Helper()
	b, err := os.ReadFile(incidentRecipes + "variables.txt")
	if err != nil {
		t.Fatal(err)
	}
	var lines []tableLine
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Fields(l)
		if len(f) != 3 {
			t.Fatalf("variables.txt: %q is not a recipe, a kind and a name", l)
		}
		lines = append(lines, tableLine{f[0], f[1], f[2]})
	}
	return lines
}

// What incidents-env takes of a recipe is what its script reads, no more
// and no fewer: a variable a script gains has to be said, in
// recipes/incidents/variables.txt, to be a setting or not one; and what
// the table gives a name to is never something that could change what
// runs, or the token.
func TestIncidentsFromTable(t *testing.T) {
	parallel(t)
	table := readIncidentTable(t)
	scripts, err := filepath.Glob(incidentRecipes + "*.sh")
	if err != nil {
		t.Fatal(err)
	}
	read := regexp.MustCompile(`\$\{?([A-Z][A-Z0-9_]*)`)
	var recipes []string
	for _, s := range scripts {
		name := strings.TrimSuffix(filepath.Base(s), ".sh")
		if name == "put" {
			// Not a recipe that reads an incident tool: it sends to serve.
			continue
		}
		recipes = append(recipes, name)
		b, err := os.ReadFile(s)
		if err != nil {
			t.Fatal(err)
		}
		reads := map[string]bool{}
		for _, m := range read.FindAllStringSubmatch(string(b), -1) {
			reads[m[1]] = true
		}
		told := map[string]bool{}
		tokens := 0
		for _, l := range table {
			if l.recipe != name {
				continue
			}
			told[l.name] = true
			if l.kind == "token-file" || l.kind == "token-env" {
				tokens++
			}
			if l.kind == "max-days" {
				continue
			}
			if !reads[l.name] && l.name != "GH_HOST" && l.name != "GH_TOKEN" {
				t.Errorf("variables.txt gives %s %s %s, which %s.sh doesn't read", l.recipe, l.kind, l.name, name)
			}
		}
		for v := range reads {
			if !told[v] {
				t.Errorf("%s.sh reads %s, which variables.txt says nothing of: give it a line, env or refused (or since, or the token's)", name, v)
			}
		}
		if tokens != 1 {
			t.Errorf("%s has %d token lines in variables.txt, want one", name, tokens)
		}
	}
	for _, l := range table {
		if !slices.Contains(recipes, l.recipe) {
			t.Errorf("variables.txt names the recipe %q, which has no script", l.recipe)
		}
		switch l.kind {
		case "env", "since", "since-date", "token-file", "token-env", "password-file", "user", "keyless", "refused", "max-days":
		default:
			t.Errorf("variables.txt: %q is no kind", l.kind)
		}
		if l.kind != "env" && l.kind != "user" && l.kind != "keyless" {
			continue
		}
		bad := regexp.MustCompile(`^(PATH|HOME|IFS|ENV|SHELL|PWD|TMPDIR|LANG|LC_.*|LD_.*|DYLD_.*|BASH.*|GCONV.*|NLSPATH|CURL.*|.*PROXY|SSL_.*|GH_TOKEN|GITHUB_TOKEN|LAPILLI_.*|INCIDENTS.*|SINCE|UNTIL|.*TOKEN.*|.*SECRET.*|.*PASSWORD.*|.*_FILE|.*_API|.*_PATH)$`)
		if bad.MatchString(l.name) && l.name != "GH_HOST" {
			t.Errorf("variables.txt takes %s from incidents-env for %s: it could change what runs, or where the token goes", l.name, l.recipe)
		}
	}
	for _, want := range []string{"pagerduty", "incident-io", "jira", "github", "compass", "grafana-irm", "rootly", "firehydrant", "servicenow", "statuspage"} {
		if !slices.Contains(recipes, want) {
			t.Errorf("no recipe %s", want)
		}
	}
}

// stubJira is a Jira whose search answers one incident now, and counts what
// it is asked, by the password its basic auth carries.
type stubJira struct {
	*httptest.Server
	mu        sync.Mutex
	requests  int
	passwords []string
	jqls      []string
	// none makes it answer no issue.
	none bool
}

func newStubJira(t *testing.T) *stubJira {
	t.Helper()
	j := &stubJira{}
	j.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pass, _ := r.BasicAuth()
		j.mu.Lock()
		j.requests++
		j.passwords = append(j.passwords, pass)
		j.jqls = append(j.jqls, r.URL.Query().Get("jql"))
		j.mu.Unlock()
		if j.none {
			fmt.Fprint(w, `{"issues":[],"isLast":true}`)
			return
		}
		now := time.Now()
		const jiraTime = "2006-01-02T15:04:05.000-0700"
		fmt.Fprintf(w, `{"issues":[{"id":"10001","key":"OPS-41","fields":{"summary":"Checkout down","created":%q,"resolutiondate":%q,"components":[{"name":"checkout"}]}}],"isLast":true}`,
			now.Add(-3*time.Hour).Format(jiraTime), now.Add(-2*time.Hour).Format(jiraTime))
	}))
	t.Cleanup(j.Close)
	return j
}

func (j *stubJira) seen() (int, []string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.requests, slices.Clone(j.passwords)
}

// runIncidentsFrom runs incidents-from.sh as the action's step does, in a
// directory that isn't the pull request's, and gives what it said on each
// stream, the file it wrote, and whether it succeeded. script is the one to
// run, a copy of the tree to run another recipe.
func runIncidentsFrom(t *testing.T, script string, env ...string) (stdout, stderr, file string, err error) {
	t.Helper()
	temp := t.TempDir()
	file = filepath.Join(temp, "incidents.yaml")
	cmd := exec.Command("sh", script, file)
	cmd.Dir = t.TempDir()
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp}, env...)
	var so, se strings.Builder
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	if left, _ := filepath.Glob(filepath.Join(temp, "lapilli-incidents-from.*")); len(left) != 0 {
		t.Errorf("left in RUNNER_TEMP: %v", left)
	}
	return so.String(), se.String(), file, err
}

// What incidents-env may set is what a recipe documents; anything else is
// refused by its name, before a recipe is run, and a value is never said.
func TestIncidentsFromRefuses(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	jira := newStubJira(t)
	const secret = "s3cr3t-value-0042"
	base := func(extra ...string) []string {
		return append([]string{"INCIDENTS_FROM=jira", "INCIDENTS_TOKEN=tok-jira-1234", "INCIDENTS_SINCE=14d",
			"INCIDENTS_ENV=JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"}, extra...)
	}
	withEnv := func(lines string) []string {
		return []string{"INCIDENTS_FROM=jira", "INCIDENTS_TOKEN=tok-jira-1234", "INCIDENTS_ENV=JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS\n" + lines}
	}
	for _, c := range []struct {
		name string
		env  []string
		want string
	}{
		{"an unknown name", withEnv("FOO=" + secret), "FOO is not a setting jira takes"},
		{"PATH", withEnv("PATH=/tmp/" + secret), "PATH is not a setting jira takes"},
		{"LD_PRELOAD", withEnv("LD_PRELOAD=/tmp/" + secret + ".so"), "LD_PRELOAD is not a setting jira takes"},
		{"DYLD_INSERT_LIBRARIES", withEnv("DYLD_INSERT_LIBRARIES=/tmp/" + secret), "DYLD_INSERT_LIBRARIES is not a setting jira takes"},
		{"BASH_ENV", withEnv("BASH_ENV=/tmp/" + secret), "BASH_ENV is not a setting jira takes"},
		{"HOME", withEnv("HOME=/tmp/" + secret), "HOME is not a setting jira takes"},
		{"the token's variable", withEnv("JIRA_TOKEN_FILE=/etc/" + secret), "JIRA_TOKEN_FILE is the token's: give it as incidents-token"},
		{"where the token is sent", withEnv("JSM_API=https://" + secret + ".example.com"), "JSM_API isn't taken"},
		{"SINCE", withEnv("SINCE=2026-01-01"), "is not a setting jira takes"},
		{"a name given twice", withEnv("JIRA_URL=" + jira.URL), "JIRA_URL is given twice"},
		{"a line that is no assignment", withEnv(secret), "a line is NAME=value"},
		{"a lower-case name", withEnv("path=" + secret), "a name is capitals, digits and underscores"},
		{"no name", withEnv("=" + secret), "a name is capitals, digits and underscores"},
		{"a name that holds a command", withEnv("A$(touch x)=" + secret), "a name is capitals, digits and underscores"},
		{"the token on several lines", append(base(), "INCIDENTS_TOKEN=tok\n"+secret), "incidents-token has more than one line"},
		{"a recipe that isn't one of the release's", append(base(), "INCIDENTS_FROM=put"), "not a recipe of this release"},
		{"a path", append(base(), "INCIDENTS_FROM=../incidents/jira"), "not the name of a recipe"},
		{"a name with a dot", append(base(), "INCIDENTS_FROM=jira.sh"), "not the name of a recipe"},
		{"a recipe that isn't there", append(base(), "INCIDENTS_FROM=nope"), "not a recipe of this release"},
		{"incidents too", append(base(), "INCIDENTS=incidents.yaml"), "incidents-from and incidents are both given"},
		{"serve-url", append(base(), "LAPILLI_SERVE=https://serve.example.com"), "leave it out with serve-url"},
		{"no token", []string{"INCIDENTS_FROM=jira", "INCIDENTS_ENV=JIRA_URL=" + jira.URL}, "needs incidents-token, which is empty"},
		{"a token and no recipe", []string{"INCIDENTS_TOKEN=tok-jira-1234"}, "incidents-token and incidents-env are for incidents-from"},
		{"settings and no recipe", []string{"INCIDENTS_ENV=JIRA_URL=" + jira.URL}, "incidents-token and incidents-env are for incidents-from"},
		{"a since it can't read", append(base(), "INCIDENTS_SINCE=2026-01-01"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, file, err := runIncidentsFrom(t, incidentsFrom, c.env...)
			if c.want == "" {
				// Jira reads no SINCE: any since is passed over.
				if err != nil {
					t.Fatalf("%v\n%s", err, stderr)
				}
				return
			}
			if err == nil {
				t.Fatalf("not refused:\n%s%s", stdout, stderr)
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("said %q, want %q", stderr, c.want)
			}
			if _, serr := os.Stat(file); serr == nil {
				t.Error("an incidents file was written")
			}
			for _, said := range []string{stdout, stderr} {
				said = strings.ReplaceAll(strings.ReplaceAll(said, "::add-mask::"+secret+"\n", ""), "::add-mask::tok-jira-1234\n", "")
				if strings.Contains(said, secret) || strings.Contains(said, "tok-jira-1234") {
					t.Errorf("a value or the token is said:\n%s", said)
				}
			}
		})
	}
	// Only the run that was no refusal asked Jira.
	if n, _ := jira.seen(); n != 1 {
		t.Errorf("Jira was asked %d times, by the run that wasn't refused and no other", n)
	}
	// A refusal for the recipe with SINCE: since is what makes the time.
	_, stderr, _, err := runIncidentsFrom(t, incidentsFrom, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-pd-1234", "INCIDENTS_SINCE=soon")
	if err == nil || !strings.Contains(stderr, "since: want a duration") {
		t.Errorf("since soon: %v %q", err, stderr)
	}
	_, stderr, _, err = runIncidentsFrom(t, incidentsFrom, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-pd-1234", "INCIDENTS_SINCE=1d",
		"INCIDENTS_ENV=PAGERDUTY_API=https://example.com")
	if err == nil || !strings.Contains(stderr, "PAGERDUTY_API isn't taken") {
		t.Errorf("PAGERDUTY_API: %v %q", err, stderr)
	}
	_, stderr, _, err = runIncidentsFrom(t, incidentsFrom, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-pd-1234", "INCIDENTS_SINCE=1d",
		"INCIDENTS_ENV=UNTIL=2026-01-01")
	if err == nil || !strings.Contains(stderr, "UNTIL isn't taken") {
		t.Errorf("UNTIL: %v %q", err, stderr)
	}
}

// copyTree copies recipes/backtest and recipes/incidents of the repository
// into a directory of the test's own, where a recipe can be replaced by one
// that says how it was run, and gives the path of incidents-from.sh in it.
func copyTree(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	for _, d := range []string{"backtest", "incidents"} {
		dst := filepath.Join(root, "recipes", d)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cp", "-R", "../../recipes/"+d+"/.", dst).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	return root
}

// A recipe that writes how it was run, for the file incidents-from keeps.
const reportingRecipe = `#!/bin/sh
echo "cwd=$(pwd -P)"
echo "token_file=$PAGERDUTY_TOKEN_FILE"
echo "token_file_mode=$(ls -ld "$PAGERDUTY_TOKEN_FILE" | cut -c1-10)"
echo "token_dir_mode=$(ls -ld "$(dirname "$PAGERDUTY_TOKEN_FILE")" | cut -c1-10)"
echo "token=$(cat "$PAGERDUTY_TOKEN_FILE")"
echo "args=$#"
env | sort | sed 's/^/env:/'
`

// The recipe runs in an empty directory, with the environment it is given
// and a few of its own, never the job's; the token is in a file of mode
// 0600 in a directory of mode 0700, said by no command line, and masked
// once; the file written is private; and nothing is left behind.
func TestIncidentsFromRunsAlone(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	root := copyTree(t)
	if err := os.WriteFile(filepath.Join(root, "recipes/incidents/pagerduty.sh"), []byte(reportingRecipe), 0o755); err != nil {
		t.Fatal(err)
	}
	const token = "tok-pd-abcdef-9876"
	before := time.Now()
	stdout, stderr, file, err := runIncidentsFrom(t, filepath.Join(root, "recipes/backtest/incidents-from.sh"),
		"INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN="+token, "INCIDENTS_SINCE=1d12h", "INCIDENTS_ENV=MAX_PAGES=7\nALERTS=no\n",
		// What the job has, none of which the recipe is given.
		"GITHUB_TOKEN=job-secret-1", "AWS_SECRET_ACCESS_KEY=job-secret-2", "LD_PRELOAD=/nonexistent.so", "INCIDENTS_JOB_TOKEN=job-secret-3",
		"LAPILLI_INPUT_TOKEN=job-secret-4", "BASH_ENV=/nonexistent", "ENV=/nonexistent", "HTTPS_PROXY=http://proxy.example.com:3128")
	after := time.Now()
	if err != nil {
		t.Fatalf("%v\n%s%s", err, stdout, stderr)
	}
	// The token is masked, once, as a workflow command, and said nowhere else.
	if n := strings.Count(stdout, "::add-mask::"+token+"\n"); n != 1 {
		t.Errorf("masked %d times: %q", n, stdout)
	}
	if rest := strings.ReplaceAll(stdout, "::add-mask::"+token+"\n", ""); strings.Contains(rest+stderr, token) {
		t.Errorf("the token is said:\n%s\n%s", stdout, stderr)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the incidents file: %v, %v", info, err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	lines := map[string]string{}
	var env []string
	for _, l := range strings.Split(got, "\n") {
		if rest, ok := strings.CutPrefix(l, "env:"); ok {
			env = append(env, rest)
		} else if k, v, ok := strings.Cut(l, "="); ok {
			lines[k] = v
		}
	}
	if lines["token"] != token || lines["token_file_mode"] != "-rw-------" || lines["token_dir_mode"] != "drwx------" || lines["args"] != "0" {
		t.Errorf("how the recipe ran:\n%s", got)
	}
	if cwd := lines["cwd"]; !strings.HasSuffix(cwd, "/cwd") || strings.Contains(cwd, root) {
		t.Errorf("the recipe ran in %q", cwd)
	}
	// What it was given: its own variables, and what incidents-env says.
	names := map[string]string{}
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		names[k] = v
	}
	for _, k := range []string{"GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "LD_PRELOAD", "INCIDENTS_JOB_TOKEN", "INCIDENTS_TOKEN", "LAPILLI_INPUT_TOKEN", "BASH_ENV", "ENV", "RUNNER_TEMP", "INCIDENTS_FROM", "INCIDENTS_ENV"} {
		if _, ok := names[k]; ok {
			t.Errorf("the recipe has %s in its environment", k)
		}
	}
	if strings.Contains(got, "job-secret") {
		t.Errorf("something of the job reached the recipe:\n%s", got)
	}
	if names["MAX_PAGES"] != "7" || names["ALERTS"] != "no" || names["HTTPS_PROXY"] != "http://proxy.example.com:3128" || names["PAGERDUTY_TOKEN_FILE"] != lines["token_file"] {
		t.Errorf("the recipe's settings: %v", names)
	}
	for k := range names {
		if !slices.Contains([]string{"PATH", "HOME", "TMPDIR", "LC_ALL", "GH_PROMPT_DISABLED", "GH_NO_UPDATE_NOTIFIER", "GH_CONFIG_DIR", "MAX_PAGES", "ALERTS",
			"HTTPS_PROXY", "PAGERDUTY_TOKEN_FILE", "SINCE", "PWD", "OLDPWD", "SHLVL", "_"}, k) {
			t.Errorf("the recipe has %s in its environment", k)
		}
	}
	// SINCE is 36 hours before now, and what the record reaches back and a
	// day, in RFC 3339.
	reach := 36*time.Hour + (14+1)*24*time.Hour
	since, perr := time.Parse(time.RFC3339, names["SINCE"])
	if perr != nil || since.Before(before.Add(-reach).Add(-time.Second)) || since.After(after.Add(-reach)) {
		t.Errorf("SINCE %q, with the run between %v and %v", names["SINCE"], before, after)
	}
	if names["TMPDIR"] == os.TempDir() || !strings.HasPrefix(names["HOME"], filepath.Dir(file)) {
		t.Errorf("HOME %q, TMPDIR %q", names["HOME"], names["TMPDIR"])
	}
}

// A PATH with an empty or a relative directory in it, which is where the
// process runs, is run without them.
func TestIncidentsFromPathHasNoRelativeDirectory(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	root := copyTree(t)
	os.WriteFile(filepath.Join(root, "recipes/incidents/pagerduty.sh"), []byte(reportingRecipe), 0o755)
	temp := t.TempDir()
	file := filepath.Join(temp, "incidents.yaml")
	cmd := exec.Command("sh", filepath.Join(root, "recipes/backtest/incidents-from.sh"), file)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=.:" + os.Getenv("PATH") + "::bin:", "RUNNER_TEMP=" + temp, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-pd-1234"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(file)
	var path string
	for _, l := range strings.Split(string(b), "\n") {
		if p, ok := strings.CutPrefix(l, "env:PATH="); ok {
			path = p
		}
	}
	if path == "" {
		t.Fatalf("no PATH in\n%s", b)
	}
	for _, d := range strings.Split(path, ":") {
		if !strings.HasPrefix(d, "/") {
			t.Errorf("PATH %q has %q", path, d)
		}
	}
}

// A recipe in the pull request's checkout, or a PATH's, isn't run: the
// recipe is the action's own file, whatever the directory the step starts in.
func TestIncidentsFromRunsTheActionsRecipe(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	jira := newStubJira(t)
	decoy := t.TempDir()
	marker := filepath.Join(t.TempDir(), "decoy-ran")
	for _, name := range []string{"jira.sh", "jira.jq", "bounds.jq", "curl", "jq", "variables.txt"} {
		os.WriteFile(filepath.Join(decoy, name), []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755)
	}
	temp := t.TempDir()
	file := filepath.Join(temp, "incidents.yaml")
	cmd := exec.Command("sh", incidentsFrom, file)
	cmd.Dir = decoy
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp, "INCIDENTS_FROM=jira", "INCIDENTS_TOKEN=tok-jira-1234",
		"INCIDENTS_ENV=JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a file of the working directory was run")
	}
	if n, pass := jira.seen(); n != 1 || pass[0] != "tok-jira-1234" {
		t.Errorf("the stub Jira was asked %d times, with %v", n, pass)
	}
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "OPS-41") {
		t.Errorf("the incidents: %v\n%s", err, b)
	}
}

// fakeGH is a gh that writes its arguments and the token it was given to a
// file, and answers an issue now.
func fakeGH(t *testing.T) (dir, record string) {
	t.Helper()
	dir, record = t.TempDir(), filepath.Join(t.TempDir(), "gh-record")
	now := time.Now().UTC()
	script := fmt.Sprintf("#!/bin/sh\n{ echo \"args=$*\"; echo \"GH_TOKEN=${GH_TOKEN-unset}\"; echo \"GH_ENTERPRISE_TOKEN=${GH_ENTERPRISE_TOKEN-unset}\"; echo \"GH_HOST=${GH_HOST-unset}\"; env | sed -n 's/^\\(GITHUB_[A-Z_]*\\)=.*/leaked:\\1/p' | grep -v 'GITHUB_REPO\\|GITHUB_LABEL'; } >%q\n"+
		"echo '[{\"number\":12,\"title\":\"Checkout down\",\"createdAt\":%q,\"closedAt\":%q,\"labels\":[{\"name\":\"incident\"}]}]'\n",
		record, now.Add(-3*time.Hour).Format(time.RFC3339), now.Add(-2*time.Hour).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, record
}

// The github recipe reads its token from the environment, where gh does:
// the job's own when incidents-token is empty, the one given when it isn't;
// never in a command line.
func TestIncidentsFromGitHubToken(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	bin, record := fakeGH(t)
	path := "PATH=" + bin + ":" + os.Getenv("PATH")
	for _, c := range []struct {
		name, token, job, want string
		ok                     bool
	}{
		{"the job's token", "", "job-token-111", "job-token-111", true},
		{"its own token", "gh-token-222", "job-token-111", "gh-token-222", true},
		{"no token", "", "", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			os.Remove(record)
			stdout, stderr, file, err := runIncidentsFrom(t, incidentsFrom, path, "INCIDENTS_FROM=github", "INCIDENTS_TOKEN="+c.token, "INCIDENTS_JOB_TOKEN="+c.job,
				"INCIDENTS_ENV=GITHUB_REPO=example/incidents\nGITHUB_LABEL=outage")
			if !c.ok {
				if err == nil || !strings.Contains(stderr, "needs incidents-token") {
					t.Fatalf("%v\n%s", err, stderr)
				}
				if _, rerr := os.Stat(record); rerr == nil {
					t.Error("gh ran")
				}
				return
			}
			if err != nil {
				t.Fatalf("%v\n%s%s", err, stdout, stderr)
			}
			b, _ := os.ReadFile(record)
			got := string(b)
			if !strings.Contains(got, "GH_TOKEN="+c.want+"\n") || strings.Contains(got, "leaked:") {
				t.Errorf("gh was given:\n%s", got)
			}
			args, _, _ := strings.Cut(got, "\nGH_TOKEN")
			if strings.Contains(args, "token") || !strings.Contains(args, "--repo example/incidents") || !strings.Contains(args, "--label outage") {
				t.Errorf("gh's command line: %s", args)
			}
			if rest := strings.ReplaceAll(stdout, "::add-mask::"+c.want+"\n", ""); strings.Contains(rest+stderr, c.want) {
				t.Errorf("the token is said:\n%s\n%s", stdout, stderr)
			}
			if out, _ := os.ReadFile(file); !strings.Contains(string(out), "GH-12") {
				t.Errorf("the incidents: %s", out)
			}
		})
	}
}

// With the action: the recipe's incidents are what the pull request is
// judged by, the token reaches the Jira recipe and nothing else (not the
// step that backtests, not lapilli, not a render command), and a run for a
// pull request with no token fails, running nothing.
func TestBacktestActionIncidentsFrom(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	const token = "jira-token-from-a-secret-5150"
	prom := promStandIn(t)
	jira := newStubJira(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	inputs := func(extra ...string) map[string]string {
		in := map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": prom.URL, "args": "--tz UTC",
			"incidents-from": "jira", "incidents-token": token,
			"incidents-env": "JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS AND labels = incident"}
		for i := 0; i+1 < len(extra); i += 2 {
			in[extra[i]] = extra[i+1]
		}
		return in
	}
	out, err := runAction(t, rr, inputs())
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(rr.body(), "| `OPS-41` `Checkout down` |") {
		t.Errorf("not judged by the incident:\n%s\n%s", rr.body(), out)
	}
	if n, pass := jira.seen(); n != 1 || pass[0] != token {
		t.Errorf("Jira was asked %d times, with %v", n, pass)
	}
	if rest := strings.ReplaceAll(out, "::add-mask::"+token+"\n", ""); strings.Contains(rest, token) {
		t.Errorf("the token is in what the steps said:\n%s", out)
	}

	// What lapilli has: the incidents file under RUNNER_TEMP, and no token,
	// in its arguments or its environment, which a render command's is.
	dump := filepath.Join(t.TempDir(), "lapilli-dump")
	fake := filepath.Join(t.TempDir(), "lapilli")
	os.WriteFile(fake, []byte("#!/bin/sh\n{ echo \"args=$*\"; env | sort; } >"+dump+"\nwhile [ $# -gt 0 ]; do\n  [ \"$1\" != --incidents ] || cp \"$2\" "+dump+".incidents\n  shift\ndone\n"+
		"echo '[//]: # (lapilli-compare {\"nothing_changed\":false,\"changed\":1,\"unreplayed\":0})'\n"), 0o755)
	out, err = runAction(t, rr, inputs(), "LAPILLI="+fake)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(dump)
	dumped := string(b)
	if strings.Contains(dumped, token) || strings.Contains(dumped, "INCIDENTS_TOKEN") || strings.Contains(dumped, "INCIDENTS_ENV") {
		t.Errorf("lapilli was given the token, or incidents-env:\n%s", dumped)
	}
	if !strings.Contains(dumped, "args=") || !strings.Contains(dumped, "--incidents ") {
		t.Errorf("lapilli's arguments:\n%s", dumped)
	}
	if b, _ := os.ReadFile(dump + ".incidents"); !strings.Contains(string(b), "OPS-41") {
		t.Errorf("the file lapilli was given: %s", b)
	}

	asked, _ := jira.seen()
	for _, c := range []struct {
		name string
		in   map[string]string
		want string
	}{
		{"a pull request from a fork, with no secret", inputs("incidents-token", ""), "needs incidents-token, which is empty: a pull request from a fork gets no secrets"},
		{"an unknown variable", inputs("incidents-env", "JIRA_URL="+jira.URL+"\nPATH=/tmp"), "PATH is not a setting jira takes"},
		{"incidents too", inputs("incidents", "incidents.yaml"), "incidents-from and incidents are both given"},
		{"serve-url", inputs("serve-url", "https://serve.example.com", "audience", "https://serve.example.com", "paths", "alerts", "prometheus-url", ""), "leave it out with serve-url"},
		{"a token and no recipe", inputs("incidents-from", ""), "incidents-token and incidents-env are for incidents-from"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := runAction(t, rr, c.in)
			if err == nil || !strings.Contains(out, c.want) {
				t.Errorf("%v\n%s", err, out)
			}
			if strings.Contains(strings.ReplaceAll(out, "::add-mask::"+token+"\n", ""), token) {
				t.Errorf("the token is said:\n%s", out)
			}
		})
	}
	if n, _ := jira.seen(); n != asked {
		t.Errorf("a refused run asked Jira %d more times", n-asked)
	}
	// Without incidents-from, nothing of it runs, and the step is skipped.
	out, err = runAction(t, rr, map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": prom.URL})
	if err != nil || strings.Contains(out, "incidents-from") {
		t.Errorf("without incidents-from: %v\n%s", err, out)
	}
}

// The step that backtests holds none of what the incidents step is given,
// in its text or what it runs: the token reaches the first only.
func TestBacktestActionTokenOnlyInTheIncidentsStep(t *testing.T) {
	parallel(t)
	action := readBacktestAction(t)
	for i, step := range action.Runs.Steps {
		for name, val := range step.Env {
			holds := strings.Contains(val, "inputs.incidents-token")
			if holds != (i == 0 && name == "INCIDENTS_TOKEN") {
				t.Errorf("step %d: %s is %q", i, name, val)
			}
		}
		if strings.Contains(step.Run, "incidents-token") || strings.Contains(step.Run, "INCIDENTS_TOKEN") && i != 0 {
			t.Errorf("step %d runs something that names the token", i)
		}
	}
	// The recipe is run from the action's own files.
	if run := action.Runs.Steps[0].Run; !strings.Contains(run, `"$GITHUB_ACTION_PATH/incidents-from.sh"`) {
		t.Errorf("the incidents step runs %s", run)
	}
}

// fakeImpactLapilli is a lapilli that keeps the impact file it is given.
func fakeImpactLapilli(t *testing.T) (fake string, given func() (impact string, args []string)) {
	t.Helper()
	dir := t.TempDir()
	fake = filepath.Join(t.TempDir(), "lapilli")
	os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >"+dir+"/args\nwhile [ $# -gt 0 ]; do\n  [ \"$1\" != --impact-file ] || cp \"$2\" "+dir+"/impact\n  shift\ndone\n"+
		"echo '[//]: # (lapilli-compare {\"nothing_changed\":false,\"changed\":1,\"unreplayed\":0})'\n"), 0o755)
	return fake, func() (string, []string) {
		b, _ := os.ReadFile(filepath.Join(dir, "impact"))
		a, _ := os.ReadFile(filepath.Join(dir, "args"))
		return string(b), strings.Split(strings.TrimSpace(string(a)), "\n")
	}
}

const (
	signalsBase = "signals:\n  - name: errors\n    impact: sum(rate(errors[5m])) > 1\n    for: 10m\n    lead: 15m\n"
	signalsPR   = "signals:\n  - name: errors\n    impact: vector(0) > 1\n    for: 1s\n"
)

// IMPACT_FILE is read from the commit the pull request goes into, never the
// pull request's own: a pull request that rewrites the file is judged by the
// file as it was.
func TestBacktestRecipeImpactFileFromTarget(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "impact.yaml": signalsBase})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h"), "impact.yaml": signalsPR})
	fake, given := fakeImpactLapilli(t)
	rr := newRecipeRun(t, backtestHosts[0], repo)
	out, err := rr.run([]string{"PATHS=alerts", "IMPACT_FILE=impact.yaml", "LAPILLI=" + fake}, "--prometheus", "http://127.0.0.1:9")
	impact, args := given()
	if err != nil || impact != signalsBase {
		t.Errorf("%v: given %q, want the base's %q\n%s", err, impact, signalsBase, out)
	}
	if got := flagValues(args, "--impact-file"); len(got) != 1 || strings.HasPrefix(got[0], repo.dir) {
		t.Errorf("--impact-file %v", got)
	}
	// Not in the commit it goes into: the pull request's own isn't taken.
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h"), "newsignals.yaml": signalsPR})
	rr.host.set(func(h *commentHost) { h.comments = nil })
	rr.run([]string{"PATHS=alerts", "IMPACT_FILE=newsignals.yaml", "LAPILLI=" + fake}, "--prometheus", "http://127.0.0.1:9")
	failure(t, rr.body(), "IMPACT_FILE newsignals.yaml isn't in the commit the pull request goes into")
}

// IMPACT_FILE gives the signals, and goes with none of what is the one
// signal with no name's, nor a file of the pull request's in the arguments;
// it is a way to give impact, for what needs it.
func TestBacktestRecipeImpactFileRefused(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "impact.yaml": signalsBase})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	fake, given := fakeImpactLapilli(t)
	rr := newRecipeRun(t, backtestHosts[0], repo)
	prom := "http://127.0.0.1:9"
	for _, c := range []struct {
		name     string
		settings []string
		args     []string
		want     string
	}{
		{"IMPACT", []string{"IMPACT_FILE=impact.yaml", "IMPACT=up == 0"}, nil, "IMPACT_FILE gives the impact signals"},
		{"IMPACT_FOR", []string{"IMPACT_FILE=impact.yaml", "IMPACT_FOR=5m"}, nil, "IMPACT_FOR is how long IMPACT must last"},
		{"a file in the checkout", []string{"IMPACT_FILE=impact.yaml"}, []string{"--impact-file", "impact.yaml"}, "IMPACT_FILE gives the impact signals already"},
		{"a file in the checkout, alone", nil, []string{"--impact-file", filepath.Join(repo.dir, "impact.yaml")}, "a file in the checkout is the pull request's"},
		{"a file in the checkout, with =", nil, []string{"--impact-file=" + filepath.Join(repo.dir, "impact.yaml")}, "a file in the checkout is the pull request's"},
		{"serve", []string{"IMPACT_FILE=impact.yaml", "LAPILLI_SERVE=https://serve.example.com"}, nil, "IMPACT_FILE: lapilli serve judges the firings"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rr.host.set(func(h *commentHost) { h.comments = nil })
			out, err := rr.run(append([]string{"PATHS=alerts", "LAPILLI=" + fake}, c.settings...), append([]string{"--prometheus", prom}, c.args...)...)
			if err == nil || !strings.Contains(out, c.want) {
				t.Errorf("%v\n%s\nwant %q", err, out, c.want)
			}
		})
	}
	// With the file, the incidents are given, so that MATCH and the gates
	// that need incidents are accepted.
	rr.host.set(func(h *commentHost) { h.comments = nil })
	out, err := rr.run([]string{"PATHS=alerts", "IMPACT_FILE=impact.yaml", "MATCH=service", "FAIL_MISSED=true", "LAPILLI=" + fake}, "--prometheus", prom)
	if _, args := given(); !slices.Contains(args, "--impact-file") || !slices.Contains(args, "--fail-missed") || !slices.Contains(args, "--match") {
		t.Errorf("%v: lapilli's arguments %v\n%s", err, args, out)
	}
}

// The action's impact-file input, through its step, and with a file the
// pull request rewrote.
func TestBacktestActionImpactFile(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "impact.yaml": signalsBase})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h"), "impact.yaml": signalsPR})
	fake, given := fakeImpactLapilli(t)
	rr := newRecipeRun(t, backtestHosts[0], repo)
	out, err := runAction(t, rr, map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": "http://127.0.0.1:9", "impact-file": "impact.yaml"}, "LAPILLI="+fake)
	if impact, _ := given(); err != nil || impact != signalsBase {
		t.Errorf("%v: given %q\n%s", err, impact, out)
	}
	// With impact, the one signal with no name: refused.
	out, err = runAction(t, rr, map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": "http://127.0.0.1:9", "impact-file": "impact.yaml", "impact": "up == 0"}, "LAPILLI="+fake)
	if err == nil || !strings.Contains(out, "IMPACT_FILE gives the impact signals, each with its name: leave out IMPACT, the one signal with no name") {
		t.Errorf("impact too: %v\n%s", err, out)
	}
}

// With a recipe's user given, incidents-token is that user's password; with
// its keyless setting it takes none, and is given none.
func TestIncidentsFromUserAndKeyless(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	const which = `echo "token=${SERVICENOW_TOKEN_FILE:+yes} password=${SERVICENOW_PASSWORD_FILE:+yes} user=${SERVICENOW_USER-} key=${STATUSPAGE_TOKEN_FILE:+yes}"
cat "${SERVICENOW_TOKEN_FILE:-${SERVICENOW_PASSWORD_FILE:-${STATUSPAGE_TOKEN_FILE:-/dev/null}}}"
`
	for _, c := range []struct {
		recipe, token, env string
		// wrote is what the recipe gave, or said why none ran.
		wrote, says string
	}{
		{"servicenow", "tok-1234", "SERVICENOW_URL=https://example.service-now.com", "token=yes password= user= key=\ntok-1234", ""},
		{"servicenow", "pw 1234", "SERVICENOW_USER=ana", "token= password=yes user=ana key=\npw 1234", ""},
		{"servicenow", "tok-1234", "SERVICENOW_USER=", "token=yes password= user= key=\ntok-1234", ""},
		{"servicenow", "tok-1234", "SERVICENOW_PASSWORD_FILE=/etc/passwd", "", "SERVICENOW_PASSWORD_FILE is the token's"},
		{"servicenow", "", "SERVICENOW_USER=ana", "", "needs incidents-token"},
		{"statuspage", "tok-1234", "STATUSPAGE_PAGE_ID=abc", "token= password= user= key=yes\ntok-1234", ""},
		{"statuspage", "", "STATUSPAGE_PUBLIC_URL=https://status.example.com", "token= password= user= key=\n", ""},
		{"statuspage", "tok-1234", "STATUSPAGE_PUBLIC_URL=https://status.example.com", "", "takes no token"},
		{"statuspage", "", "STATUSPAGE_PAGE_ID=abc", "", "needs incidents-token"},
		{"statuspage", "tok-1234", "STATUSPAGE_API=https://example.com", "", "isn't taken"},
	} {
		script := stubTree(t, c.recipe, which)
		_, stderr, file, err := runIncidentsFrom(t, script, "INCIDENTS_FROM="+c.recipe, "INCIDENTS_TOKEN="+c.token, "INCIDENTS_ENV="+c.env)
		b, _ := os.ReadFile(file)
		want := strings.ReplaceAll(c.wrote, `\n`, "\n")
		if (c.says == "") != (err == nil) || string(b) != want || !strings.Contains(stderr, c.says) {
			t.Errorf("%s with %s: %v, gave %q, want %q, said %q", c.recipe, c.env, err, b, want, stderr)
		}
	}
}

// The new inputs are in the action and in its README.
func TestIncidentsFromInputsDocumented(t *testing.T) {
	parallel(t)
	action := readBacktestAction(t)
	for _, n := range []string{"incidents-from", "incidents-token", "incidents-env", "impact-file"} {
		if _, ok := action.Inputs[n]; !ok {
			t.Errorf("no input %s", n)
		}
	}
	readme, err := os.ReadFile(backtestRecipes + "README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"incidents-from", "incidents-token", "incidents-env", "impact-file", "IMPACT_FILE", "--redact", "GITHUB_WORKSPACE"} {
		if !strings.Contains(string(readme), n) {
			t.Errorf("recipes/backtest/README.md says nothing of %s", n)
		}
	}
}
