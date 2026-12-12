package promqldiff

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
	"lapilli.dev/internal/content"
	"lapilli.dev/internal/rules"
)

// What serve holds a pull request's rule to (internal/serve/backtest.go):
// how many points a subquery may have, and how far back, as checked.
const Points = 11000

var Reaches = []time.Duration{8 * 24 * time.Hour, 7 * 24 * time.Hour, 36 * time.Hour, 90 * time.Minute}

// compareReaders are the differences of the readers that read one thing
// out of an expression, each against what Prometheus's AST of it holds. A
// reader is held to what it says: that it says nothing is not a difference,
// and none is held where Prometheus refuses the expression, which no
// history would answer.
func compareReaders(expr string, pe parser.Expr, pok bool) []Diff {
	if !pok {
		return nil
	}
	var out []Diff
	add := func(kind, format string, a ...any) *Diff {
		out = append(out, Diff{Kind: kind, Expr: expr, Detail: fmt.Sprintf(format, a...)})
		return &out[len(out)-1]
	}

	// rules.Selectors: each selector, with its offset and @, as Prometheus
	// reads them. That it refuses what Prometheus reads is a difference of
	// its own.
	sels, err := rules.Selectors(expr)
	if err != nil {
		add("selectors refused", "Selectors refuses it, Prometheus reads it: %v", err)
	} else {
		want := map[string]bool{}
		for _, s := range PromSelectors(pe) {
			want[s] = true
		}
		got := map[string]bool{}
		refused := false
		for _, s := range sels {
			e, ok := ParseAny(s)
			v, isSel := e.(*parser.VectorSelector)
			if !ok || !isSel {
				d := add("selectors", "reads %q, which is not a selector Prometheus reads", s)
				if hasDurationExpr(pe) || startSpace.MatchString(expr) {
					// The forms listed in the README: an offset or @ that is
					// a duration expression, and start () with a space, whose
					// text a history refuses with an error of its own.
					d.Class, d.Why = "harmless", "selector text refused"
				}
				refused = true
				continue
			}
			got[selectorKey(v, "")] = true
		}
		if !refused && !maps.Equal(got, want) {
			d := add("selectors", "Lapilli %v, Prometheus %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
			switch {
			case hasDurationExpr(pe):
				d.Class, d.Why = "harmless", "duration expressions"
			}
		}
	}

	// rules.Scope: the selectors it scopes are those Prometheus reads, each
	// with the matcher added and nothing else changed.
	{
		scoped, err := rules.Scope(expr, map[string]string{"namespace": "shop"})
		if err != nil {
			add("scope refused", "Scope refuses it, Prometheus reads it: %v", err)
		} else if se, ok := ParseAny(scoped); !ok {
			d := add("scope", "writes %q, which Prometheus refuses", scoped)
			if hasDurationExpr(pe) {
				d.Class, d.Why = "harmless", "duration expressions"
			}
		} else {
			want := map[string]int{}
			for _, k := range PromSelectorsWith(pe, matcher("namespace", "=", "shop")) {
				want[k]++
			}
			got := map[string]int{}
			for _, k := range PromSelectors(se) {
				got[k]++
			}
			if !maps.Equal(got, want) {
				d := add("scope", "Lapilli writes %v, Prometheus reads the selectors as %v", got, want)
				switch {
				case hasDurationExpr(pe):
					d.Class, d.Why = "harmless", "duration expressions"
				}
			}
		}
	}

	// content.Ranges: the ranges rate, increase, irate and delta are taken
	// over, directly, with the jobs the selector names, or else the
	// selector.
	{
		var want []string
		var selectors []string // the matchers of each, with no offset or @
		parser.Inspect(pe, func(n parser.Node, _ []parser.Node) error {
			c, ok := n.(*parser.Call)
			if !ok || len(c.Args) == 0 || !slices.Contains([]string{"rate", "increase", "irate", "delta"}, c.Func.Name) {
				return nil
			}
			if m, ok := unparen(c.Args[0]).(*parser.MatrixSelector); ok && m.RangeExpr == nil {
				want = append(want, c.Func.Name+" "+dur(m.Range))
				if v, ok := m.VectorSelector.(*parser.VectorSelector); ok {
					selectors = append(selectors, matchersKey(v))
				}
			}
			return nil
		})
		var got []string
		uses := content.Ranges(expr)
		for _, r := range uses {
			got = append(got, r.Func+" "+dur(r.Range))
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			d := add("ranges", "Lapilli %v, Prometheus %v", got, want)
			if isSubset(got, want) {
				// Reads fewer ranges, never another.
				d.Class, d.Why = "harmless", "ranges not read"
			}
		}
		for _, r := range uses {
			if r.Selector != "" {
				e, ok := ParseAny(r.Selector)
				v, isSel := e.(*parser.VectorSelector)
				if !ok || !isSel || !slices.Contains(selectors, matchersKey(v)) {
					add("ranges", "the selector of %s %s is %q, not one Prometheus reads", r.Func, r.Text, r.Selector)
				}
			}
			for _, j := range r.Jobs {
				if !hasJob(pe, j) {
					add("ranges", "the job %+v of %s %s is not one Prometheus reads", j, r.Func, r.Text)
				}
			}
		}
	}

	// content.Gives: the labels of an aggregation's result.
	if labels, ok := content.Gives(expr); ok {
		by, ok := givenBy(pe)
		if !ok {
			add("gives", "Lapilli says the labels are %v, of an expression that is not an aggregation by them", slices.Sorted(maps.Keys(labels)))
		} else if !maps.Equal(labels, by) {
			add("gives", "Lapilli %v, Prometheus by %v", slices.Sorted(maps.Keys(labels)), slices.Sorted(maps.Keys(by)))
		}
	}

	// rules.Rule.Bounds: the numbers a condition compares with.
	{
		want := comparisons(pe)
		for _, b := range (rules.Rule{Expr: expr}).Bounds() {
			if !slices.Contains(want, fmt.Sprintf("%s %v", b.Op, b.Value)) {
				add("bounds", "Lapilli reads %s %v, Prometheus's comparisons with a number are %v", b.Op, b.Value, want)
			}
		}
	}

	// content.Absent: an expression that is absent(...), and only that.
	{
		c, isCall := unparen(pe).(*parser.Call)
		want := isCall && c.Func.Name == "absent"
		if got := content.Absent(expr); got != want {
			add("absent", "Lapilli %v, Prometheus %v", got, want)
		}
	}

	// The checks of the backtest port: what is taken reads one metric a
	// selector by its name, no @, no more reach back than most, and every
	// subquery with a step and no more than Points points.
	for _, most := range Reaches {
		if !Taken(expr, most) {
			continue
		}
		breaches, reach := PromBreaches(pe)
		for _, b := range breaches {
			add("port", "taken with %v, but Prometheus reads %s", most, b)
		}
		if reach > most {
			add("port", "taken with %v, but Prometheus reads %v back", most, reach)
		}
	}
	return out
}

// isSubset says every element of a is in b, as multisets, both sorted.
func isSubset(a, b []string) bool {
	b = slices.Clone(b)
	for _, x := range a {
		i := slices.Index(b, x)
		if i < 0 {
			return false
		}
		b = slices.Delete(b, i, i+1)
	}
	return true
}

// startSpace is start () or end () with a space: Prometheus reads it, and
// the text of a selector with it isn't one.
var startSpace = regexp.MustCompile(`(?i)@(?:\s|#[^\n]*(?:\n|$))*(start|end)(?:\s|#[^\n]*(?:\n|$))+\(`)

// hasDurationExpr says e has a duration written as an expression (offset
// (5m), [1h+30m], a step of step()), which Lapilli doesn't read.
func hasDurationExpr(e parser.Expr) bool {
	found := false
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		switch n := n.(type) {
		case *parser.VectorSelector:
			found = found || n.OriginalOffsetExpr != nil
		case *parser.MatrixSelector:
			found = found || n.RangeExpr != nil
		case *parser.SubqueryExpr:
			found = found || n.RangeExpr != nil || n.StepExpr != nil || n.OriginalOffsetExpr != nil
		}
		return nil
	})
	return found
}

