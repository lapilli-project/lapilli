package replay

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// A reduce over one kind's range queries on Grafana's points can pass the
// bounds a replay holds the answers to: one evaluation's math, and a batch's
// answers past --max-samples. The rule falls back to the replay's steps for
// both, wherever in the evaluation the math passes it, and once for all the
// calls that replay it. Values and counts only.

// capped is a history that holds the answers to one range to what a real
// client does (--max-samples, prom.Tally): past it, the client's own error.
type capped struct {
	h   History
	max int
	mu  *sync.Mutex
	// byStep counts the ranges asked, by their step.
	byStep map[time.Duration]int
}

func newCapped(h History, max int) *capped {
	return &capped{h: h, max: max, mu: &sync.Mutex{}, byStep: map[time.Duration]int{}}
}

func (c *capped) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	c.mu.Lock()
	c.byStep[step]++
	c.mu.Unlock()
	got, err := c.h.QueryRange(ctx, expr, start, end, step)
	if err != nil {
		return nil, err
	}
	if err := prom.NewTally(c.max).Add(got); err != nil {
		return nil, err
	}
	return got, nil
}

func (c *capped) MaxSamples() int { return c.max }

func (c *capped) asked(step time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byStep[step]
}

// A batch of ranges whose answers are past --max-samples is past the bound
// as one evaluation's math is: the rule falls back to the replay's steps,
// which asks 1,440 points a series, and says so. With the cap higher, it is
// on Grafana's points.
func TestBatchAnswersPastMaxSamplesFallBack(t *testing.T) {
	spec := oneSpec{interval: "1m", window: 60, math: "$A > 0", reducer: "sum", cond: `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}`}
	to := t0.Add(time.Hour)
	// 40 series: a batch of an hour and a window at 1s is 3,661 points each,
	// 146,440 samples; a chunk on steps is 61 each.
	h := newCapped(many(40), 100_000)
	ran, fs := Run(context.Background(), h, one([]rules.Rule{spec.rule(t, rules.Replaying{})}), t0, to, time.Minute, 1)
	if ran[0].Unsupported != "" || ran[0].OnSteps != rules.OnStepsBound {
		t.Fatalf("unsupported %q, on steps %q", ran[0].Unsupported, ran[0].OnSteps)
	}
	if !strings.Contains(ran[0].OnSteps, "--max-samples") {
		t.Errorf("the note doesn't say what to raise: %q", ran[0].OnSteps)
	}
	steps, want := Run(context.Background(), newCapped(many(40), 100_000), one([]rules.Rule{spec.rule(t, rules.Replaying{NoGrafanaPoints: true})}), t0, to, time.Minute, 1)
	if steps[0].OnSteps != "" || len(fs) == 0 || len(fs) != len(want) {
		t.Errorf("%d firings, on steps by the option %d (%q)", len(fs), len(want), steps[0].OnSteps)
	}
	// Raised, it fits: on points, no note.
	ran, _ = Run(context.Background(), newCapped(many(40), 200_000), one([]rules.Rule{spec.rule(t, rules.Replaying{})}), t0, to, time.Minute, 1)
	if ran[0].Unsupported != "" || ran[0].OnSteps != "" {
		t.Errorf("under the cap: unsupported %q, on steps %q", ran[0].Unsupported, ran[0].OnSteps)
	}
}

// What a point past --max-samples is told by: the client's error, and only
// for samples (the series and labels it holds a range to are not it).
func TestOverSamples(t *testing.T) {
	err := prom.NewTally(10).Add([]prom.Series{{Labels: map[string]string{"a": "1"}, Samples: make([]prom.Sample, 11)}})
	if !prom.OverSamples(err) || !prom.OverBound(err) {
		t.Errorf("11 samples against 10: %v", err)
	}
	if prom.OverSamples(fmt.Errorf("the answers hold more than 10 samples")) || prom.OverSamples(nil) {
		t.Error("an error that is not the client's")
	}
}

// boundHist answers "a" with n series of a point at every step, "b" with k
// series of one (an instant query, so each is a number). MaxSamples 1000:
// the bound on one evaluation's math is 100,000 items.
type boundHist struct{ n, k int }

func (h boundHist) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	n := h.n
	if strings.HasPrefix(expr, "b") {
		n = h.k
	}
	var out []prom.Series
	for i := range n {
		s := prom.Series{Labels: map[string]string{"i": fmt.Sprint(i)}}
		for t := start; !t.After(end); t = t.Add(step) {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
		out = append(out, s)
	}
	return out, nil
}

func (boundHist) MaxSamples() int { return 1000 }

