package source

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"lapilli.dev/internal/rules"
)

// TestDecidingManyRanges: a PromQL expression is read once to say what each
// of its bounds compares, not once for every pair of them, so many narrow
// ranges cost as their number does.
func TestDecidingManyRanges(t *testing.T) {
	var parts []string
	for i := range 50 {
		// Each end of a different value: no pair is one range, so all
		// are looked through.
		parts = append(parts, fmt.Sprintf("a%d>100 or b%d<101", i, i))
	}
	r := rules.Rule{Name: "R", Expr: strings.Join(parts, " or ")}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, bs, _, ok := deciding(r)
	runtime.ReadMemStats(&after)
	if !ok || len(bs) != 100 {
		t.Fatalf("ok %v, %d bounds", ok, len(bs))
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 8<<20 {
		t.Errorf("allocated %d bytes for %d bytes of expression", n, len(r.Expr))
	}
}
