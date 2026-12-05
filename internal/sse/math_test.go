package sse

import (
	"errors"
	"maps"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func set(items ...Item) Set { return items }

func lab(kv ...string) map[string]string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func eval(t *testing.T, expr string, refs map[string]Set) Set {
	t.Helper()
	e, err := ParseMath(expr)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Eval(func(r string) (Set, bool) { s, ok := refs[r]; return s, ok })
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	return got
}

func TestPrecedenceAndComparisons(t *testing.T) {
	one := func(v float64) Set { return set(Item{V: v}) }
	for expr, want := range map[string]float64{
		"1 + 2 * 3":            7,
		"(1 + 2) * 3":          9,
		"10 > 3 && 2 > 5":      0,
		"10 > 3 || 2 > 5":      1,
		"!(1 > 2)":             1,
		"$A * ($B >= 20)":      30, // A=30, B=25
		"abs(-$A) + round(.4)": 30,
		"1e3 / 4":              250,
	} {
		got := eval(t, expr, map[string]Set{"A": one(30), "B": one(25)})
		if len(got) != 1 || got[0].V != want {
			t.Errorf("%s = %v, want %v", expr, got, want)
		}
	}
}

func TestRefsAndErrors(t *testing.T) {
	e, err := ParseMath("$D > 10 && ${F} > ($H + 5)")
	if err != nil {
		t.Fatal(err)
	}
	if r := e.Refs(); len(r) != 3 || r[0] != "D" || r[1] != "F" || r[2] != "H" {
		t.Errorf("refs %v", r)
	}
	for _, bad := range []string{"$A >", "($A", "nope($A)", "$A $B", "$", "${A", "1 @ 2",
		// Grafana's lexer takes a run of operator characters whole
		// (lexSymbol) and refuses one it hasn't: these are errors there.
		"$A>-1", "$A>=-1", "$A--$B", "$A*-1", "$A+-1", "$A&&!$B", "$A>!$B", "!-$A", "$A=>1", "$A=1", "$A & $B", "$A | $B",
		// ^ is no character of its lexer; its power is **.
		"2 ^ 3", "$A ^ 2", "$A ** 2",
		// Grafana 13.3 has no exp (nor sqrt, sin, ...): it errors on one.
		"exp($A)", "sqrt($A)"} {
		if _, err := ParseMath(bad); err == nil {
			t.Errorf("ParseMath(%q) took it", bad)
		}
	}
}

// What the lexer takes with the operators spaced or bracketed.
func TestOperatorRuns(t *testing.T) {
	for _, ok := range []string{"$A > -1", "$A - -$B", "$A>(-1)", "$A*(-1)", "-$A", "!$A", "- -$A", "! !$A", "$A>=1&&$B<=2"} {
		if _, err := ParseMath(ok); err != nil {
			t.Errorf("ParseMath(%q): %v", ok, err)
		}
	}
}

func TestJoin(t *testing.T) {
	a := set(Item{Labels: lab("pod", "a", "ns", "x"), V: 10}, Item{Labels: lab("pod", "b", "ns", "x"), V: 1})
	byNS := set(Item{Labels: lab("ns", "x"), V: 4})
	got := eval(t, "$A > $T", map[string]Set{"A": a, "T": byNS})
	if len(got) != 2 || got[0].V != 1 || got[1].V != 0 || got[0].Labels["pod"] != "a" {
		t.Errorf("subset join: %+v", got)
	}
	none := eval(t, "$A / $B", map[string]Set{"A": a, "B": set(Item{Labels: lab("pod", "zzz"), V: 1})})
	if len(none) != 0 {
		t.Errorf("no labels in common should pair nothing: %+v", none)
	}
	div := eval(t, "$A / 0", map[string]Set{"A": set(Item{V: 0})})
	if !math.IsNaN(div[0].V) {
		t.Errorf("0/0 = %v, want NaN", div[0].V)
	}
}

// subset reports whether every label of a is in b with the same value.
func subset(a, b map[string]string) bool {
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

// referenceJoin is Grafana's pairing as the design (docs/design/states.md,
// section 6) restates it, each series of the left with each of the right
// in that order.
func referenceJoin(l, r Set, f func(x, y float64) float64) Set {
	if len(l) == 0 || len(r) == 0 {
		return nil
	}
	var out Set
	for _, a := range l {
		for _, b := range r {
			switch {
			case maps.Equal(a.Labels, b.Labels), subset(b.Labels, a.Labels):
				out = append(out, Item{Labels: a.Labels, V: f(a.V, b.V)})
			case subset(a.Labels, b.Labels):
				out = append(out, Item{Labels: b.Labels, V: f(a.V, b.V)})
			}
		}
	}
	if len(out) == 0 && len(l) == 1 && len(r) == 1 {
		out = Set{{V: f(l[0].V, r[0].V)}}
	}
	return out
}

func sameSet(got, want Set) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !maps.Equal(got[i].Labels, want[i].Labels) || got[i].V != want[i].V {
			return false
		}
	}
	return true
}

