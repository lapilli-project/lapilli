package replay

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// waves is a history of x for three jobs, a value each 30 seconds that
// holds for a few minutes and is sometimes NaN or infinite, that answers
// "x OP N", "N OP x", and those with "and y" or "unless z" after, as a
// Prometheus does: the jobs api, db and worker, db not in "and y", worker
// not in "unless z".
type waves struct{ seed int }

func (h waves) value(job string, t time.Time) float64 {
	a := fnv.New64a()
	fmt.Fprintf(a, "%d/%s/%d", h.seed, job, t.Unix()/30)
	u := a.Sum64()
	switch u % 41 {
	case 0:
		return math.NaN()
	case 1:
		return math.Inf(1)
	case 2:
		return math.Inf(-1)
	}
	b := fnv.New64a()
	fmt.Fprintf(b, "%d/%s/%d", h.seed, job, t.Unix()/420)
	base := float64(b.Sum64()%60) / 100
	return math.Round((0.5+base+float64(u%7)/100)*100) / 100
}

func compares(op string, v, n float64) bool {
	switch op {
	case ">":
		return v > n
	case ">=":
		return v >= n
	case "<":
		return v < n
	}
	return v <= n
}

var flipped = map[string]string{">": "<", ">=": "<=", "<": ">", "<=": ">="}

