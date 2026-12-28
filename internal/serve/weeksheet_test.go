package serve

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/verdict"
)

// The overview's sheet (docs/design/one-scale.md): the week on one scale.

// A week the clocks change in is 169 hours: its midnights are where the time
// that passed puts them, the nights are taken at their real times, and a
// firing in the last quarter of an hour is inside the track.
func TestSheetScaleOverAClockChange(t *testing.T) {
	parallel(t)
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	from, to := time.Date(2026, 10, 19, 0, 0, 0, 0, loc), time.Date(2026, 10, 26, 0, 0, 0, 0, loc)
	sc := weekScale{from, to}
	hour := func(h float64) string { return pct100(h / 169) }
	if got := pct100(sc.at(time.Date(2026, 10, 25, 0, 0, 0, 0, loc))); got != hour(144) {
		t.Errorf("Sunday's midnight at %s, want %s", got, hour(144))
	}
	nights := nightsOf(verdict.DefaultHours(loc), sc)
	if len(nights) != 8 {
		t.Fatalf("%d nights: %v", len(nights), nights)
	}
	if nights[0] != (sheetSpan{"0.000%", hour(8)}) {
		t.Errorf("the first night %v", nights[0])
	}
	// Saturday 22:00 to Sunday 08:00, an hour of it twice.
	if nights[6] != (sheetSpan{hour(142), hour(11)}) {
		t.Errorf("the night the clocks go back %v, want %s %s", nights[6], hour(142), hour(11))
	}
	if nights[7] != (sheetSpan{hour(167), hour(2)}) {
		t.Errorf("the last night %v", nights[7])
	}
	last := stonesOfAfter([]verdict.QuarterAfter{{At: to.Add(-15 * time.Minute).Unix(), Nothing: 1}, {At: to.Unix(), Nothing: 1}}, sc)
	if len(last) != 1 || last[0].at >= 1 || last[0].at < .999 {
		t.Errorf("the last quarter's firing: %+v", last)
	}
	if nightsOf(nil, sc) != nil {
		t.Error("nights with no hours of sleep")
	}
}

// Stones closer than 2.1% of the week are stacked, the middle row, above,
// then below; a fourth row is the grouped form, whose counts add up.
func TestSheetStacking(t *testing.T) {
	parallel(t)
	for n, want := range map[int]string{1: "50%", 2: "50% 22%", 3: "50% 22% 78%", 4: ""} {
		got, ok := stackStones([]quarterStones{{at: .5, n: [3]int{0, n, 0}}})
		var ys []string
		for _, s := range got {
			ys = append(ys, s.Y)
		}
		if ok != (want != "") || strings.Join(ys, " ") != want {
			t.Errorf("%d at once: rows %v, ok %v", n, ys, ok)
		}
	}
	// Far enough apart, all in the middle.
	if got, ok := stackStones([]quarterStones{{at: .1, n: [3]int{1}}, {at: .1 + stackGap*1.01, n: [3]int{1}}}); !ok || got[0].Y != got[1].Y {
		t.Errorf("apart: %v", got)
	}
	many := []quarterStones{{at: 0, n: [3]int{1, 9, 0}}, {at: .999, n: [3]int{0, 10, 2}}}
	for i := range 2000 {
		many = append(many, quarterStones{at: float64(i) / 2000, n: [3]int{0, 5, 0}})
	}
	got := grouped(many)
	if len(got) > sheetSlots*3 {
		t.Fatalf("%d places", len(got))
	}
	sum := 0
	for _, s := range got {
		n := 1
		if s.Count != "" {
			if strings.HasSuffix(s.Count, "k") {
				t.Fatalf("a count of %s", s.Count)
			}
			n, _ = strconv.Atoi(s.Count)
		}
		if want := map[bool]string{n == 1: "s1", n >= 2 && n <= 9: "s2", n >= 10: "s3"}[true]; s.Size != want {
			t.Errorf("%d firings drawn %s, want %s", n, s.Size, want)
		}
		sum += n
	}
	if total := totalOf(many); sum != total {
		t.Errorf("the stones' counts add up to %d of %d", sum, total)
	}
}

