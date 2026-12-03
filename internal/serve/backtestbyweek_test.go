package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// by_week and intervals of a pull request backtest's request: the comment
// gains the weeks, folded, and the precisions' ranges; the report gains
// by_week, the tally and precision_interval. Without either, the comment
// and the report are as they were.
func TestBacktestByWeekIntervals(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	ask := func(more map[string]any) (string, map[string]any) {
		m := map[string]any{"days": 14}
		for k, v := range more {
			m[k] = v
		}
		return b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(errorsLate), m))
	}
	plainMD, plainRep := ask(nil)
	if strings.Contains(plainMD, "Week by week") {
		t.Errorf("weeks, not asked for:\n%s", plainMD)
	}
	if _, ok := plainRep["by_week"]; ok {
		t.Errorf("by_week in a report not asked for: %v", plainRep["by_week"])
	}
	if md, _ := ask(map[string]any{"by_week": false, "intervals": false}); md != plainMD {
		t.Errorf("false is not as if left out:\n%s\n%s", md, plainMD)
	}

	md, rep := ask(map[string]any{"by_week": true})
	if !strings.Contains(md, "Week by week") {
		t.Errorf("the comment has no weeks:\n%s", md)
	}
	rows, _ := rep["by_week"].([]any)
	sum, _ := rep["summary"].(map[string]any)
	if len(rows) == 0 || sum["weeks"] == nil {
		t.Errorf("the report's by_week %v, summary weeks %v", rows, sum["weeks"])
	}
	if !strings.Contains(md, "<details><summary>Week by week</summary>") || !strings.Contains(md, "An incident is lost in the week starting") {
		t.Errorf("the weeks aren't folded with their tally:\n%s", md)
	}

	md, rep = ask(map[string]any{"intervals": true})
	if _, ok := rep["by_week"]; ok || strings.Contains(md, "Week by week") {
		t.Errorf("weeks from intervals alone")
	}
	if !hasInterval(rep) {
		t.Errorf("no precision_interval in the report: %v", rep)
	}
	if hasInterval(plainRep) {
		t.Errorf("a precision_interval not asked for")
	}
	if !strings.Contains(md, "14% (") {
		t.Errorf("the comment has no range beside the precision:\n%s", md)
	}
	if strings.Contains(plainMD, "14% (") {
		t.Errorf("a range not asked for:\n%s", plainMD)
	}
	if code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(rulesOf(errorsRule), rulesOf(errorsLate), map[string]any{"by_week": "yes"})); code != 400 {
		t.Errorf("by_week a string: %d %v", code, m)
	}
}

// hasInterval says some rule of the report's sides has a precision_interval.
func hasInterval(rep map[string]any) bool {
	for _, side := range []string{"before", "after"} {
		s, _ := rep[side].(map[string]any)
		rs, _ := s["rules"].([]any)
		for _, x := range rs {
			if m, _ := x.(map[string]any); m["precision_interval"] != nil {
				return true
			}
		}
	}
	changes, _ := rep["rules"].([]any)
	for _, x := range changes {
		m, _ := x.(map[string]any)
		for _, side := range []string{"before", "after"} {
			if r, _ := m[side].(map[string]any); r["precision_interval"] != nil {
				return true
			}
		}
	}
	return false
}

// room of a pull request backtest's request: the comment gains "Still
// caught, with little room now", the report rooms and the summary's tally,
// with no label of a series; without it, none of them.
func TestBacktestRoom(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	longer := strings.Replace(errorsRule, "for: 2m", "for: 30m", 1)
	ask := func(more map[string]any) (string, map[string]any) {
		m := map[string]any{"days": 3}
		for k, v := range more {
			m[k] = v
		}
		return b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), m))
	}
	plainMD, plainRep := ask(nil)
	if strings.Contains(plainMD, "little room") {
		t.Errorf("room, not asked for:\n%s", plainMD)
	}
	if _, ok := plainRep["rooms"]; ok {
		t.Errorf("rooms in a report not asked for: %v", plainRep["rooms"])
	}
	if sum, _ := plainRep["summary"].(map[string]any); sum["rooms"] != nil {
		t.Errorf("summary rooms not asked for: %v", sum["rooms"])
	}
	if md, _ := ask(map[string]any{"room": false}); md != plainMD {
		t.Errorf("false is not as if left out:\n%s\n%s", md, plainMD)
	}

	md, rep := ask(map[string]any{"room": true})
	for _, w := range []string{"#### Still caught, with little room now", "| `INC-1` | `Errors` |", "`for 30m: 1h misses`",
		"Of 1 incident the changed rules still catch, looked at for room: 1 has little room now, 0 had little room before too (not listed)."} {
		if !strings.Contains(md, w) {
			t.Errorf("no %q in the comment:\n%s", w, md)
		}
	}
	rooms, _ := rep["rooms"].([]any)
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["rooms"].(map[string]any)
	if len(rooms) != 1 || tally["looked"] != float64(1) || tally["little_now"] != float64(1) {
		t.Errorf("the report's rooms %v, summary rooms %v", rooms, sum["rooms"])
	}
	// What the history answered stays out of the comment and the report:
	// only the rule's own for and numbers, and whether a step still caught.
	js, _ := json.Marshal(rep)
	for _, not := range []string{`"labels"`, "checkout", `"longest_ns"`, `"held_ns"`, `"from_ns"`, `"reached"`, `"most"`, "at most"} {
		if strings.Contains(string(js), not) || strings.Contains(md, not) {
			t.Errorf("%q in the answer:\n%s\n%s", not, js, md)
		}
	}
	if row, _ := rooms[0].(map[string]any); row != nil {
		after, _ := row["after"].(map[string]any)
		byFor, _ := after["by_for"].(map[string]any)
		if byFor["next_ns"] == nil || byFor["next_caught"] != false || after["little"] != true {
			t.Errorf("what the rule says of its room: %v", after)
		}
	}
	if code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), map[string]any{"room": "yes"})); code != 400 {
		t.Errorf("room a string: %d %v", code, m)
	}
}

// Room is looked at last, within half of the time left: a backtest with too
// little of it left says so (rooms_cut) and still holds the change to the
// incidents; room never takes the time fail_missed needs.
func TestBacktestRoomCutWhenTimeIsShort(t *testing.T) {
	parallel(t)
	b := btServer(t, nil, "", func(c *Config) {
		dir := filepath.Join(t.TempDir(), "rules")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "shop.yaml"), []byte(rulesOf(errorsRule)), 0o644)
		c.RulesPath = dir
		c.BacktestTimeout = 90 * time.Second // half of it is under a minute
	})
	longer := strings.Replace(errorsRule, "for: 2m", "for: 30m", 1)
	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), map[string]any{"days": 3, "room": true, "fail_missed": true}))
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["rooms"].(map[string]any)
	if tally["cut"] != true || tally["looked"] != float64(0) || rep["rooms"] == nil || sum["missed_checked"] != true {
		t.Errorf("summary %v, rooms %v\n%s", sum, rep["rooms"], md)
	}
	if !strings.Contains(md, "The room wasn't worked out in time for every incident.") {
		t.Errorf("the comment doesn't say it was cut:\n%s", md)
	}
}
