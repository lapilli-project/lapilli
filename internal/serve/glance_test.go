package serve

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// A proposal's page has the change and its backtest before the decision,
// in the page's own order, which a phone and a screen reader follow; over
// them, while it waits, what the backtest came to and a link down.
func TestProposalEvidenceBeforeApproval(t *testing.T) {
	parallel(t)
	s, _ := changesServer(t, nil)
	h := s.Handler()
	id := proposeFor(t, h, "15m")
	page := func() string {
		code, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
		if code != 200 {
			t.Fatalf("the page: %d", code)
		}
		return body
	}
	body, at := page(), -1
	for _, want := range []string{`class="glance"`, `href="#approval"`, `id="change"`, `id="backtest"`, `id="approval"`, `id="history"`} {
		i := strings.Index(body, want)
		if i <= at {
			t.Errorf("%s is at %d, not after the one before it, at %d", want, i, at)
		}
		at = i
	}
	if _, err := s.l.Move(context.Background(), id, []string{ledger.StateProposed}, ledger.StateApproved, ledger.Proposer, ledger.Step{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page(), `class="glance"`) {
		t.Error("approved, the page still leads to the approval")
	}
}

// The board's sentence is left out when the page's heading counts the same
// incidents missed, and said when it counts another number of them.
func TestBoardSaidOnce(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	for _, c := range []struct {
		missed, week int
		said         bool
	}{{0, 0, false}, {1, 0, true}, {1, 3, false}} {
		b := &boardView{}
		for range c.missed {
			b.MissedAt = append(b.MissedAt, now)
		}
		v := dashboard{Board: b, TilesFirst: []tile{{key: "Incidents missed"}}}
		w := weekView{Start: now.AddDate(0, 0, -7), Missed: c.week}
		s.statusOf("en", &v, &w, nil, verdict.Options{}, false)
		if b.Said != c.said {
			t.Errorf("%d missed, %d in the week: said %v, want %v", c.missed, c.week, b.Said, c.said)
		}
	}
	// And the page leaves it out, with the line under it kept.
	for _, said := range []bool{false, true} {
		var b strings.Builder
		if err := pagesIn["en"].ExecuteTemplate(&b, "board", struct {
			P page
			V any
		}{page{Lang: "en"}, &boardView{Pre: "1 incident missed", Line: "2 of 3 caught.", Said: said}}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "1 incident missed") == said || !strings.Contains(b.String(), "2 of 3 caught.") {
			t.Errorf("said %v:\n%s", said, b.String())
		}
	}
}

// A trend needs three weeks known in a row: a line stops at a gap.
func TestTrendNeedsThreeWeeks(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		has  []bool
		want bool
	}{{[]bool{false, true, true}, false}, {[]bool{true, false, true, true}, false}, {[]bool{true, false, true, true, true, false}, true}} {
		if got := weeksKnown(c.has) >= trendWeeks; got != c.want {
			t.Errorf("%v: a trend %v, want %v", c.has, got, c.want)
		}
	}
	if (dashboard{Tiles: []tile{{}}}).Trends() || !(dashboard{Tiles: []tile{{}, {Spark: "M0 0"}}}).Trends() {
		t.Error("Trends isn't whether a tile draws one")
	}
}
