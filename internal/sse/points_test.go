package sse

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"testing"
	"unsafe"
)

var nan = math.NaN()

// same compares floats as the tests mean them: NaN is NaN.
func same(a, b float64) bool { return a == b || (math.IsNaN(a) && math.IsNaN(b)) }

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !same(a[i], b[i]) {
			return false
		}
	}
	return true
}

// ser is a series of the given labels, its times in seconds and its values.
func ser(l map[string]string, secs []int64, vals []float64) Item {
	ms := make([]int64, len(secs))
	for i, s := range secs {
		ms[i] = s * 1000
	}
	return Item{Labels: l, Pts: &Samples{T: ms, V: vals}}
}

// grid is the seconds from..to by step, and a value for each: its index.
func grid(from, to, step int64) ([]int64, []float64) {
	var ts []int64
	var vs []float64
	for t := from; t <= to; t += step {
		ts = append(ts, t)
		vs = append(vs, float64(len(vs)))
	}
	return ts, vs
}

func evalSets(t *testing.T, expr string, run *Run, refs map[string]Set) (Set, error) {
	t.Helper()
	e, err := ParseMath(expr)
	if err != nil {
		t.Fatal(err)
	}
	return EvalIn(e, func(r string) (Set, bool) { s, ok := refs[r]; return s, ok }, run)
}

// binaryOp's answers (pkg/expr/mathexp/exp.go, v13.3.2): "||" is 1 when its
// left is not 0 and "&&" is 0 when its left is 0, before NaN is looked at;
// then NaN on either side is NaN, comparisons included.
func TestApplyNaN(t *testing.T) {
	for _, c := range []struct {
		op      string
		x, y    float64
		want    float64
		comment string
	}{
		{"||", nan, 0, 1, "NaN is not 0: the left decides"},
		{"||", nan, nan, 1, "both"},
		{"||", nan, 1, 1, ""},
		{"||", 0, nan, nan, "a left of 0 is no short circuit"},
		{"||", 1, nan, 1, "a left that isn't 0 is"},
		{"||", 2, nan, 1, ""},
		{"&&", nan, 1, nan, "NaN is not 0: no short circuit"},
		{"&&", nan, 0, nan, ""},
		{"&&", nan, nan, nan, "both"},
		{"&&", 0, nan, 0, "a left of 0 is 0"},
		{"&&", 1, nan, nan, ""},
		{"&&", 0, 1, 0, "plain"},
		{"&&", 1, 1, 1, "plain"},
		{"||", 0, 0, 0, "plain"},
	} {
		if got := apply(c.op, c.x, c.y); !same(got, c.want) {
			t.Errorf("%v %s %v = %v, want %v (%s)", c.x, c.op, c.y, got, c.want, c.comment)
		}
	}
	// Every other operator: NaN on the left, the right and both is NaN.
	for _, op := range []string{"+", "-", "*", "/", "%", ">", ">=", "<", "<=", "==", "!="} {
		for _, in := range [][2]float64{{nan, 1}, {1, nan}, {nan, nan}, {nan, 0}, {0, nan}, {nan, math.Inf(1)}} {
			if got := apply(op, in[0], in[1]); !math.IsNaN(got) {
				t.Errorf("%v %s %v = %v, want NaN", in[0], op, in[1], got)
			}
		}
	}
	// And without NaN, as before.
	for op, want := range map[string]float64{"+": 5, "-": 1, "*": 6, "/": 1.5, "%": 1, ">": 1, ">=": 1, "<": 0, "<=": 0, "==": 0, "!=": 1} {
		if got := apply(op, 3, 2); got != want {
			t.Errorf("3 %s 2 = %v, want %v", op, got, want)
		}
	}
}

