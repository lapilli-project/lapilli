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
