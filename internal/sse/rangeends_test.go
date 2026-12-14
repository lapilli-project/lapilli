package sse

import (
	"reflect"
	"testing"
)

// Comparisons of one value joined into a range are each other's ends, by
// their place among Comparisons; others aren't.
func TestRangeEnds(t *testing.T) {
	for expr, want := range map[string]map[int]RangeEnd{
		"$B > 1 && $B < 5":             {0: {[]float64{5}, true}, 1: {[]float64{1}, false}},
		"$B < 5 && $B > 1":             {0: {[]float64{1}, false}, 1: {[]float64{5}, true}},
		"$B < 1 || $B > 5":             {0: {[]float64{5}, true}, 1: {[]float64{1}, false}},
		"$B > 1 && $A > 0 && $B < 5":   {0: {[]float64{5}, true}, 2: {[]float64{1}, false}},
		"$A > 9 || $B > 1 && $B <= 1":  {1: {[]float64{1}, true}, 2: {[]float64{1}, false}},
		"$B > 5 && $B < 1":             {},
		"$B > 5 || $B < 10":            {},
		"$B > 1 && $B > 5":             {},
		"$B > 1 && $A < 5":             {},
		"$B > 1":                       {},
		"($B > 1 || $A > 1) && $B < 5": {},
	} {
		e, err := ParseMath(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if got := RangeEnds(e); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", expr, got, want)
		}
	}
}

// Comparisons under ! or a scaling are counted after those && and || alone
// reach, so a range's ends are found at their places among Comparisons, not
// by their order in the text; and no range is read under ! or a scaling,
// where what the condition writes isn't how the two are joined.
func TestRangeEndsUnderNot(t *testing.T) {
	both := map[int]RangeEnd{0: {[]float64{0.99}, true}, 1: {[]float64{0.9}, false}}
	for expr, want := range map[string]map[int]RangeEnd{
		// Comparisons: > 0.9, < 0.99, then <= 3.
		"!($B > 3) || $B > 0.9 && $B < 0.99":         both,
		"($B > 3) * 100 || $B > 0.9 && $B < 0.99":    both,
		"!($B > 0.9 && $B < 0.99)":                   {},
		"!($B > 0.9) && $B < 0.99":                   {},
		"($B > 0.9 && $B < 0.99) * 2":                {},
		"!($B > 0.9 || !($B < 0.5)) && $B < 1":       {},
		"$B > 0.9 && !($B > 5) && $B < 0.99 && $A>1": {0: {[]float64{0.99}, true}, 1: {[]float64{0.9}, false}},
	} {
		e, err := ParseMath(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if got := RangeEnds(e); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v (comparisons %v)", expr, got, want, Comparisons(e))
		}
	}
}

// What has a number among Comparisons isn't said to have none.
func TestUnmovedLikeComparisons(t *testing.T) {
	for expr, want := range map[string]int{
		"!($B > 1)": 0, "($B > 1) * 100 || -($B < 0)": 0, "abs($B > 1) && !(!($B < 9))": 0,
		"!($B > $C)": 1, "($B > 1) + 1": 1, "($B > 1) * 2 * 3": 1,
	} {
		e, err := ParseMath(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if parts, _ := Unmoved(e); len(parts) != want {
			t.Errorf("%s: %d parts held, want %d; comparisons %v", expr, len(parts), want, Comparisons(e))
		}
	}
}
