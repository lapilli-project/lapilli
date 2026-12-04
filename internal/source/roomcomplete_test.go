package source

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// A room is whole when every part of it was worked out (Room.Whole): a run
// cut short may have asked the "for", or the "for" and the numbers it reads,
// and not the numbers it replays.
func TestRoomsComplete(t *testing.T) {
	byFor := &verdict.RoomFor{Longest: 10 * time.Minute}
	read := []verdict.RoomNumber{{Op: ">", Bound: 0.5, Most: 0.9}}
	rooms := []verdict.Room{
		{Incident: "A", Rule: "Num", ByFor: byFor},
		{Incident: "B", Rule: "Num", ByFor: byFor, ByNumber: read, Whole: true},
		{Incident: "C", Rule: "Bare", ByFor: byFor, Whole: true},
		{Incident: "D", Rule: "Num", Whole: true},
		// Cut between a number it reads and one it replays.
		{Incident: "E", Rule: "Unless", ByFor: byFor, ByNumber: read},
	}
	got := RoomsComplete(rooms)
	if len(got) != 2 || got[0].Incident != "B" || got[1].Incident != "C" {
		t.Errorf("whole: %+v", got)
	}
}

// RoomsOf says a room is whole once each number of the rule, read or
// replayed, was looked at; one that stopped between them leaves it not.
func TestRoomsOfSaysWhenARoomIsWhole(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	rs := []rules.Rule{{Name: "High", Expr: "high > 0.9", For: 5 * time.Minute}}
	incs := []incident.Incident{{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}}}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), &roomy{}, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)
	rooms, done, err := RoomsOf(context.Background(), &forSpans{}, versions, rep, o, time.Minute, 1, RoomOptions{})
	if !done || err != nil || len(rooms) != 1 || !rooms[0].Whole || len(RoomsComplete(rooms)) != 1 {
		t.Errorf("a room looked at in full: %v %v %+v", done, err, rooms)
	}
}
