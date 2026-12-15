package content

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// What the checks need of an expression is read from its tokens, not a
// full parse: where a shape isn't one of the few looked for, nothing is
// guessed.

type token struct {
	kind byte // i an identifier, n a number, s a string, r a range ([...]), o anything else
	text string
}

// tokens splits an expression into PromQL's tokens; comments and spaces
// are dropped. One longer than maxExpr has none: it isn't read.
func tokens(expr string) []token {
	if len(expr) > maxExpr {
		return nil
	}
	var out []token
	for i := 0; i < len(expr); {
		c := expr[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for j < len(expr) && expr[j] != c {
				if expr[j] == '\\' && c != '`' {
					j++
				}
				j++
			}
			j = min(j+1, len(expr))
			out = append(out, token{'s', expr[i:j]})
			i = j
		case c == '[':
			// To the ], or to the end when there is none.
			j := strings.IndexByte(expr[i+1:], ']')
			if j < 0 {
				j = len(expr) - i - 1
			}
			out = append(out, token{'r', expr[i+1 : i+1+j]})
			i += j + 2
		case isLetter(c) || c >= utf8.RuneSelf && startsLetter(expr[i:]):
			// A name as Prometheus's lexer reads it: letters of any script,
			// digits, _, : and ., so http.server.requests is one.
			j := i
			for j < len(expr) {
				if expr[j] < utf8.RuneSelf {
					if !(isLetter(expr[j]) || isDigit(expr[j]) || expr[j] == '.') {
						break
					}
					j++
					continue
				}
				r, n := utf8.DecodeRuneInString(expr[j:])
				if !unicode.IsLetter(r) {
					break
				}
				j += n
			}
			out = append(out, token{'i', expr[i:j]})
			i = j
		case isDigit(c) || c == '.' && i+1 < len(expr) && isDigit(expr[i+1]):
			j := i
			for j < len(expr) && (isLetter(expr[j]) || isDigit(expr[j]) || expr[j] == '.') {
				j++
			}
			out = append(out, token{'n', expr[i:j]})
			i = j
		default:
			n := 1
			if i+1 < len(expr) {
				switch expr[i : i+2] {
				case "==", "!=", ">=", "<=", "=~", "!~":
					n = 2
				}
			}
			out = append(out, token{'o', expr[i : i+n]})
			i += n
		}
	}
	return out
}

func startsLetter(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsLetter(r)
}

