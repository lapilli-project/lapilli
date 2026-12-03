package verdict

import (
	"maps"
	"math"
	"slices"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// ForSteps are the "for"s a person tries a rule's with, the shortest first:
// the longer "for"s tried for a noisy rule, and the steps room is measured
// against.
var ForSteps = []time.Duration{5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour}

// RoomLongest is the longest "for" room is looked at: a week.
const RoomLongest = 7 * 24 * time.Hour

// NextFor is the "for" one step longer than own: the next of ForSteps above
// it, or twice its own past the last.
func NextFor(own time.Duration) time.Duration {
	for _, d := range ForSteps {
		if d > own {
			return d
		}
	}
	return 2 * own
}

// Room is how much a rule that caught an incident could have changed and
// still caught it: the other side of a near miss. A rule is looked at by
// its "for" and by each of its numbers whose values can be read.
type Room struct {
	Incident string `json:"incident"`
	// Start is when that incident started: with its id, the one it is
	// about. Not in the JSON.
	Start  time.Time         `json:"-"`
	Rule   string            `json:"rule"`
	Labels map[string]string `json:"labels,omitempty"` // the alert's that caught it
	For    time.Duration     `json:"for_ns"`           // the rule's own
	// ByFor is the longest "for" that would still have caught it; nil when
	// that wasn't looked at.
	ByFor *RoomFor `json:"by_for,omitempty"`
	// ByNumber is, of each of the rule's numbers looked at, the strictest
	// round number that would still have caught it.
	ByNumber []RoomNumber `json:"by_number,omitempty"`
	// Little says a change Lapilli itself would try (a "for" one step
	// longer, a number a fifth stricter) would have lost the catch.
	Little bool `json:"little,omitempty"`
}

// RoomFor is how long a rule's "for" could have been.
type RoomFor struct {
	// Longest is the longest "for" that would still have caught the
	// incident: the rule's own, or more.
	Longest time.Duration `json:"longest_ns"`
	// Held and From are, of the stretch its condition held that Longest is
	// of, how long it held and when it began, from the incident's start;
	// Held is 0 when no stretch was found and Longest is the rule's own.
	Held time.Duration `json:"held_ns,omitempty"`
	From time.Duration `json:"from_ns,omitempty"`
	// Next is the "for" one step longer (NextFor, a week at most), whole
	// evaluations, and NextCaught whether the rule replayed with it still
	// caught the incident; Next is 0 when that wasn't checked. Room isn't
	// always monotonic: a longer "for" may catch what a shorter one misses.
	Next       time.Duration `json:"next_ns,omitempty"`
	NextCaught bool          `json:"next_caught"`
}

// RoomNumber is how far a rule's number could have gone.
type RoomNumber struct {
	Op    string  `json:"op"` // >, >= , < or <=
	Bound float64 `json:"bound"`
	// Of is the expression compared, cut short, when the rule's condition
	// compares more than one with a number.
	Of string `json:"of,omitempty"`
	// Reached is the most the value stayed past the number, long enough
	// for the rule's "for", while the incident could be caught.
	Reached float64 `json:"reached"`
	// Next is the round number a fifth stricter than Bound (the way it
	// holds less), and NextCaught whether the rule with it would still have
	// caught the incident; Next is 0 when that wasn't checked.
	Next       float64 `json:"next,omitempty"`
	NextCaught bool    `json:"next_caught"`
	// Most is the strictest round number that still catches it: Bound
	// itself when no stricter one does.
	Most float64 `json:"most"`
}

// Compared is the comparison as the rule makes it: "> 0.9", "errors > 0.9".
func (n RoomNumber) Compared() string { return ByValue{Op: n.Op, Bound: n.Bound, Of: n.Of}.Compared() }

// MostCompared is the comparison with the strictest number.
func (n RoomNumber) MostCompared() string {
	return ByValue{Op: n.Op, Bound: n.Bound, Of: n.Of, New: n.Most}.Changed()
}

// Little is whether a number a fifth stricter would have lost the
// incident: as replayed when Next says it was, else by how far Most goes.
func (n RoomNumber) Little() bool {
	if n.Next != 0 {
		return !n.NextCaught
	}
	// A fifth stricter, within the error of a float: 0.8 and 0.96 are a
	// fifth apart.
	tol := 1e-9 * math.Abs(n.Bound)
	if n.Op == ">" || n.Op == ">=" {
		return n.Most < n.Bound+NearBy*math.Abs(n.Bound)-tol
	}
	return n.Most > n.Bound-NearBy*math.Abs(n.Bound)+tol
}

// None is whether no stricter number would still have caught it.
func (n RoomNumber) None() bool { return n.Most == n.Bound }

// NextMissed is whether a number a fifth stricter was checked and missed
// the incident, though Most is as strict or stricter: a shorter change
// loses what a longer one keeps.
func (n RoomNumber) NextMissed() bool {
	if n.Next == 0 || n.NextCaught || n.None() {
		return false
	}
	if n.Op == ">" || n.Op == ">=" {
		return n.Most >= n.Next
	}
	return n.Most <= n.Next
}

// Little is whether a "for" one step longer would have lost the incident:
// as replayed when Next says it was, else by how long Longest is.
func (f RoomFor) Little(own time.Duration) bool {
	if f.Next != 0 {
		return !f.NextCaught
	}
	return f.Longest < min(NextFor(own), RoomLongest)
}

// None is whether no longer "for" than the rule's own would still have
// caught it.
func (f RoomFor) None(own time.Duration) bool { return f.Longest <= own }

// NextMissed is whether a "for" one step longer was checked and missed the
// incident, though Longest is as long or longer.
func (f RoomFor) NextMissed(own time.Duration) bool {
	return f.Next != 0 && !f.NextCaught && f.Longest >= f.Next && !f.None(own)
}

// Judge sets Little from what the room is by. It is true when any part of
// the room is little.
func (r *Room) Judge() {
	r.Little = r.ByFor != nil && r.ByFor.Little(r.For)
	for _, n := range r.ByNumber {
		r.Little = r.Little || n.Little()
	}
}

// Looked is whether the room says anything: it was looked at by its "for"
// or by a number.
func (r Room) Looked() bool { return r.ByFor != nil || len(r.ByNumber) > 0 }

// ForGuess is a "for" that might still have caught an incident, of one
// stretch the rule's condition held, and the labels of that stretch.
type ForGuess struct {
	Labels map[string]string
	RoomFor
}

// RoomOfFor finds, of the stretches a rule's condition held (firings with
// no "for") about the incident, like Nearly but not held to the rule's own
// "for", the longest "for" at most limit that each would have caught it
// with, longest first, each distinct "for" once. A stretch already holding
// where the history looked at begins (from) isn't counted: it began
// earlier, when isn't known, and a replay from there leaves it out. They are
// guesses to verify, by replaying the rule with each.
func RoomOfFor(in incident.Incident, held []firing.Firing, from time.Time, every, limit time.Duration, o Options) []ForGuess {
	var out []ForGuess
	for _, h := range held {
		if !h.Start.After(from) {
			continue
		}
		d, _, _, fine := longestFor(in, h, every, limit, o)
		if !fine || slices.ContainsFunc(out, func(g ForGuess) bool { return g.Longest == d }) {
			continue
		}
		out = append(out, ForGuess{h.Labels, RoomFor{Longest: d, Held: h.End.Sub(h.Start), From: h.Start.Sub(in.Start)}})
	}
	slices.SortStableFunc(out, func(a, b ForGuess) int { return int(b.Longest - a.Longest) })
	return out
}

// ForBack is the way back from a "for" that didn't catch the incident
// toward the rule's own: half of it, in whole evaluations; own when that
// would be no longer than it.
func ForBack(own, d, every time.Duration) time.Duration {
	if every <= 0 || d <= own {
		return own
	}
	return max(own, own+(d-own)/2/every*every)
}

// RoomBy is, of a rule whose condition compares a value with b, the
// strictest round number past b with which it would still have caught the
// incident, the others as they are: the value at each evaluation, every
// apart, is in series, from start. The most the value stayed past the
// number, for the rule's "for", while the incident could be caught, is
// Reached, and the round number it still meets is checked as near misses
// check theirs (the evaluations that hold with it fired with the rule's
// "for" and keep_firing_for, caught as Catches says); when it doesn't
// catch the incident, the way back to b is halved, each a round number,
// three times at most. ok is false when the rule's value never stayed past
// b long enough, or none of them catches it. Of several label sets it keeps
// the one with the most room.
func RoomBy(in incident.Incident, series []prom.Series, r rules.Rule, b rules.Bound, start time.Time, every time.Duration, o Options) (labels map[string]string, n RoomNumber, ok bool) {
	if b.Value == 0 || math.IsNaN(b.Value) || math.IsInf(b.Value, 0) || every <= 0 || r.For < 0 || b.Unless {
		return nil, RoomNumber{}, false
	}
	from, to := in.Start.Add(-o.LeadFor(r.Name, in)), in.EndOr(o.UnknownLen)
	k := int((r.For + every - 1) / every)
	span := time.Duration(k)*every + every/2
	// How far back an evaluation that holds is the same firing: the gap the
	// replay bridges, one evaluation and keep_firing_for in whole ones.
	reach := max(every+every/2, every+(r.KeepFiringFor+every-1)/every*every)
	type read struct {
		s   prom.Series
		smp []prom.Sample
	}
	var reads []read
	// The way past b the number goes: how much of the way from b to it.
	room := func(x RoomNumber) float64 { return math.Abs(x.Most - x.Bound) }
	for _, s := range series {
		l := maps.Clone(s.Labels)
		delete(l, "__name__")
		maps.Copy(l, r.AlertLabels())
		smp := slices.DeleteFunc(slices.Clone(s.Samples), func(x prom.Sample) bool { return math.IsNaN(x.V) })
		if about, _ := o.AboutBy(r.Name, l, in); len(smp) == 0 || !about {
			continue
		}
		foldRest(smp, b)
		reads = append(reads, read{s, smp})
		// Only a stretch whose firing would start at its end counts: the
		// evaluation before it doesn't meet the round number its level
		// meets, or there is a gap before it, or the series begins after the
		// history looked at does, when what came before it held nothing.
		counts := func(i int, level float64) bool {
			f := i - k
			nb := rules.Bound{Op: b.Op, Value: rules.Round(level, b)}
			// A firing goes on through a dip or a gap shorter than
			// keep_firing_for, which is no new firing: none of the evaluations
			// before it, within a gap, may hold with the number.
			j := f - 1
			for ; j >= 0 && smp[f].T.Sub(smp[j].T) <= reach; j-- {
				if nb.Holds(smp[j].V) {
					return false
				}
			}
			// Before the series begins nothing held, if it began after the
			// history looked at did; else it isn't known.
			return j >= 0 || smp[0].T.After(start)
		}
		reached, any := reachedOf(smp, b, k, span, from, to, counts)
		if !any || math.IsInf(reached, 0) || !b.Holds(reached) {
			continue
		}
		most := rules.Round(reached, b)
		if b.Above() && most < b.Value || !b.Above() && most > b.Value {
			most = b.Value // a coarse grid: no round number is stricter
		}
		var caught map[string]string
		for i := 0; ; i++ {
			if most == b.Value {
				// Its own number: the catch is the one it is known by.
				caught = l
				if f, fine := FirstCatch(in, firingWith(r, s, smp, rules.Bound{Op: b.Op, Value: b.Value}, start, every), o); fine {
					caught = f.Labels
				}
				break
			}
			f, fine := FirstCatch(in, firingWith(r, s, smp, rules.Bound{Op: b.Op, Value: most}, start, every), o)
			if fine {
				caught = f.Labels
				break
			}
			if i == 3 {
				most = b.Value // known to catch
				continue
			}
			back := rules.Round((most+b.Value)/2, b)
			if b.Above() && back <= b.Value || !b.Above() && back >= b.Value {
				back = b.Value
			}
			most = back
		}
		if x := (RoomNumber{Op: b.Op, Bound: b.Value, Of: b.Of, Reached: reached, Most: most}); !ok || room(x) > room(n) {
			labels, n, ok = caught, x, true
		}
	}
	if ok {
		// Room isn't monotonic: a number a fifth stricter is replayed too, by
		// each label set, the others as they are.
		n.Next = b.Stricter()
		for _, rd := range reads {
			if _, fine := FirstCatch(in, firingWith(r, rd.s, rd.smp, rules.Bound{Op: b.Op, Value: n.Next}, start, every), o); fine {
				n.NextCaught = true
				break
			}
		}
	}
	return labels, n, ok
}

// Barely reports whether the incident was caught barely: each rule that
// caught it, other than noisy rules, was looked at and has little room, and
// at least one rule that isn't noisy caught it. One caught also by a rule
// that wasn't looked at, or by one with room, isn't: it may well be caught
// after a small change.
func (r *Report) Barely(in IncidentResult) bool {
	any := false
	for _, c := range in.CaughtBy {
		if c.Noisy {
			continue
		}
		any = true
		little := false
		for _, rm := range r.Rooms {
			if rm.Incident == in.ID && rm.Start.Equal(in.Start) && rm.Rule == c.Rule && rm.Looked() {
				little = rm.Little
				break
			}
		}
		if !little {
			return false
		}
	}
	return any
}

// RoomsBarely are the rooms of the incidents caught barely, each rule's, in
// the order they are kept.
func (r *Report) RoomsBarely() []Room {
	var out []Room
	for _, in := range r.Incidents {
		if !r.Barely(in) {
			continue
		}
		for _, rm := range r.Rooms {
			if rm.Incident == in.ID && rm.Start.Equal(in.Start) && rm.Looked() && slices.ContainsFunc(in.CaughtBy, func(c Catch) bool { return c.Rule == rm.Rule }) {
				out = append(out, rm)
			}
		}
	}
	return out
}
