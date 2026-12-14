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
		{0.8, nil, f, sweptFirings(2*time.Minute, 1, 2, 3, 8, 9, 16, 17)},
		{0.9, nil, f, sweptFirings(5*time.Minute, 1, 2, 8, 16)},
		{0.95, nil, f, sweptFirings(9*time.Minute, 1, 17)},
		{0.7, nil, f, sweptFirings(6*time.Minute, 1, 2, 8, 9, 10, 16)},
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
		{0.9, nil, f, sweptFirings(5*time.Minute, 1, 8, 9)},
		{0.8, nil, f, sweptFirings(2*time.Minute, 1, 8, 16)},
	}, sweepIncidents(), 21)
	// 0.8 catches the incident of the last days, which the rule as it is
	// doesn't, with no black stone there.
	if got := rowOf(rep, 0.8, f).CheckedVsNow; got != "holds" {
		t.Errorf("checked vs now: %s", got)
	}
}

func TestSweepShortPeriodHoldsNothingBack(t *testing.T) {
	f := 5 * time.Minute
	rep := sweepOf([]SweepRun{{0.9, nil, f, sweptFirings(5*time.Minute, 1, 8)}}, sweepIncidents(), 13)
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
	rep := sweepOf([]SweepRun{{0.9, nil, f, sweptFirings(5*time.Minute, 1)}}, sweepIncidents()[:3], 21)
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
	// A Grafana rule's number is swept as a Prometheus rule's: the one a
	// threshold, a classic condition or a math expression compares.
	for _, c := range []struct{ cond, why string }{
		{`{type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [0.9]}}]}`, ""},
		{`{type: math, expression: '$A > 5'}`, ""},
		{`{type: classic_conditions, conditions: [{evaluator: {type: gt, params: [0.9]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}}]}`, ""},
		{`{type: threshold, expression: A, conditions: [{evaluator: {type: within_range, params: [1, 3]}}]}`, "more than one number"},
		{`{type: math, expression: '$A > 5 && $A < 9'}`, "more than one number"},
		{`{type: math, expression: '$A > 0'}`, "its number is 0"},
		{`{type: math, expression: '$A'}`, "no number"},
	} {
		r := grafanaRule(t, "R", c.cond, "5m")
		b, why, ok := SweepBound(r)
		if ok != (c.why == "") || !strings.Contains(why, c.why) || ok && b.Value == 0 {
			t.Errorf("%s: %v %q %+v", c.cond, ok, why, b)
		}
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
	rep := sweepOf([]SweepRun{{0.9, nil, f, sweptFirings(5*time.Minute, 1, 16)}}, sweepIncidents(), 21)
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

// withOthers are the incidents of sweepIncidents and ten of another service,
// in the days chosen on.
func withOthers(own int) []incident.Incident {
	incs := sweepIncidents()[:own]
	for i := range 10 {
		in := incident.Incident{ID: "PAY-" + string(rune('A'+i)), Start: day(6+i%7, 3*time.Hour), Labels: incident.Labels{"service": {"payments"}}}
		in.End = in.Start.Add(time.Hour)
		incs = append(incs, in)
	}
	return incs
}

// The incidents about the rule are those its series could be about, the same
// for every row: a rule whose service comes from its series is not about
// the incidents of every service, and a row that caught nothing is counted
// against as many as one that caught them all.
func TestSweepIncidentsAboutTheRuleAreTheSameForEveryRow(t *testing.T) {
	f := 5 * time.Minute
	for _, strict := range []bool{false, true} {
		r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: f}
		b := r.Bounds()[0]
		o := opts()
		o.To = t0.Add(21 * 24 * time.Hour)
		o.MatchStrict = strict
		rep := Sweep(SweepInput{Rule: r, Bound: &b, Incidents: withOthers(6), Options: o, Runs: []SweepRun{
			{0.8, nil, f, sweptFirings(2*time.Minute, 1, 2, 3, 4)},
			{0.9, nil, f, sweptFirings(5*time.Minute, 1)},
			{0.95, nil, f, nil},
		}})
		for _, row := range rep.Rows {
			// The five of checkout in the days chosen on, and the one in the
			// last 7; those of payments are about no alert of the rule.
			if row.Chosen.About != 5 || row.Checked.About != 1 {
				t.Errorf("strict %v, number %v: about %d, and %d on the last days, want 5 and 1", strict, row.Number, row.Chosen.About, row.Checked.About)
			}
		}
		if c := rowOf(rep, 0.8, f).Chosen.Caught; c != 4 {
			t.Errorf("strict %v: 0.8 caught %d, want 4", strict, c)
		}
	}
}

// Too few incidents about the rule to go by is said by those about it, not
// by every incident there is.
func TestSweepFewIncidentsAboutTheRuleAmongMany(t *testing.T) {
	f := 5 * time.Minute
	rep := sweepOf([]SweepRun{{0.9, nil, f, sweptFirings(5*time.Minute, 1)}}, withOthers(3), 21)
	if got := rep.Rows[0].Chosen.About; got != 3 {
		t.Fatalf("about %d, want 3", got)
	}
	var text bytes.Buffer
	if err := SweepText(&text, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "Only 3 incidents are about this rule") {
		t.Errorf("text %s", text.String())
	}
}

// With nothing fired in any pair there are no series to go by: the rule's own
// labels are.
func TestSweepIncidentsAboutARuleThatNeverFired(t *testing.T) {
	f := 5 * time.Minute
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: f, Labels: map[string]string{"service": "payments"}}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	rep := Sweep(SweepInput{Rule: r, Bound: &b, Incidents: withOthers(6), Options: o, Runs: []SweepRun{{0.9, nil, f, nil}}})
	if got := rep.Rows[0].Chosen.About; got != 10 {
		t.Errorf("about %d, want the 10 of payments", got)
	}
}

