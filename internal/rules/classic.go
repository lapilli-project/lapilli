package rules

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A dataQuery is a Grafana rule's data source query, as the replay asks it.
type dataQuery struct {
	expr string
	// window is a range query's: from less to; 0 for an instant query.
	window time.Duration
	// res is how far apart Grafana asks for its points.
	res time.Duration
	// to is how long before the evaluation its range ends.
	to time.Duration
	// offset is a Prometheus query's utcOffsetSec, which Grafana's data
	// source aligns the range's start and end by; offsetErr says it isn't
	// one Grafana reads (a whole number of seconds).
	offset    time.Duration
	offsetErr string
}

// An Ask is PromQL the replay asks for a Grafana rule besides its queries:
// a reduce of a query's points over its window, worked out by the server,
// written once the history's scrape interval is known (PromQL).
type Ask struct {
	// Fn is the PromQL function over the window (count_over_time,
	// avg_over_time, quantile_over_time, …); "last" for the newest number,
	// "oldest" for the number at the window's start.
	Fn   string
	Expr string
	// Numbers leaves out what isn't a number (NaN), as Grafana's classic
	// reducers do: NaN fails every comparison, so (x) >= -Inf keeps the
	// rest.
	Numbers bool
	// Counts is a reduce whose result hangs on how many points there are
	// (count, sum, median, which counts a sample once for each of Grafana's
	// points it was the newest at): asked at Grafana's resolution, Res, as
	// Grafana reads them.
	Counts bool
	// Weighs is a mean (avg_over_time), whose result hangs on how long
	// each sample was the newest, as Grafana's points weigh it: asked at
	// Res as Counts is. Unlike Counts it is no part of what the answer
	// is read as, and Graph.OnSteps takes it off, so that a mean is asked
	// at the scrape interval as before 0.76.
	Weighs      bool
	Window, Res time.Duration
	// Logs is a reduce of a LogQL range query's points over its window,
	// worked out by the replay, as LogQL has no subqueries: Fn is
	// Grafana's reducer (last, mean, min, max, sum, count, median), and Res how far
	// apart Grafana's Loki data source asks for the points.
	Logs bool
	// Mode and Replace are the reduce's mode (dropNN, replaceNN) and its
	// replaceWithValue, which a Logs reduce applies as Grafana does, and
	// the PromQL of a Direct one is written to give; a classic condition's
	// reducers have none.
	Mode    string
	Replace float64
	// Direct is a Grafana reduce expression straight over a Prometheus
	// range query, as against a classic condition's reducer: its PromQL
	// gives Grafana's answer for a window that holds NaN or an infinity
	// (strict max and min are NaN, dropNN and replaceNN leave out and
	// replace them), and the replay reads a NaN answer of a dropNN one as
	// none, of a replaceNN one as its Replace (docs/design/states.md, 9).
	Direct bool
	// Classic, with Logs, says Fn is a classic condition's reducer (avg,
	// sum, min, max, count, last, median, diff, diff_abs, percent_diff,
	// percent_diff_abs, count_non_null; ClassicReduce), or ClassicPresent,
	// which says a series has a point in the window.
	Classic bool
	// Searched is a reduce of the points one search of a query on
	// Elasticsearch or OpenSearch answered for an evaluation's own window,
	// worked out by the replay: Of is that query's refId, in
	// Graph.Searched, and Fn, Mode, Replace and Classic as for Logs.
	Searched bool
	Of       string
}

// ClassicPresent is the Fn of a classic condition's Ask that says, of each
// series with a point in the window, how many points it has: the series
// its query returned, which Grafana reduces one by one.
const ClassicPresent = "present"

// PromQL is the ask as PromQL, for history scraped every scrape (0 when not
// known). A reduce that counts points is asked at Grafana's resolution.
// One that doesn't is asked at the scrape interval, which holds every
// sample the window has: asking Grafana's 1s points for it would have the
// server work out fifteen times as many for the same answer. When the
// scrape interval isn't known, at Grafana's resolution too: the server's
// own (its evaluation interval) can step over a spike Grafana's points
// see. When Grafana's resolution is the longer (an interval, an
// intervalFactor, a long window), at it as well: Grafana's points then
// step over samples, and a max of every sample can be one Grafana never
// saw. The newest number is the query's own value at the evaluation, or,
// for a series that ended within the window, the last before. The range
// reaches half a point further back than the window, so it holds the
// window's points with both ends, as Grafana's range query does, whether
// the server's subqueries leave out their start (Prometheus 3) or not
// (Prometheus 2). At Grafana's own step when that is longer than a second,
// it reaches a point less a millisecond further back: Grafana's range
// starts at the window's start rounded down to its step, a point earlier
// when an evaluation is off the step's grid (every 10s at a 20s step), and
// on whole seconds that reach holds just its points, either way.
func (a Ask) PromQL(scrape time.Duration) string {
	q := "(" + a.Expr + ")"
	if a.Direct && !a.Logs && !a.Classic && !a.Numbers {
		return a.direct(q, a.window(scrape))
	}
	if a.Numbers {
		q = "(" + q + " >= -Inf)"
	}
	first := a.Res / 2
	if a.Res > time.Second {
		first = a.Res - time.Millisecond
	}
	window := a.window(scrape)
	switch a.Fn {
	case "last":
		return q + " or last_over_time(" + q + window + ")"
	case "oldest":
		return "last_over_time(" + q + "[" + promRange(first) + ":" + promRange(a.Res) + "] offset " + promRange(a.Window) + ")"
	case "quantile_over_time":
		return "quantile_over_time(0.5, " + q + window + ")"
	}
	return a.Fn + "(" + q + window + ")"
}

