package serve

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// A pull request's Grafana rule is held, query by query, to a subquery of
// 11,000 points at most, each read at the step the replay asks it at. A
// mean is asked at Grafana's step as a count is (docs/design/states.md, 11),
// so a long window that held a few hundred points at the scrape interval
// holds a few thousand: still taken, and a window whose range with a step
// less a millisecond reaches a point more than 11,000 (a window that isn't a
// whole number of steps, 121,005s at 11s: 11,001 points) isn't, which at the
// scrape interval (15s, 8,067 points) it was and still is with
// --grafana-points=false. A median is at its step either way. A max stays at the scrape
// interval.
func TestBacktestPortCountsAMeansPointsAtGrafanasStep(t *testing.T) {
	doc := func(window int, step, fn string) string {
		return fmt.Sprintf(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: M
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: %d, to: 0}, model: {expr: x, instant: false, intervalMs: %s}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: %s}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`, window, step, fn)
	}
	check := func(d string, off bool) string {
		t.Helper()
		rs, err := rules.Parse([]byte(d))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%v %+v", err, rs)
		}
		rules.Replaying{Scrape: 15 * time.Second, NoGrafanaPoints: off}.Apply(rs)
		p := &prepared{reasons: map[string]bool{}}
		return p.checkGraph(&rs[0])
	}
	for _, c := range []struct {
		name, doc string
		off, why  bool
	}{
		{"a mean over 3h at 1s", doc(10800, "1000", "mean"), false, false},
		{"a mean over 3h at 1s, on steps", doc(10800, "1000", "mean"), true, false},
		{"a mean over 121,005s at 11s", doc(121005, "11000", "mean"), false, true},
		{"a mean over 121,005s at 11s, on steps", doc(121005, "11000", "mean"), true, false},
		{"a max over 121,005s at 11s", doc(121005, "11000", "max"), false, false},
		{"a median over 121,005s at 11s", doc(121005, "11000", "median"), true, true},
	} {
		got := check(c.doc, c.off)
		if (got != "") != c.why || c.why && !strings.Contains(got, "a subquery 11000 points") {
			t.Errorf("%s: %q, refused %v", c.name, got, c.why)
		}
	}
}
