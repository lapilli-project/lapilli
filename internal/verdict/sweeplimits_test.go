package verdict

import (
	"slices"
	"testing"

	"lapilli.dev/internal/rules"
)

// swept are the numbers tried for each of r's bounds, and what held them.
func swept(r rules.Rule) (values [][]float64, held []SweepHeld) {
	for _, b := range r.Bounds() {
		v, left := SweepValues(r, b)
		values = append(values, v)
		for _, l := range left {
			if !slices.Contains(held, l) {
				held = append(held, l)
			}
		}
	}
	return values, held
}

// Numbers held by a range's other end or a recovery threshold are picked
// among those the limit leaves, the ones next to it too, on the side that
// which end the number is, and how it compares, say: ends that are equal
// aren't passed either.
func TestSweepValuesLimits(t *testing.T) {
	threshold := func(typ, params, unload string) rules.Rule {
		return grafanaRule(t, "G", `{type: threshold, expression: A, conditions: [{evaluator: {type: `+typ+`, params: [`+params+`]}`+unload+`}]}`, "5m")
	}
	math := func(expr string) rules.Rule { return grafanaRule(t, "G", `{type: math, expression: '`+expr+`'}`, "5m") }
	all := func(v []float64, ok func(float64) bool) bool {
		return !slices.ContainsFunc(v, func(x float64) bool { return !ok(x) })
	}
	has := func(v []float64, want ...float64) bool {
		return !slices.ContainsFunc(want, func(x float64) bool { return !slices.Contains(v, x) })
	}

	v, held := swept(threshold("gt", "0.9", ", unloadEvaluator: {type: lt, params: [0.85]}"))
	if !has(v[0], 0.89, 0.88, 0.87, 0.86, 0.9, 0.95) || !all(v[0], func(x float64) bool { return x > 0.85 }) {
		t.Errorf("above a recovery threshold of 0.85: %v", v[0])
	}
	if want := []SweepHeld{{"$A < 0.85", SweepRecov}}; !slices.Equal(held, want) {
		t.Errorf("held %q", held)
	}
	v, _ = swept(threshold("gt", "0.9", ", unloadEvaluator: {type: lt, params: [0.9]}"))
	if !all(v[0], func(x float64) bool { return x >= 0.9 }) || len(v[0]) < 2 {
		t.Errorf("a recovery threshold equal to the number: %v", v[0])
	}
	v, _ = swept(threshold("within_range", "0.88, 0.9", ""))
	if !has(v[0], 0.89) || !has(v[1], 0.89) || !all(v[0], func(x float64) bool { return x < 0.9 }) || !all(v[1], func(x float64) bool { return x > 0.88 }) {
		t.Errorf("a narrow range: %v", v)
	}
	v, _ = swept(threshold("outside_range", "0.6, 0.9", ", unloadEvaluator: {type: within_range, params: [0.75, 0.85]}"))
	if !all(v[0], func(x float64) bool { return x < 0.75 }) || !all(v[1], func(x float64) bool { return x > 0.85 }) {
		t.Errorf("outside a range, beside its recovery range: %v", v)
	}
	_, held = swept(threshold("outside_range", "0.6, 0.9", ", unloadEvaluator: {type: within_range, params: [0.75, 0.85]}"))
	if n := slices.IndexFunc(held, func(h SweepHeld) bool { return h.Why == SweepRecov }); n < 0 || held[n].Of != "$A > 0.75 && $A < 0.85" ||
		slices.ContainsFunc(held[n+1:], func(h SweepHeld) bool { return h.Why == SweepRecov }) {
		t.Errorf("the recovery threshold, once, as a condition reads: %q", held)
	}
	classic := grafanaRule(t, "G", `{type: classic_conditions, conditions: [{evaluator: {type: within_range, params: [0.9, 0.9]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}}]}`, "5m")
	v, _ = swept(classic)
	if len(v) != 2 || !all(v[0], func(x float64) bool { return x <= 0.9 }) || !all(v[1], func(x float64) bool { return x >= 0.9 }) {
		t.Errorf("a range of equal ends: %v", v)
	}
	v, held = swept(math("$A > 0.9 && $A < 0.99"))
	if !all(v[0], func(x float64) bool { return x < 0.99 }) || !all(v[1], func(x float64) bool { return x > 0.9 }) || !has(v[0], 0.98) || len(held) != 2 {
		t.Errorf("a math range: %v %q", v, held)
	}
	v, _ = swept(math("$A < 0.6 || $A > 0.9"))
	if !all(v[0], func(x float64) bool { return x < 0.9 }) || !all(v[1], func(x float64) bool { return x > 0.6 }) {
		t.Errorf("outside a math range: %v", v)
	}
	for _, expr := range []string{"$A > 5 || $A < 10", "$A > 5 && $A > 0.9"} {
		r := math(expr)
		if v, held := swept(r); len(held) != 0 || !slices.Equal(v[0], r.Bounds()[0].Sweep()) {
			t.Errorf("%s is no range: %v %q", expr, v, held)
		}
	}
}

// A comparison under ! or a scaling is a number of its own, turned round
// under !, after the plain ones: each bound keeps its own name, value and
// range at its place.
func TestSweepNumbersUnderNot(t *testing.T) {
	r := grafanaRule(t, "G", `{type: math, expression: '!($A > 3) || $A > 0.9 && $A < 0.99'}`, "5m")
	nums, held, _ := SweepNumbers(r)
	var got []string
	for _, n := range nums {
		got = append(got, n.Of+" "+n.Op+" "+Number(n.Value))
	}
	if want := []string{"$A > 0.9", "$A < 0.99", "$A <= 3"}; !slices.Equal(got, want) || len(held) != 0 {
		t.Fatalf("numbers %q, held %q", got, held)
	}
	v, _ := swept(r)
	if slices.ContainsFunc(v[0], func(x float64) bool { return x >= 0.99 }) || slices.ContainsFunc(v[1], func(x float64) bool { return x <= 0.9 }) || !slices.Equal(v[2], r.Bounds()[2].Sweep()) {
		t.Errorf("the plain range, and the number under !: %v", v)
	}
	// Moving the third moves the comparison under !.
	moved := r.WithNumbers(map[int]float64{r.Bounds()[2].At: 4})
	if b := moved.Bounds()[2]; b.Op != "<=" || b.Value != 4 || moved.Bounds()[0].Value != 0.9 {
		t.Errorf("moved: %+v", moved.Bounds())
	}
	// A condition that is one comparison under ! is named by what it compares.
	not := grafanaRule(t, "G", `{type: math, expression: '!($A > 3)'}`, "5m")
	if b := not.Bounds()[0]; not.BoundOf(b) != "$A" || b.Op != "<=" {
		t.Errorf("one comparison under !: %q %+v", not.BoundOf(b), b)
	}
}
