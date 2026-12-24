package replay

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// Datadog's composite monitors: the states of the monitors they are built of,
// each replayed, brought together (docs/design/datadog.md, "Composites").

// trail is the states a group went through: each from its time to the next's.
type trail struct {
	labels map[string]string
	at     []stateAt
}

type stateAt struct {
	t     time.Time
	state monitorState
}

// note keeps a group's state from an evaluation on, where it is another.
func (mr *monitorRun) note(key string, g *monitorGroup, e time.Time, s monitorState) {
	if mr.trails == nil {
		return
	}
	tr := mr.trails[key]
	if tr == nil {
		tr = &trail{labels: g.labels}
		mr.trails[key] = tr
	}
	if n := len(tr.at); n > 0 && tr.at[n-1].state == s {
		return
	}
	tr.at = append(tr.at, stateAt{e, s})
	mr.held++
}

// composed is a group of a composite: its tags, and, by the steps of the
// query that are a monitor, the group of that monitor it goes by.
type composed struct {
	labels map[string]string
	of     []*trail
}

var errManyGroups = &notReplayed{"more than one group of a monitor it is built of matches one of another's, and which of them Datadog goes by isn't known"}

// broughtTogether are the groups of a composite's query, from those of each of its
// monitors: Datadog brings two together at a time, the groups the left one's,
// or the right one's where the left has none, and leaves out those the other
// doesn't have.
func broughtTogether(ctx context.Context, c *rules.Composite, runs []map[string]*trail) ([]composed, error) {
	type side struct {
		groups []composed
		keys   int
	}
	var stack []side
	for i, s := range c.Steps {
		switch s.Op {
		case "of":
			x := side{keys: len(c.Of[s.Of].Monitor.Query.By)}
			for _, k := range slices.Sorted(maps.Keys(runs[s.Of])) {
				tr := runs[s.Of][k]
				of := make([]*trail, len(c.Steps))
				of[i] = tr
				x.groups = append(x.groups, composed{tr.labels, of})
			}
			stack = append(stack, x)
		case "and", "or":
			a, b := stack[len(stack)-2], stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if a.keys == 0 {
				a, b = b, a
			}
			find := matching(b.groups, a.keys == b.keys)
			kept := a.groups[:0]
			for _, g := range a.groups {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				m, err := find(g.labels)
				if err != nil {
					return nil, err
				}
				if m == nil {
					continue
				}
				for j, tr := range m.of {
					if tr != nil {
						g.of[j] = tr
					}
				}
				kept = append(kept, g)
			}
			stack[len(stack)-1] = side{kept, a.keys}
		}
	}
	return stack[0].groups, nil
}

// matching finds, of groups, the one whose tags' values are all among those of
// another group's tags, whatever their keys, and no fewer when same: as Datadog
// matches them. A group without tags matches any.
func matching(groups []composed, same bool) func(map[string]string) (*composed, error) {
	if same {
		// Those with the very same values.
		values := func(labels map[string]string) string {
			return fmt.Sprintf("%q", slices.Compact(slices.Sorted(maps.Values(labels))))
		}
		by, many := map[string]*composed{}, map[string]bool{}
		for i, g := range groups {
			k := values(g.labels)
			many[k] = many[k] || by[k] != nil
			by[k] = &groups[i]
		}
		return func(labels map[string]string) (*composed, error) {
			k := values(labels)
			if many[k] {
				return nil, errManyGroups
			}
			return by[k], nil
		}
	}
	// Each is looked for by the value of its that the fewest have.
	n := map[string]int{}
	for _, g := range groups {
		for _, v := range g.labels {
			n[v]++
		}
	}
	by := map[string][]int{}
	var bare *composed
	for i, g := range groups {
		if len(g.labels) == 0 {
			bare = &groups[i]
			continue
		}
		rare := ""
		for _, v := range g.labels {
			if rare == "" || n[v] < n[rare] || n[v] == n[rare] && v < rare {
				rare = v
			}
		}
		by[rare] = append(by[rare], i)
	}
	within := func(a, b map[string]string) bool {
		for _, v := range a {
			if !slices.Contains(slices.Collect(maps.Values(b)), v) {
				return false
			}
		}
		return true
	}
	return func(labels map[string]string) (*composed, error) {
		found := bare
		vals := slices.Compact(slices.Sorted(maps.Values(labels)))
		for _, v := range vals {
			for _, i := range by[v] {
				if g := &groups[i]; within(g.labels, labels) {
					if found != nil {
						return nil, errManyGroups
					}
					found = g
				}
			}
		}
		return found, nil
	}
}

