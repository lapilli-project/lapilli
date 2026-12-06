package sse

import (
	"math"
	"testing"
)

// A value of none (docs/design/states.md, section 9) against what Grafana's
// math does with a nil *float64 (pkg/expr/mathexp, v13.3.2). Values only.

func isNaNOnly(v float64) bool { return math.IsNaN(v) && !IsNone(v) }

// kind names what a value is, for a failure's message.
func kind(v float64) string {
	switch {
	case IsNone(v):
		return "none"
	case math.IsNaN(v):
		return "NaN"
	}
	return "a number"
}

func TestNoneIsNotNaN(t *testing.T) {
	if !IsNone(None) || !math.IsNaN(None) {
		t.Fatal("None must be a NaN that IsNone knows")
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), 0, 1, math.Inf(1) - math.Inf(1), math.Float64frombits(0x7FF8000000000000), math.Float64frombits(0xFFF8000000000000)} {
		if IsNone(v) {
			t.Errorf("%v (%#x) is not none", v, math.Float64bits(v))
		}
	}
	if IsNone(Plain(None)) || !isNaNOnly(Plain(None)) {
		t.Error("Plain makes none a NaN with no payload")
	}
	if math.Float64bits(Plain(math.Float64frombits(0x7FF8000000000123))) != math.Float64bits(math.NaN()) {
		t.Error("Plain makes any NaN math.NaN()")
	}
}

// Binary math: none on either side is none, for each operator, scalar with
// scalar, number with number, series with number and series with series
// (scalarNumber, biSeriesNumber, biSeriesSeries); NaN stays NaN.
func TestNoneThroughBinaryMath(t *testing.T) {
	ops := []string{"+", "-", "*", "/", "%", "==", "!=", ">", ">=", "<", "<=", "&&", "||"}
	for _, op := range ops {
		for _, c := range []struct {
			name  string
			a, b  float64
			wantK string
		}{
			{"none and a number", None, 3, "none"},
			{"a number and none", 3, None, "none"},
			{"none and none", None, None, "none"},
			{"none and NaN", None, math.NaN(), "none"},
			{"NaN and none", math.NaN(), None, "none"},
			// The short circuits come after the test for nil: nil || 1 is nil.
			{"none and a number that is not 0", None, 1, "none"},
			{"a left that is not 0, and none", 1, None, "none"},
			{"a left that is 0, and none", 0, None, "none"},
		} {
			if got := apply(op, c.a, c.b); kind(got) != c.wantK {
				t.Errorf("%s %s %s: %s, want %s", c.name, op, "", kind(got), c.wantK)
			}
		}
	}
	// NaN is not none: NaN op number is NaN (but for the short circuits), with no payload.
	for _, op := range []string{"+", "-", "*", "/", "%", "==", ">", "<="} {
		if got := apply(op, math.NaN(), 3); !isNaNOnly(got) {
			t.Errorf("NaN %s 3: %s", op, kind(got))
		}
	}
	// Inf - Inf is NaN made by arithmetic: math.NaN(), whatever the machine gave.
	if got := apply("-", math.Inf(1), math.Inf(1)); math.Float64bits(got) != math.Float64bits(math.NaN()) {
		t.Errorf("Inf - Inf: %#x", math.Float64bits(got))
	}
	if got := apply("+", math.NaN(), None); !IsNone(got) {
		t.Errorf("NaN + none carries no payload to count on: %s", kind(got))
	}
}

