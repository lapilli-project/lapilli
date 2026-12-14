package rules

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/sse"
)

// The comparisons of an operand in brackets under arithmetic are bounds,
// after the others, which keep their places; a function's argument, a
// comparison of vectors and a bool are not.
func TestArithmeticBounds(t *testing.T) {
	for _, c := range []struct {
		expr string
		want []string // each bound's op, number and what it compares
		with string   // the rule with its first set to 9
	}{
		{"(a > 1) * 100", []string{"> 1 a"}, "(a > 9) * 100"},
		{"100 * (a > 1) / 2", []string{"> 1 a"}, "100 * (a > 9) / 2"},
		{"-(a < 1)", []string{"< 1 a"}, "-(a < 9)"},
		{"(a > 1) + 1e-3", []string{"> 1 a"}, "(a > 9) + 1e-3"},
		{"2^(a > 1)", []string{"> 1 a"}, "2^(a > 9)"},
		{"(a > 1) atan2 (b < 2)", []string{"> 1 a", "< 2 b"}, "(a > 9) atan2 (b < 2)"},
		{"(a > 1) * on (job) group_left (team) info", []string{"> 1 a"}, "(a > 9) * on (job) group_left (team) info"},
		{"info * on (job) group_right () (a > 1)", []string{"> 1 a"}, "info * on (job) group_right () (a > 9)"},
		{"((a > 1) or (b > 2)) * 100", []string{"> 1 a", "> 2 b"}, "((a > 9) or (b > 2)) * 100"},
		{"(a > 1) * 100 and b > 2", []string{"> 2 b", "> 1 a"}, "(a > 1) * 100 and b > 9"},
		{"(a > 1) * 100 > 50", []string{"> 50 (a > 1) * 100"}, "(a > 1) * 100 > 9"},
		{"sum((a > 1)) * 100", nil, ""},
		{"sum by (job) (a > 1) * 100", nil, ""},
		{"abs(a > 1)", nil, ""},
		{"(a > 1) * 100 > b", nil, ""},
		{"(a > bool 1) * 100", nil, ""},
		{"a - (b)", nil, ""},
	} {
		r := Rule{Name: "R", Expr: c.expr}
		var got []string
		for i, cmp := range comparisons(c.expr) {
			b := r.Bounds()[i]
			got = append(got, b.Op+" "+trimNumber(b.Value)+" "+cmp.value)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", c.expr, got, c.want)
			continue
		}
		if c.want == nil {
			continue
		}
		if got := r.WithBound(r.Bounds()[0], 9).Expr; got != c.with {
			t.Errorf("%s: with 9 %q, want %q", c.expr, got, c.with)
		}
		// Under arithmetic the values compared aren't what the rule returns.
		if b := r.Bounds()[len(c.want)-1]; b.Values && !strings.HasSuffix(c.expr, "> 50") && c.expr != "(a > 1) * 100 and b > 2" {
			t.Errorf("%s: its values read from the rule", c.expr)
		}
	}
}

