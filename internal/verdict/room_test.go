package verdict

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

func TestRoomOfFor(t *testing.T) {
	o := opts()
	in := incident.Incident{ID: "INC-1", Start: m(100), End: m(130), Labels: incident.Labels{"service": {"checkout"}}}
	held := func(from, to int, service string) firing.Firing {
		return firing.Firing{Rule: "R", Labels: map[string]string{"service": service}, Start: m(from), End: m(to)}
	}
	week := 7 * 24 * time.Hour
	for _, c := range []struct {
		name    string
		held    []firing.Firing
		every   time.Duration
		limit   time.Duration
		ok      bool
		longest time.Duration
		heldFor time.Duration
		from    time.Duration
	}{
		// Held from -5m to +20m: with a "for" of 24m it still fires at +19m,
		// the last evaluation that held.
		{"one stretch", []firing.Firing{held(95, 120, "checkout")}, time.Minute, week, true, 24 * time.Minute, 25 * time.Minute, -5 * time.Minute},
		// The cap: no "for" over the limit is looked at.
		{"capped", []firing.Firing{held(95, 120, "checkout")}, time.Minute, 10 * time.Minute, true, 10 * time.Minute, 25 * time.Minute, -5 * time.Minute},
		// Held well before the incident: firing then catches nothing.
		{"outside the window", []firing.Firing{held(10, 50, "checkout")}, time.Minute, week, false, 0, 0, 0},
		// Held on past its end: it fires at the incident's end at the latest.
		{"past the end", []firing.Firing{held(80, 200, "checkout")}, time.Minute, week, true, 50 * time.Minute, 120 * time.Minute, -20 * time.Minute},
		// Held from before the lead, into it: it fires within the lead.
		{"in the lead", []firing.Firing{held(60, 90, "checkout")}, time.Minute, week, true, 29 * time.Minute, 30 * time.Minute, -40 * time.Minute},
		// Of two stretches, the one that allows the longer "for".
		{"best of two", []firing.Firing{held(101, 103, "checkout"), held(100, 125, "checkout")}, time.Minute, week, true, 24 * time.Minute, 25 * time.Minute, 0},
		// Another service's alert doesn't catch it.
		{"other service", []firing.Firing{held(95, 120, "search")}, time.Minute, week, false, 0, 0, 0},
		// One still on has no end.
		{"still on", []firing.Firing{{Rule: "R", Labels: map[string]string{"service": "checkout"}, Start: m(95)}}, time.Minute, week, false, 0, 0, 0},
		// A stretch already holding where the history looked at begins isn't
		// counted: it began earlier, when isn't known.
		{"already holding", []firing.Firing{held(0, 200, "checkout")}, time.Minute, week, false, 0, 0, 0},
		// On a group evaluated every 5m, the "for" is in whole evaluations.
		{"every 5m", []firing.Firing{held(100, 125, "checkout")}, 5 * time.Minute, week, true, 20 * time.Minute, 25 * time.Minute, 0},
	} {
		gs := RoomOfFor(in, c.held, m(0), c.every, c.limit, o)
		ok := len(gs) > 0
		var labels map[string]string
		var f RoomFor
		if ok {
			labels, f = gs[0].Labels, gs[0].RoomFor
		}
		if ok != c.ok || ok && (f.Longest != c.longest || f.Held != c.heldFor || f.From != c.from || labels["service"] == "") {
			t.Errorf("%s: %v %+v %v, want %v, longest %s held %s from %s", c.name, ok, f, labels, c.ok, c.longest, c.heldFor, c.from)
		}
	}
}

// Each distinct "for" once, the longest first, one for each stretch.
func TestRoomOfForGuesses(t *testing.T) {
	o := opts()
	in := incident.Incident{ID: "INC-1", Start: m(100), End: m(130), Labels: incident.Labels{"service": {"checkout"}}}
	held := func(from, to int, pod string) firing.Firing {
		return firing.Firing{Rule: "R", Labels: map[string]string{"service": "checkout", "pod": pod}, Start: m(from), End: m(to)}
	}
	// pod a holds from the window's start on: not counted; b, c and d are, d as c.
	gs := RoomOfFor(in, []firing.Firing{held(0, 500, "a"), held(99, 114, "b"), held(100, 125, "c"), held(100, 125, "d")}, m(0), time.Minute, 7*24*time.Hour, o)
	if len(gs) != 2 || gs[0].Longest != 24*time.Minute || gs[0].Labels["pod"] != "c" || gs[1].Longest != 14*time.Minute || gs[1].Labels["pod"] != "b" {
		t.Errorf("guesses: %+v", gs)
	}
}

