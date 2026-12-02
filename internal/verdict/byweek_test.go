package verdict

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
)

// weekDay is the time n days after the test period's start.
func weekDay(n float64) time.Time { return t0.Add(time.Duration(n * float64(24*time.Hour))) }

// weekFiring is a firing of rule a number of days into the period: white, black
// or, with none of them, with no record.
func weekFiring(rule string, at float64, stone string) Judged {
	return Judged{Firing: firing.Firing{Rule: rule, Start: weekDay(at)}, White: stone == "white", NoRecord: stone == "none"}
}

// weeklyCmp is a comparison of a period of days days, from the firings each
// side has of the rules in changed, set up as lapilli verdict --compare
// --by-week does: summarized, then cut by week.
func weeklyCmp(days float64, changed []string, before, after []Judged, incs []IncidentChange) *Comparison {
	c := &Comparison{From: t0, To: weekDay(days), Rules: []RuleChange{}, Incidents: incs,
		Before: &Report{From: t0, To: weekDay(days), Firings: before}, After: &Report{From: t0, To: weekDay(days), Firings: after}}
	for _, name := range changed {
		c.Rules = append(c.Rules, RuleChange{Rule: name, Before: &RuleResult{Rule: name}, After: &RuleResult{Rule: name}})
	}
	c.Summarize(true)
	c.ByWeeks()
	return c
}

func weekFirings(rule string, at float64, stone string, n int) []Judged {
	var out []Judged
	for range n {
		out = append(out, weekFiring(rule, at, stone))
	}
	return out
}

func weekCatch(rule string) []Catch { return []Catch{{Rule: rule}} }

func TestByWeeksCutsFromTheEnd(t *testing.T) {
	// 17 days: a short part of 3 days, then two whole weeks.
	c := weeklyCmp(17, []string{"Flappy"}, nil, nil, nil)
	if len(c.ByWeek) != 3 {
		t.Fatalf("rows = %d, want 3", len(c.ByWeek))
	}
	s := c.ByWeek[0]
	if !s.Short || !s.From.Equal(t0) || !s.To.Equal(weekDay(3)) {
		t.Errorf("short row = %+v", s)
	}
	for i, w := range c.ByWeek[1:] {
		if w.Short || !w.From.Equal(weekDay(float64(3+7*i))) || !w.To.Equal(weekDay(float64(10+7*i))) {
			t.Errorf("week %d = %+v", i, w)
		}
	}
	if c.Summary.Weeks.Weeks != 2 {
		t.Errorf("whole weeks = %d, want 2: the short row isn't one", c.Summary.Weeks.Weeks)
	}
	// Whole weeks alone: no short row.
	c = weeklyCmp(14, []string{"Flappy"}, nil, nil, nil)
	if len(c.ByWeek) != 2 || c.ByWeek[0].Short {
		t.Errorf("rows of 14 days = %+v", c.ByWeek)
	}
}

func TestByWeeksCountsEachSide(t *testing.T) {
	var before, after []Judged
	// First whole week (days 3 to 10): before 2 white, 3 black, 1 no record.
	before = append(before, weekFirings("Flappy", 4, "white", 2)...)
	before = append(before, weekFirings("Flappy", 5, "black", 3)...)
	before = append(before, weekFiring("Flappy", 9.5, "none"))
	// After: 1 white, 1 black.
	after = append(after, weekFiring("Flappy", 4, "white"), weekFiring("Flappy", 6, "black"))
	// The period's last instant is in its last week; the start of a week is in it.
	after = append(after, weekFiring("Flappy", 10, "black"), weekFiring("Flappy", 17, "black"))
	// A rule alike on both sides isn't counted, nor is a firing outside the period.
	before = append(before, weekFiring("Alike", 5, "black"))
	after = append(after, weekFiring("Alike", 5, "black"), weekFiring("Flappy", -1, "black"), weekFiring("Flappy", 18, "black"))
	c := weeklyCmp(17, []string{"Flappy"}, before, after, nil)
	w1, w2 := c.ByWeek[1], c.ByWeek[2]
	if w1.Before != (WeekSide{Firings: 6, White: 2, Black: 3, NoRecord: 1}) {
		t.Errorf("week 1 before = %+v", w1.Before)
	}
	if w1.After != (WeekSide{Firings: 2, White: 1, Black: 1}) {
		t.Errorf("week 1 after = %+v", w1.After)
	}
	if w2.Before != (WeekSide{}) || w2.After != (WeekSide{Firings: 2, Black: 2}) {
		t.Errorf("week 2 = %+v → %+v", w2.Before, w2.After)
	}
	if c.ByWeek[0].Before.Firings != 0 || c.ByWeek[0].After.Firings != 0 {
		t.Errorf("short row = %+v", c.ByWeek[0])
	}
}

