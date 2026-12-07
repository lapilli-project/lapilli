package main

import (
	"testing"
	"time"
)

func TestStamp(t *testing.T) {
	at := func(ms int) time.Time { return time.Date(2026, 11, 25, 1, 0, 0, ms*1_000_000, time.UTC) }
	for _, c := range []struct {
		name string
		last []time.Time
		want int64
	}{
		{"no group has run", nil, 950_000_000},
		{"not run yet, as the API says", []time.Time{{}}, 950_000_000},
		{"half way past the latest", []time.Time{at(200), at(540), at(320)}, 770_000_000},
		{"late fractions are capped", []time.Time{at(985)}, 990_000_000},
		{"on the second", []time.Time{at(0)}, 500_000_000},
	} {
		if got := stamp(c.last); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// The edge stream: a line a millisecond past its second, in the odd stream at
// odd seconds and the even at even ones, in the first minute of every two,
// and the other streams as they were, stamped by the fraction.
func TestEdge(t *testing.T) {
	fraction.Store(950_000_000)
	edgeAt.Store(1_000_000)
	count := func(s int64, app string) (n int, stamps []string, parity []string) {
		for _, st := range lines(s) {
			if st.Stream["app"] != app {
				continue
			}
			n += len(st.Values)
			parity = append(parity, st.Stream["parity"])
			for _, v := range st.Values {
				stamps = append(stamps, v[0])
			}
		}
		return n, stamps, parity
	}
	// 1794424440 is a multiple of 120: these seconds are in the minute that
	// has lines, and +60 in the one that has none.
	for _, c := range []struct {
		s      int64
		n      int
		stamp  string
		parity string
	}{
		{1794424441, 1, "1794424441001000000", "odd"},
		{1794424442, 1, "1794424442001000000", "even"},
		{1794424440, 1, "1794424440001000000", "even"},
	} {
		n, stamps, parity := count(c.s, "edge")
		if n != c.n || len(stamps) != 1 || stamps[0] != c.stamp || parity[0] != c.parity {
			t.Errorf("%d: %d lines %v %v, want %s in %s", c.s, n, stamps, parity, c.stamp, c.parity)
		}
	}
	// None in the minute without.
	if n, _, _ := count(1794424440+60, "edge"); n != 0 {
		t.Errorf("%d lines in the second minute", n)
	}
	// The shop's info line is still stamped by the fraction, not past the
	// millisecond.
	if _, stamps, _ := count(1794424441, "shop"); len(stamps) == 0 || stamps[0] != "1794424441950000000" {
		t.Errorf("the shop's stamps %v", stamps)
	}
}

// The edge stream is stamped at half the edge group's fraction of a second,
// from its last evaluation, at least a nanosecond; a group not run yet leaves
// the stamp as it was, a millisecond at first.
func TestEdgeStamp(t *testing.T) {
	edgeAt.Store(1_000_000)
	at := func(ns int) time.Time { return time.Date(2026, 11, 25, 1, 0, 0, ns, time.UTC) }
	for _, c := range []struct {
		name string
		last time.Time
		want int64
	}{
		{"not run yet", time.Time{}, 1_000_000},
		{"a fraction of .6", at(600_000_000), 300_000_000},
		{"under a millisecond", at(400_000), 200_000},
		{"on the second", at(0), 1},
		{"a nanosecond", at(1), 1},
	} {
		if got := edgeStamp(c.last); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// A line is stamped at it.
	edgeAt.Store(300_000_000)
	for _, st := range lines(1794424441) {
		if st.Stream["app"] == "edge" && st.Values[0][0] != "1794424441300000000" {
			t.Errorf("stamped %s", st.Values[0][0])
		}
	}
	edgeAt.Store(1_000_000)
}
