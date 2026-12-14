package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
)

// progressAfter is how long a run goes before it says how it is going, on
// stderr, and progressEvery how often it says so after: in CI, a run that
// prints nothing for minutes looks hung. Replaced in tests.
var progressAfter, progressEvery = 15 * time.Second, 30 * time.Second

// watched is told, as a run finishes, what it counted; replaced in tests.
var watched = func(*replay.Progress, *prom.Counts) {}

// watch counts what the run asks the history and the rules it replays,
// into ctx, and, unless --progress=false, says on stderr how the run is
// going. finish stops it, says nothing more of how it was going, and says
// how often the history answered HTTP 429, if it did: that is of the
// report, not of how the run went, so --progress=false says it too.
func (f *verdictFlags) watch(ctx context.Context, stderr io.Writer) (_ context.Context, finish func()) {
	var asked prom.Counts
	var replayed replay.Progress
	ctx = replay.Tracking(prom.Counting(ctx, &asked), &replayed)
	stop := func() {}
	if !f.noProgress {
		stop = showProgress(stderr, &replayed, &asked, time.Now(), len(f.compare) > 0)
	}
	return ctx, func() {
		stop()
		watched(&replayed, &asked)
		datadog := asked.Of("datadog").TooMany
		if datadog > 0 {
			fmt.Fprintf(stderr, "lapilli verdict: Datadog answered %d requests with HTTP 429, too many requests; --datadog-max-rate keeps a run under its limit\n", datadog)
		}
		newRelic := asked.Of("newrelic").TooMany
		if newRelic > 0 {
			fmt.Fprintf(stderr, "lapilli verdict: New Relic answered %d requests with HTTP 429, too many requests; --newrelic-requests keeps a run under its limit\n", newRelic)
		}
		if n := asked.TooMany.Load() - datadog - newRelic; n > 0 {
			fmt.Fprintf(stderr, "lapilli verdict: the history answered %d requests with HTTP 429, too many requests, and was asked fewer at once after it; --max-rate keeps a run under a quota\n", n)
		}
		if asked.Aligned.Load() > 0 {
			fmt.Fprintln(stderr, "lapilli verdict: the history answered a range that starts off the step's grid with points on it (a Thanos query-frontend rounds a range's start to the step: --query-range.align-range-with-step=false stops it); the points of the groups placed off the grid aren't where those groups ran, and their replay isn't to be trusted")
		}
		if asked.NoCacheRefused.Load() > 0 {
			fmt.Fprintln(stderr, "lapilli verdict: the history refused the nocache argument (HTTP 400), asked without it for the groups placed off the step's grid; a VictoriaMetrics behind it would round such a range to the step, and move the points of those groups")
		}
	}
}

// showProgress writes a line to w every progressEvery, once the run has
// gone progressAfter since start. stop ends it; nothing is written after.
// compared says the run compares two sets of rules.
func showProgress(w io.Writer, p *replay.Progress, c *prom.Counts, start time.Time, compared bool) (stop func()) {
	quit, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		t := time.NewTimer(progressAfter)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-t.C:
				fmt.Fprintln(w, progressLine(p, c, time.Since(start), compared))
				t.Reset(progressEvery)
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(quit); <-ended }) }
}

// progressLine says how a run is going: "lapilli verdict: after 2m30s, 23
// of 61 rules replayed, 412 requests to the history, 37 asked again after a
// wait, 35 answered HTTP 429". In a comparison, a rule changed is replayed
// twice, before and after, and the line counts replays. Once the rules are
// replayed, it says the step after them it is at: "61 of 61 rules
// replayed, then looking for near misses, 120 of at most 2000 questions,".
func progressLine(p *replay.Progress, c *prom.Counts, took time.Duration, compared bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "lapilli verdict: after %s,", took.Round(time.Second))
	if total := p.Total.Load(); total > 0 && compared {
		fmt.Fprintf(&b, " %d of %d replays of the rules before and after done,", p.Done.Load(), total)
	} else if total > 0 {
		fmt.Fprintf(&b, " %d of %d rules replayed,", p.Done.Load(), total)
	}
	// After the replays, the step it is at: they can take as long again.
	if s := p.Now(); s != nil {
		fmt.Fprintf(&b, " then %s", s.Name)
		if n := s.Total.Load(); n > 0 {
			of := "of"
			if s.AtMost {
				of = "of at most"
			}
			fmt.Fprintf(&b, ", %d %s %d %s", min(s.Done.Load(), n), of, n, s.Unit)
		}
		b.WriteString(",")
	}
	fmt.Fprintf(&b, " %d requests to the history", c.Requests.Load())
	if n := c.Retries.Load(); n > 0 {
		fmt.Fprintf(&b, ", %d asked again after a wait", n)
	}
	if n := c.TooMany.Load(); n > 0 {
		fmt.Fprintf(&b, ", %d answered HTTP 429", n)
	}
	return b.String()
}

// lockedWriter is a writer two goroutines can write to: stderr, by the run
// and by its progress line.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
