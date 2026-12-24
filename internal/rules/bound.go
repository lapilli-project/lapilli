package rules

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"lapilli.dev/internal/sse"
)

// NearBy is how close a rule's value has to come to the number its
// condition compares it with, as a share of that number, to have nearly
// caught an incident.
const NearBy = 0.2

// A Bound is a number a rule's condition compares a value with: the
// comparison holds while the value is above it (> or >=) or below it (< or
// <=).
type Bound struct {
	Op    string
	Value float64
	// At is which of the condition's numbers it is, as Bounds counts them,
	// those it leaves out too.
	At int
	// Of is the expression compared, cut short, when the comparison is an
	// operand of and, or or unless; "" when it is the whole condition.
	Of string
	// Unless is a comparison on the right of unless: the condition holds the
	// more, the less it does.
	Unless bool
	// Rest is a Grafana range's other end: the condition holds when the value
	// meets both ends, or, when Either, one of them.
	Rest   *Bound
	Either bool
	// Values is whether ValueOf reads the values it compares.
	Values bool
}

// Holds reports whether v meets the bound's own comparison, whatever the
// rest of the condition says.
func (b Bound) Holds(v float64) bool {
	switch b.Op {
	case ">":
		return v > b.Value
	case ">=":
		return v >= b.Value
	case "<":
		return v < b.Value
	case "<=":
		return v <= b.Value
	}
	return false
}

// Whole reports whether the condition, as far as it compares with b,
// holds for v with b's number at n: for a range, with its other end as it
// is.
func (b Bound) Whole(n, v float64) bool {
	own := Bound{Op: b.Op, Value: n}.Holds(v)
	switch {
	case b.Rest == nil:
		return own
	case b.Either:
		return own || b.Rest.Holds(v)
	}
	return own && b.Rest.Holds(v)
}

// Above reports whether the comparison holds above the bound.
func (b Bound) Above() bool { return b.Op == ">" || b.Op == ">=" }

// Lowers reports whether the condition holds more with a lower number:
// above it, or, on the right of unless, below it.
func (b Bound) Lowers() bool { return b.Above() != b.Unless }

// Bounds are the numbers a rule's condition compares a value with:
//
//   - in a Prometheus rule's expression, a comparison of an expression with
//     a number, without bool, outside brackets; of a set operation (and, or,
//     unless), each operand's, and so on down, whole operands in brackets
//     too; and of an operand in brackets under arithmetic ((a > 1) * 100),
//     which returns series only where those inside let it;
//   - a Grafana rule decided by a threshold: its one number, or a range's
//     two; or by a math expression that compares an expression with a
//     number, under ! (as what it holds by) or scaled or not
//     (sse.Comparisons).
//
// A number past what a float holds to the full is none: there is no share
// of it to come within.
func (r Rule) Bounds() []Bound {
	if r.Unsupported != "" {
		return nil
	}
	var out []Bound
	if m := r.Monitor; m != nil {
		if m.Composite != nil {
			return nil // it has no number of its own
		}
		if m.Query.Ranked() {
			return nil // how near its values came isn't known
		}
		// The threshold a firing starts at: critical alone, when there is a
		// warning, changes no firing.
		v, _ := m.Start()
		switch m.Query.Op {
		case ">", ">=", "<", "<=":
			out = append(out, Bound{Op: m.Query.Op, Value: v, Values: true})
		}
	} else if r.Graph == nil {
		cs := comparisons(r.Expr)
		for i, c := range cs {
			b := Bound{Op: c.op, Value: c.n, At: i, Unless: c.unless, Values: c.values}
			if c.part {
				b.Of = short(c.value)
			}
			out = append(out, b)
		}
	} else if st, ok := r.Graph.Steps[r.Graph.Cond]; ok {
		switch {
		case st.Threshold != nil:
			t := st.Threshold
			if op, one := thresholdOps[t.Type]; one {
				out = append(out, Bound{Op: op, Value: t.A, Values: true})
			} else if rg, ok := rangeOps[t.Type]; ok && fine(t.A) && fine(t.B) {
				out = append(out,
					Bound{Op: rg.lo, Value: t.A, Rest: &Bound{Op: rg.hi, Value: t.B}, Either: rg.either, Values: true},
					Bound{Op: rg.hi, Value: t.B, At: 1, Rest: &Bound{Op: rg.lo, Value: t.A}, Either: rg.either, Values: true})
			}
		case st.Math != nil:
			// A comparison that is the whole condition is one of its own;
			// any other is named by what it compares.
			whole := sse.Whole(st.Math)
			for i, c := range sse.Comparisons(st.Math) {
				b := Bound{Op: c.Op, Value: c.N, At: i, Values: true}
				if !whole {
					b.Of = short(sse.Format(c.Value))
				}
				out = append(out, b)
			}
		case st.Classic != nil:
			out = append(out, st.Classic.bounds()...)
		}
	}
	return slices.DeleteFunc(out, func(b Bound) bool { return !fine(b.Value) })
}