func minus(x, y float64) float64 { return x - y }

// TestJoinReference checks the pairing by index against pairing each with
// each, over sets with subsets, no labels and repeats.
func TestJoinReference(t *testing.T) {
	mk := func(seed int) Set {
		var s Set
		for i := range 12 {
			v := (i*7 + seed*3) % 5
			l := lab("pod", strconv.Itoa(v), "ns", strconv.Itoa(v%2))
			if i%4 == 0 {
				l = lab("pod", strconv.Itoa(v), "zone", "a") // same size, other names
			}
			if i%5 == 0 {
				l = lab("pod", strconv.Itoa(v), "node", "") // an empty value is not a missing label
			}
			if i%6 == 3 {
				l = lab("pod", strconv.Itoa(v))
			}
			if i == 7 && seed%2 == 0 {
				l = nil
			}
			it := Item{Labels: l, V: float64(i)}
			if i%3 == 0 && len(l) > 0 {
				it.Key = PairKey(l)
			}
			s = append(s, it)
		}
		return s
	}
	for seed := range 8 {
		l, r := mk(seed), mk(seed+1)
		got, err := Join(l, r, minus)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if want := referenceJoin(l, r, minus); !sameSet(got, want) {
			t.Errorf("seed %d: %d pairs, want %d (or in another order)", seed, len(got), len(want))
		}
	}
}

// FuzzJoin builds two sets from the fuzzer's bytes over three label names
// and three values, so subsets, no labels, one a side and repeats are
// common, and wants Join to give exactly the reference's series in its
// order; and, with a bound under the pairs, its error.
func FuzzJoin(f *testing.F) {
	f.Add([]byte{1, 2, 3}, []byte{1, 2, 3})
	f.Add([]byte{0}, []byte{0})
	f.Add([]byte{0, 1, 5, 9, 33}, []byte{0, 77})
	f.Add([]byte{17}, []byte{200})
	// A value with a NUL in it: a="1 NUL b=2" (byte 3) must not pass for
	// a=1, b=2 (byte 9).
	f.Add([]byte{3}, []byte{9})
	f.Add([]byte{3, 9}, []byte{9, 3})
	build := func(b []byte) Set {
		if len(b) > 12 {
			b = b[:12]
		}
		var s Set
		for i, c := range b {
			l := map[string]string{}
			for n, name := range []string{"a", "b", "c"} {
				// Two bits a name: 0 is missing, 1 to 3 its value.
				if v := (c >> (2 * n)) & 3; v > 0 {
					l[name] = strconv.Itoa(int(v))
					if v == 3 {
						l[name] = "1\x00b=2"
					}
				}
			}
			s = append(s, Item{Labels: l, V: float64(i + 1)})
		}
		return s
	}
	f.Fuzz(func(t *testing.T, lb, rb []byte) {
		l, r := build(lb), build(rb)
		want := referenceJoin(l, r, minus)
		got, err := Join(l, r, minus)
		if err != nil || !sameSet(got, want) {
			t.Fatalf("%v and %v: %v, %v; want %v", l, r, got, err, want)
		}
		if len(want) > 0 {
			_, err := (&Run{lim: Limits{Items: len(want) - 1}}).Join(l, r, minus)
			if !errors.Is(err, ErrTooMany) {
				t.Fatalf("a bound under the %d pairs: %v", len(want), err)
			}
		}
	})
}

