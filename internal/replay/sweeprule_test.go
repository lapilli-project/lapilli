package replay

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

func sweepIn(r rules.Rule, before *verdict.SweepPair, most int) verdict.SweepInput {
	o := verdict.Options{From: t0, To: t0.Add(2 * time.Hour)}
	// The keep_firing_fors are asked for apart (TestSweepKeeps): these count
	// the history the grid asks for.
	return verdict.SweepInput{Rule: r, Before: before, MaxPairs: most, Options: o, NoKeep: true}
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

// raw answers "x" with every value of above's wave, as a Grafana rule asks.
type raw struct{ above }

func (h raw) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if expr == "x" {
		expr = "x > -1"
	}
	return h.above.QueryRange(ctx, expr, start, end, step)
}

// A Grafana rule's number is swept as a cross: its own "for" with each
// number, and its own number with each "for"; the rule before is a row of its
// own; each row fires as the rule written with its number and "for" does.
func TestSweepRuleGrafanaCross(t *testing.T) {
	grafana := func(n, forOf string) rules.Rule {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: Busy
        condition: C
        for: ` + forOf + `
        noDataState: OK
        data:
          - {refId: A, datasourceUid: prom, model: {expr: x, instant: true}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [` + n + `]}}]}}
`))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%+v %v", rs, err)
		}
		return rs[0]
	}
	r := grafana("0.8", "10m")
	h := raw{above{"api": 0}}
	before := &verdict.SweepPair{Number: 0.83, For: 7 * time.Minute}
	rep, err := SweepRule(context.Background(), h, sweepIn(r, before, 0), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.NumberSwept || rep.Grid != "cross" || rep.Op != ">" {
		t.Fatalf("%+v", rep)
	}
	var now, was int
	numbers, fors := map[float64]bool{}, map[time.Duration]bool{}
	for _, row := range rep.Rows {
		numbers[row.Number], fors[row.For] = true, true
		if row.Number != 0.8 && row.For != 10*time.Minute && !row.Before {
			t.Errorf("a pair off the cross: %+v", row)
		}
		if row.Now {
			now++
		}
		if row.Before {
			was++
			if row.Number != 0.83 || row.For != 7*time.Minute {
				t.Errorf("before: %+v", row)
			}
		}
	}
	// Nine numbers at most with the rule's own "for", and the "for"s with its
	// own number: no more than their sum, and less one for the pair they share,
	// and the rule before's.
	if now != 1 || was != 1 || len(rep.Rows) > len(numbers)+len(fors) || len(numbers) < 6 || len(numbers) > 10 {
		t.Errorf("%d rows, %d numbers, %d fors, now %d, before %d", len(rep.Rows), len(numbers), len(fors), now, was)
	}
	// A row fires as the rule written with its number and "for" does.
	for _, row := range rep.Rows {
		if row.Now || row.Chosen.Firings == 0 && row.Number == 0.8 {
			continue
		}
		want := grafana(strconv.FormatFloat(row.Number, 'g', -1, 64), row.For.String())
		ran, fs := Run(context.Background(), h, []Version{{Rules: []rules.Rule{want}}}, t0, t0.Add(2*time.Hour), time.Minute, 1)
		if len(ran) != 1 || ran[0].Unsupported != "" {
			t.Fatalf("%+v", ran)
		}
		if got := row.Chosen.Firings; got != len(fs) {
			t.Errorf("number %v for %s: %d firings in the sweep, %d in a replay", row.Number, row.For, got, len(fs))
		}
	}
	// Held to a few pairs, the rule as it is and before stay.
	rep, err = SweepRule(context.Background(), h, sweepIn(r, before, 6), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	now, was = 0, 0
	for _, row := range rep.Rows {
		if row.Now {
			now++
		}
		if row.Before {
			was++
		}
	}
	if len(rep.Rows) != 6 || now != 1 || was != 1 || rep.LeftOut == 0 {
		t.Errorf("%d rows, now %d, before %d, %d left out", len(rep.Rows), now, was, rep.LeftOut)
	}
}
