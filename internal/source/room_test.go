package source

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// roomy answers a value's name with its value each step, and "name > n" with
// the steps it held: "high" is 2 from 10:00 to 10:30 on the Tuesday;
// "edge" 0.91 from 10:00 to 10:06 on the Tuesday and on the Wednesday;
// everything else 0.1.
type roomy struct{ asked atomic.Int64 }

func (h *roomy) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.asked.Add(1)
	tue, wed := t0.Add(24*time.Hour), t0.Add(48*time.Hour)
	in := func(t, from time.Time, d time.Duration) bool { return !t.Before(from) && t.Before(from.Add(d)) }
	f := strings.Fields(expr)
	value := func(t time.Time) float64 {
		switch f[0] {
		case "high":
			if in(t, tue.Add(10*time.Hour), 30*time.Minute) {
				return 2
			}
		case "edge":
			if in(t, tue.Add(10*time.Hour), 6*time.Minute) || in(t, wed.Add(10*time.Hour), 6*time.Minute) {
				return 0.91
			}
		}
		return 0.1
	}
	s := prom.Series{Labels: map[string]string{"__name__": f[0], "service": "checkout"}}
	for t := start; !t.After(end); t = t.Add(step) {
		v := value(t)
		if len(f) == 3 {
			n, _ := strconv.ParseFloat(f[2], 64)
			if !(rules.Bound{Op: f[1], Value: n}).Holds(v) {
				continue
			}
		}
		s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{s}, nil
}

