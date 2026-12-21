package ledger

import (
	"testing"
	"time"
)

// The last run that didn't fail is the latest of the rules' own, whatever
// was recorded after it: one that failed, one that waited, a digest.
func TestLastOK(t *testing.T) {
	l, ctx := open(t, time.UTC), t.Context()
	if at, err := l.LastOK(ctx); err != nil || !at.IsZero() {
		t.Fatalf("before any run: %v, %v", at, err)
	}
	add := func(kind string, started time.Time, failed string) {
		t.Helper()
		if err := l.AddRun(ctx, Run{Kind: kind, Started: started, Finished: started.Add(2 * time.Minute), Error: failed}); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	add("backfill", t0, "every query failed")
	add("digest", t0.Add(time.Minute), "")
	if at, err := l.LastOK(ctx); err != nil || !at.IsZero() {
		t.Fatalf("with a run that failed and a digest: %v, %v", at, err)
	}
	add("backfill", t0.Add(time.Hour), "")
	add("hourly", t0.Add(2*time.Hour), "")
	add("hourly", t0.Add(3*time.Hour), "every query failed")
	add("held", t0.Add(4*time.Hour), "")
	add("digest", t0.Add(5*time.Hour), "")
	if at, err := l.LastOK(ctx); err != nil || !at.Equal(t0.Add(2*time.Hour+2*time.Minute)) {
		t.Fatalf("got %v, %v", at, err)
	}
}
