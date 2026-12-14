package sse

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// Format writes an expression back as math, with brackets where its
// operators need them: $A, abs($A - $B) > 5 && $C < 1.
func Format(e Expr) string {
	var b strings.Builder
	format(&b, e, 0)
	return b.String()
}

func format(b *strings.Builder, e Expr, outer int) {
	switch x := e.(type) {
	case number:
		v := float64(x)
		switch {
		case math.IsInf(v, 1):
			b.WriteString("(1/0)")
		case math.IsInf(v, -1):
			b.WriteString("(-1/0)")
		case math.IsNaN(v):
			b.WriteString("(0/0)")
		case v < 0:
			b.WriteString("(" + strconv.FormatFloat(v, 'g', -1, 64) + ")")
		default:
			b.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
		}
	case ref:
		if isPlain(string(x)) {
			b.WriteString("$" + string(x))
		} else {
			b.WriteString("${" + string(x) + "}")
		}
	case unaryOp:
		b.WriteString(x.op)
		// Grafana's lexer reads -- and !- as one operator, which isn't one.
		if _, again := x.e.(unaryOp); again {
			b.WriteString(" ")
		}
		format(b, x.e, 7)
	case call:
		b.WriteString(x.name + "(")
		format(b, x.arg, 0)
		b.WriteString(")")
	case constant:
		b.WriteString(string(x) + "()")
	case binary:
		p := prec[x.op]
		if p < outer {
			b.WriteString("(")
		}
		// The side that binds the other way round gets brackets: a - (b - c).
		format(b, x.l, p)
		b.WriteString(" " + x.op + " ")
		format(b, x.r, p+1)
		if p < outer {
			b.WriteString(")")
		}
	case forced:
		format(b, x.e, outer)
	case onNumbers:
		format(b, x.e, outer)
	default:
		b.WriteString("?")
	}
}

// isPlain is a ref that $ alone can be written with: ASCII letters,
// digits and _, as the lexer reads a ref byte by byte.
func isPlain(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 || !isWord(rune(c)) {
			return false
		}
	}
	return s != ""
}

// A Cmp is a comparison of an expression with a number in a condition.
type Cmp struct {
	Value Expr
	Op    string // >, >=, < or <=, as if the number were on the right
	N     float64
}

// Comparisons are the comparisons of an expression with a number that
// decide a condition: the condition's own, when it is one, or, of a
// condition joining others with && and ||, each one's, and so on down, those
// under !, and those a number scales (inside), too. A comparison under ! is
// given as what it holds by: !($A > 1) is $A <= 1, exactly, NaN and no
// value among them (unary and apply leave both as they are). The ones
// reached by && and || alone come first, in order, as they were counted
// before the others were read, then the others.
func Comparisons(e Expr) []Cmp {
	var out []Cmp
	for _, l := range leaves(e) {
		out = append(out, l.Cmp)
	}
	return out
}

// A RangeEnd is what a comparison is an end of a range with: the numbers of
// the other ends, and whether it is the lower one.
type RangeEnd struct {
	Others []float64
	Lower  bool
}

