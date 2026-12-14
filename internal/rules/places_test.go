package rules

import (
	"slices"
	"strings"
	"testing"
)

// The places a kustomization's file writes a rule's for or expr
// (docs/design/rendered-changes.md, step 2).
func TestWritePlaces(t *testing.T) {
	const resource = `apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata: {name: shop}
spec:
  groups:
    - name: shop
      rules:
        - alert: Errors
          expr: |
            errors > 5
              and requests > 10
          for: 2m   # how long
        - alert: Other
          for: 2m
---
groups:
  - name: else
    rules:
      - alert: Errors
        expr: errors > 5
        for: 2m
`
	const ops = `# team-a's
- op: replace
  path: /spec/groups/0/rules/0/for
  value: "3m"
- {op: add, path: /spec/groups/0/rules/-/expr, value: 'errors > 5'}
- op: remove
  path: /spec/groups/0/rules/1/for
- op: replace
  path: /spec/replicas
  value: 2
`
	const inline = `resources: [rules.yaml]
patches:
  - target: {kind: PrometheusRule}
    patch: |-
      - op: replace
        path: /spec/groups/0/rules/0/for
        value: 4m
`
	forS := Sought{Name: "Errors", Group: "shop", Field: "for", Value: "15m"}
	number := Sought{Name: "Errors", Group: "shop", Field: "threshold", Value: "8", Bound: 0, Before: 5}
	for _, c := range []struct {
		name, data string
		s          Sought
		keys       []string
		lines      []string // the new line of each place
	}{
		{"a resource's for", resource, forS, []string{"spec.groups[0].rules[0].for"}, []string{"          for: 15m   # how long\n"}},
		{"a resource's expr", resource, number, []string{"spec.groups[0].rules[0].expr"}, []string{"            errors > 8\n"}},
		{"ops", ops, forS, []string{"[0].value"}, []string{`  value: "15m"` + "\n"}},
		{"an op in braces", ops, number, []string{"[1].value"}, []string{"- {op: add, path: /spec/groups/0/rules/-/expr, value: 'errors > 8'}\n"}},
		{"an inline patch", inline, forS, []string{"patches[0].patch.[0].value"}, []string{"        value: 15m\n"}},
		{"another number there", ops, Sought{Name: "Errors", Field: "threshold", Value: "8", Before: 6}, nil, nil},
		{"no such rule", resource, Sought{Name: "Nothing", Group: "shop", Field: "for", Value: "1m"}, nil, nil},
		{"anchored", "- op: add\n  path: /spec/groups/0/rules/0/for\n  value: &x 3m\n", forS, nil, nil},
		{"folded", "- alert: Errors\n  expr: >\n    errors > 5\n", number, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := WritePlaces([]byte(c.data), c.s)
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, p := range got {
				keys = append(keys, p.Key)
			}
			if !slices.Equal(keys, c.keys) {
				t.Fatalf("places %q, want %q", keys, c.keys)
			}
			for i, p := range got {
				// One line differs, the one given.
				was, is := strings.SplitAfter(c.data, "\n"), strings.SplitAfter(string(p.Data), "\n")
				var changed []string
				for j := range is {
					if len(was) != len(is) || was[j] != is[j] {
						changed = append(changed, is[j])
					}
				}
				if !slices.Equal(changed, []string{c.lines[i]}) || is[p.Line-1] == "" {
					t.Errorf("changed %q at line %d, want %q", changed, p.Line, c.lines[i])
				}
			}
		})
	}
	for name, s := range map[string]Sought{
		"a template": {Name: "Errors", Field: "for", Value: "{{x}}"},
		"a field":    {Name: "Errors", Field: "labels", Value: "1m"},
	} {
		if _, err := WritePlaces([]byte(resource), s); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// Whatever a place writes is the file with one string changed.
func FuzzWritePlaces(f *testing.F) {
	f.Add("- alert: A\n  for: 1m\n  expr: x > 5\n", false)
	f.Add("- op: add\n  path: /groups/0/rules/0/for\n  value: '1m'\n", false)
	f.Add("a: |\n  - alert: A\n    expr: |\n      x > 5\n", true)
	f.Fuzz(func(t *testing.T, data string, number bool) {
		if len(data) > 4096 {
			return
		}
		s := Sought{Name: "A", Field: "for", Value: "15m"}
		if number {
			s = Sought{Name: "A", Field: "threshold", Value: "8", Before: 5}
		}
		got, err := WritePlaces([]byte(data), s)
		if err != nil {
			return
		}
		for _, p := range got {
			if string(p.Data) == data || p.Line < 1 {
				t.Fatalf("%q: a place that changes nothing, line %d", data, p.Line)
			}
		}
	})
}

// A file made to be slow is refused: aliases, and more places tried than
// are written, whether or not writing them works, each decoded once.
func TestWritePlacesBounded(t *testing.T) {
	s := Sought{Name: "A", Field: "for", Value: "15m"}
	alias := "x: &s\n  - alert: A\n    for: 1m\ny: *s\n"
	if _, err := WritePlaces([]byte(alias), s); err == nil {
		t.Error("an alias is read")
	}
	// In braces a value is not written in place: each try fails.
	flow := "x:\n" + strings.Repeat("  - {alert: A, for: 1m}\n", 500)
	if places, err := WritePlaces([]byte(flow), s); err == nil {
		t.Errorf("500 tries: %d places and no error", len(places))
	}
}
