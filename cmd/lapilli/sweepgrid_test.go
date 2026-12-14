package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var updateSweepGrafana = flag.Bool("update-sweep-grafana", false, "write testdata/sweepgrafana afresh")

// grafanaLoad is a Grafana rule over load, its condition B (a reduce of the
// query) as C says.
func grafanaLoad(cond, forOf string) string {
	return `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: checkout
    interval: 1m
    rules:
      - uid: busy
        title: CheckoutGrafanaBusy
        condition: C
        for: ` + forOf + `
        noDataState: OK
        execErrState: OK
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: load, instant: true, refId: A}}
          - refId: B
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: last, refId: B}
          - refId: C
            datasourceUid: __expr__
            model: ` + cond + `
`
}

func thresholdCond(typ, params, more string) string {
	return `{type: threshold, expression: B, conditions: [{evaluator: {type: ` + typ + `, params: [` + params + `]}` + more + `}], refId: C}`
}

func mathCond(expr string) string {
	return `{type: math, expression: "` + expr + `", refId: C}`
}

// sweepGrafanaRun is lapilli verdict over the history of loadHistory, its
// args after those every sweep here gives. It is to be called from a test
// that is alone.
func sweepGrafanaRun(t *testing.T) func(args ...string) (int, string, string) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return loadHistory{}, nil }
	now = func() time.Time { return t0 }
	// No progress line on stderr, however long a slow machine takes.
	progressAfter = 24 * time.Hour
	incidents := sweepIncidentsFile(t)
	return func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--incidents", incidents, "--step", "5m", "--since", "21d"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}
}

func sweepGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "sweepgrafana", name)
	if *updateSweepGrafana {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s: -update-sweep-grafana writes it again; got:\n%s\nwant:\n%s", name, got, want)
	}
}

// The reports of a Grafana rule's sweep: a cross, the grid, and a condition
// with two numbers and a part it holds.
func TestSweepGrafanaReports(t *testing.T) {
	lapilli := sweepGrafanaRun(t)
	one := write(t, "one.yaml", grafanaLoad(thresholdCond("gt", "0.9", ""), "5m"))
	two := write(t, "two.yaml", grafanaLoad(mathCond("$B > 0.9 && $B < 0.99 && $B > $B - 1"), "5m"))
	before := write(t, "before.yaml", grafanaLoad(mathCond("$B > 0.9 && $B < 0.99"), "5m"))
	after := write(t, "after.yaml", grafanaLoad(mathCond("$B > 0.8 && $B < 0.97"), "10m"))
	for _, c := range []struct {
		golden string
		args   []string
	}{
		{"cross.txt", []string{"--rules", one, "--sweep", "CheckoutGrafanaBusy"}},
		{"grid.txt", []string{"--rules", one, "--sweep", "CheckoutGrafanaBusy", "--sweep-grid"}},
		{"two.txt", []string{"--rules", two, "--sweep", "CheckoutGrafanaBusy"}},
		{"changed.txt", []string{"--compare", before, "--rules", after, "--sweep-changed"}},
		{"changed.md", []string{"--compare", before, "--rules", after, "--sweep-changed", "--markdown"}},
	} {
		code, out, errs := lapilli(c.args...)
		if code != 0 || errs != "" {
			t.Errorf("%s: exit %d\n%s\n%s", c.golden, code, out, errs)
			continue
		}
		sweepGolden(t, c.golden, out)
	}
}

// sweptJSON is what the tests below read of lapilli verdict --sweep --json.
type sweptJSON struct {
	Grid        string `json:"grid"`
	NumberSwept bool   `json:"number_swept"`
	WhyNot      string `json:"why_not"`
	Replays     int    `json:"replays"`
	GridReplays int    `json:"grid_replays"`
	Numbers     []struct {
		Of     string  `json:"of"`
		Op     string  `json:"op"`
		Value  float64 `json:"value"`
		Bound  int     `json:"bound"`
		WhyNot string  `json:"why_not"`
	} `json:"numbers"`
	NumbersMore int `json:"numbers_more"`
	HeldMore    int `json:"held_more"`
	Held        []struct {
		Of  string `json:"of"`
		Why string `json:"why"`
	} `json:"held"`
	Rows []struct {
		Number  float64   `json:"number"`
		Moves   int       `json:"moves"`
		Numbers []float64 `json:"numbers"` // no row has it
		ForNS   int64     `json:"for_ns"`
		Now     bool      `json:"now"`
		Chosen  struct {
			Firings int `json:"firings"`
		} `json:"chosen"`
	} `json:"rows"`
}

