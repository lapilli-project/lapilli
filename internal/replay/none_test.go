package replay

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// A value of none (docs/design/states.md, section 9): Grafana's nil
// *float64, which its math keeps apart from NaN. Values and counts only.

// jobSpans writes firings as job:start-end in minutes from t0.
func jobSpans(fs []firing.Firing) string {
	var out []string
	for _, f := range fs {
		end := "on"
		if !f.End.IsZero() {
			end = fmt.Sprint(int(f.End.Sub(t0) / time.Minute))
		}
		out = append(out, fmt.Sprintf("%s:%d-%s", f.Labels["job"], int(f.Start.Sub(t0)/time.Minute), end))
	}
	return strings.Join(out, " ")
}

// errorRate is the rule of the design: an error rate ($A / $B, errors over
// requests) reduced in dropNN mode over a window of 3 minutes, the rate over
// 0.05 as math, and noDataState as given. Job "a" has requests throughout
// and a rate of 1%. Job "b" has no requests at minutes 2 to 5, where its rate
// is 0 / 0, NaN, and a rate of 0 elsewhere.
func errorRate(t *testing.T, noData string, onSteps bool) ([]Version, history) {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Errors
        condition: C
        noDataState: ` + noData + `
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: errors, instant: false}}
          - {refId: B, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: requests, instant: false}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: max, settings: {mode: dropNN}}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$R > 0.05'}}
`))
	if err != nil || len(rs) != 1 || rs[0].Graph == nil || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	if onSteps {
		rules.Replaying{NoGrafanaPoints: true}.Apply(rs)
	}
	a, b := map[string]string{"job": "a"}, map[string]string{"job": "b"}
	return one(rs), history{
		"errors":   {values(a, 1, 1, 1, 1, 1, 1, 1, 1), values(b, 0, 0, 0, 0, 0, 0, 0, 0)},
		"requests": {values(a, 100, 100, 100, 100, 100, 100, 100, 100), values(b, 10, 10, 0, 0, 0, 0, 10, 10)},
	}
}

// The rule of the design: the rate of a job that had no requests reduces,
// in dropNN mode, to no value; `$R > 0.05` over it has none too, and a
// result with no value is NoData for that series alone. With noDataState
// Alerting that job fires, and the other, whose rate is a number under
// 0.05, doesn't. Before, the series was lost in the math, and the evaluation
// gave a only: nothing fired.
func TestErrorRateOfNoRequestsFiresByNoValue(t *testing.T) {
	for _, c := range []struct {
		name    string
		onSteps bool
		want    string
	}{
		// On Grafana's points both ends of the window are in: the window
		// that ends at minute 5 is the first all of NaN (minutes 2 to 5), and
		// at 6 it holds a rate again. On the replay's steps the start is out,
		// and the window ending at 4 (minutes 2 to 4) is NaN alone.
		{"points", false, "b:5-6"},
		{"steps", true, "b:4-6"},
	} {
		h, hist := errorRate(t, "Alerting", c.onSteps)
		_, fs := Run(context.Background(), hist, h, t0, t0.Add(7*time.Minute), time.Minute, 4)
		if got := jobSpans(fs); got != c.want {
			t.Errorf("%s, noDataState Alerting: %q, want %s", c.name, got, c.want)
		}
		// The same rule, with a number in place of NaN or an OK for no data.
		h, hist = errorRate(t, "OK", c.onSteps)
		if _, fs := Run(context.Background(), hist, h, t0, t0.Add(7*time.Minute), time.Minute, 4); len(fs) != 0 {
			t.Errorf("%s, noDataState OK: %v, want none", c.name, jobSpans(fs))
		}
	}
}

// What the rule's values are, a near miss's input: a series with no value
// has none to write, as NaN has none, and an evaluation where it has none is
// not a point of its series. The error rate over 100 for a job with
// requests only part of the time (a rate of 10% at minutes 0, 1, 6 and 7,
// and 0 / 0 between, a window of 3 minutes holding a number until minute 4
// and nothing but NaN at 5, on Grafana's points) gives its value at each
// evaluation but 5; and `is_null($R)` over the same, which has a value of 1 for none, gives
// it at the evaluations where the series has none and nowhere else, where a
// series carried as lost in the math would give nothing.
func TestErrorRateValuesLeaveOutNone(t *testing.T) {
	at := func(cond string) map[string][]string {
		t.Helper()
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Errors
        condition: C
        noDataState: Alerting
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: errors, instant: false}}
          - {refId: B, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: requests, instant: false}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: max, settings: {mode: dropNN}}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '` + cond + `'}}
`))
		if err != nil || len(rs) != 1 || rs[0].Graph == nil || rs[0].Unsupported != "" {
			t.Fatalf("%+v %v", rs, err)
		}
		b := map[string]string{"job": "b"}
		hist := history{
			"errors":   {values(b, 1, 1, 0, 0, 0, 0, 1, 1)},
			"requests": {values(b, 10, 10, 0, 0, 0, 0, 10, 10)},
		}
		series, err := condition(context.Background(), hist, rs[0], t0, t0.Add(7*time.Minute), time.Minute, true, false)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for _, s := range series {
			for _, x := range s.Samples {
				if math.IsNaN(x.V) {
					t.Errorf("%s, %v at %s: %v, written as a value", cond, s.Labels, x.T.Format("15:04"), x.V)
				}
				got[s.Labels["job"]] = append(got[s.Labels["job"]], fmt.Sprintf("%d=%g", int(x.T.Sub(t0)/time.Minute), x.V))
			}
		}
		return got
	}
	// A number over 3 minutes of 10%s: the window holds one until minute 4
	// (the evaluation at 5 holds the NaN of minutes 2 to 5), and it is 10
	// again from 6.
	if got := strings.Join(at("$R * 100")["b"], " "); got != "0=10 1=10 2=10 3=10 4=10 6=10 7=10" {
		t.Errorf("the rate's value: %s, want it at every evaluation but 5, where it has none", got)
	}
	if got := strings.Join(at("is_null($R)")["b"], " "); got != "5=1" {
		t.Errorf("is_null: %s, want 5=1 alone", got)
	}
}