func (h waves) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	e := strings.TrimSpace(expr)
	suffix := ""
	for _, s := range []string{" and y", " unless z"} {
		if strings.HasSuffix(e, s) {
			suffix = s
			e = strings.TrimSuffix(e, s)
		}
	}
	f := strings.Fields(e)
	if len(f) != 3 {
		return nil, fmt.Errorf("unknown expression %q", expr)
	}
	var op string
	var n float64
	var err error
	switch {
	case f[0] == "x":
		op = f[1]
		n, err = strconv.ParseFloat(f[2], 64)
	case f[2] == "x":
		op = flipped[f[1]]
		n, err = strconv.ParseFloat(f[0], 64)
	default:
		return nil, fmt.Errorf("unknown expression %q", expr)
	}
	if err != nil || op == "" {
		return nil, fmt.Errorf("unknown expression %q", expr)
	}
	var out []prom.Series
	for _, job := range []string{"api", "db", "worker"} {
		if suffix == " and y" && job == "db" || suffix == " unless z" && job == "worker" {
			continue
		}
		s := prom.Series{Labels: map[string]string{"__name__": "x", "job": job}}
		for t := start; !t.After(end); t = t.Add(step) {
			if v := h.value(job, t); compares(op, v, n) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// Whatever the rule's "for", keep_firing_for, group interval and place in
// it, and query offset, and whatever the step falls on, each pair of a
// sweep fires what a replay of the rule with that number and "for" does:
// its history asked from where that replay's is, on its steps, and no
// further back.
func TestSweepIsWhatRunGivesWhateverTheLookBack(t *testing.T) {
	step := time.Minute
	from, to := t0, t0.Add(3*time.Hour)
	exprs := []string{"x > 0.8", "x <= 0.8", "0.8 < x", "x > 0.8 and y", "x >= 0.8 unless z"}
	type group struct{ every, phase time.Duration }
	var seen, differ int
	for _, seed := range []int{1} {
		h := waves{seed}
		for _, ex := range exprs {
			for _, own := range []time.Duration{0, 30 * time.Second, 3 * time.Minute, 90 * time.Second, 2 * time.Hour} {
				for _, keep := range []time.Duration{0, 4 * time.Minute, 90 * time.Second} {
					for _, g := range []group{{0, 0}, {5 * time.Minute, 0}, {5 * time.Minute, 150 * time.Second}, {2 * time.Minute, 30 * time.Second}} {
						for _, offset := range []time.Duration{0, 30 * time.Second} {
							base := rules.Rule{Name: "Busy", Expr: ex, For: own, KeepFiringFor: keep, Interval: g.every, Phase: g.phase, QueryOffset: offset}
							bs := base.Bounds()
							if len(bs) != 1 {
								t.Fatalf("%s: bounds %+v", ex, bs)
							}
							b := bs[0]
							numbers := b.Sweep()
							every := Every(base, step)
							fors := []time.Duration{own}
							for _, d := range []time.Duration{0, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour} {
								if d%every == 0 && !slices.Contains(fors, d) {
									fors = append(fors, d)
								}
							}
							slices.Sort(fors)
							got, err := swept(context.Background(), h, base, &b, numbers, fors, from, to, step)
							if err != nil {
								t.Fatal(err)
							}
							if len(got) != len(numbers)*len(fors) {
								t.Fatalf("%d pairs, want %d", len(got), len(numbers)*len(fors))
							}
							for _, n := range numbers {
								for _, d := range fors {
									r := base.WithBound(b, n)
									r.For = d
									ran, want := Run(context.Background(), h, one([]rules.Rule{r}), from, to, step, 1)
									if ran[0].Unsupported != "" {
										t.Fatalf("unsupported: %s", ran[0].Unsupported)
									}
									seen += len(want)
									if g, w := signature(got[SweepKey{n, d}]), signature(want); !slices.Equal(g, w) {
										if differ++; differ <= 5 {
											t.Errorf("seed %d %q %+v, number %v, for %s: %d firings, want %d\n got %v\nwant %v", seed, ex, base, n, d, len(g), len(w), head(g), head(w))
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if differ > 0 {
		t.Errorf("%d pairs differ", differ)
	}
	if seen == 0 {
		t.Error("nothing fired, the test sees nothing")
	}
}

func head(s []string) []string {
	return s[:min(len(s), 3)]
}

// asks is a history that notes where each question to it starts.
type asks struct {
	waves
	mu     sync.Mutex
	starts []time.Time
}

func (h *asks) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.mu.Lock()
	h.starts = append(h.starts, start)
	h.mu.Unlock()
	return h.waves.QueryRange(ctx, expr, start, end, step)
}

// The history is asked once for "for"s whose look-backs are whole steps, from
// the furthest back, and once more for each other grid: a "for" of 30s at a
// 1m step has its evaluations half a step off those of the others.
func TestSweepAsksOncePerGrid(t *testing.T) {
	step := time.Minute
	// Inside a day: the history's questions are split at days' ends.
	from, to := t0.Add(2*time.Hour), t0.Add(2*time.Hour+30*time.Minute)
	for _, c := range []struct {
		own, keep time.Duration
		fors      []time.Duration
		want      []time.Duration // how far before from each question starts
	}{
		{3 * time.Minute, 0, []time.Duration{0, 3 * time.Minute, 10 * time.Minute}, []time.Duration{10 * time.Minute}},
		{30 * time.Second, 0, []time.Duration{0, 30 * time.Second, 10 * time.Minute}, []time.Duration{10 * time.Minute, 30 * time.Second}},
		{3 * time.Minute, 90 * time.Second, []time.Duration{0, 3 * time.Minute, 10 * time.Minute}, []time.Duration{10*time.Minute + 90*time.Second}},
	} {
		r := rules.Rule{Name: "Busy", Expr: "x > 0.8", For: c.own, KeepFiringFor: c.keep}
		b := r.Bounds()[0]
		h := &asks{}
		if err := Sweep(context.Background(), h, r, &b, []float64{0.9, 0.7, 0.8}, c.fors, from, to, step, func(SweepKey, []firing.Firing) {}); err != nil {
			t.Fatal(err)
		}
		var got []time.Duration
		for _, s := range h.starts {
			got = append(got, from.Sub(s))
		}
		slices.Sort(got)
		slices.Reverse(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("for %s keep_firing_for %s: asked from %v before, want %v", c.own, c.keep, got, c.want)
		}
	}
}

// Each pair is handed over as it is fired: the firings of the pair before
// are gone by then (nothing but the series is kept besides the pair at
// hand), so the memory a sweep holds is one pair's firings, not 81 pairs'.
func TestSweepHoldsOnePairsFiringsAtOnce(t *testing.T) {
	r := rules.Rule{Name: "Busy", Expr: "x > 0.8", For: 3 * time.Minute}
	b := r.Bounds()[0]
	fors := []time.Duration{0, time.Minute, 3 * time.Minute, 10 * time.Minute}
	var earlier []weak.Pointer[firing.Firing]
	pairs, alive := 0, 0
	err := Sweep(context.Background(), waves{1}, r, &b, b.Sweep(), fors, t0, t0.Add(6*time.Hour), time.Minute, func(_ SweepKey, fs []firing.Firing) {
		pairs++
		runtime.GC()
		for _, w := range earlier {
			if w.Value() != nil {
				alive++
			}
		}
		if len(fs) > 0 {
			earlier = append(earlier, weak.Make(&fs[0]))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if pairs != len(b.Sweep())*len(fors) || len(earlier) < pairs/2 {
		t.Fatalf("%d pairs, %d of them with firings: the test sees too little", pairs, len(earlier))
	}
	if alive > 0 {
		t.Errorf("%d times, the firings of a pair before were still held when the next was handed over", alive)
	}
}
