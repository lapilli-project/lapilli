package verdict

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// RoomsTitle is the heading of the comparison's rooms in the text and the
// Markdown.
const RoomsTitle = "Still caught, with little room now"

// roomsFold is how many rows of rooms the Markdown shows before it folds
// them in <details>.
const roomsFold = 10

// CompareRoom is an incident a rule that differs still catches after the
// change, with little room now that it didn't have before (--compare
// --room): the room of the rule after the change, and before it. Before is
// nil for a rule added, and for one that caught nothing of the incident
// before: it had no room to measure.
type CompareRoom struct {
	Incident string `json:"incident"`
	// Start is when the incident started: with its id, the one it is
	// about. Not in the JSON.
	Start  time.Time `json:"-"`
	Rule   string    `json:"rule"`
	Before *Room     `json:"before,omitempty"`
	After  Room      `json:"after"`
	// Others are the other rules that aren't noisy and caught the incident
	// after the change, of those replayed: with one of them, the incident
	// is still caught after a small change to this rule.
	Others []string `json:"others,omitempty"`
}

// RoomTally counts what --compare --room looked at (Summary.Rooms): the
// incidents a rule that differs still catches after the change that were
// looked at for room, those with little room now, and, of those, the
// incidents none of whose little room is new: it was little before too.
// Cut says the bounds or the time ran out before every incident was looked
// at, on either side.
type RoomTally struct {
	Looked       int  `json:"looked"`
	LittleNow    int  `json:"little_now"`
	LittleBefore int  `json:"little_before"`
	Cut          bool `json:"cut,omitempty"`
}

// newlyLittle are the parts of the room after the change that are little
// and weren't before: no part of the room before is of the same number or
// the "for", or it isn't little.
func (r CompareRoom) newlyLittle() []roomPart {
	return newlyLittle(r.After, r.Before)
}

func newlyLittle(after Room, before *Room) []roomPart {
	var was []roomPart
	if before != nil {
		was = roomParts(*before)
	}
	var out []roomPart
	for _, p := range roomParts(after) {
		if !p.little {
			continue
		}
		if i := slices.IndexFunc(was, func(q roomPart) bool { return sameRoomPart(p, q) }); i >= 0 && was[i].little {
			continue
		}
		out = append(out, p)
	}
	return out
}

// sameRoomPart is whether two parts are of the same thing: the "for", or
// the number compared the same way.
func sameRoomPart(a, b roomPart) bool {
	if a.byFor || b.byFor {
		return a.byFor && b.byFor
	}
	return a.number != nil && b.number != nil && a.number.Op == b.number.Op && a.number.Of == b.number.Of
}

// beforePart is the part of before that is of the same thing as p, or the
// zero part: its room says "–".
func beforePart(p roomPart, before *Room) roomPart {
	if before != nil {
		for _, q := range roomParts(*before) {
			if sameRoomPart(p, q) {
				return q
			}
		}
	}
	return roomPart{room: "–"}
}

// SetRooms sets Rooms, RoomsCut and the tally (--compare --room) from the
// rooms of the rules that differ, as they were worked out on the side after
// the change and the side before it, for the incidents the first was
// worked out for. An incident is looked at when a room of a rule that
// differs says anything of it; a row is made for each rule whose room has
// little room now where it had none before. Call it after Summarize.
func (c *Comparison) SetRooms(before, after []Room, cut bool) {
	c.Rooms = nil
	c.RoomsCut = cut
	t := &RoomTally{Cut: cut}
	if c.After != nil {
		same := func(r Room, ir IncidentResult) bool { return r.Incident == ir.ID && r.Start.Equal(ir.Start) }
		for _, ir := range c.After.Incidents {
			looked, little, fresh := false, false, false
			for _, rm := range after {
				if !same(rm, ir) || !rm.Looked() {
					continue
				}
				looked = true
				lit := slices.ContainsFunc(roomParts(rm), func(p roomPart) bool { return p.little })
				little = little || lit
				var was *Room
				if i := slices.IndexFunc(before, func(b Room) bool { return same(b, ir) && b.Rule == rm.Rule && b.Looked() }); i >= 0 {
					was = &before[i]
				}
				if len(newlyLittle(rm, was)) == 0 {
					continue
				}
				fresh = true
				var others []string
				for _, k := range ir.CaughtBy {
					if !k.Noisy && k.Rule != rm.Rule && !slices.Contains(others, k.Rule) {
						others = append(others, k.Rule)
					}
				}
				c.Rooms = append(c.Rooms, CompareRoom{Incident: ir.ID, Start: ir.Start, Rule: rm.Rule, Before: was, After: rm, Others: others})
			}
			if looked {
				t.Looked++
			}
			if little {
				t.LittleNow++
				if !fresh {
					t.LittleBefore++
				}
			}
		}
	}
	c.RoomCounts = t
	if c.Summary != nil {
		c.Summary.Rooms = t
	}
}