func TestForBack(t *testing.T) {
	own, every := 5*time.Minute, time.Minute
	// Each step halves the way back to the rule's own, in whole evaluations.
	d := 21 * time.Minute
	for _, want := range []time.Duration{13, 9, 7, 6, 5, 5} {
		d = ForBack(own, d, every)
		if d != want*time.Minute {
			t.Fatalf("the way back is %s, want %dm", d, want)
		}
	}
	if got := ForBack(own, 7*time.Minute, 5*time.Minute); got != own {
		t.Errorf("one whole evaluation of 5m short of nothing: %s", got)
	}
	if got := ForBack(own, 3*time.Minute, every); got != own {
		t.Errorf("shorter than its own: %s", got)
	}
}

func TestRoomBy(t *testing.T) {
	o := opts()
	in := incident.Incident{ID: "INC-1", Start: m(100), End: m(130), Labels: incident.Labels{"service": {"checkout"}}}
	// values is a series evaluated each minute from m(0) to m(200).
	values := func(service string, v func(i int) float64) []prom.Series {
		s := prom.Series{Labels: map[string]string{"service": service, "__name__": "latency"}}
		for i := 0; i <= 200; i++ {
			s.Samples = append(s.Samples, prom.Sample{T: m(i), V: v(i)})
		}
		return []prom.Series{s}
	}
	during := func(lo, hi int, at, else_ float64) func(int) float64 {
		return func(i int) float64 {
			if i >= lo && i < hi {
				return at
			}
			return else_
		}
	}
	above, atLeast, below := rules.Bound{Op: ">", Value: 0.9}, rules.Bound{Op: ">=", Value: 0.9}, rules.Bound{Op: "<", Value: 100}
	for _, c := range []struct {
		name    string
		series  []prom.Series
		b       rules.Bound
		for_    time.Duration
		start   time.Time
		ok      bool
		most    float64
		reached float64
	}{
		// At 0.95 for 10m: 0.94 is the strictest round number it is past, and
		// with it the rule fires at +5m.
		{"above", values("checkout", during(100, 110, 0.95, 0.1)), above, 5 * time.Minute, time.Time{}, true, 0.94, 0.95},
		// >= meets the number it equals.
		{"at least", values("checkout", during(100, 110, 0.95, 0.1)), atLeast, 5 * time.Minute, time.Time{}, true, 0.95, 0.95},
		// Below: at 40, 50 is the strictest it is under.
		{"below", values("checkout", during(110, 120, 40, 300)), below, 0, time.Time{}, true, 50, 40},
		// The least of each 6 evaluations: 0.93, not the 0.99 it began at.
		{"for the for", values("checkout", func(i int) float64 {
			switch {
			case i >= 100 && i < 103:
				return 0.99
			case i >= 103 && i < 110:
				return 0.93
			}
			return 0.1
		}), above, 5 * time.Minute, time.Time{}, true, 0.92, 0.93},
		// It doesn't hold long enough for its "for": nothing is caught.
		{"not for long", values("checkout", during(100, 103, 0.95, 0.1)), above, 5 * time.Minute, time.Time{}, false, 0, 0},
		// Held only below the number: it doesn't hold.
		{"below the number", values("checkout", during(100, 110, 0.85, 0.1)), above, 5 * time.Minute, time.Time{}, false, 0, 0},
		// Another service's value doesn't catch it.
		{"other service", values("search", during(100, 110, 0.95, 0.1)), above, 5 * time.Minute, time.Time{}, false, 0, 0},
		// Held only well before the incident.
		{"before", values("checkout", during(20, 40, 0.95, 0.1)), above, 5 * time.Minute, time.Time{}, false, 0, 0},
		// An early stretch, up to 0.99, fired before the incident's lead: it is
		// no stretch of the incident's, and the 0.95 of the incident's own is.
		{"before the lead", values("checkout", func(i int) float64 {
			switch {
			case i >= 70 && i < 90:
				return 0.99
			case i >= 100 && i < 110:
				return 0.95
			}
			return 0.1
		}), above, 5 * time.Minute, time.Time{}, true, 0.94, 0.95},
		// Held from long before, and on already when the period began: what
		// fired then, and when isn't known, so no stricter number is.
		{"on already", values("checkout", during(20, 140, 0.95, 0.1)), above, 5 * time.Minute, m(90), false, 0, 0},
		// Past a level before the incident's lead began, then at another
		// level for the incident: only the second can catch it, with 1.49.
		{"held before", values("checkout", func(i int) float64 {
			switch {
			case i >= 75 && i < 91:
				return 100
			case i >= 98 && i < 110:
				return 1.5
			}
			return 0.1
		}), above, 5 * time.Minute, time.Time{}, true, 1.49, 1.5},
		// A series that begins in the incident, after the history looked at
		// does: what came before held nothing.
		{"begins late", func() []prom.Series {
			s := values("checkout", during(100, 110, 0.95, 0.1))
			s[0].Samples = s[0].Samples[100:]
			return s
		}(), above, 5 * time.Minute, m(50), true, 0.94, 0.95},
		// A series that begins at the start of the history looked at: what
		// came before is unknown.
		{"begins at the start", func() []prom.Series {
			s := values("checkout", during(100, 110, 0.95, 0.1))
			s[0].Samples = s[0].Samples[100:]
			return s
		}(), above, 5 * time.Minute, m(100), false, 0, 0},
		// A value that isn't a number breaks the stretch.
		{"not a number", values("checkout", func(i int) float64 {
			switch {
			case i == 103:
				return mathNaN()
			case i >= 100 && i < 107:
				return 0.95
			}
			return 0.1
		}), above, 5 * time.Minute, time.Time{}, false, 0, 0},
	} {
		labels, n, ok := RoomBy(in, c.series, rules.Rule{Name: "R", For: c.for_}, c.b, c.start, time.Minute, o)
		if ok != c.ok || ok && (n.Most != c.most || n.Reached != c.reached || labels["service"] != "checkout" || n.Bound != c.b.Value || n.Op != c.b.Op) {
			t.Errorf("%s: %v %+v %v, want %v, most %v, reached %v", c.name, ok, n, labels, c.ok, c.most, c.reached)
		}
	}
	// With keep_firing_for the rule fired at 0.99 before the lead and stays
	// firing through the dip into the incident: no level starts a firing there.
	keep := values("checkout", func(i int) float64 {
		switch {
		case i >= 70 && i < 80:
			return 0.99
		case i >= 98 && i < 110:
			return 0.95
		}
		return 0.1
	})
	if labels, n, ok := RoomBy(in, keep, rules.Rule{Name: "R", For: 5 * time.Minute, KeepFiringFor: 30 * time.Minute}, above, time.Time{}, time.Minute, o); ok {
		t.Errorf("kept firing: %+v %v", n, labels)
	}
	// Past 0.9 from m60 to m90 (a firing before the lead, kept on through a
	// dip of one evaluation, or a gap of three), then 1.5 from m115: the 100
	// of m91 to m100 is the same firing, and only 1.5 starts a new one.
	for name, v := range map[string]func(i int) float64{
		"a dip": func(i int) float64 {
			switch {
			case i >= 60 && i < 90, i >= 91 && i < 100:
				return 100
			case i >= 115 && i < 130:
				return 1.5
			}
			return 0.1
		},
		"a gap": func(i int) float64 {
			switch {
			case i >= 60 && i < 88, i >= 91 && i < 100:
				return 100
			case i >= 115 && i < 130:
				return 1.5
			}
			return 0.1
		},
	} {
		series := values("checkout", v)
		if name == "a gap" {
			series[0].Samples = slices.DeleteFunc(series[0].Samples, func(x prom.Sample) bool { return !x.T.Before(m(88)) && x.T.Before(m(91)) })
		}
		labels, n, ok := RoomBy(in, series, rules.Rule{Name: "R", For: 5 * time.Minute, KeepFiringFor: 10 * time.Minute}, above, time.Time{}, time.Minute, o)
		if !ok || n.Most != 1.49 || n.Reached != 1.5 || labels["service"] != "checkout" || !n.NextCaught || n.Next != 1.08 {
			t.Errorf("%s: %v %+v %v", name, ok, n, labels)
		}
	}
	// A number on the right of unless is not looked at, nor 0.
	if _, _, ok := RoomBy(in, values("checkout", during(100, 110, 0.95, 0.1)), rules.Rule{Name: "R"}, rules.Bound{Op: ">", Value: 0.9, Unless: true}, time.Time{}, time.Minute, o); ok {
		t.Error("unless has room")
	}
	// Of two label sets, the one with the most room.
	two := append(values("checkout", during(100, 110, 0.93, 0.1)), values("checkout", during(100, 110, 0.97, 0.1))...)
	two[1].Labels = maps.Clone(two[1].Labels)
	two[1].Labels["pod"] = "b"
	if labels, n, ok := RoomBy(in, two, rules.Rule{Name: "R", For: 5 * time.Minute}, above, time.Time{}, time.Minute, o); !ok || n.Most != 0.96 || labels["pod"] != "b" {
		t.Errorf("two label sets: %v %+v %v", ok, n, labels)
	}
}

