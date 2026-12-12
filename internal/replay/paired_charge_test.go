package replay

import (
	"errors"
	"fmt"
	"testing"

	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// A paired reduce's threshold and the reduce itself count the items they
// make against one evaluation's bound, numbers as well as series, as the
// same steps do at the replay's step: a threshold over many numbers under
// a paired reduce is refused at the bound, not worked out past it.
func TestPairedStepsCharged(t *testing.T) {
	g := &rules.Graph{Steps: map[string]rules.Step{
		"T": {Threshold: &rules.Threshold{Input: "N", Type: "gt", A: 0}},
	}}
	numbers := make(sse.Set, 100)
	for i := range numbers {
		numbers[i] = sse.Item{Labels: map[string]string{"i": fmt.Sprint(i)}, Key: fmt.Sprint(i), V: 1}
	}
	other := func(string) sse.Set { return numbers }
	for _, c := range []struct {
		input string
		bound int
		over  bool
	}{
		{"T", 150, true},  // the threshold's 100 and the reduce's 100
		{"T", 250, false}, // both within
		{"N", 50, true},   // the reduce's 100 alone
		{"N", 150, false},
	} {
		var h *pairedHolder
		run := sse.NewRun(sse.Limits{Items: c.bound})
		_, err := h.reduce(&rules.Reduce{Input: c.input, Fn: "max"}, g, t0, run, other)
		if got := errors.Is(err, sse.ErrTooMany); got != c.over || err != nil && !got {
			t.Errorf("%+v: %v", c, err)
		}
	}
}
