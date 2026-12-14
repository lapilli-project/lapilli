package verdict

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

func promRule(name, expr string, forOf time.Duration) rules.Rule {
	return rules.Rule{Name: name, Expr: expr, For: forOf}
}

// tuningNames are the names Tunings picks, and how many more there were.
func tuningNames(gone, came []rules.Rule) ([]string, int) {
	tuned, more := Tunings(gone, came)
	var names []string
	for _, t := range tuned {
		names = append(names, t.Rule.Name)
	}
	return names, more
}

// What each kind of rule tunes, one at a time.
func TestTuningKinds(t *testing.T) {
	five, ten := 5*time.Minute, 10*time.Minute
	for name, c := range map[string]struct {
		before, after rules.Rule
		want          *SweepPair
	}{
		"number only":                   {promRule("R", "load > 0.9", five), promRule("R", "load > 0.95", five), &SweepPair{Number: 0.9, For: five}},
		"for only":                      {promRule("R", "load > 0.9", five), promRule("R", "load > 0.9", ten), &SweepPair{Number: 0.9, For: five}},
		"both":                          {promRule("R", "load > 0.9", five), promRule("R", "load > 0.8", ten), &SweepPair{Number: 0.9, For: five}},
		"number written so":             {promRule("R", "load > 0.9", five), promRule("R", "load > 0.90", ten), &SweepPair{Number: 0.9, For: five}},
		"expression":                    {promRule("R", "load > 0.9", five), promRule("R", "errors > 0.9", five), nil},
		"another operator":              {promRule("R", "load > 0.9", five), promRule("R", "load >= 0.95", five), nil},
		"another expression and number": {promRule("R", "load > 0.9", five), promRule("R", "rate(load[5m]) > 0.95", ten), nil},
		"nothing":                       {promRule("R", "load > 0.9", five), promRule("R", "load > 0.9", five), nil},
		"zero number":                   {promRule("R", "load > 0", five), promRule("R", "load > 1", five), nil},
		"two numbers":                   {promRule("R", "load > 1 and up > 2", five), promRule("R", "load > 1 and up > 3", five), nil},
		"for with no number":            {promRule("R", "load", five), promRule("R", "load", ten), &SweepPair{For: five}},
	} {
		tuned, _ := Tunings([]rules.Rule{c.before}, []rules.Rule{c.after})
		switch {
		case c.want == nil && len(tuned) != 0:
			t.Errorf("%s: tuned, but its condition changed", name)
		case c.want != nil && (len(tuned) != 1 || tuned[0].Before != *c.want || tuned[0].Rule.Expr != c.after.Expr):
			t.Errorf("%s: %+v, want before %+v", name, tuned, *c.want)
		}
	}
	// Labels, a keep_firing_for, an added rule, a rule taken away, rules
	// whose names differ, a rule that can't be replayed: none.
	base := promRule("R", "load > 0.9", five)
	labelled := base
	labelled.Labels = map[string]string{"team": "shop"}
	kept := base
	kept.KeepFiringFor = ten
	broken := promRule("R", "load > 0.95", five)
	broken.Unsupported = "can't"
	for name, c := range map[string]struct{ gone, came []rules.Rule }{
		"labels":       {[]rules.Rule{base}, []rules.Rule{labelled}},
		"keep firing":  {[]rules.Rule{base}, []rules.Rule{kept}},
		"added":        {nil, []rules.Rule{promRule("R", "load > 0.95", ten)}},
		"taken away":   {[]rules.Rule{base}, nil},
		"renamed":      {[]rules.Rule{base}, []rules.Rule{promRule("Other", "load > 0.95", ten)}},
		"unsupported":  {[]rules.Rule{base}, []rules.Rule{broken}},
		"shared names": {[]rules.Rule{base, base}, []rules.Rule{promRule("R", "load > 0.95", ten)}},
	} {
		if tuned, _ := Tunings(c.gone, c.came); len(tuned) != 0 {
			t.Errorf("%s: tuned %+v", name, tuned)
		}
	}
	// A Grafana rule: its "for" alone.
	g := &rules.Graph{Cond: "C"}
	gb, ga := rules.Rule{Name: "G", Graph: g, For: five}, rules.Rule{Name: "G", Graph: g, For: ten}
	if tuned, _ := Tunings([]rules.Rule{gb}, []rules.Rule{ga}); len(tuned) != 1 || tuned[0].Before != (SweepPair{For: five}) {
		t.Errorf("a Grafana rule's for: %+v", tuned)
	}
	gn := rules.Rule{Name: "G", Graph: &rules.Graph{Cond: "D"}, For: ten}
	if tuned, _ := Tunings([]rules.Rule{gb}, []rules.Rule{gn}); len(tuned) != 0 {
		t.Errorf("another condition: %+v", tuned)
	}
	// A Grafana rule's number, alone or with its "for": the rule before is
	// the number and "for" it had.
	thr := func(n, forOf string) rules.Rule {
		return grafanaRule(t, "G", `{type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [`+n+`]}}]}`, forOf)
	}
	for name, c := range map[string]struct {
		gone, came rules.Rule
		before     SweepPair
	}{
		"number":      {thr("0.9", "5m"), thr("0.95", "5m"), SweepPair{Number: 0.9, For: five}},
		"both":        {thr("0.9", "5m"), thr("0.95", "10m"), SweepPair{Number: 0.9, For: five}},
		"for":         {thr("0.9", "5m"), thr("0.9", "10m"), SweepPair{Number: 0.9, For: five}},
		"math number": {grafanaRule(t, "G", `{type: math, expression: '$A > 5'}`, "5m"), grafanaRule(t, "G", `{type: math, expression: '$A > 6'}`, "5m"), SweepPair{Number: 5, For: five}},
	} {
		tuned, _ := Tunings([]rules.Rule{c.gone}, []rules.Rule{c.came})
		if len(tuned) != 1 || tuned[0].Before != c.before {
			t.Errorf("%s: %+v", name, tuned)
		}
	}
	two := func(a, b string) rules.Rule {
		return grafanaRule(t, "G", `{type: math, expression: '$A > `+a+` && $A < `+b+`'}`, "5m")
	}
	// One of a condition's two numbers, the other as it was: the numbers
	// before are both.
	moved, _ := Tunings([]rules.Rule{two("1", "9")}, []rules.Rule{two("2", "9")})
	if len(moved) != 1 || !slices.Equal(moved[0].BeforeNumbers, []float64{1, 9}) || moved[0].Before.For != five {
		t.Errorf("one of two numbers: %+v", moved)
	}
	// Not one that changes its operator or what it compares.
	for name, c := range map[string]struct{ gone, came rules.Rule }{
		"operator":          {thr("0.9", "5m"), grafanaRule(t, "G", `{type: threshold, expression: A, conditions: [{evaluator: {type: lt, params: [0.95]}}]}`, "5m")},
		"math to threshold": {thr("0.9", "5m"), grafanaRule(t, "G", `{type: math, expression: '$A > 0.95'}`, "5m")},
		"labels": {thr("0.9", "5m"), func() rules.Rule {
			r := thr("0.95", "5m")
			r.Labels = map[string]string{"severity": "page"}
			return r
		}()},
	} {
		if tuned, _ := Tunings([]rules.Rule{c.gone}, []rules.Rule{c.came}); len(tuned) != 0 {
			t.Errorf("%s: tuned %+v", name, tuned)
		}
	}
}