func TestNoneThroughExpressions(t *testing.T) {
	series := func(vs ...float64) Item {
		s := &Samples{V: vs}
		for i := range vs {
			s.T = append(s.T, int64(i)*1000)
		}
		return Item{Labels: lab("job", "a"), Pts: s}
	}
	refs := map[string]Set{
		"N":  {{Labels: lab("job", "a"), V: None}},
		"X":  {{Labels: lab("job", "a"), V: 4}},
		"S":  {series(1, None, math.NaN(), 5)},
		"T":  {series(2, 2, None, None)},
		"NN": {{Labels: lab("job", "a"), V: math.NaN()}},
	}
	one := func(expr string) Item {
		t.Helper()
		got := eval(t, expr, refs)
		if len(got) != 1 {
			t.Fatalf("%s: %d items", expr, len(got))
		}
		return got[0]
	}
	// Numbers.
	for expr, want := range map[string]string{
		"$N * 2":         "none",
		"$N > 1":         "none",
		"$X + $N":        "none",
		"-$N":            "none",
		"!$N":            "none",
		"$N || 1":        "none",
		"1 || $N":        "none",
		"$NN + $N":       "none",
		"$X + $NN":       "NaN",
		"-$NN":           "NaN",
		"!$NN":           "NaN",
		"abs($N)":        "NaN",
		"log($N)":        "NaN",
		"round($N)":      "NaN",
		"ceil($N)":       "NaN",
		"floor($N)":      "NaN",
		"is_nan($N)":     "NaN",
		"is_inf($N)":     "NaN",
		"abs($NN)":       "NaN",
		"null()":         "none",
		"null() + 1":     "none",
		"2 * null()":     "none",
		"nan()":          "NaN",
		"nan() + null()": "none",
	} {
		if got := one(expr).V; kind(got) != want {
			t.Errorf("%s: %s, want %s", expr, kind(got), want)
		}
	}
	// is_null is 1 for none and 0 for anything else, NaN too; is_number 0
	// for none, NaN and infinities.
	for expr, want := range map[string]float64{
		"is_null($N)": 1, "is_null($NN)": 0, "is_null($X)": 0, "is_null(null())": 1, "is_null(nan())": 0,
		"is_null(inf())": 0, "is_null($X + $N)": 1, "is_null($X + $NN)": 0,
		"is_number($N)": 0, "is_number($NN)": 0, "is_number($X)": 1, "is_number(inf())": 0, "is_number(null())": 0,
		"is_nan($NN)": 1, "is_nan($X)": 0,
	} {
		if got := one(expr).V; got != want {
			t.Errorf("%s = %v, want %v", expr, got, want)
		}
	}
	// A series point by point: none stays none, a NaN stays a NaN.
	want := func(it Item, kinds ...string) {
		t.Helper()
		if it.Pts == nil || len(it.Pts.V) != len(kinds) {
			t.Fatalf("points %+v, want %v", it.Pts, kinds)
		}
		for i, k := range kinds {
			if got := kind(it.Pts.V[i]); got != k {
				t.Errorf("point %d: %s, want %s", i, got, k)
			}
		}
	}
	want(one("$S * 2"), "a number", "none", "NaN", "a number")
	want(one("$S + $T"), "a number", "none", "none", "none")
	want(one("-$S"), "a number", "none", "NaN", "a number")
	want(one("abs($S)"), "a number", "NaN", "NaN", "a number")
	want(one("$S > 1"), "a number", "none", "NaN", "a number")
	want(one("$S + null()"), "none", "none", "none", "none")
	for expr, vs := range map[string][]float64{
		"is_null($S)":   {0, 1, 0, 0},
		"is_number($S)": {1, 0, 0, 1},
		"is_null($T)":   {0, 0, 1, 1},
	} {
		got := one(expr)
		for i, v := range vs {
			if got.Pts.V[i] != v {
				t.Errorf("%s point %d = %v, want %v", expr, i, got.Pts.V[i], v)
			}
		}
	}
}

func TestConstantsParseAndWrite(t *testing.T) {
	for _, s := range []string{"null()", "nan()", "inf()", "infn()"} {
		e, err := ParseMath(s + " + 1")
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if got := Format(e); got != s+" + 1" {
			t.Errorf("Format(%s + 1) = %q", s, got)
		}
		if c, ok := Canon(e); !ok || c == "" {
			t.Errorf("%s has no canonical form", s)
		}
	}
	for _, bad := range []string{"null", "null(1)", "null(", "nan($A)"} {
		if _, err := ParseMath(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	// A constant has no refs.
	e, _ := ParseMath("null() + $A")
	if r := e.Refs(); len(r) != 1 || r[0] != "A" {
		t.Errorf("refs %v", r)
	}
}

// A condition that has no value either way decides no comparison's number.
func TestDecidesOfNone(t *testing.T) {
	e, _ := ParseMath("$A > 5 && $B > 0")
	d, ok := Decides(e, 0)
	if !ok {
		t.Fatal("no comparison 0")
	}
	refs := map[string]Set{
		"A": {{Labels: lab("job", "a"), V: 9}, {Labels: lab("job", "b"), V: 9}},
		"B": {{Labels: lab("job", "a"), V: 1}, {Labels: lab("job", "b"), V: None}},
	}
	got, err := d.Eval(func(r string) (Set, bool) { s, ok := refs[r]; return s, ok })
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	for _, it := range got {
		if IsNone(it.V) {
			t.Errorf("%v: none is no number to write", it.Labels)
		}
	}
	if !math.IsInf(got[0].V, 1) && got[0].V != 9 {
		t.Errorf("job a: %v, want its value or +Inf", got[0].V)
	}
	if !math.IsNaN(got[1].V) {
		t.Errorf("job b has no value either way: %v, want NaN", got[1].V)
	}
}

// A near miss's comparison whose compared value is none has no value, and so
// has the condition over it (Grafana's `nil || x` is nil): Decides doesn't
// say it holds either way, whichever side of the `||` it is on.
func TestDecidesOverNoneHasNoValue(t *testing.T) {
	refs := map[string]Set{
		"B": {{Labels: lab("job", "a"), V: None}},
		"A": {{Labels: lab("job", "a"), V: 10}},
	}
	get := func(r string) (Set, bool) { s, ok := refs[r]; return s, ok }
	for _, c := range []struct {
		expr string
		i    int
	}{
		{"$B > 3 || $A > 5", 0},
		{"$A > 5 || $B > 3", 1},
	} {
		e, err := ParseMath(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		real, err := e.Eval(get)
		if err != nil || len(real) != 1 || !IsNone(real[0].V) {
			t.Fatalf("%s: the condition is %v, %v, want none", c.expr, real, err)
		}
		d, ok := Decides(e, c.i)
		if !ok {
			t.Fatalf("%s: no comparison %d", c.expr, c.i)
		}
		got, err := d.Eval(get)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v, %v", c.expr, got, err)
		}
		if !math.IsNaN(got[0].V) {
			t.Errorf("%s: Decides(%d) gives %v, want no value", c.expr, c.i, got[0].V)
		}
	}
}
