package ledger

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
)

// The ends of the alerts that started at a time, in one read: the latest of
// a rule's alerts that started then, none of another rule's or time, and the
// zero time for one still on. It runs on SQLite, and on Postgres where the
// tests do.
func TestFiringEnds(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	add := func(rule, n string, start time.Time, d time.Duration) firing.Firing {
		f := firing.Firing{Rule: rule, Start: start, Labels: map[string]string{"n": n}}
		if d > 0 {
			f.End = start.Add(d)
		}
		return f
	}
	record(t, l, at.Add(-time.Hour), at.Add(time.Hour), []firing.Firing{
		add("A", "1", at, 5*time.Minute), add("A", "2", at, 9*time.Minute),
		add("A", "3", at.Add(time.Minute), time.Minute),
		add("B", "1", at, 0),
	})
	got, err := l.FiringEnds(ctx, []RuleStart{{"A", at.Unix()}, {"B", at.Unix()}, {"C", at.Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[RuleStart{"A", at.Unix()}].Equal(at.Add(9*time.Minute)) {
		t.Errorf("ends: %v", got)
	}
	if end, ok := got[RuleStart{"B", at.Unix()}]; !ok || !end.IsZero() {
		t.Errorf("one still on: %v %v", end, ok)
	}
	if got, err := l.FiringEnds(ctx, nil); err != nil || len(got) != 0 {
		t.Errorf("none asked: %v %v", got, err)
	}
}
