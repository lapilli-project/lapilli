package parsediff

import (
	"fmt"
	"time"

	"github.com/grafana/loki/v3/pkg/logql/syntax"
	"lapilli.dev/internal/rules"
)

// lokiRanges are the ranges of a metric expression of Loki's AST, in the
// order written, walked by its types as lokiWalk is, ok false where a node
// isn't one the walk knows (a log query, variants).
func lokiRanges(e syntax.Expr) (out []*syntax.LogRangeExpr, ok bool) {
	switch n := e.(type) {
	case *syntax.RangeAggregationExpr:
		if n.Left == nil {
			return nil, false
		}
		return []*syntax.LogRangeExpr{n.Left}, true
	case *syntax.VectorAggregationExpr:
		return lokiRanges(n.Left)
	case *syntax.BinOpExpr:
		l, ok1 := lokiRanges(n.SampleExpr)
		r, ok2 := lokiRanges(n.RHS)
		return append(l, r...), ok1 && ok2
	case *syntax.LabelReplaceExpr:
		return lokiRanges(n.Left)
	case *syntax.LiteralExpr, *syntax.VectorExpr:
		return nil, true
	}
	return nil, false
}

// LogQLBackGate is where Lapilli's move of every range of a LogQL expression
// back by o (rules.LogQLBack) differs from what Loki 3.7.11 reads of it:
// nothing where Lapilli doesn't move it, or Loki refuses the expression as
// it was (the history would answer an error). Loki must parse what was made,
// with as many ranges, each of the interval it had and the offset it had
// with o more, and be the same AST in all else, which CanonLoki says by
// writing the moved expression's AST with each offset put back.
func LogQLBackGate(expr string, o time.Duration) []string {
	moved, why := rules.LogQLBack(expr, o)
	if why != "" {
		return nil
	}
	old, ok := ParseLoki(expr)
	if !ok {
		return nil
	}
	var out []string
	now, ok := ParseLoki(moved)
	if !ok {
		return []string{fmt.Sprintf("Loki refuses what was made of %q: %q", expr, moved)}
	}
	was, ok1 := lokiRanges(old)
	is, ok2 := lokiRanges(now)
	if !ok1 || !ok2 {
		return []string{"a metric expression Loki reads as a node the gate doesn't know"}
	}
	if len(was) != len(is) {
		return []string{fmt.Sprintf("%d ranges, then %d: %q", len(was), len(is), moved)}
	}
	for i := range was {
		if is[i].Interval != was[i].Interval || is[i].Offset != was[i].Offset+o {
			out = append(out, fmt.Sprintf("range %d: [%v] offset %v, then [%v] offset %v, o %v", i, was[i].Interval, was[i].Offset, is[i].Interval, is[i].Offset, o))
		}
		is[i].Offset -= o
	}
	if len(out) == 0 {
		if a, b := CanonLoki(old), CanonLoki(now); a != b {
			out = append(out, "Loki reads it apart from the old, past its offsets:\n  "+a+"\n  "+b)
		}
	}
	return out
}

// rulesBack is rules.LogQLBack, by o (a millisecond with none given).
func rulesBack(expr string, o ...time.Duration) (string, string) {
	d := time.Millisecond
	if len(o) > 0 {
		d = o[0]
	}
	return rules.LogQLBack(expr, d)
}