func TestUnaryNaN(t *testing.T) {
	for _, c := range []struct {
		op      string
		x, want float64
	}{
		{"-", nan, nan}, {"!", nan, nan}, {"-", 2, -2}, {"!", 0, 1}, {"!", 2, 0}, {"-", 0, 0},
		{"!", math.Inf(1), 0},
	} {
		if got := unary(c.op, c.x); !same(got, c.want) {
			t.Errorf("%s%v = %v, want %v", c.op, c.x, got, c.want)
		}
	}
	// Through an expression: numbers and a series, point by point.
	got := eval(t, "!$A", map[string]Set{"A": set(Item{V: nan})})
	if len(got) != 1 || !math.IsNaN(got[0].V) {
		t.Errorf("!NaN: %v", got)
	}
	got, err := evalSets(t, "!$A", NewRun(Limits{}), map[string]Set{"A": set(ser(nil, []int64{1, 2, 3}, []float64{0, nan, 5}))})
	if err != nil || !sameFloats(got[0].Pts.V, []float64{1, nan, 0}) {
		t.Errorf("!series: %v, %v", got, err)
	}
	// And the short circuits through an expression: NaN || 0 is 1, 0 && NaN is 0.
	for expr, want := range map[string]float64{"$A || $B": 1, "$B && $A": 0, "$A && $B": nan, "$B || $A": nan} {
		got := eval(t, expr, map[string]Set{"A": set(Item{V: nan}), "B": set(Item{V: 0})})
		if len(got) != 1 || !same(got[0].V, want) {
			t.Errorf("%s with A NaN, B 0: %v, want %v", expr, got, want)
		}
	}
}

// Two series pair by the times both have: 15s against 10s meet every 30s.
func TestSeriesPairByTime(t *testing.T) {
	ta, va := grid(0, 120, 15)
	tb, vb := grid(0, 120, 10)
	a, b := ser(lab("pod", "x"), ta, va), ser(lab("pod", "x"), tb, vb)
	got, err := NewRun(Limits{}).Join(set(a), set(b), func(x, y float64) float64 { return x*100 + y })
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	// 0, 30, 60, 90 and 120 seconds: A's indexes 0, 2, 4, 6, 8; B's 0, 3, 6, 9, 12.
	wantT := []int64{0, 30000, 60000, 90000, 120000}
	wantV := []float64{0, 203, 406, 609, 812}
	if !reflect.DeepEqual(got[0].Pts.T, wantT) || !sameFloats(got[0].Pts.V, wantV) {
		t.Errorf("got %v %v, want %v %v", got[0].Pts.T, got[0].Pts.V, wantT, wantV)
	}
	if !reflect.DeepEqual(got[0].Labels, lab("pod", "x")) {
		t.Errorf("labels %v", got[0].Labels)
	}
}

// Grids that never meet pair into a series of no points, with the labels of
// the pair (the side with more), and it is not a number.
func TestSeriesDisjointGrids(t *testing.T) {
	a := ser(lab("pod", "x"), []int64{0, 10, 20}, []float64{1, 2, 3})
	b := ser(lab("pod", "x", "ns", "y"), []int64{5, 15, 25}, []float64{1, 2, 3})
	got, err := NewRun(Limits{}).Join(set(a), set(b), minus)
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if got[0].Pts == nil || got[0].Pts.Len() != 0 {
		t.Errorf("points %v, want a series of none", got[0].Pts)
	}
	if !reflect.DeepEqual(got[0].Labels, lab("pod", "x", "ns", "y")) {
		t.Errorf("labels %v, want the union's", got[0].Labels)
	}
	// A series of none with a number is a series of none, too.
	again, err := NewRun(Limits{}).Join(got, set(Item{V: 4}), minus)
	if err != nil || len(again) != 1 || again[0].Pts == nil || again[0].Pts.Len() != 0 {
		t.Errorf("none and a number: %v, %v", again, err)
	}
}

