package parsediff

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/promql/promqltest"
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
	out := make([]float64, len(ss))
	for i, s := range ss {
		switch s {
		case "NaN":
			out[i] = math.NaN()
		case "Inf":
			out[i] = math.Inf(1)
		case "-Inf":
			out[i] = math.Inf(-1)
		default:
			out[i], _ = strconv.ParseFloat(s, 64)
		}
	}
	return out
}

var directFns = map[string]string{"sum": "sum_over_time", "mean": "avg_over_time", "min": "min_over_time",
	"max": "max_over_time", "count": "count_over_time", "last": "last_over_time"}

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
	for _, fn := range []string{"sum", "mean", "min", "max", "count", "last"} {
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
					if math.IsNaN(v) {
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
					if mode == "dropNN" && none && !math.IsNaN(got[w.id]) {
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
