package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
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

// several stands in for Datadog with several metrics, each a filled of its
// own: a.gauge, a.count and a.bare, told apart by a tag k, of which each has groups by
// node.
type several struct {
	sent  map[string]map[string]map[int]float64 // by k and node, seconds after ddT0
	max   int
	mu    sync.Mutex // rules are replayed side by side
	asked []string
}

func (*several) MetricType(_ context.Context, m string) (string, time.Duration, error) {
	if m == "a.bare" {
		return "count", 0, nil // sent with no interval
	}
	return strings.TrimPrefix(m, "a."), rules.Finest, nil
}

func (d *several) MaxSamples() int { return d.max }

func (d *several) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	d.mu.Lock()
	d.asked = append(d.asked, fmt.Sprint(expr, " ", start.Unix(), " ", end.Unix(), " ", step))
	d.mu.Unlock()
	if strings.Contains(expr, " / ") {
		return nil, fmt.Errorf("asked for arithmetic: %s", expr)
	}
	groups := d.groups(expr)
	if len(groups) == 0 {
		return nil, nil
	}
	if m := rolledUp.FindStringSubmatch(expr); m != nil {
		if start.Unix()%int64(step/time.Second) != 0 || end.Unix()%int64(step/time.Second) != 0 {
			return nil, fmt.Errorf("asked for a part of an interval: %s from %s", expr, start)
		}
		return d.rolled(expr, m[1], strings.Contains(expr, "as_rate"), strings.Contains(expr, ".fill(null)"), start, end, step), nil
	}
	return asFilled(newFilled(groups), expr).QueryRange(ctx, expr, start, end, step)
}

// filledIn is a query's own .fill().
var filledIn = regexp.MustCompile(`\.fill\((\w+), ([0-9]+)\)`)

// asFilled has f fill in as the query's own .fill() says.
func asFilled(f *filled, expr string) *filled {
	if m := filledIn.FindStringSubmatch(expr); m != nil {
		f.fill = m[1]
		f.after, _ = strconv.Atoi(m[2])
		if f.fill == "zero" && strings.Contains(expr, "avg:a.") {
			f.fill = "null" // as an account had it
		}
	}
	return f
}

var rolledUp = regexp.MustCompile(`\.rollup\(([a-z]+), [0-9]+\)$`)

// began is when the interval of a .rollup() that o is in did, on the clock.
func began(o, every int) int {
	clock := int(ddT0.Unix())
	return (o+clock)/every*every - clock
}

