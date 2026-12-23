package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// several stands in for Datadog with several metrics, each a filled of its
// own: a.gauge and a.count, told apart by a tag k, of which each has groups by
// node.
type several struct {
	sent  map[string]map[string]map[int]float64 // by k and node, seconds after ddT0
	max   int
	asked []string
}

func (*several) MetricType(_ context.Context, m string) (string, error) {
	return strings.TrimPrefix(m, "a."), nil
}

func (d *several) MaxSamples() int { return d.max }

func (d *several) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	d.asked = append(d.asked, fmt.Sprint(expr, " ", start.Unix(), " ", end.Unix(), " ", step))
	if strings.Contains(expr, " / ") {
		return nil, fmt.Errorf("asked for arithmetic: %s", expr)
	}
	groups := d.groups(expr)
	if len(groups) == 0 {
		return nil, nil
	}
	return newFilled(groups).QueryRange(ctx, expr, start, end, step)
}

// groups are the points of a query's groups: of all its nodes as one without
// by, their sum or average.
func (d *several) groups(expr string) map[string]map[int]float64 {
	_, scope, _ := strings.Cut(expr, "{k:")
	scope, _, _ = strings.Cut(scope, "}")
	k, only, one := strings.Cut(scope, ",node:")
	out, n := map[string]map[int]float64{}, map[int]float64{}
	for node, pts := range d.sent[k] {
		if one && node != only {
			continue
		}
		if !strings.Contains(expr, "} by {") {
			node = ""
		}
		if out[node] == nil {
			out[node] = map[int]float64{}
		}
		for o, v := range pts {
			if strings.Contains(expr, "as_rate") {
				v /= 10 // a count's rate, each point ten seconds of it
			}
			out[node][o] += v
			n[o]++
		}
	}
	if strings.Contains(expr, "avg:a.") && out[""] != nil {
		for o := range out[""] {
			out[""][o] /= n[o]
		}
	}
	return out
}

// What a real account was sent on 2026-12-24 and what its monitors on it did
// (docs/design/datadog.md, "Arithmetic"): each node is a case, such as errors
// that stop, and each monitor a shape of query. The points are runs of one
// value, [from, to, every, value] in seconds; what a group did is the minutes
// it began (+) and ended (-) firing. The data is moved so that a replay's
// evaluations, on whole minutes, are at the second the monitor's were: its
// events', or, of one, that its values say, some seconds before. Left out is
// one whose evaluations came a second after a point they didn't have yet.
func TestMonitorArithmeticAsRecorded(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-arithmetic.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded []struct {
		Minutes  int
		Sent     map[string]map[string][][4]float64
		Monitors []struct {
			Query, Missing string
			Full           bool
			Second         int
			Did            map[string]string
		}
	}
	if err := json.Unmarshal(b, &recorded); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, rec := range recorded {
		for _, c := range rec.Monitors {
			n++
			d := &several{sent: map[string]map[string]map[int]float64{}}
			for k, nodes := range rec.Sent {
				d.sent[k] = map[string]map[int]float64{}
				for node, runs := range nodes {
					pts := map[int]float64{}
					for _, r := range runs {
						for o := int(r[0]); o <= int(r[1]); o += int(r[2]) {
							pts[o-(c.Second+9)/10*10] = r[3]
						}
					}
					d.sent[k][node] = pts
				}
			}
			r := monitor(t, c.Query, map[string]any{"thresholds": map[string]any{"critical": c.Query[strings.LastIndex(c.Query, " ")+1:]},
				"on_missing_data": c.Missing, "require_full_window": c.Full})
			known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}},
				ddT0, ddT0.Add(time.Duration(rec.Minutes)*time.Minute), time.Minute, 1)
			if known[0].Unsupported != "" {
				t.Fatal(known[0].Unsupported)
			}
			slices.SortFunc(fs, func(a, b firing.Firing) int { return a.Start.Compare(b.Start) })
			got := map[string]string{}
			for _, f := range fs {
				x := fmt.Sprintf("+%v", f.Start.Sub(ddT0).Minutes())
				if !f.End.IsZero() {
					x += fmt.Sprintf(" -%v", f.End.Sub(ddT0).Minutes())
				}
				got[f.Labels["node"]] = strings.TrimSpace(got[f.Labels["node"]] + " " + x)
			}
			if !maps.Equal(got, c.Did) {
				t.Errorf("%s %s\n replayed    %v\n the account %v", c.Query, c.Missing, got, c.Did)
			}
		}
	}
	if n < 100 {
		t.Errorf("only %d monitors", n)
	}
}

