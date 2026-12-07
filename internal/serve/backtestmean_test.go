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
// holds a few thousand: still taken. A window of more than 11,000 steps of
// Grafana's isn't asked of the port at all: Grafana's own range query,
// aligned to its step, fails at some evaluations (the rule is one that
// isn't replayed, rules.promSteps), so the port's bound is never what
// refuses a rule Grafana answers: a window of exactly 11000·R, asked at
// R as a count, sum, median or mean is, and a window of 11000·R and a bit is
// listed at parse time. A max stays at the scrape interval.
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
	check := func(d string, off bool) (parsed, port string) {
		t.Helper()
		rs, err := rules.Parse([]byte(d))
		if err != nil || len(rs) != 1 {
			t.Fatalf("%v %+v", err, rs)
		}
		rules.Replaying{Scrape: 15 * time.Second, NoGrafanaPoints: off}.Apply(rs)
		if rs[0].Unsupported != "" {
			return rs[0].Unsupported, ""
		}
		p := &prepared{reasons: map[string]bool{}}
		return "", p.checkGraph(&rs[0])
	}
	for _, c := range []struct {
		name, doc string
		off       bool
	}{
		{"a mean over 3h at 1s", doc(10800, "1000", "mean"), false},
		{"a mean over 3h at 1s, on steps", doc(10800, "1000", "mean"), true},
		{"a max over 3h at 1s", doc(10800, "1000", "max"), false},
	} {
		if parsed, got := check(c.doc, c.off); parsed != "" || got != "" {
			t.Errorf("%s: %q %q", c.name, parsed, got)
		}
	}
	// A window of exactly 11000·R, at an R over a second, a second, and
	// under, and each way Grafana asks at its step, is taken whole, as the
	// replay asks it, with or without --grafana-points.
	for _, c := range []struct {
		window int
		step   string // intervalMs
	}{{11000, "1000"}, {121000, "11000"}, {27500, "2500"}, {5500, "500"}, {16500, "1500"}} {
		for _, fn := range []string{"count", "sum", "mean", "median", "max"} {
			for _, off := range []bool{false, true} {
				if parsed, got := check(doc(c.window, c.step, fn), off); parsed != "" || got != "" {
					t.Errorf("a %s over %ds at %sms, on steps %v: %q %q", fn, c.window, c.step, off, parsed, got)
				}
			}
		}
	}
	// A window past 11000·R, 121,005s at 11s among them, is Grafana's query
	// failing at some evaluations, listed at parse time and never read by
	// the port.
	for _, c := range []struct {
		window int
		step   string
	}{{121001, "11000"}, {121005, "11000"}, {121010, "11000"}, {27501, "2500"}, {27502, "2500"}} {
		for _, fn := range []string{"count", "sum", "mean", "median"} {
			parsed, _ := check(doc(c.window, c.step, fn), false)
			if !strings.Contains(parsed, "Grafana's query fails where its range, aligned to the step, spans 11,001 steps") {
				t.Errorf("a %s over %ds at %sms: %q", fn, c.window, c.step, parsed)
			}
		}
	}
}
