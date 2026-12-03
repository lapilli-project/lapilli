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

// TestJoinEven checks the pairing by key against pairing each with each.
func TestJoinEven(t *testing.T) {
	slow := func(l, r Set) Set {
		var out Set
		for _, a := range l {
			for _, b := range r {
				switch {
				case maps.Equal(a.Labels, b.Labels), subset(b.Labels, a.Labels):
					out = append(out, Item{Labels: a.Labels, V: a.V - b.V})
				case subset(a.Labels, b.Labels):
					out = append(out, Item{Labels: b.Labels, V: a.V - b.V})
				}
			}
		}
		return out
	}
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
			it := Item{Labels: l, V: float64(i)}
			if i%3 == 0 {
				it.Key = LabelKey(l)
			}
			s = append(s, it)
		}
		return s
	}
	for seed := range 5 {
		l, r := mk(seed), mk(seed+1)
		got, err := Join(l, r, func(x, y float64) float64 { return x - y })
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		want := slow(l, r)
		if len(got) != len(want) {
			t.Fatalf("seed %d: %d pairs, want %d", seed, len(got), len(want))
		}
		for i := range got {
			if !maps.Equal(got[i].Labels, want[i].Labels) || got[i].V != want[i].V {
				t.Errorf("seed %d pair %d: %+v, want %+v", seed, i, got[i], want[i])
			}
		}
	}
}

// Grafana pairs a series with no labels with every series on the other
// side, so each term added to a set that has one doubles the result: a
// step is let to give so many series, and past that the expression is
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
	if !errors.Is(err, ErrTooMany) || got != nil {
		t.Fatalf("40 terms gave %d series, error %v; want ErrTooMany", len(got), err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 {
		t.Errorf("working it out allocated %d bytes, want under 64 MiB", used)
	}

	// A big query is still worked with: its join is never fewer than
	// its bigger side.
	const n = 150_000
	many := func(v float64) Set {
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
		got, err := e.Eval(func(r string) (Set, bool) { return many(2), true })
		if err != nil || len(got) != n {
			t.Errorf("%s: %d series, error %v; want %d and none", expr, len(got), err, n)
		}
	}
}
