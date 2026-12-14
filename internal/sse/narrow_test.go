package sse

import (
	"math"
	"testing"
)

// The narrowed condition holds, at every value of its refs, NaN and none
// among them, only where the condition does (Grafana fires on any number but
// 0, NaN too), and where no ref is NaN or none, where the condition's
// comparisons make it hold.
func TestNarrowedHoldsWithin(t *testing.T) {
	vals := []float64{math.NaN(), None, -1, 0, 0.5, 1, 2, math.Inf(1)}
	fires := func(e Expr, a, b float64) bool {
		refs := func(r string) (Set, bool) {
			return Set{{V: map[string]float64{"A": a, "B": b}[r]}}, true
		}
		out, err := e.Eval(refs)
		if err != nil || len(out) != 1 {
			t.Fatalf("%s: %v %v", Format(e), out, err)
		}
		return !IsNone(out[0].V) && out[0].V != 0
	}
	for _, s := range []string{
		"$A > 1", "!($A > 1)", "!($A > 1) && $B < 2", "!($A > 1 && $B < 2)", "!($A > 1 || $B < 2)",
		"$A > 1 || $B", "!($A > 1 && $B)", "!(!($A > 1) || $B)", "($A > 1) * 100", "abs(-($A > 1)) / 2 && $B > 0",
		"!(($A > 1 || $B) && $B > 0)", "$A / $B > 1",
	} {
		e, err := ParseMath(s)
		if err != nil {
			t.Fatal(err)
		}
		n, stood, ok := Narrowed(e)
		beside := len(stood) > 0
		if !ok {
			t.Fatalf("%s: nothing", s)
		}
		for _, a := range vals {
			for _, b := range vals {
				was, is := fires(e, a, b), fires(n, a, b)
				if is && !was {
					t.Errorf("%s narrowed to %s holds at A=%v B=%v, where it doesn't", s, Format(n), a, b)
				}
				numbers := !math.IsNaN(a) && !math.IsNaN(b)
				if !beside && numbers && s != "$A / $B > 1" && is != was {
					t.Errorf("%s narrowed to %s: %v at A=%v B=%v, was %v", s, Format(n), is, a, b, was)
				}
			}
		}
	}
	// A NaN comparison fires the condition and not the narrowed one.
	e, _ := ParseMath("$A > 1")
	n, _, _ := Narrowed(e)
	if !fires(e, math.NaN(), 0) || fires(n, math.NaN(), 0) {
		t.Error("NaN")
	}
}

// A scaling of a scaling can come to 0 where the comparison holds
// (1e-200 twice is under the smallest float), so the comparison beneath
// isn't read.
func TestNarrowedScaledTwice(t *testing.T) {
	for _, s := range []string{
		"(($A > 1) * 1e-200) * 1e-200",
		"-(($A > 1) / 1e200) / 1e200",
		"abs(($A > 1) * 1e-200) * 1e-200",
		"1e-200 * -(1e-200 * ($A > 1))",
	} {
		e, err := ParseMath(s)
		if err != nil {
			t.Fatal(err)
		}
		if n, _, ok := Narrowed(e); ok {
			t.Errorf("%s: narrowed to %s", s, Format(n))
		}
		if Decided(e) || len(Comparisons(e)) != 0 {
			t.Errorf("%s: decided %v, %v", s, Decided(e), Comparisons(e))
		}
	}
}
