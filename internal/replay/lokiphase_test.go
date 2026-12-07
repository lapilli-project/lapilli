package replay

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// gridLoki answers a range query as Loki 3.7 does, for `count_over_time({app="a"}[Rs])`
// with an optional `offset Oms` and `> 0` after it: the points on multiples of
// the step since the epoch, from the start rounded down to the end rounded up
// (alignStartEnd), each the lines in (t-o-r, t-o] (range_vector.go). It keeps
// what it was asked.
type gridLoki struct {
	mu    sync.Mutex
	lines []time.Time
	asked []string
	reqs  [][3]int64 // start, end, step in ms
}

var gridExpr = regexp.MustCompile(`^count_over_time\(\{app="a"\}\[(\d+)s\](?: offset (\d+)ms)?\) > 0$`)

func (g *gridLoki) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	g.mu.Lock()
	g.asked = append(g.asked, fmt.Sprintf("%s %s %s %s", expr, start.UTC().Format("15:04:05.000"), end.UTC().Format("15:04:05.000"), step))
	g.reqs = append(g.reqs, [3]int64{start.UnixMilli(), end.UnixMilli(), step.Milliseconds()})
	g.mu.Unlock()
	m := gridExpr.FindStringSubmatch(expr)
	if m == nil {
		return nil, nil
	}
	r, _ := strconv.Atoi(m[1])
	o, _ := strconv.Atoi(m[2])
	rng, off := time.Duration(r)*time.Second, time.Duration(o)*time.Millisecond
	ms := step.Milliseconds()
	first := time.UnixMilli(start.UnixMilli() / ms * ms)
	s := prom.Series{Labels: map[string]string{"app": "a"}}
	for t := first; ; t = t.Add(step) {
		n := 0
		for _, l := range g.lines {
			if l.After(t.Add(-off-rng)) && !l.After(t.Add(-off)) {
				n++
			}
		}
		if n > 0 {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: float64(n)})
		}
		if !t.Before(end) {
			break
		}
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{s}, nil
}

// A Loki group placed a fraction of a second past a second is evaluated
// where the ruler did (states.md, section 12): a line stamped between the
// second and the group's time is in what the ruler counted. The replay asks
// Loki on its own grid with the ranges moved back, one point an evaluation,
// and puts each point at its evaluation. Evaluated on the second, as released
// versions did, the line is missed.
func TestPlacedLokiGroupToTheMillisecond(t *testing.T) {
	// A line 50ms past :20 of the minutes 2 to 4; the group runs at :20.123.
	loki := &gridLoki{}
	for m := 2; m <= 4; m++ {
		loki.lines = append(loki.lines, t0.Add(time.Duration(m)*time.Minute+20*time.Second+50*time.Millisecond))
	}
	h := WithLogs(&points{}, func(rules.Rule) (History, error) { return loki, nil })
	r := rules.Rule{Name: "L", Expr: `count_over_time({app="a"}[30s]) > 0`, Logs: rules.LokiRuler, Group: "g", Interval: time.Minute, Phase: 20*time.Second + 123*time.Millisecond}
	from, to := t0, t0.Add(10*time.Minute)
	ran, fs := Run(context.Background(), h, one([]rules.Rule{r}), from, to, time.Minute, 1)
	for _, x := range ran {
		if x.Unsupported != "" {
			t.Fatalf("%s: %s", x.Name, x.Unsupported)
		}
	}
	// The line is in the window of the evaluation at :20.123 of minutes 2 to
	// 4, and in no other; the firing ends at the next evaluation.
	if len(fs) != 1 || !fs[0].Start.Equal(t0.Add(2*time.Minute+20*time.Second+123*time.Millisecond)) || !fs[0].End.Equal(t0.Add(5*time.Minute+20*time.Second+123*time.Millisecond)) {
		t.Fatalf("firings: %+v", fs)
	}
	// Every request is on Loki's grid at the replay's step, its ranges
	// moved back by 39.877s, and the rule's chunks are one request each.
	if len(loki.reqs) == 0 {
		t.Fatal("nothing asked")
	}
	for i, q := range loki.reqs {
		if q[0]%q[2] != 0 || q[2] != time.Minute.Milliseconds() {
			t.Errorf("ask %d, %s: not on Loki's grid at the step", i, loki.asked[i])
		}
	}
	if want := `count_over_time({app="a"}[30s] offset 39877ms) > 0`; len(loki.asked) == 0 || loki.asked[0][:len(want)] != want {
		t.Errorf("asked %q, want %q", loki.asked, want)
	}
	// What Plan counts is what is asked.
	loki.mu.Lock()
	asked := len(loki.asked)
	loki.mu.Unlock()
	if p := Plan(h, one([]rules.Rule{r}), from, to, time.Minute); p.Requests != asked {
		t.Errorf("Plan counts %d requests, Run asked %d: %q", p.Requests, asked, loki.asked)
	}
	// The place to the second, as released versions had it, misses the line.
	whole := r
	whole.Phase = 20 * time.Second
	loki2 := &gridLoki{lines: loki.lines}
	h2 := WithLogs(&points{}, func(rules.Rule) (History, error) { return loki2, nil })
	if _, fs = Run(context.Background(), h2, one([]rules.Rule{whole}), from, to, time.Minute, 1); len(fs) != 0 {
		t.Errorf("on the second: %+v", fs)
	}
}

