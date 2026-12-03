package sse

import (
	"errors"
	"strings"
	"testing"
)

// A Grafana math expression comes from a file or, over MCP, from an agent:
// parsed and worked out, it never panics.
func FuzzParseMath(f *testing.F) {
	for _, s := range []string{`$A + $B`, `abs($A) > 2 && ($B - 1) * -3 <= 4 || !$C`, `log($A) / ($B % 2)`, `${A} == 1`, `-(-(-1))`,
		strings.Repeat("(", 100) + "$A", strings.Repeat("-", 100) + "$A", strings.Repeat("abs(", 100) + "$A",
		strings.Repeat("$A + ", 3000) + "$A"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		e, err := ParseMath(s)
		if err != nil {
			return
		}
		e.Refs()
		// A set with and without labels doubles at each term: past the
		// bound that is ErrTooMany, which is an answer, not a failure.
		if _, err := e.Eval(func(ref string) (Set, bool) {
			return Set{{Labels: map[string]string{"a": ref}, V: 2}, {V: -1}}, true
		}); err != nil && !errors.Is(err, ErrTooMany) {
			t.Fatalf("%q: %v", s, err)
		}
	})
}

// What near misses do with a condition read from a file: write it back,
// find its comparisons, set one's number, and work out what one decides.
// None of it panics, and what is written back parses again to the same.
func FuzzComparisons(f *testing.F) {
	for _, s := range []string{`$A > 0.9 && $B < 10`, `($A > 1 || 2 <= $B) && !($C >= 3)`, `abs($A) > 2 || $B * 2 <= -1`, `$A > $B && ${C D} < 1e3`} {
		f.Add(s, 1)
	}
	f.Fuzz(func(t *testing.T, s string, i int) {
		e, err := ParseMath(s)
		if err != nil {
			return
		}
		w := Format(e)
		again, err := ParseMath(w)
		if err != nil {
			t.Fatalf("%q wrote %q: %v", s, w, err)
		}
		if Format(again) != w {
			t.Fatalf("%q wrote %q, then %q", s, w, Format(again))
		}
		refs := func(ref string) (Set, bool) {
			return Set{{Labels: map[string]string{"a": ref}, V: 2}, {V: -1}}, true
		}
		cs := Comparisons(e)
		// A set with and without labels pairs each with each, which a chain
		// of refs doubles at every step: a few are enough to work out.
		if len(e.Refs()) > 8 {
			return
		}
		if len(cs) == 0 {
			return
		}
		i = (i%len(cs) + len(cs)) % len(cs)
		if _, err := SetNumber(e, i, 0.5).Eval(refs); err != nil && !errors.Is(err, ErrTooMany) {
			t.Fatalf("%q: %v", s, err)
		}
		if d, ok := Decides(e, i); ok {
			if _, err := d.Eval(refs); err != nil && !errors.Is(err, ErrTooMany) {
				t.Fatalf("%q: %v", s, err)
			}
			d.Refs()
		}
	})
}

// A million brackets are refused with an error, not run out of stack, and
// so are a long chain of operators and a long expression.
func TestParseMathDepthRefused(t *testing.T) {
	for name, s := range map[string]string{
		"brackets":  strings.Repeat("(", 1_000_000) + "$A",
		"functions": strings.Repeat("abs(", 1_000_000) + "$A",
		"unary":     strings.Repeat("-", 1_000_000) + "$A",
		"deep":      strings.Repeat("(", 4000) + "$A" + strings.Repeat(")", 4000),
		"long":      strings.Repeat("$A + ", 1_000_000) + "$A",
	} {
		if _, err := ParseMath(s); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// 32 brackets deep are read, 33 refused.
	for n, want := range map[int]bool{maxMathDepth: true, maxMathDepth + 1: false} {
		_, err := ParseMath(strings.Repeat("(", n) + "$A" + strings.Repeat(")", n))
		if (err == nil) != want {
			t.Errorf("%d brackets deep: %v", n, err)
		}
	}
	// What real expressions need is read.
	ok := strings.Repeat("(", 20) + "$A" + strings.Repeat(")", 20) + " > 1 && abs(-($B)) < 3"
	if _, err := ParseMath(ok); err != nil {
		t.Errorf("%v", err)
	}
}