// The left's order and the left's times; a time either lacks is dropped; of a
// time the right has twice, the last is the one found.
func TestSeriesLeftOrder(t *testing.T) {
	a := ser(nil, []int64{30, 10, 20, 50, 20}, []float64{1, 2, 3, 4, 5})
	b := ser(nil, []int64{10, 20, 30, 40, 20}, []float64{10, 20, 30, 40, 99})
	got, err := NewRun(Limits{}).Join(set(a), set(b), func(x, y float64) float64 { return x + y })
	if err != nil {
		t.Fatal(err)
	}
	wantT := []int64{30000, 10000, 20000, 20000}
	wantV := []float64{31, 12, 102, 104}
	if !reflect.DeepEqual(got[0].Pts.T, wantT) || !sameFloats(got[0].Pts.V, wantV) {
		t.Errorf("got %v %v, want %v %v", got[0].Pts.T, got[0].Pts.V, wantT, wantV)
	}
}

// A point is worked out by binaryOp: NaN on a point is NaN, but for the
// short circuits.
func TestSeriesNaNPoints(t *testing.T) {
	ts := []int64{1, 2, 3, 4}
	a := ser(nil, ts, []float64{nan, 0, 1, nan})
	b := ser(nil, ts, []float64{0, nan, nan, nan})
	for expr, want := range map[string][]float64{
		"$A || $B": {1, nan, 1, 1},
		"$A && $B": {nan, 0, nan, nan},
		"$A > $B":  {nan, nan, nan, nan},
		"$A + $B":  {nan, nan, nan, nan},
	} {
		got, err := evalSets(t, expr, NewRun(Limits{}), map[string]Set{"A": set(a), "B": set(b)})
		if err != nil || len(got) != 1 || !sameFloats(got[0].Pts.V, want) {
			t.Errorf("%s: %v, %v; want %v", expr, got, err, want)
		}
	}
	// A series and a number go point by point, on either side.
	one := set(Item{V: 1})
	got, _ := evalSets(t, "$A > $N", NewRun(Limits{}), map[string]Set{"A": set(a), "N": one})
	if !sameFloats(got[0].Pts.V, []float64{nan, 0, 0, nan}) {
		t.Errorf("series > 1: %v", got[0].Pts.V)
	}
	got, _ = evalSets(t, "$N > $A", NewRun(Limits{}), map[string]Set{"A": set(a), "N": one})
	if !sameFloats(got[0].Pts.V, []float64{nan, 1, 0, nan}) {
		t.Errorf("1 > series: %v", got[0].Pts.V)
	}
	// A function and a minus go point by point too.
	got, _ = evalSets(t, "-abs($A)", NewRun(Limits{}), map[string]Set{"A": set(ser(nil, ts, []float64{-2, 0, nan, 3}))})
	if !sameFloats(got[0].Pts.V, []float64{-2, 0, nan, -3}) || !reflect.DeepEqual(got[0].Pts.T, []int64{1000, 2000, 3000, 4000}) {
		t.Errorf("-abs: %v %v", got[0].Pts.T, got[0].Pts.V)
	}
}

// Each point looked up and made is charged before it is done, so a bound
// stops at the point it is passed at.
func TestSeriesBoundStopsAtPoint(t *testing.T) {
	ts, vs := grid(0, 9, 1) // ten points on each side, every time shared
	a, b := ser(nil, ts, vs), ser(nil, ts, vs)
	empty := ser(nil, nil, nil)
	plus := func(x, y float64) float64 { return x + y }
	base := NewRun(Limits{})
	if _, err := base.Join(set(empty), set(empty), plus); err != nil {
		t.Fatal(err)
	}
	// What the pairing costs with no points: the lookups of ten and ten
	// follow, then the ten points made.
	for made := 0; made <= 10; made++ {
		run := NewRun(Limits{Items: base.used + 20 + made})
		_, err := run.Join(set(a), set(b), plus)
		if made == 10 {
			if err != nil || run.used != base.used+30 {
				t.Errorf("at the bound of every point: used %d, %v", run.used, err)
			}
			continue
		}
		if !errors.Is(err, ErrTooMany) || run.used != base.used+20+made+1 {
			t.Errorf("a bound %d points in: used %d, %v", made, run.used, err)
		}
	}
	// Past the lookups, none was made.
	run := NewRun(Limits{Items: base.used + 19})
	if _, err := run.Join(set(a), set(b), plus); !errors.Is(err, ErrTooMany) || run.used != base.used+20 {
		t.Errorf("a bound in the lookups: used %d, %v", run.used, err)
	}
	// A series with a number, and a minus: a look and a point made each.
	one := NewRun(Limits{})
	if _, err := one.Join(set(a), set(Item{V: 1}), plus); err != nil {
		t.Fatal(err)
	}
	nums := NewRun(Limits{})
	nums.Join(set(Item{V: 1}), set(Item{V: 1}), plus)
	if one.used != nums.used+20 {
		t.Errorf("series and number cost %d over numbers, want 20", one.used-nums.used)
	}
	e, _ := ParseMath("-$A")
	r := NewRun(Limits{Items: 19})
	if _, err := EvalIn(e, func(string) (Set, bool) { return set(a), true }, r); !errors.Is(err, ErrTooMany) {
		t.Errorf("a minus past the bound: %v", err)
	}
}

