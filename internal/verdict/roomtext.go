package verdict

import (
	"fmt"
	"io"
	"slices"
)

// roomPart is how far a rule could go in one respect: by one of its
// numbers or by its "for", as a table says it. Held is what the table
// shows beside it, room how far the rule could go, little whether that is
// little.
type roomPart struct {
	number *RoomNumber // the number it is of; nil for the "for"
	byFor  bool
	held   string
	room   string
	little bool
}

// roomParts are a room's parts, a part for each number looked at, then one
// for the "for": what was held, and how far the rule could go.
func roomParts(rm Room) []roomPart { return roomPartsIn(english, rm) }

// roomPartsIn is roomParts said by say.
func roomPartsIn(say Say, rm Room) []roomPart {
	var out []roomPart
	for i := range rm.ByNumber {
		n := rm.ByNumber[i]
		room := say("%s → %s at most", Clean(n.Compared()), Number(n.Most))
		held := say("reached %s", Number(n.Reached))
		switch {
		case n.Replayed:
			// No values were read: only the step tried, as a rule says it.
			room, held = numberRuleCellIn(say, n), "–"
		case n.None():
			room = say("%s, none stricter", Clean(n.Compared()))
		case n.NextMissed():
			room = say("%s → %s at most, but %s misses", Clean(n.Compared()), Number(n.Most), Number(n.Next))
		}
		out = append(out, roomPart{number: &rm.ByNumber[i], held: held, room: room, little: n.Little()})
	}
	if f := rm.ByFor; f != nil {
		held := "–"
		if f.Held > 0 {
			held = say("held|%s from %s", Duration(f.Held), Delay(f.From))
		}
		room := say("for %s → %s at most", Duration(rm.For), Duration(f.Longest))
		switch {
		case f.Capped:
			room = say("for %s, none longer tried", Duration(rm.For))
		case f.None(rm.For):
			room = say("for %s, none longer", Duration(rm.For))
		case f.NextMissed(rm.For):
			room = say("for %s → %s at most, but %s misses", Duration(rm.For), Duration(f.Longest), Duration(f.Next))
		}
		out = append(out, roomPart{byFor: true, held: held, room: room, little: f.Little(rm.For)})
	}
	return out
}

// roomRows are the rows of a table of rooms, a row for each part of each
// room. With mark, a row whose room is little says so. A rule's incident is
// in the first cell with withIncident.
func roomRows(rooms []Room, withIncident, mark bool) [][]string {
	return roomRowsIn(english, rooms, withIncident, mark)
}

// roomRowsIn is roomRows said by say.
func roomRowsIn(say Say, rooms []Room, withIncident, mark bool) [][]string {
	header := []string{say("INCIDENT"), say("RULE"), say("HELD"), say("ROOM")}
	if !withIncident {
		header = header[1:]
	}
	rows := [][]string{header}
	for _, rm := range rooms {
		for _, p := range roomPartsIn(say, rm) {
			room := p.room
			if mark && p.little {
				room = say("%s (little room)", room)
			}
			row := []string{Clean(rm.Incident), Clean(rm.Rule), p.held, room}
			if !withIncident {
				row = row[1:]
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// roomsOf are the rooms of one incident, by id and start.
func (r *Report) roomsOf(in IncidentResult) []Room {
	var out []Room
	for _, rm := range r.Rooms {
		if rm.Incident == in.ID && rm.Start.Equal(in.Start) && rm.Looked() {
			out = append(out, rm)
		}
	}
	return out
}

// roomTable writes the incidents caught barely, each with the rooms of the
// rules that caught it, and how many caught incidents were looked at.
func roomTable(w io.Writer, r *Report) error { return roomTableIn(w, english, r) }

// roomTableIn is roomTable said by say.
func roomTableIn(w io.Writer, say Say, r *Report) error {
	looked, barely := 0, 0
	for _, in := range r.Incidents {
		if len(r.roomsOf(in)) == 0 {
			continue
		}
		looked++
		if r.Barely(in) {
			barely++
		}
	}
	if looked == 0 && r.RoomsCut {
		return nil // the cut line says it
	}
	if looked == 0 {
		fmt.Fprintln(w, "\n"+say("No caught incident was looked at for room: the rules that caught them were noisy, couldn't be replayed, or were judged from what was recorded."))
		return nil
	}
	if barely == 0 {
		fmt.Fprintln(w)
	} else {
		fmt.Fprintln(w, "\n"+say("Caught barely: each rule that caught these would have missed them with its \"for\" one step longer (%s) or a number a fifth stricter.", forSteps()))
		if err := writeTable(w, roomRowsIn(say, r.RoomsBarely(), true, false)); err != nil {
			return err
		}
	}
	switch {
	case looked == 1 && barely == 1:
		fmt.Fprintln(w, say("Of %d caught incident looked at for room, %d was caught barely.", looked, barely))
	case looked == 1:
		fmt.Fprintln(w, say("Of %d caught incident looked at for room, %d were caught barely.", looked, barely))
	case barely == 1:
		fmt.Fprintln(w, say("Of %d caught incidents looked at for room, %d was caught barely.", looked, barely))
	default:
		fmt.Fprintln(w, say("Of %d caught incidents looked at for room, %d were caught barely.", looked, barely))
	}
	return nil
}

// roomLines writes the room of each rule that caught one incident, with
// little room marked.
func roomLines(w io.Writer, rooms []Room, barely, cut bool) error {
	if cut {
		fmt.Fprintln(w, "\nThe room in the catch wasn't worked out in time.")
	}
	rooms = slices.DeleteFunc(slices.Clone(rooms), func(rm Room) bool { return !rm.Looked() })
	if len(rooms) == 0 {
		return nil
	}
	if barely {
		fmt.Fprintln(w, "\nCaught barely: every rule that caught it has little room.")
	}
	fmt.Fprintf(w, "\nRoom in the catch: how far each rule that caught it could have changed and still caught it. Little room is a \"for\" one step longer (%s) or a number a fifth stricter that would have missed it.\n", forSteps())
	return writeTable(w, roomRows(rooms, false, true))
}

func forSteps() string {
	s := ""
	for i, d := range ForSteps {
		if i > 0 {
			s += ", "
		}
		s += Duration(d)
	}
	return s
}
