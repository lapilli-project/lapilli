package rules

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Where a file of a kustomization may write a rule's for or expr: a rule in
// a resource or a strategic merge patch, the value of a JSON 6902 patch's
// add or replace, and either inside a block of YAML in a string. Which of
// them sets what is built isn't worked out here: each is tried, and the
// build says (docs/design/rendered-changes.md).

// Sought is the field looked for.
type Sought struct {
	Name, Group string
	Field       string // "for" or "threshold"
	Value       string // the new for, or the new number
	Bound       int    // threshold: which of the expr's numbers
	Before      float64
}

// WritePlace is one place of a file that writes the field, and the file with
// the new value written there.
type WritePlace struct {
	Key  string
	Line int
	Data []byte
	// Of is the mapping the field is in, as the file has it now.
	Of any
}

// MaxWritePlaces is the most places of a file that are tried, whether or
// not writing there works: each try reads the whole file again.
const MaxWritePlaces = 20

var errTooMany = notValues("it writes the field in more than %d places", MaxWritePlaces)

var patchPath = regexp.MustCompile(`/rules/(?:[0-9]+|-)/(for|expr)$`)

// WritePlaces are the places of data that write what s seeks,
// MaxWritePlaces at most: a file with more, or with YAML aliases, is
// refused.
func WritePlaces(data []byte, s Sought) ([]WritePlace, error) {
	if len(data) > MaxValuesFile {
		return nil, notValues("it is more than %d bytes", MaxValuesFile)
	}
	switch s.Field {
	case "for":
		if err := CheckValue(DurationValue, s.Value); err != nil {
			return nil, err
		}
	case "threshold":
		if err := CheckValue(NumberValue, s.Value); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("a for or a threshold, not %q", s.Field)
	}
	if bytes.Count(data, []byte("\r")) != bytes.Count(data, []byte("\r\n")) || bytes.ContainsAny(data, "\u0085  ") {
		return nil, notValues("it has line breaks other than LF and CRLF")
	}
	return writePlaces(data, s, "", 0, new(int))
}

func writePlaces(data []byte, s Sought, group string, depth int, tries *int) ([]WritePlace, error) {
	// What the file reads as now, once for every try. Aliases are refused:
	// what they repeat is walked and compared again each time.
	before, err := DecodeYAML(NoAliases(context.Background()), data)
	if err != nil {
		return nil, notValues("it isn't YAML this edits, as one with aliases isn't")
	}
	w := placer{s: s, before: before, lines: strings.SplitAfter(string(data), "\n"), depth: depth, tries: tries}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for i := 0; ; i++ {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			if *w.tries > MaxWritePlaces {
				return nil, errTooMany
			}
			return w.out, nil
		}
		if err != nil {
			return nil, notValues("it isn't YAML")
		}
		if err := w.walk(&doc, []any{i}, group, 0); err != nil {
			return nil, err
		}
	}
}

type placer struct {
	s      Sought
	before []any
	lines  []string
	depth  int  // blocks of YAML within one another
	tries  *int // places tried, in the file and the blocks within it
	out    []WritePlace
}

func (w *placer) walk(n *yaml.Node, path []any, group string, deep int) error {
	if deep > 100 || *w.tries > MaxWritePlaces {
		return nil
	}
	field := "for"
	if w.s.Field == "threshold" {
		field = "expr"
	}
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			if err := w.walk(c, path, group, deep+1); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			if err := w.walk(c, append(path[:len(path):len(path)], i), group, deep+1); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		at := func(k string) []any { return append(path[:len(path):len(path)], k) }
		if g := value(n, "name"); g != nil && value(n, "rules") != nil {
			group = g.Value
		}
		if a := value(n, "alert"); a != nil && a.Value == w.s.Name && (group == "" || group == w.s.Group) {
			if f := value(n, field); f != nil {
				w.try(f, at(field))
			}
		}
		if op, p := value(n, "op"), value(n, "path"); op != nil && p != nil && (op.Value == "add" || op.Value == "replace") {
			if m := patchPath.FindStringSubmatch(p.Value); m != nil && m[1] == field {
				if v := value(n, "value"); v != nil {
					w.try(v, at("value"))
				}
			}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := w.walk(n.Content[i+1], at(n.Content[i].Value), group, deep+1); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		// A block of YAML: an inline patch, a ConfigMap's rule file.
		if n.Style != yaml.LiteralStyle || w.depth > 1 || n.Anchor != "" ||
			!strings.Contains(n.Value, "alert:") && !strings.Contains(n.Value, "op:") {
			return nil
		}
		inner, err := writePlaces([]byte(n.Value), w.s, group, w.depth+1, w.tries)
		if errors.Is(err, errTooMany) {
			return err
		}
		if err != nil {
			return nil // text that isn't YAML writes nothing
		}
		for _, p := range inner {
			out, err := replaceBlock(w.lines, n, string(p.Data))
			if err != nil {
				continue
			}
			w.add(out, path, string(p.Data), pathKey(path)+"."+p.Key, n.Line+p.Line, p.Of)
		}
	}
	return nil
}

