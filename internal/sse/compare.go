package sse

import (
	"math"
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
// decide a condition, in order: the condition's own, when it is one, or,
// of a condition joining others with && and ||, each one's, and so on
// down. A comparison under ! or inside arithmetic isn't one: it decides
// the other way round, or not alone.
func Comparisons(e Expr) []Cmp {
	var out []Cmp
	walkCmp(e, func(c Cmp, _ []bool) { out = append(out, c) })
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
// lower number not past the upper.
func RangeEnds(e Expr) map[int]RangeEnd {
	type leaf struct {
		at    int
		value string
		above bool
		n     float64
	}
	out, at := map[int]RangeEnd{}, 0
	// Each run of one of && and || is gathered whole, its comparisons counted
	// in the order Comparisons has them.
	var walk func(e Expr)
	walk = func(e Expr) {
		if _, _, _, ok := Compared(e); ok {
			at++
			return
		}
		top, ok := e.(binary)
		if !ok || top.op != "&&" && top.op != "||" {
			return
		}
		var leaves []leaf
		var chain func(e Expr)
		chain = func(e Expr) {
			if v, op, n, ok := Compared(e); ok {
				leaves = append(leaves, leaf{at, Format(v), op == ">" || op == ">=", n})
				at++
				return
			}
			if b, ok := e.(binary); ok && b.op == top.op {
				chain(b.l)
				chain(b.r)
				return
			}
			walk(e)
		}
		chain(top.l)
		chain(top.r)
		byValue := map[string][]leaf{}
		for _, l := range leaves {
			byValue[l.value] = append(byValue[l.value], l)
		}
		for _, l := range leaves {
			for _, o := range byValue[l.value] {
				if o.above == l.above {
					continue
				}
				// Inside a range the lower end is the one the value is
				// above; outside, the one it is below.
				lower := l.above == (top.op == "&&")
				lo, hi := l.n, o.n
				if !lower {
					lo, hi = hi, lo
				}
				if lo > hi {
					continue
				}
				end := out[l.at]
				end.Lower, end.Others = lower, append(end.Others, o.n)
				out[l.at] = end
			}
		}
	}
	walk(e)
	return out
}

// Decided reports whether a condition holds, for each series, only where
// its comparisons (Comparisons) let it: a comparison; of && one side so at
// least, as the other only holds it back; of || both, as either holds it.
// Each comparison set to hold less then makes a condition that holds
// nowhere the condition doesn't, and where it does, holds by a comparison
// that held so. A value that isn't a comparison, under || or alone,
// decides it whatever the numbers, and so does any other operator, ! too.
func Decided(e Expr) bool {
	if _, _, _, ok := Compared(e); ok {
		return true
	}
	b, ok := e.(binary)
	switch {
	case !ok:
		return false
	case b.op == "&&":
		return Decided(b.l) || Decided(b.r)
	case b.op == "||":
		return Decided(b.l) && Decided(b.r)
	}
	return false
}

// walkCmp calls f with each comparison Comparisons finds, and the way to
// it: false for the left of each && or || on the way, true for the right.
func walkCmp(e Expr, f func(Cmp, []bool)) {
	var walk func(e Expr, path []bool)
	walk = func(e Expr, path []bool) {
		if v, op, n, ok := Compared(e); ok {
			f(Cmp{v, op, n}, path)
			return
		}
		if b, ok := e.(binary); ok && (b.op == "&&" || b.op == "||") {
			walk(b.l, append(path[:len(path):len(path)], false))
			walk(b.r, append(path[:len(path):len(path)], true))
		}
	}
	walk(e, nil)
}

// at replaces the comparison at the end of path with what with makes of
// it.
func at(e Expr, path []bool, with func(Expr) Expr) Expr {
	if len(path) == 0 {
		return with(e)
	}
	b := e.(binary)
	if path[0] {
		b.r = at(b.r, path[1:], with)
	} else {
		b.l = at(b.l, path[1:], with)
	}
	return b
}

// pathOf is the way to comparison i, as Comparisons counts them.
func pathOf(e Expr, i int) ([]bool, Cmp, bool) {
	n := 0
	var found []bool
	var cmp Cmp
	ok := false
	walkCmp(e, func(c Cmp, path []bool) {
		if n == i {
			found, cmp, ok = path, c, true
		}
		n++
	})
	return found, cmp, ok
}

// SetNumber is the expression with comparison i's number, as Comparisons
// counts them, set to v; the expression itself when it has no comparison
// i.
func SetNumber(e Expr, i int, v float64) Expr {
	path, c, ok := pathOf(e, i)
	if !ok {
		return e
	}
	return at(e, path, func(Expr) Expr { return Compare(c.Value, c.Op, v) })
}

// Decides is an expression giving, for each series of a condition, the
// value comparison i compares where the condition turns on it: holding with
// the comparison holding, and not without. Where the condition holds
// either way it gives +Inf for a comparison that holds above its number,
// -Inf for one below; where it holds neither way, NaN. ok is false when e
// has no comparison i.
func Decides(e Expr, i int) (Expr, bool) {
	path, c, ok := pathOf(e, i)
	if !ok {
		return nil, false
	}
	force := func(v float64) Expr {
		return at(e, path, func(cmp Expr) Expr { return forced{cmp, v} })
	}
	return decides{yes: force(1), no: force(0), value: c.Value, above: c.Op == ">" || c.Op == ">="}, true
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

// Unmoved are those parts of a condition, and the refs that stand alone
// among the parts, whose comparisons are another step's.
func Unmoved(e Expr) (parts []Unswept, refs []string) {
	var walk func(e Expr)
	walk = func(e Expr) {
		if _, _, _, ok := Compared(e); ok {
			return
		}
		switch x := e.(type) {
		case binary:
			switch {
			case x.op == "&&" || x.op == "||":
				walk(x.l)
				walk(x.r)
			case isComparison(x.op):
				parts = append(parts, Unswept{Expr: x})
			case Compares(x):
				parts = append(parts, Unswept{Expr: x, Inside: true})
			}
		case ref:
			refs = append(refs, string(x))
		default:
			if Compares(x) {
				parts = append(parts, Unswept{Expr: x, Inside: true})
			}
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
