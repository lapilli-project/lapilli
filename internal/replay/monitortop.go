package replay

import (
	"cmp"
	"math"
	"slices"
	"time"

	"lapilli.dev/internal/rules"
)

// topRun is one top() of a monitor's query: of the metric at of, the groups that
// are among the first at the evaluation at at. The others have no value then, as
// if they hadn't reported (docs/design/datadog.md, "The top groups").
type topRun struct {
	rules.MathStep
	of int
	at time.Time
	in map[string]bool
}

// among are the keys of the groups that are among s's at the evaluation at e,
// whose window is from start to end. Of groups that come to the same, which
// Datadog takes isn't known: here it is the first by their keys.
func (x *mathRun) among(s *topRun, e, start, end time.Time) map[string]bool {
	if s.in != nil && s.at.Equal(e) {
		return s.in
	}
	type ranked struct {
		key string
		v   float64
	}
	q := x.of[s.of]
	start, end = s.stretch(q, start, end)
	var all []ranked
	for k, g := range q.groups {
		g.bring(q, e)
		if v, ok := x.ranks(s, q, g, start, end); ok {
			all = append(all, ranked{k, v})
		}
	}
	slices.SortFunc(all, func(a, b ranked) int {
		by := cmp.Compare(b.v, a.v)
		if s.Asc {
			by = -by
		}
		return cmp.Or(by, cmp.Compare(a.key, b.key))
	})
	s.at, s.in = e, map[string]bool{}
	for _, r := range all[:min(len(all), int(s.N))] {
		s.in[r.key] = true
	}
	return s.in
}

// topsBack and topsOn are how much more than its window a top() of a metric at
// another time ranks the groups by: Datadog reads that much more of it, and
// ranks them before it cuts it to the window.
const (
	topsBack = 5 * time.Minute
	topsOn   = time.Minute
)

// stretch is what of the window from start to end, or about it, the groups are
// ranked by: of an .as_count() the window. Where the time shift is around the
// top(), and what it reads for the window comes up to what it reads for the
// time before, a group is ranked by what the two have in common.
func (s *topRun) stretch(q *measuredRun, start, end time.Time) (time.Time, time.Time) {
	if q.Ago == 0 || q.Mod == "as_count" {
		return start, end
	}
	if s.Ago > 0 && s.Ago < end.Sub(start)+topsOn {
		start = start.Add(s.Ago)
	} else {
		start = start.Add(-topsBack)
	}
	if q.Roll != nil {
		// From a minute's start, to a minute after the second an account
		// evaluates it at.
		return start, end.Add(knowsRolled)
	}
	return start, end.Add(topsOn)
}

// topsShifted reports whether a top() may rank by what is before its window.
func (x *mathRun) topsShifted() bool {
	return slices.ContainsFunc(x.tops, func(s *topRun) bool { return x.of[s.of].Ago > 0 })
}

// ranks is what g is ranked by, and whether it has a value in the window: of
// counts what they come to, and else the aggregate of its values, brought
// together from each minute's. A minute's that no later evaluation has otherwise
// is kept: each evaluation then works out the last few alone.
func (x *mathRun) ranks(s *topRun, q *measuredRun, g *measuredGroup, start, end time.Time) (float64, bool) {
	if q.Mod == "as_count" {
		if !x.some(q, g, start, end) {
			return 0, false
		}
		return x.alone(q, g, start, end), true
	}
	kept := g.parts[s]
	for len(kept) > 0 && kept[0].from.Before(start) {
		kept = kept[1:]
	}
	r, i := ranking{how: s.How}, 0
	for from := start; from.Before(end); from = from.Add(time.Minute) {
		for i < len(kept) && kept[i].from.Before(from) {
			i++
		}
		if i < len(kept) && kept[i].from.Equal(from) {
			r.join(kept[i].ranking)
			continue
		}
		to := from.Add(time.Minute)
		if to.After(end) {
			to = end
		}
		part := rankedPart{from, ranking{how: s.How}}
		x.rank(&part.ranking, s, q, g, from, to)
		r.join(part.ranking)
		if i == len(kept) && to.Sub(from) == time.Minute && g.settled(q, from, to) {
			kept, i = append(kept, part), i+1
		}
	}
	if g.parts == nil {
		g.parts = map[*topRun][]rankedPart{}
	}
	g.parts[s] = kept
	return r.value()
}

