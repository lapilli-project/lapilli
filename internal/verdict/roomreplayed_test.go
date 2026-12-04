package verdict

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A number whose values couldn't be read says only whether a step a fifth
// stricter still caught the incident: in the text, as a rule says it, and
// with no reached or most in the JSON.
func TestRoomReplayedNumber(t *testing.T) {
	min := time.Minute
	number := func(n RoomNumber) Room {
		r := Room{Incident: "INC-1", Start: m(100), Rule: "HighErrorRate", For: 5 * min, ByNumber: []RoomNumber{n}}
		r.Judge()
		return r
	}
	still := number(RoomNumber{Op: ">", Bound: 0.9, Next: 1.08, NextCaught: true, Replayed: true})
	misses := number(RoomNumber{Op: ">", Bound: 0.9, Next: 1.08, Replayed: true})
	unless := number(RoomNumber{Op: ">", Bound: 5, Of: "quiet", Unless: true, Next: 4, Replayed: true})
	if still.Little || !misses.Little || !unless.Little {
		t.Errorf("little: %v %v %v", still.Little, misses.Little, unless.Little)
	}
	if n := misses.ByNumber[0]; n.None() || n.NextMissed() {
		t.Errorf("a replayed number has no most to be none or missed: %+v", n)
	}
	// As the comparison says it, with the new number named.
	c := roomCmp([]Room{still}, []Room{misses}, false)
	if len(c.Rooms) != 1 {
		t.Fatalf("rooms = %+v", c.Rooms)
	}
	var b bytes.Buffer
	if err := roomsText(&b, c); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"> 0.9: 1.08 still catches", "> 0.9: 1.08 misses"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("no %q in\n%s", w, b.String())
		}
	}
	for _, not := range []string{"at most", "none stricter", "reached"} {
		if strings.Contains(b.String(), not) {
			t.Errorf("%q in\n%s", not, b.String())
		}
	}
	// On the right of unless, as it is written.
	c = roomCmp(nil, []Room{unless}, false)
	b.Reset()
	roomsText(&b, c)
	if !strings.Contains(b.String(), "unless quiet > 5: 4 misses") {
		t.Errorf("unless:\n%s", b.String())
	}
	// And as a report's table of one incident's rooms.
	rows := roomRows([]Room{misses}, false, true)
	if len(rows) != 2 || rows[1][1] != "–" || rows[1][2] != "> 0.9: 1.08 misses (little room)" {
		t.Errorf("rows: %q", rows)
	}
	// The JSON leaves out what wasn't worked out, and reads back the same.
	line, _ := json.Marshal(misses.ByNumber[0])
	if got, want := string(line), `{"op":"`+"\\u003e"+`","bound":0.9,"next":1.08,"next_caught":false,"replayed":true}`; got != want {
		t.Errorf("json = %s, want %s", got, want)
	}
	var back RoomNumber
	if err := json.Unmarshal(line, &back); err != nil || back != misses.ByNumber[0] {
		t.Errorf("read back %+v %v", back, err)
	}
	line, _ = json.Marshal(RoomNumber{Op: ">", Bound: 5, Reached: 5.1, Most: 5})
	if !strings.Contains(string(line), `"reached":5.1`) || !strings.Contains(string(line), `"most":5`) || strings.Contains(string(line), "replayed") {
		t.Errorf("a number read: %s", line)
	}
	// Stripped to what a rule says, it is as it was.
	c = roomCmp([]Room{still}, []Room{misses}, false)
	c.RoomsFromRuleOnly()
	b.Reset()
	roomsText(&b, c)
	if !strings.Contains(b.String(), "> 0.9: 1.08 misses") {
		t.Errorf("stripped:\n%s", b.String())
	}
}
