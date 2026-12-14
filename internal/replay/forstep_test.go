package replay

import (
	"context"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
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

func minute(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

func plainRule(t *testing.T, group, rule string) []rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte("groups:\n  - name: g\n" + group + "    rules:\n      - alert: A\n        expr: x\n        " + rule + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestForOfANewVersionBetweenEvaluations: a "for" that changes is the one of
// the version in effect at the evaluation the alert would fire at, not at the
// time between two evaluations at which the old one's ran out.
func TestForOfANewVersionBetweenEvaluations(t *testing.T) {
	versions := []Version{
		{From: minute(-60), Rules: plainRule(t, "", "for: 90s")},
		{From: minute(12), Rules: plainRule(t, "", "for: 10m")},
	}
	_, fs := Run(context.Background(), holds{10, 30}, versions, minute(5), minute(40), time.Minute, 1)
	if got, want := minutes(fs), [][2]int{{20, 31}}; !slices.Equal(got, want) {
		t.Errorf("fired %v, want %v", got, want)
	}
}

// TestKeptIntoThePeriod: an alert that fired before the period and that
// keep_firing_for alone holds when it starts is firing from its start, in
// every replay of it.
func TestKeptIntoThePeriod(t *testing.T) {
	for _, c := range []struct {
		name    string
		rule    string
		on, to  int
		from    int
		want    [][2]int
		forTime time.Duration
	}{
		{"no for", "keep_firing_for: 5m", 0, 3, 5, [][2]int{{5, 9}}, 0},
		{"with a for", "for: 2m\n        keep_firing_for: 5m", -20, 1, 5, [][2]int{{5, 7}}, 2 * time.Minute},
		{"resolved as the period starts", "keep_firing_for: 5m", 0, 3, 9, nil, 0},
		{"never fired", "for: 5m\n        keep_firing_for: 5m", 0, 3, 5, nil, 5 * time.Minute},
	} {
		rs := plainRule(t, "", c.rule)
		h := holds{c.on, c.to}
		_, fs := Run(context.Background(), h, one(rs), minute(c.from), minute(20), time.Minute, 1)
		if got := minutes(fs); !slices.Equal(got, c.want) {
			t.Errorf("%s: fired %v, want %v", c.name, got, c.want)
		}
		tried, err := WithFor(context.Background(), h, rs[0], []time.Duration{c.forTime, 10 * time.Minute}, minute(c.from), minute(20), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if got := minutes(tried[c.forTime]); !slices.Equal(got, c.want) {
			t.Errorf("%s: with its for tried beside another, fired %v, want %v", c.name, got, c.want)
		}
		var swept []firing.Firing
		if err := Sweep(context.Background(), h, rs[0], nil, nil, []time.Duration{c.forTime}, minute(c.from), minute(20), time.Minute,
			func(_ SweepKey, fs []firing.Firing) { swept = slices.Clone(fs) }); err != nil {
			t.Fatal(err)
		}
		if got := minutes(swept); !slices.Equal(got, c.want) {
			t.Errorf("%s: swept, fired %v, want %v", c.name, got, c.want)
		}
	}
}

// TestLookBackByEvaluationInterval: in a group evaluated less often than the
// replay steps, the look-back before the period is of its evaluations, so an
// alert that fired before the period is firing from its start.
func TestLookBackByEvaluationInterval(t *testing.T) {
	for _, f := range []string{"for: 3m", "for: 4m", "for: 90s", "for: 3m\n        keep_firing_for: 1m"} {
		rs := plainRule(t, "    interval: 2m\n", f)
		for _, from := range []int{4, 5} {
			_, fs := Run(context.Background(), holds{-30, 19}, one(rs), minute(from), minute(40), time.Minute, 1)
			// The first evaluation at which it no longer holds is at 20; a
			// keep_firing_for of a minute holds it one evaluation more.
			end := 20
			if rs[0].KeepFiringFor > 0 {
				end = 22
			}
			if got, want := minutes(fs), [][2]int{{from, end}}; !slices.Equal(got, want) {
				t.Errorf("%q from %d: fired %v, want %v", f, from, got, want)
			}
		}
	}
}
