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

	"lapilli.dev/internal/prom"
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

// Where an interval is as long as a group is filled in for, it is filled in while it began
// within an hour of the evaluation, wherever its window ends, and not after, over less than a day, and over a day
// where the API answers that it still is: what sums and averages came to on an account, of
// groups silent once for 5 minutes to an hour, or for good. Shorter intervals stay filled in.
func TestMonitorPaceGapsCameTo(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-pace-gaps.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Minutes  int               // a point each: 7 before a group is silent, and 31 after
		Silent   map[string][2]int // the minute it begins, and for how many
		Monitors []struct {
			Query     string
			Delay, At int   // seconds
			Kept      []int // over a day, the minutes of what the API answered as filled in
			Came      map[string]float64
		}
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	t0 := onClock(ddT0, time.Hour).Add(time.Hour)
	d := &several{sent: map[string]map[string]map[int]float64{"x": {}}}
	for node, s := range rec.Silent {
		at := map[int]float64{}
		for m := range rec.Minutes {
			o := int(t0.Sub(ddT0)/time.Second) + m*60
			if m < s[0] {
				at[o] = 7
			} else if m >= s[0]+s[1] {
				at[o] = 31
			}
		}
		d.sent["x"][node] = at
	}
	if n := len(rec.Monitors) * len(rec.Silent); n < 500 {
		t.Errorf("only %d values", n)
	}
	for _, c := range rec.Monitors {
		t.Run(fmt.Sprintf("%s, delay %d at %d", c.Query, c.Delay, c.At), func(t *testing.T) {
			t.Parallel()
			at := t0.Add(time.Duration(c.At) * time.Second)
			var h Datadog = d
			if c.Kept != nil {
				h = &keptFilled{several: d, own: func(node string, at time.Time) bool {
					m, s := int(at.Sub(t0)/time.Minute), rec.Silent[node]
					return m < s[0] || m+5 > s[0]+s[1] || slices.Contains(c.Kept, m)
				}}
			}
			ran := map[string]map[string]bool{}
			fires := func(node string, over float64) bool {
				by := fmt.Sprintf("%.4f", over)
				if ran[by] == nil {
					r := monitor(t, c.Query+" > "+by, map[string]any{"thresholds": map[string]any{"critical": json.Number(by)}, "on_missing_data": "resolve", "evaluation_delay": c.Delay})
					got, err := Condition(context.Background(), WithDatadog(noHistory{}, h), r, at, at.Add(time.Minute), time.Minute)
					if err != nil {
						t.Fatal(err)
					}
					ran[by] = map[string]bool{}
					for _, s := range got {
						ran[by][s.Labels["node"]] = slices.ContainsFunc(s.Samples, func(p prom.Sample) bool { return p.T.Equal(at) })
					}
				}
				return ran[by][node]
			}
			for node, v := range c.Came {
				if (strings.HasPrefix(c.Query, "avg(") || strings.Contains(c.Query, "rollup(avg")) && strings.HasPrefix(node, "q") {
					continue // the API fills an average in by its sum and count, and several doesn't
				}
				if by := max(0.006, math.Abs(v)*0.0005); !fires(node, v-by) || fires(node, v+by) {
					t.Errorf("%s: isn't %v", node, v)
				}
			}
		})
	}
}

// A full window is counted in buckets of 10 minutes from an hour on, written in minutes
// too, and of a minute under it, three of them empty at most, and without the intervals
// that are no longer filled in: which groups had one on an account.
func TestMonitorPaceFullWindow(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-pace-full.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Minutes  int
		Silent   map[string][2]int
		Monitors []struct {
			Query     string
			Delay, At int // seconds
			Full      []string
		}
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.Monitors) < 19 {
		t.Errorf("only %d monitors", len(rec.Monitors))
	}
	t0 := onClock(ddT0, time.Hour).Add(time.Hour)
	d := &several{sent: map[string]map[string]map[int]float64{"x": {}}}
	for node, s := range rec.Silent {
		at := map[int]float64{}
		for m := range rec.Minutes {
			if m < s[0] || m >= s[0]+s[1] {
				at[int(t0.Sub(ddT0)/time.Second)+m*60] = 7
			}
		}
		d.sent["x"][node] = at
	}
	for _, c := range rec.Monitors {
		at := t0.Add(time.Duration(c.At) * time.Second)
		r := monitor(t, c.Query+" > 1", map[string]any{"thresholds": th(1), "on_missing_data": "resolve", "evaluation_delay": c.Delay, "require_full_window": true})
		// Just made, as the account's were: a window that isn't full leaves the state before.
		got, err := condition(context.Background(), WithDatadog(noHistory{}, d), r, at, at.Add(time.Minute), time.Minute, false, false)
		if err != nil {
			t.Fatal(c.Query, err)
		}
		var full []string
		for _, s := range got {
			if slices.ContainsFunc(s.Samples, func(p prom.Sample) bool { return p.T.Equal(at) }) {
				full = append(full, s.Labels["node"])
			}
		}
		if slices.Sort(full); !slices.Equal(full, c.Full) {
			t.Errorf("%s:\n replayed    %v\n the account %v", c.Query, full, c.Full)
		}
	}
}

