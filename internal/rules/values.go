package rules

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Setting one key of a YAML values file in place, as rule files are edited
// (edit.go): the tree says where the key is, the text is changed there, and
// what was written is read back and held to the tree with that one value
// changed (docs/design/rendered-changes.md).

// ValueKind is what a value set in a values file is.
type ValueKind string

const (
	// DurationValue is a Prometheus duration, such as 15m.
	DurationValue ValueKind = "duration"
	// NumberValue is a finite number, such as 0.05.
	NumberValue ValueKind = "number"
)

// MaxValuesFile is the largest values file edited.
const MaxValuesFile = 4 << 20

var (
	durationValue = regexp.MustCompile(`^[0-9]{1,9}(ms|s|m|h|d|w|y)$`)
	numberValue   = regexp.MustCompile(`^-?[0-9]{1,30}(\.[0-9]{1,30})?([eE][+-]?[0-9]{1,3})?$`)
	// valueKey is one key of a path, as a template's .Values.a.b names it.
	valueKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
)

// CheckValue reports whether value is one of kind, written so that nothing
// in it can be read as anything but that: a duration, or a number.
func CheckValue(kind ValueKind, value string) error {
	switch kind {
	case DurationValue:
		if durationValue.MatchString(value) {
			return nil
		}
		return fmt.Errorf("%q is not a duration such as 15m", value)
	case NumberValue:
		if numberValue.MatchString(value) {
			if f, err := strconv.ParseFloat(value, 64); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
				return nil
			}
		}
		return fmt.Errorf("%q is not a number", value)
	}
	return fmt.Errorf("a value is a duration or a number, not %q", kind)
}

// ValuePath is a values key, such as alerts.checkout.for, as its keys.
func ValuePath(key string) ([]string, error) {
	path := strings.Split(key, ".")
	if len(path) > 20 {
		return nil, fmt.Errorf("the key %q is more than 20 keys deep", key)
	}
	for _, k := range path {
		if !valueKey.MatchString(k) {
			return nil, fmt.Errorf("the key %q: want keys of letters, digits and _, separated by dots", key)
		}
	}
	return path, nil
}

// errNotValues is a values file a key can't be set in by editing it.
var errNotValues = errors.New("the value can't be written into this file")

func notValues(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{errNotValues}, args...)...)
}

// values is a values file read: one document, a mapping at its top or
// nothing.
type values struct {
	lines []string
	root  *yaml.Node // the mapping, nil for a file of no keys
	eol   string
}

func readValues(data []byte) (values, error) {
	v := values{lines: strings.SplitAfter(string(data), "\n"), eol: "\n"}
	if len(data) > MaxValuesFile {
		return v, notValues("it is more than %d bytes", MaxValuesFile)
	}
	// YAML also ends a line at a lone CR, NEL, LS and PS: the lines here
	// wouldn't be the tree's.
	if bytes.Count(data, []byte("\r")) != bytes.Count(data, []byte("\r\n")) || bytes.ContainsAny(data, "\u0085\u2028\u2029") {
		return v, notValues("it has line breaks other than LF and CRLF")
	}
	if bytes.Contains(data, []byte("\r\n")) {
		v.eol = "\r\n"
	}
	if err := Nodes(data); err != nil {
		return v, notValues("it isn't YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	switch err := dec.Decode(&doc); {
	case errors.Is(err, io.EOF):
		return v, nil
	case err != nil:
		return v, notValues("it isn't YAML")
	}
	var more yaml.Node
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return v, notValues("it holds more than one YAML document, and Helm reads the first")
	}
	if len(doc.Content) == 0 {
		return v, nil
	}
	root := doc.Content[0]
	switch {
	case root.Kind == yaml.MappingNode:
		v.root = root
	case root.Kind == yaml.ScalarNode && root.Tag == "!!null":
	default:
		return v, notValues("its top is not a mapping")
	}
	return v, nil
}

// find walks path from the root: the node of each key found, and the value
// reached, nil when the path isn't set; deepest is the last mapping (or
// null value) reached, its key, and how many of path's keys lead to it.
type valuesFound struct {
	value   *yaml.Node
	key     *yaml.Node // value's key
	in      *yaml.Node // the deepest mapping or null value on the path
	inKey   *yaml.Node // its key, nil for the root
	reached int        // keys of path that lead to in
}

