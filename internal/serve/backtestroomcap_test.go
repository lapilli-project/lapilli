package serve

import (
	"fmt"
	"html/template"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// Room counts toward the 50 rules a backtest replays: a request at the
// cap, whose sweep has no room, gets no room either, said as left out by the
// rules and not as time, and no variant of a rule it never sent is asked.
func TestBacktestRoomHeldToTheRules(t *testing.T) {
	parallel(t)
	h := &history{}
	b := btServingOn(t, h, rulesOf(errorsRule))
	longer := strings.Replace(errorsRule, "for: 2m", "for: 30m", 1)
	after := longer
	for i := 1; i <= 49; i++ {
		after += fmt.Sprintf("      - alert: E%02d\n        expr: errors > 5\n        for: 30m\n", i)
	}
	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(after), map[string]any{"days": 3, "room": true, "sweep": true}))
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["rooms"].(map[string]any)
	if rep["rooms_cut"] != true || tally["over"] == nil || tally["over"] == float64(0) {
		t.Errorf("rooms_cut %v, rooms tally %v", rep["rooms_cut"], tally)
	}
	if rows, _ := rep["rooms"].([]any); len(rows) != 0 {
		t.Errorf("rooms of rules past the cap: %v", rows)
	}
	if !strings.Contains(md, "left out of the room: past the rules a backtest replays") || strings.Contains(md, "wasn't worked out in time") {
		t.Errorf("not said as left out by the rules:\n%s", md)
	}
}

// What room uses of the rules a backtest replays the sweep doesn't have: with
// a rule that has numbers, the pairs left are fewer.
func TestRoomCostCountsNumbers(t *testing.T) {
	r := rules.Rule{Name: "R", Expr: "errors > 5 and latency > 2", For: time.Minute}
	if got := roomCost(r); got < 2 {
		t.Errorf("a rule with numbers costs %d", got)
	}
	if got := roomCost(rules.Rule{Name: "R", Expr: "up == 0", For: time.Minute}); got != 1 {
		t.Errorf("a rule with no number costs %d", got)
	}
}

// A "for" one step past the 48 hours a request has isn't tried: the rule has
// none longer.
func TestCapRoomFor(t *testing.T) {
	rm := verdict.Room{For: 30 * time.Hour, ByFor: &verdict.RoomFor{Longest: 40 * time.Hour, Next: 60 * time.Hour, NextCaught: true}}
	capRoomFor(&rm)
	if rm.ByFor == nil || rm.ByFor.Next != 0 || !rm.ByFor.None(rm.For) {
		t.Errorf("%+v", rm.ByFor)
	}
	ok := verdict.Room{For: 10 * time.Hour, ByFor: &verdict.RoomFor{Longest: 20 * time.Hour, Next: 20 * time.Hour, NextCaught: true}}
	capRoomFor(&ok)
	if ok.ByFor.Next != 20*time.Hour {
		t.Errorf("a step within the limit: %+v", ok.ByFor)
	}
}

// A sweep's JSON and Markdown leave out how many incidents are about a rule
// (about, "of M"): a rule that never fires would learn which incidents its
// labels match.
func TestBacktestSweepSaysNothingAbout(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	var mds []string
	for _, service := range []string{"checkout", "elsewhere"} {
		mk := func(n string) string {
			return "      - alert: Quiet\n        expr: errors > " + n + "\n        for: 2m\n        labels: {service: " + service + "}\n"
		}
		md, rep := b.done(t, b.plain, btBody(rulesOf(mk("7")), rulesOf(mk("8")), map[string]any{"days": 3, "sweep": true}))
		rows := sweepRows(rep)["Quiet"]
		if len(rows) == 0 {
			t.Fatalf("no rows:\n%s", md)
		}
		for _, r := range rows {
			c, _ := r["chosen"].(map[string]any)
			if _, ok := c["about"]; ok {
				t.Errorf("about in %v", c)
			}
			if _, ok := c["caught"]; !ok && c["firings"] == nil {
				t.Errorf("no caught: %v", c)
			}
		}
		if strings.Contains(md, " of 1 |") || strings.Contains(md, "are about this rule") || strings.Contains(md, "is about this rule") {
			t.Errorf("an of M in the comment:\n%s", md)
		}
		mds = append(mds, md)
	}
	if mds[0] != mds[1] {
		t.Errorf("the comment says which labels the rule has:\n%s\n---\n%s", mds[0], mds[1])
	}
}

// MCP's compare with room gives what the rule says and the yes or no of a
// replay, none of the values the history answered, as a pull request's
// backtest does.
func TestMCPCompareRoomHasNoHistoryValues(t *testing.T) {
	s, _ := keptRoomServer(t, nil)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	cs := connect(t, ts.URL, incEditor)
	probe := "groups:\n  - name: probe\n    rules:\n      - alert: Probe\n        expr: errors > 0.5\n        for: 38m\n        labels: {service: checkout}\n"
	var out compareOut
	failed, text := call(t, cs, "compare", map[string]any{"rules": probe, "room": true}, &out)
	if failed {
		t.Fatal(text)
	}
	if !strings.Contains(text, `"rooms"`) {
		t.Fatalf("no rooms asked for:\n%s", text)
	}
	// Left 0, as the rows of a comparison are given: nothing the history said.
	if m := regexp.MustCompile(`"(reached|most|longest_ns|held_ns)":\s*[-1-9.]`).FindString(text); m != "" {
		t.Errorf("compare's room gives %s, a value the history answered", m)
	}
}

// --rooms=false: the history is asked nothing for room, an incident's
// backtest too.
func TestIncidentBacktestRoomsOff(t *testing.T) {
	ctx := t.Context()
	for _, off := range []bool{false, true} {
		s, _ := roomServer(t)
		s.cfg.NoRooms = off
		b, err := s.backtestIncident(ctx, "INC-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(b.View.Rooms); off && got > 0 || !off && got == 0 {
			t.Errorf("rooms off %v: %d rooms", off, got)
		}
	}
}

// A rule's expression reaches a room's line, and a near miss's, as written,
// a bidi override among it: shown as \u{202e}, not acted on.
func TestRoomTextHasNoBidi(t *testing.T) {
	r := rules.Rule{Name: "Errors", Expr: "errors{path=\"‮etadpu\"} > 0.5 and latency > 2", For: 5 * time.Minute}
	of := ""
	for _, b := range r.Bounds() {
		if b.Of != "" && of == "" {
			of = b.Of
		}
	}
	if !strings.ContainsRune(of, '‮') {
		t.Fatalf("setup: %q", of)
	}
	rm := verdict.Room{Incident: "INC-1", Rule: "Errors", For: 5 * time.Minute,
		ByNumber: []verdict.RoomNumber{{Op: ">", Bound: 0.5, Of: of, Reached: 1, Most: 0.9}}}
	for _, l := range roomTexts("en", rm) {
		if esc := template.HTMLEscapeString(l.Text); strings.ContainsRune(esc, '‮') {
			t.Errorf("a room's line carries U+202E: %q", esc)
		}
	}
	reached := 1.0
	nm := verdict.NearMiss{Rule: "Errors", Value: &verdict.ByValue{Op: ">", Bound: 0.5, Of: of, Reached: &reached, New: 0.4}}
	if esc := template.HTMLEscapeString(nearText("en", nm).Text); strings.ContainsRune(esc, '‮') {
		t.Errorf("a near miss's line carries U+202E: %q", esc)
	}
}
