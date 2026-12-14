package serve

import (
	"context"
	"sync"
	"time"
)

// simTurns counts the named signals' asks on a simulated clock, with no
// real time in them: it moves only as a stand-in spends time of an ask's
// share on it, and an ask that spends more than its share ends, as at its
// deadline. So which signal is read, and which is missed, is the same on
// any machine.
type simTurns struct {
	mu sync.Mutex
	at time.Time
}

// simulate has s count its turns on a new simulated clock, forgetting what
// its first reads took on the real one, which would order the next round.
func simulate(s *Server) *simTurns {
	// Far ahead: nothing under an ask's context takes its deadline for past.
	c := &simTurns{at: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)}
	c.restart(s)
	return c
}

// restart has s forget its turns, as a process started again does.
func (c *simTurns) restart(s *Server) {
	s.turns = turns{clock: c.now, within: c.within}
}

func (c *simTurns) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

type simAskKey struct{}

// simAsk is the context of one ask: it has its share's deadline on the
// simulated clock, and ends when a stand-in spends past it.
type simAsk struct {
	context.Context
	deadline time.Time
	end      context.CancelFunc
	mu       sync.Mutex
	ranOut   bool
}

func (a *simAsk) Deadline() (time.Time, bool) { return a.deadline, true }

func (a *simAsk) Value(key any) any {
	if key == (simAskKey{}) {
		return a
	}
	return a.Context.Value(key)
}

func (a *simAsk) Err() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ranOut {
		return context.DeadlineExceeded
	}
	return a.Context.Err()
}

func (c *simTurns) within(parent context.Context, share time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	return &simAsk{Context: ctx, deadline: c.now().Add(share), end: cancel}, cancel
}

// never is the time an ask that isn't answered takes.
const never = time.Duration(1<<63 - 1)

// spend takes d of the share of ctx's ask: past what is left of it, the
// ask ends, having taken that. A read outside a turn takes nothing, and
// one of those never answered ends at once.
func (c *simTurns) spend(ctx context.Context, d time.Duration) error {
	a, ok := ctx.Value(simAskKey{}).(*simAsk)
	if !ok {
		if d == never {
			return context.DeadlineExceeded
		}
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if d != never && !c.at.Add(d).After(a.deadline) {
		c.at = c.at.Add(d)
		return nil
	}
	c.at = a.deadline
	a.mu.Lock()
	a.ranOut = true
	a.mu.Unlock()
	a.end()
	return context.DeadlineExceeded
}
