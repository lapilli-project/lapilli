package replay

import (
	"context"
	"time"

	"lapilli.dev/internal/rules"
)

// SearchCount counts, asking nothing, what replays of each of sets over
// [from, to] at step would search: all is the evaluations asked in all, one
// two sets ask alike counted once (--grafana-searches), and most those of
// the rule that asks the most (--grafana-searches-per-rule).
func SearchCount(sets [][]rules.Rule, from, to time.Time, step time.Duration) (all, most int) {
	keys, most := NewSearches(nil, 0, 0, 0).keys(sets, from, to, step)
	return len(keys), most
}

// Reserve takes from the cap of ctx's Searches the evaluations replays of
// sets over [from, to] will ask, before any is asked: what is asked beside
// them (a batch's check) can't then leave a later replay without its own.
func Reserve(ctx context.Context, sets [][]rules.Rule, from, to time.Time, step time.Duration) {
	s := searchesOf(ctx)
	if s == nil {
		return
	}
	keys, _ := s.keys(sets, from, to, step)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range keys {
		if !s.prepaid[k] && s.left > 0 {
			s.prepaid[k] = true
			s.left--
		}
	}
}

// keys are the evaluations not kept from before that replays of sets ask,
// lined up as RunEach lines them up, and the most any one rule asks.
func (s *Searches) keys(sets [][]rules.Rule, from, to time.Time, step time.Duration) (map[searchKey]bool, int) {
	vs := make([][]Version, len(sets))
	for i, rs := range sets {
		vs[i] = []Version{{Rules: rs}}
	}
	one, keys, most := onePlace(vs), map[searchKey]bool{}, 0
	for _, v := range vs {
		for _, run := range lineUp(v, one, from, to, step) {
			n, ok := s.need(run, step)
			if !ok {
				continue
			}
			most = max(most, n.total)
			for _, k := range n.ask {
				keys[k] = true
			}
		}
	}
	return keys, most
}

// SweepLongest are r with the longest "for", and with the longest
// keep_firing_for, a sweep of it tries at step: what looks back furthest, and
// so what a searched rule's sweep asks the most of.
func SweepLongest(r rules.Rule, step time.Duration) [][]rules.Rule {
	longFor, longKeep := r, r
	for _, d := range SweepFors(r, step) {
		longFor.For = max(longFor.For, d)
	}
	if r.KeepSettable() {
		for _, k := range keepsOf(r, nil, step) {
			longKeep.KeepFiringFor = max(longKeep.KeepFiringFor, k)
		}
	}
	return [][]rules.Rule{{longFor}, {longKeep}}
}
