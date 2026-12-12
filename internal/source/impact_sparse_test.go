package source

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
)

// sparseHistory answers as a server does of a series sampled every
// `every`, from `from`: count() sees a sample only within the lookback of
// one, last_over_time over a window sees one that falls in it.
type sparseHistory struct {
	from     time.Time
	every    time.Duration
	lookback time.Duration
	asked    []string
	refuse   bool
}

func (h *sparseHistory) QueryRange(ctx context.Context, expr string, lo, hi time.Time, step time.Duration) ([]prom.Series, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.asked = append(h.asked, expr)
	var out prom.Series
	for t := lo; !t.After(hi); t = t.Add(step) {
		window := h.lookback
		if strings.HasPrefix(expr, "count(last_over_time(") {
			if h.refuse {
				return nil, errors.New("query processing would load too many samples into memory")
			}
			window = step
		}
		for s := h.from; !s.After(t); s = s.Add(h.every) {
			if s.After(t.Add(-window)) || s.Equal(t) {
				out.Samples = append(out.Samples, prom.Sample{T: t, V: 1})
				break
			}
		}
	}
	if len(out.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{out}, nil
}

// A series sampled less often than the lookback has its data found where it
// begins, to the step; one that is sampled often is found by the first
// asking alone.
func TestFirstSampleSparseSeries(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	hi := lo.Add(7 * 24 * time.Hour)
	begin := lo.Add(52*time.Hour + 12*time.Minute)

	dense := &sparseHistory{from: begin, every: time.Minute, lookback: 5 * time.Minute}
	x, err := FirstSample(context.Background(), dense, "up", lo, hi, true)
	if err != nil || x.First.IsZero() || x.First.Before(begin) || x.First.Sub(begin) > time.Hour || len(dense.asked) != 1 {
		t.Errorf("dense: %+v %v, asked %v", x, err, dense.asked)
	}

	for _, every := range []time.Duration{10 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour} {
		h := &sparseHistory{from: begin, every: every, lookback: 5 * time.Minute}
		x, err := FirstSample(context.Background(), h, "batch_last_success", lo, hi, true)
		if err != nil || x.First.IsZero() {
			t.Errorf("every %v: %+v %v", every, x, err)
			continue
		}
		// Found in the window that holds the first sample: at its end, a
		// step on at most.
		if x.First.Before(begin) || x.First.Sub(begin) > time.Hour || x.AtStart {
			t.Errorf("every %v: first %v, data begins %v, at start %v", every, x.First, begin, x.AtStart)
		}
		if len(h.asked) != 2 || h.asked[1] != "count(last_over_time(batch_last_success[3600s]))" {
			t.Errorf("every %v: asked %q", every, h.asked)
		}
	}

	// Data from before the look begins is at its start.
	before := &sparseHistory{from: lo.Add(-18 * time.Minute), every: 24 * time.Hour, lookback: 5 * time.Minute}
	if x, err := FirstSample(context.Background(), before, "batch_last_success", lo, hi, true); err != nil || !x.AtStart {
		t.Errorf("before the look: %+v %v", x, err)
	}

	// None at all: asked twice, no data.
	none := &sparseHistory{from: hi.Add(time.Hour), every: time.Hour, lookback: 5 * time.Minute}
	if x, err := FirstSample(context.Background(), none, "nothing", lo, hi, true); err != nil || !x.First.IsZero() || len(none.asked) != 2 {
		t.Errorf("none: %+v %v %v", x, err, none.asked)
	}
}

// A selector too wide to read a window of, which the server refuses, is the
// selector with no data found, as it was: not an error.
func TestFirstSampleSparseTooWide(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	h := &sparseHistory{from: lo.Add(12 * time.Minute), every: time.Hour, lookback: 5 * time.Minute, refuse: true}
	x, err := FirstSample(context.Background(), h, `{__name__=~".+"}`, lo, lo.Add(24*time.Hour), true)
	if err != nil || !x.First.IsZero() {
		t.Errorf("%+v %v", x, err)
	}
	// A cancelled look is an error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := FirstSample(ctx, h, "x", lo, lo.Add(24*time.Hour), true); err == nil {
		t.Error("a cancelled look had no error")
	}
}

// The offset and the @ of a selector come after the range in the window's
// query, and a word in a matcher is no modifier.
func TestLastOverModifiers(t *testing.T) {
	for sel, want := range map[string]string{
		"up":                                  "last_over_time(up[3600s])",
		`up{job="a"}`:                         `last_over_time(up{job="a"}[3600s])`,
		"up offset 1w":                        "last_over_time(up[3600s] offset 1w)",
		"up{a=\"x offset 1d\"} offset 1w @ 5": "last_over_time(up{a=\"x offset 1d\"}[3600s] offset 1w @ 5)",
		"up @ 1700000000":                     "last_over_time(up[3600s] @ 1700000000)",
		`{a="\" offset 5m"}`:                  `last_over_time({a="\" offset 5m"}[3600s])`,
	} {
		if got := lastOver(sel, time.Hour); got != want {
			t.Errorf("%s: %s, want %s", sel, got, want)
		}
	}
}
