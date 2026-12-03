package serve

import (
	"context"
	"errors"
	"sync"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// triesAnHour are the proposals a reader may ask for in an hour that read
// the rules again (propose), made or refused: three times as many as they
// may make (ledger.ProposalsAnHour), with the agents acting for them. A
// refusal after the rules are read again (it has that for already, it
// isn't replayed, its history is too short to retire it) costs that read,
// of Grafana, a ruler or a cloud's alarms among them, and isn't a
// proposal the ledger counts. Kept in memory, a replica's own.
const triesAnHour = 3 * ledger.ProposalsAnHour

// errTooManyTries is a proposal asked for past triesAnHour.
var errTooManyTries = errors.New("you have asked for as many proposals in the last hour as anyone may, made or refused: try again later")

// errTooManyReplays is a compare, a test_expectation, a sweep or an
// incident's backtest asked for past triesAnHour, proposals and backtests again counted with them.
var errTooManyReplays = bad("you have asked for as many backtests in the last hour as anyone may: try again later")

// heldAnHour is how long a reader's backtests may have held the comparison
// and the heavy turn in the hour before: past it they wait, however few
// tries they have used.
const heldAnHour = 15 * time.Minute

// errHeldTooLong is a replay asked for by a reader whose backtests have held
// the turn for heldAnHour in the last hour.
var errHeldTooLong = bad("you have held backtests for as long as anyone may in the last hour: try again later")

// mayReplay is a sweep, an incident's backtest, or an agent's compare,
// test_expectation or propose_expectation, that a reader asks for (an
// agent's counted apart): a try of theirs, as backtesting a proposal again
// takes one, and the heavy turn, which done gives back. Each replays with
// Lapilli's access, and holds the one comparison while it does: how long
// done is called after is counted against the reader's heldAnHour, and a
// try that isn't used (the turn is busy) is given back.
func (s *Server) mayReplay(ctx context.Context, by string, agent bool) (done func(), err error) {
	now := s.tries.nowAt()
	if s.tries.heldOut(by, agent, now) {
		return nil, errHeldTooLong
	}
	if !s.tries.take(by, agent, now) {
		return nil, errTooManyReplays
	}
	give, err := s.busy(ctx)
	if err != nil {
		s.tries.give(by, agent)
		return nil, err
	}
	start := s.tries.nowAt()
	return func() {
		give()
		s.tries.hold(by, agent, start, s.tries.nowAt())
	}, nil
}

// refundBusy gives back the try of a replay that wasn't run because
// another comparison was (comparingBusy): it cost nothing to anyone.
func (s *Server) refundBusy(by string, agent bool, err error) {
	var b badRequest
	if errors.As(err, &b) && b.format == comparingBusy {
		s.tries.give(by, agent)
	}
}

// tries are, by reader, when each of their tries in the last hour was. An
// agent's are counted apart from the person's it acts for, so that an
// agent asking again and again uses up its own, not theirs; people who
// share a name ("anonymous", where no one is named) share theirs, as they
// share the twenty proposals an hour.
type tries struct {
	sync.Mutex
	at map[string][]time.Time
	// held is, by reader, how long each replay of theirs held the heavy
	// turn, and when it ended, in the last hour.
	held map[string][]heldFor
	// limit is how many an hour a reader may: triesAnHour when 0.
	limit int
	// clock is the time, time.Now when nil.
	clock func() time.Time
}

// heldFor is how long a replay held the heavy turn, ended at.
type heldFor struct {
	end time.Time
	d   time.Duration
}

// nowAt is the time now.
func (t *tries) nowAt() time.Time {
	if t.clock != nil {
		return t.clock()
	}
	return time.Now()
}

// hold counts a replay of who's (or who's agents') that held the heavy
// turn from start to end.
func (t *tries) hold(who string, agent bool, start, end time.Time) {
	t.Lock()
	defer t.Unlock()
	if t.held == nil {
		t.held = map[string][]heldFor{}
	}
	key := triesKey(who, agent)
	var kept []heldFor
	for _, h := range t.held[key] {
		if end.Sub(h.end) < time.Hour {
			kept = append(kept, h)
		}
	}
	t.held[key] = append(kept, heldFor{end: end, d: max(end.Sub(start), 0)})
	if len(t.held) > 1000 {
		for k, v := range t.held {
			if end.Sub(v[len(v)-1].end) >= time.Hour {
				delete(t.held, k)
			}
		}
	}
}

// heldOut reports whether who's (or who's agents') replays that ended in the
// hour before now held the heavy turn for heldAnHour or more.
func (t *tries) heldOut(who string, agent bool, now time.Time) bool {
	t.Lock()
	defer t.Unlock()
	var sum time.Duration
	for _, h := range t.held[triesKey(who, agent)] {
		if now.Sub(h.end) < time.Hour {
			sum += h.d
		}
	}
	return sum >= heldAnHour
}

// give takes back the latest try of who's (or who's agents'): one that
// wasn't used.
func (t *tries) give(who string, agent bool) {
	t.Lock()
	defer t.Unlock()
	key := triesKey(who, agent)
	if n := len(t.at[key]); n > 0 {
		t.at[key] = t.at[key][:n-1]
	}
}

// most is how many tries an hour a reader may.
func (t *tries) most() int {
	if t.limit > 0 {
		return t.limit
	}
	return triesAnHour
}

// triesKey is whose tries a try is: who's, or who's agents'.
func triesKey(who string, agent bool) string {
	if agent {
		return ledger.FoldName(who) + "\x00agent"
	}
	return ledger.FoldName(who)
}

// inHour are who's tries in the hour before now.
func (t *tries) inHour(key string, now time.Time) []time.Time {
	var kept []time.Time
	for _, x := range t.at[key] {
		if now.Sub(x) < time.Hour {
			kept = append(kept, x)
		}
	}
	return kept
}

// may reports whether who (or who's agents) may try now, counting nothing.
func (t *tries) may(who string, agent bool, now time.Time) bool {
	t.Lock()
	defer t.Unlock()
	return len(t.inHour(triesKey(who, agent), now)) < t.most()
}

// take counts a try of who's (or who's agents') at now, and reports
// whether they may: false, and nothing counted, past triesAnHour in the
// hour before now.
func (t *tries) take(who string, agent bool, now time.Time) bool {
	t.Lock()
	defer t.Unlock()
	if t.at == nil {
		t.at = map[string][]time.Time{}
	}
	key := triesKey(who, agent)
	kept := t.inHour(key, now)
	if len(kept) >= t.most() {
		t.at[key] = kept
		return false
	}
	t.at[key] = append(kept, now)
	if len(t.at) > 1000 {
		// Readers with none in the hour are forgotten, now and then.
		for k, v := range t.at {
			if now.Sub(v[len(v)-1]) >= time.Hour {
				delete(t.at, k)
			}
		}
	}
	return true
}

// mayPropose reports why a proposal by who (agent, for an agent acting for
// them) would be refused before anything is read for it: the ledger's
// (one unfinished for the rule, the hour's twenty) or the tries used up.
// propose asks it first; a bulk proposal, and the single form, before they
// wait for the heavy turn too, so that one refused waits for nothing.
func (s *Server) mayPropose(ctx context.Context, rule, by string, agent bool) error {
	// A team's editor, of their team's rules alone (bounds.go).
	if err := s.mayProposeHere(ctx, rule); err != nil {
		return err
	}
	return s.mayProposeBy(ctx, rule, by, agent)
}

// mayProposeAdd is mayPropose of a rule added: a team's editor's when the
// team its name and labels would give it is theirs (addOwners), as no rule
// in effect has its name for mayProposeHere to ask of.
func (s *Server) mayProposeAdd(ctx context.Context, a rules.Added, by string, agent bool) error {
	if _, err := s.addOwners(ctx, a.Alert, a.Labels); err != nil {
		return err
	}
	return s.mayProposeBy(ctx, a.Alert, by, agent)
}

// mayProposeBy is mayPropose past the team: the ledger's, and the tries.
func (s *Server) mayProposeBy(ctx context.Context, rule, by string, agent bool) error {
	if err := s.l.MayPropose(ctx, rule, by); err != nil {
		return err
	}
	if by != ledger.Proposer && !s.tries.may(by, agent, time.Now()) {
		return errTooManyTries
	}
	return nil
}
