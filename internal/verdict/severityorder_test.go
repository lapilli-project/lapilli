package verdict

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
)

// --severity-order: which rule covers another.
func TestCreditSeverityOrder(t *testing.T) {
	order := []string{"P1", "P2", "page", "ticket"}
	for _, c := range []struct {
		name        string
		loud, quiet string // of the rule first to it, and the other's
		order       []string
		spare       bool // the second, for the first
	}{
		{name: "not given", loud: "P1", quiet: "P2"},
		{name: "given", loud: "P1", quiet: "P2", order: order, spare: true},
		{name: "quieter covers nothing", loud: "P2", quiet: "P1", order: order},
		{name: "far apart", loud: "p1", quiet: "Ticket", order: order, spare: true},
		{name: "case", loud: "PAGE", quiet: "page", order: order, spare: true},
		{name: "unlisted below", loud: "P1", quiet: "P9", order: order},
		{name: "unlisted above", loud: "P9", quiet: "ticket", order: order},
		{name: "unlisted, the same", loud: "P9", quiet: "P9", order: order, spare: true},
		{name: "built-in replaced", loud: "critical", quiet: "warning", order: order},
		{name: "built-in as before", loud: "Critical", quiet: "warning", spare: true},
		{name: "an order of built-in names", loud: "info", quiet: "critical", order: []string{"info", "critical"}, spare: true},
	} {
		rs := []RuleResult{{Rule: "a", Severity: c.loud}, {Rule: "b", Severity: c.quiet}}
		var incs []IncidentResult
		for i := range SpareAfter {
			incs = append(incs, IncidentResult{Incident: incident.Incident{ID: fmt.Sprint(i)},
				CaughtBy: []Catch{{Rule: "a"}, {Rule: "b", Delay: time.Minute}}})
		}
		CreditCounting(rs, incs, nil, false, c.order)
		if rs[0].Spare || rs[1].Spare != c.spare {
			t.Errorf("%s: spare %v %v, want false %v", c.name, rs[0].Spare, rs[1].Spare, c.spare)
		}
		// At one moment the first by name covers the rest, when as loud, and
		// is covered by none of them.
		rs = []RuleResult{{Rule: "a", Severity: c.quiet}, {Rule: "b", Severity: c.loud}}
		for i := range incs {
			incs[i].CaughtBy = []Catch{{Rule: "a"}, {Rule: "b"}}
		}
		CreditCounting(rs, incs, nil, false, c.order)
		if covers := atLeast(c.quiet, c.loud, c.order); rs[0].Spare || rs[1].Spare != covers {
			t.Errorf("%s, at one moment: spare %v %v, want false %v", c.name, rs[0].Spare, rs[1].Spare, covers)
		}
	}
}

// Whatever the order, every spare rule could be taken away at once: on each
// incident one caught, a rule that isn't spare remains, as soon and as loud.
func TestCreditSeverityOrderNoCycles(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	names := []string{"P1", "p1", "P2", "page", "ticket", "critical", "warning", ""}
	spared := 0
	for range 5000 {
		var order []string
		for _, i := range r.Perm(5)[:r.Intn(6)] {
			order = append(order, []string{"P1", "P2", "page", "ticket", "warning"}[i])
		}
		var rs []RuleResult
		for i := range 2 + r.Intn(5) {
			rs = append(rs, RuleResult{Rule: fmt.Sprint("r", i), Severity: names[r.Intn(len(names))], Noisy: r.Intn(8) == 0})
		}
		var incs []IncidentResult
		for i := range 1 + r.Intn(5) {
			in := IncidentResult{Incident: incident.Incident{ID: fmt.Sprint(i)}}
			for _, x := range rs {
				if r.Intn(3) > 0 {
					in.CaughtBy = append(in.CaughtBy, Catch{Rule: x.Rule, Noisy: x.Noisy, Delay: time.Duration(r.Intn(3)) * time.Minute})
				}
			}
			incs = append(incs, in)
		}
		CreditCounting(rs, incs, nil, false, order)
		by := map[string]RuleResult{}
		for _, x := range rs {
			by[x.Rule] = x
		}
		for _, in := range incs {
			for _, c := range in.CaughtBy {
				if !by[c.Rule].Spare {
					continue
				}
				spared++
				if !slices.ContainsFunc(in.CaughtBy, func(o Catch) bool {
					k := by[o.Rule]
					return !k.Spare && !k.Noisy && o.Delay <= c.Delay && atLeast(k.Severity, by[c.Rule].Severity, order)
				}) {
					t.Fatalf("order %v: nothing left for %s: %+v %+v", order, c.Rule, rs, in.CaughtBy)
				}
			}
		}
	}
	if spared < 100 {
		t.Fatalf("only %d catches by spare rules: the test says little", spared)
	}
}