// What holds by its bounds alone: a value beside them under or is written as
// nothing, one that only holds them back stays.
func TestByBounds(t *testing.T) {
	const none = " (vector(0) > vector(1)) "
	for _, c := range []struct {
		expr, want string
		beside, ok bool
	}{
		{"rate(x[5m]) > 0.1 or vector(0)", "rate(x[5m]) > 0.1 or" + none, true, true},
		{"vector(0) or x > 1", none + "or x > 1", true, true},
		{"(x > 1 or up) and y", "(x > 1 or" + none + ") and y", true, true},
		{"(x > 1 or up) * 100", "(x > 1 or" + none + ") * 100", true, true},
		{"x > 1 unless (y > 2 or up)", "x > 1 unless (y > 2 or up)", false, true},
		{"(x > 1) * 100", "(x > 1) * 100", false, true},
		{"x > 1 or on(job) y > 2", "x > 1 or on(job) y > 2", false, true},
		{"x > 1 or on(job) up", "", false, false},
		// A value under or nested under and is taken out too: the and's
		// other side decides the condition, and says nothing of x.
		{"(x > 1 or up) and z > 2", "(x > 1 or" + none + ") and z > 2", true, true},
		{"z > 2 and (x > 1 or up)", "z > 2 and (x > 1 or" + none + ")", true, true},
		{"(x > 1 or on(job) up) and z > 2", "", false, false},
		{"(x > 1 or up) or on(job) y > 2", "", false, false},
		{"up or vector(0)", "", false, false},
		{"up unless x > 1", "", false, false},
		{"sum(x > 1) or vector(0)", "", false, false},
	} {
		out, stood, ok := Rule{Name: "R", Expr: c.expr}.ByBounds()
		beside := len(stood) > 0
		if ok != c.ok || ok && (out.Expr != c.want || beside != c.beside) {
			t.Errorf("%s: %q %v %v, want %q %v %v", c.expr, out.Expr, beside, ok, c.want, c.beside, c.ok)
		}
	}

	graph := func(math string) Rule {
		e, err := sse.ParseMath(math)
		if err != nil {
			t.Fatal(err)
		}
		return Rule{Name: "R", Graph: &Graph{Queries: map[string]string{"A": "a", "B": "b"}, Cond: "C", Steps: map[string]Step{"C": {Math: e}}}}
	}
	for _, c := range []struct {
		math, want string
		beside, ok bool
		bounds     []string
	}{
		{"$A > 1", "$A > 1", false, true, []string{"> 1"}},
		{"!($A > 1)", "$A <= 1", false, true, []string{"<= 1"}},
		{"$A > 1 && !($B < 2)", "$A > 1 && $B >= 2", false, true, []string{"> 1", ">= 2"}},
		{"!($A > 1 || $B < 2)", "$A <= 1 && $B >= 2", false, true, []string{"<= 1", ">= 2"}},
		{"($A > 1) * 100", "$A > 1", false, true, []string{"> 1"}},
		{"$A > 1 || $B", "$A > 1 || 0 && $B", true, true, []string{"> 1"}},
		{"!($A > 1 && $B)", "$A <= 1 || 0 && !$B", true, true, []string{"<= 1"}},
		{"$A > 1 && $B", "$A > 1 && $B", false, true, []string{"> 1"}},
		{"!$B", "", false, false, nil},
		{"($A > 1) - 1", "", false, false, nil},
	} {
		r := graph(c.math)
		out, stood, ok := r.ByBounds()
		beside := len(stood) > 0
		if ok != c.ok || beside != c.beside {
			t.Errorf("math %s: %v %v, want %v %v", c.math, beside, ok, c.beside, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if got := sse.Format(out.Graph.Steps["C"].Math); got != c.want {
			t.Errorf("math %s: %q, want %q", c.math, got, c.want)
		}
		var bounds []string
		for _, b := range out.Bounds() {
			bounds = append(bounds, b.Op+" "+trimNumber(b.Value))
		}
		if !reflect.DeepEqual(bounds, c.bounds) {
			t.Errorf("math %s: bounds %q, want %q", c.math, bounds, c.bounds)
		}
	}
	// A value stands in for the bounds beside it, not for those the
	// condition needs whatever it is.
	for _, c := range []struct {
		r     Rule
		stood []int
	}{
		{Rule{Expr: "x > 1 or up"}, []int{0}},
		{Rule{Expr: "(x > 1 or up) and z > 2"}, []int{0}},
		{Rule{Expr: "((x > 1 and y > 1) or up) and z > 2"}, []int{0, 1}},
		{Rule{Expr: "((x > 1 or up) or w > 3) and z > 2"}, []int{0, 1}},
		{Rule{Expr: "((x > 1 or up) and z > 2) or w > 3"}, []int{0}},
		{Rule{Expr: "(x > 1 or up) * (z > 2)"}, []int{0}},
		{graph("($A > 1 || $B) && $C > 2"), []int{0}},
		{graph("!(($A > 1 && $B) && $C > 2)"), []int{0, 1}},
	} {
		if _, stood, ok := c.r.ByBounds(); !ok || !reflect.DeepEqual(stood, c.stood) {
			t.Errorf("%s%v: %v %v, want %v", c.r.Expr, c.r.Graph != nil, stood, ok, c.stood)
		}
	}

	// A bound under ! set further moves the number it writes.
	r := graph("!($A > 1)")
	out := r.WithBound(r.Bounds()[0], 0.8)
	if got := sse.Format(out.Graph.Steps["C"].Math); got != "!($A > 0.8)" {
		t.Errorf("set: %q", got)
	}
}

func trimNumber(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