func TestByWeeksCountsRulesReadForARecordingRule(t *testing.T) {
	c := &Comparison{From: t0, To: weekDay(14), Rules: []RuleChange{
		{Rule: "Slow", Before: &RuleResult{}, After: &RuleResult{}, ByRecording: true, Recording: []string{"job:latency"}},
	}, Before: &Report{Firings: weekFirings("Slow", 1, "black", 4)}, After: &Report{Firings: weekFirings("Slow", 1, "black", 1)}}
	c.Summarize(true)
	c.ByWeeks()
	if got := c.ByWeek[0]; got.Before.Black != 4 || got.After.Black != 1 {
		t.Errorf("week = %+v: a rule alike in both, replayed for a recording rule, is counted", got)
	}
}

func TestByWeeksChangedOnlyCountsAsWithout(t *testing.T) {
	// With --changed-only the reports hold the changed rules' firings alone,
	// and the cut counts the same as the summary does.
	before, after := weekFirings("Flappy", 1, "black", 5), weekFirings("Flappy", 1, "black", 2)
	c := weeklyCmp(14, []string{"Flappy"}, before, after, nil)
	c.ChangedOnly = true
	c.Summarize(true)
	c.ByWeeks()
	if c.ByWeek[0].Before.Firings != c.Summary.FiringsBefore || c.ByWeek[0].After.Firings != c.Summary.FiringsAfter {
		t.Errorf("week = %+v, summary = %d → %d", c.ByWeek[0], c.Summary.FiringsBefore, c.Summary.FiringsAfter)
	}
}

func TestByWeeksTally(t *testing.T) {
	var before, after []Judged
	// Four whole weeks, week i from day 7i to 7i+7.
	// 0: fewer black (3 → 1); 1: as many (2 → 2); 2: more (1 → 3);
	// 3: too few (1 firing before, 1 after).
	before = append(before, weekFirings("Flappy", 1, "black", 3)...)
	before = append(before, weekFirings("Flappy", 8, "black", 2)...)
	before = append(before, weekFirings("Flappy", 15, "black", 1)...)
	before = append(before, weekFiring("Flappy", 22, "black"))
	after = append(after, weekFirings("Flappy", 1, "black", 1)...)
	after = append(after, weekFirings("Flappy", 8, "black", 2)...)
	after = append(after, weekFirings("Flappy", 15, "black", 3)...)
	after = append(after, weekFiring("Flappy", 22, "black"))
	c := weeklyCmp(28, []string{"Flappy"}, before, after, nil)
	got := c.Summary.Weeks
	if got.Weeks != 4 || got.FewerBlack != 1 || got.AsManyBlack != 1 || got.MoreBlack != 1 || got.TooFew != 1 {
		t.Errorf("tally = %+v", got)
	}
	var out bytes.Buffer
	if err := byWeekText(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Not the same each week: black stones after the change are fewer in 1 week, as many in 1 week and more in 1 week, of the 3 whole weeks counted.") || !strings.Contains(out.String(), "1 week has under 3 judged firings (white or black) of the rules that differ, too few to count.") {
		t.Errorf("text:\n%s", out.String())
	}
}

func TestByWeeksTheSameWayEachWeek(t *testing.T) {
	var before, after []Judged
	for _, d := range []float64{1, 8, 15} {
		before = append(before, weekFirings("Flappy", d, "black", 4)...)
		after = append(after, weekFirings("Flappy", d, "black", 1)...)
	}
	c := weeklyCmp(21, []string{"Flappy"}, before, after, nil)
	if got := c.Summary.Weeks; got.FewerBlack != 3 || got.AsManyBlack+got.MoreBlack+got.TooFew != 0 {
		t.Errorf("tally = %+v", got)
	}
	if s := c.weekTallyText(time.UTC); !strings.Contains(s, "The same way each week: black stones fewer after in each of the 3 weeks counted.") {
		t.Errorf("tally text = %q", s)
	}
	// One week going the other way is no longer the same way each week.
	after = append(after, weekFirings("Flappy", 8, "black", 5)...)
	c = weeklyCmp(21, []string{"Flappy"}, before, after, nil)
	if s := c.weekTallyText(time.UTC); strings.Contains(s, "The same way") {
		t.Errorf("tally text = %q", s)
	}
}

