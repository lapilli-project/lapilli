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

// roomsMostRows is the most rows of rooms the Markdown shows.
const roomsMostRows = 50

// roomsFold is how many rows of rooms the Markdown shows before it folds
// them in <details>.
const roomsFold = 10

// CompareRoom is an incident a rule that differs still catches after the
// change, with little room now that it didn't have before (--compare
// --room): the room of the rule after the change, and before it. Before is
// nil for a rule added, and for one that caught nothing of the incident
// before: it had no room to measure. BeforeCut says the side before the
// change ran out of bounds or time before this was looked at there: its
// room before isn't known.
type CompareRoom struct {
	Incident string `json:"incident"`
	// Start is when the incident started: with its id, the one it is
	// about. Not in the JSON.
	Start     time.Time `json:"-"`
	Rule      string    `json:"rule"`
	Before    *Room     `json:"before,omitempty"`
	BeforeCut bool      `json:"before_cut,omitempty"`
	After     Room      `json:"after"`
	// Others are the other rules that aren't noisy and caught the incident
	// after the change, of those replayed: with one of them, the incident
	// is still caught after a small change to this rule.
	Others []string `json:"others,omitempty"`
	// New are the parts of the room that are little now and weren't before,
	// found when the rows were made, from the room as it was: a table is
	// written from them, not from the rooms again, which a redaction or a
	// stripped room would read differently. Not in the JSON.
	New []newPart `json:"-"`
}

// newPart is a part of a room (as roomParts lists them) that is little now:
// Part is its place in the parts of After, Was its place in those of
// Before, -1 for none.
type newPart struct{ Part, Was int }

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
	// Off says the rooms were asked for and not looked at: lapilli serve was
	// told not to work out any (--rooms=false). Nothing was looked at, and
	// --fail-little-room fails nothing.
	Off bool `json:"off,omitempty"`
	// Over is how many rules weren't looked at for room because the rules a
	// backtest replays ran out (lapilli serve), not time: said apart.
	Over int `json:"over,omitempty"`
	// New are the rows of the table: little room now that the rule's room
	// before the change wasn't little; they are what --fail-little-room
	// fails on. NotKnown are the rows whose room before wasn't worked out:
	// nothing is known of how it was, so they fail nothing.
	New      int `json:"new,omitempty"`
	NotKnown int `json:"not_known,omitempty"`
}

// SetRoomsOff says rooms were asked for and weren't looked at because
// lapilli serve works none out (--rooms=false): no row, nothing cut, nothing
// for --fail-little-room to fail on. Call it after Summarize.
func (c *Comparison) SetRoomsOff() {
	c.Rooms = []CompareRoom{}
	c.RoomsCut, c.RoomsFromRule = false, false
	c.RoomCounts = &RoomTally{Off: true}
	if c.Summary != nil {
		c.Summary.Rooms = c.RoomCounts
	}
}

// SetRoomsOver says n rules a change touches weren't looked at for room: the
// rules a backtest replays ran out. Call it after SetRooms.
func (c *Comparison) SetRoomsOver(n int) {
	if c.RoomCounts != nil && n > 0 {
		c.RoomCounts.Over = n
		c.RoomsCut = true
	}
}

// sameRoomPart is whether two parts are of the same thing: the "for", or
// the number compared the same way.
func sameRoomPart(a, b roomPart) bool {
	if a.byFor || b.byFor {
		return a.byFor && b.byFor
	}
	return a.number != nil && b.number != nil && a.number.Op == b.number.Op && a.number.Of == b.number.Of
}