// RangeEnds are the comparisons of a condition, by their place among
// Comparisons, that are ends of a range: comparisons of one value, one above
// and one below, joined by && (inside the range) or || (outside it), the
// lower number not past the upper. Only comparisons reached by && and ||
// alone are: under ! or a scaling, how the two are joined isn't what the
// condition writes (!(a && b) is outside the range), and no range is read
// there.
func RangeEnds(e Expr) map[int]RangeEnd {
	// run is where a comparison's chain of one of && and || begins: two
	// comparisons of one run are joined by that operator alone.
	type run struct {
		from string
		op   string
	}
	plain := func(path []step) (run, bool) {
		x, r, from := e, run{}, make([]byte, 0, len(path))
		for _, s := range path {
			b, ok := x.(binary)
			if !ok || b.op != "&&" && b.op != "||" {
				return run{}, false
			}
			if b.op != r.op {
				r = run{string(from), b.op}
			}
			from = append(from, byte('0'+s))
			if x = b.l; s == right {
				x = b.r
			}
		}
		return r, r.op != ""
	}
	type end struct {
		at    int
		value string
		above bool
		n     float64
	}
	runs := map[run][]end{}
	for i, l := range leaves(e) {
		if r, ok := plain(l.path); ok {
			runs[r] = append(runs[r], end{i, Format(l.Value), l.Op == ">" || l.Op == ">=", l.N})
		}
	}
	out := map[int]RangeEnd{}
	for r, ends := range runs {
		byValue := map[string][]end{}
		for _, x := range ends {
			byValue[x.value] = append(byValue[x.value], x)
		}
		for _, x := range ends {
			for _, o := range byValue[x.value] {
				if o.above == x.above {
					continue
				}
				// Inside a range the lower end is the one the value is
				// above; outside, the one it is below.
				lower := x.above == (r.op == "&&")
				lo, hi := x.n, o.n
				if !lower {
					lo, hi = hi, lo
				}
				if lo > hi {
					continue
				}
				got := out[x.at]
				got.Lower, got.Others = lower, append(got.Others, o.n)
				out[x.at] = got
			}
		}
	}
	return out
}

// A leaf is a comparison of a condition: what it holds by, the way to its
// node (the steps through unary, call and binary nodes), whether it is under
// an odd number of !, and the operator its node writes.
type leaf struct {
	Cmp
	path []step
	neg  bool
	op   string
}

// step goes from a node to one of its children: a binary's left or right,
// or a unary's or a call's only one.
type step byte

const (
	left step = iota
	right
	only
)

// negated is the comparison that holds exactly where op doesn't: > and <=,
// >= and <. A NaN or no value gives NaN or none both ways.
var negated = map[string]string{">": "<=", "<=": ">", ">=": "<", "<": ">="}

// inside is the child of a node that is zero exactly where the node is, and
// NaN or none where it is: -x, abs(x), x times a number that is finite and
// not zero, or over one. ok is false for any other node.
func inside(e Expr) (child Expr, s step, ok bool) {
	switch x := e.(type) {
	case onNumbers:
		return x.e, only, true
	case unaryOp:
		if x.op == "-" {
			return x.e, only, true
		}
	case call:
		if x.name == "abs" {
			return x.arg, only, true
		}
	case binary:
		switch x.op {
		case "*":
			if scales(x.r) && !scaled(x.l) {
				return x.l, left, true
			}
			if scales(x.l) && !scaled(x.r) {
				return x.r, right, true
			}
		case "/":
			if scales(x.r) && !scaled(x.l) {
				return x.l, left, true
			}
		}
	}
	return nil, 0, false
}

// scaled reports whether a node is already a scaling, under -x and abs(x)
// or not. A scaling of one isn't walked through: two can come to 0 where
// what they scale isn't (1e-200 twice is under the smallest float).
func scaled(e Expr) bool {
	for {
		switch x := e.(type) {
		case onNumbers:
			e = x.e
		case unaryOp:
			if x.op != "-" {
				return false
			}
			e = x.e
		case call:
			if x.name != "abs" {
				return false
			}
			e = x.arg
		case binary:
			return x.op == "*" && (scales(x.l) || scales(x.r)) || x.op == "/" && scales(x.r)
		default:
			return false
		}
	}
}

