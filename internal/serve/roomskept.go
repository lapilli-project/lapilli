package serve

import (
	"context"
	"encoding/json"
	"fmt"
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

// mergeRooms are the rooms kept for a week, older, with the incidents in
// drop taken away (those gone, or looked at again), and of newer, those of the
// incidents older has none for, or all of them, as they were just worked out:
// newer takes the place of older for an incident it has. In rep's order of
// incidents.
func mergeRooms(older, newer []verdict.Room, drop map[string]bool, rep *verdict.Report) []verdict.Room {
	has := map[string]bool{}
	for _, rm := range newer {
		has[rm.Incident] = true
	}
	out := slices.DeleteFunc(slices.Clone(older), func(rm verdict.Room) bool { return drop[rm.Incident] || has[rm.Incident] })
	return byIncidentRooms(append(out, newer...), rep)
}

// roomsTodo says a week's rooms were worked out cut short (or not at all, for
// a question failing or the time running out): it is caught up again once
// the backoff has passed, an hour, then two, four, up to a day.
type roomsTodo struct {
	At    int64 `json:"at"`
	Tries int   `json:"tries"`
}

func (x roomsTodo) due(now time.Time) bool {
	return now.Unix() >= x.At+int64(min(time.Hour<<min(max(x.Tries-1, 0), 5), 24*time.Hour)/time.Second)
}

func roomsTodoKey(w int64) string { return "rooms-todo:" + fmt.Sprint(w) }

func (s *Server) roomsTodo(ctx context.Context, w int64) (x roomsTodo, ok bool, err error) {
	v, err := s.l.Meta(ctx, roomsTodoKey(w))
	if err != nil || v == "" {
		return x, false, err
	}
	if json.Unmarshal([]byte(v), &x) != nil {
		return roomsTodo{}, true, nil // due: it doesn't read
	}
	return x, true, nil
}

func (s *Server) setRoomsTodo(ctx context.Context, w int64, x *roomsTodo) error {
	if x == nil {
		return s.l.SetMeta(ctx, roomsTodoKey(w), "")
	}
	b, err := json.Marshal(x)
	if err != nil {
		return err
	}
	return s.l.SetMeta(ctx, roomsTodoKey(w), string(b))
}

// dropRooms takes away the rooms kept for a week, with that it is to be
// worked out again: rooms are off, and the week was worked again without them.
func (s *Server) dropRooms(ctx context.Context, from time.Time, w int64) error {
	if err := s.l.DeleteResults(ctx, "rooms", from); err != nil {
		return err
	}
	return s.setRoomsTodo(ctx, w, nil)
}

// keepRoomsWeek keeps a week's rooms, in place of those kept before; when
// they were worked out cut short, the week is marked to be caught up again
// after a backoff, as tries before it (hadTodo) say, and otherwise unmarked.
func (s *Server) keepRoomsWeek(ctx context.Context, from, to time.Time, w int64, rooms []verdict.Room, incomplete bool, before roomsTodo, hadTodo bool) error {
	if err := s.keepRooms(ctx, from, to, rooms); err != nil {
		return err
	}
	if !incomplete {
		return s.setRoomsTodo(ctx, w, nil)
	}
	x := roomsTodo{At: s.now().Unix(), Tries: 1}
	if hadTodo {
		x.Tries = before.Tries + 1
	}
	return s.setRoomsTodo(ctx, w, &x)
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
// of its rooms: true when each rule that caught it, the noisy ones apart,
// was looked at and has little room; false when one that was looked at has
// room (a small change may well leave it caught); nil when that can't be
// said: none was looked at, or one that caught it wasn't.
func caughtBarely(caught []verdict.Catch, rooms []verdict.Room) *bool {
	any, unlooked, roomy := false, false, false
	for _, c := range caught {
		if c.Noisy {
			continue
		}
		any = true
		i := slices.IndexFunc(rooms, func(rm verdict.Room) bool { return rm.Rule == c.Rule && rm.Looked() })
		switch {
		case i < 0:
			unlooked = true
		case !rooms[i].Little:
			roomy = true
		}
	}
	if !any || !roomy && unlooked {
		return nil
	}
	b := !roomy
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
