package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// Monitors on counts and gauges, over windows of 5 minutes to 5 hours, do as an
// account's did, whose groups reported every ten seconds to two minutes ("The
// interval of a window").
func TestMonitorPaceAsRecorded(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-pace.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Minutes  int
		Sent     map[string][][2]int // by node, values at so many seconds
		Monitors []struct {
			Query string
			// Pace is the seconds between the window's intervals, on the clock.
			Second, Pace int
			Did          map[string]string
		}
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if n := len(rec.Monitors); n < 200 {
		t.Errorf("only %d monitors", n)
	}
	for _, c := range rec.Monitors {
		by := -(c.Second + c.Pace - 1) / c.Pace * c.Pace
		d := &several{sent: map[string]map[string]map[int]float64{"x": {}}}
		for node, ps := range rec.Sent {
			d.sent["x"][node] = map[int]float64{}
			for _, p := range ps {
				d.sent["x"][node][p[0]+by] = float64(p[1])
			}
		}
		r := monitor(t, c.Query, map[string]any{"thresholds": map[string]any{"critical": c.Query[strings.LastIndex(c.Query, " ")+1:]}, "on_missing_data": "resolve"})
		known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(time.Duration(rec.Minutes)*time.Minute), time.Minute, 1)
		if known[0].Unsupported != "" {
			t.Errorf("%s: %s", c.Query, known[0].Unsupported)
			continue
		}
		if got := did(fs, ddT0); !maps.Equal(got, c.Did) {
			t.Errorf("%s at %d\n replayed    %v\n the account %v", c.Query, c.Second, got, c.Did)
		}
	}
}

// At every evaluation a rate, and the sum of a gauge with what it is filled in
// with, are what the window's points come to at the interval Datadog has them at.
func TestMonitorPaceEvaluated(t *testing.T) {
	const minutes = 60
	rnd := rand.New(rand.NewPCG(7, 8))
	nodes := map[string]map[int]float64{}
	every := map[string]int{"each": 10, "half": 20, "minute": 60, "slow": 180}
	for _, node := range slices.Sorted(maps.Keys(every)) { // the same values each time
		at, every := map[int]float64{}, every[node]
		for o := -2 * 24 * 3600; o < (minutes+5)*60; o += every {
			at[o] = float64(1 + rnd.IntN(100))
		}
		nodes[node] = at
	}
	n := 0
	for _, c := range []struct {
		how, of        string
		window, points int // minutes, and seconds
		over, divide   float64
	}{
		{"avg", "sum:a.count{k:x} by {node}.as_rate()", 5, 10, 5, 10},
		{"avg", "sum:a.bare{k:x} by {node}.as_rate()", 4, 10, 50, 1},
		{"avg", "sum:a.bare{k:x} by {node}.as_rate()", 5, 10, 25, 2},
		{"sum", "sum:a.bare{k:x} by {node}.as_rate()", 15, 10, 175, 5},
		{"max", "sum:a.count{k:x} by {node}.as_rate()", 60, 20, 4.95, 20},
		{"avg", "sum:a.bare{k:x} by {node}.as_rate()", 90, 30, 3.4, 30},
		{"sum", "avg:a.gauge{k:x} by {node}", 60, 20, 9200, 0},
		{"sum", "sum:a.count{k:x} by {node}", 120, 30, 12200, 0},
		{"sum", "avg:a.gauge{k:x} by {node}.as_rate()", 30, 10, 9100, 0},
	} {
		query := fmt.Sprintf("%s(last_%dm):%s > %v", c.how, c.window, c.of, c.over)
		r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": c.over}, "on_missing_data": "resolve"})
		d := &several{sent: map[string]map[string]map[int]float64{"x": nodes}}
		got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(minutes*time.Minute), time.Minute)
		if err != nil {
			t.Fatal(query, err)
		}
		fired := map[string]map[int]bool{}
		for _, s := range got {
			fired[s.Labels["node"]] = map[int]bool{}
			for _, x := range s.Samples {
				fired[s.Labels["node"]][int(x.T.Sub(ddT0)/time.Minute)] = true
			}
		}
		filled := newFilled(nodes)
		both := map[bool]bool{}
		for node, at := range nodes {
			for e := range minutes + 1 {
				var points []float64
				for a := (e - c.window) * 60; a < e*60; a += c.points {
					sum, some := 0.0, false
					for o := a; o < a+c.points; o += 10 {
						if v, ok := at[o]; ok && c.divide == 0 {
							points, some = append(points, v), true
						} else if ok {
							sum, some = sum+v, true
						}
					}
					switch {
					case some && c.divide > 0:
						points = append(points, sum/c.divide)
					case !some && c.divide == 0:
						known := e*60 + 60
						if c.points > 10 {
							known = e*60 + 86 - c.points // of an interval that is over, as with a .rollup()
						}
						if v, ok := filled.value(node, a, known); ok {
							points = append(points, v)
						}
					}
				}
				v := aggregated(c.how, points)
				want := len(points) > 0 && v > c.over
				both[want] = true
				if n++; want != fired[node][e] && math.Abs(v-c.over) > 1e-9 {
					t.Errorf("%s, %s at %d: fired %v, of %v (%d)", query, node, e, !want, v, len(points))
					break
				}
			}
		}
		if len(both) < 2 {
			t.Errorf("%s fires always or never", query)
		}
	}
	if n < 2000 {
		t.Errorf("only %d evaluations", n)
	}
}