// A placed Loki group asks one point an evaluation, where it asked a point
// a second at the greatest step dividing its step and its place: a 1m group
// at 20.123s is one request a day's chunk, not 60 points an evaluation at a
// millisecond step.
func TestPlacedLokiGroupAsksFewerPoints(t *testing.T) {
	loki := &gridLoki{}
	h := WithLogs(&points{}, func(rules.Rule) (History, error) { return loki, nil })
	r := rules.Rule{Name: "L", Expr: `count_over_time({app="a"}[30s]) > 0`, Logs: rules.LokiRuler, Group: "g", Interval: time.Minute, Phase: 20*time.Second + 123*time.Millisecond}
	from, to := t0, t0.Add(48*time.Hour)
	Run(context.Background(), h, one([]rules.Rule{r}), from, to, time.Minute, 1)
	p := Plan(h, one([]rules.Rule{r}), from, to, time.Minute)
	if p.Requests != len(loki.reqs) {
		t.Errorf("Plan %d, asked %d", p.Requests, len(loki.reqs))
	}
	// 2880 evaluations, a day's chunk a request (a few, with the evaluations
	// before the period): not thousands, as a request a stretch of seconds
	// of a millisecond step was.
	if len(loki.reqs) > 4 {
		t.Errorf("%d requests for 2880 evaluations", len(loki.reqs))
	}
	for _, q := range loki.reqs {
		if q[2] != time.Minute.Milliseconds() {
			t.Errorf("asked at a step of %dms", q[2])
		}
	}
}

// Where the expression can't be moved back, the group is asked as before:
// at its place less the fraction, on the second, and the run says so where
// it says what it placed.
func TestPlacedLokiGroupNotMovedBack(t *testing.T) {
	loki := &gridLoki{}
	h := WithLogs(&points{}, func(rules.Rule) (History, error) { return loki, nil })
	// Log lines, not a metric: nothing to move.
	r := rules.Rule{Name: "L", Expr: `sum by (a) (rate({app="a"}[1m])) / on (a) sum by (a) (rate({app="b"}[1m]))`, Logs: rules.LokiRuler, Group: "g", Namespace: "ns", Interval: time.Minute, Phase: 20*time.Second + 123*time.Millisecond}
	if got := r.AskedPhase(); got != 20*time.Second {
		t.Fatalf("asked at %v, want the second", got)
	}
	Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(10*time.Minute), time.Minute, 1)
	if len(loki.reqs) == 0 {
		t.Fatal("nothing asked")
	}
	for _, q := range loki.reqs {
		if q[0]%1000 != 0 || q[0]%q[2] == 0 {
			t.Errorf("asked from %d ms at %d ms: not the second, off the grid, as before", q[0], q[2])
		}
	}
	// The run says it.
	u := &rules.Unplaced{}
	rs := []rules.Rule{r}
	rules.Replaying{Unplaced: u, Places: map[rules.Place]time.Duration{{Namespace: "ns", Group: "g"}: 20*time.Second + 123*time.Millisecond}}.Apply(rs)
	said := u.Said("Loki")
	if len(said) != 1 || !regexp.MustCompile(`placed to the second only.*"g"`).MatchString(said[0]) {
		t.Errorf("said %q", said)
	}
}
