package replay

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// above is a history of one metric, x, per job, that answers "x > N" with
// the values above N at each step from start, as a Prometheus does, for any
// N. A job's value is a wave that goes up and down, its own by its phase.
type above map[string]int

func (h above) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	num, ok := strings.CutPrefix(expr, "x > ")
	n, err := strconv.ParseFloat(num, 64)
	if !ok || err != nil {
		return nil, fmt.Errorf("unknown expression %q", expr)
	}
	var out []prom.Series
	for _, job := range slices.Sorted(maps.Keys(h)) {
		s := prom.Series{Labels: map[string]string{"job": job}}
		for t := start; !t.After(end); t = t.Add(step) {
			m := t.Sub(t0).Minutes()
			v := math.Round((0.5+0.45*math.Sin((m+float64(h[job]))/9))*100) / 100
			if v > n {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// swept is what Sweep hands to yield, by pair.
func swept(ctx context.Context, h History, r rules.Rule, b *rules.Bound, numbers []float64, fors []time.Duration, from, to time.Time, step time.Duration) (map[SweepKey][]firing.Firing, error) {
	out := map[SweepKey][]firing.Firing{}
	err := Sweep(ctx, h, r, b, numbers, fors, from, to, step, func(k SweepKey, fs []firing.Firing) { out[k] = fs })
	return out, err
}

func signature(fs []firing.Firing) []string {
	var out []string
	for _, f := range fs {
		out = append(out, fmt.Sprintf("%s %v %s %s %s", f.Rule, f.Labels, f.Start.UTC().Format(time.RFC3339), f.End.UTC().Format(time.RFC3339), f.Held.UTC().Format(time.RFC3339)))
	}
	slices.Sort(out)
	return out
}

// A pair of a sweep fires what a replay of the rule with that number and
// "for" does, the rule's own pair included, with the group's evaluations
// placed or not and the rule held on since before the period.
func TestSweepIsWhatRunGives(t *testing.T) {
	h := above{"api": 0, "worker": 40}
	own := 0.8
	for _, base := range []rules.Rule{
		{Name: "Busy", Expr: "x > 0.8", For: 3 * time.Minute},
		{Name: "Busy", Expr: "x > 0.8", For: 3 * time.Minute, Interval: 5 * time.Minute, Phase: 150 * time.Second},
		{Name: "Busy", Expr: "x > 0.8", For: 3 * time.Minute, Interval: 5 * time.Minute},
		{Name: "Busy", Expr: "x > 0.8", For: 3 * time.Minute, KeepFiringFor: 4 * time.Minute, Labels: map[string]string{"severity": "page"}},
	} {
		bs := base.Bounds()
		if len(bs) != 1 {
			t.Fatalf("bounds %+v", bs)
		}
		b := bs[0]
		numbers := []float64{0.6, 0.7, own, 0.9, 0.95}
		fors := []time.Duration{0, 2 * time.Minute, base.For, 10 * time.Minute}
		from, to := t0, t0.Add(100*time.Minute)
		got, err := swept(context.Background(), h, base, &b, numbers, fors, from, to, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(numbers)*len(fors) {
			t.Fatalf("%d pairs, want %d", len(got), len(numbers)*len(fors))
		}
		some := 0
		for _, n := range numbers {
			for _, d := range fors {
				r := base.WithBound(b, n)
				r.For = d
				_, want := Run(context.Background(), h, one([]rules.Rule{r}), from, to, time.Minute, 1)
				if g, w := signature(got[SweepKey{n, d}]), signature(want); !slices.Equal(g, w) {
					t.Errorf("%+v, number %v, for %s:\n got %v\nwant %v", base.Interval, n, d, g, w)
				}
				some += len(want)
			}
		}
		if some == 0 {
			t.Errorf("%+v: nothing fired, the test sees nothing", base.Interval)
		}
		// The rule as it is: its own number and "for".
		_, run := Run(context.Background(), h, one([]rules.Rule{base}), from, to, time.Minute, 1)
		if g, w := signature(got[SweepKey{own, base.For}]), signature(run); !slices.Equal(g, w) {
			t.Errorf("the rule as it is:\n got %v\nwant %v", g, w)
		}
	}
}

// Without a bound, the rule is asked as it is and only its "for"s differ.
func TestSweepWithoutABound(t *testing.T) {
	h := above{"api": 0}
	r := rules.Rule{Name: "Busy", Expr: "x > 0.8", For: 3 * time.Minute}
	fors := []time.Duration{0, 3 * time.Minute, 8 * time.Minute}
	from, to := t0, t0.Add(100*time.Minute)
	got, err := swept(context.Background(), h, r, nil, nil, fors, from, to, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range fors {
		rd := r
		rd.For = d
		_, want := Run(context.Background(), h, one([]rules.Rule{rd}), from, to, time.Minute, 1)
		if g, w := signature(got[SweepKey{0, d}]), signature(want); !slices.Equal(g, w) || len(w) == 0 {
			t.Errorf("for %s:\n got %v\nwant %v", d, g, w)
		}
	}
}

// A looser number fires at least as much as a stricter one, and the
// history is asked once, for the loosest.
func TestSweepAsksOnce(t *testing.T) {
	h := &askLog{above: above{"api": 0}}
	r := rules.Rule{Name: "Busy", Expr: "x > 0.8"}
	b := r.Bounds()[0]
	numbers := []float64{0.9, 0.7, 0.8}
	if _, err := swept(context.Background(), h, r, &b, numbers, []time.Duration{0, time.Minute}, t0, t0.Add(30*time.Minute), time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(h.asked) == 0 || slices.ContainsFunc(h.asked, func(e string) bool { return e != "x > 0.7" }) {
		t.Errorf("asked %v, want only the loosest number's", h.asked)
	}
}

type askLog struct {
	above
	asked []string
}

func (h *askLog) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.asked = append(h.asked, expr)
	return h.above.QueryRange(ctx, expr, start, end, step)
}

func TestSweepRefusesGrafana(t *testing.T) {
	r := rules.Rule{Name: "G", Graph: &rules.Graph{}}
	if _, err := swept(context.Background(), above{}, r, nil, nil, []time.Duration{0}, t0, t0.Add(time.Hour), time.Minute); err == nil {
		t.Error("a Grafana rule was swept")
	}
}
