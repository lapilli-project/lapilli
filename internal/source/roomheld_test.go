package source

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// wide answers "wide > 0" with a few label sets that each hold from 09:50 to
// 12:00 on the Tuesday, and anything else with nothing.
type wide struct {
	k     int
	asked atomic.Int64
}

func (h *wide) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.asked.Add(1)
	if !strings.HasPrefix(expr, "wide") {
		return nil, nil
	}
	tue := t0.Add(24 * time.Hour)
	from, to := tue.Add(9*time.Hour+50*time.Minute), tue.Add(12*time.Hour)
	var out []prom.Series
	for i := range h.k {
		s := prom.Series{Labels: map[string]string{"__name__": "wide", "service": "checkout", "pod": fmt.Sprintf("checkout-%d", i)}}
		for t := start; !t.After(end); t = t.Add(step) {
			if !t.Before(from) && t.Before(to) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// Twenty incidents in one window, each ending a minute after the last, make
// Rooms try twenty different "for"s; it holds a few replays at once, not one
// for each, and still finds a room for each. It doesn't run in parallel: it
// sets the hook.
func TestRoomsHoldFewReplays(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	rs := []rules.Rule{{Name: "Wide", Expr: "wide > 0", For: 5 * time.Minute}}
	var incs []incident.Incident
	for i := range 20 {
		incs = append(incs, incident.Incident{ID: fmt.Sprintf("INC-%02d", i), Start: tue.Add(10 * time.Hour),
			End: tue.Add(10*time.Hour + 30*time.Minute + time.Duration(i)*time.Minute), Labels: incident.Labels{"service": {"checkout"}}})
	}
	h := &wide{k: 3}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), h, versions, o.From, o.To, time.Minute, 1)
	rep := verdict.Judge(rs, fs, incs, o)
	var most, puts atomic.Int64
	roomHeld = func(n int) {
		puts.Add(1)
		for m := most.Load(); int64(n) > m && !most.CompareAndSwap(m, int64(n)); m = most.Load() {
		}
	}
	defer func() { roomHeld = nil }()
	rooms, done, err := Rooms(context.Background(), h, versions, rep, o, time.Minute, 1)
	if !done || err != nil || len(rooms) != 20 {
		t.Fatalf("%v %v: %d rooms", done, err, len(rooms))
	}
	if puts.Load() <= roomHeldMost || most.Load() > roomHeldMost || most.Load() < 2 {
		t.Errorf("held at most %d replays over %d kept (limit %d)", most.Load(), puts.Load(), roomHeldMost)
	}
	for i, rm := range rooms {
		if rm.ByFor == nil || rm.ByFor.Longest < 5*time.Minute {
			t.Errorf("room %d: %+v", i, rm.ByFor)
		}
	}
}

func TestReplaysLeastRecentlyUsed(t *testing.T) {
	var c replays
	for i := range roomHeldMost {
		c.put(time.Duration(i+1)*time.Minute, nil)
	}
	c.get(time.Minute) // used: the next one dropped is 2m
	c.put(time.Hour, nil)
	if _, ok := c.get(2 * time.Minute); ok || len(c.by) != roomHeldMost {
		t.Errorf("held %d, 2m still there: %v", len(c.by), ok)
	}
	if _, ok := c.get(time.Minute); !ok {
		t.Error("1m was used last and dropped")
	}
}