// A paired reduce in dropNN mode (Prometheus and Loki points together) is
// worked out as any mode is: where every point of its window is NaN it has no
// value, and the rule's alert for it is NoData (here Alerting). The Loki
// stand-in is 0, and NaN from minute 3 to minute 6; the Prometheus one is 1.
// The windows are those of sharedTimes; the rule fires at the evaluations
// whose shared points are all in the NaN stretch.
func TestPairedDropNNIsReplayed(t *testing.T) {
	doc := strings.Replace(pairedSpec{interval: "10s", reducer: "max, settings: {mode: dropNN}",
		cond: `{type: math, expression: '$D > 0.5'}`}.doc(), "noDataState: NoData", "noDataState: Alerting", 1)
	r := together(t, doc)
	if r.Unsupported != "" {
		t.Fatal(r.Unsupported)
	}
	from := t0.Add(time.Hour)
	s0, s1 := from.Add(3*time.Minute), from.Add(6*time.Minute)
	nan := func(x time.Time) (float64, bool) {
		if !x.Before(s0) && x.Before(s1) {
			return math.NaN(), true
		}
		return 0, true
	}
	h := logsAt2(t, &points{name: "prom", v: always}, &points{name: "loki", v: nan})
	to := from.Add(10 * time.Minute)
	ran, fs := Run(context.Background(), h, one([]rules.Rule{r}), from, to, 10*time.Second, 1)
	if ran[0].Unsupported != "" {
		t.Fatal(ran[0].Unsupported)
	}
	// The first evaluation whose points are all NaN, and the first after that
	// with one that isn't.
	var first, end time.Time
	for at := from; !at.After(to); at = at.Add(10 * time.Second) {
		ts := sharedTimes(at, 10, 15, 0, 65, 0)
		all := len(ts) > 0
		for _, s := range ts {
			if x := time.Unix(s, 0).UTC(); x.Before(s0) || !x.Before(s1) {
				all = false
			}
		}
		switch {
		case all && first.IsZero():
			first = at
		case !all && !first.IsZero() && end.IsZero():
			end = at
		}
	}
	if first.IsZero() || end.IsZero() {
		t.Fatal("the stretch holds no evaluation of NaN alone")
	}
	if len(fs) != 1 || !fs[0].Start.Equal(first) || !fs[0].End.Equal(end) {
		t.Errorf("firings %+v, want one from %s to %s", fs, first.Format("15:04:05"), end.Format("15:04:05"))
	}
	// With noDataState OK nothing fires: a number of 0 doesn't either.
	ok := together(t, strings.Replace(pairedSpec{interval: "10s", reducer: "max, settings: {mode: dropNN}",
		cond: `{type: math, expression: '$D > 0.5'}`}.doc(), "noDataState: NoData", "noDataState: OK", 1))
	if _, fs := Run(context.Background(), h, one([]rules.Rule{ok}), from, to, 10*time.Second, 1); len(fs) != 0 {
		t.Errorf("noDataState OK: %v", fs)
	}
}