func TestTuningsMost(t *testing.T) {
	var gone, came []rules.Rule
	for _, n := range []string{"E", "B", "D", "A", "C"} {
		gone = append(gone, promRule(n, "load > 0.9", 5*time.Minute))
		came = append(came, promRule(n, "load > 0.9", 10*time.Minute))
	}
	if names, more := tuningNames(gone, came); !slices.Equal(names, []string{"A", "B", "C"}) || more != 2 {
		t.Errorf("%v and %d more", names, more)
	}
}

// The rule before is a row, marked, beside the change; it is on the front,
// and stays among the rows when the front is cut.
func TestSweepBeforeRow(t *testing.T) {
	f := 5 * time.Minute
	r := rules.Rule{Name: "Busy", Expr: "x > 0.9", For: f}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	runs := []SweepRun{
		{0.8, nil, f, sweptFirings(2*time.Minute, 1, 2, 3, 8, 9, 16, 17)},
		{0.9, nil, f, sweptFirings(5*time.Minute, 1, 2, 8, 16)},
		{0.95, nil, f, sweptFirings(9*time.Minute, 1, 17)},
	}
	rep := Sweep(SweepInput{Rule: r, Bound: &b, Runs: runs, Incidents: sweepIncidents(), Options: o, Before: &SweepPair{Number: 0.95, For: f}})
	was, now := rowOf(rep, 0.95, f), rowOf(rep, 0.9, f)
	if !was.Before || was.Now || !now.Now || now.Before || !was.OnFront {
		t.Errorf("before %+v, now %+v", was, now)
	}
	var marked int
	for _, row := range rep.Rows {
		if row.Before {
			marked++
		}
	}
	if marked != 1 {
		t.Errorf("%d rows are before the change", marked)
	}
	// Without Before, none is marked.
	rep = Sweep(SweepInput{Rule: r, Bound: &b, Runs: runs, Incidents: sweepIncidents(), Options: o})
	for _, row := range rep.Rows {
		if row.Before {
			t.Errorf("a row is before the change with none given: %+v", row)
		}
	}
	// A front of more than twelve rows keeps the rule as it is and the one
	// before.
	var front []SweepRow
	for i := range 20 {
		front = append(front, SweepRow{Number: float64(i), OnFront: true, Chosen: SweepPart{Caught: 20 - i}, Now: i == 17, Before: i == 19})
	}
	shown := (&SweepReport{Rows: front}).Front()
	if len(shown) != 12 || !slices.ContainsFunc(shown, func(r SweepRow) bool { return r.Now }) || !slices.ContainsFunc(shown, func(r SweepRow) bool { return r.Before }) {
		t.Errorf("%d rows, now and before kept: %+v", len(shown), shown)
	}
}

