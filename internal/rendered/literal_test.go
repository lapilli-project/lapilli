package rendered

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"text/template"

	"lapilli.dev/internal/rules"
)

// A for written in a template, found by rendering it: Go's templates stand
// for helm's, which the tests of the recipe run.

const litFile = "charts/alerts/templates/rules.yaml"

// literalCase is a chart of one template and the change of one of its rules.
type literalCase struct {
	t    *testing.T
	in   Input
	tmpl string
}

// render is what the template renders, each document under helm's comment.
func render(t *testing.T, tmpl string) string {
	t.Helper()
	var b strings.Builder
	if err := template.Must(template.New("t").Parse(tmpl)).Execute(&b, map[string]any{"Values": map[string]any{"wait": "5m"}}); err != nil {
		t.Fatal(err)
	}
	out := "---\n# Source: alerts/templates/rules.yaml\n" + b.String()
	return strings.ReplaceAll(out, "\n---\n", "\n---\n# Source: alerts/templates/rules.yaml\n")
}

// newLiteral is a case of tmpl, changing the for of the rule name of group to
// value.
func newLiteral(t *testing.T, tmpl, group, name, value string) *literalCase {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("charts/alerts/Chart.yaml", "name: alerts\n")
	write(litFile, tmpl)
	write("values.yaml", "a: 1\n")
	write("before", render(t, tmpl))
	rs, err := rules.Parse([]byte(render(t, tmpl)))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(rs, func(r rules.Rule) bool { return r.Name == name && r.Group == group })
	if i < 0 {
		t.Fatalf("no rule %s of %s in %v", name, group, rs)
	}
	want := rs[i]
	d, ok := parts(value)
	if !ok {
		t.Fatal(value)
	}
	want.For = d
	return &literalCase{t: t, tmpl: tmpl, in: Input{
		Change: Change{Group: group, Name: name, BeforeHash: hashOf(rs[i]), AfterHash: hashOf(want), Field: "for", Value: value},
		Repo:   dir, Templates: []string{litFile},
		Envs: []Env{{Values: []string{"values.yaml"}, Before: filepath.Join(dir, "before"), After: filepath.Join(dir, "after")}},
	}}
}

