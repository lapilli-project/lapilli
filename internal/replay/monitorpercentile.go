package replay

// Datadog's monitors on a percentile of their window's values,
// percentile(last_5m):p95:..., worked out from how many of the values were past
// each threshold (docs/design/datadog.md, "Percentiles").

import (
	"context"
	"math"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// rankRun is a replay of such a monitor. A percentile of a window can't be had
// of the percentiles of its parts, but counts add up: with n values of which
// so many are at most a threshold, the percentile's own rank says which side
// of it the percentile is.
type rankRun struct {
	// rule is the monitor as one of points, each of them what the window that
	// ends with its interval came to: its own window is one interval.
	rule       rules.Rule
	window     time.Duration
	every      time.Duration
	percent    float64
	reaches    bool
	thresholds []float64
	of         rules.Ranks
	// newests are, by the groups' keys, when the newest value was in the window
	// of each of the points last read: the start of its interval.
	newests map[string][]time.Time
}

func newRankRun(r rules.Rule) *rankRun {
	m := *r.Monitor
	x := &rankRun{window: m.Query.Window, every: time.Minute, percent: m.Query.Percent(), reaches: m.Query.Reaches(), thresholds: m.Thresholds()}
	// An evaluation is at a whole minute, and its window ends so long before.
	delay, _ := m.Delay(r.Late)
	for a := delay; a > 0; {
		x.every, a = a, x.every%a
	}
	x.of = m.Query.Ranks(x.thresholds, x.every)
	// One evaluates a percentile whether its window is full or not, as an
	// account did.
	m.Query.Window, m.Query.TimeAgg, m.RequireFullWindow = x.every, "max", false
	r.Monitor, r.Points = &m, 0
	x.rule = r
	return x
}

// back is how far before a point's interval the window it is of begins.
func (x *rankRun) back() time.Duration {
	if x == nil {
		return 0
	}
	return x.window - x.every
}

// asks are the queries for the points of p.
func (x *rankRun) asks(p [2]time.Time) []askedRange {
	var out []askedRange
	for _, expr := range append([]string{x.of.All, x.of.Most, x.of.Least}, x.of.Under...) {
		out = append(out, askedRange{expr: expr, start: p[0].Add(-x.back()), end: p[1], step: x.every})
	}
	return out
}

// read is the points of p. Each is one number that is to every threshold as the
// percentile is, which is all that is known of it.
func (x *rankRun) read(ctx context.Context, h History, p [2]time.Time) ([]prom.Series, error) {
	asks := x.asks(p)
	x.newests = map[string][]time.Time{}
	var all []prom.Series
	rest := make([]map[string][]prom.Sample, len(asks)-1)
	for i, a := range asks {
		got, err := h.QueryRange(ctx, a.expr, a.start, a.end, a.step)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			if all = got; len(all) == 0 {
				return nil, nil
			}
			continue
		}
		rest[i-1] = make(map[string][]prom.Sample, len(got))
		for _, s := range got {
			rest[i-1][sse.PairKey(s.Labels)] = s.Samples
		}
	}
	out := make([]prom.Series, 0, len(all))
	for _, s := range all {
		k := sse.PairKey(s.Labels)
		of := make([][]prom.Sample, len(rest))
		for i := range rest {
			of[i] = rest[i][k]
		}
		if ps, at := x.points(s.Samples, of, p); len(ps) > 0 {
			x.newests[k] = at
			out = append(out, prom.Series{Labels: s.Labels, Samples: ps})
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sliding is a series read through a window that moves on.
type sliding struct {
	window
	ps []prom.Sample
}

func (s *sliding) to(from, to time.Time) (float64, bool) {
	for len(s.ps) > 0 && s.ps[0].T.Before(to) {
		s.add(s.ps[0])
		s.ps = s.ps[1:]
	}
	s.drop(from)
	return s.value(0, 0)
}

// points are a group's, and when the newest value of each was, of how many values it had, and of the most, the least
// and how many weren't past each threshold (rest).
func (x *rankRun) points(all []prom.Sample, rest [][]prom.Sample, p [2]time.Time) (out []prom.Sample, newests []time.Time) {
	n := sliding{window{agg: "sum"}, all}
	most, least := sliding{window{agg: "max"}, rest[0]}, sliding{window{agg: "min"}, rest[1]}
	under := make([]sliding, len(x.thresholds))
	for i := range under {
		under[i] = sliding{window{agg: "sum"}, rest[2+i]}
	}
	var last time.Time
	for t := p[0]; t.Before(p[1]); t = t.Add(x.every) {
		from, to := t.Add(-x.back()), t.Add(x.every)
		values, _ := n.to(from, to)
		for i := len(n.vals) - 1; i >= n.head && n.vals[i].T.After(last); i-- {
			if n.vals[i].V > 0 {
				last = n.vals[i].T
			}
		}
		hi, some := most.to(from, to)
		lo, any := least.to(from, to)
		if !some {
			hi = math.Inf(1)
		}
		if !any {
			lo = math.Inf(-1)
		}
		past := 0
		for i := range under {
			u, _ := under[i].to(from, to)
			if x.past(math.Round(values), math.Round(u), lo, hi, x.thresholds[i]) {
				past = i + 1
			}
		}
		if math.Round(values) >= 1 {
			out = append(out, prom.Sample{T: t, V: x.stands(past)})
			newests = append(newests, last)
		}
	}
	return out, newests
}

// past reports whether the percentile of n values is over t, or with reaches at
// least t, where under of them aren't. It is of the value of rank
// floor(percent*(n-1)), from 0, by its bin's number, but never past the least
// and the most of them.
func (x *rankRun) past(n, under, least, most, t float64) bool {
	is := func(v float64) bool { return v > t || x.reaches && v == t }
	rank := math.Floor(x.percent/100*(n-1) + 1e-9)
	return is(most) && (rank >= under || is(least))
}

// stands is a number that is past the first of the thresholds, so many, and not
// the others.
func (x *rankRun) stands(past int) float64 {
	switch {
	case x.reaches && past > 0:
		return x.thresholds[past-1]
	case x.reaches:
		return math.Nextafter(x.thresholds[0], math.Inf(-1))
	case past < len(x.thresholds):
		return x.thresholds[past]
	}
	return math.Nextafter(x.thresholds[past-1], math.Inf(1))
}