// The pairs of a Grafana rule's sweep, counted and bounded: the cross and
// the grid; each of several numbers moved alone; a range's end not past its
// other, a recovery threshold not crossed, and the first 4 numbers alone.
func TestSweepGrafanaPairs(t *testing.T) {
	lapilli := sweepGrafanaRun(t)
	sweep := func(cond string, args ...string) (sweptJSON, string) {
		t.Helper()
		rules := write(t, "rules.yaml", grafanaLoad(cond, "5m"))
		code, out, errs := lapilli(append([]string{"--rules", rules, "--sweep", "CheckoutGrafanaBusy", "--json"}, args...)...)
		if code != 0 || errs != "" {
			t.Fatalf("%s: exit %d\n%s\n%s", cond, code, out, errs)
		}
		var got sweptJSON
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		return got, out
	}
	for _, c := range []struct {
		name, cond string
	}{
		{"one number", thresholdCond("gt", "0.9", "")},
		{"a range", thresholdCond("within_range", "0.8, 0.9", "")},
		{"outside a range", thresholdCond("outside_range", "0.6, 0.9", "")},
		{"two in math", mathCond("$B > 0.9 || $B < 0.6")},
		{"classic", `{type: classic_conditions, conditions: [{evaluator: {type: gt, params: [0.9]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}}, {evaluator: {type: lt, params: [0.99]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}}], refId: C}`},
		{"a classic range written backwards", `{type: classic_conditions, conditions: [{evaluator: {type: within_range, params: [0.9, 0.8]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}}], refId: C}`},
	} {
		cross, out := sweep(c.cond)
		grid, _ := sweep(c.cond, "--sweep-grid")
		if cross.Grid != "cross" || grid.Grid != "" || cross.Replays != len(cross.Rows) || grid.Replays != len(grid.Rows) || cross.GridReplays != grid.Replays || grid.GridReplays != 0 || grid.Replays <= cross.Replays {
			t.Errorf("%s: grid %q/%q, replays %d of %d rows (grid said %d), grid replays %d of %d rows\n%s", c.name, cross.Grid, grid.Grid,
				cross.Replays, len(cross.Rows), cross.GridReplays, grid.Replays, len(grid.Rows), out)
		}
		// Every row of the cross is a row of the grid, and fires as it does.
		for _, r := range cross.Rows {
			found := false
			for _, g := range grid.Rows {
				if g.ForNS == r.ForNS && g.Number == r.Number && g.Moves == r.Moves {
					found = g.Chosen == r.Chosen
				}
			}
			if !found {
				t.Errorf("%s: a row of the cross isn't the grid's: %+v", c.name, r)
			}
		}
		for _, got := range []sweptJSON{cross, grid} {
			if len(got.Numbers) < 2 {
				continue
			}
			now := 0
			for _, r := range got.Rows {
				if r.Now {
					now++
				}
				if r.Numbers != nil || r.Moves < 0 || r.Moves > len(got.Numbers) || (r.Moves == 0) != (r.Number == 0) || r.Moves > 0 && r.Number == got.Numbers[r.Moves-1].Value {
					t.Errorf("%s: a row moves %d to %v: %+v", c.name, r.Moves, r.Number, r)
				}
			}
			if now != 1 {
				t.Errorf("%s: %d rows are the rule as it is", c.name, now)
			}
		}
	}

	// A range's two ends don't pass each other.
	for _, cond := range []string{thresholdCond("within_range", "0.8, 0.9", ""), `{type: classic_conditions, conditions: [{evaluator: {type: within_range, params: [0.9, 0.8]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}}], refId: C}`} {
		got, out := sweep(cond)
		if len(got.Held) == 0 || len(got.Numbers) != 2 {
			t.Fatalf("held: %s", out)
		}
		for _, r := range got.Rows {
			lo, hi := got.Numbers[0].Value, got.Numbers[1].Value
			switch r.Moves {
			case 1:
				lo = r.Number
			case 2:
				hi = r.Number
			}
			if (got.Numbers[0].Value < got.Numbers[1].Value) != (lo < hi) || lo == hi {
				t.Errorf("a range's ends passed each other: %+v %v", r, got.Numbers)
			}
		}
	}

	// A recovery threshold is held, and the number doesn't pass it.
	got, out := sweep(thresholdCond("gt", "0.9", ", unloadEvaluator: {type: lt, params: [0.85]}"))
	if len(got.Held) != 1 || got.Held[0].Of != "$B < 0.85" {
		t.Errorf("held: %s", out)
	}
	for _, r := range got.Rows {
		if r.Number != 0 && r.Number <= 0.85 {
			t.Errorf("a number past the recovery threshold: %+v", r)
		}
	}

	// The first four numbers are moved; a 0 isn't, and isn't counted.
	got, out = sweep(mathCond("$B > 0 || $B > 0.9 || $B > 0.91 || $B > 0.92 || $B > 0.93 || $B > 0.94"))
	var why []string
	for _, n := range got.Numbers {
		why = append(why, n.WhyNot)
	}
	want := []string{"its number is 0", "", "", "", "", "only 4 numbers of a condition are swept"}
	if !slices.Equal(why, want) {
		t.Errorf("why not: %q\n%s", why, out)
	}
	for _, r := range got.Rows {
		if r.Moves == 1 || r.Moves == 6 {
			t.Errorf("a number that isn't swept moved: %+v", r)
		}
	}
	if len(got.Rows) > 4*8+8 {
		t.Errorf("%d rows", len(got.Rows))
	}
	if got, _ = sweep(mathCond("$B > 0 || $B < 0")); got.NumberSwept || got.WhyNot != "none of its numbers can be moved alone" || got.Grid != "" || got.Replays != len(got.Rows) {
		t.Errorf("no number to move: %+v", got)
	}
}

