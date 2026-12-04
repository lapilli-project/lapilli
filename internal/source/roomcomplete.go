package source

import (
	"lapilli.dev/internal/verdict"
)

// RoomsComplete are those of rooms that were looked at whole (Room.Whole),
// as Rooms looks at a rule: by its "for" and by each number it reads or
// replays. A run that was cut short (the bounds, the time, a question
// failing) may have asked the "for" of every incident of a window and not yet
// all its numbers: such a room's little room would be judged by what was
// asked alone.
func RoomsComplete(rooms []verdict.Room) []verdict.Room {
	var out []verdict.Room
	for _, rm := range rooms {
		if rm.ByFor != nil && rm.Whole {
			out = append(out, rm)
		}
	}
	return out
}
