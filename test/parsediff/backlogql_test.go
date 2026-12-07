package parsediff

import (
	"slices"
	"testing"
	"time"
)

// FuzzLogQLBack: whatever LogQLBack moves back by o, Loki 3.7.11 parses, each
// range of the interval it had and its offset with o more, the rest of the
// AST the same. A query Loki refuses as it was is no disagreement.
func FuzzLogQLBack(f *testing.F) {
	all, _ := logqlSeeds(f)
	for _, s := range all {
		f.Add(s, uint32(4321))
		f.Add(s, uint32(1))
	}
	f.Fuzz(func(t *testing.T, expr string, ms uint32) {
		for _, p := range LogQLBackGate(expr, time.Duration(ms)*time.Millisecond) {
			t.Errorf("%q by %dms: %s", expr, ms, p)
		}
	})
}

// Every seed through the gate, with some moved and read, so a gate that read
// nothing would not pass for nothing; and the cases the move is made of,
// each with Loki's reading of it.
func TestLogQLBackSeeds(t *testing.T) {
	all, _ := logqlSeeds(t)
	moved := 0
	for _, s := range all {
		for _, o := range []time.Duration{time.Millisecond, 4321 * time.Millisecond, 59*time.Second + 999*time.Millisecond} {
			for _, p := range LogQLBackGate(s, o) {
				t.Errorf("%q by %v: %s", s, o, p)
			}
		}
		if _, why := rulesBack(s); why == "" {
			moved++
		}
	}
	t.Logf("%d seeds, %d moved", len(all), moved)
	if moved == 0 {
		t.Error("a gate that moves nothing of the seeds")
	}
	o := 4321 * time.Millisecond
	for _, c := range []struct {
		expr string
		want []time.Duration // Loki's offsets, once moved
	}{
		{`sum(rate({app="a"}[5m]))`, []time.Duration{o}},
		{`count_over_time({app="a"}[1m] offset 1h)`, []time.Duration{time.Hour + o}},
		{`avg_over_time({app="a"} | logfmt | unwrap latency [5m])`, []time.Duration{o}},
		{`sum_over_time({app="a"} | logfmt | unwrap bytes(size) | size > 1 [5m] offset 30s)`, []time.Duration{30*time.Second + o}},
		{`sum(rate({app="a"}[5m])) / sum(rate({app="b"}[1h] offset 10m))`, []time.Duration{o, 10*time.Minute + o}},
		{`absent_over_time({app="a"}[5m])`, []time.Duration{o}},
		{`sum(count_over_time({app="a"}[1m])) or vector(0)`, []time.Duration{o}},
		{`sum by (a) (rate({app="a"}[1m])) / on (a) sum by (a) (rate({app="b"}[1m] offset 1m))`, []time.Duration{o, time.Minute + o}},
		{`sum by (a) (rate({app="a"}[1m])) > bool ignoring (b) group_left (c) sum by (a) (rate({app="b"}[1m]))`, []time.Duration{o, o}},
		{`sum by (a) (rate({app="a"}[1m])) / on () group_right sum by (a) (rate({app="b"}[1m]))`, []time.Duration{o, o}},
		{`count_over_time(({app="a"} |= "x")[1m])`, []time.Duration{o}},
		{`sum_over_time(({app="a"} | logfmt | unwrap n | n > 1)[1m] offset 1m)`, []time.Duration{time.Minute + o}},
	} {
		if p := LogQLBackGate(c.expr, o); len(p) != 0 {
			t.Errorf("%q: %v", c.expr, p)
		}
		moved, why := rulesBack(c.expr, o)
		if why != "" {
			t.Errorf("%q not moved: %s", c.expr, why)
			continue
		}
		e, ok := ParseLoki(moved)
		if !ok {
			t.Errorf("%q: Loki refuses %q", c.expr, moved)
			continue
		}
		rs, _ := lokiRanges(e)
		var got []time.Duration
		for _, r := range rs {
			got = append(got, r.Offset)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: Loki's offsets %v, want %v", moved, got, c.want)
		}
	}
}