// sweptComparison is a comparison that sweeps one rule, HighErrorRate, around
// its change from 0.9 to 0.8: the rule before and 0.84 are rows.
func sweptComparison() *Comparison {
	f := 5 * time.Minute
	r := rules.Rule{Name: "HighErrorRate", Expr: "x > 0.8", For: f}
	b := r.Bounds()[0]
	o := opts()
	o.To = t0.Add(21 * 24 * time.Hour)
	rep := Sweep(SweepInput{Rule: r, Bound: &b, Incidents: sweepIncidents(), Options: o, Before: &SweepPair{Number: 0.9, For: f}, Runs: []SweepRun{
		{0.8, nil, f, sweptFirings(2*time.Minute, 1, 2, 3, 8, 9, 16, 17)},
		{0.84, nil, f, sweptFirings(3*time.Minute, 1, 2, 3, 4, 16)},
		{0.9, nil, f, sweptFirings(5*time.Minute, 1, 2, 8, 16)},
	}})
	c := &Comparison{From: t0, To: o.To, Rules: []RuleChange{{Rule: "HighErrorRate", Before: &RuleResult{Rule: "HighErrorRate"}, After: &RuleResult{Rule: "HighErrorRate"}}}, Incidents: []IncidentChange{},
		Before: &Report{From: t0, To: o.To}, After: &Report{From: t0, To: o.To}}
	c.Summarize(true)
	c.SetSweeps([]*SweepReport{rep}, 2, false)
	return c
}

