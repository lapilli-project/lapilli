package replay

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// filled stands in for Datadog as a real account filled in
// (docs/design/datadog.md, "Metrics that report seldom"): a group has a value
// at every time any group has a point, on the line to its next point, or its
// last value, for five minutes after its own. An interval over ten seconds
// is of every ten seconds in it.
type filled struct {
	fill   string // how a .fill() says to, and for how many seconds after
	after  int
	mu     sync.Mutex
	groups map[string]map[int]float64 // by node, seconds after ddT0
	steps  map[time.Duration]int      // the requests, by step
	own    map[string][]int
	times  []int
	max    int
	kind   string // the metric's type, a gauge when ""
}

func (d *filled) MetricType(context.Context, string) (string, error) {
	return cmp.Or(d.kind, "gauge"), nil
}

func (d *filled) MaxSamples() int { return d.max }

func newFilled(groups map[string]map[int]float64) *filled {
	d := &filled{groups: groups, steps: map[time.Duration]int{}, own: map[string][]int{}}
	for host, pts := range groups {
		d.own[host] = slices.Sorted(maps.Keys(pts))
		d.times = append(d.times, d.own[host]...)
	}
	slices.Sort(d.times)
	d.times = slices.Compact(d.times)
	return d
}

// value is a host's at t, of its points before known.
func (d *filled) value(host string, t, known int) (float64, bool) {
	own, pts := d.own[host], d.groups[host]
	i, exact := slices.BinarySearch(own, t)
	if exact {
		return pts[t], t < known
	}
	after := 300
	if d.fill != "" {
		after = d.after
	}
	if i == 0 || t-own[i-1] > after || d.fill == "null" {
		return 0, false
	}
	a := own[i-1]
	switch d.fill {
	case "zero":
		return 0, true
	case "last":
		return pts[a], true
	}
	if i == len(own) || own[i] >= known {
		return pts[a], true
	}
	return pts[a] + (pts[own[i]]-pts[a])*float64(t-a)/float64(own[i]-a), true
}

// in are the values of a host in [from, to), of its points before known.
func (d *filled) in(host string, from, to, known int) map[int]float64 {
	all := map[int]float64{}
	i, _ := slices.BinarySearch(d.times, from)
	for ; i < len(d.times) && d.times[i] < to; i++ {
		if v, ok := d.value(host, d.times[i], known); ok {
			all[d.times[i]] = v
		}
	}
	return all
}

func aggregate(agg string, vs map[int]float64) float64 {
	sum, lo, hi := 0.0, math.Inf(1), math.Inf(-1)
	for _, v := range vs {
		sum, lo, hi = sum+v, min(lo, v), max(hi, v)
	}
	switch agg {
	case "count":
		return float64(len(vs))
	case "sum":
		return sum
	case "avg":
		return sum / float64(len(vs))
	case "min":
		return lo
	}
	return hi
}

