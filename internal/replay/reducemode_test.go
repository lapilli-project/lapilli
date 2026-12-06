package replay

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

func sameNum(a, b float64) bool { return a == b || (math.IsNaN(a) && math.IsNaN(b)) }

// Each reducer against pkg/expr/mathexp/reduce.go (Grafana v13.3.2), over no
// points, a NaN, an infinity and plain numbers, in each mode. NaN is the
// result of "no value" in the table where ok is false.
func TestReduceAgainstGrafana(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	type res struct {
		v  float64
		ok bool // false: no value
	}
	v := func(f float64) res { return res{f, true} }
	none := res{}
	for _, c := range []struct {
		name string
		in   []float64
		// by reducer: strict, dropNN, replaceNN (with 7)
		want map[string][3]res
	}{
		{"no points", nil, map[string][3]res{
			"count": {v(0), v(0), v(0)},
			"sum":   {v(0), v(0), v(0)},
			"mean":  {v(nan), none, v(7)}, // 0 over 0
			"min":   {v(nan), none, v(7)},
			"max":   {v(nan), none, v(7)},
			"last":  {v(nan), none, v(7)},
		}},
		{"a NaN among numbers", []float64{1, nan, 3}, map[string][3]res{
			"count": {v(3), v(2), v(3)},
			"sum":   {v(nan), v(4), v(11)},
			"mean":  {v(nan), v(2), v(11.0 / 3)},
			"min":   {v(nan), v(1), v(1)},
			"max":   {v(nan), v(3), v(7)},
			"last":  {v(3), v(3), v(3)},
		}},
		{"a NaN last", []float64{1, 2, nan}, map[string][3]res{
			"last":  {v(nan), v(2), v(7)},
			"count": {v(3), v(2), v(3)},
		}},
		{"only NaN", []float64{nan, nan}, map[string][3]res{
			"count": {v(2), v(0), v(2)},
			"sum":   {v(nan), v(0), v(14)},
			"mean":  {v(nan), none, v(7)},
			"min":   {v(nan), none, v(7)},
			"max":   {v(nan), none, v(7)},
			"last":  {v(nan), none, v(7)},
		}},
		{"an infinity", []float64{1, inf, 3}, map[string][3]res{
			"count": {v(3), v(2), v(3)},
			"sum":   {v(inf), v(4), v(11)},
			"mean":  {v(inf), v(2), v(11.0 / 3)},
			"min":   {v(1), v(1), v(1)},
			"max":   {v(inf), v(3), v(7)},
			"last":  {v(3), v(3), v(3)},
		}},
		{"opposite infinities", []float64{inf, -inf}, map[string][3]res{
			"sum":  {v(nan), v(0), v(14)}, // +Inf and -Inf sum to NaN, which replaceNN replaces
			"mean": {v(nan), none, v(7)},
			"last": {v(-inf), none, v(7)},
		}},
		{"plain numbers", []float64{4, -2, 9, 1}, map[string][3]res{
			"count": {v(4), v(4), v(4)},
			"sum":   {v(12), v(12), v(12)},
			"mean":  {v(3), v(3), v(3)},
			"min":   {v(-2), v(-2), v(-2)},
			"max":   {v(9), v(9), v(9)},
			"last":  {v(1), v(1), v(1)},
		}},
	} {
		for fn, want := range c.want {
			for i, mode := range []string{"", "dropNN", "replaceNN"} {
				got, ok := reduceMode(fn, mode, 7, c.in)
				w := want[i]
				if ok != w.ok || (ok && !sameNum(got, w.v)) {
					t.Errorf("%s of %v (%s) in mode %q: %v %v, want %v %v", fn, c.in, c.name, mode, got, ok, w.v, w.ok)
				}
			}
			// The default mode is reduce itself.
			if got := reduce(fn, c.in); !sameNum(got, want[0].v) {
				t.Errorf("reduce %s of %v: %v, want %v", fn, c.in, got, want[0].v)
			}
		}
	}
}

