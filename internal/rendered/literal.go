package rendered

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"lapilli.dev/internal/rules"
)

// A for written as text in a template has no values key to write. Which line
// sets a rule's for isn't read from the template: each line that could is
// given a duration of its own, the chart is rendered with them, and the
// rule's for says which line it reads (docs/design/rendered-changes.md,
// "A for written in a template").

// maxCandidates is the most lines of a template tried at once.
const maxCandidates = 200

// probeSeconds is where the durations standing for the lines start: one no
// rule is likely to wait, and those a render's rules do are passed over.
const probeSeconds = 7000001

// literalFor is a line that is for: and one duration: what is before the
// duration, a quote, the duration, a quote, and a comment or nothing.
var literalFor = regexp.MustCompile(`^([ \t]*(?:-[ \t]+)?for:[ \t]+)(["']?)((?:[0-9]{1,9}(?:ms|s|m|h|d|w|y))+)(["']?)((?:[ \t]+#.*|[ \t]*))$`)

var durationPart = regexp.MustCompile(`[0-9]+(?:ms|s|m|h|d|w|y)`)

// Probe is a template with each line that could set the rule's for given a
// duration of its own.
type Probe struct {
	File    string `json:"file"`
	Content string `json:"content"`
}

// candidate is a line that writes the duration the rule waits: line lines[at]
// is head, the duration, and tail.
type candidate struct {
	at         int
	head, tail string
	probe      time.Duration
}

// literals are the template that renders the rule, its lines and those of
// them that write the rule's for.
type literals struct {
	file  string
	lines []string
	found []candidate
	old   time.Duration
}

// with is the template with c's duration set to value, and every other byte
// as it was.
func (l literals) with(c candidate, value string) string {
	out := slices.Clone(l.lines)
	out[c.at] = c.head + value + c.tail
	return strings.Join(out, "")
}

// probed is the template with each candidate's duration its probe.
func (l literals) probed() string {
	out := slices.Clone(l.lines)
	for _, c := range l.found {
		out[c.at] = c.head + rules.Duration(c.probe) + c.tail
	}
	return strings.Join(out, "")
}

// parts is a duration as Prometheus writes one, 1h30m too.
func parts(s string) (time.Duration, bool) {
	var sum time.Duration
	for _, p := range durationPart.FindAllString(s, -1) {
		d, err := duration(p)
		if err != nil || d > 1<<62-sum {
			return 0, false
		}
		sum += d
	}
	return sum, true
}

// usedFors are the durations the rules of every environment wait.
func usedFors(in Input) (map[time.Duration]bool, error) {
	used := map[time.Duration]bool{}
	for _, e := range in.Envs {
		docs, err := readOutput(e.Before)
		if err != nil {
			return nil, err
		}
		for _, d := range docs {
			rs, err := rules.Parse(d.data)
			if err != nil {
				continue
			}
			for _, r := range rs {
				used[r.For] = true
			}
		}
	}
	return used, nil
}

// literalsOf finds the one template that renders the rule, which must be one
// of those allowed, and its lines that write the rule's for.
func literalsOf(in Input, matches []match) (literals, error) {
	var l literals
	for _, m := range matches {
		file, err := templateFile(in.Repo, m.source)
		if err != nil {
			return l, err
		}
		if l.file != "" && l.file != file {
			return l, refuse("the environments that render the rule do so from different templates (%s, %s)", sourceName(l.file), sourceName(file))
		}
		l.file, l.old = file, m.rule.For
	}
	if !slices.Contains(in.Templates, l.file) {
		return l, refuse("the template %s, which renders the rule, is not one of RENDER_TEMPLATES: name it there for a for written in it to be changed", sourceName(l.file))
	}
	data, err := repoFile(in.Repo, l.file, MaxTemplate)
	if err != nil {
		return l, refuse("the template %s can't be read: %v", sourceName(l.file), err)
	}
	// It is written back from JSON, which keeps only text.
	if !utf8.Valid(data) {
		return l, refuse("the template %s isn't UTF-8 text", sourceName(l.file))
	}
	used, err := usedFors(in)
	if err != nil {
		return l, err
	}
	l.lines = strings.SplitAfter(string(data), "\n")
	n := probeSeconds
	for i, line := range l.lines {
		text := strings.TrimRight(line, "\r\n")
		if strings.Contains(text, "{{") {
			continue
		}
		g := literalFor.FindStringSubmatch(text)
		if g == nil || g[2] != g[4] {
			continue
		}
		if d, ok := parts(g[3]); !ok || d != l.old {
			continue
		}
		for used[time.Duration(n)*time.Second] {
			n++
		}
		if len(l.found) == maxCandidates {
			return l, refuse("the template %s writes the rule's for, %s, on more than %d lines", sourceName(l.file), rules.Duration(l.old), maxCandidates)
		}
		l.found = append(l.found, candidate{at: i, head: g[1] + g[2], tail: g[4] + g[5] + line[len(text):], probe: time.Duration(n) * time.Second})
		n++
	}
	if len(l.found) == 0 {
		return l, refuse("the rule's for isn't literal in the template %s: no line of it is \"for: %s\"", sourceName(l.file), rules.Duration(l.old))
	}
	return l, nil
}

// literalInput is what the two steps of the template's way take.
func literalInput(in Input, after bool) ([]match, literals, error) {
	if err := in.check(after); err != nil {
		return nil, literals{}, err
	}
	if in.Change.Field != "for" {
		return nil, literals{}, refuse("only a for is written in a template")
	}
	matches, err := find(in)
	if err != nil {
		return nil, literals{}, err
	}
	l, err := literalsOf(in, matches)
	return matches, l, err
}

// MakeProbe finds the template that renders the rule and gives each line of
// it that could set the rule's for a duration of its own.
func MakeProbe(in Input) (Probe, error) {
	_, l, err := literalInput(in, false)
	if err != nil {
		return Probe{}, err
	}
	return Probe{File: l.file, Content: l.probed()}, nil
}

// MakeLine reads what was rendered with the probe (each environment's After):
// the rule's for there says which line it reads.
func MakeLine(in Input) (Plan, error) {
	matches, l, err := literalInput(in, true)
	if err != nil {
		return Plan{}, err
	}
	var line candidate
	for i, m := range matches {
		c, err := lineOf(m, l)
		if err != nil {
			return Plan{}, err
		}
		if i > 0 && c.at != line.at {
			return Plan{}, refuse("the environments that render the rule set it on different lines of %s (%d, %d)", sourceName(l.file), line.at+1, c.at+1)
		}
		line = c
	}
	return Plan{File: l.file, Key: "for", Kind: string(rules.DurationValue), Value: in.Change.Value, Template: l.file, Line: line.at + 1,
		Content: l.with(line, in.Change.Value), Literal: true}, nil
}

// lineOf is the candidate m's rule reads, by its for in the probe's render
// at the place it had before.
func lineOf(m match, l literals) (candidate, error) {
	docs, err := readOutput(m.env.After)
	if err != nil {
		return candidate{}, err
	}
	none := refuse("the rule's for isn't set by a literal on a line of the template %s", sourceName(l.file))
	if m.doc >= len(docs) || docs[m.doc].source != m.source {
		return candidate{}, none
	}
	rs, err := rules.Parse(docs[m.doc].data)
	if err != nil || m.index >= len(rs) || rs[m.index].Name != m.rule.Name || rs[m.index].Group != m.rule.Group {
		return candidate{}, none
	}
	i := slices.IndexFunc(l.found, func(c candidate) bool { return c.probe == rs[m.index].For })
	if i < 0 {
		return candidate{}, none
	}
	return l.found[i], nil
}
