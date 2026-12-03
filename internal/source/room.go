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

// roomAsks is the most questions asked of the history in all: 2000, a
// variable only so that a test can lower it.
var roomAsks int64 = 2000

// roomBounds are the numbers of a rule's condition whose room is looked at:
// those near misses look at whose values can be read, not on the right of
// unless and not a range's.
func roomBounds(r rules.Rule) []rules.Bound {
	return slices.DeleteFunc(nearBounds(r), func(b rules.Bound) bool { return !b.Values || b.Unless || b.Rest != nil })
}

// RoomLookedAt are the incidents of rep Rooms looks at: the first twenty
// that a rule that isn't noisy caught.
func RoomLookedAt(rep *verdict.Report) []verdict.IncidentResult {
	var out []verdict.IncidentResult
	for _, ir := range rep.Incidents {
		if len(out) < roomIncidents && slices.ContainsFunc(ir.CaughtBy, func(c verdict.Catch) bool { return !c.Noisy }) {
			out = append(out, ir)
		}
	}
	return out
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
	for _, ir := range RoomLookedAt(rep) {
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
		var catchers []string
		for _, c := range ir.CaughtBy {
			if !c.Noisy && !slices.Contains(catchers, c.Rule) && len(catchers) < roomEach {
				catchers = append(catchers, c.Rule)
			}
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
					if !ask() {
						break
					}
					held, err := replay.Held(ctx, h, j.rule, w.from, w.to, step)
					if err != nil {
						fail(err)
						break
					}
					// Replayed with each "for" tried, once for all the incidents.
					fired := map[time.Duration][]firing.Firing{}
					stop := false
					for _, in := range w.incs {
						// Each stretch's longest "for", the longest first, is checked by
						// replaying the rule with it: four at most, then the way back
						// from the longest, halved, to the rule's own.
						guesses := verdict.RoomOfFor(in, held, w.from, every, verdict.RoomLongest, o)
						replayed := func(d time.Duration) (fs []firing.Firing, ok bool) {
							if fs, seen := fired[d]; seen {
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
							fired[d] = fs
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
						f.Next = (min(verdict.NextFor(j.rule.For), verdict.RoomLongest) + every - 1) / every * every
						if fs, ok := replayed(f.Next); ok {
							_, f.NextCaught = verdict.FirstCatch(in, fs, o)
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
					for _, b := range roomBounds(j.rule) {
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
