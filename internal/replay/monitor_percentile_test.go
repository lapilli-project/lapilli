package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// spread is a Datadog of distributions, which answers from a sketch of the
// values as an account did: by k and node, those of each ten seconds after
// ddT0.
type spread struct {
	sent map[string]map[string]map[int][]float64
	// plain says the metrics have no percentiles.
	plain bool
	mu    sync.Mutex
	asked []string
}

func (*spread) MetricType(_ context.Context, m string) (string, time.Duration, error) {
	return strings.TrimPrefix(m, "a."), 0, nil
}

func (*spread) MaxSamples() int { return 0 }

// bin is the whole number of a value's bin and number what it is answered as,
// for values over 0.
func bin(v float64) int { return int(math.Floor(math.Log(v)/math.Log(1.015625) + 0.5019381)) }

func number(v float64) float64 {
	switch {
	case v > 0:
		return math.Pow(1.015625, float64(bin(v))-0.0019381)
	case v < 0:
		return -number(-v)
	}
	return 0
}

// atMost reports whether count(v: v<=x) has v: all of the bin x is in.
func atMost(v, x float64) bool { return number(v) <= number(x) || v <= x }

// countsIt reports whether count(v: v<op>x) has v.
func countsIt(op string, v, x float64) bool {
	same := number(v) == number(x)
	switch op {
	case "<=":
		return atMost(v, x)
	case "<":
		return atMost(v, x) && !same
	case ">=":
		return !atMost(v, x) || same
	case ">":
		return !atMost(v, x)
	}
	return same
}

// percentileOf is what an account answers of these values.
func percentileOf(vs []float64, p float64) float64 {
	vs = slices.Sorted(slices.Values(vs))
	rank := int(math.Floor(p/100*float64(len(vs)-1) + 1e-9))
	return min(max(number(vs[rank]), vs[0]), vs[len(vs)-1])
}

var (
	spreadInner = regexp.MustCompile(`^(?:rollup\()?(count\(v: v([<>=]+)(-?[0-9.]+)\)|[a-z]+|p[0-9.]+):a\.[a-z]+\{k:(\w+)\}( by \{node\})?((?:\.\w+\([^()]*\))*)`)
	spreadRoll  = regexp.MustCompile(`\.rollup\(\w+, ([0-9]+)\)`)
	spreadOuter = regexp.MustCompile(`, '(\w+)', ([0-9]+)\)$`)
)

