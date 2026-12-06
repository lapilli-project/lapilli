package parsediff

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/promqltest"
	"github.com/prometheus/prometheus/storage"
	"lapilli.dev/internal/rules"
)

// What a reduce straight over a range query is asked as (Ask.PromQL,
// docs/design/states.md, 9), run on Prometheus's own engine over windows
// that hold numbers, NaN and both infinities, against what Grafana 13.3.2's
// reducer gives in the mode (pkg/expr/mathexp/reduce.go,
// Series.Reduce with a ReduceMapper), written out below from that source and
// not from the replay's reduceMode.

// grafanaReduce is Series.Reduce over the points of a window. none says the
// result has no value (nil): dropNN's MapOutput of a NaN.
func grafanaReduce(fn, mode string, replace float64, points []float64) (v float64, none bool) {
	nonNumber := func(f float64) bool { return math.IsNaN(f) || math.IsInf(f, 0) }
	// mapSeries: MapInput, and a point that comes out nil is left out.
	var in []float64
	for _, f := range points {
		switch {
		case mode == "dropNN" && nonNumber(f):
			continue
		case mode == "replaceNN" && nonNumber(f):
			f = replace
		}
		in = append(in, f)
	}
	sum := func() float64 {
		var s float64
		for _, f := range in {
			if math.IsNaN(f) {
				return math.NaN()
			}
			s += f
		}
		return s
	}
	extreme := func(more bool) float64 {
		if len(in) == 0 {
			return math.NaN()
		}
		var m float64
		for i, f := range in {
			if math.IsNaN(f) {
				return math.NaN()
			}
			if i == 0 || more && f > m || !more && f < m {
				m = f
			}
		}
		return m
	}
	switch fn {
	case "sum":
		v = sum()
	case "mean":
		v = sum() / float64(len(in))
	case "min":
		v = extreme(false)
	case "max":
		v = extreme(true)
	case "count":
		v = float64(len(in))
	case "last":
		v = math.NaN()
		if len(in) > 0 {
			v = in[len(in)-1]
		}
	case "median":
		// Median (reduce.go): NaN of a NaN and of no points, the points
		// sorted, the middle one of an odd count, (a + b) / 2 of an even one.
		values := make([]float64, 0, len(in))
		v = math.NaN()
		for _, f := range in {
			if math.IsNaN(f) {
				values = nil
				break
			}
			values = append(values, f)
		}
		if len(values) > 0 {
			sort.Float64s(values)
			mid := len(values) / 2
			if len(values)%2 == 0 {
				v = (values[mid-1] + values[mid]) / 2
			} else {
				v = values[mid]
			}
		}
	}
	// MapOutput.
	if math.IsNaN(v) {
		switch mode {
		case "dropNN":
			return 0, true
		case "replaceNN":
			return replace, false
		}
	}
	return v, false
}

func same(a, b float64) bool { return a == b || math.IsNaN(a) && math.IsNaN(b) }

