// Package parsediff checks Lapilli's own readers of PromQL and LogQL against
// the parsers of the histories it queries: Prometheus's promql/parser,
// VictoriaMetrics' metricsql and Loki's pkg/logql/syntax. It is a module of
// its own so that the main module takes none of them as a dependency.
package parsediff

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/VictoriaMetrics/metricsql"
	"github.com/prometheus/prometheus/promql/parser"
)

// canonNum writes a float by its value: -0 apart from 0 (1/-0 is not 1/0),
// every NaN as one.
func canonNum(v float64) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}

func quoteAll(s []string) string {
	q := make([]string, len(s))
	for i, v := range s {
		q[i] = strconv.Quote(v)
	}
	return strings.Join(q, " ")
}

// CanonProm is a Prometheus AST as an S-expression. It keeps what
// Prometheus evaluates apart and nothing else: a parenthesis is dropped (the
// tree holds the grouping), matchers and label lists are sorted, numbers
// are by value, a string by its value, a duration in milliseconds.
func CanonProm(e parser.Expr) string {
	var b strings.Builder
	promWrite(&b, e)
	return b.String()
}

func promMs(d time.Duration) string { return strconv.FormatInt(d.Milliseconds(), 10) }

// promDur writes a duration as the parser holds it: a literal's
// milliseconds, or, where it is written as an expression (a sum, step(),
// range(), min_of...), the tree itself, which the engine evaluates and the
// parser doesn't (Range, Step and OriginalOffset are 0 then).
func promDur(b *strings.Builder, lit time.Duration, expr *parser.DurationExpr) {
	if expr == nil {
		b.WriteString(promMs(lit))
		return
	}
	promWrite(b, expr)
}

