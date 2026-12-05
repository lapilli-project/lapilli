package replay

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// smallBound is a history whose --max-samples puts the bound on one
// evaluation's math at its least, sse.MinItems.
type smallBound struct{ history }

func (smallBound) MaxSamples() int { return 1_000_000 }

func seriesN(n int) history {
	h := history{}
	for i := 0; i < n; i++ {
		h["top"] = append(h["top"], values(map[string]string{"pod": strconv.Itoa(i)}, 1))
	}
	return h
}

func ranRefused(t *testing.T, doc string, h history) string {
	t.Helper()
	rs, err := rules.Parse([]byte(doc))
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%v %+v", err, rs)
	}
	ran, _ := Run(context.Background(), smallBound{h}, one(rs), t0, t0, time.Minute, 1)
	return ran[0].Unsupported
}

// Steps that make no pairs (abs, a negation, a threshold, a reduce) are
// charged against the run's bound by the items they make, as joins are: a
// chain of them is refused at the bound, not copied through to its end.
func TestChainOfStepsWithoutPairsIsChargedToTheBound(t *testing.T) {
	const n, k = 2000, 80 // 160,000 items, past sse.MinItems
	for _, step := range []string{"abs($S%d)", "-$S%d", "!$S%d"} {
		var b strings.Builder
		b.WriteString(`apiVersion: 1
groups:
  - name: g
    interval: 1m
    rules:
      - title: Chain
        condition: C
        data:
          - {refId: S0, datasourceUid: gmp, model: {expr: top, instant: true}}
`)
		for i := 1; i <= k; i++ {
			fmt.Fprintf(&b, "          - {refId: S%d, datasourceUid: __expr__, model: {type: math, expression: '%s'}}\n", i, fmt.Sprintf(step, i-1))
		}
		fmt.Fprintf(&b, `          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: S%d, conditions: [{evaluator: {type: gt, params: [0]}}]}
`, k)
		if got := ranRefused(t, b.String(), seriesN(n)); !strings.Contains(got, sse.ErrTooMany.Error()) {
			t.Errorf("%s chain of %d over %d series: %q, want it refused at the bound", step, k, n, got)
		}
	}
	// The same steps in small numbers are as they were.
	if got := ranRefused(t, strings.Replace(`apiVersion: 1
groups:
  - name: g
    interval: 1m
    rules:
      - title: Few
        condition: C
        data:
          - {refId: S0, datasourceUid: gmp, model: {expr: top, instant: true}}
          - {refId: S1, datasourceUid: __expr__, model: {type: math, expression: 'abs($S0)'}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: S1, conditions: [{evaluator: {type: gt, params: [0]}}]}
`, "", "", 0), seriesN(n)); got != "" {
		t.Errorf("a short chain: %q", got)
	}
}

// Reduce and threshold steps over many series are charged the same.
func TestReduceAndThresholdStepsAreCharged(t *testing.T) {
	const n = 60000 // two steps of it (the first reduce is folded into its query): 120,000 items
	got := ranRefused(t, `apiVersion: 1
groups:
  - name: g
    interval: 1m
    rules:
      - title: Reduces
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: top, instant: true}}
          - {refId: R1, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max}}
          - {refId: R2, datasourceUid: __expr__, model: {type: reduce, expression: R1, reducer: max}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R2, conditions: [{evaluator: {type: gt, params: [0]}}]}
`, seriesN(n))
	if !strings.Contains(got, sse.ErrTooMany.Error()) {
		t.Errorf("reduce, reduce, threshold over %d series: %q, want it refused at the bound", n, got)
	}
	_ = prom.Series{}
}
