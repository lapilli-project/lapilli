package verdict

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// A rule whose two versions were worked out on different points (one on
// Grafana's, the other on the replay's steps, past a bound) isn't compared:
// said as a rule that couldn't be replayed is, and left out of what the
// comparison counts and gates on. Both on steps compare as usual.
func TestCompareLeavesOutARuleOnDifferentPoints(t *testing.T) {
	incs := []incident.Incident{{ID: "INC-1", Start: m(100), End: m(140)}}
	fired := func(n int) []firing.Firing {
		var fs []firing.Firing
		for i := range n {
			fs = append(fs, firing.Firing{Rule: "R", Start: m(101 + 1000*i), End: m(110 + 1000*i)})
		}
		return fs
	}
	judge := func(onSteps string, fs []firing.Firing) *Report {
		return Judge([]rules.Rule{{Name: "R", Expr: "x", OnSteps: onSteps}}, fs, incs, opts())
	}
	say := func(c *Comparison) (text, md string) {
		var a, b bytes.Buffer
		if err := CompareText(&a, c, time.UTC); err != nil {
			t.Fatal(err)
		}
		if err := CompareMarkdown(&b, c, time.UTC); err != nil {
			t.Fatal(err)
		}
		return a.String(), b.String()
	}

	// Before on points and catching the incident, after on steps and not.
	before, after := judge("", fired(1)), judge(rules.OnStepsBound, nil)
	c := Compare(before, after, []string{"R"}, 0)
	c.Summarize(true)
	text, md := say(c)
	for _, out := range []string{text, md} {
		if !strings.Contains(out, "different points") {
			t.Errorf("it says nothing of the two points:\n%s", out)
		}
	}
	if c.Lost() || len(c.Incidents) != 0 || c.Summary.Unreplayed != 1 {
		t.Errorf("lost %v, %d incidents changed, %d unreplayed: the rule is to be left out", c.Lost(), len(c.Incidents), c.Summary.Unreplayed)
	}
	if strings.Contains(text, "Firings 1 → 0") {
		t.Errorf("its counts are compared:\n%s", text)
	}
	if c.Before.Rules[0].Unsupported == "" || before.Rules[0].Unsupported != "" {
		t.Errorf("the reports given are changed, or the rule isn't left out of the comparison's")
	}
	// The other way round, and with the fates the gate reads.
	c = Compare(judge(rules.OnStepsBound, fired(5)), judge("", fired(1)), []string{"R"}, 0)
	if c.Lost() || len(c.Incidents) != 0 {
		t.Errorf("after on points: lost %v, %d incidents", c.Lost(), len(c.Incidents))
	}

	// Both on steps, or both on points: counted as usual.
	for _, side := range []string{rules.OnStepsBound, ""} {
		c = Compare(judge(side, fired(1)), judge(side, fired(3)), []string{"R"}, 0)
		c.Summarize(true)
		text, md = say(c)
		if strings.Contains(text, "different points") || strings.Contains(md, "different points") || c.Summary.Unreplayed != 0 {
			t.Errorf("on steps %q both ways: said as not compared:\n%s", side, text)
		}
		if !strings.Contains(text, "1 → 3") {
			t.Errorf("on steps %q both ways: not counted:\n%s", side, text)
		}
	}
}
