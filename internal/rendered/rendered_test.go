package rendered

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lapilli.dev/internal/rules"
)

const tmpl = `apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
spec:
  groups:
    - name: shop
      rules:
        - alert: Errors
          expr: |
            sum(rate(errors_total{ns="{{ .Release.Namespace }}"}[5m])) > {{ .Values.shop.errors }}
              and sum(rate(requests_total[5m])) > 10
          {{- if .Values.shop.hold }}
          for: "{{ .Values.shop.for | default "5m" }}" # how long
          {{- end }}
          labels:
            for: ever
        - alert: Other
          expr: other > {{ .Values.shop.errors }}
          for: {{ .Values.other.for | quote }}
`

func TestTraceTemplate(t *testing.T) {
	const expr = `sum(rate(errors_total{ns="x"}[5m])) > 5 and sum(rate(requests_total[5m])) > 10`
	r := rules.Rule{Name: "Errors", Group: "shop", Expr: expr}
	for _, c := range []struct {
		name, template string
		change         Change
		rule           rules.Rule
		key            string // "" for a refusal
		line           int
	}{
		{"a for", tmpl, Change{Name: "Errors", Field: "for"}, r, "shop.for", 12},
		{"a threshold", tmpl, Change{Name: "Errors", Field: "threshold", Bound: 0}, r, "shop.errors", 8},
		{"a number written in the template", tmpl, Change{Name: "Errors", Field: "threshold", Bound: 1}, r, "", 8},
		{"no such number", tmpl, Change{Name: "Errors", Field: "threshold", Bound: 2}, r, "", 8},
		{"the next rule's", tmpl, Change{Name: "Other", Field: "for"}, r, "other.for", 18},
		{"CRLF", strings.ReplaceAll(tmpl, "\n", "\r\n"), Change{Name: "Errors", Field: "for"}, r, "shop.for", 12},
		{"a quoted name", strings.Replace(tmpl, "alert: Errors", `alert: "Errors" # x`, 1), Change{Name: "Errors", Field: "for"}, r, "shop.for", 12},
		{"$.Values", strings.Replace(tmpl, ".Values.other.for", "$.Values.other.for", 1), Change{Name: "Other", Field: "for"}, r, "other.for", 18},
		{"no such rule", tmpl, Change{Name: "Nothing", Field: "for"}, r, "", 0},
		{"a name from a value", strings.Replace(tmpl, "alert: Errors", "alert: {{ .Values.name }}", 1), Change{Name: "Errors", Field: "for"}, r, "", 0},
		{"the rule twice", tmpl + "        - alert: Errors\n          expr: up\n", Change{Name: "Errors", Field: "for"}, r, "", 0},
		{"no for", strings.Replace(tmpl, "          for: {{ .Values.other.for | quote }}\n", "", 1), Change{Name: "Other", Field: "for"}, r, "", 0},
		{"for twice", strings.Replace(tmpl, "          {{- end }}", "          {{- else }}\n          for: 1m\n          {{- end }}", 1), Change{Name: "Errors", Field: "for"}, r, "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			key, line, err := traceTemplate([]byte(c.template), c.rule, c.change)
			switch {
			case c.key == "" && (err == nil || !Refused(err)):
				t.Errorf("traced to %q: %v", key, err)
			case c.key != "" && (err != nil || key != c.key || line != c.line):
				t.Errorf("%q line %d, %v; want %q line %d", key, line, err, c.key, c.line)
			}
		})
	}
}

