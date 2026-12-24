package main

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A recipe that reads a variable under its old name has the same block in
// it (renamed OLD NEW, between markers), as the render environment is one:
// each recipe is copied and run by itself, so each holds it.
var renamedBlockScripts = []string{"../../recipes/backtest/lib.sh", "../../recipes/changes/lib.sh"}

func renamedBlock(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, from, ok := strings.Cut(string(b), "# >>> the renamed variables")
	block, _, ok2 := strings.Cut(from, "# <<< the renamed variables")
	if !ok || !ok2 {
		t.Fatalf("%s: no renamed variables block", path)
	}
	return block
}

func TestRecipesShareTheRenamedVariables(t *testing.T) {
	var blocks []string
	for _, p := range renamedBlockScripts {
		blocks = append(blocks, renamedBlock(t, p))
	}
	for _, b := range blocks[1:] {
		if b != blocks[0] {
			t.Errorf("they differ:\n%s\n---\n%s", blocks[0], b)
		}
	}
	// No other recipe has a block of its own, unless it is held here too.
	err := filepath.WalkDir("../../recipes", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".sh") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "# >>> the renamed variables") {
			held := false
			for _, p := range renamedBlockScripts {
				held = held || p == path
			}
			if !held {
				t.Errorf("%s has the renamed variables block and no test holds it equal: add it to renamedBlockScripts", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// renamed OLD NEW, on its own, under sh and dash (RECIPE_SH): case by case.
func TestRenamedVariablesBlock(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "run.sh")
	pwned := filepath.Join(dir, "pwned")
	body := "set -eu\nrecipe=test.sh\n" + renamedBlock(t, renamedBlockScripts[0]) +
		"renamed OLD_NAME NEW_NAME\n" +
		"printf '%s' \"${NEW_NAME-unset}\" >\"$OUT\"\n" +
		"printf '%s' \"${OLD_NAME-unset}\" >\"$OUT.old\"\n" +
		"[ -z \"${renamed_old+x}${renamed_new+x}\" ]\n"
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	hostile := "a b\n$(touch " + pwned + ") `touch " + pwned + "` * ; 'q' \"d\" \\n"
	for _, c := range []struct {
		name    string
		env     []string
		fails   bool
		said    string
		wantNew string
		wantOld string
	}{
		{"the old alone", []string{"OLD_NAME=v"}, false, "test.sh: OLD_NAME is NEW_NAME now; OLD_NAME will go in a major release\n", "v", "unset"},
		{"the new alone", []string{"NEW_NAME=v"}, false, "", "v", "unset"},
		{"neither", nil, false, "", "unset", "unset"},
		{"both alike", []string{"OLD_NAME=v", "NEW_NAME=v"}, false, "test.sh: OLD_NAME is NEW_NAME now; OLD_NAME will go in a major release\n", "v", "unset"},
		{"both differing", []string{"OLD_NAME=secret-old", "NEW_NAME=secret-new"}, true,
			"test.sh: OLD_NAME and NEW_NAME are both given, and differ: OLD_NAME is NEW_NAME now; keep NEW_NAME\n", "", ""},
		{"an empty old", []string{"OLD_NAME="}, false, "", "unset", "unset"},
		{"an empty old beside the new", []string{"OLD_NAME=", "NEW_NAME=v"}, false, "", "v", "unset"},
		{"an empty new beside the old", []string{"OLD_NAME=v", "NEW_NAME="}, false, "test.sh: OLD_NAME is NEW_NAME now; OLD_NAME will go in a major release\n", "v", "unset"},
		{"a value a shell would act on", []string{"OLD_NAME=" + hostile}, false, "test.sh: OLD_NAME is NEW_NAME now; OLD_NAME will go in a major release\n", hostile, "unset"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			out := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "-"))
			cmd := exec.Command(cmp.Or(os.Getenv("RECIPE_SH"), "sh"), script)
			cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "OUT=" + out}, c.env...)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			err := cmd.Run()
			if (err != nil) != c.fails || stderr.String() != c.said {
				t.Errorf("%v, said %q, want failure %v and %q", err, stderr.String(), c.fails, c.said)
			}
			if c.fails {
				if strings.Contains(stderr.String(), "secret-") {
					t.Errorf("a value is in the output: %q", stderr.String())
				}
				return
			}
			gotNew, _ := os.ReadFile(out)
			gotOld, _ := os.ReadFile(out + ".old")
			if string(gotNew) != c.wantNew || string(gotOld) != c.wantOld {
				t.Errorf("NEW_NAME %q and OLD_NAME %q, want %q and %q", gotNew, gotOld, c.wantNew, c.wantOld)
			}
			if _, err := os.Stat(pwned); err == nil {
				t.Error("a value was run")
			}
		})
	}
}

// Each line of the list of recipe variables with an old name has a row
// here, so that a later rename brings its own: the old name through the
// recipe that reads it.
func TestRenamedVariablesTaken(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	rows := map[string]func(t *testing.T){
		"recipes/backtest/lib.sh EXPECT_REQUIRED FAIL_NO_EXPECTATION": renamedExpectRequired,
		"recipes/changes/lib.sh EXPECT_FILE EXPECT":                   renamedExpectFile,
	}
	b, err := os.ReadFile("testdata/names/recipe-variables.txt")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if len(strings.Fields(line)) != 3 {
			continue
		}
		seen[line] = true
		row, ok := rows[line]
		if !ok {
			t.Errorf("%q has no row in TestRenamedVariablesTaken: add one, which gives the old name to the recipe", line)
			continue
		}
		t.Run(line, func(t *testing.T) {
			parallel(t)
			row(t)
		})
	}
	for line := range rows {
		if !seen[line] {
			t.Errorf("a row for %q, which the list doesn't have", line)
		}
	}
}