// window is the subquery range of the ask, [reach:step], for history scraped
// every scrape.
func (a Ask) window(scrape time.Duration) string {
	at := scrape
	if a.Counts || a.Weighs || at <= 0 || a.Res > at {
		at = a.Res
	}
	reach := a.Window + at/2
	if at == a.Res && at > time.Second {
		reach = a.Window + at - time.Millisecond
	}
	return "[" + promRange(reach) + ":" + promRange(at) + "]"
}

// direct is the PromQL of a Grafana reduce straight over a range query q, in
// its mode, with w its subquery range: what gives the answer Grafana's
// reducer gives where the window holds a NaN or an infinity (Series.Reduce,
// Sum, Avg, Min, Max, Count, Last, DropNonNumber, ReplaceNonNumberWithValue).
// A strict sum, mean, count or last is the plain subquery, which agrees.
// Each is a single query.
func (a Ask) direct(q, w string) string {
	fn := a.Fn
	// call is the function over a subquery's points: quantile_over_time
	// takes the quantile first, 0.5 for a median, and no text may leave it
	// out.
	call := func(arg string) string {
		if fn == "quantile_over_time" {
			return fn + "(0.5, " + arg + ")"
		}
		return fn + "(" + arg + ")"
	}
	// The points that are numbers: + 0 drops the name, so that this and
	// what it is joined with by or match by labels alone.
	finite := "(" + q + " + 0 > -Inf < +Inf)"
	switch a.Mode {
	case "dropNN":
		empty := " * NaN"
		if fn == "count_over_time" || fn == "sum_over_time" {
			empty = " * 0"
		}
		none := " or count_over_time(" + q + w + ")" + empty
		if fn == "last" {
			// The last finite point of the window, with the metric's name
			// kept (no + 0) as a strict last keeps it, and a series with
			// none finite answers its last point, which isn't finite and is
			// read as none.
			f := "(" + q + " > -Inf < +Inf)"
			return f + " or last_over_time(" + f + w + ") or last_over_time(" + q + w + ")"
		}
		return call(finite+w) + none
	case "replaceNN":
		put := "(" + finite + " or timestamp(" + q + ") * 0 + " + strconv.FormatFloat(a.Replace, 'g', -1, 64) + ")"
		if fn == "last" {
			// As a strict last asks, name and all; a point that isn't
			// finite, the answer included, is read as the number.
			return q + " or last_over_time(" + q + w + ")"
		}
		return call(put + w)
	}
	switch fn {
	case "max_over_time", "min_over_time", "quantile_over_time":
		// The query is evaluated twice: the reducer passes over a NaN, and
		// the second term is NaN exactly when a point is NaN (min of 1 for
		// a point that is a number, 0 for NaN: 1/0 - 1 is +Inf, and 0 times
		// it is NaN, where 0 times 0 is 0).
		return call(q+w) + " + 0 * (1 / min_over_time((" + q + " >= bool -Inf)" + w + ") - 1)"
	case "last":
		return q + " or last_over_time(" + q + w + ")"
	}
	return call(q + w)
}

// resolutionOf is how far apart Grafana asks a Prometheus data source for a
// range query's points over a range: the query's interval, else its
// intervalMs, 1s when it has neither; or more, for a long range, to keep
// within its maxDataPoints (43200 when not set) and Prometheus's 11,000
// points, each rounded as Grafana rounds them. Checked against Grafana
// 13.3: 1s for 10m, 2s for 6h, 10s for a day. A query whose interval is
// $__rate_interval is asked at its rate interval (rateInterval), with the
// data source's own scrape interval, scrape, and the factor doesn't come
// into it. A step that times its factor overflows a duration is 0 (Grafana
// wraps it, and Prometheus refuses what that comes to). Any other is multiplied by the query's intervalFactor (0 is 1;
// intervalFactorOf): grafana-prometheus-datasource, pkg/promlib/models,
// CalculatePrometheusInterval, which multiplies the larger of the
// calculated and the safe interval, and returns the rate interval as it is.
// The step that comes out is also what $__interval and $__interval_ms are
// put in as (Parse hands InterpolateVariables the factored step), so macros
// is given this one.
func resolutionOf(model map[string]any, span, scrape time.Duration) time.Duration {
	least := intervalMs(model)
	if s := str(model["interval"]); s != "" && s != "0s" {
		if d, err := duration(s); err == nil && d > 0 {
			least = d
		}
	}
	maxDP := int64(43200)
	if n, ok := toFloat(model["maxDataPoints"]); ok && n >= 1 && n <= 1e12 {
		maxDP = int64(n)
	}
	// Grafana's Calculate: the window over maxDataPoints is the step,
	// rounded, whenever it reaches the least step, even when rounding takes
	// it below (a least step that isn't a round one, a low maxDataPoints);
	// below the least step it is the least step. Then the larger of that
	// and the window over 11,000, rounded.
	res := least
	if calc := span / time.Duration(maxDP); calc >= least {
		res = roundInterval(calc)
	}
	res = max(res, roundInterval(span/11000))
	if isRateVar(str(model["interval"])) {
		if scrape <= 0 {
			scrape = grafanaScrape
		}
		return rateInterval(res, scrape)
	}
	if f, err := intervalFactorOf(model); err == nil && f > 1 {
		if res > time.Duration(math.MaxInt64/f) {
			// Grafana's product wraps, and Prometheus refuses the step it
			// comes to (or answers at one nothing like the query's).
			return 0
		}
		res *= time.Duration(f)
	}
	return res
}

