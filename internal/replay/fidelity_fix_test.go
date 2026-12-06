package replay

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// Grafana passes a number through a reduce (ReduceCommand.Execute, case
// mathexp.Number), whatever its reducer: a reduce over math over a paired
// reduce is that math, at each evaluation, not a reduce across the
// evaluations before.
func TestReduceOverPairedReducePassesNumber(t *testing.T) {
	doc := pairedSpec{interval: "30s", cond: `{type: math, expression: '$R2 + 0'}`}.doc()
	doc = strings.Replace(doc, "          - {refId: C,", `          - {refId: N, datasourceUid: __expr__, model: {type: math, expression: '$D * 2'}}
          - {refId: R2, datasourceUid: __expr__, model: {type: reduce, expression: N, reducer: min}}
          - {refId: C,`, 1)
	r := together(t, doc)
	if w := r.Graph.Steps["R2"].Reduce.Window; w != 0 {
		t.Errorf("a reduce over a reduce has window %s, want 0", w)
	}
	h, _, _ := standIns(t, always)
	from := t0.Add(time.Hour)
	got := pairedValues(t, h, r, from, from.Add(5*time.Minute), 10*time.Second)
	seen := 0
	for at := from; !at.After(from.Add(5 * time.Minute)); at = at.Add(10 * time.Second) {
		v, ok := got[at]
		if !ok {
			continue
		}
		seen++
		if want := 2 * float64(len(sharedTimes(at, 10, 15, 0, 65, 0))); v != want {
			t.Errorf("at %s: R2 %v, want %v (D*2 passed through)", at.Format("15:04:05"), v, want)
		}
	}
	if seen != 11 {
		t.Errorf("%d evaluations, want 11", seen)
	}
}

// A reduce over math of an instant query is a number passed through, count
// included: not 1.
func TestCountOverInstantMathPassesValue(t *testing.T) {
	doc := `apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 30s
    rules:
      - uid: px
        title: Inst
        condition: C
        noDataState: NoData
        data:
          - {refId: B, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: prometheus, uid: prom}, expr: 'vector(5)', instant: true, intervalMs: 1000, maxDataPoints: 43200}}
          - {refId: N, datasourceUid: __expr__, model: {type: math, expression: '$B * 2'}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: N, reducer: count%s}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$R + 0'}}
`
	run := func(mode string) map[time.Time]float64 {
		rs, err := rules.Parse([]byte(fmt.Sprintf(doc, mode)))
		if err != nil {
			t.Fatal(err)
		}
		rules.Replaying{Kinds: map[string]string{"prom": "prometheus"}}.Apply(rs)
		if rs[0].Unsupported != "" {
			t.Fatal(rs[0].Unsupported)
		}
		v := func(time.Time) (float64, bool) { return 5, true }
		from := t0.Add(time.Hour)
		return pairedValues(t, &points{name: "prom", v: v}, rs[0], from, from.Add(time.Minute), 10*time.Second)
	}
	got := run("")
	if len(got) == 0 {
		t.Fatal("no values")
	}
	for at, v := range got {
		if v != 10 {
			t.Errorf("at %s: %v, want 10", at.Format("15:04:05"), v)
		}
	}
	// Its mode maps the number: replaceNN puts its number in place of NaN.
	for at, v := range run(", settings: {mode: replaceNN, replaceWithValue: 3}") {
		if v != 10 {
			t.Errorf("replaceNN at %s: %v, want 10", at.Format("15:04:05"), v)
		}
	}
}

func TestPassNumber(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(-1)
	for _, c := range []struct {
		mode string
		in   float64
		want float64
		ok   bool
	}{
		{"", 4, 4, true}, {"", nan, nan, true}, {"", inf, inf, true},
		{"replaceNN", nan, 7, true}, {"replaceNN", inf, 7, true}, {"replaceNN", 4, 4, true},
		{"dropNN", nan, 0, false}, {"dropNN", inf, 0, false}, {"dropNN", 4, 4, true},
	} {
		if v, ok := passNumber(c.mode, 7, c.in); ok != c.ok || ok && !sameNum(v, c.want) {
			t.Errorf("passNumber(%q, 7, %v) = %v, %v; want %v, %v", c.mode, c.in, v, ok, c.want, c.ok)
		}
	}
}