func (d *filled) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.steps[step]++
	agg, null := strings.Split(expr, "'")[1], strings.Contains(expr, ".fill(null)")
	from, to, w := int(start.Sub(ddT0)/time.Second), int(end.Sub(ddT0)/time.Second), int(step/time.Second)
	hosts := slices.Sorted(maps.Keys(d.groups))
	if !strings.Contains(expr, "} by {") {
		hosts = []string{""}
	}
	var out []prom.Series
	for _, host := range hosts {
		in := map[int]map[int]float64{}
		put := func(t int, v float64) {
			b := (t - (t%w+w)%w) / w
			if in[b] == nil {
				in[b] = map[int]float64{}
			}
			in[b][t] = v
		}
		times := d.times
		if null && host != "" {
			times = d.own[host]
		}
		for _, t := range times {
			if t < from || t >= to {
				continue
			}
			if null || host == "" {
				put(t, d.groups[host][t])
				continue
			}
			b := t - (t%w+w)%w
			for x := b; x < b+w; x += 10 {
				if v, ok := d.value(host, x, math.MaxInt); ok {
					put(x, v)
				}
			}
		}
		s := prom.Series{Labels: map[string]string{}}
		if host != "" {
			s.Labels["node"] = host
		}
		for _, b := range slices.Sorted(maps.Keys(in)) {
			s.Samples = append(s.Samples, prom.Sample{T: ddT0.Add(time.Duration(b) * step), V: aggregate(agg, in[b])})
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// slowly are a host's points every seconds from at, for hours, each a number
// of its own.
func slowly(seed uint64, at, every, hours int) map[int]float64 {
	rnd := rand.New(rand.NewPCG(seed, 1))
	m := map[int]float64{}
	for s := at; s < hours*3600; s += every {
		m[s] = float64(rnd.IntN(100))
	}
	return m
}

// join is two spans of a host's points, the second from at on.
func join(a, b map[int]float64, at int) map[int]float64 {
	m := map[int]float64{}
	for s, v := range a {
		if s < at {
			m[s] = v
		}
	}
	for s, v := range b {
		if s >= at {
			m[s] = v
		}
	}
	return m
}

// A group that reports seldom is evaluated on what Datadog fills in of it
// from the points known a minute after, alone or beside a group that reports
// every ten seconds: at every evaluation, what adding up
// each of them says.
func TestMonitorSlowGroups(t *testing.T) {
	const fast = "fast"
	quick := slowly(9, 0, 10, 5)
	for name, c := range map[string]struct {
		groups map[string]map[int]float64
		step   time.Duration
		from   int // the period's start, seconds; an hour when 0
		delay  int
		to     int // its end, four hours when 0
	}{
		"alone":          {groups: map[string]map[int]float64{"a": slowly(1, 20, 240, 5)}},
		"a minute alone": {groups: map[string]map[int]float64{"a": slowly(1, 20, 60, 5)}},
		"beside fast":    {groups: map[string]map[int]float64{"a": slowly(1, 20, 240, 5), "b": slowly(2, 50, 420, 5), "c": slowly(3, 0, 90, 5), fast: quick}},
		"often":          {groups: map[string]map[int]float64{"a": slowly(1, 20, 60, 5), "b": slowly(2, 0, 30, 5), "c": slowly(3, 0, 20, 5), fast: quick}},
		"slow only":      {groups: map[string]map[int]float64{"a": slowly(1, 20, 240, 5), "b": slowly(2, 100, 900, 5)}},
		"stops, later":   {groups: map[string]map[int]float64{"a": slowly(1, 7200, 240, 5), "b": slowly(2, 0, 120, 3), fast: quick}},
		"turns slow":     {groups: map[string]map[int]float64{"a": join(slowly(1, 0, 10, 5), slowly(2, 0, 240, 5), 4000), fast: quick}},
		"ten seconds":    {groups: map[string]map[int]float64{"a": slowly(1, 20, 240, 5), fast: quick}, step: 10 * time.Second},
		"delayed":        {groups: map[string]map[int]float64{"a": slowly(1, 20, 240, 5), fast: quick}, delay: 70},
		"new at the end": {groups: map[string]map[int]float64{"a": slowly(1, 3*3600+620, 360, 5), fast: quick}, to: 3*3600 + 2400},
		"slow at last":   {groups: map[string]map[int]float64{"a": join(slowly(1, 0, 10, 5), slowly(2, 0, 240, 5), 2*3600+600), fast: quick}, to: 3*3600 + 2400},
		"a short period": {groups: map[string]map[int]float64{"a": slowly(1, 20, 240, 5), fast: quick}, from: 4*3600 - 240},
	} {
		if c.to == 0 {
			c.to = 4 * 3600
		}
		if c.from == 0 {
			c.from = 3600
		}
		for _, agg := range []string{"max", "min", "avg", "sum"} {
			for _, window := range []int{1, 5, 30} {
				d := newFilled(c.groups)
				r := monitor(t, fmt.Sprintf("%s(last_%dm):avg:m{*} by {node} > 50", agg, window), map[string]any{"thresholds": th(50), "evaluation_delay": c.delay})
				r.Points = c.step
				from, to := ddT0.Add(time.Duration(c.from)*time.Second), ddT0.Add(time.Duration(c.to)*time.Second)
				got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, to, true, true)
				if err != nil {
					t.Fatal(err)
				}
				by := map[string]map[int]float64{}
				for _, s := range got {
					by[s.Labels["node"]] = map[int]float64{}
					for _, p := range s.Samples {
						by[s.Labels["node"]][int(p.T.Sub(ddT0)/time.Second)] = p.V
					}
				}
				wrong := 0
				for host := range c.groups {
					for e := c.from; e <= c.to; e += 60 {
						end := e - c.delay
						all := d.in(host, end-window*60, end, e+60)
						v, ok := by[host][e]
						if ok != (len(all) > 0) || ok && math.Abs(v-aggregate(agg, all)) > 1e-6 {
							if wrong++; wrong < 4 {
								t.Errorf("%s: %s(last_%dm) of %s at %ds: %v %v, want %v of %d points", name, agg, window, host, e, v, ok, aggregate(agg, all), len(all))
							}
						}
					}
				}
			}
		}
	}
}

// Of a group that reports every ten seconds, the hours it paused in are asked
// again, and those it began or ended in aren't. It isn't slow, nor, but for a sum, are those of every fifteen, nor any that report every minute beside
// others that together do every ten seconds: they cost the two requests that
// say so.
func TestMonitorNotSlow(t *testing.T) {
	often := slowly(1, 0, 10, 24)
	for s := 7000; s < 10800; s++ { // about an hour of nothing
		delete(often, s)
	}
	for _, c := range []struct {
		pts  map[int]float64
		agg  string
		fine bool
	}{
		{often, "avg", true}, {often, "max", true}, {often, "sum", true},
		{slowly(1, 5000, 10, 24), "avg", false}, {paused(1, 21, 20*3600+2000, 21*3600), "avg", false}, {paused(1, 24, 0, 21*3600+2000), "max", false}, {slowly(1, 0, 10, 20), "sum", false},
		{slowly(1, 0, 15, 24), "avg", false}, {slowly(1, 0, 15, 24), "sum", true},
		{slowly(1, 0, 60, 24), "max", true}, {nil, "sum", false}, {nil, "max", false},
		{paused(1, 24, 3600, 4500, 20000, 21000, 40000, 42000, 60000, 60900, 80000, 81000), "max", true},
	} {
		groups := map[string]map[int]float64{"a": c.pts}
		if c.pts == nil {
			for i := range 6 {
				groups[fmt.Sprint(i)] = slowly(uint64(i), i*10, 60, 24)
			}
			delete(groups, "a")
		}
		d := newFilled(groups)
		r := monitor(t, c.agg+"(last_5m):avg:m{*} by {node} > 50", map[string]any{"thresholds": th(50)})
		if _, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(20*time.Hour), ddT0.Add(24*time.Hour), false, true); err != nil {
			t.Fatal(err)
		}
		if d.steps[rules.Finest] > 2*d.steps[time.Minute] {
			t.Errorf("%s: asked %v", c.agg, d.steps)
		}
		if d.steps[5*time.Minute] != 2 || (d.steps[rules.Finest] > 0) != c.fine {
			t.Errorf("%s: asked %v", c.agg, d.steps)
		}
	}
}