// is_null is 1 for a value of none and 0 for NaN (perNullableFloat): a
// strict reduce of NaN is NaN and never fires `is_null($R)`; one in dropNN
// mode over the same NaN has no value, and does.
func TestIsNullOfNaNAndOfNone(t *testing.T) {
	run := func(mode string) []firing.Firing {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Null
        condition: C
        noDataState: OK
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 120, to: 0}, model: {expr: x, instant: false}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A * 1'}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: max` + mode + `}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: 'is_null($R)'}}
`))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%+v %v", rs, err)
		}
		n := math.NaN()
		hist := history{"x": {values(map[string]string{"job": "a"}, 1, 1, n, n, n, n, 1, 1)}}
		_, fs := Run(context.Background(), hist, one(rs), t0, t0.Add(7*time.Minute), time.Minute, 4)
		return fs
	}
	if fs := run(""); len(fs) != 0 {
		t.Errorf("strict: max of NaN is NaN, is_null of it is 0: %s", jobSpans(fs))
	}
	// The window of 2 minutes, both ends in, holds NaN alone at minute 4 and 5.
	if got := jobSpans(run(", settings: {mode: dropNN}")); got != "a:4-6" {
		t.Errorf("dropNN: %q, want a:4-6", got)
	}
}

// A threshold, and its unloadEvaluator, give none for none: the alert of a
// series with no value is NoData, which the evaluator doesn't move (NaN
// fails it, so passes inverted, which holds the alert: none must not be
// taken for that).
func TestHysteresisOfNone(t *testing.T) {
	run := func(noData string) string {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: H
        condition: T
        noDataState: ` + noData + `
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 60, to: 0}, model: {expr: x, instant: false}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A * 1'}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: max, settings: {mode: dropNN}}}
          - {refId: T, datasourceUid: __expr__, model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [5]}, unloadEvaluator: {type: lt, params: [3]}}]}}
`))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%+v %v", rs, err)
		}
		n := math.NaN()
		// The window is a minute with both ends in. 6 loads at minute 1, and
		// holds at 2 and 3 (a NaN beside a 6 is dropped). At 4 the window holds
		// NaN alone: no value. At 5 it holds 4, between the numbers.
		hist := history{"x": {warm(values(map[string]string{"job": "a"}, 0, 6, 6, n, n, 4, 2, 2), 0)}}
		_, fs := Run(context.Background(), hist, one(rs), t0, t0.Add(8*time.Minute), time.Minute, 4)
		return jobSpans(fs)
	}
	// With OK for no data the alert ends at 4, as it would for any NoData; had
	// none been taken for NaN, the inverted unload evaluator would have held it.
	if got := run("OK"); got != "a:1-4" {
		t.Errorf("noDataState OK: %q, want a:1-4", got)
	}
	// With Alerting it is a firing of the no data at 4, and at 5 that alert
	// (with a reason) isn't loaded: 4 is not over the load number.
	if got := run("Alerting"); got != "a:1-5" {
		t.Errorf("noDataState Alerting: %q, want a:1-5", got)
	}
}

