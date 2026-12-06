package replay

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// A reduce over math or a threshold of one kind's range queries, worked out
// on Grafana's points (docs/design/loki.md, "A reduce over math of one
// kind's range queries, on Grafana's points"): the stand-ins answer from the
// range's start every step, so the points are those of the grid Lapilli asks
// on, and each test says what Grafana's are, counted from the grid. Values
// and counts only.

// oneSpec is a Grafana rule with a range query A of Prometheus or of a Loki,
// a step M over it (math, or a threshold), a reduce D of that, and a
// condition C.
type oneSpec struct {
	loki     bool
	interval string // the group's, "10s" by default
	window   int    // seconds, 60 by default
	step     string // a Prometheus query's interval ("" for none), or a Loki's step
	offset   int
	math     string // the step M: a math expression, or "threshold"
	reducer  string
	mode     string
	cond     string
	direct   bool // the reduce reads A itself
}

func (p oneSpec) doc() string {
	def := func(s *string, v string) {
		if *s == "" {
			*s = v
		}
	}
	def(&p.interval, "10s")
	def(&p.reducer, "count")
	def(&p.math, "$A * 2")
	def(&p.cond, `{type: math, expression: '$D + 1'}`)
	if p.window == 0 {
		p.window = 60
	}
	a := fmt.Sprintf(`{refId: A, datasourceUid: gmp, relativeTimeRange: {from: %d, to: 0}, model: {expr: x, instant: false, intervalMs: 1000, maxDataPoints: 43200, utcOffsetSec: %d, interval: '%s'}}`, p.window, p.offset, p.step)
	if p.loki {
		a = fmt.Sprintf(`{refId: A, datasourceUid: loki, relativeTimeRange: {from: %d, to: 0}, model: {datasource: {type: loki, uid: loki}, expr: 'sum(count_over_time({app="shop"}[30s]))', queryType: range, step: %s}}`, p.window, p.step)
	}
	step, in := "", "A"
	switch {
	case p.direct:
	case p.math == "threshold":
		step, in = "\n          - {refId: M, datasourceUid: __expr__, model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [0]}}]}}", "M"
	default:
		step, in = fmt.Sprintf("\n          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '%s'}}", p.math), "M"
	}
	settings := ""
	if p.mode != "" {
		settings = ", settings: {mode: " + p.mode + "}"
	}
	return fmt.Sprintf(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: %s
    rules:
      - uid: ok
        title: One
        condition: C
        noDataState: NoData
        data:
          - %s%s
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: %s, reducer: %s%s}}
          - {refId: C, datasourceUid: __expr__, model: %s}