// The bound passed by math after the reduce, in the same evaluation, falls
// back as one passed in the reduce does: the reduce's items count against it.
func TestBoundPassedAfterTheReduceFallsBack(t *testing.T) {
	extra := `
          - {refId: B, datasourceUid: gmp, model: {expr: b, instant: true}}
          - {refId: E, datasourceUid: __expr__, model: {type: math, expression: '$B * 2'}}
          - {refId: F, datasourceUid: __expr__, model: {type: reduce, expression: E, reducer: last}}`
	// D: 10 series of 3,001 points through $A * 2, some 60,000 items on
	// points; E: 10,000 numbers: past the bound together, each within it.
	doc := boundDoc(3000, "$A * 2", "max", extra, `{type: math, expression: '$D + $F > 0'}`)
	from := t0.Add(48 * time.Hour)
	to := from.Add(5 * time.Minute)
	h := boundHist{n: 10, k: 10_000}
	steps := ruleOf(t, doc, rules.Replaying{NoGrafanaPoints: true})
	ranSteps, want := Run(context.Background(), h, one([]rules.Rule{steps}), from, to, time.Minute, 1)
	if ranSteps[0].Unsupported != "" || len(want) == 0 {
		t.Fatalf("on steps by the option: %q, %d firings", ranSteps[0].Unsupported, len(want))
	}
	ran, fs := Run(context.Background(), h, one([]rules.Rule{ruleOf(t, doc, rules.Replaying{})}), from, to, time.Minute, 1)
	if ran[0].Unsupported != "" || ran[0].OnSteps != rules.OnStepsBound || len(fs) != len(want) {
		t.Errorf("unsupported %q, on steps %q, %d firings, want %d", ran[0].Unsupported, ran[0].OnSteps, len(fs), len(want))
	}
}

func boundDoc(window int, math, reducer, extra, cond string) string {
	return fmt.Sprintf(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: bd
        title: BD
        condition: C
        noDataState: OK
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: %d, to: 0}, model: {expr: a, instant: false, intervalMs: 1000, maxDataPoints: 43200}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '%s'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: %s}}%s
          - {refId: C, datasourceUid: __expr__, model: %s}
`, window, math, reducer, extra, cond)
}

func ruleOf(t *testing.T, doc string, as rules.Replaying) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(doc))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %+v", err, rs)
	}
	as.Kinds = map[string]string{"gmp": "prometheus"}
	as.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Fatal(rs[0].Unsupported)
	}
	return rs[0]
}

// A rule that fell back is worked out on its steps by every later call of
// the same replay (WithFor's, with each "for"), not tried on points again.
func TestFallbackIsRememberedAcrossCalls(t *testing.T) {
	spec := oneSpec{interval: "1m", window: 60, math: "$A > 0", reducer: "sum", cond: `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}`}
	r := spec.rule(t, rules.Replaying{})
	h := newCapped(many(40), 100_000)
	to := t0.Add(time.Hour)
	out, err := WithFor(context.Background(), h, r, []time.Duration{0, time.Minute, 5 * time.Minute}, t0, to, time.Minute)
	if err != nil || len(out) != 3 {
		t.Fatalf("%v, %d fors", err, len(out))
	}
	// The points attempt, ranges at Grafana's 1s, is of the first call alone
	// (the day before the period fits the cap, the period doesn't): two
	// ranges, where three calls each trying would ask six.
	if n := h.asked(time.Second); n != 2 {
		t.Errorf("%d ranges at Grafana's step, want the 2 of the first call", n)
	}
	for d, fs := range out {
		steps, _ := WithFor(context.Background(), newCapped(many(40), 100_000), spec.rule(t, rules.Replaying{NoGrafanaPoints: true}), []time.Duration{d}, t0, to, time.Minute)
		if len(fs) == 0 || len(fs) != len(steps[d]) {
			t.Errorf("for %s: %d firings, %d on steps by the option", d, len(fs), len(steps[d]))
		}
	}
}

// The evaluations of a rule that runs far apart (an hour, a minute's window)
// aren't asked in one range with the points between, which none reads: each
// is a batch of its own, and Plan counts what Run sends.
func TestBatchesSplitAtAGap(t *testing.T) {
	spec := oneSpec{interval: "1h", window: 60, math: "$A > 0", reducer: "sum", cond: `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}`}
	from := t0.Add(time.Hour)
	to := from.Add(24 * time.Hour)
	r := spec.rule(t, rules.Replaying{})
	c := &tallied{mu: &sync.Mutex{}, by: map[string]int{}, asks: map[request]int{}, pieces: true}
	plan := Plan(c, one([]rules.Rule{r}), from, to, time.Minute)
	Run(context.Background(), c, one([]rules.Rule{r}), from, to, time.Minute, 1)
	sent := 0
	for _, n := range c.by {
		sent += n
	}
	if plan.Requests != sent || sent == 0 {
		t.Errorf("Plan counts %d, Run sent %d", plan.Requests, sent)
	}
	ranges, most := 0, time.Duration(0)
	for q, n := range c.asks {
		if time.Duration(q.step) == time.Second && n > 0 {
			ranges++
			most = max(most, time.Duration(q.end-q.start)*time.Millisecond)
		}
	}
	// A day of hourly evaluations, a few more with the warmup, each its own
	// range of a window: 61 points, not 10,000.
	if ranges < 24 || ranges > 30 || most > 2*time.Minute {
		t.Errorf("%d ranges at 1s, the longest %s: want a window each", ranges, most)
	}
	// Close together they stay in one: a minute's group, a minute's window.
	near := oneSpec{interval: "1m", window: 60, math: "$A > 0", reducer: "sum", cond: spec.cond}.rule(t, rules.Replaying{})
	c2 := &tallied{mu: &sync.Mutex{}, by: map[string]int{}, asks: map[request]int{}, pieces: true}
	Run(context.Background(), c2, one([]rules.Rule{near}), from, to, time.Minute, 1)
	ranges = 0
	for q := range c2.asks {
		if time.Duration(q.step) == time.Second {
			ranges++
		}
	}
	if ranges != 9 && ranges != 10 {
		t.Errorf("a minute's group: %d ranges at 1s, want a day in about 8.6 batches of 10,000 points", ranges)
	}
}
