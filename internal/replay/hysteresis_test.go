package replay

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// hysteresisRule is a Grafana rule on query x whose threshold fires above 5
// and, with an unloadEvaluator of lt 3, holds a firing alert until its
// value is under 3 (pkg/expr/hysteresis.go), and what is written after its
// title.
func hysteresisRule(t *testing.T, extra string) []Version {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: R
        condition: B
` + extra + `
        data:
          - {refId: A, datasourceUid: prom, model: {expr: x, instant: true}}
          - refId: B
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [5]}, unloadEvaluator: {type: lt, params: [3]}}]}
`))
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	return one(rs)
}

// A value that falls between the two numbers keeps the alert firing, and
// one under the unload number ends it: Grafana's hysteresis, where the load
// number alone would have ended it at minute 3.
func TestHysteresisHoldsFiringBetweenTheNumbers(t *testing.T) {
	h := history{"x": {warm(at(nil, 0, 6, 6, 4, 4, 4, 2, 2, 6, 4, 2, 2), 0)}}
	_, fs := Run(context.Background(), h, hysteresisRule(t, ""), t0, t0.Add(11*time.Minute), time.Minute, 1)
	// 6 loads at minute 1; 4 is not under 3, so it is held; 2 unloads at 6;
	// 6 loads again at 8 and 4 holds it, until 2 at 10.
	if got, want := spans(fs), "1-6[] 8-10[]"; got != want {
		t.Errorf("got %s want %s", got, want)
	}
	// The same rule with no unloadEvaluator, read as the load number alone.
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: R
        condition: B
        data:
          - {refId: A, datasourceUid: prom, model: {expr: x, instant: true}}
          - refId: B
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [5]}, unloadEvaluator: null}]}
`))
	if err != nil || rs[0].Unsupported != "" {
		t.Fatal(rs, err)
	}
	_, fs = Run(context.Background(), h, one(rs), t0, t0.Add(11*time.Minute), time.Minute, 1)
	if got, want := spans(fs), "1-3[] 8-9[]"; got != want {
		t.Errorf("null unloadEvaluator: got %s want %s", got, want)
	}
}

