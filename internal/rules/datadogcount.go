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

// pace is the interval Datadog reads a distribution at over a window, and divides
// a rate of it by, as an account had it; 0 over a window it wasn't seen for. No
// metadata says how often a distribution's values come, as it does of a count.
func pace(window time.Duration) time.Duration {
	for _, p := range []struct{ from, to, every time.Duration }{
		{1 * time.Minute, 4 * time.Minute, time.Second},
		{5 * time.Minute, 12 * time.Minute, 2 * time.Second},
		{13 * time.Minute, 24 * time.Minute, 5 * time.Second},
		{25 * time.Minute, 48 * time.Minute, 10 * time.Second},
		{50 * time.Minute, 70 * time.Minute, 20 * time.Second},
		{75 * time.Minute, 130 * time.Minute, 30 * time.Second},
		{150 * time.Minute, 270 * time.Minute, time.Minute},
		{5 * time.Hour, 12 * time.Hour, 2 * time.Minute},
		{14 * time.Hour, 24 * time.Hour, 5 * time.Minute},
	} {
		if p.from <= window && window <= p.to {
			return p.every
		}
	}
	return 0
}

var errPace = errors.New("a distribution over this window isn't replayed without .as_count() or a .rollup(): it goes by the interval Datadog picks for its points, which isn't known")

// paced reports whether m, of a distribution, goes by pace.
func (m Measured) paced() bool {
	return m.Own && m.Roll == nil && m.Mod != "as_count" && !m.percentile()
}

// unpaced reports whether q, of a distribution, goes by a pace that isn't known.
func (q MonitorQuery) unpaced() bool {
	m := q.first()
	m.Own = true
	return m.paced() && pace(q.Window) == 0
}

var (
	errPaceBeside = errors.New("a distribution over this window beside a metric that isn't one, or with a .rollup() of its own, isn't replayed without .as_count(): Datadog reads it at an interval of its own, and what the other comes to at each isn't known")
	errPaceAgo    = errors.New("a distribution over this window compared with a time that isn't a whole number of its points before isn't replayed: Datadog reads it at an interval of its own, and what it is compared with then isn't known")
)

// paces reports why a query with a distribution that is given the .rollup() of
// its window's interval isn't replayed: only one whose metrics all have it, and
// at whole numbers of it before, is known.
func (q MonitorQuery) paces(kinds []string) error {
	every, paced, beside := pace(q.Window), false, false
	if every <= Finest || q.Ranked() {
		return nil
	}
	ms := q.Metrics()
	for i, x := range ms {
		m := x.first()
		m.Own = m.Own || kinds[i] == Distribution
		if m.paced() {
			paced = true
		} else {
			beside = true
		}
	}
	switch {
	case !paced:
		return nil
	case beside && !q.Counted():
		return errPaceBeside
	case slices.ContainsFunc(ms, func(x MonitorQuery) bool { return x.Ago%every != 0 }):
		return errPaceAgo
	}
	return nil
}

// Typed reports whether what is asked of the query goes by its metrics' types:
// of a distribution it is then other than of any other metric.
func (q MonitorQuery) Typed() bool {
	if q.Ranked() {
		return false
	}
	return slices.ContainsFunc(q.Metrics(), func(x MonitorQuery) bool {
		m := x.first()
		m.Own = true
		return m.paced() && pace(q.Window) > Finest || m.Mod == "as_rate" && !m.adds() || m.Fill != nil && m.Fill.How == "zero"
	})
}

// Per is what a rate read by the finest interval is to be multiplied by, to be by
// the one Datadog divides a distribution's by.
func (q MonitorQuery) Per() float64 {
	if m := q.first(); m.Mod == "as_rate" && m.paced() {
		if every := pace(q.Window); every > 0 {
			return float64(Finest) / float64(every)
		}
	}
	return 1
}

// OfKinds is the query with its metrics' types, in the order of Metrics, said: a
// distribution's groups have their own points alone, and over a window whose
// points are further apart than the finest, a .rollup() of that interval. With no
// kinds it is what the query alone says.
func (q MonitorQuery) OfKinds(kinds []string) MonitorQuery {
	if q.Ranked() {
		return q
	}
	of := slices.Clone(q.Of)
	if len(q.Math) == 0 {
		of = []Measured{q.first()}
	}
	every, rolled := pace(q.Window), false
	for i := range of {
		m := &of[i]
		m.Own = m.Own || m.distributed() || kinds != nil && kinds[i] == Distribution
		if m.Own && m.Mod == "as_rate" && !m.adds() {
			m.Mod = "" // changes nothing
		}
		if every <= Finest || !m.paced() {
			continue
		}
		how := m.SpaceAgg
		if m.counts() {
			how = "sum"
		}
		m.Roll, rolled = &Rollup{How: how, Every: every}, true
	}
	switch {
	case len(q.Math) > 0:
		q.Of = of
	case rolled:
		q.Of, q.Math = of, []MathStep{{Op: "of"}}
	case of[0].Mod == "":
		q.Mod = ""
	default:
		// Of any other, its requests are planned before its type is known, and
		// what they answer says how often each group had a point.
		q.Own = of[0].Own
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
