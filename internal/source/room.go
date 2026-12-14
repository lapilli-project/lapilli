package source

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// How much room is looked at: the caught incidents, the rules that caught
// each, and the questions asked of the history in all.
const (
	roomIncidents = 20
	roomEach      = 5
)

// roomHeldMost is the most replays of one window kept at once, each with its
// own "for": someone who writes incidents chooses how many "for"s are tried
// in a window, so a few are kept, the least lately used going first, and one
// dropped is replayed again if it is asked for again.
const roomHeldMost = 6

// roomHeld is called, when not nil, with how many replays of a window are
// held after one is kept: a test counts them.
var roomHeld func(n int)

// replays are the firings of a rule replayed with each "for" tried in one
// window, roomHeldMost at most.
type replays struct {
	by    map[time.Duration][]firing.Firing
	order []time.Duration // the least lately used first
}

func (c *replays) get(d time.Duration) ([]firing.Firing, bool) {
	fs, ok := c.by[d]
	if ok {
		i := slices.Index(c.order, d)
		c.order = append(slices.Delete(c.order, i, i+1), d)
	}
	return fs, ok
}

func (c *replays) put(d time.Duration, fs []firing.Firing) {
	if c.by == nil {
		c.by = map[time.Duration][]firing.Firing{}
	}
	if _, ok := c.by[d]; !ok {
		for len(c.order) >= roomHeldMost {
			delete(c.by, c.order[0])
			c.order[0] = 0
			c.order = c.order[1:]
		}
		c.order = append(c.order, d)
	}
	c.by[d] = fs
	if roomHeld != nil {
		roomHeld(len(c.by))
	}
}

// roomAsks is the most questions asked of the history in all: 2000, a
// variable only so that a test can lower it.
var roomAsks int64 = 2000

// roomNumbersOf are the numbers of a rule's condition whose room is looked
// at (the first few near misses look at, none of nothing), by how: read are
// those near misses look at whose values can be read, not on the right of
// unless and not a range's; replayed, the rest: one on the right of unless,
// one of a set operation that doesn't return the values it compares, a
// range's, whose room is replayed, not read: the rule with the number a fifth
// stricter, caught or not. RoomsOf looks at no other, and RoomCost counts
// no other.
func roomNumbersOf(r rules.Rule) (read, replayed []rules.Bound) {
	for _, b := range nearBounds(r) {
		if b.Values && !b.Unless && b.Rest == nil {
			read = append(read, b)
		} else {
			replayed = append(replayed, b)
		}
	}
	return read, replayed
}

// RoomCost is how many replays of the rule's condition RoomsOf looks at a
// rule's room with, which count toward the rules a backtest replays: the
// rule, and one for each of its numbers it reads or replays. A caller that
// counts them counts as RoomsOf looks.
func RoomCost(r rules.Rule) int {
	read, replayed := roomNumbersOf(r)
	return 1 + len(read) + len(replayed)
}

// RoomLookedAt are the incidents of rep Rooms looks at: the first twenty
// that a rule that isn't noisy caught.
func RoomLookedAt(rep *verdict.Report) []verdict.IncidentResult { return roomLookedAt(rep, nil) }

// roomLookedAt is RoomLookedAt of the rules in only alone, when it isn't
// nil.
func roomLookedAt(rep *verdict.Report, only map[string]bool) []verdict.IncidentResult {
	var out []verdict.IncidentResult
	for _, ir := range rep.Incidents {
		if len(out) < roomIncidents && slices.ContainsFunc(ir.CaughtBy, func(c verdict.Catch) bool { return !c.Noisy && (only == nil || only[c.Rule]) }) {
			out = append(out, ir)
		}
	}
	return out
}

// RoomPair is a rule and an incident, by its id and start.
type RoomPair struct {
	ID    string
	Start time.Time
	Rule  string
}