// SetRooms sets Rooms, RoomsCut and the tally (--compare --room) from the
// rooms of the rules that differ, as they were worked out on the side after
// the change and the side before it, for the incidents the first was
// worked out for. cut says either side wasn't looked at fully; beforeCut
// that the side before wasn't, so that a rule that caught before and has no
// room there is not known to have had none. An incident is looked at when a
// room of a rule that differs says anything of it; a row is made for each
// rule whose room has little room now where it had none before. Call it
// after Summarize. A tally and an empty list of rows are set even when
// nothing was looked at: it was asked.
func (c *Comparison) SetRooms(before, after []Room, cut, beforeCut bool) {
	c.Rooms = []CompareRoom{}
	c.RoomsCut = cut || beforeCut
	c.RoomsFromRule = false
	t := &RoomTally{Cut: cut || beforeCut}
	added := map[string]bool{}
	for _, rc := range c.Rules {
		if rc.Before == nil {
			added[rc.Rule] = true
		}
	}
	if c.After != nil {
		same := func(r Room, ir IncidentResult) bool { return r.Incident == ir.ID && r.Start.Equal(ir.Start) }
		for _, ir := range c.After.Incidents {
			looked, little, fresh := false, false, false
			for _, rm := range after {
				if !same(rm, ir) || !rm.Looked() {
					continue
				}
				looked = true
				parts := roomParts(rm)
				if !slices.ContainsFunc(parts, func(p roomPart) bool { return p.little }) {
					continue
				}
				little = true
				var was *Room
				if i := slices.IndexFunc(before, func(b Room) bool { return same(b, ir) && b.Rule == rm.Rule && b.Looked() }); i >= 0 {
					was = &before[i]
				}
				// A part the side before has no match for, where that side was
				// cut: it may not have been worked out there, not that the rule
				// had none (unless the rule is added).
				cut := beforeCut && !added[rm.Rule]
				var wasParts []roomPart
				if was != nil {
					wasParts = roomParts(*was)
				}
				var fresher, unsure []newPart
				for i, p := range parts {
					if !p.little {
						continue
					}
					j := slices.IndexFunc(wasParts, func(q roomPart) bool { return sameRoomPart(p, q) })
					switch {
					case j >= 0 && wasParts[j].little:
						continue
					case j < 0 && cut:
						unsure = append(unsure, newPart{Part: i, Was: j})
					default:
						fresher = append(fresher, newPart{Part: i, Was: j})
					}
				}
				if len(fresher) == 0 && len(unsure) == 0 {
					continue
				}
				// A row of the parts that are new alone; where every part is one
				// the side before didn't work out, a row that says so.
				unknown := len(fresher) == 0
				if unknown {
					fresher = unsure
				}
				fresh = true
				var others []string
				for _, k := range ir.CaughtBy {
					if !k.Noisy && k.Rule != rm.Rule && !slices.Contains(others, k.Rule) {
						others = append(others, k.Rule)
					}
				}
				c.Rooms = append(c.Rooms, CompareRoom{Incident: ir.ID, Start: ir.Start, Rule: rm.Rule, Before: was, BeforeCut: unknown, After: rm, Others: others, New: fresher})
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
	for _, r := range c.Rooms {
		if r.BeforeCut {
			t.NotKnown++
		} else {
			t.New++
		}
	}
	c.RoomCounts = t
	if c.Summary != nil {
		c.Summary.Rooms = t
	}
}

// LittleRoomNew is how many rows of rooms --fail-little-room fails the run
// on: a rule that still catches an incident with little room now that it
// didn't have before. A row whose room before wasn't worked out isn't
// counted, nor are the rooms that weren't looked at (cut for time or by the
// rules a backtest replays): what isn't known fails nothing.
func (c *Comparison) LittleRoomNew() int {
	if c.RoomCounts == nil {
		return 0
	}
	return c.RoomCounts.New
}

// RoomsFromRuleOnly strips from the rooms what came out of the history:
// how far a "for" or a number could go, what the value reached, how long a
// stretch held and when it began. What is left is what the rule says (its
// "for" and numbers, the one step tried) and the yes or no of a replay
// (whether that step still caught the incident), which is all a pull
// request's backtest through lapilli serve says of room. The rows are made
// and the tally counted from the whole rooms first, so call it after
// SetRooms.
func (c *Comparison) RoomsFromRuleOnly() {
	c.RoomsFromRule = true
	strip := func(r *Room) {
		if r.ByFor != nil {
			f := *r.ByFor
			f.Longest, f.Held, f.From = 0, 0, 0
			r.ByFor = &f
		}
		r.ByNumber = slices.Clone(r.ByNumber)
		for i := range r.ByNumber {
			r.ByNumber[i].Reached, r.ByNumber[i].Most = 0, 0
		}
		r.Labels = nil
	}
	rows := make([]CompareRoom, len(c.Rooms))
	for i, r := range c.Rooms {
		strip(&r.After)
		if r.Before != nil {
			b := *r.Before
			strip(&b)
			r.Before = &b
		}
		rows[i] = r
	}
	c.Rooms = rows
}

// ruleCell is a part of a room as a rule says it, with no word of what the
// history answered: the "for" or number it has, and whether the one step
// tried still catches the incident.
func ruleCell(rm Room, p roomPart) string {
	var own, step string
	var nextFor time.Duration
	var caught bool
	if p.byFor {
		own = "for " + Duration(rm.For)
		if rm.ByFor != nil {
			nextFor, caught = rm.ByFor.Next, rm.ByFor.NextCaught
		}
		step = Duration(nextFor)
		if nextFor == 0 {
			return own
		}
	} else if p.number != nil {
		return numberRuleCell(*p.number)
	}
	if caught {
		return own + ": " + step + " still catches"
	}
	return own + ": " + step + " misses"
}

// numberRuleCell is a number as a rule says it: "> 0.9: 1.08 misses".
func numberRuleCell(n RoomNumber) string { return numberRuleCellIn(english, n) }

// numberRuleCellIn is numberRuleCell said by say.
func numberRuleCellIn(say Say, n RoomNumber) string {
	own := Clean(n.Compared())
	if n.Next == 0 {
		return own
	}
	if n.NextCaught {
		return say("%s: %s still catches", own, Number(n.Next))
	}
	return say("%s: %s misses", own, Number(n.Next))
}

// cells are a row's cells, before and now, one for each part that is
// newly little, as the table writes them.
func (c *Comparison) roomRowCells(cell func(string) string, also func([]string) string, incident func(CompareRoom) string) [][]string {
	var rows [][]string
	for _, r := range c.Rooms {
		after := roomParts(r.After)
		var was []roomPart
		if r.Before != nil {
			was = roomParts(*r.Before)
		}
		for _, np := range r.New {
			if np.Part >= len(after) {
				continue
			}
			p := after[np.Part]
			before, now := "–", p.room
			if c.RoomsFromRule {
				now = ruleCell(r.After, p)
			}
			switch {
			case r.BeforeCut:
				before = "not worked out"
			case np.Was >= 0 && np.Was < len(was):
				before = was[np.Was].room
				if c.RoomsFromRule {
					before = ruleCell(*r.Before, was[np.Was])
				}
			}
			rows = append(rows, []string{incident(r), cell(r.Rule), cell(before), cell(now), also(r.Others)})
		}
	}
	return rows
}

// roomsClosing is the line that says how many incidents were looked at
// and how many had little room.
func (c *Comparison) roomsClosing(markdown bool) string {
	t := c.RoomCounts
	if t.Off {
		if markdown {
			return "Rooms are off in this serve (`--rooms=false`): none were looked at, and nothing here fails."
		}
		return "Rooms are off in this serve (--rooms=false): none were looked at, and nothing here fails."
	}
	s := fmt.Sprintf("Of %s the changed rules still catch, looked at for room: %d %s little room now, %d had little room before too (not listed).",
		plural(t.Looked, "incident", "incidents"), t.LittleNow, noun(t.LittleNow, "has", "have"), t.LittleBefore)
	if t.Over > 0 {
		s += fmt.Sprintf(" %s left out of the room: past the rules a backtest replays.", plural(t.Over, "rule was", "rules were"))
	}
	if t.NotKnown > 0 {
		s += fmt.Sprintf(" The room before the change wasn't worked out for %s above: whether it was little then isn't known.", plural(t.NotKnown, "row", "rows"))
	}
	if c.FailLittleRoom {
		switch {
		case t.New > 0:
			s += fmt.Sprintf(" This run fails (--fail-little-room): %s above have little room now that they didn't have before.", plural(t.New, "row", "rows"))
			if markdown {
				s = strings.Replace(s, "This run fails (--fail-little-room)", "**This run fails** (`--fail-little-room`)", 1)
			}
		default:
			s += " Nothing here fails (--fail-little-room)."
			if markdown {
				s = strings.Replace(s, "(--fail-little-room)", "(`--fail-little-room`)", 1)
			}
		}
		if t.Cut || t.Over > 0 {
			s += " What wasn't looked at for room fails nothing."
		}
	}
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
	if t.Off {
		_, err := fmt.Fprintln(w, c.roomsClosing(false))
		return err
	}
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
	_, err := fmt.Fprintln(w, c.roomsClosing(false))
	return err
}

// roomsMarkdown is the rooms as a part of the comment, folded in <details>
// past roomsFold rows.
func roomsMarkdown(c *Comparison) mdPart {
	closing := c.roomsClosing(true) + "\n\n"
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
	// Fifty rows at most: the rest is in the JSON.
	if len(rows) > roomsMostRows {
		foot = fmt.Sprintf("\n%d more in the JSON (`rooms`).\n", len(rows)-roomsMostRows) + strings.TrimPrefix(foot, "\n")
		rows = rows[:roomsMostRows]
	}
	part := mdPart{head: head, foot: foot, noun: "rows of rooms"}
	for _, r := range rows {
		part.rows = append(part.rows, mdRow(r))
	}
	return part
}
