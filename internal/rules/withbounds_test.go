package rules

import (
	"fmt"
	"testing"

	"lapilli.dev/internal/sse"
)

// numbersOf is what a rule's numbers show in.
func numbersOf(r Rule) string {
	s := fmt.Sprintf("%q %q %q %q", r.Expr, r.Digest, r.Exact, r.Fingerprint)
	if r.Graph == nil {
		return s
	}
	switch st := r.Graph.Steps[r.Graph.Cond]; {
	case st.Math != nil:
		return s + " " + sse.Format(st.Math)
	case st.Threshold != nil:
		return s + fmt.Sprintf(" %+v", *st.Threshold)
	default:
		return s + fmt.Sprintf(" %+v", *st.Classic)
	}
}

// WithBounds makes the rule WithBound of each bound in turn makes, of every
// kind of condition.
func TestWithBounds(t *testing.T) {
	m, err := sse.ParseMath("($A > 1 && !($B <= 2)) || abs($A) * 3 < 4 || -$B >= 5 || $A > 1 && $B")
	if err != nil {
		t.Fatal(err)
	}
	graph := func(st Step) Rule {
		return Rule{Name: "R", Digest: "d", Fingerprint: "f", Graph: &Graph{Cond: "C", Steps: map[string]Step{"C": st}}}
	}
	for name, r := range map[string]Rule{
		"PromQL":    {Name: "R", Expr: "a > 1 and on() b<2 unless c >= 3 or(d > 4)and e > 5"},
		"math":      graph(Step{Math: m}),
		"threshold": graph(Step{Threshold: &Threshold{Input: "A", Type: "within_range", A: 1, B: 9}}),
		"classic": graph(Step{Classic: &Classic{Conds: []ClassicCond{
			{Query: "A", Type: "gt", Params: []float64{1, 7}}, {Query: "B", Type: "within_range", Params: []float64{9, 2}},
		}}}),
	} {
		bs := r.Bounds()
		if len(bs) < 2 {
			t.Fatalf("%s: %d bounds", name, len(bs))
		}
		to := func(b Bound) float64 { return b.Value*1.5 + float64(b.At) }
		want := r
		for _, b := range bs {
			want = want.WithBound(b, to(b))
		}
		if got := numbersOf(r.WithBounds(bs, to)); got != numbersOf(want) {
			t.Errorf("%s: WithBounds gave %s, each in turn %s", name, got, numbersOf(want))
		}
	}
}