func TestRooms(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue, wed := t0.Add(24*time.Hour), t0.Add(48*time.Hour)
	rs := []rules.Rule{
		{Name: "High", Expr: "high > 0.9", For: 5 * time.Minute},
		{Name: "Edge", Expr: "edge > 0.9", For: 5 * time.Minute},
		{Name: "Quiet", Expr: "quiet > 0.9", For: 5 * time.Minute},                                                 // never fired
		{Name: "Search", Expr: "high > 0.9", For: 5 * time.Minute, Labels: map[string]string{"service": "search"}}, // another service's
	}
	incs := []incident.Incident{
		{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}},
		{ID: "INC-2", Start: wed.Add(10 * time.Hour), End: wed.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}},
		{ID: "INC-3", Start: wed.Add(20 * time.Hour), Labels: incident.Labels{"service": {"checkout"}}}, // nothing caught it
	}
	h := &roomy{}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), h, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)
	if len(rep.Incidents[0].CaughtBy) != 2 || len(rep.Incidents[1].CaughtBy) != 1 || !rep.Incidents[2].Missed() {
		t.Fatalf("caught: %+v", rep.Incidents)
	}
	h.asked.Store(0)
	rooms, done, err := Rooms(context.Background(), h, versions, rep, o, time.Minute, 4)
	if !done || err != nil || len(rooms) != 3 {
		t.Fatalf("%v %v: %d rooms: %+v", done, err, len(rooms), rooms)
	}
	// INC-1's: Edge, then High, by name; INC-2's: Edge.
	by := func(i int) string { return rooms[i].Incident + " " + rooms[i].Rule }
	if by(0) != "INC-1 Edge" || by(1) != "INC-1 High" || by(2) != "INC-2 Edge" {
		t.Fatalf("rooms %s, %s, %s", by(0), by(1), by(2))
	}
	// High held 2 for 30m: a "for" up to 29m, the last evaluation that
	// held, and 1.99 as the number.
	h1 := rooms[1]
	if h1.For != 5*time.Minute || h1.ByFor == nil || h1.ByFor.Longest != 29*time.Minute || h1.ByFor.Held != 30*time.Minute || h1.ByFor.From != 0 ||
		len(h1.ByNumber) != 1 || h1.ByNumber[0].Most != 1.99 || h1.ByNumber[0].Reached != 2 || h1.Little || h1.Labels["service"] != "checkout" {
		t.Errorf("High: %+v %+v %+v", h1, h1.ByFor, h1.ByNumber)
	}
	// Edge held 0.91 for 6m: a "for" of 5m, no longer, and no number
	// stricter than its own.
	e1, e2 := rooms[0], rooms[2]
	for _, e := range []verdict.Room{e1, e2} {
		if e.ByFor == nil || e.ByFor.Longest != 5*time.Minute || e.ByFor.Held != 6*time.Minute || len(e.ByNumber) != 1 || e.ByNumber[0].Most != 0.9 || !e.Little {
			t.Errorf("Edge: %+v %+v %+v", e, e.ByFor, e.ByNumber)
		}
	}
	// INC-1 has a rule with room, INC-2 none.
	if rep.Rooms = rooms; rep.Barely(rep.Incidents[0]) || !rep.Barely(rep.Incidents[1]) || rep.Barely(rep.Incidents[2]) {
		t.Errorf("caught barely: %v %v %v", rep.Barely(rep.Incidents[0]), rep.Barely(rep.Incidents[1]), rep.Barely(rep.Incidents[2]))
	}

	// A noisy rule isn't looked at, nor is an incident only it caught.
	for i := range rep.Rules {
		if rep.Rules[i].Rule == "Edge" {
			rep.Rules[i].Noisy = true
		}
	}
	rep.Incidents[0].CaughtBy[0].Noisy = rep.Incidents[0].CaughtBy[0].Rule == "Edge"
	rep.Incidents[0].CaughtBy[1].Noisy = rep.Incidents[0].CaughtBy[1].Rule == "Edge"
	rep.Incidents[1].CaughtBy[0].Noisy = true
	rooms, done, _ = Rooms(context.Background(), h, versions, rep, o, time.Minute, 4)
	if !done || len(rooms) != 1 || rooms[0].Rule != "High" {
		t.Errorf("noisy: %v %+v", done, rooms)
	}
	// A rule that couldn't be replayed, or that shares its name, isn't looked at.
	for i := range rep.Rules {
		rep.Rules[i].Noisy = false
	}
	rep.Incidents[0].CaughtBy[0].Noisy, rep.Incidents[0].CaughtBy[1].Noisy = false, false
	shared := []replay.Version{{Rules: append(append([]rules.Rule{}, rs...), rules.Rule{Name: "High", Expr: "high > 0.8", For: time.Minute})}}
	rooms, _, _ = Rooms(context.Background(), h, shared, rep, o, time.Minute, 4)
	for _, rm := range rooms {
		if rm.Rule == "High" {
			t.Errorf("shared name: %+v", rm)
		}
	}
	// With no number to read, a rule is looked at by its "for" alone, none
	// as it is.
	bare := []rules.Rule{{Name: "High", Expr: "high"}, {Name: "Edge", Expr: "edge"}}
	rooms, done, _ = Rooms(context.Background(), h, []replay.Version{{Rules: bare}}, rep, o, time.Minute, 4)
	if !done || len(rooms) != 2 {
		t.Fatalf("bare: %v %+v", done, rooms)
	}
	for _, rm := range rooms {
		if rm.ByFor == nil || len(rm.ByNumber) != 0 || rm.ByFor.Longest != 0 {
			t.Errorf("bare: %+v %+v", rm, rm.ByFor)
		}
	}
	// Past the rule's week: not looked at.
	long := []rules.Rule{{Name: "High", Expr: "high > 0.9", For: 8 * 24 * time.Hour}, {Name: "Edge", Expr: "edge > 0.9", For: -time.Second}}
	if rooms, _, _ = Rooms(context.Background(), h, []replay.Version{{Rules: long}}, rep, o, time.Minute, 4); len(rooms) != 0 {
		t.Errorf("long: %+v", rooms)
	}

	// Out of time, it says what it found: nothing, but asked, and cut.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if rooms, done, _ := Rooms(ctx, h, versions, rep, o, time.Minute, 4); len(rooms) != 0 || rooms == nil || done {
		t.Errorf("cancelled: %v %#v", done, rooms)
	}
}

