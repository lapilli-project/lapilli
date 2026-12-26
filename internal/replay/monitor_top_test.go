package replay

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// lineAt is a node's value a second after the start, by the points known then:
// on the line between two, and the last held for five minutes.
func lineAt(at map[int]float64, t, known int) (float64, bool) {
	a := t - ((t%10)+10)%10
	for ; ; a -= 10 {
		if t-a > 300 {
			return 0, false
		}
		if _, ok := at[a]; ok && a < known {
			break
		}
	}
	for b := a + 10; b < known; b += 10 {
		if v, ok := at[b]; ok && b >= t {
			return at[a] + (v-at[a])*float64(t-a)/float64(b-a), true
		}
	}
	return at[a], true
}

// rankedBy is what a node is ranked by, worked out a second at a time.
func rankedBy(how string, vs []float64) float64 {
	sum, squares := 0.0, 0.0
	for _, v := range vs {
		sum, squares = sum+v, squares+v*v
	}
	switch how {
	case "mean":
		return sum / float64(len(vs))
	case "max":
		return slices.Max(vs)
	case "min":
		return slices.Min(vs)
	case "last":
		return vs[len(vs)-1]
	case "l2norm":
		return math.Sqrt(squares)
	}
	return sum
}

// At every evaluation the groups with a value are those the ranking, worked out
// again from every point, has first.
func TestMonitorTopEvaluated(t *testing.T) {
	const minutes = 100
	rnd := rand.New(rand.NewPCG(5, 6))
	nodes := map[string]map[int]float64{}
	for i := range 9 {
		at, level := map[int]float64{}, 0.0
		for o := -2 * 3600; o < minutes*60+600; o += 10 {
			if o%(70+10*i) == 0 {
				level = 20 + 180*rnd.Float64()
			}
			if i >= 6 && (o/10+i)%(7*(i-5)) != 0 || i == 4 && o/60%30 > 17 {
				continue // some report seldom, and one goes away
			}
			at[o] = level + 100*rnd.Float64()
		}
		nodes[fmt.Sprintf("n%d", i)] = at
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": nodes}}
	n := 0
	for _, c := range []struct {
		window, grid int
		fill         string
	}{{60, 1, ""}, {300, 2, ""}, {900, 5, ""}, {1800, 10, ""}, {300, 10, ".fill(null)"}, {300, 2, ".fill(last, 60)"}} {
		for _, how := range []string{"mean", "max", "min", "last", "sum", "area", "l2norm"} {
			for _, way := range []string{"desc", "asc"} {
				limit := 1 + rnd.IntN(5)
				query := fmt.Sprintf("avg(last_%dm):top(avg:a.gauge{k:x} by {node}%s, %d, '%s', '%s') > -1", c.window/60, c.fill, limit, how, way)
				r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": -1}, "on_missing_data": "resolve"})
				if r.Unsupported != "" {
					t.Fatal(query, r.Unsupported)
				}
				got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(minutes*time.Minute), time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				fired := map[int][]string{}
				for _, s := range got {
					for _, x := range s.Samples {
						e := int(x.T.Sub(ddT0) / time.Minute)
						fired[e] = append(fired[e], s.Labels["node"])
					}
				}
				for e := range minutes + 1 {
					by := map[string]float64{}
					for node, at := range nodes {
						var vs []float64
						for o := e*60 - c.window; o < e*60; o += c.grid {
							v, ok := lineAt(at, o, e*60+int(knows/time.Second))
							switch c.fill {
							case ".fill(null)":
								v, ok = at[o]
							case ".fill(last, 60)":
								ok = false
								for a := o - (o%10+10)%10; a >= o-60 && !ok; a -= 10 {
									v, ok = at[a]
								}
							}
							if ok {
								vs = append(vs, v)
							}
						}
						if len(vs) > 0 {
							by[node] = rankedBy(how, vs)
						}
					}
					want := make([]string, 0, len(by))
					for node := range by {
						want = append(want, node)
					}
					slices.SortFunc(want, func(a, b string) int {
						if (by[a] < by[b]) == (way == "asc") {
							return -1
						}
						return 1
					})
					want = want[:min(limit, len(want))]
					slices.Sort(want)
					slices.Sort(fired[e])
					n++
					if !slices.Equal(want, fired[e]) {
						t.Errorf("%s at %d: %v, want %v of %v", query, e, fired[e], want, by)
						break
					}
				}
			}
		}
	}
	if n < 5000 {
		t.Errorf("only %d evaluations", n)
	}
}

// A firing gone on with under notify_by is over for a group that isn't among
// the top: it comes among them, between the thresholds, as any other does.
func TestMonitorTopAssumed(t *testing.T) {
	const day = 24 * time.Hour
	at := func(svc, pod string, before, from float64) prom.Series {
		s := prom.Series{Labels: map[string]string{"svc": svc, "pod": pod}}
		for x := ddT0.Add(-2 * day); x.Before(ddT0.Add(time.Hour)); x = x.Add(10 * time.Second) {
			v := before
			if !x.Before(ddT0.Add(30 * time.Minute)) {
				v = from
			}
			s.Samples = append(s.Samples, prom.Sample{T: x, V: v})
		}
		return s
	}
	d := steady{newFilled(nil), []prom.Series{at("a", "1", 60, 10), at("b", "2", 40, 45)}}
	r := monitor(t, "avg(last_1m):top(avg:a.b{*} by {svc,pod}, 1, 'mean', 'desc') > 50", map[string]any{"thresholds": th(50, "critical_recovery", 30), "notify_by": []any{"svc"}, "on_missing_data": "resolve"})
	ctx := WithFiring(context.Background(), map[string][]firing.Firing{r.Name: {{Rule: r.Name, Labels: map[string]string{"svc": "b"}, Start: ddT0.Add(-5 * day)}}})
	ran, fs := Run(ctx, WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1)
	if ran[0].Unsupported != "" || len(fs) != 1 || fs[0].Labels["svc"] != "a" {
		t.Errorf("%q, %+v", ran[0].Unsupported, fs)
	}
}

// A group is new when it first comes among the top, whenever its data began, and
// isn't when it is back within a day.
func TestMonitorTopNewGroup(t *testing.T) {
	at := func(v func(minute int) float64) map[int]float64 {
		out := map[int]float64{}
		for o := -26 * 3600; o < 5400; o += 10 {
			out[o] = v((o+3600*48)/60 - 48*60)
		}
		return out
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": {
		"a": at(func(m int) float64 {
			if m >= 20 && m < 40 || m >= 50 {
				return 10
			}
			return 90
		}),
		"b": at(func(int) float64 { return 60 }),
	}}}
	for _, window := range []string{"1m", "5m"} {
		r := monitor(t, "max(last_"+window+"):top(avg:a.gauge{k:x} by {node}, 1, 'last', 'desc') > 50", map[string]any{"thresholds": th(50), "new_group_delay": 300, "on_missing_data": "resolve"})
		got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(time.Hour), time.Minute)
		if err != nil || r.Unsupported != "" {
			t.Fatal(err, r.Unsupported)
		}
		fired := map[string][]int{}
		for _, s := range got {
			for _, x := range s.Samples {
				fired[s.Labels["node"]] = append(fired[s.Labels["node"]], int(x.T.Sub(ddT0)/time.Minute))
			}
		}
		// It is among them at 20, by the line to a's next point, and fires once five
		// minutes have passed; it is back at 50.
		if b := fired["b"]; len(b) == 0 || b[0] != 26 || !slices.Contains(b, 50) || slices.Contains(b, 45) || !slices.Contains(fired["a"], 0) {
			t.Errorf("%s: %v", window, fired)
		}
	}
}