func TestReduceOfNone(t *testing.T) {
	n, none := math.NaN(), sse.None
	same := func(got, want float64) bool {
		return sse.IsNone(got) == sse.IsNone(want) && (got == want || math.IsNaN(got) && math.IsNaN(want))
	}
	for _, c := range []struct {
		fn   string
		vs   []float64
		want float64
	}{
		// Strict: sum, mean, min, max give NaN for a series with a nil point,
		// count counts it, last is the last point and none when it is.
		{"sum", []float64{1, none}, n}, {"mean", []float64{1, none}, n}, {"min", []float64{none, 1}, n},
		{"max", []float64{1, none, 2}, n}, {"count", []float64{1, none}, 2},
		{"last", []float64{1, none}, none}, {"last", []float64{none, 1}, 1}, {"last", []float64{1, n}, n},
		{"sum", []float64{1, 2}, 3}, {"max", []float64{}, n}, {"last", []float64{}, n},
	} {
		if got := reduce(c.fn, c.vs); !same(got, c.want) {
			t.Errorf("reduce(%s, %v): %s, want %v", c.fn, c.vs, kindOf(got), c.want)
		}
	}
	// dropNN drops none with NaN and infinities; what is left of nothing is
	// no value (ok false), and reduced makes it none.
	if v, ok := reduceMode("max", "dropNN", 0, []float64{none, n, math.Inf(1)}); ok {
		t.Errorf("dropNN of nothing: %v", v)
	}
	if v := reduced("max", "dropNN", 0, []float64{none, n}); !sse.IsNone(v) {
		t.Errorf("reduced dropNN of nothing: %s", kindOf(v))
	}
	if v, ok := reduceMode("max", "dropNN", 0, []float64{none, 4, n}); !ok || v != 4 {
		t.Errorf("dropNN: %v %v", v, ok)
	}
	// replaceNN puts its number in place of none; strict last of none is none.
	if v, ok := reduceMode("max", "replaceNN", 7, []float64{none, 4}); !ok || v != 7 {
		t.Errorf("replaceNN: %v %v", v, ok)
	}
	if v := reduced("last", "", 0, []float64{4, none}); !sse.IsNone(v) {
		t.Errorf("strict last of none: %s", kindOf(v))
	}
	// A number passed through a reduce: strict passes none as none, dropNN
	// leaves it out (gone, not NoData), replaceNN puts its number.
	if v, ok := passNumber("", 7, none); !ok || !sse.IsNone(v) {
		t.Errorf("strict: %v %v", v, ok)
	}
	if _, ok := passNumber("dropNN", 7, none); ok {
		t.Error("dropNN passed none")
	}
	if v, ok := passNumber("replaceNN", 7, none); !ok || v != 7 {
		t.Errorf("replaceNN: %v %v", v, ok)
	}
	// No NaN a reducer makes is none: whatever the machine put in it.
	for _, fn := range []string{"sum", "mean", "min", "max"} {
		if v := reduce(fn, []float64{none, 1}); sse.IsNone(v) {
			t.Errorf("%s of a series with a point of none is NaN, not none", fn)
		}
	}
	if v := reduce("mean", nil); sse.IsNone(v) || !math.IsNaN(v) {
		t.Errorf("mean of nothing: %s", kindOf(v))
	}
}

