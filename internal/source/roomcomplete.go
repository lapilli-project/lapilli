package source

import (
	"slices"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// RoomsComplete are those of rooms that were looked at whole, as Rooms looks
// at a rule: by its "for" and by each number it reads. A run that was cut
// short (the bounds, the time, a question failing) may have asked the "for"
// of every incident of a window and not yet its numbers: such a room's
// little room would be judged by its "for" alone. versions are the rules as
// they stood, as Rooms was given them; a room's rule is that in effect when
// its incident started (Room.Start).
func RoomsComplete(versions []replay.Version, rooms []verdict.Room) []verdict.Room {
	var out []verdict.Room
	for _, rm := range rooms {
		if rm.ByFor == nil {
			continue
		}
		if len(rm.ByNumber) == 0 && roomReadsNumbers(versions, rm) {
			continue
		}
		out = append(out, rm)
	}
	return out
}

// roomReadsNumbers says whether the rule of a room has a number whose room
// is looked at, read or replayed.
func roomReadsNumbers(versions []replay.Version, rm verdict.Room) bool {
	if len(versions) == 0 {
		return false
	}
	v := 0
	for i, ver := range versions {
		if !ver.From.After(rm.Start) {
			v = i
		}
	}
	i := slices.IndexFunc(versions[v].Rules, func(r rules.Rule) bool { return r.Name == rm.Rule })
	return i >= 0 && len(roomBounds(versions[v].Rules[i]))+len(roomReplayed(versions[v].Rules[i])) > 0
}