`, p.interval, a, step, in, p.reducer, settings, p.cond)
}

// rule is the spec's rule, replayed as given.
func (p oneSpec) rule(t *testing.T, as rules.Replaying) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(p.doc()))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %+v", err, rs)
	}
	if as.Kinds == nil {
		as.Kinds = map[string]string{"loki": rules.KindLoki, "gmp": "prometheus"}
	}
	as.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Fatal(rs[0].Unsupported)
	}
	return rs[0]
}

// history is the stand-in the spec's rule is replayed against.
func (p oneSpec) history(t *testing.T, v func(time.Time) (float64, bool)) (History, *points) {
	t.Helper()
	pts := &points{name: "a", v: v}
	if p.loki {
		return logsAt2(t, history{}, pts), pts
	}
	return pts, pts
}

// grid is the brute-force reduce Grafana does at the evaluation at T of the
// points of a range of w seconds on a grid of whole seconds (the step is
// 1s): each point with a value, both ends in; out is the points' values
// after the step (twice, or 1 over 0).
func grid(T time.Time, w int64, v func(time.Time) (float64, bool), step func(float64) float64) (count, sum, mx float64) {
	mx = math.NaN()
	for s := T.Unix() - w; s <= T.Unix(); s++ {
		x, ok := v(time.Unix(s, 0).UTC())
		if !ok {
			continue
		}
		x = step(x)
		count++
		sum += x
		if math.IsNaN(mx) || x > mx {
			mx = x
		}
	}
	return count, sum, mx
}

// A third of the seconds have no point; the others are the second modulo 7.
func holes(t time.Time) (float64, bool) {
	s := t.Unix()
	return float64(s % 7), s%3 != 0
}

// count, sum and max of math over a range query at 1s, and of a threshold
// of it, are those of its points, at a replay step of 10s and of a minute,
// for a Prometheus query and a Loki's.
func TestOneKindReduceOnPoints(t *testing.T) {
	double := func(x float64) float64 { return 2 * x }
	positive := func(x float64) float64 {
		if x > 0 {
			return 1
		}
		return 0
	}
	from := t0.Add(time.Hour)
	for _, loki := range []bool{false, true} {
		for _, mathStep := range []string{"$A * 2", "threshold"} {
			for _, interval := range []string{"10s", "1m"} {
				for _, reducer := range []string{"count", "sum", "max"} {
					name := fmt.Sprintf("loki=%v %s %s %s", loki, mathStep, interval, reducer)
					spec := oneSpec{loki: loki, interval: interval, math: mathStep, reducer: reducer}
					if loki {
						spec.step = "1s"
					}
					step, _ := time.ParseDuration(interval)
					r := spec.rule(t, rules.Replaying{})
					if rd := r.Graph.Steps["D"].Reduce; rd == nil || len(rd.Paired) != 1 || !rd.OneKind {
						t.Fatalf("%s: reduce %+v", name, rd)
					}
					h, pts := spec.history(t, holes)
					got := pairedValues(t, h, r, from, from.Add(6*time.Minute), step)
					f := double
					if mathStep == "threshold" {
						f = positive
					}
					checked := 0
					for at := from; !at.After(from.Add(6 * time.Minute)); at = at.Add(step) {
						n, sum, mx := grid(at, 60, holes, f)
						want := map[string]float64{"count": n, "sum": sum, "max": mx}[reducer]
						if got[at] != want+1 {
							t.Errorf("%s at %s: %v, want %v", name, at.Format("15:04:05"), got[at]-1, want)
						}
						checked++
					}
					if checked < 6 || len(pts.asked) == 0 {
						t.Fatalf("%s: checked %d, asked %d", name, checked, len(pts.asked))
					}
					// Each query asked at its own step, a batch of evaluations
					// at a time, not once a replay step.
					for _, a := range pts.asked {
						if !strings.HasSuffix(a, " 1s") {
							t.Errorf("%s asked %q", name, a)
						}
					}
					if reducer == "count" && interval == "10s" && got[from]-1 < 40 {
						t.Errorf("%s: a count of %v is of the replay's steps, not Grafana's points", name, got[from]-1)
					}
				}
			}
		}
	}
}

// A spike of one second a minute that falls between replay steps: max over
// the points sees it, as Grafana's does; over the replay's steps it doesn't.
func TestOneKindSpikeBetweenSteps(t *testing.T) {
	spike := func(x time.Time) (float64, bool) {
		if x.Unix()%60 == 13 {
			return 100, true
		}
		return 0, true
	}
	spec := oneSpec{reducer: "max", math: "$A * 1", cond: `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [50]}}]}`}
	to := t0.Add(5 * time.Minute)
	for _, c := range []struct {
		name  string
		as    rules.Replaying
		fires bool
	}{{"points", rules.Replaying{}, true}, {"--grafana-points=false", rules.Replaying{NoGrafanaPoints: true}, false}} {
		r := spec.rule(t, c.as)
		h, _ := spec.history(t, spike)
		ran, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, to, time.Minute, 1)
		if (len(fs) > 0) != c.fires || ran[0].OnSteps != "" {
			t.Errorf("%s: firings %v, want some %v; on steps %q", c.name, fs, c.fires, ran[0].OnSteps)
		}
		if c.fires && (len(fs) != 1 || !fs[0].Start.Equal(t0)) {
			t.Errorf("%s: %v, want one from the start: every 60s window holds a :13", c.name, fs)
		}
	}
	// At 10s steps no evaluation lands on a :13, and the window's points hold one throughout.
	spec.interval = "10s"
	r := spec.rule(t, rules.Replaying{})
	h, _ := spec.history(t, spike)
	got := pairedValues(t, h, r, t0.Add(time.Hour), t0.Add(time.Hour+3*time.Minute), 10*time.Second)
	for at := t0.Add(time.Hour); !at.After(t0.Add(time.Hour + 3*time.Minute)); at = at.Add(10 * time.Second) {
		if _, _, mx := grid(at, 60, spike, func(x float64) float64 { return x }); mx != 100 || got[at] != 1 {
			t.Errorf("at %s: brute force %v, condition %v", at.Format("15:04:05"), mx, got[at])
		}
	}
}

// A step under a second, and a reduce in dropNN mode, have the replay's
// steps to be worked out on: they aren't refused, as over two kinds.
func TestOneKindWhatStaysOnSteps(t *testing.T) {
	for name, spec := range map[string]oneSpec{
		"a step under 1s (Prometheus)":     {step: "500ms"},
		"dropNN":                           {mode: "dropNN"},
		"a reduce in dropNN of a Loki":     {loki: true, step: "1s", mode: "dropNN"},
		"an offset that isn't whole":       {offset: 0, step: "500ms", math: "threshold"},
		"a direct reduce, a step under 1s": {direct: true, step: "500ms", offset: 3600},
	} {
		r := spec.rule(t, rules.Replaying{})
		rd := r.Graph.Steps["D"].Reduce
		if r.Unsupported != "" || (rd != nil && len(rd.Paired) > 0) {
			t.Errorf("%s: %q, %+v", name, r.Unsupported, rd)
			continue
		}
		h, pts := spec.history(t, func(x time.Time) (float64, bool) { return float64(x.Unix() % 2), true })
		_, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(10*time.Minute), time.Minute, 1)
		if len(pts.asked) == 0 {
			t.Errorf("%s: nothing asked (%v)", name, fs)
		}
		for _, a := range pts.asked {
			// On the replay's step, or a subquery of it: not at 500ms or 1s.
			if strings.HasSuffix(a, " 500ms") {
				t.Errorf("%s asked %q", name, a)
			}
		}
	}
}

// One kind past the bound on one evaluation's math is worked out again, once,
// on the replay's steps, and says so; two kinds are refused.
func TestOneKindPastTheBound(t *testing.T) {
	// 300 series of 601 points: 180,000 items against 100,000.
	spec := oneSpec{interval: "1m", window: 600, reducer: "max", cond: `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}`}
	to := t0.Add(5 * time.Minute)
	steps := spec.rule(t, rules.Replaying{NoGrafanaPoints: true})
	ranSteps, onSteps := Run(context.Background(), newCapped(many(300), 1_000_000), one([]rules.Rule{steps}), t0, to, time.Minute, 1)
	if ranSteps[0].OnSteps != "" || ranSteps[0].Unsupported != "" || len(onSteps) != 300 {
		t.Fatalf("on steps by the option: %q %q, %d firings", ranSteps[0].OnSteps, ranSteps[0].Unsupported, len(onSteps))
	}
	// Two rules alike share their requests; each falls back.
	a, b := spec.rule(t, rules.Replaying{}), spec.rule(t, rules.Replaying{})
	a.Name, b.Name, b.UID = "A", "B", "ok2"
	h := newCapped(many(300), 1_000_000)
	ran, fs := Run(context.Background(), h, one([]rules.Rule{a, b}), t0, to, time.Minute, 2)
	if len(ran) != 2 || len(fs) != 600 {
		t.Fatalf("%d rules, %d firings, want 2 and 600: %+v", len(ran), len(fs), ran)
	}
	for _, r := range ran {
		if r.OnSteps != rules.OnStepsBound || r.Unsupported != "" || r.Errored != nil {
			t.Errorf("%s: on steps %q, unsupported %q, errored %+v", r.Name, r.OnSteps, r.Unsupported, r.Errored)
		}
	}
	for _, f := range fs {
		if f.Rule == "A" && !f.Start.Equal(onSteps[0].Start) {
			t.Errorf("fell back, a firing from %s; on steps by the option from %s", f.Start, onSteps[0].Start)
			break
		}
	}
	// A rule that errors in Grafana's own way in the first try doesn't count
	// those in the second twice: nothing here errors.
	// Two kinds, each of the same labels: refused, not put on steps.
	doc := pairedSpec{from: 600, to: 0, math: "$A * $B", reducer: "max", interval: "1m", lokiStep: "1s", promInterval: "1s",
		cond: `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}`}.doc()
	r := together(t, doc)
	hh := logsAt2(t, many(300), many(300))
	ranTwo, fsTwo := Run(context.Background(), hh, one([]rules.Rule{r}), t0, to, time.Minute, 1)
	if ranTwo[0].Unsupported == "" || ranTwo[0].OnSteps != "" || len(fsTwo) != 0 {
		t.Errorf("two kinds: %q on steps %q, %d firings: want refused", ranTwo[0].Unsupported, ranTwo[0].OnSteps, len(fsTwo))
	}
}

// What Plan counts is what Run asks, with the option and without.
func TestOneKindPlanIsRun(t *testing.T) {
	from := t0.Add(time.Hour)
	for _, off := range []bool{false, true} {
		for _, interval := range []string{"10s", "1m"} {
			for _, direct := range []bool{false, true} {
				spec := oneSpec{interval: interval, window: 600, reducer: "sum"}
				if direct {
					spec = oneSpec{interval: interval, window: 600, reducer: "sum", direct: true, step: "7s", offset: 3600}
				}
				r := spec.rule(t, rules.Replaying{NoGrafanaPoints: off})
				step, _ := time.ParseDuration(interval)
				mu := &sync.Mutex{}
				c := &tallied{mu: mu, by: map[string]int{}, asks: map[request]int{}, pieces: true}
				plan := Plan(c, one([]rules.Rule{r}), from, from.Add(3*time.Hour), step)
				Run(context.Background(), c, one([]rules.Rule{r}), from, from.Add(3*time.Hour), step, 1)
				sent := 0
				for _, n := range c.by {
					sent += n
				}
				if plan.Requests != sent || sent == 0 {
					t.Errorf("option off %v, %s, direct %v: Plan counts %d, Run sent %d", off, interval, direct, plan.Requests, sent)
				}
			}
		}
	}
}

// A reduce straight over a Prometheus range query with a utcOffsetSec its
// step doesn't divide is on Grafana's grid, which the offset moves: a 7s step
// and an hour's offset put its points on the seconds that are 5 past a
// multiple of 7. One the step divides stays a subquery.
func TestOneKindOffsetGrid(t *testing.T) {
	from := t0.Add(time.Hour)
	// 3600 is 2 past a multiple of 7: the points are at t+3600 = 0 mod 7.
	const step, off = 7, 3600
	r := oneSpec{direct: true, step: "7s", offset: off, interval: "10s", reducer: "count"}.rule(t, rules.Replaying{})
	if rd := r.Graph.Steps["D"].Reduce; rd == nil || len(rd.Paired) != 1 || rd.Folded == nil || r.Graph.Asks["D"].Expr != "" {
		t.Fatalf("not worked out on points: %+v, asks %+v", rd, r.Graph.Asks)
	}
	h, pts := oneSpec{}.history(t, func(time.Time) (float64, bool) { return 1, true })
	got := pairedValues(t, h, r, from, from.Add(5*time.Minute), 10*time.Second)
	for at := from; !at.After(from.Add(5 * time.Minute)); at = at.Add(10 * time.Second) {
		lo := floorDiv(at.Unix()-60+off, step)*step - off
		hi := floorDiv(at.Unix()+off, step)*step - off
		want := float64((hi-lo)/step + 1)
		if got[at] != want+1 {
			t.Errorf("at %s: count %v, want %v", at.Format("15:04:05"), got[at]-1, want)
		}
	}
	for _, a := range pts.asked {
		// Each range starts on the grid the offset makes.
		var start time.Time
		fields := strings.Fields(a)
		if len(fields) < 3 {
			t.Fatalf("asked %q", a)
		}
		start, _ = time.Parse("2006-01-02 15:04:05.000", "2026-11-01 "+fields[len(fields)-3])
		if (start.Unix()+off)%step != 0 || !strings.HasSuffix(a, " 7s") {
			t.Errorf("asked %q: not on the grid less the offset", a)
		}
	}
	// A step that divides the offset (15s), and no offset: a subquery.
	for name, spec := range map[string]oneSpec{
		"15s with an hour's offset": {direct: true, step: "15s", offset: off},
		"7s with none":              {direct: true, step: "7s"},
	} {
		r := spec.rule(t, rules.Replaying{})
		if r.Graph.Steps["D"].Reduce != nil || r.Graph.Asks["D"].Expr == "" {
			t.Errorf("%s: %+v, asks %+v", name, r.Graph.Steps["D"], r.Graph.Asks)
		}
	}
	// --grafana-points=false: a subquery again.
	r = oneSpec{direct: true, step: "7s", offset: off}.rule(t, rules.Replaying{NoGrafanaPoints: true})
	if r.Graph.Steps["D"].Reduce != nil || r.Graph.Asks["D"].Expr == "" {
		t.Errorf("option off: %+v, asks %+v", r.Graph.Steps["D"], r.Graph.Asks)
	}
}

// The estimate of a math step on the replay's steps counts a range query's
// points at its step: Prometheus answers a point every step. A range of an
// hour at 1s is 3600 points a series.
func TestOneKindEstimateAtTheStep(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    interval: 1m
    rules:
      - title: Quotient
        condition: C
        noDataState: OK
        execErrState: OK
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 3600, to: 0}, model: {expr: top}}
          - {refId: B, datasourceUid: gmp, relativeTimeRange: {from: 3600, to: 0}, model: {expr: bottom}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: max}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [0]}}]}
`))
	if err != nil || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	rules.Replaying{NoGrafanaPoints: true}.Apply(rs)
	const n, points = 100, 3601 // an hour at 1s, both ends in
	h := history{}
	labels := 0
	for i := 0; i < n; i++ {
		l := map[string]string{"pod": fmt.Sprint(i)}
		labels += len("pod") + len(l["pod"])
		h["top"] = append(h["top"], from(l, -120, 200))
		h["bottom"] = append(h["bottom"], from(l, -120, 200))
	}
	// 40 a point, and 88 a point more as both sides are series.
	grafana := int64(labels + n*(500+(40+88)*points))
	for _, c := range []struct {
		limit int64
		errs  bool
	}{{grafana, false}, {grafana - 1, true}} {
		ran, _ := Run(context.Background(), limited{h, c.limit}, one(rs), t0, t0.Add(10*time.Minute), time.Minute, 2)
		if got := ran[0].Errored != nil; got != c.errs {
			t.Errorf("limit %d (estimate %d): errored %+v, want error %v", c.limit, grafana, ran[0].Errored, c.errs)
		}
	}
}
