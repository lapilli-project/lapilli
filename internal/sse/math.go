// Package sse evaluates Grafana's server-side expressions — math, threshold
// and their joins — on numbers lapilli already fetched, the way Grafana does
// when a rule is evaluated: a comparison gives 1 or 0, and two sets of series
// are paired by their labels.
package sse

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Item is one series' value at one evaluation, or, when Pts is set, the
// series itself: its points through time.
type Item struct {
	Labels map[string]string
	V      float64
	// Key is Labels as PairKey writes them, made once per series so that
	// pairing items needn't; empty, it is worked out when needed.
	Key string
	// Pts is the series' points, for a result that is a series to Grafana's
	// math (a range query, or math over one); nil for a number, and V is
	// then its value. A series with no points is a non-nil Pts that is
	// empty, which is not a number: its math has no points either. It is
	// one pointer, not the slices, so that an Item, of which an evaluation
	// makes a great many, all of them numbers, grows by 8 bytes and not 48
	// (see points.go).
	Pts *Samples
}

// LabelKey writes a label set as one string, equal for equal sets. A value
// holding a NUL can pass for the end of a label and the start of another, so
// it is not for telling sets apart that matter (see PairKey); it is kept as
// it is for the rule keys written with it.
func LabelKey(l map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(l)) {
		b.WriteString(k + "=" + l[k] + "\x00")
	}
	return b.String()
}

// PairKey writes a label set as one string, equal for equal sets and for
// those only: it is LabelKey's form, "name=value" and a NUL after each, but
// with a NUL in a name or a value, or an "=" in a name, written as an escape,
// so none can pass for the end of one label and the start of another. It is
// what series are paired and checked for repeats by, and it orders as
// LabelKey does for any set with no NUL in it.
func PairKey(l map[string]string) string {
	return keyOf(slices.Sorted(maps.Keys(l)), l)
}

// keyOf writes names, and their values in l unless it is nil.
func keyOf(names []string, l map[string]string) string {
	var b strings.Builder
	for _, k := range names {
		escape(&b, k, true)
		if l != nil {
			b.WriteByte('=')
			escape(&b, l[k], false)
		}
		b.WriteString("\x00\x00")
	}
	return b.String()
}

// escape writes s with each NUL as NUL 1 (so the end of a label, NUL NUL, is
// not found in it) and, in a name, each "=" as NUL 2.
func escape(b *strings.Builder, s string, name bool) {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == 0:
			b.WriteString("\x00\x01")
		case c == '=' && name:
			b.WriteString("\x00\x02")
		default:
			b.WriteByte(c)
		}
	}
}

func (it Item) key() string {
	if it.Key == "" && len(it.Labels) > 0 {
		return PairKey(it.Labels)
	}
	return it.Key
}

// Set is the values of every series a query or expression returned.
type Set []Item

// scalar is a number with no labels, which pairs with every item.
func scalar(v float64) Set { return Set{{V: v}} }

// Expr is a parsed math expression.
type Expr interface {
	// Eval works the expression out, with no limits but the default
	// bound of one evaluation's math (DefaultItems).
	Eval(refs func(string) (Set, bool)) (Set, error)
	Refs() []string
	eval(refs func(string) (Set, bool), run *Run) (Set, error)
}

// EvalIn works e out as a step of the evaluation run is: its pairs counted
// against the run's bound, and estimated against Grafana's limit.
func EvalIn(e Expr, refs func(string) (Set, bool), run *Run) (Set, error) {
	return e.eval(refs, run)
}

// ParseMath parses a Grafana math expression such as
// "$A * ($B >= 20)" or "$D > 10 && ${F} > ($H + 5)".
func ParseMath(s string) (Expr, error) {
	if len(s) > maxMathLen {
		return nil, fmt.Errorf("math expression of %d bytes: more than %d", len(s), maxMathLen)
	}
	p := &parser{toks: nil}
	if err := p.lex(s); err != nil {
		return nil, fmt.Errorf("math expression %q: %w", s, err)
	}
	e, err := p.expr(0)
	if err != nil {
		return nil, fmt.Errorf("math expression %q: %w", s, err)
	}
	if p.pos != len(p.toks) {
		return nil, fmt.Errorf("math expression %q: unexpected %q", s, p.toks[p.pos].s)
	}
	return e, nil
}

type tok struct {
	kind byte // n number, r ref, o operator, f function, ( )
	s    string
	v    float64
}

type parser struct {
	toks  []tok
	pos   int
	depth int
}

// A real expression is a line or two, its brackets a few deep. A longer or
// deeper one is refused before it is read, so that what comes from a file
// or a pull request can't run the parser, or the walks over its tree, out
// of stack.
const (
	maxMathLen   = 8192
	maxMathDepth = 32
)

