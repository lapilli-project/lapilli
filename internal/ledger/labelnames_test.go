package ledger

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
)

// A goal that names no severities counts the ledger's default ones
// (--critical-severities), in its own list and among the four the goals
// may count; one that names its own keeps them.
func TestCriticalDefault(t *testing.T) {
	ctx := context.Background()
	named := Goal{Name: "a", Measure: "critical.firings", Critical: []string{"page"}, AtMost: "1"}
	nameless := Goal{Name: "b", Measure: "critical.firings", AtMost: "1"}
	for _, c := range []struct {
		g    Goal
		def  []string
		want []string
	}{
		{nameless, nil, []string{"critical"}},
		{nameless, []string{"P1", "P2"}, []string{"P1", "P2"}},
		{named, []string{"P1"}, []string{"page"}},
	} {
		if got := c.g.CriticalOf(c.def); !slices.Equal(got, c.want) {
			t.Errorf("%s, default %v: %v, want %v", c.g.Name, c.def, got, c.want)
		}
	}
	// Four named lists, one of them the default when it is P1: a goal
	// naming none is then the same list, else a fifth.
	gs := []Goal{nameless}
	for _, s := range []string{"P1", "x", "y", "z"} {
		gs = append(gs, Goal{Name: strings.ToLower(s), Measure: "critical.firings", Critical: []string{s}, AtMost: "1"})
	}
	if err := CheckGoals(gs, []string{"P1"}); err != nil {
		t.Errorf("default P1: %v", err)
	}
	if err := CheckGoals(gs, nil); err == nil || !strings.Contains(err.Error(), "lists of severities") {
		t.Errorf("default critical: %v", err)
	}
	for _, def := range [][]string{nil, {"P1"}} {
		l := open(t, time.UTC)
		l.SetCritical(def)
		var err error
		for _, g := range append(gs[1:], nameless) {
			err = l.PutGoal(ctx, g, "ana", true)
			if err != nil {
				break
			}
		}
		if refused := err != nil; refused != (def == nil) {
			t.Errorf("PutGoal, default %v: %v", def, err)
		}
		if def != nil {
			g, err := l.GoalByName(ctx, "b")
			if err != nil || len(g.Critical) != 0 {
				t.Errorf("kept as naming none: %v %v", g.Critical, err)
			}
		}
	}
}

// A recorded rule's severity is shown as --severity-labels read it from its
// alerts' shared labels; two told apart by severity stay two.
func TestRuleTableBySeverityLabels(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	f := func(rule string, labels map[string]string, h int) firing.Firing {
		return firing.Firing{Rule: rule, Labels: labels, Start: t0.Add(time.Duration(h) * time.Hour), End: t0.Add(time.Duration(h)*time.Hour + time.Minute)}
	}
	putFirings(t, l, "cw", t0, t0.Add(24*time.Hour), []firing.Firing{
		f("disk", map[string]string{"severity": "warning", "priority": "P1"}, 1),
		f("disk", map[string]string{"severity": "critical", "priority": "P1"}, 2),
		f("cpu", map[string]string{"priority": "P2"}, 3),
		f("mem", map[string]string{"severity": "page"}, 4),
		f("net", map[string]string{"priority": "P1", "instance": "a"}, 5),
		f("net", map[string]string{"priority": "P3", "instance": "b"}, 6),
	})
	severities := func(names []string) []string {
		table, err := l.RuleTableBy(ctx, names)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for r := range maps.Values(table) {
			out = append(out, r.Sent+"="+r.Severity)
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct{ names, want []string }{
		{nil, []string{"cpu=", "disk=critical", "disk=warning", "mem=page", "net="}},
		// net's alerts share no priority.
		{[]string{"priority"}, []string{"cpu=P2", "disk=P1", "disk=P1", "mem=page", "net="}},
		{[]string{"severity", "priority"}, []string{"cpu=P2", "disk=critical", "disk=warning", "mem=page", "net="}},
	} {
		if got := severities(c.names); !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.names, got, c.want)
		}
	}
	o := opts
	o.SeverityLabels = []string{"priority"}
	rep, err := l.Report(ctx, t0, t0.Add(24*time.Hour), o, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rep.Rules {
		got = append(got, r.Severity)
	}
	slices.Sort(got)
	if want := []string{"", "P1", "P1", "P2", "page"}; !slices.Equal(got, want) {
		t.Errorf("report: %q, want %q", got, want)
	}
}
