package verdict

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// One incident's view holds its catches, what fired after it, its near
// misses and nothing of any other incident's.
func TestViewIncident(t *testing.T) {
	incs := []incident.Incident{
		{ID: "INC-1", Title: "Checkout errors", Start: m(100), End: m(140), Labels: incident.Labels{"service": {"checkout"}}},
		{ID: "INC-2", Title: "Search slow", Start: m(2000), End: m(2020)},
		{ID: "INC-3", Start: m(3000), End: m(3010)},
	}
	known := []rules.Rule{{Name: "CheckoutErrors", Expr: "x"}, {Name: "SearchLate", Expr: "y"}}
	rep := Judge(known, []firing.Firing{
		{Rule: "CheckoutErrors", Start: m(102), End: m(130)},
	}, incs, opts())
	rep.MarkNotKnown()
	// Fired once INC-2 was over, its condition having held in it.
	rep.Incidents[1].FiredAfter = []Catch{{Rule: "SearchLate", Delay: 30 * time.Minute}}
	rep.NearMisses = []NearMiss{{Incident: "INC-3", Start: incs[2].Start, Rule: "SearchLate"}, {Incident: "INC-2", Start: incs[1].Start, Rule: "CheckoutErrors"}}

	v, ok := ViewIncident(rep, "INC-1", incs[0].Start)
	if !ok || len(v.CaughtBy) != 1 || v.CaughtBy[0].Rule != "CheckoutErrors" || v.CaughtBy[0].Delay != 2*time.Minute {
		t.Fatalf("INC-1: %+v", v)
	}
	if v.NearMisses == nil || len(v.NearMisses) != 0 || v.FiredAfter == nil || v.NotKnown {
		t.Errorf("INC-1 holds what it shouldn't: %+v", v)
	}
	v, _ = ViewIncident(rep, "INC-2", incs[1].Start)
	if len(v.CaughtBy) != 0 || len(v.FiredAfter) != 1 || v.FiredAfter[0].Rule != "SearchLate" {
		t.Errorf("INC-2: %+v", v)
	}
	// Only the near misses of this incident.
	if len(v.NearMisses) != 1 || v.NearMisses[0].Rule != "CheckoutErrors" {
		t.Errorf("INC-2 near misses: %+v", v.NearMisses)
	}
	if _, ok := ViewIncident(rep, "INC-9", m(1)); ok {
		t.Error("an incident the report doesn't have was found")
	}

	// A rule that couldn't be replayed: nothing caught it, and that isn't known.
	rep = Judge([]rules.Rule{{Name: "Broken", Unsupported: "classic_conditions expressions"}}, nil, incs, opts())
	rep.MarkNotKnown()
	if v, _ = ViewIncident(rep, "INC-3", incs[2].Start); !v.NotKnown {
		t.Errorf("INC-3 is known: %+v", v)
	}
}

// The text names the incident, its labels and each catch; no stones.
func TestIncidentViewText(t *testing.T) {
	incs := []incident.Incident{
		{ID: "INC-1", Title: "Checkout errors", Start: m(100), End: m(160), Labels: incident.Labels{"service": {"checkout", "api"}}},
		{ID: "INC-2", Start: m(2000)},
	}
	rep := Judge([]rules.Rule{{Name: "CheckoutErrors", Expr: "x"}, {Name: "Early", Expr: "z"}}, []firing.Firing{
		{Rule: "CheckoutErrors", Labels: map[string]string{"service": "checkout"}, Start: m(102), End: m(130)},
		{Rule: "Early", Labels: map[string]string{"service": "checkout"}, Start: m(95), End: m(130)},
	}, incs, opts())
	rep.NearMisses = []NearMiss{{Incident: "INC-2", Start: incs[1].Start, Rule: "Slow", From: -time.Minute, Held: 3 * time.Minute, For: 5 * time.Minute, NewFor: 3 * time.Minute, Delay: 3 * time.Minute}}

	var b bytes.Buffer
	v, _ := ViewIncident(rep, "INC-1", incs[0].Start)
	if err := v.Text(&b, time.UTC); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{
		"Incident INC-1 Checkout errors\n",
		"  from 2026-10-26 01:40 to 2026-10-26 02:40 (1h)\n",
		"  labels service=api,checkout\n",
		"caught by\n  Early -5m\n  CheckoutErrors +2m\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "NOTHING") || strings.Contains(got, "●") {
		t.Errorf("stones in\n%s", got)
	}

	// Nothing caught it, no end written down, and a near miss.
	b.Reset()
	v, _ = ViewIncident(rep, "INC-2", incs[1].Start)
	if err := v.Text(&b, time.UTC); err != nil {
		t.Fatal(err)
	}
	got = b.String()
	for _, want := range []string{"no end written down", "✗ nothing fired", "Rules that nearly caught it", "Slow  3m from -1m"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "NOTHING") {
		t.Errorf("stones in\n%s", got)
	}
}

