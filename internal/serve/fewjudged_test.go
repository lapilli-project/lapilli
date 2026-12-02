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
	// judged is a side with every firing judged but those given.
	all := func(firings, white int) side { j := firings; return side{Firings: firings, White: white, Judged: &j} }
	part := func(firings, white, judged int) side { return side{Firings: firings, White: white, Judged: &judged} }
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
		{"five firings, three caught", bt(all(5, 3), nil), false, true, 5, 3, 23, 88},
		{"one firing", bt(all(1, 1), nil), false, true, 1, 1, 21, 100},
		{"nine firings", bt(all(9, 0), nil), false, true, 9, 0, 0, 30},
		{"ten firings", bt(all(10, 5), nil), false, false, 0, 0, 0, 0},
		{"none, the other fired", bt(all(0, 0), nil), false, false, 0, 0, 0, 0},
		{"no record", bt(all(5, 3), nil), true, false, 0, 0, 0, 0},
		{"unfinished", bt(all(5, 3), func(b *backtest) { b.Unfinished = true }), false, false, 0, 0, 0, 0},
		{"eight firings, one judged: of the one", bt(part(8, 1, 1), nil), false, true, 1, 1, 21, 100},
		{"twelve firings, five judged: of the five", bt(part(12, 3, 5), nil), false, true, 5, 3, 23, 88},
		{"firings, none judged", bt(part(8, 0, 0), nil), false, false, 0, 0, 0, 0},
		{"fifteen firings, nine judged", bt(part(15, 4, 9), nil), false, true, 9, 4, 19, 73},
		{"firings, ten judged", bt(part(15, 4, 10), nil), false, false, 0, 0, 0, 0},
		{"a backtest kept without a judged count", bt(side{Firings: 5, White: 3}, nil), false, false, 0, 0, 0, 0},
		{"neither fired", bt(all(0, 0), func(b *backtest) { b.Before = side{} }), false, false, 0, 0, 0, 0},
	} {
		x := btTableOf(c.bt, c.noRecord)
		if x.Few != c.few || x.FewJudged != c.fired || x.FewCaught != c.white || x.FewLow != c.low || x.FewHigh != c.high {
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
	propose := func(rule string, fired, white int, judged *int) string {
		ev, _ := json.Marshal(evidence{Semantics: semantics, Edit: &rules.Edit{Name: rule, For: &five}, For: five,
			Backtest: &backtest{From: now.Add(-84 * 24 * time.Hour), To: now, Before: side{Firings: 12, White: 4}, After: side{Firings: fired, White: white, Judged: judged}}})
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
	n := func(i int) *int { return &i }
	got := propose("Few", 5, 3, n(5))
	if !strings.Contains(got, "Of its firings as proposed over the backtest that could be judged (5), 3 caught something: "+notice+", which could be anywhere from 23% to 88%.") ||
		!strings.Contains(got, `class="notice status-unknown"><span class="sign" aria-hidden="true">?</span> Of its firings as proposed`) {
		t.Errorf("five firings:\n%s", got)
	}
	if got := propose("Nine", 9, 4, n(9)); !strings.Contains(got, "(9), 4 caught") || !strings.Contains(got, notice) {
		t.Errorf("nine firings:\n%s", got)
	}
	if got := propose("Ten", 10, 5, n(10)); strings.Contains(got, notice) || !strings.Contains(got, `<table class="backtest">`) {
		t.Errorf("ten firings:\n%s", got)
	}
	if got := propose("Once", 1, 0, n(1)); !strings.Contains(got, "(1), 0 caught something: ") {
		t.Errorf("one firing:\n%s", got)
	}
	if got := propose("Quiet", 0, 0, n(0)); strings.Contains(got, notice) {
		t.Errorf("no firings:\n%s", got)
	}
	// A span partly recorded: of the firings that could be judged, not all.
	if got := propose("Part", 8, 1, n(1)); !strings.Contains(got, "(1), 1 caught something: ") || !strings.Contains(got, "from 21% to 100%") || strings.Contains(got, "(8)") {
		t.Errorf("eight firings, one judged:\n%s", got)
	}
	// A backtest kept before the count was has none: no notice.
	if got := propose("Old", 5, 3, nil); strings.Contains(got, notice) || !strings.Contains(got, `<table class="backtest">`) {
		t.Errorf("a backtest without a judged count:\n%s", got)
	}
}