// hasJob says a selector of a rate-like call in e has the job matcher j.
func hasJob(e parser.Expr, j content.Matcher) bool {
	found := false
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		if v, ok := n.(*parser.VectorSelector); ok {
			for _, m := range v.LabelMatchers {
				if m.Name == "job" && (!j.Re && m.Type == labels.MatchEqual || j.Re && m.Type == labels.MatchRegexp) && m.Value == j.Value {
					found = true
				}
			}
		}
		return nil
	})
	return found
}

func unparen(e parser.Expr) parser.Expr {
	for {
		p, ok := e.(*parser.ParenExpr)
		if !ok {
			return e
		}
		e = p.Expr
	}
}

// constant is the number e is, with its signs and brackets.
func constant(e parser.Expr) (float64, bool) {
	switch e := unparen(e).(type) {
	case *parser.NumberLiteral:
		return e.Val, true
	case *parser.UnaryExpr:
		v, ok := constant(e.Expr)
		if e.Op == parser.SUB {
			v = -v
		}
		return v, ok
	}
	return 0, false
}

var groupedBy = map[parser.ItemType]bool{parser.SUM: true, parser.MIN: true, parser.MAX: true, parser.AVG: true,
	parser.COUNT: true, parser.GROUP: true, parser.STDDEV: true, parser.STDVAR: true, parser.QUANTILE: true}

