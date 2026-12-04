package verdict

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
)

// roomCmp is a comparison of two rules that differ, HighErrorRate
// (changed) and LateRule (added), over two incidents: INC-1, which
// HighErrorRate, LateRule and Steady (left alone) catch after the change,
// and INC-2, which HighErrorRate catches. The rooms are what source.Rooms
// worked out on each side.
func roomCmp(before, after []Room, cut bool) *Comparison {
	return roomCmpWith(before, after, cut, false)
}

// roomCmpCut is roomCmp when the side before ran out.
func roomCmpCut(before, after []Room) *Comparison { return roomCmpWith(before, after, true, true) }

func roomCmpWith(before, after []Room, cut, beforeCut bool) *Comparison {
	inc := func(id string, start time.Time, caught ...string) IncidentResult {
		ir := IncidentResult{Incident: incident.Incident{ID: id, Start: start}}
		for _, r := range caught {
			ir.CaughtBy = append(ir.CaughtBy, Catch{Rule: r})
		}
		return ir
	}
	c := &Comparison{From: t0, To: t0.Add(24 * time.Hour), Rules: []RuleChange{
		{Rule: "HighErrorRate", Before: &RuleResult{Rule: "HighErrorRate"}, After: &RuleResult{Rule: "HighErrorRate"}},
		{Rule: "LateRule", After: &RuleResult{Rule: "LateRule"}},
	}, Incidents: []IncidentChange{},
		Before: &Report{From: t0, To: t0.Add(24 * time.Hour), Incidents: []IncidentResult{inc("INC-1", m(100), "HighErrorRate"), inc("INC-2", m(300), "HighErrorRate")}},
		After:  &Report{From: t0, To: t0.Add(24 * time.Hour), Incidents: []IncidentResult{inc("INC-1", m(100), "HighErrorRate", "LateRule", "Steady"), inc("INC-2", m(300), "HighErrorRate")}}}
	c.Summarize(true)
	c.SetRooms(before, after, cut, beforeCut)
	return c
}

func forRoom(inc, rule string, start time.Time, own, longest, next time.Duration, nextCaught bool) Room {
	r := Room{Incident: inc, Start: start, Rule: rule, For: own, ByFor: &RoomFor{Longest: longest, Next: next, NextCaught: nextCaught}}
	r.Judge()
	return r
}

func TestCompareRooms(t *testing.T) {
	min := time.Minute
	c := roomCmp(
		[]Room{
			forRoom("INC-1", "HighErrorRate", m(100), 5*min, 40*min, 10*min, true),
			forRoom("INC-2", "HighErrorRate", m(300), 5*min, 6*min, 10*min, false), // little before, too
		},
		[]Room{
			forRoom("INC-1", "HighErrorRate", m(100), 10*min, 12*min, 15*min, false), // little now, not before
			forRoom("INC-1", "LateRule", m(100), 5*min, 40*min, 10*min, true),        // plenty
			forRoom("INC-2", "HighErrorRate", m(300), 10*min, 11*min, 15*min, false), // little now and before
		}, false)
	if len(c.Rooms) != 1 {
		t.Fatalf("rooms = %+v", c.Rooms)
	}
	r := c.Rooms[0]
	if r.Incident != "INC-1" || r.Rule != "HighErrorRate" || r.Before == nil || r.Before.ByFor.Longest != 40*min || r.After.ByFor.Longest != 12*min ||
		strings.Join(r.Others, ",") != "LateRule,Steady" {
		t.Errorf("row = %+v", r)
	}
	if want := (RoomTally{Looked: 2, LittleNow: 2, LittleBefore: 1, New: 1}); *c.RoomCounts != want || *c.Summary.Rooms != want {
		t.Errorf("tally = %+v, summary %+v; want %+v", c.RoomCounts, c.Summary.Rooms, want)
	}

	var b bytes.Buffer
	if err := roomsText(&b, c); err != nil {
		t.Fatal(err)
	}
	want := `
Still caught, with little room now
A rule the change touches still catches each of these, but a "for" one step longer (5m, 10m, 15m, 30m, 1h, 2h) or a number a fifth stricter would miss it now, which wasn't so before.
INCIDENT  RULE           BEFORE                NOW                    ALSO CAUGHT BY
INC-1     HighErrorRate  for 5m → 40m at most  for 10m → 12m at most  LateRule, Steady
Of 2 incidents the changed rules still catch, looked at for room: 2 have little room now, 1 had little room before too (not listed).
`
	if b.String() != want {
		t.Errorf("text:\n%s\nwant\n%s", b.String(), want)
	}
}

