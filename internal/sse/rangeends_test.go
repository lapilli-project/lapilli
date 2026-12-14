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
