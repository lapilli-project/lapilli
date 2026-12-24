package replay

import (
	"context"
	"maps"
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

// A SearchCounter counts, asking nothing, what replays over [from, to] at
// step would search, rules added a few at a time and held to two caps:
// counting stops once it is past one, so that what it costs is bounded by the
// caps, not by the rules' intervals or the period.
type SearchCounter struct {
	from, to     time.Time
	step         time.Duration
	all, perRule int
	keys         map[searchKey]bool
}

// NewSearchCounter counts against all evaluations in all and perRule of one
// rule; math.MaxInt for no cap.
func NewSearchCounter(from, to time.Time, step time.Duration, all, perRule int) *SearchCounter {
	return &SearchCounter{from: from, to: to, step: step, all: all, perRule: perRule, keys: map[searchKey]bool{}}
}

// Count counts the replays of each of sets beside those kept, lined up as
// RunEach lines them up, and says which cap they would pass: a rule's own,
// looked at first, or the one over all. keep keeps them when they pass
// neither.
func (c *SearchCounter) Count(keep bool, sets ...[]rules.Rule) (overRule, overAll bool) {
	vs := make([][]Version, len(sets))
	for i, rs := range sets {
		vs[i] = []Version{{Rules: rs}}
	}
	one, s := onePlace(vs), NewSearches(nil, 0, 0, 0)
	var runs [][]stint
	for _, v := range vs {
		runs = append(runs, lineUp(v, one, c.from, c.to, c.step)...)
	}
	// A run past the cap over all is past it, whatever the others ask.
	stop := min(c.all, c.perRule)
	for _, run := range runs {
		n, ok := s.need(run, c.step, func(total int, _ searchKey) bool { return total <= stop })
		if ok && n.total > stop {
			return n.total > c.perRule, n.total <= c.perRule
		}
	}
	more := map[searchKey]bool{}
	for _, run := range runs {
		s.need(run, c.step, func(_ int, k searchKey) bool {
			if !c.keys[k] {
				more[k] = true
			}
			overAll = len(c.keys)+len(more) > c.all
			return !overAll
		})
		if overAll {
			return false, true
		}
	}
	if keep {
		maps.Copy(c.keys, more)
	}
	return false, false
}

// Len is how many evaluations are kept.
func (c *SearchCounter) Len() int { return len(c.keys) }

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
			n, ok := s.need(run, step, nil)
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
