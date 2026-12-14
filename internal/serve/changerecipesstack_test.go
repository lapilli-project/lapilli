package serve

import (
	"net/url"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// The shapes of kube-prometheus-stack's rules (testdata/stack): rules held
// as data in the values and written out by toYaml, and a for read with dig
// (docs/design/rendered-changes.md).

func stackFiles(t *testing.T) map[string]string { return testFiles(t, "testdata/stack") }

const stackValues = "RENDER_VALUES=values/team-a.yaml"

// stacked is the change written in values/team-a.yaml as diff, at key.
func (c *renderedCase) stacked(id int64, diff, key string) {
	c.t.Helper()
	p := state(c.t, c.s, id)
	if p.State != ledger.StateOpened {
		c.t.Fatalf("not opened: %s %s", p.State, p.Reason)
	}
	if got := c.diffOf(id); got != diff {
		c.t.Errorf("the branch changes:\n%s\nwant:\n%s", got, diff)
	}
	if w := proposalEvidence(p).Written; w == nil || w.File != "values/team-a.yaml" || w.Key != key || w.Line == 0 {
		c.t.Errorf("written: %+v", w)
	}
	body, _ := c.host.opened[len(c.host.opened)-1]["body"].(string)
	for _, want := range []string{"Written to `values/team-a.yaml`, at `" + key + "`", "As rendered:"} {
		if !strings.Contains(body, want) {
			c.t.Errorf("the description lacks %q:\n%s", want, body)
		}
	}
	// A rule held as data is read by no template line to name.
	if strings.HasPrefix(key, "additional") && strings.Contains(body, "reads at line") {
		c.t.Errorf("the description names a template:\n%s", body)
	}
}

func ruleForm(rule, d string) url.Values {
	return url.Values{"rule": {rule}, "kind": {"for"}, "for": {d}}
}

func TestStackRulesAsData(t *testing.T) {
	parallel(t)
	c := newRendered(t, stackFiles(t), "values/team-a.yaml")
	id := c.propose(ruleForm("Errors", "15m"))
	c.run(renderTeamA, stackValues)
	c.stacked(id, "values/team-a.yaml\n-            for: 2m\n+            for: 15m", "additionalPrometheusRulesMap.shop.groups[0].rules[0].for")
}

func TestStackRulesAsDataThreshold(t *testing.T) {
	parallel(t)
	c := newRendered(t, stackFiles(t), "values/team-a.yaml")
	id := c.propose(url.Values{"rule": {"Slow"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}})
	c.run(renderTeamA, stackValues)
	c.stacked(id, "values/team-a.yaml\n-              latency > 3\n+              latency > 8", "additionalPrometheusRulesMap.checkout.groups[0].rules[1].expr")
}

// customRules: the for is read with dig, and set where no values file has
// it only when that is asked for.
func TestStackCustomRules(t *testing.T) {
	parallel(t)
	c := newRendered(t, stackFiles(t), "values/team-a.yaml")
	id := c.propose(ruleForm("KubePodCrashLooping", "30m"))
	c.run(renderTeamA, stackValues)
	if p := state(t, c.s, id); p.State != ledger.StateFailed || !strings.Contains(p.Reason, "no file in RENDER_VALUES sets customRules.KubePodCrashLooping.for") {
		t.Fatalf("without RENDER_VALUES_ADD: %s %q", p.State, p.Reason)
	}
	id = c.propose(ruleForm("KubePodCrashLooping", "30m"))
	c.run(renderTeamA, stackValues, "RENDER_VALUES_ADD=true")
	c.stacked(id, "values/team-a.yaml\n+customRules:\n+  KubePodCrashLooping:\n+    for: 30m", "customRules.KubePodCrashLooping.for")
}

func TestStackRefused(t *testing.T) {
	parallel(t)
	const tmpl = "charts/alerts/templates/additional.yaml"
	for _, c := range []struct {
		name  string
		files func(map[string]string)
		env   []string
		want  string
	}{
		{"in two values files", func(f map[string]string) { f["values/b.yaml"] = f["values/team-a.yaml"] },
			[]string{"RENDER=helm template rules charts/alerts -f values/team-a.yaml -f values/b.yaml", "RENDER_VALUES=values/team-a.yaml values/b.yaml"},
			"holds the rule \"Errors\" of group \"shop\" as data 2 times"},
		{"in no file named", func(f map[string]string) { f["values/unused.yaml"] = "x: 1\n" },
			[]string{renderTeamA, "RENDER_VALUES=values/unused.yaml"}, "no file in RENDER_VALUES holds the rule"},
		{"built from values, not written by toYaml", func(f map[string]string) {
			f[tmpl] = "{{- range $name, $rule := .Values.additionalPrometheusRulesMap }}\n---\napiVersion: monitoring.coreos.com/v1\nkind: PrometheusRule\nmetadata: {name: {{ $name }}}\nspec:\n  groups:\n  {{- range $rule.groups }}\n    - name: {{ .name }}\n      rules:\n      {{- range .rules }}\n        - alert: {{ .alert }}\n          expr: {{ .expr | quote }}\n          for: {{ .for }}\n        {{- with .labels }}\n          labels: {severity: {{ .severity }}}\n        {{- end }}\n      {{- end }}\n  {{- end }}\n{{- end }}\n"
		}, []string{renderTeamA, stackValues}, "doesn't emit values with toYaml"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			files := stackFiles(t)
			c.files(files)
			r := newRendered(t, files, "values/team-a.yaml")
			id := r.propose(ruleForm("Errors", "15m"))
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
