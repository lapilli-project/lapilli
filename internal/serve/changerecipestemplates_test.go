package serve

import (
	"encoding/json"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// Rules a chart writes with a literal for: Grafana's, in a ConfigMap made in
// a range, so that one line of the template sets three rules'. With
// RENDER_TEMPLATES the recipe writes that line
// (docs/design/rendered-changes.md, "A for written in a template").

const rangeTemplate = "charts/alerts/templates/rules.yaml"

func rangeChart() map[string]string {
	return map[string]string{
		"charts/alerts/Chart.yaml": "apiVersion: v2\nname: alerts\nversion: 1.0.0\n",
		"values/team-a.yaml":       "datasource: prom\n",
		rangeTemplate: `{{- range $name := list "checkout" "search" "cart" }}
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: alerts-{{ $name }}
  labels:
    grafana_alert: "1"
data:
  {{ $name }}.yaml: |
    apiVersion: 1
    groups:
      - orgId: 1
        name: {{ $name }}
        folder: shop
        interval: 1m
        rules:
          - uid: {{ printf "uid-%s" $name }}
            title: {{ printf "%s errors" $name }}
            condition: C
            for: 2m # how long
            data:
              - refId: A
                relativeTimeRange: {from: 300, to: 0}
                datasourceUid: {{ $.Values.datasource }}
                model: {expr: up, instant: true}
              - refId: C
                datasourceUid: __expr__
                model:
                  type: threshold
                  expression: A
                  conditions:
                    - evaluator:
                        type: gt
                        params:
                          - 5
{{- end }}
`,
	}
}

func searchFor(d string) url.Values {
	return url.Values{"rule": {"search errors"}, "kind": {"for"}, "for": {d}}
}

const templatesOn = "RENDER_TEMPLATES=" + rangeTemplate

// runTemplates runs the recipe with the templates under RULES_PATHS.
func (c *renderedCase) runTemplates(more ...string) (string, error) {
	c.t.Helper()
	return runChangeRecipe(c.t, c.env, c.port, c.api, c.bare, "values charts/alerts/templates", append([]string{renderTeamA, "RENDER_VALUES=values/team-a.yaml"}, more...)...)
}

// What serve hands the recipe of a Grafana rule with several steps is what
// rules.Parse gives of the rendered document, before and after; a threshold
// of one is for a person.
func TestRenderedGrafanaHandedOut(t *testing.T) {
	parallel(t)
	files := rangeChart()
	c := newRendered(t, files, "values/team-a.yaml")
	id := c.propose(searchFor("15m"))
	_, body := recipe(t, c.s.IncidentsHandler(), "GET", "/api/v1/changes", changesToken, nil)
	var got struct{ Changes []handedOut }
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Changes) != 1 || got.Changes[0].Rendered == nil {
		t.Fatalf("change %d handed out: %s", id, body)
	}
	x := got.Changes[0].Rendered
	hashes := func(f map[string]string) string {
		rs, err := rules.Parse([]byte(helmTemplate(t, f, "values/team-a.yaml")))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if r.Name == x.Name && r.Group == x.Group {
				if r.Graph == nil || len(r.Graph.Steps) == 0 {
					t.Fatalf("not a Grafana rule of several steps: %+v", r)
				}
				return rules.Hash([]byte(r.Key()))
			}
		}
		t.Fatalf("no rule %s of %s", x.Name, x.Group)
		return ""
	}
	after := maps.Clone(files)
	after[rangeTemplate] = strings.Replace(files[rangeTemplate], "for: 2m", "for: {{ if eq $name \"search\" }}15m{{ else }}2m{{ end }}", 1)
	if x.Name != "search errors" || x.Group != "shop/search" || x.Value != "15m" || x.BeforeHash != hashes(files) || x.AfterHash != hashes(after) {
		t.Errorf("handed out %+v, want %s and %s", x, hashes(files), hashes(after))
	}

	// Its threshold is a step's, which no edit of a file is made for.
	th := newRendered(t, rangeChart(), "values/team-a.yaml")
	code, _, _ := ui(t, th.h, "POST", "/proposals", ana, "same-origin", url.Values{"rule": {"search errors"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}})
	th.s.jobs(t.Context(), false)
	if p := state(t, th.s, 1); code != 303 || p.Path == ledger.PathGit || proposalEvidence(p).Rendered {
		t.Errorf("a threshold of a Grafana rule: %d %s %+v", code, p.Path, proposalEvidence(p))
	}
}