func (v values) find(path []string) (valuesFound, error) {
	f := valuesFound{in: v.root}
	m := v.root
	for i, k := range path {
		if m == nil {
			return f, nil
		}
		var at, key *yaml.Node
		merged := false
		for j := 0; j+1 < len(m.Content); j += 2 {
			switch name := m.Content[j]; {
			case name.Value == "<<":
				merged = true
			case name.Value == k:
				if at != nil {
					return f, notValues("the key %q is there twice", strings.Join(path[:i+1], "."))
				}
				key, at = name, m.Content[j+1]
			}
		}
		switch {
		case at == nil && merged:
			return f, notValues("%q may come from a merged mapping (<<)", strings.Join(path[:i+1], "."))
		case at == nil:
			return f, nil
		case at.Kind == yaml.AliasNode || at.Anchor != "":
			return f, notValues("%q is anchored or an alias: a change to it would change another", strings.Join(path[:i+1], "."))
		case i == len(path)-1:
			f.value, f.key = at, key
			return f, nil
		case at.Kind == yaml.MappingNode:
			m = at
		case at.Kind == yaml.ScalarNode && at.Tag == "!!null":
			f.in, f.inKey, f.reached = at, key, i+1
			return f, nil
		default:
			return f, notValues("%q is not a mapping", strings.Join(path[:i+1], "."))
		}
		f.in, f.inKey, f.reached = m, key, i+1
	}
	return f, nil
}

// SetsValue reports whether the values file data sets the key path, to
// anything.
func SetsValue(data []byte, path []string) (bool, error) {
	v, err := readValues(data)
	if err != nil {
		return false, err
	}
	f, err := v.find(path)
	if err != nil {
		return false, err
	}
	return f.value != nil, nil
}

// SetValue is the values file data with the key path set to value, a value
// of kind: the value written where the old one is, in the old one's quoting
// when it was quoted; with add, a key the file doesn't set is added, under
// the deepest mapping of the path that it has. added says whether it was.
// What it gives is read back: the same file but for that one value.
func SetValue(data []byte, path []string, kind ValueKind, value string, add bool) (out []byte, added bool, err error) {
	if err := CheckValue(kind, value); err != nil {
		return nil, false, err
	}
	if len(path) == 0 {
		return nil, false, notValues("no key")
	}
	bom := bytes.HasPrefix(data, []byte("\ufeff"))
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	v, err := readValues(data)
	if err != nil {
		return nil, false, err
	}
	f, err := v.find(path)
	if err != nil {
		return nil, false, err
	}
	token := value
	switch {
	case f.value != nil:
		out, token, err = v.replace(f, value)
	case !add:
		return nil, false, notValues("it doesn't set %q", strings.Join(path, "."))
	default:
		out, err = v.insert(f, path, token)
		added = true
	}
	if err != nil {
		return nil, false, err
	}
	if err := checkSet(data, out, path, token); err != nil {
		return nil, false, err
	}
	if bom {
		out = append([]byte("\ufeff"), out...)
	}
	return out, added, nil
}

// replace writes value in place of the scalar found, keeping its quoting;
// token is what was written.
func (v values) replace(f valuesFound, value string) ([]byte, string, error) {
	n := f.value
	if n.Kind != yaml.ScalarNode {
		return nil, "", notValues("what it sets is a mapping or a list, not one value")
	}
	token := value
	switch n.Style {
	case yaml.DoubleQuotedStyle:
		token = `"` + value + `"`
	case yaml.SingleQuotedStyle:
		token = "'" + value + "'"
	case 0:
	default:
		return nil, "", notValues("it is written as a block or with a tag")
	}
	lines := append([]string(nil), v.lines...)
	// An empty value (key:) has no place of its own: after the key's colon.
	if n.Tag == "!!null" && n.Value == "" {
		at := f.key.Line - 1
		if at < 0 || at >= len(lines) {
			return nil, "", errNotValues
		}
		l := lines[at]
		end := strings.TrimRight(l, "\r\n")
		colon := strings.Index(end, ":")
		if colon < 0 || strings.TrimSpace(stripComment(end[colon+1:])) != "" {
			return nil, "", notValues("its empty value is written over more than one line")
		}
		lines[at] = l[:colon+1] + " " + token + l[colon+1:]
		return []byte(strings.Join(lines, "")), token, nil
	}
	at, start := n.Line-1, n.Column-1
	var end int
	if at < 0 || at >= len(lines) || start < 0 || start >= len(lines[at]) {
		return nil, "", errNotValues
	}
	l := lines[at]
	// Spaces before a comment stay as they were.
	end = start + len(strings.TrimRight(l[start:scalarEnd(l, start)], " \t"))
	lines[at] = l[:start] + token + l[end:]
	return []byte(strings.Join(lines, "")), token, nil
}

