package serve

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// sweepRows are the rows of the sweeps in a backtest's report, by rule.
func sweepRows(rep map[string]any) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	sweeps, _ := rep["sweeps"].([]any)
	for _, x := range sweeps {
		sw, _ := x.(map[string]any)
		name, _ := sw["rule"].(string)
		rows, _ := sw["rows"].([]any)
		for _, y := range rows {
			row, _ := y.(map[string]any)
			out[name] = append(out[name], row)
		}
	}
	return out
}

// sweep of a pull request backtest's request: the comment gains "Around the
// changed rules", the report sweeps and the summary's tally, counts alone;
// without it, none of them.
func TestBacktestSweep(t *testing.T) {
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
	if strings.Contains(plainMD, "Around") {
		t.Errorf("a sweep, not asked for:\n%s", plainMD)
	}
	if _, ok := plainRep["sweeps"]; ok {
		t.Errorf("sweeps in a report not asked for: %v", plainRep["sweeps"])
	}
	if sum, _ := plainRep["summary"].(map[string]any); sum["sweeps"] != nil {
		t.Errorf("summary sweeps not asked for: %v", sum["sweeps"])
	}
	if md, _ := ask(map[string]any{"sweep": false}); md != plainMD {
		t.Errorf("false is not as if left out:\n%s\n%s", md, plainMD)
	}

	md, rep := ask(map[string]any{"sweep": true})
	for _, w := range []string{"#### Around the changed rules", "Around a changed rule (", "\n\nAround `Errors`'s change\n\n", "← the change", "← before the change",
		"1 rule swept around its change; it picks nothing"} {
		if !strings.Contains(md, w) {
			t.Errorf("no %q in the comment:\n%s", w, md)
		}
	}
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["sweeps"].(map[string]any)
	rows := sweepRows(rep)["Errors"]
	if tally["swept"] != float64(1) || tally["more"] != float64(0) || len(rows) < 2 {
		t.Errorf("the summary's sweeps %v, rows %v", sum["sweeps"], rows)
	}
	var now, before int
	for _, r := range rows {
		if r["now"] == true {
			now++
			if r["for_ns"] != float64(30*time.Minute) || r["number"] != float64(5) {
				t.Errorf("the change row: %v", r)
			}
		}
		if r["before"] == true {
			before++
			if r["for_ns"] != float64(2*time.Minute) || r["number"] != float64(5) {
				t.Errorf("the before row: %v", r)
			}
		}
	}
	if now != 1 || before != 1 {
		t.Errorf("%d rows are the change, %d before it", now, before)
	}
	// Only counts of firings, what was caught and how soon, and the rule's
	// own numbers and "for"s: no other field of a row.
	for _, r := range rows {
		for k := range r {
			if !slices.Contains([]string{"number", "for_ns", "now", "before", "on_front", "chosen", "checked", "checked_vs_now"}, k) {
				t.Errorf("a row has %q: %v", k, r)
			}
		}
		for _, part := range []string{"chosen", "checked"} {
			p, _ := r[part].(map[string]any)
			for k := range p {
				if !slices.Contains([]string{"firings", "black", "no_record", "about", "caught", "delay_ns"}, k) {
					t.Errorf("a part of a row has %q: %v", k, p)
				}
			}
		}
	}
	js, _ := json.Marshal(rep["sweeps"])
	for _, not := range []string{`"labels"`, "checkout", `"reached"`, `"most"`} {
		if strings.Contains(string(js), not) || strings.Contains(md, not) {
			t.Errorf("%q in the answer:\n%s\n%s", not, js, md)
		}
	}
	if code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), map[string]any{"sweep": "yes"})); code != 400 {
		t.Errorf("sweep a string: %d %v", code, m)
	}
	// A change that tunes nothing: nothing to sweep, said, and not cut.
	renamed := strings.Replace(errorsRule, "expr: errors > 5", "expr: errors > 5 and errors < 9", 1)
	md2, rep2 := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(renamed), map[string]any{"days": 3, "sweep": true}))
	sum2, _ := rep2["summary"].(map[string]any)
	tally2, _ := sum2["sweeps"].(map[string]any)
	if tally2["swept"] != float64(0) || tally2["cut"] == true || !strings.Contains(md2, "nothing to sweep") {
		t.Errorf("a change that tunes nothing: %v\n%s", sum2["sweeps"], md2)
	}
}