func TestByWeeksEveryWeekTooFew(t *testing.T) {
	c := weeklyCmp(14, []string{"Flappy"}, weekFiring1("Flappy", 1), nil, nil)
	if got := c.Summary.Weeks; got.TooFew != 2 || got.FewerBlack+got.AsManyBlack+got.MoreBlack != 0 {
		t.Errorf("tally = %+v", got)
	}
	if s := c.weekTallyText(time.UTC); !strings.Contains(s, "Every one of the 2 weeks has under 3 judged firings (white or black) of the rules that differ") {
		t.Errorf("tally text = %q", s)
	}
}

func weekFiring1(rule string, at float64) []Judged { return []Judged{weekFiring(rule, at, "black")} }

func TestByWeeksIncidentsLostAndGained(t *testing.T) {
	incs := []IncidentChange{
		{Incident: incident.Incident{ID: "INC-1", Start: weekDay(2)}, Before: weekCatch("A"), After: nil},             // lost, in the short row
		{Incident: incident.Incident{ID: "INC-2", Start: weekDay(12)}, Before: weekCatch("A"), After: []Catch{}},      // lost, week 2
		{Incident: incident.Incident{ID: "INC-3", Start: weekDay(13)}, Before: nil, After: weekCatch("B")},            // gained, week 2
		{Incident: incident.Incident{ID: "INC-4", Start: weekDay(18)}, Before: weekCatch("A"), After: weekCatch("B")}, // caught by another rule: neither
		{Incident: incident.Incident{ID: "INC-5", Start: weekDay(-5)}, Before: weekCatch("A"), After: nil},            // before the period: left out
	}
	c := weeklyCmp(17, []string{"Flappy"}, nil, nil, incs)
	if r := c.ByWeek[0]; r.IncidentsLost != 1 || r.IncidentsGained != 0 {
		t.Errorf("short row = %+v", r)
	}
	if r := c.ByWeek[1]; r.IncidentsLost != 0 || r.IncidentsGained != 0 {
		t.Errorf("week 1 = %+v", r)
	}
	if r := c.ByWeek[2]; r.IncidentsLost != 1 || r.IncidentsGained != 1 {
		t.Errorf("week 2 = %+v", r)
	}
	// The loss in the short row is in lost_in, though the row isn't counted.
	want := []time.Time{t0, weekDay(10)}
	got := c.Summary.Weeks.LostIn
	if len(got) != 2 || !got[0].Equal(want[0]) || !got[1].Equal(want[1]) {
		t.Errorf("lost_in = %v, want %v", got, want)
	}
}

func TestByWeeksUnderTwoWeeks(t *testing.T) {
	for _, tc := range []struct {
		days float64
		say  string
		rows int
	}{{14, "", 2}, {10, "The period is one week", 2}, {7, "The period is one week", 1}, {5, "The period is under a week", 1}} {
		c := weeklyCmp(tc.days, []string{"Flappy"}, weekFirings("Flappy", 1, "black", 4), nil, nil)
		var text, md bytes.Buffer
		if err := CompareText(&text, c, time.UTC); err != nil {
			t.Fatal(err)
		}
		if err := CompareMarkdown(&md, c, time.UTC); err != nil {
			t.Fatal(err)
		}
		if len(c.ByWeek) != tc.rows {
			t.Errorf("%v days: rows = %d, want %d", tc.days, len(c.ByWeek), tc.rows)
		}
		for name, out := range map[string]string{"text": text.String(), "markdown": md.String()} {
			if has := strings.Contains(out, tc.say); tc.say != "" && !has {
				t.Errorf("%v days, %s: no %q in\n%s", tc.days, name, tc.say, out)
			}
			if tc.say != "" && (strings.Contains(out, "WEEK  ") || strings.Contains(out, "| Week |") || strings.Contains(out, "<details><summary>Week by week")) {
				t.Errorf("%v days, %s: a table when there is nothing to set side by side:\n%s", tc.days, name, out)
			}
		}
	}
}

