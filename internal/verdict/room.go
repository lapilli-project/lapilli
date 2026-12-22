package verdict

import (
	"encoding/json"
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

// KeepSteps are the keep_firing_fors a person tries a rule's with, the
// shortest first: those tried for a rule that fires again soon after
// resolving. None is past an hour: an alert held longer doesn't resolve when
// it should.
var KeepSteps = []time.Duration{5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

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
	// Whole says every part of the room was worked out: the "for" and each
	// number looked at, read and replayed. A room of a run that was cut
	// short may hold some of them alone. Not in the JSON.
	Whole bool `json:"-"`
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
	// Capped says the "for" one step longer was past the longest this look
	// at room tries (RoomOptions.MaxFor), so that it wasn't tried: nothing is
	// known of how much longer the rule's "for" could be, and it is not
	// little room.
	Capped bool `json:"capped,omitempty"`
}

// RoomNumber is how far a rule's number could have gone.
type RoomNumber struct {
	Op    string  `json:"op"` // >, >= , < or <=
	Bound float64 `json:"bound"`
	// Of is the expression compared, cut short, when the rule's condition
	// compares more than one with a number.
	Of string `json:"of,omitempty"`
	// Unless says the number is on the right of unless.
	Unless bool `json:"unless,omitempty"`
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
	// Replayed says the number's values couldn't be read (a Grafana range's,
	// one on the right of unless): Next was replayed and NextCaught says
	// whether it still caught the incident, and Reached and Most were not
	// worked out, so they are not in the JSON.
	Replayed bool `json:"replayed,omitempty"`
}

// MarshalJSON leaves out what a replayed number didn't work out: no values
// were read, so it reached and could have been nothing.
func (n RoomNumber) MarshalJSON() ([]byte, error) {
	type plain RoomNumber
	if !n.Replayed {
		return json.Marshal(plain(n))
	}
	return json.Marshal(struct {
		Op         string  `json:"op"`
		Bound      float64 `json:"bound"`
		Of         string  `json:"of,omitempty"`
		Unless     bool    `json:"unless,omitempty"`
		Next       float64 `json:"next,omitempty"`
		NextCaught bool    `json:"next_caught"`
		Replayed   bool    `json:"replayed"`
	}{n.Op, n.Bound, n.Of, n.Unless, n.Next, n.NextCaught, true})
}

// Compared is the comparison as the rule makes it: "> 0.9", "errors > 0.9".
func (n RoomNumber) Compared() string {
	return ByValue{Op: n.Op, Bound: n.Bound, Of: n.Of, Unless: n.Unless}.Compared()
}

// MostCompared is the comparison with the strictest number.
func (n RoomNumber) MostCompared() string {
	return ByValue{Op: n.Op, Bound: n.Bound, Of: n.Of, Unless: n.Unless, New: n.Most}.Changed()
}

// NextCompared is the comparison with the number a fifth stricter.
func (n RoomNumber) NextCompared() string {
	return ByValue{Op: n.Op, Bound: n.Bound, Of: n.Of, Unless: n.Unless, New: n.Next}.Changed()
}

// Little is whether a number a fifth stricter would have lost the
// incident: as replayed when Next says it was, else by how far Most goes.
func (n RoomNumber) Little() bool {
	if n.Replayed {
		return !n.NextCaught
	}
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
func (n RoomNumber) None() bool { return !n.Replayed && n.Most == n.Bound }

// NextMissed is whether a number a fifth stricter was checked and missed
// the incident, though Most is as strict or stricter: a shorter change
// loses what a longer one keeps.
func (n RoomNumber) NextMissed() bool {
	if n.Replayed || n.Next == 0 || n.NextCaught || n.None() {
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
	if f.Capped {
		return false // not tried: nothing is known of it
	}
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

// roomCandidates is the most round numbers tried for one label set.
const roomCandidates = 200

// roomFirings is the most numbers fired, over every label set, for one
// number of one rule and one incident: a rule over many label sets stops
// there, with the most room found so far.
const roomFirings = 5000

// RoomBy is, of a rule whose condition compares a value with b, the
// strictest round number past b with which it would still have caught the
// incident, the others as they are, found by firing the values read as the
// replay fires them: the value at each evaluation, every apart, is in
// series, from start. Each round number a value reached (rules.Round of
// each value that holds with b, between start and the incident's end),
// strictest first, is fired with the rule's "for" and keep_firing_for, and
// the first that catches the incident, as Catches says, is the most. At most
// roomCandidates are tried for a label set: the strictest half, and the
// rest spread evenly over the others; b's own is always tried, last.
// Reached is what the value stayed past it for the "for" before that
// firing. ok is false when not even b's own catches it from these values.
// Of several label sets it keeps the one with the most room. The number a
// fifth stricter is fired the same way, as Next.
func RoomBy(in incident.Incident, series []prom.Series, r rules.Rule, b rules.Bound, start time.Time, every time.Duration, o Options) (labels map[string]string, n RoomNumber, ok bool) {
	if b.Value == 0 || math.IsNaN(b.Value) || math.IsInf(b.Value, 0) || every <= 0 || r.For < 0 || b.Unless {
		return nil, RoomNumber{}, false
	}
	to := in.EndOr(o.UnknownLen)
	wait := (r.For + every - 1) / every * every
	// The way past b the number goes: how much of the way from b to it.
	room := func(x RoomNumber) float64 { return math.Abs(x.Most - x.Bound) }
	type read struct {
		s   prom.Series
		smp []prom.Sample
	}
	var reads []read
	fired := 0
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
		// The round numbers the values reached, the strictest first.
		var cands []float64
		for _, x := range smp {
			if x.T.Before(start) || x.T.After(to) || !b.Holds(x.V) || math.IsInf(x.V, 0) {
				continue
			}
			c := rules.Round(x.V, b)
			if b.Above() && c < b.Value || !b.Above() && c > b.Value {
				c = b.Value // a coarse grid: no round number is stricter
			}
			cands = append(cands, c)
		}
		slices.Sort(cands)
		if b.Above() {
			slices.Reverse(cands)
		}
		cands = slices.Compact(cands)
		cands = slices.DeleteFunc(cands, func(c float64) bool { return c == b.Value })
		if len(cands) > roomCandidates {
			// The strictest half, and the rest spread evenly.
			keep := slices.Clone(cands[:roomCandidates/2])
			rest := cands[roomCandidates/2:]
			for i := range roomCandidates / 2 {
				keep = append(keep, rest[i*len(rest)/(roomCandidates/2)])
			}
			cands = keep
		}
		cands = append(cands, b.Value)
		for _, c := range cands {
			// One no stricter than the most found of another label set adds
			// nothing; and the firings tried are bounded over all of them.
			if ok && math.Abs(c-b.Value) <= room(n) || fired >= roomFirings {
				break
			}
			fired++
			f, fine := FirstCatch(in, firingWith(r, s, smp, rules.Bound{Op: b.Op, Value: c}, start, every), o)
			if !fine {
				continue
			}
			// What the value stayed past it, for the "for" before the firing.
			reached, seen := 0.0, false
			for _, x := range smp {
				if x.T.Before(f.Start.Add(-wait)) || x.T.After(f.Start) {
					continue
				}
				if !seen || b.Above() && x.V < reached || !b.Above() && x.V > reached {
					reached, seen = x.V, true
				}
			}
			if !seen {
				reached = c
			}
			if x := (RoomNumber{Op: b.Op, Bound: b.Value, Of: b.Of, Reached: reached, Most: c}); !ok || room(x) > room(n) {
				labels, n, ok = f.Labels, x, true
			}
			break
		}
	}
	if ok {
		// Room isn't monotonic: a number a fifth stricter is fired too, by each
		// label set, the others as they are.
		next, fine := b.StricterOK()
		if !fine {
			return nil, RoomNumber{}, false // none a float holds: left out
		}
		n.Next = next
		for _, rd := range reads {
			if _, fine := FirstCatch(in, firingWith(r, rd.s, rd.smp, rules.Bound{Op: b.Op, Value: n.Next}, start, every), o); fine {
				n.NextCaught = true
				break
			}
		}
		// It caught with that: the room is at least that far.
		if n.NextCaught && (b.Above() && n.Most < n.Next || !b.Above() && n.Most > n.Next) {
			n.Most = n.Next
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
