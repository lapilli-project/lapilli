package verdict

import (
	"fmt"
	"io"
	"slices"
)

// roomRows are the rows of a table of rooms, a row for each number looked
// at, then one for the "for": what was held, and how far the rule could go.
// With mark, a row whose room is little says so. A rule's incident is in
// the first cell with withIncident.
func roomRows(rooms []Room, withIncident, mark bool) [][]string {
	header := []string{"INCIDENT", "RULE", "HELD", "ROOM"}
	if !withIncident {
		header = header[1:]
	}
	rows := [][]string{header}
	add := func(rm Room, held, room string, little bool) {
		if mark && little {
			room += " (little room)"
		}
		row := []string{Clean(rm.Incident), Clean(rm.Rule), held, room}
		if !withIncident {
			row = row[1:]
		}
		rows = append(rows, row)
	}
	for _, rm := range rooms {
		for _, n := range rm.ByNumber {
			room := Clean(n.Compared()) + " → " + Number(n.Most) + " at most"
			switch {
			case n.None():
				room = Clean(n.Compared()) + ", none stricter"
			case n.NextMissed():
				room += ", but " + Number(n.Next) + " misses"
			}
			add(rm, "reached "+Number(n.Reached), room, n.Little())
		}
		if f := rm.ByFor; f != nil {
			held := "–"
			if f.Held > 0 {
				held = Duration(f.Held) + " from " + Delay(f.From)
			}
			room := "for " + Duration(rm.For) + " → " + Duration(f.Longest) + " at most"
			switch {
			case f.None(rm.For):
				room = "for " + Duration(rm.For) + ", none longer"
			case f.NextMissed(rm.For):
				room += ", but " + Duration(f.Next) + " misses"
			}
			add(rm, held, room, f.Little(rm.For))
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
func roomTable(w io.Writer, r *Report) error {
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
		fmt.Fprintln(w, "\nNo caught incident was looked at for room: the rules that caught them were noisy, couldn't be replayed, or were judged from what was recorded.")
		return nil
	}
	if barely == 0 {
		fmt.Fprintln(w)
	} else {
		fmt.Fprintf(w, "\nCaught barely: each rule that caught these would have missed them with its \"for\" one step longer (%s) or a number a fifth stricter.\n", forSteps())
		if err := writeTable(w, roomRows(r.RoomsBarely(), true, false)); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "Of %s looked at for room, %d %s caught barely.\n", plural(looked, "caught incident", "caught incidents"), barely, noun(barely, "was", "were"))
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
