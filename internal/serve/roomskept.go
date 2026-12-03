package serve

import (
	"context"
	"slices"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// How much room the catches of a week had (docs/design/room.md) is worked
// out with the weekly digest, beside the near misses, and kept as the week's
// "rooms" result: of each incident caught, as the rules stood, how far each
// rule that caught it could have changed and still caught it. A rule's page,
// an incident's and the incidents list read it from there; none asks the
// history. --rooms=false works none out and shows none.

// keepRooms keeps a week's rooms, in place of those kept for it before.
func (s *Server) keepRooms(ctx context.Context, from, to time.Time, rooms []verdict.Room) error {
	return s.l.ReplaceResult(ctx, "rooms", s.now(), from, to, orNoneOf(rooms))
}

// addNewRooms is kept, and of rooms, those of the incidents kept has none
// for, in rep's order of incidents; added says whether there were any.
func addNewRooms(kept, rooms []verdict.Room, rep *verdict.Report) (out []verdict.Room, added bool) {
	had := map[string]bool{}
	for _, rm := range kept {
		had[rm.Incident] = true
	}
	out = slices.Clone(kept)
	for _, rm := range rooms {
		if !had[rm.Incident] {
			out, added = append(out, rm), true
		}
	}
	return byIncidentRooms(out, rep), added
}

// byIncidentRooms orders rooms as rep orders their incidents, the rules of
// one as they were.
func byIncidentRooms(rooms []verdict.Room, rep *verdict.Report) []verdict.Room {
	order := map[string]int{}
	for i, ir := range rep.Incidents {
		order[ir.ID] = i
	}
	slices.SortStableFunc(rooms, func(a, b verdict.Room) int { return order[a.Incident] - order[b.Incident] })
	return rooms
}

// keptRooms are the rooms a week's result holds; none when it doesn't decode.
func (s *Server) keptRooms(r ledger.Result) []verdict.Room {
	var rooms []verdict.Room
	if !s.decodeKept(r, &rooms) {
		return nil
	}
	return rooms
}

// roomsKept are the rooms kept for the twelve weeks, by incident: for each
// incident, those of the week last worked out for it, as nearMisses reads
// the near misses. None with --rooms=false.
func (s *Server) roomsKept(ctx context.Context) (map[string][]verdict.Room, error) {
	out := map[string][]verdict.Room{}
	if s.cfg.NoRooms {
		return out, nil
	}
	rs, err := s.l.ByPeriod(ctx, "rooms", s.l.Midnight(ledger.Week(s.l.Day(s.now()))-7*weeks))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range rs { // the latest week first
		got := map[string]bool{}
		for _, rm := range s.keptRooms(r) {
			if !seen[rm.Incident] {
				out[rm.Incident] = append(out[rm.Incident], rm)
				got[rm.Incident] = true
			}
		}
		for id := range got {
			seen[id] = true
		}
	}
	return out, nil
}

// caughtBarely says whether an incident was caught barely by what was kept
// of its rooms: each rule that caught it, other than noisy rules, was looked
// at and has little room (verdict.Report.Barely). nil when it wasn't looked
// at: nothing is kept for it, or it wasn't caught by a rule that isn't noisy.
func caughtBarely(caught []verdict.Catch, rooms []verdict.Room) *bool {
	if len(rooms) == 0 {
		return nil
	}
	any := false
	for _, c := range caught {
		any = any || !c.Noisy
	}
	if !any {
		return nil
	}
	rep := verdict.Report{Rooms: rooms}
	// The kept rooms don't say when their incident started, which a report
	// matches them by: they are of the one incident asked about.
	ir := verdict.IncidentResult{CaughtBy: caught}
	if len(rooms) > 0 {
		ir.ID, ir.Start = rooms[0].Incident, rooms[0].Start
	}
	b := rep.Barely(ir)
	return &b
}

// roomLinesOf are the lines of each of rooms, as the backtest of an incident
// has them (roomTexts).
func roomLinesOf(l string, rooms []verdict.Room) []roomLine {
	var out []roomLine
	for _, rm := range rooms {
		if rm.Looked() {
			out = append(out, roomTexts(l, rm)...)
		}
	}
	return out
}

// roomName is an incident a rule caught with little room: the incident, and
// each way its room was little, as the page says them.
type roomName struct {
	Incident string
	Lines    []roomLine
}

// roomsOf are the rooms kept for what a rule caught, from the weeks from
// from on, as roomsKept reads them: for each incident it caught that was
// looked at, the week last worked out for it. None with --rooms=false.
func (s *Server) roomsOf(ctx context.Context, rule string, from time.Time) ([]verdict.Room, error) {
	if s.cfg.NoRooms {
		return nil, nil
	}
	rs, err := s.l.ByPeriod(ctx, "rooms", from)
	if err != nil {
		return nil, err
	}
	seen, out := map[string]bool{}, []verdict.Room(nil)
	for _, r := range rs { // the latest week first, as roomsKept reads them
		got := map[string]bool{}
		for _, rm := range s.keptRooms(r) {
			if seen[rm.Incident] {
				continue
			}
			got[rm.Incident] = true
			if rm.Rule == rule && rm.Looked() {
				out = append(out, rm)
			}
		}
		for id := range got {
			seen[id] = true
		}
	}
	return out, nil
}

// littleRooms are, of rooms, the incidents caught with little room, each
// with its room, as a rule's page says it.
func littleRooms(l string, rooms []verdict.Room) []roomName {
	var out []roomName
	for _, rm := range rooms {
		if rm.Little {
			out = append(out, roomName{Incident: rm.Incident, Lines: roomTexts(l, rm)})
		}
	}
	return out
}