// A rule added has no room before: its row says so, and any little room
// now is new.
func TestCompareRoomsAddedRule(t *testing.T) {
	min := time.Minute
	c := roomCmp(nil, []Room{forRoom("INC-1", "LateRule", m(100), 5*min, 6*min, 10*min, false)}, false)
	if len(c.Rooms) != 1 || c.Rooms[0].Before != nil || c.Rooms[0].Rule != "LateRule" {
		t.Fatalf("rooms = %+v", c.Rooms)
	}
	var b bytes.Buffer
	if err := roomsText(&b, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "LateRule  –       ") && !strings.Contains(b.String(), "LateRule  –  ") {
		t.Errorf("text:\n%s", b.String())
	}
	line, _ := json.Marshal(c.Rooms[0])
	if strings.Contains(string(line), `"before"`) || !strings.Contains(string(line), `"others":["HighErrorRate","Steady"]`) {
		t.Errorf("json = %s", line)
	}
}

// A number is matched with the number compared the same way before; a
// number that wasn't little before is newly little.
func TestCompareRoomsNumbers(t *testing.T) {
	number := func(n RoomNumber) Room {
		r := Room{Incident: "INC-1", Start: m(100), Rule: "HighErrorRate", ByNumber: []RoomNumber{n}}
		r.Judge()
		return r
	}
	c := roomCmp([]Room{number(RoomNumber{Op: ">", Bound: 0.9, Reached: 0.99, Most: 0.98, Next: 1.08, NextCaught: true})},
		[]Room{number(RoomNumber{Op: ">", Bound: 0.95, Reached: 0.99, Most: 0.95, Next: 1.14})}, false)
	if len(c.Rooms) != 1 {
		t.Fatalf("rooms = %+v", c.Rooms)
	}
	var b bytes.Buffer
	if err := roomsText(&b, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "> 0.9 → 0.98 at most") || !strings.Contains(b.String(), "> 0.95, none stricter") {
		t.Errorf("text:\n%s", b.String())
	}
}

func TestCompareRoomsNothingLooked(t *testing.T) {
	c := roomCmp(nil, nil, false)
	var b bytes.Buffer
	if err := roomsText(&b, c); err != nil || !strings.Contains(b.String(), "No incident a changed rule catches was looked at for room") {
		t.Errorf("text: %v\n%s", err, b.String())
	}
	b.Reset()
	c = roomCmp(nil, nil, true)
	if err := roomsText(&b, c); err != nil || !strings.Contains(b.String(), "wasn't worked out in time") || !c.RoomsCut {
		t.Errorf("cut text: %v\n%s", err, b.String())
	}
	// Asked, the JSON has an empty list of rooms.
	c = roomCmp(nil, nil, false)
	if line, _ := json.Marshal(c); !strings.Contains(string(line), `"rooms":[]`) {
		t.Errorf("asked, nothing looked at: %s", line)
	}
	// Without --room, nothing.
	c = roomCmp(nil, nil, false)
	c.Rooms, c.RoomCounts, c.Summary.Rooms = nil, nil, nil
	b.Reset()
	if err := roomsText(&b, c); err != nil || b.Len() != 0 {
		t.Errorf("without --room: %v %q", err, b.String())
	}
	if line, _ := json.Marshal(c); strings.Contains(string(line), `"rooms"`) {
		t.Errorf("json: %s", line)
	}
}

