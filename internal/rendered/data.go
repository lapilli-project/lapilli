package rendered

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"

	"lapilli.dev/internal/rules"
)

// A rule held as data in the values, which a template writes out with
// toYaml, has no line of its own in any template: the mapping is found in
// the values files by the rule's name and group, the one that reads as the
// rule renders, and its field written there. That the render then differs
// in that field alone says the mapping was what rendered
// (docs/design/rendered-changes.md).

var toYamlAction = regexp.MustCompile(`\{\{[^}]*\btoYaml\b`)

// asData reports whether the rule may be held as data: its template writes
// no line of its own for it. An error says why it isn't looked for.
func asData(in Input, m match) (bool, error) {
	template, err := templateFile(in.Repo, m.source)
	if err != nil {
		// No template to read: a subchart's, or a chart the repository
		// doesn't hold. The render says whether the values are what it
		// writes.
		return Refused(err), nil
	}
	data, err := repoFile(in.Repo, template, MaxTemplate)
	if err != nil {
		return false, nil
	}
	for _, l := range strings.Split(string(data), "\n") {
		if a := alertLine.FindStringSubmatch(strings.TrimRight(l, "\r")); a != nil {
			if got, ok := scalarText(a[2]); ok && got == in.Change.Name {
				return false, nil
			}
		}
	}
	if !toYamlAction.Match(data) {
		return false, refuse("the template %s doesn't write \"- alert: %s\" and doesn't emit values with toYaml, so the rule isn't traced to values", template, in.Change.Name)
	}
	return true, nil
}

// renderedMappings are the rule's mappings as the render writes it.
func renderedMappings(data []byte, name, group string) []any {
	docs, err := rules.DecodeYAML(context.Background(), data)
	if err != nil {
		return nil
	}
	var out []any
	var walk func(v any, in string, depth int)
	walk = func(v any, in string, depth int) {
		if depth > 100 {
			return
		}
		switch x := v.(type) {
		case map[string]any:
			if a, _ := x["alert"].(string); a == name && in == group {
				out = append(out, x)
				return
			}
			if g, ok := x["name"].(string); ok {
				if _, rs := x["rules"]; rs {
					in = g
				}
			}
			for _, c := range x {
				walk(c, in, depth+1)
			}
		case []any:
			for _, c := range x {
				walk(c, in, depth+1)
			}
		}
	}
	for _, d := range docs {
		walk(d, "", 0)
	}
	return out
}

// dataPlan is where a rule held as data is written: the one mapping of the
// environment's values files that reads as the rule renders.
func dataPlan(in Input, m match) (Plan, error) {
	c := in.Change
	s, err := sought(c, m)
	if err != nil {
		return Plan{}, err
	}
	want := renderedMappings(m.data, c.Name, c.Group)
	type found struct {
		file  string
		place rules.WritePlace
	}
	var all []found
	var seen []string
	for _, f := range m.env.Values {
		if slices.Contains(seen, f) {
			continue
		}
		seen = append(seen, f)
		data, err := repoFile(in.Repo, f, rules.MaxValuesFile)
		if err != nil {
			return Plan{}, refuse("the values file %s of RENDER_VALUES%s can't be read: %v", f, label(m.env), err)
		}
		if !bytes.Contains(data, []byte("alert")) {
			continue
		}
		places, err := rules.WritePlaces(data, s)
		if err != nil {
			return Plan{}, refuse("the values file %s: %v", f, err)
		}
		for _, p := range places {
			if slices.ContainsFunc(want, func(w any) bool { return equal(p.Of, w) }) {
				all = append(all, found{f, p})
			}
		}
	}
	switch len(all) {
	case 0:
		return Plan{}, refuse("no file in RENDER_VALUES%s holds the rule %q of group %q as data, with its %s, as it renders: nothing is added, so write it where it is", label(m.env), c.Name, c.Group, c.Field)
	case 1:
		p := all[0]
		return Plan{File: p.file, Key: p.place.Key, Kind: string(c.kind()), Value: c.Value, Line: p.place.Line, Content: string(p.place.Data)}, nil
	}
	return Plan{}, refuse("RENDER_VALUES%s holds the rule %q of group %q as data %d times, so which to write is not known", label(m.env), c.Name, c.Group, len(all))
}

// sought is the field a change writes, as the rule renders it now.
func sought(c Change, m match) (rules.Sought, error) {
	s := rules.Sought{Name: c.Name, Group: c.Group, Field: c.Field, Value: c.Value, Bound: c.Bound}
	if s.Field != "threshold" {
		return s, nil
	}
	for _, b := range m.rule.Bounds() {
		if b.At == s.Bound {
			s.Before = b.Value
			return s, nil
		}
	}
	return s, refuse("the rule as built has no number where the proposal changes one")
}
