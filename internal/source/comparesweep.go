package source

import (
	"context"
	"errors"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// CompareSweeps sweeps the rules a change tunes (--compare
// --sweep-changed): of the rules that differ, those that move their number,
// their "for" or both and nothing else of their condition, and those that
// move their keep_firing_for alone (verdict.Tunings), each swept as lapilli
// verdict --sweep sweeps a rule (replay.SweepRule; a keep_firing_for alone by
// its keeps alone), the rule after the change judged against the
// incidents the comparison was judged by, with the number and "for" it had
// before added so that the rule before is a row. It sets the comparison's
// Sweeps (verdict.Comparison.SetSweeps). gone and came are the rules that
// differ, before and after; o what the side after the change was judged by.
//
// pairs, when above 0, is how many pairs of numbers and "for"s are tried at
// most, all the rules together: it is shared among the rules swept, which
// are fewer when it is under two for each, and each keeps the pairs nearest
// its change. grid asks for every number with every "for" where a Grafana
// rule's sweep would try a cross (replay.SweepRule). done is false when ctx ran out, or a sweep failed, before
// every rule was swept; err says why when it failed.
func CompareSweeps(ctx context.Context, h replay.History, gone, came []rules.Rule, c *verdict.Comparison,
	o verdict.Options, step time.Duration, pairs int, grid bool) (done bool, err error) {
	if c.After == nil {
		c.SetSweeps(nil, 0, false)
		return true, nil
	}
	tuned, more := verdict.Tunings(gone, came)
	per := 0
	if pairs > 0 && len(tuned) > 0 {
		if n := pairs / 2; n < len(tuned) {
			more += len(tuned) - n
			tuned = tuned[:n]
		}
		if len(tuned) > 0 {
			per = pairs / len(tuned)
		}
	}
	var incs []incident.Incident
	for _, ir := range c.After.Incidents {
		incs = append(incs, ir.Incident)
	}
	// A rule no check foresaw stops the sweeping, not the server.
	defer func() {
		if v := recover(); v != nil {
			done, err = false, errors.New("a sweep failed")
		}
	}()
	var reps []*verdict.SweepReport
	for _, t := range tuned {
		before := t.Before
		in := verdict.SweepInput{Rule: t.Rule, Incidents: incs, Options: o, Before: &before, BeforeNumbers: t.BeforeNumbers, MaxPairs: per, Grid: grid, NoKeep: true}
		if t.Keep {
			// Only its keep_firing_for moved: swept by its keeps alone,
			// the keep before the change among them.
			keep := t.BeforeKeep
			in = verdict.SweepInput{Rule: t.Rule, Incidents: incs, Options: o, KeepOnly: true, BeforeKeep: &keep}
		}
		rep, err := replay.SweepRule(ctx, h, in, step)
		if err != nil {
			c.SetSweeps(reps, more+len(tuned)-len(reps), true)
			return false, err
		}
		reps = append(reps, rep)
		if ctx.Err() != nil {
			break
		}
	}
	// Rules not swept because time ran out are counted as those left out.
	cut := ctx.Err() != nil && len(reps) < len(tuned)
	if cut {
		more += len(tuned) - len(reps)
	}
	c.SetSweeps(reps, more, cut)
	return !cut, nil
}
