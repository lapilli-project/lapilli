package rules

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// A Metric is a series selector's metric as an expression reads it: its
// name, and the labels it asks for by equality (job="api"). A matcher that
// isn't an equality (!=, =~, !~) tells nothing of which series are read, as
// far as telling two selectors apart goes (Shared), and is left out.
type Metric struct {
	Name string
	Eq   map[string]string
}

// key is the metric as one string, for telling whether two are the same.
func (m Metric) key() string {
	var b strings.Builder
	b.WriteString(m.Name)
	for _, k := range slices.Sorted(maps.Keys(m.Eq)) {
		b.WriteString("\x00" + k + "\x00" + m.Eq[k])
	}
	return b.String()
}

// readBudget is how many recorded series one call of Expr or Rule follows
// to what they read, in all. Recording rules that read each other form a
// tree as wide as the recordings of a name multiply ten deep; a real set of
// rules reads a few dozen series at most, so a few thousand is room for
// hundreds of recordings and never a noticeable time, and what needs more is
// not read: the call says none, as for an expression that doesn't read, never
// a part of it.
const readBudget = 4096

// budget is what is left of readBudget in one call; over says it ran out.
type budget struct {
	left int
	over bool
}

// labelsKey is labels as one string, in order.
func labelsKey(l map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(l)) {
		b.WriteString(k + "\x00" + l[k] + "\x00")
	}
	return b.String()
}

// recordingDepth is how many recording rules deep a recorded series is
// followed to what it reads.
const recordingDepth = 10

// Reads works out what the metrics of an expression or a rule are, with
// the recording rules known to it: a recorded series counts as what its
// recording rule reads (Recording.Expr, in PromQL), through recording rules
// that read others, ten deep. A recording rule that is turned off, or isn't
// PromQL (RecordedLogQL, RecordedGrafana), records nothing to read through.
// A nil *Reads knows no recording rule. It is safe to use from several
// goroutines: it is not changed after it is made.
type Reads struct {
	recs   map[string][]Recording
	parsed map[string][][]Metric // by record, what each of its recording rules reads, as written
}

// NewReads knows the recording rules given; nil when none of them records
// a series that can be read through.
func NewReads(recs []Recording) *Reads {
	g := &Reads{recs: map[string][]Recording{}, parsed: map[string][][]Metric{}}
	// Recordings that say the same (a rules history holds each once for
	// every version it is in) are one: each would multiply the walk.
	seen := map[string]bool{}
	for _, r := range recs {
		if r.Record == "" || r.Expr == "" || r.Off || r.From != "" {
			continue
		}
		k := r.Record + "\x00" + r.Expr + "\x00" + labelsKey(r.Labels)
		if seen[k] {
			continue
		}
		seen[k] = true
		g.recs[r.Record] = append(g.recs[r.Record], r)
		g.parsed[r.Record] = append(g.parsed[r.Record], ExprMetrics(r.Expr))
	}
	if len(g.recs) == 0 {
		return nil
	}
	return g
}

// ExprMetrics are the metrics a PromQL expression reads, each once, in the
// order they come, built on Selectors: a selector whose name is a regular
// expression, or that has none, reads none that can be named, and
// {__name__="x"} reads x. An expression that doesn't read gives none.
func ExprMetrics(expr string) []Metric {
	sels, err := Selectors(expr)
	if err != nil {
		return nil
	}
	var out []Metric
	seen := map[string]bool{}
	for _, s := range sels {
		m, ok := metricOf(s)
		if !ok || seen[m.key()] {
			continue
		}
		seen[m.key()] = true
		out = append(out, m)
	}
	return out
}

// Expr is ExprMetrics with the recorded series read as what is recorded.
func (g *Reads) Expr(expr string) []Metric {
	ms, _, _ := g.walk(ExprMetrics(expr))
	return ms
}

// walk is expand, with the number of series it followed and whether it was
// read in full: past readBudget it gives none.
func (g *Reads) walk(ms []Metric) (out []Metric, visits int, ok bool) {
	b := &budget{left: readBudget}
	out = g.expand(ms, b)
	if b.over {
		return nil, readBudget - b.left, false
	}
	return out, readBudget - b.left, true
}

// Rule is the metrics the condition of a rule reads: of a Prometheus rule,
// its Expr; of a Grafana rule, the queries its condition uses, through the
// math, reduce, threshold and classic conditions it is built of, and not
// the queries beside it (Other, Aside, Searched). A rule that isn't PromQL
// (Logs, Cloud, Monitor, NRQL), or has no expression, reads none.
func (g *Reads) Rule(r Rule) []Metric { return g.exprs(r.condition()) }