// BoundsDecide reports whether a rule's condition holds only where its
// Bounds let it, every one of them read: each set further the way the
// condition holds less (on the right of unless, the way its own comparison
// holds more) makes a condition that holds for no alert the rule's doesn't,
// and holds by comparisons that held that much further. So:
//
//   - in PromQL, a comparison with a number; of and, one side so at least,
//     as the other only holds it back; of unless, its left; of or, both, as
//     either fires it alone; of arithmetic, an operand in brackets so, as
//     the result has no series it hasn't; in brackets, as without. Another
//     value under or, or alone, decides it whatever the numbers;
//   - in Grafana, a threshold, of one number or a range; a math expression
//     as sse.Decided reads it; classic conditions of which every one
//     compares above or below a number or within or outside a range.
//
// ok is false for any other, and for one with a comparison whose number
// isn't among Bounds (one a float doesn't hold to the full).
func (r Rule) BoundsDecide() bool {
	if r.Unsupported != "" {
		return false
	}
	bs := r.Bounds()
	if len(bs) == 0 {
		return false
	}
	if r.Monitor != nil {
		return true
	}
	if r.Graph == nil {
		// Of LogQL, a comment Loki reads that PromQL doesn't (// and /* */)
		// can hide what reads as a bound here: nothing is said of it.
		if r.Logs != "" && !plainLogQL(r.Expr) {
			return false
		}
		return len(r.Expr) <= maxExpr && len(comparisons(r.Expr)) == len(bs) && decides(r.Expr, 0)
	}
	st, ok := r.Graph.Steps[r.Graph.Cond]
	switch {
	case !ok:
		return false
	case st.Threshold != nil:
		return true // one number, or a range's two (Bounds)
	case st.Math != nil:
		return len(sse.Comparisons(st.Math)) == len(bs) && sse.Decided(st.Math)
	case st.Classic != nil:
		n := 0
		for _, cd := range st.Classic.Conds {
			_, one := thresholdOps[cd.Type]
			_, rg := rangeOps[cd.Type]
			switch {
			case one && len(cd.Params) > 0:
				n++ // its first number, as bounds reads it
			case rg && len(cd.Params) == 2:
				n += 2
			default:
				return false
			}
		}
		return n == len(bs)
	}
	return false
}

// Compares is what a bound of the rule's compares, as one value is told
// from another: of PromQL, the expression without brackets around the
// whole of it, comments and spaces around it, its spaces one, uncut, so
// that (x) > 1 and x < 5 compare one value; of a Grafana rule, Of, which
// is written out afresh. "" for a bound not of the rule's.
func (r Rule) Compares(b Bound) string { return r.ComparesAll([]Bound{b})[0] }

// ComparesAll is Compares for each of bs, reading a PromQL expression once
// for all of them.
func (r Rule) ComparesAll(bs []Bound) []string {
	out := make([]string, len(bs))
	if m := r.Monitor; m != nil {
		of := "critical"
		if _, warning := m.Start(); warning {
			of = "warning"
		}
		for i := range out {
			out[i] = of
		}
		return out
	}
	if r.Graph != nil {
		for i, b := range bs {
			out[i] = b.Of
		}
		return out
	}
	cs := comparisons(r.Expr)
	for i, b := range bs {
		if b.At >= 0 && b.At < len(cs) {
			out[i] = strings.Join(strings.Fields(unwrap(cs[b.At].value)), " ")
		}
	}
	return out
}

// ByBounds is the rule as it holds by its Bounds alone, for a replay with
// each set further to tell which of its firings held by them: a value that
// would hold it, or a part of it, whatever the numbers there, beside them
// under or, is taken out, and a Grafana math comparison holds only for a
// number (sse.Narrowed). It holds for no alert the rule doesn't. stood are
// the bounds (Bound.At) such a value can stand in for. ok is false when no
// bound holds the rule, or that can't be told.
func (r Rule) ByBounds() (out Rule, stood []int, ok bool) {
	if r.Graph != nil && r.BoundsDecide() && r.Graph.Steps[r.Graph.Cond].Math == nil {
		return r, nil, true
	}
	bs := r.Bounds()
	if len(bs) == 0 {
		return r, nil, false
	}
	out = r
	if r.Graph == nil {
		cs := comparisons(r.Expr)
		if r.Logs != "" && !plainLogQL(r.Expr) || len(r.Expr) > maxExpr || len(cs) != len(bs) {
			return r, nil, false
		}
		n := narrowing{}
		expr, _, ok := n.narrowed(r.Expr, 0, 0)
		if !ok || n.refused {
			return r, nil, false
		}
		out.Expr = expr
		for _, b := range bs {
			at := cs[b.At].at
			if slices.ContainsFunc(n.stood, func(s [2]int) bool { return s[0] <= at && at < s[1] }) {
				stood = append(stood, b.At)
			}
		}
		return out, stood, true
	}
	st, has := r.Graph.Steps[r.Graph.Cond]
	if !has || st.Math == nil || len(sse.Comparisons(st.Math)) != len(bs) {
		return r, nil, false
	}
	e, stood, ok := sse.Narrowed(st.Math)
	if !ok {
		return r, nil, false
	}
	g := *r.Graph
	g.Steps = maps.Clone(g.Steps)
	g.Steps[g.Cond] = Step{Math: e}
	out.Graph = &g
	return out, stood, true
}

// decides is BoundsDecide of a PromQL expression, as operands reads it.
func decides(expr string, depth int) bool {
	lo, hi, ok := trimmed(expr)
	if !ok || lo >= hi || depth > maxDepth {
		return false
	}
	expr = expr[lo:hi]
	if expr[0] == '(' && closing(expr, 0) == len(expr)-1 {
		return decides(expr[1:len(expr)-1], depth+1)
	}
	ops, ok := setOps(expr)
	if !ok {
		return false
	}
	if len(ops) == 0 {
		if _, ok := compared(expr); ok {
			return true
		}
		return slices.ContainsFunc(groups(expr), func(g group) bool { return decides(expr[g.lo:g.hi], depth+1) })
	}
	// or binds least: each of its operands decides it.
	if slices.ContainsFunc(ops, func(o setOp) bool { return o.word == "or" }) {
		start := 0
		for _, o := range ops {
			if o.word == "or" {
				if !decides(expr[start:o.at], depth+1) {
					return false
				}
				start = o.end
			}
		}
		return decides(expr[start:], depth+1)
	}
	// and and unless, from the left: and decides it by either side, unless
	// by its left alone. An operand with nothing in it isn't PromQL.
	if lo, hi, _ := trimmed(expr[:ops[0].at]); lo >= hi {
		return false
	}
	d := decides(expr[:ops[0].at], depth+1)
	for i, o := range ops {
		end := len(expr)
		if i+1 < len(ops) {
			end = ops[i+1].at
		}
		operand := expr[o.end:end]
		if lo, hi, _ := trimmed(operand); lo >= hi {
			return false
		}
		if o.word == "and" {
			d = d || decides(operand, depth+1)
		}
	}
	return d
}

