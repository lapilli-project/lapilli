package sse

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// collidingSets is k*k distinct label sets over a, b and c whose names and
// values, written one after another with a NUL and a 0x01 between (as a
// naive index key would), are all one string: values holding "\x01b\x00"
// and "\x01c\x00" move where one label ends and the next begins.
func collidingSets(k int) Set {
	sepB, sepC := "\x01b\x00", "\x01c\x00"
	var s Set
	for i := 0; i < k; i++ {
		for j := 0; j < k; j++ {
			s = append(s, Item{Labels: map[string]string{
				"a": strings.Repeat(sepB, i),
				"b": strings.Repeat(sepB, k-1-i) + strings.Repeat(sepC, j),
				"c": strings.Repeat(sepC, k-1-j),
			}, V: 1})
		}
	}
	return s
}

// Label sets made to share the bytes of a naive key don't share a bucket of
// the index: each series meets its own and no other, counted in the entries
// of buckets walked, not in time.
func TestJoinCollidingLabelsOwnBucket(t *testing.T) {
	const k = 50
	s := collidingSets(k)
	n := len(s)
	seen := map[string]bool{}
	for _, it := range s {
		seen[PairKey(it.Labels)] = true
	}
	if len(seen) != n {
		t.Fatalf("%d distinct label sets of %d", len(seen), n)
	}
	run := NewRun(Limits{})
	got, err := run.Join(s, s, minus)
	if err != nil || len(got) != n {
		t.Fatalf("%d pairs, %v; want %d, one each", len(got), err, n)
	}
	// One entry walked for each series: not n * n.
	if run.walked != n {
		t.Errorf("walked %d entries of buckets for %d series a side, want %d", run.walked, n, n)
	}
}

// A bucket walked is charged to the bound before it is walked, so that a
// set that does fill a bucket stops at the bound, however it was made.
func TestJoinBucketWalkCharged(t *testing.T) {
	const m = 1000
	left := Set{{Labels: lab("a", "x"), V: 5}}
	var right Set
	for i := 0; i < m; i++ {
		right = append(right, Item{Labels: lab("a", "x", "b", strconv.Itoa(i)), V: 1})
	}
	// The right's items are indexed (m), the one left's bucket of m is
	// walked (m), and each of the m pairs is made (m), besides the sides.
	run := NewRun(Limits{})
	got, err := run.Join(left, right, minus)
	if err != nil || len(got) != m || run.walked != m {
		t.Fatalf("%d pairs, walked %d, %v", len(got), run.walked, err)
	}
	if want := (1 + m) + m + m + m; run.used < want {
		t.Errorf("counted %d, want at least %d: the walk of %d entries is work", run.used, want, m)
	}
	// A bound the sides and the index fit in but not the walk too.
	run = NewRun(Limits{Items: (1 + m) + m + m/2})
	if _, err := run.Join(left, right, minus); !errors.Is(err, ErrTooMany) {
		t.Errorf("a bound the walk goes past: %v", err)
	}
	if run.walked != 0 {
		t.Errorf("walked %d entries past the bound", run.walked)
	}
}

// Math over series is estimated as Grafana does: 40 bytes a point, and 88
// more a pair when both sides are series (docs/design/states.md, section 6).
func TestJoinEstimateCountsPoints(t *testing.T) {
	const n, points = 100, 240
	var s Set
	var labels int64
	for i := 0; i < n; i++ {
		l := lab("pod", strconv.Itoa(i))
		labels += labelBytes(l)
		s = append(s, Item{Labels: l, V: 1})
	}
	refs := func(string) (Set, bool) { return s, true }
	e, err := ParseMath("$A / $B")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		points func(string) int
		want   int64
	}{
		{"numbers", nil, labels + n*500},
		{"one side series", func(r string) int {
			if r == "A" {
				return points
			}
			return 0
		}, labels + n*(500+40*points)},
		{"both series", func(string) int { return points }, labels + n*(500+(40+88)*points)},
	} {
		at := func(limit int64) error {
			_, err := EvalIn(e, refs, NewRun(Limits{GrafanaBytes: limit, Points: c.points}))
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
