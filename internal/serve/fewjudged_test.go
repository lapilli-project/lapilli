package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// A backtest whose proposed version fired and was judged under ten times is
// told so, with the range its share could be in: not when it fired never,
// ten times or more, has no record, can't tell or is unfinished.
func TestBtTableFewJudged(t *testing.T) {
	parallel(t)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	bt := func(after side, edit func(*backtest)) *backtest {
		b := &backtest{From: at.Add(-84 * 24 * time.Hour), To: at, Before: side{Firings: 12, White: 4}, After: after}
		if edit != nil {
			edit(b)
		}
		return b
	}
	for _, c := range []struct {
		name         string
		bt           *backtest
		noRecord     bool
		few          bool
		fired, white int
		low, high    int
	}{
		{"five firings, three caught", bt(side{5, 3}, nil), false, true, 5, 3, 23, 88},
		{"one firing", bt(side{1, 1}, nil), false, true, 1, 1, 21, 100},
		{"nine firings", bt(side{9, 0}, nil), false, true, 9, 0, 0, 30},
		{"ten firings", bt(side{10, 5}, nil), false, false, 0, 0, 0, 0},
		{"none, the other fired", bt(side{}, nil), false, false, 0, 0, 0, 0},
		{"no record", bt(side{5, 3}, nil), true, false, 0, 0, 0, 0},
		{"unfinished", bt(side{5, 3}, func(b *backtest) { b.Unfinished = true }), false, false, 0, 0, 0, 0},
		{"neither fired", bt(side{}, func(b *backtest) { b.Before = side{} }), false, false, 0, 0, 0, 0},
	} {
		x := btTableOf(c.bt, c.noRecord)
		if x.Few != c.few || x.FewFired != c.fired || x.FewCaught != c.white || x.FewLow != c.low || x.FewHigh != c.high {
			t.Errorf("%s: %+v", c.name, x)
		}
	}
}

// The notice is on the proposal's page beside the backtest's other
// warnings, as a note of unknown, and not on a page that has none.
func TestProposalPageFewJudged(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := changesServer(t, nil)
	h := s.Handler()
	five := 5 * time.Minute
	propose := func(rule string, fired, white int) string {
		ev, _ := json.Marshal(evidence{Semantics: semantics, Edit: &rules.Edit{Name: rule, For: &five}, For: five,
			Backtest: &backtest{From: now.Add(-84 * 24 * time.Hour), To: now, Before: side{Firings: 12, White: 4}, After: side{Firings: fired, White: white}}})
		id, err := s.l.Propose(ctx, ledger.Proposal{Rule: rule, Kind: ledger.KindFor, Path: ledger.PathGrafana, MadeBy: bo,
			Before: rule + " ()\nfor: 0s\n", After: rule + " ()\nfor: 5m\n", Evidence: ev})
		if err != nil {
			t.Fatal(err)
		}
		code, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
		if code != 200 {
			t.Fatalf("the page: %d", code)
		}
		i := strings.Index(body, `id="backtest"`)
		return body[i : i+strings.Index(body[i:], "</section>")]
	}
	const notice = "too few to know its share well"
	got := propose("Few", 5, 3)
	if !strings.Contains(got, "As proposed it fired 5 times over the backtest, 3 of them catching something: "+notice+", which could be anywhere from 23% to 88%.") ||
		!strings.Contains(got, `class="notice status-unknown"><span class="sign" aria-hidden="true">?</span> As proposed it fired 5 times`) {
		t.Errorf("five firings:\n%s", got)
	}
	if got := propose("Nine", 9, 4); !strings.Contains(got, "fired 9 times") || !strings.Contains(got, notice) {
		t.Errorf("nine firings:\n%s", got)
	}
	if got := propose("Ten", 10, 5); strings.Contains(got, notice) || !strings.Contains(got, `<table class="backtest">`) {
		t.Errorf("ten firings:\n%s", got)
	}
	if got := propose("Once", 1, 0); !strings.Contains(got, "fired once over the backtest, and it caught nothing: ") {
		t.Errorf("one firing:\n%s", got)
	}
	if got := propose("Quiet", 0, 0); strings.Contains(got, notice) {
		t.Errorf("no firings:\n%s", got)
	}
}