// promMaxPoints is the most points Prometheus answers a range query with
// (web/api/v1/api.go).
const promMaxPoints = 11000

// grafanaBaseInterval is the tick Grafana evaluates its alert rules on: a
// rule is evaluated at whole multiples of it since the Unix epoch
// ([unified_alerting] base_interval, 10s by default; the scheduler's ticker
// in pkg/services/ngalert/schedule). A longer base interval that is a
// multiple of 10s has ticks that are a subset of these, so a rule refused
// here fails at some 10s tick and, on such a Grafana, may not fail at any
// of its own: the check refuses only what some 10s tick fails.
const grafanaBaseInterval = 10 * time.Second

// promSteps is how many steps the range Grafana asks Prometheus for spans
// over a window: both its ends are rounded down to the step (AlignTimeRange,
// grafana-prometheus-datasource v13.3.2, pkg/promlib/models/query.go
// :510-514), so it is floor(T/R) less floor((T-W)/R) steps. That is the
// window over the step rounded down (least) at some evaluations and rounded
// up (most) at the others, one whole number when the step divides the
// window. Whether an evaluation gets the rounded-up count depends on where
// it falls, which promReachesCeil works out. Both are exact on durations,
// in integers.
func promSteps(window, step time.Duration) (least, most int64) {
	least = int64(window / step)
	most = least
	if window%step != 0 {
		most++
	}
	return least, most
}

// promReachesCeil is whether some evaluation of a rule gets the rounded-up
// count of promSteps. A query asked at an evaluation T ends at T-to (whole
// seconds), and its range is aligned as floor((t+offset)/R)*R-offset, so
// with W = k*R + y the range spans k+1 steps exactly when
// (T - to + offset) mod R < y, and k steps otherwise. T runs over multiples
// of grafanaBaseInterval, so T mod R runs over the multiples of
// g = gcd(base, R), in the exact duration of R (it may be milliseconds),
// and the smallest value reached is (offset - to) mod g, taken
// non-negative. When that is not under y every evaluation spans the floor,
// and Grafana's query does not fail on the ceiling.
func promReachesCeil(window, step, to, offset time.Duration) bool {
	y := window % step
	if y == 0 {
		return false
	}
	g, r := int64(grafanaBaseInterval), int64(step)
	for r != 0 {
		g, r = r, g%r
	}
	x := int64(offset-to) % g
	if x < 0 {
		x += g
	}
	return x < int64(y)
}

// maxIntervalFactor is the largest intervalFactor a replay takes. A step
// times it can still overflow a duration (resolutionOf says so, with 0):
// the factor alone is bounded so that a float of it is exact.
const maxIntervalFactor = 1 << 20

// intervalFactorOf is a query's intervalFactor as Grafana's Prometheus data
// source reads it, an integer (0, or none, is 1). A negative one, or one
// too large to make a step of, is an error: Grafana would ask Prometheus
// for a step that isn't one.
func intervalFactorOf(model map[string]any) (int64, error) {
	v, has := model["intervalFactor"]
	if !has || v == nil {
		return 1, nil
	}
	f, ok := jsonNumber(v)
	if !ok || f != math.Trunc(f) {
		return 0, fmt.Errorf("its intervalFactor %v isn't a whole number", v)
	}
	switch {
	case f == 0:
		return 1, nil
	case f < 0 || f > maxIntervalFactor:
		return 0, fmt.Errorf("its intervalFactor %v isn't one a replay can ask a step by (1 to %d)", v, maxIntervalFactor)
	}
	return int64(f), nil
}

