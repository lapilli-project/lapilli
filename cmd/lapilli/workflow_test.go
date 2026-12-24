package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

type ciWorkflow struct {
	Concurrency struct {
		Group            string `yaml:"group"`
		CancelInProgress string `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]struct {
		Name     string            `yaml:"name"`
		If       string            `yaml:"if"`
		Needs    yaml.Node         `yaml:"needs"`
		Outputs  map[string]string `yaml:"outputs"`
		Strategy struct {
			Matrix struct {
				Part []string `yaml:"part"`
			} `yaml:"matrix"`
		} `yaml:"strategy"`
		Steps   []ciStep          `yaml:"steps"`
		Timeout int               `yaml:"timeout-minutes"`
		Env     map[string]string `yaml:"env"`
	} `yaml:"jobs"`
}

type ciStep struct {
	If  string            `yaml:"if"`
	Run string            `yaml:"run"`
	Env map[string]string `yaml:"env"`
}

func readCI(t *testing.T) ciWorkflow {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var w ciWorkflow
	if err := yaml.Unmarshal(b, &w); err != nil {
		t.Fatal(err)
	}
	return w
}

// reached runs test/e2e/reached.sh over the paths changed, and gives the
// jobs it says they reach, and every job it names.
func reached(t *testing.T, changed ...string) (reach, all []string) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join("..", "..", "test", "e2e", "reached.sh"))
	cmd.Stdin = strings.NewReader(strings.Join(changed, "\n"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("reached.sh: %v\n%s", err, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		id, v, ok := strings.Cut(line, "=")
		if !ok || (v != "true" && v != "false") {
			t.Fatalf("reached.sh says %q", line)
		}
		all = append(all, id)
		if v == "true" {
			reach = append(reach, id)
		}
	}
	return reach, all
}

// On main, on the schedule and when asked, every job of CI runs, but the
// fuzzing (fuzz weekly and when asked, fuzz-changes on a pull request); on a
// pull request, an end-to-end job, and replaydiff, runs when the changes
// reach it (test/e2e/reached.sh), and the run is cancelled by the pull request's
// next push, no other run by anything. The checks the branch ruleset
// requires run on every pull request, by their names.
func TestWorkflowMainRunsEverything(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	w := readCI(t)
	if got := w.Concurrency.CancelInProgress; got != "${{ github.event_name == 'pull_request' }}" {
		t.Errorf("cancel-in-progress: %q, want a pull request's alone", got)
	}
	if g := w.Concurrency.Group; !strings.Contains(g, "github.event.pull_request.number") || !strings.Contains(g, "github.run_id") {
		t.Errorf("concurrency group %q: a pull request's by its number, any other run's its own", g)
	}

	for id, name := range map[string]string{"vulnerabilities": "govulncheck", "staticcheck": "staticcheck"} {
		j, ok := w.Jobs[id]
		if !ok || j.Name != name || j.If != "" || j.Needs.Kind != 0 {
			t.Errorf("required check %s: named %q, if %q, needs %v; want %q, run on every pull request", id, j.Name, j.If, j.Needs.Value, name)
		}
	}
	// Those in parts, and the required check of all a job's parts, which runs
	// whatever became of them, as a job skipped passes.
	for id, name := range map[string]string{"test": "test on ubuntu-latest", "test-macos": "test on macos-latest", "latest-go": "test on the latest Go"} {
		if j := w.Jobs[id]; !reflect.DeepEqual(j.Strategy.Matrix.Part, []string{"serve", "the rest"}) || j.If != "" || j.Needs.Kind != 0 {
			t.Errorf("%s: parts %v, if %q, needs %v", id, j.Strategy.Matrix.Part, j.If, j.Needs.Value)
		}
		if j := w.Jobs[id+"-all"]; j.Name != name || j.If != "${{ always() }}" || j.Needs.Value != id ||
			len(j.Steps) != 1 || j.Steps[0].Run != `test "$RESULT" = success` || j.Steps[0].Env["RESULT"] != "${{ needs."+id+".result }}" {
			t.Errorf("the required check of %s's parts: %+v", id, j)
		}
		// A step whose condition names no part is skipped in both, and passes.
		once := []string{"go vet ./..."}
		if id == "test" {
			once = append(once, "go mod tidy -diff", `test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; }`)
		}
		tests := 0
		for _, s := range w.Jobs[id].Steps {
			switch {
			case strings.HasPrefix(s.Run, `test/parts.sh "$PART" `):
				tests++
				if s.If != "" || s.Env["PART"] != "${{ matrix.part }}" {
					t.Errorf("%s's tests run if %q, of the part %q", id, s.If, s.Env["PART"])
				}
			case slices.Contains(once, s.Run):
				once = slices.DeleteFunc(once, func(run string) bool { return run == s.Run })
				if s.If != "matrix.part == 'the rest'" {
					t.Errorf("%s runs %q if %q", id, s.Run, s.If)
				}
			case s.If != "":
				t.Errorf("%s runs a step only if %q", id, s.If)
			}
		}
		if tests != 1 || len(once) > 0 {
			t.Errorf("%s runs its tests in %d steps, and never runs %q", id, tests, once)
		}
	}

	_, all := reached(t)
	slices.Sort(all)
	var e2e, filtered []string
	for id, j := range w.Jobs {
		if id == "replaydiff" || slices.ContainsFunc(j.Steps, func(s ciStep) bool { return strings.HasPrefix(s.Run, "test/e2e/") }) {
			e2e = append(e2e, id)
		}
		switch {
		case j.If == "":
		case id == "test-all", id == "test-macos-all", id == "latest-go-all": // checked above
		case id == "fuzz" && j.If == "github.event_name == 'schedule' || github.event_name == 'workflow_dispatch'":
		// A pull request's short fuzzing of what it changes: fuzz, on the
		// schedule and when asked, runs every fuzz test longer.
		case id == "fuzz-changes" && j.If == "github.event_name == 'pull_request'":
		case j.If == "${{ !cancelled() && (github.event_name != 'pull_request' || needs.changes.outputs."+id+" == 'true') }}":
			filtered = append(filtered, id)
			if j.Needs.Value != "changes" {
				t.Errorf("%s needs %q, not changes", id, j.Needs.Value)
			}
			if got := w.Jobs["changes"].Outputs[id]; got != "${{ steps.reached.outputs."+id+" }}" {
				t.Errorf("changes' output %s: %q", id, got)
			}
		default:
			t.Errorf("%s runs only %q: on main, every job runs", id, j.If)
		}
	}
	slices.Sort(e2e)
	slices.Sort(filtered)
	if !reflect.DeepEqual(e2e, all) || !reflect.DeepEqual(filtered, all) {
		t.Errorf("the end-to-end jobs %v, those a pull request runs when reached %v, and reached.sh's %v", e2e, filtered, all)
	}
}

// What a pull request's changes reach: lapilli itself every end-to-end
// job but e2e-compat, which only what reads the history and replays it
// reaches, and e2e-kubernetes, which those and what sets the replay beside
// what really fired reach, a script and what it alone reads its job, the docs and Go's
// tests none, and a path reached.sh doesn't name every job.
func TestWorkflowReached(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	_, all := reached(t)
	slices.Sort(all)
	lapilli := slices.DeleteFunc(slices.Clone(all), func(j string) bool {
		return j == "e2e-compat" || j == "e2e-kubernetes" || j == "e2e-rollouts" || j == "e2e-routing" || j == "replaydiff"
	})
	// Every end-to-end job, without replaydiff.
	e2es := slices.DeleteFunc(slices.Clone(all), func(j string) bool { return j == "replaydiff" })
	checks := slices.DeleteFunc(slices.Clone(e2es), func(j string) bool { return j == "e2e-compat" })
	fires := slices.DeleteFunc(slices.Clone(all), func(j string) bool { return j == "e2e-compat" })
	replays := slices.DeleteFunc(slices.Clone(all), func(j string) bool { return j == "e2e-rollouts" })
	reads := append(slices.Clone(lapilli), "e2e-rollouts")
	slices.Sort(reads)
	routes := append(slices.Clone(lapilli), "e2e-routing")
	slices.Sort(routes)
	// What replaydiff builds besides what replays: the verdict, the
	// notifications' routing and contents, and the packages they use.
	checksDiff := append(slices.Clone(checks), "replaydiff")
	slices.Sort(checksDiff)
	routesDiff := append(slices.Clone(routes), "replaydiff")
	slices.Sort(routesDiff)
	lapilliDiff := append(slices.Clone(lapilli), "replaydiff")
	slices.Sort(lapilliDiff)
	// What serve's pages alone are drawn with: the jobs that read a page, and
	// those that approve a proposal by its form.
	pages := []string{"e2e", "e2e-serve-lb", "e2e-service", "e2e-signin"}
	proposals := []string{"e2e", "e2e-changes", "e2e-elasticsearch", "e2e-gerrit", "e2e-loki", "e2e-rendered", "e2e-serve-lb", "e2e-service", "e2e-signin"}
	chart := []string{"e2e", "e2e-dashboard", "e2e-rendered", "e2e-replicas", "e2e-serve-lb", "e2e-service"}
	for _, c := range []struct {
		changed []string
		want    []string
	}{
		{nil, nil},
		{[]string{"docs/serve.md", "CHANGELOG.md", "site/index.html", "assets/og.png", "charts/lapilli/README.md", "recipes/backtest/README.md"}, nil},
		{[]string{".github/workflows/release.yml", ".github/workflows/upstream.yml", "internal/serve/web_test.go", "internal/serve/testdata/notify/a.json", "recipes/trackers/jira.sh", "test/shard.sh"}, nil},
		{[]string{"recipes/backtest/marketplace/main.go", "recipes/backtest/marketplace/publish.sh"}, nil},
		{[]string{"internal/replay/replay_test.go", "internal/source/testdata/a.json"}, nil},
		{[]string{"internal/serve/web.go"}, lapilli},
		{[]string{"internal/serve/templates/rules.html", "internal/serve/static/lapilli.css", "internal/serve/i18n/ko.json", "internal/serve/icons/bell-ring.svg"}, pages},
		{[]string{"internal/serve/templates/proposals.html"}, proposals},
		{[]string{"internal/serve/templates/layout.html"}, proposals},
		{[]string{"internal/serve/templates/flow.html"}, proposals},
		{[]string{"internal/serve/static/lapilli.css", "internal/serve/board.go"}, lapilli},
		{[]string{"test/parts.sh"}, nil},
		{[]string{"cmd/lapilli/verdict.go", "cmd/lapilli/check.go"}, checks},
		{[]string{"cmd/lapilli/verdict.go", "cmd/lapilli/check.go", "internal/verdict/check.go"}, checksDiff},
		{[]string{"internal/firing/firing.go"}, fires},
		{[]string{"cmd/lapilli/serve.go"}, lapilli},
		{[]string{"internal/replay/replay.go", "internal/rules/rules.go"}, replays},
		{[]string{"internal/prom/prom.go", "internal/source/source.go"}, all},
		{[]string{"internal/source/source.go"}, e2es},
		{[]string{"test/replaydiff/generate.go", "test/replaydiff/replay_test.go", "test/replaydiff/rules/made-up.yml", "test/replaydiff/go.mod", "test/rulesets/sources.txt"}, []string{"replaydiff"}},
		{[]string{"test/replaydiff/README.md", "test/rulesets/README.md"}, nil},
		{[]string{"internal/response/rollouts.go", "cmd/lapilli/responses.go"}, reads},
		{[]string{"test/e2e/rollouts.sh"}, []string{"e2e-rollouts"}},
		{[]string{"cmd/lapilli/notifications.go"}, routes},
		{[]string{"internal/routing/run.go", "internal/content/routing.go", "cmd/lapilli/notifications.go"}, routesDiff},
		{[]string{"internal/incident/incident.go", "internal/graph/graph.go", "internal/sse/sse.go", "internal/egress/egress.go"}, lapilliDiff},
		{[]string{"internal/routing/run_test.go", "internal/content/testdata/a.yml"}, nil},
		{[]string{"test/e2e/routing.sh", "test/e2e/routing/keeper/main.go", "test/e2e/routing/compare/main.go"}, []string{"e2e-routing"}},
		{[]string{"test/e2e/compat.sh"}, []string{"e2e-compat"}},
		{[]string{"test/e2e/kubernetes-rules.sh"}, []string{"e2e-kubernetes"}},
		{[]string{"test/e2e/measure.sh", "test/e2e/measure-feed/main.go"}, nil},
		{[]string{"test/e2e/missed.sh"}, []string{"e2e-compat", "e2e-elasticsearch", "e2e-kubernetes", "e2e-loki"}},
		{[]string{"go.sum"}, all},
		{[]string{".github/workflows/ci.yml"}, all},
		{[]string{"test/e2e/reached.sh"}, all},
		{[]string{"tools/new.sh"}, all},
		{[]string{"test/e2e/lib.sh"}, all},
		{[]string{"charts/lapilli/values.yaml"}, chart},
		{[]string{"charts/lapilli/files/alerts.yaml"}, append(slices.Clone(chart), "replaydiff")},
		{[]string{"Dockerfile"}, []string{"e2e", "e2e-replicas", "e2e-serve-lb", "e2e-service"}},
		{[]string{"test/e2e/images.sh"}, []string{"e2e", "e2e-service"}},
		{[]string{"test/e2e/signin-lib.sh"}, []string{"e2e-serve-lb", "e2e-service", "e2e-signin"}},
		{[]string{"test/a11y/package-lock.json"}, []string{"e2e-service"}},
		{[]string{"recipes/backtest/gitea.sh", "test/e2e/loki.sh"}, []string{"e2e-backtest", "e2e-backtest-jenkins", "e2e-loki"}},
		{[]string{"test/e2e/backtest-lib.sh"}, []string{"e2e-backtest", "e2e-backtest-jenkins"}},
		{[]string{"test/e2e/backtest.sh"}, []string{"e2e-backtest"}},
		{[]string{"test/e2e/backtest-jenkins.sh", "test/e2e/jenkins/plugins.txt"}, []string{"e2e-backtest-jenkins"}},
		{[]string{"test/e2e/elasticsearch.sh"}, []string{"e2e-elasticsearch"}},
		{[]string{"recipes/backtest/lib.sh"}, []string{"e2e-backtest", "e2e-backtest-jenkins", "e2e-gerrit"}},
		{[]string{"recipes/backtest/gerrit.sh"}, []string{"e2e-gerrit"}},
		{[]string{"test/e2e/gerrit.sh"}, []string{"e2e-gerrit"}},
		{[]string{"recipes/versions/git.sh"}, []string{"e2e-rendered"}},
		{[]string{"recipes/changes/lib.sh"}, []string{"e2e-changes", "e2e-gerrit", "e2e-rendered"}},
		{[]string{"recipes/changes/gitea.sh"}, []string{"e2e-changes", "e2e-rendered"}},
		{[]string{"recipes/changes/gerrit.sh"}, []string{"e2e-gerrit"}},
	} {
		got, _ := reached(t, c.changed...)
		slices.Sort(got)
		if !reflect.DeepEqual(got, c.want) && (len(got) > 0 || len(c.want) > 0) {
			t.Errorf("%v reaches %v, want %v", c.changed, got, c.want)
		}
	}
}

// templatesOf gives the files of serve's templates that define those named,
// and every one they call.
func templatesOf(t *testing.T, names ...string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "serve", "templates", "*.html"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	action := regexp.MustCompile(`\{\{-?\s*(define|template)\s+"([^"]+)"`)
	in, calls := map[string]string{}, map[string][]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		def := ""
		for _, m := range action.FindAllStringSubmatch(string(b), -1) {
			if m[1] == "define" {
				def = m[2]
				in[def] = filepath.Base(f)
			} else {
				calls[def] = append(calls[def], m[2])
			}
		}
	}
	var drawn []string
	seen := map[string]bool{}
	for len(names) > 0 {
		name := names[0]
		names = names[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		if in[name] == "" {
			t.Fatalf("no template %q", name)
		}
		drawn = append(drawn, in[name])
		names = append(names, calls[name]...)
	}
	slices.Sort(drawn)
	return slices.Compact(drawn)
}

