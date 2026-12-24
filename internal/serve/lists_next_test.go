package serve

import (
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// A rule with no change suggested says where to look, by a fact of its own;
// one with a change or a proposal says that alone.
func TestNextFact(t *testing.T) {
	weeks := func(n, white int) []spark {
		out := make([]spark, 12)
		for i := range n {
			out[i].black = 5
		}
		out[0].white = white
		return out
	}
	noisy := func(f func(*ruleRow)) ruleRow {
		r := ruleRow{ruleLine: ruleLine{Name: "R", Noisy: true, Firings: 20, Black: 20, Spark: weeks(6, 0)}}
		if f != nil {
			f(&r)
		}
		return r
	}
	for _, c := range []struct {
		name  string
		row   ruleRow
		want  string
		n, of int
	}{
		{"late", noisy(func(r *ruleRow) { r.Late, r.Checks = 11, 1 }), "late", 11, 0},
		{"late, but few", noisy(func(r *ruleRow) { r.Late, r.Deploys = 3, 11 }), "deploys", 11, 20},
		{"cut to a marked kind", noisy(func(r *ruleRow) { r.Late, r.Deploys, r.cut = 11, 11, true }), "try", 0, 0},
		{"deploys", noisy(func(r *ruleRow) { r.Deploys = 11 }), "deploys", 11, 20},
		{"half during deploys", noisy(func(r *ruleRow) { r.Deploys = 10 }), "needed", 6, 0},
		{"deploys that caught", noisy(func(r *ruleRow) { r.Deploys, r.DeploysCaught = 11, 1 }), "needed", 6, 0},
		{"refired", noisy(func(r *ruleRow) { r.Refired = 11 }), "refired", 11, 20},
		{"checks", noisy(func(r *ruleRow) { r.Checks = 2 }), "checks", 2, 0},
		{"needed", noisy(nil), "needed", 6, 0},
		{"few weeks", noisy(func(r *ruleRow) { r.Spark = weeks(3, 0) }), "try", 0, 0},
		{"weeks judged in part", noisy(func(r *ruleRow) { r.Spark[4].unjudged = 1 }), "needed", 5, 0},
		{"caught once", noisy(func(r *ruleRow) { r.Spark = weeks(6, 1) }), "try", 0, 0},
		{"not swept", noisy(func(r *ruleRow) { r.Spark, r.noSweep = weeks(6, 1), true }), "firings", 0, 0},
		{"spare", ruleRow{ruleLine: ruleLine{Name: "R", Spare: true}}, "spare", 0, 0},
		{"fine", ruleRow{ruleLine: ruleLine{Name: "R", Firings: 2, White: 2}}, "", 0, 0},
		{"fine, late once", ruleRow{ruleLine: ruleLine{Name: "R", Firings: 50, White: 49, Late: 1}}, "", 0, 0},
	} {
		got := nextSteps(c.row, 0)
		if c.want == "" {
			if len(got) != 0 {
				t.Errorf("%s: %+v, want nothing", c.name, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Fact != c.want || got[0].N != c.n || got[0].Of != c.of {
			t.Errorf("%s: %+v, want %s %d of %d", c.name, got, c.want, c.n, c.of)
		}
	}
	if got := nextSteps(noisy(nil), 7); len(got) != 1 || got[0].Proposal != 7 || got[0].Fact != "" {
		t.Errorf("a proposal waiting: %+v", got)
	}
	with := noisy(func(r *ruleRow) {
		r.Late, r.Longer = 1, &verdict.Suggestion{Rule: "R", For: time.Minute, NewFor: 5 * time.Minute}
	})
	if got := nextSteps(with, 0); len(got) != 1 || got[0].Fact != "" || got[0].To != "5m" {
		t.Errorf("a change suggested: %+v", got)
	}
}

// The overview names the incidents its sentence counts: those of the week
// and the board's, whenever they began, once each, the latest first, three
// of them.
func TestMissedLines(t *testing.T) {
	s := demoServer(t)
	week := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	in := func(id string, days int) ledger.Incident {
		var x ledger.Incident
		x.ID, x.Start = id, week.AddDate(0, 0, days)
		return x
	}
	// LONG began weeks before and is still on; OLD isn't on the board.
	missed := []ledger.Incident{in("OLD", -3), in("A", 1), in("B", 2)}
	board := []ledger.Incident{in("LONG", -40), in("B", 2)}
	ids := func(ls []missedLine) string {
		var out []string
		for _, x := range ls {
			out = append(out, x.ID)
		}
		return strings.Join(out, " ")
	}
	w := ledger.Week(s.l.Day(week))
	if got, more := s.missedLines("en", missed, w, board); ids(got) != "B A LONG" || more != 0 {
		t.Errorf("%s, %d more", ids(got), more)
	}
	if got, more := s.missedLines("en", missed, w, append(board, in("NEW", 8))); ids(got) != "NEW B A" || more != 1 {
		t.Errorf("with a fourth: %s, %d more", ids(got), more)
	}
	// The sentence counts as many as are named, with one of the week and
	// one since.
	at := func(days int) time.Time { return week.AddDate(0, 0, days) }
	v := dashboard{TilesFirst: []tile{{key: "Incidents missed"}}, Cursor: now,
		Board: &boardView{MissedAt: []time.Time{at(2), at(8)}, missed: []ledger.Incident{in("B", 2), in("NEW", 8)}}}
	last := weekView{Kept: true, Start: week, Missed: 2}
	st := s.statusOf("en", &v, &last, missed, verdict.Options{}, false)
	if ids(st.Missed) != "NEW B A" || !strings.HasPrefix(st.Say, "3 incidents missed") {
		t.Errorf("%q over %s", st.Say, ids(st.Missed))
	}
	if c := st.Cards[0]; c.Word != "Missed" || c.Line != "1 in the last 7 days" {
		t.Errorf("one of the week and one since: the card says %q, %q", c.Word, c.Line)
	}
	// None that week: the card is bad for the one since, and says that in
	// place of "Missed" under a 0.
	last.Missed = 0
	v.Board.MissedAt = []time.Time{at(8)}
	if c := s.statusOf("en", &v, &last, nil, verdict.Options{}, false).Cards[0]; c.State != stateBad || c.Word != "1 in the last 7 days" || c.Line != "" {
		t.Errorf("none that week: %q, the card says %q, %q", c.State, c.Word, c.Line)
	}
}