// roomCatchers are the first few rules that aren't noisy that caught an
// incident, of those in only when it isn't nil.
func roomCatchers(ir verdict.IncidentResult, only map[string]bool) []string {
	var catchers []string
	for _, c := range ir.CaughtBy {
		if !c.Noisy && (only == nil || only[c.Rule]) && !slices.Contains(catchers, c.Rule) && len(catchers) < roomEach {
			catchers = append(catchers, c.Rule)
		}
	}
	return catchers
}

// RoomOptions narrow what RoomsOf looks at.
type RoomOptions struct {
	// Only are the rules looked at; nil, every rule.
	Only map[string]bool
	// Pairs, when not nil, are the incidents and rules looked at, and no
	// others: a rule is looked at only for an incident it has a pair with,
	// as the side after a change picked them for the side before it.
	Pairs map[RoomPair]bool
	// Incidents are the incidents looked at, of rep, in place of the first
	// twenty a rule looked at caught; nil, those.
	Incidents []verdict.IncidentResult
	// MaxFor, when not 0, is the longest "for" a rule is replayed with: a
	// rule whose next step would be longer isn't asked the history for any
	// longer one, and has none longer.
	MaxFor time.Duration
}

// roomKey says which incident, and which rule, a room is of: two incidents
// may share an id.
type roomKey struct {
	id    string
	start time.Time
	rule  string
}

// Rooms looks, for each of the first incidents of rep that a rule that
// isn't noisy caught (RoomLookedAt), at how much each of the first few such
// rules that caught it could have changed and still caught it: the other
// side of NearMisses. By its "for", the longest, in whole evaluations and a
// week at most, that would still have caught it; by each of its numbers
// whose values the history returns (up to four, not on the right of
// unless, not a range's), the strictest round number that would. Each is
// checked by replaying the rule with it, the way back to the rule's own
// halved three times at most when that doesn't catch the incident.
//
// A rule is passed over that is noisy, couldn't be replayed or was judged
// from its history, has a "for" over
// a week, shares its name with another, or whose alerts' labels disagree
// with the incident's and that the incident doesn't list (About): what it
// caught is then without a room. versions are the rules as they stood, in
// order; an incident is looked at against the version in effect when it
// started. done is false when not every incident was looked at, for the
// bounds, ctx running out or a question failing; err says which of the last
// two it was.
func Rooms(ctx context.Context, h replay.History, versions []replay.Version, rep *verdict.Report,
	o verdict.Options, step time.Duration, parallel int) (out []verdict.Room, done bool, err error) {
	return RoomsOf(ctx, h, versions, rep, o, step, parallel, RoomOptions{})
}

