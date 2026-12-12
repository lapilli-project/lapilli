package source

import (
	"context"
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
				return nil, &prom.APIError{Status: 422, Msg: "query processing would load too many samples into memory"}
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
// asking, and asked once more before where it was found, which has nothing
// earlier.
func TestFirstSampleSparseSeries(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	hi := lo.Add(7 * 24 * time.Hour)
	begin := lo.Add(52*time.Hour + 12*time.Minute)

	dense := &sparseHistory{from: begin, every: time.Minute, lookback: 5 * time.Minute}
	x, err := FirstSample(context.Background(), dense, "up", "2h", lo, hi, true)
	if err != nil || x.First.IsZero() || x.First.Before(begin) || x.First.Sub(begin) > time.Hour || len(dense.asked) != 2 {
		t.Errorf("dense: %+v %v, asked %v", x, err, dense.asked)
	}

	for _, every := range []time.Duration{10 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour} {
		h := &sparseHistory{from: begin, every: every, lookback: 5 * time.Minute}
		x, err := FirstSample(context.Background(), h, "batch_last_success", "1h", lo, hi, true)
		if err != nil || x.First.IsZero() {
			t.Errorf("every %v: %+v %v", every, x, err)
			continue
		}
		// Found in the window that holds the first sample: at its end, a
		// step on at most.
		if x.First.Before(begin) || x.First.Sub(begin) > time.Hour || x.AtStart {
			t.Errorf("every %v: first %v, data begins %v, at start %v", every, x.First, begin, x.AtStart)
		}
		if len(h.asked) != 2 || h.asked[1] != "count(last_over_time(batch_last_success[1h]))" {
			t.Errorf("every %v: asked %q", every, h.asked)
		}
	}

	// Data from before the look begins is at its start.
	before := &sparseHistory{from: lo.Add(-18 * time.Minute), every: 24 * time.Hour, lookback: 5 * time.Minute}
	if x, err := FirstSample(context.Background(), before, "batch_last_success", "26h", lo, hi, true); err != nil || !x.AtStart {
		t.Errorf("before the look: %+v %v", x, err)
	}

	// None at all: asked twice, no data.
	none := &sparseHistory{from: hi.Add(time.Hour), every: time.Hour, lookback: 5 * time.Minute}
	if x, err := FirstSample(context.Background(), none, "nothing", "1h", lo, hi, true); err != nil || !x.First.IsZero() || len(none.asked) != 2 {
		t.Errorf("none: %+v %v %v", x, err, none.asked)
	}
}

// A selector too wide to read a window of, which the server refuses, is the
// selector with no data found, as it was: not an error.
func TestFirstSampleSparseTooWide(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	h := &sparseHistory{from: lo.Add(12 * time.Minute), every: time.Hour, lookback: 5 * time.Minute, refuse: true}
	x, err := FirstSample(context.Background(), h, `{__name__=~".+"}`, "1h", lo, lo.Add(24*time.Hour), true)
	if err != nil || !x.First.IsZero() {
		t.Errorf("%+v %v", x, err)
	}
	// A cancelled look is an error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := FirstSample(ctx, h, "x", "1h", lo, lo.Add(24*time.Hour), true); err == nil {
		t.Error("a cancelled look had no error")
	}
}

// The offset and the @ of a selector come after the range in the window's
// query, and a word in a matcher is no modifier.
func TestLastOverModifiers(t *testing.T) {
	for sel, want := range map[string]string{
		"up":                                  "last_over_time(up[1h])",
		`up{job="a"}`:                         `last_over_time(up{job="a"}[1h])`,
		"up offset 1w":                        "last_over_time(up[1h] offset 1w)",
		"up{a=\"x offset 1d\"} offset 1w @ 5": "last_over_time(up{a=\"x offset 1d\"}[1h] offset 1w @ 5)",
		"up @ 1700000000":                     "last_over_time(up[1h] @ 1700000000)",
		`{a="\" offset 5m"}`:                  `last_over_time({a="\" offset 5m"}[1h])`,
	} {
		if got := lastOver(sel, "1h"); got != want {
			t.Errorf("%s: %s, want %s", sel, got, want)
		}
	}
}

// A sparse series that a time of the grid happens to see is found where it
// begins, not at that time: the second asking is made before the first
// found it too, and the earlier is taken.
func TestFirstSampleDrifting(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	hi := lo.Add(28 * 24 * time.Hour)
	begin := lo.Add(6*time.Hour + 12*time.Minute)
	for _, every := range []time.Duration{7 * time.Minute, 61 * time.Minute, 23*time.Hour + 57*time.Minute} {
		h := &sparseHistory{from: begin, every: every, lookback: 5 * time.Minute}
		x, err := FirstSample(context.Background(), h, "m", "26h", lo, hi, true)
		if err != nil || x.First.IsZero() || x.First.Before(begin) || x.First.Sub(begin) > time.Hour {
			t.Errorf("every %v: data begins %v, found at %v, %v (asked %q)", every, begin, x.First, err, h.asked)
		}
	}
}