func TestCompareSweepsText(t *testing.T) {
	c := sweptComparison()
	var b bytes.Buffer
	if err := CompareText(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	i := strings.Index(out, "Around HighErrorRate's change")
	if i < 0 {
		t.Fatalf("no sweep in\n%s", out)
	}
	for _, w := range []string{"vs the change", "← the change", "← before the change",
		"A row better than the change on the days chosen on that holds on the last 7: > 0.84 for 5m, > 0.9 for 5m (the rule before).",
		"1 rule swept around its change; it picks nothing", "2 more rules tune their numbers or \"for\"s and weren't swept."} {
		if !strings.Contains(out[i:], w) {
			t.Errorf("no %q in\n%s", w, out[i:])
		}
	}
	if c.Summary.Sweeps == nil || *c.Summary.Sweeps != (SweepTally{Swept: 1, Better: 1, More: 2}) || c.SweepsMore != 2 {
		t.Errorf("tally %+v", c.Summary.Sweeps)
	}
}

func TestCompareSweepsMarkdown(t *testing.T) {
	c := sweptComparison()
	room := roomCmp(nil, nil, false)
	c.RoomCounts = room.RoomCounts // the rooms come before the sweeps
	c.Rooms = room.Rooms
	var b bytes.Buffer
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, w := range []string{"#### Around the changed rules", "<summary>Around a changed rule (3 rows)</summary>\n\nAround `HighErrorRate`'s change\n\n| Number", "| Number | For | Firings | Black | No record | Caught | Delay | Last 7: black | Caught | Vs the change |  |",
		"← before the change, better, holds |", "`> 0.84 for 5m`, `> 0.9 for 5m` (the rule before)", "</details>"} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in\n%s", w, out)
		}
	}
	// Last: after the rooms.
	if r, s := strings.Index(out, RoomsTitle), strings.Index(out, "#### Around the changed rules"); r < 0 || s < r {
		t.Errorf("the rooms at %d, the sweeps at %d", r, s)
	}
	// Cut from the end like the rooms: a comment too large loses the sweeps first.
	var long bytes.Buffer
	c.Sweeps[0].Rule = strings.Repeat("A", 190)
	for range 3 {
		c.Sweeps = append(c.Sweeps, c.Sweeps[0])
	}
	if err := writeParts(&long, sweepsMarkdown(c), 700); err != nil || !strings.Contains(long.String(), "Cut short") {
		t.Errorf("%v\n%s", err, long.String())
	}
}

func TestCompareSweepsJSON(t *testing.T) {
	c := sweptComparison()
	var b bytes.Buffer
	if err := JSON(&b, c); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Sweeps []struct {
			Rule string `json:"rule"`
			Rows []struct {
				Before bool `json:"before"`
				Now    bool `json:"now"`
			} `json:"rows"`
			LeftOut int `json:"left_out"`
		} `json:"sweeps"`
		More    int  `json:"sweeps_more"`
		Cut     bool `json:"sweeps_cut"`
		Summary struct {
			Sweeps struct{ Swept, Better, More int }
		} `json:"summary"`
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || len(got.Sweeps) != 1 || got.More != 2 || got.Cut || got.Summary.Sweeps.Swept != 1 || got.Summary.Sweeps.Better != 1 {
		t.Fatalf("%v: %+v\n%s", err, got, b.String())
	}
	// Not asked: no field at all.
	plain := &Comparison{From: t0, To: t0.Add(time.Hour), Rules: []RuleChange{}, Incidents: []IncidentChange{}}
	b.Reset()
	if err := JSON(&b, plain); err != nil || strings.Contains(b.String(), "sweeps") {
		t.Errorf("sweeps in a comparison that wasn't asked: %v\n%s", err, b.String())
	}
	// A sweep cut, and one with nothing tuned.
	c.SetSweeps(nil, 0, true)
	b.Reset()
	JSON(&b, c)
	if !strings.Contains(b.String(), `"sweeps_cut": true`) && !strings.Contains(b.String(), `"sweeps_cut":true`) {
		t.Errorf("no sweeps_cut:\n%s", b.String())
	}
	c.SetSweeps(nil, 0, false)
	var text bytes.Buffer
	CompareText(&text, c, time.UTC)
	if !strings.Contains(text.String(), "No rule the change touches only moves its number") {
		t.Errorf("nothing to sweep, not said:\n%s", text.String())
	}
}

func TestCompareSweepsRedacted(t *testing.T) {
	c := sweptComparison()
	x := NewRedactor(nil)
	out := x.Comparison(c)
	var b bytes.Buffer
	if err := CompareText(&b, out, time.UTC); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "HighErrorRate") || !strings.Contains(b.String(), "Around ") {
		t.Errorf("a rule name in a redacted sweep:\n%s", b.String())
	}
	js, _ := json.Marshal(out.Sweeps)
	if strings.Contains(string(js), "HighErrorRate") || len(out.Sweeps) != 1 {
		t.Errorf("%s", js)
	}
	if c.Sweeps[0].Rule != "HighErrorRate" {
		t.Error("the comparison itself was redacted")
	}
}

