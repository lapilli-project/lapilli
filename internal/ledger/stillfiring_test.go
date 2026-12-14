package ledger

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
)

// The alerts still on at the cursor that have been on long enough: the
// longest on first, one already on where the ledger begins said so, those
// ended or too young left out, a rule alone or every rule but some, and
// how many there are past a limit.
func TestStillFiring(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	to := t0.Add(4 * 24 * time.Hour)
	fs := []firing.Firing{
		{Rule: "BatchFailed", Labels: map[string]string{"job": "export"}, Start: t0},                       // on from where the ledger begins
		{Rule: "BatchFailed", Labels: map[string]string{"job": "import"}, Start: t0.Add(10 * time.Minute)}, // on since just after
		{Rule: "Lag", Labels: map[string]string{"pipeline": "a"}, Start: t0.Add(20 * time.Minute), End: t0.Add(40 * time.Minute)},
		{Rule: "Lag", Labels: map[string]string{"pipeline": "b"}, Start: t0.Add(3 * 24 * time.Hour)}, // on a day
		{Rule: "Watchdog", Labels: map[string]string{}, Start: t0},
	}
	f := Found{From: t0, To: to, Firings: fs, Run: Run{Kind: "hourly", Started: to, Finished: to, From: t0, To: to}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	at, err := l.Cursor(ctx)
	if err != nil || !at.Equal(to) {
		t.Fatalf("cursor %s, %v", at, err)
	}
	line := func(x StillOn) string {
		return fmt.Sprintf("%s %v %s %s %v", x.Rule, x.Labels, x.Start.Sub(t0), x.Age, x.AtStart)
	}
	for _, c := range []struct {
		name  string
		q     StillQuery
		want  []string
		total int
	}{
		{"on three days or more", StillQuery{At: at, Longer: 72 * time.Hour, Limit: 10}, []string{
			"BatchFailed map[job:export] 0s 96h0m0s true",
			"Watchdog map[] 0s 96h0m0s true",
			"BatchFailed map[job:import] 10m0s 95h50m0s false",
		}, 3},
		{"but a watchdog", StillQuery{At: at, Longer: 72 * time.Hour, Skip: []string{"Watchdog"}, Limit: 10}, []string{
			"BatchFailed map[job:export] 0s 96h0m0s true",
			"BatchFailed map[job:import] 10m0s 95h50m0s false",
		}, 2},
		{"any age, of one rule", StillQuery{Rule: "Lag", At: at, Limit: 10}, []string{
			"Lag map[pipeline:b] 72h0m0s 24h0m0s false",
		}, 1},
		{"a limit", StillQuery{At: at, Longer: 72 * time.Hour, Skip: []string{"Watchdog"}, Limit: 1}, []string{
			"BatchFailed map[job:export] 0s 96h0m0s true",
		}, 2},
		{"none asked", StillQuery{At: at, Longer: 72 * time.Hour}, nil, 0},
		{"no cursor", StillQuery{Longer: 72 * time.Hour, Limit: 10}, nil, 0},
	} {
		got, total, err := l.StillFiring(ctx, c.q)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, x := range got {
			lines = append(lines, line(x))
		}
		if !slices.Equal(lines, c.want) || total != c.total {
			t.Errorf("%s: %q of %d, want %q of %d", c.name, lines, total, c.want, c.total)
		}
	}
}