// bounds are the numbers of classic conditions that compare above or below
// one, by their place among all the conditions' numbers: each named by its
// reducer and query, as avg(A); a range's two ends, its lower first,
// compared again by replaying.
func (c *Classic) bounds() []Bound {
	var out []Bound
	at := 0
	for _, cd := range c.Conds {
		of := cd.Reducer + "(" + cd.Query + ")"
		if cd.Instant {
			of = cd.Query
		}
		if op, one := thresholdOps[cd.Type]; one && len(cd.Params) > 0 {
			out = append(out, Bound{Op: op, Value: cd.Params[0], At: at, Of: of, Values: true})
		} else if rg, ok := rangeOps[cd.Type]; ok && len(cd.Params) == 2 {
			// Grafana takes a range's two numbers either way round.
			lo, hi := at, at+1
			if cd.Params[0] > cd.Params[1] {
				lo, hi = hi, lo
			}
			a, b := cd.Params[lo-at], cd.Params[hi-at]
			out = append(out,
				Bound{Op: rg.lo, Value: a, At: lo, Of: of, Rest: &Bound{Op: rg.hi, Value: b}, Either: rg.either},
				Bound{Op: rg.hi, Value: b, At: hi, Of: of, Rest: &Bound{Op: rg.lo, Value: a}, Either: rg.either})
		}
		at += len(cd.Params)
	}
	return out
}

// param is which condition and which of its numbers a bound's At is.
func (c *Classic) param(at int) (cond, i int, ok bool) {
	for j, cd := range c.Conds {
		if at < len(cd.Params) {
			return j, at, true
		}
		at -= len(cd.Params)
	}
	return 0, 0, false
}

// fine is a number a float holds to the full, or nothing; and one whose
// round numbers (grid) a float holds too: a number under 1e-300 is a bound
// of none, as a tenth of its leading figure has no power of ten a float
// holds, so that the next round number would be NaN.
func fine(v float64) bool {
	return v == 0 || math.Abs(v) >= 1e-300 && math.Abs(v) <= math.MaxFloat64
}

// ValueOf is, for a bound with Values, the rule whose condition returns the
// values it compares, as far as any could come within NearBy of it: a
// Prometheus rule with the number at its Furthest, so the history returns
// those past that where the rest of the expression holds; a Grafana rule
// decided by its threshold's input, or by its math expression without the
// comparison. ok is false for a bound without Values.
func (r Rule) ValueOf(b Bound) (Rule, bool) {
	if !b.Values || r.Unsupported != "" {
		return Rule{}, false
	}
	if r.Graph == nil {
		// A monitor's too: its values are asked of the history whatever its
		// number.
		return r.WithBound(b, b.Furthest()), true
	}
	value := r
	value.Labels = maps.Clone(r.Labels)
	g := *r.Graph
	st := g.Steps[g.Cond]
	switch {
	case st.Threshold != nil:
		g.Cond = st.Threshold.Input
	case st.Math != nil && wholeComparison(st.Math):
		e, _, _, _ := sse.Compared(st.Math)
		g.Steps = maps.Clone(g.Steps)
		g.Steps[g.Cond] = Step{Math: e}
	case st.Math != nil:
		e, ok := sse.Decides(st.Math, b.At)
		if !ok {
			return Rule{}, false
		}
		g.Steps = maps.Clone(g.Steps)
		g.Steps[g.Cond] = Step{Math: e}
	case st.Classic != nil:
		cond, _, ok := st.Classic.param(b.At)
		if !ok {
			return Rule{}, false
		}
		c := *st.Classic
		c.Of = cond + 1
		g.Steps = maps.Clone(g.Steps)
		g.Steps[g.Cond] = Step{Classic: &c}
	default:
		return Rule{}, false
	}
	value.Graph = &g
	return value, true
}

// Operand is the expression a Prometheus rule's bound b compares with its
// number, as written: ok is false for a Grafana rule, a rule that can't be
// replayed, a bound of the rule without Values, or one the rule hasn't.
func (r Rule) Operand(b Bound) (expr string, ok bool) {
	if r.Graph != nil || r.Unsupported != "" || !b.Values {
		return "", false
	}
	cs := comparisons(r.Expr)
	if b.At < 0 || b.At >= len(cs) || cs[b.At].op != b.Op {
		return "", false
	}
	return cs[b.At].value, cs[b.At].value != ""
}

