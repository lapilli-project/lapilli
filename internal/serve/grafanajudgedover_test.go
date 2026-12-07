package serve

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/source"
)

// A day of more changes than the reader's bounds, which takes every
// Grafana rule's, is read again for each rule alone: a rule that is noisy
// alone is left out alone, its period kept, and the other rules' firings
// are written; the day isn't a gap for every rule judged so. The day
// before, where each rule's changes fit, is written for both.
func TestServeGrafanaJudgedOverAlone(t *testing.T) {
	ctx := context.Background()
	was := source.MaxChanges
	t.Cleanup(func() { source.MaxChanges = was })
	g := ordersAndStock()
	g.ids = true
	sh := shopServer(t, g)
	// Orders slow, with its beat, has more changes than are read at once;
	// Stock low has two.
	source.MaxChanges = 7
	sh.round(0)
	sh.want("copied in beside the rule over", sh.copied(), []string{"Orders slow/checkout -30h0m0s -29h30m0s", "Stock low/stock -3h0m0s -2h0m0s"})
	sh.want("Stock low's copies", sh.covers("Stock low"), "→0s")
	// Orders slow's copies stop where it was left out, the last day.
	sh.want("Orders slow's copies", sh.covers("Orders slow"), "→-24h0m0s")
	out, err := sh.s.l.LeftOut(ctx, ledger.GrafanaSource)
	if err != nil || len(out["Orders slow"]) != 1 || len(out) != 1 {
		t.Errorf("kept as left out: %v %v", out, err)
	}
	if _, to, _ := sh.s.l.Coverage(ctx, ledger.GrafanaSource); !to.Equal(now) {
		t.Errorf("the source's copies reach %s: the day is a gap", to)
	}
}

// A day of more firings than a write holds leaves out the rules with the
// most, most first, so that the rest fit: the busiest rule alone here, and
// the other is written. Where one rule alone would be left out, the day is
// a gap.
func TestServeGrafanaJudgedTooManyFirings(t *testing.T) {
	ctx := context.Background()
	was := maxDayFirings
	t.Cleanup(func() { maxDayFirings = was })
	g := &shopGrafana{ids: true}
	g.hold(shopRule{ordersUID, "Orders slow", "Ops", false}, shopRule{stockUID, "Stock low", "Ops", false})
	for i := range 6 {
		g.fired("Orders slow", "orders", -time.Duration(10-i)*time.Hour, -time.Duration(10-i)*time.Hour+10*time.Minute)
	}
	g.fired("Stock low", "stock", -3*time.Hour, -2*time.Hour)
	g.fired("Stock low", "shelf", -5*time.Hour, -4*time.Hour)
	sh := shopServer(t, g)
	maxDayFirings = 4
	sh.round(0)
	sh.want("copied in", sh.copied(), []string{"Stock low/shelf -5h0m0s -4h0m0s", "Stock low/stock -3h0m0s -2h0m0s"})
	sh.want("Stock low's copies", sh.covers("Stock low"), "→0s")
	out, err := sh.s.l.LeftOut(ctx, ledger.GrafanaSource)
	if err != nil || len(out["Orders slow"]) == 0 || len(out) != 1 {
		t.Errorf("kept as left out: %v %v", out, err)
	}
	if got := mostFirings(nil, nil, 1, time.Time{}, time.Time{}); got != nil {
		t.Errorf("no firings: %v", got)
	}
}

// Only the firings a write holds are counted against it: a rule with three
// firings a day, a day's write holding four, isn't left out, though the read
// of a first day, or one back from where a rule was left out, holds firings
// from before the write (the lead, which isn't written).
func TestServeGrafanaJudgedManyCountsWhatIsWritten(t *testing.T) {
	ctx := context.Background()
	was := maxDayFirings
	t.Cleanup(func() { maxDayFirings = was })
	g := &shopGrafana{ids: true}
	g.hold(shopRule{ordersUID, "Orders slow", "Ops", false}, shopRule{stockUID, "Stock low", "Ops", false})
	for d := 5; d >= -3; d-- {
		for i := range 3 {
			st := -time.Duration(d)*24*time.Hour + time.Duration(i+1)*time.Hour
			g.fired("Orders slow", "orders", st, st+10*time.Minute)
		}
	}
	g.fired("Stock low", "stock", -3*time.Hour, -2*time.Hour)
	sh := shopServer(t, g)
	maxDayFirings = 4
	for _, at := range []time.Duration{0, 24 * time.Hour, 48 * time.Hour, 72 * time.Hour} {
		sh.round(at)
	}
	if out, _ := sh.s.l.LeftOut(ctx, ledger.GrafanaSource); len(out["Orders slow"]) > 0 {
		t.Errorf("Orders slow left out though no day's write holds more than 3 of its firings: %v", out["Orders slow"])
	}
}

// A rule left out of a day because its changes alone are past the bounds,
// and over again the next round, isn't read back from further for it: the
// day's read is all that is asked for.
func TestServeGrafanaJudgedOverIsNotReadBack(t *testing.T) {
	was := source.MaxChanges
	t.Cleanup(func() { source.MaxChanges = was })
	g := &shopGrafana{ids: true}
	g.hold(shopRule{ordersUID, "Orders slow", "Ops", false}, shopRule{stockUID, "Stock low", "Ops", false})
	// Busy through the round after, as well as the day before.
	for i := range 40 {
		st := -3*time.Hour + time.Duration(i)*10*time.Minute
		g.fired("Orders slow", "orders", st, st+5*time.Minute)
	}
	g.fired("Stock low", "stock", -3*time.Hour, -2*time.Hour)
	sh := shopServer(t, g)
	source.MaxChanges = 7
	sh.round(0)
	g.mu.Lock()
	g.from = nil
	g.mu.Unlock()
	sh.round(2 * time.Hour)
	g.mu.Lock()
	defer g.mu.Unlock()
	// The round reads the settle before its day, and no further: there is
	// no read from the day before, or from where the rule was left out.
	for _, f := range g.from {
		// (The request from the epoch's first millisecond asks whether the
		// history reaches back, not for changes.)
		if limit := now.Add(-2 * time.Hour).UnixMilli(); f > 1 && f < limit {
			t.Errorf("read from %s, before the day's read: the rule left out is read back",
				time.UnixMilli(f).UTC().Format(time.RFC3339))
		}
	}
	if len(g.from) == 0 {
		t.Error("no read")
	}
}
