package serve

import (
	"context"
	"fmt"
	"html/template"
	"sync"
	"time"
)

// The data sources' health in the frame (docs/design/ui.md, "The frame"):
// a source that is down, or quiet past its bound, is said on every page,
// because the firings after it are missing from everything a page shows,
// and the sidebar's Data sources item carries a mark for each. It is the
// state the Administration summary's data sources card and the Data
// sources page judge by (judgeSource), read once for the frame.

// healthView is a data source that is down or quiet past its bound, as the
// frame says it: Since is when it was last read well (else when a read last
// failed), what the firings after are missing from.
type healthView struct {
	// Name is a text to translate, or, Raw, the source's own name.
	Name string
	Raw  bool
	// Kind is the source's kind (sourceItem.Kind), which says what is
	// missing when it is down.
	Kind  string
	Since time.Time
	// Quiet says it has sent nothing past Bound, rather than failing.
	Quiet bool
	Bound time.Duration
}

// healthCache keeps the health of the sources until what it is judged by
// changes: the ledger, the reads and the minute.
type healthCache struct {
	sync.Mutex
	key string
	out []healthView
}

// healthKey is what the sources' health is judged by: the ledger and the
// statuses it is read from, and the minute, as a source goes quiet by the
// clock. A page's tag holds it, so that a page kept isn't shown stale.
func (s *Server) healthKey() string {
	return fmt.Sprint(s.l.Gen(), s.saidGen(), s.now().Truncate(time.Minute).Unix(),
		s.shownReads(), s.shownFailing(), s.shownSources(), s.onCallShown(s.shownStatus()))
}

// health are the data sources that are down, or quiet past their bound,
// in the Data sources page's order; none when they can't be read.
func (s *Server) health(ctx context.Context) []healthView {
	key := s.healthKey()
	s.healthy.Lock()
	if s.healthy.key == key {
		out := s.healthy.out
		s.healthy.Unlock()
		return out
	}
	s.healthy.Unlock()
	items, err := s.sourceList(ctx)
	if err != nil {
		return nil
	}
	var out []healthView
	for _, it := range items {
		if !it.Down {
			continue
		}
		h := healthView{Name: it.Name, Raw: it.Raw, Kind: it.Kind, Since: it.LastOK, Quiet: it.State == "quiet", Bound: s.sourceBound(it)}
		if h.Since.IsZero() {
			h.Since = it.LastFailed
		}
		out = append(out, h)
	}
	s.healthy.Lock()
	s.healthy.key, s.healthy.out = key, out
	s.healthy.Unlock()
	return out
}

// healthMost is how many of the sources down are named in the frame, one
// notice each; the others are counted.
const healthMost = 2

// healthLines are the first of the sources down, each as a sentence in
// language l, and how many more there are.
func (s *Server) healthLines(l string, hs []healthView) ([]template.HTML, int) {
	var out []template.HTML
	for _, h := range hs[:min(len(hs), healthMost)] {
		var name any = tr(l, h.Name)
		if h.Raw {
			name = asCode(h.Name)
		}
		since := h.Since.In(s.cfg.Loc).Format("2006-01-02 15:04")
		over := shownDur(h.Bound)
		switch {
		case h.Quiet && h.Kind == "history":
			out = append(out, trBDI(l, "The hourly runs haven't read Prometheus since %s (over %s): backtests and firings after it are missing.", since, over))
		case h.Quiet && h.Kind == "firings":
			out = append(out, trBDI(l, "Nothing has come in from %s since %s (over %s): firings after it are missing.", name, since, over))
		case h.Quiet && (h.Kind == "incidents" || h.Kind == "impact"):
			out = append(out, trBDI(l, "Nothing has come in from %s since %s (over %s): incidents after it are missing.", name, since, over))
		case h.Quiet:
			out = append(out, trBDI(l, "%s hasn't been read since %s (over %s): what it holds after that is missing.", name, since, over))
		case h.Kind == "history":
			out = append(out, trBDI(l, "The hourly runs have failed to read Prometheus since %s: backtests and firings after it are missing.", since))
		case h.Kind == "firings":
			out = append(out, trBDI(l, "%s has been down since %s: firings after it are missing.", name, since))
		default:
			out = append(out, trBDI(l, "%s has been down since %s: what it holds after that is missing.", name, since))
		}
	}
	return out, max(0, len(hs)-healthMost)
}