// The change an incident goes through, and how much sooner or later the
// first catch comes.
func TestViewIncidentChange(t *testing.T) {
	incs := []incident.Incident{
		{ID: "SOON", Start: m(100), End: m(160)},
		{ID: "LATE", Start: m(300), End: m(360)},
		{ID: "SAME", Start: m(500), End: m(560)},
		{ID: "LOST", Start: m(700), End: m(760)},
		{ID: "GAIN", Start: m(900), End: m(960)},
		{ID: "NONE", Start: m(1100), End: m(1160)},
	}
	rs := []rules.Rule{{Name: "Pager", Expr: "x"}}
	before := Judge(rs, []firing.Firing{
		{Rule: "Pager", Start: m(105), End: m(110)},
		{Rule: "Pager", Start: m(302), End: m(310)},
		{Rule: "Pager", Start: m(503), End: m(510)},
		{Rule: "Pager", Start: m(703), End: m(710)},
	}, incs, opts())
	after := Judge(rs, []firing.Firing{
		{Rule: "Pager", Start: m(102), End: m(110)},
		{Rule: "Pager", Start: m(308), End: m(312)},
		{Rule: "Pager", Start: m(503), End: m(510)},
		{Rule: "Pager", Start: m(903), End: m(910)},
	}, incs, opts())
	c := Compare(before, after, []string{"Pager"}, 0)

	for _, tc := range []struct {
		id, change string
		sooner     time.Duration
		line       string
	}{
		{"SOON", ChangeCaughtBoth, 3 * time.Minute, "Caught both ways: the first catch comes 3m sooner after the change."},
		{"LATE", ChangeCaughtBoth, -6 * time.Minute, "Caught both ways: the first catch comes 6m later after the change."},
		{"SAME", ChangeCaughtBoth, 0, "Caught both ways: the first catch comes as soon."},
		{"LOST", ChangeLost, 0, "Lost: Pager caught it before the change, and no rule catches it after."},
		{"GAIN", ChangeGained, 0, "Gained: Pager catches it after the change, and no rule did before."},
		{"NONE", ChangeMissedBoth, 0, "Missed both ways."},
	} {
		v, ok := ViewIncidentChange(c, tc.id, incs[slices.IndexFunc(incs, func(x incident.Incident) bool { return x.ID == tc.id })].Start)
		if !ok || v.Change != tc.change || v.Line() != tc.line {
			t.Errorf("%s: %+v, %q", tc.id, v, v.Line())
			continue
		}
		if (v.SoonerNS != nil) != (tc.change == ChangeCaughtBoth) || v.SoonerNS != nil && *v.SoonerNS != tc.sooner {
			t.Errorf("%s: sooner %v", tc.id, v.SoonerNS)
		}
	}
	if _, ok := ViewIncidentChange(c, "NOPE", m(1)); ok {
		t.Error("an incident the comparison doesn't have was found")
	}

	var b bytes.Buffer
	v, _ := ViewIncidentChange(c, "LOST", m(700))
	if err := v.Text(&b, time.UTC); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Incident LOST\n", "before\n  caught by\n    Pager +3m\n", "after\n  ✗ nothing fired\n", "Lost: Pager caught it"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
}