// rolled answers a query's own .rollup(): a value at each interval's start, of
// each source by itself (node|source), filled in, unless null, as points are,
// and then the group's.
func (d *several) rolled(expr, how string, rate, null bool, start, end time.Time, step time.Duration) []prom.Series {
	every := int(step / time.Second)
	_, scope, _ := strings.Cut(expr, "{k:")
	scope, _, _ = strings.Cut(scope, "}")
	k, only, one := strings.Cut(scope, ",node:")
	of := map[string]map[int]float64{} // by source, each interval
	for source, pts := range d.sent[k] {
		if node, _, _ := strings.Cut(source, "|"); one && node != only {
			continue
		}
		in := map[int]map[int]float64{}
		for o, v := range pts {
			if b := began(o, every); in[b] == nil {
				in[b] = map[int]float64{o: v}
			} else {
				in[b][o] = v
			}
		}
		of[source] = map[int]float64{}
		for b, vs := range in {
			of[source][b] = aggregate(how, vs)
			if rate {
				of[source][b] /= float64(every)
			}
		}
	}
	space, _, _ := strings.Cut(expr, ":")
	sources := asFilled(newFilled(of), expr)
	all := map[string]map[int]float64{}
	for _, b := range sources.times {
		vs := map[string]map[int]float64{}
		for i, source := range slices.Sorted(maps.Keys(of)) {
			node, _, _ := strings.Cut(source, "|")
			if !strings.Contains(expr, "} by {") {
				node = ""
			}
			v, ok := of[source][b]
			if !ok && !null {
				v, ok = sources.value(source, b, math.MaxInt)
			}
			if ok {
				if vs[node] == nil {
					vs[node] = map[int]float64{}
				}
				vs[node][i] = v
			}
		}
		for node, vs := range vs {
			if all[node] == nil {
				all[node] = map[int]float64{}
			}
			all[node][b] = aggregate(space, vs)
		}
	}
	f := asFilled(newFilled(all), expr)
	var out []prom.Series
	for _, node := range slices.Sorted(maps.Keys(all)) {
		s := prom.Series{Labels: map[string]string{}}
		if node != "" {
			s.Labels["node"] = node
		}
		for _, b := range f.times {
			t := ddT0.Add(time.Duration(b) * time.Second)
			v, ok := all[node][b]
			if !ok && !null {
				v, ok = f.value(node, b, math.MaxInt)
			}
			if ok && !t.Before(start) && t.Before(end) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out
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
		node, _, _ = strings.Cut(node, "|")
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
	likeTheAccount(t, "testdata/datadog-arithmetic.json", 100)
}

// And of .rollup() ("Rollups"): the points are on the clock as they were,
// clock seconds into an hour, and a fifth number of a run is what each of its
// points is more than the one before. A window is of whole minutes there,
// whatever the second, but an interval that isn't over is of the points there
// were by it: left out are monitors with one that were evaluated outside the
// ten seconds, about the half minute, that have the points a replay takes, and
// windows of a day or more, evaluated every ten minutes or thirty.
func TestMonitorRollupAsRecorded(t *testing.T) {
	likeTheAccount(t, "testdata/datadog-rollup.json", 150)
}

// And of change() and pct_change() ("Changes"), the points from most of an hour
// before the start on.
func TestMonitorChangeAsRecorded(t *testing.T) {
	likeTheAccount(t, "testdata/datadog-change.json", 100)
}

// And of .fill() and default_zero() ("Fills and zeros").
func TestMonitorFillAsRecorded(t *testing.T) {
	likeTheAccount(t, "testdata/datadog-fill.json", 100)
}

// And of timeshift() and such ("Time shifts").
func TestMonitorTimeshiftAsRecorded(t *testing.T) {
	likeTheAccount(t, "testdata/datadog-shift.json", 290)
}

// And of top() and such ("The top groups").
func TestMonitorTopAsRecorded(t *testing.T) {
	likeTheAccount(t, "testdata/datadog-top.json", 150)
}

// The monitors of an account on the top groups of a metric at another time, by
// each way of ranking, are replayed to the minute.
func TestMonitorTopShiftedAsRecorded(t *testing.T) {
	likeTheAccount(t, "testdata/datadog-top-shift.json", 150)
}

// The monitors of an account on what a metric was a week, or 28 days, before are
// replayed to the minute.
func TestMonitorWeekBeforeAsRecorded(t *testing.T) {
	likeTheAccount(t, "testdata/datadog-week.json", 50)
}

func likeTheAccount(t *testing.T, file string, least int) {
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var recorded []struct {
		Minutes  int
		Clock    *int
		Sent     map[string]map[string][][]float64
		Monitors []struct {
			Query, Missing string
			Full           bool
			Second, Delay  int
			More           map[string]any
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
			by, start := -(c.Second+9)/10*10, ddT0
			if rec.Clock != nil {
				by = (*rec.Clock - int(ddT0.Unix()%3600) + 3600) % 3600
				start = start.Add(time.Duration(by) * time.Second)
			}
			for k, nodes := range rec.Sent {
				d.sent[k] = map[string]map[int]float64{}
				for node, runs := range nodes {
					pts := map[int]float64{}
					for _, r := range runs {
						v := r[3]
						for o := int(r[0]); o <= int(r[1]); o += int(r[2]) {
							pts[o+by] = v
							if len(r) > 4 {
								v += r[4]
							}
						}
					}
					d.sent[k][node] = pts
				}
			}
			options := map[string]any{"thresholds": map[string]any{"critical": c.Query[strings.LastIndex(c.Query, " ")+1:]},
				"on_missing_data": c.Missing, "require_full_window": c.Full, "evaluation_delay": c.Delay}
			maps.Copy(options, c.More)
			r := monitor(t, c.Query, options)
			known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}},
				start, start.Add(time.Duration(rec.Minutes)*time.Minute), time.Minute, 1)
			if known[0].Unsupported != "" {
				t.Fatal(known[0].Unsupported)
			}
			slices.SortFunc(fs, func(a, b firing.Firing) int { return a.Start.Compare(b.Start) })
			got := map[string]string{}
			for _, f := range fs {
				x := fmt.Sprintf("+%v", f.Start.Sub(start).Minutes())
				if !f.End.IsZero() {
					x += fmt.Sprintf(" -%v", f.End.Sub(start).Minutes())
				}
				got[f.Labels["node"]] = strings.TrimSpace(got[f.Labels["node"]] + " " + x)
			}
			if !maps.Equal(got, c.Did) {
				t.Errorf("%s %s %v\n replayed    %v\n the account %v", c.Query, c.Missing, c.More, got, c.Did)
			}
		}
	}
	if n < least {
		t.Errorf("only %d monitors", n)
	}
}

