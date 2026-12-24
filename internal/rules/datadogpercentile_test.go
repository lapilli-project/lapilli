package rules

import (
	"math"
	"slices"
	"testing"
	"time"
)

// A percentile's metric has its groups' own points alone, and percentile()
// counts the window's values.
func TestMonitorPercentile(t *testing.T) {
	q, err := parseMonitorQuery("avg(last_5m):p99.9:a.b{env:prod} by {host}.rollup(max, 60) / p50:a.b{*} > 2")
	if err != nil || q.Ranked() || !q.Unfilled() || len(q.Of) != 2 {
		t.Fatalf("%+v, %v", q, err)
	}
	if q, err = parseMonitorQuery("avg(last_5m):p95:a.b{*} > 2"); err != nil || q.Inner(Finest) != "rollup(p95:a.b{*}.fill(null).rollup(avg, 10), 'avg', 10)" {
		t.Errorf("%s, %v", q.Inner(Finest), err)
	}
	q, err = parseMonitorQuery("percentile(last_4h):p99.9:a.b{env:prod} by {host}.rollup(avg, 300) >= 623")
	if err != nil || !q.Ranked() || q.Percent() != 99.9 || !q.Reaches() || q.Window != 4*time.Hour {
		t.Fatalf("%+v, %v", q, err)
	}
	got := q.Ranks([]float64{0, 623}, time.Minute)
	want := Ranks{
		All:   "count(v: v<=1000000000000000000000000000000):a.b{env:prod} by {host}.as_count().rollup(sum, 60)",
		Most:  "max:a.b{env:prod} by {host}.rollup(max, 60)",
		Least: "min:a.b{env:prod} by {host}.rollup(min, 60)",
		Under: []string{
			"count(v: v<=-0.000000000999990000):a.b{env:prod} by {host}.as_count().rollup(sum, 60)",
			"count(v: v<=622.794970):a.b{env:prod} by {host}.as_count().rollup(sum, 60)",
		},
	}
	if got.All != want.All || got.Most != want.Most || got.Least != want.Least || !slices.Equal(got.Under, want.Under) {
		t.Errorf("%+v\nwant %+v", got, want)
	}
}

// The numbers an account answered percentiles with are bins', and the last bin
// that isn't past a threshold is the one before the first that is.
func TestLastBin(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-6*math.Abs(b) }
	for _, v := range []float64{622.7887431733825, 632.5198172854667, 672.9885377544991, 1578.860333, 13.95282, -622.7887431733825} {
		up, down := v*binWidth, v/binWidth
		if v < 0 {
			up, down = down, up
		}
		for _, c := range []struct {
			t     float64
			under bool
			want  float64
		}{{v, false, v}, {v, true, down}, {v + 0.01, false, v}, {v + 0.01, true, v}, {v - 0.01, false, down}, {v - 0.01, true, down}, {up, false, up}} {
			if got := lastBin(c.t, c.under); !near(got, c.want) {
				t.Errorf("of %v, under %v: %v, want %v", c.t, c.under, got, c.want)
			}
		}
	}
	for _, c := range []struct {
		t     float64
		under bool
		want  float64
	}{{0, false, 0}, {0, true, -binLeast}, {1e-12, true, 0}, {-1e-12, false, -binLeast}} {
		if got := lastBin(c.t, c.under); got != c.want {
			t.Errorf("of %v, under %v: %v, want %v", c.t, c.under, got, c.want)
		}
	}
}

func TestDecimal(t *testing.T) {
	for v, want := range map[float64]string{0: "0", 1.5e12: "1500015000000", 250: "250.002500", 0.0002: "0.000200002000", -250: "-249.997500"} {
		if got := decimal(v); got != want {
			t.Errorf("%v is %s, want %s", v, got, want)
		}
	}
}
