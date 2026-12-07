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
	if got := mostFirings(nil, nil, 1); got != nil {
		t.Errorf("no firings: %v", got)
	}
}
