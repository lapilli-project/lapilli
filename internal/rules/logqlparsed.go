package rules

import (
	"math"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// parsedLogQL is a LogQL expression in one form, ok false when it isn't
// read: the LogQL expression of a Loki ruler's rule as Parsed has it, the
// way parsedExpr has PromQL's. Each form below is one, and nothing else is:
// comments (#) and space aside; a stream selector's matchers in any order;
// a string by its value, in quotes or backticks; a number by its value
// (1e+06 as 1000000); a duration by its value (300s, 5m, 5m0s); the words
// of LogQL (sum, by, json, offset, bool, or...) in any case, where Loki's
// lexer takes them so; by and without before or after an aggregation's
// parentheses, and no grouping as by () in a vector aggregation; the
// operators of a binary operation by their precedence, each written
// between parentheses as Loki prints it, so a pair of parentheses that
// changes nothing is none; a label filter's = as ==, on a number or a
// duration; and a range's unwrap, offset and pipeline in the order Loki's
// grammar lets them be written in (selector, pipeline, unwrap, range, and
// range, offset, pipeline, unwrap), which Loki prints as one. Every form is
// how Loki 3.7.9 reads and prints it (pkg/logql/syntax: syntax.y, lex.go
// and ast.go's String methods).
//
// It reads a metric query: a range aggregation (rate, count_over_time,
// quantile_over_time...) of a stream selector with line filters (|=, !=,
// |~, !~, |>, !>, one string each), parsers (json, logfmt, regexp, pattern,
// unpack), label_format, line_format, decolorize, drop, keep, label
// filters (a string, a number or a duration against one label) and unwrap
// (bytes(), duration() and duration_seconds() too) with the filters after
// it, a vector aggregation of it (sum, avg, min, max, count, stddev,
// stdvar, topk, bottomk, approx_topk, sort, sort_desc), label_replace,
// vector, a number, and binary operations between them, with bool, on,
// ignoring, group_left and group_right (labels in the order written: a form
// finer than Loki's is no harm); a selector with its pipeline and unwrap may
// be in parentheses before its range.
// Everything else Loki may read otherwise, or that Lapilli isn't sure of,
// isn't read: a log query, variants, a line filter's or, ip, a parser's
// flags, several label filters in one stage (and, or, a comma, parentheses), a duration or a
// number whose kind depends on the lexer (bytes, 0x10, 010, 1_000), a sign
// before anything but a number, two numbers in a binary operation (which
// Loki works out as it reads), a label named as one of its words, a
// character in ' (which is no string in Loki), a // or /* comment (which
// its scanner skips), and any space or comment inside a range's brackets
// (a space between a function's name and its parenthesis is read, as Loki
// does, but a comment there isn't). What Loki refuses (the checks of
// parser.go and ast.go as well as the grammar) isn't read either: a
// selector whose matchers all match an empty value, a regular expression
// it can't compile, a grouping on a range aggregation that takes none, or
// on approx_topk or on sort with labels, an unwrap where the aggregation
// takes none or none where it needs one, an offset of a bare 0, a regexp
// stage with no named group, a pattern with no named capture, and a - that
// its lexer reads as a duration's (sum(x) > -0). A NUL byte anywhere, in
// a comment or a string too, isn't read: Go's scanner, which Loki's lexer
// copies, refuses it wherever it stands.
//
// It is held as Lapilli holds every expression: 16 KiB, 32 levels of
// brackets at most.
func parsedLogQL(expr string) (string, bool) {
	if len(expr) > maxExpr || !utf8.ValidString(expr) || strings.IndexByte(expr, 0) >= 0 {
		return "", false
	}
	p := &lq{s: expr}
	n := p.expr(0)
	p.space()
	if p.bad || p.i != len(p.s) {
		return "", false
	}
	return n.s, true
}

// ParsedLogQL is parsedLogQL, exported for test/parsediff, which fuzzes it
// against Loki's parser.
func ParsedLogQL(expr string) (string, bool) { return parsedLogQL(expr) }

// lq reads an expression: s, read as far as i; depth, how many levels of
// brackets deep; bad, that it isn't read.
type lq struct {
	s     string
	i     int
	depth int
	bad   bool
}

// An lqNode is what was read, written in its one form; lit, that it is a
// number written as one, which Loki works out with another as it reads.
type lqNode struct {
	s   string
	lit bool
}

// The words Loki's lexer takes as its own wherever they are (tokens, in
// lex.go): no label is named so.
var lqWords = map[string]bool{
	"by": true, "without": true, "bool": true, "unwrap": true, "label_replace": true, "offset": true,
	"on": true, "ignoring": true, "group_left": true, "group_right": true, "or": true, "and": true,
	"unless": true, "json": true, "regexp": true, "logfmt": true, "unpack": true, "pattern": true,
	"label_format": true, "line_format": true, "ip": true, "decolorize": true, "drop": true, "keep": true,
	"variants": true, "of": true,
}

// The words it takes as its own where a ( or a by or without ( follows them
// (functionTokens), and a label's name where not.
var (
	lqRangeOps = map[string]bool{"rate": true, "rate_counter": true, "count_over_time": true, "bytes_rate": true,
		"bytes_over_time": true, "avg_over_time": true, "sum_over_time": true, "min_over_time": true,
		"max_over_time": true, "stdvar_over_time": true, "stddev_over_time": true, "quantile_over_time": true,
		"first_over_time": true, "last_over_time": true, "absent_over_time": true}
	lqVectorOps = map[string]bool{"sum": true, "avg": true, "max": true, "min": true, "count": true, "stddev": true,
		"stdvar": true, "bottomk": true, "topk": true, "sort": true, "sort_desc": true, "approx_topk": true}
	// What Loki 3.7.9 lets a range aggregation take (RangeAggregationExpr
	// .validate): a grouping, an unwrap, and none.
	lqRangeGrouped = map[string]bool{"avg_over_time": true, "stddev_over_time": true, "stdvar_over_time": true,
		"quantile_over_time": true, "max_over_time": true, "min_over_time": true, "first_over_time": true,
		"last_over_time": true}
	lqRangeUnwrapped = map[string]bool{"avg_over_time": true, "sum_over_time": true, "max_over_time": true,
		"min_over_time": true, "stddev_over_time": true, "stdvar_over_time": true, "quantile_over_time": true,
		"rate": true, "rate_counter": true, "absent_over_time": true, "first_over_time": true, "last_over_time": true}
	lqRangePlain = map[string]bool{"bytes_over_time": true, "bytes_rate": true, "count_over_time": true, "rate": true,
		"absent_over_time": true}
	lqFuncWords = map[string]bool{"vector": true, "bytes": true, "duration": true, "duration_seconds": true}
)

func lqLetter(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// ws reads past the space Loki's scanner reads past: not comments.
func (p *lq) ws() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

// space reads past space and # comments, to the line's end. // and /*, which
// Loki's scanner skips as Go's, aren't read at all.
func (p *lq) space() {
	for {
		p.ws()
		if p.peek() != '#' {
			return
		}
		for p.i < len(p.s) && p.s[p.i] != '\n' {
			p.i++
		}
	}
}

func (p *lq) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

// minusDuration says the - at i is, to Loki's lexer, the start of a
// DURATION: it reads on past a - the digits, the letters of a duration's
// units and dots that follow with no space, and takes the whole as a
// duration when Go's time.ParseDuration does (-0, -5m, -1.5s), as the
// fallback of lex.go's parseDuration. Where only a number may be, that is a
// syntax error (sum(x) > -0, sum(x) -0); in a label filter it is a duration
// filter (x > -0 is x>0s), where -0.0, -00 and - 0 are a number's.
func (p *lq) minusDuration() bool {
	if p.peek() != '-' {
		return false
	}
	j := p.i + 1
	for j < len(p.s) && (pqDigit(p.s[j]) || p.s[j] == '.' || strings.IndexByte("nushmdwy", p.s[j]) >= 0) {
		j++
	}
	if j == p.i+1 {
		return false
	}
	_, err := time.ParseDuration(p.s[p.i:j])
	return err == nil
}

func (p *lq) expect(c byte) {
	if p.peek() != c {
		p.bad = true
		return
	}
	p.i++
}

// word is the name at i, letters, digits and _, as Loki reads one (ASCII
// only): "" for none; nothing is read.
func (p *lq) word() string {
	j := p.i
	for j < len(p.s) && (lqLetter(p.s[j]) || j > p.i && pqDigit(p.s[j])) {
		j++
	}
	return p.s[p.i:j]
}

// fnAhead says a ( follows the word that ends at j, or by or without and
// then a (, past space but not comments, as Loki's lexer decides a word is
// a function (isFunction).
func (p *lq) fnAhead(j int) bool {
	q := &lq{s: p.s, i: j}
	q.ws()
	if q.peek() == '(' {
		return true
	}
	// Only what a word needs of what follows: lowering all of it for each
	// word would be quadratic. 32 bytes are at least 8 runes, and a rune
	// lowers to a byte at least.
	rest := strings.ToLower(q.s[q.i:min(len(q.s), q.i+32)])
	for _, w := range []string{"by", "without"} {
		if strings.HasPrefix(rest, w) {
			q.i += len(w)
			q.ws()
			return q.peek() == '('
		}
	}
	return false
}

// ident reads a label's name: not one of Loki's words, nor a function's
// where it would be read as one.
func (p *lq) ident() string {
	w := p.word()
	lw := strings.ToLower(w)
	if w == "" || pqDigit(w[0]) || lqWords[lw] || (lqRangeOps[lw] || lqVectorOps[lw] || lqFuncWords[lw]) && p.fnAhead(p.i+len(w)) {
		p.bad = true
		return ""
	}
	p.i += len(w)
	return w
}

// str reads a string in quotes or backticks, by its value, as Loki does
// (lex.go: text/scanner's, then strutil.Unquote). A ' isn't one in Loki. A
// \r in a backtick's is dropped by Unquote.
func (p *lq) str() string {
	if c := p.peek(); c != '"' && c != '`' {
		p.bad = true
		return ""
	}
	q := &pq{s: p.s, i: p.i}
	v, raw := q.str()
	p.i = q.i
	if q.bad || p.s[q.i-1] == '`' && strings.ContainsRune(raw, '\r') {
		p.bad = true
		return ""
	}
	return v
}

// token is what Loki's lexer reads as a number or duration at i: letters,
// digits, _ and ., and a sign after an exponent's e (1e+06).
func (p *lq) token() string {
	j := p.i
	for j < len(p.s) {
		c := p.s[j]
		switch {
		case lqLetter(c) || pqDigit(c) || c == '.':
		case (c == '+' || c == '-') && j > p.i && (p.s[j-1] == 'e' || p.s[j-1] == 'E') && j+1 < len(p.s) && pqDigit(p.s[j+1]):
		default:
			tok := p.s[p.i:j]
			p.i = j
			return tok
		}
		j++
	}
	tok := p.s[p.i:j]
	p.i = j
	return tok
}

// number is a decimal number at i, 5, 5.5, .5, 1e3, 1e+06, by its value
// written as one; not 0x10, 010 nor 1_000, nor one past a float64.
func (p *lq) number() (float64, string) {
	c := p.peek()
	if !pqDigit(c) && c != '.' {
		p.bad = true
		return 0, ""
	}
	tok := p.token()
	if !pqDecimal(tok) || len(tok) > 1 && tok[0] == '0' && pqDigit(tok[1]) {
		p.bad = true
		return 0, ""
	}
	v, err := strconv.ParseFloat(tok, 64)
	if err != nil || math.IsInf(v, 0) {
		p.bad = true
		return 0, ""
	}
	return v, lqFloat(v)
}

func lqFloat(v float64) string { return "n:" + strconv.FormatFloat(v, 'g', -1, 64) }

// lqDuration is a duration's value as Loki reads one outside brackets
// (lexer's parseDuration): Prometheus's, or else Go's (1.5s, 5m0s).
func lqDuration(tok string) (time.Duration, bool) {
	// A number with no unit (0 among them) is a NUMBER to Loki's lexer,
	// which an offset refuses.
	if pqDecimal(tok) {
		return 0, false
	}
	if d, ok := pqDuration(tok); ok {
		return d, true
	}
	if tok == "" || !pqDigit(tok[0]) && tok[0] != '.' {
		return 0, false
	}
	d, err := time.ParseDuration(tok)
	return d, err == nil && d >= 0
}

// expr reads terms between binary operators whose precedence is min or
// more, as Loki's grammar has them: or, then and and unless, then the
// comparisons, then + and -, then *, / and %, then ^, which goes right to
// left. Each is written between parentheses, as Loki prints it.
func (p *lq) expr(min int) lqNode {
	if p.depth++; p.depth > maxDepth {
		p.bad = true
	}
	defer func() { p.depth-- }()
	l := p.operand()
	for !p.bad {
		p.space()
		op, prec := p.binop()
		if op == "" || prec < min {
			break
		}
		p.i += len(op)
		p.space()
		out := op
		if w := p.word(); strings.EqualFold(w, "bool") {
			p.i += len(w)
			out += " bool"
		}
		out += p.matching()
		next := prec + 1
		if op == "^" {
			next = prec
		}
		r := p.expr(next)
		if p.bad {
			break
		}
		// Loki works out a binary operation of two numbers as it reads
		// it, and refuses a number beside and, or or unless.
		if l.lit && r.lit || (op == "and" || op == "or" || op == "unless") && (l.lit || r.lit) {
			p.bad = true
			break
		}
		l = lqNode{s: "(" + l.s + " " + out + " " + r.s + ")"}
	}
	return l
}

// matching reads the vector matching of a binary operation, after its
// operator and bool: on or ignoring with its labels, then group_left or
// group_right with the labels to take, as syntax.y has them (a ( after
// group_left is always its labels: Loki refuses an operand in parentheses
// there, measured by test/parsediff). Written as it was, labels in their order:
// Loki prints them so, and a form kept finer than Loki's is no harm. "" for
// none.
func (p *lq) matching() string {
	p.space()
	w := strings.ToLower(p.word())
	if w != "on" && w != "ignoring" {
		return ""
	}
	p.i += len(w)
	p.space()
	if p.peek() != '(' {
		p.bad = true
		return ""
	}
	out := " " + w + " (" + strings.Join(p.labelList(), ",") + ")"
	p.space()
	g := strings.ToLower(p.word())
	if g != "group_left" && g != "group_right" {
		return out
	}
	p.i += len(g)
	out += " " + g
	p.space()
	if p.peek() == '(' {
		if ls := p.labelList(); len(ls) > 0 {
			out += " (" + strings.Join(ls, ",") + ")"
		}
	}
	return out
}

// labelList reads a parenthesised list of labels' names at i, in their
// order; empty for ().
func (p *lq) labelList() []string {
	p.expect('(')
	var labels []string
	for !p.bad {
		p.space()
		if p.peek() == ')' {
			break
		}
		if len(labels) > 0 {
			p.expect(',')
			p.space()
		}
		labels = append(labels, p.ident())
	}
	p.expect(')')
	return labels
}

// binop is the binary operator at i, in lower case, and its precedence;
// "" for none. A word is one only as a whole.
func (p *lq) binop() (string, int) {
	rest := p.s[p.i:]
	for _, o := range []string{"==", "!=", ">=", "<="} {
		if strings.HasPrefix(rest, o) {
			return o, 3
		}
	}
	switch c := p.peek(); c {
	case '>', '<':
		return string(c), 3
	case '+', '-':
		if p.minusDuration() {
			p.bad = true
			return "", 0
		}
		return string(c), 4
	case '*', '%':
		return string(c), 5
	case '/':
		if strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "/*") {
			p.bad = true
			return "", 0
		}
		return "/", 5
	case '^':
		return "^", 6
	}
	switch w := strings.ToLower(p.word()); w {
	case "or":
		return w, 1
	case "and", "unless":
		return w, 2
	}
	return "", 0
}

// operand reads a number with its sign, a parenthesis, or a function:
// a range aggregation, a vector aggregation, label_replace or vector.
func (p *lq) operand() lqNode {
	p.space()
	switch c := p.peek(); {
	case c == '(':
		p.i++
		n := p.expr(0)
		p.space()
		p.expect(')')
		return n
	case c == '+' || c == '-' || pqDigit(c) || c == '.':
		neg := false
		if p.minusDuration() {
			p.bad = true
			return lqNode{}
		}
		if c == '+' || c == '-' {
			neg = c == '-'
			p.i++
			p.space()
		}
		v, _ := p.number()
		if neg {
			v = -v
		}
		return lqNode{s: lqFloat(v), lit: true}
	case lqLetter(c):
		w := p.word()
		lw := strings.ToLower(w)
		if !p.fnAhead(p.i+len(w)) || !lqRangeOps[lw] && !lqVectorOps[lw] && lw != "label_replace" && lw != "vector" {
			p.bad = true
			return lqNode{}
		}
		p.i += len(w)
		p.ws()
		switch {
		case lqRangeOps[lw]:
			return lqNode{s: p.rangeAgg(lw)}
		case lqVectorOps[lw]:
			return lqNode{s: p.vectorAgg(lw)}
		case lw == "vector":
			p.expect('(')
			p.space()
			_, n := p.number()
			p.space()
			p.expect(')')
			return lqNode{s: "vector(" + n + ")"}
		}
		return lqNode{s: p.labelReplace()}
	}
	p.bad = true
	return lqNode{}
}

// grouping reads by or without and its labels, if one is at i; as written:
// none for by (), which is a vector's none; sorted, as a set of labels.
func (p *lq) grouping() (string, int, bool) {
	w := strings.ToLower(p.word())
	if w != "by" && w != "without" {
		return "", 0, false
	}
	p.i += len(w)
	p.space()
	p.expect('(')
	var labels []string
	for !p.bad {
		p.space()
		if p.peek() == ')' {
			break
		}
		if len(labels) > 0 {
			p.expect(',')
			p.space()
		}
		labels = append(labels, p.ident())
	}
	p.expect(')')
	slices.Sort(labels)
	return " " + w + " (" + strings.Join(labels, ",") + ")", len(labels), true
}

// rangeAgg reads a range aggregation's arguments, after its (: quantile's
// number, and the range, then its grouping, which isn't a vector's: none and
// by () are two.
func (p *lq) rangeAgg(op string) string {
	p.expect('(')
	p.space()
	param := ""
	if c := p.peek(); pqDigit(c) || c == '.' {
		_, param = p.number()
		p.space()
		p.expect(',')
		param += ","
	}
	if (op == "quantile_over_time") != (param != "") {
		p.bad = true
	}
	r, unwrapped := p.logRange()
	p.space()
	p.expect(')')
	g := ""
	if !p.bad {
		p.space()
		var grouped bool
		g, _, grouped = p.grouping()
		// Loki's RangeAggregationExpr.validate: a grouping only on these,
		// and an unwrap only on, and only without it on, these.
		if grouped && !lqRangeGrouped[op] || unwrapped && !lqRangeUnwrapped[op] || !unwrapped && !lqRangePlain[op] {
			p.bad = true
		}
	}
	return op + "(" + param + r + ")" + g
}

// vectorAgg reads a vector aggregation after its operator: by or without
// before its parentheses or after them, and its arguments, topk's number
// among them.
func (p *lq) vectorAgg(op string) string {
	g, n, before := p.grouping()
	p.ws()
	p.expect('(')
	p.space()
	param := ""
	if op == "topk" || op == "bottomk" || op == "approx_topk" {
		tok := p.token()
		n, err := strconv.Atoi(tok)
		if err != nil || n <= 0 || strings.Trim(tok, "0123456789") != "" {
			p.bad = true
		}
		p.space()
		p.expect(',')
		param = strconv.Itoa(n) + ","
	}
	e := p.expr(0)
	p.space()
	p.expect(')')
	grouped := before
	if !p.bad && !before {
		p.space()
		g, n, grouped = p.grouping()
	}
	// Loki refuses any grouping on approx_topk, and one with labels on
	// sort and sort_desc (validateSortGrouping).
	if grouped && op == "approx_topk" || n > 0 && (op == "sort" || op == "sort_desc") {
		p.bad = true
	}
	if g == " by ()" {
		g = ""
	}
	return op + g + "(" + param + e.s + ")"
}

// labelReplace reads label_replace's arguments, after its (.
func (p *lq) labelReplace() string {
	p.expect('(')
	e := p.expr(0)
	out := "label_replace(" + e.s
	for i := 0; i < 4 && !p.bad; i++ {
		p.space()
		p.expect(',')
		p.space()
		v := p.str()
		if i == 3 {
			// Loki compiles ^(?:re)$ (mustNewLabelReplaceExpr).
			if _, err := regexp.Compile("^(?:" + v + ")$"); err != nil {
				p.bad = true
			}
		}
		out += "," + strconv.Quote(v)
	}
	p.space()
	p.expect(')')
	return out + ")"
}

// logRange reads a stream selector with its pipeline, its unwrap and its
// range, as syntax.y has them: the selector, its pipeline, its unwrap,
// then the range and an offset; or the selector, the range and an offset,
// then its pipeline and its unwrap. Written as the first. After an unwrap,
// only label filters.
func (p *lq) logRange() (string, bool) {
	p.space()
	// A selector with its pipeline and unwrap may be parenthesised, the
	// range after the parenthesis: ({a="b"} | json)[5m] (syntax.y).
	paren := p.peek() == '('
	if paren {
		p.i++
		p.space()
	}
	out := p.selector()
	var stages []string
	unwrap, post := "", []string{}
	ranged, closed := "", false
	// stage reads the pipeline's stage at i: into stages, unwrap or post.
	stage := func() {
		st := p.stage()
		switch {
		case p.bad:
		case st.kind == 'u' && unwrap == "":
			unwrap = st.s
		case unwrap != "" && st.kind == 'l':
			post = append(post, st.s)
		case unwrap != "":
			p.bad = true // only label filters follow an unwrap
		default:
			stages = append(stages, st.s)
		}
	}
	if paren {
		for !p.bad && !closed {
			p.space()
			switch p.peek() {
			case '|', '!':
				stage()
			case ')':
				p.i++
				closed = true
			default:
				p.bad = true
			}
		}
		p.space()
		if p.peek() != '[' {
			p.bad = true
		} else {
			ranged = p.rangeOf()
		}
	}
	for !p.bad && !closed {
		p.space()
		switch c := p.peek(); {
		case c == '[':
			if ranged != "" {
				p.bad = true
				break
			}
			ranged = p.rangeOf()
			// A range written after the selector's pipeline or unwrap is
			// the last of it; before, the pipeline may follow.
			closed = len(stages) > 0 || unwrap != ""
		case c == '|' || c == '!':
			stage()
		default:
			closed = true
		}
	}
	if ranged == "" {
		p.bad = true
	}
	out += strings.Join(append([]string{""}, stages...), " ")
	if unwrap != "" {
		out += " " + unwrap + strings.Join(append([]string{""}, post...), " ")
	}
	return out + ranged, unwrap != ""
}

// rangeOf reads a range's brackets at i and the offset after them, as the
// form they are written in: no space or comment inside the brackets.
func (p *lq) rangeOf() string {
	end := strings.IndexByte(p.s[p.i:], ']')
	d, ok := time.Duration(0), false
	if end > 0 {
		d, ok = pqDuration(p.s[p.i+1 : p.i+end])
	}
	if !ok {
		p.bad = true
		return ""
	}
	p.i += end + 1
	ranged := "[" + d.String() + "]"
	p.space()
	if w := p.word(); strings.EqualFold(w, "offset") {
		p.i += len(w)
		p.space()
		o, ok := lqDuration(p.token())
		p.bad = p.bad || !ok
		ranged += " offset " + o.String()
	}
	return ranged
}

// selector reads a stream selector: matchers in any order, written sorted.
// A selector with no matcher isn't read.
func (p *lq) selector() string {
	p.expect('{')
	var ms []string
	anchored := false
	for !p.bad {
		p.space()
		if len(ms) > 0 {
			p.expect(',')
			p.space()
		}
		m, empty := p.matcher()
		ms = append(ms, m)
		anchored = anchored || !empty
		p.space()
		if p.peek() == '}' {
			p.i++
			break
		}
	}
	// Loki refuses a selector whose matchers all match an empty value
	// (validateMatchers: {a=~".*"}, {a!="b"}).
	if !anchored {
		p.bad = true
	}
	slices.Sort(ms)
	return "{" + strings.Join(ms, ",") + "}"
}

// lqMatchesEmpty says whether a matcher matches an empty value, as Loki's
// (Prometheus's labels.Matcher) does, and refuses one it can't make: a
// regular expression it doesn't parse. Prometheus matches it as
// ^(?s:re)$, from the expression parsed with Perl syntax and the dot
// taking a newline (labels.NewFastRegexMatcher); a literal "a|b" and the
// like aren't parsed, and are as good.
func lqMatchesEmpty(op, v string) (empty, ok bool) {
	switch op {
	case "=":
		return v == "", true
	case "!=":
		return v != "", true
	}
	re, ok := lqRegexp(v)
	if !ok {
		return false, false
	}
	m := re.MatchString("")
	return m == (op == "=~"), true
}

// lqRegexp is a matcher's regular expression, as Prometheus compiles it.
func lqRegexp(v string) (*regexp.Regexp, bool) {
	parsed, err := syntax.Parse(v, syntax.Perl|syntax.DotNL)
	if err != nil {
		return nil, false
	}
	re, err := regexp.Compile("^(?s:" + parsed.String() + ")$")
	return re, err == nil
}

// matcher reads a label, =, !=, =~ or !~ and a string, and says whether it
// matches an empty value.
func (p *lq) matcher() (string, bool) {
	name := p.ident()
	p.space()
	op := p.matchOp()
	p.space()
	v := p.str()
	empty, ok := lqMatchesEmpty(op, v)
	p.bad = p.bad || !ok
	return name + op + strconv.Quote(v), empty
}

func (p *lq) matchOp() string {
	for _, o := range []string{"=~", "!~", "!=", "="} {
		if strings.HasPrefix(p.s[p.i:], o) {
			p.i += len(o)
			return o
		}
	}
	p.bad = true
	return ""
}

// An lqStage is a stage of a pipeline in its one form, and its kind: 'f' a
// line filter, 'l' a label filter, 'u' an unwrap, 'o' any other.
type lqStage struct {
	kind byte
	s    string
}

// stage reads a stage of a pipeline: a line filter, or a | and a parser, a
// format, a drop or keep, an unwrap or a label filter.
func (p *lq) stage() lqStage {
	for _, o := range []string{"|=", "|~", "|>", "!=", "!~", "!>"} {
		if strings.HasPrefix(p.s[p.i:], o) {
			p.i += len(o)
			p.space()
			return lqStage{'f', o + " " + strconv.Quote(p.str())}
		}
	}
	p.expect('|')
	p.space()
	w := strings.ToLower(p.word())
	switch w {
	case "json", "logfmt":
		p.i += len(w)
		p.space()
		out := "| " + w
		if lqLetter(p.peek()) {
			out += " " + p.extractions()
		}
		return lqStage{'o', out}
	case "regexp", "pattern", "line_format":
		p.i += len(w)
		p.space()
		v := p.str()
		if w == "regexp" && !lqRegexpParser(v) || w == "pattern" && !lqPatternParser(v) {
			p.bad = true
		}
		return lqStage{'o', "| " + w + " " + strconv.Quote(v)}
	case "unpack", "decolorize":
		p.i += len(w)
		return lqStage{'o', "| " + w}
	case "label_format":
		p.i += len(w)
		p.space()
		return lqStage{'o', "| label_format " + p.labelFormats()}
	case "drop", "keep":
		p.i += len(w)
		p.space()
		return lqStage{'o', "| " + w + " " + p.namedMatchers()}
	case "unwrap":
		p.i += len(w)
		p.space()
		return lqStage{'u', p.unwrap()}
	}
	// With its |, so that json | x="1" (a parser, then a filter) is not
	// json x="1" (one parser that takes x from "1").
	return lqStage{'l', "| " + p.labelFilter()}
}

// list reads one or more of item, between commas.
func (p *lq) list(item func() string) string {
	var out []string
	for !p.bad {
		out = append(out, item())
		p.space()
		if p.peek() != ',' {
			break
		}
		p.i++
		p.space()
	}
	return strings.Join(out, ",")
}

// extractions reads what json and logfmt take: labels, each with the
// expression it is taken by, or its own name.
func (p *lq) extractions() string {
	return p.list(func() string {
		name := p.ident()
		p.space()
		if p.peek() != '=' {
			return name + "=" + strconv.Quote(name)
		}
		p.i++
		p.space()
		return name + "=" + strconv.Quote(p.str())
	})
}

// labelFormats reads what label_format takes: a label renamed (a=b) or
// given a template (a="{{.b}}"), which are two.
func (p *lq) labelFormats() string {
	return p.list(func() string {
		name := p.ident()
		p.space()
		p.expect('=')
		p.space()
		if c := p.peek(); c == '"' || c == '`' {
			return name + "=" + strconv.Quote(p.str())
		}
		return name + "=" + p.ident()
	})
}

// namedMatchers reads what drop and keep take: labels, and matchers.
func (p *lq) namedMatchers() string {
	return p.list(func() string {
		name := p.ident()
		p.space()
		if c := p.peek(); c == '=' || c == '!' {
			p.space()
			op := p.matchOp()
			p.space()
			v := p.str()
			if _, ok := lqMatchesEmpty(op, v); !ok {
				p.bad = true
			}
			return name + op + strconv.Quote(v)
		}
		return name
	})
}

// unwrap reads an unwrap's label, as it is or in bytes(), duration() or
// duration_seconds().
func (p *lq) unwrap() string {
	w := p.word()
	if lw := strings.ToLower(w); lw == "bytes" || lw == "duration" || lw == "duration_seconds" {
		q := &lq{s: p.s, i: p.i + len(w)}
		if q.ws(); q.peek() == '(' {
			p.i = q.i + 1
			p.space()
			name := p.ident()
			p.space()
			p.expect(')')
			return "| unwrap " + lw + "(" + name + ")"
		}
	}
	return "| unwrap " + p.ident()
}

// labelFilter reads one filter of a label: a string against it (=, !=, =~,
// !~), or a number or a duration (=, ==, !=, >, >=, <, <=), where = and ==
// are one. Several in one stage (and, or, a comma, a space, parentheses)
// aren't read, nor ip() nor a size.
func (p *lq) labelFilter() string {
	name := p.ident()
	p.space()
	op := ""
	for _, o := range []string{"=~", "!~", "!=", "==", ">=", "<=", "=", ">", "<"} {
		if strings.HasPrefix(p.s[p.i:], o) {
			op = o
			break
		}
	}
	if op == "" {
		p.bad = true
		return ""
	}
	p.i += len(op)
	p.space()
	if c := p.peek(); c == '"' || c == '`' {
		if op == "==" || op[0] == '>' || op[0] == '<' {
			p.bad = true
		}
		v := p.str()
		if _, ok := lqMatchesEmpty(op, v); !ok {
			p.bad = true
		}
		return name + op + strconv.Quote(v)
	}
	if op == "=~" || op == "!~" {
		p.bad = true
		return ""
	}
	if op == "=" {
		op = "=="
	}
	signed := p.peek() == '+' || p.peek() == '-'
	neg := p.peek() == '-'
	if p.minusDuration() {
		// A duration filter to Loki (x > -0 is x>0s, a number filter's
		// -0.0 and - 0 another): not told from a number's, so not read.
		p.bad = true
		return ""
	}
	if signed {
		p.i++
		p.space()
	}
	save := p.i
	if tok := p.token(); !pqDecimal(tok) {
		d, ok := lqDuration(tok)
		if signed || !ok {
			p.bad = true
		}
		return name + op + "d:" + d.String()
	}
	p.i = save
	v, _ := p.number()
	if neg {
		v = -v
	}
	return name + op + lqFloat(v)
}

// lqRegexpParser says Loki takes a regexp stage's expression
// (log.NewRegexpParser): it compiles, with at least one named group, each
// name once.
func lqRegexpParser(v string) bool {
	re, err := regexp.Compile(v)
	if err != nil || re.NumSubexp() == 0 {
		return false
	}
	named := map[string]bool{}
	for _, n := range re.SubexpNames() {
		if n != "" {
			if named[n] {
				return false
			}
			named[n] = true
		}
	}
	return len(named) > 0
}

// lqPatternParser says Loki takes a pattern stage's expression
// (pattern.New): literal text and captures, <name> or <_>, a named one at
// least, none beside another, no name twice. A name is a letter or _ and then
// letters, digits and _ (its lexer's identifier).
func lqPatternParser(v string) bool {
	named := map[string]bool{}
	last := false // the last node was a capture
	for i := 0; i < len(v); {
		if v[i] == '<' {
			j := i + 1
			for j < len(v) && (lqLetter(v[j]) || j > i+1 && pqDigit(v[j])) {
				j++
			}
			if j > i+1 && j < len(v) && v[j] == '>' {
				if last {
					return false
				}
				last = true
				if name := v[i+1 : j]; name != "_" {
					if named[name] {
						return false
					}
					named[name] = true
				}
				i = j + 1
				continue
			}
		}
		last = false
		i++
	}
	return len(named) > 0
}