func promWrite(b *strings.Builder, e parser.Expr) {
	switch n := e.(type) {
	case nil:
		b.WriteString("nil")
	case *parser.ParenExpr:
		promWrite(b, n.Expr)
	case *parser.StepInvariantExpr:
		promWrite(b, n.Expr)
	case *parser.DurationExpr:
		// Wrapped (parentheses) is how it was written, the tree holds the
		// grouping; the positions are where.
		b.WriteString("(dexpr " + n.Op.String() + " ")
		promWrite(b, n.LHS)
		b.WriteString(" ")
		promWrite(b, n.RHS)
		b.WriteString(")")
	case *parser.UnaryExpr:
		// Peel the signs and parentheses: n minuses, the + being nothing
		// (Prometheus evaluates a unary + as its operand: promql/engine.go
		// negates a UnaryExpr's operand only for SUB).
		minus, inner := 0, parser.Expr(e)
		for {
			switch x := inner.(type) {
			case *parser.ParenExpr:
				inner = x.Expr
				continue
			case *parser.UnaryExpr:
				if x.Op == parser.SUB {
					minus++
				}
				inner = x.Expr
				continue
			}
			break
		}
		if num, ok := inner.(*parser.NumberLiteral); ok {
			// The parser folds - into a number it stands before ("-5" is
			// the number -5); with the parentheses dropped, "-(5)" is that
			// too, and evaluates as it; so do several minuses.
			v := num.Val
			if minus%2 == 1 {
				v = -v
			}
			b.WriteString("(num " + canonNum(v) + ")")
			break
		}
		// A minus drops a vector's metric name and an odd run negates its
		// values, an even one does not: --x is -(-x) in either, and ---x
		// is -x (the engine negates, and drops the name, once for each).
		// Of a scalar there is no name to drop: --(2^2) is 2^2.
		if inner.Type() == parser.ValueTypeScalar {
			minus %= 2
		}
		switch {
		case minus == 0:
			promWrite(b, inner)
		default:
			for i := 0; i < 2-minus%2; i++ {
				b.WriteString("(neg ")
			}
			promWrite(b, inner)
			for i := 0; i < 2-minus%2; i++ {
				b.WriteString(")")
			}
		}
	case *parser.NumberLiteral:
		b.WriteString("(num " + canonNum(n.Val) + ")")
	case *parser.StringLiteral:
		b.WriteString("(str " + strconv.Quote(n.Val) + ")")
	case *parser.VectorSelector:
		ms := make([]string, len(n.LabelMatchers))
		for i, m := range n.LabelMatchers {
			ms[i] = m.Name + m.Type.String() + strconv.Quote(m.Value)
		}
		b.WriteString("(vs [" + quoteAll(sorted(ms)) + "] off ")
		promDur(b, n.OriginalOffset, n.OriginalOffsetExpr)
		if n.Timestamp != nil {
			b.WriteString(" at " + strconv.FormatInt(*n.Timestamp, 10))
		}
		if n.StartOrEnd != 0 {
			b.WriteString(" at " + n.StartOrEnd.String())
		}
		if n.Anchored {
			b.WriteString(" anchored")
		}
		if n.Smoothed {
			b.WriteString(" smoothed")
		}
		b.WriteString(")")
	case *parser.MatrixSelector:
		b.WriteString("(range ")
		promDur(b, n.Range, n.RangeExpr)
		b.WriteString(" ")
		promWrite(b, n.VectorSelector)
		b.WriteString(")")
	case *parser.SubqueryExpr:
		b.WriteString("(subq ")
		promDur(b, n.Range, n.RangeExpr)
		b.WriteString(" ")
		promDur(b, n.Step, n.StepExpr)
		b.WriteString(" off ")
		promDur(b, n.OriginalOffset, n.OriginalOffsetExpr)
		if n.Timestamp != nil {
			b.WriteString(" at " + strconv.FormatInt(*n.Timestamp, 10))
		}
		if n.StartOrEnd != 0 {
			b.WriteString(" at " + n.StartOrEnd.String())
		}
		b.WriteString(" ")
		promWrite(b, n.Expr)
		b.WriteString(")")
	case *parser.Call:
		b.WriteString("(call " + strconv.Quote(n.Func.Name))
		for _, a := range n.Args {
			b.WriteString(" ")
			promWrite(b, a)
		}
		b.WriteString(")")
	case *parser.AggregateExpr:
		b.WriteString("(agg " + n.Op.String())
		if n.Without {
			b.WriteString(" without")
		} else {
			b.WriteString(" by")
		}
		b.WriteString(" [" + quoteAll(sorted(n.Grouping)) + "] ")
		promWrite(b, n.Param)
		b.WriteString(" ")
		promWrite(b, n.Expr)
		b.WriteString(")")
	case *parser.BinaryExpr:
		b.WriteString("(bin " + n.Op.String())
		if n.ReturnBool {
			b.WriteString(" bool")
		}
		if vm := n.VectorMatching; vm == nil {
			b.WriteString(" nomatch")
		} else {
			fmt.Fprintf(b, " card%d on=%t [%s] incl [%s]", vm.Card, vm.On, quoteAll(sorted(vm.MatchingLabels)), quoteAll(sorted(vm.Include)))
			// A fill value stands in for a series the other side has no match
			// for: nil is no fill, 0 is a fill of 0.
			for _, f := range []*float64{vm.FillValues.LHS, vm.FillValues.RHS} {
				if f == nil {
					b.WriteString(" fill -")
				} else {
					b.WriteString(" fill " + canonNum(*f))
				}
			}
		}
		b.WriteString(" ")
		promWrite(b, n.LHS)
		b.WriteString(" ")
		promWrite(b, n.RHS)
		b.WriteString(")")
	default:
		// Never equal to another print: a node this printer doesn't know
		// could change what an expression means.
		fmt.Fprintf(b, "(unknown %T %p)", e, e)
	}
}

// CanonMetricsQL is a MetricsQL AST as an S-expression, as CanonProm is a
// Prometheus one. MetricsQL's parser has dropped the parentheses and
// expanded WITH already.
func CanonMetricsQL(e metricsql.Expr) string {
	var b strings.Builder
	mqlWrite(&b, e)
	return b.String()
}

// mqlDur is a duration as MetricsQL reads it, in milliseconds at two steps,
// which differ for a duration in steps (5i).
func mqlDur(d *metricsql.DurationExpr) string {
	if d == nil {
		return "-"
	}
	return strconv.FormatInt(d.Duration(1), 10) + "/" + strconv.FormatInt(d.Duration(1000), 10)
}

// mqlOffset is an offset as MetricsQL reads it: 0 is none, as it moves nothing
// (Prometheus reads an offset of 0 as none too).
func mqlOffset(d *metricsql.DurationExpr) string {
	if d == nil || d.Duration(1) == 0 && d.Duration(1000) == 0 {
		return "-"
	}
	return mqlDur(d)
}