func mathNaN() float64 { return float64NaN }

var float64NaN = func() float64 { var z float64; return z / z }()

// Room isn't monotonic: with 1.99 the value starts a firing at 98, but with
// 1.08 it merges into a stretch that began before the lead, and misses.
func TestRoomByNext(t *testing.T) {
	o := opts()
	in := incident.Incident{ID: "INC-1", Start: m(100), End: m(130), Labels: incident.Labels{"service": {"checkout"}}}
	s := prom.Series{Labels: map[string]string{"service": "checkout"}}
	for i := 0; i <= 200; i++ {
		v := 0.1
		switch {
		case i >= 70 && i < 98:
			v = 1.2
		case i >= 98 && i < 110:
			v = 2
		}
		s.Samples = append(s.Samples, prom.Sample{T: m(i), V: v})
	}
	_, n, ok := RoomBy(in, []prom.Series{s}, rules.Rule{Name: "R", For: 5 * time.Minute}, rules.Bound{Op: ">", Value: 0.9}, time.Time{}, time.Minute, o)
	if !ok || n.Most != 1.99 || n.Next != 1.08 || n.NextCaught || !n.Little() || !n.NextMissed() {
		t.Fatalf("%v %+v", ok, n)
	}
	rm := Room{Incident: "INC-1", Start: m(100), Rule: "A", For: 5 * time.Minute, ByNumber: []RoomNumber{n}}
	rows := roomRows([]Room{rm}, true, false)
	if got := rows[1][3]; got != "> 0.9 → 1.99 at most, but 1.08 misses" {
		t.Errorf("row %q", got)
	}
	f := RoomFor{Longest: 49 * time.Minute, Next: 10 * time.Minute}
	rm = Room{Incident: "INC-1", Start: m(100), Rule: "A", For: 5 * time.Minute, ByFor: &f}
	if got := roomRows([]Room{rm}, true, false)[1][3]; got != "for 5m → 49m at most, but 10m misses" || !f.Little(rm.For) || !f.NextMissed(rm.For) {
		t.Errorf("row %q", got)
	}
	f.NextCaught = true
	if f.Little(rm.For) || f.NextMissed(rm.For) {
		t.Error("caught with the next, and little")
	}
}