// Windows of a day or more are read every ten minutes: only a group with none
// in a quarter of those is slow.
func TestMonitorSlowOverDays(t *testing.T) {
	for every, fine := range map[int]bool{60: false, 240: false, 900: true, 3600: true} {
		d := newFilled(map[string]map[int]float64{"a": slowly(1, 0, every, 72)})
		r := monitor(t, "avg(last_1d):avg:m{*} by {node} > 50", map[string]any{"thresholds": th(50)})
		if _, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(48*time.Hour), ddT0.Add(72*time.Hour), false, true); err != nil {
			t.Fatal(err)
		}
		if (d.steps[rules.Finest] > 0) != fine {
			t.Errorf("every %ds: asked %v", every, d.steps)
		}
	}
}

// What a real account's events said a window came to, on 2026-12-23: g every
// ten seconds, q 0 0 100 0 0 every four minutes and r 0 90 0 every six, by
// monitors evaluated at seconds of their own.
func TestMonitorSlowAsRecorded(t *testing.T) {
	g := map[int]float64{-120: 0}
	for s := 0; s <= 1020; s += 10 {
		g[s] = 0
	}
	groups := map[string]map[int]float64{"g": g,
		"q": {-120: 0, 0: 0, 240: 0, 480: 100, 720: 0, 960: 0}, "r": {-120: 0, 0: 0, 360: 90, 720: 0}}
	for _, c := range []struct {
		node, agg  string
		window, at int
		want       float64
	}{
		{"r", "max", 1, 311, 75}, {"r", "avg", 10, 334, 36.328}, {"r", "sum", 10, 338, 1162.5}, {"r", "sum", 10, 405, 1612.5},
		{"q", "max", 1, 431, 79.167}, {"q", "max", 10, 441, 83.333}, {"q", "avg", 10, 454, 20.479}, {"q", "sum", 10, 458, 962.5},
		{"q", "sum", 10, 464, 1054.167}, {"q", "avg", 10, 516, 29.808}, {"q", "sum", 10, 525, 1650}, {"q", "avg", 10, 577, 37.069},
		{"r", "max", 1, 671, 25}, {"q", "max", 1, 671, 41.667}, {"r", "avg", 10, 937, 30.708},
		{"r", "avg", 10, 996, 23.318}, {"q", "avg", 10, 997, 31.667}, {"r", "sum", 10, 1005, 1202.5}, {"q", "sum", 10, 1065, 1345.833},
		{"r", "avg", 10, 1115, 10.598}, {"q", "avg", 10, 1116, 17.157}, {"r", "sum", 10, 1120, 487.5}, {"q", "sum", 10, 1124, 791.667},
		{"r", "max", 10, 1154, 40}, {"r", "max", 10, 1161, 37.5},
	} {
		// A replay evaluates at whole minutes: the points are moved instead,
		// by whole tens of seconds, as the points are.
		by := (60 - (c.at+9)/10*10%60) % 60
		moved := map[string]map[int]float64{}
		for n, pts := range groups {
			moved[n] = map[int]float64{}
			for s, v := range pts {
				moved[n][s+by+7200] = v
			}
		}
		at := ddT0.Add(time.Duration((c.at+9)/10*10+by+7200) * time.Second)
		r := monitor(t, fmt.Sprintf("%s(last_%dm):avg:m{*} by {node} > 50", c.agg, c.window), map[string]any{"thresholds": th(50)})
		got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, newFilled(moved)), r, at, at, true, true)
		if err != nil {
			t.Fatal(err)
		}
		v := math.NaN()
		for _, s := range got {
			if s.Labels["node"] == c.node {
				v = s.Samples[0].V
			}
		}
		if !(math.Abs(v-c.want) < 0.001) {
			t.Errorf("%s(last_%dm) of %s at %ds: %v, want %v", c.agg, c.window, c.node, c.at, v, c.want)
		}
	}
}