func (d *spread) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	d.mu.Lock()
	d.asked = append(d.asked, expr)
	d.mu.Unlock()
	m := spreadInner.FindStringSubmatch(expr)
	roll := spreadRoll.FindAllStringSubmatch(expr, -1)
	if m == nil || len(roll) == 0 {
		return nil, fmt.Errorf("asked for %s", expr)
	}
	// The function works on the last .rollup()'s points.
	each, _ := strconv.Atoi(roll[len(roll)-1][1])
	how := ""
	if o := spreadOuter.FindStringSubmatch(expr); o != nil {
		how = o[1]
	}
	// Of a count or a sum, a .rollup(avg) is of its ten seconds'.
	rolls := regexp.MustCompile(`\.rollup\((\w+), `).FindAllStringSubmatch(expr, -1)
	last := rolls[len(rolls)-1][1]
	whole := int(step / time.Second)
	if start.Unix()%int64(whole) != 0 || how == "" && each != whole {
		return nil, fmt.Errorf("asked for %s at %s from %s", expr, step, start)
	}
	if d.plain && (strings.HasPrefix(m[1], "p") || m[3] != "") {
		return nil, nil
	}
	past, _ := strconv.ParseFloat(m[3], 64)
	var out []prom.Series
	groups := map[string][]string{}
	for node := range d.sent[m[4]] {
		if m[5] == "" {
			groups[""] = append(groups[""], node)
		} else {
			groups[node] = []string{node}
		}
	}
	for g, nodes := range groups {
		labels := map[string]string{}
		if g != "" {
			labels["node"] = g
		}
		s := prom.Series{Labels: labels}
		for a := int(start.Sub(ddT0) / time.Second); a < int(end.Sub(ddT0)/time.Second); a += whole {
			var points []float64
			for b := a; b < a+whole; b += each {
				var vs []float64
				for o := b; o < b+each; o += 10 {
					for _, n := range nodes {
						vs = append(vs, d.sent[m[4]][n][o]...)
					}
				}
				if len(vs) == 0 {
					continue
				}
				var v float64
				switch agg := m[1]; {
				case m[3] != "":
					for _, x := range vs {
						if countsIt(m[2], x, past) {
							v++
						}
					}
				case agg == "count":
					v = float64(len(vs))
				case agg == "sum", agg == "avg", agg == "max", agg == "min":
					v = aggregated(agg, vs)
				default:
					p, _ := strconv.ParseFloat(agg[1:], 64)
					v = percentileOf(vs, p)
				}
				if (m[1] == "count" || m[1] == "sum") && last != "sum" {
					var of []float64
					for o := b; o < b+each; o += 10 {
						var vs []float64
						for _, node := range nodes {
							vs = append(vs, d.sent[m[4]][node][o]...)
						}
						if len(vs) > 0 {
							of = append(of, aggregated(m[1], vs))
						}
					}
					v = aggregated(last, of)
				}
				if strings.Contains(m[6], ".as_rate()") {
					v /= float64(each)
				}
				points = append(points, v)
			}
			if len(points) == 0 {
				continue
			}
			v := points[0]
			if how != "" {
				v = aggregated(how, points)
			}
			s.Samples = append(s.Samples, prom.Sample{T: ddT0.Add(time.Duration(a) * time.Second), V: v})
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

func aggregated(how string, vs []float64) float64 {
	switch how {
	case "count":
		return float64(len(vs))
	case "max":
		return slices.Max(vs)
	case "min":
		return slices.Min(vs)
	}
	sum := 0.0
	for _, v := range vs {
		sum += v
	}
	if how == "avg" {
		return sum / float64(len(vs))
	}
	return sum
}

// did is when each group fired, in minutes.
func did(fs []firing.Firing, start time.Time) map[string]string {
	slices.SortFunc(fs, func(a, b firing.Firing) int { return a.Start.Compare(b.Start) })
	out := map[string]string{}
	for _, f := range fs {
		x := fmt.Sprintf("+%v", f.Start.Sub(start).Minutes())
		if !f.End.IsZero() {
			x += fmt.Sprintf(" -%v", f.End.Sub(start).Minutes())
		}
		out[f.Labels["node"]] = strings.TrimSpace(out[f.Labels["node"]] + " " + x)
	}
	return out
}

// Monitors on a distribution, its percentiles among them, do as an account's
// did, whose data were these ("Percentiles").
func TestMonitorPercentileAsRecorded(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-percentile.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Minutes  int
		Sent     map[string]map[string][][]json.RawMessage
		Monitors []struct {
			Query, Missing string
			Full           bool
			Second         int
			Did            map[string]string
		}
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.Monitors) < 140 {
		t.Errorf("only %d monitors", len(rec.Monitors))
	}
	for _, c := range rec.Monitors {
		by := -(c.Second + 9) / 10 * 10
		if strings.Contains(c.Query, ".rollup(") {
			by = 0 // on the clock
		}
		d := &spread{sent: map[string]map[string]map[int][]float64{}}
		for k, nodes := range rec.Sent {
			d.sent[k] = map[string]map[int][]float64{}
			for node, times := range nodes {
				at := map[int][]float64{}
				for _, x := range times {
					var o int
					if err := json.Unmarshal(x[0], &o); err != nil {
						t.Fatal(err)
					}
					for _, seg := range x[1:] {
						var of [2]int
						if err := json.Unmarshal(seg, &of); err != nil {
							t.Fatal(err)
						}
						for i := range of[1] {
							at[o+by] = append(at[o+by], float64(of[0]+i))
						}
					}
				}
				d.sent[k][node] = at
			}
		}
		r := monitor(t, c.Query, map[string]any{"thresholds": map[string]any{"critical": c.Query[strings.LastIndex(c.Query, " ")+1:]},
			"on_missing_data": c.Missing, "require_full_window": c.Full})
		known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}},
			ddT0, ddT0.Add(time.Duration(rec.Minutes)*time.Minute), time.Minute, 1)
		if known[0].Unsupported != "" {
			t.Fatal(c.Query, known[0].Unsupported)
		}
		if got := did(fs, ddT0); !maps.Equal(got, c.Did) {
			t.Errorf("%s %s %v at %d\n replayed    %v\n the account %v", c.Query, c.Missing, c.Full, c.Second, got, c.Did)
		}
	}
}

