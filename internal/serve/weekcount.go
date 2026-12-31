package serve

import (
	"context"
	"sync"
	"time"

	"lapilli.dev/internal/ledger"
)

// The judging of weeks and incidents that the overview's cards and the
// menu's counts share (docs/design/one-scale.md, "The sidebar").

// weekViews are t's weeks as the rules' tallies judge them, by week and in
// order: replayedFrom is the first time replayed, tried whether replaying
// was tried. The incidents are counted into them by countIncident.
func (s *Server) weekViews(t *tallies, replayedFrom time.Time, tried bool) (map[int64]*weekView, []*weekView) {
	byWeek := map[int64]*weekView{}
	var ws []*weekView
	for _, w := range t.weeks {
		wv := &weekView{Start: s.l.Midnight(w), Current: w == t.weeks[len(t.weeks)-1], Days: 7}
		if wv.Current {
			wv.Days = max(1, min(7, int(s.now().Sub(wv.Start)/(24*time.Hour))+1))
		}
		// A week that ended before the first replay, or with none, is
		// not known, not empty.
		// A week with firings in it was replayed, or its firings copied in.
		wv.NotReplayed = replayedFrom.IsZero() && tried || !replayedFrom.IsZero() && !wv.Start.AddDate(0, 0, 7).After(replayedFrom)
		for id, x := range t.by[w] {
			wv.Firings += x.Firings
			wv.White += x.White
			wv.WhiteDepends += x.WhiteDepends
			wv.Excused += x.Excused
			wv.Refired += x.Refired
			wv.Deploys += x.Deploy
			wv.DeploysCaught += x.DeployWhite
			wv.Pages += x.RespAcknowledged + x.RespUnanswered
			wv.Unanswered += x.RespUnanswered
			if t.noisy(w, id) {
				wv.Noisy++
				wv.NoisyFirings += x.Firings
			}
			// Of a week judged in part, by day or by the signals tied to
			// its firings, those not judged.
			u := t.unjudged(w, id)
			wv.Unjudged += u.Firings - u.White
			if t.o.Signals.KeepsNoRecordOnly(t.rules[id].Name) {
				wv.unjudgedSignal += u.Firings - u.White
			}
			wv.deploysUnjudged += u.Deploy - u.DeployWhite
		}
		wv.Black = wv.Firings - wv.White
		wv.NotReplayed = wv.NotReplayed && wv.Firings == 0
		wv.Kept = t.kept[w]
		wv.NoRecord = wv.Firings > 0 && (!wv.Kept || wv.Unjudged == wv.Firings)
		wv.NoDay = wv.Firings > 0 && !wv.Kept
		if t.o.Signals.Named() {
			// Judged by the signals tied to each firing: no record only
			// when none of them was judged.
			wv.Kept = t.keptAny(w)
			wv.NoRecord = wv.Firings > 0 && wv.Unjudged == wv.Firings
			wv.NoDay = wv.NoRecord
		}
		byWeek[w] = wv
		ws = append(ws, wv)
	}
	return byWeek, ws
}

// countIncident counts an incident into the week it started in, of team's
// when one is picked.
func (s *Server) countIncident(t *tallies, o *owners, team *ledger.Team, byWeek map[int64]*weekView, in ledger.Incident) {
	w := ledger.Week(s.l.Day(in.Start))
	if !in.Counts || (team != nil && !o.ownsIncident(*team, in)) {
		return
	}
	wv := byWeek[w]
	if wv == nil {
		return
	}
	wv.Incidents++
	// Judged against everyone's rules, as the incidents page judges
	// them: one of the team's caught only by another team's noisy rule
	// was caught only by a noisy rule.
	switch t.stateAll(in, w) {
	case "caught":
		wv.Caught++
		for _, c := range in.CaughtBy {
			if !t.noisyAll(w, t.id(c.Rule)) {
				wv.Delays = append(wv.Delays, c.Delay)
				break
			}
		}
	case "noisy":
		wv.NoisyOnly++
	case "unreplayed":
		wv.Unreplayed++
	default:
		wv.Missed++
	}
}

// menuCounts are what the menu says beside Rules and Incidents: the noisy
// rules and the missed incidents of the last whole week, 0 where there are
// none or it isn't known.
type menuCounts struct{ noisy, missed int }

// menuTeamsKept bounds how many teams' counts are kept.
const menuTeamsKept = 64

// menuCache keeps the menu's counts, by team ("" for all), for one state of
// the ledger and one week: every page's menu shows them.
type menuCache struct {
	sync.Mutex
	gen, week int64
	by        map[string]menuCounts
}

// menu are the menu's counts for the team in effect, none when they can't
// be read.
func (s *Server) menu(ctx context.Context, team string) menuCounts {
	gen, week := s.l.Gen(), ledger.Week(s.l.Day(s.now()))
	s.menus.Lock()
	c, ok := s.menus.by[team]
	ok = ok && s.menus.gen == gen && s.menus.week == week
	s.menus.Unlock()
	if ok {
		return c
	}
	c, err := s.countMenu(ctx, team)
	if err != nil {
		return menuCounts{}
	}
	s.menus.Lock()
	defer s.menus.Unlock()
	if s.menus.by == nil || s.menus.gen != gen || s.menus.week != week || len(s.menus.by) >= menuTeamsKept {
		s.menus.gen, s.menus.week, s.menus.by = gen, week, map[string]menuCounts{}
	}
	s.menus.by[team] = c
	return c
}

// countMenu judges the last whole week as the overview does, for its status
// cards (statusOf): a count is shown only where the card has a number.
func (s *Server) countMenu(ctx context.Context, name string) (menuCounts, error) {
	var none menuCounts
	if cursor, err := s.l.Cursor(ctx); err != nil || cursor.IsZero() {
		return none, err
	}
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return none, err
	}
	o, err := s.owners(ctx)
	if err != nil {
		return none, err
	}
	_, team := s.teamFilter(o, name)
	if team != nil {
		if err := s.only(ctx, t, o, *team); err != nil {
			return none, err
		}
	}
	replayedFrom, err := s.l.ReplayedFrom(ctx)
	if err != nil {
		return none, err
	}
	tried, err := s.l.ReplayTried(ctx)
	if err != nil {
		return none, err
	}
	byWeek, ws := s.weekViews(t, replayedFrom, tried)
	last := ws[len(ws)-2]
	incs, err := s.l.Incidents(ctx, last.Start, s.now().Add(24*time.Hour), true)
	if err != nil {
		return none, err
	}
	for _, in := range incs {
		s.countIncident(t, o, team, byWeek, in)
	}
	var c menuCounts
	if !last.NotReplayed {
		c.missed = last.Missed
		if !last.NoRecord {
			c.noisy = last.Noisy
		}
	}
	return c, nil
}