// utcOffsetOf is a Prometheus query's utcOffsetSec as Grafana's data source
// reads it, an integer number of seconds (0, or none, is none): it moves the
// grid its range's start and end are rounded down to (AlignTimeRange, less
// the offset). Grafana's editor doesn't save it; an alert's model may have
// it. A fraction, or a number too large to align by, is a query Grafana
// fails; the text says so.
func utcOffsetOf(model map[string]any) (time.Duration, string) {
	v, has := model["utcOffsetSec"]
	if !has || v == nil {
		return 0, ""
	}
	f, ok := jsonNumber(v)
	if !ok || f != math.Trunc(f) {
		return 0, fmt.Sprintf("its utcOffsetSec %v isn't a whole number of seconds", v)
	}
	if math.Abs(f) > 1e9 {
		return 0, fmt.Sprintf("its utcOffsetSec %v is more than a replay aligns a range by (1e9 seconds)", v)
	}
	return time.Duration(f) * time.Second, ""
}

// intervalMs is a query's intervalMs, 1s when it has none, as Grafana
// stores an alert query's.
func intervalMs(model map[string]any) time.Duration {
	if ms, ok := toFloat(model["intervalMs"]); ok && ms >= 1 && ms <= 1e9 {
		return time.Duration(ms) * time.Millisecond
	}
	return time.Second
}

// grafanaScrape is the scrape interval Grafana's Prometheus data source
// takes when it sets none (jsonData.timeInterval).
const grafanaScrape = 15 * time.Second

// rateInterval is Grafana's $__rate_interval: the larger of a query's
// interval and a scrape interval together, and four scrape intervals.
func rateInterval(interval, scrape time.Duration) time.Duration {
	return max(interval+scrape, 4*scrape)
}

// isRateVar reports whether a query's interval is $__rate_interval or
// $__rate_interval_ms (isRateIntervalVariable, promlib models/query.go),
// each also written ${...}.
func isRateVar(s string) bool {
	return s == "$__rate_interval" || s == "${__rate_interval}" || s == "$__rate_interval_ms" || s == "${__rate_interval_ms}"
}

// macros is a Prometheus query with the variables Grafana's Prometheus data
// source puts in it before asking, as Grafana 13.3 was measured to: the
// step ($__interval, as 1s or 1m; $__interval_ms), the rate interval
// ($__rate_interval, as 1m0s; $__rate_interval_ms) and the window
// ($__range, as 600s; $__range_s; $__range_ms), each also written ${...}.
// The rate interval is the larger of the query's intervalMs and a scrape
// interval together and four scrape intervals: the query's interval
// ($__interval being its step), or else the data source's own, scrape
// (Grafana's 15s when it sets none); a query whose interval is
// $__rate_interval is asked at it, its step.
func macros(expr string, model map[string]any, step, span, scrape time.Duration) string {
	if !strings.Contains(expr, "$") {
		return expr
	}
	if scrape <= 0 {
		scrape = grafanaScrape
	}
	switch s := str(model["interval"]); {
	case s == "$__interval" || s == "${__interval}":
		scrape = step
	case s != "" && s != "0s" && !isRateVar(s):
		if d, err := duration(s); err == nil && d > 0 {
			scrape = d
		}
	}
	rate := rateInterval(intervalMs(model), scrape)
	if isRateVar(str(model["interval"])) {
		rate = step
	}
	secs := int64(span.Round(time.Second) / time.Second)
	ms := func(d time.Duration) string { return strconv.FormatInt(int64(d/time.Millisecond), 10) }
	vars := []struct{ name, value string }{
		{"__interval_ms", ms(step)}, {"__rate_interval_ms", ms(rate)}, {"__range_ms", ms(span)},
		{"__range_s", strconv.FormatInt(secs, 10)}, {"__range", strconv.FormatInt(secs, 10) + "s"},
		{"__rate_interval", rate.String()}, {"__interval", grafanaInterval(step)},
	}
	for _, v := range vars {
		expr = strings.ReplaceAll(expr, "${"+v.name+"}", v.value)
		expr = strings.ReplaceAll(expr, "$"+v.name, v.value)
	}
	return expr
}

// usesScrape reports whether a query puts in its data source's own scrape
// interval: as $__rate_interval, or as its interval.
func usesScrape(expr string, model map[string]any) bool {
	s := str(model["interval"])
	if isRateVar(s) {
		return true
	}
	if s != "" && s != "0s" && s != "$__interval" && s != "${__interval}" {
		if d, err := duration(s); err == nil && d > 0 {
			return false // its own, in place of the data source's
		}
	}
	return strings.Contains(expr, "__rate_interval")
}

// grafanaInterval writes a step as Grafana writes $__interval: in its
// largest whole unit, cut down.
func grafanaInterval(d time.Duration) string {
	for _, u := range []struct {
		d    time.Duration
		name string
	}{{365 * 24 * time.Hour, "y"}, {24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}, {time.Millisecond, "ms"}} {
		if d >= u.d {
			return strconv.FormatInt(int64(d/u.d), 10) + u.name
		}
	}
	return "1ms"
}

