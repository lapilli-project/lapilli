package replay

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// flapping is a condition that holds for two minutes, then not for two, and
// so on, for the hour from t0.
func flapping(t time.Time) (float64, bool) {
	m := int(t.Sub(t0) / time.Minute)
	return 1, m >= 0 && m < 60 && m%4 < 2
}

func TestWithKeepFiringFor(t *testing.T) {
	r := rules.Rule{Name: "Flap", Expr: "x > 0"}
	h := stepped{"x > 0": flapping}
	got, err := WithKeepFiringFor(context.Background(), h, r, []time.Duration{0, 5 * time.Minute, 30 * time.Minute}, t0, t0.Add(time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Held at minutes 0-1, 4-5, 8-9 ... 56-57: fifteen stretches, a gap of
	// two minutes between each. A keep of 5m holds across every gap.
	if n := len(got[0]); n != 15 {
		t.Errorf("no keep: %d firings, want 15", n)
	}
	if n := len(got[5*time.Minute]); n != 1 {
		t.Errorf("a keep of 5m: %d firings, want 1: %v", n, minutes(got[5*time.Minute]))
	}
	if n := len(got[30*time.Minute]); n != 1 {
		t.Errorf("a keep of 30m: %d firings, want 1", n)
	}
	// 1m is shorter than the gap: the stretches stay apart.
	short, err := WithKeepFiringFor(context.Background(), h, r, []time.Duration{time.Minute}, t0, t0.Add(time.Hour), time.Minute)
	if err != nil || len(short[time.Minute]) != 15 {
		t.Errorf("a keep of 1m: %d firings, want 15 (%v)", len(short[time.Minute]), err)
	}
}

// A firing held by a keep from before the period is one the replay sees
// begin: with a keep it is on at the period's start, without it it is over.
func TestWithKeepFiringForFromBefore(t *testing.T) {
	// Held until minute -10, then gone for good.
	h := stepped{"x > 0": func(t time.Time) (float64, bool) { return 1, t.Before(t0.Add(-10 * time.Minute)) }}
	r := rules.Rule{Name: "Gone", Expr: "x > 0"}
	got, err := WithKeepFiringFor(context.Background(), h, r, []time.Duration{0, 30 * time.Minute}, t0, t0.Add(time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got[0]) != 0 {
		t.Errorf("no keep: %v, want none", minutes(got[0]))
	}
	want := [][2]int{{0, 20}}
	if g := minutes(got[30*time.Minute]); len(g) != 1 || g[0] != want[0] {
		t.Errorf("a keep of 30m: %v, want %v: held from before the period until 20m past its start", g, want)
	}
}

// A rule's own "for" is kept, and the keep is the one asked, whatever its own.
func TestWithKeepFiringForKeepsFor(t *testing.T) {
	h := stepped{"x > 0": flapping}
	r := rules.Rule{Name: "Flap", Expr: "x > 0", For: time.Minute, KeepFiringFor: time.Minute}
	got, err := WithKeepFiringFor(context.Background(), h, r, []time.Duration{10 * time.Minute}, t0, t0.Add(time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if g := got[10*time.Minute]; len(g) != 1 {
		t.Errorf("%v, want one firing", minutes(g))
	}
}

func TestWithKeepFiringForGrafana(t *testing.T) {
	h := history{"x": {warm(at(map[string]string{"pod": "a"}, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 1, 1), 0)}}
	vs := grafanaRule(t, "        noDataState: OK")
	got, err := WithKeepFiringFor(context.Background(), h, vs[0].Rules[0], []time.Duration{0, 3 * time.Minute}, t0, t0.Add(11*time.Minute), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got[0]); n != 3 {
		t.Errorf("no keep: %s, want 3 firings", spans(got[0]))
	}
	if n := len(got[3*time.Minute]); n != 1 {
		t.Errorf("a keep of 3m: %s, want 1 firing", spans(got[3*time.Minute]))
	}
}

func TestWithKeepFiringForNotSettable(t *testing.T) {
	h := stepped{"x > 0": flapping}
	for name, r := range map[string]rules.Rule{
		"loki":        {Name: "L", Expr: "x > 0", Logs: rules.LokiRuler},
		"google":      {Name: "G", Expr: "x > 0", Cloud: "google"},
		"by hand":     {Name: "H", Expr: "x > 0", KeepFiringFor: 100 * 365 * 24 * time.Hour},
		"unsupported": {Name: "U", Expr: "x > 0", Unsupported: "no"},
		"datadog":     {Name: "D", Monitor: &rules.Monitor{}},
	} {
		got, err := WithKeepFiringFor(context.Background(), h, r, []time.Duration{5 * time.Minute}, t0, t0.Add(time.Hour), time.Minute)
		if got != nil || err != nil {
			t.Errorf("%s: %v %v, want nil, nil", name, got, err)
		}
	}
}
