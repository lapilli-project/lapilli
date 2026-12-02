package parsediff

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/VictoriaMetrics/metricsql"
	"github.com/prometheus/prometheus/promql/parser"
	"lapilli.dev/internal/rules"
)

// What serve holds a pull request's rule to (internal/serve/backtest.go:
// backtestReach, backtestPoints). The reach is checked at several values,
// as a query_offset takes from it.
const Points = 11000

var Reaches = []time.Duration{8 * 24 * time.Hour, 7 * 24 * time.Hour, 36 * time.Hour, 90 * time.Minute}

// Taken says whether the backtest port's checks of a rule's PromQL take
// expr with most to read back, in the order serve's checkPromQL has them.
func Taken(expr string, most time.Duration) bool {
	if strings.Contains(expr, "\r") || rules.Unalike(expr) != "" {
		return false
	}
	if _, err := rules.Selectors(expr); err != nil {
		return false
	}
	if _, wide := rules.Wide(expr); wide {
		return false
	}
	if rules.Unnamed(expr) != "" {
		return false
	}
	return rules.Reach(expr, most, Points) == ""
}

// plus adds reaches, up to what a Duration holds.
func plus(a, b time.Duration) time.Duration {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		if d == math.MinInt64 {
			return math.MaxInt64
		}
		return -d
	}
	return d
}

// breaches collects what is read past the port's promises, with the
// furthest reach seen.
type breaches struct {
	list  []string
	reach time.Duration
}

func (c *breaches) add(what string) { c.list = append(c.list, what) }

func (c *breaches) read(total time.Duration) {
	if total > c.reach {
		c.reach = total
	}
}

// PromBreaches is what Prometheus's AST of expr holds that a taken
// expression promises it doesn't: a selector that isn't one metric by
// equality, an @, a subquery with no step or too many points, a duration
// written as an expression, an anchored or smoothed selector, a node the
// gate doesn't know, info(), and (Reach) how far back the furthest
// read goes: a selector's range and offset with those of every subquery
// around it, offsets by their size, as Reach counts them. most is checked
// by the caller against Reach.
func PromBreaches(e parser.Expr) ([]string, time.Duration) {
	var c breaches
	promWalk(&c, e, 0)
	return c.list, c.reach
}

func promSelector(c *breaches, vs *parser.VectorSelector, outer, window time.Duration) {
	named := false
	for _, m := range vs.LabelMatchers {
		if m.Name != "__name__" {
			continue
		}
		if m.Type != 0 || m.Value == "" { // labels.MatchEqual is 0
			c.add(fmt.Sprintf("a selector whose __name__ is matched %s %q", m.Type, m.Value))
			named = true
			continue
		}
		named = true
	}
	if !named {
		c.add("a selector that names no metric")
	}
	if vs.Timestamp != nil || vs.StartOrEnd != 0 {
		c.add("an @ on a selector")
	}
	if vs.OriginalOffsetExpr != nil {
		c.add("an offset written as an expression")
	}
	if vs.Anchored {
		c.add("an anchored selector, which reads the sample before its range")
	}
	if vs.Smoothed {
		c.add("a smoothed selector, which reads the samples around its range's edges")
	}
	c.read(plus(plus(outer, window), abs(vs.OriginalOffset)))
}