// A pending alert is loaded: with a "for", a value between the numbers
// keeps it pending until the "for" has passed, where the load number alone
// would have sent it back to normal.
func TestHysteresisKeepsPendingLoaded(t *testing.T) {
	h := history{"x": {warm(at(nil, 0, 6, 4, 4, 4, 2, 2), 0)}}
	_, fs := Run(context.Background(), h, hysteresisRule(t, "        for: 2m"), t0, t0.Add(6*time.Minute), time.Minute, 1)
	// Pending from 1, held at 4 through 2, alerting at 3 (2m on), unloaded
	// by 2 at minute 5.
	if got, want := spans(fs), "3-5[]"; got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

// An alert whose state has a reason isn't loaded: Grafana's NoData with
// noDataState KeepLast keeps it alerting, but the next value is judged by
// the load number, so 4 ends it, where without the gap 4 would hold it.
func TestHysteresisNoDataReasonIsNotLoaded(t *testing.T) {
	n := math.NaN()
	extra := "        noDataState: KeepLast"
	h := history{"x": {warm(at(nil, 6, n, 4, 4, 2), 0)}}
	_, fs := Run(context.Background(), h, hysteresisRule(t, extra), t0, t0.Add(5*time.Minute), time.Minute, 1)
	if got, want := spans(fs), "0-2[]"; got != want {
		t.Errorf("with a gap: got %s want %s", got, want)
	}
	h = history{"x": {warm(at(nil, 6, 6, 4, 4, 2), 0)}}
	_, fs = Run(context.Background(), h, hysteresisRule(t, extra), t0, t0.Add(5*time.Minute), time.Minute, 1)
	if got, want := spans(fs), "0-4[]"; got != want {
		t.Errorf("without: got %s want %s", got, want)
	}
}

// Which states are loaded, as pkg/services/ngalert/schedule's reader says:
// Alerting and Pending with no reason, and nothing else.
func TestHysteresisLoadedStates(t *testing.T) {
	rs := hysteresisRule(t, "        for: 1m\n        keepFiringFor: 5m\n        noDataState: KeepLast\n        execErrState: KeepLast")[0].Rules
	s := newStates(rs[0], time.Minute)
	l := map[string]string{"pod": "a"}
	if s.loaded(l) {
		t.Error("an alert that isn't there is loaded")
	}
	step := func(min int, v float64, nodata, bad bool) {
		tm := t0.Add(time.Duration(min) * time.Minute)
		switch {
		case bad:
			s.errored(tm)
		case nodata:
			s.eval(tm, nil, nil)
		default:
			s.eval(tm, setOf(l, v), nil)
		}
	}
	for _, c := range []struct {
		what         string
		min          int
		v            float64
		nodata, bad  bool
		wantLoaded   bool
		wantState    gstate
		wantReasonIs string
	}{
		{"pending", 0, 1, false, false, true, pending, ""},
		{"alerting", 1, 1, false, false, true, alerting, ""},
		{"alerting through NoData, KeepLast", 2, 0, true, false, false, alerting, "NoData, KeepLast"},
		{"alerting again", 3, 1, false, false, true, alerting, ""},
		{"alerting through Error, KeepLast", 4, 0, false, true, false, alerting, "Error, KeepLast"},
		{"alerting again", 5, 1, false, false, true, alerting, ""},
		{"recovering", 6, 0, false, false, false, recovering, ""},
	} {
		step(c.min, c.v, c.nodata, c.bad)
		a := s.alerts[key(l)]
		if a == nil || a.state != c.wantState || a.reason != c.wantReasonIs {
			t.Fatalf("%s: alert %+v", c.what, a)
		}
		if got := s.loaded(l); got != c.wantLoaded {
			t.Errorf("%s: loaded %v, want %v", c.what, got, c.wantLoaded)
		}
	}
	// Normal, and in the NoData state, aren't loaded either.
	n := newStates(rs[0], time.Minute)
	n.noData, n.forDur = rules.StateNoData, 0
	n.eval(t0, nil, nil)
	if a := n.alerts[key(map[string]string{})]; a == nil || a.state != nodata || n.loaded(map[string]string{}) {
		t.Errorf("NoData: %+v", a)
	}
	n.eval(t0.Add(time.Minute), setOf(l, 0), nil)
	if n.loaded(l) {
		t.Error("a normal alert is loaded")
	}
}

// In values mode there are no states: the value is judged by the load
// number alone, as Grafana with nothing loaded.
func TestHysteresisValuesModeLoadNumberAlone(t *testing.T) {
	h := history{"x": {warm(at(nil, 0, 6, 6, 4, 4, 2), 0)}}
	r := hysteresisRule(t, "")[0].Rules[0]
	got, err := condition(context.Background(), h, r, t0, t0.Add(5*time.Minute), time.Minute, true, false)
	if err != nil {
		t.Fatal(err)
	}
	var mins []int
	for _, s := range got {
		for _, smp := range s.Samples {
			mins = append(mins, int(smp.T.Sub(t0)/time.Minute))
		}
	}
	if len(mins) != 2 || mins[0] != 1 || mins[1] != 2 {
		t.Errorf("values at minutes %v, want [1 2]", mins)
	}
}

// setOf is a condition's result of one value for the labels.
func setOf(l map[string]string, v float64) sse.Set {
	return sse.Set{{Labels: l, Key: key(l), V: v}}
}

// A spy answers any question with a steady 6 and keeps what was asked.
type spy struct{ asked []string }

func (s *spy) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s.asked = append(s.asked, expr)
	var out prom.Series
	for at := start; !at.After(end); at = at.Add(step) {
		out.Samples = append(out.Samples, prom.Sample{T: at, V: 6})
	}
	return []prom.Series{out}, nil
}

// A Grafana range query with an intervalFactor is asked of the history at
// its factored step: the reduce's subquery steps by two seconds, not one,
// and $__interval in the expression is that step too.
func TestReplayAsksAtTheFactoredStep(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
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
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: 'rate(x[$__interval])', intervalMs: 1000, intervalFactor: 2}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`))
	if err != nil || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	h := &spy{}
	Run(context.Background(), h, one(rs), t0, t0.Add(3*time.Minute), time.Minute, 1)
	var factored bool
	for _, e := range h.asked {
		if strings.Contains(e, "[10m1s:1s]") || strings.Contains(e, "x[1s]") {
			t.Errorf("asked at the step without its factor: %s", e)
		}
		factored = factored || strings.Contains(e, "rate(x[2s]))[10m1s999ms:2s]")
	}
	if !factored {
		t.Errorf("never asked at the factored step: %q", h.asked)
	}
}