// A rule's name in a summary would be HTML, where a code span isn't read: it
// is Markdown after a summary of Lapilli's own words.
func TestCompareSweepsNameIsNotHTML(t *testing.T) {
	for _, name := range []string{
		"x</summary><a href=\"https://example.invalid\">@octocat</a>",
		"x</summary></details>\n\nhi @octocat <a href=\"https://example.invalid\">re-run</a>",
	} {
		c := sweptComparison()
		c.Sweeps[0].Rule = name
		var b bytes.Buffer
		if err := CompareMarkdown(&b, c, time.UTC); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "<summary>") && (strings.Contains(line, "octocat") || strings.Contains(line, "example.invalid") || strings.Count(line, "</summary>") != 1) {
				t.Errorf("the name is in a summary: %q", line)
			}
		}
		// The name is in a code span, and the folds are as many as opened.
		// Apart from the line with the name in its code span.
		var rest []string
		for _, l := range strings.Split(out, "\n") {
			if !strings.HasPrefix(l, "Around `") {
				rest = append(rest, l)
			}
		}
		raw := strings.Join(rest, "\n")
		if strings.Count(raw, "<details>") != strings.Count(raw, "</details>") || strings.Count(raw, "<summary>") != strings.Count(raw, "</summary>") || strings.Contains(raw, "example.invalid") || strings.Contains(raw, "octocat") {
			t.Errorf("folds broken:\n%s", out)
		}
		if !strings.Contains(out, "Around `x") {
			t.Errorf("the name isn't a code span:\n%s", out)
		}
	}
}

// What else of a rule changes how it fires means a number moved with it
// isn't a tuning: the rule before would be replayed with the settings of the
// rule after, a rule that never was.
func TestTuningNeedsTheRestAlike(t *testing.T) {
	five := 5 * time.Minute
	for name, edit := range map[string]func(*rules.Rule){
		"keep_firing_for": func(r *rules.Rule) { r.KeepFiringFor = 30 * time.Minute },
		"interval":        func(r *rules.Rule) { r.Interval = 30 * time.Second },
		"query offset":    func(r *rules.Rule) { r.QueryOffset = time.Minute },
		"limit":           func(r *rules.Rule) { r.Limit = 10 },
		"placed":          func(r *rules.Rule) { r.Placed = time.Minute },
		"phase":           func(r *rules.Rule) { r.Phase = 7 * time.Second },
		"labels":          func(r *rules.Rule) { r.Labels = map[string]string{"severity": "page"} },
		"group labels":    func(r *rules.Rule) { r.GroupLabels = map[string]string{"team": "shop"} },
	} {
		b := promRule("R", "load > 0.9", five)
		a := promRule("R", "load > 0.95", five)
		edit(&a)
		if tuned, _ := Tunings([]rules.Rule{b}, []rules.Rule{a}); len(tuned) != 0 {
			t.Errorf("%s: number and %s changed, tuned", name, name)
		}
		// The same with only the "for": still not.
		a = promRule("R", "load > 0.9", 10*time.Minute)
		edit(&a)
		if tuned, _ := Tunings([]rules.Rule{b}, []rules.Rule{a}); len(tuned) != 0 {
			t.Errorf("%s: for and %s changed, tuned", name, name)
		}
	}
}

