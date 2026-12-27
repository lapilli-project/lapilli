package rules

// Datadog's monitors on how many values a distribution had, count:, and how many
// of them were on one side of a number, count(v: v<=10):
// (docs/design/datadog.md, "Counts of a distribution").

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// monitorCount is how a count is written, as far as an account took it.
var monitorCount = regexp.MustCompile(`^count(?:\( *v *: *(?:v *(<=|>=|==|=|<|>) *(` + countNumber + `)|(` + countNumber + `) *(<=|>=|==|=|<|>) *v) *\))?:`)

const countNumber = `-?[0-9]{1,18}(?:\.[0-9]{1,18})?(?:e[+-]?[0-9]{1,2})?`

var errCountKind = errors.New("a count of values, count: or count(v: …):, of a metric that isn't a distribution isn't replayed")

var errTopCountOf = errors.New("a top beside a count(v: …): without .as_count() isn't replayed: an account ranked its groups by no rule that is known")

// countOf reads the count s begins with, written one way whatever its spaces and
// sides, and how much of s it is.
func countOf(s string) (agg string, n int, ok bool) {
	c := monitorCount.FindStringSubmatch(s)
	switch {
	case c == nil:
		return "", 0, false
	case c[1] != "":
		return "count(v: v" + c[1] + c[2] + ")", len(c[0]), true
	case c[4] != "":
		turned := strings.NewReplacer("<", ">", ">", "<").Replace(c[4])
		return "count(v: v" + turned + c[3] + ")", len(c[0]), true
	}
	return "count", len(c[0]), true
}

// pace is the interval Datadog picks for the points of a window, as an account
// had it; 0 for one it wasn't seen for. A distribution, and an .as_rate(), are read
// at it, and any other query has a group filled in once in each it has no point in.
func pace(window time.Duration) time.Duration {
	for _, p := range []struct{ from, to, every time.Duration }{
		{1 * time.Minute, 4 * time.Minute, time.Second},
		{5 * time.Minute, 12 * time.Minute, 2 * time.Second},
		{13 * time.Minute, 24 * time.Minute, 5 * time.Second},
		{25 * time.Minute, 49 * time.Minute, 10 * time.Second},
		{50 * time.Minute, 74 * time.Minute, 20 * time.Second},
		{75 * time.Minute, 149 * time.Minute, 30 * time.Second},
		{150 * time.Minute, 299 * time.Minute, time.Minute},
		{300 * time.Minute, 730 * time.Minute, 2 * time.Minute},
		{750 * time.Minute, 1441 * time.Minute, 5 * time.Minute},
		{1500 * time.Minute, 2160 * time.Minute, 10 * time.Minute},
	} {
		if p.from <= window && window <= p.to {
			return p.every
		}
	}
	return 0
}

var (
	errPace       = errors.New("a distribution, or an .as_rate(), over this window isn't replayed without .as_count() or a .rollup(): it goes by the interval Datadog picks for its points, which isn't known")
	errPaceSent   = errors.New("an .as_rate() of a metric sent less often than its window is long isn't replayed: what it comes to isn't known")
	errPaceBeside = errors.New("metrics that Datadog reads at different intervals over this window aren't replayed together without .as_count(): what one comes to at the other's isn't known")
)

// paced reports whether m, of a metric of this type, is read at the interval of its
// window's points: a distribution, and the .as_rate() of what adds up.
func (m Measured) paced(kind string) bool {
	switch {
	case m.Roll != nil || m.Mod == "as_count" || m.percentile():
		return false
	case m.Own || kind == Distribution:
		return true
	}
	return m.Mod == "as_rate" && kind != "gauge"
}

// points is how far apart the points of m, one that is paced, are, and what its
// .as_rate() is divided by, of a metric whose metadata says it is sent each sent,
// 0 where it doesn't. Both are 0 where they aren't known.
func (q MonitorQuery) points(sent time.Duration) (every, over time.Duration) {
	over = pace(q.Window)
	if over == 0 {
		return 0, 0
	}
	over = max(over, sent)
	return max(over, Finest), over
}

// paces reports why the query isn't replayed, of metrics of these types sent so
// often: one read at intervals of its own is known where every metric is read at
// the same.
func (q MonitorQuery) paces(kinds []string, sent []time.Duration) error {
	if q.Ranked() {
		return nil
	}
	ms := q.Metrics()
	at := make([]time.Duration, len(ms))
	for i, x := range ms {
		m := x.first()
		if m.counts() {
			m.Own = true
		}
		if !m.paced(kinds[i]) {
			if q.picks(m) {
				at[i] = pace(q.Window)
			}
			continue
		}
		if at[i], _ = q.points(sent[i]); at[i] == 0 {
			return errPace
		}
		if m.Mod == "as_rate" && sent[i] > q.Window {
			return errPaceSent
		}
	}
	most := slices.Max(at)
	switch {
	case most <= Finest:
		return nil
	case slices.Min(at) != most && !q.Counted():
		return errPaceBeside
	}
	for i, x := range ms {
		if q.Zeroed() && at[i] > 0 && x.Ago%at[i] != 0 {
			return errZeroAgo
		}
	}
	return nil
}