// A selector read at an instant is seen through the lookback and no more,
// so it is asked once, and stays with no data: the signal can't see it.
func TestFirstSampleInstantRead(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	h := &sparseHistory{from: lo.Add(12 * time.Minute), every: time.Hour, lookback: 5 * time.Minute}
	x, err := FirstSample(context.Background(), h, "batch_failed", "", lo, lo.Add(24*time.Hour), true)
	if err != nil || !x.First.IsZero() || len(h.asked) != 1 {
		t.Errorf("%+v %v %q", x, err, h.asked)
	}
	// And a window shorter than the step leaves gaps: not asked.
	h = &sparseHistory{from: lo.Add(12 * time.Minute), every: time.Hour, lookback: 5 * time.Minute}
	if x, err = FirstSample(context.Background(), h, "batch_failed", "30m", lo, lo.Add(24*time.Hour), true); err != nil || !x.First.IsZero() || len(h.asked) != 1 {
		t.Errorf("30m: %+v %v %q", x, err, h.asked)
	}
}

// Only the server's refusal of so much is the selector with no data; every
// other failure of the second asking is the look's, as the first's is.
func TestFirstSampleSecondAskingFails(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		err     error
		refused bool
	}{
		"422":          {&prom.APIError{Status: 422, Msg: "query processing would load too many samples into memory"}, true},
		"503":          {&prom.APIError{Status: 503, Msg: "upstream connect error"}, false},
		"401":          {&prom.APIError{Status: 401, Msg: "expired"}, false},
		"yielded":      {&prom.Yielded{API: "Prometheus"}, false},
		"past the end": {prom.ErrPastDeadline, false},
	} {
		h := failSecond{&sparseHistory{from: lo.Add(12 * time.Minute), every: time.Hour, lookback: 5 * time.Minute}, c.err}
		x, err := FirstSample(context.Background(), h, "m", "26h", lo, lo.Add(24*time.Hour), true)
		if c.refused && (err != nil || !x.First.IsZero()) || !c.refused && err == nil {
			t.Errorf("%s: %+v %v", name, x, err)
		}
	}
}

// failSecond fails the second asking with err.
type failSecond struct {
	*sparseHistory
	err error
}

func (h failSecond) QueryRange(ctx context.Context, expr string, lo, hi time.Time, step time.Duration) ([]prom.Series, error) {
	if strings.HasPrefix(expr, "count(last_over_time(") {
		return nil, h.err
	}
	return h.sparseHistory.QueryRange(ctx, expr, lo, hi, step)
}

// A look of one run, an hour, from where the last got to: a sparse series that
// begins within it is found in its first hour, not only by the first look.
func TestFirstSampleSparseBeginsInALaterLook(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	begin := lo.Add(30*time.Minute + 12*time.Minute)
	h := &sparseHistory{from: begin, every: time.Hour, lookback: 5 * time.Minute}
	x, err := FirstSample(context.Background(), h, "batch_last_success", "26h", lo, lo.Add(time.Hour), false)
	if err != nil || x.First.IsZero() || x.First.Before(begin) || x.First.Sub(begin) > time.Hour {
		t.Errorf("%+v %v (asked %q)", x, err, h.asked)
	}
}

// The step of a subquery is asked as it is written: what a signal reads at
// whole hours it reads at whole hours.
func TestFirstSampleSubqueryStep(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	h := &sparseHistory{from: lo.Add(12 * time.Minute), every: time.Hour, lookback: 5 * time.Minute}
	FirstSample(context.Background(), h, "batch_failed offset 1w", "26h:1h", lo, lo.Add(24*time.Hour), true)
	if len(h.asked) != 2 || h.asked[1] != "count(last_over_time(batch_failed[26h:1h] offset 1w))" {
		t.Errorf("asked %q", h.asked)
	}
}

// A second asking that fails (a proxy's 504) for a series the first found
// leaves the start the first found.
func TestFirstSampleKeepsWhatTheFirstFound(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	begin := lo.Add(52*time.Hour + 12*time.Minute)
	h := failSecond{&sparseHistory{from: begin, every: time.Minute, lookback: 5 * time.Minute}, &prom.APIError{Status: 504, Msg: "gateway timeout"}}
	x, err := FirstSample(context.Background(), h, "up", "26h", lo, lo.Add(7*24*time.Hour), true)
	if err != nil || x.First.IsZero() || x.First.Before(begin) {
		t.Errorf("%+v %v", x, err)
	}
}

// A start the count saw by chance, of a series sampled every 61 minutes, is
// not kept when the second asking fails: the look fails, to be made again,
// where it would stand days late; with the asking made, it is found within
// the hour it begins.
func TestFirstSampleDriftingFailedSecondAsking(t *testing.T) {
	lo := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	hi := lo.Add(28 * 24 * time.Hour)
	begin := lo.Add(6*time.Hour + 12*time.Minute)
	base := &sparseHistory{from: begin, every: 61 * time.Minute, lookback: 5 * time.Minute}
	if _, err := FirstSample(context.Background(), failSecond{base, &prom.APIError{Status: 503, Msg: "upstream connect error"}}, "m", "26h", lo, hi, true); err == nil {
		t.Error("a start seen by chance was kept after a failed second asking")
	}
	again := &sparseHistory{from: begin, every: 61 * time.Minute, lookback: 5 * time.Minute}
	x, err := FirstSample(context.Background(), again, "m", "26h", lo, hi, true)
	if err != nil || x.First.Before(begin) || x.First.Sub(begin) > time.Hour {
		t.Errorf("asked again: %+v %v", x, err)
	}
}