// exprs is Expr of several expressions, what they read put together.
func (g *Reads) exprs(exprs []string) []Metric {
	var all []Metric
	for _, e := range exprs {
		all = append(all, ExprMetrics(e)...)
	}
	out, _, _ := g.walk(all)
	return out
}

// condition is the PromQL the condition of a rule is made of, as Rule reads
// it.
func (r Rule) condition() []string {
	if r.Logs != "" || r.Cloud != "" || r.Monitor != nil || r.NRQL != nil {
		return nil
	}
	if r.Graph == nil {
		return []string{r.Expr}
	}
	gr := r.Graph
	if gr.Logs != "" {
		return nil
	}
	var exprs []string
	seen := map[string]bool{}
	var walk func(ref string)
	walk = func(ref string) {
		if seen[ref] {
			return
		}
		seen[ref] = true
		if st, ok := gr.Steps[ref]; ok {
			for _, u := range st.Uses() {
				walk(u)
			}
			return
		}
		if _, ok := gr.Aside[ref]; ok {
			return
		}
		if a, ok := gr.Asks[ref]; ok {
			if !a.Logs && !a.Searched {
				exprs = append(exprs, a.Expr)
			}
			return
		}
		if q, ok := gr.Queries[ref]; ok {
			exprs = append(exprs, q)
		}
	}
	walk(gr.Cond)
	return exprs
}

// expand replaces each recorded series among ms by what its recording rule
// reads.
func (g *Reads) expand(ms []Metric, b *budget) []Metric {
	if g == nil {
		return dedupe(ms)
	}
	var out []Metric
	seen := map[string]bool{}
	for _, m := range ms {
		for _, x := range g.through(m, 0, map[string]bool{}, b) {
			if !seen[x.key()] {
				seen[x.key()] = true
				out = append(out, x)
			}
		}
	}
	return out
}

// through is what m reads: itself, or, for a recorded series, what the
// recordings of it read. A series that is its own ancestor (a cycle) or
// past recordingDepth is read as itself. A matcher on the recorded series
// is a matcher on what it reads, over the recording rule's own, except on
// a label the recording rule sets: that is the series' own, not its source's.
func (g *Reads) through(m Metric, depth int, path map[string]bool, b *budget) []Metric {
	recs := g.recs[m.Name]
	if len(recs) == 0 || depth >= recordingDepth || path[m.Name] {
		return []Metric{m}
	}
	if b.left--; b.left < 0 {
		b.over = true
		return nil
	}
	path[m.Name] = true
	defer delete(path, m.Name)
	var out []Metric
	for i, rec := range recs {
		for _, in := range g.parsed[m.Name][i] {
			for _, x := range g.through(in, depth+1, path, b) {
				eq := maps.Clone(x.Eq)
				for k, v := range m.Eq {
					if _, set := rec.Labels[k]; set {
						continue
					}
					if eq == nil {
						eq = map[string]string{}
					}
					eq[k] = v
				}
				out = append(out, Metric{Name: x.Name, Eq: eq})
			}
			if b.over {
				return nil
			}
		}
	}
	return dedupe(out)
}

// dedupe is ms with each metric once, in order.
func dedupe(ms []Metric) []Metric {
	var out []Metric
	seen := map[string]bool{}
	for _, m := range ms {
		if !seen[m.key()] {
			seen[m.key()] = true
			out = append(out, m)
		}
	}
	return out
}

// Shared are the names of the metrics a and b both read, sorted, each once:
// two selectors share a metric when their names are equal and no label has
// an equality matcher in both with different values.
func Shared(a, b []Metric) []string {
	var out []string
	for _, x := range a {
		for _, y := range b {
			if x.Name != y.Name || slices.Contains(out, x.Name) {
				continue
			}
			same := true
			for k, v := range x.Eq {
				if w, ok := y.Eq[k]; ok && w != v {
					same = false
					break
				}
			}
			if same {
				out = append(out, x.Name)
			}
		}
	}
	slices.Sort(out)
	return out
}