// WithBound is the rule with b's number set to v; the rule itself when b
// isn't one of its Bounds.
func (r Rule) WithBound(b Bound, v float64) Rule {
	if !slices.ContainsFunc(r.Bounds(), func(x Bound) bool { return x.At == b.At && x.Op == b.Op }) {
		return r
	}
	n := strconv.FormatFloat(v, 'g', -1, 64)
	out := r
	if r.Monitor != nil {
		return r.withMonitorStart(v)
	}
	if r.Graph == nil {
		c := comparisons(r.Expr)[b.At]
		// A number written up against a word, as in and+5, stays apart from
		// it without its sign.
		if c.at > 0 && isWordByte(r.Expr[c.at-1]) {
			n = " " + n
		}
		if c.end < len(r.Expr) && (isWordByte(r.Expr[c.end]) || r.Expr[c.end] == '.') {
			n += " "
		}
		out.Expr = r.Expr[:c.at] + n + r.Expr[c.end:]
		return out
	}
	g := *r.Graph
	g.Steps = maps.Clone(r.Graph.Steps)
	g.Steps[g.Cond] = numberSet(g.Steps[g.Cond], b.At, v)
	out.Graph = &g
	// Grafana starts a rule's alerts afresh when it changes; a version with
	// the new number is another rule.
	out.Digest = r.Digest + " " + strconv.Itoa(b.At) + b.Op + n
	if r.Exact != "" {
		out.Exact = r.Exact + " " + strconv.Itoa(b.At) + b.Op + n
	}
	if r.Fingerprint != "" {
		out.Fingerprint = r.Fingerprint + " " + strconv.Itoa(b.At) + b.Op + n
	}
	if r.FingerprintFrom134 != "" {
		out.FingerprintFrom134 = r.FingerprintFrom134 + " " + strconv.Itoa(b.At) + b.Op + n
	}
	return out
}

// WithBounds is WithBound of each of bs in turn, each set to what to gives
// for it, made in one pass over the condition: a condition may compare
// thousands of values with numbers, and setting them one at a time reads and
// copies it once for each.
func (r Rule) WithBounds(bs []Bound, to func(Bound) float64) Rule {
	if r.Monitor != nil {
		for _, b := range bs {
			r = r.WithBound(b, to(b))
		}
		return r
	}
	type at struct {
		at int
		op string
	}
	has := map[at]bool{}
	for _, b := range r.Bounds() {
		has[at{b.At, b.Op}] = true
	}
	values := map[int]float64{} // by Bound.At
	var order []int
	var added strings.Builder
	for _, b := range bs {
		if !has[at{b.At, b.Op}] {
			continue
		}
		v := to(b)
		if _, ok := values[b.At]; !ok {
			order = append(order, b.At)
		}
		values[b.At] = v
		added.WriteString(" " + strconv.Itoa(b.At) + b.Op + strconv.FormatFloat(v, 'g', -1, 64))
	}
	if len(order) == 0 {
		return r
	}
	out := r
	if r.Graph == nil {
		cs := comparisons(r.Expr)
		slices.SortFunc(order, func(a, b int) int { return cs[a].at - cs[b].at })
		var expr strings.Builder
		done := 0
		for _, i := range order {
			c := cs[i]
			n := strconv.FormatFloat(values[i], 'g', -1, 64)
			// As WithBound keeps a number apart from a word.
			if c.at > 0 && isWordByte(r.Expr[c.at-1]) {
				n = " " + n
			}
			if c.end < len(r.Expr) && (isWordByte(r.Expr[c.end]) || r.Expr[c.end] == '.') {
				n += " "
			}
			expr.WriteString(r.Expr[done:c.at])
			expr.WriteString(n)
			done = c.end
		}
		expr.WriteString(r.Expr[done:])
		out.Expr = expr.String()
		return out
	}
	g := *r.Graph
	g.Steps = maps.Clone(r.Graph.Steps)
	st := g.Steps[g.Cond]
	switch {
	case st.Threshold != nil:
		t := *st.Threshold
		for i, v := range values {
			if i == 1 {
				t.B = v
			} else {
				t.A = v
			}
		}
		st.Threshold = &t
	case st.Classic != nil:
		c := *st.Classic
		c.Conds = slices.Clone(c.Conds)
		// The bounds of a condition are its parameters in turn (param).
		first := 0
		for j := range c.Conds {
			n := len(c.Conds[j].Params)
			cloned := false
			for i := range n {
				v, ok := values[first+i]
				if !ok {
					continue
				}
				if !cloned {
					c.Conds[j].Params, cloned = slices.Clone(c.Conds[j].Params), true
				}
				c.Conds[j].Params[i] = v
			}
			first += n
		}
		st.Classic = &c
	default:
		st.Math = sse.SetNumbers(st.Math, values)
	}
	g.Steps[g.Cond] = st
	out.Graph = &g
	// As WithBound makes each another rule.
	out.Digest = r.Digest + added.String()
	if r.Exact != "" {
		out.Exact = r.Exact + added.String()
	}
	if r.Fingerprint != "" {
		out.Fingerprint = r.Fingerprint + added.String()
	}
	if r.FingerprintFrom134 != "" {
		out.FingerprintFrom134 = r.FingerprintFrom134 + added.String()
	}
	return out
}

var thresholdOps = map[string]string{"gt": ">", "gte": ">=", "lt": "<", "lte": "<="}

// rangeOps are how a range's two ends compare: lo the first value's, hi the
// second's, and whether the value need meet only one of them.
var rangeOps = map[string]struct {
	lo, hi string
	either bool
}{
	"within_range": {">", "<", false}, "within_range_included": {">=", "<=", false},
	"outside_range": {"<", ">", true}, "outside_range_included": {"<=", ">=", true},
}

// comparison is a comparison with a number in a PromQL expression: the
// other side, the operator as if the number were on the right, the number,
// where the number is written, whether it is on the right of unless,
// whether the expression returns the other side's values where it holds,
// and whether it is an operand of a set operation.
type comparison struct {
	value                string
	op                   string
	n                    float64
	at, end              int
	unless, values, part bool
}

