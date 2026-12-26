package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// Monitors on how many values a distribution had do as an account's did, whose
// data were these ("Counts of a distribution").
func TestMonitorCountOfValuesAsRecorded(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-count.json")
	if err != nil {
		t.Fatal(err)
	}
	type recorded struct {
		Query, Missing string
		Full           bool
		// From is the minute it is followed from, and Pace the seconds between
		// a distribution's points over its window, on the clock.
		Second, From, Pace int
		Did                map[string]string
	}
	var rec struct {
		Minutes, Clock int
		// Sent are, by node, how many values there were at most 10, and over it,
		// at so many seconds.
		Sent          map[string][][3]int
		Plain, Rolled []recorded
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if n := len(rec.Plain) + len(rec.Rolled); n < 350 {
		t.Errorf("only %d monitors", n)
	}
	play := func(c recorded, by int, start time.Time) {
		start = start.Add(time.Duration(c.From) * time.Minute)
		d := &spread{sent: map[string]map[string]map[int][]float64{"x": {}}}
		for node, times := range rec.Sent {
			at := map[int][]float64{}
			for _, x := range times {
				var vs []float64
				for i := range x[1] {
					vs = append(vs, float64(5+i%4))
				}
				for i := range x[2] {
					vs = append(vs, float64(50+i))
				}
				at[x[0]+by] = vs
			}
			d.sent["x"][node] = at
		}
		r := monitor(t, c.Query, map[string]any{"thresholds": map[string]any{"critical": c.Query[strings.LastIndex(c.Query, " ")+1:]},
			"on_missing_data": c.Missing, "require_full_window": c.Full})
		known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}},
			start, start.Add(time.Duration(rec.Minutes-c.From)*time.Minute), time.Minute, 1)
		if known[0].Unsupported != "" {
			t.Errorf("%s: %s", c.Query, known[0].Unsupported)
			return
		}
		if got := did(fs, start); !maps.Equal(got, c.Did) {
			t.Errorf("%s %s %v at %d\n replayed    %v\n the account %v", c.Query, c.Missing, c.Full, c.Second, got, c.Did)
		}
	}
	for _, c := range rec.Plain {
		by := -(c.Second + 9) / 10 * 10
		if c.Pace > 0 {
			by = -c.Second / c.Pace * c.Pace
		}
		play(c, by, ddT0)
	}
	by := (rec.Clock - int(ddT0.Unix()%3600) + 3600) % 3600
	for _, c := range rec.Rolled {
		play(c, by, ddT0.Add(time.Duration(by)*time.Second))
	}
}

// At every evaluation a count of values, their sum and a rate of them are what
// the window's points come to, at the interval Datadog has them at.
func TestMonitorCountOfValuesEvaluated(t *testing.T) {
	const minutes = 90
	rnd := rand.New(rand.NewPCG(5, 6))
	nodes := map[string]map[int][]float64{}
	for node, share := range map[string]float64{"all": 1, "most": 0.8, "seldom": 0.05} {
		at := map[int][]float64{}
		for o := -2 * 24 * 3600; o < minutes*60; o += 10 {
			if rnd.Float64() < share && (node == "all" || o/600%7 != 3) {
				for range 1 + rnd.IntN(9) {
					at[o] = append(at[o], float64(1+rnd.IntN(200)))
				}
			}
		}
		nodes[node] = at
	}
	d := &spread{sent: map[string]map[string]map[int][]float64{"x": nodes}}
	n := 0
	for _, c := range []struct {
		how, of, mod   string
		window, points int // minutes, and seconds
		over, divide   float64
	}{
		{how: "avg", of: "count", window: 5, points: 10, over: 5, divide: 1},
		{how: "max", of: "count(v: v<=100)", window: 5, points: 10, over: 5, divide: 1},
		{how: "sum", of: "count(v: v>150)", mod: ".as_count()", window: 5, points: 10, over: 25, divide: 1},
		{how: "avg", of: "count", mod: ".as_rate()", window: 4, points: 10, over: 5, divide: 1},
		{how: "avg", of: "sum", mod: ".as_rate()", window: 5, points: 10, over: 250, divide: 2},
		{how: "sum", of: "count(v: v>150)", mod: ".as_rate()", window: 15, points: 10, over: 15.1, divide: 5},
		{how: "avg", of: "count", window: 60, points: 20, over: 9.2, divide: 1},
		{how: "max", of: "sum", window: 50, points: 20, over: 1900, divide: 1},
		{how: "avg", of: "sum", mod: ".as_rate()", window: 60, points: 20, over: 46, divide: 20},
		{how: "min", of: "count", window: 120, points: 30, over: 3, divide: 1},
	} {
		query := fmt.Sprintf("%s(last_%dm):%s:a.distribution{k:x} by {node}%s > %v", c.how, c.window, c.of, c.mod, c.over)
		r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": c.over}, "on_missing_data": "resolve"})
		got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(minutes*time.Minute), time.Minute)
		if err != nil {
			t.Fatal(query, err)
		}
		fired := map[string]map[int]bool{}
		for _, s := range got {
			at := map[int]bool{}
			for _, x := range s.Samples {
				at[int(x.T.Sub(ddT0)/time.Minute)] = true
			}
			fired[s.Labels["node"]] = at
		}
		both := map[bool]bool{}
		for node, at := range nodes {
			for e := range minutes + 1 {
				var points []float64
				for a := e*60 - c.window*60; a < e*60; a += c.points {
					v, some := 0.0, false
					for o := a; o < a+c.points; o += 10 {
						for _, x := range at[o] {
							some = true
							switch {
							case c.of == "sum":
								v += x
							case c.of == "count", c.of == "count(v: v<=100)" && atMost(x, 100), c.of == "count(v: v>150)" && !atMost(x, 150):
								v++
							}
						}
					}
					if some {
						points = append(points, v/c.divide)
					}
				}
				want := len(points) > 0 && aggregated(c.how, points) > c.over
				both[want] = true
				if n++; want != fired[node][e] {
					t.Errorf("%s, %s at %d: fired %v, of %v", query, node, e, !want, points)
					break
				}
			}
		}
		if len(both) < 2 {
			t.Errorf("%s fires always or never", query)
		}
	}
	if n < 2500 {
		t.Errorf("only %d evaluations", n)
	}
}

// Monitors of one query on a distribution share what is asked, though how it is
// asked goes by a type that only Datadog says.
func TestMonitorDistributionShared(t *testing.T) {
	at := map[int][]float64{}
	every10(at, -3*24*3600, 3600, 200)
	for _, query := range []string{
		"avg(last_1h):sum:a.distribution{k:x} by {node} > ",
		"sum(last_5m):max:a.distribution{k:x} by {node}.as_rate() > ",
		"sum(last_5m):sum:a.distribution{k:x} by {node}.as_count().fill(zero) > ",
	} {
		asked := func(n int) int {
			d := &spread{sent: map[string]map[string]map[int][]float64{"x": {"a": at}}}
			var rs []rules.Rule
			for i := range n {
				over := strconv.Itoa(i + 1)
				r := monitor(t, query+over, map[string]any{"thresholds": map[string]any{"critical": over}})
				r.Name = "over " + over
				rs = append(rs, r)
			}
			known, _ := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: rs}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1)
			for _, k := range known {
				if k.Unsupported != "" {
					t.Error(query, k.Unsupported)
				}
			}
			return len(d.asked)
		}
		if one, five := asked(1), asked(5); one == 0 || five != one {
			t.Errorf("%s: %d requests for one, %d for five", query, one, five)
		}
	}
}