// At every evaluation, what a .rollup() comes to is what working it out again
// from every point known then says: the intervals that begin in the window, an
// unfinished one of the points there are, and a gauge's between them filled in.
func TestMonitorRollupEvaluated(t *testing.T) {
	// The evaluations are about where one stops, and another pauses.
	const hours, known, from, to = 4, 85, 6900, 10800
	quick := func(seed uint64) map[int]float64 { return slowly(seed, 0, 10, hours) }
	sent := map[string]map[string]map[int]float64{"x": {
		"a": quick(1), "slow": slowly(2, 20, 240, hours), "slower": slowly(3, 50, 420, hours), "stops": join(quick(4), nil, 2*3600),
		"pauses": join(join(quick(5), nil, 9000), quick(6), 10500), "two|a": quick(7), "two|b": quick(8),
	}}
	nodes := []string{"a", "slow", "slower", "stops", "pauses", "two"}
	for _, m := range []struct{ query, mod, space string }{
		{"avg:a.gauge{k:x} by {node}", "", "avg"},
		{"sum:a.count{k:x} by {node}.as_count()", "as_count", "sum"},
		{"sum:a.count{k:x} by {node}.as_rate()", "as_rate", "sum"},
	} {
		for _, roll := range []struct {
			how   string
			every int
		}{{"avg", 20}, {"max", 60}, {"sum", 90}, {"avg", 300}, {"sum", 300}, {"count", 420}, {"min", 600}, {"avg", 3600}} {
			t.Run(fmt.Sprintf("%s.rollup(%s, %d)", m.query, roll.how, roll.every), func(t *testing.T) {
				t.Parallel()
				// Of an unfinished interval a group's sources are brought together first,
				// which a maximum of a sum or an average of them isn't the same after.
				whole := roll.how != "max" && roll.how != "min"
				// Those that end within what an evaluation knows are read whole: one
				// that began after the window then counts once it is over.
				unfinished := roll.every >= 300
				for _, agg := range []string{"avg", "sum", "max"} {
					if m.mod == "as_count" && agg != "sum" {
						continue
					}
					for _, window := range []int{1, 5, 45} {
						for _, delay := range []int{0, 70} {
							d := &several{sent: sent}
							r := monitor(t, fmt.Sprintf("%s(last_%dm):%s.rollup(%s, %d) > 50", agg, window, m.query, roll.how, roll.every), map[string]any{"thresholds": th(50), "evaluation_delay": delay})
							series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(from*time.Second), ddT0.Add(to*time.Second), true, true)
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
							wrong := 0
							for e := from; e <= to; e += 60 {
								end := (e - delay) / 60 * 60
								// What each group's intervals come to by then.
								vals, starts := map[string]map[int]float64{}, map[int]bool{}
								for source, pts := range sent["x"] {
									node, _, _ := strings.Cut(source, "|")
									in := map[int]map[int]float64{}
									for o, v := range pts {
										if o < e+known && o >= end-window*60-7200 {
											b := began(o, roll.every)
											if !unfinished && b+roll.every > e+known {
												continue
											}
											if in[b] == nil {
												in[b] = map[int]float64{}
											}
											in[b][o] = v
										}
									}
									if vals[node] == nil {
										vals[node] = map[int]float64{}
									}
									for b, ps := range in {
										v := aggregate(roll.how, ps)
										if m.mod == "as_rate" {
											over := roll.every
											if roll.how == "sum" {
												over = min(over, e+90-b)
											}
											v /= float64(over)
										}
										if node == "two" && m.space == "avg" {
											v /= 2
										}
										vals[node][b] += v
										starts[b] = true
									}
								}
								f := newFilled(vals)
								for _, node := range nodes {
									if node == "two" && unfinished && !whole {
										continue
									}
									all := map[int]float64{}
									for b := range starts {
										if b < end-window*60 || b >= end {
											continue
										}
										v, ok := vals[node][b]
										if !ok && m.mod == "" {
											v, ok = f.value(node, b, math.MaxInt)
										}
										if ok {
											all[b] = v
										}
									}
									v, ok := got[node][e]
									w := aggregate(agg, all)
									if ok != (len(all) > 0) || ok && math.Abs(v-w) > 1e-6*max(1, math.Abs(w)) {
										if wrong++; wrong < 3 {
											t.Errorf("%s(last_%dm):%s.rollup(%s, %d), %ds late, of %s at %d: %v %v, want %v %v", agg, window, m.query, roll.how, roll.every, delay, node, e, v, ok, w, len(all) > 0)
										}
									}
								}
							}
						}
					}
				}
			})
		}
	}
}