// How much of an expression is read for its comparisons: each level of
// brackets reads the text inside again, so a long or deep one isn't.
const (
	maxExpr  = 16 << 10
	maxDepth = 32
)

// ReadExpr reads an expression as Lapilli reads one, without a PromQL
// parser of its own: its strings end, its brackets match, 16 KiB and 32
// levels of brackets at most, as the near misses read their rules. Nil
// says it reads; not that the history takes it as written.
func ReadExpr(expr string) error {
	switch {
	case strings.TrimSpace(expr) == "":
		return errors.New("it is empty")
	case len(expr) > maxExpr:
		return fmt.Errorf("it is longer than %d KiB", maxExpr>>10)
	}
	deepest := 0
	if !walk(expr, func(_, depth int) { deepest = max(deepest, depth) }) {
		return errors.New("a string doesn't end, or a bracket isn't matched")
	}
	if deepest >= maxDepth {
		return fmt.Errorf("its brackets are more than %d deep", maxDepth)
	}
	return nil
}

// comparisons are a PromQL expression's comparisons with a number: its
// own, when it is one, or else each operand's of a set operation, and so on
// down, so far; and those of an operand in brackets under arithmetic, after
// all the others, which keep the places they had before these were read. A
// comparison in brackets otherwise is part of a value.
func comparisons(expr string) []comparison {
	if len(expr) > maxExpr {
		return nil
	}
	var out, inside []comparison
	operands(expr, 0, 0, false, true, false, &out, &inside)
	return append(out, inside...)
}

// operands adds the comparisons of expr, which starts at off in the whole
// expression, to out, and those under arithmetic to inside; unless says it
// is on the right of unless, values that the whole returns its values, and
// part that it is an operand.
func operands(expr string, off, depth int, unless, values, part bool, out, inside *[]comparison) {
	lo, hi, ok := trimmed(expr)
	if !ok || lo >= hi || depth > maxDepth {
		return
	}
	depth++
	if expr[lo] == '(' && closing(expr, lo) == hi-1 {
		operands(expr[lo+1:hi-1], off+lo+1, depth, unless, values, part, out, inside)
		return
	}
	ops, ok := setOps(expr)
	if !ok {
		return
	}
	if len(ops) == 0 {
		if c, ok := compared(expr); ok {
			c.at, c.end, c.unless, c.values, c.part = c.at+off, c.end+off, unless, values, part
			*out = append(*out, c)
			return
		}
		for _, g := range groups(expr) {
			// What the arithmetic returns aren't the values compared.
			operands(expr[g.lo:g.hi], off+g.lo, depth, unless, false, true, inside, inside)
		}
		return
	}
	// or binds least, and returns the values of either side.
	if slices.ContainsFunc(ops, func(o setOp) bool { return o.word == "or" }) {
		start := 0
		for _, o := range ops {
			if o.word == "or" {
				operands(expr[start:o.at], off+start, depth, unless, false, true, out, inside)
				start = o.end
			}
		}
		operands(expr[start:], off+start, depth, unless, false, true, out, inside)
		return
	}
	// and and unless return the values of their left.
	start, against := 0, unless
	for i, o := range ops {
		operands(expr[start:o.at], off+start, depth, against, values && i == 0, true, out, inside)
		start, against = o.end, unless != (o.word == "unless")
	}
	operands(expr[start:], off+start, depth, against, false, true, out, inside)
}

// exprRead, when set, is told how many bytes of an expression each walk
// over it, and each setOps, reads: the tests count what reading a rule's
// expression costs by them (TestBoundsEdges, TestEventWindowBounded), each
// level of brackets reading the text inside again, to maxDepth.
var exprRead func(n int)

// walk calls f with the offset of each byte of expr outside comments and
// spaces, and the depth of brackets it is at: a bracket at the depth
// outside it, and a string as its two quotes. ok is false when a string
// doesn't end or a bracket isn't matched.
func walk(expr string, f func(i, depth int)) bool {
	if exprRead != nil {
		exprRead(len(expr))
	}
	depth := 0
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for ; j < len(expr) && expr[j] != c; j++ {
				if expr[j] == '\\' && c != '`' {
					j++
				}
			}
			if j >= len(expr) {
				return false
			}
			f(i, depth)
			f(j, depth)
			i = j
		case c == '(' || c == '[' || c == '{':
			f(i, depth)
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth--; depth < 0 {
				return false
			}
			f(i, depth)
		case c < 0x80 && unicode.IsSpace(rune(c)):
		default:
			f(i, depth)
		}
	}
	return depth == 0
}

// trimmed is where expr's text is, comments and spaces aside.
func trimmed(expr string) (lo, hi int, ok bool) {
	lo = -1
	ok = walk(expr, func(i, _ int) {
		if lo < 0 {
			lo = i
		}
		hi = i + 1
	})
	return max(lo, 0), hi, ok
}

// closing is where the bracket at open closes; -1 when it doesn't.
func closing(expr string, open int) int {
	at, depth := -1, -1
	walk(expr, func(i, d int) {
		switch {
		case i == open:
			depth = d
		case at < 0 && depth >= 0 && i > open && d == depth && strings.IndexByte(")]}", expr[i]) >= 0:
			at = i
		}
	})
	return at
}

// A setOp is and, or or unless outside brackets, with its on(...) or
// ignoring(...).
type setOp struct {
	word    string
	at, end int
}

