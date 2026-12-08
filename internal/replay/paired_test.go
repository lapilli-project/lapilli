package replay

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// A reduce over Prometheus and Loki points together (docs/design/loki.md):
// the stand-ins answer from the range's start every step, so the points
// each has are those of the grid Lapilli asks on, and each test says what
// Grafana's pairs of them are. Values and counts only.

// pairedSpec is a Grafana rule with a Loki range query A and a Prometheus
// one B, math M over them, a reduce D of it, and a condition C.
type pairedSpec struct {
	interval, lokiStep, promInterval string
	from, to, offset                 int // the window's seconds, and utcOffsetSec
	math, reducer                    string
	cond                             string // the condition's step, a math expression by default
	lokiExpr, promExpr               string
}

func (p pairedSpec) doc() string {
	def := func(s *string, v string) {
		if *s == "" {
			*s = v
		}
	}
	def(&p.interval, "10s")
	def(&p.lokiStep, "10s")
	def(&p.promInterval, "15s")
	def(&p.math, "$A * $B")
	def(&p.reducer, "count")
	def(&p.cond, `{type: math, expression: '$D + 1'}`)
	def(&p.lokiExpr, `sum(count_over_time({app="shop"}[30s]))`)
	def(&p.promExpr, `vector(1)`)
	if p.from == 0 {
		p.from = 65
	}
	return strings.NewReplacer("INTERVAL", p.interval, "LSTEP", p.lokiStep, "PINT", p.promInterval, "FROM", fmt.Sprint(p.from),
		"TO", fmt.Sprint(p.to), "OFFSET", fmt.Sprint(p.offset), "MATH", p.math, "REDUCER", p.reducer, "COND", p.cond,
		"LEXPR", p.lokiExpr, "PEXPR", p.promExpr).Replace(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: INTERVAL
    rules:
      - uid: px
        title: Paired
        condition: C
        noDataState: NoData
        data:
          - {refId: A, datasourceUid: loki, relativeTimeRange: {from: FROM, to: TO}, model: {datasource: {type: loki, uid: loki}, expr: 'LEXPR', queryType: range, step: LSTEP}}
          - {refId: B, datasourceUid: prom, relativeTimeRange: {from: FROM, to: TO}, model: {datasource: {type: prometheus, uid: prom}, expr: 'PEXPR', queryType: range, interval: PINT, utcOffsetSec: OFFSET, intervalMs: 1000, maxDataPoints: 43200}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: 'MATH'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: REDUCER}}
          - {refId: C, datasourceUid: __expr__, model: COND}
`)
}

// values is the condition's value at each evaluation of [from, to] every
// step, by its time.
func pairedValues(t *testing.T, h History, r rules.Rule, from, to time.Time, step time.Duration) map[time.Time]float64 {
	t.Helper()
	series, err := condition(context.Background(), h, r, from, to, step, true, false)
	if err != nil {
		t.Fatal(err)
	}
	out := map[time.Time]float64{}
	for _, s := range series {
		for _, x := range s.Samples {
			out[x.T] = x.V
		}
	}
	return out
}

// sharedTimes are the times, in seconds, both of a Loki grid of ls (the
// epoch's multiples, start rounded down and end up) and a Prometheus grid of
// ps less off (both rounded down) hold in their windows for the evaluation at
// T, a window of w ending to before it: the times Grafana's math pairs.
func sharedTimes(T time.Time, ls, ps, off, w, to int64) []int64 {
	fl := func(a, b int64) int64 { return floorDiv(a, b) * b }
	cl := func(a, b int64) int64 { return -floorDiv(-a, b) * b }
	end, start := T.Unix()-to, T.Unix()-to-w
	lo := max(fl(start, ls), fl(start+off, ps)-off)
	hi := min(cl(end, ls), fl(end+off, ps)-off)
	var out []int64
	for t := lo; t <= hi; t++ {
		if t%ls == 0 && (t+off)%ps == 0 {
			out = append(out, t)
		}
	}
	return out
}

func standIns(t *testing.T, v func(time.Time) (float64, bool)) (History, *points, *points) {
	t.Helper()
	p := &points{name: "prom", v: v}
	l := &points{name: "loki", v: v}
	return logsAt2(t, p, l), p, l
}

func always(time.Time) (float64, bool) { return 1, true }

// The count of the points both have at each evaluation, Loki at 10s and
// Prometheus at 15s: they meet every 30s. Over a window of 65s, evaluated on
// multiples of 10s: three shared times at an evaluation on a multiple of 30s
// or 10s past one (at 10s past, one is 70s before: both starts are rounded
// down), two at 20s past.
func TestPairedCount15And10(t *testing.T) {
	r := together(t, pairedSpec{}.doc())
	h, prm, lk := standIns(t, always)
	from := t0.Add(time.Hour)
	got := pairedValues(t, h, r, from, from.Add(3*time.Minute), 10*time.Second)
	for i := range 19 {
		at := from.Add(time.Duration(i) * 10 * time.Second)
		want := float64(len(sharedTimes(at, 10, 15, 0, 65, 0)))
		if pattern := []float64{3, 3, 2}[i%3]; want != pattern {
			t.Fatalf("at %s the grids give %v, not the design's %v", at.Format("15:04:05"), want, pattern)
		}
		if got[at] != want+1 {
			t.Errorf("at %s: count %v, want %v", at.Format("15:04:05"), got[at]-1, want)
		}
	}
	// Each source asked on its own grid, at its own step.
	for _, a := range prm.asked {
		if !strings.HasSuffix(a, " 15s") || strings.Contains(a, "count_over_time") {
			t.Errorf("Prometheus asked %q", a)
		}
	}
	for _, a := range lk.asked {
		if !strings.HasSuffix(a, " 10s") || !strings.HasPrefix(a, "sum(count_over_time(") {
			t.Errorf("Loki asked %q", a)
		}
	}
	if len(prm.asked) == 0 || len(lk.asked) == 0 {
		t.Fatalf("asked prom %d, loki %d", len(prm.asked), len(lk.asked))
	}
}

// Loki at 7s, Prometheus at 15s: they meet every 105s, so a minute's window
// holds one shared time or none.
func TestPairedCount15And7(t *testing.T) {
	r := together(t, pairedSpec{lokiStep: "7s", from: 60}.doc())
	h, _, _ := standIns(t, always)
	from := t0.Add(time.Hour)
	got := pairedValues(t, h, r, from, from.Add(10*time.Minute), 10*time.Second)
	seen := map[float64]int{}
	for i := range 61 {
		at := from.Add(time.Duration(i) * 10 * time.Second)
		want := float64(len(sharedTimes(at, 7, 15, 0, 60, 0)))
		seen[want]++
		if got[at] != want+1 {
			t.Errorf("at %s: count %v, want %v", at.Format("15:04:05"), got[at]-1, want)
		}
	}
	if seen[0] == 0 || seen[1] == 0 || len(seen) != 2 {
		t.Errorf("counts over the period: %v, want some of none and of one", seen)
	}
}

// An offset moves Prometheus's grid: both at 7s, Prometheus's two seconds
// before Loki's by utcOffsetSec 3600 (3600 is 2 past a multiple of 7), none
// shared.
func TestPairedOffset(t *testing.T) {
	h, _, _ := standIns(t, always)
	from := t0.Add(time.Hour)
	for _, c := range []struct {
		offset int
		some   bool
	}{{0, true}, {3600, false}} {
		r := together(t, pairedSpec{lokiStep: "7s", promInterval: "7s", offset: c.offset, from: 60}.doc())
		got := pairedValues(t, h, r, from, from.Add(2*time.Minute), 10*time.Second)
		any := false
		for i := range 13 {
			at := from.Add(time.Duration(i) * 10 * time.Second)
			want := float64(len(sharedTimes(at, 7, 7, int64(c.offset), 60, 0)))
			any = any || want > 0
			if got[at] != want+1 {
				t.Errorf("offset %d at %s: count %v, want %v", c.offset, at.Format("15:04:05"), got[at]-1, want)
			}
		}
		if any != c.some {
			t.Errorf("offset %d: shared times %v, want %v", c.offset, any, c.some)
		}
	}
}

// A Loki point after T-O is never paired (Prometheus's last is at or before
// it), and a point before T-F is, up to a step before it: the first and last
// shared time of a window of 60s ending 3s before the evaluation, each point
// carrying its own time.
func TestPairedWindowEnds(t *testing.T) {
	since := func(x time.Time) (float64, bool) { return x.Sub(t0).Seconds(), true }
	h, _, _ := standIns(t, since)
	from := t0.Add(time.Hour + 10*time.Second)
	for _, fn := range []string{"min", "max"} {
		// 2 * the time of a shared point, in seconds from t0.
		r := together(t, pairedSpec{from: 63, to: 3, math: "$A + $B", reducer: fn,
			cond: `{type: math, expression: '$D'}`}.doc())
		got := pairedValues(t, h, r, from, from.Add(5*time.Minute), 10*time.Second)
		for i := range 31 {
			at := from.Add(time.Duration(i) * 10 * time.Second)
			shared := sharedTimes(at, 10, 15, 0, 60, 3)
			want := shared[0]
			if fn == "max" {
				want = shared[len(shared)-1]
			}
			want = 2 * (want - t0.Unix())
			if want != 0 && got[at] != float64(want) {
				t.Errorf("%s at %s: %v, want %d", fn, at.Format("15:04:05"), got[at], want)
			}
			if fn == "max" && shared[len(shared)-1] > at.Unix()-3 {
				t.Errorf("a shared time %d is after T-O at %s", shared[len(shared)-1], at.Format("15:04:05"))
			}
			if fn == "min" && shared[0] < at.Unix()-63 {
				// A point before T-F: in, as Grafana's range holds it.
				return
			}
		}
	}
	t.Error("no evaluation had a shared point before T-F")
}

func firesTo(t *testing.T, h History, spec pairedSpec) string {
	t.Helper()
	r := together(t, spec.doc())
	ran, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0.Add(time.Hour), t0.Add(time.Hour+4*time.Minute), 10*time.Second, 1)
	if ran[0].Unsupported != "" {
		t.Fatal(ran[0].Unsupported)
	}
	return spans(fs)
}

// With no time shared the pair's series has no point: count and sum are 0,
// which a threshold above 0 doesn't pass, and mean is NaN, which no
// threshold passes, but math on it is NaN, which is Alerting.
func TestPairedNoneShared(t *testing.T) {
	h, _, _ := standIns(t, always)
	none := pairedSpec{lokiStep: "7s", promInterval: "7s", offset: 3600, from: 60}
	thresh := `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}`
	math := `{type: math, expression: '$D > 1000'}`
	for _, c := range []struct {
		reducer, cond string
		fires         bool
	}{
		{"count", thresh, false}, {"sum", thresh, false},
		{"mean", thresh, false}, {"mean", math, true},
		{"max", math, true}, {"last", math, true},
	} {
		spec := none
		spec.math, spec.reducer, spec.cond = "$A / $B", c.reducer, c.cond
		got := firesTo(t, h, spec)
		if fired := strings.Contains(got, "[]"); fired != c.fires {
			t.Errorf("%s through %s: firings %q, want fired %v", c.reducer, c.cond[:12], got, c.fires)
		}
	}
	// And NaN in a point, as Grafana's math has it: NaN > 1000 is NaN.
	nan := func(x time.Time) (float64, bool) {
		if x.Unix()/30%2 == 0 {
			return 1, true
		}
		return 0, true
	}
	hn, _, _ := standIns(t, nan)
	spec := pairedSpec{math: "$A / $B", reducer: "max", cond: math}
	if got := firesTo(t, hn, spec); !strings.Contains(got, "[]") {
		t.Errorf("a NaN point (0/0) through max and a comparison: %q, want Alerting", got)
	}
}

// A source with no point in its window is NoData for it, as Grafana has it,
// once it has been seen to return something.
func TestPairedNoData(t *testing.T) {
	// Prometheus's points are missing from minute 3:00 to 3:59, and again
	// from 5:00 to 5:59, as for a series that had no sample.
	gap := func(x time.Time) (float64, bool) {
		m := int(x.Sub(t0.Add(time.Hour)) / time.Minute)
		return 1, m != 3 && m != 5
	}
	prm := &points{name: "prom", v: gap}
	lk := &points{name: "loki", v: always}
	r := together(t, pairedSpec{interval: "10s", from: 20, promInterval: "10s", reducer: "count",
		cond: `{type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}`}.doc())
	ran, fs := Run(context.Background(), logsAt2(t, prm, lk), one([]rules.Rule{r}), t0.Add(time.Hour), t0.Add(time.Hour+8*time.Minute), 10*time.Second, 1)
	if ran[0].Unsupported != "" {
		t.Fatal(ran[0].Unsupported)
	}
	var nodata int
	for _, f := range fs {
		if f.Labels["ref_id"] == "B" && f.Labels["datasource_uid"] == "prom" && f.Labels["grafana_alertstate"] == "nodata" {
			nodata++
		}
		if f.Labels["ref_id"] == "A" {
			t.Errorf("Loki returned points throughout, and is NoData for %v", f)
		}
	}
	// The window of 20s with nothing in it from 3:10 on, and again from 5:10:
	// two stretches.
	if nodata != 2 {
		t.Errorf("%d NoData firings of B, want 2: %v", nodata, spans(fs))
	}
}

// Two ranges apart by a batch's end are read alike to one range: the count at
// each evaluation of a period of over a batch is the same, whatever batch it
// is in; and the requests a replay asks equal Plan's, each range planned
// before it is asked.
func TestPairedAcrossBatch(t *testing.T) {
	spec := pairedSpec{lokiStep: "1s", promInterval: "2s", from: 7, interval: "10s", math: "$A * $B"}
	r := together(t, spec.doc())
	// 1440 evaluations are a chunk, and 1,000 a batch at 10s evaluations of
	// points a second: two batches.
	srcs := pairedSourcesOf(r)
	step := 10 * time.Second
	from := t0.Add(2 * time.Hour)
	to := from.Add(1439 * step)
	bs := pairedBatches(srcs, [2]time.Time{from, to}, step, func(time.Time) bool { return true })
	if len(bs) != 2 || !bs[0].last.Equal(from.Add(999*step)) || !bs[1].first.Equal(from.Add(1000*step)) {
		t.Fatalf("batches %+v, want 1000 evaluations and 440", bs)
	}
	h, prm, lk := standIns(t, always)
	got := pairedValues(t, h, r, from, to, step)
	for i := range 1440 {
		at := from.Add(time.Duration(i) * step)
		if want := float64(len(sharedTimes(at, 1, 2, 0, 7, 0))); got[at] != want+1 {
			t.Fatalf("at +%d: count %v, want %v (a batch ends at +999)", i, got[at]-1, want)
		}
	}
	if len(prm.asked) != 2 || len(lk.asked) != 2 {
		t.Errorf("asked Prometheus %q, Loki %q: a range each batch", prm.asked, lk.asked)
	}
}

// pieced counts the requests it is sent, a range as many as the pieces its
// client makes of it, and the most points a series of one holds.
type pieced struct {
	mu    *sync.Mutex
	n     *int
	most  *int
	loki  bool
	label string
}

func (p pieced) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	p.mu.Lock()
	*p.n += len(prom.Pieces(start, end, step, p.loki))
	*p.most = max(*p.most, int(end.Sub(start)/step)+1)
	p.mu.Unlock()
	s := prom.Series{Labels: map[string]string{"from": p.label}}
	for t := start; !t.After(end); t = t.Add(step) {
		s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
	}
	return []prom.Series{s}, nil
}

// The design's example: evaluated every 10s over a ten-minute window, both
// at 1s, a day is 72 requests to Prometheus and 18 to Loki, and the points
// held a series are a batch's and a window's, as Plan counts.
func TestPairedRequestsAreThePlan(t *testing.T) {
	spec := pairedSpec{lokiStep: "1s", promInterval: "1s", from: 600, interval: "10s", math: "$A * $B", reducer: "mean"}
	r := together(t, spec.doc())
	mu := &sync.Mutex{}
	var nProm, nLoki, mostProm, mostLoki int
	h := logsAt2(t, pieced{mu: mu, n: &nProm, most: &mostProm, label: "prom"}, pieced{mu: mu, n: &nLoki, most: &mostLoki, loki: true, label: "loki"})
	day := t0.Add(48 * time.Hour)
	step := 10 * time.Second
	plan := Plan(h, one([]rules.Rule{r}), day, day.Add(24*time.Hour-step), step)
	ran, _ := Run(context.Background(), h, one([]rules.Rule{r}), day, day.Add(24*time.Hour-step), step, 1)
	if ran[0].Unsupported != "" {
		t.Fatal(ran[0].Unsupported)
	}
	// The day's six chunks of two batches, 8 requests of 1,440 points for
	// the first and 4 for the second, 72 in all; one more for the stretch
	// before the day the alerts are worked out from (a chunk of its own,
	// off the grid of the day). prom.Pieces cuts a Loki's range at 10,000
	// points at a step of a second: 2 requests for a batch with its window,
	// 1 for the second batch's, and 19 in all.
	if nProm != 73 || nLoki != 19 {
		t.Errorf("asked %d requests of Prometheus and %d of Loki, want 73 and 19", nProm, nLoki)
	}
	if plan.Requests != nProm+nLoki || plan.By[""] != nProm || plan.By["grafana/loki"] != nLoki {
		t.Errorf("Plan counts %+v, Run sent %d and %d", plan, nProm, nLoki)
	}
	// A batch's 10,000 points and a window's 600, a series.
	if bound := reducePoints + 600 + 2; mostProm > bound || mostLoki > bound || mostProm < reducePoints {
		t.Errorf("the most points a range holds: %d and %d, within %d", mostProm, mostLoki, bound)
	}
}

// many answers each range with n series of a point at every step, the
// same labels from one history to the other, so they pair one to one.
type many int

func (m many) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	var out []prom.Series
	for i := range int(m) {
		s := prom.Series{Labels: map[string]string{"i": fmt.Sprint(i)}}
		for t := start; !t.After(end); t = t.Add(step) {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
		out = append(out, s)
	}
	return out, nil
}

// MaxSamples is the least a --max-samples can make the bound: 100,000 items.
func (many) MaxSamples() int { return 1000 }

// A range's points are held to Lapilli's bound on one evaluation's math: a
// window of 10,000 points a side, each pair of series costing three times
// that, goes past the 100,000 of the least bound at four pairs, not at two.
func TestPairedBound(t *testing.T) {
	at := t0.Add(24 * time.Hour)
	for _, c := range []struct {
		series int
		tooBig bool
	}{{2, false}, {4, true}} {
		r := together(t, pairedSpec{lokiStep: "1s", promInterval: "1s", from: 10_000, math: "$A * $B"}.doc())
		h := logsAt2(t, many(c.series), many(c.series))
		_, err := condition(context.Background(), h, r, at, at, 10*time.Second, true, false)
		if got := errors.Is(err, sse.ErrTooMany); got != c.tooBig || err != nil && !got {
			t.Errorf("%d series a side: %v, past the bound %v, want %v", c.series, err, got, c.tooBig)
		}
	}
}

// A grid is the multiples of its step, less its offset; a half second's step
// puts a point a half second off.
func TestPairedGrid(t *testing.T) {
	s := pairedSource{PairedSource: rules.PairedSource{Step: 1500 * time.Millisecond, Offset: 2 * time.Second}}
	at := time.Unix(1_000_000_000, 700_000_000)
	// (1e9 + 0.7 + 2) / 1.5 = 666666668.47: 666666668 * 1.5 = 1000000002, less 2.
	if d := s.down(at); !d.Equal(time.Unix(1_000_000_000, 0)) {
		t.Errorf("down %v", d)
	}
	if u := s.up(at); !u.Equal(time.Unix(1_000_000_001, 500_000_000)) {
		t.Errorf("up %v", u)
	}
	l := pairedSource{PairedSource: rules.PairedSource{Step: 7 * time.Second, Loki: true, Window: 60 * time.Second}}
	lo, hi := l.window(time.Unix(1_000_000_000, 0))
	if lo.Unix()%7 != 0 || hi.Unix()%7 != 0 || lo.Unix() > 1_000_000_000-60 || hi.Unix() < 1_000_000_000 || 1_000_000_000-60-lo.Unix() >= 7 || hi.Unix()-1_000_000_000 >= 7 {
		t.Errorf("window %v %v", lo, hi)
	}
}

// A Loki point after T-O is in the window (its range's end is rounded up to
// its grid) and Prometheus's last is at or before T-O, so it is held and
// never paired; a point before T-F is held too, up to a step before it.
func TestPairedLokiPointAfterEnd(t *testing.T) {
	r := together(t, pairedSpec{from: 63, to: 3}.doc())
	prm := &points{name: "prom", v: always}
	lk := &points{name: "loki", v: always}
	ctx := context.Background()
	at := t0.Add(time.Hour + 10*time.Second)
	hold := newPairedHolder(r, func(ref string) History {
		if ref == "A" {
			return lk
		}
		return prm
	})
	step := 10 * time.Second
	hold.chunk([2]time.Time{at, at}, step, func(time.Time) bool { return true })
	if err := hold.ensure(ctx, at); err != nil {
		t.Fatal(err)
	}
	ends := func(set sse.Set) (first, last int64) {
		if len(set) != 1 {
			t.Fatalf("%d series", len(set))
		}
		p := set[0].Pts
		return p.T[0] / 1000, p.T[len(p.T)-1] / 1000
	}
	lf, ll := ends(hold.cut("A", at))
	pf, pl := ends(hold.cut("B", at))
	T := at.Unix()
	// Loki: 10s grid from the one at or before T-63 to the one at or after T-3.
	if ll != T || ll <= T-3 || lf > T-63 || T-63-lf >= 10 {
		t.Errorf("Loki holds %d to %d for the evaluation at %d", lf, ll, T)
	}
	// Prometheus: 15s grid, both ends rounded down.
	if pl > T-3 || T-3-pl >= 15 || pf > T-63 || T-63-pf >= 15 {
		t.Errorf("Prometheus holds %d to %d for the evaluation at %d", pf, pl, T)
	}
	if shared := sharedTimes(at, 10, 15, 0, 60, 3); shared[len(shared)-1] > pl {
		t.Errorf("shared times %v go past Prometheus's last, %d", shared, pl)
	}
}

// A threshold over the pair's series is 1 or 0 at each shared point, and the
// reduce sums those: the shared points whose pair is over the number.
func TestPairedThresholdOverSeries(t *testing.T) {
	doc := pairedSpec{math: "$A + $B", reducer: "sum", cond: `{type: math, expression: '$D + 1'}`}.doc()
	doc = strings.Replace(doc, "expression: M, reducer: sum}}", "expression: T, reducer: sum}}\n          - {refId: T, datasourceUid: __expr__, model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [7230]}}]}}", 1)
	r := together(t, doc)
	if len(pairedSourcesOf(r)) != 2 {
		t.Fatalf("not paired: %+v", r.Graph.Steps["D"].Reduce)
	}
	since := func(x time.Time) (float64, bool) { return x.Sub(t0).Seconds(), true }
	h, _, _ := standIns(t, since)
	from := t0.Add(time.Hour)
	got := pairedValues(t, h, r, from, from.Add(2*time.Minute), 10*time.Second)
	some := false
	for i := range 13 {
		at := from.Add(time.Duration(i) * 10 * time.Second)
		want := 0.0
		for _, s := range sharedTimes(at, 10, 15, 0, 65, 0) {
			if 2*(s-t0.Unix()) > 7230 {
				want++
			}
		}
		some = some || want > 0
		if got[at] != want+1 {
			t.Errorf("at %s: sum %v, want %v", at.Format("15:04:05"), got[at]-1, want)
		}
	}
	if !some {
		t.Error("no pair was over the number")
	}
}