// What a .rollup() does where its intervals are long, or not of a day, or its
// sources report in turn.
func TestMonitorRollupLong(t *testing.T) {
	const from = 61
	every := func(v float64, at, every, hours int) map[int]float64 {
		m := map[int]float64{}
		for o := at; o < hours*3600; o += every {
			m[o] = v
		}
		return m
	}
	steady := every(100, 0, 10, 30)
	for _, c := range []struct {
		what  string
		sent  map[string]map[int]float64
		query string
		opts  map[string]any
		want  string // minutes from ddT0, of an hour from minute 61
	}{
		{"two sources a minute, half a minute apart, are 200 throughout", map[string]map[int]float64{"n|a": every(100, 0, 60, 30), "n|b": every(100, 30, 60, 30)},
			"avg(last_5m):sum:a.gauge{k:x} by {node}.rollup(avg, 300) < 150", nil, ""},
		{"an interval with no point yet isn't there", map[string]map[int]float64{"n": every(100, 200, 300, 30)},
			"sum(last_10m):sum:a.gauge{k:x} by {node}.rollup(sum, 300) < 150", nil, "[61,62)[66,67)[71,72)[76,77)[81,82)[86,87)[91,92)[96,97)[101,102)[106,107)[111,112)[116,117)[121,on)"},
		{"intervals of seven minutes fill a window", map[string]map[int]float64{"n": steady},
			"avg(last_15m):avg:a.gauge{k:x} by {node}.rollup(avg, 420) > 50", map[string]any{"require_full_window": true}, "[61,on)"},
		{"data that goes on isn't resolved in a long interval", map[string]map[int]float64{"n": steady},
			"avg(last_4h):avg:a.gauge{k:x} by {node}.rollup(avg, 14400) > 50", map[string]any{"timeout_h": 1}, "[61,on)"},
		{"what an interval was fills a window from when it began, shifted", map[string]map[int]float64{"n": steady},
			"avg(last_15m):timeshift(avg:a.gauge{k:x} by {node}.rollup(avg, 300), -60) > 50", map[string]any{"require_full_window": true}, "[61,on)"},
		{"and by more than an interval", map[string]map[int]float64{"n": steady},
			"avg(last_15m):timeshift(avg:a.gauge{k:x} by {node}.rollup(avg, 420), -600) > 50", map[string]any{"require_full_window": true}, "[61,on)"},
		{"a group is new when it was, shifted", map[string]map[int]float64{"n": join(nil, steady, 80*60), "old": steady},
			"avg(last_5m):timeshift(avg:a.gauge{k:x} by {node}, -600) > 50", map[string]any{"new_group_delay": 600}, "[100,on)"},
		{"a group is new from its first point", map[string]map[int]float64{"n": join(nil, steady, 80*60), "old": steady},
			"avg(last_1h):avg:a.gauge{k:x} by {node}.rollup(avg, 3600) > 50", map[string]any{"new_group_delay": 600}, "[90,on)"},
	} {
		opts := map[string]any{"thresholds": map[string]any{"critical": c.query[strings.LastIndex(c.query, " ")+1:]}}
		timeout, _ := c.opts["timeout_h"].(int)
		for k, v := range c.opts {
			if k != "timeout_h" {
				opts[k] = v
			}
		}
		r := monitor(t, c.query, opts)
		r.Monitor.Timeout = time.Duration(timeout) * time.Hour
		start := ddT0.Add(from * time.Minute)
		d := &several{sent: map[string]map[string]map[int]float64{"x": c.sent}}
		series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, start, start.Add(time.Hour), false, false)
		if err != nil {
			t.Errorf("%s: %v", c.what, err)
			continue
		}
		got := ""
		for _, f := range monitorFirings(r, series, start.Add(time.Hour)) {
			if f.Labels["node"] != "n" {
				continue
			}
			end := "on"
			if !f.End.IsZero() {
				end = fmt.Sprint(f.End.Sub(ddT0).Minutes())
			}
			got += fmt.Sprintf("[%v,%s)", f.Start.Sub(ddT0).Minutes(), end)
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
	}
}

// What is read of a .rollup() of many groups is cut into parts that
// --max-samples holds, however it is asked.
func TestMonitorRollupWithin(t *testing.T) {
	d := &several{sent: map[string]map[string]map[int]float64{"x": {}}, max: 37_500}
	for i := range 5 {
		d.sent["x"][fmt.Sprint(i)] = evens(4, 0, 56*60)
	}
	from := ddT0.Add(26 * time.Hour)
	for _, query := range []string{"sum(last_5m):sum:a.count{k:x} by {node}.as_count().rollup(sum, 300) > 5", "avg(last_5m):sum:a.gauge{k:x} by {node}.rollup(avg, 300) > 1"} {
		r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": query[strings.LastIndex(query, " ")+1:]}})
		series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, from.Add(30*time.Hour), false, true)
		if err != nil || len(series) != 5 {
			t.Errorf("%s: %d groups, %v", query, len(series), err)
		}
	}
}