// A reduce of a LogQL range query's points applies its mode to the window's
// points, as Grafana does, and a series dropNN leaves no value for has none.
func TestLogReduceMode(t *testing.T) {
	t0 := time.Date(2026, 11, 11, 19, 0, 0, 0, time.UTC)
	// A point a second, NaN at every fourth second, and 19:02 all NaN.
	h := &points{v: func(t time.Time) (float64, bool) {
		if t.Minute() == 2 || t.Second()%4 == 0 {
			return math.NaN(), true
		}
		return float64(t.Second()), true
	}}
	a := rules.Ask{Expr: `sum(count_over_time({app="x"}[1m]))`, Window: 30 * time.Second, Res: time.Second, Logs: true}
	// At 19:01:00 less 10s: 19:00:20 to 19:00:50, 31 points, 8 of them NaN
	// (20, 24, ..., 48): 23 numbers; their sum is 1085 less 20+24+...+48.
	numbers := 0.0
	for s := 20; s <= 50; s++ {
		if s%4 != 0 {
			numbers += float64(s)
		}
	}
	for _, c := range []struct {
		fn, mode string
		want     string // at 19:01, then at 19:03 (19:02:20 to 19:02:50: all NaN)
	}{
		{"count", "", "31 31"},
		{"count", "dropNN", "23 0"},
		{"count", "replaceNN", "31 31"},
		{"sum", "", "NaN NaN"},
		{"sum", "dropNN", fmt.Sprintf("%g 0", numbers)},
		{"sum", "replaceNN", fmt.Sprintf("%g %g", numbers+8*7, 31*7.0)},
		{"max", "", "NaN NaN"},
		{"max", "dropNN", "50 none"},
		{"min", "dropNN", "21 none"},
		{"mean", "dropNN", fmt.Sprintf("%g none", numbers/23)},
		{"last", "dropNN", "50 none"},
		{"last", "", "50 NaN"},
		{"max", "replaceNN", "50 7"},
		// The 23 numbers sorted, the 12th is 35; with 8 sevens put in, 31
		// points, the 16th is 30 (eight 7s, then 21 22 23 25 26 27 29 30).
		{"median", "", "NaN NaN"},
		{"median", "dropNN", "35 none"},
		{"median", "replaceNN", "30 7"},
	} {
		a.Fn, a.Mode, a.Replace = c.fn, c.mode, 7
		got, err := logReduce(context.Background(), h, a, t0.Add(time.Minute), t0.Add(3*time.Minute), 2*time.Minute, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		vals := map[string]string{}
		for _, s := range got {
			for _, smp := range s.Samples {
				// A window with points, none of them numbers, in dropNN mode
				// has no value: a value of none, not a series left out.
				if sse.IsNone(smp.V) {
					vals[smp.T.Format("04")] = "none"
				} else {
					vals[smp.T.Format("04")] = fmt.Sprint(smp.V)
				}
			}
		}
		if vals["03"] == "" {
			vals["03"] = "left out"
		}
		if g := vals["01"] + " " + vals["03"]; g != c.want {
			t.Errorf("%s in mode %q: %q, want %q", c.fn, c.mode, g, c.want)
		}
	}
}

// The mode and its number are read with the rule, for both ways a reduce is
// worked out in Go.
func TestReduceModeRead(t *testing.T) {
	r := lokiReduceRule(t, 60, "", "sum", 1)
	if a := r.Graph.Asks["B"]; a.Mode != "" || a.Replace != 0 {
		t.Errorf("no settings: %+v", a)
	}
	doc := strings.Replace(lokiReduceDoc(60, "", "sum", 1), "reducer: sum}", "reducer: sum, settings: {mode: replaceNN, replaceWithValue: 7}}", 1)
	rs, err := rules.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	rules.Replaying{Kinds: map[string]string{"lk": rules.KindLoki}}.Apply(rs)
	if a := rs[0].Graph.Asks["B"]; a.Mode != "replaceNN" || a.Replace != 7 || !a.Logs {
		t.Errorf("replaceNN: %+v", a)
	}
}

// A reduce over math worked out over the points of its range applies its
// mode: one NaN in a window of four makes max NaN, which fires nothing;
// replaceNN puts 7 in its place, which fires while the NaN is in the window;
// dropNN leaves it out, and no NaN is left to fire.
func TestReduceModeOverMath(t *testing.T) {
	run := func(settings string) string {
		doc := `apiVersion: 1
groups:
  - name: g
    rules:
      - title: Gap
        condition: E
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: available, instant: false}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$A * 1'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: C, reducer: max` + settings + `}}
          - refId: E
            datasourceUid: __expr__
            model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0.5]}}]}
`
		rs, err := rules.Parse([]byte(doc))
		if err != nil || rs[0].Graph == nil || rs[0].Graph.Steps["D"].Reduce == nil {
			t.Fatalf("%+v %v", rs, err)
		}
		h := history{"available": {values(map[string]string{"job": "a"}, 0, math.NaN(), 0, 0, 0, 0, 0)}}
		_, fs := Run(context.Background(), h, one(rs), t0, t0.Add(6*time.Minute), time.Minute, 4)
		var out []string
		for _, f := range fs {
			out = append(out, fmt.Sprintf("%d-%d", int(f.Start.Sub(t0)/time.Minute), int(f.End.Sub(t0)/time.Minute)))
		}
		return strings.Join(out, " ")
	}
	if got := run(""); got != "" {
		t.Errorf("strict: %q, want none", got)
	}
	if got := run(", settings: {mode: dropNN}"); got != "" {
		t.Errorf("dropNN: %q, want none", got)
	}
	// The NaN at minute 1 is in the window of minutes 1 to 4: Grafana's
	// range, from 180s before to the evaluation, holds both its ends, four
	// points here, where the replay's steps held three.
	if got := run(", settings: {mode: replaceNN, replaceWithValue: 7}"); got != "1-5" {
		t.Errorf("replaceNN: %q, want 1-5", got)
	}
}

// Math that meets NaN is NaN in Grafana, which its condition takes as
// Alerting: 0 / 0 > 1 fires, where a comparison with NaN was 0.
func TestGrafanaMathNaNFires(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Ratio
        condition: M
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: top, instant: true}}
          - {refId: B, datasourceUid: gmp, model: {expr: bottom, instant: true}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B > 1'}}
`))
	if err != nil || rs[0].Graph == nil {
		t.Fatalf("%+v %v", rs, err)
	}
	lab := map[string]string{"pod": "a"}
	// Minute 0: 0 / 0, NaN; 1: 0 / 1, 0; 2: 5 / 1, 5 > 1; 3: 0 / 1, 4: the same.
	h := history{"top": {values(lab, 0, 0, 5, 0, 0)}, "bottom": {values(lab, 0, 1, 1, 1, 1)}}
	_, fs := Run(context.Background(), h, one(rs), t0, t0.Add(4*time.Minute), time.Minute, 4)
	var got []string
	for _, f := range fs {
		got = append(got, fmt.Sprintf("%d-%d", int(f.Start.Sub(t0)/time.Minute), int(f.End.Sub(t0)/time.Minute)))
	}
	if strings.Join(got, " ") != "0-1 2-3" {
		t.Errorf("firings %v, want 0-1 and 2-3", got)
	}
}

// A sum of finite numbers past the float range is an infinity, not NaN, and
// Grafana's mapper keeps it (MapOutput changes a NaN alone): a sum and a
// mean (the sum over the count) of two numbers that overflow are +Inf or
// -Inf in every mode, neither none in dropNN nor the number of replaceNN.
func TestReduceModeKeepsInfinityPastTheRange(t *testing.T) {
	big := math.MaxFloat64
	for _, c := range []struct {
		fn   string
		vs   []float64
		want float64
	}{
		{"sum", []float64{big, big}, math.Inf(1)},
		{"mean", []float64{big, big}, math.Inf(1)},
		{"sum", []float64{-big, -big}, math.Inf(-1)},
	} {
		for _, mode := range []string{"", "dropNN", "replaceNN"} {
			v, ok := reduceMode(c.fn, mode, 7, c.vs)
			if !ok || v != c.want {
				t.Errorf("%s of %v in mode %q: %v (%v), want %v", c.fn, c.vs, mode, v, ok, c.want)
			}
		}
	}
}
