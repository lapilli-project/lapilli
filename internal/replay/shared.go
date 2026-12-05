package replay

import (
	"context"
	"slices"
	"sync"
	"time"

	"lapilli.dev/internal/prom"
)

// request is one query over one chunk of the period, of one history: the
// Prometheus, or a Loki (src, as shared numbers them).
type request struct {
	src  int
	expr string
	// start and end are in milliseconds: a paired source's grid may be at
	// a half second (a 1.5s step), and its range with it.
	start, end int64
	// step is the step it is asked at, in nanoseconds: two requests that
	// differ by step alone are two (a paired source asks the same query
	// at its own step, not the replay's).
	step int64
}

// maxHeld is how many samples shared keeps for rules still to ask for them,
// about 300 MB; an answer that would go over it isn't kept, and is asked
// for again.
const maxHeld = 10_000_000

// shared lets rules that need the same query over the same day share one
// request. It is told beforehand who will ask for what, and keeps an
// answer only until the last of them has it.
type shared struct {
	h History
	// srcs are the histories the runs ask, numbered as their requests
	// say: h first, then each Loki; names name them as srcOf was told.
	srcs  []History
	names []string
	mu    sync.Mutex
	calls map[request]*call
	held  int
	// probes are the answers to whether a query returned anything in the
	// day before: asked once for every set of rules, and kept, as they
	// are a number or none.
	probes map[request]*call
}

type call struct {
	wanted int           // asks still to come
	done   chan struct{} // closed once series and err are set; nil until asked
	series []prom.Series
	err    error
	kept   int // samples held for later asks
}

func newShared(h History) *shared {
	return &shared{h: h, srcs: []History{h}, names: []string{""}, calls: map[request]*call{}, probes: map[request]*call{}}
}

// srcOf numbers the history named name, h: "" for s.h, otherwise the Loki
// rules naming it are replayed against.
func (s *shared) srcOf(name string, h History) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.Index(s.names, name); i >= 0 {
		return i
	}
	s.srcs, s.names = append(s.srcs, h), append(s.names, name)
	return len(s.srcs) - 1
}

// expect says that one run will ask h for these: reqs, numbered src.
func (s *shared) expect(h History, src int, reqs []request) *asker {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &asker{s: s, h: h, src: src, left: map[request]int{}}
	for _, r := range reqs {
		r.src = src
		c := s.calls[r]
		if c == nil {
			c = &call{}
			s.calls[r] = c
		}
		c.wanted++
		a.left[r]++
	}
	return a
}

// asker is one run's way to the shared answers, of the history its rule
// is replayed against, h.
type asker struct {
	s    *shared
	h    History
	src  int
	mu   sync.Mutex
	left map[request]int // expected and not yet asked for
	// sides are the askers of the Lokis the run's rule has queries on
	// beside its condition, by their data sources' uids.
	sides map[string]*asker
}

func (a *asker) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	r := request{a.src, expr, start.UnixMilli(), end.UnixMilli(), int64(step)}
	a.mu.Lock()
	planned := a.left[r] > 0
	if planned {
		a.left[r]--
	}
	a.mu.Unlock()
	if !planned {
		return a.h.QueryRange(ctx, expr, start, end, step)
	}
	return a.s.get(ctx, r, step)
}

// done gives up the asks the run expected but didn't make, as when it
// stopped at a query that failed.
func (a *asker) done() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for r, n := range a.left {
		for range n {
			a.s.mu.Lock()
			if c := a.s.calls[r]; c != nil {
				a.s.drop(r, c)
			}
			a.s.mu.Unlock()
		}
	}
	a.left = nil
	for _, side := range a.sides {
		side.done()
	}
}

// drop counts off one ask; the last lets the answer go. s.mu is held.
func (s *shared) drop(r request, c *call) {
	if c.wanted--; c.wanted == 0 {
		delete(s.calls, r)
		s.held -= c.kept
	}
}

func (s *shared) get(ctx context.Context, r request, step time.Duration) ([]prom.Series, error) {
	s.mu.Lock()
	h := s.srcs[r.src]
	c := s.calls[r]
	if c == nil { // let go to keep memory down: ask again
		s.mu.Unlock()
		return h.QueryRange(ctx, r.expr, time.UnixMilli(r.start), time.UnixMilli(r.end), step)
	}
	first := c.done == nil
	if first {
		c.done = make(chan struct{})
	}
	s.drop(r, c)
	s.mu.Unlock()
	if !first {
		select {
		case <-c.done:
			return c.series, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c.series, c.err = h.QueryRange(ctx, r.expr, time.UnixMilli(r.start), time.UnixMilli(r.end), step)
	close(c.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls[r] == c { // others will ask for it later
		n := 0
		for _, x := range c.series {
			n += len(x.Samples)
		}
		if s.held+n > maxHeld {
			delete(s.calls, r)
		} else {
			c.kept = n
			s.held += n
		}
	}
	return c.series, c.err
}

// probe asks a run's history for a probe over [from, at] every step, once
// for all the runs that share s.
func (a *asker) probe(ctx context.Context, expr string, from, at time.Time, step time.Duration) ([]prom.Series, error) {
	s := a.s
	r := request{a.src, expr, from.UnixMilli(), at.UnixMilli(), int64(step)}
	s.mu.Lock()
	c, asked := s.probes[r]
	if !asked {
		c = &call{done: make(chan struct{})}
		s.probes[r] = c
	}
	s.mu.Unlock()
	if asked {
		select {
		case <-c.done:
			return c.series, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c.series, c.err = a.h.QueryRange(ctx, expr, from, at, step)
	close(c.done)
	return c.series, c.err
}