// try writes the new value in place of the scalar at path.
func (w *placer) try(n *yaml.Node, path []any) {
	if n.Kind != yaml.ScalarNode || n.Anchor != "" || n.Line-1 >= len(w.lines) || *w.tries > MaxWritePlaces {
		return
	}
	text := w.s.Value
	if w.s.Field == "threshold" {
		r := Rule{Expr: n.Value}
		bs := r.Bounds()
		var b *Bound
		for i := range bs {
			if bs[i].At == w.s.Bound && bs[i].Value == w.s.Before {
				b = &bs[i]
			}
		}
		v, err := strconv.ParseFloat(w.s.Value, 64)
		if b == nil || err != nil {
			return
		}
		text = r.WithBound(*b, v).Expr
	}
	if text == n.Value {
		return
	}
	if *w.tries++; *w.tries > MaxWritePlaces {
		return
	}
	var out []byte
	switch n.Style {
	case yaml.LiteralStyle:
		var err error
		if out, err = replaceBlock(w.lines, n, text); err != nil {
			return
		}
		if !strings.HasSuffix(text, "\n") && strings.HasSuffix(n.Value, "\n") {
			text += "\n"
		}
	case 0, yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle, yaml.FlowStyle:
		token := text
		switch n.Style {
		case yaml.DoubleQuotedStyle:
			token = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
		case yaml.SingleQuotedStyle:
			token = "'" + strings.ReplaceAll(text, "'", "''") + "'"
		}
		if strings.ContainsAny(token, "\r\n") {
			return
		}
		lines := append([]string(nil), w.lines...)
		l, start := lines[n.Line-1], n.Column-1
		if start < 0 || start >= len(l) {
			return
		}
		end := start + len(strings.TrimRight(l[start:scalarEnd(l, start)], " \t\r\n"))
		lines[n.Line-1] = l[:start] + token + l[end:]
		out = []byte(strings.Join(lines, ""))
	default:
		return
	}
	w.add(out, path, text, pathKey(path), n.Line, nil)
}

// add keeps a place whose new file reads as the old with the one string at
// path changed to text.
// of is the mapping the field is in when the string at path is a block of
// YAML holding it, nil when the string is the field itself.
func (w *placer) add(out []byte, path []any, text, key string, line int, of any) {
	after, err := decodeAll(out)
	if err != nil || len(w.before) != len(after) || len(path) < 2 {
		return
	}
	doc := path[0].(int)
	got, ok := lookup(after[doc], path[1:])
	if !ok || got != any(text) {
		return
	}
	was, ok := lookup(w.before[doc], path[1:])
	if !ok || !assign(w.before[doc], path[1:], got) {
		return
	}
	same := reflect.DeepEqual(w.before, after)
	assign(w.before[doc], path[1:], was)
	if !same {
		return
	}
	if of == nil {
		of, _ = lookup(w.before[doc], path[1:len(path)-1])
	}
	w.out = append(w.out, WritePlace{Key: key, Line: line, Data: out, Of: of})
}

func lookup(v any, path []any) (any, bool) {
	for _, k := range path {
		switch x := v.(type) {
		case map[string]any:
			s, ok := k.(string)
			if !ok {
				return nil, false
			}
			if v, ok = x[s]; !ok {
				return nil, false
			}
		case []any:
			i, ok := k.(int)
			if !ok || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func assign(v any, path []any, to any) bool {
	parent, ok := lookup(v, path[:len(path)-1])
	if !ok {
		return false
	}
	switch x := parent.(type) {
	case map[string]any:
		x[path[len(path)-1].(string)] = to
	case []any:
		x[path[len(path)-1].(int)] = to
	default:
		return false
	}
	return true
}

var keyChar = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// pathKey is a path as a message and a pull request say it, of a document
// after the first too: spec.groups[0].rules[1].for.
func pathKey(path []any) string {
	var b strings.Builder
	if i, _ := path[0].(int); i > 0 {
		fmt.Fprintf(&b, "document[%d]", i)
	}
	for _, k := range path[1:] {
		switch x := k.(type) {
		case int:
			fmt.Fprintf(&b, "[%d]", x)
		case string:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(keyChar.ReplaceAllString(x, "_"))
		}
	}
	if b.Len() > 200 {
		return b.String()[b.Len()-200:]
	}
	return b.String()
}
