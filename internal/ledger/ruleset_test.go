package ledger

import (
	"context"
	"fmt"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
)

// Picking firings by a set of rules gives none for no rules (a condition
// Postgres takes, not an integer), and works for thousands of rules, which
// go as one parameter. In SQLite or, with LAPILLI_TEST_POSTGRES, Postgres.
func TestFiringsOfARuleSet(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	s := t0.Add(2 * time.Hour)
	record(t, l, t0, t0.Add(24*time.Hour), []firing.Firing{
		{Rule: "A", Labels: map[string]string{"service": "x"}, Start: s, End: s.Add(time.Hour)},
		{Rule: "B", Labels: map[string]string{"service": "x"}, Start: s.Add(time.Hour), End: s.Add(2 * time.Hour)},
	})
	q := FiringQuery{From: t0, To: t0.Add(24 * time.Hour), OnlyRules: true}
	got, err := l.Firings(ctx, q)
	if err != nil || len(got) != 0 {
		t.Fatalf("no rules: %v %v", got, err)
	}
	if n, err := l.FiringStarts(ctx, q); err != nil || len(n) != 0 {
		t.Fatalf("no rules, starts: %v %v", n, err)
	}
	q.Rules = []string{"B"}
	if got, err = l.Firings(ctx, q); err != nil || len(got) != 1 || got[0].Rule != "B" {
		t.Fatalf("one rule: %v %v", got, err)
	}
	for i := 0; i < 70000; i++ {
		q.Rules = append(q.Rules, fmt.Sprintf("none-%d", i))
	}
	if got, err = l.Firings(ctx, q); err != nil || len(got) != 1 {
		t.Fatalf("70,000 rules: %d %v", len(got), err)
	}
}
