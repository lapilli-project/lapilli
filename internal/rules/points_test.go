package rules

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// alignedSteps is how many steps the range Grafana asks Prometheus for spans
// at an evaluation at t, over a window: AlignTimeRange
// (grafana-prometheus-datasource v13.3.2, pkg/promlib/models/query.go
// :510-514) on the range's start and end, in integers. Grafana works it in
// float64, which is as exact as this where the step is a multiple of 256ns
// (its products are then representable at today's nanoseconds); the steps
// below are.
func alignedSteps(t time.Time, window, step time.Duration, offsetSec int64) int64 {
	align := func(t time.Time) int64 {
		n, s, o := t.UnixNano(), step.Nanoseconds(), offsetSec*1e9
		x := n + o
		q := x / s
		if x%s != 0 && x < 0 {
			q--
		}
		return q*s - o
	}
	return (align(t) - align(t.Add(-window))) / step.Nanoseconds()
}

// promRefuses is what Prometheus does with a range of that many steps:
// web/api/v1/api.go:1102 and :1229 (v3.16.0), `end.Sub(start)/step > 11000`.
func promRefuses(steps int64) bool { return steps > 11000 }

// A range Grafana asks Prometheus for spans floor(W/R) or ceil(W/R) steps,
// at whatever offset: so the query fails at some evaluations where the
// window is past 11000·R, and at every one from 11001·R; the window of
// exactly 11000·R never.
func TestPromStepsAlignedRange(t *testing.T) {
	steps := []time.Duration{time.Second, 1964 * time.Millisecond, 2500 * time.Millisecond, 11 * time.Second, 500 * time.Millisecond}
	ms := time.Millisecond
	// A time of day well past the epoch, so that nothing is negative, and
	// the evaluations a millisecond apart over a step and a bit.
	base := time.Unix(1_764_000_000, 0)
	for _, r := range steps {
		for _, w := range []time.Duration{
			11000 * r, 11000*r + ms, 11000*r + r/2, 11000*r + r - ms, 11001 * r, 11001*r + ms, 11001*r + r/2, 11002 * r, 20000 * r,
		} {
			least, most := promSteps(w, r)
			wantLeast, wantMost := int64(w/r), int64(w/r)
			if w%r != 0 {
				wantMost++
			}
			if least != wantLeast || most != wantMost {
				t.Errorf("window %v at %v: promSteps %d, %d, want %d, %d", w, r, least, most, wantLeast, wantMost)
			}
			var seen = map[int64]bool{}
			var offsets = map[int64]map[int64]bool{}
			for _, off := range []int64{0, 3600, -18000, 19800, 12345} {
				offsets[off] = map[int64]bool{}
				for i := range int64(r/ms) + 1 {
					n := alignedSteps(base.Add(time.Duration(i)*ms), w, r, off)
					seen[n] = true
					offsets[off][n] = true
				}
			}
			for n := range seen {
				if n != least && n != most {
					t.Errorf("window %v at %v: a range of %d steps, want %d or %d", w, r, n, least, most)
				}
			}
			// With and without utcOffsetSec the same counts come out.
			for off, got := range offsets {
				if fmt.Sprint(got) != fmt.Sprint(offsets[0]) {
					t.Errorf("window %v at %v: offset %ds has ranges of %v steps, none has %v", w, r, off, got, offsets[0])
				}
			}
			fails, passes := false, false
			for n := range seen {
				if promRefuses(n) {
					fails = true
				} else {
					passes = true
				}
			}
			if sometimes := most > promMaxPoints; sometimes != fails {
				t.Errorf("window %v at %v: Prometheus refuses some range: %v, promSteps says %v", w, r, fails, sometimes)
			}
			if always := least > promMaxPoints; always == passes {
				t.Errorf("window %v at %v: Prometheus accepts some range: %v, promSteps says it refuses all: %v", w, r, passes, always)
			}
		}
	}
}