// The JSON is the incident, the period and the lists, none of them null.
func TestIncidentViewJSON(t *testing.T) {
	incs := []incident.Incident{{ID: "INC-1", Start: m(100), End: m(160)}}
	rep := Judge([]rules.Rule{{Name: "Pager", Expr: "x"}}, nil, incs, opts())
	v, _ := ViewIncident(rep, "INC-1", incs[0].Start)
	var b bytes.Buffer
	if err := JSON(&b, v); err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"incident", "from", "to", "caught_by", "fired_after", "near_misses", "not_known"} {
		if _, ok := got[k]; !ok {
			t.Errorf("no %s in\n%s", k, b.String())
		}
	}
	if string(got["caught_by"]) != "[]" || string(got["near_misses"]) != "[]" {
		t.Errorf("null lists in\n%s", b.String())
	}
	c := Compare(rep, rep, nil, 1)
	cv, _ := ViewIncidentChange(c, "INC-1", incs[0].Start)
	b.Reset()
	if err := JSON(&b, cv); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"before": {`, `"after": {`, `"change": "missed_both"`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %s in\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "sooner_ns") || strings.Contains(b.String(), "near_misses") {
		t.Errorf("more than a change has in\n%s", b.String())
	}
}

// A side that couldn't be replayed says so in the change: it isn't lost,
// gained or missed, as it isn't known whether a rule there catches it.
func TestViewIncidentChangeNotKnown(t *testing.T) {
	incs := []incident.Incident{{ID: "INC-1", Start: m(100), End: m(160)}}
	works := []rules.Rule{{Name: "Pager", Expr: "x"}}
	broken := []rules.Rule{{Name: "Pager", Expr: "x"}, {Name: "Broken", Unsupported: "classic_conditions expressions"}}
	caught := []firing.Firing{{Rule: "Pager", Start: m(103), End: m(110)}}
	judge := func(rs []rules.Rule, fs []firing.Firing) *Report {
		rep := Judge(rs, fs, incs, opts())
		rep.MarkNotKnown()
		return rep
	}
	for _, tc := range []struct {
		name          string
		before, after *Report
		change, line  string
	}{
		{"after can't be replayed", judge(works, caught), judge(broken, nil), ChangeNotKnown,
			"Not known: a rule couldn't be replayed after the change, so whether it is caught there isn't known."},
		{"before can't be replayed", judge(broken, nil), judge(works, caught), ChangeNotKnown,
			"Not known: a rule couldn't be replayed before the change, so whether it is caught there isn't known."},
		{"neither side catches it, one can't be replayed", judge(works, nil), judge(broken, nil), ChangeNotKnown,
			"Not known: a rule couldn't be replayed after the change, so whether it is caught there isn't known."},
		{"both can't be replayed", judge(broken, nil), judge(broken, nil), ChangeNotKnown,
			"Not known: a rule couldn't be replayed before the change, nor after it, so whether it is caught there isn't known."},
		// A catch is a catch, whatever else couldn't be replayed.
		{"caught both ways, another rule broken", judge(broken, caught), judge(broken, caught), ChangeCaughtBoth,
			"Caught both ways: the first catch comes as soon."},
		{"lost, all known", judge(works, caught), judge(works, nil), ChangeLost,
			"Lost: Pager caught it before the change, and no rule catches it after."},
	} {
		v, ok := ViewIncidentChange(Compare(tc.before, tc.after, []string{"Pager"}, 0), "INC-1", m(100))
		if !ok || v.Change != tc.change || v.Line() != tc.line {
			t.Errorf("%s: %+v, %q", tc.name, v, v.Line())
		}
	}
}

// Over the hours of one incident, no catch is called noisy and no near
// miss carries stones; the report's own are left as they were.
func TestIncidentViewNoNoisyNoStones(t *testing.T) {
	incs := []incident.Incident{{ID: "INC-1", Start: m(100), End: m(160)}}
	rep := Judge([]rules.Rule{{Name: "Pager", Expr: "x"}}, []firing.Firing{{Rule: "Pager", Start: m(103), End: m(110)}}, incs, opts())
	rep.Incidents[0].CaughtBy[0].Noisy = true
	rep.Incidents[0].FiredAfter = []Catch{{Rule: "Late", Noisy: true}}
	rep.NearMisses = []NearMiss{{Incident: "INC-1", Start: incs[0].Start, Rule: "Slow", For: time.Minute, After: &RuleResult{Rule: "Slow"}}}

	v, _ := ViewIncident(rep, "INC-1", m(100))
	var b bytes.Buffer
	if err := JSON(&b, v); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), `"noisy": true`) || strings.Contains(b.String(), `"before"`) || strings.Contains(b.String(), `"after"`) {
		t.Errorf("noisy or stones in\n%s", b.String())
	}
	b.Reset()
	if err := v.Text(&b, time.UTC); err != nil || strings.Contains(b.String(), "noisy") {
		t.Errorf("noisy in\n%s", b.String())
	}
	if !rep.Incidents[0].CaughtBy[0].Noisy || rep.NearMisses[0].After == nil {
		t.Error("the report was changed")
	}
	rep2 := Compare(rep, rep, nil, 1)
	cv, _ := ViewIncidentChange(rep2, "INC-1", m(100))
	if cv.Before.CaughtBy[0].Noisy || cv.After.FiredAfter[0].Noisy {
		t.Errorf("noisy in the change: %+v", cv)
	}
}

// Nothing caught it but something fired after: nothing in time, as the
// report says; with nothing at all, nothing fired.
func TestIncidentViewNothingInTime(t *testing.T) {
	incs := []incident.Incident{{ID: "INC-1", Start: m(100), End: m(160)}}
	rep := Judge([]rules.Rule{{Name: "Late", Expr: "x"}}, nil, incs, opts())
	var b bytes.Buffer
	v, _ := ViewIncident(rep, "INC-1", m(100))
	_ = v.Text(&b, time.UTC)
	if !strings.Contains(b.String(), "✗ nothing fired\n") || strings.Contains(b.String(), "nothing in time") {
		t.Errorf("nothing fired at all:\n%s", b.String())
	}
	rep.Incidents[0].FiredAfter = []Catch{{Rule: "Late", Delay: 90 * time.Minute}}
	b.Reset()
	v, _ = ViewIncident(rep, "INC-1", m(100))
	_ = v.Text(&b, time.UTC)
	if !strings.Contains(b.String(), "✗ nothing in time\nfired once it was over") || strings.Contains(b.String(), "nothing fired") {
		t.Errorf("fired after:\n%s", b.String())
	}
}

// The incident is found by its id and start: a window found in an impact
// signal with the same id isn't it.
func TestIncidentOfByStart(t *testing.T) {
	rep := &Report{Incidents: []IncidentResult{
		{Incident: incident.Incident{ID: "impact-1", Start: m(50), Candidate: true}},
		{Incident: incident.Incident{ID: "impact-1", Start: m(100)}, CaughtBy: []Catch{{Rule: "Pager"}}},
	}}
	in, ok := rep.IncidentOf("impact-1", m(100))
	if !ok || in.Candidate || len(in.CaughtBy) != 1 {
		t.Errorf("found %+v", in)
	}
	if _, ok := rep.IncidentOf("impact-1", m(50)); ok {
		t.Error("a candidate window was found")
	}
	if _, ok := rep.IncidentOf("impact-1", m(101)); ok {
		t.Error("another start was found")
	}
}

// A near miss is of the incident with its id and start: a written incident
// and an --impact window may be numbered alike in the same hours.
func TestViewIncidentNearMissesByIDAndStart(t *testing.T) {
	written := incident.Incident{ID: "impact-1", Start: t0.Add(time.Hour)}
	window := incident.Incident{ID: "impact-1", Start: t0.Add(5 * time.Hour), Candidate: true}
	r := &Report{From: t0, To: t0.Add(24 * time.Hour), Incidents: []IncidentResult{{Incident: written}, {Incident: window}},
		NearMisses: []NearMiss{
			{Incident: "impact-1", Start: window.Start, Rule: "OfTheWindow"},
			{Incident: "impact-1", Start: written.Start, Rule: "OfTheWritten"},
		}}
	v, ok := ViewIncident(r, "impact-1", written.Start)
	if !ok {
		t.Fatal("no view")
	}
	if len(v.NearMisses) != 1 || v.NearMisses[0].Rule != "OfTheWritten" {
		t.Errorf("the written incident's view shows %+v", v.NearMisses)
	}
}

// The view of the change and --fail-missed (HoldMissed) agree on an
// incident: lost when the gate counts it missed, not known when it counts
// it not known, in the view and in the weekly cut.
func TestViewIncidentChangeFollowsTheMissedGate(t *testing.T) {
	in := incident.Incident{ID: "INC-1", Start: t0.Add(time.Hour), End: t0.Add(2 * time.Hour)}
	for _, c := range []struct {
		name       string
		afterRules []RuleResult
		afterCatch []Catch
		change     string
		missed     int
		notKnown   int
	}{
		{"a paused rule after", []RuleResult{{Rule: "A"}, {Rule: "P", Unsupported: rules.Paused}}, nil, ChangeNotKnown, 0, 1},
		{"a rule unread after", []RuleResult{{Rule: "A"}, {Rule: "X", Unsupported: rules.HistoryUnread + "503"}}, nil, ChangeNotKnown, 0, 1},
		{"only the service graph after", []RuleResult{{Rule: "A"}}, []Catch{{Rule: "B", Dependency: []string{"svc"}}}, ChangeLost, 1, 0},
		{"nothing after", []RuleResult{{Rule: "A"}}, nil, ChangeLost, 1, 0},
	} {
		before := &Report{From: t0, To: t0.Add(24 * time.Hour), Rules: []RuleResult{{Rule: "A"}},
			Incidents: []IncidentResult{{Incident: in, CaughtBy: []Catch{{Rule: "A"}}}}}
		after := &Report{From: t0, To: t0.Add(24 * time.Hour), Rules: c.afterRules,
			Incidents: []IncidentResult{{Incident: in, CaughtBy: c.afterCatch}}}
		before.MarkNotKnown()
		after.MarkNotKnown()
		for _, held := range []bool{false, true} {
			cmp := Compare(before, after, []string{"A"}, 0)
			cmp.Summarize(true)
			if held {
				cmp.HoldMissed(nil)
			}
			v, ok := ViewIncidentChange(cmp, "INC-1", in.Start)
			if !ok {
				t.Fatal("no view")
			}
			if v.Change != c.change {
				t.Errorf("%s (gate run %v): the view says %q (%s), want %q", c.name, held, v.Change, v.Line(), c.change)
			}
			if held && (len(cmp.Missed) != c.missed || cmp.Summary.MissedNotKnown != c.notKnown) {
				t.Errorf("%s: the gate has Missed=%d, MissedNotKnown=%d, want %d, %d", c.name, len(cmp.Missed), cmp.Summary.MissedNotKnown, c.missed, c.notKnown)
			}
			cmp.ByWeeks()
			lost := 0
			for _, w := range cmp.ByWeek {
				lost += w.IncidentsLost
			}
			if want := c.missed; lost != want {
				t.Errorf("%s (gate run %v): the weekly cut has %d lost, want %d", c.name, held, lost, want)
			}
		}
	}
}
