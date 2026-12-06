package replay

import (
	"context"
	"math"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// Grafana's Median (pkg/expr/mathexp/reduce.go, v13.3.2) in each mode: NaN of
// no points and of any NaN (none is one), otherwise the points sorted and
// the middle one, or (a + b) / 2 of the two in the middle; infinities are
// numbers, and the middle of -Inf and +Inf is NaN. dropNN leaves out nil,
// NaN and infinities, and a NaN result is no value; replaceNN puts its number
// (7) in place of them and of a NaN result.
func TestMedianAgainstGrafana(t *testing.T) {
	nan, inf, none := math.NaN(), math.Inf(1), sse.None
	type res struct {
		v  float64
		ok bool // false: no value
	}
	v := func(f float64) res { return res{f, true} }
	gone := res{}
	for _, c := range []struct {
		name   string
		in     []float64
		strict res
		drop   res
		repl   res
	}{
		{"no points", nil, v(nan), gone, v(7)},
		{"one point", []float64{4}, v(4), v(4), v(4)},
		{"an odd count, unsorted", []float64{3, 1, 2}, v(2), v(2), v(2)},
		{"an even count", []float64{4, 1, 3, 2}, v(2.5), v(2.5), v(2.5)},
		{"a NaN", []float64{1, nan, 3}, v(nan), v(2), v(3)},
		{"a NaN last of an even count", []float64{1, 2, 3, nan}, v(nan), v(2), v(2.5)},
		{"a none", []float64{1, none, 3}, v(nan), v(2), v(3)},
		{"only NaN", []float64{nan, nan}, v(nan), gone, v(7)},
		{"only none", []float64{none}, v(nan), gone, v(7)},
		{"+Inf above the middle", []float64{1, inf, 3}, v(3), v(2), v(3)},
		{"-Inf below the middle", []float64{-inf, 1, 3}, v(1), v(2), v(3)},
		{"+Inf in the middle", []float64{-inf, inf, inf}, v(inf), gone, v(7)},
		{"-Inf in the middle", []float64{-inf, -inf, inf}, v(-inf), gone, v(7)},
		{"+Inf in the middle of an even count", []float64{1, inf, inf, 5}, v(inf), v(3), v(6)},
		{"-Inf in the middle of an even count", []float64{-inf, -inf, 1, 5}, v(-inf), v(3), v(6)},
		{"-Inf and +Inf in the middle", []float64{-inf, inf}, v(nan), gone, v(7)},
		{"-Inf and +Inf beside numbers", []float64{1, -inf, inf, 5}, v(3), v(3), v(6)},
	} {
		for i, w := range []res{c.strict, c.drop, c.repl} {
			mode := []string{"", "dropNN", "replaceNN"}[i]
			got, ok := reduceMode("median", mode, 7, c.in)
			if ok != w.ok || ok && !sameNum(got, w.v) {
				t.Errorf("median of %v (%s) in mode %q: %v %v, want %v %v", c.in, c.name, mode, got, ok, w.v, w.ok)
			}
			// reduced says none where there is no value, and the NaN of a
			// strict result is a plain one, never none.
			r := reduced("median", mode, 7, c.in)
			if sse.IsNone(r) != !w.ok || w.ok && !sameNum(r, w.v) {
				t.Errorf("reduced median of %v (%s) in mode %q: %v, want %v (value %v)", c.in, c.name, mode, r, w, w.ok)
			}
			if w.ok && math.IsNaN(r) && sse.IsNone(r) {
				t.Errorf("median of %v (%s) in mode %q: a NaN that is none", c.in, c.name, mode)
			}
		}
		if got := reduce("median", c.in); !sameNum(got, c.strict.v) || sse.IsNone(got) {
			t.Errorf("reduce median of %v (%s): %v, want %v", c.in, c.name, got, c.strict.v)
		}
	}
	// The points are not reordered in place: the series is read again.
	in := []float64{3, 1, 2}
	reduce("median", in)
	if in[0] != 3 || in[1] != 1 || in[2] != 2 {
		t.Errorf("the input was sorted: %v", in)
	}
}

// A median straight over a range query is replayed in its mode, from the
// answer of the PromQL it is asked as: a dropNN one whose window is all NaN
// answers NaN, which is no value (NoData for that series alone, which
// noDataState Alerting fires); a replaceNN one's NaN answer is its number; a
// strict one's NaN fires nothing.
func TestDirectMedianReadsItsAnswer(t *testing.T) {
	n := math.NaN()
	a, b := map[string]string{"job": "a"}, map[string]string{"job": "b"}
	answer := map[string]prom.Series{"a": values(a, 1, 1, 1, 1, 1, 1, 1, 1), "b": values(b, 1, 1, 1, 1, 1, n, 1, 1)}
	r := directRule(t, "median", ", settings: {mode: dropNN}", "Alerting")
	if q, _ := r.Graph.Expr("R", r.AskStep("R")); q == "" || r.Graph.Asks["R"].Fn != "quantile_over_time" {
		t.Fatalf("asked %q, %+v", q, r.Graph.Asks["R"])
	}
	if got, _ := runDirect(t, r, answer); got != "b:5-6" {
		t.Errorf("dropNN, noDataState Alerting: %q, want b:5-6", got)
	}
	r = directRule(t, "median", ", settings: {mode: dropNN}", "OK")
	if got, _ := runDirect(t, r, answer); got != "" {
		t.Errorf("dropNN, noDataState OK: %q, want none", got)
	}
	r = directRule(t, "median", ", settings: {mode: replaceNN, replaceWithValue: 9}", "OK")
	if got, _ := runDirect(t, r, answer); got != "b:5-6" {
		t.Errorf("replaceNN 9: %q, want b:5-6", got)
	}
	r = directRule(t, "median", "", "OK")
	if got, _ := runDirect(t, r, answer); got != "" {
		t.Errorf("strict: %q, want none", got)
	}
}

// A median over math is worked out on Grafana's points of the window: the
// middle of 0, 10, 10, 0 is 5, which does not pass 5, where the max does;
// a NaN among them makes it NaN, which fires nothing.
func TestMedianOverMath(t *testing.T) {
	run := func(reducer string, vals ...float64) string {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Mid
        condition: E
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: available, instant: false}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$A * 1'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: C, reducer: ` + reducer + `}}
          - refId: E
            datasourceUid: __expr__
            model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [5]}}]}