func TestJoinCases(t *testing.T) {
	// One series a side with nothing in common pairs, with no labels.
	got, err := Join(set(Item{Labels: lab("pod", "a"), V: 5}), set(Item{Labels: lab("job", "x"), V: 2}), minus)
	if err != nil || len(got) != 1 || len(got[0].Labels) != 0 || got[0].V != 3 {
		t.Errorf("one a side: %+v, %v", got, err)
	}
	// Two a side that differ never pair, nor do equal counts that differ.
	got, _ = Join(set(Item{Labels: lab("pod", "a")}, Item{Labels: lab("pod", "b")}), set(Item{Labels: lab("job", "x")}, Item{Labels: lab("job", "y")}), minus)
	if len(got) != 0 {
		t.Errorf("two a side: %+v", got)
	}
	got, _ = Join(set(Item{Labels: lab("pod", "a", "ns", "x")}, Item{Labels: lab("pod", "b", "ns", "x")}), set(Item{Labels: lab("pod", "a", "ns", "y")}), minus)
	if len(got) != 0 {
		t.Errorf("same count, other values: %+v", got)
	}
	// A side with nothing gives nothing: the step is NoData.
	if got, _ := Join(nil, set(Item{V: 1}), minus); len(got) != 0 {
		t.Errorf("nothing on the left: %+v", got)
	}
	if got, _ := Join(set(Item{V: 1}), Set{}, minus); len(got) != 0 {
		t.Errorf("nothing on the right: %+v", got)
	}
	// Order and repeats: the right's order within each left's, a series with
	// no labels met by each.
	l := set(Item{Labels: lab("pod", "a"), V: 1}, Item{V: 2})
	r := set(Item{Labels: lab("pod", "a"), V: 10}, Item{Labels: lab("pod", "b"), V: 20}, Item{V: 30})
	got, _ = Join(l, r, minus)
	if want := referenceJoin(l, r, minus); !sameSet(got, want) || len(got) != 5 {
		t.Errorf("order and repeats: %+v, want %+v", got, want)
	}
}

// A condition that repeats labels, as `$A / $B` does with `or vector(0)`
// on each side, is Grafana's Error; Repeated finds it.
func TestRepeated(t *testing.T) {
	a := set(Item{Labels: lab("pod", "a"), V: 1}, Item{V: 0})
	b := set(Item{Labels: lab("pod", "a"), V: 2}, Item{V: 0})
	got := eval(t, "$A / $B", map[string]Set{"A": a, "B": b})
	l, dup := Repeated(got)
	if !dup || FormatLabels(l) != `{pod="a"}` {
		t.Errorf("%+v: repeated %v %v", got, l, dup)
	}
	err := error(&RepeatedError{Labels: l})
	if !IsGrafanaError(err) || err.Error() != `its condition gives two results labelled {pod="a"}` {
		t.Errorf("%v", err)
	}
	if _, dup := Repeated(set(Item{Labels: lab("pod", "a")}, Item{Labels: lab("pod", "b")}, Item{})); dup {
		t.Error("no repeat found a repeat")
	}
	if l, dup := Repeated(set(Item{}, Item{})); !dup || FormatLabels(l) != "{}" {
		t.Error("two with no labels are a repeat")
	}
}

// A step past a small --grafana-math-limit is Grafana's Error, found
// before any pair is made; the limit counts a pair as its labels' bytes and
// 500.
func TestGrafanaLimit(t *testing.T) {
	many := func(n int) Set {
		s := make(Set, n)
		for i := range s {
			s[i] = Item{Labels: lab("pod", strconv.Itoa(i)), V: 1}
		}
		return s
	}
	e, _ := ParseMath("$A / $B")
	refs := func(string) (Set, bool) { return many(100), true }
	// 100 pairs of 'pod' and a value of 1 or 2 bytes: 490 bytes of labels
	// in all, and 500 a pair.
	const estimate = 490 + 100*500
	if _, err := EvalIn(e, refs, NewRun(Limits{GrafanaBytes: estimate - 1})); !IsGrafanaError(err) {
		t.Errorf("under the estimate: %v", err)
	}
	var le *LimitError
	if _, err := EvalIn(e, refs, NewRun(Limits{GrafanaBytes: estimate - 1})); !errors.As(err, &le) || le.Step != "$A / $B" {
		t.Errorf("the step: %v", err)
	}
	if got, err := EvalIn(e, refs, NewRun(Limits{GrafanaBytes: estimate})); err != nil || len(got) != 100 {
		t.Errorf("over the estimate: %d, %v", len(got), err)
	}
	if got, err := EvalIn(e, refs, NewRun(Limits{})); err != nil || len(got) != 100 {
		t.Errorf("no limit: %d, %v", len(got), err)
	}
}