// givenBy is the labels of an aggregation grouped by labels, with or
// without a comparison with a number: what content.Gives says.
func givenBy(e parser.Expr) (map[string]bool, bool) {
	e = unparen(e)
	if b, ok := e.(*parser.BinaryExpr); ok && b.Op.IsComparisonOperator() {
		if _, ok := constant(b.RHS); !ok {
			return nil, false
		}
		e = unparen(b.LHS)
	}
	a, ok := e.(*parser.AggregateExpr)
	if !ok || a.Without || !groupedBy[a.Op] {
		return nil, false
	}
	out := map[string]bool{}
	for _, l := range a.Grouping {
		out[l] = true
	}
	return out, true
}

var flipped = map[string]string{">": "<", ">=": "<=", "<": ">", "<=": ">=", "==": "==", "!=": "!="}

// comparisons are the comparisons with a number in e, each as "op value",
// the number on the right.
func comparisons(e parser.Expr) []string {
	var out []string
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		b, ok := n.(*parser.BinaryExpr)
		if !ok || !b.Op.IsComparisonOperator() {
			return nil
		}
		op := b.Op.String()
		if v, ok := constant(b.RHS); ok {
			out = append(out, fmt.Sprintf("%s %v", op, v))
		}
		if v, ok := constant(b.LHS); ok {
			out = append(out, fmt.Sprintf("%s %v", flipped[op], v))
		}
		return nil
	})
	return out
}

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

func plus(a, b time.Duration) time.Duration {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func abs(d time.Duration) time.Duration {
	switch {
	case d == math.MinInt64:
		return math.MaxInt64
	case d < 0:
		return -d
	}
	return d
}

// PromBreaches is what Prometheus's AST holds that a taken expression
// promises it doesn't, and how far back the furthest read goes: a
// selector's range and offset with those of every subquery around it,
// offsets by their size.
func PromBreaches(e parser.Expr) ([]string, time.Duration) {
	var breaches []string
	var furthest time.Duration
	var walk func(n parser.Node, extra time.Duration)
	walk = func(n parser.Node, extra time.Duration) {
		switch n := n.(type) {
		case *parser.VectorSelector:
			// One metric by its name: a name matched as a pattern or a
			// negation reads more. Two names by equality read what both
			// match, which is no more than either.
			named := false
			for _, m := range n.LabelMatchers {
				if m.Name == "__name__" {
					if m.Type.String() != "=" {
						breaches = append(breaches, "a name matched as "+m.Type.String())
					}
					named = true
				}
			}
			if !named {
				breaches = append(breaches, "a selector with no name")
			}
			if n.Timestamp != nil || n.StartOrEnd != 0 {
				breaches = append(breaches, "an @")
			}
			if n.OriginalOffsetExpr != nil || n.Anchored || n.Smoothed {
				breaches = append(breaches, "an offset expression, anchored or smoothed selector")
			}
			furthest = max(furthest, plus(extra, abs(n.OriginalOffset)))
			return
		case *parser.MatrixSelector:
			if n.RangeExpr != nil {
				breaches = append(breaches, "a range expression")
			}
			walk(n.VectorSelector, plus(extra, n.Range))
			return
		case *parser.SubqueryExpr:
			if n.RangeExpr != nil || n.StepExpr != nil || n.OriginalOffsetExpr != nil {
				breaches = append(breaches, "a duration expression")
			}
			if n.Timestamp != nil || n.StartOrEnd != 0 {
				breaches = append(breaches, "an @")
			}
			if n.Step <= 0 && n.StepExpr == nil {
				breaches = append(breaches, "a subquery with no step")
			} else if n.Step > 0 && n.Range/n.Step > Points {
				breaches = append(breaches, "a subquery of more than the points")
			}
			extra = plus(plus(extra, n.Range), abs(n.OriginalOffset))
		}
		for _, c := range parser.Children(n) {
			walk(c, extra)
		}
	}
	walk(e, 0)
	return breaches, furthest
}