`))
		if err != nil || rs[0].Graph == nil || rs[0].Graph.Steps["D"].Reduce == nil {
			t.Fatalf("%+v %v", rs, err)
		}
		h := history{"available": {values(map[string]string{"job": "a"}, vals...)}}
		_, fs := Run(context.Background(), h, one(rs), t0, t0.Add(8*time.Minute), time.Minute, 4)
		return jobSpans(fs)
	}
	// Four points to a window (Grafana's range holds both ends), the
	// minutes t-3 to t, over 0 0 0 10 10 10 0 0 0: the median is over 5
	// where three of the four are 10 (minutes 5 and 6; two of them is
	// (0 + 10) / 2, which doesn't pass), and the max from minute 3 on. With
	// a NaN at minute 2, the windows of minutes 2 to 5 are NaN and fire
	// nothing, so the median fires at minute 6 alone.
	v := []float64{0, 0, 0, 10, 10, 10, 0, 0, 0}
	if got := run("median", v...); got != "a:5-7" {
		t.Errorf("median: %q, want a:5-7", got)
	}
	if got := run("max", v...); got != "a:3-on" {
		t.Errorf("max: %q, want a:3-on", got)
	}
	if got := run("median", 0, 0, math.NaN(), 10, 10, 10, 0, 0, 0); got != "a:6-7" {
		t.Errorf("median with a NaN: %q, want a:6-7", got)
	}
}
