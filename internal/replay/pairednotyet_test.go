package replay

import (
	"context"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// A reduce over Prometheus and Loki points together is read (rules) but its
// paired evaluation isn't built: a replay says so, rather than evaluating it
// at its own step as another rule.
func TestPairedReduceNotReplayedYet(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: F
    interval: 1m
    rules:
      - uid: paired
        title: Paired
        condition: C
        noDataState: OK
        data:
          - refId: A
            relativeTimeRange: {from: 120, to: 0}
            datasourceUid: lk
            model: {datasource: {type: loki, uid: lk}, expr: 'sum(count_over_time({level="error"}[5m]))', queryType: range}
          - refId: B
            relativeTimeRange: {from: 120, to: 0}
            datasourceUid: prom
            model: {datasource: {type: prometheus, uid: prom}, expr: 'sum(up)', queryType: range}
          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '$A / $B'}
          - refId: R
            datasourceUid: __expr__
            model: {type: reduce, expression: M, reducer: mean}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [3]}}]}
`))
	if err != nil {
		t.Fatal(err)
	}
	rules.Replaying{}.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Fatalf("it is read: %q", rs[0].Unsupported)
	}
	h := &counting{calls: map[string]int{}}
	day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	ran, fs := Run(context.Background(), h, one(rs), day, day.Add(time.Hour), time.Minute, 1)
	if len(ran) != 1 || !strings.Contains(ran[0].Unsupported, "not replayed yet: a reduce over Prometheus and Loki points together") || len(fs) != 0 {
		t.Errorf("%q %v", ran[0].Unsupported, fs)
	}
	if n := len(h.calls); n != 0 {
		t.Errorf("asked %v: nothing is asked of a rule not replayed", h.calls)
	}
	if p := Plan(h, one(rs), day, day.Add(time.Hour), time.Minute); p.Requests != 0 {
		t.Errorf("planned %d requests", p.Requests)
	}
}