// At every evaluation, what arithmetic comes to is what working it out again
// from every point known then says, whatever the window, whether its metrics
// report every ten seconds, seldom, for a while or never, and in one piece of
// what is read or the next.
func TestMonitorArithmeticEvaluated(t *testing.T) {
	const hours = 5
	quick := func(seed uint64) map[int]float64 { return slowly(seed, 0, 10, hours) }
	sent := map[string]map[string]map[int]float64{
		"x": {"a": quick(1), "slow": slowly(2, 20, 240, hours), "stops": join(quick(3), nil, 2*3600), "alone": quick(4), "pauses": join(join(quick(5), nil, 9000), quick(6), 10500), "a while": join(join(nil, quick(7), 5400), nil, 7200)},
		"y": {"a": quick(11), "slow": slowly(12, 50, 420, hours), "stops": quick(13), "never": quick(14), "pauses": slowly(15, 0, 60, hours)},
	}
	for _, c := range []struct{ x, y, math string }{
		{"avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y} by {node}", "X / Y"},
		{"avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y}", "X - Y * 2"},
		{"sum:a.count{k:x} by {node}.as_rate()", "sum:a.count{k:y} by {node}.as_rate()", "X + Y"},
		{"sum:a.count{k:x} by {node}.as_rate()", "sum:a.count{k:y}.as_rate()", "X / Y"},
		{"sum:a.count{k:x} by {node}.as_count()", "sum:a.count{k:y} by {node}.as_count()", "100 * X / (X + Y)"},
		{"sum:a.count{k:x} by {node}.as_count()", "sum:a.count{k:y} by {node}", "X / Y"},
		{"sum:a.count{k:x} by {node}", "avg:a.gauge{k:none}", "X - Y"},
		{"sum:a.count{k:x} by {node}.as_count()", "avg:a.gauge{k:y} by {node}", "X - Y"},
		{"sum:a.count{k:x} by {node}.as_rate()", "avg:a.gauge{k:y} by {node}", "X - Y"},
	} {
		for _, agg := range []string{"avg", "sum", "min", "max"} {
			for _, window := range []int{1, 5, 45} {
				for _, delay := range []int{0, 70} {
					query := strings.NewReplacer("X", c.x, "Y", c.y).Replace(c.math)
					d := &several{sent: sent}
					r := monitor(t, fmt.Sprintf("%s(last_%dm):%s > 50", agg, window, query), map[string]any{"thresholds": th(50), "evaluation_delay": delay})
					from, to := ddT0.Add(time.Hour), ddT0.Add(4*time.Hour)
					series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, to, true, true)
					if err != nil {
						t.Fatal(err)
					}
					got := map[string]map[int]float64{}
					for _, s := range series {
						got[s.Labels["node"]] = map[int]float64{}
						for _, p := range s.Samples {
							got[s.Labels["node"]][int(p.T.Sub(ddT0)/time.Second)] = p.V
						}
					}
					again := newWorked(d, r.Monitor.Query)
					wrong := 0
					for _, node := range []string{"a", "slow", "stops", "alone", "never", "pauses", "a while"} {
						for e := 3600; e <= 4*3600; e += 60 {
							v, ok := got[node][e]
							w, some := again.at(node, e, delay)
							if ok != some || ok && math.Abs(v-w) > 1e-6*max(1, math.Abs(w)) {
								if wrong++; wrong < 3 {
									t.Errorf("%s(last_%dm):%s, %ds late, of %s at %d: %v %v, want %v %v", agg, window, query, delay, node, e, v, ok, w, some)
								}
							}
						}
					}
				}
			}
		}
	}
}

// worked works a query out at an evaluation from all the points there are.
type worked struct {
	q     rules.MonitorQuery
	of    []rules.MonitorQuery
	data  []*filled
	times []int
}

func newWorked(d *several, q rules.MonitorQuery) *worked {
	x := &worked{q: q, of: q.Metrics()}
	for _, m := range x.of {
		f := newFilled(d.groups(m.Inner(rules.Finest)))
		x.data, x.times = append(x.data, f), append(x.times, f.times...)
	}
	slices.Sort(x.times)
	x.times = slices.Compact(x.times)
	return x
}

func (x *worked) value(i int, node string, t, e int) (float64, bool) {
	if len(x.of[i].By) == 0 {
		node = ""
	}
	d := x.data[i]
	if d.groups[node] == nil {
		return 0, false
	}
	if x.of[i].Mod != "" {
		v, ok := d.groups[node][t]
		return v, ok
	}
	return d.value(node, t, e+60)
}

