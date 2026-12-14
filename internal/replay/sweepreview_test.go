package replay

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// mathRule is a Grafana rule over x whose condition is expr.
func mathRule(t *testing.T, expr, forOf string) rules.Rule {
	t.Helper()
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
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '` + expr + `'}}
`))
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	return rs[0]
}

// spent answers as raw does until it has answered left times, and then as a
// history whose next request would end past the deadline.
type spent struct {
	raw
	left, asked int
}

func (h *spent) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if h.asked++; h.asked > h.left {
		return nil, prom.ErrPastDeadline
	}
	return h.raw.QueryRange(ctx, expr, start, end, step)
}

// Out of time, a sweep asked for what it has answers the rows judged, the
// rule as it is and those nearest it first, and counts the rest as left out;
// one not asked for that fails as before, as does one with no time for the
// rule as it is.
func TestSweepRulePartial(t *testing.T) {
	r := mathRule(t, "$A > 0.8 && $A < 2", "10m")
	sweep := func(left int, partial bool) (*verdict.SweepReport, *spent, error) {
		h := &spent{raw: raw{above{"api": 0}}, left: left}
		in := sweepIn(r, nil, 0)
		in.Grid, in.Partial = true, partial
		rep, err := SweepRule(context.Background(), h, in, time.Minute)
		return rep, h, err
	}
	whole, h, err := sweep(1<<30, true)
	if err != nil {
		t.Fatal(err)
	}
	total, each := len(whole.Rows), h.asked/len(whole.Rows)
	rep, _, err := sweep(5*each, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 5 || rep.LeftOut != total-5 || rep.Replays != 5 {
		t.Errorf("%d rows of %d, %d left out, %d replays", len(rep.Rows), total, rep.LeftOut, rep.Replays)
	}
	now := 0
	for _, row := range rep.Rows {
		if row.Now {
			now++
		} else if row.Moves != 0 {
			t.Errorf("a number moved before the rule's own numbers had their nearest \"for\"s: %+v", row)
		}
	}
	if now != 1 {
		t.Errorf("%d rows are the rule as it is", now)
	}
	if _, _, err := sweep(5*each, false); err == nil {
		t.Error("a sweep not asked for part of it answered one")
	}
	if _, _, err := sweep(0, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("no time for the rule as it is: %v", err)
	}
}

// Held to a few pairs, a sweep around a change gives them to the number the
// change moved first.
func TestSweepRuleRoomGoesToTheChange(t *testing.T) {
	r := mathRule(t, "$A > 0.8 && $A < 2", "10m")
	// Room for the rule as it is, the rule before, the rule's own numbers
	// with the seven other "for"s, and three of the four pairs a step away.
	in := sweepIn(r, &verdict.SweepPair{For: 10 * time.Minute}, 12)
	in.BeforeNumbers = []float64{0.8, 3}
	rep, err := SweepRule(context.Background(), raw{above{"api": 0}}, in, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	moved := map[int]int{}
	for _, row := range rep.Rows {
		if row.Moves != 0 && !row.Before {
			moved[row.Moves]++
		}
	}
	if moved[2] != 2 || moved[1] != 1 {
		t.Errorf("pairs moving each number: %v of %d rows", moved, len(rep.Rows))
	}
}

// The counts of replays the docs and the help give are those of a rule with
// the most "for"s, one of its own that isn't in the list: one number's cross
// and grid, and four numbers'.
func TestSweepReplayCountsAsDocumented(t *testing.T) {
	count := func(expr string, grid bool) int {
		rep, err := SweepRule(context.Background(), raw{above{"api": 0}}, func() verdict.SweepInput {
			in := sweepIn(mathRule(t, expr, "3m"), nil, 0)
			in.Grid = grid
			return in
		}(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return rep.Replays
	}
	one, oneGrid := count("$A > 0.8", false), count("$A > 0.8", true)
	four := "$A > 0.8 || $A > 90 || $A > 900 || $A > 9000"
	cross, grid := count(four, false), count(four, true)
	if one != 17 || oneGrid != 81 || cross != 41 || grid != 297 {
		t.Fatalf("replays: %d and %d of one number, %d and %d of four: say so in docs/limits.md, docs/design/backtestcases.md and --sweep-grid's help", one, oneGrid, cross, grid)
	}
	for file, says := range map[string][]string{
		"../../docs/limits.md":               {"up to 81", "41 replays, or 297 with"},
		"../../docs/design/backtestcases.md": {"at most 17 replays for one number", "every pair is up to 81", "(297)"},
		"../../cmd/lapilli/verdict.go":       {"up to 81 for one number"},
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(b)), " ")
		for _, want := range says {
			if !strings.Contains(text, want) {
				t.Errorf("%s doesn't say %q", file, want)
			}
		}
	}
}