func isLetter(c byte) bool {
	return c == '_' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// Squeeze is an expression with its spaces and comments aside, for telling
// two alike.
func Squeeze(expr string) string {
	if len(expr) > maxExpr {
		return expr
	}
	ts := tokens(expr)
	parts := make([]string, len(ts))
	for i, t := range ts {
		parts[i] = t.text
		if t.kind == 'r' {
			parts[i] = "[" + strings.Join(strings.Fields(t.text), "") + "]"
		}
	}
	return strings.Join(parts, " ")
}

// lexed is an expression's tokens, with its parentheses matched once, so
// each check reads it in one pass whatever its depth.
type lexed struct {
	ts []token
	// match is, for each (, the index of the ) that closes it; -1 for one
	// never closed, and for every other token.
	match []int
	// in is, for each token, the index of the ( it is directly inside; -1
	// at the top.
	in []int
}

func lex(expr string) *lexed {
	ts := tokens(expr)
	e := &lexed{ts: ts, match: make([]int, len(ts)), in: make([]int, len(ts))}
	var open []int
	for i, t := range ts {
		e.match[i], e.in[i] = -1, -1
		if len(open) > 0 {
			e.in[i] = open[len(open)-1]
		}
		if t.kind != 'o' {
			continue
		}
		switch t.text {
		case "(":
			open = append(open, i)
		case ")":
			if len(open) > 0 {
				e.match[open[len(open)-1]] = i
				open = open[:len(open)-1]
			}
		}
	}
	return e
}

// scanStep, if set, is told of each token a scan steps over that starts
// from another: the closing of a (, and the walks into or back from a
// parenthesis or a brace. The tests count them (TestHostileLinear): a
// token is stepped over a few times at most, whatever the expression.
var scanStep func()

func step() {
	if scanStep != nil {
		scanStep()
	}
}

// closing is the index of the ) that closes the ( at i, if it is before
// end; -1 otherwise.
func (e *lexed) closing(i, end int) int {
	step()
	if j := e.match[i]; j >= 0 && j < end {
		return j
	}
	return -1
}

// unwrap drops the parentheses around the whole of ts[lo:hi].
func (e *lexed) unwrap(lo, hi int) (int, int) {
	for hi-lo > 2 && e.ts[lo].text == "(" && e.closing(lo, hi) == hi-1 {
		step()
		lo, hi = lo+1, hi-1
	}
	return lo, hi
}

var binaryOps = map[string]bool{"+": true, "-": true, "*": true, "/": true, "%": true, "^": true,
	"==": true, "!=": true, ">": true, "<": true, ">=": true, "<=": true, "and": true, "or": true, "unless": true, "atan2": true,
	"bitand": true, "bitor": true, "bitxor": true}

var comparisons = map[string]bool{"==": true, "!=": true, ">": true, "<": true, ">=": true, "<=": true}

// groupedBy are the aggregations whose result has exactly the labels they
// are grouped by: not topk, bottomk, limitk or count_values.
var groupedBy = map[string]bool{"sum": true, "min": true, "max": true, "avg": true, "count": true, "group": true,
	"stddev": true, "stdvar": true, "quantile": true}

// Gives is the labels an expression's alerts can have, when it is an
// aggregation grouped by labels (sum by (service) (...)), with or without a
// comparison to a number; ok is false for any other expression.
func Gives(expr string) (labels map[string]bool, ok bool) {
	e := lex(expr)
	ts := e.ts
	lo, hi := e.unwrap(0, len(ts))
	// One comparison to a number, at the top, and nothing else.
	cut := -1
	for i := lo; i < hi; i++ {
		t := ts[i]
		if t.kind == 'o' && t.text == "(" {
			if i = e.closing(i, hi); i < 0 {
				return nil, false
			}
			continue
		}
		if t.kind == 'o' && t.text == "{" {
			for i < hi && ts[i].text != "}" {
				step()
				i++
			}
			continue
		}
		if (t.kind == 'o' || t.kind == 'i') && binaryOps[t.text] {
			if cut >= 0 || !comparisons[t.text] {
				return nil, false
			}
			cut = i
		}
	}
	if cut >= 0 {
		rest := ts[cut+1 : hi]
		if len(rest) > 0 && rest[0].kind == 'i' && rest[0].text == "bool" {
			rest = rest[1:]
		}
		if len(rest) > 0 && rest[0].text == "-" {
			rest = rest[1:]
		}
		if len(rest) != 1 || rest[0].kind != 'n' {
			return nil, false
		}
		lo, hi = e.unwrap(lo, cut)
	}
	if hi-lo < 3 || ts[lo].kind != 'i' || !groupedBy[ts[lo].text] {
		return nil, false
	}
	lo++
	labels = map[string]bool{}
	grouping := func() bool {
		if lo >= hi || ts[lo].kind != 'i' {
			return true
		}
		switch ts[lo].text {
		case "without":
			return false
		case "by":
		default:
			return true
		}
		if hi-lo < 2 || ts[lo+1].text != "(" {
			return false
		}
		end := e.closing(lo+1, hi)
		if end < 0 {
			return false
		}
		for _, t := range ts[lo+2 : end] {
			switch {
			case t.kind == 'i':
				labels[t.text] = true
			case t.kind == 's':
				name, ok := unquote(t.text)
				if !ok {
					return false
				}
				labels[name] = true
			case t.text != ",":
				return false
			}
		}
		lo = end + 1
		return true
	}
	if !grouping() || lo >= hi || ts[lo].text != "(" {
		return nil, false
	}
	end := e.closing(lo, hi)
	if end < 0 {
		return nil, false
	}
	lo = end + 1
	if !grouping() || lo != hi {
		return nil, false
	}
	return labels, true
}

// A RangeUse is a range a rate-like function is taken over.
type RangeUse struct {
	Func  string
	Text  string // as written
	Range time.Duration
	// Jobs are the selector's matchers on its job label.
	Jobs []Matcher
	// Selector, of a selector that names no job, is it as one plain
	// selector, its name and matchers written again from its tokens
	// (http_requests_total{code=~"5.."}): what the jobs it comes from are
	// asked by (JobsOf). "" for one that names its job, or isn't plain.
	Selector string
}

var rateLike = map[string]bool{"rate": true, "increase": true, "irate": true, "delta": true}

// Ranges are the ranges rate, increase, irate and delta are taken over in
// an expression, but subqueries'.
func Ranges(expr string) []RangeUse {
	e := lex(expr)
	ts := e.ts
	var out []RangeUse
	for j, t := range ts {
		// A range directly inside the parentheses of rate(...), closed.
		p := e.in[j]
		if t.kind != 'r' || p < 1 || e.match[p] < 0 || strings.Contains(t.text, ":") {
			continue
		}
		f := ts[p-1]
		if f.kind != 'i' || !rateLike[f.text] {
			continue
		}
		text := strings.Join(strings.Fields(t.text), "")
		if d, ok := ParseDuration(text); ok {
			u := RangeUse{Func: f.text, Text: text, Range: d, Jobs: jobMatchers(ts, j)}
			if len(u.Jobs) == 0 {
				u.Selector = selectorAt(ts, j)
			}
			out = append(out, u)
		}
	}
	return out
}

// jobMatchers are the matchers on the job label of the selector a range at
// ts[j] is taken of: metric{job="x"}[5m], {job=~"a|b"}[5m].
func jobMatchers(ts []token, j int) []Matcher {
	if j < 1 || ts[j-1].text != "}" {
		return nil
	}
	open := -1
	for k := j - 2; k >= 0; k-- {
		step()
		if ts[k].text == "{" {
			open = k
			break
		}
		if !inBraces(ts[k]) {
			return nil // not a selector's braces
		}
	}
	var out []Matcher
	for k := open + 1; open >= 0 && k+2 < j; k++ {
		if ts[k].kind != 'i' || ts[k].text != "job" || ts[k+2].kind != 's' || k > open+1 && ts[k-1].text != "," {
			continue
		}
		v, ok := unquote(ts[k+2].text)
		if !ok {
			continue
		}
		switch ts[k+1].text {
		case "=":
			out = append(out, Matcher{Value: v})
		case "=~":
			out = append(out, Matcher{Re: true, Value: v, re: compileJob(v)})
		}
	}
	return out
}

// inBraces is whether a token can be inside a selector's braces, beside
// its names and strings: a walk back for the { ends at any other, so
// ranges after stray braces don't each walk the whole expression.
func inBraces(t token) bool {
	return t.kind != 'o' || t.text == "," || t.text == "=" || t.text == "=~" || t.text == "!=" || t.text == "!~"
}

// maxSelector is the longest selector the jobs it comes from are asked of.
const maxSelector = 1024

// selectorAt is the selector a range at ts[j] is taken of, written again
// as one plain selector of one metric: its name, its matchers, or both
// (errors_total, {__name__="x", code="500"}). "" when it isn't one: only a
// name, and matchers each a name, an operator and a string, are written,
// so what is asked can be nothing but the selector; and only of a metric
// named, by its name or __name__=, so it is asked of one metric's series.
func selectorAt(ts []token, j int) string {
	if j < 1 {
		return ""
	}
	var b strings.Builder
	name := func(k int) bool {
		if k >= 0 && ts[k].kind == 'i' && !notSelector[ts[k].text] && !rateLike[ts[k].text] {
			b.WriteString(ts[k].text)
			return true
		}
		return false
	}
	if ts[j-1].text != "}" {
		if !name(j-1) || j < 2 || ts[j-2].text != "(" {
			return ""
		}
		return b.String()
	}
	named := false
	open := -1
	for k := j - 2; k >= 0; k-- {
		step()
		if ts[k].text == "{" {
			open = k
			break
		}
		if !inBraces(ts[k]) {
			return ""
		}
	}
	if open < 0 {
		return ""
	}
	if named = name(open - 1); !named && (open < 1 || ts[open-1].text != "(") {
		return ""
	}
	b.WriteString("{")
	in := ts[open+1 : j-1]
	for k := 0; k < len(in); {
		if k > 0 {
			b.WriteString(",")
		}
		if k+2 >= len(in) || in[k].kind != 'i' || in[k+2].kind != 's' {
			return ""
		}
		switch in[k+1].text {
		case "=", "!=", "=~", "!~":
		default:
			return ""
		}
		v, ok := unquote(in[k+2].text)
		if !ok {
			return ""
		}
		b.WriteString(in[k].text + in[k+1].text + strconv.Quote(v))
		k += 3
		if k < len(in) {
			if in[k].text != "," {
				return ""
			}
			k++
		}
	}
	b.WriteString("}")
	// Of one metric, by its name: no selector of every series a regular
	// expression on __name__ matches is asked of.
	if b.Len() > maxSelector || !named && !strings.Contains(b.String(), `{__name__="`) && !strings.Contains(b.String(), `,__name__="`) {
		return ""
	}
	return b.String()
}

// Absent is whether an expression is absent(...), and only that.
func Absent(expr string) bool {
	e := lex(expr)
	lo, hi := e.unwrap(0, len(e.ts))
	ts := e.ts
	return hi-lo >= 3 && ts[lo].kind == 'i' && ts[lo].text == "absent" && ts[lo+1].text == "(" && e.closing(lo+1, hi) == hi-1
}

var promDur = regexp.MustCompile(`^(?:(\d+)y)?(?:(\d+)w)?(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?(?:(\d+)ms)?$`)

// ParseDuration reads a Prometheus duration: 5m, 1h30m, 2d.
func ParseDuration(s string) (time.Duration, bool) {
	m := promDur.FindStringSubmatch(s)
	if s == "" || m == nil {
		return 0, false
	}
	units := []time.Duration{365 * 24 * time.Hour, 7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second, time.Millisecond}
	var d time.Duration
	for i, u := range units {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.ParseInt(m[i+1], 10, 64)
		if err != nil || n > int64(200*365*24*time.Hour/u) {
			return 0, false
		}
		d += time.Duration(n) * u
	}
	return d, true
}

// promDuration writes a duration as Prometheus does.
func promDuration(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return d.String()
}