// What a query comes to over 3 and 6 hours is what an account's did, long after
// the last of its groups' points, of arithmetic, a .fill(), a default_zero(), a
// timeshift() and a change() too: it is over a little less and not a little more.
func TestMonitorPaceCameTo(t *testing.T) {
	var rec struct{ Sent map[string][][2]int }
	var came []struct {
		Query string
		Came  map[string]float64
	}
	for file, into := range map[string]any{"datadog-pace.json": &rec, "datadog-pace-values.json": &came} {
		b, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, into); err != nil {
			t.Fatal(err)
		}
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": {}}}
	for node, ps := range rec.Sent {
		d.sent["x"][node] = map[int]float64{}
		for _, p := range ps {
			d.sent["x"][node][p[0]-5400] = float64(p[1])
		}
	}
	n := 0
	for _, c := range came {
		text := c.Query[:strings.LastIndex(c.Query, " ")]
		fires := func(over float64) map[string]bool {
			r := monitor(t, fmt.Sprintf("%s %.3f", text, over), map[string]any{"thresholds": map[string]any{"critical": json.Number(fmt.Sprintf("%.3f", over))}, "on_missing_data": "resolve"})
			got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(time.Minute), time.Minute)
			if err != nil {
				t.Fatal(text, err)
			}
			on := map[string]bool{}
			for _, s := range got {
				on[s.Labels["node"]] = len(s.Samples) > 0
			}
			return on
		}
		if on := fires(-1e6); len(on) != len(c.Came) {
			t.Errorf("%s: %d groups have a value, the account's %d", text, len(on), len(c.Came))
			continue
		}
		for node, v := range c.Came {
			if strings.Contains(c.Query, "avg(last_6h)") && strings.Contains(c.Query, "gauge") && (node == "few" || node == "gone") {
				continue // the API fills an average in by its sum and count, and several doesn't
			}
			n++
			by := max(0.004, math.Abs(v)*0.003)
			if !fires(v - by)[node] || fires(v + by)[node] {
				t.Errorf("%s, %s: isn't %v", text, node, v)
			}
		}
	}
	if n < 1000 {
		t.Errorf("only %d values", n)
	}
}