func mqlWrite(b *strings.Builder, e metricsql.Expr) {
	switch n := e.(type) {
	case nil:
		b.WriteString("nil")
	case *metricsql.NumberExpr:
		b.WriteString("(num " + canonNum(n.N) + ")")
	case *metricsql.StringExpr:
		b.WriteString("(str " + strconv.Quote(n.S) + ")")
	case *metricsql.DurationExpr:
		b.WriteString("(dur " + mqlDur(n) + ")")
	case *metricsql.MetricExpr:
		// The groups of an "or" in the braces are a union: in any order.
		groups := make([]string, len(n.LabelFilterss))
		for i, g := range n.LabelFilterss {
			fs := make([]string, len(g))
			for j, f := range g {
				fs[j] = fmt.Sprintf("%s|neg=%t|re=%t|%s", f.Label, f.IsNegative, f.IsRegexp, strconv.Quote(f.Value))
			}
			groups[i] = "[" + quoteAll(sorted(fs)) + "]"
		}
		b.WriteString("(sel " + strings.Join(sorted(groups), " ") + ")")
	case *metricsql.RollupExpr:
		// An offset of 0 moves nothing, as Prometheus reads it too.
		if n.Window == nil && n.Step == nil && !n.InheritStep && n.At == nil && mqlOffset(n.Offset) == "-" {
			mqlWrite(b, n.Expr)
			return
		}
		b.WriteString("(roll win " + mqlDur(n.Window) + " step " + mqlDur(n.Step) + fmt.Sprintf(" inherit=%t", n.InheritStep) + " off " + mqlOffset(n.Offset) + " at ")
		mqlWrite(b, n.At)
		b.WriteString(" ")
		mqlWrite(b, n.Expr)
		b.WriteString(")")
	case *metricsql.FuncExpr:
		// MetricsQL reads a function's name in any case (its parser looks
		// it up lower-cased); a () alone is a union, name "".
		fmt.Fprintf(b, "(call %s keep=%t", strconv.Quote(strings.ToLower(n.Name)), n.KeepMetricNames)
		for _, a := range n.Args {
			b.WriteString(" ")
			mqlWrite(b, a)
		}
		b.WriteString(")")
	case *metricsql.AggrFuncExpr:
		op, args := strings.ToLower(n.Modifier.Op), sorted(n.Modifier.Args)
		if op == "by" && len(args) == 0 {
			// by () groups by nothing, as no modifier does.
			op = ""
		}
		fmt.Fprintf(b, "(agg %s %s [%s] limit %d", strconv.Quote(strings.ToLower(n.Name)), op, quoteAll(args), n.Limit)
		for _, a := range n.Args {
			b.WriteString(" ")
			mqlWrite(b, a)
		}
		b.WriteString(")")
	case *metricsql.BinaryOpExpr:
		gop, gargs := strings.ToLower(n.GroupModifier.Op), sorted(n.GroupModifier.Args)
		if gop == "ignoring" && len(gargs) == 0 {
			// ignoring () matches on every label, as no modifier does.
			gop = ""
		}
		prefix, fills := "-", "-"
		if n.JoinModifierPrefix != nil {
			prefix = strconv.Quote(n.JoinModifierPrefix.S)
		}
		if n.FillLeft != nil || n.FillRight != nil {
			fills = "fill"
			for _, f := range []*metricsql.NumberExpr{n.FillLeft, n.FillRight} {
				if f == nil {
					fills += " -"
				} else {
					fills += " " + canonNum(f.N)
				}
			}
		}
		fmt.Fprintf(b, "(bin %s bool=%t keep=%t %s [%s] %s [%s] prefix %s %s ", strconv.Quote(strings.ToLower(n.Op)), n.Bool, n.KeepMetricNames, gop, quoteAll(gargs),
			strings.ToLower(n.JoinModifier.Op), quoteAll(sorted(n.JoinModifier.Args)), prefix, fills)
		mqlWrite(b, n.Left)
		b.WriteString(" ")
		mqlWrite(b, n.Right)
		b.WriteString(")")
	default:
		fmt.Fprintf(b, "(unknown %T)", e)
	}
}
