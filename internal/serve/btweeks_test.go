package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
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
	// Each day of the backtest's sentence whole (dated).
	day := func(at time.Time) string {
		return `<span class="date">` + at.In(s.cfg.Loc).Format("2006-01-02") + `</span>`
	}
	if want := "Backtested from " + day(from) + " to " + day(now) + ", as the rule is now and as proposed."; !strings.Contains(got, want) {
		t.Errorf("no %q:\n%s", want, got)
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
	// The rule left out of the weeks, not replayed on a side: said.
	out := weeksOf(false)
	out.Tally.LeftOut = 1
	if got := page("LeftOut", &backtest{Before: side{Firings: 18, White: 7}, After: side{Firings: 5, White: 5}, Weeks: out}); !strings.Contains(got, "The rule couldn&#39;t be replayed on one side or both: no week counts its firings.") {
		t.Errorf("a rule left out:\n%s", got)
	}
	short := weeksOf(false)
	short.Tally = verdict.WeekTally{Weeks: 1}
	if got := page("Short", &backtest{Before: side{Firings: 18, White: 7}, After: side{Firings: 5, White: 5}, Weeks: short}); !strings.Contains(got, "Under two whole weeks: there is nothing to set side by side.") {
		t.Errorf("one whole week:\n%s", got)
	}
}

// A proposal's weeks count the incidents lost and gained its table lists,
// each in the week it starts in, whatever the weeks of the comparison
// counted: the weeks add up to the table.
func TestWeeksAsTable(t *testing.T) {
	from := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	rows := []verdict.Week{
		{From: from, To: from.Add(week), IncidentsGained: 3},
		{From: from.Add(week), To: from.Add(2 * week)},
	}
	inc := func(id string, at time.Time) verdict.IncidentChange {
		return verdict.IncidentChange{Incident: incident.Incident{ID: id, Start: at}}
	}
	incs := []verdict.IncidentChange{inc("A", from.Add(time.Hour)), inc("B", from.Add(week+time.Hour)), inc("C", from.Add(week+2*time.Hour)), inc("Out", from.Add(-time.Hour))}
	got, lostIn := weeksAsTable(rows, incs, []string{"B", "Out"}, []string{"A", "C"})
	if got[0].IncidentsLost != 0 || got[0].IncidentsGained != 1 || got[1].IncidentsLost != 1 || got[1].IncidentsGained != 1 {
		t.Errorf("weeks: %+v", got)
	}
	if len(lostIn) != 1 || !lostIn[0].Equal(from.Add(week)) {
		t.Errorf("lost in %v", lostIn)
	}
	if rows[0].IncidentsGained != 3 {
		t.Error("the rows given were changed")
	}
}
