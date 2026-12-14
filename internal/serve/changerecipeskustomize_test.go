package serve

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// Rules built by Kustomize (testdata/kustomize): the change is written in
// whichever of the files named sets the field in what is built
// (docs/design/rendered-changes.md, step 2).

const (
	buildProd = "RENDER=kubectl kustomize overlays/prod"
	patches   = "RENDER_PATCHES=base/rules.yaml overlays/prod/for.yaml"
)

var bothEnvs = []string{
	"RENDER_1=kubectl kustomize overlays/prod", "RENDER_PATCHES_1=base/rules.yaml overlays/prod/for.yaml",
	"RENDER_2=kubectl kustomize overlays/dev", "RENDER_PATCHES_2=base/rules.yaml",
}

// newKustomized serves what overlays/prod of files builds.
func newKustomized(t *testing.T, files map[string]string) *renderedCase {
	t.Helper()
	renderTools(t, "kubectl")
	dir := t.TempDir()
	for name, body := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	out, err := exec.Command("kubectl", "kustomize", filepath.Join(dir, "overlays", "prod")).Output()
	if err != nil {
		t.Skipf("kubectl kustomize: %v", err)
	}
	return newRenderedFrom(t, files, string(out))
}

// recipe runs the recipe over base and overlays.
func (c *renderedCase) kustomize(more ...string) string {
	c.t.Helper()
	out, err := runChangeRecipe(c.t, c.env, c.port, c.api, c.bare, "base overlays", more...)
	if err != nil {
		c.t.Fatalf("the recipe: %v\n%s", err, out)
	}
	return out
}

// opened is the change written as diff says, the pull request saying where.
func (c *renderedCase) opened(id int64, diff, file, key string) string {
	c.t.Helper()
	p := state(c.t, c.s, id)
	if p.State != ledger.StateOpened {
		c.t.Fatalf("not opened: %s %s", p.State, p.Reason)
	}
	if got := c.diffOf(id); got != diff {
		c.t.Errorf("the branch changes:\n%s\nwant:\n%s", got, diff)
	}
	w := proposalEvidence(p).Written
	if w == nil || w.File != file || w.Key != key || w.Template != "" || w.Line == 0 {
		c.t.Errorf("written: %+v", w)
	}
	body, _ := c.host.opened[0]["body"].(string)
	for _, want := range []string{"Written to `" + file + "`, at `" + key + "`, line ", "As rendered:"} {
		if !strings.Contains(body, want) {
			c.t.Errorf("the description lacks %q:\n%s", want, body)
		}
	}
	return body
}

// A patch sets the for over the base's: the patch is written.
func TestKustomizedChangeFor(t *testing.T) {
	parallel(t)
	c := newKustomized(t, testFiles(t, "testdata/kustomize"))
	id := c.propose(forForm("15m"))
	c.kustomize(buildProd, patches)
	c.opened(id, "overlays/prod/for.yaml\n-  value: 2m   # prod\n+  value: 15m   # prod", "overlays/prod/for.yaml", "[0].value")
}

// The number is the base's alone, which another overlay builds from too.
func TestKustomizedChangeThreshold(t *testing.T) {
	parallel(t)
	c := newKustomized(t, testFiles(t, "testdata/kustomize"))
	form := url.Values{"rule": {"Errors"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}}
	id := c.propose(form)
	c.kustomize(bothEnvs...)
	if p := state(t, c.s, id); p.State != ledger.StateFailed || !strings.Contains(p.Reason, "would change the rule in environment 2 too") || len(branches(t, c.env, c.bare)) != 0 {
		t.Fatalf("shared without RENDER_SHARED: %s %q", p.State, p.Reason)
	}
	id = c.propose(form)
	c.kustomize(append(bothEnvs, "RENDER_SHARED=true")...)
	body := c.opened(id, "base/rules.yaml\n-          expr: errors > 5\n+          expr: errors > 8", "base/rules.yaml", "spec.groups[0].rules[0].expr")
	if !strings.Contains(body, "It changes the rule in other environments too: 2.") {
		t.Errorf("the description:\n%s", body)
	}
}

func TestKustomizedChangeRefused(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name  string
		files func(map[string]string)
		env   []string
		want  string
	}{
		{"set over in a file not named", nil, []string{buildProd, "RENDER_PATCHES=base/rules.yaml"}, "changes nothing"},
		{"written in no named file", nil, []string{buildProd, "RENDER_PATCHES=overlays/prod/kustomization.yaml"}, "no file in RENDER_PATCHES writes the rule's for"},
		{"a file outside RULES_PATHS", func(f map[string]string) { f["other/x.yaml"] = f["overlays/prod/for.yaml"] },
			[]string{buildProd, "RENDER_PATCHES=other/x.yaml"}, "other/x.yaml is not a file a change is written to"},
		{"a configMapGenerator", func(f map[string]string) {
			f["overlays/prod/kustomization.yaml"] += "configMapGenerator:\n  - name: rules\n    files: [extra.yaml]\n"
			f["overlays/prod/extra.yaml"] = "groups:\n  - name: shop\n    rules:\n      - alert: Errors\n        expr: errors > 5\n        for: 2m\n        labels: {severity: page}\n"
		}, []string{buildProd, "RENDER_PATCHES=overlays/prod/extra.yaml"}, "as Lapilli read it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			files := testFiles(t, "testdata/kustomize")
			if c.files != nil {
				c.files(files)
			}
			r := newKustomized(t, testFiles(t, "testdata/kustomize"))
			if c.files != nil {
				r.bare = repo(t, r.env, files, nil, nil)
			}
			id := r.propose(forForm("15m"))
			out := r.kustomize(c.env...)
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

// One run is for a chart or for Kustomize.
func TestKustomizedChangeConfig(t *testing.T) {
	parallel(t)
	renderTools(t, "git")
	out, err := runChangeRecipe(t, gitEnv(t), "http://127.0.0.1:9", "http://127.0.0.1:9", "x", "base", buildProd, patches, "RENDER_VALUES=a.yaml")
	if err == nil || !strings.Contains(out, "not both") {
		t.Errorf("%v: %s", err, out)
	}
}