func TestValuesKey(t *testing.T) {
	for a, want := range map[string]string{
		`{{ .Values.a.b }}`:                    "a.b",
		`{{.Values.a}}`:                        "a",
		`{{- $.Values.a_1.B -}}`:               "a_1.B",
		`{{ .Values.a | default "5m" }}`:       "a",
		`{{ .Values.a | default 0.5 }}`:        "a",
		`{{ .Values.a | quote }}`:              "a",
		`{{ .Values.a | default 1 | squote }}`: "a",
		`{{ .Values.a | default .Values.b }}`:  "",
		`{{ .Values.a | upper }}`:              "",
		`{{ .Values.a.b-c }}`:                  "",
		`{{ index .Values "a" }}`:              "",
		`{{ .Release.Name }}`:                  "",
		`{{ add .Values.a 1 }}`:                "",
		`{{ .Values }}`:                        "",
		`{{ .Values.a }} {{ .Values.b }}`:      "",
	} {
		if got := valuesKey(a); got != want {
			t.Errorf("%s: %q, want %q", a, got, want)
		}
	}
}

// The template block reader reads anything without failing, and only what
// is written as a values reference is traced.
func FuzzTraceTemplate(f *testing.F) {
	f.Add(tmpl, "Errors", 0)
	f.Add("- alert: A\n  for: '{{ .Values.a }}'\n  expr: >\n    x > {{ .Values.b }}\n", "A", 0)
	f.Add("- alert: \"A\n  for: \"{{\n  expr: |\n", "A", 1)
	f.Add("  - alert: A\n    expr: {{ .Values.q }} > {{ \"}}\" }}\n    for: {{`}}`}}\n", "A", 0)
	f.Fuzz(func(t *testing.T, template, name string, bound int) {
		r := rules.Rule{Name: name, Expr: "x > 5 and y < 3"}
		for _, field := range []string{"for", "threshold"} {
			key, line, err := traceTemplate([]byte(template), r, Change{Name: name, Field: field, Bound: bound})
			if err != nil {
				continue
			}
			if !strings.Contains(template, ".Values."+key) || line < 1 || line > strings.Count(template, "\n")+1 {
				t.Fatalf("%q: traced %q, line %d", template, key, line)
			}
		}
	})
}

// write puts the files in a directory.
func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// configMap is a render of a ConfigMap holding a rule file.
func configMap(forV, other string) string {
	return "---\n# Source: alerts/templates/cm.yaml\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: rules\ndata:\n  shop.yaml: |\n    groups:\n      - name: shop\n        rules:\n          - alert: Errors\n            expr: errors > 5\n            for: " + forV + "\n" +
		"---\n# Source: alerts/templates/dep.yaml\napiVersion: v1\nkind: Secret\nmetadata:\n  name: s\n  namespace: team-a\nstringData:\n  token: " + other + "\n"
}