// A short stretch that never fired is no firing for keep_firing_for to carry
// on: the next stretch, after a dip, is a new firing, which catches it.
func TestRoomByFlapping(t *testing.T) {
	o := opts()
	in := incident.Incident{ID: "INC-1", Start: m(100), End: m(130), Labels: incident.Labels{"service": {"checkout"}}}
	rule := rules.Rule{Name: "R", For: 5 * time.Minute, KeepFiringFor: 10 * time.Minute}
	for _, c := range []struct {
		level  float64
		most   float64
		caught bool
		little bool
	}{{2, 1.99, true, false}, {0.95, 0.94, false, true}} {
		s := prom.Series{Labels: map[string]string{"service": "checkout"}}
		for i := 0; i <= 200; i++ {
			v := 0.1
			if i == 95 || i == 96 || i >= 98 && i < 112 {
				v = c.level
			}
			s.Samples = append(s.Samples, prom.Sample{T: m(i), V: v})
		}
		_, n, ok := RoomBy(in, []prom.Series{s}, rule, rules.Bound{Op: ">", Value: 0.9}, time.Time{}, time.Minute, o)
		if !ok || n.Most != c.most || n.Reached != c.level || n.Next != 1.08 || n.NextCaught != c.caught || n.Little() != c.little {
			t.Errorf("level %v: %v %+v", c.level, ok, n)
		}
	}
}

