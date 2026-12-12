// Package promqldiff compares what Lapilli's own reading of a PromQL
// expression holds with what Prometheus's parser says it holds: whether it
// is read at all, and the structure of what is, as facts that don't depend
// on how the expression is bracketed or in what order its parts are written.
package promqldiff

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// Settings are how Prometheus is set up to read: its parser's options. Both
// read what Lapilli is held to, and read the same in Prometheus 3.17, whose
// parser takes names with dots and letters that aren't ASCII whatever the
// option, which then only decides how an expression is printed; 3.16 reads
// them only with it, behind a feature flag.
var Settings = []struct {
	Name string
	Opts parser.Options
}{
	{"default", parser.Options{}},
	{"utf8-names", parser.Options{EnableUnquotedUTF8Names: true}},
}

// Parse is Prometheus's reading of expr with opts, ok false where it
// refuses it (or panics, which is the parser's to answer for).
func Parse(opts parser.Options, expr string) (e parser.Expr, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, err = nil, fmt.Errorf("panic: %v", r)
		}
	}()
	return parser.NewParser(opts).ParseExpr(expr)
}

// ParseAny is Parse with the first setting that reads expr.
func ParseAny(expr string) (parser.Expr, bool) {
	for _, s := range Settings {
		if e, err := Parse(s.Opts, expr); err == nil {
			return e, true
		}
	}
	return nil, false
}

// Facts are what a reading of an expression holds, one string each, sorted:
//
//	sel {matchers}         a series selector's matchers, sorted
//	num V                  a number, by its magnitude (a sign may be
//	                       Prometheus's unary minus or a literal's own)
//	str "s"                a string
//	call name              a function's call
//	agg op [by|without (labels)]
//	bin op [bool] [on|ignoring (labels)] [group_left|group_right (labels)]
//	range D, step D, nostep, offset D, at MS, at start(), at end()
//
// An operand's sign, brackets and the order of anything are no fact:
// precedence is the one thing here a reading may have apart.
type Facts []string

func (f Facts) String() string { return strings.Join(f, "\n") }

func sorted(f []string) Facts {
	slices.Sort(f)
	return f
}

// num is a number as a fact: its magnitude, NaN as NaN.
func num(v float64) string {
	return "num " + strconv.FormatFloat(math.Abs(v), 'g', -1, 64)
}

func list(ls []string) string {
	ls = slices.Clone(ls)
	slices.Sort(ls)
	var b strings.Builder
	b.WriteByte('(')
	for i, l := range ls {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Quote(l))
	}
	b.WriteByte(')')
	return b.String()
}

func matcher(label, op, value string) string {
	return strconv.Quote(label) + op + strconv.Quote(value)
}

func selector(ms []string) string {
	ms = slices.Clone(ms)
	slices.Sort(ms)
	return "sel {" + strings.Join(ms, ",") + "}"
}

// dur is a duration in milliseconds, to the nearest: Prometheus reads a
// duration of seconds as a float, so that past 100 days it is off by what a
// float of that size is, a few hundred nanoseconds at the most, which is no
// difference to a query's step or offset.
func dur(d time.Duration) string {
	return strconv.FormatInt(int64(math.Round(float64(d)/float64(time.Millisecond))), 10)
}

// durNS is dur of a duration written in nanoseconds.
func durNS(ns string) (string, bool) {
	n, err := strconv.ParseInt(ns, 10, 64)
	if err != nil {
		return "", false
	}
	return dur(time.Duration(n)), true
}

