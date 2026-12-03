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
	"lapilli.dev/internal/verdict"
)

// A proposal's backtest keeps its rule's weeks, and its page shows them
// folded under it, with the tally.
func TestProposalBacktestKeepsWeeks(t *testing.T) {
	parallel(t)
	s, _ := changesServer(t, nil)
	h := s.Handler()
	id := proposeFor(t, h, "15m")
	ev := proposalEvidence(state(t, s, id))
	if ev.Backtest == nil || ev.Backtest.Weeks == nil || len(ev.Backtest.Weeks.Rows) == 0 {
		t.Fatalf("the backtest has no weeks: %+v", ev.Backtest)
	}
	w := ev.Backtest.Weeks
	var before, after, lost int
	for _, r := range w.Rows {
		before += r.Before.Firings
		after += r.After.Firings
		lost += r.IncidentsLost
	}
	// Every firing of the rule is in a week, the firings the backtest says.
	if before != ev.Backtest.Before.Firings || after != ev.Backtest.After.Firings || lost != len(ev.Backtest.Lost) {
		t.Errorf("weeks hold %d → %d firings and %d lost; the backtest %d → %d and %v", before, after, lost,
			ev.Backtest.Before.Firings, ev.Backtest.After.Firings, ev.Backtest.Lost)
	}
	code, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), bo, "", nil)
	i := strings.Index(body, `id="backtest"`)
	sec := body[i : i+strings.Index(body[i:], "</section>")]
	if code != 200 || !strings.Contains(sec, `<details class="weeks"><summary>Week by week</summary>`) || !strings.Contains(sec, "21 → 1") {
		t.Errorf("the page (%d):\n%s", code, sec)
	}
}

// The page shows the weeks of a backtest that has them and nothing of one
// kept before they were, or one that can't tell.
func TestProposalPageWeeks(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := changesServer(t, nil)
	h := s.Handler()
	five := 5 * time.Minute
	from := now.Add(-3 * 7 * 24 * time.Hour)
	weeksOf := func(counted bool) *btWeeks {
		rows := []verdict.Week{
			{From: from, To: from.Add(7 * 24 * time.Hour), Before: verdict.WeekSide{Firings: 9, White: 3, Black: 6}, After: verdict.WeekSide{Firings: 2, White: 2}},
			{From: from.Add(7 * 24 * time.Hour), To: from.Add(14 * 24 * time.Hour), Before: verdict.WeekSide{Firings: 8, White: 4, Black: 4}, After: verdict.WeekSide{Firings: 3, White: 3}, IncidentsLost: 1},
			{From: from.Add(14 * 24 * time.Hour), To: now, Before: verdict.WeekSide{Firings: 1, Black: 1}, After: verdict.WeekSide{}},
		}
		return &btWeeks{Rows: rows, Counted: counted, Tally: verdict.WeekTally{Weeks: 3, FewerBlack: 2, TooFew: 1}}
	}
	page := func(rule string, bt *backtest) string {
		bt.From, bt.To = from, now
		ev, _ := json.Marshal(evidence{Semantics: semantics, Edit: &rules.Edit{Name: rule, For: &five}, For: five, Backtest: bt})
		id, err := s.l.Propose(ctx, ledger.Proposal{Rule: rule, Kind: ledger.KindFor, Path: ledger.PathGrafana, MadeBy: bo,
			Before: rule + " ()\nfor: 0s\n", After: rule + " ()\nfor: 5m\n", Evidence: ev})
		if err != nil {
			t.Fatal(err)
		}
		_, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
		i := strings.Index(body, `id="backtest"`)
		return body[i : i+strings.Index(body[i:], "</section>")]
	}
	got := page("Weeks", &backtest{Before: side{Firings: 18, White: 7}, After: side{Firings: 5, White: 5}, Weeks: weeksOf(false)})
	for _, want := range []string{"<summary>Week by week</summary>", "9 → 2", "Caught nothing", "6 → 0", "Incidents lost",
		"Firings that caught nothing, as proposed against now, over the whole weeks: fewer in 2, as many in 0, more in 0; too few firings to count in 1."} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q:\n%s", want, got)
		}
	}
	got = page("Counted", &backtest{Before: side{Firings: 18}, After: side{Firings: 5}, Weeks: weeksOf(true)})
	if !strings.Contains(got, "Firings, as proposed against now, over the whole weeks: fewer in 2") || strings.Contains(got, "Caught nothing") {
		t.Errorf("nothing judged:\n%s", got)
	}
	if got := page("Before", &backtest{Before: side{Firings: 18, White: 7}, After: side{Firings: 5, White: 5}}); strings.Contains(got, "Week by week") {
		t.Errorf("a backtest kept before the weeks were:\n%s", got)
	}
	if got := page("Cant", &backtest{Weeks: weeksOf(false)}); strings.Contains(got, "Week by week") {
		t.Errorf("a backtest that can't tell:\n%s", got)
	}
	short := weeksOf(false)
	short.Tally = verdict.WeekTally{Weeks: 1}
	if got := page("Short", &backtest{Before: side{Firings: 18, White: 7}, After: side{Firings: 5, White: 5}, Weeks: short}); !strings.Contains(got, "Under two whole weeks: there is nothing to set side by side.") {
		t.Errorf("one whole week:\n%s", got)
	}
}