// A full window's buckets are those with a point or anything filled in.
func TestMonitorSlowFullWindow(t *testing.T) {
	groups := map[string]map[int]float64{"a": slowly(1, 20, 240, 5), "b": slowly(2, 30, 540, 5), "fast": slowly(9, 0, 10, 5)}
	alone := map[string]map[int]float64{"a": groups["a"]}
	for _, c := range []struct {
		groups map[string]map[int]float64
		window int
	}{{groups, 10}, {groups, 30}, {alone, 10}} {
		d := newFilled(c.groups)
		r := monitor(t, fmt.Sprintf("max(last_%dm):avg:m{*} by {node} > 50", c.window), map[string]any{"thresholds": th(50), "require_full_window": true})
		got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(time.Hour), ddT0.Add(4*time.Hour), true, true)
		if err != nil {
			t.Fatal(err)
		}
		by := map[string]map[int]bool{}
		for _, s := range got {
			m := map[int]bool{}
			for _, p := range s.Samples {
				m[int(p.T.Sub(ddT0)/time.Second)] = true
			}
			by[s.Labels["node"]] = m
		}
		fulls := map[string]int{}
		for host := range c.groups {
			for e := 3600; e <= 4*3600; e += 60 {
				from := e - c.window*60
				has := map[int]bool{}
				for s := range d.in(host, from, e, e+60) {
					has[(s-from)/60] = true
				}
				want := has[0] && c.window-len(has) <= 3
				if want {
					fulls[host]++
				}
				if by[host][e] != want {
					t.Fatalf("%dm of %s at %ds: full %v, want %v (%d of %d)", c.window, host, e, !want, want, len(has), c.window)
				}
			}
		}
		if (fulls["a"] > 0) != (len(c.groups) > 1) {
			t.Errorf("full %v", fulls)
		}
	}
}