func (p *parser) enter() error {
	// The expression itself is read at depth 1: its brackets are the rest.
	if p.depth++; p.depth > maxMathDepth+1 {
		return fmt.Errorf("its brackets are more than %d deep", maxMathDepth)
	}
	return nil
}

// symbols are the characters Grafana's lexer runs an operator together of,
// and operators the runs it takes (** too, which isn't read).
const symbols = "!<>=&|+-*/%"

var operators = map[string]bool{"!": true, "&&": true, "||": true, ">": true, "<": true, ">=": true, "<=": true,
	"==": true, "!=": true, "+": true, "-": true, "*": true, "/": true, "%": true}

func (p *parser) lex(s string) error {
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
		case c == '$':
			j := i + 1
			var name string
			if j < len(s) && s[j] == '{' {
				k := strings.IndexByte(s[j:], '}')
				if k < 0 {
					return fmt.Errorf("unclosed ${")
				}
				name, i = s[j+1:j+k], j+k+1
			} else {
				for j < len(s) && (isWord(rune(s[j]))) {
					j++
				}
				name, i = s[i+1:j], j
			}
			if name == "" {
				return fmt.Errorf("a $ with no name")
			}
			p.toks = append(p.toks, tok{kind: 'r', s: name})
		case c >= '0' && c <= '9' || c == '.':
			j := i
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.' || s[j] == 'e' || s[j] == 'E' ||
				(j > i && (s[j] == '-' || s[j] == '+') && (s[j-1] == 'e' || s[j-1] == 'E'))) {
				j++
			}
			v, err := strconv.ParseFloat(s[i:j], 64)
			if err != nil {
				return fmt.Errorf("number %q", s[i:j])
			}
			p.toks = append(p.toks, tok{kind: 'n', s: s[i:j], v: v})
			i = j
		case c == '(' || c == ')' || c == ',':
			p.toks = append(p.toks, tok{kind: c, s: string(c)})
			i++
		case unicode.IsLetter(rune(c)):
			j := i
			for j < len(s) && isWord(rune(s[j])) {
				j++
			}
			p.toks = append(p.toks, tok{kind: 'f', s: s[i:j]})
			i = j
		default:
			// Grafana's lexer (pkg/expr/mathexp/parse, lexSymbol) takes the
			// whole run of !<>=&|+-*/% as one operator, and refuses a run
			// that isn't one of its own: $A>-1, $A--$B and $A*-1 are
			// errors there, and ^ is no character of its at all. The
			// power operator of Grafana is **, which is not read here.
			j := i
			for j < len(s) && strings.IndexByte(symbols, s[j]) >= 0 {
				j++
			}
			if j == i || !operators[s[i:j]] {
				return fmt.Errorf("unexpected %q", s[i:max(j, i+1)])
			}
			p.toks = append(p.toks, tok{kind: 'o', s: s[i:j]})
			i = j
		}
	}
	return nil
}

func isConstant(name string) bool { _, ok := constants[name]; return ok }

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// Binding powers, loosest first, as in Grafana's (Go-like) grammar.
var prec = map[string]int{
	"||": 1, "&&": 2,
	"==": 3, "!=": 3, "<": 3, "<=": 3, ">": 3, ">=": 3,
	"+": 4, "-": 4,
	"*": 5, "/": 5, "%": 5,
}

func (p *parser) peek() *tok {
	if p.pos < len(p.toks) {
		return &p.toks[p.pos]
	}
	return nil
}

// expr parses operators binding at least as tightly as minPrec, by
// precedence climbing.
func (p *parser) expr(minPrec int) (Expr, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t == nil || t.kind != 'o' {
			return left, nil
		}
		bp, ok := prec[t.s]
		if !ok {
			return nil, fmt.Errorf("unexpected %q", t.s)
		}
		if bp < minPrec {
			return left, nil
		}
		p.pos++
		right, err := p.expr(bp + 1)
		if err != nil {
			return nil, err
		}
		left = binary{op: t.s, l: left, r: right}
	}
}