// A condition of many comparisons is told in a few: the numbers moved and a
// few of the rest, a few of the parts held, and no row has them all.
func TestSweepGrafanaManyNumbers(t *testing.T) {
	lapilli := sweepGrafanaRun(t)
	var parts []string
	for i := range 20 {
		parts = append(parts, fmt.Sprintf("$B > 0.%d", 80+i))
	}
	for i := range 7 {
		parts = append(parts, fmt.Sprintf("$B > $B - %d", i+1))
	}
	rules := write(t, "rules.yaml", grafanaLoad(mathCond(strings.Join(parts, " || ")), "5m"))
	code, out, errs := lapilli("--rules", rules, "--sweep", "CheckoutGrafanaBusy", "--json")
	var got sweptJSON
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
		t.Fatalf("exit %d %v\n%s", code, err, errs)
	}
	if len(got.Numbers) != 8 || got.NumbersMore != 12 || len(got.Held) != 4 || got.HeldMore != 3 || strings.Count(out, `"of": "$B",`) != 8 {
		t.Errorf("%d numbers and %d more, %d held and %d more", len(got.Numbers), got.NumbersMore, len(got.Held), got.HeldMore)
	}
	for _, r := range got.Rows {
		if r.Numbers != nil || r.Moves > 4 {
			t.Fatalf("a row: %+v", r)
		}
	}
	_, text, _ := lapilli("--rules", rules, "--sweep", "CheckoutGrafanaBusy")
	for _, want := range []string{"Held: 3 more parts, not named.", "12 more numbers of the condition aren't swept, and not named."} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}

