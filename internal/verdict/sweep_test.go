package verdict

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

func day(n int, plus time.Duration) time.Time {
	return t0.Add(time.Duration(n)*24*time.Hour + plus)
}

// sweepIncidents are five incidents about checkout in the first days of a
// 21-day period, and one in its last 7.
func sweepIncidents() []incident.Incident {
	var incs []incident.Incident
	for i, d := range []int{1, 2, 3, 4, 5, 16} {
		incs = append(incs, incident.Incident{ID: "INC-" + string(rune('A'+i)), Start: day(d, time.Hour), End: day(d, 2*time.Hour),
			Labels: incident.Labels{"service": {"checkout"}}})
	}
	return incs
}

// sweptFirings are firings of checkout that start at each of the given days, a
// delay into the hour of the incident of that day, or elsewhere.
func sweptFirings(delay time.Duration, days ...int) []firing.Firing {
	var fs []firing.Firing
	for _, d := range days {
		fs = append(fs, firing.Firing{Rule: "Busy", Labels: map[string]string{"service": "checkout"}, Start: day(d, time.Hour+delay), End: day(d, time.Hour+delay+10*time.Minute)})
	}
	return fs
}

func sweepOf(runs []SweepRun, incs []incident.Incident, days int) *SweepReport {
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: 5 * time.Minute}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(time.Duration(days) * 24 * time.Hour)
	return Sweep(SweepInput{Rule: r, Bound: &b, Runs: runs, Incidents: incs, Options: o})
}

func rowOf(r *SweepReport, n float64, d time.Duration) SweepRow {
	for _, row := range r.Rows {
		if row.Number == n && row.For == d {
			return row
		}
	}
	return SweepRow{}
}

func TestSweepFrontAndHeldBack(t *testing.T) {
	f := 5 * time.Minute
	rep := sweepOf([]SweepRun{
		{0.8, f, sweptFirings(2*time.Minute, 1, 2, 3, 8, 9, 16, 17)},
		{0.9, f, sweptFirings(5*time.Minute, 1, 2, 8, 16)},
		{0.95, f, sweptFirings(9*time.Minute, 1, 17)},
		{0.7, f, sweptFirings(6*time.Minute, 1, 2, 8, 9, 10, 16)},
	}, sweepIncidents(), 21)
	if rep.CheckFrom != day(14, 0) || !rep.NumberSwept || rep.Op != ">" {
		t.Fatalf("%+v", rep)
	}
	now := rowOf(rep, 0.9, f)
	if !now.Now || now.Chosen != (SweepPart{Firings: 3, Black: 1, About: 5, Caught: 2, Delay: now.Chosen.Delay}) || *now.Chosen.Delay != 5*time.Minute {
		t.Errorf("the rule as it is: %+v", now.Chosen)
	}
	if now.Checked.Caught != 1 || now.Checked.Black != 0 || now.Checked.About != 1 || now.CheckedVsNow != "same" {
		t.Errorf("the rule as it is, checked: %+v %s", now.Checked, now.CheckedVsNow)
	}
	// Looser: catches one more, with a black stone more; on the front, and
	// on the last days one black stone more against the rule as it is.
	loose := rowOf(rep, 0.8, f)
	if loose.Chosen.Caught != 3 || loose.Chosen.Black != 2 || !loose.OnFront || loose.CheckedVsNow != "worse" {
		t.Errorf("0.8: %+v %+v %s", loose.Chosen, loose.OnFront, loose.CheckedVsNow)
	}
	// Stricter: no black stone, one catch fewer; on the front too, and it
	// catches nothing in the last days.
	strict := rowOf(rep, 0.95, f)
	if strict.Chosen.Caught != 1 || strict.Chosen.Black != 0 || !strict.OnFront || strict.Checked.Caught != 0 || strict.CheckedVsNow != "worse" {
		t.Errorf("0.95: %+v %+v %s", strict.Chosen, strict.Checked, strict.CheckedVsNow)
	}
	// As many catches, no sooner, and two black stones more than the rule as
	// it is: it beats nothing, and the rule as it is beats it.
	beaten := rowOf(rep, 0.7, f)
	if beaten.Chosen.Caught != 2 || beaten.Chosen.Black != 3 || beaten.OnFront {
		t.Errorf("0.7: %+v on the front: %v", beaten.Chosen, beaten.OnFront)
	}
}

