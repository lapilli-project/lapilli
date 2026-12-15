package source

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

type noSeries struct{}

func (noSeries) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]prom.Series, error) {
	return nil, nil
}

// Guard: setting every number of a condition further, to tell what its
// firings with no record were, takes room that grows with the condition and
// not with its square or cube: a math expression may compare over a thousand
// values with numbers.
func TestClearOfManyComparisons(t *testing.T) {
	took := func(k int) uint64 {
		m, err := sse.ParseMath("$A>1" + strings.Repeat("&&$A>1", k-1))
		if err != nil {
			t.Fatal(err)
		}
		r := rules.Rule{Name: "R", Graph: &rules.Graph{Queries: map[string]string{"A": "a"}, Cond: "C",
			Steps: map[string]rules.Step{"C": {Math: m}}}}
		from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		c, err := clearOf(context.Background(), noSeries{}, []replay.Version{{Rules: []rules.Rule{r}}}, "R", nil, from, from.Add(time.Minute), time.Minute)
		runtime.ReadMemStats(&after)
		if err != nil || c.several != k {
			t.Fatalf("%d comparisons: %d bounds, %v", k, c.several, err)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	small, large := took(100), took(800)
	if large > 16*small {
		t.Errorf("8 times the comparisons took %d bytes, %d of an eighth of them", large, small)
	}
}
