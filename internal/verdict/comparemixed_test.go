package verdict

import (
	"bytes"
	"slices"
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

// A rule left out as worked out on different points takes its pages with
// it only where it told of none: alerts are grouped, so where it told of
// firings on either side, the comparison's pages aren't known (and a budget
// of pages isn't held or broken), said so, not counted with the rule's.
func TestCompareMixedRulePagesNotKnown(t *testing.T) {
	cfg := pagerConfig(t)
	report := func(onSteps string, fs ...Judged) *Report {
		r := nreport(fs...)
		if err := r.WorkOutNotifications(NotificationOptions{Config: cfg}); err != nil {
			t.Fatal(err)
		}
		// Every rule replayed is in a report, fired or not.
		if !slices.ContainsFunc(r.Rules, func(rr RuleResult) bool { return rr.Rule == "R" }) {
			r.Rules = append(r.Rules, RuleResult{Rule: "R", Replayed: true})
		}
		for i := range r.Rules {
			if r.Rules[i].Rule == "R" {
				r.Rules[i].OnSteps = onSteps
			}
		}
		return r
	}
	other := nfiring("S", 0, time.Hour, false)
	week := func(c *Comparison) *Comparison {
		c.From, c.To = nt0, nt0.Add(7*24*time.Hour)
		c.Summarize(false)
		return c
	}

	// R fired on points before, not on steps after: the pages hold R's.
	c := week(Compare(report("", nfiring("R", 0, 2*time.Hour, false), other), report(rules.OnStepsBound, other), []string{"R"}, 0))
	if s := c.Summary.Notifications; s == nil || s.Known || s.Stopped != pagesMixed {
		t.Fatalf("summary: %+v", s)
	}
	var b bytes.Buffer
	if err := CompareText(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Pages not known: a rule left out") || strings.Contains(b.String(), "the work-out stopped") {
		t.Errorf("text:\n%s", b.String())
	}
	b.Reset()
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "| Pages, worked out | not known | not known |") {
		t.Errorf("markdown:\n%s", b.String())
	}

	// R told of nothing on either side: the pages are S's, and known.
	c = week(Compare(report("", other), report(rules.OnStepsBound, other), []string{"R"}, 0))
	if s := c.Summary.Notifications; s == nil || !s.Known {
		t.Errorf("R told of nothing: %+v", s)
	}
}
