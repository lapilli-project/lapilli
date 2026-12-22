package verdict

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
)

// keptSweep is a sweep of a rule Busy, 0.9 for 5m, with a keep_firing_for of
// 10m, by its keeps alone (a change that moved only the keep, from none):
// the more it keeps, the fewer black stones it has, with the same catches.
func keptSweep(keepOnly, withKeeps bool) *SweepReport {
	f := 5 * time.Minute
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: f, KeepFiringFor: 10 * time.Minute}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	in := SweepInput{Rule: r, Bound: &b, Incidents: sweepIncidents(), Options: o}
	var before = time.Duration(0)
	if keepOnly {
		in.KeepOnly, in.Bound, in.BeforeKeep = true, nil, &before
	} else {
		in.Runs = []SweepRun{{0.9, nil, f, sweptFirings(2*time.Minute, 1, 2, 8, 16)}}
	}
	j := NewSweepJudge(in)
	for _, run := range in.Runs {
		j.AddRun(0, run.Firings)
	}
	if !withKeeps {
		return j.Report()
	}
	for _, k := range []struct {
		keep time.Duration
		fs   []firing.Firing
	}{
		{0, sweptFirings(2*time.Minute, 1, 2, 3, 8, 9, 16, 17)},
		{10 * time.Minute, sweptFirings(2*time.Minute, 1, 2, 3, 9, 16, 17)},
		{30 * time.Minute, sweptFirings(2*time.Minute, 1, 2, 3, 16)},
	} {
		j.AddKeep(k.keep, k.fs)
	}
	return j.Report()
}

func TestSweepKeepRows(t *testing.T) {
	rep := keptSweep(false, true)
	if len(rep.Keeps) != 3 || rep.Keeps[0].Keep != 0 || rep.Keeps[1].Keep != 10*time.Minute || rep.Keeps[2].Keep != 30*time.Minute {
		t.Fatalf("%+v", rep.Keeps)
	}
	if rep.Keeps[0].Now || !rep.Keeps[1].Now || rep.Keeps[2].Now || rep.Keeps[1].OnFront {
		t.Errorf("now %v %v %v, on the front %v", rep.Keeps[0].Now, rep.Keeps[1].Now, rep.Keeps[2].Now, rep.Keeps[1].OnFront)
	}
	if rep.Keeps[0].Chosen.Firings <= rep.Keeps[2].Chosen.Firings || rep.Keeps[0].Chosen.Caught != rep.Keeps[2].Chosen.Caught {
		t.Errorf("a longer keep: firings %d → %d, caught %d → %d", rep.Keeps[0].Chosen.Firings, rep.Keeps[2].Chosen.Firings, rep.Keeps[0].Chosen.Caught, rep.Keeps[2].Chosen.Caught)
	}
	if rep.Keeps[2].CheckedVsNow != "holds" || rep.Keeps[1].CheckedVsNow != "same" {
		t.Errorf("against now: %q, %q", rep.Keeps[1].CheckedVsNow, rep.Keeps[2].CheckedVsNow)
	}
	// What the grid says doesn't depend on the keeps.
	rep2 := keptSweep(false, false)
	if len(rep.Rows) != 1 || !reflect.DeepEqual(rep.Rows, rep2.Rows) || rep2.Keeps != nil {
		t.Errorf("rows %+v", rep.Rows)
	}
}

