package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"lapilli.dev/internal/incident"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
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

// What room uses of the rules a backtest replays the sweep doesn't have: a
// rule costs one, and one more for each of the numbers RoomsOf looks at, those
// it reads and those it replays (on the right of unless, a range's).
func TestRoomCostCountsNumbers(t *testing.T) {
	for _, c := range []struct {
		expr string
		want int
	}{
		{"up == 0", 1},
		{"errors > 5 and latency > 2", 3},
		{"errors > 5 unless quiet > 3 unless calm > 2 unless idle > 1", 5},
		{"a > 1 and b > 2 and c > 3 and d > 4 and e > 5", 5},
	} {
		if got := source.RoomCost(rules.Rule{Name: "R", Expr: c.expr, For: time.Minute}); got != c.want {
			t.Errorf("%s costs %d, not %d", c.expr, got, c.want)
		}
	}
}

// unlessHistory answers a rule that differs from errors > 5 by what it
// excludes as errors > 5 does, so that such a rule catches INC-1.
type unlessHistory struct{ *history }

func (u unlessHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if strings.HasPrefix(expr, "errors > 5 unless") {
		expr = "errors > 5"
	}
	return u.history.QueryRange(ctx, expr, start, end, step)
}

// What room counts of a rule is what RoomsOf replays of it: the numbers it
// can't read (the right of unless) too, and the dearer of the rule on either
// side, as each side replays its own version. A rule with four numbers
// beside 45 more that differ doesn't fit in the 50 rules a backtest replays, on
// whichever side it is.
func TestBacktestRoomCostIsWhatRoomsOfReplays(t *testing.T) {
	parallel(t)
	const chain = "      - alert: Errors\n        expr: errors > 5 unless quiet > 3 unless calm > 2 unless idle > 1\n        for: %s\n"
	const plain = "      - alert: Errors\n        expr: errors > 5\n        for: %s\n"
	// 46 rules that differ, none of which fires but one: the one that catches INC-1
	// has the rules left of 50, 4, and costs 5 or 2.
	filler := ""
	for i := 1; i <= 45; i++ {
		filler += fmt.Sprintf("      - alert: E%02d\n        expr: quiet > 5\n        for: 30m\n", i)
	}
	for name, c := range map[string]struct{ before, after string }{
		"the side after has the numbers it can't read": {fmt.Sprintf(plain, "2m"), fmt.Sprintf(chain, "3m") + filler},
		"the side before has them":                     {fmt.Sprintf(chain, "2m"), fmt.Sprintf(plain, "3m") + filler},
	} {
		b := btServingOn(t, unlessHistory{&history{}}, rulesOf(c.before))
		_, rep := b.done(t, b.plain, btBody(rulesOf(c.before), rulesOf(c.after), map[string]any{"days": 3, "room": true}))
		sum, _ := rep["summary"].(map[string]any)
		tally, _ := sum["rooms"].(map[string]any)
		if rep["rooms_cut"] != true || tally["over"] != float64(1) {
			t.Errorf("%s: a rule that costs 5 of the 4 left fits: rooms_cut %v, tally %v", name, rep["rooms_cut"], tally)
		}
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

// A replayed number (one whose values couldn't be read) goes through the pull
// request's port with the rule's own words alone: its operator, bound, the
// expression, whether it is on the right of unless, the stricter one tried and
// whether that still caught the incident, and that it was replayed; never
// what the history's values reached or the most they allowed, in the JSON or
// the Markdown.
func TestBacktestPortKeepsReplayedNumbersOwn(t *testing.T) {
	at := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)
	inc := func(rules ...string) verdict.IncidentResult {
		ir := verdict.IncidentResult{Incident: incident.Incident{ID: "INC-1", Start: at}}
		for _, r := range rules {
			ir.CaughtBy = append(ir.CaughtBy, verdict.Catch{Rule: r})
		}
		return ir
	}
	room := func(ns ...verdict.RoomNumber) verdict.Room {
		r := verdict.Room{Incident: "INC-1", Start: at, Rule: "Quiet", For: 5 * time.Minute, ByNumber: ns,
			ByFor: &verdict.RoomFor{Longest: 40 * time.Minute, Held: 41 * time.Minute, From: time.Minute, Next: 10 * time.Minute, NextCaught: true}}
		r.Judge()
		return r
	}
	read := verdict.RoomNumber{Op: ">", Bound: 5, Reached: 7.7, Most: 6.1, Next: 6, NextCaught: true}
	replayed := verdict.RoomNumber{Op: ">", Bound: 5, Of: "quiet", Unless: true, Next: 4, Replayed: true}
	c := &verdict.Comparison{From: at.Add(-time.Hour), To: at.Add(time.Hour), Incidents: []verdict.IncidentChange{},
		Rules:  []verdict.RuleChange{{Rule: "Quiet", Before: &verdict.RuleResult{Rule: "Quiet"}, After: &verdict.RuleResult{Rule: "Quiet"}}},
		Before: &verdict.Report{From: at.Add(-time.Hour), To: at.Add(time.Hour), Incidents: []verdict.IncidentResult{inc("Quiet")}},
		After:  &verdict.Report{From: at.Add(-time.Hour), To: at.Add(time.Hour), Incidents: []verdict.IncidentResult{inc("Quiet")}}}
	c.Summarize(true)
	c.SetRooms(nil, []verdict.Room{room(read, replayed)}, false, false)
	c.RoomsFromRuleOnly()
	raw, err := reportForPullRequest(c)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	rows, _ := m["rooms"].([]any)
	if len(rows) == 0 {
		t.Fatalf("no rooms: %s", raw)
	}
	var sawReplayed bool
	for _, x := range rows {
		after, _ := x.(map[string]any)["after"].(map[string]any)
		nums, _ := after["by_number"].([]any)
		for _, y := range nums {
			n := y.(map[string]any)
			for k := range n {
				switch k {
				case "op", "bound", "of", "unless", "next", "next_caught", "replayed":
				default:
					t.Errorf("a number's %q came through the port: %v", k, n)
				}
			}
			if n["replayed"] == true {
				sawReplayed = true
				if n["unless"] != true || n["of"] != "quiet" || n["next"] != float64(4) {
					t.Errorf("the replayed number lost what is the rule's own: %v", n)
				}
			}
		}
	}
	if !sawReplayed {
		t.Errorf("no replayed number kept: %s", raw)
	}
	var b bytes.Buffer
	if err := verdict.CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	for _, not := range []string{"at most", "reached", "7.7", "6.1", "most"} {
		if strings.Contains(b.String(), not) {
			t.Errorf("%q in the port's Markdown:\n%s", not, b.String())
		}
	}
	if !strings.Contains(b.String(), "unless quiet > 5: 4 misses") {
		t.Errorf("the replayed number isn't in the Markdown as the rule says it:\n%s", b.String())
	}
}