// setOps are expr's set operators outside brackets, in order.
func setOps(expr string) ([]setOp, bool) {
	if exprRead != nil {
		exprRead(len(expr))
	}
	var ops []setOp
	depth := 0
	// operand says what came last, but for spaces and comments, was an
	// operand (a word, a number, a string, a ), ] or }): only after one is
	// and, or or unless an operator; first, or after an operator, it is a
	// metric's name, as Prometheus reads it.
	operand := false
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for ; j < len(expr) && expr[j] != c; j++ {
				if expr[j] == '\\' && c != '`' {
					j++
				}
			}
			if j >= len(expr) {
				return nil, false
			}
			i = j
			operand = true
		case c == '(' || c == '[' || c == '{':
			depth++
			operand = false
		case c == ')' || c == ']' || c == '}':
			if depth--; depth < 0 {
				return nil, false
			}
			operand = true
		case depth == 0 && isWordByte(c):
			j := i
			for j < len(expr) && isWordByte(expr[j]) {
				j++
			}
			word := strings.ToLower(expr[i:j])
			if word != "and" && word != "or" && word != "unless" || !operand {
				// bool, atan2 and the bitwise operators are no operand.
				operand = word != "bool" && word != "atan2" && word != "bitand" && word != "bitor" && word != "bitxor"
				i = j - 1
				continue
			}
			operand = false
			op := setOp{word, i, j}
			// A matching modifier belongs to the operator.
			k := skipSpace(expr, j)
			m := k
			for m < len(expr) && isWordByte(expr[m]) {
				m++
			}
			if w := strings.ToLower(expr[k:m]); w == "on" || w == "ignoring" {
				p := skipSpace(expr, m)
				if p < len(expr) && expr[p] == '(' {
					if q := strings.IndexByte(expr[p:], ')'); q >= 0 {
						op.end = p + q + 1
					}
				}
			}
			ops = append(ops, op)
			i = op.end - 1
		case c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '.':
			operand = false // a . is part of a number, 1. or .5
		}
	}
	return ops, depth == 0
}

// skipSpace is where the text after i starts, spaces and comments aside.
func skipSpace(expr string, i int) int {
	for i < len(expr) {
		switch c := expr[i]; {
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
		case c < 0x80 && unicode.IsSpace(rune(c)):
			i++
		default:
			return i
		}
	}
	return i
}

// short is an expression as a person reads it in a line: without comments,
// its spaces one, and cut at forty characters.
func short(expr string) string {
	var b strings.Builder
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
			continue
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for ; j < len(expr) && expr[j] != c; j++ {
				if expr[j] == '\\' && c != '`' {
					j++
				}
			}
			j = min(j, len(expr)-1)
			b.WriteString(expr[i : j+1])
			i = j
			continue
		}
		b.WriteByte(c)
	}
	s := []rune(strings.Join(strings.Fields(b.String()), " "))
	if len(s) > 40 {
		return string(s[:39]) + "…"
	}
	return string(s)
}

// compared reads a PromQL expression with no set operation outside
// brackets as a comparison with a number, if it is one. It reads only as
// much PromQL as that takes: brackets, strings, comments and the words
// and, or, unless and bool.
func compared(expr string) (comparison, bool) {
	type op struct{ at, end int }
	var ops []op
	depth := 0
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for ; j < len(expr) && expr[j] != c; j++ {
				if expr[j] == '\\' && c != '`' {
					j++
				}
			}
			if j >= len(expr) {
				return comparison{}, false
			}
			i = j
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth--; depth < 0 {
				return comparison{}, false
			}
		case depth > 0:
		case c == '>' || c == '<' || c == '=' || c == '!':
			end := i + 1
			if end < len(expr) && expr[end] == '=' {
				end++
			}
			switch s := expr[i:end]; s {
			case ">", ">=", "<", "<=", "==", "!=":
				if end < len(expr) && expr[end] == '/' {
					// >/ and </ are Prometheus's trim operators, of
					// histograms: not a comparison with a number.
					return comparison{}, false
				}
				ops = append(ops, op{i, end})
			default:
				return comparison{}, false // "=" or "!" alone isn't PromQL here
			}
			i = end - 1
		case isWordByte(c):
			j := i
			for j < len(expr) && isWordByte(expr[j]) {
				j++
			}
			switch strings.ToLower(expr[i:j]) {
			case "and", "or", "unless", "bitand", "bitor", "bitxor":
				return comparison{}, false
			}
			i = j - 1
		}
	}
	if depth != 0 || len(ops) != 1 {
		return comparison{}, false
	}
	o := ops[0]
	s := expr[o.at:o.end]
	flip := map[string]string{">": "<", ">=": "<=", "<": ">", "<=": ">="}
	if _, ok := flip[s]; !ok {
		return comparison{}, false
	}
	left, right := expr[:o.at], expr[o.end:]
	// bool, a comment before it or not, makes it a value, not a filter.
	if w := strings.Fields(stripComments(right)); len(w) > 0 && strings.EqualFold(w[0], "bool") {
		return comparison{}, false
	}
	ln, lok := number(left)
	rn, rok := number(right)
	switch {
	case rok && !lok:
		at, end := span(right)
		return comparison{value: strings.TrimSpace(left), op: s, n: rn, at: o.end + at, end: o.end + end}, true
	case lok && !rok:
		at, end := span(left)
		return comparison{value: strings.TrimSpace(right), op: flip[s], n: ln, at: at, end: end}, true
	}
	return comparison{}, false
}