// Out of questions, it stops asking, and says so; the rooms it did find
// are kept.
func TestRoomsBounds(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	rs := []rules.Rule{{Name: "High", Expr: "high > 0.9", For: 5 * time.Minute}}
	incs := []incident.Incident{{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}}}
	h := &roomy{}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), h, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)
	// The questions: the stretches the condition held, a replay with the
	// longest "for", and the values.
	h.asked.Store(0)
	if _, done, _ := Rooms(context.Background(), h, versions, rep, o, time.Minute, 1); !done {
		t.Fatal("not done")
	}
	asked := h.asked.Load()
	if asked < 3 {
		t.Fatalf("asked %d questions", asked)
	}
	defer func(was int64) { roomAsks = was }(roomAsks)
	roomAsks = asked - 1
	h.asked.Store(0)
	rooms, done, _ := Rooms(context.Background(), h, versions, rep, o, time.Minute, 1)
	if done || h.asked.Load() > asked-1 || len(rooms) > 1 {
		t.Errorf("bounded: done %v, asked %d of %d: %+v", done, h.asked.Load(), asked-1, rooms)
	}
	for _, rm := range rooms {
		if rm.ByFor == nil && len(rm.ByNumber) == 0 {
			t.Errorf("empty room kept: %+v", rm)
		}
	}
}

// Only the first twenty incidents a rule that isn't noisy caught are looked
// at, and the first five such rules of each.
func TestRoomLookedAt(t *testing.T) {
	rep := &verdict.Report{}
	for i := range 25 {
		ir := verdict.IncidentResult{Incident: incident.Incident{ID: "INC-" + strconv.Itoa(i), Start: t0.Add(time.Duration(i) * time.Hour)}}
		switch {
		case i == 2:
			// missed
		case i == 3:
			ir.CaughtBy = []verdict.Catch{{Rule: "N", Noisy: true}}
		default:
			ir.CaughtBy = []verdict.Catch{{Rule: "A"}}
		}
		rep.Incidents = append(rep.Incidents, ir)
	}
	got := RoomLookedAt(rep)
	if len(got) != roomIncidents || got[2].ID != "INC-4" || got[len(got)-1].ID != "INC-21" {
		t.Errorf("%d incidents looked at, ending with %s: %v", len(got), got[len(got)-1].ID, got[2].ID)
	}
}

// podded answers "pods" with two series of one service: pod a, holding all
// week, and pod b, from a minute before INC-1 to 14 minutes into it.
type podded struct{}

func (podded) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	tue := t0.Add(24 * time.Hour)
	b0 := tue.Add(10*time.Hour - time.Minute)
	a := prom.Series{Labels: map[string]string{"service": "checkout", "pod": "a"}}
	b := prom.Series{Labels: map[string]string{"service": "checkout", "pod": "b"}}
	for t := start; !t.After(end); t = t.Add(step) {
		a.Samples = append(a.Samples, prom.Sample{T: t, V: 1})
		if !t.Before(b0) && t.Before(b0.Add(15*time.Minute)) {
			b.Samples = append(b.Samples, prom.Sample{T: t, V: 1})
		}
	}
	if len(b.Samples) == 0 {
		return []prom.Series{a}, nil
	}
	return []prom.Series{a, b}, nil
}

// A stretch already holding where the history looked at begins is no
// stretch of the incident's: its "for" can't be told, and pod b, which
// caught it, is the room's.
func TestRoomsStartedHolding(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	rs := []rules.Rule{{Name: "Pods", Expr: "pods", For: 5 * time.Minute}}
	incs := []incident.Incident{{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(11*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}}}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), podded{}, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)
	if len(rep.Incidents[0].CaughtBy) != 1 {
		t.Fatalf("caught: %+v", rep.Incidents[0])
	}
	rooms, done, err := Rooms(context.Background(), podded{}, versions, rep, o, time.Minute, 1)
	if !done || err != nil || len(rooms) != 1 {
		t.Fatalf("%v %v %+v", done, err, rooms)
	}
	rm := rooms[0]
	if rm.ByFor == nil || rm.ByFor.Longest != 14*time.Minute || rm.ByFor.Held != 15*time.Minute || rm.ByFor.From != -time.Minute || rm.Labels["pod"] != "b" || rm.Little {
		t.Errorf("room: %+v %+v", rm, rm.ByFor)
	}
}