// A Grafana rule whose Prometheus range query is past 11,000 steps at some
// evaluations is listed as one that isn't replayed, and says so; one of
// exactly 11,000 steps is replayed, for a step of a second and one that
// isn't a whole second, with and without utcOffsetSec.
func TestPrometheusPointsAtSomeEvaluations(t *testing.T) {
	for _, c := range []struct {
		interval string
		step     time.Duration
		from     int
		want     string // "" replayed, "some" at some evaluations, "all" at every one
	}{
		{"", time.Second, 11000, ""},
		{"", time.Second, 11001, "all"},
		{"11s", 11 * time.Second, 121000, ""},
		{"11s", 11 * time.Second, 121001, "some"},
		{"11s", 11 * time.Second, 121005, "some"},
		{"11s", 11 * time.Second, 121010, "some"},
		{"11s", 11 * time.Second, 121011, "all"},
		{"11s", 11 * time.Second, 125000, "all"},
		{"2500ms", 2500 * time.Millisecond, 27500, ""},
		{"2500ms", 2500 * time.Millisecond, 27501, "some"},
		{"2500ms", 2500 * time.Millisecond, 27502, "some"},
		{"2500ms", 2500 * time.Millisecond, 27503, "all"},
		{"500ms", 500 * time.Millisecond, 5500, ""},
		{"500ms", 500 * time.Millisecond, 5501, "all"},
	} {
		for _, off := range []string{"", ", utcOffsetSec: 3600", ", utcOffsetSec: -18000", ", utcOffsetSec: 19800"} {
			extra := off
			if c.interval != "" {
				extra = ", interval: '" + c.interval + "'" + off
			}
			if got := resolutionOf(map[string]any{"interval": c.interval, "intervalMs": float64(1000), "maxDataPoints": float64(43200)}, time.Duration(c.from)*time.Second, 15*time.Second); got != c.step {
				t.Fatalf("window %ds, interval %q: step %v, want %v", c.from, c.interval, got, c.step)
			}
			r := promRule(t, c.from, extra)
			name := fmt.Sprintf("window %ds at %v%s", c.from, c.step, off)
			switch c.want {
			case "":
				if r.Unsupported != "" || r.Graph == nil || r.Graph.Queries["B"] == "" {
					t.Errorf("%s: unsupported %q, want replayed", name, r.Unsupported)
				}
			case "some":
				if !strings.Contains(r.Unsupported, "query B asks Prometheus for a point every "+c.step.String()+" over ") ||
					!strings.Contains(r.Unsupported, "where Prometheus gives 11,000 at most: Grafana's query fails where its range, aligned to the step, spans 11,001 steps, which it does at some evaluations, so it isn't replayed") ||
					!strings.Contains(r.Unsupported, "between 11000 and 11001 points") {
					t.Errorf("%s: unsupported %q", name, r.Unsupported)
				}
			case "all":
				if !strings.Contains(r.Unsupported, "where Prometheus gives 11,000 at most: Grafana's query fails, so it isn't replayed") || strings.Contains(r.Unsupported, "some evaluations") {
					t.Errorf("%s: unsupported %q", name, r.Unsupported)
				}
			}
		}
	}
}

// lokiRange is the Grafana rule of lokiGrafana with its range query's
// window from seconds, and its model extra.
func lokiRange(t *testing.T, from int, extra string) Rule {
	t.Helper()
	file := strings.Replace(lokiGrafana, `relativeTimeRange: {from: 120, to: 30}`, fmt.Sprintf(`relativeTimeRange: {from: %d, to: 0}`, from), 1)
	file = strings.Replace(file, `intervalMs: 1000, queryType: range`, extra+`, queryType: range`, 1)
	rs, err := Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	Replaying{Kinds: map[string]string{"lk": KindLoki}}.Apply(rs)
	return rs[1]
}

// Loki holds a range to 11,000 steps the way Prometheus does
// (pkg/loghttp/query.go:510, v3.7.11, `(End.Sub(Start) / Step) > 11000`),
// but of the range as Grafana sends it (grafana-loki-datasource
// pkg/loki/api.go:67-68): the window's two ends as they are, not aligned.
// So the window is as many steps at every evaluation, and a window of
// 11000·R and less than 11001·R passes, whatever utcOffsetSec is.
func TestLokiPointsAtEveryEvaluation(t *testing.T) {
	for _, c := range []struct {
		step    string
		from    int
		refused bool
	}{
		{"1s", 11000, false}, {"1s", 11001, true},
		{"11s", 121000, false}, {"11s", 121001, false}, {"11s", 121005, false}, {"11s", 121010, false}, {"11s", 121011, true},
		{"1964ms", 21604, false}, {"1964ms", 21605, false}, {"1964ms", 21606, true},
		{"500ms", 5500, false}, {"500ms", 5501, true},
	} {
		for _, off := range []string{"", ", utcOffsetSec: 3600", ", utcOffsetSec: 19800"} {
			r := lokiRange(t, c.from, "step: "+c.step+off)
			got := strings.Contains(r.Unsupported, "where Loki gives 11,000 at most")
			if c.refused != got || !c.refused && strings.Contains(r.Unsupported, "11,000 at most") {
				t.Errorf("step %s over %ds%s: unsupported %q, want refused %v", c.step, c.from, off, r.Unsupported, c.refused)
			}
		}
	}
	// Loki's own step for a window never goes past it.
	for _, from := range []int{11000, 11001, 21604, 21606, 121005, 121011, 300000} {
		if r := lokiRange(t, from, "intervalMs: 1000"); strings.Contains(r.Unsupported, "11,000 at most") {
			t.Errorf("window %ds at Grafana's own step: %q", from, r.Unsupported)
		}
	}
}