// Read in small parts, a slow group's values are the same, one that begins or
// comes back at a part's edge among them.
func TestMonitorSlowInParts(t *testing.T) {
	groups := map[string]map[int]float64{"a": slowly(1, 20, 240, 6), "b": slowly(2, 7210, 300, 6), "fast": slowly(9, 0, 10, 6)}
	for _, delay := range []int{0, 900} {
		var want []prom.Series
		for _, max := range []int{0, 8000, 6000} {
			d := newFilled(groups)
			d.max = max
			r := monitor(t, "avg(last_5m):avg:m{*} by {node} > 50", map[string]any{"thresholds": th(50), "evaluation_delay": delay})
			got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(time.Hour), ddT0.Add(6*time.Hour), true, true)
			if err != nil {
				t.Fatal(max, err)
			}
			if max == 0 {
				want = got
				continue
			}
			if d.steps[rules.Finest] < 6 {
				t.Errorf("max %d: asked %v", max, d.steps)
			}
			for i, s := range got {
				if len(got) != len(want) || len(s.Samples) != len(want[i].Samples) {
					t.Fatalf("max %d: %d series, %d samples of %v", max, len(got), len(s.Samples), s.Labels)
				}
				for j, p := range s.Samples {
					if q := want[i].Samples[j]; !p.T.Equal(q.T) || math.Abs(p.V-q.V) > 1e-6 {
						t.Fatalf("max %d: %v at %v: %v, want %v", max, s.Labels, p.T, p, q)
					}
				}
			}
		}
	}
}

// high are a node's points at 90 from at, every seconds, until until.
func high(at, every, until int) map[int]float64 {
	m := map[int]float64{}
	for s := at; s < until; s += every {
		m[s] = 90
	}
	return m
}

// A slow group that stops is as one that isn't: parked while it fires, let go
// of when it doesn't, in No Data and resolved (timeout_h) from the end of
// what is filled in of it, five minutes after its own last point.
func TestMonitorSlowGroupStops(t *testing.T) {
	day := 24 * 60
	fast := high(0, 10, 3*day*60)
	for s := range fast {
		fast[s] = 0
	}
	groups := map[string]map[int]float64{"slow": high(50, 240, 7200), "often": high(0, 10, 7210+290), "fast": fast}
	end := ddT0.Add(72 * time.Hour)
	run := func(options map[string]any, over string) ([]rules.Rule, map[string]time.Time) {
		options["thresholds"] = th(50)
		if over == "1000" {
			options["thresholds"] = th(1000)
		}
		r := monitor(t, "max(last_5m):avg:m{*} by {node} > "+over, options)
		ran, fs := Run(context.Background(), WithDatadog(noHistory{}, newFilled(groups)), []Version{{Rules: []rules.Rule{r}}}, ddT0.Add(time.Hour), end, time.Minute, 1)
		if ran[0].Unsupported != "" {
			t.Fatal(ran[0].Unsupported)
		}
		ends := map[string]time.Time{}
		for _, f := range fs {
			ends[f.Labels["node"]] = f.End
		}
		return ran, ends
	}
	ran, ends := run(map[string]any{}, "50")
	if !ran[0].Vanished || len(ends) != 2 || !ends["slow"].IsZero() {
		t.Errorf("vanished %v, %v", ran[0].Vanished, ends)
	}
	// The slow one's last own point is at 7010s: filled in to 7310s, and
	// an hour after that interval's end is 10920s.
	_, ends = run(map[string]any{"timeout_h": 1}, "50")
	if want := ddT0.Add(182 * time.Minute); !ends["slow"].Equal(want) {
		t.Errorf("resolved at %v, want %v", ends["slow"], want)
	}

	// Nothing but what fires is kept of them.
	for _, over := range []string{"50", "1000"} {
		options := map[string]any{"thresholds": th(50)}
		if over == "1000" {
			options["thresholds"] = th(1000)
		}
		r := monitor(t, "max(last_5m):avg:m{*} by {node} > "+over, options)
		mr := &monitorRun{m: r.Monitor, every: time.Minute, groups: map[string]*monitorGroup{}, maxHeld: 1000000}
		d := newFilled(groups)
		p := [2]time.Time{ddT0, end}
		if err := mr.judge(context.Background(), d, [][2]time.Time{p}); err != nil {
			t.Fatal(err)
		}
		if len(mr.slow) != 1 {
			t.Fatalf("slow %v", mr.slow)
		}
		if err := mr.addSlow(context.Background(), d, p, nil); err != nil {
			t.Fatal(err)
		}
		evaluateMinutes(t, mr, 1, 3*day)
		if len(mr.groups) != 0 || (len(mr.parked) == 1) != (over == "50") {
			t.Errorf("over %s: %d evaluated, %d parked", over, len(mr.groups), len(mr.parked))
		}
	}
}