// RoomsOf is Rooms of the rules and incidents ro says.
func RoomsOf(ctx context.Context, h replay.History, versions []replay.Version, rep *verdict.Report,
	o verdict.Options, step time.Duration, parallel int, ro RoomOptions) (out []verdict.Room, done bool, err error) {
	// A rule no check foresaw stops the looking, not the server.
	defer func() {
		if v := recover(); v != nil {
			out, done, err = []verdict.Room{}, false, fmt.Errorf("looking at room: %v", v)
		}
	}()
	results := map[string]verdict.RuleResult{}
	for _, rr := range rep.Rules {
		results[rr.Rule] = rr
	}
	type job struct {
		rule rules.Rule
		incs []incident.Incident
	}
	jobs := map[string]*job{}
	var keys []string
	order := map[roomKey]int{}
	for i, ir := range rep.Incidents {
		order[roomKey{ir.ID, ir.Start, ""}] = i
	}
	looked := ro.Incidents
	if looked == nil {
		looked = roomLookedAt(rep, ro.Only)
	}
	for _, ir := range looked {
		if len(versions) == 0 {
			break
		}
		if ctx.Err() != nil {
			return []verdict.Room{}, false, ctx.Err()
		}
		// The first version stands for the time before it too.
		v := 0
		for i, ver := range versions {
			if !ver.From.After(ir.Start) {
				v = i
			}
		}
		rs := versions[v].Rules
		named := map[string]int{}
		for _, r := range rs {
			named[r.Name]++
		}
		// The first few rules that aren't noisy that caught it.
		catchers := roomCatchers(ir, ro.Only)
		if ro.Pairs != nil {
			catchers = slices.DeleteFunc(catchers, func(r string) bool { return !ro.Pairs[RoomPair{ir.ID, ir.Start, r}] })
		}
		for _, r := range rs {
			rr, ok := results[r.Name]
			switch {
			case !slices.Contains(catchers, r.Name),
				r.For < 0, r.For > verdict.RoomLongest,
				r.Unsupported != "" || !ok || rr.Noisy || rr.Unsupported != "" || rr.Source != "" || named[r.Name] > 1,
				!o.About(r.Name, r.AlertLabels(), ir.Incident):
				continue
			}
			k := r.Name + "\x00" + r.Key()
			if jobs[k] == nil {
				jobs[k] = &job{rule: r}
				keys = append(keys, k)
			}
			jobs[k].incs = append(jobs[k].incs, ir.Incident)
		}
	}
	out = []verdict.Room{}
	if len(keys) == 0 {
		return out, true, nil // nothing to look at, however little time is left
	}

	var mu sync.Mutex
	rooms := map[roomKey]*verdict.Room{}
	var failed error
	fail := func(err error) {
		mu.Lock()
		if failed == nil {
			failed = err
		}
		mu.Unlock()
	}
	room := func(in incident.Incident, r rules.Rule, f func(*verdict.Room)) {
		mu.Lock()
		defer mu.Unlock()
		k := roomKey{in.ID, in.Start, r.Name}
		rm := rooms[k]
		if rm == nil {
			rm = &verdict.Room{Incident: in.ID, Start: in.Start, Rule: r.Name, For: r.For}
			rooms[k] = rm
		}
		f(rm)
	}
	st := replay.Begin(ctx, "looking at how much room the catches had", "questions", int(roomAsks), true)
	asked := &st.Done
	ask := func() bool { return ctx.Err() == nil && asked.Add(1) <= roomAsks }
	work := make(chan *job)
	var wg sync.WaitGroup
	for range max(1, parallel) {
		wg.Go(func() {
			defer func() {
				if v := recover(); v != nil {
					fail(fmt.Errorf("looking at room: %v", v))
					for range work {
					}
				}
			}()
			for j := range work {
				every := replay.Every(j.rule, step)
				wait := (j.rule.For + every - 1) / every * every
				// As near misses ask: from long enough before the incident that
				// a firing kept on through a dip is seen to start then.
				margin := wait + 2*every + min(j.rule.KeepFiringFor, 24*time.Hour)
				for _, w := range windows(j.incs, margin, step, o) {
					stop := false
					// A Datadog monitor has no "for": its room is its number's alone.
					if j.rule.Monitor == nil {
						if !ask() {
							break
						}
						held, err := replay.Held(ctx, h, j.rule, w.from, w.to, step)
						if err != nil {
							fail(err)
							break
						}
						// Replayed with each "for" tried, once for all the incidents, a few
						// held at a time.
						var fired replays
						for _, in := range w.incs {
							// Each stretch's longest "for", the longest first, is checked by
							// replaying the rule with it: four at most, then the way back
							// from the longest, halved, to the rule's own.
							// With a cap, a "for" past it isn't asked of the history.
							capped := ro.MaxFor > 0 && min(verdict.NextFor(j.rule.For), verdict.RoomLongest) > ro.MaxFor
							var guesses []verdict.ForGuess
							if !capped {
								guesses = verdict.RoomOfFor(in, held, w.from, every, verdict.RoomLongest, o)
							}
							replayed := func(d time.Duration) (fs []firing.Firing, ok bool) {
								if fs, seen := fired.get(d); seen {
									return fs, true
								}
								if !ask() {
									stop = true
									return nil, false
								}
								r := j.rule
								r.For = d
								var err error
								if _, fs, err = replay.Fired(ctx, h, r, w.from, w.to, step); err != nil {
									fail(err)
									stop = true
									return nil, false
								}
								fired.put(d, fs)
								return fs, true
							}
							var best *verdict.ForGuess
							var caught map[string]string
							try := guesses[:0:0]
							for _, g := range guesses {
								if g.Longest > j.rule.For {
									try = append(try, g)
								}
							}
							for i := 0; best == nil && i < min(len(try), 4) && !stop; i++ {
								if fs, ok := replayed(try[i].Longest); ok {
									if c, yes := verdict.FirstCatch(in, fs, o); yes {
										best, caught = &try[i], c.Labels
									}
								}
							}
							if best == nil && len(try) > 0 && !stop {
								d := try[0].Longest
								for i := 0; best == nil && i < 3 && !stop; i++ {
									if d = verdict.ForBack(j.rule.For, d, every); d <= j.rule.For {
										break
									}
									if fs, ok := replayed(d); ok {
										if c, yes := verdict.FirstCatch(in, fs, o); yes {
											g := try[0]
											g.Longest = d
											best, caught = &g, c.Labels
										}
									}
								}
							}
							if stop {
								break
							}
							f := verdict.RoomFor{Longest: j.rule.For}
							if best != nil {
								f = best.RoomFor
							} else if fs, ok := replayed(j.rule.For); ok {
								// The rule's own "for": the catch it is known by.
								if c, yes := verdict.FirstCatch(in, fs, o); yes {
									caught = c.Labels
									// Of the stretch it fired at the end of the wait.
									for _, h := range held {
										if h.Start.Equal(c.Start.Add(-wait)) {
											f.Held, f.From = h.End.Sub(h.Start), h.Start.Sub(in.Start)
										}
									}
								}
							}
							// Room isn't monotonic: the "for" one step longer, in whole
							// evaluations, is replayed too, and may miss what a longer one
							// catches.
							if capped {
								// Not tried: the rule's own is all that was looked at, and
								// nothing is known of a longer one.
								f = verdict.RoomFor{Longest: j.rule.For, Capped: true}
							} else {
								f.Next = (min(verdict.NextFor(j.rule.For), verdict.RoomLongest) + every - 1) / every * every
								if fs, ok := replayed(f.Next); ok {
									_, f.NextCaught = verdict.FirstCatch(in, fs, o)
								}
							}
							if stop {
								break
							}
							// It caught with that: the room is at least that long.
							if f.NextCaught {
								f.Longest = max(f.Longest, f.Next)
							}
							room(in, j.rule, func(rm *verdict.Room) {
								rm.ByFor = &f
								if rm.Labels == nil {
									rm.Labels = caught
								}
							})
						}
						if stop {
							break
						}
					}
					read, replayed := roomNumbersOf(j.rule)
					for _, b := range read {
						if !ask() {
							stop = true
							break
						}
						values, err := replay.Values(ctx, h, j.rule, b, w.from, w.to, step)
						if err != nil {
							fail(err)
							stop = true
							break
						}
						for _, in := range w.incs {
							if labels, n, ok := verdict.RoomBy(in, values, j.rule, b, w.from, every, o); ok {
								room(in, j.rule, func(rm *verdict.Room) {
									rm.ByNumber = append(rm.ByNumber, n)
									if rm.Labels == nil {
										rm.Labels = labels
									}
								})
							}
						}
					}
					if stop {
						break
					}
					// A number whose values can't be read has no stricter number to
					// find: the rule with it a fifth stricter is replayed once, for
					// all the incidents of the window.
					for _, b := range replayed {
						next, ok := b.StricterOK()
						if !ok {
							continue // none a float holds: left out, not looked at
						}
						if !ask() {
							stop = true
							break
						}
						_, fs, err := replay.Fired(ctx, h, j.rule.WithBound(b, next), w.from, w.to, step)
						if err != nil {
							fail(err)
							stop = true
							break
						}
						for _, in := range w.incs {
							_, caught := verdict.FirstCatch(in, fs, o)
							room(in, j.rule, func(rm *verdict.Room) {
								rm.ByNumber = append(rm.ByNumber, verdict.RoomNumber{Op: b.Op, Bound: b.Value, Of: b.Of, Unless: b.Unless,
									Next: next, NextCaught: caught, Replayed: true})
							})
						}
					}
					if stop {
						break
					}
					// Every part of each room of the window was worked out.
					for _, in := range w.incs {
						room(in, j.rule, func(rm *verdict.Room) { rm.Whole = true })
					}
				}
			}
		})
	}
	unsent := false
	for _, k := range keys {
		if ctx.Err() != nil || asked.Load() >= roomAsks {
			unsent = true
			break
		}
		work <- jobs[k]
	}
	close(work)
	wg.Wait()
	if failed == nil {
		failed = ctx.Err()
	}
	done = failed == nil && asked.Load() <= roomAsks && !unsent

	for _, rm := range rooms {
		rm.Judge()
		out = append(out, *rm)
	}
	// The incidents' order, then the rules'.
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if ox, oy := order[roomKey{x.Incident, x.Start, ""}], order[roomKey{y.Incident, y.Start, ""}]; ox != oy {
			return ox < oy
		}
		return x.Rule < y.Rule
	})
	return out, done, failed
}