// A rule in a ConfigMap's rule file is held to the same: only its field.
func TestPlanAndVerifyConfigMap(t *testing.T) {
	repo := write(t, map[string]string{
		"chart/Chart.yaml":        "name: alerts\n",
		"chart/templates/cm.yaml": "data:\n  shop.yaml: |\n    groups:\n      - name: shop\n        rules:\n          - alert: Errors\n            expr: errors > 5\n            for: {{ .Values.shop.for }}\n",
		"values.yaml":             "shop:\n  for: 2m\n",
	})
	rs, err := rules.Parse([]byte(configMap("2m", "x")))
	if err != nil || len(rs) != 1 {
		t.Fatal(rs, err)
	}
	after := rs[0]
	after.For = 15 * 60e9
	out := write(t, map[string]string{"before": configMap("2m", "x"), "after": configMap("15m", "x"),
		"secret": configMap("15m", "hunter2"), "same": configMap("2m", "x"), "more": configMap("15m", "x") + "---\nkind: A\n"})
	in := Input{Repo: repo, Change: Change{Group: "shop", Name: "Errors", BeforeHash: hashOf(rs[0]), AfterHash: hashOf(after), Field: "for", Value: "15m"},
		Envs: []Env{{Values: []string{"values.yaml"}, Before: filepath.Join(out, "before"), After: filepath.Join(out, "after")}}}
	p, err := MakePlan(in)
	if err != nil || p != (Plan{File: "values.yaml", Key: "shop.for", Kind: "duration", Value: "15m", Template: "chart/templates/cm.yaml", Line: 8}) {
		t.Fatalf("plan: %+v %v", p, err)
	}
	res, err := Verify(context.Background(), in)
	if err != nil || len(res.Changed) != 1 || res.Changed[0].Other || !strings.Contains(res.Changed[0].Diff, "+  for: 15m") {
		t.Fatalf("check: %+v %v", res, err)
	}
	for name, want := range map[string]string{
		"secret": "a Secret (alerts/templates/dep.yaml) would change at stringData.token",
		"same":   "changes nothing",
		"more":   "renders 3 documents, not 2",
	} {
		in.Envs[0].After = filepath.Join(out, name)
		_, err := Verify(context.Background(), in)
		if err == nil || !Refused(err) || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Where the template is, by the name helm gives it.
func TestTemplateFile(t *testing.T) {
	repo := write(t, map[string]string{
		"a/Chart.yaml": "name: alerts\n", "b/Chart.yaml": "name: twice\n", "c/Chart.yaml": "name: twice\n",
	})
	for source, want := range map[string]string{
		"alerts/templates/x.yaml":            "a/templates/x.yaml",
		"alerts/charts/sub/templates/x.yaml": "",
		"twice/templates/x.yaml":             "",
		"none/templates/x.yaml":              "",
		"alerts/templates/../../x.yaml":      "",
		"alerts/x.yaml":                      "",
		"":                                   "",
	} {
		got, err := templateFile(repo, source)
		if got != want || (want == "") != (err != nil && Refused(err)) {
			t.Errorf("%q: %q %v", source, got, err)
		}
	}
}

func TestInputRefused(t *testing.T) {
	good := Change{Name: "A", BeforeHash: strings.Repeat("a", 64), AfterHash: strings.Repeat("b", 64), Field: "for", Value: "1m"}
	for name, change := range map[string]func(*Change){
		"a field":    func(c *Change) { c.Field = "labels" },
		"a template": func(c *Change) { c.Value = "{{ .Values.x }}" },
		"a mapping":  func(c *Change) { c.Value = "{}" },
		"two lines":  func(c *Change) { c.Value = "1m\nx: 1" },
		"a hash":     func(c *Change) { c.AfterHash = "x" },
		"a name":     func(c *Change) { c.Name = "a\nb" },
		"a bound":    func(c *Change) { c.Bound = -1 },
	} {
		c := good
		change(&c)
		in := Input{Change: c, Envs: []Env{{Values: []string{"v.yaml"}, Before: "x"}}}
		if _, err := MakePlan(in); err == nil {
			t.Errorf("%s: planned", name)
		}
	}
}

// Where the proposal was made, only its rule changes: not another of the
// same name and group, alone or beside it.
func TestVerifyAnotherRuleOfTheName(t *testing.T) {
	render := func(page, ticket string) string {
		return "# Source: alerts/templates/r.yaml\ngroups:\n  - name: shop\n    rules:\n" +
			"      - alert: Errors\n        expr: errors > 5\n        for: " + page + "\n        labels: {severity: page}\n" +
			"      - alert: Errors\n        expr: errors > 1\n        for: " + ticket + "\n        labels: {severity: ticket}\n"
	}
	rs, err := rules.Parse([]byte(render("2m", "2m")))
	if err != nil || len(rs) != 2 {
		t.Fatal(rs, err)
	}
	after := rs[0]
	after.For = 15 * 60e9
	out := write(t, map[string]string{"before": render("2m", "2m"), "it": render("15m", "2m"), "other": render("2m", "15m"), "both": render("15m", "15m")})
	in := Input{Change: Change{Group: "shop", Name: "Errors", BeforeHash: hashOf(rs[0]), AfterHash: hashOf(after), Field: "for", Value: "15m"},
		Envs: []Env{{Values: []string{"v.yaml"}, Before: filepath.Join(out, "before")}}}
	for name, ok := range map[string]bool{"it": true, "other": false, "both": false} {
		in.Envs[0].After = filepath.Join(out, name)
		_, err := Verify(context.Background(), in)
		if (err == nil) != ok || err != nil && !Refused(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A string of rules that differs only as text, not as YAML, is refused: the
// change writes one value, and nothing is rewritten beside it.
func TestVerifyFormattingOnly(t *testing.T) {
	const rule = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\ndata:\n  r.yaml: |\n    groups:\n      - name: shop\n        rules:\n          - alert: Errors\n            expr: errors > 5\n            for: FOR\n"
	const other = "---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: b}\ndata:\n  r.yaml: |\n    groups:\n      - name: else\n        rules:\n          - alert: Other\n            expr: up == 0 OTHER\n"
	render := func(f, o string) string {
		return strings.Replace(rule, "FOR", f, 1) + strings.Replace(other, "OTHER", o, 1)
	}
	rs, err := rules.Parse([]byte(strings.Replace(rule, "FOR", "2m", 1)))
	if err != nil || len(rs) != 1 {
		t.Fatal(rs, err)
	}
	after := rs[0]
	after.For = 15 * 60e9
	out := write(t, map[string]string{"before": render("2m", ""), "after": render("15m", "  # said otherwise")})
	in := Input{Change: Change{Group: "shop", Name: "Errors", BeforeHash: hashOf(rs[0]), AfterHash: hashOf(after), Field: "for", Value: "15m"},
		Envs: []Env{{Values: []string{"v.yaml"}, Before: filepath.Join(out, "before"), After: filepath.Join(out, "after")}}}
	if _, err := Verify(context.Background(), in); err == nil || !Refused(err) {
		t.Errorf("formatting beside the change: %v", err)
	}
}

// A refusal says which document by its kind and template, not by what the
// render put in its name, which may be anything a template read.
func TestDescribeSaysNoValues(t *testing.T) {
	got := describe(document{source: "alerts/templates/a.yaml"}, map[string]any{"kind": "Secretly", "metadata": map[string]any{"name": "s3cr3t", "namespace": "s3cr3t"}})
	if got != "a Secretly (alerts/templates/a.yaml)" {
		t.Errorf("described as %q", got)
	}
	got = describe(document{source: "s3cr3t token"}, map[string]any{"kind": "s3cr3t token"})
	if strings.Contains(got, "s3cr3t") {
		t.Errorf("described as %q", got)
	}
}

// A rule held as data is found in the values whatever chart writes it, a
// subchart's or one the repository doesn't hold: by the one mapping that
// reads as it renders.
func TestPlanData(t *testing.T) {
	const values = "stack:\n  additionalPrometheusRulesMap:\n    shop:\n      groups:\n        - name: shop\n          rules:\n            - alert: Errors\n              expr: errors > 5\n              for: 2m\n"
	render := "# Source: wrapper/charts/stack/templates/additional.yaml\ngroups:\n  - name: shop\n    rules:\n      - alert: Errors\n        expr: errors > 5\n        for: 2m\n"
	repo := write(t, map[string]string{"values.yaml": values,
		// Not what renders: its for differs.
		"other.yaml": strings.Replace(values, "for: 2m", "for: 9m", 1)})
	rs, err := rules.Parse([]byte(render))
	if err != nil || len(rs) != 1 {
		t.Fatal(rs, err)
	}
	after := rs[0]
	after.For = 15 * 60e9
	in := Input{Repo: repo, Change: Change{Group: "shop", Name: "Errors", BeforeHash: hashOf(rs[0]), AfterHash: hashOf(after), Field: "for", Value: "15m"},
		Envs: []Env{{Values: []string{"values.yaml", "other.yaml"}, Before: filepath.Join(write(t, map[string]string{"b": render}), "b")}}}
	p, err := MakePlan(in)
	if err != nil || p.File != "values.yaml" || p.Key != "stack.additionalPrometheusRulesMap.shop.groups[0].rules[0].for" || p.Template != "" ||
		p.Content != strings.Replace(values, "for: 2m", "for: 15m", 1) {
		t.Errorf("plan: %+v %v", p, err)
	}
}