// metricOf reads a selector as Selectors writes it: a name, matchers in
// braces, then an offset or an @. ok is false for a selector with no name
// that can be told: none, or only a regular expression for it.
func metricOf(s string) (Metric, bool) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && isMetricByte(s[i]) {
		i++
	}
	m := Metric{Name: s[:i]}
	rest := strings.TrimLeft(s[i:], " \t\r\n")
	if !strings.HasPrefix(rest, "{") {
		return m, m.Name != ""
	}
	rest = rest[1:]
	named := m.Name != ""
	for {
		rest = strings.TrimLeft(rest, " \t\r\n,")
		if rest == "" || rest[0] == '}' {
			break
		}
		label, after, ok := matcherLabel(rest)
		if !ok {
			return Metric{}, false
		}
		rest = strings.TrimLeft(after, " \t\r\n")
		op := ""
		for _, o := range []string{"=~", "!~", "!=", "="} {
			if strings.HasPrefix(rest, o) {
				op = o
				break
			}
		}
		if op == "" {
			// A name in quotes, alone: {"http.requests"}.
			if !named && label.quoted {
				m.Name, named = label.text, true
				continue
			}
			return Metric{}, false
		}
		val, after, ok := promString(strings.TrimLeft(rest[len(op):], " \t\r\n"))
		if !ok {
			return Metric{}, false
		}
		rest = after
		switch {
		case label.text == "__name__" && op == "=":
			if !named {
				m.Name, named = val, true
			}
		case label.text == "__name__":
		case op == "=":
			if m.Eq == nil {
				m.Eq = map[string]string{}
			}
			if _, dup := m.Eq[label.text]; !dup {
				m.Eq[label.text] = val
			}
		}
	}
	return m, m.Name != ""
}

func isMetricByte(c byte) bool {
	return c == '_' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

type labelText struct {
	text   string
	quoted bool
}

// matcherLabel reads a matcher's label: a name, or a name in quotes.
func matcherLabel(s string) (labelText, string, bool) {
	if s != "" && (s[0] == '"' || s[0] == '\'' || s[0] == '`') {
		v, rest, ok := promString(s)
		return labelText{v, true}, rest, ok
	}
	i := 0
	for i < len(s) && (isMetricByte(s[i]) || s[i] == '.') {
		i++
	}
	return labelText{text: s[:i]}, s[i:], i > 0
}

// promString reads a string in "", ” or “, and what follows it.
func promString(s string) (string, string, bool) {
	if s == "" {
		return "", "", false
	}
	q := s[0]
	if q != '"' && q != '\'' && q != '`' {
		return "", "", false
	}
	for i := 1; i < len(s); i++ {
		switch {
		case s[i] == '\\' && q != '`':
			i++
		case s[i] == q:
			body := s[1:i]
			if q == '`' {
				return body, s[i+1:], true
			}
			if q == '\'' {
				body = strings.ReplaceAll(body, `\'`, `'`)
				body = strings.ReplaceAll(body, `"`, `\"`)
			}
			v, err := strconv.Unquote(`"` + body + `"`)
			if err != nil {
				return "", "", false
			}
			return v, s[i+1:], true
		}
	}
	return "", "", false
}

// An OwnSet is the rules of one version, with the recording rules its
// documents hold read as Reads has them.
type OwnSet struct {
	Reads *Reads
	Rules []Rule
}

// OwnMetricFunc is verdict.Options.OwnMetric for the sets of rules given
// (one for each version of the rules in effect) and the impact signals,
// their expressions by name ("" for the one with no name): the metrics a
// rule's condition and a signal's expression both read. Of a rule in several
// sets, the names every set that has it shares: the version in effect at a
// firing isn't known to what asks, so a catch judged so by one version alone
// is missed. Nil when there is no signal or no rule. Not safe for several
// goroutines: it keeps what it works out.
func OwnMetricFunc(sets []OwnSet, signals map[string]string) func(rule, signal string) []string {
	if len(signals) == 0 || len(sets) == 0 {
		return nil
	}
	by := make([]map[string][]Rule, len(sets))
	for i, set := range sets {
		by[i] = map[string][]Rule{}
		for _, r := range set.Rules {
			by[i][r.Name] = append(by[i][r.Name], r)
		}
	}
	// What a condition reads, by the recording rules it was read with: the
	// versions of a history are mostly the same rules, with the same
	// recordings (one *Reads), over and over.
	type text struct {
		reads *Reads
		exprs string
	}
	kept := map[text][]Metric{}
	read := func(g *Reads, exprs ...string) []Metric {
		k := text{g, strings.Join(exprs, "\x00")}
		ms, ok := kept[k]
		if !ok {
			ms = g.exprs(exprs)
			kept[k] = ms
		}
		return ms
	}
	return func(rule, signal string) []string {
		expr, ok := signals[signal]
		if !ok {
			return nil
		}
		var shared []string
		first := true
		for i, set := range sets {
			for _, r := range by[i][rule] {
				s := Shared(read(set.Reads, r.condition()...), read(set.Reads, expr))
				if first {
					shared, first = s, false
				} else {
					shared = slices.DeleteFunc(shared, func(n string) bool { return !slices.Contains(s, n) })
				}
				if len(shared) == 0 {
					return nil
				}
			}
		}
		return shared
	}
}