// With more round numbers than the bound, the strictest and some spread over
// the rest are tried, and the answer is still a number that catches it.
func TestRoomByManyLevels(t *testing.T) {
	o := opts()
	in := incident.Incident{ID: "INC-1", Start: m(100), End: m(400), Labels: incident.Labels{"service": {"checkout"}}}
	s := prom.Series{Labels: map[string]string{"service": "checkout"}}
	for i := 0; i <= 500; i++ {
		v := 0.1
		if i >= 100 && i < 350 {
			v = 1 + float64(i-100)*0.01 // 250 round numbers, 1.00 up to 3.49
		}
		s.Samples = append(s.Samples, prom.Sample{T: m(i), V: v})
	}
	_, n, ok := RoomBy(in, []prom.Series{s}, rules.Rule{Name: "R", For: 0}, rules.Bound{Op: ">", Value: 0.9}, time.Time{}, time.Minute, o)
	if !ok || n.Most < 3.48 || n.Most > 3.49 {
		t.Errorf("%v %+v", ok, n)
	}
}

func TestRoomLittle(t *testing.T) {
	for _, c := range []struct {
		own, longest time.Duration
		little       bool
	}{
		{5 * time.Minute, 5 * time.Minute, true},
		{5 * time.Minute, 9 * time.Minute, true},   // the next step is 10m
		{5 * time.Minute, 10 * time.Minute, false}, // it would still have caught it
		{0, 4 * time.Minute, true},                 // the next step above none is 5m
		{0, 5 * time.Minute, false},
		{30 * time.Minute, 59 * time.Minute, true},
		{30 * time.Minute, time.Hour, false},
		{2 * time.Hour, 3*time.Hour + 59*time.Minute, true}, // twice its own past 2h
		{2 * time.Hour, 4 * time.Hour, false},
		// Past 3.5 days twice its own is over the week looked at: the cap is.
		{4 * 24 * time.Hour, 7 * 24 * time.Hour, false},
		{4 * 24 * time.Hour, 7*24*time.Hour - time.Minute, true},
	} {
		if got := (RoomFor{Longest: c.longest}).Little(c.own); got != c.little {
			t.Errorf("for %s up to %s: little %v, want %v", c.own, c.longest, got, c.little)
		}
	}
	for _, c := range []struct {
		n      RoomNumber
		little bool
	}{
		{RoomNumber{Op: ">", Bound: 0.9, Most: 0.9}, true},
		{RoomNumber{Op: ">", Bound: 0.9, Most: 1.07}, true}, // short of a fifth, 1.08
		{RoomNumber{Op: ">", Bound: 0.9, Most: 1.08}, false},
		{RoomNumber{Op: ">=", Bound: 100, Most: 119}, true},
		{RoomNumber{Op: ">=", Bound: 100, Most: 120}, false},
		{RoomNumber{Op: "<", Bound: 100, Most: 81}, true}, // a fifth stricter is 80
		{RoomNumber{Op: "<", Bound: 100, Most: 80}, false},
		{RoomNumber{Op: "<=", Bound: 100, Most: 100}, true},
		// Exactly a fifth stricter, whatever the error of a float.
		{RoomNumber{Op: ">", Bound: 0.8, Most: 0.96}, false},
		{RoomNumber{Op: ">", Bound: 0.1, Most: 0.12}, false},
		{RoomNumber{Op: ">", Bound: 0.2, Most: 0.24}, false},
		{RoomNumber{Op: ">", Bound: 0.4, Most: 0.48}, false},
		{RoomNumber{Op: ">", Bound: 0.05, Most: 0.06}, false},
		{RoomNumber{Op: "<", Bound: 0.7, Most: 0.56}, false},
		{RoomNumber{Op: ">", Bound: 0.8, Most: 0.95}, true},
	} {
		if got := c.n.Little(); got != c.little {
			t.Errorf("%s up to %v: little %v, want %v", c.n.Compared(), c.n.Most, got, c.little)
		}
	}
	// A room is little when any part of it is.
	rm := Room{For: 5 * time.Minute, ByFor: &RoomFor{Longest: 30 * time.Minute}, ByNumber: []RoomNumber{{Op: ">", Bound: 0.9, Most: 0.92}}}
	if rm.Judge(); !rm.Little {
		t.Error("a number with little room, and a long for: not little")
	}
	rm = Room{For: 5 * time.Minute, ByFor: &RoomFor{Longest: 30 * time.Minute}, ByNumber: []RoomNumber{{Op: ">", Bound: 0.9, Most: 2}}}
	if rm.Judge(); rm.Little {
		t.Error("room by both: little")
	}
}