// PromFacts are the facts of Prometheus's AST of e.
func PromFacts(e parser.Expr) Facts {
	var out []string
	var walk func(n parser.Node)
	at := func(ts *int64, se parser.ItemType) {
		switch {
		case ts != nil:
			out = append(out, "at "+strconv.FormatInt(*ts, 10))
		case se == parser.START:
			out = append(out, "at start()")
		case se == parser.END:
			out = append(out, "at end()")
		}
	}
	walk = func(n parser.Node) {
		switch n := n.(type) {
		case *parser.VectorSelector:
			var ms []string
			for _, m := range n.LabelMatchers {
				ms = append(ms, matcher(m.Name, m.Type.String(), m.Value))
			}
			out = append(out, selector(ms))
			if n.OriginalOffset != 0 {
				out = append(out, "offset "+dur(n.OriginalOffset))
			}
			if n.OriginalOffsetExpr != nil {
				out = append(out, "offset-expr")
			}
			at(n.Timestamp, n.StartOrEnd)
		case *parser.MatrixSelector:
			if n.RangeExpr != nil {
				out = append(out, "range-expr")
			} else {
				out = append(out, "range "+dur(n.Range))
			}
		case *parser.SubqueryExpr:
			if n.RangeExpr != nil {
				out = append(out, "range-expr")
			} else {
				out = append(out, "range "+dur(n.Range))
			}
			switch {
			case n.StepExpr != nil:
				out = append(out, "step-expr")
			case n.Step != 0:
				out = append(out, "step "+dur(n.Step))
			default:
				out = append(out, "nostep")
			}
			if n.OriginalOffset != 0 {
				out = append(out, "offset "+dur(n.OriginalOffset))
			}
			if n.OriginalOffsetExpr != nil {
				out = append(out, "offset-expr")
			}
			at(n.Timestamp, n.StartOrEnd)
		case *parser.NumberLiteral:
			out = append(out, num(n.Val))
		case *parser.StringLiteral:
			out = append(out, "str "+strconv.Quote(n.Val))
		case *parser.Call:
			out = append(out, "call "+n.Func.Name)
		case *parser.AggregateExpr:
			s := "agg " + n.Op.String()
			if n.Without {
				s += " without " + list(n.Grouping)
			} else if len(n.Grouping) > 0 {
				s += " by " + list(n.Grouping)
			}
			out = append(out, s)
		case *parser.BinaryExpr:
			s := "bin " + n.Op.String()
			if n.ReturnBool {
				s += " bool"
			}
			if m := n.VectorMatching; m != nil {
				if m.On {
					s += " on " + list(m.MatchingLabels)
				} else if len(m.MatchingLabels) > 0 {
					s += " ignoring " + list(m.MatchingLabels)
				}
				switch m.Card {
				case parser.CardManyToOne:
					s += " group_left " + list(m.Include)
				case parser.CardOneToMany:
					s += " group_right " + list(m.Include)
				}
			}
			out = append(out, s)
		}
		for _, c := range parser.Children(n) {
			walk(c)
		}
	}
	walk(e)
	return sorted(out)
}

// PromSelectors are the series selectors of e, with each one's offset and
// @: those a subquery that follows a selector directly has are the
// selector's too (x[1h:5m] offset 1d), as they move where its data is read,
// which is what rules.Selectors says.
func PromSelectors(e parser.Expr) []string { return promSelectors(e, "") }

func promSelectors(e parser.Expr, extra string) []string {
	var out []string
	under := map[*parser.VectorSelector]bool{}
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		switch n := n.(type) {
		case *parser.VectorSelector:
			if !under[n] {
				out = append(out, selectorKey(n, extra))
			}
		case *parser.SubqueryExpr:
			if v, ok := n.Expr.(*parser.VectorSelector); ok {
				under[v] = true
				w := *v
				if w.OriginalOffset == 0 {
					w.OriginalOffset = n.OriginalOffset
				}
				if w.Timestamp == nil && w.StartOrEnd == 0 {
					w.Timestamp, w.StartOrEnd = n.Timestamp, n.StartOrEnd
				}
				out = append(out, selectorKey(&w, extra))
			}
		}
		return nil
	})
	return out
}

// matchersKey is a selector's matchers, sorted, with no offset or @.
func matchersKey(v *parser.VectorSelector) string {
	var ms []string
	for _, m := range v.LabelMatchers {
		ms = append(ms, matcher(m.Name, m.Type.String(), m.Value))
	}
	return selector(ms)
}

// PromSelectorsWith is PromSelectors with the matcher added to each, as
// Scope adds one.
func PromSelectorsWith(e parser.Expr, extra string) []string { return promSelectors(e, extra) }

func selectorKey(v *parser.VectorSelector, extra string) string {
	var ms []string
	for _, m := range v.LabelMatchers {
		ms = append(ms, matcher(m.Name, m.Type.String(), m.Value))
	}
	if extra != "" {
		ms = append(ms, extra)
	}
	s := selector(ms)
	if v.OriginalOffset != 0 {
		s += " offset " + dur(v.OriginalOffset)
	}
	switch {
	case v.Timestamp != nil:
		s += " @ " + strconv.FormatInt(*v.Timestamp, 10)
	case v.StartOrEnd == parser.START:
		s += " @ start()"
	case v.StartOrEnd == parser.END:
		s += " @ end()"
	}
	return s
}

var _ = labels.MetricName
