package sse

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// The most series a side an ordinary rule can have, at the default bound,
// is what it was before a bucket's walk was charged: a bucket of one entry,
// which a well-formed pairing has, is paid by its lane's own unit. The next
// step of 10,000 series is past the bound still.
func TestBoundMostSeriesOfOrdinaryRules(t *testing.T) {
	mk := func(n int) Set {
		s := make(Set, n)
		for i := range s {
			s[i] = Item{Labels: map[string]string{"pod": strconv.Itoa(i), "ns": "a"}, V: 2}
		}
		return s
	}
	for _, c := range []struct {
		expr string
		most int
	}{
		{"$A * 100 > 1", 120000},
		{"$A / $B > 1", 90000},
		{"($A + $B) / ($A - $B) > 0.5", 40000},
	} {
		e, err := ParseMath(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{c.most, c.most + 10000} {
			s := mk(n)
			_, err := EvalIn(e, func(string) (Set, bool) { return s, true }, NewRun(Limits{}))
			if want := n > c.most; errors.Is(err, ErrTooMany) != want || (!want && err != nil) {
				t.Errorf("%q with %d series a side: %v, want too many: %v", c.expr, n, err, want)
			}
		}
	}
}

// A bucket's first entry costs nothing beyond its lane's unit; each more
// is a unit.
func TestJoinBucketCharge(t *testing.T) {
	one := Set{{Labels: lab("a", "x"), V: 1}}
	for _, m := range []int{1, 2, 10} {
		var right Set
		for range m {
			right = append(right, Item{Labels: lab("a", "x"), V: 1})
		}
		run := NewRun(Limits{})
		if _, err := run.Join(one, right, minus); err != nil {
			t.Fatal(err)
		}
		// Sides, group comparison, index, lane, then m pairs.
		want := (1 + m) + (1 + 1 + 1) + m + (1 + 1) + (m - 1) + m
		if run.used != want {
			t.Errorf("a bucket of %d: charged %d, want %d", m, run.used, want)
		}
	}
}

// bigLabels is n series each holding the same label value of size bytes
// (one string, so the set costs little to hold) and a name of its own.
func bigLabels(n, size int) Set {
	big := strings.Repeat("x", size)
	s := make(Set, n)
	for i := range s {
		s[i] = Item{Labels: map[string]string{"big": big, "i": strconv.Itoa(i)}, V: 1}
	}
	return s
}

// Hashing a label is charged by its bytes, past a first kilobyte: an
// ordinary set of labels costs what it did, whatever its size under two
// of them, and a set of megabyte values costs a thousand units a hash.
func TestJoinChargesLabelBytes(t *testing.T) {
	charged := func(size int) int {
		s := bigLabels(5, size)
		run := NewRun(Limits{})
		if _, err := run.Join(s, s, minus); err != nil {
			t.Fatal(err)
		}
		return run.used
	}
	small := charged(10)
	if got := charged(1000); got != small {
		t.Errorf("labels of 1000 bytes charged %d, of 10 bytes %d: want the same", got, small)
	}
	// Each of 5 series is hashed once on each side: (1 MiB / 1 KiB) - 1
	// units for each, and compared once.
	hashes, perHash := 10, 1<<10-1
	if got, want := charged(1<<20), small+hashes*perHash+5*perHash; got != want {
		t.Errorf("labels of a megabyte charged %d, want %d", got, want)
	}
}

// A chain of joins over series with megabyte values stops at the bound in
// a few joins, where each was charged as one unit a series (200 series, 700
// joins, hundreds of GiB hashed).
func TestJoinChainOfBigLabelsStops(t *testing.T) {
	s := bigLabels(200, 1<<20)
	e, err := ParseMath("$A" + strings.Repeat(" + $A", 40))
	if err != nil {
		t.Fatal(err)
	}
	run := NewRun(Limits{})
	_, err = EvalIn(e, func(string) (Set, bool) { return s, true }, run)
	if !errors.Is(err, ErrTooMany) {
		t.Fatalf("40 joins of 200 series of megabyte labels: %v", err)
	}
	// Past the bound after 3 joins: at about 1 GiB hashed a unit-a-KiB.
	if run.used > run.lim.Items+2*len(s)*1<<10 {
		t.Errorf("charged %d past the bound %d", run.used, run.lim.Items)
	}
}

// many lanes of one left series with a megabyte value are charged its bytes
// for each lane's cut.
func TestJoinLanesChargeLeftBytes(t *testing.T) {
	const k = 8
	left := map[string]string{"big": strings.Repeat("y", 1<<20)}
	for i := range k {
		left["x"+strconv.Itoa(i)] = "v"
	}
	var right Set
	for m := 0; m < 1<<k; m++ {
		l := map[string]string{"big": "small"}
		for i := range k {
			if m&(1<<i) != 0 {
				l["x"+strconv.Itoa(i)] = "v"
			}
		}
		right = append(right, Item{Labels: l, V: 1})
	}
	run := NewRun(Limits{})
	if _, err := run.Join(Set{{Labels: left, V: 1}}, right, minus); err != nil {
		t.Fatal(err)
	}
	// The left is hashed once for each of its cuts (one a lane at least:
	// the cuts that hold "big" are half of them).
	if min := (1 << k) / 2 * (1<<10 - 1); run.used < min {
		t.Errorf("charged %d, want at least %d for the left's value cut by each lane", run.used, min)
	}
}

// stops is a context that is alive for its first calls to Err and done
// after.
type stops struct {
	context.Context
	calls, after int
}

func (c *stops) Err() error {
	c.calls++
	if c.calls > c.after {
		return context.DeadlineExceeded
	}
	return nil
}

// A run with a context looks at it as it charges, so a join of a heavy
// evaluation ends when the context does, not when the join does.
func TestRunLooksAtContext(t *testing.T) {
	s := bigLabels(2000, 10)
	ctx := &stops{Context: context.Background(), after: 3}
	run := NewRun(Limits{Ctx: ctx})
	e, err := ParseMath("$A" + strings.Repeat(" + $A", 20))
	if err != nil {
		t.Fatal(err)
	}
	_, err = EvalIn(e, func(string) (Set, bool) { return s, true }, run)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want the context's error", err)
	}
	if ErrTooManyIs := errors.Is(err, ErrTooMany); ErrTooManyIs {
		t.Errorf("the context's error is taken as the bound's")
	}
	if run.used > 5*checkEvery {
		t.Errorf("charged %d units after the context was done at call 4 (one look every %d)", run.used, checkEvery)
	}
	// Without it the same evaluation is done.
	if _, err := EvalIn(e, func(string) (Set, bool) { return s, true }, NewRun(Limits{})); err != nil {
		t.Errorf("without a context: %v", err)
	}
}