// compose is what a composite's query comes to of its monitors' states: OK, Alert
// for Alert or Warn, which fire alike, or No Data. Of && it is the least of them, of || the most, and !
// of anything but OK is OK, No Data among it, as an account had it.
func compose(steps []rules.StateStep, state func(step int) monitorState) monitorState {
	order := func(s monitorState) int { return slices.Index([]monitorState{stateOK, stateNoData, stateAlert}, s) }
	var stack []monitorState
	for i, s := range steps {
		n := len(stack)
		switch s.Op {
		case "of":
			x := state(i)
			if x == stateWarn {
				x = stateAlert
			}
			stack = append(stack, x)
		case "not":
			if stack[n-1] == stateOK {
				stack[n-1] = stateAlert
			} else {
				stack[n-1] = stateOK
			}
		default:
			a, b := stack[n-2], stack[n-1]
			if (s.Op == "and") == (order(b) < order(a)) {
				a = b
			}
			stack = append(stack[:n-2], a)
		}
	}
	return stack[0]
}

// compositeCondition is, of a composite, when each of its groups was firing in
// [from, to], as monitorCondition says it.
func compositeCondition(ctx context.Context, h History, r rules.Rule, from, to time.Time, warm bool) ([]prom.Series, error) {
	c := r.Monitor.Composite
	runs, held := make([]map[string]*trail, len(c.Of)), 0
	for i, of := range c.Of {
		// The same evaluations as the monitor's own replay, which asks the
		// same of Datadog. Its state goes on when the composite is new.
		mr, err := replayMonitor(ctx, h, of, from, to, false, true, true)
		if err != nil {
			return nil, err
		}
		runs[i] = mr.trails
		// All of them are held at once, and a step's for each time it is named.
		named := 0
		for _, s := range c.Steps {
			if s.Op == "of" && s.Of == i {
				named++
			}
		}
		for _, tr := range runs[i] {
			held += len(tr.at) + named*len(c.Steps)
		}
		if held > mr.maxHeld {
			return nil, &notReplayed{"the monitors it is built of change state more often, over their groups, than one rule is read with (--max-samples): replay a shorter range (--since), or with a larger --max-samples"}
		}
	}
	groups, err := broughtTogether(ctx, c, runs)
	if err != nil {
		return nil, err
	}
	first, last := monitorEvals(r.Monitor, from, to)
	var out []prom.Series
	for _, g := range groups {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if s := g.fire(r, first, last, warm, warm && firedBefore(ctx, r, g.labels, first)); len(s) > 0 {
			out = append(out, prom.Series{Labels: g.labels, Samples: s})
		}
	}
	return out, nil
}

// firedBefore says whether the replays before this one had a group firing up
// to first.
func firedBefore(ctx context.Context, r rules.Rule, group map[string]string, first time.Time) bool {
	for _, f := range firingOf(ctx, r.Name) {
		if f.Start.Before(first) && (f.End.IsZero() || f.End.After(first)) && maps.Equal(r.FiringLabels(group), f.Labels) {
			return true
		}
	}
	return false
}

// fire is a group's firings from first to last: a sample where each begins, and
// one that holds it to its last evaluation. Only OK ends one, as any monitor's:
// at No Data a composite that doesn't notify of it keeps its last state, and one
// that does goes to No Data, and neither has recovered. A group Datadog has let
// go of, a day without data, is held at its last state while the others fire. before says it fired
// before what is read of its monitors.
func (g composed) fire(r rules.Rule, first, last time.Time, warm, before bool) []prom.Sample {
	steps := r.Monitor.Composite.Steps
	var times []time.Time
	for _, tr := range g.of {
		if tr != nil {
			for _, a := range tr.at {
				times = append(times, a.t.Add(rules.CompositeLag))
			}
		}
	}
	if !warm {
		times = append(times, first)
	}
	slices.SortFunc(times, time.Time.Compare)
	times = slices.CompactFunc(times, time.Time.Equal)
	next := make([]int, len(steps))
	var out []prom.Sample
	firing, since := before, first
	end := func(at time.Time) { // the last evaluation it fired at
		if at.Before(first) || at.Before(since) {
			return
		}
		out = append(out, prom.Sample{T: since, V: 1})
		if at.After(since) {
			out = append(out, prom.Sample{T: at, V: heldSince})
		}
	}
	for _, t := range times {
		if t.After(last) {
			break
		}
		missing, gone := false, false
		s := compose(steps, func(i int) monitorState {
			at := g.of[i].at
			for next[i] < len(at) && !at[next[i]].t.Add(rules.CompositeLag).After(t) {
				next[i]++
			}
			switch n := next[i]; {
			case n == 0:
				missing = true // not there yet
				return stateNoData
			case at[n-1].state != stateGone:
				return at[n-1].state
			case n > 1:
				gone = true
				return at[n-2].state // as it was when Datadog let go of it
			default:
				gone = true
				return stateOK
			}
		})
		if missing {
			continue
		}
		if !warm && t.Before(first) {
			continue // it wasn't there
		}
		switch on := s == stateAlert; {
		case on && !firing && !gone: // a group let go of begins nothing
			firing, since = true, t
			if since.Before(first) {
				since = first
			}
		case s == stateOK && firing:
			end(t.Add(-rules.CompositeEvery))
			firing = false
		}
	}
	if firing {
		end(last)
	}
	return out
}