func TestBarely(t *testing.T) {
	in := func(id string, caught ...Catch) IncidentResult {
		return IncidentResult{Incident: incident.Incident{ID: id, Start: m(100)}, CaughtBy: caught}
	}
	little := func(id, rule string) Room {
		return Room{Incident: id, Start: m(100), Rule: rule, For: 5 * time.Minute, ByFor: &RoomFor{Longest: 6 * time.Minute}, Little: true}
	}
	roomy := func(id, rule string) Room {
		return Room{Incident: id, Start: m(100), Rule: rule, For: 5 * time.Minute, ByFor: &RoomFor{Longest: time.Hour}}
	}
	r := &Report{
		Incidents: []IncidentResult{
			in("INC-1", Catch{Rule: "A"}),                                // one rule, little room: barely
			in("INC-2", Catch{Rule: "A"}, Catch{Rule: "B"}),              // two, both little: barely
			in("INC-3", Catch{Rule: "A"}, Catch{Rule: "C"}),              // one with room: not
			in("INC-4", Catch{Rule: "A"}, Catch{Rule: "Z"}),              // one not looked at: not
			in("INC-5", Catch{Rule: "A"}, Catch{Rule: "N", Noisy: true}), // a noisy one doesn't count
			in("INC-6", Catch{Rule: "N", Noisy: true}),                   // only noisy: not looked at
			in("INC-7"), // missed
		},
		Rooms: []Room{little("INC-1", "A"), little("INC-2", "A"), little("INC-2", "B"), little("INC-3", "A"), roomy("INC-3", "C"),
			little("INC-4", "A"), little("INC-5", "A")},
	}
	var got []string
	for _, ir := range r.Incidents {
		if r.Barely(ir) {
			got = append(got, ir.ID)
		}
	}
	if want := []string{"INC-1", "INC-2", "INC-5"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("caught barely: %v, want %v", got, want)
	}
	// The same rule's room of another incident with the same id, started
	// otherwise, isn't this one's.
	r.Rooms[0].Start = m(5)
	if r.Barely(r.Incidents[0]) {
		t.Error("another incident's room made it caught barely")
	}
	if rs := r.RoomsBarely(); len(rs) != 3 {
		t.Errorf("%d rooms of incidents caught barely, want 3 (INC-2's two, INC-5's)", len(rs))
	}
}