// after renders tmpl as what the value written renders.
func (c *literalCase) after(tmpl string) {
	c.t.Helper()
	if err := os.WriteFile(c.in.Envs[0].After, []byte(render(c.t, tmpl)), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

// line runs probe, renders, and asks which line it is.
func (c *literalCase) line() (Plan, error) {
	c.t.Helper()
	p, err := MakeProbe(c.in)
	if err != nil {
		return Plan{}, err
	}
	c.after(p.Content)
	return MakeLine(c.in)
}

// check holds the render of content to the one without.
func (c *literalCase) check(content string, shared bool) (Result, error) {
	c.t.Helper()
	c.after(content)
	c.hashAfter(content)
	in := c.in
	in.Literal, in.TemplatesShared = true, shared
	return Verify(context.Background(), in)
}

// hashAfter gives the change the hash the server would of a Grafana rule,
// whose digest is of how all of it is written: of the rule in content's
// render, when it waits what the change says.
func (c *literalCase) hashAfter(content string) {
	rs, err := rules.Parse([]byte(render(c.t, content)))
	if err != nil {
		c.t.Fatal(err)
	}
	d, _ := parts(c.in.Change.Value)
	for _, r := range rs {
		if r.Name == c.in.Change.Name && r.Group == c.in.Change.Group && r.For == d && r.Digest != "" {
			c.in.Change.AfterHash = hashOf(r)
		}
	}
}

// written is the whole way: the one line changed, and only it.
func (c *literalCase) written(line int, old, new string) (Result, error) {
	c.t.Helper()
	p, err := c.line()
	if err != nil {
		c.t.Fatal(err)
	}
	want := strings.SplitAfter(c.tmpl, "\n")
	if !strings.Contains(want[line-1], old) {
		c.t.Fatalf("line %d is %q", line, want[line-1])
	}
	want[line-1] = strings.Replace(want[line-1], old, new, 1)
	if p.Line != line || p.Content != strings.Join(want, "") || p.File != litFile || p.Template != litFile || p.Key != "for" || !p.Literal {
		c.t.Errorf("line %d of %s: %q", p.Line, p.File, p.Content)
	}
	return c.check(p.Content, false)
}

const litProm = `groups:
  - name: shop
    rules:
      - alert: Errors
        expr: errors > 1
        for: 5m
      - alert: Slow
        expr: slow > 1
        for: 5m
`

const litRange = `apiVersion: v1
kind: ConfigMap
data:
  rules.yaml: |
    apiVersion: 1
    groups:
{{- range $s := .Values.none }}{{ end }}
{{- range $s := list }}
      - orgId: 1
        name: {{ $s }}
        folder: shop
        interval: 1m
        rules:
          - uid: e-{{ $s }}
            title: {{ printf "%s errors" $s }}
            condition: C
            for: 5m
            data:
              - refId: A
                relativeTimeRange: {from: 300, to: 0}
                datasourceUid: prom
                model: {expr: up, instant: true}
              - refId: C
                datasourceUid: __expr__
                model:
                  type: threshold
                  expression: A
                  conditions: [{evaluator: {type: gt, params: [1]}}]
{{- end }}
`

func TestLiteralLine(t *testing.T) {
	t.Run("two rules alike on different lines", func(t *testing.T) {
		for _, x := range []struct {
			name string
			line int
		}{{"Errors", 6}, {"Slow", 9}} {
			c := newLiteral(t, litProm, "shop", x.name, "15m")
			if res, err := c.written(x.line, "5m", "15m"); err != nil || len(res.Changed) != 1 || len(res.Rules) != 0 {
				t.Errorf("%s: %+v %v", x.name, res, err)
			}
		}
	})
	t.Run("quotes, a comment, a dash, CRLF and no last newline", func(t *testing.T) {
		tmpl := strings.ReplaceAll("groups:\n  - name: shop\n    rules:\n      - for: \"5m\"   # why {not}\n        alert: Errors\n        expr: errors > 1\n      - alert: Slow\n        expr: slow > 1\n        for: '300s'  ", "\n", "\r\n")
		c := newLiteral(t, tmpl, "shop", "Errors", "1h")
		if _, err := c.written(4, "5m", "1h"); err != nil {
			t.Error(err)
		}
		c = newLiteral(t, tmpl, "shop", "Slow", "15m")
		if _, err := c.written(9, "300s", "15m"); err != nil {
			t.Error(err)
		}
	})
	t.Run("an annotation's block text", func(t *testing.T) {
		tmpl := "groups:\n  - name: shop\n    rules:\n      - alert: Errors\n        expr: errors > 1\n        annotations:\n          description: |\n            It waits:\n            for: 5m\n        for: 5m\n"
		c := newLiteral(t, tmpl, "shop", "Errors", "15m")
		p, err := MakeProbe(c.in)
		if err != nil || strings.Count(p.Content, "for: 5m") != 0 {
			t.Fatalf("both are tried: %q %v", p.Content, err)
		}
		// The block's line isn't the rule's, though it comes first.
		if _, err := c.written(10, "5m", "15m"); err != nil {
			t.Error(err)
		}
	})
	t.Run("a probe no rule waits", func(t *testing.T) {
		tmpl := litProm + "      - alert: Odd\n        expr: odd > 1\n        for: 7000001s\n"
		c := newLiteral(t, tmpl, "shop", "Errors", "15m")
		p, err := MakeProbe(c.in)
		if err != nil || strings.Count(p.Content, "7000001s") != 1 {
			t.Errorf("%q %v", p.Content, err)
		}
	})
}

func TestLiteralRefused(t *testing.T) {
	refused := func(t *testing.T, err error, want string) {
		t.Helper()
		if err == nil || !Refused(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	head := "groups:\n  - name: shop\n    rules:\n      - alert: Errors\n        expr: errors > 1\n"
	other := "      - alert: Slow\n        expr: slow > 1\n        for: 5m\n"
	for _, x := range []struct{ name, template, want string }{
		// No line writes it at all.
		{"a local variable", `{{- $w := "5m" }}` + "\n" + head + "        for: {{ $w }}\n", "isn't literal in the template"},
		// The only literal line is another rule's.
		{"a local variable beside a literal", `{{- $w := "5m" }}` + "\n" + head + "        for: {{ $w }}\n" + other, "isn't set by a literal on a line"},
		{"made by a helper", `{{- define "w" }}for: 5m{{ end }}` + "\n" + head + "        {{ template \"w\" }}\n" + other, "isn't set by a literal on a line"},
		{"a value", head + "        for: {{ .Values.wait }}\n", "isn't literal in the template"},
		{"a line with an action", head + "        for: 5m{{ if false }}x{{ end }}\n", "isn't literal in the template"},
		{"an action in its comment", head + "        for: 5m # {{ .Values.wait }}\n", "isn't literal in the template"},
		{"quotes that don't match", head + "        for: {{ .Values.wait }}\n        annotations:\n          a: |\n            for: \"5m\n", "isn't literal in the template"},
		{"another duration's line", head + "        for: {{ .Values.wait }}\n        annotations:\n          a: |\n            for: 6m\n", "isn't literal in the template"},
	} {
		t.Run(x.name, func(t *testing.T) {
			_, err := newLiteral(t, x.template, "shop", "Errors", "15m").line()
			refused(t, err, x.want)
		})
	}
	t.Run("another rule at its place", func(t *testing.T) {
		c := newLiteral(t, litProm, "shop", "Errors", "15m")
		p, err := MakeProbe(c.in)
		if err != nil {
			t.Fatal(err)
		}
		// With the probe's render, Slow stands where Errors did.
		c.after(strings.NewReplacer("alert: Errors", "alert: Slow", "alert: Slow", "alert: Errors").Replace(p.Content))
		_, err = MakeLine(c.in)
		refused(t, err, "isn't set by a literal on a line")
	})
	t.Run("a template not allowed", func(t *testing.T) {
		c := newLiteral(t, litProm, "shop", "Errors", "15m")
		c.in.Templates = []string{"charts/alerts/templates/other.yaml"}
		_, err := MakeProbe(c.in)
		refused(t, err, litFile+", which renders the rule, is not one of RENDER_TEMPLATES")
		_, err = MakeLine(c.in)
		refused(t, err, "RENDER_TEMPLATES")
	})
	t.Run("a threshold", func(t *testing.T) {
		c := newLiteral(t, litProm, "shop", "Errors", "15m")
		c.in.Change.Field, c.in.Change.Value = "threshold", "3"
		_, err := MakeProbe(c.in)
		refused(t, err, "only a for")
		c.in.Literal = true
		c.after(c.tmpl)
		_, err = Verify(context.Background(), c.in)
		refused(t, err, "only a for")
	})
	t.Run("a value that is no duration", func(t *testing.T) {
		c := newLiteral(t, litProm, "shop", "Errors", "15m")
		c.in.Change.Value = "1m\n        expr: up"
		if _, err := MakeProbe(c.in); err == nil {
			t.Error("taken")
		}
	})
	t.Run("too many lines", func(t *testing.T) {
		tmpl := head + "        for: 5m\n        annotations:\n          a: |\n" + strings.Repeat("            for: 5m\n", maxCandidates)
		_, err := MakeProbe(newLiteral(t, tmpl, "shop", "Errors", "15m").in)
		refused(t, err, "on more than 200 lines")
	})
	t.Run("not UTF-8", func(t *testing.T) {
		c := newLiteral(t, litProm, "shop", "Errors", "15m")
		os.WriteFile(filepath.Join(c.in.Repo, litFile), []byte(litProm+"# \xff\n"), 0o644)
		_, err := MakeProbe(c.in)
		refused(t, err, "isn't UTF-8")
	})
	t.Run("environments that read other lines", func(t *testing.T) {
		tmpl := head + "{{- if .Values.wait }}\n        for: 5m\n{{- end }}\n" + other
		c := newLiteral(t, tmpl, "shop", "Errors", "15m")
		c.in.Shared = true
		p, err := MakeProbe(c.in)
		if err != nil {
			t.Fatal(err)
		}
		c.after(p.Content)
		// The second environment's render takes the other line's probe.
		b := c.in.Envs[0]
		b.Name, b.After = "2", b.After+"2"
		c.in.Envs[0].Name = "1"
		swapped := strings.NewReplacer("7000001s", "7000002s", "7000002s", "7000001s").Replace(p.Content)
		os.WriteFile(b.After, []byte(render(t, swapped)), 0o644)
		c.in.Envs = append(c.in.Envs, b)
		_, err = MakeLine(c.in)
		refused(t, err, "on different lines")
	})
}

// A range makes three rules from one line: written only with
// RENDER_TEMPLATES_SHARED, which lists the others.
func TestLiteralShared(t *testing.T) {
	// Go's templates have no list: a template run three times stands for
	// helm's range.
	tmpl := strings.Replace(litRange, "{{- range $s := .Values.none }}{{ end }}\n", "", 1)
	tmpl = strings.Replace(tmpl, "{{- range $s := list }}", `{{- define "g" }}`, 1)
	tmpl = strings.Replace(tmpl, "{{- end }}\n", "{{- end }}\n{{- template \"g\" \"checkout\" }}\n{{- template \"g\" \"search\" }}\n{{- template \"g\" \"cart\" }}\n", 1)
	tmpl = strings.ReplaceAll(tmpl, "$s", ".")
	const line = 16
	c := newLiteral(t, tmpl, "shop/search", "search errors", "15m")
	_, err := c.written(line, "5m", "15m")
	if err == nil || !Refused(err) || !strings.Contains(err.Error(), "sets the for of 2 other rules too, which RENDER_TEMPLATES_SHARED=true writes with it: \"checkout errors\" of \"shop/checkout\", \"cart errors\" of \"shop/cart\"") {
		t.Fatalf("without the flag: %v", err)
	}
	written := strings.Replace(tmpl, "for: 5m", "for: 15m", 1)
	res, err := c.check(written, true)
	if err != nil || len(res.Changed) != 3 || !slices.Equal(res.Rules, []RuleRef{{"shop/checkout", "checkout errors"}, {"shop/cart", "cart errors"}}) {
		t.Fatalf("shared: %+v %v", res, err)
	}
	if !strings.Contains(res.Changed[0].Diff, "-  for: 5m") {
		t.Errorf("diff:\n%s", res.Changed[0].Diff)
	}
	// The values' way lets no second rule change, as before.
	in := c.in
	c.after(written)
	if _, err := Verify(context.Background(), in); err == nil || !Refused(err) {
		t.Errorf("not literal: %v", err)
	}
	// Anything but the others' for, from the same duration to the same,
	// is refused with the flag too.
	for name, x := range map[string][2]string{
		"something else of a rule": {"            condition: C\n", "            condition: {{ if eq . \"cart\" }}A{{ else }}C{{ end }}\n"},
		"another duration":         {"for: 15m", "for: {{ if eq . \"cart\" }}20m{{ else }}15m{{ end }}"},
		"outside the rules":        {"kind: ConfigMap\n", "kind: ConfigMap\nmetadata: {name: other}\n"},
		"the rule's own stays":     {"for: 15m", "for: {{ if eq . \"search\" }}5m{{ else }}15m{{ end }}"},
	} {
		if res, err := c.check(strings.Replace(written, x[0], x[1], 1), true); err == nil || !Refused(err) {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
	// A rule that waited another time than the proposal's and now waits as
	// it does is refused.
	odd := strings.Replace(tmpl, "for: 5m", "for: {{ if eq . \"cart\" }}1m{{ else }}5m{{ end }}", 1)
	c = newLiteral(t, odd, "shop/search", "search errors", "15m")
	if res, err := c.check(strings.Replace(tmpl, "for: 5m", "for: 15m", 1), true); err == nil || !strings.Contains(err.Error(), "which waited 1m") {
		t.Errorf("from another duration: %+v %v", res, err)
	}
}

// What Lapilli says the rule will be is held to, by the template's way too.
func TestLiteralAfterHash(t *testing.T) {
	c := newLiteral(t, litProm, "shop", "Errors", "15m")
	c.in.Change.AfterHash = strings.Repeat("0", 64)
	if _, err := c.check(strings.Replace(litProm, "for: 5m", "for: 15m", 1), true); err == nil || !strings.Contains(err.Error(), "Lapilli didn't write") {
		t.Errorf("%v", err)
	}
	// The line of another rule alone changes nothing of the proposal's.
	c = newLiteral(t, litProm, "shop", "Errors", "15m")
	other := strings.Replace(litProm, "expr: slow > 1\n        for: 5m", "expr: slow > 1\n        for: 15m", 1)
	if _, err := c.check(other, true); err == nil || !strings.Contains(err.Error(), "changes nothing") {
		t.Errorf("%v", err)
	}
}

// The values' way writes a Grafana rule's for too, and only its own.
func TestVerifyGrafana(t *testing.T) {
	tmpl := strings.Replace(litRange, "{{- range $s := .Values.none }}{{ end }}\n{{- range $s := list }}\n", "", 1)
	tmpl = strings.Replace(tmpl, "{{- end }}\n", "", 1)
	tmpl = strings.NewReplacer("{{ $s }}", "shop", `{{ printf "%s errors" $s }}`, "Errors", "for: 5m", "for: {{ .Values.wait }}").Replace(tmpl)
	c := newLiteral(t, tmpl, "shop/shop", "Errors", "15m")
	c.hashAfter(strings.Replace(tmpl, "{{ .Values.wait }}", "15m", 1))
	c.after(strings.Replace(tmpl, "{{ .Values.wait }}", "15m", 1))
	if res, err := Verify(context.Background(), c.in); err != nil || len(res.Changed) != 1 {
		t.Errorf("%+v %v", res, err)
	}
	c.after(strings.Replace(strings.Replace(tmpl, "{{ .Values.wait }}", "15m", 1), "condition: C", "condition: A", 1))
	if res, err := Verify(context.Background(), c.in); err == nil || !Refused(err) {
		t.Errorf("something else changed: %+v %v", res, err)
	}
}