// number reads a side of a comparison that is a plain number, with nothing
// after it but comments.
func number(s string) (float64, bool) {
	at, end := span(s)
	if at < 0 {
		return 0, false
	}
	for _, line := range strings.Split(s[end:], "\n") {
		if c, _, _ := strings.Cut(line, "#"); strings.TrimSpace(c) != "" {
			return 0, false
		}
	}
	// A leading zero makes Prometheus read an integer as octal (010 is 8,
	// where a decimal reading says 10): no number to hold to where the two
	// differ. 00, 05, 007, 08 and 09 are the same either way.
	if word := strings.ReplaceAll(strings.TrimLeft(s[at:end], "+-"), "_", ""); len(word) > 1 && word[0] == '0' && strings.Trim(word, "0123456789") == "" {
		oct, err1 := strconv.ParseInt(word, 0, 64)
		dec, err2 := strconv.ParseFloat(word, 64)
		if err1 == nil && err2 == nil && float64(oct) != dec {
			return 0, false
		}
	}
	n, err := strconv.ParseFloat(s[at:end], 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0, false
	}
	return n, true
}

// span is where the first word of s is, -1 when there is none; a sign
// before it is part of it.
func span(s string) (int, int) {
	at := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsSpace(r) })
	if at < 0 {
		return -1, -1
	}
	end := at
	for end < len(s) && (isWordByte(s[end]) || s[end] == '.' || end == at && (s[end] == '-' || s[end] == '+') ||
		(s[end] == '-' || s[end] == '+') && end > at && (s[end-1] == 'e' || s[end-1] == 'E')) {
		end++
	}
	return at, end
}