// roundInterval rounds a duration to the one Grafana would use.
func roundInterval(d time.Duration) time.Duration {
	ms := float64(d) / float64(time.Millisecond)
	for _, r := range []struct {
		upTo float64
		to   time.Duration
	}{
		{10, time.Millisecond}, {15, 10 * time.Millisecond}, {35, 20 * time.Millisecond}, {75, 50 * time.Millisecond},
		{150, 100 * time.Millisecond}, {350, 200 * time.Millisecond}, {750, 500 * time.Millisecond},
		{1500, time.Second}, {3500, 2 * time.Second}, {7500, 5 * time.Second}, {12500, 10 * time.Second},
		{17500, 15 * time.Second}, {25000, 20 * time.Second}, {45000, 30 * time.Second}, {90000, time.Minute},
		{210000, 2 * time.Minute}, {450000, 5 * time.Minute}, {750000, 10 * time.Minute}, {1050000, 15 * time.Minute},
		{1500000, 20 * time.Minute}, {2700000, 30 * time.Minute}, {5400000, time.Hour}, {9000000, 2 * time.Hour},
		{16200000, 3 * time.Hour}, {32400000, 6 * time.Hour}, {86400000, 12 * time.Hour},
		{604800000, 24 * time.Hour}, {1814400000, 7 * 24 * time.Hour}, {math.Nextafter(63072000000, 0), 30 * 24 * time.Hour},
	} {
		if ms <= r.upTo {
			return r.to
		}
	}
	return 365 * 24 * time.Hour
}

// Classic is a Grafana rule's classic conditions: each reduces every series
// of its query to one value and compares it, and holds when any series
// passes; they join in order, each with its own and, or or logic-or, with
// no precedence. Like Grafana's, the result has no labels: one alert.
type Classic struct {
	Conds []ClassicCond
	// Of, when not 0, says the step gives, in place of the outcome, the
	// value condition Of-1 compares, as ValueOf has it: for near misses
	// by value.
	Of int
}

// ClassicCond is one classic condition.
type ClassicCond struct {
	Query string // the refId of the query it reduces
	// Reducer is avg, sum, min, max, count, last, median, diff, diff_abs,
	// percent_diff, percent_diff_abs or count_non_null; Grafana passes it
	// over for an instant query, whose value is compared as it is.
	Reducer string
	// Type is the evaluator: gt, lt, gte, lte, eq, ne, within_range,
	// outside_range, within_range_included, outside_range_included, or
	// no_value; Params are its numbers.
	Type   string
	Params []float64
	// Op joins it to those before it: and, or, or logic-or, which leaves
	// the rest out once they hold. The first's is passed over.
	Op      string
	Instant bool
	// Present, Value and Oldest are refs of the graph's Queries or Asks:
	// a series for each the query returned; each one's reduced value (none
	// for one with no number to reduce); and, for the diff reducers, the
	// newest number in Value, each one's number at the window's start.
	// Points, for the percent diffs, is how many numbers each has.
	Present, Value, Oldest, Points string
	// Expr, Window and Res are the query, its window and Grafana's
	// resolution, to ask for a window's points when a series has none at
	// its start, for the diff reducers.
	Expr        string
	Window, Res time.Duration
	// Reduced says Value is already the reducer's result, worked out from
	// the series' points as Grafana's classic reducers do (ClassicReduce):
	// over a LogQL range query, whose points the replay reads itself. The
	// diff reducers then need no Oldest or Points.
	Reduced bool
}

// classicEvaluators are how many numbers each evaluator takes.
var classicEvaluators = map[string]int{
	"gt": 1, "lt": 1, "gte": 1, "lte": 1, "eq": 1, "ne": 1,
	"within_range": 2, "outside_range": 2, "within_range_included": 2, "outside_range_included": 2,
	"no_value": 0,
}

var classicReducers = []string{"avg", "sum", "min", "max", "count", "last", "median",
	"diff", "diff_abs", "percent_diff", "percent_diff_abs", "count_non_null"}

// Diff reports whether the reducer compares a window's newest number with
// its oldest.
func (c ClassicCond) Diff() bool {
	if c.Reduced {
		return false
	}
	switch c.Reducer {
	case "diff", "diff_abs", "percent_diff", "percent_diff_abs":
		return true
	}
	return false
}