// --sweep-grid goes with a sweep; a Prometheus rule's is the whole grid
// already, and says nothing of replays.
func TestSweepGridFlag(t *testing.T) {
	lapilli := sweepGrafanaRun(t)
	rules := write(t, "rules.yaml", sweepRules)
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"--rules", rules, "--sweep-grid"}, "--sweep-grid tries every number with every \"for\" where a sweep would try a cross: it goes with --sweep or --sweep-changed"},
		{[]string{"--rules", rules, "--sweep-grid", "--incident", "INC-4"}, "--incident"},
		{[]string{"--rules", rules, "--sweep-grid=maybe"}, "--sweep-grid"},
	} {
		if code, out, errs := lapilli(c.args...); code == 0 || !strings.Contains(errs, c.says) {
			t.Errorf("%v: exit %d, want %q\n%s\n%s", c.args, code, c.says, out, errs)
		}
	}
	_, plain, _ := lapilli("--rules", rules, "--sweep", "CheckoutBusy")
	code, grid, errs := lapilli("--rules", rules, "--sweep", "CheckoutBusy", "--sweep-grid")
	if code != 0 || errs != "" || grid != plain || strings.Contains(grid, "replay") {
		t.Errorf("a Prometheus rule with --sweep-grid: exit %d %s\n%s\n%s", code, errs, plain, grid)
	}
}

// --compare --sweep-changed --sweep-grid sweeps a Grafana rule's grid, and
// --redact names a condition's numbers by their place.
func TestCompareSweepGridGrafana(t *testing.T) {
	lapilli := sweepGrafanaRun(t)
	before := write(t, "before.yaml", grafanaLoad(mathCond("$B > 0.9 && $B < 0.99"), "5m"))
	after := write(t, "after.yaml", grafanaLoad(mathCond("$B > 0.8 && $B < 0.99"), "5m"))
	code, out, errs := lapilli("--compare", before, "--rules", after, "--sweep-changed", "--sweep-grid")
	if code != 0 || errs != "" || !strings.Contains(out, "Each number is tried with each \"for\"") || strings.Contains(out, "is a cross") || !strings.Contains(out, "← before the change") {
		t.Errorf("exit %d\n%s\n%s", code, out, errs)
	}
	code, out, errs = lapilli("--compare", before, "--rules", after, "--sweep-changed", "--redact")
	if i := strings.Index(out, "Numbers tried"); code != 0 || i < 0 || !strings.Contains(out[i:], "number 1 > 0.8 as it is") || strings.Contains(out, "$B") {
		t.Errorf("redacted: exit %d\n%s\n%s", code, out, errs)
	}
	// A change of a number that is one of two and no sweep moves: nothing to
	// sweep around.
	zero := write(t, "zero.yaml", grafanaLoad(mathCond("$B > 0.8 && $B < 0"), "5m"))
	code, out, errs = lapilli("--compare", after, "--rules", zero, "--sweep-changed")
	if code != 0 || !strings.Contains(out, "nothing to sweep") {
		t.Errorf("a number to 0: exit %d\n%s\n%s", code, out, errs)
	}
}

// A New Relic condition's numbers aren't tried: --sweep refuses it with the
// grid as without, and --sweep-changed leaves it out either way.
func TestSweepGridNewRelic(t *testing.T) {
	alone(t)
	_, _, key := nrStand(t)
	incidents := write(t, "incidents.yaml", nrIncidents)
	before, after := nrPlan(t, 5), nrPlan(t, 20)
	for _, grid := range [][]string{nil, {"--sweep-grid"}} {
		var out, errs strings.Builder
		code := run(append(nrPeriod(key, "--rules", before, "--sweep", "checkout errors [severity=critical]", "--incidents", incidents), grid...), &out, &errs)
		if code == 0 || out.Len() != 0 || !strings.Contains(errs.String(), "a New Relic condition's numbers aren't tried yet") {
			t.Errorf("--sweep %v: exit %d\n%s\n%s", grid, code, out.String(), errs.String())
		}
		out.Reset()
		errs.Reset()
		code = run(append(nrPeriod(key, "--rules", after, "--compare", before, "--sweep-changed", "--incidents", incidents), grid...), &out, &errs)
		if code != 0 || strings.Contains(out.String(), "Numbers tried") || strings.Contains(out.String(), "Around ") || !strings.Contains(out.String(), "nothing to sweep") {
			t.Errorf("--sweep-changed %v: exit %d\n%s\n%s", grid, code, out.String(), errs.String())
		}
	}
}