// A group whose rollup is a day's isn't new again each day.
func TestMonitorRollupOfADay(t *testing.T) {
	d := &several{sent: map[string]map[string]map[int]float64{"x": {"n": evens(1, 0, 4*24*60)}}}
	r := monitor(t, "sum(last_1h):sum:a.count{k:x} by {node}.as_count().rollup(sum, 86400) > 5", map[string]any{"thresholds": th(5), "new_group_delay": 7200})
	from := ddT0.Add(24 * time.Hour)
	series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, from.Add(48*time.Hour), true, true)
	if err != nil {
		t.Fatal(err)
	}
	// The hour's window holds a day's start for an hour of each.
	if len(series) != 1 || len(series[0].Samples) != 120 {
		n := 0
		if len(series) > 0 {
			n = len(series[0].Samples)
		}
		t.Errorf("%d groups, %d evaluations", len(series), n)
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
		{"avg:a.gauge{k:x} by {node}", "", "change(%s,last_5m):X"},
		{"avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y} by {node}", "pct_change(%s,7m_ago):X - Y"},
		{"avg:a.gauge{k:x}", "", "pct_change(%s,1m_ago):X"},
		{"sum:a.count{k:x} by {node}.as_count()", "", "change(%s,30m_ago):X"},
		{"sum:a.count{k:x} by {node}.as_count()", "sum:a.count{k:y}.as_count()", "pct_change(%s,last_1h):X / Y"},
		{"sum:a.count{k:x} by {node}.as_rate()", "", "change(%s,last_10m):X"},
		{"sum:a.count{k:x} by {node}.as_count()", "avg:a.gauge{k:y} by {node}", "change(%s,last_5m):X - Y"},
		{"avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y} by {node}", "X / Y"},
		{"avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y}", "X - Y * 2"},
		{"sum:a.count{k:x} by {node}.as_rate()", "sum:a.count{k:y} by {node}.as_rate()", "X + Y"},
		{"sum:a.count{k:x} by {node}.as_rate()", "sum:a.count{k:y}.as_rate()", "X / Y"},
		{"sum:a.count{k:x} by {node}.as_count()", "sum:a.count{k:y} by {node}.as_count()", "100 * X / (X + Y)"},
		{"sum:a.count{k:x} by {node}.as_count()", "sum:a.count{k:y} by {node}", "X / Y"},
		{"sum:a.count{k:x} by {node}", "avg:a.gauge{k:none}", "X - Y"},
		{"sum:a.count{k:x} by {node}.as_count()", "avg:a.gauge{k:y} by {node}", "X - Y"},
		{"sum:a.count{k:x} by {node}.as_rate()", "avg:a.gauge{k:y} by {node}", "X - Y"},
		{"avg:a.gauge{k:x} by {node}.fill(last, 60)", "sum:a.gauge{k:y} by {node}.fill(zero)", "X + Y"},
		{"avg:a.gauge{k:x} by {node}.fill(linear, 600)", "avg:a.gauge{k:y} by {node}.fill(null)", "X - Y"},
		{"sum:a.count{k:x} by {node}.as_rate().fill(last)", "sum:a.count{k:y} by {node}.as_rate().fill(zero, 30)", "X - Y"},
		{"sum:a.count{k:x} by {node}.as_count().fill(linear, 60)", "sum:a.count{k:y} by {node}.as_count()", "X - Y"},
		{"avg:a.gauge{k:x} by {node}", "", "timeshift(X, -420)"},
		{"avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y}", "X / hour_before(X - Y)"},
		{"avg:a.gauge{k:x} by {node}", "", "timeshift(X, -300) - timeshift(timeshift(X, -300), -420)"},
		{"sum:a.count{k:x} by {node}.as_count()", "", "X / timeshift(X, -600)"},
		{"sum:a.count{k:x} by {node}.as_rate()", "avg:a.gauge{k:y} by {node}", "timeshift(X, -90) + Y"},
		{"avg:a.gauge{k:x} by {node}", "", "change(%s,5m_ago):timeshift(X, -120)"},
	} {
		for _, agg := range []string{"avg", "sum", "min", "max"} {
			for _, window := range []int{1, 5, 45} {
				for _, delay := range []int{0, 70} {
					form := c.math
					if !strings.Contains(form, "change(") {
						form = "%s:" + form
					}
					if strings.HasSuffix(c.x, "as_count()") && c.y == "" && agg != "sum" {
						continue
					}
					query := fmt.Sprintf(strings.NewReplacer("X", c.x, "Y", c.y).Replace(form), fmt.Sprintf("%s(last_%dm)", agg, window))
					d := &several{sent: sent}
					r := monitor(t, query+" > 50", map[string]any{"thresholds": th(50), "evaluation_delay": delay})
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
									t.Errorf("%s, %ds late, of %s at %d: %v %v, want %v %v", query, delay, node, e, v, ok, w, some)
								}
							}
						}
					}
				}
			}
		}
	}
}