func (p *parser) unary() (Expr, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	t := p.peek()
	if t == nil {
		return nil, fmt.Errorf("ends too soon")
	}
	switch {
	case t.kind == 'o' && (t.s == "-" || t.s == "!"):
		p.pos++
		e, err := p.unary()
		if err != nil {
			return nil, err
		}
		return unaryOp{op: t.s, e: e}, nil
	case t.kind == 'n':
		p.pos++
		return number(t.v), nil
	case t.kind == 'r':
		p.pos++
		return ref(t.s), nil
	case t.kind == '(':
		p.pos++
		e, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		if t := p.peek(); t == nil || t.kind != ')' {
			return nil, fmt.Errorf("missing )")
		}
		p.pos++
		return e, nil
	case t.kind == 'f' && isConstant(t.s):
		// null(), nan(), inf(), infn(): no arguments.
		name := t.s
		p.pos++
		if next := p.peek(); next == nil || next.kind != '(' {
			return nil, fmt.Errorf("%s needs (", name)
		}
		p.pos++
		if t := p.peek(); t == nil || t.kind != ')' {
			return nil, fmt.Errorf("%s takes no argument", name)
		}
		p.pos++
		return constant(name), nil
	case t.kind == 'f':
		name := t.s
		fn, ok := funcs[name]
		if !ok {
			return nil, fmt.Errorf("function %s", name)
		}
		p.pos++
		if next := p.peek(); next == nil || next.kind != '(' {
			return nil, fmt.Errorf("%s needs (", name)
		}
		p.pos++
		arg, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		if t := p.peek(); t == nil || t.kind != ')' {
			return nil, fmt.Errorf("missing )")
		}
		p.pos++
		return call{name: name, fn: fn, arg: arg}, nil
	}
	return nil, fmt.Errorf("unexpected %q", t.s)
}

// perFloat is a function of a number as Grafana's perFloat gives it
// (pkg/expr/mathexp/funcs.go, v13.3.2): a value of none gives NaN, not none,
// and the function isn't called; a NaN it makes is math.NaN().
func perFloat(f func(float64) float64) func(float64) float64 {
	return func(v float64) float64 {
		if IsNone(v) {
			return math.NaN()
		}
		return Plain(f(v))
	}
}

var funcs = map[string]func(float64) float64{
	"abs": perFloat(math.Abs), "ceil": perFloat(math.Ceil), "floor": perFloat(math.Floor),
	"round": perFloat(math.Round), "log": perFloat(math.Log),
	"is_nan": perFloat(func(v float64) float64 { return b2f(math.IsNaN(v)) }),
	"is_inf": perFloat(func(v float64) float64 { return b2f(math.IsInf(v, 0)) }),
	// Grafana's (perNullableFloat): 1 for a real number, 0 for none, NaN or
	// an infinity. Its own conversion of a Prometheus rule fires on
	// is_number($A) || is_nan($A) || is_inf($A): every series the query
	// returns.
	"is_number": func(v float64) float64 { return b2f(!IsNone(v) && !math.IsNaN(v) && !math.IsInf(v, 0)) },
	// 1 for none and 0 for anything else, NaN included.
	"is_null": func(v float64) float64 { return b2f(IsNone(v)) },
}

// constants are the functions that take nothing and give a scalar
// (null(), nan(), inf() and infn()).
var constants = map[string]float64{"null": None, "nan": math.NaN(), "inf": math.Inf(1), "infn": math.Inf(-1)}

// constant is a function of no arguments: a number with no labels.
type constant string

func (c constant) Eval(refs func(string) (Set, bool)) (Set, error) { return c.eval(refs, nil) }
func (c constant) eval(func(string) (Set, bool), *Run) (Set, error) {
	return scalar(constants[string(c)]), nil
}
func (constant) Refs() []string { return nil }

type number float64

func (n number) Eval(refs func(string) (Set, bool)) (Set, error)  { return n.eval(refs, nil) }
func (n number) eval(func(string) (Set, bool), *Run) (Set, error) { return scalar(float64(n)), nil }
func (number) Refs() []string                                     { return nil }

type ref string

func (r ref) Eval(refs func(string) (Set, bool)) (Set, error) { return r.eval(refs, nil) }
func (r ref) eval(refs func(string) (Set, bool), _ *Run) (Set, error) {
	s, _ := refs(string(r))
	return s, nil
}
func (r ref) Refs() []string { return []string{string(r)} }

// Ref is the ref an expression is when it is one and nothing else: B of
// $B.
func Ref(e Expr) (string, bool) {
	r, ok := e.(ref)
	return string(r), ok
}

type unaryOp struct {
	op string
	e  Expr
}

func (u unaryOp) Eval(refs func(string) (Set, bool)) (Set, error) {
	return u.eval(refs, NewRun(Limits{}))
}
func (u unaryOp) eval(refs func(string) (Set, bool), run *Run) (Set, error) {
	in, err := u.e.eval(refs, run)
	if err != nil {
		return nil, err
	}
	if err := run.chargeStep(u, len(in)); err != nil {
		return nil, err
	}
	out := make(Set, len(in))
	f := func(x float64) float64 { return unary(u.op, x) }
	for i, it := range in {
		if it.Pts != nil {
			run.cur = u
			pts, err := run.mapPoints(it.Pts, f, len(in))
			if err != nil {
				return nil, err
			}
			out[i] = Item{Labels: it.Labels, Key: it.Key, Pts: pts}
			continue
		}
		out[i] = Item{Labels: it.Labels, Key: it.Key, V: f(it.V)}
	}
	return out, nil
}
func (u unaryOp) Refs() []string { return u.e.Refs() }