func kindOf(v float64) string {
	switch {
	case sse.IsNone(v):
		return "none"
	case math.IsNaN(v):
		return "NaN"
	}
	return fmt.Sprint(v)
}

// A reduce of one kind's range query in dropNN mode is worked out on
// Grafana's points: its max is that of the points that are numbers, both
// ends in, and where every point of the window is NaN it has no value, which
// has no value to write (the condition's value is left out), for a
// Prometheus query and a Loki's, through math and straight over the query
// when its utcOffsetSec moves the grid.
func TestOneKindDropNNOnPoints(t *testing.T) {
	from := t0.Add(time.Hour)
	s0, s1 := from.Add(2*time.Minute), from.Add(3*time.Minute+30*time.Second)
	v := func(x time.Time) (float64, bool) {
		if !x.Before(s0) && x.Before(s1) {
			return math.NaN(), true
		}
		return holes(x)
	}
	// The brute force: the max of the window's points that are numbers, twice
	// (the rule's math is $A * 2; a third of the seconds have no point at
	// all), NaN of none.
	brute := func(T time.Time) float64 {
		mx := math.NaN()
		for s := T.Unix() - 60; s <= T.Unix(); s++ {
			if x, ok := v(time.Unix(s, 0).UTC()); ok && !math.IsNaN(x) && (math.IsNaN(mx) || 2*x > mx) {
				mx = 2 * x
			}
		}
		return mx
	}
	for _, loki := range []bool{false, true} {
		spec := oneSpec{loki: loki, interval: "10s", reducer: "max", mode: "dropNN"}
		if loki {
			spec.step = "1s"
		}
		r := spec.rule(t, rules.Replaying{})
		if rd := r.Graph.Steps["D"].Reduce; rd == nil || len(rd.Paired) != 1 || !rd.OneKind || rd.Mode != "dropNN" {
			t.Fatalf("loki=%v: reduce %+v", loki, rd)
		}
		h, _ := spec.history(t, v)
		got := pairedValues(t, h, r, from, from.Add(6*time.Minute), 10*time.Second)
		none, numbers := 0, 0
		for at := from; !at.After(from.Add(6 * time.Minute)); at = at.Add(10 * time.Second) {
			want := brute(at)
			x, has := got[at]
			switch {
			case math.IsNaN(want):
				none++
				if has {
					t.Errorf("loki=%v at %s: %v, want no value", loki, at.Format("15:04:05"), x)
				}
			default:
				numbers++
				if !has || x != want+1 {
					t.Errorf("loki=%v at %s: %v (%v), want %v", loki, at.Format("15:04:05"), x, has, want+1)
				}
			}
		}
		// The stretch of 90s holds windows of NaN alone (60s and both ends in:
		// at least 3 evaluations), and the others have numbers.
		if none < 3 || numbers < 20 {
			t.Errorf("loki=%v: %d evaluations with no value and %d with numbers", loki, none, numbers)
		}
	}
	// Straight over the query, on a grid its offset moves.
	spec := oneSpec{direct: true, interval: "10s", step: "7s", offset: 3600, reducer: "max", mode: "dropNN"}
	r := spec.rule(t, rules.Replaying{})
	if rd := r.Graph.Steps["D"].Reduce; rd == nil || len(rd.Paired) != 1 || rd.Folded == nil {
		t.Fatalf("direct: reduce %+v", rd)
	}
	h, _ := spec.history(t, func(time.Time) (float64, bool) { return math.NaN(), true })
	if got := pairedValues(t, h, r, from, from.Add(2*time.Minute), 10*time.Second); len(got) != 0 {
		t.Errorf("direct, all NaN: %v, want no value at any evaluation", got)
	}
	h, _ = spec.history(t, func(time.Time) (float64, bool) { return 4, true })
	if got := pairedValues(t, h, r, from, from.Add(2*time.Minute), 10*time.Second); len(got) != 13 {
		t.Errorf("direct, numbers: %d values, want 13", len(got))
	}
}
