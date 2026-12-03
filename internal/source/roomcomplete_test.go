package source

import (
	"testing"
	"time"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// A room is whole when its "for" and each readable number were looked at; a run
// cut short may have asked the "for" alone.
func TestRoomsComplete(t *testing.T) {
	rs, err := rules.Parse([]byte("groups:\n  - name: g\n    rules:\n" +
		"      - {alert: Num, expr: 'errors > 0.5', for: 5m}\n      - {alert: Bare, expr: 'up == 0', for: 5m}\n"))
	if err != nil {
		t.Fatal(err)
	}
	vs := []replay.Version{{From: time.Time{}, Rules: rs}}
	byFor := &verdict.RoomFor{Longest: 10 * time.Minute}
	rooms := []verdict.Room{
		{Incident: "A", Rule: "Num", ByFor: byFor},
		{Incident: "B", Rule: "Num", ByFor: byFor, ByNumber: []verdict.RoomNumber{{Op: ">", Bound: 0.5, Most: 0.9}}},
		{Incident: "C", Rule: "Bare", ByFor: byFor},
		{Incident: "D", Rule: "Num"},
	}
	got := RoomsComplete(vs, rooms)
	if len(got) != 2 || got[0].Incident != "B" || got[1].Incident != "C" {
		t.Errorf("whole: %+v", got)
	}
}