type call struct {
	name string
	fn   func(float64) float64
	arg  Expr
}

func (c call) Eval(refs func(string) (Set, bool)) (Set, error) { return c.eval(refs, NewRun(Limits{})) }
func (c call) eval(refs func(string) (Set, bool), run *Run) (Set, error) {
	in, err := c.arg.eval(refs, run)
	if err != nil {
		return nil, err
	}
	if err := run.chargeStep(c, len(in)); err != nil {
		return nil, err
	}
	out := make(Set, len(in))
	for i, it := range in {
		if it.Pts != nil {
			run.cur = c
			pts, err := run.mapPoints(it.Pts, c.fn, len(in))
			if err != nil {
				return nil, err
			}
			out[i] = Item{Labels: it.Labels, Key: it.Key, Pts: pts}
			continue
		}
		out[i] = Item{Labels: it.Labels, Key: it.Key, V: c.fn(it.V)}
	}
	return out, nil
}
func (c call) Refs() []string { return c.arg.Refs() }

type binary struct {
	op   string
	l, r Expr
}

func (b binary) Refs() []string { return append(b.l.Refs(), b.r.Refs()...) }

func (b binary) Eval(refs func(string) (Set, bool)) (Set, error) {
	return b.eval(refs, NewRun(Limits{}))
}
func (b binary) eval(refs func(string) (Set, bool), run *Run) (Set, error) {
	l, err := b.l.eval(refs, run)
	if err != nil {
		return nil, err
	}
	r, err := b.r.eval(refs, run)
	if err != nil {
		return nil, err
	}
	run.cur = b
	run.ptsL, run.ptsR = Points(b.l, run.lim.Points), Points(b.r, run.lim.Points)
	defer func() { run.ptsL, run.ptsR = 0, 0 }()
	return run.Join(l, r, func(x, y float64) float64 { return apply(b.op, x, y) })
}

// unary is Grafana's unaryOp (pkg/expr/mathexp/exp.go, v13.3.2): none stays
// none (unaryNumber, unarySeries), NaN is NaN before anything else, "!" is 1
// of 0 and 0 of any other number, "-" negates.
func unary(op string, x float64) float64 {
	if IsNone(x) {
		return None
	}
	if math.IsNaN(x) {
		return math.NaN()
	}
	if op == "!" {
		return b2f(x == 0)
	}
	return -x
}

// apply is Grafana's binaryOp (pkg/expr/mathexp/exp.go, v13.3.2): none on
// either side is none, before anything else, "||" and "&&" included (the
// scalar, number and series cases test for nil before they call it); "||"
// is 1 when its left is not 0, and "&&" 0 when its left is 0, before
// anything else, NaN's left included (NaN is not 0); otherwise NaN on either
// side is NaN, comparisons too. A NaN the arithmetic makes is math.NaN().
func apply(op string, x, y float64) float64 {
	if IsNone(x) || IsNone(y) {
		return None
	}
	switch op {
	case "||":
		if x != 0 {
			return 1
		}
	case "&&":
		if x == 0 {
			return 0
		}
	}
	if math.IsNaN(x) || math.IsNaN(y) {
		return math.NaN()
	}
	switch op {
	case "+":
		return Plain(x + y)
	case "-":
		return Plain(x - y)
	case "*":
		return Plain(x * y)
	case "/":
		return Plain(x / y)
	case "%":
		return Plain(math.Mod(x, y))
	case ">":
		return b2f(x > y)
	case ">=":
		return b2f(x >= y)
	case "<":
		return b2f(x < y)
	case "<=":
		return b2f(x <= y)
	case "==":
		return b2f(x == y)
	case "!=":
		return b2f(x != y)
	case "&&":
		return b2f(x != 0 && y != 0)
	case "||":
		return b2f(x != 0 || y != 0)
	}
	return math.NaN()
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// Compared splits a comparison of an expression with a number, such as
// "$B > 0.9" or "80 < $B", into the expression, the operator as if the
// number were on the right (>, >=, < or <=) and the number.
func Compared(e Expr) (value Expr, op string, n float64, ok bool) {
	b, isBinary := e.(binary)
	if !isBinary {
		return nil, "", 0, false
	}
	flip := map[string]string{">": "<", ">=": "<=", "<": ">", "<=": ">="}
	if _, cmp := flip[b.op]; !cmp {
		return nil, "", 0, false
	}
	if x, isNum := b.r.(number); isNum {
		if _, both := b.l.(number); !both {
			return b.l, b.op, float64(x), true
		}
	}
	if x, isNum := b.l.(number); isNum {
		return b.r, flip[b.op], float64(x), true
	}
	return nil, "", 0, false
}

// Compare is value compared with a number, as Compared splits it.
func Compare(value Expr, op string, n float64) Expr {
	return binary{op: op, l: value, r: number(n)}
}