// Grafana pairs a series with no labels with every series on the other
// side, so each term added to a set that has one doubles the result: the
// math of an evaluation is let to make so many items, and past that it is
// refused, before it is built.
func TestJoinBound(t *testing.T) {
	both := Set{{Labels: lab("pod", "a"), V: 1}, {V: 2}}
	e, err := ParseMath(strings.Repeat("$A + ", 40) + "$A")
	if err != nil {
		t.Fatal(err)
	}
	refs := func(string) (Set, bool) { return both, true }
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got, err := e.Eval(refs)
	runtime.GC()
	runtime.ReadMemStats(&after)
	var many *TooManyError
	if !errors.Is(err, ErrTooMany) || !errors.As(err, &many) || got != nil || many.Left == 0 || many.Step == "" {
		t.Fatalf("40 terms gave %d series, error %v; want ErrTooMany", len(got), err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 256<<20 {
		t.Errorf("working it out allocated %d bytes, want under 256 MiB", used)
	}

	// A big query is still worked with.
	const n = 60_000
	big := func(v float64) Set {
		s := make(Set, n)
		for i := range s {
			s[i] = Item{Labels: lab("pod", strconv.Itoa(i)), V: v}
		}
		return s
	}
	for _, expr := range []string{"$A > 0", "$A / $B"} {
		e, err := ParseMath(expr)
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.Eval(func(r string) (Set, bool) { return big(2), true })
		if err != nil || len(got) != n {
			t.Errorf("%s: %d series, error %v; want %d and none", expr, len(got), err, n)
		}
	}
}

// Uneven label counts at 10,000 a side (10,000 by pod and namespace against
// 10,000 by pod) took a hundred million comparisons each with each; by
// index, the work is the lookups and the pairs, counted in comparisons not
// time: the join is let its bound and no more, and gives what it should.
func TestJoinUneven(t *testing.T) {
	const n = 10_000
	var byBoth, byPod Set
	for i := range n {
		byBoth = append(byBoth, Item{Labels: lab("pod", strconv.Itoa(i), "ns", "x"), V: 3})
		byPod = append(byPod, Item{Labels: lab("pod", strconv.Itoa(i)), V: 1})
	}
	run := NewRun(Limits{})
	got, err := run.Join(byBoth, byPod, minus)
	if err != nil || len(got) != n || got[7].Labels["ns"] != "x" || got[7].V != 2 {
		t.Fatalf("%d pairs, %v", len(got), err)
	}
	// Each side's items grouped, indexed and looked up (each with the lane it
	// walks), the bucket each lookup walks, and the pairs: about 7 n, nowhere
	// near n * n.
	if run.used > 8*n {
		t.Errorf("counted %d for %d a side: want about %d", run.used, n, 7*n)
	}
	// The other way round, and with a bound just under what it takes.
	run = NewRun(Limits{Items: 3 * n})
	if _, err := run.Join(byPod, byBoth, minus); !errors.Is(err, ErrTooMany) {
		t.Errorf("under what it takes: %v", err)
	}
	run = NewRun(Limits{})
	if got, err := run.Join(byPod, byBoth, minus); err != nil || len(got) != n || got[7].Labels["ns"] != "x" {
		t.Errorf("the other way round: %d, %v", len(got), err)
	}
	// All of one side with no labels meet all of the other: n * n pairs,
	// stopped at the bound by the pairs made, not worked through; a bucket
	// walked is charged before it is walked, so the count may end a bucket
	// past the bound, the walk not made.
	allNone := make(Set, n)
	run = NewRun(Limits{})
	if _, err := run.Join(allNone, byBoth, minus); !errors.Is(err, ErrTooMany) || run.used > DefaultItems+n {
		t.Errorf("no labels against all: %v, counted %d", err, run.used)
	}
}

// A value holding a NUL doesn't make one label set pass for another: two
// series that differ only so are not a repeat and don't pair.
func TestPairKeyNul(t *testing.T) {
	x := lab("a", "1\x00b=2")
	y := lab("a", "1", "b", "2")
	if PairKey(x) == PairKey(y) {
		t.Fatalf("%q is the key of both", PairKey(x))
	}
	for _, c := range [][2]map[string]string{
		{lab("a", "1\x00"), lab("a", "1")},
		{lab("a=b", "c"), lab("a", "b=c")},
		{lab("a", "1\x00\x00b=2"), lab("a", "1", "b", "2")},
	} {
		if PairKey(c[0]) == PairKey(c[1]) {
			t.Errorf("%q is the key of both %q and %q", PairKey(c[0]), c[0], c[1])
		}
	}
	if _, dup := Repeated(Set{{Labels: x, V: 1}, {Labels: y, V: 2}}); dup {
		t.Error("two different label sets are a repeat")
	}
	got, err := Join(Set{{Labels: x, V: 5}, {Labels: lab("a", "9"), V: 5}}, Set{{Labels: y, V: 1}, {Labels: lab("a", "8"), V: 1}}, minus)
	if err != nil || len(got) != 0 {
		t.Errorf("paired %v, %v; want none", got, err)
	}
}

// 924 groups of one series each, every six of twelve names, against a left
// group of series with all twelve: each left series meets each group, which is
// work the bound counts, so a left too big to do is stopped by it.
func TestJoinManyLanesCounted(t *testing.T) {
	names := make([]string, 12)
	for i := range names {
		names[i] = "n" + strconv.Itoa(i)
	}
	var right Set
	for m := 0; m < 1<<12; m++ {
		l := map[string]string{}
		for i, n := range names {
			if m&(1<<i) != 0 {
				l[n] = "z"
			}
		}
		if len(l) == 6 {
			right = append(right, Item{Labels: l, V: 1})
		}
	}
	if len(right) != 924 {
		t.Fatalf("%d groups", len(right))
	}
	const n = 2000
	var left Set
	for i := range n {
		l := map[string]string{}
		for _, nm := range names {
			l[nm] = strconv.Itoa(i)
		}
		left = append(left, Item{Labels: l, V: 1})
	}
	run := NewRun(Limits{})
	_, err := run.Join(left, right, minus)
	if !errors.Is(err, ErrTooMany) {
		t.Fatalf("n*924 = %d lanes walked under a bound of %d: %v", n*924, DefaultItems, err)
	}
	if run.used > DefaultItems+1000 {
		t.Errorf("counted %d, past the bound %d", run.used, DefaultItems)
	}
}

// One right group of series with long values, cut by 400 different sets of
// names: what is allocated is what the bound counts (an index of hashes per
// cut), not the labels again for each.
func TestJoinManyCutsMemory(t *testing.T) {
	names := make([]string, 12)
	for i := range names {
		names[i] = "n" + strconv.Itoa(i)
	}
	long := strings.Repeat("v", 200)
	var right Set
	for i := range 2000 {
		l := map[string]string{}
		for _, n := range names {
			l[n] = long + strconv.Itoa(i)
		}
		right = append(right, Item{Labels: l, V: 1})
	}
	var left Set
	for m := 0; m < 1<<12 && len(left) < 400; m++ {
		l := map[string]string{}
		for i, n := range names {
			if m&(1<<i) != 0 {
				l[n] = "other"
			}
		}
		if len(l) == 6 {
			left = append(left, Item{Labels: l, V: 1})
		}
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	run := NewRun(Limits{})
	_, err := run.Join(left, right, minus)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("%v (counted %d)", err, run.used)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 400<<20 {
		t.Errorf("joining allocated %d bytes for %d counted items, want under 400 MiB", used, run.used)
	}
}