func TestCompareRoomsMarkdown(t *testing.T) {
	min := time.Minute
	c := roomCmp(
		[]Room{forRoom("INC-1", "HighErrorRate", m(100), 5*min, 40*min, 10*min, true)},
		[]Room{forRoom("INC-1", "HighErrorRate", m(100), 10*min, 12*min, 15*min, false)}, false)
	var b bytes.Buffer
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"#### Still caught, with little room now\n", "| Incident | Rule | Before | Now | Also caught by |\n",
		"| `INC-1` | `HighErrorRate` | `for 5m → 40m at most` | `for 10m → 12m at most` | `LateRule`, `Steady` |\n",
		"Of 1 incident the changed rules still catch, looked at for room: 1 has little room now, 0 had little room before too (not listed).\n",
		`"rooms":{"looked":1,"little_now":1,"little_before":0,"new":1}`} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("no %q in\n%s", w, b.String())
		}
	}
	if strings.Contains(b.String(), "<summary>Still caught") {
		t.Errorf("folded with one row:\n%s", b.String())
	}

	// Past ten rows it is folded.
	var many []Room
	for i := range 12 {
		many = append(many, forRoom("INC-1", "HighErrorRate", m(100), time.Duration(i+1)*5*min, 0, 0, false))
	}
	c = roomCmp(nil, many[:1], false)
	c.Rooms = nil
	for i := range 12 {
		c.Rooms = append(c.Rooms, CompareRoom{Incident: "INC-1", Start: m(100), Rule: "R", After: many[i], New: []newPart{{Part: 0, Was: -1}}})
	}
	b.Reset()
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "<details><summary>Still caught, with little room now (12)</summary>") || !strings.Contains(b.String(), "</details>") {
		t.Errorf("not folded:\n%s", b.String())
	}
}

func TestCompareRoomsRedacted(t *testing.T) {
	min := time.Minute
	c := roomCmp(
		[]Room{forRoom("INC-1", "HighErrorRate", m(100), 5*min, 40*min, 10*min, true)},
		[]Room{forRoom("INC-1", "HighErrorRate", m(100), 10*min, 12*min, 15*min, false)}, true)
	c.Rooms[0].After.Labels = map[string]string{"service": "checkout"}
	red := NewRedactor([]byte("a key")).Comparison(c)
	var b bytes.Buffer
	if err := CompareText(&b, red, time.UTC); err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(red)
	b.Write(line)
	for _, not := range []string{"INC-1", "HighErrorRate", "LateRule", "Steady", "checkout"} {
		if bytes.Contains(b.Bytes(), []byte(not)) {
			t.Errorf("%q in\n%s", not, b.String())
		}
	}
	if len(red.Rooms) != 1 || !red.RoomsCut || red.RoomCounts == nil || red.RoomCounts.LittleNow != 1 || len(red.Rooms[0].Others) != 2 || !strings.Contains(b.String(), "for 10m → 12m at most") {
		t.Errorf("what stays: %+v\n%s", red.Rooms, b.String())
	}
	// A copy.
	if c.Rooms[0].Rule != "HighErrorRate" {
		t.Error("the original was changed")
	}
}

// A redaction doesn't change which rows are, nor what they say of the room:
// the rows are worked out before it, from the room as it was.
func TestCompareRoomsRedactedRowsStay(t *testing.T) {
	number := func(ns ...RoomNumber) Room {
		r := Room{Incident: "INC-1", Start: m(100), Rule: "HighErrorRate", ByNumber: ns}
		r.Judge()
		return r
	}
	// errors: roomy before, little now; latency: little before and now.
	before := number(
		RoomNumber{Op: ">", Bound: 5, Of: "errors", Reached: 50, Most: 40, Next: 6, NextCaught: true},
		RoomNumber{Op: ">", Bound: 0.5, Of: "latency", Reached: 0.55, Most: 0.5, Next: 0.6},
	)
	after := number(
		RoomNumber{Op: ">", Bound: 45, Of: "errors", Reached: 50, Most: 45, Next: 54},
		RoomNumber{Op: ">", Bound: 0.5, Of: "latency", Reached: 0.55, Most: 0.5, Next: 0.6},
	)
	c := roomCmp([]Room{before}, []Room{after}, false)
	if len(c.Rooms) != 1 || len(c.Rooms[0].New) != 1 {
		t.Fatalf("rows: %+v", c.Rooms)
	}
	var plain, red bytes.Buffer
	roomsText(&plain, c)
	roomsText(&red, NewRedactor([]byte("k")).Comparison(c))
	if strings.Count(plain.String(), "\nINC-1 ") != 1 || strings.Contains(plain.String(), "latency") {
		t.Errorf("plain:\n%s", plain.String())
	}
	// One row, as plain: the errors number, its room before and now.
	if n := strings.Count(red.String(), "[redacted]"); n != 2 || strings.Count(red.String(), "→") != 1 {
		t.Errorf("redacted:\n%s", red.String())
	}
	if !strings.Contains(red.String(), "Of 1 incident the changed rules still catch, looked at for room: 1 has little room now, 0 had") {
		t.Errorf("redacted closing:\n%s", red.String())
	}
}