// A firing of a group out of the top for a day goes on, and the replay says so;
// one of counts isn't of 0 then, whatever on_missing_data is.
func TestMonitorTopLeft(t *testing.T) {
	low, high := map[int]float64{}, map[int]float64{}
	for o := -26 * 3600; o < 30*3600; o += 10 {
		low[o], high[o] = 20, 10
		if o >= 600 {
			high[o] = 30
		}
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": {"a": low, "b": high}}}
	for _, missing := range []string{"", "default"} {
		o := map[string]any{"thresholds": th(5)}
		if missing != "" {
			o["on_missing_data"] = missing
		}
		r := monitor(t, "sum(last_5m):top(sum:a.count{k:x} by {node}.as_count(), 1, 'sum', 'desc') > 5", o)
		ran, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(29*time.Hour), time.Minute, 1)
		if ran[0].Unsupported != "" || !ran[0].Vanished || len(fs) != 2 || !fs[0].End.IsZero() || !fs[1].End.IsZero() {
			t.Errorf("%q: %q, vanished %v, %+v", missing, ran[0].Unsupported, ran[0].Vanished, fs)
		}
	}
}

// At every evaluation the groups of a top() with a time shift in it or around it
// are those the ranking, worked out again from every point of the stretch Datadog
// ranks them by, has first.
func TestMonitorTopShiftedEvaluated(t *testing.T) {
	const minutes = 60
	rnd := rand.New(rand.NewPCG(7, 8))
	nodes := map[string]map[int]float64{}
	for i := range 9 {
		at, level := map[int]float64{}, 0.0
		for o := -4 * 3600; o < minutes*60+600; o += 10 {
			if o%(70+10*i) == 0 {
				level = 20 + 180*rnd.Float64()
			}
			if i >= 6 && (o/10+i)%(7*(i-5)) != 0 || i == 4 && o/60%30 > 17 {
				continue // some report seldom, and one goes away
			}
			at[o] = level + 100*rnd.Float64()
		}
		nodes[fmt.Sprintf("n%d", i)] = at
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": nodes}}
	n := 0
	for _, c := range []struct{ window, own int }{{60, 1}, {300, 2}, {900, 5}, {1800, 10}} {
		for _, ago := range []int{60, 90, 120, 300, 600, 3600} {
			for _, around := range []bool{false, true} {
				for _, how := range []string{"mean", "max", "last"} {
					limit := 1 + rnd.IntN(5)
					query, grid, from := "timeshift(avg:a.gauge{k:x} by {node}, -%d)", 10, -c.window-300
					if around {
						query, grid = "avg:a.gauge{k:x} by {node}", c.own
						if ago < c.window+60 {
							from = -c.window + ago
						}
						query = fmt.Sprintf("timeshift(top(%s, %d, '%s', 'desc'), -%d)", query, limit, how, ago)
					} else {
						query = fmt.Sprintf("top("+query+", %d, '%s', 'desc')", ago, limit, how)
					}
					query = fmt.Sprintf("avg(last_%dm):%s > -1", c.window/60, query)
					r := monitor(t, query, map[string]any{"thresholds": map[string]any{"critical": -1}, "on_missing_data": "resolve"})
					if r.Unsupported != "" {
						t.Fatal(query, r.Unsupported)
					}
					got, err := Condition(context.Background(), WithDatadog(noHistory{}, d), r, ddT0, ddT0.Add(minutes*time.Minute), time.Minute)
					if err != nil {
						t.Fatal(err)
					}
					fired := map[int][]string{}
					for _, s := range got {
						for _, x := range s.Samples {
							e := int(x.T.Sub(ddT0) / time.Minute)
							fired[e] = append(fired[e], s.Labels["node"])
						}
					}
					for e := range minutes + 1 {
						by := map[string]float64{}
						there := map[string]bool{}
						for node, at := range nodes {
							var vs []float64
							for o := e*60 + from; o < e*60+60; o += grid {
								if v, ok := lineAt(at, o-ago, e*60+int(knows/time.Second)); ok {
									vs = append(vs, v)
								}
							}
							for o := e*60 - c.window; o < e*60 && !there[node]; o++ {
								_, there[node] = lineAt(at, o-ago, e*60+int(knows/time.Second))
							}
							if len(vs) > 0 {
								by[node] = rankedBy(how, vs)
							}
						}
						want := make([]string, 0, len(by))
						for node := range by {
							want = append(want, node)
						}
						slices.SortFunc(want, func(a, b string) int {
							if by[a] > by[b] {
								return -1
							}
							return 1
						})
						// One among them with nothing in the window itself has no data.
						want = slices.DeleteFunc(want[:min(limit, len(want))], func(node string) bool { return !there[node] })
						slices.Sort(want)
						slices.Sort(fired[e])
						n++
						if !slices.Equal(want, fired[e]) {
							t.Errorf("%s at %d: %v, want %v of %v", query, e, fired[e], want, by)
							break
						}
					}
				}
			}
		}
	}
	if n < 8500 {
		t.Errorf("only %d evaluations", n)
	}
}

// The evaluations before the period, which its state is from, begin where all a
// top() ranks by has been read: else a group first among them for want of the
// rest would fire on in it.
func TestMonitorTopShiftedWarm(t *testing.T) {
	r := monitor(t, "avg(last_1m):top(timeshift(avg:a.gauge{k:x} by {node}, -3600), 1, 'mean', 'desc') > 50", map[string]any{"thresholds": th(50)})
	_, pieces := monitorPieces(r, ddT0, ddT0.Add(time.Hour))
	first := int(pieces[0][0].Sub(ddT0)/time.Second) - 3600
	a, b := map[int]float64{}, map[int]float64{}
	for o := first - 7200; o < 7200; o += 10 {
		a[o], b[o] = 100, 60
		if o < first {
			a[o] = 1000
		} else if o < first+60 {
			b[o] = 200
		}
	}
	d := &several{sent: map[string]map[string]map[int]float64{"x": {"a": a, "b": b}}}
	ran, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1)
	if ran[0].Unsupported != "" || len(fs) != 1 || fs[0].Labels["node"] != "a" {
		t.Errorf("%q, %+v", ran[0].Unsupported, fs)
	}
}