// At every evaluation percentile() is to its thresholds as the percentile of
// all the window's values is, whatever they are.
func TestMonitorPercentileEvaluated(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	const minutes = 45
	some := map[string]func(i int) []float64{
		"many": func(i int) (vs []float64) {
			for range 1 + rnd.IntN(30) {
				vs = append(vs, math.Exp(rnd.NormFloat64())*(100+float64(i%200)))
			}
			return vs
		},
		"few":   func(int) []float64 { return []float64{float64(rnd.IntN(200))} },
		"one":   func(int) []float64 { return []float64{100} },
		"below": func(int) []float64 { return []float64{-float64(rnd.IntN(300)), rnd.NormFloat64()} },
		"zeros": func(int) []float64 { return []float64{0, 0, float64(rnd.IntN(2) * rnd.IntN(150))} },
	}
	d := &spread{sent: map[string]map[string]map[int][]float64{"x": {}}}
	for _, node := range slices.Sorted(maps.Keys(some)) {
		at := map[int][]float64{}
		for i := -500; i < minutes*6; i++ {
			// Each has pauses, some longer than a window.
			if (i+500)%97 > 40 && (node != "few" || i%7 == 0) {
				at[10*i] = some[node](i)
			}
		}
		d.sent["x"][node] = at
	}
	n := 0
	for _, p := range []string{"p50", "p75", "p95", "p99.9"} {
		for _, w := range []int{1, 5, 20} {
			for _, op := range []string{">", ">=", "<", "<="} {
				for _, critical := range []float64{100, 0, -20, number(100), 150} {
					for _, delay := range []int{0, 90} {
						sign := 1.0
						if op[0] == '<' {
							sign = -1
						}
						warning, back := critical-sign*20, critical-sign*30
						r := monitor(t, fmt.Sprintf("percentile(last_%dm):%s:a.distribution{k:x} by {node} %s %v", w, p, op, critical),
							map[string]any{"thresholds": map[string]any{"critical": critical, "warning": warning, "critical_recovery": critical - sign*10, "warning_recovery": back},
								"on_missing_data": "resolve", "evaluation_delay": delay})
						got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(minutes*time.Minute), time.Minute)
						if err != nil {
							t.Fatal(err)
						}
						fired := map[string]map[int]bool{}
						for _, s := range got {
							at := map[int]bool{}
							for _, x := range s.Samples {
								at[int(x.T.Sub(ddT0)/time.Minute)] = true
							}
							fired[s.Labels["node"]] = at
						}
						percent, _ := strconv.ParseFloat(p[1:], 64)
						for node, sent := range d.sent["x"] {
							state := stateOK
							for e := -120; e <= minutes; e++ {
								var vs []float64
								for o := e*60 - delay - w*60; o < e*60-delay; o += 10 {
									vs = append(vs, sent[o]...)
								}
								if len(vs) == 0 {
									state = stateOK
								} else {
									state = nextState(r.Monitor, state, percentileOf(vs, percent))
								}
								if e < 0 {
									continue
								}
								n++
								if (state != stateOK) != fired[node][e] {
									t.Fatalf("%s of %d minutes %s %v delay %d, %s at %d: fired %v, and is %v of %v", p, w, op, critical, delay, node, e, fired[node][e], state, vs)
								}
							}
						}
					}
				}
			}
		}
	}
	if n < 100000 {
		t.Errorf("only %d evaluations", n)
	}
}

