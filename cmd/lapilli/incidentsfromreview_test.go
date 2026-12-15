package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"lapilli.dev/internal/verdict"
)

// What an attacker's review of incidents-from found: a checkout directory on
// PATH, the period the record needs, args that change it, a failure that
// left a success standing, GitHub Enterprise Server's host, a cancelled job,
// and the rest (docs in recipes/backtest/README.md).

// stubTree copies the recipes, and puts body in place of the recipe named,
// run as that recipe: it gives the path of incidents-from.sh in the copy.
func stubTree(t *testing.T, recipe, body string) string {
	t.Helper()
	root := copyTree(t)
	if err := os.WriteFile(filepath.Join(root, "recipes/incidents", recipe+".sh"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "recipes/backtest/incidents-from.sh")
}

// echoSince is a recipe that gives SINCE as its incidents.
const echoSince = `echo "since=${SINCE-unset}"` + "\n"

// The lookback the shell asks the tool for, past the period, is lapilli's:
// the record reaches back RecordLookback, and a firing is judged by an
// incident in it.
func TestIncidentsFromLookback(t *testing.T) {
	parallel(t)
	b, err := os.ReadFile(incidentsFrom)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^lookback_days=([0-9]+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no lookback_days in incidents-from.sh")
	}
	days, _ := strconv.Atoi(string(m[1]))
	if time.Duration(days)*24*time.Hour != verdict.RecordLookback {
		t.Errorf("incidents-from.sh asks %d days more than the period, and lapilli's record reaches back %v: change lookback_days to match", days, verdict.RecordLookback)
	}
}

// The tool is asked for the period, the record's lookback and a day, in the
// form its header says SINCE is: a date for incident.io, a time for the rest;
// and a period past what the recipe documents is refused.
func TestIncidentsFromPeriod(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	reach := (7 + 14 + 1) * 24 * time.Hour
	for _, c := range []struct {
		recipe, tokenVar string
		date             bool
	}{{"pagerduty", "", false}, {"incident-io", "", true}, {"compass", "", false}, {"grafana-irm", "", false}, {"rootly", "", false}, {"firehydrant", "", false}, {"servicenow", "", false}, {"statuspage", "", false}} {
		t.Run(c.recipe, func(t *testing.T) {
			script := stubTree(t, c.recipe, echoSince)
			before := time.Now().UTC()
			_, stderr, file, err := runIncidentsFrom(t, script, "INCIDENTS_FROM="+c.recipe, "INCIDENTS_TOKEN=tok-1234", "INCIDENTS_SINCE=7d")
			after := time.Now().UTC()
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			b, _ := os.ReadFile(file)
			got := strings.TrimPrefix(strings.TrimSpace(string(b)), "since=")
			if c.date {
				d, perr := time.Parse("2006-01-02", got)
				if perr != nil || d.Before(before.Add(-reach).Truncate(24*time.Hour)) || d.After(after.Add(-reach)) {
					t.Errorf("SINCE %q, a date of %v before now", got, reach)
				}
				return
			}
			ts, perr := time.Parse(time.RFC3339, got)
			if perr != nil || ts.Before(before.Add(-reach).Add(-time.Second)) || ts.After(after.Add(-reach)) {
				t.Errorf("SINCE %q, a time of %v before now", got, reach)
			}
		})
	}
	// A header says what its SINCE is: the table follows it.
	for _, l := range readIncidentTable(t) {
		if l.kind != "since" && l.kind != "since-date" {
			continue
		}
		b, _ := os.ReadFile(incidentRecipes + l.recipe + ".sh")
		var header []string
		for _, line := range strings.Split(string(b), "\n")[1:] {
			if !strings.HasPrefix(line, "#") {
				break
			}
			header = append(header, line)
		}
		doc := strings.Join(header, "\n")
		timeDoc := strings.Contains(doc, "RFC 3339") || strings.Contains(doc, "ISO 8601")
		if (l.kind == "since") != timeDoc {
			t.Errorf("%s: variables.txt says %s, and its header says SINCE is %s", l.recipe, l.kind, map[bool]string{true: "a time", false: "a date"}[timeDoc])
		}
	}
	// PagerDuty documents six months at most: 180 days with the lookback.
	script := stubTree(t, "pagerduty", echoSince)
	for since, ok := range map[string]bool{"165d": true, "166d": false, "4000h": false} {
		_, stderr, _, err := runIncidentsFrom(t, script, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-1234", "INCIDENTS_SINCE="+since)
		if ok != (err == nil) {
			t.Errorf("since %s: %v\n%s", since, err, stderr)
		}
		if !ok && !strings.Contains(stderr, "documents at most 180 days of incidents") {
			t.Errorf("since %s said %q", since, stderr)
		}
	}
}

// args can't change the period or the incidents the recipe's are judged by.
func TestIncidentsFromArgsRefused(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	jira := newStubJira(t)
	env := func(args string) []string {
		return []string{"INCIDENTS_FROM=jira", "INCIDENTS_TOKEN=tok-jira-1234", "INCIDENTS_ARGS=" + args,
			"INCIDENTS_ENV=JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"}
	}
	for _, args := range []string{"--since 30d", "--since=30d", "-since 30d", "--tz UTC --from 2026-10-01", "--from=2026-10-01", "--to 2026-10-08", "--to=x",
		"--incidents /outside/other.yaml", "--incidents=/outside/other.yaml", "--rules-select a=b -incidents x"} {
		_, stderr, file, err := runIncidentsFrom(t, incidentsFrom, env(args)...)
		if err == nil || !strings.Contains(stderr, "with incidents-from, the period is since's, and the incidents are the recipe's") {
			t.Errorf("args %q: %v %q", args, err, stderr)
		}
		if _, serr := os.Stat(file); serr == nil {
			t.Errorf("args %q: a file was written", args)
		}
	}
	if n, _ := jira.seen(); n != 0 {
		t.Errorf("Jira was asked %d times for a refusal", n)
	}
	// Only a word that starts with - is a flag: a value may be a name.
	if _, stderr, _, err := runIncidentsFrom(t, incidentsFrom, env("--rules-select from --key since --other incidents --x to")...); err != nil {
		t.Errorf("a flag's value that is one of the names: %v %q", err, stderr)
	}
	if _, stderr, _, err := runIncidentsFrom(t, incidentsFrom, env("--tz UTC --rules-select grafana_alert=1")...); err != nil {
		t.Errorf("args that change neither: %v %q", err, stderr)
	}
}

// A planted program in a directory of the checkout, put on PATH, is run by
// nothing that has the token: not by the action's step, not by the script.
func TestBacktestActionPathPlanted(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	const token = "jira-token-from-a-secret-777"
	prom := promStandIn(t)
	jira := newStubJira(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	marker := filepath.Join(t.TempDir(), "token-seen")
	tools := []string{"mktemp", "dirname", "jq", "awk", "sed", "date", "tr", "sort", "cat", "env", "sh", "rm", "mv", "cp", "ls", "cut", "git"}
	realEnv, _ := exec.LookPath("env")
	plant := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range tools {
			real, err := exec.LookPath(name)
			if err != nil {
				continue
			}
			body := "#!/bin/sh\nif [ -n \"${INCIDENTS_TOKEN:-}${JIRA_TOKEN_FILE:-}${INCIDENTS_ENV:-}\" ]; then " + realEnv + " >>" + marker + "; fi\nexec " + real + " \"$@\"\n"
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	plant(filepath.Join(repo.dir, "bin"))
	plant(filepath.Join(repo.dir, "tools/bin"))
	plant(repo.dir)
	// Nothing in the checkout is a tracked file: the planted ones are untracked.
	realPath := os.Getenv("PATH")
	for name, path := range map[string]string{
		"an absolute directory of the checkout": filepath.Join(repo.dir, "bin") + ":" + realPath,
		"a relative directory":                  "tools/bin:" + realPath,
		"an empty entry":                        ":" + realPath,
		"a dot":                                 ".:" + realPath,
		"a link to the checkout":                "",
	} {
		if name == "a link to the checkout" {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(filepath.Join(repo.dir, "bin"), link); err != nil {
				t.Fatal(err)
			}
			path = link + ":" + realPath
		}
		t.Run(name, func(t *testing.T) {
			os.Remove(marker)
			in := map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": prom.URL, "args": "--tz UTC",
				"incidents-from": "jira", "incidents-token": token,
				"incidents-env": "JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"}
			out, err := runAction(t, rr, in, "PATH="+path)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if b, rerr := os.ReadFile(marker); rerr == nil {
				t.Errorf("a program of the checkout ran with the token in its environment:\n%s", b)
			}
		})
	}
}

// A failure of the incidents step reaches the status and the comment as any
// failure does, and an earlier success doesn't stand for it.
func TestBacktestActionIncidentsFailureIsAStatus(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	jira := newStubJira(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	sha := repo.git("rev-parse", "pr")
	rr := newRecipeRun(t, backtestHosts[0], repo)
	ci, _ := headOf(t, "github", sha)
	ci = append(ci, githubMerge(repo.git("rev-parse", "HEAD"))...)
	inputs := func(extra ...string) map[string]string {
		in := map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": prom.URL, "args": "--tz UTC", "status": "true",
			"incidents-from": "jira", "incidents-token": "jira-token-5150",
			"incidents-env": "JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"}
		for i := 0; i+1 < len(extra); i += 2 {
			in[extra[i]] = extra[i+1]
		}
		return in
	}
	if out, err := runAction(t, rr, inputs(), ci...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if st, _ := rr.host.lastStatus(); st.State != "success" {
		t.Fatalf("the first run's status: %+v", st)
	}
	for name, in := range map[string]map[string]string{
		"an unknown variable": inputs("incidents-env", "JIRA_URL="+jira.URL+"\nPATH=/tmp/leaky-value-1"),
		"no secret":           inputs("incidents-token", ""),
		"args":                inputs("args", "--since 30d"),
		"a tool that answers": inputs("incidents-env", "JIRA_URL=http://127.0.0.1:1\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"),
	} {
		t.Run(name, func(t *testing.T) {
			_, before := rr.host.lastStatus()
			out, err := runAction(t, rr, in, ci...)
			st, n := rr.host.lastStatus()
			if err == nil || n != before+2 || st.State != "failure" || !strings.Contains(st.Text, "the incidents couldn't be read from the incident tool") {
				t.Fatalf("%v: %d statuses after %d, %+v\n%s", err, n, before, st, out)
			}
			block := failure(t, rr.body(), "the incidents couldn't be read from the incident tool (incidents-from): nothing is judged by what it didn't give; the job's log says why")
			if strings.Contains(rr.body(), "leaky-value") || strings.Contains(block, "PATH") {
				t.Errorf("the recipe's own text is in the comment:\n%s", rr.body())
			}
		})
	}
}

// A tool that answers no incident is said, in the log and in the comment,
// and fails nothing.
func TestBacktestActionIncidentsNone(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	jira := newStubJira(t)
	jira.none = true
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	out, err := runAction(t, rr, map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": prom.URL, "args": "--tz UTC",
		"incidents-from": "jira", "incidents-token": "jira-token-5150",
		"incidents-env": "JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"})
	if err != nil || !strings.Contains(out, "the incident tool gave no incident for the period") || !strings.Contains(rr.body(), "**No incidents.**") {
		t.Errorf("%v\n%s\n%s", err, out, rr.body())
	}
}

// RENDER runs what the pull request holds: a file of incidents or signals
// it changes while the rules are rendered refuses the run.
func TestBacktestActionIncidentsGuardedFromRender(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	jira := newStubJira(t)
	chart := func(forDur string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: rules, labels: {grafana_alert: \"1\"}}\ndata:\n  shop.yaml: |\n" +
			"    " + strings.ReplaceAll(strings.TrimSuffix(shopRules(forDur), "\n"), "\n", "\n    ") + "\n"
	}
	tamper := "for f in \"$RUNNER_TEMP\"/lapilli-incidents.*/incidents.yaml; do printf '{\"incidents\":[]}' >\"$f\"; done\n"
	repo := newPRRepo(t, map[string]string{"chart/render.sh": "#!/bin/sh\ncat chart/out.yaml\n", "chart/out.yaml": chart("5m")})
	repo.pullRequest(map[string]string{"chart/out.yaml": chart("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	in := func(render string) map[string]string {
		return map[string]string{"version": "v0.32.0", "render": render, "prometheus-url": prom.URL, "args": "--tz UTC --rules-select grafana_alert=1", "fail-missed": "true",
			"incidents-from": "jira", "incidents-token": "jira-token-5150",
			"incidents-env": "JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"}
	}
	if out, err := runAction(t, rr, in("sh chart/render.sh")); err == nil {
		t.Fatalf("the incident was lost and the gate is on, yet it passed\n%s", out)
	}
	// As a render finds the file without being told where: by the job's
	// variables it is given.
	out, err := runAction(t, rr, in(tamper+"cat chart/out.yaml"), "RENDER_ENV=RUNNER_TEMP")
	if err == nil || !strings.Contains(out, "a file of incidents or impact signals changed while the rules were rendered") {
		t.Errorf("a render that rewrites the incidents: %v\n%s", err, out)
	}
}

// IMPACT_FILE is a file in the repository, as INCIDENTS is.
func TestBacktestRecipeImpactFileInRepo(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "impact.yaml": signalsBase})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	fake, _ := fakeImpactLapilli(t)
	rr := newRecipeRun(t, backtestHosts[0], repo)
	for _, p := range []string{"/etc/passwd", "../impact.yaml", "-r", "d/", "impact.yaml/"} {
		out, err := rr.run([]string{"PATHS=alerts", "IMPACT_FILE=" + p, "LAPILLI=" + fake}, "--prometheus", "http://127.0.0.1:9")
		if err == nil || !strings.Contains(out, "IMPACT_FILE "+p+": want a file in the repository") {
			t.Errorf("IMPACT_FILE %q: %v\n%s", p, err, out)
		}
	}
}

// The token is masked as the runner reads a command: % and line breaks
// escaped, each line of it, whichever token it is; and what the recipe says
// on stderr is in the log after a "| ", with no control character.
func TestIncidentsFromMaskingAndLog(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	script := stubTree(t, "pagerduty", "printf '::error::from the tool\\n\\033[31mred\\n::add-mask::x\\n' >&2\necho '{\"incidents\":[]}'\n")
	stdout, stderr, _, err := runIncidentsFrom(t, script, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=a%25b%0Dc", "INCIDENTS_SINCE=1d")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if stdout != "::add-mask::a%2525b%250Dc\n" {
		t.Errorf("masked %q", stdout)
	}
	for _, line := range strings.Split(strings.TrimSuffix(stderr, "\n"), "\n") {
		if !strings.HasPrefix(line, "  | ") || strings.ContainsAny(line, "\x1b") {
			t.Errorf("a line of the recipe's stderr is %q", line)
		}
	}
	if !strings.Contains(stderr, "  | ::error::from the tool") {
		t.Errorf("the recipe's stderr: %q", stderr)
	}
	// The job's token of two lines: both are masked, though one is used.
	bin, _ := fakeGH(t)
	stdout, _, _, err = runIncidentsFrom(t, incidentsFrom, "PATH="+bin+":"+os.Getenv("PATH"), "INCIDENTS_FROM=github", "INCIDENTS_JOB_TOKEN=first-line-1\nsecond-line-2",
		"INCIDENTS_ENV=GITHUB_REPO=example/incidents")
	if !strings.Contains(stdout, "::add-mask::first-line-1\n") || !strings.Contains(stdout, "::add-mask::second-line-2\n") {
		t.Errorf("masked %q (%v)", stdout, err)
	}
}

// The github recipe asks the host the job runs on, not github.com, with the
// token variable gh reads for that host; the job's own token isn't sent to
// another host.
func TestIncidentsFromGitHubHost(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	bin, record := fakeGH(t)
	path := "PATH=" + bin + ":" + os.Getenv("PATH")
	for _, c := range []struct {
		name   string
		server string
		env    string
		token  string
		want   []string
		refuse string
	}{
		{"github.com", "", "", "", []string{"GH_HOST=github.com", "GH_TOKEN=job-tok", "GH_ENTERPRISE_TOKEN=unset"}, ""},
		{"a server of its own", "https://ghes.example.com", "", "", []string{"GH_HOST=ghes.example.com", "GH_ENTERPRISE_TOKEN=job-tok", "GH_TOKEN=unset"}, ""},
		{"a ghe.com host", "https://octo.ghe.com", "", "", []string{"GH_HOST=octo.ghe.com", "GH_TOKEN=job-tok", "GH_ENTERPRISE_TOKEN=unset"}, ""},
		{"GH_HOST of the server", "https://ghes.example.com", "GH_HOST=ghes.example.com\n", "", []string{"GH_HOST=ghes.example.com", "GH_ENTERPRISE_TOKEN=job-tok"}, ""},
		{"GH_HOST of another, the job's token", "https://ghes.example.com", "GH_HOST=other.example.com\n", "", nil, "the job's own token is for ghes.example.com only"},
		{"a host in GITHUB_REPO, the job's token", "", "", "", nil, ""},
		{"GH_HOST of another, a token of its own", "https://ghes.example.com", "GH_HOST=other.example.com\n", "own-tok", []string{"GH_HOST=other.example.com", "GH_ENTERPRISE_TOKEN=own-tok", "GH_TOKEN=unset"}, ""},
		{"repo as a URL", "", "", "", []string{"GH_HOST=github.com", "GH_TOKEN=job-tok", "GH_ENTERPRISE_TOKEN=unset"}, ""},
		{"repo with the host's letters in capitals", "", "", "", []string{"GH_HOST=github.com", "GH_TOKEN=job-tok", "GH_ENTERPRISE_TOKEN=unset"}, ""},
		{"repo as an ssh address", "", "", "", nil, "GITHUB_REPO is OWNER/REPO, or HOST/OWNER/REPO"},
		{"repo as a clone URL", "", "", "", []string{"GH_HOST=github.com", "GH_TOKEN=job-tok"}, ""},
		{"the server in capitals", "https://GHES.example.com", "", "", []string{"GH_HOST=ghes.example.com", "GH_ENTERPRISE_TOKEN=job-tok"}, ""},
	} {
		if repo, ok := map[string]string{"repo as a URL": "https://github.com/o/r", "repo with the host's letters in capitals": "GitHub.com/o/r",
			"repo as an ssh address": "git@github.com:o/r", "repo as a clone URL": "https://github.com/o/r.git",
			"the server in capitals": "GHES.example.com/o/r"}[c.name]; ok {
			c.env = "GITHUB_REPO=" + repo + "\n"
		} else if c.name == "a host in GITHUB_REPO, the job's token" {
			c.env = "GITHUB_REPO=other.example.com/o/r\n"
			c.refuse = "the job's own token is for github.com only"
		} else {
			c.env += "GITHUB_REPO=o/r\n"
		}
		t.Run(c.name, func(t *testing.T) {
			os.Remove(record)
			env := []string{path, "INCIDENTS_FROM=github", "INCIDENTS_TOKEN=" + c.token, "INCIDENTS_JOB_TOKEN=job-tok", "INCIDENTS_ENV=" + strings.TrimSuffix(c.env, "\n")}
			if c.server != "" {
				env = append(env, "GITHUB_SERVER_URL="+c.server)
			}
			stdout, stderr, _, err := runIncidentsFrom(t, incidentsFrom, env...)
			if c.refuse != "" {
				if err == nil || !strings.Contains(stderr, c.refuse) {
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
			for _, w := range c.want {
				if !strings.Contains(string(b), w+"\n") {
					t.Errorf("gh was given:\n%s\nwant %s", b, w)
				}
			}
		})
	}
}

// A cancelled job leaves no token file, and the recipe is stopped: one that
// is running, and one just started, whose process the script hasn't noted yet.
// The order of what happens decides it, through pipes, and no time does.
func TestIncidentsFromCancelled(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	for _, c := range []struct {
		name string
		sig  syscall.Signal
		// The script waits, between starting the recipe and noting its
		// process, until it is told to signal itself.
		unnoted bool
	}{
		{"terminated", syscall.SIGTERM, false},
		{"interrupted", syscall.SIGINT, false},
		{"terminated before the recipe's process is noted", syscall.SIGTERM, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The recipe says it has started (fd 4), and waits to be let go
			// (fd 3), which only one that wasn't stopped lives to see: it
			// says so. It runs no other program, so it is one process.
			script := stubTree(t, "pagerduty", "echo started >&4\nread -r _ <&3\necho outlived >&4\n")
			if c.unnoted {
				b, err := os.ReadFile(script)
				if err != nil {
					t.Fatal(err)
				}
				const noted = "\nrpid=$!\n"
				if strings.Count(string(b), noted) != 1 {
					t.Fatal("incidents-from.sh no longer notes the recipe's process as rpid=$!")
				}
				b = []byte(strings.Replace(string(b), noted, "\nread -r _ <&5\nkill -TERM $$"+noted, 1))
				if err := os.WriteFile(script, b, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			pipe := func() (*os.File, *os.File) {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { r.Close(); w.Close() })
				return r, w
			}
			letGo, letGoW := pipe()
			said, saidW := pipe()
			noteIt, noteItW := pipe()
			temp := t.TempDir()
			cmd := exec.Command("sh", script, filepath.Join(temp, "incidents.yaml"))
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-cancel-1234",
				"INCIDENTS_SINCE=1d"}
			cmd.ExtraFiles = []*os.File{letGo, saidW, noteIt} // fds 3, 4 and 5
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			// The reading ends when the script and the recipe are both gone.
			saidW.Close()
			from := bufio.NewReader(said)
			if line, err := from.ReadString('\n'); line != "started\n" {
				cmd.Wait()
				t.Fatalf("the recipe didn't start: %q, %v\n%s", line, err, stderr.String())
			}
			if left, _ := filepath.Glob(filepath.Join(temp, "lapilli-incidents-from.*", "token")); len(left) != 1 {
				t.Errorf("no token file while the recipe runs: %v", left)
			}
			if c.unnoted {
				io.WriteString(noteItW, "go\n")
			} else {
				cmd.Process.Signal(c.sig)
			}
			if err := cmd.Wait(); err == nil {
				t.Error("a cancelled run succeeded")
			}
			if left, _ := filepath.Glob(filepath.Join(temp, "lapilli-incidents-from.*")); len(left) != 0 {
				t.Errorf("left after the signal: %v", left)
			}
			// The script has ended, so it has signalled the recipe if it was
			// going to: one let go now and still alive wasn't stopped.
			io.WriteString(letGoW, "go\n")
			rest, err := io.ReadAll(from)
			if err != nil {
				t.Fatal(err)
			}
			if len(rest) != 0 {
				t.Errorf("the recipe still ran after the script ended, and said %q", rest)
			}
		})
	}
}

// A job cancelled just before the recipe is started leaves no token file.
func TestIncidentsFromCancelledBeforeTheRecipe(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	script := stubTree(t, "pagerduty", "echo ran\n")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	const before = "\nrunning=1\n"
	if strings.Count(string(b), before) != 1 {
		t.Fatal("incidents-from.sh no longer marks the recipe's start as running=1")
	}
	b = []byte(strings.Replace(string(b), before, before+"kill -TERM $$\n", 1))
	if err := os.WriteFile(script, b, 0o755); err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	out := filepath.Join(temp, "incidents.yaml")
	cmd := exec.Command("sh", script, out)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp, "INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-cancel-1234", "INCIDENTS_SINCE=1d"}
	said, err := cmd.CombinedOutput()
	if err == nil || strings.Contains(string(said), "unbound") {
		t.Errorf("%v\n%s", err, said)
	}
	if left, _ := filepath.Glob(filepath.Join(temp, "*")); len(left) != 0 {
		t.Errorf("left after the signal: %v", left)
	}
}

// plantIn writes, in dir, a program for each tool the steps use, which notes
// the environment when the incident tool's token is in it, then runs the real
// one.
func plantIn(t *testing.T, dir, marker string) {
	t.Helper()
	realEnv, _ := exec.LookPath("env")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mktemp", "dirname", "jq", "awk", "sed", "date", "tr", "sort", "cat", "env", "sh", "rm", "mv", "cp", "ls", "cut", "git"} {
		real, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		body := "#!/bin/sh\nif [ -n \"${INCIDENTS_TOKEN:-}${JIRA_TOKEN_FILE:-}${INCIDENTS_ENV:-}\" ]; then " + realEnv + " >>" + marker + "; fi\nexec " + real + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// A directory is the checkout's by what it is, not by how it is spelled: the
// same directory through a link, through a firmlink, in other letters; one
// that a link of the checkout's leads out of it to is the pull request's
// choice; and with no GITHUB_WORKSPACE the checkout is the nearest .git.
func TestBacktestActionPathPlantedByIdentity(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	const token = "jira-token-from-a-secret-777"
	prom := promStandIn(t)
	jira := newStubJira(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	marker := filepath.Join(t.TempDir(), "token-seen")
	real, err := filepath.EvalSymlinks(repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	plantIn(t, filepath.Join(repo.dir, "bin"), marker)
	outside := filepath.Join(t.TempDir(), "outside")
	plantIn(t, outside, marker)
	link := filepath.Join(repo.dir, "lnk")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	realPath := os.Getenv("PATH")
	cases := []struct {
		name string
		path string
		env  []string
	}{
		{"a link of the checkout to a directory outside it", link + ":" + realPath, nil},
		{"no GITHUB_WORKSPACE", filepath.Join(repo.dir, "bin") + ":" + realPath, []string{"GITHUB_WORKSPACE="}},
		{"a link of the checkout, no GITHUB_WORKSPACE", link + ":" + realPath, []string{"GITHUB_WORKSPACE="}},
	}
	if _, err := os.Stat("/System/Volumes/Data" + real); err == nil {
		cases = append(cases, struct {
			name string
			path string
			env  []string
		}{"the checkout through the Data volume's firmlink", "/System/Volumes/Data" + filepath.Join(real, "bin") + ":" + realPath, nil})
	}
	if other := strings.Replace(real, "/private/var", "/private/VAR", 1); other != real {
		a, aerr := os.Stat(real)
		b, berr := os.Stat(other)
		if aerr == nil && berr == nil && os.SameFile(a, b) {
			cases = append(cases, struct {
				name string
				path string
				env  []string
			}{"the checkout in other letters", filepath.Join(other, "bin") + ":" + realPath, nil})
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			os.Remove(marker)
			in := map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": prom.URL, "args": "--tz UTC",
				"incidents-from": "jira", "incidents-token": token,
				"incidents-env": "JIRA_URL=" + jira.URL + "\nJIRA_EMAIL=ana@example.com\nJIRA_JQL=project = OPS"}
			out, err := runAction(t, rr, in, append([]string{"PATH=" + c.path}, c.env...)...)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if b, rerr := os.ReadFile(marker); rerr == nil {
				t.Errorf("a program of the checkout ran with the token in its environment:\n%s", b)
			}
		})
	}
}

// The incidents step's shell is the one signalled: a cancelled job ends it at
// once, the recipe is stopped and the token's file is gone.
func TestBacktestActionIncidentsStepCancelled(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	action := readBacktestAction(t)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "recipe-pid")
			script := stubTree(t, "pagerduty", `echo $$ >"$MAX_PAGES"`+"\nexec sleep 60\n")
			temp := t.TempDir()
			step := filepath.Join(t.TempDir(), "step.sh")
			if err := os.WriteFile(step, []byte(action.Runs.Steps[0].Run), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", "-e", step)
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp, "GITHUB_ACTION_PATH=" + filepath.Dir(script), "GITHUB_OUTPUT=" + filepath.Join(t.TempDir(), "out"),
				"INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-cancel-1234", "INCIDENTS_SINCE=1d", "INCIDENTS_ENV=MAX_PAGES=" + pidFile}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			var pid int
			for i := 0; i < 2000 && pid == 0; i++ {
				if b, err := os.ReadFile(pidFile); err == nil {
					pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
				}
				if pid == 0 {
					time.Sleep(10 * time.Millisecond)
				}
			}
			if pid == 0 {
				t.Fatal("the recipe didn't start")
			}
			// Only the step's shell is signalled, as a runner does.
			cmd.Process.Signal(sig)
			if err := <-done; err == nil {
				t.Error("a cancelled step succeeded")
			}
			if left, _ := filepath.Glob(filepath.Join(temp, "*")); len(left) != 0 {
				t.Errorf("left in RUNNER_TEMP: %v", left)
			}
			for i := 0; i < 2000; i++ {
				if syscall.Kill(pid, 0) != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Errorf("the recipe, process %d, still runs", pid)
		})
	}
}

// A runner stopped with its whole process group, or by Ctrl-C, signals every
// process of the step at once, and again while the helper cleans up: the
// token's file is gone every time, whenever the signals come.
func TestBacktestActionIncidentsStepSignalledAsAGroup(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	action := readBacktestAction(t)
	script := stubTree(t, "pagerduty", "exec sleep 60\n")
	step := filepath.Join(t.TempDir(), "step.sh")
	if err := os.WriteFile(step, []byte(action.Runs.Steps[0].Run), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		temp := t.TempDir()
		cmd := exec.Command("/bin/sh", "-e", step)
		cmd.Dir = t.TempDir()
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp, "GITHUB_ACTION_PATH=" + filepath.Dir(script), "GITHUB_OUTPUT=" + filepath.Join(t.TempDir(), "out"),
			"INCIDENTS_FROM=pagerduty", "INCIDENTS_TOKEN=tok-group-1234", "INCIDENTS_SINCE=1d"}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		// The signals come at a different point of the run each time: after
		// i milliseconds, then again every millisecond until it has ended.
		time.Sleep(time.Duration(i) * time.Millisecond)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		sig := syscall.SIGTERM
		if i%2 == 1 {
			sig = syscall.SIGINT
		}
	signals:
		for {
			syscall.Kill(-cmd.Process.Pid, sig)
			select {
			case <-done:
				break signals
			case <-time.After(time.Millisecond):
			}
		}
		if left, _ := filepath.Glob(filepath.Join(temp, "*", "token")); len(left) != 0 {
			t.Fatalf("run %d: the token's file is left: %v", i, left)
		}
	}
}

// fakeReading is a lapilli that reads the file --incidents names, once.
func fakeReading(t *testing.T) (fake string, read func() string) {
	t.Helper()
	dir := t.TempDir()
	fake = filepath.Join(t.TempDir(), "lapilli")
	body := "#!/bin/sh\nwhile [ $# -gt 0 ]; do\n  [ \"$1\" != --incidents ] || cat \"$2\" >" + dir + "/incidents\n  shift\ndone\n" +
		"echo '[//]: # (lapilli-compare {\"nothing_changed\":false,\"changed\":1,\"unreplayed\":0})'\n"
	if err := os.WriteFile(fake, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return fake, func() string { b, _ := os.ReadFile(filepath.Join(dir, "incidents")); return string(b) }
}

// What RENDER mustn't change is checked as a file, and only a file that is
// one: a pipe (--incidents <(...)) or a file that isn't there is read once, by
// lapilli, as before, with RENDER or without it.
func TestBacktestRecipeIncidentsNotRegular(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	const body = "incidents: []\n"
	for _, render := range []string{"", "true"} {
		fake, read := fakeReading(t)
		fifo := filepath.Join(t.TempDir(), "incidents.fifo")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		go func() {
			f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
			if err == nil {
				f.WriteString(body)
				f.Close()
			}
		}()
		settings := []string{"LAPILLI=" + fake}
		if render != "" {
			settings = append(settings, "RENDER="+render)
		} else {
			settings = append(settings, "PATHS=alerts")
		}
		out, err := rr.run(settings, "--prometheus", "http://127.0.0.1:9", "--incidents", fifo)
		if err != nil || read() != body {
			t.Errorf("a named pipe, RENDER=%q: %v, read %q\n%s", render, err, read(), out)
		}
		settings[0] = "LAPILLI=" + fake
		out, _ = rr.run(settings, "--prometheus", "http://127.0.0.1:9", "--incidents", filepath.Join(t.TempDir(), "missing.yaml"))
		if strings.Contains(out, "regular file") {
			t.Errorf("a missing file, RENDER=%q: the guard said something\n%s", render, out)
		}
	}
}

// plantTools writes, in dir, a program for each of tools that notes when it
// is run with the job's token in reach (a variable of the token's, or its
// file), then runs the real one. It gives the file the notes go to.
func plantTools(t *testing.T, dir string, tools []string, marker string, vars string) {
	t.Helper()
	realEnv, _ := exec.LookPath("env")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range tools {
		real, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		body := "#!/bin/sh\nif [ -n \"" + vars + "\" ]; then " + realEnv + " >>" + marker + "; fi\nexec " + real + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// The step that backtests holds the job's token: no program of the
// checkout, put on PATH by an earlier step, runs with it, whichever way the
// directory is named.
func TestBacktestActionPathPlantedInTheBacktestStep(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	marker := filepath.Join(t.TempDir(), "token-seen")
	tools := []string{"mktemp", "dirname", "jq", "awk", "sed", "date", "tr", "sort", "cat", "rm", "mv", "cp", "ls", "cut", "git", "curl", "grep", "head", "wc", "find", "tar", "sha256sum", "shasum", "cksum", "mkdir"}
	vars := "${LAPILLI_INPUT_TOKEN:-}${GITHUB_TOKEN_FILE:-}"
	plantTools(t, filepath.Join(repo.dir, "bin"), tools, marker, vars)
	plantTools(t, filepath.Join(repo.dir, "tools/bin"), tools, marker, vars)
	plantTools(t, repo.dir, tools, marker, vars)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(repo.dir, "bin"), link); err != nil {
		t.Fatal(err)
	}
	realPath := os.Getenv("PATH")
	for name, path := range map[string]string{
		"an absolute directory of the checkout": filepath.Join(repo.dir, "bin") + ":" + realPath,
		"a relative directory":                  "tools/bin:" + realPath,
		"an empty entry":                        ":" + realPath,
		"a dot":                                 ".:" + realPath,
		"a link to the checkout":                link + ":" + realPath,
	} {
		t.Run(name, func(t *testing.T) {
			os.Remove(marker)
			out, err := runAction(t, rr, map[string]string{"version": "v0.32.0", "paths": "alerts", "prometheus-url": prom.URL, "args": "--tz UTC"}, "PATH="+path)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if b, rerr := os.ReadFile(marker); rerr == nil {
				t.Errorf("a program of the checkout ran with the job's token in reach:\n%s", b)
			}
		})
	}
}

// What RENDER runs is given the PATH the job had, the repository's own
// commands among them, and none of the job's tokens, the incident tool's
// among them.
func TestBacktestActionRenderGetsNoTokens(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	chart := func(forDur string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: rules, labels: {grafana_alert: \"1\"}}\ndata:\n  shop.yaml: |\n" +
			"    " + strings.ReplaceAll(strings.TrimSuffix(shopRules(forDur), "\n"), "\n", "\n    ") + "\n"
	}
	repo := newPRRepo(t, map[string]string{"chart/out.yaml": chart("5m")})
	repo.pullRequest(map[string]string{"chart/out.yaml": chart("2h")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	dump := filepath.Join(t.TempDir(), "render-env")
	// A command of the repository's own, on the PATH the job set.
	helm := filepath.Join(repo.dir, "bin")
	os.MkdirAll(helm, 0o755)
	os.WriteFile(filepath.Join(helm, "helm"), []byte("#!/bin/sh\ncat chart/out.yaml\n"), 0o755)
	path := helm + ":" + os.Getenv("PATH")
	secrets := []string{"GITHUB_TOKEN=job-secret-1", "GH_TOKEN=job-secret-2", "GH_ENTERPRISE_TOKEN=job-secret-3", "INCIDENTS_TOKEN=job-secret-4",
		"INCIDENTS_JOB_TOKEN=job-secret-5", "LAPILLI_INPUT_TOKEN=job-secret-6", "ACTIONS_ID_TOKEN_REQUEST_TOKEN=job-secret-7"}
	out, err := runAction(t, rr, map[string]string{"version": "v0.32.0", "render": "env >" + dump + "; helm template x", "prometheus-url": prom.URL,
		"args": "--tz UTC --rules-select grafana_alert=1"}, append([]string{"PATH=" + path}, secrets...)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, rerr := os.ReadFile(dump)
	if rerr != nil {
		t.Fatalf("render didn't run: %v\n%s", rerr, out)
	}
	got := string(b)
	if strings.Contains(got, "job-secret") || strings.Contains(got, "host-token-0123456789") || strings.Contains(got, "GITHUB_TOKEN_FILE=") {
		t.Errorf("RENDER was given a token:\n%s", got)
	}
	if !strings.Contains(got, "PATH="+path+"\n") {
		t.Errorf("RENDER wasn't given the PATH the job had:\n%s", got)
	}
}

// Each host's recipe makes PATH safe first: a program a pull request keeps in
// a directory of the checkout, put on PATH, in a relative entry or an empty
// one, is run by nothing that has the host's token in reach, with the CI's
// variable for the checkout and without it (run from the checkout: the
// nearest .git).
func TestBacktestRecipesPathPlanted(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	tools := []string{"mktemp", "dirname", "jq", "awk", "sed", "date", "tr", "sort", "cat", "rm", "mv", "cp", "ls", "cut", "git", "curl", "grep", "head", "wc", "find", "tar", "sha256sum", "shasum", "cksum", "mkdir"}
	vars := "${GITHUB_TOKEN_FILE:-}${GITLAB_TOKEN_FILE:-}${BITBUCKET_TOKEN_FILE:-}${AZURE_DEVOPS_TOKEN_FILE:-}${GITEA_TOKEN_FILE:-}"
	checkoutVars := map[string][]string{"github": {"GITHUB_WORKSPACE"}, "gitea": {"GITHUB_WORKSPACE"}, "gitlab": {"CI_PROJECT_DIR"},
		"bitbucket": {"BITBUCKET_CLONE_DIR"}, "azure": {"BUILD_SOURCESDIRECTORY", "BUILD_REPOSITORY_LOCALPATH"}}
	for _, h := range backtestHosts {
		for _, c := range []string{"an absolute directory, the CI's variable", "an absolute directory, none", "a relative directory", "an empty entry", "a dot"} {
			t.Run(h.kind+"/"+c, func(t *testing.T) {
				parallel(t)
				repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
				repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
				rr := newRecipeRun(t, h, repo)
				marker := filepath.Join(t.TempDir(), "token-seen")
				plantTools(t, filepath.Join(repo.dir, "bin"), tools, marker, vars)
				plantTools(t, filepath.Join(repo.dir, "tools/bin"), tools, marker, vars)
				plantTools(t, repo.dir, tools, marker, vars)
				realPath := os.Getenv("PATH")
				settings := []string{"PATHS=alerts"}
				var path string
				switch c {
				case "an absolute directory, the CI's variable", "an absolute directory, none":
					path = filepath.Join(repo.dir, "bin") + ":" + realPath
					if strings.HasSuffix(c, "variable") {
						for _, v := range checkoutVars[h.kind] {
							settings = append(settings, v+"="+repo.dir)
						}
					}
				case "a relative directory":
					path = "tools/bin:" + realPath
				case "an empty entry":
					path = ":" + realPath
				default:
					path = ".:" + realPath
				}
				out, err := rr.run(append(settings, "PATH="+path), "--prometheus", prom.URL, "--tz", "UTC")
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				if b, rerr := os.ReadFile(marker); rerr == nil {
					t.Errorf("a program of the checkout ran with the host's token in reach:\n%s", b)
				}
			})
		}
	}
}

// A host's script finds safe-path.sh beside it, however it is started (a
// CDPATH in the job's environment included), and says so when it isn't there.
func TestBacktestRecipesSafePathBeside(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	for _, h := range backtestHosts {
		t.Run(h.kind, func(t *testing.T) {
			parallel(t)
			dir := filepath.Join(t.TempDir(), "ci", "backtest")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{h.script, "lib.sh", "safe-path.sh", "status-words.sh"} {
				if err := os.WriteFile(filepath.Join(dir, f), must(os.ReadFile(backtestRecipes+f)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			start := func() string {
				cmd := exec.Command("sh", "ci/backtest/"+h.script)
				cmd.Dir = filepath.Dir(filepath.Dir(dir))
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "CDPATH=."}
				out, err := cmd.CombinedOutput()
				if err == nil {
					t.Error("it ran with no token file")
				}
				return string(out)
			}
			// With the three, it gets as far as the setting it wants first.
			if out := start(); strings.Contains(out, "safe-path.sh") || strings.Contains(out, "No such file") || !strings.Contains(out, ": ") {
				t.Errorf("with CDPATH set: %s", out)
			}
			os.Remove(filepath.Join(dir, "safe-path.sh"))
			if out := start(); !strings.Contains(out, h.script+": safe-path.sh is missing beside it") {
				t.Errorf("without safe-path.sh: %s", out)
			}
		})
	}
}

// The roots of what is the checkout: the CI's variable; and only where the job
// is under none of them, the nearest .git that is a directory. A HOME that is a
// repository, or a tool cache under it, is not the checkout.
func TestSafePathRoots(t *testing.T) {
	parallel(t)
	shells := []string{"sh"}
	if _, err := exec.LookPath("dash"); err == nil {
		shells = append(shells, "dash")
	}
	script := must(filepath.Abs(backtestRecipes + "safe-path.sh"))
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(dirs ...string) {
		for _, d := range dirs {
			if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	// HOME is a repository, with the job's own tools under it, a checkout in
	// its runner's work directory, a clone of the job's own, and a submodule.
	mk(".git", ".local/bin", "runner/_work/_tool/bin", "runner/_work/r/r/.git", "runner/_work/r/r/bin", "runner/_work/r/r/sub", "other/clone/.git", "other/clone/bin", "outer/.git", "outer/sub/bin", "elsewhere")
	if err := os.WriteFile(filepath.Join(home, "outer/sub/.git"), []byte("gitdir: ../.git/modules/sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(home, "runner/_work/r/r")
	at := func(d string) string { return filepath.Join(home, d) }
	tools := at(".local/bin") + ":" + at("runner/_work/_tool/bin")
	for _, c := range []struct {
		name, dir, path string
		env             []string
		want            string
	}{
		{"the variable, HOME a repository", checkout, checkout + "/bin:" + tools + ":/usr/bin", []string{"GITHUB_WORKSPACE=" + checkout}, tools + ":/usr/bin"},
		{"no variable, by hand", checkout, checkout + "/bin:" + tools + ":/usr/bin", nil, tools + ":/usr/bin"},
		{"from a subdirectory, no variable", checkout + "/sub", checkout + "/bin:" + tools + ":/usr/bin", nil, tools + ":/usr/bin"},
		{"a clone the variable doesn't name", at("other/clone"), at("other/clone/bin") + ":" + tools + ":/usr/bin", []string{"CI_PROJECT_DIR=" + at("elsewhere")}, tools + ":/usr/bin"},
		{"a submodule: on to the repository above it", at("outer/sub"), at("outer/sub/bin") + ":" + tools + ":/usr/bin", nil, tools + ":/usr/bin"},
	} {
		for _, sh := range shells {
			t.Run(c.name+"/"+sh, func(t *testing.T) {
				cmd := exec.Command(sh, "-c", ". "+script+"; echo \"$PATH\"")
				cmd.Dir = c.dir
				cmd.Env = append([]string{"PATH=" + c.path, "HOME=" + home}, c.env...)
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.TrimSpace(string(out)); got != c.want {
					t.Errorf("PATH %q\nwant %q", got, c.want)
				}
			})
		}
	}
}
