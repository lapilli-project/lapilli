// Package rendered finds where a rendered alert rule's for or threshold is
// set in the values its template reads, and holds a render with that value
// changed to the render without (docs/design/rendered-changes.md).
package rendered

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// MaxTemplate is the largest template read.
const MaxTemplate = 1 << 20

// ref is a template's one action that names a value, and nothing that could
// make something else of it: {{ .Values.a.b }}, with a default of a literal,
// quote or squote.
var ref = regexp.MustCompile(`^\{\{-?\s*\$?\.Values((?:\.[A-Za-z_][A-Za-z0-9_]{0,62})+)` +
	`(?:\s*\|\s*default\s+(?:"[^"{}|\\]*"|'[^'{}|\\]*'|-?[0-9.]+))?` +
	`(?:\s*\|\s*s?quote)?\s*-?\}\}$`)

// dig is ref for a value read with dig, as kube-prometheus-stack reads a
// rule's customRules: {{ dig "Name" "for" "15m" .Values.customRules }},
// whose value is customRules.Name.for.
var dig = regexp.MustCompile(`^\{\{-?\s*dig((?:\s+"[A-Za-z_][A-Za-z0-9_]{0,62}")+)` +
	`\s+(?:"[^"{}|\\]*"|-?[0-9.]+)\s+\$?\.Values((?:\.[A-Za-z_][A-Za-z0-9_]{0,62})+)` +
	`(?:\s*\|\s*s?quote)?\s*-?\}\}$`)

// action is a template action on one line, its strings read as strings.
var action = regexp.MustCompile("\\{\\{(?:\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`|[^}\"`]|\\}[^}])*\\}\\}")

// alertLine is a line that starts a rule: - alert: NAME.
var alertLine = regexp.MustCompile(`^( *)- +alert:[ \t]+(.*)$`)

// fieldLine is a key of a mapping and what follows it on its line.
var fieldLine = regexp.MustCompile(`^( *)(for|expr):(?:[ \t]+(.*))?$`)

// block is a rule as its template writes it: the lines of - alert: NAME and
// those indented under it.
type block struct {
	lines []string
	first int // the template's line number of lines[0], from 1
	key   int // the column the rule's keys are written at
}

// refused is why a rule can't be traced or changed: said to the person,
// not a fault of the run.
type refused struct{ why string }

func (r refused) Error() string { return r.why }

func refuse(format string, args ...any) error { return refused{fmt.Sprintf(format, args...)} }

// Refused reports whether err says the change is for a person.
func Refused(err error) bool {
	var r refused
	return errors.As(err, &r)
}

// scalarText is a YAML scalar as its line writes it, without quotes around
// it or a comment after it; ok is false for one this doesn't read.
func scalarText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if q := s[0]; q == '"' || q == '\'' {
		// The closing quote is the last one outside the template's actions.
		masked := action.ReplaceAllStringFunc(s, func(a string) string { return strings.Repeat("_", len(a)) })
		end := strings.IndexByte(masked[1:], q)
		if end < 0 {
			return "", false
		}
		rest := strings.TrimSpace(s[end+2:])
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return "", false
		}
		return s[1 : end+1], true
	}
	masked := action.ReplaceAllStringFunc(s, func(a string) string { return strings.Repeat("_", len(a)) })
	if i := strings.Index(masked, " #"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s, true
}

// skipped reports whether a line says nothing of the YAML's shape: blank, a
// comment, or template actions alone.
func skipped(l string) bool {
	t := strings.TrimSpace(l)
	if t == "" || strings.HasPrefix(t, "#") {
		return true
	}
	return strings.HasPrefix(t, "{{") && strings.TrimSpace(action.ReplaceAllString(t, "")) == ""
}