// Over a day or more a monitor is evaluated every 10 or 30 minutes, and what it
// comes to at each is worked out of its intervals, whole or so far, with as many
// requests as a few points of each take.
func TestMonitorPaceOverDays(t *testing.T) {
	const days = 9
	rnd := rand.New(rand.NewPCG(9, 10))
	nodes := map[string]map[int]float64{}
	for _, n := range []struct {
		node                 string
		every, pause, cycles int // seconds; it is silent for pause of each of so many
	}{{"each", 60, 0, 1}, {"seldom", 1500, 0, 1}, {"minutes", 60, 1500, 7000}, {"hours", 120, 9000, 30000}, {"mostly", 300, 80000, 86400}} {
		at := map[int]float64{}
		for o := -days * 24 * 3600; o < 7*3600; o += n.every {
			if (o+days*24*3600)%n.cycles >= n.pause {
				at[o] = float64(1+rnd.IntN(60)) + 40*math.Sin(float64(o)/50000)
			}
		}
		nodes[n.node] = at
	}
	n := 0
	for _, c := range []struct {
		window, points int // minutes, and seconds
		asks           int // at most, of a metric
	}{{1440, 300, 8}, {1500, 600, 8}, {3000, 1200, 8}, {4500, 1800, 8}, {10080, 3600, 8}} {
		for _, how := range []string{"avg", "sum", "max"} {
			for i, of := range []string{"sum:a.count{k:x} by {node}.as_rate()", "avg:a.gauge{k:x} by {node} * 1"} {
				// With a delay the window ends before, and an interval in it is of
				// what there is by the evaluation.
				delay := []int{0, 7, 10}[(c.points/300+len(how)+i)%3]
				rate := strings.Contains(of, "as_rate")
				every := 30
				if c.window < 48*60 {
					every = 10
				}
				first := int(ddT0.Truncate(time.Duration(every)*time.Minute).Sub(ddT0)/time.Minute) + every
				// What each group comes to at each evaluation, of its points themselves.
				want := map[string]map[int]float64{}
				var all []float64
				for node, sent := range nodes {
					want[node] = map[int]float64{}
					in := map[int][]float64{}
					for _, o := range slices.Sorted(maps.Keys(sent)) {
						in[began(o, c.points)] = append(in[began(o, c.points)], sent[o])
					}
					for e := first; e <= 6*60; e += every {
						var points []float64
						for a := began((e-delay-c.window)*60+c.points-1, c.points); a < (e-delay)*60; a += c.points {
							vs := in[a]
							if a+c.points > e*60 { // not over: what there is of it so far
								vs = nil
								for o := a; o < e*60; o++ {
									if v, ok := sent[o]; ok {
										vs = append(vs, v)
									}
								}
							}
							switch {
							case len(vs) > 0 && rate:
								points = append(points, aggregated("sum", vs)/float64(min(c.points, e*60-a)))
							case len(vs) > 0:
								points = append(points, aggregated(how, vs))
							case !rate && c.points == 300 && len(in[a-300]) > 0:
								// Filled in for 300 seconds: one interval, on the line to the next.
								v, b := aggregated(how, in[a-300]), a+300
								for b < e*60 && len(in[b]) == 0 {
									b += 300
								}
								if b < e*60 {
									v += (aggregated(how, in[b]) - v) * 300 / float64(b-a+300)
								}
								points = append(points, v)
							}
						}
						if len(points) > 0 {
							want[node][e] = aggregated(how, points)
							all = append(all, want[node][e])
						}
					}
				}
				slices.Sort(all)
				over := math.Round(all[len(all)/2]*1000) / 1000
				query := fmt.Sprintf("%s(last_%dm):%s > %v", how, c.window, of, over)
				r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": over}, "on_missing_data": "resolve", "evaluation_delay": delay * 60})
				d := &several{sent: map[string]map[string]map[int]float64{"x": nodes}}
				got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(6*time.Hour), time.Minute)
				if err != nil {
					t.Fatal(query, err)
				}
				if len(d.asked) > c.asks {
					t.Errorf("%s: %d requests", query, len(d.asked))
				}
				fired := map[string]map[int]bool{}
				for _, s := range got {
					fired[s.Labels["node"]] = map[int]bool{}
					for _, x := range s.Samples {
						fired[s.Labels["node"]][int(x.T.Sub(ddT0)/time.Minute)] = true
					}
				}
				for node := range nodes {
					for e := first; e <= 6*60; e += every {
						v, ok := want[node][e]
						if n++; (ok && v > over) != fired[node][e] && math.Abs(v-over) > 1e-3 {
							t.Errorf("%s, delay %d, %s at %d: fired %v, of %v", query, delay, node, e, fired[node][e], v)
							break
						}
					}
				}
			}
		}
	}
	if n < 2000 {
		t.Errorf("only %d evaluations", n)
	}
}