// windows are series of 13 points, one every 5s from 0 to 60s, the window
// a subquery of 1m asked at 60s holds.
var directWindows = []struct {
	id     string
	points []string
}{
	{"numbers", []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13"}},
	{"nan-amid", []string{"1", "2", "NaN", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13"}},
	{"nan-first", []string{"NaN", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13"}},
	{"nan-last", []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "NaN"}},
	{"nan-alone", []string{"NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN"}},
	{"both-inf", []string{"1", "2", "Inf", "4", "5", "-Inf", "7", "8", "9", "10", "11", "12", "13"}},
	{"inf-last", []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "Inf"}},
	{"nan-and-inf", []string{"1", "NaN", "Inf", "4", "5", "-Inf", "7", "8", "9", "10", "NaN", "12", "13"}},
	{"nothing-finite", []string{"NaN", "Inf", "NaN", "-Inf", "NaN", "NaN", "Inf", "NaN", "NaN", "NaN", "NaN", "-Inf", "NaN"}},
	{"inf-alone", []string{"Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf"}},
	// An even count of points (a stale one leaves 12 of the 13 steps with
	// a sample): the middle is (a + b) / 2.
	{"even", []string{"4", "1", "3", "2", "10", "20", "8", "6", "stale", "5", "7", "9", "11"}},
	{"even-inf-middle", []string{"1", "2", "3", "4", "5", "6", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "stale"}},
	// The middle of -Inf and +Inf is NaN; +Inf alone in the middle is +Inf.
	{"inf-both-middle", []string{"-Inf", "-Inf", "-Inf", "-Inf", "-Inf", "-Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "stale"}},
	{"inf-middle", []string{"1", "2", "3", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf", "Inf"}},
}

func directLoad() string {
	var b strings.Builder
	b.WriteString("load 5s\n")
	for _, w := range directWindows {
		fmt.Fprintf(&b, "  m{id=%q} %s\n", w.id, strings.Join(w.points, " "))
	}
	return b.String()
}

func parsePoints(ss []string) []float64 {
	out := make([]float64, 0, len(ss))
	for _, s := range ss {
		var f float64
		switch s {
		case "stale":
			// No sample: the window has no point there.
			continue
		case "NaN":
			f = math.NaN()
		case "Inf":
			f = math.Inf(1)
		case "-Inf":
			f = math.Inf(-1)
		default:
			f, _ = strconv.ParseFloat(s, 64)
		}
		out = append(out, f)
	}
	return out
}

var directFns = map[string]string{"sum": "sum_over_time", "mean": "avg_over_time", "min": "min_over_time",
	"max": "max_over_time", "count": "count_over_time", "last": "last_over_time", "median": "quantile_over_time"}

func directAsk(fn, mode string, replace float64) rules.Ask {
	pfn := directFns[fn]
	a := rules.Ask{Fn: pfn, Expr: "m", Window: time.Minute, Res: 5 * time.Second, Counts: pfn == "count_over_time" || pfn == "sum_over_time",
		Direct: true, Mode: mode, Replace: replace}
	if fn == "last" {
		a.Fn = "last"
	}
	return a
}

// Each row's PromQL, on the engine, over each window: what Grafana's
// reducer gives, in the mode, as the replay reads the answer (a NaN of a
// dropNN ask is none, of a replaceNN ask its number).
func TestDirectReduceOnPrometheusEngine(t *testing.T) {
	st := promqltest.LoadedStorage(t, directLoad())
	t.Cleanup(func() { st.Close() })
	eng := promqltest.NewTestEngine(t, false, 0, 1_000_000)
	at := time.Unix(60, 0)
	for _, fn := range []string{"sum", "mean", "min", "max", "count", "last", "median"} {
		for _, mode := range []string{"", "dropNN", "replaceNN"} {
			a := directAsk(fn, mode, 7)
			expr := a.PromQL(0)
			t.Run(fn+"/"+mode, func(t *testing.T) {
				if !Taken(expr, 8*24*time.Hour) {
					t.Errorf("the port doesn't take %s", expr)
				}
				q, err := eng.NewInstantQuery(context.Background(), st, nil, expr, at)
				if err != nil {
					t.Fatalf("%s: %v", expr, err)
				}
				defer q.Close()
				res := q.Exec(context.Background())
				if res.Err != nil {
					t.Fatalf("%s: %v", expr, res.Err)
				}
				vec, err := res.Vector()
				if err != nil {
					t.Fatal(err)
				}
				got := map[string]float64{}
				for _, s := range vec {
					id := s.Metric.Get("id")
					if _, dup := got[id]; dup {
						t.Errorf("%s: two series for %s", expr, id)
					}
					got[id] = s.F
				}
				for _, w := range directWindows {
					want, none := grafanaReduce(fn, mode, 7, parsePoints(w.points))
					v, ok := got[w.id]
					if !ok {
						t.Errorf("%s over %s: no series (Grafana: %v, none %v)\n%s", fn+"/"+mode, w.id, want, none, expr)
						continue
					}
					// The replay's reading of an answer.
					isNone := false
					// A last is asked as a strict last and answers the
					// window's last point where none is a number, an
					// infinity as much as a NaN.
					if math.IsNaN(v) || fn == "last" && math.IsInf(v, 0) {
						switch mode {
						case "dropNN":
							isNone = true
						case "replaceNN":
							v = 7
						}
					}
					if isNone != none || !isNone && !same(v, want) {
						t.Errorf("%s over %s: the engine gives %v (none %v), Grafana %v (none %v)\n%s", fn+"/"+mode, w.id, v, isNone, want, none, expr)
					}
					// A dropNN reducer that leaves no value is NaN in the
					// engine's own answer, as the design says.
					// (A last answers its last point, so any non-number.)
					if mode == "dropNN" && none && !math.IsNaN(got[w.id]) && !(fn == "last" && math.IsInf(got[w.id], 0)) {
						t.Errorf("%s over %s: Grafana's none, the engine's %v and not NaN", fn+"/"+mode, w.id, got[w.id])
					}
				}
				if len(got) != len(directWindows) {
					t.Errorf("%s: %d series, want %d", expr, len(got), len(directWindows))
				}
			})
		}
	}
}

// A last in any mode answers series by the labels a strict last does, the
// metric's name included, as Grafana's frames carry it: two series that
// differ by name alone stay two (one name for each), where a name dropped
// would have them collide ("vector cannot contain metrics with the same
// labelset") or pair with each other's in math. The whole label sets are
// compared, not only the values.
func TestDirectLastKeepsTheName(t *testing.T) {
	st := promqltest.LoadedStorage(t, "load 5s\n  m_a{id=\"x\"} 1+1x12\n  m_b{id=\"x\"} 2+1x12\n")
	t.Cleanup(func() { st.Close() })
	eng := promqltest.NewTestEngine(t, false, 0, 1_000_000)
	labels := func(expr string) []string {
		t.Helper()
		q, err := eng.NewInstantQuery(context.Background(), st, nil, expr, time.Unix(60, 0))
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		defer q.Close()
		res := q.Exec(context.Background())
		if res.Err != nil {
			t.Fatalf("%s: %v", expr, res.Err)
		}
		vec, err := res.Vector()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range vec {
			out = append(out, s.Metric.String())
		}
		slices.Sort(out)
		return out
	}
	// Where every series has a number: the labels of a strict last.
	for _, mode := range []string{"", "dropNN", "replaceNN"} {
		a := directAsk("last", mode, 7)
		a.Expr = `{__name__=~"m_a|m_b"}`
		strict := a
		strict.Mode = ""
		got, want := labels(a.PromQL(0)), labels(strict.PromQL(0))
		if len(want) != 2 || !slices.Equal(got, want) {
			t.Errorf("last in mode %q: %v, a strict last gives %v\n%s", mode, got, want, a.PromQL(0))
		}
		for _, l := range got {
			if !strings.HasPrefix(l, "{__name__=") {
				t.Errorf("last in mode %q: %s has no name", mode, l)
			}
		}
	}
}

// selects counts the selections an engine makes of the storage: one for
// each place the query's selector is written in the PromQL it is given.
type selects struct {
	storage.Queryable
	n *int
}

func (s selects) Querier(mint, maxt int64) (storage.Querier, error) {
	q, err := s.Queryable.Querier(mint, maxt)
	return counted{q, s.n}, err
}

type counted struct {
	storage.Querier
	n *int
}

func (c counted) Select(ctx context.Context, sorted bool, h *storage.SelectHints, m ...*labels.Matcher) storage.SeriesSet {
	*c.n++
	return c.Querier.Select(ctx, sorted, h, m...)
}

// A strict max or min evaluates the query twice, not three times (the
// reducer, and the one term that says whether a point is NaN), which is what
// Prometheus spends on it: the selector of the text before this one (a sum of
// the points that differ from themselves, or, and the reducer) is selected
// three times.
func TestStrictMaxMinEvaluateTheQueryTwice(t *testing.T) {
	st := promqltest.LoadedStorage(t, directLoad())
	t.Cleanup(func() { st.Close() })
	selected := func(expr string) int {
		t.Helper()
		n := 0
		eng := promqltest.NewTestEngine(t, false, 0, 1_000_000)
		q, err := eng.NewInstantQuery(context.Background(), selects{st, &n}, nil, expr, time.Unix(60, 0))
		if err != nil {
			t.Fatal(err)
		}
		defer q.Close()
		if res := q.Exec(context.Background()); res.Err != nil {
			t.Fatal(res.Err)
		}
		return n
	}
	for _, fn := range []string{"max_over_time", "min_over_time"} {
		a := rules.Ask{Fn: fn, Expr: "m", Window: time.Minute, Res: 5 * time.Second, Direct: true}
		w := "[1m4s999ms:5s]"
		before := "sum_over_time(((m) != (m))" + w + ") or " + fn + "((m)" + w + ")"
		if got, was := selected(a.PromQL(0)), selected(before); got != 2 || was != 3 {
			t.Errorf("%s: the query is selected %d times, the text before %d: want 2 and 3", fn, got, was)
		}
	}
}