func indent(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

// ruleBlock is the block of the rule named name, which the template must
// write once, with the name as it is.
func ruleBlock(template []byte, name string) (block, error) {
	if len(template) > MaxTemplate {
		return block{}, refuse("the template is more than %d bytes", MaxTemplate)
	}
	lines := strings.Split(strings.ReplaceAll(string(template), "\r\n", "\n"), "\n")
	var found []block
	for i, l := range lines {
		m := alertLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if got, ok := scalarText(m[2]); !ok || got != name {
			continue
		}
		dash := len(m[1])
		end := i + 1
		for end < len(lines) && (skipped(lines[end]) || indent(lines[end]) > dash) {
			end++
		}
		found = append(found, block{lines: lines[i:end], first: i + 1, key: strings.Index(l, "alert:")})
	}
	switch len(found) {
	case 0:
		return block{}, refuse("the template writes no line \"- alert: %s\"", name)
	case 1:
		return found[0], nil
	}
	return block{}, refuse("the template writes \"- alert: %s\" %d times", name, len(found))
}

// field is where the block writes the rule's key: the line it starts on
// (from the block's first, 0) and what follows the key there.
func (b block) field(name string) (at int, rest string, err error) {
	at = -1
	for i, l := range b.lines {
		m := fieldLine.FindStringSubmatch(l)
		if m == nil || m[2] != name || len(m[1]) != b.key {
			continue
		}
		if at >= 0 {
			return 0, "", refuse("the template writes the rule's %s twice", name)
		}
		at, rest = i, m[3]
	}
	if at < 0 {
		return 0, "", refuse("the template writes no %s for the rule", name)
	}
	return at, rest, nil
}

// valuesKey is the values key an action names, or "" for one that is
// anything but a value.
func valuesKey(a string) string {
	if m := dig.FindStringSubmatch(a); m != nil {
		key := strings.TrimPrefix(m[2], ".")
		for _, k := range strings.Fields(m[1]) {
			key += "." + strings.Trim(k, `"`)
		}
		return key
	}
	m := ref.FindStringSubmatch(a)
	if m == nil {
		return ""
	}
	return strings.TrimPrefix(m[1], ".")
}

// forKey is the values key the block's for is, and the line it is on.
func forKey(b block) (key string, line int, err error) {
	at, rest, err := b.field("for")
	if err != nil {
		return "", b.first, err
	}
	line = b.first + at
	text, ok := scalarText(rest)
	if !ok {
		return "", line, refuse("its for isn't one value written on its line")
	}
	if key = valuesKey(text); key == "" {
		return "", line, refuse("its for is not one {{ .Values.… }} and nothing else, so it isn't traced to a values key")
	}
	return key, line, nil
}

// sentinel is the number standing for the i-th value an expr reads: one no
// rule compares with, exact as a float.
func sentinel(i int) float64 { return float64(9007000000000 + i) }

// templateExpr is the block's expr with each value it reads standing as a
// number (sentinel), and every other action as a word; keys are the values
// keys, in the order of their numbers.
func templateExpr(b block) (expr string, keys []string, line int, err error) {
	at, rest, err := b.field("expr")
	if err != nil {
		return "", nil, b.first, err
	}
	line = b.first + at
	text := strings.TrimSpace(rest)
	switch {
	case strings.HasPrefix(text, "|"), strings.HasPrefix(text, ">"), text == "":
		var body []string
		for _, l := range b.lines[at+1:] {
			if strings.TrimSpace(l) == "" {
				continue
			}
			if indent(l) <= b.key {
				break
			}
			body = append(body, strings.TrimSpace(l))
		}
		if len(body) == 0 {
			return "", nil, line, refuse("its expr isn't written in the rule's block")
		}
		text = strings.Join(body, "\n")
	default:
		t, ok := scalarText(text)
		if !ok {
			return "", nil, line, refuse("its expr isn't one value this reads")
		}
		text = t
	}
	text = action.ReplaceAllStringFunc(text, func(a string) string {
		if key := valuesKey(a); key != "" && len(keys) < 100 {
			keys = append(keys, key)
			return fmt.Sprintf("%.0f", sentinel(len(keys)-1))
		}
		return "another_action"
	})
	return text, keys, line, nil
}