// What a query comes to over a day to a week is what an account's did, of groups
// that were silent for ten minutes to an hour: an interval of over 5 minutes that has
// no point isn't filled in. Over a day, whose intervals are as long as a group is filled
// in for, the account did so at one time and not at another: those groups are left out.
func TestMonitorPaceDaysCameTo(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-pace-days.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Sent     map[string][][2]int // seconds from an hour on the clock
		Monitors []struct {
			Query string
			Until int // when the last interval in its window ended
			Came  map[string]float64
		}
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	at := onClock(ddT0, time.Hour).Add(time.Hour) // the evaluation
	n := 0
	for _, c := range rec.Monitors {
		d := &several{sent: map[string]map[string]map[int]float64{"x": {}}}
		from := int(at.Sub(ddT0)/time.Second) - c.Until
		for node, ps := range rec.Sent {
			sent := map[int]float64{}
			for _, p := range ps {
				if p[0] < c.Until {
					sent[from+p[0]] = float64(p[1])
				}
			}
			if len(sent) > 0 {
				d.sent["x"][node] = sent
			}
		}
		text := c.Query
		fires := func(over float64) map[string]bool {
			r := monitor(t, fmt.Sprintf("%s > %.4f", text, over), map[string]any{"thresholds": map[string]any{"critical": json.Number(fmt.Sprintf("%.4f", over))}, "on_missing_data": "resolve"})
			got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, at, at.Add(time.Minute), time.Minute)
			if err != nil {
				t.Fatal(text, err)
			}
			on := map[string]bool{}
			for _, s := range got {
				on[s.Labels["node"]] = len(s.Samples) > 0
			}
			return on
		}
		if on := fires(-1e6); len(on) != len(c.Came) {
			t.Errorf("%s: %d groups have a value, the account's %d", text, len(on), len(c.Came))
			continue
		}
		for node, v := range c.Came {
			if strings.Contains(c.Query, "last_1440m") && !strings.HasPrefix(c.Query, "max") && !slices.Contains([]string{"all", "min", "late"}, node) {
				continue
			}
			n++
			by := max(0.006, math.Abs(v)*0.001)
			if !fires(v - by)[node] || fires(v + by)[node] {
				t.Errorf("%s, %s: isn't %v", text, node, v)
			}
		}
	}
	if n < 1000 {
		t.Errorf("only %d values", n)
	}
}

// Where a monitor goes by when a group's points were (new_group_delay, timeout_h) a
// long window's are read themselves, and by the evaluation's hour otherwise.
func TestMonitorPaceNewGroup(t *testing.T) {
	at := map[int]float64{}
	first := int(onClock(ddT0, time.Hour).Add(3*time.Hour+50*time.Minute).Sub(ddT0) / time.Second)
	for o := first; o < 12*3600; o += 60 {
		at[o] = 100
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": {"n": at, "old": {-9 * 24 * 3600: 1, 0: 1, 12 * 3600: 1}}}}
	for delay, want := range map[int]time.Duration{60: 10 * time.Minute, 3600: 70 * time.Minute} {
		r := monitor(t, "avg(last_1w):avg:a.gauge{k:x} by {node} > 90", map[string]any{"thresholds": th(90), "new_group_delay": delay})
		_, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(8*time.Hour), time.Minute, 1)
		if len(fs) != 1 || fs[0].Start.Sub(ddT0.Add(time.Duration(first)*time.Second)) != want {
			t.Errorf("with %d seconds: %v, want %v after its first point", delay, fs, want)
		}
	}
}

// Groups that begin long after the first piece of what is read are held by
// --max-samples as those there from the start.
func TestMonitorPaceLaterGroups(t *testing.T) {
	nodes := map[string]map[int]float64{}
	for i := range 12 {
		at, from := map[int]float64{}, 14*24*3600
		if i == 0 {
			from = -9 * 24 * 3600
		}
		for o := from; o < 28*24*3600; o += 60 {
			at[o] = 1
		}
		nodes[fmt.Sprint(i)] = at
	}
	for _, window := range []string{"4h", "1d", "1w"} {
		d := &several{sent: map[string]map[string]map[int]float64{"x": nodes}, max: 40_000}
		r := monitor(t, "avg(last_"+window+"):avg:a.gauge{k:x} by {node} > 90", map[string]any{"thresholds": th(90)})
		if known, _ := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(28*24*time.Hour), time.Minute, 1); known[0].Unsupported != "" {
			t.Errorf("over %s: %s", window, known[0].Unsupported)
		}
	}
}