// The pairs of a sweep count toward the 50 rules a backtest replays, with
// the rules that differ: those nearest the change are kept, the change and
// the rule before always, and what was left out is said.
func TestBacktestSweepPairsCounted(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	before, after := rulesOf(errorsRule), rulesOf(strings.Replace(errorsRule, "for: 2m", "for: 30m", 1))
	// Twenty more rules differ, each in its "for": 21 in all, which leaves
	// 29 of the 50 for the sweeps of the first three by name.
	for i := range 20 {
		before += fmt.Sprintf("      - {alert: Zed%02d, expr: errors > 5, for: 2m}\n", i)
		after += fmt.Sprintf("      - {alert: Zed%02d, expr: errors > 5, for: 3m}\n", i)
	}
	_, rep := b.done(t, b.plain, btBody(before, after, map[string]any{"days": 3, "sweep": true}))
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["sweeps"].(map[string]any)
	by := sweepRows(rep)
	total := 0
	for _, rows := range by {
		total += len(rows)
	}
	if tally["swept"] != float64(3) || tally["more"] != float64(18) || total > 29 || total < 2*3 {
		t.Fatalf("summary sweeps %v, %d pairs in all: %v", sum["sweeps"], total, by)
	}
	rows := by["Errors"]
	var now, was, sameNumber int
	for _, r := range rows {
		if r["now"] == true {
			now++
		}
		if r["before"] == true {
			was++
		}
		if r["number"] == float64(5) {
			sameNumber++
		}
	}
	// The nearest by steps of the number first: the rule's own number with
	// each "for", before another number.
	if now != 1 || was != 1 || sameNumber < len(rows)-1 || len(rows) > 29/3 {
		t.Errorf("Errors' rows: %d, %d the change, %d before it, %d at its own number", len(rows), now, was, sameNumber)
	}
	var left float64
	for _, x := range rep["sweeps"].([]any) {
		sw, _ := x.(map[string]any)
		if sw["rule"] == "Errors" {
			left, _ = sw["left_out"].(float64)
		}
	}
	if left == 0 {
		t.Errorf("no pairs said left out of Errors' sweep: %v", rep["sweeps"])
	}
}

// Rules enough that no pair is left: the sweeps are cut, not made.
func TestBacktestSweepNoRoomLeft(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	before, after := "", ""
	for i := range 49 {
		before += fmt.Sprintf("      - {alert: Zed%02d, expr: errors > 5, for: 2m}\n", i)
		after += fmt.Sprintf("      - {alert: Zed%02d, expr: errors > 5, for: 3m}\n", i)
	}
	head := "groups:\n  - name: shop\n    rules:\n"
	_, rep := b.done(t, b.plain, btBody(head+before, head+after, map[string]any{"days": 3, "sweep": true}))
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["sweeps"].(map[string]any)
	// Left out for the 50 rules a backtest replays, not for time that ran out.
	if tally["cut"] == true || tally["swept"] != float64(0) || tally["more"] != float64(49) || rep["sweeps"] == nil {
		t.Errorf("49 rules that differ leave 1 of 50: %v", sum["sweeps"])
	}
}

// The sweep is made after the room, within half of the time left: a
// backtest with too little of it left says so (sweeps_cut) and still holds
// the change to the incidents.
func TestBacktestSweepCutWhenTimeIsShort(t *testing.T) {
	parallel(t)
	b := btServer(t, nil, "", func(c *Config) {
		dir := filepath.Join(t.TempDir(), "rules")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "shop.yaml"), []byte(rulesOf(errorsRule)), 0o644)
		c.RulesPath = dir
		c.BacktestTimeout = 90 * time.Second // half of it is under a minute
	})
	longer := strings.Replace(errorsRule, "for: 2m", "for: 30m", 1)
	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), map[string]any{"days": 3, "sweep": true, "fail_missed": true}))
	sum, _ := rep["summary"].(map[string]any)
	tally, _ := sum["sweeps"].(map[string]any)
	if tally["cut"] != true || tally["swept"] != float64(0) || sum["missed_checked"] != true {
		t.Errorf("summary %v\n%s", sum, md)
	}
	if !strings.Contains(md, "The sweeps weren't finished in time") {
		t.Errorf("the comment doesn't say it was cut:\n%s", md)
	}
}

// A change to a rule's keep_firing_for alone is swept by its keeps: the
// comment's table has KEEP_FIRING_FOR first, the keep before the change
// marked, and the report's sweep has keep_firing_for rows and no grid.
func TestBacktestSweepKeepAlone(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	kept := strings.Replace(errorsRule, "for: 2m\n", "for: 2m\n        keep_firing_for: 10m\n", 1)
	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(kept), map[string]any{"days": 3, "sweep": true}))
	for _, w := range []string{"#### Around the changed rules", "\n\nAround `Errors`'s change\n\n", "| KEEP_FIRING_FOR | Firings |", "← the change", "← before the change", "1 rule swept around its change"} {
		if !strings.Contains(md, w) {
			t.Errorf("no %q in the comment:\n%s", w, md)
		}
	}
	sweeps, _ := rep["sweeps"].([]any)
	if len(sweeps) != 1 {
		t.Fatalf("sweeps: %v", rep["sweeps"])
	}
	sw, _ := sweeps[0].(map[string]any)
	keeps, _ := sw["keep_firing_for"].([]any)
	var now, before int
	for _, x := range keeps {
		r, _ := x.(map[string]any)
		if r["now"] == true && r["keep_firing_for_ns"] == float64(10*time.Minute) {
			now++
		}
		if r["before"] == true && r["keep_firing_for_ns"] == nil {
			before++
		}
	}
	if len(keeps) < 5 || now != 1 || before != 1 || len(sweepRows(rep)["Errors"]) != 0 {
		t.Errorf("keep rows %d, the change %d, before it %d, grid rows %d: %v", len(keeps), now, before, len(sweepRows(rep)["Errors"]), sw)
	}
}