// stripComment is a line's rest without a comment after it.
func stripComment(s string) string {
	if i := strings.Index(s, "#"); i >= 0 && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
		return s[:i]
	}
	return s
}

// quoteKey is a key as YAML 1.1 and 1.2 both read it as a string.
func quoteKey(k string) string {
	switch strings.ToLower(k) {
	case "y", "n", "yes", "no", "on", "off", "true", "false", "null":
		return `"` + k + `"`
	}
	return k
}

// insert adds the keys of path past what the file has, under the deepest
// mapping (or empty value) it has of it.
func (v values) insert(f valuesFound, path []string, token string) ([]byte, error) {
	rest := path[f.reached:]
	var indent, after int // the new keys' indentation, and the line they follow
	switch {
	case v.root == nil:
		indent, after = 0, len(v.lines)-1
	case f.in.Kind == yaml.MappingNode:
		if f.in.Style&yaml.FlowStyle != 0 || len(f.in.Content) == 0 {
			return nil, notValues("the mapping it would go in is written in braces")
		}
		indent = f.in.Content[0].Column - 1
		after = v.lastLine(f.in, indent)
	default: // an empty value
		if f.inKey == nil {
			return nil, errNotValues
		}
		indent = f.inKey.Column - 1 + 2
		after = f.inKey.Line - 1
		if after < 0 || after >= len(v.lines) {
			return nil, errNotValues
		}
		l := strings.TrimRight(v.lines[after], "\r\n")
		if colon := strings.Index(l, ":"); colon < 0 || strings.TrimSpace(stripComment(l[colon+1:])) != "" {
			return nil, notValues("the mapping it would go in is written as a value")
		}
	}
	var add []string
	for i, k := range rest {
		line := strings.Repeat(" ", indent+2*i) + quoteKey(k) + ":"
		if i == len(rest)-1 {
			line += " " + token
		}
		add = append(add, line+v.eol)
	}
	lines := append([]string(nil), v.lines...)
	// A file that ends without a line break gets one before the new lines.
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	after = min(after, len(lines)-1)
	if after >= 0 && !strings.HasSuffix(lines[after], "\n") {
		lines[after] += v.eol
	}
	out := append(append(append([]string(nil), lines[:after+1]...), add...), lines[after+1:]...)
	return []byte(strings.Join(out, "")), nil
}

// lastLine is the last line of the mapping m, whose keys are indented by
// indent: past its deepest node, the lines indented as far as its keys or
// further, comments and blank lines after the last of them left after.
func (v values) lastLine(m *yaml.Node, indent int) int {
	end := deepest(m)
	for l := end + 1; l < len(v.lines); l++ {
		t := strings.TrimRight(v.lines[l], "\r\n")
		if blankOrComment(t) {
			continue
		}
		if leading(t) < indent {
			break
		}
		end = l
	}
	return end
}

// checkSet holds after to before with path set to token and nothing else
// changed, both read as YAML.
func checkSet(before, after []byte, path []string, token string) error {
	a, err := decodeAll(before)
	if err != nil {
		return errNotValues
	}
	b, err := decodeAll(after)
	if err != nil || len(b) != 1 {
		return errNotValues
	}
	var want any
	if err := yaml.Unmarshal([]byte(token), &want); err != nil {
		return errNotValues
	}
	var top map[string]any
	if len(a) == 1 {
		m, ok := a[0].(map[string]any)
		if !ok && a[0] != nil {
			return errNotValues
		}
		top = m
	} else if len(a) != 0 {
		return errNotValues
	}
	if top == nil {
		top = map[string]any{}
	}
	m := top
	for _, k := range path[:len(path)-1] {
		next, ok := m[k].(map[string]any)
		if !ok {
			if m[k] != nil {
				return errNotValues
			}
			next = map[string]any{}
			m[k] = next
		}
		m = next
	}
	m[path[len(path)-1]] = want
	if !reflect.DeepEqual(top, b[0]) {
		return errNotValues
	}
	return nil
}
