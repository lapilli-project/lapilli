package replay

import (
	"math"
	"runtime"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// A counter says which cap rules would pass, a rule's own first, keeps only
// what passes neither, and counts what SearchCount does.
func TestSearchCounter(t *testing.T) {
	a, b := errorsRule(t, "Errors", "status:500"), errorsRule(t, "Other", "status:502")
	to := searchFrom.Add(time.Hour)
	count := func(all, perRule int) *SearchCounter {
		return NewSearchCounter(searchFrom, to, time.Minute, all, perRule)
	}
	n, _ := SearchCount([][]rules.Rule{{a}}, searchFrom, to, time.Minute)
	for _, c := range []struct {
		all, perRule  int
		sets          [][]rules.Rule
		rule, overAll bool
	}{
		{n, n, [][]rules.Rule{{a}, {a}}, false, false},
		{n - 1, n, [][]rules.Rule{{a}}, false, true},
		{n, n - 1, [][]rules.Rule{{a}}, true, false},
		{n - 1, n - 1, [][]rules.Rule{{a}}, true, false},
		{2 * n, n, [][]rules.Rule{{a, b}}, false, false},
		{2*n - 1, n, [][]rules.Rule{{a, b}}, false, true},
		{math.MaxInt, math.MaxInt, [][]rules.Rule{{a, b}}, false, false},
	} {
		x := count(c.all, c.perRule)
		rule, all := x.Count(true, c.sets...)
		kept, _ := SearchCount(c.sets, searchFrom, to, time.Minute)
		if rule || all {
			kept = 0
		}
		if rule != c.rule || all != c.overAll || x.Len() != kept {
			t.Errorf("%d, %d of %d sets: %t %t, %d kept", c.all, c.perRule, len(c.sets), rule, all, x.Len())
		}
	}
	x := count(2*n, n)
	if x.Count(false, []rules.Rule{a}); x.Len() != 0 {
		t.Errorf("kept though not asked to: %d", x.Len())
	}
	x.Count(true, []rules.Rule{a})
	if rule, all := x.Count(true, []rules.Rule{b}); rule || all || x.Len() != 2*n {
		t.Errorf("added: %t %t %d", rule, all, x.Len())
	}
}

// Counting stops at a cap: what it takes doesn't grow with the period.
func TestSearchCounterStops(t *testing.T) {
	r := errorsRule(t, "Errors", "status:500")
	for _, caps := range [][2]int{{100, math.MaxInt}, {math.MaxInt, 100}} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		// 7 million evaluations, gigabytes to count in full.
		NewSearchCounter(searchFrom, searchFrom.Add(84*24*time.Hour), time.Second, caps[0], caps[1]).Count(true, []rules.Rule{r})
		runtime.ReadMemStats(&after)
		if n := (after.TotalAlloc - before.TotalAlloc) >> 20; n > 50 {
			t.Errorf("caps %v: %d MB allocated", caps, n)
		}
	}
}
