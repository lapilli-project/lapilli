package ledger

import (
	"context"
	"reflect"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
)

// The rules with an alert that carries one of the values of a label an
// incident has: only by the names given, each once, in order, and with a
// limit, saying there were more.
func TestRulesWithLabels(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	f := func(rule, svc, inst string, h int) firing.Firing {
		return firing.Firing{Rule: rule, Labels: map[string]string{"service": svc, "instance": inst}, Start: t0.Add(time.Duration(h) * time.Hour), End: t0.Add(time.Duration(h)*time.Hour + time.Minute)}
	}
	putFirings(t, l, "cw", t0, t0.Add(24*time.Hour), []firing.Firing{f("DNSErrors", "dns", "a", 1), f("DNSErrors", "dns", "b", 2), f("Lookup", "dns", "a", 3),
		f("Checkout", "checkout", "dns", 4), f("Other", "other", "x", 5)})
	got, more, err := l.RulesWithLabels(ctx, map[string][]string{"service": {"dns", "cache"}}, 10)
	if want := []string{"DNSErrors", "Lookup"}; err != nil || more || !reflect.DeepEqual(got, want) {
		t.Errorf("by service: %v %v %v, want %v", got, more, err, want)
	}
	// Only the label named: the instance called dns is no service's.
	if got, _, _ := l.RulesWithLabels(ctx, map[string][]string{"instance": {"dns"}}, 10); !reflect.DeepEqual(got, []string{"Checkout"}) {
		t.Errorf("by instance: %v", got)
	}
	got, more, err = l.RulesWithLabels(ctx, map[string][]string{"service": {"dns", "checkout"}}, 2)
	if want := []string{"Checkout", "DNSErrors"}; err != nil || !more || !reflect.DeepEqual(got, want) {
		t.Errorf("a limit: %v %v %v, want %v and more", got, more, err, want)
	}
	if got, more, err := l.RulesWithLabels(ctx, nil, 10); got != nil || more || err != nil {
		t.Errorf("no labels: %v %v %v", got, more, err)
	}
}
