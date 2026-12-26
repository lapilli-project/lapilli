package rules

// Datadog's monitors on the percentiles of a distribution
// (docs/design/datadog.md, "Percentiles").

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ranked is the time aggregation of a percentile of all the values in the
// window: percentile(last_5m):p95:.... With any other, a percentile's points are
// aggregated as a gauge's are.
const ranked = "percentile"

// Ranked reports whether the query is a percentile of its window's values.
func (q MonitorQuery) Ranked() bool { return q.TimeAgg == ranked }

// percentile reports whether m is a percentile of a distribution (p95:).
func (m Measured) percentile() bool { return strings.HasPrefix(m.SpaceAgg, "p") }

// distributed reports whether m is of what a distribution alone has.
func (m Measured) distributed() bool { return m.percentile() || m.counts() }

// longestPoints is the longest window known to be of a percentile's points at
// the finest interval, or of what comes to the same.
const longestPoints = 10 * time.Minute

// percentiles reports why a query with a percentile in it isn't replayed.
func (q *MonitorQuery) percentiles(of []Measured, steps []MathStep) error {
	zeroed := slices.ContainsFunc(steps, func(s MathStep) bool { return s.Op == "zero" })
	for _, m := range of {
		if !m.percentile() {
			if q.Ranked() {
				return errors.New("percentile() is of a percentile, such as p95:, alone")
			}
			continue
		}
		switch {
		case m.Mod != "" || m.Fill != nil:
			return errors.New("a percentile with .as_count(), .as_rate() or .fill() isn't replayed")
		case zeroed:
			return errDistributionZero
		case q.Ranked():
		case m.Roll != nil && m.Roll.Every > time.Minute:
			return errors.New("a percentile with a .rollup() of more than a minute isn't replayed: what it is of the interval that isn't over isn't known")
		case m.Roll == nil && q.Window > longestPoints:
			return fmt.Errorf("the %s of a percentile over more than 10 minutes isn't replayed: it goes by the interval Datadog picks for its points, which isn't known. percentile(last_...) is, and is of the window's own values", q.TimeAgg)
		}
	}
	switch {
	case !q.Ranked():
		return nil
	case len(steps) > 1 || q.Change != nil || of[0].Ago > 0:
		return errors.New("percentile() is replayed of one metric against a number, with no arithmetic, change or time shift: whether a percentile is over a threshold is known, and not what it is")
	case q.Window >= 24*time.Hour:
		return errors.New("percentile() over a day or more isn't replayed")
	}
	return nil
}

// Planned is one of Metrics as it is read from the query alone, with nothing
// known of its type.
func (q MonitorQuery) Planned() MonitorQuery {
	q.Own = q.first().distributed()
	return q
}

// Distribution is the type Datadog gives a metric it has percentiles of.
const Distribution = "distribution"

var errDistributionZero = errors.New("a default_zero() of a distribution, but for its .as_count(), isn't replayed: an account had its groups at 0 at times no rule is known for")

// ByKinds reports why the query isn't replayed, of metrics of these types, in
// the order of Metrics.
func (q MonitorQuery) ByKinds(kinds []string) error {
	for i, m := range q.Metrics() {
		switch {
		case m.first().percentile() && kinds[i] != "" && kinds[i] != Distribution:
			return errors.New("a percentile of a metric that isn't a distribution isn't replayed")
		case m.first().counts() && kinds[i] != "" && kinds[i] != Distribution:
			return errCountKind
		case (kinds[i] == Distribution || m.first().counts()) && m.unpaced():
			return errPace
		case (kinds[i] == Distribution || m.first().counts()) && m.Mod != "as_count" && q.Zeroed():
			return errDistributionZero
		case m.first().counts() && m.SpaceAgg != "count" && m.Mod != "as_count" && q.Tops():
			return errTopCountOf
		case kinds[i] == Distribution && m.SpaceAgg == "avg" && q.Tops():
			return errTopDistribution
		case (kinds[i] == "count" || m.Adds(kinds[i])) && m.Mod == "" && q.Tops() && len(q.Math) > 2:
			return errTopCounts
		}
	}
	return q.paces(kinds)
}

// Thresholds are the numbers the monitor's value is compared with, in order,
// each once.
func (m *Monitor) Thresholds() []float64 {
	out := []float64{m.Critical}
	for _, p := range []*float64{m.Warning, m.CriticalRecovery, m.WarningRecovery} {
		if p != nil {
			out = append(out, *p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Ranks are what a Ranked query is worked out of, each at every interval:
// how many values there were, the most and least of them, and how many weren't
// past each of thresholds.
type Ranks struct {
	All, Most, Least string
	Under            []string
}

// Ranks are the queries of the metric's Ranks.
func (q MonitorQuery) Ranks(thresholds []float64, every time.Duration) Ranks {
	m := q.first()
	m.Roll = nil
	at := func(agg, mod, how string) string {
		m.SpaceAgg = agg
		return m.query() + mod + ".rollup(" + how + ", " + strconv.Itoa(int(every/time.Second)) + ")"
	}
	count := func(of string) string { return at("count(v: v<="+of+")", ".as_count()", "sum") }
	// Counted by a value past any: count: itself has the values from before the
	// metric had percentiles, when a percentile and count(v: ...) had none.
	r := Ranks{All: count("1" + strings.Repeat("0", 30)), Most: at("max", "", "max"), Least: at("min", "", "min")}
	for _, t := range thresholds {
		r.Under = append(r.Under, count(decimal(lastBin(t, q.Reaches()))))
	}
	return r
}

// Reaches reports whether the operator tells a value that is the threshold from
// one under it, rather than from one over it: >= and <.
func (q MonitorQuery) Reaches() bool { return q.Op == ">=" || q.Op == "<" }

// Percent is a percentile's number.
func (q MonitorQuery) Percent() float64 {
	p, _ := strconv.ParseFloat(strings.TrimPrefix(q.SpaceAgg, "p"), 64)
	return p
}

// Datadog keeps a distribution's values in bins, each binWidth times the one
// before, and answers a percentile with its bin's number: binWidth to the power
// of a whole number and binOff, as an account's answers had it. Count(v: v<=x)
// has all the values of the bin that x is in. The least number but 0 is
// binLeast.
const (
	binWidth = 1 + 1.0/64
	binOff   = -0.0019381
	binLeast = 1e-9
)

// lastBin is the largest number of a bin that is at most t, or with under,
// under it.
func lastBin(t float64, under bool) float64 {
	if math.Abs(t) < binLeast {
		switch {
		case t < 0 || t == 0 && under:
			return -binLeast
		}
		return 0
	}
	x := math.Log(math.Abs(t))/math.Log(binWidth) - binOff
	n := math.Round(x)
	is := math.Abs(x-n) < 1e-5 // t is a bin's own number, as Datadog writes it
	if t < 0 {
		switch {
		case !is:
			n = math.Ceil(x)
		case under:
			n++
		}
		return -math.Pow(binWidth, n+binOff)
	}
	switch {
	case !is:
		n = math.Floor(x)
	case under:
		n--
	}
	return math.Pow(binWidth, n+binOff)
}

// decimal writes a bin's number without an exponent, a little past it: well
// within the bin.
func decimal(v float64) string {
	if v == 0 {
		return "0"
	}
	v += math.Abs(v) * 1e-5
	return strconv.FormatFloat(v, 'f', max(0, 8-int(math.Floor(math.Log10(math.Abs(v))))), 64)
}