// A side before that ran out of bounds or time has no rooms to compare: a
// rule that caught before isn't called newly little against nothing, its
// room before is said not worked out, and it isn't counted as little before.
func TestCompareRoomsBeforeCut(t *testing.T) {
	min := time.Minute
	c := roomCmpCut(nil, []Room{
		forRoom("INC-1", "HighErrorRate", m(100), 10*min, 12*min, 15*min, false),
		forRoom("INC-1", "LateRule", m(100), 10*min, 12*min, 15*min, false), // added: no room before, cut or not
	})
	if len(c.Rooms) != 2 || !c.Rooms[0].BeforeCut || c.Rooms[1].BeforeCut || !c.RoomsCut || !c.RoomCounts.Cut {
		t.Fatalf("rows: %+v", c.Rooms)
	}
	var b bytes.Buffer
	roomsText(&b, c)
	if !strings.Contains(b.String(), "HighErrorRate  not worked out") || !strings.Contains(b.String(), "LateRule       –") || c.RoomCounts.LittleBefore != 0 {
		t.Errorf("text:\n%s", b.String())
	}
	if line, _ := json.Marshal(c.Rooms[0]); !strings.Contains(string(line), `"before_cut":true`) {
		t.Errorf("json: %s", line)
	}
}

// Stripped to what the rule says, a room names no value of the history.
func TestCompareRoomsFromRuleOnly(t *testing.T) {
	min := time.Minute
	number := RoomNumber{Op: ">", Bound: 0.9, Reached: 4200, Most: 4100, Next: 1.08, NextCaught: false}
	rm := Room{Incident: "INC-1", Start: m(100), Rule: "HighErrorRate", For: 10 * min,
		ByFor: &RoomFor{Longest: 12 * min, Held: 77 * min, From: 3 * min, Next: 15 * min}, ByNumber: []RoomNumber{number}}
	rm.Judge()
	was := forRoom("INC-1", "HighErrorRate", m(100), 5*min, 41*min, 10*min, true)
	c := roomCmp([]Room{was}, []Room{rm}, false)
	c.RoomsFromRuleOnly()
	var b bytes.Buffer
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	roomsText(&b, c)
	line, _ := json.Marshal(c)
	b.Write(line)
	for _, w := range []string{"`for 5m: 10m still catches`", "`for 10m: 15m misses`", "`> 0.9: 1.08 misses`"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("no %q in\n%s", w, b.String())
		}
	}
	for _, not := range []string{"4200", "4,200", "4100", "41m", "12m", "77m", "at most"} {
		if strings.Contains(b.String(), not) {
			t.Errorf("%q in\n%s", not, b.String())
		}
	}
}

// The rooms come last, so that a comment cut for its size loses them first,
// and at most fifty rows of them are shown, the rest said to be in the JSON.
func TestCompareRoomsMarkdownLastAndCapped(t *testing.T) {
	min := time.Minute
	c := roomCmp(nil, []Room{forRoom("INC-1", "HighErrorRate", m(100), 10*min, 12*min, 15*min, false)}, false)
	c.Rooms = nil
	for i := range 60 {
		rm := forRoom("INC-1", "R", m(100), time.Duration(i+1)*min, 0, 0, false)
		c.Rooms = append(c.Rooms, CompareRoom{Incident: "INC-1", Start: m(100), Rule: "R", After: rm, New: []newPart{{Part: 0, Was: -1}}})
	}
	c.Summarize(true)
	c.RoomCounts = &RoomTally{Looked: 60, LittleNow: 60}
	var b bytes.Buffer
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if i, j := strings.Index(out, "#### Rules that differ"), strings.Index(out, "Still caught, with little room now"); i < 0 || j < i && i >= 0 {
		t.Errorf("rooms before the rules that differ (%d, %d)", i, j)
	}
	if n := strings.Count(out, "| `INC-1` | `R` |"); n != 50 || !strings.Contains(out, "10 more in the JSON (`rooms`).") {
		t.Errorf("%d rows:\n%s", n, out)
	}
}