// No Data and the time it takes are counted from a group's own last value,
// though the window has it for longer.
func TestMonitorPercentileNoData(t *testing.T) {
	at := map[int][]float64{}
	for o := -3600; o < 600; o += 10 {
		at[o] = []float64{200}
	}
	for o := 3000; o < 3600; o += 10 {
		at[o] = []float64{50}
	}
	d := &spread{sent: map[string]map[string]map[int][]float64{"x": {"a": at}}}
	for query, options := range map[string]map[string]any{
		"percentile(last_5m):p95:a.distribution{k:x} by {node} > 100": {"notify_no_data": true, "no_data_timeframe": 10},
		"avg(last_5m):p95:a.distribution{k:x} by {node} > 100":        {"notify_no_data": true, "no_data_timeframe": 10},
	} {
		options["thresholds"] = map[string]any{"critical": 100}
		r := monitor(t, query, options)
		mr, err := replayMonitor(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(40*time.Minute), false, true, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, tr := range mr.trails {
			var none []float64
			for _, a := range tr.at {
				if a.state == stateNoData {
					none = append(none, a.t.Sub(ddT0).Minutes())
				}
			}
			if !slices.Equal(none, []float64{20}) {
				t.Errorf("%s: No Data at %v, want 20", query, none)
			}
		}
	}
}

// A metric whose percentiles Datadog doesn't keep has none, though it counts its
// values: a monitor on them did nothing.
func TestMonitorPercentileNotKept(t *testing.T) {
	at := map[int][]float64{}
	for o := -3600; o < 3600; o += 10 {
		at[o] = []float64{200}
	}
	d := &spread{sent: map[string]map[string]map[int][]float64{"x": {"a": at}}, plain: true}
	r := monitor(t, "percentile(last_5m):p95:a.distribution{k:x} by {node} > 100", map[string]any{"thresholds": map[string]any{"critical": 100}})
	if got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(time.Hour), time.Minute); err != nil || len(got) > 0 {
		t.Errorf("fired %v, %v", got, err)
	}
	for _, q := range d.asked {
		if q != d.asked[0] {
			t.Errorf("with none to count, asked %s too", q)
		}
	}
}

// What only the metric's type says isn't replayed is said of the rule.
func TestMonitorPercentileOfKinds(t *testing.T) {
	for query, want := range map[string]string{
		"percentile(last_5m):p95:a.gauge{k:x} by {node} > 1":                                     "isn't a distribution",
		"avg(last_5m):p95:a.gauge{k:x} by {node} > 1":                                            "isn't a distribution",
		"avg(last_5m):default_zero(avg:a.distribution{k:x} by {node}) > 1":                       "default_zero() of a distribution",
		"sum(last_5m):default_zero(sum:a.distribution{k:x} by {node}.as_count()) > 1":            "",
		"avg(last_5m):avg:a.distribution{k:x} by {node} > 1":                                     "",
		"avg(last_5m):p95:a.distribution{k:x} by {node} - p50:a.distribution{k:x} by {node} > 1": "",
	} {
		r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": 1}})
		known, _ := Run(context.Background(), WithDatadog(noHistory{}, &spread{}), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1)
		if got := known[0].Unsupported; !strings.Contains(got, want) || (want == "") != (got == "") {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
}

// every10 is a node with a value every ten seconds from one time to another.
func every10(at map[int][]float64, from, to int, v float64) {
	for o := from; o < to; o += 10 {
		at[o] = []float64{v}
	}
}

// timeout_h and new_group_delay count from a group's own last value too: one
// that goes on reporting isn't resolved, though the window is longer, and one
// back after more than a day is new.
func TestMonitorPercentileSinceItsLast(t *testing.T) {
	const hour, day = 3600, 24 * 3600
	on, stops, back := map[int][]float64{}, map[int][]float64{}, map[int][]float64{}
	every10(on, -day, 5*hour, 200)
	every10(stops, -day, hour, 200)
	every10(back, -30*hour, -24*hour, 50)
	every10(back, hour, 6*hour, 200)
	d := &spread{sent: map[string]map[string]map[int][]float64{"x": {"on": on, "stops": stops}, "y": {"back": back}}}
	for _, c := range []struct {
		query   string
		options map[string]any
		want    map[string]string
	}{
		{"percentile(last_2h):p95:a.distribution{k:x} by {node} > 100", map[string]any{"timeout_h": 1}, map[string]string{"on": "+0", "stops": "+0 -120"}},
		{"max(last_2h):max:a.distribution{k:x} by {node} > 100", map[string]any{"timeout_h": 1}, map[string]string{"on": "+0", "stops": "+0 -120"}},
		{"percentile(last_4h):p95:a.distribution{k:y} by {node} > 100", map[string]any{"new_group_delay": hour}, map[string]string{"back": "+120"}},
		{"max(last_4h):max:a.distribution{k:y} by {node} > 100", map[string]any{"new_group_delay": hour}, map[string]string{"back": "+120"}},
	} {
		c.options["thresholds"] = map[string]any{"critical": 100}
		_, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{monitor(t, c.query, c.options)}}},
			ddT0, ddT0.Add(4*time.Hour), time.Minute, 1)
		if got := did(fs, ddT0); !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.query, got, c.want)
		}
	}
}

