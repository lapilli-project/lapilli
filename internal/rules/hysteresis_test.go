package rules

import (
	"strings"
	"testing"
	"time"
)

// grafanaThreshold is a Grafana rule's Parse, with a threshold C over a
// reduce B of query A, and the threshold's conditions as written.
func grafanaThreshold(t *testing.T, conds string, cond string) Rule {
	t.Helper()
	rs, err := Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: R
        condition: ` + cond + `
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: x, intervalMs: 1000}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: last}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [` + conds + `]}}
`))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%+v %v", rs, err)
	}
	return rs[0]
}

// A threshold's unloadEvaluator is read as the evaluator is, in every form
// of it; null is none.
func TestThresholdUnloadEvaluator(t *testing.T) {
	for _, c := range []struct {
		unload string
		want   *Threshold
	}{
		{"", nil},
		{", unloadEvaluator: null", nil},
		{", unloadEvaluator: {type: lt, params: [3]}", &Threshold{Input: "B", Type: "lt", A: 3}},
		{", unloadEvaluator: {type: gte, params: [3]}", &Threshold{Input: "B", Type: "gte", A: 3}},
		{", unloadEvaluator: {type: within_range, params: [1, 4]}", &Threshold{Input: "B", Type: "within_range", A: 1, B: 4}},
		{", unloadEvaluator: {type: outside_range_included, params: [1, 4]}", &Threshold{Input: "B", Type: "outside_range_included", A: 1, B: 4}},
	} {
		r := grafanaThreshold(t, "{evaluator: {type: gt, params: [5]}"+c.unload+"}", "C")
		if r.Unsupported != "" {
			t.Fatalf("%q: %s", c.unload, r.Unsupported)
		}
		got := r.Graph.Steps["C"].Threshold
		switch {
		case c.want == nil && got.Unload != nil:
			t.Errorf("%q: unload %+v", c.unload, got.Unload)
		case c.want != nil && (got.Unload == nil || *got.Unload != *c.want):
			t.Errorf("%q: unload %+v, want %+v", c.unload, got.Unload, c.want)
		}
		if got.Type != "gt" || got.A != 5 {
			t.Errorf("%q: load %+v", c.unload, got)
		}
	}
	// What is wrong with the unload evaluator is wrong with the rule.
	for conds, want := range map[string]string{
		"{evaluator: {type: gt, params: [5]}, unloadEvaluator: {type: between, params: [3]}}":      `threshold type "between"`,
		"{evaluator: {type: gt, params: [5]}, unloadEvaluator: {type: within_range, params: [3]}}": "needs 2 values",
	} {
		r := grafanaThreshold(t, conds, "C")
		if !strings.Contains(r.Unsupported, want) {
			t.Errorf("%s: %q, want %q", conds, r.Unsupported, want)
		}
	}
}

// A hysteresis threshold is allowed as the rule's condition alone: any
// other fails every evaluation in Grafana (pkg/services/ngalert/eval), so the
// rule isn't replayed, and says why. A threshold with a null unloadEvaluator
// isn't one.
func TestThresholdUnloadOffTheCondition(t *testing.T) {
	two := "{evaluator: {type: gt, params: [5]}, unloadEvaluator: {type: lt, params: [3]}}"
	r := grafanaThreshold(t, two, "B")
	if r.Unsupported == "" || !strings.Contains(r.Unsupported, "recovery threshold 'C' is only allowed to be the alert condition") {
		t.Errorf("a hysteresis off the condition: %q", r.Unsupported)
	}
	if r := grafanaThreshold(t, two, "C"); r.Unsupported != "" || r.Graph.Steps["C"].Threshold.Unload == nil {
		t.Errorf("as the condition: %q", r.Unsupported)
	}
	if r := grafanaThreshold(t, "{evaluator: {type: gt, params: [5]}, unloadEvaluator: null}", "B"); r.Unsupported != "" {
		t.Errorf("a null unloadEvaluator off the condition: %q", r.Unsupported)
	}
}

// What copies a threshold to change its number keeps the unload evaluator.
func TestThresholdUnloadKeptByBounds(t *testing.T) {
	r := grafanaThreshold(t, "{evaluator: {type: gt, params: [5]}, unloadEvaluator: {type: lt, params: [3]}}", "C")
	bs := r.Bounds()
	if len(bs) != 1 {
		t.Fatalf("bounds %+v", bs)
	}
	w := r.WithBound(bs[0], 7)
	got := w.Graph.Steps["C"].Threshold
	if got.A != 7 || got.Unload == nil || got.Unload.Type != "lt" || got.Unload.A != 3 {
		t.Errorf("with bound: %+v", got)
	}
	if o := r.Graph.Steps["C"].Threshold; o.A != 5 || o.Unload == nil {
		t.Errorf("the original: %+v", o)
	}
}

// A query's intervalFactor multiplies its step (grafana-prometheus-datasource,
// CalculatePrometheusInterval): of the larger of the calculated and the
// safe interval, 0 as 1, and not of a $__rate_interval step.
func TestResolutionOfIntervalFactor(t *testing.T) {
	for _, c := range []struct {
		model map[string]any
		span  time.Duration
		want  time.Duration
	}{
		{map[string]any{"intervalMs": 1000}, 10 * time.Minute, time.Second},
		{map[string]any{"intervalMs": 1000, "intervalFactor": 0}, 10 * time.Minute, time.Second},
		{map[string]any{"intervalMs": 1000, "intervalFactor": 1}, 10 * time.Minute, time.Second},
		{map[string]any{"intervalMs": 1000, "intervalFactor": 2}, 10 * time.Minute, 2 * time.Second},
		{map[string]any{"intervalMs": 1000, "intervalFactor": 2.0}, 10 * time.Minute, 2 * time.Second},
		{map[string]any{"intervalMs": 1000, "intervalFactor": 5}, 24 * time.Hour, 50 * time.Second},
		{map[string]any{"intervalMs": 1000, "intervalFactor": 3, "interval": "30s"}, 4 * time.Minute, 90 * time.Second},
		// The rate interval is final: 15s + 1s, four scrapes, 60s.
		{map[string]any{"intervalMs": 1000, "intervalFactor": 4, "interval": "$__rate_interval"}, 10 * time.Minute, time.Minute},
		{map[string]any{"intervalMs": 1000, "interval": "$__rate_interval"}, 10 * time.Minute, time.Minute},
	} {
		if got := resolutionOf(c.model, c.span, 0); got != c.want {
			t.Errorf("%v over %s: %s, want %s", c.model, c.span, got, c.want)
		}
	}
	for _, bad := range []any{-1, 1.5, "2", 1e12} {
		if _, err := intervalFactorOf(map[string]any{"intervalFactor": bad}); err == nil {
			t.Errorf("intervalFactor %v is taken", bad)
		}
	}
}

// The factored step is the one the rule's reduce asks history at, the one
// its points are counted from, and the one $__interval and $__interval_ms
// are put in as (the data source's Parse hands InterpolateVariables the
// step with its factor).
func TestIntervalFactorInTheAsk(t *testing.T) {
	rs, err := Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: R
        condition: C
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: 'rate(x[$__interval]) + $__interval_ms', intervalMs: 10000, intervalFactor: 2}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`))
	if err != nil || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	g := rs[0].Graph
	if a := g.Asks["B"]; a.Res != 20*time.Second {
		t.Errorf("ask %+v", a)
	}
	if got, want := g.Asks["B"].PromQL(0), "sum_over_time(((rate(x[20s]) + 20000) != (rate(x[20s]) + 20000))[10m19s999ms:20s]) or max_over_time((rate(x[20s]) + 20000)[10m19s999ms:20s])"; got != want {
		t.Errorf("asks %s, want %s", got, want)
	}
	if n := g.Points["A"]; n != 31 {
		t.Errorf("points %d, want 31", n)
	}
	// An intervalFactor of 1 leaves it as it was.
	rs, _ = Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: R
        condition: C
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: 'rate(x[$__interval])', intervalMs: 1000, intervalFactor: 1}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`))
	if a := rs[0].Graph.Asks["B"]; a.Res != time.Second {
		t.Errorf("factor 1: %+v", a)
	}
	// One Grafana can't ask a step by isn't replayed.
	rs, _ = Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: R
        condition: C
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: x, intervalMs: 1000, intervalFactor: -2}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`))
	if !strings.Contains(rs[0].Unsupported, "intervalFactor") {
		t.Errorf("a negative factor: %q", rs[0].Unsupported)
	}
}