// Out of questions with a job left unsent, it says it wasn't all looked at.
func TestRoomsUnsent(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	rs := []rules.Rule{{Name: "High", Expr: "high > 0.9", For: 5 * time.Minute}, {Name: "Same", Expr: "high > 0.8", For: 5 * time.Minute}}
	incs := []incident.Incident{{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}}}
	h := &roomy{}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), h, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)
	// The questions one rule takes, as the budget: the other job, none is
	// asked for, and isn't sent.
	h.asked.Store(0)
	one := verdict.Report{Rules: rep.Rules, Incidents: rep.Incidents}
	Rooms(context.Background(), h, []replay.Version{{Rules: rs[:1]}}, &one, o, time.Minute, 1)
	defer func(was int64) { roomAsks = was }(roomAsks)
	roomAsks = h.asked.Load()
	rooms, done, _ := Rooms(context.Background(), h, versions, rep, o, time.Minute, 1)
	if done || rooms == nil {
		t.Errorf("unsent: %v %#v", done, rooms)
	}
}

// twoPods answers "pods" with pod a, holding from 30m before INC-1 to 20m
// into it, and pod b, from a minute before it to 7m into it.
type twoPods struct{}

func (twoPods) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	at := t0.Add(24*time.Hour + 10*time.Hour)
	series := func(pod string, from, to time.Duration) prom.Series {
		s := prom.Series{Labels: map[string]string{"service": "checkout", "pod": pod}}
		for t := at.Add(from); t.Before(at.Add(to)); t = t.Add(step) {
			if !t.Before(start) && !t.After(end) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
			}
		}
		return s
	}
	var out []prom.Series
	for _, s := range []prom.Series{series("a", -30*time.Minute, 20*time.Minute), series("b", -time.Minute, 7*time.Minute)} {
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// Room isn't monotonic: pod a's stretch, which began before the lead, takes a
// "for" of 49m, but a "for" of 10m, one step longer, catches nothing, and the
// room says so.
func TestRoomsNotMonotonic(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	at := t0.Add(24*time.Hour + 10*time.Hour)
	rs := []rules.Rule{{Name: "Pods", Expr: "pods", For: 5 * time.Minute, KeepFiringFor: 10 * time.Minute}}
	incs := []incident.Incident{{ID: "INC-1", Start: at, End: at.Add(30 * time.Minute), Labels: incident.Labels{"service": {"checkout"}}}}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), twoPods{}, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)
	if len(rep.Incidents[0].CaughtBy) != 1 {
		t.Fatalf("caught: %+v", rep.Incidents[0])
	}
	rooms, done, err := Rooms(context.Background(), twoPods{}, versions, rep, o, time.Minute, 1)
	if !done || err != nil || len(rooms) != 1 {
		t.Fatalf("%v %v %+v", done, err, rooms)
	}
	rm := rooms[0]
	if rm.ByFor == nil || rm.ByFor.Longest != 49*time.Minute || rm.ByFor.Next != 10*time.Minute || rm.ByFor.NextCaught || !rm.Little || !rm.ByFor.NextMissed(rm.For) {
		t.Errorf("room: %+v %+v", rm, rm.ByFor)
	}
}

