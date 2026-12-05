package rules

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// promRule is a Grafana rule with a Prometheus range query B over from
// seconds and a reduce and threshold over it, the query's model with extra.
func promRule(t *testing.T, from int, extra string) Rule {
	t.Helper()
	rs, err := Parse([]byte(fmt.Sprintf(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: px
        title: Over
        condition: C
        data:
          - {refId: B, datasourceUid: prom, relativeTimeRange: {from: %d, to: 0}, model: {datasource: {type: prometheus, uid: prom}, expr: 'up', queryType: range, intervalMs: 1000, maxDataPoints: 43200%s}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: B, reducer: count}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}}
`, from, extra)))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %+v", err, rs)
	}
	Replaying{Kinds: map[string]string{"prom": "prometheus"}}.Apply(rs)
	return rs[0]
}

// A step times its intervalFactor that overflows a duration wraps in Grafana,
// and Prometheus refuses what that comes to: the rule isn't replayed.
func TestIntervalFactorOverflow(t *testing.T) {
	for _, iv := range []string{"3h", "17592186044417ns"} {
		m := map[string]any{"interval": iv, "intervalFactor": float64(1 << 20)}
		if res := resolutionOf(m, 10*time.Minute, 15*time.Second); res != 0 {
			t.Errorf("interval %s: step %v, want 0 for an overflow", iv, res)
		}
		r := promRule(t, 600, fmt.Sprintf(", interval: '%s', intervalFactor: %d", iv, 1<<20))
		if !strings.Contains(r.Unsupported, "overflows") || !strings.Contains(r.Unsupported, "Grafana's query fails") {
			t.Errorf("interval %s: unsupported %q", iv, r.Unsupported)
		}
	}
	// The largest that doesn't overflow is a step.
	r := promRule(t, 600, ", interval: '1s', intervalFactor: 2")
	if r.Unsupported != "" || r.Graph.Queries["B"] == "" {
		t.Errorf("a factor of 2: %q", r.Unsupported)
	}
	if got := resolutionOf(map[string]any{"interval": "1s", "intervalFactor": float64(2)}, 10*time.Minute, 0); got != 2*time.Second {
		t.Errorf("factor 2 of 1s: %v", got)
	}
}

// Prometheus refuses a range of more than 11,000 points, which Grafana's
// rounded step can ask for over a window of a few hours at 1s: such a rule's
// query fails at every evaluation. The window of 11,000s is the last that
// passes, and one at 2s (16,501s) does.
func TestPrometheusPointsOver11000(t *testing.T) {
	for _, c := range []struct {
		from    int
		refused bool
	}{{600, false}, {11000, false}, {11001, true}, {14400, true}, {16000, true}, {16500, true}, {16501, false}, {86400, false}, {259200, true}, {604800, false}, {691200, true}} {
		r := promRule(t, c.from, "")
		if got := strings.Contains(r.Unsupported, "11,000 at most"); got != c.refused || !c.refused && r.Unsupported != "" {
			t.Errorf("window %ds: unsupported %q, want refused %v", c.from, r.Unsupported, c.refused)
		}
	}
	// An instant query has no range.
	r := promRule(t, 14400, ", instant: true")
	if r.Unsupported != "" {
		t.Errorf("instant: %q", r.Unsupported)
	}
}

// roundInterval is gtime.RoundInterval (grafana-plugin-sdk-go v0.302.0).
func TestRoundIntervalAgainstGtime(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct{ in, want time.Duration }{
		{ms, ms}, {10 * ms, ms}, {11 * ms, 10 * ms}, {15 * ms, 10 * ms}, {16 * ms, 20 * ms}, {1500 * ms, time.Second}, {1501 * ms, 2 * time.Second},
		{86400 * 1000 * ms, 12 * time.Hour}, {1814400 * 1000 * ms, 7 * 24 * time.Hour},
		{1814401 * 1000 * ms, 30 * 24 * time.Hour}, {100 * 24 * time.Hour, 30 * 24 * time.Hour}, {63071999 * 1000 * ms, 30 * 24 * time.Hour},
		{63072000 * 1000 * ms, 365 * 24 * time.Hour},
	} {
		if got := roundInterval(c.in); got != c.want {
			t.Errorf("roundInterval(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestRateIntervalMsIsRateVar(t *testing.T) {
	for _, s := range []string{"$__rate_interval", "${__rate_interval}", "$__rate_interval_ms", "${__rate_interval_ms}"} {
		if !isRateVar(s) {
			t.Errorf("%s isn't a rate variable", s)
		}
		// The rate interval of the default scrape of 15s: four of them.
		if got := resolutionOf(map[string]any{"interval": s, "intervalFactor": float64(3)}, 10*time.Minute, 0); got != time.Minute {
			t.Errorf("%s: step %v, want 1m0s", s, got)
		}
	}
	if isRateVar("$__rate_intervals") {
		t.Error("$__rate_intervals is one")
	}
}

// A reduce has the window of the range queries under it down to a reduce or
// an instant query, whose output is a number: a reduce over a reduce, or
// over math of instant queries, has none.
func TestReduceWindowStopsAtNumbers(t *testing.T) {
	rs, err := Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: px
        title: Nested
        condition: C
        data:
          - {refId: B, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: prometheus, uid: prom}, expr: 'up', queryType: range, intervalMs: 1000, maxDataPoints: 43200}}
          - {refId: I, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: prometheus, uid: prom}, expr: 'up', instant: true}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$B * 2'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: last}}
          - {refId: N, datasourceUid: __expr__, model: {type: math, expression: '$D * 2'}}
          - {refId: R2, datasourceUid: __expr__, model: {type: reduce, expression: N, reducer: min}}
          - {refId: J, datasourceUid: __expr__, model: {type: math, expression: '$I * 2'}}
          - {refId: R3, datasourceUid: __expr__, model: {type: reduce, expression: J, reducer: count}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$R2 + $R3'}}
`))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v", err)
	}
	Replaying{Kinds: map[string]string{"prom": "prometheus"}}.Apply(rs)
	g := rs[0].Graph
	if g == nil {
		t.Fatal(rs[0].Unsupported)
	}
	for ref, want := range map[string]time.Duration{"D": 600 * time.Second, "R2": 0, "R3": 0} {
		if got := g.Steps[ref].Reduce.Window; got != want {
			t.Errorf("%s: window %v, want %v", ref, got, want)
		}
	}
}