func isWordByte(c byte) bool {
	return c == '_' || c == ':' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// Round is the round number nearest v that v meets, on the bound's side: in
// steps of a tenth of the bound's leading figure, 0.87 short of a bound of
// 0.9, 480 short of 500.
func Round(v float64, b Bound) float64 {
	at, x := b.grid(v)
	k := math.Floor(x)
	if !b.Above() {
		k = math.Ceil(x)
	}
	step := 1.0
	if b.Above() {
		step = -1
	}
	for i := 0; i < 3 && !(Bound{Op: b.Op, Value: at(k)}).Holds(v); i++ {
		k += step
	}
	return at(k)
}

// Furthest is the round number furthest from b, the way it would hold
// more, that is within NearBy of it: 0.72 for > 0.9, 120 for < 100.
func (b Bound) Furthest() float64 {
	edge := b.Value - NearBy*math.Abs(b.Value)
	if !b.Lowers() {
		edge = b.Value + NearBy*math.Abs(b.Value)
	}
	at, x := b.grid(edge)
	if b.Lowers() {
		return at(math.Ceil(x))
	}
	return at(math.Floor(x))
}

// Stricter is the round number a fifth (NearBy) of b's number stricter, the
// way it would hold less: 1.08 for > 0.9, 80 for < 100.
func (b Bound) Stricter() float64 {
	target := b.Value - NearBy*math.Abs(b.Value)
	if b.Lowers() {
		target = b.Value + NearBy*math.Abs(b.Value)
	}
	at, x := b.grid(target)
	return at(math.Round(x))
}

// StricterOK is Stricter, and whether it is a number a float holds: a bound
// near the largest a float holds has none a fifth stricter (it would be
// infinite, which no JSON writes and no rule has).
func (b Bound) StricterOK() (float64, bool) {
	v := b.Stricter()
	return v, !math.IsInf(v, 0) && !math.IsNaN(v)
}

// Steps are the round numbers from b, not b's own, to its Furthest, the
// nearest first: 0.89, 0.88 … 0.72 for > 0.9.
func (b Bound) Steps() []float64 {
	at, x := b.grid(b.Value)
	_, far := b.grid(b.Furthest())
	far = math.Round(far)
	var out []float64
	if b.Lowers() {
		for k := math.Ceil(x) - 1; k >= far && len(out) < 30; k-- {
			out = append(out, at(k))
		}
	} else {
		for k := math.Floor(x) + 1; k <= far && len(out) < 30; k++ {
			out = append(out, at(k))
		}
	}
	return out
}

// sweepMost is how many round numbers a sweep tries on each side of a
// bound's own.
const sweepMost = 4

// Sweep are the numbers to try for b: its own, up to four round numbers on
// the side that holds more, out to its Furthest and spread over its Steps,
// the furthest included, and up to four on the other side, as far in the
// same steps; from the one that holds most to the one that holds least,
// each once and each a finite number. Nil for a bound whose number is 0.
func (b Bound) Sweep() []float64 { return b.SweepWithin(math.Inf(-1), math.Inf(1)) }

// SweepWithin is Sweep of the numbers above lo and below hi, b's own
// whatever they are: on a side where a limit leaves fewer steps than b's
// Steps, the picks are spread over those left, so that the numbers next to
// the limit are tried.
func (b Bound) SweepWithin(lo, hi float64) []float64 {
	if b.Value == 0 {
		return nil
	}
	steps := b.Steps()
	n := len(steps)
	at, x := b.grid(b.Value)
	out := []float64{b.Value}
	// Each side's numbers j steps from b's own: the side that holds more is
	// its Steps, and the other goes as many steps the other way, from the
	// first round number past b's own.
	more := func(j int) float64 { return steps[j] }
	less := func(j int) float64 {
		if b.Lowers() {
			return at(math.Floor(x) + 1 + float64(j))
		}
		return at(math.Ceil(x) - 1 - float64(j))
	}
	for _, side := range []func(int) float64{more, less} {
		var in []float64
		for j := range n {
			if v := side(j); v > lo && v < hi {
				in = append(in, v)
			}
		}
		// The i-th of m evenly spread picks, the last of them the furthest.
		m := min(sweepMost, len(in))
		for i := 1; i <= m; i++ {
			out = append(out, in[(i*len(in)+m-1)/m-1])
		}
	}
	// Past the largest number a float holds the round numbers are infinite or
	// the same one again: not ones to try.
	out = slices.DeleteFunc(out, func(v float64) bool { return math.IsInf(v, 0) || math.IsNaN(v) })
	slices.Sort(out)
	out = slices.Compact(out)
	if !b.Lowers() {
		slices.Reverse(out)
	}
	return out
}

// grid is the bound's round numbers, k of them from nothing at(k), and v
// in them.
func (b Bound) grid(v float64) (at func(k float64) float64, x float64) {
	exp := 0
	if b.Value != 0 {
		exp = int(math.Floor(math.Log10(math.Abs(b.Value)))) - 1
	}
	at = func(k float64) float64 {
		if exp < 0 {
			return k / math.Pow10(-exp)
		}
		return k * math.Pow10(exp)
	}
	x = v / at(1)
	if r := math.Round(x); math.Abs(x-r) < 1e-9*math.Max(1, math.Abs(x)) {
		x = r // 0.29 / 0.01 is 28.999999999999996
	}
	return at, x
}

// wholeComparison is a math condition that is one comparison with a number.
func wholeComparison(e sse.Expr) bool {
	_, _, _, ok := sse.Compared(e)
	return ok
}

// numberSet is a Grafana condition's step with its number at set to v.
func numberSet(st Step, at int, v float64) Step {
	switch {
	case st.Threshold != nil:
		t := *st.Threshold
		if at == 1 {
			t.B = v
		} else {
			t.A = v
		}
		st.Threshold = &t
	case st.Classic != nil:
		cond, i, ok := st.Classic.param(at)
		if !ok {
			return st
		}
		c := *st.Classic
		c.Conds = slices.Clone(c.Conds)
		c.Conds[cond].Params = slices.Clone(c.Conds[cond].Params)
		c.Conds[cond].Params[i] = v
		st.Classic = &c
	default:
		st.Math = sse.SetNumber(st.Math, at, v)
	}
	return st
}

// WithNumbers is a Grafana rule with several of its condition's numbers set
// at once, by their At: one at a time, a classic condition's range would
// change which end is which on the way. The rule itself when it isn't one
// with a condition; its identity (Digest) is left as it is, as the rule it
// gives is only set beside another (SameGraph).
func (r Rule) WithNumbers(values map[int]float64) Rule {
	if r.Graph == nil {
		return r
	}
	st, ok := r.Graph.Steps[r.Graph.Cond]
	if !ok {
		return r
	}
	for _, at := range slices.Sorted(maps.Keys(values)) {
		st = numberSet(st, at, values[at])
	}
	g := *r.Graph
	g.Steps = maps.Clone(g.Steps)
	g.Steps[g.Cond] = st
	r.Graph = &g
	return r
}

// BoundOf is what a Grafana rule's bound b compares, as a person reads it: a
// threshold's input ($B), a math expression's side (abs($A)), a classic
// condition's reducer and query (avg(A)).
func (r Rule) BoundOf(b Bound) string {
	if b.Of != "" || r.Graph == nil {
		return b.Of
	}
	st := r.Graph.Steps[r.Graph.Cond]
	switch {
	case st.Threshold != nil:
		return "$" + short(st.Threshold.Input)
	case st.Math != nil:
		if cs := sse.Comparisons(st.Math); b.At >= 0 && b.At < len(cs) {
			return short(sse.Format(cs[b.At].Value))
		}
	}
	return ""
}

// Ends are the other ends of the range b, one of a Grafana rule's Bounds, is
// an end of, and whether b is the lower: a threshold's or a classic
// condition's range, or, of a math condition, comparisons of one value that
// && or || join into a range. None when b isn't an end of one.
func (r Rule) Ends(b Bound) (others []float64, lower bool) {
	if b.Rest != nil {
		return []float64{b.Rest.Value}, b.Above() != b.Either
	}
	if r.Graph == nil {
		return nil, false
	}
	if st := r.Graph.Steps[r.Graph.Cond]; st.Math != nil {
		e := sse.RangeEnds(st.Math)[b.At]
		return e.Others, e.Lower
	}
	return nil, false
}

// Why a part of a Grafana rule's condition isn't a number a sweep moves.
const (
	HeldWorkedOut = "it compares with a value worked out, not with a number written there"
	HeldEarlier   = "its numbers are in an earlier step, which the condition reads"
	HeldInside    = "it is inside arithmetic, where its number can't be moved alone"
)

// A Held is a part of a Grafana rule's math condition with no number a sweep
// can move alone, and why.
type Held struct{ Of, Why string }

// Held are the parts of a math condition joined by && and || that have no
// number of their own to move: a comparison with a value worked out, one
// inside arithmetic Comparisons doesn't read through, or a ref of an earlier
// step that compares.
func (r Rule) Held() []Held {
	if r.Graph == nil || r.Unsupported != "" {
		return nil
	}
	st, ok := r.Graph.Steps[r.Graph.Cond]
	if !ok || st.Math == nil {
		return nil
	}
	var out []Held
	other, refs := sse.Unmoved(st.Math)
	for _, ref := range refs {
		if s, ok := r.Graph.Steps[ref]; ok && (s.Threshold != nil || s.Classic != nil || s.Math != nil && sse.Compares(s.Math)) {
			out = append(out, Held{"$" + short(ref), HeldEarlier})
		}
	}
	for _, o := range other {
		why := HeldWorkedOut
		if o.Inside {
			why = HeldInside
		}
		out = append(out, Held{short(sse.Format(o.Expr)), why})
	}
	return out
}