func renamedExpectRequired(t *testing.T) {
	const said = "github.sh: EXPECT_REQUIRED is FAIL_NO_EXPECTATION now; EXPECT_REQUIRED will go in a major release"
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "expect.yaml": "expectations: []\n"})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	srv := newServeStandIn(t)
	rr := serveRun(t, backtestHosts[0], repo, srv)
	summary := serveMarkdown(`{"nothing_changed":false,"changed":1,"unreplayed":0,"expected":true,"expectations_broken":0,"expectations_already_broken":0,"unexpected":2}`)
	const fails = "the change adds 2 rules no expectation holds (FAIL_NO_EXPECTATION=true)"
	for _, c := range []struct {
		name     string
		settings []string
		fails    string
		says     int
	}{
		{"the old", []string{"EXPECT_REQUIRED=true"}, fails, 1},
		{"the new", []string{"FAIL_NO_EXPECTATION=true"}, fails, 0},
		{"both alike", []string{"EXPECT_REQUIRED=true", "FAIL_NO_EXPECTATION=true"}, fails, 1},
		{"the old false", []string{"EXPECT_REQUIRED=false"}, "", 1},
	} {
		srv.answers(nil, []serveAnswer{serveDone(summary)})
		rr.host.set(func(h *commentHost) { h.comments = nil })
		out, err := rr.run(append([]string{"PATHS=alerts", "EXPECT=expect.yaml"}, c.settings...))
		if (err != nil) != (c.fails != "") || !strings.Contains(out, c.fails) || strings.Count(out, said) != c.says {
			t.Errorf("%s: %v, want failing %q and %d lines saying the name is new\n%s", c.name, err, c.fails, c.says, out)
		}
	}
	// Both, differing: the run ends naming both, before the host is asked.
	rr.host.set(func(h *commentHost) { h.comments, h.posts = nil, 0 })
	out, err := rr.run([]string{"PATHS=alerts", "EXPECT=expect.yaml", "EXPECT_REQUIRED=true", "FAIL_NO_EXPECTATION=false"})
	if err == nil || !strings.Contains(out, "github.sh: EXPECT_REQUIRED and FAIL_NO_EXPECTATION are both given, and differ: EXPECT_REQUIRED is FAIL_NO_EXPECTATION now; keep FAIL_NO_EXPECTATION") {
		t.Errorf("both differing: %v\n%s", err, out)
	}
	rr.host.set(func(h *commentHost) {
		if h.posts != 0 || len(h.comments) != 0 {
			t.Errorf("both differing: %d posts, %d comments", h.posts, len(h.comments))
		}
	})

	// A fork's pull request on Bitbucket Data Center is refused under the
	// old name, as under the new.
	prom := promStandIn(t)
	h, dc, _, _, _ := dcRun(t)
	h.set(func(h *dcHost) { h.from = "~SOMEONE/alerts" })
	out, err = dc.run([]string{"PATHS=alerts", "EXPECT_REQUIRED=true"}, "--prometheus", prom.URL)
	if err == nil || !strings.Contains(out, "comes from another repository") || strings.Count(out, "bitbucket-dc.sh: EXPECT_REQUIRED is FAIL_NO_EXPECTATION now") != 1 {
		t.Errorf("a fork under the old name: %v\n%s", err, out)
	}
	h.set(func(h *dcHost) {
		if h.posts != 0 || len(h.statuses) != 0 {
			t.Errorf("a fork under the old name: %d posted, statuses %+v", h.posts, h.statuses)
		}
	})
}

func renamedExpectFile(t *testing.T) {
	shell := cmp.Or(os.Getenv("RECIPE_SH"), "sh")
	script, err := filepath.Abs("../../recipes/changes/github.sh")
	if err != nil {
		t.Fatal(err)
	}
	run := func(settings ...string) (string, error) {
		cmd := exec.Command(shell, script)
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "RULES_PATHS=alerts", "CLONE=/nonexistent", "LAPILLI_URL=http://127.0.0.1:1",
			"LAPILLI_TOKEN_FILE=/dev/null", "GITHUB_API=http://127.0.0.1:1", "GITHUB_REPO=o/r", "GITHUB_TOKEN_FILE=/dev/null"}, settings...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// A value the recipe refuses, so that nothing is cloned: it is read as
	// the new, and the line says so once.
	out, err := run("EXPECT_FILE=../x")
	if err == nil || strings.Count(out, "github.sh: EXPECT_FILE is EXPECT now; EXPECT_FILE will go in a major release\n") != 1 ||
		!strings.Contains(out, "github.sh: EXPECT ../x: want the expectations file in the repository") {
		t.Errorf("the old: %v\n%s", err, out)
	}
	out, err = run("EXPECT=../x")
	if err == nil || strings.Contains(out, "EXPECT_FILE") || !strings.Contains(out, "EXPECT ../x: want the expectations file") {
		t.Errorf("the new: %v\n%s", err, out)
	}
	out, err = run("EXPECT_FILE=../x", "EXPECT=../x")
	if err == nil || strings.Count(out, "EXPECT_FILE is EXPECT now") != 1 || !strings.Contains(out, "EXPECT ../x: want") {
		t.Errorf("both alike: %v\n%s", err, out)
	}
	out, err = run("EXPECT_FILE=../x", "EXPECT=y/z.yaml")
	if err == nil || !strings.Contains(out, "github.sh: EXPECT_FILE and EXPECT are both given, and differ: EXPECT_FILE is EXPECT now; keep EXPECT") || strings.Contains(out, "want the expectations file") {
		t.Errorf("both differing: %v\n%s", err, out)
	}
}