func (x *worked) at(node string, e, delay int) (float64, bool) {
	end := e - delay
	start := end - int(x.q.Window/time.Second)
	i, _ := slices.BinarySearch(x.times, start)
	j, _ := slices.BinarySearch(x.times, end)
	ts := x.times[i:j]
	vals := make([]float64, len(x.of))
	there, missing := false, false
	gauge := slices.ContainsFunc(x.of, func(m rules.MonitorQuery) bool { return m.Mod == "" && strings.HasSuffix(m.Metric, "gauge") })
	// gone says no group has a value of it in the window.
	gone := make([]bool, len(x.of))
	for i := range x.of {
		if _, ok := x.value(i, node, end, e); ok || !gauge {
			continue // for speed: it isn't, or isn't asked
		}
		gone[i] = true
		for node := range x.data[i].groups {
			gone[i] = gone[i] && !slices.ContainsFunc(ts, func(t int) bool { _, ok := x.value(i, node, t, e); return ok })
		}
	}
	of := make([]map[int]float64, len(x.of))
	for i, m := range x.of {
		of[i] = map[int]float64{}
		for _, t := range ts {
			if v, ok := x.value(i, node, t, e); ok {
				of[i][t] = v
			}
		}
		there = there || len(of[i]) > 0 && len(m.By) > 0
		missing = missing || gauge && len(of[i]) == 0 && !gone[i]
		if len(of[i]) > 0 {
			vals[i] = aggregate(x.q.TimeAgg, of[i])
		}
	}
	if x.q.Counted() {
		v := x.q.Value(vals)
		return v, there && !missing && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	began := math.MaxInt
	for i, m := range x.of {
		if p := x.data[i].own[node]; len(p) > 0 && len(m.By) > 0 {
			began = min(began, p[0])
		}
	}
	all := map[int]float64{}
next:
	for _, t := range ts {
		if t < began {
			continue
		}
		for i := range x.of {
			v, ok := of[i][t]
			if !ok && gauge && !gone[i] {
				continue next
			}
			vals[i] = v
		}
		if v := x.q.Value(vals); !math.IsNaN(v) && !math.IsInf(v, 0) {
			all[t] = v
		}
	}
	return aggregate(x.q.TimeAgg, all), (there || !gauge) && len(all) > 0
}

// evens are the points of a value every ten seconds of [from, to), in minutes.
func evens(v float64, from, to int) map[int]float64 {
	out := map[int]float64{}
	for o := from * 60; o < to*60; o += 10 {
		out[o] = v
	}
	return out
}

// What arithmetic does at the edges of its data, as a monitor of one metric
// does: a group with nothing of its own, a division by zero no evaluation
// works out any more, and data that stopped.
func TestMonitorArithmeticStates(t *testing.T) {
	const e, h = "sum:a.count{k:e} by {node}", "sum:a.count{k:h}"
	sent := func(e, h map[string]map[int]float64) *several {
		return &several{sent: map[string]map[string]map[int]float64{"e": e, "h": h}}
	}
	nodes := func(a, b map[int]float64) map[string]map[int]float64 {
		return map[string]map[int]float64{"n1": a, "n2": b}
	}
	low := sent(nodes(evens(0, 24*60, 24*60+30), evens(5, 0, 30*60)), nodes(evens(10, 0, 30*60), nil))
	stops := sent(nodes(evens(5, 0, 25*60), evens(5, 0, 30*60)), nodes(evens(1, 0, 24*60+20), evens(1, 0, 30*60)))
	// Requests are of 0 for ten minutes, and then all of it stops.
	zero := sent(nodes(evens(50, 0, 24*60+70), nil), nodes(join(evens(10, 0, 24*60+60), evens(0, 24*60+60, 24*60+70), 86400+3600), nil))
	for _, c := range []struct {
		what  string
		d     *several
		query string
		opts  map[string]any
		want  string // n1's firings, minutes from the period's start, a day in
	}{
		{"it has data for 30 minutes and then is 0, the total always", low, "avg(last_5m):" + e + ".as_rate() / " + h + ".as_rate() < 0.01", map[string]any{"on_missing_data": "resolve"}, "[1,on)"},
		{"and a count with neither", low, "avg(last_5m):" + e + " / " + h + " < 0.01", map[string]any{"on_missing_data": "resolve"}, "[1,on)"},
		{"a division by zero is all the window holds", zero, "avg(last_5m):" + e + ".as_rate() / " + h + ".as_rate() > 1", map[string]any{"on_missing_data": "resolve"}, "[0,75)"},
		{"a gauge stops and a rate goes on", stops, "avg(last_5m):" + e + ".as_rate() - avg:a.gauge{k:h} by {node} > -5", map[string]any{"timeout_h": 1}, "[0,85)"},
		{"and a count, whose window holds what the gauge is filled in with", stops, "sum(last_5m):" + e + ".as_count() - avg:a.gauge{k:h} by {node} > 5", map[string]any{"timeout_h": 1}, "[0,89)"},
	} {
		r := monitor(t, c.query, map[string]any{"thresholds": map[string]any{"critical": c.query[strings.LastIndex(c.query, " ")+1:]}})
		for k, v := range c.opts {
			switch k {
			case "on_missing_data":
				r.Monitor.OnMissing = v.(string)
			case "timeout_h":
				r.Monitor.Timeout = time.Duration(v.(int)) * time.Hour
			}
		}
		from := ddT0.Add(24 * time.Hour)
		for _, warm := range []bool{true, false} {
			series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, c.d), r, from, from.Add(3*time.Hour), false, warm)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, f := range monitorFirings(r, series, from.Add(3*time.Hour)) {
				if f.Labels["node"] != "n1" {
					continue
				}
				end := "on"
				if !f.End.IsZero() {
					end = fmt.Sprint(f.End.Sub(from).Minutes())
				}
				got += fmt.Sprintf("[%v,%s)", f.Start.Sub(from).Minutes(), end)
			}
			if got != c.want {
				t.Errorf("%s (warm %v): %s, want %s", c.what, warm, got, c.want)
			}
		}
	}
}