// roomRowCells are the cells of one row of the table of rooms, for the text
// or the Markdown (cell shapes the text), a row for each part that is
// newly little.
func (c *Comparison) roomRowCells(cell func(string) string, also func([]string) string, incident func(CompareRoom) string) [][]string {
	var rows [][]string
	for _, r := range c.Rooms {
		for _, p := range r.newlyLittle() {
			rows = append(rows, []string{incident(r), cell(r.Rule), cell(beforePart(p, r.Before).room), cell(p.room), also(r.Others)})
		}
	}
	return rows
}

// roomsClosing is the line that says how many incidents were looked at
// and how many had little room.
func (c *Comparison) roomsClosing() string {
	t := c.RoomCounts
	s := fmt.Sprintf("Of %s the changed rules still catch, looked at for room: %d %s little room now, %d had little room before too.",
		plural(t.Looked, "incident", "incidents"), t.LittleNow, noun(t.LittleNow, "has", "have"), t.LittleBefore)
	if t.Cut {
		s += " The room wasn't worked out in time for every incident."
	}
	return s
}

// roomsIntro says what the table is of.
func roomsIntro() string {
	return fmt.Sprintf("A rule the change touches still catches each of these, but a \"for\" one step longer (%s) or a number a fifth stricter would miss it now, which wasn't so before.", forSteps())
}

// roomsText writes the rooms of a comparison for a person (--compare
// --room).
func roomsText(w io.Writer, c *Comparison) error {
	t := c.RoomCounts
	if t == nil {
		return nil
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, RoomsTitle)
	if t.Looked == 0 {
		if t.Cut {
			_, err := fmt.Fprintln(w, "The room in the catches wasn't worked out in time.")
			return err
		}
		_, err := fmt.Fprintln(w, "No incident a changed rule catches was looked at for room: the rules that caught them were noisy, couldn't be replayed, were judged from what was recorded, or none caught one.")
		return err
	}
	if len(c.Rooms) > 0 {
		fmt.Fprintln(w, roomsIntro())
		rows := [][]string{{"INCIDENT", "RULE", "BEFORE", "NOW", "ALSO CAUGHT BY"}}
		also := func(o []string) string {
			if len(o) == 0 {
				return "–"
			}
			var s []string
			for _, n := range o[:min(len(o), 3)] {
				s = append(s, Clean(n))
			}
			if len(o) > 3 {
				s = append(s, fmt.Sprintf("and %d more", len(o)-3))
			}
			return strings.Join(s, ", ")
		}
		rows = append(rows, c.roomRowCells(func(s string) string { return Clean(s) }, also, func(r CompareRoom) string { return Clean(r.Incident) })...)
		if err := table(w, rows); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(w, c.roomsClosing())
	return err
}

// roomsMarkdown is the rooms as a part of the comment, folded in <details>
// past roomsFold rows.
func roomsMarkdown(c *Comparison) mdPart {
	closing := c.roomsClosing() + "\n\n"
	rows := c.roomRowCells(func(s string) string {
		if s == "–" {
			return s // nothing before: no text of a rule's
		}
		return md(s, 200, true)
	},
		func(o []string) string {
			if len(o) == 0 {
				return "–"
			}
			var s []string
			for _, n := range o[:min(len(o), 3)] {
				s = append(s, md(n, 200, true))
			}
			if len(o) > 3 {
				s = append(s, fmt.Sprintf("and %d more", len(o)-3))
			}
			return strings.Join(s, ", ")
		}, func(r CompareRoom) string { return md(r.Incident, 100, true) })
	if len(rows) == 0 {
		return mdPart{head: "#### " + RoomsTitle + "\n\n" + closing}
	}
	head := "#### " + RoomsTitle + "\n\n"
	foot := "\n" + closing
	if len(rows) > roomsFold {
		head = fmt.Sprintf("<details><summary>%s (%d)</summary>\n\n", RoomsTitle, len(rows))
		foot = "\n" + closing + "</details>\n\n"
	}
	head += roomsIntro() + "\n\n" + mdRow([]string{"Incident", "Rule", "Before", "Now", "Also caught by"}) + mdRow([]string{"---", "---", "---", "---", "---"})
	part := mdPart{head: head, foot: foot, noun: "rows of rooms"}
	for _, r := range rows {
		part.rows = append(part.rows, mdRow(r))
	}
	return part
}