// scales is a number, or its negation, finite and not zero.
func scales(e Expr) bool {
	if u, ok := e.(unaryOp); ok && u.op == "-" {
		e = u.e
	}
	n, ok := e.(number)
	v := float64(n)
	return ok && v != 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// leaves are a condition's comparisons, those reached by && and || alone
// first.
func leaves(e Expr) []leaf {
	var first, rest []leaf
	var walk func(e Expr, path []step, neg, plain bool)
	walk = func(e Expr, path []step, neg, plain bool) {
		down := func(s step) []step { return append(path[:len(path):len(path)], s) }
		if v, op, n, ok := Compared(e); ok {
			l := leaf{Cmp{v, op, n}, path, neg, op}
			if neg {
				l.Op = negated[op]
			}
			if plain {
				first = append(first, l)
			} else {
				rest = append(rest, l)
			}
			return
		}
		if b, ok := e.(binary); ok && (b.op == "&&" || b.op == "||") {
			walk(b.l, down(left), neg, plain)
			walk(b.r, down(right), neg, plain)
			return
		}
		if u, ok := e.(unaryOp); ok && u.op == "!" {
			walk(u.e, down(only), !neg, false)
			return
		}
		if c, s, ok := inside(e); ok {
			walk(c, down(s), neg, false)
		}
	}
	walk(e, nil, false, true)
	return append(first, rest...)
}

// Decided reports whether a condition holds, for each series, only where
// its comparisons (Comparisons) let it: a comparison; of && one side so at
// least, as the other only holds it back; of || both, as either holds it;
// under !, the other way round (!(a && b) holds by !a or by !b); -x, abs(x)
// and x times or over a number, as x. Each comparison set to hold less then
// makes a condition that holds nowhere the condition doesn't, and where it
// does, holds by a comparison that held so. A value that isn't a
// comparison, under || or alone, decides it whatever the numbers, and so
// does any other operator.
func Decided(e Expr) bool {
	_, stood, ok := Narrowed(e)
	return ok && len(stood) == 0
}

// Narrowed is the condition as it holds by its comparisons alone, for a
// replay to tell which firings held by them: a value beside them under ||
// (under !, under &&) is made never to hold, each comparison holds only
// where its value is a number (of NaN a comparison gives NaN, which Grafana
// fires on), ! is pushed down to the comparisons, and a scaling is left out.
// It holds nowhere the condition doesn't. stood are the comparisons, by
// their place in Comparisons, a value made never to hold can stand in for:
// those under an || one side of which holds with no comparison holding. ok
// is false when no comparison of it holds it.
func Narrowed(e Expr) (out Expr, stood []int, ok bool) {
	var sides [][]step
	out, _, ok = narrowed(e, false, nil, &sides)
	if ok {
		for i, l := range leaves(e) {
			if slices.ContainsFunc(sides, func(p []step) bool { return len(l.path) >= len(p) && slices.Equal(l.path[:len(p)], p) }) {
				stood = append(stood, i)
			}
		}
	}
	return out, stood, ok
}

// narrowed is Narrowed of the node at path, under an odd number of ! when
// neg: free is that it can hold with no comparison holding, and sides gets
// the paths of those a value stands in for.
func narrowed(e Expr, neg bool, path []step, sides *[][]step) (out Expr, free, ok bool) {
	down := func(s step) []step { return append(path[:len(path):len(path)], s) }
	// never is a value made never to hold, keeping its series and its none.
	never := func() Expr { return binary{op: "&&", l: number(0), r: e} }
	// as is a value as it holds, not decided by a comparison.
	as := func() Expr {
		if neg {
			return unaryOp{op: "!", e: e}
		}
		return e
	}
	if v, op, n, ok := Compared(e); ok {
		if neg {
			op = negated[op]
		}
		return onNumbers{Compare(v, op, n)}, false, true
	}
	if b, ok := e.(binary); ok && (b.op == "&&" || b.op == "||") {
		op := b.op
		if neg {
			op = map[string]string{"&&": "||", "||": "&&"}[op]
		}
		l, lf, lok := narrowed(b.l, neg, down(left), sides)
		r, rf, rok := narrowed(b.r, neg, down(right), sides)
		if !lok && !rok {
			return never(), true, false
		}
		free := lf && rf
		if op == "||" {
			if free = lf || rf; free {
				if lok {
					*sides = append(*sides, down(left))
				}
				if rok {
					*sides = append(*sides, down(right))
				}
			}
		}
		for _, side := range []struct {
			to *Expr
			ok bool
			of Expr
		}{{&l, lok, b.l}, {&r, rok, b.r}} {
			if side.ok {
				continue
			}
			v := side.of
			if neg {
				v = unaryOp{op: "!", e: v}
			}
			if op == "||" {
				v = binary{op: "&&", l: number(0), r: v}
			}
			*side.to = v
		}
		return binary{op: op, l: l, r: r}, free, true
	}
	if u, ok := e.(unaryOp); ok && u.op == "!" {
		out, free, ok := narrowed(u.e, !neg, down(only), sides)
		if !ok {
			return as(), true, false
		}
		return out, free, true
	}
	if c, s, ok := inside(e); ok {
		out, free, ok := narrowed(c, neg, down(s), sides)
		if !ok {
			return as(), true, false
		}
		return out, free, true
	}
	return as(), true, false
}

// Whole reports whether a condition is one comparison, under ! or scaled or
// not.
func Whole(e Expr) bool {
	for {
		if _, _, _, ok := Compared(e); ok {
			return true
		}
		if u, ok := e.(unaryOp); ok && u.op == "!" {
			e = u.e
			continue
		}
		c, _, ok := inside(e)
		if !ok {
			return false
		}
		e = c
	}
}

// at replaces the node at the end of path with what with makes of it.
func at(e Expr, path []step, with func(Expr) Expr) Expr {
	if len(path) == 0 {
		return with(e)
	}
	switch x := e.(type) {
	case binary:
		if path[0] == right {
			x.r = at(x.r, path[1:], with)
		} else {
			x.l = at(x.l, path[1:], with)
		}
		return x
	case unaryOp:
		x.e = at(x.e, path[1:], with)
		return x
	case call:
		x.arg = at(x.arg, path[1:], with)
		return x
	case onNumbers:
		x.e = at(x.e, path[1:], with)
		return x
	}
	return e
}

// leafAt is comparison i, as Comparisons counts them.
func leafAt(e Expr, i int) (leaf, bool) {
	ls := leaves(e)
	if i < 0 || i >= len(ls) {
		return leaf{}, false
	}
	return ls[i], true
}

// SetNumber is the expression with comparison i's number, as Comparisons
// counts them, set to v; the expression itself when it has no comparison
// i. Its node keeps its own operator: under !, the number moves the way the
// comparison Comparisons gives says.
func SetNumber(e Expr, i int, v float64) Expr {
	l, ok := leafAt(e, i)
	if !ok {
		return e
	}
	return at(e, l.path, func(Expr) Expr { return Compare(l.Value, l.op, v) })
}

// Decides is an expression giving, for each series of a condition, the
// value comparison i compares where the condition turns on it: holding with
// the comparison holding, and not without. Where the condition holds
// either way it gives +Inf for a comparison that holds above its number,
// -Inf for one below; where it holds neither way, NaN. ok is false when e
// has no comparison i.
func Decides(e Expr, i int) (Expr, bool) {
	l, ok := leafAt(e, i)
	if !ok {
		return nil, false
	}
	force := func(holds float64) Expr {
		if l.neg {
			holds = 1 - holds
		}
		return at(e, l.path, func(cmp Expr) Expr { return forced{cmp, holds} })
	}
	return decides{yes: force(1), no: force(0), value: l.Value, above: l.Op == ">" || l.Op == ">="}, true
}

// onNumbers is a comparison that holds only for a number: of NaN, which the
// comparison itself gives NaN for, it gives 0; of no value, none, as the
// comparison does.
type onNumbers struct{ e Expr }

func (o onNumbers) Refs() []string { return o.e.Refs() }
func (o onNumbers) Eval(refs func(string) (Set, bool)) (Set, error) {
	return o.eval(refs, NewRun(Limits{}))
}
func (o onNumbers) eval(refs func(string) (Set, bool), run *Run) (Set, error) {
	in, err := o.e.eval(refs, run)
	if err != nil {
		return nil, err
	}
	if err := run.chargeStep(o, len(in)); err != nil {
		return nil, err
	}
	out := make(Set, len(in))
	for i, it := range in {
		if math.IsNaN(it.V) && !IsNone(it.V) && it.Pts == nil {
			it.V = 0
		}
		out[i] = it
	}
	return out, nil
}

// forced is a comparison that gives v for each series it compares,
// whatever its values: the labels it gives, without what it says.
type forced struct {
	e Expr
	v float64
}

func (f forced) Eval(refs func(string) (Set, bool)) (Set, error) {
	return f.eval(refs, NewRun(Limits{}))
}
func (f forced) eval(refs func(string) (Set, bool), run *Run) (Set, error) {
	in, err := f.e.eval(refs, run)
	if err != nil {
		return nil, err
	}
	if err := run.chargeStep(f, len(in)); err != nil {
		return nil, err
	}
	out := make(Set, len(in))
	for i, it := range in {
		v := f.v
		if IsNone(it.V) {
			// A comparison with no value says neither yes nor no: the
			// condition over it has none, as Grafana's has.
			v = None
		}
		out[i] = Item{Labels: it.Labels, Key: it.Key, V: v}
	}
	return out, nil
}
func (f forced) Refs() []string { return f.e.Refs() }

type decides struct {
	yes, no, value Expr
	above          bool
}

func (d decides) Refs() []string { return append(d.yes.Refs(), d.value.Refs()...) }

func (d decides) Eval(refs func(string) (Set, bool)) (Set, error) {
	return d.eval(refs, NewRun(Limits{}))
}
func (d decides) eval(refs func(string) (Set, bool), run *Run) (Set, error) {
	// yes and no have the same series, in the same order: they are the
	// condition with only what one comparison says changed.
	yes, err := d.yes.eval(refs, run)
	if err != nil {
		return nil, err
	}
	no, err := d.no.eval(refs, run)
	if err != nil {
		return nil, err
	}
	if err := run.chargeStep(d, len(yes)); err != nil {
		return nil, err
	}
	both := make(Set, 0, len(yes))
	for i, it := range yes {
		if i >= len(no) {
			break
		}
		// A condition with no value either way (none) holds neither: it
		// says nothing of a comparison's number, as NaN doesn't.
		v := math.NaN()
		if !IsNone(it.V) && !IsNone(no[i].V) {
			v = b2f(it.V != 0)*2 + b2f(no[i].V != 0)
		}
		both = append(both, Item{Labels: it.Labels, Key: it.Key, V: v})
	}
	best := math.Inf(1)
	if !d.above {
		best = math.Inf(-1)
	}
	value, err := d.value.eval(refs, run)
	if err != nil {
		return nil, err
	}
	run.cur = d.value
	return run.Join(both, value, func(c, v float64) float64 {
		switch c {
		case 3: // either way
			return best
		case 2: // only with it
			if IsNone(v) {
				return math.NaN()
			}
			return v
		}
		return math.NaN()
	})
}

// An Unswept is a part of a condition, joined to the others by && and ||,
// that compares but has no number of its own Comparisons gives: its number
// is worked out, or, Inside, it is under ! or inside arithmetic.
type Unswept struct {
	Expr   Expr
	Inside bool
}

// Unmoved are the parts of a condition that compare and have no number of
// their own among Comparisons: a comparison with a value worked out, and one
// inside arithmetic other than a scaling Comparisons reads through; and the
// refs it reads.
func Unmoved(e Expr) (parts []Unswept, refs []string) {
	var walk func(e Expr)
	walk = func(e Expr) {
		if _, _, _, ok := Compared(e); ok {
			return
		}
		if b, ok := e.(binary); ok {
			switch {
			case b.op == "&&" || b.op == "||":
				walk(b.l)
				walk(b.r)
				return
			case isComparison(b.op):
				parts = append(parts, Unswept{Expr: b})
				return
			}
		}
		if u, ok := e.(unaryOp); ok && u.op == "!" {
			walk(u.e)
			return
		}
		if c, _, ok := inside(e); ok {
			walk(c)
			return
		}
		if r, ok := e.(ref); ok {
			refs = append(refs, string(r))
			return
		}
		if Compares(e) {
			parts = append(parts, Unswept{Expr: e, Inside: true})
		}
	}
	walk(e)
	return parts, refs
}

// Compares reports whether there is a comparison anywhere in e.
func Compares(e Expr) bool {
	switch x := e.(type) {
	case binary:
		return isComparison(x.op) || Compares(x.l) || Compares(x.r)
	case unaryOp:
		return Compares(x.e)
	case call:
		return Compares(x.arg)
	case forced:
		return Compares(x.e)
	}
	return false
}

func isComparison(op string) bool {
	switch op {
	case ">", ">=", "<", "<=", "==", "!=":
		return true
	}
	return false
}
