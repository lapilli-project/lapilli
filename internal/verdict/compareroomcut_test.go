package verdict

import (
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
)

// roomsOfOneCatch is a comparison whose one rule catches one incident on
// both sides, with the rooms before and after as given.
func roomsOfOneCatch(before, after Room, cut, beforeCut bool) *Comparison {
	at := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)
	inc := IncidentResult{Incident: incident.Incident{ID: "INC-1", Start: at}, CaughtBy: []Catch{{Rule: "R"}}}
	before.Incident, before.Start, before.Rule = "INC-1", at, "R"
	after.Incident, after.Start, after.Rule = "INC-1", at, "R"
	before.Judge()
	after.Judge()
	c := &Comparison{From: at.Add(-time.Hour), To: at.Add(time.Hour), Incidents: []IncidentChange{},
		Rules:  []RuleChange{{Rule: "R", Before: &RuleResult{Rule: "R"}, After: &RuleResult{Rule: "R"}}},
		Before: &Report{From: at.Add(-time.Hour), To: at.Add(time.Hour), Incidents: []IncidentResult{inc}},
		After:  &Report{From: at.Add(-time.Hour), To: at.Add(time.Hour), Incidents: []IncidentResult{inc}}}
	c.Summarize(true)
	c.FailLittleRoom = true
	c.SetRooms([]Room{before}, []Room{after}, cut, beforeCut)
	return c
}

// A "for" whose next step was past the longest tried (RoomsOf's MaxFor) was
// never tried: it is not little room, no row, nothing for --fail-little-room
// to fail on, and it is said as not tried, not as none longer.
func TestRoomOfACappedForIsNotLittle(t *testing.T) {
	before := Room{For: 20 * time.Hour, ByFor: &RoomFor{Longest: 40 * time.Hour, Next: 40 * time.Hour, NextCaught: true}}
	after := Room{For: 25 * time.Hour, ByFor: &RoomFor{Longest: 25 * time.Hour, Capped: true}}
	c := roomsOfOneCatch(before, after, false, false)
	if after.Little || c.LittleRoomNew() != 0 || c.RoomCounts.LittleNow != 0 || len(c.Rooms) != 0 {
		t.Errorf("a capped \"for\" is little: LittleRoomNew %d, tally %+v, rows %+v", c.LittleRoomNew(), *c.RoomCounts, c.Rooms)
	}
	if got := roomParts(after); len(got) != 1 || got[0].little || !strings.Contains(got[0].room, "none longer tried") {
		t.Errorf("parts %+v", got)
	}
	// The same rule with the step tried and missed is little, so it is the
	// cap that makes it not.
	tried := Room{For: 25 * time.Hour, ByFor: &RoomFor{Longest: 25 * time.Hour, Next: 50 * time.Hour}}
	if c := roomsOfOneCatch(before, tried, false, false); c.LittleRoomNew() != 1 {
		t.Errorf("a step tried and missed isn't a new row: %+v", *c.RoomCounts)
	}
}

// A part of the side after that the side before has no match for, where that
// side was cut after its "for" and before its numbers, is not known to have
// been little before: it isn't new, fails nothing, and the row says so.
func TestRoomPartTheCutSideBeforeNeverWorkedOutIsNotNew(t *testing.T) {
	byFor := &RoomFor{Longest: 40 * time.Minute, Next: 10 * time.Minute, NextCaught: true}
	before := Room{For: 5 * time.Minute, ByFor: byFor}
	after := Room{For: 5 * time.Minute, ByFor: byFor, ByNumber: []RoomNumber{{Op: ">", Bound: 5, Reached: 5.5, Most: 5, Next: 6}}}
	c := roomsOfOneCatch(before, after, false, true)
	if c.LittleRoomNew() != 0 || c.RoomCounts.New != 0 || c.RoomCounts.NotKnown != 1 || len(c.Rooms) != 1 || !c.Rooms[0].BeforeCut {
		t.Errorf("a number the cut side before never worked out is new: LittleRoomNew %d, tally %+v, rows %+v", c.LittleRoomNew(), *c.RoomCounts, c.Rooms)
	}
	// With the side before whole, the rule had no such number: it is new.
	c = roomsOfOneCatch(before, after, false, false)
	if c.LittleRoomNew() != 1 || c.RoomCounts.NotKnown != 0 {
		t.Errorf("a number the side before, whole, didn't have: LittleRoomNew %d, tally %+v", c.LittleRoomNew(), *c.RoomCounts)
	}
}