// The batches of a paired reduce are a span of points, not a count of
// evaluations: an interval longer than the step has fewer evaluations in one,
// so a range holds about reducePoints points beyond a window, and Plan counts
// the requests Run makes.
func TestPairedBatchesBySpanLongInterval(t *testing.T) {
	step := time.Minute
	spec := pairedSpec{lokiStep: "1s", promInterval: "1s", from: 600, interval: "10m", math: "$A * $B", reducer: "mean"}
	r := together(t, spec.doc())
	day := t0.Add(48 * time.Hour)
	bs := pairedBatches(pairedSourcesOf(r), [2]time.Time{day, day.Add(1439 * step)}, step, evalGrid(r, day, step, false))
	for _, b := range bs {
		if n := int(b.last.Sub(b.first) / time.Second); n >= reducePoints {
			t.Fatalf("a batch spans %d points at 1s, want under %d", n, reducePoints)
		}
	}
	// 144 evaluations a day, ten minutes apart, 17 to a batch (a span of
	// 10,000s is 16 and two thirds of them): 9 batches, where a count of
	// evaluations by the step (166 of them) held the whole day in one.
	if len(bs) != 9 {
		t.Errorf("%d batches, want 9", len(bs))
	}

	mu := &sync.Mutex{}
	var nProm, nLoki, mostProm, mostLoki int
	h := logsAt2(t, pieced{mu: mu, n: &nProm, most: &mostProm, label: "prom"}, pieced{mu: mu, n: &nLoki, most: &mostLoki, loki: true, label: "loki"})
	plan := Plan(h, one([]rules.Rule{r}), day, day.Add(24*time.Hour-step), step)
	ran, _ := Run(context.Background(), h, one([]rules.Rule{r}), day, day.Add(24*time.Hour-step), step, 1)
	if ran[0].Unsupported != "" {
		t.Fatal(ran[0].Unsupported)
	}
	if bound := reducePoints + 600 + 2; mostProm > bound || mostLoki > bound {
		t.Errorf("the most points a range holds: %d and %d, within %d", mostProm, mostLoki, bound)
	}
	if plan.Requests != nProm+nLoki || plan.By[""] != nProm || plan.By["grafana/loki"] != nLoki {
		t.Errorf("Plan counts %+v, Run sent %d and %d", plan, nProm, nLoki)
	}
}

// A reduce in dropNN mode leaves a series with only NaN no value, which
// Grafana takes as NoData for that series alone, beside the other series'
// states: with noDataState Alerting, that series fires and the other, a
// number, doesn't.
func TestDropNNSeriesIsNoDataForItAlone(t *testing.T) {
	run := func(noData string, onSteps bool) string {
		doc := `apiVersion: 1
groups:
  - name: g
    rules:
      - title: Gap
        condition: E
        noDataState: ` + noData + `
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: available, instant: false}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$A * 1'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: C, reducer: max, settings: {mode: dropNN}}}
          - refId: E
            datasourceUid: __expr__
            model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0.5]}}]}
`
		rs, err := rules.Parse([]byte(doc))
		if err != nil || rs[0].Graph == nil || rs[0].Unsupported != "" {
			t.Fatalf("%+v %v", rs, err)
		}
		if onSteps {
			rules.Replaying{NoGrafanaPoints: true}.Apply(rs)
		}
		n := math.NaN()
		h := history{"available": {
			values(map[string]string{"job": "a"}, 0, 0, 0, 0, 0, 0, 0, 0),
			values(map[string]string{"job": "b"}, 0, 0, n, n, n, n, 0, 0),
		}}
		_, fs := Run(context.Background(), h, one(rs), t0, t0.Add(7*time.Minute), time.Minute, 4)
		var out []string
		for _, f := range fs {
			out = append(out, fmt.Sprintf("%s:%d-%d", f.Labels["job"], int(f.Start.Sub(t0)/time.Minute), int(f.End.Sub(t0)/time.Minute)))
		}
		return strings.Join(out, " ")
	}
	// b is NaN at minutes 2 to 5. On the replay's steps its window of 3
	// minutes (the start out) holds nothing but NaN at 4 and 5; on Grafana's
	// points, which have both ends in, a window that ends at 4 holds minute
	// 1's number, and only the one at 5 holds NaN alone. Then it has no
	// value, and with Alerting b fires and a, a number, doesn't.
	for _, c := range []struct {
		name    string
		onSteps bool
		want    string
	}{{"points", false, "b:5-6"}, {"steps", true, "b:4-6"}} {
		if got := run("Alerting", c.onSteps); got != c.want {
			t.Errorf("noDataState Alerting, on %s: %q, want %s", c.name, got, c.want)
		}
		if got := run("OK", c.onSteps); got != "" {
			t.Errorf("noDataState OK, on %s: %q, want none", c.name, got)
		}
	}
}

// One evaluation can have results and series with no value together, as
// Grafana's can: each of the second is a NoData result of its own, moved by
// noDataState alone, and the results' alerts go on as they are. With no
// result at all, an evaluation is NoData as a whole, as before.
func TestStatesResultsBesideNoValue(t *testing.T) {
	rs := grafanaRule(t, "        noDataState: Alerting")
	st := newStates(rs[0].Rules[0], time.Minute)
	a, b := map[string]string{"pod": "a"}, map[string]string{"pod": "b"}
	now := st.evalSeries(t0, setOf(a, 0), nil, []map[string]string{b})
	if len(now) != 1 || now[0].labels["pod"] != "b" {
		t.Fatalf("firing %v, want b alone", now)
	}
	// Next, a is Alerting and b a number again: b is Normal.
	now = st.evalSeries(t0.Add(time.Minute), append(setOf(a, 1), setOf(b, 0)...), nil, nil)
	if len(now) != 1 || now[0].labels["pod"] != "a" {
		t.Fatalf("firing %v, want a alone", now)
	}
	// Nothing at all: NoData for the evaluation, each alert the rule has.
	if now = st.evalSeries(t0.Add(2*time.Minute), nil, nil, nil); len(now) != 2 {
		t.Errorf("firing %v, want both alerts", now)
	}
}