func TestByWeekText(t *testing.T) {
	before := append(weekFirings("Flappy", 1, "black", 3), weekFiring("Flappy", 2, "white"))
	after := weekFirings("Flappy", 1, "black", 1)
	c := weeklyCmp(17, []string{"Flappy"}, before, after, []IncidentChange{{Incident: incident.Incident{ID: "INC-1", Start: weekDay(12)}, Before: weekCatch("A")}})
	var out bytes.Buffer
	if err := CompareText(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{"\nWeek by week\n", "WEEK", "NO RECORD", "LOST", "GAINED", "(short)", "4 → 1", "An incident is lost in the week starting 2026-"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
	if strings.Index(s, "Week by week") < strings.Index(s, "Firings ") {
		t.Errorf("the section comes before the summary lines:\n%s", s)
	}
}

func TestByWeekMarkdown(t *testing.T) {
	before := weekFirings("Flappy", 8, "black", 3)
	after := weekFirings("Flappy", 8, "black", 1)
	c := weeklyCmp(14, []string{"Flappy"}, before, after, nil)
	var out bytes.Buffer
	if err := CompareMarkdown(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{"<details><summary>Week by week</summary>", "| Week | Fired |", "| 3 → 1 |", "</details>", `"weeks":{"weeks":2`} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
	if strings.Count(s, "<details>") != strings.Count(s, "</details>") {
		t.Errorf("a <details> isn't closed:\n%s", s)
	}
}

func TestByWeekNothingJudged(t *testing.T) {
	c := weeklyCmp(14, []string{"Flappy"}, weekFirings("Flappy", 1, "black", 4), weekFirings("Flappy", 1, "black", 1), nil)
	c.Summary.IncidentsGiven = false
	var out bytes.Buffer
	if err := CompareText(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if strings.Contains(s, "CAUGHT") || !strings.Contains(s, "firings fewer") && !strings.Contains(s, "firings after") {
		t.Errorf("nothing judged, yet:\n%s", s)
	}
}

func TestByWeekOffLeavesNoTrace(t *testing.T) {
	c := weeklyCmp(14, []string{"Flappy"}, weekFirings("Flappy", 1, "black", 4), nil, nil)
	c.ByWeek, c.Summary.Weeks = nil, nil
	line, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(line), "by_week") || strings.Contains(string(line), `"weeks"`) {
		t.Errorf("json: %s", line)
	}
	var out bytes.Buffer
	if err := CompareText(&out, c, time.UTC); err != nil || strings.Contains(out.String(), "Week by week") {
		t.Errorf("text: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := CompareMarkdown(&out, c, time.UTC); err != nil || strings.Contains(out.String(), "Week by week") {
		t.Errorf("markdown: %v\n%s", err, out.String())
	}
}

func TestByWeekJSONNames(t *testing.T) {
	c := weeklyCmp(14, []string{"Flappy"}, weekFirings("Flappy", 1, "black", 4), nil, nil)
	line, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"by_week":[{"from":`, `"short":false`, `"before":{"firings":4,"white":0,"black":4,"no_record":0}`, `"incidents_lost":0`, `"incidents_gained":0`,
		`"weeks":{"weeks":2,"fewer_black":`, `"as_many_black":`, `"more_black":`, `"too_few":`, `"lost_in":[]`} {
		if !strings.Contains(string(line), want) {
			t.Errorf("no %s in %s", want, line)
		}
	}
}

func TestRedactorKeepsTheWeeks(t *testing.T) {
	c := weeklyCmp(17, []string{"Flappy"}, weekFirings("Flappy", 8, "black", 3), weekFirings("Flappy", 8, "black", 1),
		[]IncidentChange{{Incident: incident.Incident{ID: "INC-1", Start: weekDay(2)}, Before: weekCatch("Flappy")}})
	red := NewRedactor(nil).Comparison(c)
	if len(red.ByWeek) != len(c.ByWeek) || red.ByWeek[1].Before.Black != 3 || red.ByWeek[1].After.Black != 1 || red.ByWeek[0].IncidentsLost != 1 {
		t.Errorf("by_week = %+v", red.ByWeek)
	}
	if red.Summary == nil || red.Summary.Weeks == nil || red.Summary.Weeks.Weeks != c.Summary.Weeks.Weeks || red.Summary.Weeks.FewerBlack != c.Summary.Weeks.FewerBlack {
		t.Errorf("summary weeks = %+v", red.Summary)
	}
	if len(red.Summary.Weeks.LostIn) != 1 || !red.Summary.Weeks.LostIn[0].Equal(t0) {
		t.Errorf("lost_in = %v", red.Summary.Weeks.LostIn)
	}
	// A copy: the comparison keeps its own.
	red.ByWeek[0].IncidentsLost = 9
	if c.ByWeek[0].IncidentsLost != 1 {
		t.Error("the redacted comparison shares its weeks with the original")
	}
	line, _ := json.Marshal(red)
	if strings.Contains(string(line), "Flappy") {
		t.Errorf("a name in %s", line)
	}
}

func TestByWeeksNothingJudgedCountsFirings(t *testing.T) {
	// No incidents: every firing is counted with no record, none is black,
	// and the weeks are compared by how many fired.
	var before, after []Judged
	for _, d := range []float64{1, 8, 15} {
		before = append(before, weekFirings("Flappy", d, "none", 10)...)
		after = append(after, weekFirings("Flappy", d, "none", 2)...)
	}
	c := weeklyCmp(21, []string{"Flappy"}, before, after, nil)
	c.Summary.IncidentsGiven = false
	c.ByWeeks()
	if got := c.Summary.Weeks; got.FewerBlack != 3 || got.AsManyBlack != 0 {
		t.Errorf("tally = %+v: 10 → 2 firings each week is fewer", got)
	}
	if s := c.weekTallyText(time.UTC); !strings.Contains(s, "firings fewer after in each of the 3 weeks") {
		t.Errorf("tally text = %q", s)
	}
}

func TestByWeeksJudgedWeekNeedsJudgedFirings(t *testing.T) {
	// Judged, a week whose firings are mostly with no record has too few
	// judged ones to say: 1 black before, none after, and 8 with no record.
	before := append(weekFirings("Flappy", 1, "none", 8), weekFiring("Flappy", 1, "black"))
	c := weeklyCmp(7, []string{"Flappy"}, before, nil, nil)
	if got := c.Summary.Weeks; got.TooFew != 1 || got.FewerBlack != 0 {
		t.Errorf("tally = %+v", got)
	}
}

func TestByWeeksLeavesOutRulesNotReplayed(t *testing.T) {
	before := weekFirings("Broken", 1, "black", 5)
	before = append(before, weekFirings("Flappy", 1, "black", 4)...)
	after := weekFirings("Flappy", 1, "black", 4)
	c := weeklyCmp(14, []string{"Flappy", "Broken"}, before, after, nil)
	// Broken's query fails after the change: it has no firings there.
	c.Rules[1].After = &RuleResult{Rule: "Broken", Unsupported: "query refused"}
	c.Summarize(true)
	c.ByWeeks()
	if got := c.ByWeek[0]; got.Before.Firings != 4 || got.After.Firings != 4 {
		t.Errorf("week = %+v: the rule not replayed is counted", got)
	}
	if got := c.Summary.Weeks; got.LeftOut != 1 || got.AsManyBlack != 1 {
		t.Errorf("tally = %+v", got)
	}
	var text, md bytes.Buffer
	if err := byWeekText(&text, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := writeParts(&md, []mdPart{byWeekMarkdown(c, time.UTC)}, MarkdownLimit); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"text": text.String(), "markdown": md.String()} {
		if !strings.Contains(out, "1 rule that differs couldn't be replayed") || strings.Contains(out, "1 rule that differ couldn't") {
			t.Errorf("%s says nothing of the rule left out:\n%s", name, out)
		}
	}
	// Nothing left out, nothing said.
	c = weeklyCmp(14, []string{"Flappy"}, before, after, nil)
	if c.weekLeftOut() != "" {
		t.Errorf("said %q with nothing left out", c.weekLeftOut())
	}
}

func TestByWeeksIncidentsAsFailMissedDecidesThem(t *testing.T) {
	lost := func(id string, day float64) IncidentChange {
		return IncidentChange{Incident: incident.Incident{ID: id, Start: weekDay(day)}, Before: weekCatch("A"), After: []Catch{}}
	}
	// Caught after only by the service graph: lost unless the run counts it.
	graph := IncidentChange{Incident: incident.Incident{ID: "INC-G", Start: weekDay(1)}, Before: weekCatch("A"), After: []Catch{{Rule: "B", Dependency: []string{"svc"}}}}
	incs := []IncidentChange{lost("INC-1", 1), lost("INC-2", 2), graph}
	c := weeklyCmp(7, []string{"Flappy"}, nil, nil, incs)
	if got := c.ByWeek[0].IncidentsLost; got != 3 {
		t.Errorf("lost = %d, want 3: a catch by the service graph alone isn't one", got)
	}
	// With the service graph counted, INC-G is caught.
	c.Before.Settings = &Settings{Depends: &DependsSettings{CountCatches: true}}
	c.ByWeeks()
	if got := c.ByWeek[0].IncidentsLost; got != 2 {
		t.Errorf("lost with the graph counted = %d, want 2", got)
	}
	// With --fail-missed run, a rule left alone caught INC-2: not lost.
	c.Before.Settings = nil
	c.Missed = []IncidentChange{incs[0], graph}
	c.ByWeeks()
	if got := c.ByWeek[0].IncidentsLost; got != 2 {
		t.Errorf("lost with Missed = %d, want 2 (INC-1 and INC-G)", got)
	}
	// A rule after the change that couldn't be replayed: not known, not lost.
	c.Missed = nil
	c.After.Rules = []RuleResult{{Rule: "B", Unsupported: "refused"}}
	c.ByWeeks()
	if got := c.ByWeek[0].IncidentsLost; got != 0 {
		t.Errorf("lost with a rule not replayed = %d, want 0", got)
	}
	// And one before it: an incident caught after isn't gained.
	c.After.Rules = nil
	c.Before.Rules = []RuleResult{{Rule: "A", Unsupported: "refused"}}
	c.Incidents = []IncidentChange{{Incident: incident.Incident{ID: "INC-N", Start: weekDay(3)}, Before: nil, After: weekCatch("B")}}
	c.ByWeeks()
	if got := c.ByWeek[0].IncidentsGained; got != 0 {
		t.Errorf("gained with a rule not replayed before = %d, want 0", got)
	}
}

func TestByWeekMarkdownIsAfterTheSummary(t *testing.T) {
	c := weeklyCmp(14, []string{"Flappy"}, weekFirings("Flappy", 1, "black", 3), weekFirings("Flappy", 1, "black", 1), nil)
	var out bytes.Buffer
	if err := CompareMarkdown(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	w, r := strings.Index(s, "Week by week"), strings.Index(s, "1 changed rules")
	if w < 0 || r < 0 || w > r || w < strings.Index(s, "Rules compared") {
		t.Errorf("weeks at %d, rules at %d:\n%s", w, r, s)
	}
}

func TestByWeekUnderTwoWeeksHasItsHeading(t *testing.T) {
	c := weeklyCmp(7, []string{"Flappy"}, weekFirings("Flappy", 1, "black", 3), nil, nil)
	var text, md bytes.Buffer
	if err := CompareText(&text, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := CompareMarkdown(&md, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "Week by week\nThe period is one week") || !strings.Contains(md.String(), "#### Week by week\n\nThe period is one week") {
		t.Errorf("no heading:\ntext: %s\nmarkdown: %s", text.String(), md.String())
	}
}

func TestWeekNamesCarryTheTimeWhenABoundaryIsntMidnight(t *testing.T) {
	// A period ending mid-day: the boundaries are at noon.
	c := &Comparison{From: t0.Add(12 * time.Hour), To: weekDay(14).Add(12 * time.Hour), Before: &Report{}, After: &Report{}}
	c.Summarize(true)
	c.ByWeeks()
	var out bytes.Buffer
	if err := byWeekText(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), " 12:00 → ") {
		t.Errorf("no time in\n%s", out.String())
	}
	// Midnights: dates alone.
	c = weeklyCmp(14, []string{"Flappy"}, nil, nil, nil)
	out.Reset()
	if err := byWeekText(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "00:00") {
		t.Errorf("a time when every boundary is midnight:\n%s", out.String())
	}
}

// Judged, a week of firings with no record is too few by the judged ones,
// and the sentence says so, though the table shows how many fired.
func TestByWeeksTooFewSaysJudgedFiringsWhenJudged(t *testing.T) {
	var before, after []Judged
	for _, d := range []float64{1, 8} {
		before = append(before, weekFirings("Flappy", d, "none", 20)...)
		after = append(after, weekFirings("Flappy", d, "none", 20)...)
	}
	c := weeklyCmp(14, []string{"Flappy"}, before, after, nil)
	var out bytes.Buffer
	if err := byWeekText(&out, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "20 → 20") || !strings.Contains(s, "has under 3 judged firings (white or black) of the rules that differ") || strings.Contains(s, "has under 3 firings") {
		t.Errorf("the tally doesn't say what it counted:\n%s", s)
	}
}