// Monitors that share an answer each have it whole: one at ten seconds and
// one that reads the slow groups again.
func TestMonitorSlowShared(t *testing.T) {
	groups := map[string]map[int]float64{"a": high(0, 240, 5*3600), "fast": high(0, 10, 5*3600)}
	a := monitor(t, "max(last_5m):avg:m{*} by {node} > 50", map[string]any{"thresholds": th(50)})
	b := a
	a.Name, b.Name = "a", "b"
	a.Points = rules.Finest
	_, fs := Run(context.Background(), WithDatadog(noHistory{}, newFilled(groups)), []Version{{Rules: []rules.Rule{a, b, a}}}, ddT0.Add(time.Hour), ddT0.Add(4*time.Hour), time.Minute, 1)
	if len(fs) != 6 {
		t.Errorf("%d firings: %+v", len(fs), fs)
	}
}

// paused is every ten seconds for hours, but for pauses: a from and a to each.
func paused(seed uint64, hours int, pauses ...int) map[int]float64 {
	pts := slowly(seed, 0, 10, hours)
	for i := 0; i < len(pauses); i += 2 {
		for s := pauses[i]; s < pauses[i+1]; s += 10 {
			delete(pts, s)
		}
	}
	return pts
}

// A group that pauses and comes back is held, not on the line to a point no
// evaluation knew yet, and by as much whatever period is read.
func TestMonitorPaused(t *testing.T) {
	const h = 3600
	groups := map[string]map[int]float64{
		"fast": slowly(9, 0, 10, 40),
		"a":    paused(1, 40, 30*h+600, 30*h+1500, 33*h+3000, 34*h+500), // 15 minutes, and 18 across the hour
		"b":    paused(2, 40, 29*h+1800, 32*h+900),                      // hours
		"c":    paused(3, 40, 31*h-240, 31*h+240, 35*h+3590, 36*h+590),  // eight minutes, half in each hour
		"d":    paused(4, 35, 34*h+1000, 34*h+1700),                     // in its last hour
		"e":    paused(5, 40, 0, 30*h+900, 30*h+1800, 30*h+2700),        // and in its first
		"f":    paused(6, 33, 32*h+2400, 33*h),                          // one that only ends
	}
	for _, agg := range []string{"max", "avg", "sum"} {
		for _, window := range []int{1, 5, 30} {
			at := func(from, to int) map[string]map[time.Time]float64 {
				r := monitor(t, fmt.Sprintf("%s(last_%dm):avg:m{*} by {node} > 50", agg, window), map[string]any{"thresholds": th(50)})
				got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, newFilled(groups)), r, ddT0.Add(time.Duration(from)*time.Hour), ddT0.Add(time.Duration(to)*time.Hour), true, true)
				if err != nil {
					t.Fatal(err)
				}
				out := map[string]map[time.Time]float64{}
				for _, s := range got {
					out[s.Labels["node"]] = map[time.Time]float64{}
					for _, p := range s.Samples {
						out[s.Labels["node"]][p.T] = p.V
					}
				}
				return out
			}
			d, long, wrong := newFilled(groups), at(27, 38), 0
			for host := range groups {
				for e := 27 * h; e <= 38*h; e += 60 {
					all := d.in(host, e-window*60, e, e+60)
					v, ok := long[host][ddT0.Add(time.Duration(e)*time.Second)]
					if ok != (len(all) > 0) || ok && math.Abs(v-aggregate(agg, all)) > 1e-6 {
						if wrong++; wrong < 4 {
							t.Errorf("%s(last_%dm) of %s at %dh%dm: %v %v, want %v of %d points", agg, window, host, e/h, e%h/60, v, ok, aggregate(agg, all), len(all))
						}
					}
				}
			}
			for _, p := range [][2]int{{29, 33}, {30, 34}, {31, 37}, {35, 36}} {
				for host, vs := range at(p[0], p[1]) {
					for x, v := range vs {
						if x.Before(ddT0.Add(time.Duration(p[1])*time.Hour-10*time.Minute)) && math.Abs(v-long[host][x]) > 1e-6 {
							t.Fatalf("%s(last_%dm) of %s at %v: %v over %v, %v over all", agg, window, host, x, v, p, long[host][x])
						}
					}
				}
			}
		}
	}
}