func TestSweepTextKeeps(t *testing.T) {
	var b bytes.Buffer
	if err := SweepText(&b, keptSweep(false, true), time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	i := strings.Index(out, "With each keep_firing_for, its number and \"for\" as they are:\n")
	if i < 0 {
		t.Fatalf("no keep table in\n%s", out)
	}
	table := out[i:]
	for _, w := range []string{"KEEP_FIRING_FOR  firings  black  no record  caught  delay  last 7: black  caught  vs now",
		"10m", "← the rule as it is", "holds"} {
		if !strings.Contains(table, w) {
			t.Errorf("no %q in\n%s", w, table)
		}
	}
	// The grid's table comes first and has no keep column.
	if !strings.Contains(out[:i], "number  for  firings") {
		t.Errorf("the grid:\n%s", out[:i])
	}
	// Why there is none.
	rep := keptSweep(false, true)
	rep.Keeps, rep.KeepWhyNot = nil, "its source has no keep_firing_for to set"
	b.Reset()
	if err := SweepText(&b, rep, time.UTC); err != nil || !strings.Contains(b.String(), "keep_firing_for not swept: its source has no keep_firing_for to set.\n") {
		t.Errorf("%v\n%s", err, b.String())
	}
}

func TestTuningKeepAlone(t *testing.T) {
	five, ten := 5*time.Minute, 10*time.Minute
	base := promRule("R", "load > 0.95", five)
	kept := base
	kept.KeepFiringFor = ten
	tuned, _ := Tunings([]rules.Rule{base}, []rules.Rule{kept})
	if len(tuned) != 1 || !tuned[0].Keep || tuned[0].BeforeKeep != 0 || tuned[0].Rule.KeepFiringFor != ten || tuned[0].Before.For != five {
		t.Fatalf("%+v", tuned)
	}
	// From a keep to another, and back to none.
	tuned, _ = Tunings([]rules.Rule{kept}, []rules.Rule{base})
	if len(tuned) != 1 || tuned[0].BeforeKeep != ten || tuned[0].Rule.KeepFiringFor != 0 {
		t.Errorf("%+v", tuned)
	}
	// Not with its "for", its number or its expression, nor where its
	// source has none to set, nor with labels that differ too.
	moreFor := kept
	moreFor.For = ten
	moreNumber := promRule("R", "load > 0.9", five)
	moreNumber.KeepFiringFor = ten
	labelled := kept
	labelled.Labels = map[string]string{"team": "a"}
	loki := base
	loki.Logs = rules.LokiRuler
	lokiKept := loki
	lokiKept.KeepFiringFor = ten
	for name, c := range map[string]struct{ gone, came rules.Rule }{
		"keep and for":    {base, moreFor},
		"keep and number": {base, moreNumber},
		"keep and labels": {base, labelled},
		"loki":            {loki, lokiKept},
	} {
		if tuned, _ := Tunings([]rules.Rule{c.gone}, []rules.Rule{c.came}); len(tuned) != 0 {
			t.Errorf("%s: tuned %+v", name, tuned)
		}
	}
}

// A comparison of a change that moved a keep_firing_for alone says its keeps,
// the keep before the change marked, as a grid's rows are.
func TestCompareSweepsKeepMarkdownAndTally(t *testing.T) {
	rep := keptSweep(true, true)
	if len(rep.Rows) != 0 || len(rep.Keeps) != 3 || !rep.Keeps[0].Before || !rep.Keeps[1].Now {
		t.Fatalf("%d rows, keeps %+v", len(rep.Rows), rep.Keeps)
	}
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	c := &Comparison{From: t0, To: o.To, Rules: []RuleChange{{Rule: "Busy", Before: &RuleResult{Rule: "Busy"}, After: &RuleResult{Rule: "Busy"}}}, Incidents: []IncidentChange{},
		Before: &Report{From: t0, To: o.To}, After: &Report{From: t0, To: o.To}}
	c.Summarize(true)
	c.SetSweeps([]*SweepReport{rep}, 0, false)
	if *c.Summary.Sweeps != (SweepTally{Swept: 1, Better: 1}) {
		t.Errorf("tally %+v", c.Summary.Sweeps)
	}
	var md bytes.Buffer
	if err := CompareMarkdown(&md, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := md.String()
	for _, w := range []string{"#### Around the changed rules", "<summary>Around a changed rule (3 rows)</summary>\n\nAround `Busy`'s change\n\n",
		"| KEEP_FIRING_FOR | Firings | Black | No record | Caught | Delay | Last 7: black | Caught | Vs the change |  |",
		"| 0s |", "← before the change |", "← the change |", "better, holds |",
		"A row better than the change on the days chosen on that holds on the last 7: `keep_firing_for 30m`."} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in\n%s", w, out)
		}
	}
	var txt bytes.Buffer
	if err := CompareText(&txt, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"Around Busy's change", "KEEP_FIRING_FOR", "← before the change", "keep_firing_for 30m"} {
		if !strings.Contains(txt.String(), w) {
			t.Errorf("no %q in\n%s", w, txt.String())
		}
	}
}