// CompareRooms looks at the room of the rules that differ in a comparison
// (--compare --room): of the first twenty incidents a rule that differs
// (changed or added) catches after the change, five such rules for each,
// the room of those rules on the side after the change (versions after,
// judged with oa), and the room of exactly the same rules for the same
// incidents on the side before it (versions before, judged with ob). Each
// side has the bounds Rooms has. It sets the comparison's Rooms
// (verdict.Comparison.SetRooms), cut when either side wasn't looked at
// fully, the side before apart: a rule that caught before and has no room
// there isn't then known to have had none. done is false then, and err says
// why when a question failed or ctx ran out.
func CompareRooms(ctx context.Context, h replay.History, before, after []replay.Version, c *verdict.Comparison,
	ob, oa verdict.Options, step time.Duration, parallel int) (done bool, err error) {
	if c.Before == nil || c.After == nil {
		c.SetRooms(nil, nil, false, false)
		return true, nil
	}
	only := map[string]bool{}
	for _, rc := range c.Rules {
		if rc.After != nil {
			only[rc.Rule] = true
		}
	}
	// The incidents of the side after the change, and the same ones of the
	// side before it: both were judged against the same incidents.
	picked := roomLookedAt(c.After, only)
	was := []verdict.IncidentResult{}
	pairs := map[RoomPair]bool{}
	for _, ir := range picked {
		for _, r := range roomCatchers(ir, only) {
			pairs[RoomPair{ir.ID, ir.Start, r}] = true
		}
		if i := slices.IndexFunc(c.Before.Incidents, func(b verdict.IncidentResult) bool { return b.ID == ir.ID && b.Start.Equal(ir.Start) }); i >= 0 {
			was = append(was, c.Before.Incidents[i])
		}
	}
	if picked == nil {
		picked = []verdict.IncidentResult{}
	}
	now, doneNow, errNow := RoomsOf(ctx, h, after, c.After, oa, step, parallel, RoomOptions{Only: only, Incidents: picked})
	prior, doneThen, errThen := RoomsOf(ctx, h, before, c.Before, ob, step, parallel, RoomOptions{Only: only, Incidents: was, Pairs: pairs})
	c.SetRooms(prior, now, !doneNow, !doneThen)
	return doneNow && doneThen, cmpErr(errNow, errThen)
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}