// What a review found: a firing carried into a stretch before any point of its
// group's, a sum's first interval, and periods that end or begin within an hour.
func TestMonitorStretchEdges(t *testing.T) {
	run := func(groups map[string]map[int]float64, query string, options map[string]any, from, to time.Duration) (*filled, map[string][]prom.Sample) {
		t.Helper()
		d := newFilled(groups)
		got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), monitor(t, query, options), ddT0.Add(from), ddT0.Add(to), true, true)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]prom.Sample{}
		for _, s := range got {
			out[s.Labels["node"]] = s.Samples
		}
		return d, out
	}
	steadily := map[string]map[int]float64{"a": slowly(1, 0, 10, 40), "b": slowly(2, 0, 10, 40)}
	for _, end := range []time.Duration{30 * time.Hour, 30*time.Hour + 20*time.Minute, 30*time.Hour + 26*time.Minute, 30*time.Hour + 28*time.Minute, 30*time.Hour + 50*time.Minute} {
		for _, delay := range []int{0, 60, 900} {
			d, _ := run(steadily, "avg(last_5m):avg:m{*} by {node} > 50", map[string]any{"thresholds": th(50), "evaluation_delay": delay}, 27*time.Hour, end)
			if d.steps[rules.Finest] != 0 {
				t.Errorf("to %v, delay %d: asked %v", end, delay, d.steps)
			}
		}
	}

	_, sums := run(map[string]map[int]float64{"a": high(0, 240, 60*3600)}, "sum(last_1d):avg:m{*} by {node} > 50", map[string]any{"thresholds": th(50)}, 30*time.Hour+10*time.Minute, 32*time.Hour)
	for _, p := range sums["a"] {
		if math.Abs(p.V-32400) > 100 {
			t.Fatalf("a day's sum at %v: %v", p.T, p.V)
		}
	}

	lo := 24 * 3600
	for _, first := range []int{120, 300, 500, 900, 1500} {
		groups := map[string]map[int]float64{"fast": slowly(9, 0, 10, 30), "a": {}}
		for s := lo + first; s < 30*3600; s += 240 {
			groups["a"][s] = 45
		}
		r := monitor(t, "max(last_1m):avg:m{*} by {node} > 50", map[string]any{"thresholds": th(50, "critical_recovery", 40)})
		from := ddT0.Add(48 * time.Hour)
		for _, p := range groups {
			for s, v := range maps.Clone(p) {
				p[s+24*3600] = v
			}
		}
		_, ps := monitorPieces(r, from, from.Add(time.Hour))
		for s := range maps.Clone(groups["a"]) {
			if ddT0.Add(time.Duration(s) * time.Second).Before(ps[0][0].Add(time.Duration(first) * time.Second)) {
				delete(groups["a"], s)
			}
		}
		ctx := WithFiring(context.Background(), map[string][]firing.Firing{r.Name: {{Rule: r.Name, Labels: map[string]string{"node": "a"}, Start: ddT0}}})
		_, fs := Run(ctx, WithDatadog(noHistory{}, newFilled(groups)), []Version{{Rules: []rules.Rule{r}}}, from, from.Add(time.Hour), time.Minute, 1)
		held := false
		for _, f := range fs {
			held = held || f.Labels["node"] == "a" && f.Start.Equal(from) && f.End.IsZero()
		}
		if !held {
			t.Errorf("first point %ds in: %+v", first, fs)
		}
	}

	// Two minutes without a point, then a stretch that begins in them.
	for _, gap := range []int{70, 120, 150} {
		for off := -300; off <= 300; off += 60 {
			at := 29*3600 + off
			a := high(0, 10, 31*3600)
			for s := range a {
				a[s] = 10
				if s >= at && s < at+gap || s >= 29*3600+900 && s < 30*3600 {
					delete(a, s)
				}
			}
			_, got := run(map[string]map[int]float64{"a": a, "fast": slowly(9, 0, 10, 31)}, "sum(last_1m):avg:m{*} by {node} > 100", map[string]any{"thresholds": th(100)}, 29*time.Hour, 30*time.Hour+10*time.Minute)
			for _, p := range got["a"] {
				if p.V > 60.01 {
					t.Fatalf("gap %d at %d: %v at %v", gap, off, p.V, p.T)
				}
			}
		}
	}

	w := &window{agg: "avg", bucket: time.Minute}
	for i := range 60 {
		w.add(prom.Sample{T: ddT0.Add(time.Duration(i) * time.Minute), V: map[int]float64{0: 0.1, 1: 0.2, 2: 0.3}[i]})
		w.drop(ddT0.Add(time.Duration(i-4) * time.Minute))
		if v, _ := w.value(0, 0); i > 7 && v != 0 {
			t.Fatalf("%v left of nothing at %d", v, i)
		}
	}
}