// Grafana's estimate, estimateBinaryMemory (v13.3.2): per pair the longer
// side's points at 40 bytes and 88 more each when both have points, the
// bigger labels and 500; the points the series have.
func TestSeriesEstimate(t *testing.T) {
	const n = 20
	mk := func(points int) Set {
		var s Set
		for i := 0; i < n; i++ {
			ts, vs := grid(0, int64(points-1), 1)
			if points == 0 {
				ts, vs = nil, nil
			}
			s = append(s, ser(lab("pod", strconv.Itoa(i)), ts, vs))
		}
		return s
	}
	var labels int64
	for _, it := range mk(1) {
		labels += labelBytes(it.Labels)
	}
	num := func() Set {
		var s Set
		for i := 0; i < n; i++ {
			s = append(s, Item{Labels: lab("pod", strconv.Itoa(i)), V: 1})
		}
		return s
	}
	for _, c := range []struct {
		name string
		a, b Set
		want int64
	}{
		{"30 and 50 points", mk(30), mk(50), labels + n*(500+50*40+50*88)},
		{"50 and 30 points", mk(50), mk(30), labels + n*(500+50*40+50*88)},
		{"a series and a number", mk(30), num(), labels + n*(500+30*40)},
		{"a number and a series", num(), mk(30), labels + n*(500+30*40)},
		{"a series of none beside one of 7", mk(0), mk(7), labels + n*(500+7*40)},
		{"two of none", mk(0), mk(0), labels + n*500},
	} {
		at := func(limit int64) error {
			_, err := NewRun(Limits{GrafanaBytes: limit}).Join(c.a, c.b, minus)
			return err
		}
		var lim *LimitError
		if err := at(c.want); err != nil {
			t.Errorf("%s: at its estimate %d: %v", c.name, c.want, err)
		}
		if err := at(c.want - 1); !errors.As(err, &lim) {
			t.Errorf("%s: under its estimate %d: %v", c.name, c.want, err)
		}
	}
}

// An Item grows by one pointer for the points a series has, so that an
// evaluation's numbers cost what they did.
func TestItemSize(t *testing.T) {
	const before = 32 // Labels, V and Key
	if got := unsafe.Sizeof(Item{}); got != before+unsafe.Sizeof(uintptr(0)) {
		t.Errorf("Item is %d bytes, want %d", got, before+unsafe.Sizeof(uintptr(0)))
	}
}

// Map works a function out at each point, the times kept, and charges each
// point looked at and made, so a series past the bound stops it.
func TestRunMap(t *testing.T) {
	p := &Samples{T: []int64{1000, 2000, 3000}, V: []float64{1, 2, 3}}
	got, err := NewRun(Limits{}).Map(p, func(v float64) float64 { return v * 10 }, 1)
	if err != nil || len(got.T) != 3 || got.T[1] != 2000 || got.V[2] != 30 || p.V[2] != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	// Six units for three points; a bound of five stops it.
	if _, err := NewRun(Limits{Items: 5}).Map(p, func(v float64) float64 { return v }, 1); !errors.Is(err, ErrTooMany) {
		t.Errorf("past the bound: %v", err)
	}
}
