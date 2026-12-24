package replay

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// sourced answers for one group of sources, each filled in by itself.
type sourced struct{ sources []*filled }

func (sourced) MetricType(context.Context, string) (string, error) { return "gauge", nil }
func (sourced) MaxSamples() int                                    { return 0 }

func (d sourced) QueryRange(_ context.Context, expr string, start, end time.Time, _ time.Duration) ([]prom.Series, error) {
	n, beside := prom.Series{Labels: map[string]string{"node": "n"}}, prom.Series{Labels: map[string]string{"node": "beside"}}
	for t := start; t.Before(end); t = t.Add(rules.Finest) {
		o, sum, some := int(t.Sub(ddT0)/time.Second), 0.0, false
		for _, s := range d.sources {
			v, ok := s.value("", o, math.MaxInt)
			if _, own := s.groups[""][o]; !own && strings.Contains(expr, ".fill(null)") {
				ok = false
			}
			if ok {
				sum, some = sum+v, true
			}
		}
		if some {
			n.Samples = append(n.Samples, prom.Sample{T: t, V: sum})
		}
		beside.Samples = append(beside.Samples, prom.Sample{T: t, V: 1})
	}
	return []prom.Series{n, beside}, nil
}

// A group's sources are each held for as long as .fill(last) says, which is
// Datadog's answer, not the group's last value.
func TestMonitorFillOfSources(t *testing.T) {
	var d sourced
	for _, at := range []int{0, 50} {
		pts := map[int]float64{}
		for o := at; o < 5*3600; o += 120 {
			pts[o] = 10
		}
		f := newFilled(map[string]map[int]float64{"": pts})
		f.fill, f.after = "last", 60
		d.sources = append(d.sources, f)
	}
	r := monitor(t, "avg(last_10m):sum:a.gauge{k:x} by {node}.fill(last, 60) > 13", map[string]any{"thresholds": th(13)})
	series, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(time.Hour), ddT0.Add(2*time.Hour), true, true)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range series {
		if s.Labels["node"] != "n" {
			continue
		}
		for _, p := range s.Samples {
			// Of the 12 times in two minutes one is held at 7, 0 to 60, and the
			// other at 7, 50 to 110: 14 values of 10.
			if n++; math.Abs(p.V-140./12) > 0.2 {
				t.Fatalf("%v at %s", p.V, p.T)
			}
		}
	}
	if n < 60 {
		t.Errorf("only %d values", n)
	}
}

// What a replay keeps of the points read before is all a later window needs: cut
// into parts, it says the same.
func TestMonitorFillInParts(t *testing.T) {
	sent := map[string]map[string]map[int]float64{"x": {"always": evens(50, 0, 32*60)}}
	for i := range 60 { // each stops at another time
		sent["x"][fmt.Sprint("n", i)] = evens(50, 0, 24*60+i*5)
	}
	for _, query := range []string{
		"avg(last_5m):default_zero(avg:a.gauge{k:x} by {node}) < 1",
		"avg(last_5m):default_zero(sum:a.count{k:x} by {node}.as_rate()) < 1",
		"avg(last_5m):avg:a.gauge{k:x} by {node}.fill(last, 600) < 100",
	} {
		t.Run(query, func(t *testing.T) {
			t.Parallel()
			r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": query[strings.LastIndex(query, " ")+1:]}})
			r.Monitor.OnMissing = "resolve"
			var whole []prom.Series
			asked := 0
			for _, most := range []int{0, 300000} {
				d := &several{sent: sent, max: most}
				got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(24*time.Hour), ddT0.Add(30*time.Hour), false, true)
				if err != nil {
					t.Fatal(err)
				}
				if most == 0 {
					whole, asked = got, len(d.asked)
				} else if !reflect.DeepEqual(got, whole) || len(d.asked) < 2*asked {
					t.Errorf("another answer in parts, or none: %d requests and %d", asked, len(d.asked))
				}
			}
		})
	}
}
