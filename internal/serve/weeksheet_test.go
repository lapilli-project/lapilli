package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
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
	got := grouped("en", many)
	if len(got) > sheetSlots*3 {
		t.Fatalf("%d places", len(got))
	}
	sum := 0
	for _, s := range got {
		n := s.N
		if s.Title == "" {
			t.Fatalf("a stone with no title: %+v", s)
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
	// What the digest would have tried it on: the firings read now.
	counts := func() (before verdict.RuleResult) {
		rows, err := s.quartersOf(ctx, d.From, d.To)
		if err != nil {
			t.Fatal(err)
		}
		tl, err := s.tallies(ctx, weeks)
		if err != nil {
			t.Fatal(err)
		}
		by, err := s.l.JudgeQuartersByRule(ctx, rows, d.From, d.To, tl.o, nil, func(r string) bool { return r == rule })
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range by[rule] {
			before.Firings += c.White + c.Black + c.Unjudged
			before.White += c.White
			before.Black += c.Black + c.Unjudged
			before.Unjudged += c.Unjudged
		}
		return before
	}()
	tried := counts
	keep := func(from, to time.Time, after int, quarters []verdict.QuarterAfter) sheetWeek {
		x := verdict.Suggestion{Rule: rule, For: time.Minute, NewFor: 10 * time.Minute, Incidents: 1, AfterQuarters: quarters}
		x.Before, x.After.Firings = tried, after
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
	if !w.Grouped || len(w.Tracks) != 2 || w.Tracks[1].Stones[0].N != 4 || w.Tracks[0].Stones[0].Size == "" {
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
	// What was read has moved since the digest tried the change, in how many
	// fired or in what they caught: one track, and both numbers said with
	// their period.
	two := []verdict.QuarterAfter{{At: at, Caught: 1}, {At: at + 86400, Nothing: 1}}
	for name, moved := range map[string]func(r *verdict.RuleResult){
		"one more then":       func(r *verdict.RuleResult) { r.Firings++; r.Black++ },
		"one fewer then":      func(r *verdict.RuleResult) { r.Firings--; r.Black-- },
		"one caught more":     func(r *verdict.RuleResult) { r.White++; r.Black-- },
		"one not judged then": func(r *verdict.RuleResult) { r.Unjudged++ },
	} {
		tried = counts
		moved(&tried)
		if w := keep(d.From, d.To, 2, two); !w.Numbers || len(w.Tracks) != 1 {
			t.Errorf("%s: %+v", name, w)
		}
		_, body, _ := get(t, s.Handler(), "/")
		if !strings.Contains(body, `<p class="fix-num">`) || !strings.Contains(body, "backtest ") {
			t.Errorf("%s: the numbers and their period aren't said", name)
		}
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

// A row whose rule has a proposal not yet finished with leads with the way
// to it, read-only or not, with no "Propose it" turned off. A backtested
// row says no daily pattern; a pattern is said without the rule's name, and
// no time twice.
func TestSheetRowSays(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	d := dashOf(t, s)
	row := func(c fixCard, p page) string {
		t.Helper()
		var b bytes.Buffer
		if err := pagesIn["en"].ExecuteTemplate(&b, "sheetrow", drawFix(p, c, true)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	// Each part of a band cell is its own line, what the label says read
	// out alone.
	_, body, _ := get(t, s.Handler(), "/")
	if !strings.Contains(body, `<div class="tile-of vh">of firings caught something</div>`) {
		t.Error("the precision cell says what its label does")
	}
	p := page{View: d}
	p.Status.ReadOnly = true
	c := fixCard{Name: "Slow", Rule: "Slow", Href: "/rules/Slow", ProposeFor: "10m", Waiting: 7, Week: &sheetWeek{}}
	for _, x := range []page{p, {View: d}} {
		h := row(c, x)
		if i, j := strings.Index(h, "See proposal #7"), strings.Index(h, "Look at the rule"); i < 0 || j < i ||
			!strings.Contains(h, `class="button quiet" href="/rules/Slow`) || strings.Contains(h, "disabled") || strings.Contains(h, "Propose it") {
			t.Errorf("a row with a proposal waiting:\n%s", h)
		}
	}
	at := "11-14 03:05"
	c = fixCard{Name: "INC-1", Href: "/incidents/INC-1", Lead: action{Reason: "no alert caught it", Window: at},
		Week: &sheetWeek{Tracks: []sheetTrack{{Began: true, N: at, Ground: &sheetGround{}}}}}
	if h := row(c, p); strings.Contains(h, "("+at+")") {
		t.Errorf("the time is said twice:\n%s", h)
	}
	c.Week = &sheetWeek{}
	if h := row(c, p); !strings.Contains(h, "("+at+")") {
		t.Errorf("the time isn't in parentheses:\n%s", h)
	}

	var units []readUnit
	for i := range 7 {
		units = append(units, readUnit{Rule: "Nightly", At: d.From.AddDate(0, 0, i).Add(80 * time.Minute), N: 1})
	}
	in := sheetIn{t: &tallies{}}
	got := s.sheetPattern("en", "Nightly", units, in, false)
	if got == nil || got.What != "Fired every day, in the hour from <bdi>01:00</bdi>." {
		t.Errorf("every day: %+v", got)
	}
	if got = s.sheetPattern("ko", "Nightly", units[:5], in, false); got == nil || got.What != "7일 중 5일, <bdi>01시</bdi>대에 울렸어요." {
		t.Errorf("five days: %+v", got)
	}
	if got = s.sheetPattern("en", "Nightly", units, in, true); got != nil {
		t.Errorf("beside a backtest: %+v", got)
	}
}

// Where the hours asleep are in another zone than the days over the sheet,
// the legend says which, as the tile of firings while people slept does.
func TestSheetSleepZone(t *testing.T) {
	parallel(t)
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	s, _, _ := rolesServer(t, func(c *Config) { c.Options.Hours = verdict.DefaultHours(london) })
	_, body, _ := get(t, s.Handler(), "/")
	const said = "22:00–08:00 in Europe/London"
	key := cutOf(body, `<ul class="sheet-key">`, "</ul>")
	if !strings.Contains(key, "Hours asleep "+said) {
		t.Errorf("the legend: %s", key)
	}
	if !strings.Contains(cutOf(body, `<div class="tier tier-first band">`, "</section>"), said) {
		t.Errorf("the tile does not say the same: %s", cutOf(body, `<div class="tier tier-first band">`, "</section>"))
	}
}

// Bands of one kind that overlap, touch or couldn't be told apart are one,
// however many incidents there are; kinds never join, and each incident is
// inside a band of its own kind.
func TestSheetBandsMerged(t *testing.T) {
	parallel(t)
	var spans []bandSpan
	for i := range 400 {
		a := float64(i) / 400
		spans = append(spans, bandSpan{a: a, b: a + .0001})
	}
	slices.Reverse(spans)
	all := slices.Clone(spans)
	got := mergeSpans(spans)
	if len(got) > 85 {
		t.Errorf("%d bands", len(got))
	}
	for _, x := range all {
		if !slices.ContainsFunc(got, func(b bandSpan) bool { return b.a <= x.a && x.b <= b.b }) {
			t.Fatalf("%+v is in no band", x)
		}
	}
	got = mergeSpans([]bandSpan{{a: .5, b: .6}, {a: .1, b: .2, before: true}, {a: .2, b: .3}, {a: .15, b: .18, after: true}})
	if len(got) != 2 || got[0] != (bandSpan{a: .1, b: .3, before: true, after: true}) || got[1] != (bandSpan{a: .5, b: .6}) {
		t.Errorf("%+v", got)
	}
	// Apart by more than can be told: two.
	if got = mergeSpans([]bandSpan{{a: .1, b: .2}, {a: .2 + 1.01*bandGap, b: .4}}); len(got) != 2 {
		t.Errorf("%+v", got)
	}

	s := demoServer(t)
	ctx := context.Background()
	tl, err := s.tallies(ctx, weeks)
	if err != nil {
		t.Fatal(err)
	}
	d := dashOf(t, s)
	sc := weekScale{d.From, d.To}
	o, err := s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var incs []ledger.Incident
	for i := range 300 {
		x := ledger.Incident{Counts: true}
		x.ID, x.Start = "B-"+strconv.Itoa(i), d.From.Add(time.Duration(i)*30*time.Minute)
		x.End = x.Start.Add(time.Minute)
		incs = append(incs, x)
	}
	bands, counts := s.bandsOf(tl, o, nil, incs, sc)
	n, kinds := 0, map[string]int{}
	for k, c := range counts {
		n += c
		kinds[k] = 0
	}
	for _, b := range bands {
		kinds[b.Kind]++
	}
	if n != 300 || len(bands) > 85*len(counts) {
		t.Errorf("%d incidents counted, %d bands: %v %v", n, len(bands), counts, kinds)
	}
	for k, c := range kinds {
		if c == 0 {
			t.Errorf("no band of %s", k)
		}
	}
}

// A rule's track says the incidents drawn behind it, and with no colour each
// kind of band has a line of its own, in the legend too.
func TestSheetBandsSaid(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	d := dashOf(t, s)
	said := 0
	for _, c := range d.Fixes {
		if c.Week == nil || c.Rule == "" || len(c.Week.Tracks) == 0 {
			continue
		}
		kinds := map[string]bool{}
		for _, b := range c.Week.Tracks[0].Ground.Bands {
			kinds[b.Kind] = true
		}
		for k := range kinds {
			for _, tk := range c.Week.Tracks {
				if !regexp.MustCompile(`; ` + capLabel("en", k) + `: [1-9]`).MatchString(tk.Name) {
					t.Errorf("%s: the name lacks %s: %q", c.Rule, k, tk.Name)
				}
				said++
			}
		}
	}
	if said == 0 {
		t.Fatal("no track with a band in the demo")
	}
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]map[string]string{"track": {}, "key": {}}
	for _, r := range cssRules(string(b)) {
		if !inQuery(r, "(forced-colors: active)") {
			continue
		}
		if k, ok := strings.CutPrefix(r.Sel, ".track .inc."); ok {
			lines["track"][strings.TrimSuffix(k, " .edge")] = r.Body
		}
		if k, ok := strings.CutPrefix(r.Sel, ".sheet-key .k-"); ok {
			lines["key"][strings.TrimSuffix(k, " .key-box")] = r.Body
		}
	}
	// Those caught have the plain line; each other kind, one of its own.
	for where, n := range map[string]int{"track": 3, "key": 4} {
		seen := map[string]bool{}
		for _, body := range lines[where] {
			seen[body] = true
		}
		if len(lines[where]) != n || len(seen) != n {
			t.Errorf("%s: %v", where, lines[where])
		}
	}
}

// Selectors the templates lean on keep their rules.
func TestSheetKeepsRules(t *testing.T) {
	parallel(t)
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{".pick-all { user-select: all; }", ".acts-more {", ".acts-more .rule-actions {",
		// The days over a track are placed over it, on the overview and on a
		// rule's page: not over the track's number too.
		".lanes > svg.days { margin-left: var(--lane-n); width: calc(100% - var(--lane-n)); }",
		// A day's date goes where a seventh of the track doesn't hold it.
		".sheet-axis { container-type: inline-size; }", ".sheet-axis .dd { display: none; }", ".lanes .dd { display: none; }"} {
		if !strings.Contains(string(b), x) {
			t.Errorf("lacks %s", x)
		}
	}
}
