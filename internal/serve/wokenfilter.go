package serve

import (
	"context"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// Firings that woke people for nothing (docs/design/ui.md, "Alert
// history"): the overview's tile of that name counts notifications for
// firings that caught nothing that came while people slept; the alert
// history picked with woken=1 lists those firings, by the same notifications
// and the same hours (wokenBy).

// wokenSet says whether a firing is one a notification woke people for:
// by its ID where notifications are recorded, by its rule and start where
// they are worked out.
type wokenSet struct {
	ids    map[int64]bool
	starts map[wokenKey]bool
}

type wokenKey struct {
	rule  string
	start int64
}

func (w wokenSet) has(f ledger.Firing) bool {
	return w.ids[f.ID] || w.starts[wokenKey{f.Rule, f.Start.Unix()}]
}

// wokenFirings reads who was woken, from the notifications of the weeks
// shown.
func (s *Server) wokenFirings(ctx context.Context, o verdict.Options) (wokenSet, error) {
	w := wokenSet{ids: map[int64]bool{}, starts: map[wokenKey]bool{}}
	p, err := s.notified(ctx)
	if err != nil || !p.any() {
		return w, err
	}
	own, err := s.owners(ctx)
	if err != nil {
		return w, err
	}
	sc := own.schedules(o.Hours)
	if s.notifies() {
		for _, ev := range p.events {
			if !ev.Nothing || ev.Start.IsZero() {
				continue
			}
			if h := sc.of(ev.Rule); h == nil || h.Of(ev.At) != verdict.Asleep {
				continue
			}
			w.starts[wokenKey{ev.Rule, ev.Start.Unix()}] = true
		}
		return w, nil
	}
	for _, pg := range p.pages {
		if pg.Stone != ledger.PageBlack {
			continue
		}
		if h := sc.of(pg.Rule); h == nil || h.Of(pg.At) != verdict.Asleep {
			continue
		}
		for _, id := range pg.Firings {
			w.ids[id] = true
		}
		if !pg.Start.IsZero() {
			w.starts[wokenKey{pg.Rule, pg.Start.Unix()}] = true
		}
	}
	return w, nil
}