// A group that was there before the period isn't new in it, and one whose data
// had stopped is known, whether or not evaluations before it were worked out.
func TestMonitorArithmeticBefore(t *testing.T) {
	from := ddT0.Add(24 * time.Hour)
	d := &several{sent: map[string]map[string]map[int]float64{
		"x": {"a": evens(4, 0, 27*60), "b": evens(4, 0, 24*60-10)},
		"y": {"a": evens(2, 0, 27*60), "b": evens(2, 0, 24*60-10)},
	}}
	for _, c := range []struct {
		query string
		opts  map[string]any
	}{
		{"avg(last_5m):avg:a.gauge{k:x} by {node}%s > 1", map[string]any{"new_group_delay": 3600}},
		{"sum(last_5m):sum:a.count{k:x} by {node}.as_count()%s < 1", map[string]any{"on_missing_data": "default"}},
	} {
		c.opts["thresholds"] = th(1)
		for _, values := range []bool{false, true} {
			var got []int
			for _, math := range []string{"", " * 1"} {
				r := monitor(t, fmt.Sprintf(c.query, math), c.opts)
				series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, from.Add(2*time.Hour), values, false)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, s := range series {
					n += len(s.Samples)
				}
				got = append(got, n)
			}
			if got[0] != got[1] || got[0] == 0 {
				t.Errorf("%s, values %v: %d evaluations, and %d as arithmetic", c.query, values, got[0], got[1])
			}
		}
	}
}

// Arithmetic of many groups is asked in parts that --max-samples holds, and its
// requests are otherwise those planned.
func TestMonitorArithmeticWithin(t *testing.T) {
	from := ddT0.Add(24 * time.Hour)
	d := &several{sent: map[string]map[string]map[int]float64{"x": {}, "y": {}}}
	for i := range 20 {
		d.sent["x"][fmt.Sprint(i)], d.sent["y"][fmt.Sprint(i)] = evens(4, 0, 25*60), evens(2, 0, 25*60)
	}
	r := monitor(t, "avg(last_5m):avg:a.gauge{k:x} by {node} / avg:a.gauge{k:y} by {node} > 1", map[string]any{"thresholds": th(1)})
	for _, most := range []int{0, 200_000} {
		d.max, d.asked = most, nil
		series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, from.Add(10*time.Minute), false, true)
		if err != nil || len(series) != 20 {
			t.Fatalf("within %d: %d groups, %v", most, len(series), err)
		}
		var plan []string
		for _, a := range monitorRanges(r, from, from.Add(10*time.Minute)) {
			plan = append(plan, fmt.Sprint(a.expr, " ", a.start.Unix(), " ", a.end.Unix(), " ", a.step))
		}
		slices.Sort(plan)
		slices.Sort(d.asked)
		if same := slices.Equal(plan, d.asked); same != (most == 0) {
			t.Errorf("within %d: asked %d times, %d planned", most, len(d.asked), len(plan))
		}
	}
}