// rankedPart is what a group's values in the minute from from come to.
type rankedPart struct {
	from time.Time
	ranking
}

// settled reports whether g's values from from to to, and at to, are those every
// later evaluation has too: it knows a point as late, or that it was filled in no
// longer.
func (g *measuredGroup) settled(q *measuredRun, from, to time.Time) bool {
	if !to.After(g.final(q)) {
		return true
	}
	return q.Roll == nil && !to.After(g.at) && from.Sub(g.known) > q.fillFor
}

// rank adds g's values in [start, end) to r: with a .rollup() what its intervals
// that begin there come to, of a metric nothing is filled in of its own points,
// and else those of the line between them, at the interval Datadog has for the
// window.
func (x *mathRun) rank(r *ranking, s *topRun, q *measuredRun, g *measuredGroup, start, end time.Time) {
	if q.Roll != nil {
		for t := onClock(start.Add(q.Roll.Every-1), q.Roll.Every); t.Before(end); t = t.Add(q.Roll.Every) {
			if v, ok := g.value(q, t); ok {
				r.add(v)
			}
		}
		return
	}
	if q.Unfilled() {
		for _, p := range g.points[after(g.points, start):] {
			if !p.T.Before(end) {
				break
			}
			r.add(p.V)
		}
		return
	}
	every := x.mr.m.Query.TopGrid()
	if q.Ago > s.Ago {
		every = rules.Finest // read by itself, and not at the window's interval
	}
	t := onClock(start.Add(every-1), every)
	a := onClock(t, rules.Finest)
	v, on := g.value(q, a)
	for ; a.Before(end); a = a.Add(rules.Finest) {
		next := a.Add(rules.Finest)
		w, there := g.value(q, next)
		if q.fill == "last" {
			w = v // held, to the next
		}
		// What it is filled in for may end at a, with its next point at next.
		_, still := g.value(q, a.Add(1))
		for ; t.Before(next) && t.Before(end); t = t.Add(every) {
			switch {
			case on && t.Equal(a):
				r.add(v)
			case still && there:
				r.add(v + (w-v)*float64(t.Sub(a))/float64(rules.Finest))
			}
		}
		if v, on = w, there; q.fill == "last" && there {
			v, _ = g.value(q, next)
		}
	}
}

// ranking is the aggregate of a group's values it is ranked by.
type ranking struct {
	how string
	n   int
	v   float64
}

func (r *ranking) add(v float64) {
	switch r.n++; {
	case r.how == "l2norm":
		r.v += v * v
	case r.n == 1, r.how == "last", r.how == "max" && v > r.v, r.how == "min" && v < r.v:
		r.v = v
	case r.how == "mean", r.how == "sum", r.how == "area":
		r.v += v
	}
}

// join adds the values o is of, all of them later.
func (r *ranking) join(o ranking) {
	switch {
	case o.n == 0:
		return
	case r.n == 0, r.how == "last", r.how == "max" && o.v > r.v, r.how == "min" && o.v < r.v:
		r.v = o.v
	case r.how != "max" && r.how != "min":
		r.v += o.v
	}
	r.n += o.n
}

func (r *ranking) value() (float64, bool) {
	switch {
	case r.n == 0:
		return 0, false
	case r.how == "mean":
		return r.v / float64(r.n), true
	case r.how == "l2norm":
		return math.Sqrt(r.v), true
	}
	return r.v, true
}