// classic reads Grafana's classic conditions, and adds to g what the replay
// asks for each: the query, for an instant one; for a range query, each
// series' reduction over the window, as Ask.PromQL writes it, with numbers
// that aren't (NaN) left out where Grafana leaves them out.
func classic(ref string, m map[string]any, queries map[string]dataQuery, g *Graph) (*Classic, error) {
	c := &Classic{}
	for i, x := range list(m["conditions"]) {
		cm, _ := x.(map[string]any)
		qm, _ := cm["query"].(map[string]any)
		params := list(qm["params"])
		if len(params) == 0 || str(params[0]) == "" {
			return nil, errors.New("classic condition without a query")
		}
		cd := ClassicCond{Query: str(params[0])}
		q, ok := queries[cd.Query]
		if !ok {
			return nil, fmt.Errorf("classic condition on %q, which the rule doesn't have", cd.Query)
		}
		rm, _ := cm["reducer"].(map[string]any)
		if cd.Reducer = str(rm["type"]); !slices.Contains(classicReducers, cd.Reducer) {
			return nil, fmt.Errorf("classic condition reducer %q", cd.Reducer)
		}
		em, _ := cm["evaluator"].(map[string]any)
		cd.Type = str(em["type"])
		need, ok := classicEvaluators[cd.Type]
		if !ok {
			return nil, fmt.Errorf("classic condition evaluator %q", cd.Type)
		}
		for _, p := range list(em["params"]) {
			f, ok := toFloat(p)
			if !ok {
				return nil, fmt.Errorf("classic condition value %v", p)
			}
			cd.Params = append(cd.Params, f)
		}
		switch {
		case need == 1 && len(cd.Params) == 0:
			return nil, fmt.Errorf("classic condition %s needs a value", cd.Type)
		case need == 2 && len(cd.Params) != 2:
			return nil, fmt.Errorf("classic condition %s needs 2 values", cd.Type)
		}
		om, _ := cm["operator"].(map[string]any)
		cd.Op = str(om["type"])
		if i > 0 && cd.Op != "and" && cd.Op != "or" && cd.Op != "logic-or" {
			return nil, fmt.Errorf("classic condition operator %q", cd.Op)
		}
		cd.Expr, cd.Window, cd.Res = q.expr, q.window, q.res
		if _, ok := g.Searched[cd.Query]; ok {
			sk := func(kind string, a Ask) string {
				k := ref + "\x00" + strconv.Itoa(i) + "\x00" + kind
				a.Window, a.Searched, a.Classic, a.Of = q.window, true, true, cd.Query
				g.Asks[k] = a
				return k
			}
			cd.Reduced = true
			cd.Value = sk("value", Ask{Fn: cd.Reducer})
			cd.Present = sk("present", Ask{Fn: ClassicPresent})
			if cd.Reducer == "count" {
				cd.Present = cd.Value
			}
			c.Conds = append(c.Conds, cd)
			continue
		}
		ask := func(kind string, a Ask) string {
			k := ref + "\x00" + strconv.Itoa(i) + "\x00" + kind
			a.Expr, a.Window, a.Res = q.expr, q.window, q.res
			g.Asks[k] = a
			g.Shift[k] = q.to
			g.asideLike(k, cd.Query)
			return k
		}
		if q.window == 0 {
			cd.Instant = true
			cd.Present, cd.Value = cd.Query, cd.Query
			c.Conds = append(c.Conds, cd)
			continue
		}
		if g.LokiOf(cd.Query) {
			// LogQL has no subqueries: the replay reduces the points of
			// the range query Grafana's evaluation reads, as Grafana's
			// classic reducers do, in Go (ClassicReduce).
			if q.res < LokiLeastStep {
				return nil, fmt.Errorf("query %s asks Loki for a point every %s: a replay asks no finer than every %s (86,400 points a series a day), so it isn't replayed", cd.Query, q.res, LokiLeastStep)
			}
			cd.Reduced = true
			cd.Value = ask("value", Ask{Fn: cd.Reducer, Logs: true, Classic: true})
			cd.Present = ask("present", Ask{Fn: ClassicPresent, Logs: true, Classic: true})
			if cd.Reducer == "count" {
				cd.Present = cd.Value
			}
			c.Conds = append(c.Conds, cd)
			continue
		}
		switch cd.Reducer {
		case "count":
			cd.Value = ask("count", Ask{Fn: "count_over_time", Counts: true})
			cd.Present = cd.Value
		case "count_non_null":
			cd.Value = ask("value", Ask{Fn: "count_over_time", Numbers: true, Counts: true})
		case "sum":
			cd.Value = ask("value", Ask{Fn: "sum_over_time", Numbers: true, Counts: true})
		case "median":
			cd.Value = ask("value", Ask{Fn: "quantile_over_time", Numbers: true, Counts: true})
		case "last":
			cd.Value = ask("value", Ask{Fn: "last", Numbers: true})
		case "avg", "min", "max":
			cd.Value = ask("value", Ask{Fn: cd.Reducer + "_over_time", Numbers: true, Weighs: cd.Reducer == "avg"})
		default: // the diff reducers: the newest number, and the oldest
			cd.Value = ask("value", Ask{Fn: "last", Numbers: true})
			cd.Oldest = ask("oldest", Ask{Fn: "oldest", Numbers: true})
			if cd.Reducer == "percent_diff" || cd.Reducer == "percent_diff_abs" {
				// One number alone, 0, differs by nothing, where dividing
				// by it wouldn't: how many there are says it is alone.
				cd.Points = ask("points", Ask{Fn: "count_over_time", Numbers: true, Counts: true})
			}
		}
		if cd.Present == "" {
			cd.Present = ask("present", Ask{Fn: "count_over_time"})
		}
		c.Conds = append(c.Conds, cd)
	}
	if len(c.Conds) == 0 {
		return nil, errors.New("classic conditions without a condition")
	}
	return c, nil
}

