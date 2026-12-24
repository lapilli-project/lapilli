package serve

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
)

// A period of 1, 4 or 12 weeks is calendar weeks, Monday to Monday, and the
// last of them is the week in progress: "4 weeks" is three whole weeks and
// this week so far; "1 week" is this week so far alone. Every page that is
// over a period says so, with the day it starts (docs/design/ui.md,
// "Periods"), so that no number is read as a longer or shorter span than it
// is.

// spanText says what a period of n weeks is, from the day it starts.
func spanText(lg string, n int, from string) string {
	if n <= 1 {
		return tr(lg, "This week so far, from %s.", from)
	}
	return tr(lg, "%d whole weeks and this week so far, from %s.", n-1, from)
}

// weekBar gives the bar the one week the page is drilled to, as the period
// it is over; a week the page doesn't keep, or the week in progress, is
// ignored, and the bar says so.
func (s *Server) weekBar(b *barView, name string, r *http.Request, c pageCtx) {
	if !b.Weeks || name != "rules" && name != "incidents" {
		return
	}
	q := r.URL.Query()
	if q.Get("week") == "" {
		if name == "incidents" && q.Get("days") == strconv.Itoa(boardDays) {
			b.Days, b.WeekHref = true, b.barHref(c.Team, c.TeamSet, c.Weeks)
		}
		return
	}
	wk := s.weekOf(q)
	if wk == 0 {
		b.WeekIgnored = true
		return
	}
	b.Week = s.l.Midnight(wk).In(s.cfg.Loc).Format("2006-01-02")
	b.WeekHref = b.barHref(c.Team, c.TeamSet, c.Weeks)
}

// didntFire are the rules in effect that didn't fire in the weeks the lines
// are over: those that never fired in the weeks kept (silent), and those
// in effect, or copied in, that fired in the weeks kept before them.
func (s *Server) didntFire(ctx context.Context, t *tallies, lines []ruleLine, silent []string) ([]string, error) {
	listed := map[string]bool{}
	for _, l := range lines {
		listed[l.Name] = true
	}
	inEffect := map[string]bool{}
	for _, n := range silent {
		inEffect[n] = true
	}
	latest, ok, err := s.l.Latest(ctx)
	if err != nil {
		return nil, err
	}
	if ok {
		for _, n := range latest.Names {
			inEffect[n] = true
		}
	}
	quiet := []string{}
	quiet = append(quiet, silent...)
	older := map[string]bool{}
	for _, w := range t.weeks {
		by := t.fired()[w]
		for _, id := range slices.Sorted(maps.Keys(by)) {
			x, rr := by[id], t.rules[id]
			if x.Firings+x.Excused > 0 && !listed[rr.Name] && !older[rr.Name] && (inEffect[rr.Name] || rr.Source != "") {
				older[rr.Name] = true
				quiet = append(quiet, rr.Name)
			}
		}
	}
	slices.Sort(quiet)
	return slices.Compact(quiet), nil
}
