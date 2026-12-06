package rules

import (
	"math"
	"testing"

	"lapilli.dev/internal/sse"
)

// A threshold gives none for none (ThresholdCommand.Execute: a nil value
// isn't evaluated), through its unload evaluator too; NaN fails the
// evaluator, so it gives 0, and 1 inverted.
func TestThresholdOfNone(t *testing.T) {
	for _, typ := range []string{"gt", "lt", "gte", "lte", "within_range", "within_range_included", "outside_range", "outside_range_included"} {
		th := Threshold{Type: typ, A: 1, B: 5}
		if v := th.Value(sse.None); !sse.IsNone(v) {
			t.Errorf("%s of none: %v", typ, v)
		}
		if v := th.Inverse(sse.None); !sse.IsNone(v) {
			t.Errorf("%s inverted, of none: %v", typ, v)
		}
	}
	gt := Threshold{Type: "gt", A: 1}
	for _, c := range []struct {
		v             float64
		value, inside float64
	}{{3, 1, 0}, {0, 0, 1}, {math.NaN(), 0, 1}} {
		if got := gt.Value(c.v); got != c.value {
			t.Errorf("gt 1 of %v = %v, want %v", c.v, got, c.value)
		}
		if got := gt.Inverse(c.v); got != c.inside {
			t.Errorf("gt 1 inverted, of %v = %v, want %v", c.v, got, c.inside)
		}
	}
}
