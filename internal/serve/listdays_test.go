package serve

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/ledger"
)

// Two weeks of days on the rules list (docs/design/one-scale.md, "Rules").

// stonesIn are the firings the stones of the week w, 0 or 1, of d stand for.
func stonesIn(d *rowDays, w int) int {
	n := 0
	for _, c := range d.Days[7*w : 7*w+7] {
		for _, s := range c.Stones {
			n += max(s.N, 1)
		}
	}
	return n
}

// A row's stones of a week add up to the count the list gives it for that
// week, judged or not, and for a team's list too; a longer span keeps the
// bars.
func TestRuleDaysAddUpToTheWeek(t *testing.T) {
	parallel(t)
	for _, kept := range []bool{true, false} {
		s := facetServerOf(t, kept)
		for _, q := range []string{"weeks=1", "weeks=1&team=payments"} {
			v := rulesFor(t, s, q)
			if v.Days == nil || len(v.Rows) == 0 || !v.Bunched {
				t.Fatalf("%v ?%s: days %v, %d rows, by kind %v", kept, q, v.Days, len(v.Rows), v.Bunched)
			}
			for _, r := range v.Rows {
				d := r.Days
				if len(d.Days) != daysDrawn || d.N[1] != r.Firings || stonesIn(d, 1) != r.Firings || stonesIn(d, 0) != d.N[0] {
					t.Errorf("%v ?%s: %s fired %d; its week says %d, its stones %d", kept, q, r.Name, r.Firings, d.N[1], stonesIn(d, 1))
				}
				black := 0
				for _, c := range d.Days[7:] {
					for _, st := range c.Stones {
						if st.Class == "b" {
							black += max(st.N, 1)
						}
					}
				}
				if !kept && black != 0 {
					t.Errorf("?%s: %s has %d stones of nothing with no record", q, r.Name, black)
				}
			}
		}
	}
	s := facetServer(t)
	for _, q := range []string{"weeks=12", "weeks=1&cols=all"} {
		if v := rulesFor(t, s, q); v.Days != nil || v.Key != nil {
			t.Errorf("?%s: days drawn", q)
		}
		if _, body, _ := get(t, s.Handler(), "/rules?"+q); !strings.Contains(body, `<svg class="spark trend"`) || strings.Contains(body, `class="days14"`) {
			t.Errorf("?%s: no bars", q)
		}
	}
}

// A day of this week that hasn't begun is empty: it isn't said to be
// unknown, nor its week to be partly so.
func TestRuleDaysYetToCome(t *testing.T) {
	parallel(t)
	s := facetServer(t)
	v := rulesFor(t, s, "weeks=1")
	for _, r := range v.Rows {
		// now is a Tuesday: the week's third day on hasn't begun.
		for i, c := range r.Days.Days[9:] {
			if c.Unread || c.Title != "" || len(c.Stones) != 0 {
				t.Errorf("%s, day %d: %+v", r.Name, 9+i, c)
			}
		}
	}
}

// The days are the days of the ledger's time zone: the one the clocks go
// back on, 25 hours long, keeps what fired in its last hour.
func TestRuleDaysOverAClockChange(t *testing.T) {
	parallel(t)
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.Loc = loc })
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	var fs []firing.Firing
	for _, at := range []time.Time{
		time.Date(2026, 10, 25, 0, 30, 0, 0, loc), time.Date(2026, 10, 25, 23, 30, 0, 0, loc),
		time.Date(2026, 10, 26, 0, 30, 0, 0, loc),
	} {
		fs = append(fs, firing.Firing{Rule: "Errors", Start: at, End: at.Add(time.Minute)})
	}
	from := time.Date(2026, 10, 21, 0, 0, 0, 0, loc)
	if err := s.l.Record(ctx, ledger.Found{From: from, To: now, Firings: fs, Run: ledger.Run{Kind: "backfill", From: from, To: now, Started: now, Finished: now}}, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	// Four weeks: the two last whole ones, from 10-19.
	v := rulesFor(t, s, "weeks=4")
	i := slices.IndexFunc(v.Rows, func(r ruleRow) bool { return r.Name == "Errors" })
	if v.Days == nil || i < 0 || v.Days.Weeks[0].Date != "10-19" || v.Days.Weeks[1].Date != "10-26" {
		t.Fatalf("days %+v, row %d", v.Days, i)
	}
	d := v.Rows[i].Days
	for day, c := range d.Days {
		want := map[int]int{6: 2, 7: 1}[day]
		if len(c.Stones) != want {
			t.Errorf("day %d: %d stones, want %d (%q)", day, len(c.Stones), want, c.Title)
		}
		// Before the first time backtested, a day isn't known.
		if unread := day < 2; c.Unread != unread {
			t.Errorf("day %d: not known %v, want %v", day, c.Unread, unread)
		}
	}
	if !slices.ContainsFunc(v.Key, func(k boardKey) bool { return k.Class == "k-h" }) || !strings.Contains(d.Name, "part not known") {
		t.Errorf("days not known aren't said: %+v, %q", v.Key, d.Name)
	}
}

