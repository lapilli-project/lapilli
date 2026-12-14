package replay

import (
	"context"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// holds is a history whose one series holds from on to to, both in minutes
// past t0, and answers at whatever times it is asked, as a server does.
type holds struct{ on, to int }

func (h holds) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s := prom.Series{Labels: map[string]string{}}
	for t := start; !t.After(end); t = t.Add(step) {
		// What the data says at t holds until the next minute's.
		if m := t.Sub(t0); m >= time.Duration(h.on)*time.Minute && m < time.Duration(h.to+1)*time.Minute {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{s}, nil
}

// TestForBetweenEvaluations: a "for" or keep_firing_for that isn't a whole
// number of steps fires and resolves at evaluations, as Prometheus does, and
// the warm-up before the period it asks for doesn't move the evaluations
// off the steps.
func TestForBetweenEvaluations(t *testing.T) {
	for _, c := range []struct {
		name      string
		forKeep   string
		on, to    int
		from, end int // the period, in minutes past t0
		want      [][2]int
	}{
		{"for under a step", "for: 30s", 10, 20, 5, 40, [][2]int{{11, 21}}},
		{"for of a step and a half", "for: 90s", 10, 20, 5, 40, [][2]int{{12, 21}}},
		{"pending from before the period", "for: 90s", 3, 20, 5, 40, [][2]int{{5, 21}}},
		{"keep_firing_for", "keep_firing_for: 90s", 10, 20, 5, 40, [][2]int{{10, 23}}},
		{"both", "for: 30s\n        keep_firing_for: 30s", 10, 20, 5, 40, [][2]int{{11, 22}}},
	} {
		rs, err := rules.Parse([]byte("groups:\n  - name: g\n    rules:\n      - alert: A\n        expr: x\n        " + c.forKeep + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
		h := holds{c.on, c.to}
		ran, fs := Run(context.Background(), h, one(rs), at(c.from), at(c.end), time.Minute, 1)
		if ran[0].Unsupported != "" {
			t.Fatal(ran[0].Unsupported)
		}
		if got := minutes(fs); !slices.Equal(got, c.want) {
			t.Errorf("%s: fired %v, want %v", c.name, got, c.want)
		}
		for _, f := range fs {
			if f.Start.Second() != 0 || f.End.Second() != 0 {
				t.Errorf("%s: %s to %s, not at evaluations", c.name, f.Start, f.End)
			}
		}
		// A "for" tried in place of its own is evaluated the same.
		tried, err := WithFor(context.Background(), h, rs[0], []time.Duration{rs[0].For}, at(c.from), at(c.end), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if got := minutes(tried[rs[0].For]); !slices.Equal(got, c.want) {
			t.Errorf("%s: with its for tried, fired %v, want %v", c.name, got, c.want)
		}
	}
}