func promWalk(c *breaches, e parser.Node, outer time.Duration) {
	switch n := e.(type) {
	case *parser.VectorSelector:
		promSelector(c, n, outer, 0)
	case *parser.MatrixSelector:
		if n.RangeExpr != nil {
			c.add("a range written as an expression")
		}
		if vs, ok := n.VectorSelector.(*parser.VectorSelector); ok {
			promSelector(c, vs, outer, n.Range)
		} else {
			c.add(fmt.Sprintf("a range over a %T", n.VectorSelector))
		}
	case *parser.SubqueryExpr:
		if n.Timestamp != nil || n.StartOrEnd != 0 {
			c.add("an @ on a subquery")
		}
		if n.RangeExpr != nil || n.StepExpr != nil || n.OriginalOffsetExpr != nil {
			c.add("a subquery's range, step or offset written as an expression")
		}
		switch {
		case n.Step <= 0:
			c.add("a subquery with no step")
		case int64(n.Range/n.Step) > Points:
			c.add("a subquery of more than the points")
		}
		in := plus(plus(outer, n.Range), abs(n.OriginalOffset))
		c.read(in)
		promWalk(c, n.Expr, in)
	case *parser.Call:
		if n.Func != nil && n.Func.Name == "info" {
			c.add("info(), which reads target_info")
		}
		for _, a := range n.Args {
			promWalk(c, a, outer)
		}
	case *parser.DurationExpr:
		c.add("a duration written as an expression")
	case *parser.ParenExpr, *parser.UnaryExpr, *parser.StepInvariantExpr, *parser.AggregateExpr, *parser.BinaryExpr,
		*parser.NumberLiteral, *parser.StringLiteral:
		for _, ch := range parser.Children(e) {
			promWalk(c, ch, outer)
		}
	default:
		c.add(fmt.Sprintf("a %T, which the gate doesn't know", e))
	}
}

func mqlWindow(d *metricsql.DurationExpr) (time.Duration, bool) {
	if d == nil {
		return 0, true
	}
	a, b := d.Duration(1), d.Duration(1000)
	if a != b {
		return 0, false // in steps (5i): its size depends on the step
	}
	return time.Duration(a) * time.Millisecond, true
}

// MetricsQLBreaches is PromBreaches for MetricsQL's AST. A window over
// something other than a selector is a subquery whose step the history
// chooses; one with a step in its brackets is held to the points; any of
// its extensions that names a series (an or in the braces, __graphite__)
// is a selector that isn't one metric by equality.
func MetricsQLBreaches(e metricsql.Expr) ([]string, time.Duration) {
	var c breaches
	mqlWalk(&c, e, 0)
	return c.list, c.reach
}

func mqlSelector(c *breaches, me *metricsql.MetricExpr, reach time.Duration) {
	if len(me.LabelFilterss) == 0 {
		c.add("a selector with no filters")
	}
	for _, g := range me.LabelFilterss {
		named := false
		for _, f := range g {
			if f.Label == "__graphite__" {
				c.add("__graphite__")
			}
			if f.Label != "__name__" {
				continue
			}
			if f.IsNegative || f.IsRegexp || f.Value == "" {
				c.add(fmt.Sprintf("a selector whose __name__ is matched negated=%t regexp=%t %q", f.IsNegative, f.IsRegexp, f.Value))
				named = true
				continue
			}
			named = true
		}
		if !named {
			c.add("a selector that names no metric")
		}
	}
	c.read(reach)
}

func mqlWalk(c *breaches, e metricsql.Expr, outer time.Duration) {
	switch n := e.(type) {
	case *metricsql.MetricExpr:
		mqlSelector(c, n, outer)
	case *metricsql.RollupExpr:
		if n.At != nil {
			c.add("an @")
		}
		win, ok1 := mqlWindow(n.Window)
		off, ok2 := mqlWindow(n.Offset)
		step, ok3 := mqlWindow(n.Step)
		if !ok1 || !ok2 || !ok3 {
			c.add("a duration in steps")
		}
		me, bare := n.Expr.(*metricsql.MetricExpr)
		sub := n.Step != nil || n.InheritStep || n.Window != nil && !bare
		if sub {
			switch {
			case n.Step == nil:
				c.add("a subquery with no step")
			case step <= 0:
				c.add("a subquery with no step")
			case int64(win/step) > Points:
				c.add("a subquery of more than the points")
			}
		}
		in := plus(plus(outer, win), abs(off))
		if bare {
			mqlSelector(c, me, in)
			return
		}
		c.read(in)
		mqlWalk(c, n.Expr, in)
	case *metricsql.FuncExpr:
		for _, a := range n.Args {
			mqlWalk(c, a, outer)
		}
	case *metricsql.AggrFuncExpr:
		for _, a := range n.Args {
			mqlWalk(c, a, outer)
		}
	case *metricsql.BinaryOpExpr:
		mqlWalk(c, n.Left, outer)
		mqlWalk(c, n.Right, outer)
	}
}