func TestSweepHoldsOnTheLastDays(t *testing.T) {
	f := 5 * time.Minute
	rep := sweepOf([]SweepRun{
		{0.9, f, sweptFirings(5*time.Minute, 1, 8, 9)},
		{0.8, f, sweptFirings(2*time.Minute, 1, 8, 16)},
	}, sweepIncidents(), 21)
	// 0.8 catches the incident of the last days, which the rule as it is
	// doesn't, with no black stone there.
	if got := rowOf(rep, 0.8, f).CheckedVsNow; got != "holds" {
		t.Errorf("checked vs now: %s", got)
	}
}

func TestSweepShortPeriodHoldsNothingBack(t *testing.T) {
	f := 5 * time.Minute
	rep := sweepOf([]SweepRun{{0.9, f, sweptFirings(5*time.Minute, 1, 8)}}, sweepIncidents(), 13)
	if !rep.CheckFrom.IsZero() {
		t.Errorf("check from %v", rep.CheckFrom)
	}
	row := rep.Rows[0]
	if row.Checked != nil || row.CheckedVsNow != "" {
		t.Errorf("%+v", row)
	}
	b, _ := json.Marshal(rep)
	if strings.Contains(string(b), "checked") || strings.Contains(string(b), "check_from") {
		t.Errorf("json %s", b)
	}
	var text bytes.Buffer
	if err := SweepText(&text, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "--since 14d") {
		t.Errorf("text %s", text.String())
	}
}

func TestSweepFewIncidents(t *testing.T) {
	f := 5 * time.Minute
	rep := sweepOf([]SweepRun{{0.9, f, sweptFirings(5*time.Minute, 1)}}, sweepIncidents()[:3], 21)
	var text bytes.Buffer
	if err := SweepText(&text, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "too few to go by") {
		t.Errorf("text %s", text.String())
	}
	if !strings.HasSuffix(text.String(), "backtested with --compare.\n") {
		t.Errorf("the text ends: %q", text.String())
	}
}

func TestSweepBoundWhy(t *testing.T) {
	for _, c := range []struct {
		expr, why string
	}{
		{"x > 0.9", ""},
		{"a > 1 and b > 2", "more than one number"},
		{"x > 0", "its number is 0"},
		{"x", "no number"},
	} {
		_, why, ok := SweepBound(rules.Rule{Name: "R", Expr: c.expr})
		if ok != (c.why == "") || !strings.Contains(why, c.why) {
			t.Errorf("%s: %v %q", c.expr, ok, why)
		}
	}
	if _, why, ok := SweepBound(rules.Rule{Name: "R", Graph: &rules.Graph{}}); ok || !strings.Contains(why, "Grafana") {
		t.Errorf("grafana: %v %q", ok, why)
	}
}

func TestSweepTextAtMostTwelve(t *testing.T) {
	// Twenty rows on a front: each catches one incident more than the one
	// before, with one more black stone.
	var runs []SweepRun
	for i := range 20 {
		runs = append(runs, SweepRun{Number: 0.5 + float64(i)/100, For: time.Duration(i) * time.Minute})
	}
	rep := sweepOf(runs, sweepIncidents(), 21)
	for i := range rep.Rows {
		rep.Rows[i].OnFront = true
	}
	rep.Rows[19].Now, rep.Rows[0].Now = true, false
	if front := rep.Front(); len(front) != 12 || !front[11].Now {
		t.Errorf("%d rows, the last of them the rule as it is: %+v", len(front), front[len(front)-1])
	}
}

func TestSweepJSONShape(t *testing.T) {
	f := 5 * time.Minute
	rep := sweepOf([]SweepRun{{0.9, f, sweptFirings(5*time.Minute, 1, 16)}}, sweepIncidents(), 21)
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"rule", "from", "to", "check_from", "number_swept", "op", "rows"} {
		if _, ok := got[k]; !ok {
			t.Errorf("no %q in %s", k, b)
		}
	}
	row := got["rows"].([]any)[0].(map[string]any)
	for _, k := range []string{"number", "for_ns", "now", "on_front", "chosen", "checked", "checked_vs_now"} {
		if _, ok := row[k]; !ok {
			t.Errorf("no %q in a row: %s", k, b)
		}
	}
	chosen := row["chosen"].(map[string]any)
	for _, k := range []string{"firings", "black", "no_record", "about", "caught", "delay_ns"} {
		if _, ok := chosen[k]; !ok {
			t.Errorf("no %q in chosen: %s", k, b)
		}
	}
}