// What is asked of a distribution is what was planned before its type was known,
// so that monitors of one query share it.
func TestMonitorDistributionAsPlanned(t *testing.T) {
	at := map[int][]float64{}
	every10(at, -3*24*3600, 3600, 200)
	for _, query := range []string{
		"avg(last_5m):avg:a.distribution{k:x} by {node} > 1",
		"sum(last_5m):max:a.distribution{k:x} by {node} > 1",
		"percentile(last_5m):p95:a.distribution{k:x} by {node} > 1",
		"avg(last_5m):p95:a.distribution{k:x} by {node} > 1",
		"avg(last_5m):avg:a.distribution{k:x} by {node} + max:a.distribution{k:x} by {node} > 1",
		"avg(last_5m):avg:a.distribution{k:x} by {node}.rollup(avg, 60) > 1",
		"avg(last_1h):sum:a.distribution{k:x} by {node} > 1",
		"avg(last_1h):count:a.distribution{k:x} by {node} > 1",
		"avg(last_1d):sum:a.distribution{k:x} by {node} > 1",
		"sum(last_5m):max:a.distribution{k:x} by {node}.as_rate() > 1",
		"sum(last_5m):sum:a.distribution{k:x} by {node}.as_count().fill(zero) > 1",
	} {
		d := &spread{sent: map[string]map[string]map[int][]float64{"x": {"a": at}}}
		r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": 1}})
		var planned []string
		for _, a := range monitorRanges(typed(context.Background(), WithDatadog(noHistory{}, d), r), ddT0, ddT0.Add(time.Hour)) {
			planned = append(planned, a.expr)
		}
		if got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(time.Hour), time.Minute); err != nil || len(got) != 1 {
			t.Errorf("%s: %v, %v", query, got, err)
		}
		if len(d.asked) > len(planned) {
			t.Errorf("%s: %d requests, %d planned", query, len(d.asked), len(planned))
		}
		for _, q := range d.asked {
			if !slices.Contains(planned, q) {
				t.Errorf("%s: asked %s, and planned %q", query, q, planned)
			}
		}
	}
}

// An average, a sum and a maximum of a distribution are of its groups' own
// points, however they come and go.
func TestMonitorDistributionEvaluated(t *testing.T) {
	const minutes = 120
	rnd := rand.New(rand.NewPCG(3, 4))
	nodes := map[string]map[int][]float64{}
	for node, share := range map[string]float64{"most": 0.9, "half": 0.5, "seldom": 0.04, "all": 1} {
		at := map[int][]float64{}
		for o := -2 * 24 * 3600; o < minutes*60; o += 10 {
			if rnd.Float64() < share && (node == "all" || o/600%7 != 3) {
				at[o] = []float64{float64(rnd.IntN(200)), float64(rnd.IntN(50))}
			}
		}
		nodes[node] = at
	}
	n := 0
	for _, together := range []bool{true, false} {
		for node := range nodes {
			sent := nodes
			if !together {
				sent = map[string]map[int][]float64{node: nodes[node]}
			}
			d := &spread{sent: map[string]map[string]map[int][]float64{"x": sent}}
			for _, c := range []struct {
				how, space string
				over       float64
			}{{"avg", "avg", 62}, {"avg", "max", 105}, {"sum", "max", 1500}, {"max", "avg", 115}, {"min", "max", 30}} {
				r := monitor(t, fmt.Sprintf("%s(last_5m):%s:a.distribution{k:x} by {node} > %v", c.how, c.space, c.over),
					map[string]any{"thresholds": map[string]any{"critical": c.over}, "on_missing_data": "resolve"})
				got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(minutes*time.Minute), time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				fired := map[int]bool{}
				for _, s := range got {
					if s.Labels["node"] == node {
						for _, x := range s.Samples {
							fired[int(x.T.Sub(ddT0)/time.Minute)] = true
						}
					}
				}
				for e := range minutes + 1 {
					var points []float64
					for o := e*60 - 300; o < e*60; o += 10 {
						if vs := nodes[node][o]; len(vs) > 0 {
							points = append(points, aggregated(c.space, vs))
						}
					}
					n++
					if want := len(points) > 0 && aggregated(c.how, points) > c.over; want != fired[e] {
						t.Errorf("%s, with others %v, %s at %d: fired %v, of %v", r.Monitor.Query.Inner(time.Minute), together, node, e, fired[e], points)
						break
					}
				}
			}
		}
	}
	if n < 4000 {
		t.Errorf("only %d evaluations", n)
	}
}