// keptFilled answers without the intervals Datadog no longer has filled in.
type keptFilled struct {
	*several
	own func(node string, at time.Time) bool
}

func (k *keptFilled) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	got, err := k.several.QueryRange(ctx, expr, start, end, step)
	for i, s := range got {
		got[i].Samples = slices.DeleteFunc(slices.Clone(s.Samples), func(p prom.Sample) bool { return !k.own(s.Labels["node"], p.T) })
	}
	return got, err
}

// Evaluated each minute, what is filled in for the last hour alone comes and goes as each
// evaluation has it, worked out of all of its window.
func TestMonitorPaceGapsEvaluated(t *testing.T) {
	const minutes = 200
	rnd := rand.New(rand.NewPCG(11, 12))
	nodes := map[string]map[int]float64{}
	for i, pause := range []int{0, 420, 700, 1500, 4000} { // seconds silent, each 5,300
		at := map[int]float64{}
		for o := -20 * 3600; o < (minutes+5)*60; o += 60 {
			if (o+20*3600+i*1100)%5300 >= pause {
				at[o] = float64(1 + rnd.IntN(60))
			}
		}
		nodes[fmt.Sprint(pause)] = at
	}
	n := 0
	for _, c := range []struct {
		how, of       string
		window, delay int // minutes
	}{
		{"sum", "sum:a.count{k:x} by {node}", 760, 0},
		{"avg", "sum:a.count{k:x} by {node}.rollup(sum, 300)", 240, 0},
		{"sum", "sum:a.count{k:x} by {node}.rollup(sum, 300).fill(last)", 90, 7},
	} {
		want := map[string][]float64{}
		var all []float64
		for node, sent := range nodes {
			for e := range minutes + 1 {
				end, known := (e-c.delay)*60, e*60+85
				in, own := map[int]float64{}, []int{}
				for _, o := range slices.Sorted(maps.Keys(sent)) {
					if o < known {
						if a := began(o, 300); len(own) == 0 || own[len(own)-1] != a {
							own = append(own, a)
						}
						in[began(o, 300)] += sent[o]
					}
				}
				var points []float64
				for a := began(end-c.window*60+299, 300); a < end; a += 300 {
					v, ok := in[a]
					if before, was := in[a-300]; !ok && was && a >= began(e*60, 300)-3600 {
						v, ok = before, true
						if i, _ := slices.BinarySearch(own, a); i < len(own) && !strings.Contains(c.of, "last") {
							v += (in[own[i]] - before) * 300 / float64(own[i]-a+300)
						}
					}
					if ok {
						points = append(points, v)
					}
				}
				want[node] = append(want[node], aggregated(c.how, points))
			}
			all = append(all, want[node]...)
		}
		slices.Sort(all)
		for _, q := range []int{1, 2, 3, 4} {
			over := math.Round(all[len(all)*q/5]*1000)/1000 + 0.0005
			query := fmt.Sprintf("%s(last_%dm):%s > %v", c.how, c.window, c.of, over)
			r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": over}, "on_missing_data": "resolve", "evaluation_delay": c.delay * 60})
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
			for node, vs := range want {
				for e, v := range vs {
					if n++; (v > over) != fired[node][e] && math.Abs(v-over) > 1e-2 {
						t.Errorf("%s, %s at %d: fired %v, of %v", query, node, e, fired[node][e], v)
						break
					}
				}
			}
		}
	}
	if n < 10000 {
		t.Errorf("only %d evaluations", n)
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