// A day with more than three firings draws its row by kind, a stone a kind,
// its size by its count: the counts still add up.
func TestRuleDaysByKind(t *testing.T) {
	var dates [daysDrawn]string
	var unheld [daysDrawn]bool
	weeks := []dayWeek{{Date: "10-19"}, {Date: "10-26"}}
	var n [daysDrawn][3]int
	n[0], n[13] = [3]int{1, 1, 1}, [3]int{0, 3, 0}
	if d := drawDays("en", n, dates, unheld, [2]int{7, 7}, weeks); d.Grouped || len(d.Days[0].Stones) != 3 || len(d.Days[13].Stones) != 3 || d.Days[0].Stones[0].Class != "w" {
		t.Errorf("three a day: %+v", d)
	}
	for i := range n {
		n[i] = [3]int{1, 39, 0}
	}
	d := drawDays("en", n, dates, unheld, [2]int{7, 7}, weeks)
	if !d.Grouped || d.N != [2]int{280, 280} || stonesIn(d, 0) != 280 || stonesIn(d, 1) != 280 {
		t.Fatalf("40 a day: %v %d %d", d.N, stonesIn(d, 0), stonesIn(d, 1))
	}
	if s := d.Days[0].Stones; len(s) != 2 || s[0].Size != "s1" || s[1].Size != "s3" || s[0].Title != "1 firing" || s[1].Title != "39 firings" {
		t.Errorf("40 a day: %+v", s)
	}
}

// The states offered over the list are all, noisy, OK and didn't fire, and
// another only where it counts some or is picked; "More filters" has every
// one.
func TestRuleStatesOffered(t *testing.T) {
	parallel(t)
	s := facetServer(t)
	_, body, _ := get(t, s.Handler(), "/rules")
	over := body[strings.Index(body, `id="inst-perf"`):]
	over = over[:strings.Index(over, "</ul>")]
	for _, v := range []string{"noisy", "ok", "silent"} {
		if !strings.Contains(over, "perf="+v+`"`) {
			t.Errorf("no %s over the list: %s", v, over)
		}
	}
	if strings.Contains(over, "perf=unrecorded") {
		t.Error("a state that counts none is over the list")
	}
	if !strings.Contains(body, `name="perf" value="unrecorded"`) {
		t.Error("More filters lacks a state")
	}
}

// The list is one table: its column heads once, a group a state under its
// own row, the rules that didn't fire last, their names closed when over
// ten, and the sum its last row. What isn't judged is said once, under it.
func TestRulesOneTable(t *testing.T) {
	parallel(t)
	s := facetServer(t)
	v := rulesFor(t, s, "weeks=1")
	_, body, _ := get(t, s.Handler(), "/rules?weeks=1")
	for sub, want := range map[string]int{`<table class="list rules-list`: 1, "<thead>": 1, `class="group-row`: len(v.Groups) + 1, `<tfoot class="list-sum">`: 1, `id="g-quiet"`: 1} {
		if got := strings.Count(body, sub); got != want {
			t.Errorf("%s: %d, want %d", sub, got, want)
		}
	}
	if strings.Contains(body, fmt.Sprintf("<details><summary>%d rules", len(v.Quiet))) {
		t.Errorf("%d quiet rules are closed", len(v.Quiet))
	}
	if strings.Index(body, `id="g-quiet"`) < strings.LastIndex(body, `class="trend-col"><svg`) {
		t.Error("the rules that didn't fire aren't last")
	}
}

// Over ten rules that didn't fire, their names are behind their count.
func TestRulesQuietClosed(t *testing.T) {
	parallel(t)
	more := idleRule
	for i := range 11 {
		more += fmt.Sprintf("      - {alert: Idle%02d, expr: idle%d > 1}\n", i, i)
	}
	s := replayServer(t, 42, more)
	v := rulesFor(t, s, "")
	_, body, _ := get(t, s.Handler(), "/rules")
	if len(v.Quiet) <= 10 || !strings.Contains(body, fmt.Sprintf("<details><summary>%d rules</summary>", len(v.Quiet))) {
		t.Errorf("%d quiet rules aren't closed", len(v.Quiet))
	}
}

// The scrolling tables of the quiet windows and the reports can be reached
// with a keyboard.
func TestScrollingTablesTakeFocus(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	for path, name := range map[string]string{"/windows": "Quiet windows", "/reports": "Reports"} {
		_, body, _ := get(t, s.Handler(), path)
		if n := strings.Count(body, `class="scroll"`); n == 0 || strings.Count(body, `class="scroll" tabindex="0" role="region" aria-label="`+name+`"`) != n {
			t.Errorf("%s: %d scrolling regions, not all named and reachable", path, n)
		}
	}
}