// The After track is drawn from the firings the digest kept, adding up to
// what it says; without them, or of another week, the numbers are said and
// one track is drawn. Both tracks take one form.
func TestSheetAfter(t *testing.T) {
	s := demoServer(t)
	ctx := context.Background()
	d := dashOf(t, s)
	i := -1
	for k, c := range d.Fixes {
		if c.Rule != "" && c.Week != nil && len(c.Week.Tracks) == 1 && c.Week.Tracks[0].Firings > 1 {
			i = k
			break
		}
	}
	if i < 0 {
		t.Fatal("no row of a rule with firings")
	}
	rule := d.Fixes[i].Rule
	keep := func(from, to time.Time, after int, quarters []verdict.QuarterAfter) sheetWeek {
		x := verdict.Suggestion{Rule: rule, For: time.Minute, NewFor: 10 * time.Minute, Incidents: 1, AfterQuarters: quarters}
		x.Before.Firings, x.After.Firings = 40, after
		if err := s.l.AddResult(ctx, "suggestions", s.now(), from, to, keptOf([]verdict.Suggestion{x})); err != nil {
			t.Fatal(err)
		}
		for _, c := range dashOf(t, s).Fixes {
			if c.Rule == rule {
				if c.Test == nil {
					t.Fatalf("no backtest on %s's row", rule)
				}
				return *c.Week
			}
		}
		t.Fatalf("%s left the sheet", rule)
		return sheetWeek{}
	}
	at := d.From.Add(30 * time.Hour).Unix()
	w := keep(d.From, d.To, 2, []verdict.QuarterAfter{{At: at, Caught: 1}, {At: at + 86400, Nothing: 1}})
	if w.Numbers || len(w.Tracks) != 2 || !w.Tracks[1].After || w.Tracks[1].Firings != 2 || len(w.Tracks[1].Stones) != 2 {
		t.Fatalf("with the change: %+v", w)
	}
	_, body, _ := get(t, s.Handler(), "/")
	for _, x := range []string{"with the change: 2 firings, 1 caught something, 1 caught nothing", `class="lane after-lane"`, `role="img"`} {
		if !strings.Contains(body, x) {
			t.Errorf("lacks %q", x)
		}
	}
	// Four at once, with the change: both tracks by four hours.
	w = keep(d.From, d.To, 4, []verdict.QuarterAfter{{At: at, Nothing: 4}})
	if !w.Grouped || len(w.Tracks) != 2 || w.Tracks[1].Stones[0].Count != "4" || w.Tracks[0].Stones[0].Size == "" {
		t.Errorf("grouped: %+v", w)
	}
	// None with the change is a track with no stone.
	if w = keep(d.From, d.To, 0, []verdict.QuarterAfter{}); len(w.Tracks) != 2 || w.Tracks[1].N != "0" {
		t.Errorf("none after: %+v", w)
	}
	for name, w := range map[string]sheetWeek{
		"kept before they were":  keep(d.From, d.To, 2, nil),
		"of another week":        keep(d.From.AddDate(0, 0, -7), d.From, 2, []verdict.QuarterAfter{{At: at - 7*86400, Nothing: 2}}),
		"not adding up to After": keep(d.From, d.To, 3, []verdict.QuarterAfter{{At: at, Nothing: 1}}),
	} {
		if !w.Numbers || len(w.Tracks) != 1 {
			t.Errorf("%s: %+v", name, w)
		}
	}
	if _, body, _ = get(t, s.Handler(), "/"); !strings.Contains(body, `<p class="fix-num">`) {
		t.Error("the numbers aren't said")
	}
}

// The firings after a change are kept with the digest's results alone: not
// in a report as JSON, and a result kept before them decodes still.
func TestKeptQuarters(t *testing.T) {
	s := demoServer(t)
	ctx := context.Background()
	x := verdict.Suggestion{Rule: "HighCPU", AfterQuarters: []verdict.QuarterAfter{{At: 900, Caught: 1}}}
	b, err := json.Marshal(x)
	if err != nil || strings.Contains(string(b), "900") || strings.Contains(string(b), "uarter") {
		t.Errorf("as JSON: %s %v", b, err)
	}
	read := func(v any) verdict.Suggestion {
		if err := s.l.AddResult(ctx, "keep_suggestions", s.now(), now, now, v); err != nil {
			t.Fatal(err)
		}
		rs, err := s.l.Results(ctx, "keep_suggestions", 1)
		if err != nil {
			t.Fatal(err)
		}
		ss, ok := s.decodeSuggestions(rs[0])
		if !ok || len(ss) != 1 {
			t.Fatalf("%v %v", ss, ok)
		}
		return ss[0]
	}
	if got := read(keptOf([]verdict.Suggestion{x})); len(got.AfterQuarters) != 1 || got.AfterQuarters[0] != x.AfterQuarters[0] {
		t.Errorf("kept: %+v", got.AfterQuarters)
	}
	if got := read([]verdict.Suggestion{x}); got.AfterQuarters != nil || got.Rule != "HighCPU" {
		t.Errorf("kept before: %+v", got)
	}
}