func TestRoomText(t *testing.T) {
	inc := func(id string, caught ...string) IncidentResult {
		ir := IncidentResult{Incident: incident.Incident{ID: id, Start: m(100)}}
		for _, c := range caught {
			ir.CaughtBy = append(ir.CaughtBy, Catch{Rule: c})
		}
		return ir
	}
	r := &Report{From: t0, To: t0.Add(24 * time.Hour),
		Incidents: []IncidentResult{inc("INC-12", "HighErrorRate"), inc("INC-13", "HighErrorRate", "SlowCheckout"), inc("INC-14", "SlowCheckout")},
		Rooms: []Room{
			{Incident: "INC-12", Start: m(100), Rule: "HighErrorRate", For: 5 * time.Minute, Little: true,
				ByFor:    &RoomFor{Longest: 8 * time.Minute, Held: 9 * time.Minute, From: time.Minute},
				ByNumber: []RoomNumber{{Op: ">", Bound: 0.9, Reached: 0.93, Most: 0.92}}},
			{Incident: "INC-13", Start: m(100), Rule: "HighErrorRate", For: 5 * time.Minute, ByFor: &RoomFor{Longest: time.Hour, Held: time.Hour, From: -10 * time.Minute}},
			{Incident: "INC-13", Start: m(100), Rule: "SlowCheckout", For: 0, Little: true, ByFor: &RoomFor{Longest: time.Minute}},
			{Incident: "INC-14", Start: m(100), Rule: "SlowCheckout", For: 0, ByFor: &RoomFor{Longest: 20 * time.Minute, Held: 30 * time.Minute}},
		},
		RoomsCut: true}
	var b bytes.Buffer
	if err := roomTable(&b, r); err != nil {
		t.Fatal(err)
	}
	want := `
Caught barely: each rule that caught these would have missed them with its "for" one step longer (5m, 10m, 15m, 30m, 1h, 2h) or a number a fifth stricter.
INCIDENT  RULE           HELD          ROOM
INC-12    HighErrorRate  reached 0.93  > 0.9 → 0.92 at most
INC-12    HighErrorRate  9m from +1m   for 5m → 8m at most
Of 3 caught incidents looked at for room, 1 was caught barely.
`
	if b.String() != want {
		t.Errorf("table:\n%s\nwant:\n%s", b.String(), want)
	}
	// With --room set and nothing looked at, it says so; and the cut.
	b.Reset()
	if err := Text(&b, &Report{From: t0, To: t0.Add(time.Hour), Rooms: []Room{}, RoomsCut: true, Incidents: []IncidentResult{inc("INC-1")}}, time.UTC); err != nil {
		t.Fatal(err)
	}
	// Cut, the reason isn't given beside it: only that the step was cut.
	if bytes.Contains(b.Bytes(), []byte("No caught incident was looked at")) || !bytes.Contains(b.Bytes(), []byte("Not every caught incident was looked at for room")) {
		t.Errorf("cut:\n%s", b.String())
	}
	b.Reset()
	if err := Text(&b, &Report{From: t0, To: t0.Add(time.Hour), Rooms: []Room{}, Incidents: []IncidentResult{inc("INC-1")}}, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b.Bytes(), []byte("No caught incident was looked at for room: the rules that caught them were noisy")) || bytes.Contains(b.Bytes(), []byte("Not every")) {
		t.Errorf("nothing looked at:\n%s", b.String())
	}
	// Zero room is said so, and a table with no barely-caught incident has
	// the closing line after a blank one.
	b.Reset()
	none := &Report{Incidents: []IncidentResult{inc("INC-1", "A")}, Rooms: []Room{{Incident: "INC-1", Start: m(100), Rule: "A", For: 5 * time.Minute,
		ByFor:    &RoomFor{Longest: 5 * time.Minute},
		ByNumber: []RoomNumber{{Op: ">", Bound: 5, Of: "up\x1b[31m", Reached: 5.1, Most: 5}}}}}
	none.Rooms[0].Judge()
	if err := roomTable(&b, none); err != nil {
		t.Fatal(err)
	}
	if got, want := b.String(), "\nCaught barely: each rule that caught these would have missed them with its \"for\" one step longer (5m, 10m, 15m, 30m, 1h, 2h) or a number a fifth stricter.\n"+
		"INCIDENT  RULE  HELD         ROOM\nINC-1     A     reached 5.1  up\\u{1b}[31m > 5, none stricter\nINC-1     A     –            for 5m, none longer\nOf 1 caught incident looked at for room, 1 was caught barely.\n"; strings.Contains(got, "\x1b") || got != want {
		t.Errorf("zero room:\n%q\nwant\n%q", got, want)
	}
	b.Reset()
	roomy := &Report{Incidents: []IncidentResult{inc("INC-1", "A")}, Rooms: []Room{{Incident: "INC-1", Start: m(100), Rule: "A", For: 5 * time.Minute, ByFor: &RoomFor{Longest: time.Hour}}}}
	if err := roomTable(&b, roomy); err != nil || b.String() != "\nOf 1 caught incident looked at for room, 0 were caught barely.\n" {
		t.Errorf("none barely: %v %q", err, b.String())
	}
	// A cut one-incident report says the room wasn't worked out.
	b.Reset()
	if err := roomLines(&b, nil, false, true); err != nil || !strings.Contains(b.String(), "wasn't worked out in time") {
		t.Errorf("cut: %v %q", err, b.String())
	}
	// Without --room, nothing.
	b.Reset()
	if err := Text(&b, &Report{From: t0, To: t0.Add(time.Hour), Incidents: []IncidentResult{inc("INC-1")}}, time.UTC); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b.Bytes(), []byte("room")) {
		t.Errorf("room without --room:\n%s", b.String())
	}
	// One incident: every rule's room, little room marked.
	v, ok := ViewIncident(r, "INC-13", m(100))
	if !ok || len(v.Rooms) != 2 {
		t.Fatalf("view: %v %+v", ok, v)
	}
	b.Reset()
	if err := roomLines(&b, v.Rooms, v.Barely, false); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !bytes.Contains([]byte(got), []byte("for 0s → 1m at most (little room)")) || bytes.Contains([]byte(got), []byte("Caught barely")) {
		t.Errorf("one incident:\n%s", got)
	}
}