// A range's line is written only with RENDER_TEMPLATES_SHARED, and the pull
// request lists every rule it sets.
func TestRenderedChangeTemplate(t *testing.T) {
	parallel(t)
	files := rangeChart()
	c := newRendered(t, files, "values/team-a.yaml")

	// Not asked for: as before, nothing of a template is written.
	id := c.propose(searchFor("15m"))
	out, err := c.runTemplates()
	p := state(t, c.s, id)
	if err != nil || p.State != ledger.StateFailed || !strings.Contains(p.Reason, rangeTemplate) || strings.Contains(p.Reason, "RENDER_TEMPLATES") || len(branches(t, c.env, c.bare)) != 0 {
		t.Fatalf("without RENDER_TEMPLATES: %v %s %q\n%s", err, p.State, p.Reason, out)
	}

	id = c.propose(searchFor("15m"))
	out, err = c.runTemplates(templatesOn)
	p = state(t, c.s, id)
	if err != nil || p.State != ledger.StateFailed || len(branches(t, c.env, c.bare)) != 0 ||
		!strings.Contains(p.Reason, `sets the for of 2 other rules too, which RENDER_TEMPLATES_SHARED=true writes with it: "checkout errors" of "shop/checkout", "cart errors" of "shop/cart"`) {
		t.Fatalf("without RENDER_TEMPLATES_SHARED: %v %s %q\n%s", err, p.State, p.Reason, out)
	}

	id = c.propose(searchFor("15m"))
	if out, err = c.runTemplates(templatesOn, "RENDER_TEMPLATES_SHARED=true"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	p = state(t, c.s, id)
	if p.State != ledger.StateOpened {
		t.Fatalf("%s %q\n%s", p.State, p.Reason, out)
	}
	if got, want := c.diffOf(id), rangeTemplate+"\n-            for: 2m # how long\n+            for: 15m # how long"; got != want {
		t.Errorf("the branch changes:\n%s\nwant:\n%s", got, want)
	}
	w := proposalEvidence(p).Written
	if w == nil || w.File != rangeTemplate || w.Template != rangeTemplate || w.Key != "for" || w.Line != 21 {
		t.Errorf("written: %+v", w)
	}
	body, _ := c.host.opened[0]["body"].(string)
	msg := gitIn(t, c.env, c.bare, "log", "-1", "--format=%B", "lapilli/"+c.s.ledgerID+"/proposal-"+itoa(id))
	for _, want := range []string{"Written to `" + rangeTemplate + "`, line 21.", "This line sets the for of 2 other rules too:\n\n- `checkout errors` in `shop/checkout`\n- `cart errors` in `shop/cart`\n"} {
		if !strings.Contains(body, want) || !strings.Contains(msg, want) {
			t.Errorf("want %q in the description and the message:\n%s\n%s", want, body, msg)
		}
	}
	if strings.Count(body, "~~~~~~~~~~diff") != 3 || strings.Contains(msg, "~~~~~~~~~~diff") {
		t.Errorf("the diffs:\n%s", body)
	}
}

// Many rules' names are cut off, and how many more is said.
func TestRenderedChangeTemplateManyRules(t *testing.T) {
	parallel(t)
	files := rangeChart()
	// Names of 400 characters, so that 150 rules are more than a
	// description's part for them holds.
	files[rangeTemplate] = strings.Replace(files[rangeTemplate], `range $name := list "checkout" "search" "cart" `, `range $i := until 150 }}{{- $name := printf "n%03d" $i `, 1)
	files[rangeTemplate] = strings.Replace(files[rangeTemplate], `title: {{ printf "%s errors" $name }}`, "title: {{ printf \"%s %s\" $name (repeat 400 \"x\") }}", 1)
	c := newRendered(t, files, "values/team-a.yaml")
	id := c.propose(url.Values{"rule": {"n000 " + strings.Repeat("x", 400)}, "kind": {"for"}, "for": {"15m"}})
	out, err := c.runTemplates(templatesOn, "RENDER_TEMPLATES_SHARED=true")
	if p := state(t, c.s, id); err != nil || p.State != ledger.StateOpened {
		t.Fatalf("%v %s %q\n%s", err, p.State, p.Reason, out)
	}
	body, _ := c.host.opened[0]["body"].(string)
	listed := strings.Count(body, "\n- `n")
	if !strings.Contains(body, "sets the for of 149 other rules too") || listed == 149 || !strings.Contains(body, "\n- and "+itoa(int64(149-listed))+" more\n") ||
		!strings.Contains(body, " more, changed the same way.") || len(body) > 60000 {
		t.Errorf("%d listed, %d bytes:\n%.3000s", listed, len(body), body)
	}
}

// A name the render gives another rule is a code span on one line, whatever
// it holds.
func TestRenderedChangeTemplateNames(t *testing.T) {
	parallel(t)
	files := rangeChart()
	files[rangeTemplate] = strings.Replace(files[rangeTemplate], `title: {{ printf "%s errors" $name }}`,
		"title: {{ if eq $name \"cart\" }}{{ \"ca`rt\\n- @all errors\" | quote }}{{ else }}{{ printf \"%s errors\" $name }}{{ end }}", 1)
	c := newRendered(t, files, "values/team-a.yaml")
	id := c.propose(searchFor("15m"))
	out, err := c.runTemplates(templatesOn, "RENDER_TEMPLATES_SHARED=true")
	if p := state(t, c.s, id); err != nil || p.State != ledger.StateOpened {
		t.Fatalf("%v %s %q\n%s", err, p.State, p.Reason, out)
	}
	body, _ := c.host.opened[0]["body"].(string)
	if !strings.Contains(body, "\n- `cart - @all errors` in `shop/cart`\n") {
		t.Errorf("the names:\n%s", body)
	}
}

// What the recipe holds lapilli to: the template it writes is one of
// RENDER_TEMPLATES, and the same from its first step to its second.
func TestRenderedChangeTemplatePicked(t *testing.T) {
	parallel(t)
	bin, err := lapilliBin()
	if err != nil {
		t.Fatal(err)
	}
	const other = "charts/alerts/templates/other.yaml"
	for _, step := range []string{"probe", "line"} {
		t.Run(step, func(t *testing.T) {
			parallel(t)
			files := rangeChart()
			files[other] = "# nothing\n"
			c := newRendered(t, files, "values/team-a.yaml")
			// A lapilli whose step names another file.
			dir := t.TempDir()
			script := "#!/bin/sh\nif [ \"$2\" = " + step + " ]; then " + bin + "/lapilli \"$@\" | jq -c '.file = \"" + other + "\"'; else exec " + bin + "/lapilli \"$@\"; fi\n"
			if err := os.WriteFile(filepath.Join(dir, "lapilli"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			c.env = append(c.env, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			id := c.propose(searchFor("15m"))
			out, err := c.runTemplates(templatesOn, "RENDER_TEMPLATES_SHARED=true")
			p := state(t, c.s, id)
			if len(branches(t, c.env, c.bare)) != 0 || p.State == ledger.StateOpened {
				t.Errorf("%v %s\n%s", err, p.State, out)
			}
			if step == "probe" && (p.State != ledger.StateFailed || !strings.Contains(p.Reason, "is not a file a change is written to")) {
				t.Errorf("%s %q", p.State, p.Reason)
			}
		})
	}
}

// What keeps a template from being written.
func TestRenderedChangeTemplateRefused(t *testing.T) {
	parallel(t)
	shared := []string{"RENDER_TEMPLATES_SHARED=true"}
	for _, c := range []struct {
		name       string
		at         string // where the template is instead
		executable bool
		allowed    string // RENDER_TEMPLATES, when not where it is
		paths      string
		want       string
	}{
		{name: "not in RENDER_TEMPLATES", allowed: "charts/alerts/templates/other.yaml", want: "is not one of RENDER_TEMPLATES"},
		{name: "not under RULES_PATHS", paths: "values", want: "is not a file a change is written to: one of RENDER_TEMPLATES"},
		{name: "executable", executable: true, want: "is not a file a change is written to: one of RENDER_TEMPLATES"},
		{name: "not YAML by its name", at: "charts/alerts/templates/rules.json", want: "is not a file a change is written to: one of RENDER_TEMPLATES"},
		{name: "what CI runs", at: "charts/alerts/templates/cloudbuild.yaml", want: "is not a file a change is written to: one of RENDER_TEMPLATES"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			files := rangeChart()
			at := rangeTemplate
			if c.at != "" {
				at = c.at
				files[at] = files[rangeTemplate]
				delete(files, rangeTemplate)
			}
			r := newRendered(t, files, "values/team-a.yaml")
			if c.executable {
				r.bare = repo(t, r.env, files, []string{at}, nil)
			}
			allowed, paths := at, "values charts/alerts/templates"
			if c.allowed != "" {
				allowed = c.allowed
			}
			if c.paths != "" {
				paths = c.paths
			}
			id := r.propose(searchFor("15m"))
			out, err := runChangeRecipe(t, r.env, r.port, r.api, r.bare, paths, append(shared, renderTeamA, "RENDER_VALUES=values/team-a.yaml", "RENDER_TEMPLATES="+allowed)...)
			p := state(t, r.s, id)
			if err != nil || p.State != ledger.StateFailed || !strings.Contains(p.Reason, c.want) || len(branches(t, r.env, r.bare)) != 0 {
				t.Errorf("%v %s %q, want %q\n%s", err, p.State, p.Reason, c.want, out)
			}
		})
	}
}

// A threshold is never written in a template, and settings that say nothing
// that can be done are refused before Lapilli is asked.
func TestRenderedChangeTemplateSettings(t *testing.T) {
	parallel(t)
	files := chartFiles(t)
	const shop = "charts/alerts/templates/shop.yaml"
	files[shop] = strings.Replace(files[shop], "{{ .Values.alerts.shop.errors }}", "5", 1)
	c := newRendered(t, files, "values/team-a.yaml")
	id := c.propose(url.Values{"rule": {"Errors"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}})
	out, err := c.runTemplates("RENDER_TEMPLATES=" + shop)
	if p := state(t, c.s, id); err != nil || p.State != ledger.StateFailed || !strings.Contains(p.Reason, "the number the proposal changes in its expr") {
		t.Errorf("a threshold: %v %s %q\n%s", err, p.State, p.Reason, out)
	}
	for _, x := range []struct {
		more []string
		want string
	}{
		{[]string{"RENDER_TEMPLATES=../x.yaml"}, "RENDER_TEMPLATES ../x.yaml: want a template"},
		{[]string{"RENDER_TEMPLATES=/x.yaml"}, "RENDER_TEMPLATES /x.yaml: want a template"},
		{[]string{"RENDER_TEMPLATES_SHARED=yes"}, "RENDER_TEMPLATES_SHARED=yes: want true or false"},
		{[]string{"RENDER_VALUES=", "RENDER_PATCHES=base/a.yaml", "RENDER_TEMPLATES=" + shop}, "don't give it with RENDER_PATCHES"},
	} {
		out, err := c.runTemplates(x.more...)
		if err == nil || !strings.Contains(out, x.want) {
			t.Errorf("%v: %v\n%s", x.more, err, out)
		}
	}
}