// RoomsOf looks at the rules it is given alone, and the incidents a rule
// among them caught: a rule left out isn't looked at, though it caught the
// same incident.
func TestRoomsOfOnly(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue, wed := t0.Add(24*time.Hour), t0.Add(48*time.Hour)
	rs := []rules.Rule{
		{Name: "High", Expr: "high > 0.9", For: 5 * time.Minute},
		{Name: "Edge", Expr: "edge > 0.9", For: 5 * time.Minute},
	}
	incs := []incident.Incident{
		{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}},
		{ID: "INC-2", Start: wed.Add(10 * time.Hour), End: wed.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}},
	}
	h := &roomy{}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), h, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)

	rooms, done, err := RoomsOf(context.Background(), h, versions, rep, o, time.Minute, 4, RoomOptions{Only: map[string]bool{"High": true}})
	if !done || err != nil || len(rooms) != 1 || rooms[0].Rule != "High" || rooms[0].Incident != "INC-1" {
		t.Fatalf("only High: %v %v %+v", done, err, rooms)
	}
	// INC-2 was caught by Edge alone: with Only Edge, it is looked at, and
	// INC-1 as well.
	rooms, _, _ = RoomsOf(context.Background(), h, versions, rep, o, time.Minute, 4, RoomOptions{Only: map[string]bool{"Edge": true}})
	if len(rooms) != 2 || rooms[0].Rule != "Edge" || rooms[1].Rule != "Edge" {
		t.Errorf("only Edge: %+v", rooms)
	}
	// Pairs are the rules and incidents looked at, and no others.
	pair := map[RoomPair]bool{{ID: "INC-1", Start: incs[0].Start, Rule: "Edge"}: true}
	rooms, _, _ = RoomsOf(context.Background(), h, versions, rep, o, time.Minute, 4, RoomOptions{Pairs: pair})
	if len(rooms) != 1 || rooms[0].Rule != "Edge" || rooms[0].Incident != "INC-1" {
		t.Errorf("pairs: %+v", rooms)
	}
	// The incidents given are the ones looked at: not the first twenty.
	rooms, _, _ = RoomsOf(context.Background(), h, versions, rep, o, time.Minute, 4, RoomOptions{Incidents: rep.Incidents[1:]})
	if len(rooms) != 1 || rooms[0].Incident != "INC-2" {
		t.Errorf("only INC-2: %+v", rooms)
	}
	rooms, done, _ = RoomsOf(context.Background(), h, versions, rep, o, time.Minute, 4, RoomOptions{Incidents: []verdict.IncidentResult{}})
	if !done || len(rooms) != 0 {
		t.Errorf("no incidents: %v %+v", done, rooms)
	}
}

// CompareRooms looks at the rules that differ, after the change and, for
// the same incidents, before it.
func TestCompareRooms(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	before := []rules.Rule{{Name: "High", Expr: "high > 0.9", For: 5 * time.Minute}}
	after := []rules.Rule{{Name: "High", Expr: "high > 0.9", For: 25 * time.Minute}}
	same := []rules.Rule{{Name: "Edge", Expr: "edge > 0.9", For: 5 * time.Minute}}
	incs := []incident.Incident{
		{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}},
	}
	h := &roomy{}
	judge := func(rs []rules.Rule) *verdict.Report {
		_, fs := replay.Run(context.Background(), h, []replay.Version{{Rules: rs}}, o.From, o.To, time.Minute, 4)
		return verdict.Judge(rs, fs, incs, o)
	}
	c := verdict.Compare(judge(append(slices.Clone(same), before...)), judge(append(slices.Clone(same), after...)), []string{"High", "High"}, 1)
	c.Summarize(true)
	// A rule replayed for a recording rule that differs is looked at too: the
	// change affects it, which is what a comparison is about.
	c.Rules[0].ByRecording = true
	done, err := CompareRooms(context.Background(), h, []replay.Version{{Rules: before}}, []replay.Version{{Rules: after}}, c, o, o, time.Minute, 4)
	if !done || err != nil || c.RoomCounts == nil || c.RoomCounts.Looked != 1 || c.RoomCounts.LittleNow != 1 || len(c.Rooms) != 1 {
		t.Fatalf("%v %v: %+v %+v", done, err, c.RoomCounts, c.Rooms)
	}
	r := c.Rooms[0]
	// Held 30m: 5m had up to 29m, 25m has 29m, little as the next step,
	// 30m, misses.
	if r.Rule != "High" || r.Before == nil || r.Before.ByFor.Longest != 29*time.Minute || r.Before.Little || r.After.ByFor.Longest != 29*time.Minute || !r.After.Little ||
		len(r.Others) != 1 || r.Others[0] != "Edge" { // Edge, left alone, caught it too
		t.Errorf("row: %+v before %+v after %+v", r, r.Before, r.After)
	}
}

// forSpans records how far back and long each query reached, to see which "for"
// a rule was replayed with.
type forSpans struct {
	roomy
	mu   sync.Mutex
	span []time.Duration
}

func (h *forSpans) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.mu.Lock()
	h.span = append(h.span, end.Sub(start))
	h.mu.Unlock()
	return h.roomy.QueryRange(ctx, expr, start, end, step)
}