// askStep, if set, is told of each ref asks looks up among those it has.
// The test counts them: once each.
var askStep func()

// asks are the refs the conditions read.
func (c *Classic) asks() []string {
	var out []string
	seen := map[string]bool{}
	for _, cd := range c.Conds {
		for _, r := range []string{cd.Present, cd.Value, cd.Oldest, cd.Points} {
			if r == "" {
				continue
			}
			if askStep != nil {
				askStep()
			}
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

// A Reduced is a series' value after its condition's reducer: OK is false
// for none, which Grafana's null is.
type Reduced struct {
	V  float64
	OK bool
}

// Reduce is a series' reduced value from what was asked for it: its value,
// and, for the diff reducers, the oldest number in the window; alone is
// that the window holds one number only, which differs from itself by
// nothing, as Grafana's calculateDiff has it, though it is 0.
func (c ClassicCond) Reduce(value, oldest Reduced, alone bool) Reduced {
	if c.Reduced {
		return value
	}
	if !c.Diff() || c.Instant || !value.OK {
		return value
	}
	if !oldest.OK {
		return Reduced{}
	}
	if alone {
		return Reduced{0, true}
	}
	n, o := value.V, oldest.V
	switch c.Reducer {
	case "diff":
		return Reduced{n - o, true}
	case "diff_abs":
		return Reduced{math.Abs(n - o), true}
	case "percent_diff":
		return Reduced{(n - o) / math.Abs(o) * 100, true}
	}
	return Reduced{math.Abs((n - o) / o * 100), true}
}

// Pass is whether a reduced value meets the condition's evaluator, as
// Grafana's: none meets no_value alone, and NaN meets no comparison.
func (c ClassicCond) Pass(r Reduced) bool {
	if c.Type == "no_value" {
		return !r.OK
	}
	if !r.OK || len(c.Params) == 0 {
		return false
	}
	v, a := r.V, c.Params[0]
	switch c.Type {
	case "gt":
		return v > a
	case "lt":
		return v < a
	case "gte":
		return v >= a
	case "lte":
		return v <= a
	case "eq":
		return v == a
	case "ne":
		return v != a
	}
	if len(c.Params) < 2 {
		return false
	}
	b := c.Params[1]
	switch c.Type {
	case "within_range":
		return a < v && b > v || b < v && a > v
	case "outside_range":
		return b < v && a < v || b > v && a > v
	case "within_range_included":
		return a <= v && b >= v || b <= v && a >= v
	case "outside_range_included":
		return b <= v && a <= v || b >= v && a >= v
	}
	return false
}

// Eval is what the conditions come to at one evaluation, each with the
// reduced values of the series its query returned: firing, or not; and
// noData when Grafana would say there was no data, which comes first. A
// condition with no series at all has no data, unless it is no_value,
// which then holds. A condition is no data when all its series reduce to
// none; with the rest it joins as firing does, by its operator; logic-or
// leaves the rest out once those before hold, their no data too.
func (c *Classic) Eval(series func(i int) []Reduced) (firing, noData bool) {
	for i, cd := range c.Conds {
		if firing && cd.Op == "logic-or" {
			break
		}
		f, nd := cd.eval(series(i))
		if i == 0 {
			firing, noData = f, nd
			continue
		}
		if cd.Op == "or" || cd.Op == "logic-or" {
			firing, noData = firing || f, noData || nd
		} else {
			firing, noData = firing && f, noData && nd
		}
	}
	return firing && !noData, noData
}

func (cd ClassicCond) eval(rs []Reduced) (firing, noData bool) {
	if len(rs) == 0 && cd.Type == "no_value" {
		return true, false
	}
	none := 0
	for _, r := range rs {
		switch {
		case cd.Pass(r):
			firing = true
		case !r.OK:
			none++
		}
	}
	return firing, none == len(rs)
}

// Above reports whether the condition's evaluator holds above its number,
// and Below below it; a range, eq, ne and no_value are neither.
func (cd ClassicCond) Above() bool { return cd.Type == "gt" || cd.Type == "gte" }

// Below reports whether the condition's evaluator holds below its number.
func (cd ClassicCond) Below() bool { return cd.Type == "lt" || cd.Type == "lte" }

// ValueOf is, for condition at, which compares above or below one number,
// the value it compares as far as the conditions' outcome turns on it: of
// the series, the largest reduced value for one above, the smallest for
// one below, where the outcome holds with that condition holding and not
// without; +Inf (above) or -Inf (below) where it holds either way; NaN
// where it holds neither way, or the condition has no number to compare.
func (c *Classic) ValueOf(at int, series func(i int) []Reduced) float64 {
	cd := c.Conds[at]
	var best float64
	found := false
	for _, r := range series(at) {
		if !r.OK || math.IsNaN(r.V) {
			continue
		}
		if !found || cd.Above() && r.V > best || cd.Below() && r.V < best {
			best, found = r.V, true
		}
	}
	if !found {
		return math.NaN()
	}
	forced := func(holds bool) bool {
		f, _ := c.Eval(func(i int) []Reduced {
			if i != at {
				return series(i)
			}
			// A value that passes, or one that doesn't.
			v := best
			if holds != cd.Pass(Reduced{best, true}) {
				v = math.NaN()
				if holds {
					v = math.Inf(1)
					if cd.Below() {
						v = math.Inf(-1)
					}
				}
			}
			return []Reduced{{v, true}}
		})
		return f
	}
	yes, no := forced(true), forced(false)
	switch {
	case yes && no:
		if cd.Below() {
			return math.Inf(-1)
		}
		return math.Inf(1)
	case yes:
		return best
	}
	return math.NaN()
}

// ClassicReduce is a series' value after a classic condition's reducer,
// worked out from its points, vs, as Grafana's does: pkg/expr/classic,
// reducer.Reduce in reduce.go (Grafana 13.3.1), with NaN where Grafana has a
// nil or NaN point. ok is false for none, which Grafana's nil is: a series
// with no point, or whose reducer found no number (avg, sum, min, max,
// last, median and the diffs over points that are all NaN; count_non_null
// when none is a number). count counts every point, NaN too, and is never
// none for a series with a point. The same rules in each, from Grafana's
// code:
//
//   - avg, sum, median: NaN left out; avg's mean is of the rest.
//   - min starts from math.MaxFloat64 and max from -math.MaxFloat64, so a
//     series of +Inf alone has min MaxFloat64, and one of -Inf alone has
//     max -MaxFloat64: kept as Grafana has them.
//   - last: the newest point that is a number.
//   - median: the middle of the sorted numbers, the mean of the two in the
//     middle when there is an even number of them.
//   - the diffs (calculateDiff): the newest number, and, only when it isn't
//     the series' first point, the oldest number; one that is the first
//     point alone is 0, whatever it is. When it isn't, the oldest number
//     may be the newest itself (earlier points all NaN), and then the diff
//     of a number with itself, which for the percent diffs of 0 is NaN.
//
// ClassicPresent says only how many points there are.
func ClassicReduce(fn string, vs []float64) (value float64, ok bool) {
	if len(vs) == 0 {
		return 0, false
	}
	allNull := true
	switch fn {
	case ClassicPresent:
		return float64(len(vs)), true
	case "avg":
		n := 0
		for _, f := range vs {
			if math.IsNaN(f) {
				continue
			}
			value += f
			n++
			allNull = false
		}
		if n > 0 {
			value /= float64(n)
		}
	case "sum":
		for _, f := range vs {
			if math.IsNaN(f) {
				continue
			}
			value += f
			allNull = false
		}
	case "min":
		value = math.MaxFloat64
		for _, f := range vs {
			if math.IsNaN(f) {
				continue
			}
			allNull = false
			if value > f {
				value = f
			}
		}
		if allNull {
			value = 0
		}
	case "max":
		value = -math.MaxFloat64
		for _, f := range vs {
			if math.IsNaN(f) {
				continue
			}
			allNull = false
			if value < f {
				value = f
			}
		}
		if allNull {
			value = 0
		}
	case "count":
		return float64(len(vs)), true
	case "last":
		for i := len(vs) - 1; i >= 0; i-- {
			if !math.IsNaN(vs[i]) {
				return vs[i], true
			}
		}
	case "median":
		var nums []float64
		for _, f := range vs {
			if !math.IsNaN(f) {
				nums = append(nums, f)
			}
		}
		if len(nums) == 0 {
			return 0, false
		}
		slices.Sort(nums)
		n := len(nums)
		if n%2 == 1 {
			return nums[(n-1)/2], true
		}
		return (nums[n/2-1] + nums[n/2]) / 2, true
	case "diff", "diff_abs", "percent_diff", "percent_diff_abs":
		return classicDiff(fn, vs)
	case "count_non_null":
		for _, f := range vs {
			if !math.IsNaN(f) {
				value++
			}
		}
		allNull = value == 0
	default:
		return 0, false
	}
	if allNull {
		return 0, false
	}
	return value, true
}

// classicDiff is calculateDiff of Grafana's classic reducers
// (pkg/expr/classic/reduce.go), as ClassicReduce says.
func classicDiff(fn string, vs []float64) (float64, bool) {
	var newest float64
	i := len(vs) - 1
	for ; i >= 0; i-- {
		if !math.IsNaN(vs[i]) {
			newest = vs[i]
			break
		}
	}
	if i < 0 {
		return 0, false
	}
	if i < 1 {
		return 0, true
	}
	for _, f := range vs {
		if math.IsNaN(f) {
			continue
		}
		switch fn {
		case "diff":
			return newest - f, true
		case "diff_abs":
			return math.Abs(newest - f), true
		case "percent_diff":
			return (newest - f) / math.Abs(f) * 100, true
		}
		return math.Abs((newest - f) / f * 100), true
	}
	return 0, true
}