// Each script that approves a proposal by the form on its page runs on a
// pull request that changes a template that page, or the new rule's form,
// is drawn with.
func TestWorkflowPagesRead(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	drawn := templatesOf(t, "proposal", "newrule")
	if !slices.Contains(drawn, "proposals.html") || !slices.Contains(drawn, "layout.html") {
		t.Fatalf("a proposal's page is drawn with %v", drawn)
	}
	scripts, err := filepath.Glob(filepath.Join("..", "..", "test", "e2e", "*.sh"))
	if err != nil || len(scripts) < 15 {
		t.Fatalf("%d scripts: %v", len(scripts), err)
	}
	form := regexp.MustCompile(`action=\\"/proposals/`)
	n := 0
	for _, f := range scripts {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !form.Match(b) {
			continue
		}
		n++
		id := "e2e-" + strings.TrimSuffix(filepath.Base(f), ".sh")
		for _, page := range drawn {
			if got, _ := reached(t, "internal/serve/templates/"+page); !slices.Contains(got, id) {
				t.Errorf("%s reads a proposal's form, and a change to %s doesn't reach %s", f, page, id)
			}
		}
	}
	if n == 0 {
		t.Error("no script reads a proposal's form")
	}
}

// The replaydiff job runs promtool of the Prometheus release whose library
// test/replaydiff requires, 3.X.Y as v0.3XX.Y, and has longer than its
// test steps may take.
func TestWorkflowReplaydiff(t *testing.T) {
	parallel(t)
	j, ok := readCI(t).Jobs["replaydiff"]
	if !ok {
		t.Fatal("no replaydiff job")
	}
	mod, err := os.ReadFile(filepath.Join("..", "..", "test", "replaydiff", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s*(?:require )?github\.com/prometheus/prometheus v0\.3(\d\d)\.(\d+)$`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("test/replaydiff/go.mod: no release of github.com/prometheus/prometheus required")
	}
	minor, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := j.Env["PROMETHEUS_VERSION"], fmt.Sprintf("3.%d.%s", minor, m[2]); got != want {
		t.Errorf("ci.yml runs promtool %s, test/replaydiff requires the library of %s", got, want)
	}
	var steps time.Duration
	for _, s := range j.Steps {
		if m := regexp.MustCompile(`go test .*-timeout (\S+)`).FindStringSubmatch(s.Run); m != nil {
			d, err := time.ParseDuration(m[1])
			if err != nil {
				t.Fatal(err)
			}
			steps += d
		}
	}
	if steps == 0 || time.Duration(j.Timeout)*time.Minute <= steps {
		t.Errorf("the job times out after %dm, its test steps after %s", j.Timeout, steps)
	}
	if strings.Contains(j.Env["GOFLAGS"], "-mod=mod") {
		t.Error("-mod=mod would change go.mod without saying so")
	}
}
