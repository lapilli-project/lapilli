package replay

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

func sweepIn(r rules.Rule, before *verdict.SweepPair, most int) verdict.SweepInput {
	o := verdict.Options{From: t0, To: t0.Add(2 * time.Hour)}
	return verdict.SweepInput{Rule: r, Before: before, MaxPairs: most, Options: o}
}

// The number and the "for" a rule had before a change are tried too, so the
// rule before is a row, marked; the rule as it is stays the one marked now.
func TestSweepRuleBeforeIsARow(t *testing.T) {
	r := rules.Rule{Name: "Busy", Expr: "x > 0.8", For: 10 * time.Minute}
	// 0.83 isn't a round number of the grid, nor is a "for" of 7m.
	before := &verdict.SweepPair{Number: 0.83, For: 7 * time.Minute}
	rep, err := SweepRule(context.Background(), above{"api": 0}, sweepIn(r, before, 0), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var now, was int
	for _, row := range rep.Rows {
		if row.Now {
			now++
			if row.Number != 0.8 || row.For != 10*time.Minute {
				t.Errorf("the change: %+v", row)
			}
		}
		if row.Before {
			was++
			if row.Number != 0.83 || row.For != 7*time.Minute {
				t.Errorf("before: %+v", row)
			}
		}
	}
	if now != 1 || was != 1 || rep.LeftOut != 0 {
		t.Errorf("%d rows are the change, %d before it, %d left out", now, was, rep.LeftOut)
	}
	// Without it, the grid is the rule's own.
	rep, _ = SweepRule(context.Background(), above{"api": 0}, sweepIn(r, nil, 0), time.Minute)
	if slices.ContainsFunc(rep.Rows, func(row verdict.SweepRow) bool { return row.Before || row.Number == 0.83 || row.For == 7*time.Minute }) {
		t.Errorf("a row of the rule before, with none given: %+v", rep.Rows)
	}
}

// With a most, the pairs nearest the change are kept, by steps of the number
// then of the "for"; the change and the rule before always; what was left
// out is counted, and the history is asked for no number a pair left out
// had alone.
func TestSweepRuleMaxPairs(t *testing.T) {
	r := rules.Rule{Name: "Busy", Expr: "x > 0.8", For: 10 * time.Minute}
	before := &verdict.SweepPair{Number: 0.8, For: 5 * time.Minute}
	full, err := SweepRule(context.Background(), above{"api": 0}, sweepIn(r, before, 0), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h := &askLog{above: above{"api": 0}}
	rep, err := SweepRule(context.Background(), h, sweepIn(r, before, 9), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 9 || rep.LeftOut != len(full.Rows)-9 {
		t.Fatalf("%d rows, %d left out of %d", len(rep.Rows), rep.LeftOut, len(full.Rows))
	}
	own := 0
	for _, row := range rep.Rows {
		if row.Number == 0.8 {
			own++
		}
	}
	// 8 "for"s at its own number (the rule's, the one before and the list),
	// then one step of the number.
	if own < 8 {
		t.Errorf("%d rows at the rule's own number: %+v", own, rep.Rows)
	}
	if !slices.ContainsFunc(rep.Rows, func(row verdict.SweepRow) bool { return row.Now }) || !slices.ContainsFunc(rep.Rows, func(row verdict.SweepRow) bool { return row.Before }) {
		t.Errorf("the change or the rule before isn't among the rows: %+v", rep.Rows)
	}
	numbers := map[float64]bool{}
	for _, row := range rep.Rows {
		numbers[row.Number] = true
	}
	loosest := 1.0
	for n := range numbers {
		loosest = min(loosest, n)
	}
	if len(h.asked) == 0 || slices.ContainsFunc(h.asked, func(e string) bool { return e != "x > "+formatNumber(loosest) }) {
		t.Errorf("asked %v, want only the loosest number kept (%v)", h.asked, loosest)
	}
	// Room for the two alone: the change and the rule before.
	rep, _ = SweepRule(context.Background(), above{"api": 0}, sweepIn(r, before, 2), time.Minute)
	if len(rep.Rows) != 2 || !rep.Rows[0].Before && !rep.Rows[1].Before {
		t.Errorf("%+v", rep.Rows)
	}
}

func formatNumber(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
