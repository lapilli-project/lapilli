package prom

import (
	"testing"
	"time"
)

// A Loki's range is cut into requests of lokiSteps steps: under a minute's
// step up to lokiPoints of the points asked and a day of logs at most, from
// a minute's the 1,440 steps it has been; a request never asks Loki for
// more than its 11,000 points at the step it asks at, wherever the range
// starts, but where one step alone is more than lokiPoints of the points
// asked, which is cut at 1,440 steps as it has been (fetch halves what
// Loki refuses); a Prometheus is cut as ever, at 1,440 steps.
func TestLokiPieces(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		step time.Duration
		off  time.Duration // how far past the step's grid the range starts
		want int64         // the steps of a request beyond its first point
	}{
		{time.Second, 0, 10000},
		{time.Second, 500 * time.Millisecond, 5000},
		{time.Second, 250 * time.Millisecond, 2500},
		{time.Second, time.Millisecond, 10},
		{time.Second, 999 * time.Millisecond, 10},
		{10 * time.Second, 0, 8640},
		{15 * time.Second, 0, 5760},
		{30 * time.Second, 0, 2880},
		{30 * time.Second, 7 * time.Second, 10000 / 30},
		{59 * time.Second, 0, 1464},
		{time.Minute, 0, 1440},
		{time.Minute, 30 * time.Second, 5000},
		{2 * time.Minute, 0, 1440},
		{time.Hour, 0, 1440},
		// One step alone is 60,000 of the points asked: as it has been.
		{time.Minute, time.Millisecond, 1440},
		{30 * time.Second, time.Millisecond, 1440},
	} {
		grid := time.UnixMilli(time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC).UnixMilli() / c.step.Milliseconds() * c.step.Milliseconds())
		start := grid.Add(c.off)
		want := c.want
		if c.step >= time.Minute {
			// From a minute's step it is what it has been, 1,440 steps, or
			// fewer where the range starts off the grid.
			want = min(c.want, 1440)
		}
		if got := lokiSteps(start, c.step); got != want {
			t.Errorf("step %s, %s off the grid: %d steps a request, want %d", c.step, c.off, got, want)
		}
		end := start.Add(3 * day)
		ps := Pieces(start, end, c.step, true)
		ls := lokiStep(start, c.step)
		next := start
		for i, p := range ps {
			if !p[0].Equal(next) {
				t.Fatalf("step %s off %s: piece %d starts %s, want %s", c.step, c.off, i, p[0], next)
			}
			if asked := int64(p[1].Sub(p[0])/ls) + 1; asked > 11000 && int64(c.step/ls) <= lokiPoints {
				t.Errorf("step %s off %s: piece %d asks %d points of Loki, over its 11,000", c.step, c.off, i, asked)
			}
			if span := p[1].Sub(p[0]); span > max(day, 1440*c.step) {
				t.Errorf("step %s off %s: piece %d spans %s, more than a day or 1,440 steps", c.step, c.off, i, span)
			}
			next = p[1].Add(c.step)
		}
		if last := ps[len(ps)-1][1]; !last.Equal(end) && !last.Add(c.step).After(end) {
			t.Errorf("step %s off %s: pieces end at %s, short of %s", c.step, c.off, last, end)
		}
		prom := Pieces(start, end, c.step, false)
		for i, p := range prom[:len(prom)-1] {
			if p[1].Sub(p[0]) != 1440*c.step {
				t.Errorf("a Prometheus's piece %d spans %s, not 1,440 steps", i, p[1].Sub(p[0]))
			}
		}
	}
	// A day at a second is nine requests of 10,000 steps, and a request
	// asks 10,001 points of Loki's 11,000.
	g := time.Unix(1794441600, 0)
	p := Pieces(g, g.Add(day), time.Second, true)
	if len(p) != 9 || p[0][1].Sub(p[0][0]) != 10000*time.Second {
		t.Errorf("a day at a second: %d pieces, the first %s", len(p), p[0][1].Sub(p[0][0]))
	}
	if got := LokiRequestSteps(time.Second); got != 10000 {
		t.Errorf("LokiRequestSteps(1s) = %d, want 10000", got)
	}
}
