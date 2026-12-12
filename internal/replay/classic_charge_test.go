package replay

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// sameSeries answers every query with the same series.
type sameSeries struct{ s []prom.Series }

func (h sameSeries) QueryRange(_ context.Context, _ string, start, end time.Time, _ time.Duration) ([]prom.Series, error) {
	var out []prom.Series
	for _, x := range h.s {
		y := prom.Series{Labels: x.Labels}
		for _, smp := range x.Samples {
			if !smp.T.Before(start) && !smp.T.After(end) {
				y.Samples = append(y.Samples, smp)
			}
		}
		out = append(out, y)
	}
	return out, nil
}
func (sameSeries) MaxSamples() int { return 1_000_000 }

const manyConditionsHead = `apiVersion: 1
groups:
  - name: g
    interval: 1m
    rules:
      - title: R
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: top, instant: true}}
`

func manyConditionsDoc(conds int) string {
	var b strings.Builder
	b.WriteString(manyConditionsHead)
	b.WriteString("          - refId: C\n            datasourceUid: __expr__\n            model:\n              type: classic_conditions\n              conditions:\n")
	for i := 0; i < conds; i++ {
		b.WriteString("                - {evaluator: {type: gt, params: [0]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}}\n")
	}
	return b.String()
}

func runManyConditions(t *testing.T, conds, series int) (string, []firing.Firing) {
	t.Helper()
	rs, err := rules.Parse([]byte(manyConditionsDoc(conds)))
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%v %+v", err, rs)
	}
	var ss []prom.Series
	for i := 0; i < series; i++ {
		ss = append(ss, values(map[string]string{"pod": strconv.Itoa(i)}, 1, 1, 1))
	}
	ran, fs := Run(context.Background(), sameSeries{ss}, one(rs), t0, t0, time.Minute, 1)
	return ran[0].Unsupported, fs
}

// Conditions that make more than the bound of items in one evaluation are
// refused, as steps are; a few over the same series are not.
func TestClassicConditionsChargedAgainstBound(t *testing.T) {
	if un, fs := runManyConditions(t, 3, 1000); un != "" || len(fs) == 0 {
		t.Fatalf("3 conditions over 1000 series: refused %q, %d firings", un, len(fs))
	}
	un, fs := runManyConditions(t, 2000, 1000)
	if un == "" || len(fs) != 0 {
		t.Fatalf("2000 conditions over 1000 series: refused %q, %d firings", un, len(fs))
	}
	if !strings.Contains(un, "classic condition") {
		t.Fatalf("refusal does not name the step: %q", un)
	}
}
