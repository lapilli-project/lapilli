package serve

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// With --rooms=false the history is asked nothing for room: a pull request's
// backtest that asks for it (room, fail_room) says so in its comment and its
// summary (rooms: off), looks at none, and fails on none.
func TestBacktestRoomsOffAsksNothingAndFailsNothing(t *testing.T) {
	parallel(t)
	longer := strings.Replace(errorsRule, "for: 2m", "for: 30m", 1)
	asked := func(off bool, more map[string]any) (string, map[string]any, int) {
		h := &history{}
		b := btServingOn(t, h, rulesOf(errorsRule))
		b.s.cfg.NoRooms = off
		before := func() int { h.Lock(); defer h.Unlock(); return h.asked }
		n := before()
		md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), more))
		return md, rep, before() - n
	}
	_, _, plain := asked(false, map[string]any{"days": 3})
	_, _, withRoom := asked(false, map[string]any{"days": 3, "room": true})
	if withRoom <= plain {
		t.Fatalf("setup: room asks nothing of the history (%d, %d)", withRoom, plain)
	}
	md, rep, off := asked(true, map[string]any{"days": 3, "room": true, "fail_room": true})
	if off != plain {
		t.Errorf("--rooms=false: the history was asked %d times, %d without room", off, plain)
	}
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["rooms"].(map[string]any)
	if tally["off"] != true || tally["new"] != nil || tally["looked"] != float64(0) {
		t.Errorf("the summary's rooms %v", tally)
	}
	if !strings.Contains(md, "Rooms are off in this serve (`--rooms=false`): none were looked at, and nothing here fails.") ||
		strings.Contains(md, "This run fails") || strings.Contains(md, "wasn't worked out in time") {
		t.Errorf("the comment:\n%s", md)
	}
	if rows, _ := rep["rooms"].([]any); len(rows) != 0 || rep["rooms_cut"] != nil {
		t.Errorf("rooms %v, cut %v", rows, rep["rooms_cut"])
	}
	// What serve writes is what the recipe keeps, its summary line read.
	kept, leaving, unusable := reportOfServe(t, md)
	if unusable || leaving != 0 || kept != md {
		t.Errorf("unusable %t, leaving %d lines of what serve wrote:\n%s\nkept:\n%s", unusable, leaving, md, kept)
	}
}

// With --rooms=false MCP's compare with room looks at none and says so, in
// its note and its tally, and asks the history no more than without room.
func TestMCPCompareRoomsOff(t *testing.T) {
	s, _ := keptRoomServer(t, nil)
	s.cfg.NoRooms = true
	hist := s.h.(roomHistory).history
	asked := func() int { hist.Lock(); defer hist.Unlock(); return hist.asked }
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	cs := connect(t, ts.URL, incEditor)
	probe := "groups:\n  - name: probe\n    rules:\n      - alert: Probe\n        expr: errors > 0.5\n        for: 38m\n        labels: {service: checkout}\n"
	run := func(room bool) (compareOut, int) {
		var out compareOut
		n := asked()
		if failed, text := call(t, cs, "compare", map[string]any{"rules": probe, "room": room}, &out); failed {
			t.Fatal(text)
		}
		return out, asked() - n
	}
	_, plain := run(false)
	out, withRoom := run(true)
	if withRoom != plain {
		t.Errorf("the history was asked %d times with room, %d without", withRoom, plain)
	}
	if out.RoomTally == nil || !out.RoomTally.Off || len(out.Rooms) != 0 || out.RoomsCut || !strings.Contains(out.Note, "Rooms are off in this serve (--rooms=false)") {
		t.Errorf("tally %+v, rooms %v, cut %v, note %q", out.RoomTally, out.Rooms, out.RoomsCut, out.Note)
	}
}