// picks reports whether m, not paced, is read at the interval Datadog picks for the
// window: a point of each, by the window's own aggregation. The most or the least
// of a metric alone comes to the same without, but for what is filled in where the
// window begins. Beside a .rollup() of the query's own that wasn't seen, and a top() by mean
// comes to the same without.
func (q MonitorQuery) picks(m Measured) bool {
	return (len(q.Math) > 0 || q.TimeAgg == "avg" || q.TimeAgg == "sum") && pace(q.Window) > Finest && m.Roll == nil && !q.Counted() && !m.percentile() &&
		!slices.ContainsFunc(q.Of, func(m Measured) bool { return m.Roll != nil && !m.Roll.Picked }) &&
		!slices.ContainsFunc(q.Math, func(s MathStep) bool { return s.Op == "top" })
}

// Typed reports whether what is asked of the query goes by its metrics' types, and
// by how often they are sent.
func (q MonitorQuery) Typed() bool {
	if q.Ranked() {
		return false
	}
	return slices.ContainsFunc(q.Metrics(), func(x MonitorQuery) bool {
		m := x.first()
		return m.paced(Distribution) && (m.Mod == "as_rate" || pace(q.Window) > Finest) || m.Fill != nil && m.Fill.How == "zero"
	})
}

// Per is what a rate read by the finest interval is to be multiplied by, to be by
// the one Datadog divides it by.
func (q MonitorQuery) Per() float64 {
	if q.Over > 0 && q.Roll == nil {
		return float64(Finest) / float64(q.Over)
	}
	return 1
}

// OfKinds is the query with its metrics' types, and how often each is sent, in the
// order of Metrics, said: a distribution's groups have their own points alone, and
// one read at intervals longer than the finest (points) has a .rollup() of them.
// With no kinds it is what the query alone says, for as many requests as it makes
// of metrics sent every ten seconds.
func (q MonitorQuery) OfKinds(kinds []string, sent []time.Duration) MonitorQuery {
	if q.Ranked() {
		return q
	}
	of := slices.Clone(q.Of)
	if len(q.Math) == 0 {
		of = []Measured{q.first()}
	}
	rolled := false
	for i := range of {
		m, kind, each := &of[i], "", time.Duration(0)
		if kinds != nil {
			kind, each = kinds[i], sent[i]
		}
		m.Own = m.Own || m.distributed() || kind == Distribution
		if m.Mod == "as_rate" && (m.Own && !m.adds() || kind == "gauge") {
			m.Mod = "" // changes nothing
		}
		if !m.paced(kind) {
			if q.picks(*m) {
				m.Roll, rolled = &Rollup{How: q.TimeAgg, Every: pace(q.Window), Picked: true}, true
			}
			continue
		}
		every, over := q.points(each)
		// A rate that nothing says the interval of is as a gauge is, but for being
		// the average of each of the window's intervals.
		steady := m.Mod == "as_rate" && kind == "rate" && each == 0
		if steady {
			m.Mod = ""
		}
		if m.Mod == "as_rate" && kinds != nil {
			m.Over = over
		}
		if every <= Finest {
			continue
		}
		how := m.SpaceAgg
		switch {
		case steady:
			how = "avg"
		case m.counts() || m.Mod == "as_rate":
			how = "sum"
		}
		m.Roll, rolled = &Rollup{How: how, Every: every, Picked: true}, true
	}
	switch {
	case len(q.Math) > 0:
		q.Of = of
	case rolled:
		q.Of, q.Math = of, []MathStep{{Op: "of"}}
	default:
		// Of any but one with an .as_rate() dropped, its requests are planned before
		// its type is known, and what they answer says how often each group had a
		// point.
		q.Mod, q.Over = of[0].Mod, of[0].Over
		if q.Mod != "" {
			q.Own = of[0].Own
		}
	}
	return q
}

// counts reports whether m is of how many values a distribution had.
func (m Measured) counts() bool { return strings.HasPrefix(m.SpaceAgg, "count") }

// adds reports whether m, of a distribution, is of what adds up: how many values
// it had, or their sum.
func (m Measured) adds() bool { return m.counts() || m.SpaceAgg == "sum" }

// Adds reports whether the query, of one metric of this type, is of what adds up
// of a distribution, which is 0 where it has no values as a count is.
func (q MonitorQuery) Adds(kind string) bool {
	return (q.first().counts() || kind == Distribution) && q.first().adds()
}