// asked is how many queries were asked: a replay with another "for" asks
// the condition again, so a "for" not tried asks fewer.
func (h *forSpans) asked() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.span)
}

// With MaxFor, a rule whose next "for" step is past it isn't asked of the
// history with a longer "for", and has none longer; without it, it is.
func TestRoomsMaxFor(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	rs := []rules.Rule{{Name: "High", Expr: "high > 0.9", For: 5 * time.Minute}}
	incs := []incident.Incident{{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}}}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), &roomy{}, versions, o.From, o.To, time.Minute, 4)
	rep := verdict.Judge(rs, fs, incs, o)
	run := func(max time.Duration) (verdict.Room, int) {
		h := &forSpans{}
		rooms, done, err := RoomsOf(context.Background(), h, versions, rep, o, time.Minute, 1, RoomOptions{MaxFor: max})
		if !done || err != nil || len(rooms) != 1 || rooms[0].ByFor == nil {
			t.Fatalf("max %v: %v %v %+v", max, done, err, rooms)
		}
		return rooms[0], h.asked()
	}
	free, freeAsked := run(0)
	capped, cappedAsked := run(8 * time.Minute)
	if free.ByFor.Next != 10*time.Minute || free.ByFor.Longest <= 5*time.Minute {
		t.Fatalf("without a cap: %+v", free.ByFor)
	}
	if capped.ByFor.Next != 0 || capped.ByFor.Longest != capped.For || !capped.ByFor.None(capped.For) {
		t.Errorf("with a cap: %+v", capped.ByFor)
	}
	// A step not tried is not known: it is not little room, though nothing
	// longer was asked.
	if !capped.ByFor.Capped || capped.ByFor.Little(capped.For) || free.ByFor.Capped {
		t.Errorf("a \"for\" not tried past the cap: capped %+v, free %+v", capped.ByFor, free.ByFor)
	}
	if cappedAsked >= freeAsked {
		t.Errorf("the history was asked %d times with a cap, as often as without (%d): a longer \"for\" was replayed", cappedAsked, freeAsked)
	}
	// A cap the next step is within changes nothing.
	same, _ := run(10 * time.Minute)
	if same.ByFor.Next != 10*time.Minute {
		t.Errorf("within the cap: %+v", same.ByFor)
	}
}

// firstThree answers "name > n unless ...", which roomy doesn't know, as
// "name > n": the rule fires as its first condition says.
type firstThree struct{ roomy }

func (h *firstThree) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if f := strings.Fields(expr); len(f) > 3 {
		expr = strings.Join(f[:3], " ")
	}
	return h.roomy.QueryRange(ctx, expr, start, end, step)
}

// A number near the largest a float holds has none a fifth stricter (it would
// be infinite, which JSON can't write): it is left out, not looked at, and
// the rooms are written whole, replayed or read.
func TestRoomsOfANumberNearTheLargestFloat(t *testing.T) {
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	incs := []incident.Incident{{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute), Labels: incident.Labels{"service": {"checkout"}}}}
	for _, expr := range []string{
		"high > 0.9 unless edge > 1.7e308",
		"high > 0.9 unless edge < -1.7e308",
		"high > 0.9 or high > 1.7e308",
	} {
		rs := []rules.Rule{{Name: "High", Expr: expr, For: 5 * time.Minute}}
		versions := []replay.Version{{Rules: rs}}
		_, fs := replay.Run(context.Background(), &firstThree{}, versions, o.From, o.To, time.Minute, 4)
		rep := verdict.Judge(rs, fs, incs, o)
		rooms, _, err := RoomsOf(context.Background(), &firstThree{}, versions, rep, o, time.Minute, 1, RoomOptions{})
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if _, err := json.Marshal(rooms); err != nil {
			t.Errorf("%s: rooms can't be written: %v", expr, err)
		}
		for _, rm := range rooms {
			for _, n := range rm.ByNumber {
				if math.IsInf(n.Next, 0) || math.IsNaN(n.Next) {
					t.Errorf("%s: a number tried a fifth stricter is %v", expr, n.Next)
				}
			}
		}
		if len(rooms) != 1 {
			t.Errorf("%s: %d rooms, not the one catch's", expr, len(rooms))
		}
	}
}