// A default_zero() has a value at every interval: worked out again at each
// from every point known then, the arithmetic written out beside the query.
func TestMonitorZerosEvaluated(t *testing.T) {
	const hours = 5
	quick := func(seed uint64) map[int]float64 { return slowly(seed, 0, 10, hours) }
	d := &several{sent: map[string]map[string]map[int]float64{
		"x": {"a": quick(1), "slow": slowly(2, 20, 240, hours), "slower": slowly(3, 50, 840, hours), "stops": join(quick(4), nil, 2*3600), "alone": quick(5), "pauses": join(join(quick(6), nil, 9000), quick(7), 11000)},
		"y": {"a": slowly(11, 0, 60, hours), "slow": slowly(12, 50, 420, hours), "slower": quick(13), "stops": quick(14), "never": quick(15), "pauses": join(quick(16), nil, 10000)},
	}}
	const gx, gy, rx, ry = "avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y} by {node}", "sum:a.count{k:x} by {node}.as_rate()", "sum:a.count{k:y} by {node}.as_rate()"
	type value = func(x, y float64, on, too bool) (float64, bool)
	either, both := func(x, y bool) bool { return x || y }, func(x, y bool) bool { return x && y }
	first := func(x, _ bool) bool { return x }
	for _, c := range []struct {
		x, y, math string
		// grid is the interval by the window, in minutes, in seconds.
		grid  map[int]int
		there func(x, y bool) bool
		v     value
	}{
		{gx, "", "default_zero(X)", map[int]int{1: 1, 5: 2, 20: 5, 45: 10}, first, func(x, _ float64, _, _ bool) (float64, bool) { return x, true }},
		{gx + ".fill(null)", "", "default_zero(X)", map[int]int{1: 1, 5: 2, 20: 5}, first, func(x, _ float64, _, _ bool) (float64, bool) { return x, true }},
		{gx + ".fill(last, 60)", "", "100 - default_zero(X)", map[int]int{5: 2}, first, func(x, _ float64, _, _ bool) (float64, bool) { return 100 - x, true }},
		{rx, "", "default_zero(X)", map[int]int{1: 10, 5: 10, 20: 10}, first, func(x, _ float64, _, _ bool) (float64, bool) { return x, true }},
		{gx, gy, "default_zero(X) + default_zero(Y)", map[int]int{1: 1, 5: 2}, either, func(x, y float64, _, _ bool) (float64, bool) { return x + y, true }},
		{gx, gy, "X + default_zero(Y)", map[int]int{5: 2, 45: 10}, both, func(x, y float64, on, _ bool) (float64, bool) { return x + y, on }},
		{gx, gy, "default_zero(X / Y)", map[int]int{5: 2, 45: 10}, both, func(x, y float64, on, too bool) (float64, bool) {
			if !on || !too || y == 0 {
				return 0, true
			}
			return x / y, true
		}},
		{gx, "", "change(%s,7m_ago):default_zero(X)", map[int]int{1: 1, 5: 2}, either, func(x, y float64, _, _ bool) (float64, bool) { return x - y, true }},
		{gx, "", "default_zero(timeshift(X, -420))", map[int]int{1: 1, 5: 2, 45: 10}, first, func(x, _ float64, _, _ bool) (float64, bool) { return x, true }},
		{rx, "", "timeshift(default_zero(X), -3600)", map[int]int{1: 10, 5: 10}, first, func(x, _ float64, _, _ bool) (float64, bool) { return x, true }},
		{rx, "", "default_zero(timeshift(X, -10))", map[int]int{1: 10, 5: 10}, first, func(x, _ float64, _, _ bool) (float64, bool) { return x, true }},
		{gx, gy, "X - default_zero(timeshift(Y, -90))", map[int]int{1: 1, 5: 2}, both, func(x, y float64, on, _ bool) (float64, bool) { return x - y, on }},
		{gx, gy, "default_zero(X - hour_before(Y))", map[int]int{1: 1, 5: 2}, both, func(x, y float64, on, too bool) (float64, bool) {
			if !on || !too {
				return 0, true
			}
			return x - y, true
		}},
		{gx, ry, "default_zero(X) - Y", map[int]int{1: 1, 5: 2}, either, func(x, y float64, _, _ bool) (float64, bool) { return x - y, true }},
	} {
		for _, agg := range []string{"avg", "sum", "min", "max"} {
			for _, window := range slices.Sorted(maps.Keys(c.grid)) {
				form := c.math
				if !strings.Contains(form, "change(") {
					form = "%s:" + form
				}
				query := fmt.Sprintf(strings.NewReplacer("X", c.x, "Y", c.y).Replace(form), fmt.Sprintf("%s(last_%dm)", agg, window))
				t.Run(query, func(t *testing.T) {
					t.Parallel()
					d := &several{sent: d.sent}
					r := monitor(t, query+" > 50", map[string]any{"thresholds": th(50)})
					series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(time.Hour), ddT0.Add(4*time.Hour), true, true)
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
					all, wrong := newWorked(d, r.Monitor.Query), 0
					grid := c.grid[window]
					for _, node := range []string{"a", "slow", "slower", "stops", "alone", "never", "pauses"} {
						for e := 3600; e <= 4*3600; e += 60 {
							vs := map[int]float64{}
							var there [2]bool
							for s := e - window*60 - 300; s < e+60; s += grid {
								var v [2]float64
								var on [2]bool
								for i := range all.of {
									v[i], on[i] = all.value(i, node, s, e)
									there[i] = there[i] || on[i] && s < e+int(min(all.of[i].Ago, time.Minute)/time.Second)
								}
								if s >= e-window*60 && s < e {
									if v, ok := c.v(v[0], v[1], on[0], on[1]); ok {
										vs[s] = v
									}
								}
							}
							w, some := aggregate(agg, vs), c.there(there[0], there[1]) && len(vs) > 0
							v, ok := got[node][e]
							if ok != some || ok && math.Abs(v-w) > 1e-6*max(1, math.Abs(w)) {
								if wrong++; wrong < 4 {
									t.Errorf("of %s at %d: %v %v, want %v %v", node, e, v, ok, w, some)
								}
							}
						}
					}
				})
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
		groups := d.groups(m.Inner(rules.Finest))
		for node, pts := range groups {
			// As they are compared, so long after they were.
			groups[node] = map[int]float64{}
			for o, v := range pts {
				groups[node][o+int(m.Ago/time.Second)] = v
			}
		}
		f := asFilled(newFilled(groups), m.Inner(rules.Finest))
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
	if x.of[i].Mod != "" && d.fill == "" {
		v, ok := d.groups[node][t]
		return v, ok
	}
	return d.value(node, t, e+60+int(x.of[i].Ago/time.Second))
}

func (x *worked) at(node string, e, delay int) (float64, bool) {
	end := e - delay
	start := end - int(x.q.Window/time.Second)
	a, _ := slices.BinarySearch(x.times, start)
	b, _ := slices.BinarySearch(x.times, end)
	ts := x.times[a:b]
	vals := make([]float64, len(x.of))
	there, missing := false, false
	now := time.Duration(math.MaxInt64) // or as long before, where all of it is
	for _, m := range x.of {
		if len(m.By) == len(x.q.By) {
			now = min(now, m.Ago)
		}
	}
	gauge := slices.ContainsFunc(x.of, func(m rules.MonitorQuery) bool { return m.Mod == "" && strings.HasSuffix(m.Metric, "gauge") })
	// gone says no group has a value of it in the window.
	gone := make([]bool, len(x.of))
	for i := range x.of {
		if _, ok := x.value(i, node, end, e); ok || !gauge {
			continue // for speed: it isn't, or isn't asked
		}
		gone[i] = true
		for node := range x.data[i].groups {
			ts := ts
			if x.of[i].Ago > 0 {
				k, _ := slices.BinarySearch(x.times, end+60)
				ts = x.times[a:k]
			}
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
		there = there || len(of[i]) > 0 && len(m.By) == len(x.q.By) && (m.Ago == now || !gauge)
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
	if began >= end {
		return 0, false
	}
	all := map[int]float64{}
next:
	for _, t := range ts {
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
	// One that was there for 20 minutes of the hour before.
	was := sent(nodes(evens(5, 23*60+20, 23*60+40), evens(5, 0, 30*60)), nil)
	long := sent(nodes(evens(5, 20-24*60, 40-24*60), evens(5, 0, 30*60)), nil)
	const g = "avg:a.gauge{k:e} by {node}"
	both := sent(nodes(evens(30, 0, 30*60), nil), nodes(evens(0, 0, 30*60), nil))
	begins := sent(nodes(evens(50, 0, 30*60), nil), nodes(evens(-50, 25*60, 30*60), nil))
	ends := sent(nodes(evens(50, 0, 24*60+20), evens(50, 0, 30*60)), nil)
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
		{"a count stops, and what it was goes on for 30 minutes", stops, "change(sum(last_5m),30m_ago):" + e + ".as_count() < -5", map[string]any{"timeout_h": 1}, "[61,150)"},
		{"a count that was there an hour ago alone", was, "change(sum(last_5m),1h_ago):" + e + ".as_count() < -5", map[string]any{"on_missing_data": "resolve"}, "[21,45)"},
		{"and one two days ago, before what is read of now", long, "change(sum(last_5m),2d_ago):" + e + ".as_count() < -5", map[string]any{"on_missing_data": "resolve"}, "[21,45)"},
		{"which has a value for as long as it was there, and then none for an hour", long, "change(sum(last_5m),2d_ago):" + e + ".as_count() < -5", map[string]any{"timeout_h": 1}, "[21,100)"},
		{"and a rate", was, "change(avg(last_5m),1h_ago):" + e + ".as_rate() < -0.01", map[string]any{"on_missing_data": "resolve"}, "[21,45)"},
		{"a .rollup() beside a gauge has a value at its own times alone", both, "avg(last_5m):default_zero(" + g + ".rollup(avg, 60)) + default_zero(avg:a.gauge{k:h} by {node}) < 2", nil, "[0,on)"},
		{"a metric's first group ends its being 0", begins, "avg(last_5m):default_zero(" + g + ") + avg:a.gauge{k:h} by {node} < 1", nil, "[61,on)"},
		{"a full window is of all that isn't in a default_zero()", begins, "avg(last_5m):avg:a.gauge{k:h} by {node} + default_zero(" + g + ") < 1", map[string]any{"require_full_window": true}, "[65,on)"},
		{"and is there where all is", begins, "avg(last_5m):default_zero(avg:a.gauge{k:h} by {node}) + default_zero(" + g + ") < 45", map[string]any{"require_full_window": true}, "[61,on)"},
		{"zeros are data", ends, "min(last_4h):default_zero(" + g + ") < 1", map[string]any{"timeout_h": 1}, "[26,on)"},
		{"to the end of a .rollup()'s interval", ends, "min(last_4h):default_zero(" + g + ".rollup(avg, 7200)) < 1", map[string]any{"timeout_h": 1}, "[61,on)"},
		{"an interval with nothing yet is 0", ends, "avg(last_5m):sum:a.gauge{k:e} by {node}.rollup(avg, 300).fill(zero) < 1", map[string]any{"on_missing_data": "resolve"}, "[21,26)"},
		{"and a gauge, which has no change", was, "change(avg(last_5m),1h_ago):avg:a.gauge{k:e} by {node} < 100", map[string]any{"on_missing_data": "resolve"}, ""},
	} {
		r := monitor(t, c.query, map[string]any{"thresholds": map[string]any{"critical": c.query[strings.LastIndex(c.query, " ")+1:]}})
		for k, v := range c.opts {
			switch k {
			case "on_missing_data":
				r.Monitor.OnMissing = v.(string)
			case "timeout_h":
				r.Monitor.Timeout = time.Duration(v.(int)) * time.Hour
			case "require_full_window":
				r.Monitor.RequireFullWindow = v.(bool)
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

// An evaluation of a change is the same at the end of a replay as in a longer
// one: what it was before is read as far on as it is known.
func TestMonitorChangeAtTheEnd(t *testing.T) {
	d := &several{sent: map[string]map[string]map[int]float64{
		"x": {"a": slowly(1, 0, 480, 6), "b": slowly(2, 100, 1500, 6), "each 10 seconds": slowly(3, 0, 10, 6)},
		"y": {"a": evens(3, 0, 360)},
		"z": {"a": evens(2, 120, 360)},
	}}
	const x, y, z = "avg:a.gauge{k:x} by {node}", "avg:a.gauge{k:y} by {node}", "sum:a.count{k:z} by {node}.as_rate()"
	for _, q := range []string{
		"change(avg(last_5m),1h_ago):" + x,
		"pct_change(max(last_5m),30m_ago):" + x,
		"change(avg(last_5m),10m_ago):" + y + " - " + z,
	} {
		r := monitor(t, q+" > 0", map[string]any{"thresholds": th(0)})
		from := ddT0.Add(2 * time.Hour)
		at := func(to time.Time) map[string]map[time.Time]float64 {
			series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, to, true, true)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]map[time.Time]float64{}
			for _, s := range series {
				got[s.Labels["node"]] = map[time.Time]float64{}
				for _, p := range s.Samples {
					got[s.Labels["node"]][p.T] = p.V
				}
			}
			return got
		}
		all := at(from.Add(2 * time.Hour))
		for e := from.Add(time.Minute); e.Before(from.Add(40 * time.Minute)); e = e.Add(time.Minute) {
			short := at(e)
			for _, node := range []string{"a", "b"} {
				v, ok := short[node][e]
				w, some := all[node][e]
				if ok != some || math.Abs(v-w) > 1e-9 {
					t.Errorf("%s, of %s at %v: %v %v at the end, %v %v in a longer replay", q, node, e.Sub(from), v, ok, w, some)
				}
			}
		}
	}
}

// A window of a day is read at an interval that how far a change looks back is
// a whole number of.
func TestMonitorChangeOverADay(t *testing.T) {
	rising := map[int]float64{}
	for o := 0; o < 30*3600; o += 10 {
		rising[o] = float64(o / 600)
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": {"a": rising}}}
	sum := func(from, to int) (v float64) {
		for o := from; o < to; o += 10 {
			v += rising[o]
		}
		return v
	}
	for _, ago := range []int{1, 5, 15, 60} {
		r := monitor(t, fmt.Sprintf("change(sum(last_1d),%dm_ago):sum:a.count{k:x} by {node}.as_count() > 1", ago), map[string]any{"thresholds": th(1)})
		from, to := ddT0.Add(26*time.Hour), ddT0.Add(27*time.Hour)
		series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, to, true, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(series) != 1 || len(series[0].Samples) != 7 { // every ten minutes
			t.Fatalf("%dm_ago: %d series", ago, len(series))
		}
		for _, p := range series[0].Samples {
			e := int(p.T.Sub(ddT0) / time.Second)
			if want := sum(e-86400, e) - sum(e-86400-ago*60, e-ago*60); p.V != want {
				t.Errorf("%dm_ago at %v: %v, want %v", ago, p.T.Sub(from), p.V, want)
				break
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