// A judge gives the same report whatever order its pairs come in, the rows in
// the order of the runs it was made with, and keeps no firings.
func TestSweepJudgeGivesRowsInTheOrderOfTheRuns(t *testing.T) {
	f := 5 * time.Minute
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: f}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	runs := []SweepRun{{Number: 0.8, For: f}, {Number: 0.9, For: f}, {Number: 0.95, For: f}}
	j := NewSweepJudge(SweepInput{Rule: r, Bound: &b, Runs: runs, Incidents: sweepIncidents(), Options: o})
	j.Add(0.95, f, sweptFirings(9*time.Minute, 1))
	j.Add(0.8, f, sweptFirings(2*time.Minute, 1, 2, 3))
	rep := j.Report()
	if len(rep.Rows) != 3 || rep.Rows[0].Number != 0.8 || rep.Rows[1].Number != 0.9 || rep.Rows[2].Number != 0.95 {
		t.Fatalf("rows %+v", rep.Rows)
	}
	if rep.Rows[0].Chosen.Caught != 3 || rep.Rows[1].Chosen.Firings != 0 || rep.Rows[2].Chosen.Caught != 1 {
		t.Errorf("rows %+v", rep.Rows)
	}
}

// A sweep with no pairs says so, and doesn't fail, whether its number is swept
// or not.
func TestSweepTextWithNoRows(t *testing.T) {
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9"}
	b := r.Bounds()[0]
	for _, bound := range []*rules.Bound{&b, nil} {
		rep := Sweep(SweepInput{Rule: r, Bound: bound, Incidents: sweepIncidents(), Options: opts()})
		var text bytes.Buffer
		if err := SweepText(&text, rep, time.UTC); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text.String(), "Nothing was tried") {
			t.Errorf("text %s", text.String())
		}
	}
}

// An incident whose tool linked it to an alert of the rule (alerts:) is
// about the rule, whatever label sets the swept pairs happened to fire on,
// and when nothing fired.
func TestSweepIncidentLinkedToTheRuleIsAboutIt(t *testing.T) {
	f := 5 * time.Minute
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: f}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	// The incidents of checkout, and one of payments its tool linked to a
	// Busy alert of payments.
	incs := append(sweepIncidents(), incident.Incident{ID: "PAY-LINKED", Start: day(7, 3*time.Hour), End: day(7, 4*time.Hour),
		Labels: incident.Labels{"service": {"payments"}},
		Alerts: []incident.Alert{{Rule: "Busy", Labels: map[string]string{"service": "payments"}}}})
	// Of the days the numbers are chosen on: five of checkout, and day 7.
	const chosenAbout = 5 + 1
	// The pairs fired on checkout alone.
	rep := Sweep(SweepInput{Rule: r, Bound: &b, Incidents: incs, Options: o, Runs: []SweepRun{
		{0.8, nil, f, sweptFirings(2*time.Minute, 1, 2)},
		{0.9, nil, f, sweptFirings(5*time.Minute, 1)},
	}})
	for _, row := range rep.Rows {
		if got := row.Chosen.About; got != chosenAbout {
			t.Errorf("row %v: about %d incidents, want the 5 of checkout and the one linked: %d", row.Number, got, chosenAbout)
		}
	}
	// Nothing fired in any pair: the rule's own labels, and the link, the
	// same incidents.
	none := Sweep(SweepInput{Rule: r, Bound: &b, Incidents: incs, Options: o, Runs: []SweepRun{{0.9, nil, f, nil}}})
	if got := none.Rows[0].Chosen.About; got != chosenAbout {
		t.Errorf("nothing fired: about %d incidents, want %d", got, chosenAbout)
	}
}

// grafanaRule is a Grafana rule whose condition is cond, over one query.
func grafanaRule(t *testing.T, title, cond, forOf string) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: u1
        title: ` + title + `
        condition: C
        for: ` + forOf + `
        noDataState: OK
        data:
          - {refId: A, datasourceUid: prom, model: {expr: load, instant: true}}
          - {refId: C, datasourceUid: __expr__, model: ` + cond + `}
`))
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	return rs[0]
}

// A cross says so, in the text and the JSON; a grid says nothing.
func TestSweepGridSaid(t *testing.T) {
	f := 5 * time.Minute
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: f}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	for _, cross := range []bool{true, false} {
		rep := Sweep(SweepInput{Rule: r, Bound: &b, Cross: cross, Incidents: withOthers(6), Options: o, Runs: []SweepRun{{0.9, nil, f, nil}, {0.8, nil, f, nil}, {0.9, nil, 10 * time.Minute, nil}}})
		var text, js bytes.Buffer
		if err := SweepText(&text, rep, time.UTC); err != nil {
			t.Fatal(err)
		}
		if err := JSON(&js, rep); err != nil {
			t.Fatal(err)
		}
		if said := strings.Contains(text.String(), "The grid is a cross, not every pair:") && strings.Contains(js.String(), `"grid": "cross"`); said != cross {
			t.Errorf("cross %v: said %v\n%s\n%s", cross, said, text.String(), js.String())
		}
		if !cross && (strings.Contains(js.String(), `"grid"`) || strings.Contains(text.String(), "cross")) {
			t.Errorf("a grid says cross:\n%s", js.String())
		}
	}
}