// Redacted, a room's incident, rule, labels and expression are hidden, and
// what it says of numbers and times stays.
func TestRoomRedacted(t *testing.T) {
	r := &Report{From: t0, To: t0.Add(24 * time.Hour),
		Incidents: []IncidentResult{{Incident: incident.Incident{ID: "INC-12", Start: m(100)}, CaughtBy: []Catch{{Rule: "HighErrorRate"}}}},
		Rules:     []RuleResult{{Rule: "HighErrorRate"}},
		Rooms: []Room{{Incident: "INC-12", Start: m(100), Rule: "HighErrorRate", Labels: map[string]string{"service": "checkout"}, For: 5 * time.Minute, Little: true,
			ByFor:    &RoomFor{Longest: 8 * time.Minute},
			ByNumber: []RoomNumber{{Op: ">", Bound: 0.9, Of: "rate(http_errors_total[5m])", Reached: 0.93, Most: 0.92}}}},
		RoomsCut: true}
	red := NewRedactor([]byte("a key")).Report(r)
	var b bytes.Buffer
	if err := Text(&b, red, time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := JSON(&b, red); err != nil {
		t.Fatal(err)
	}
	for _, not := range []string{"INC-12", "HighErrorRate", "checkout", "http_errors_total"} {
		if bytes.Contains(b.Bytes(), []byte(not)) {
			t.Errorf("%q in\n%s", not, b.String())
		}
	}
	if !bytes.Contains(b.Bytes(), []byte("0.92 at most")) || !bytes.Contains(b.Bytes(), []byte("Caught barely")) || !red.RoomsCut || len(red.Rooms) != 1 || !red.Barely(red.Incidents[0]) {
		t.Errorf("what stays:\n%s", b.String())
	}
}

// Of many label sets, the one with the most room is found, though each
// reached many round numbers: one no stricter than the most found isn't
// fired, and the firings tried stay within roomFirings.
func TestRoomByManyLabelSets(t *testing.T) {
	o := opts()
	in := incident.Incident{ID: "INC-1", Start: m(100), End: m(400), Labels: incident.Labels{"service": {"checkout"}}}
	var series []prom.Series
	for p := range 60 {
		s := prom.Series{Labels: map[string]string{"service": "checkout", "pod": fmt.Sprintf("p%02d", p)}}
		top := 1.0 + float64(p%7)*0.1
		if p == 41 {
			top = 3 // the one with the most room
		}
		for i := 0; i <= 500; i++ {
			v := 0.1
			if i >= 100 && i < 350 {
				v = 1 + (top-1)*float64(i-100)/249 // a ramp, many round numbers
			}
			s.Samples = append(s.Samples, prom.Sample{T: m(i), V: v})
		}
		series = append(series, s)
	}
	labels, n, ok := RoomBy(in, series, rules.Rule{Name: "R", For: 0}, rules.Bound{Op: ">", Value: 0.9}, time.Time{}, time.Minute, o)
	if !ok || labels["pod"] != "p41" || n.Most < 2.98 || n.Most > 3 {
		t.Errorf("%v %v %+v", ok, labels, n)
	}
}