// The line under a table names rows; the table has them, marked, and says
// when one is the rule before.
func TestSweepTableHasTheRowsTheLineNames(t *testing.T) {
	d := time.Minute
	f := 5 * time.Minute
	r := &SweepReport{Rule: "R", NumberSwept: true, Op: ">", CheckFrom: t0, Rows: []SweepRow{
		{Number: 0.9, For: f, Now: true, Chosen: SweepPart{Caught: 3, About: 5, Black: 2, Delay: &d}, Checked: &SweepPart{}, CheckedVsNow: "same"},
		{Number: 0.85, For: f, Chosen: SweepPart{Caught: 4, About: 5, Black: 2, Delay: &d}, Checked: &SweepPart{}, CheckedVsNow: "holds"},
		{Number: 0.8, For: f, Chosen: SweepPart{Caught: 5, About: 5, Black: 2, Delay: &d}, Checked: &SweepPart{Black: 3}, CheckedVsNow: "worse"},
		{Number: 0.95, For: f, Before: true, Chosen: SweepPart{Caught: 2, About: 5, Black: 1, Delay: &d}, Checked: &SweepPart{}, CheckedVsNow: "same"},
	}}
	for i := range r.Rows {
		r.Rows[i].OnFront = r.Rows[i].Now || r.Rows[i].Before || !slices.ContainsFunc(r.Rows, func(o SweepRow) bool { return o.Chosen.beats(r.Rows[i].Chosen) })
	}
	c := &Comparison{Sweeps: []SweepReport{*r}, SweepCounts: &SweepTally{Swept: 1}}
	var b bytes.Buffer
	if err := sweepsText(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	line := ""
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "A row better") {
			line = l
		}
	}
	if !strings.Contains(line, "> 0.85 for 5m") {
		t.Fatalf("the line doesn't name 0.85:\n%s", out)
	}
	found := false
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "0.85") && strings.Contains(l, "← better, holds") {
			found = true
		}
	}
	if !found {
		t.Errorf("the table lacks 0.85 marked better:\n%s", out)
	}
}

// Redacted, a sweep's times are UTC as the rest of the report's are.
func TestCompareSweepsRedactedZone(t *testing.T) {
	c := sweptComparison()
	z := time.FixedZone("KST", 9*3600)
	c.Sweeps[0].From, c.Sweeps[0].To, c.Sweeps[0].CheckFrom = c.Sweeps[0].From.In(z), c.Sweeps[0].To.In(z), c.Sweeps[0].CheckFrom.In(z)
	out := NewRedactor(nil).Comparison(c)
	var b bytes.Buffer
	if err := JSON(&b, out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "+09:00") {
		t.Errorf("the time zone is kept:\n%s", b.String())
	}
}

// The heading of the sweeps goes with the first table that fits, not with
// one left out for length.
func TestWritePartsHeldHeading(t *testing.T) {
	parts := []mdPart{
		{head: "#### Heading\n\n", heading: true},
		{head: "<big>", rows: []string{strings.Repeat("a", 900)}, foot: "</big>", noun: "tables"},
		{head: "<small>", rows: []string{"b\n"}, foot: "</small>\n", noun: "tables"},
	}
	var b bytes.Buffer
	if err := writeParts(&b, parts, 700); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.HasPrefix(out, "#### Heading\n\n<small>") || strings.Contains(out, "<big>") {
		t.Errorf("heading not with the table that fits:\n%s", out)
	}
}

// A sweep's "before" row is of the rule before when it is the same graph:
// a rule that differs by an unloadEvaluator is another, not a tuning of
// its "for" alone.
func TestSweepNotATuningWhenUnloadDiffers(t *testing.T) {
	read := func(forDur, extra string) rules.Rule {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    folder: f
    interval: 1m
    rules:
      - uid: q1
        title: Quotient
        condition: C
        for: ` + forDur + `
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: errors, instant: true}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [5]}` + extra + `}]}
`))
		if err != nil || rs[0].Unsupported != "" {
			t.Fatalf("%+v %v", rs, err)
		}
		return rs[0]
	}
	before := read("5m", `, unloadEvaluator: {type: lt, params: [1]}`)
	after := read("10m", ``)
	if tuned, _ := Tunings([]rules.Rule{before}, []rules.Rule{after}); len(tuned) != 0 {
		t.Errorf("swept as a tuning of for alone: %+v", tuned[0].Before)
	}
	if tuned, _ := Tunings([]rules.Rule{read("5m", "")}, []rules.Rule{after}); len(tuned) != 1 {
		t.Errorf("a change of for alone is a tuning: %d", len(tuned))
	}
}
