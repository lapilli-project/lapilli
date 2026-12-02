package serve

import (
	"context"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/verdict"
)

// inliningStub says rules.Inlining is still the stub that writes nothing:
// the tests that need the real one are skipped until it is false.
const inliningStub = false

// writtenHistory answers what rules.Inlining writes of an alert that reads
// the recording rule sum by (job) (rate(x[5m])): the query holds the
// recording rule's query, under a label_replace. Anything else is the
// tests' history's.
type writtenHistory struct{ *history }

func (h writtenHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if !strings.Contains(expr, "label_replace(") || !strings.Contains(expr, "rate(x[5m])") {
		return h.history.QueryRange(ctx, expr, start, end, step)
	}
	s := prom.Series{Labels: map[string]string{"service": "checkout"}}
	for t := now.Add(-30 * time.Hour); !t.After(now.Add(-29 * time.Hour)); t = t.Add(step) {
		if !t.Before(start) && !t.After(end) {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
	}
	return []prom.Series{s}, nil
}

const recordedBefore = `groups:
  - name: slo
    rules:
      - record: r
        expr: sum by (service) (rate(x[5m]))
      - alert: ApiErrors
        expr: r{service="checkout"} > 1
`

// A pull request that edits only a recording rule is a backtest of the
// alert that reads it, alike in text: written with each side's recording
// rule, counted apart (recording_read), the firings the change takes away
// shown, and none of it among the rules the same.
func TestBacktestRecordingRuleRead(t *testing.T) {
	if inliningStub {
		t.Skip("needs rules.Inlining")
	}
	parallel(t)
	b := btServer(t, writtenHistory{&history{}}, "", nil)
	after := strings.Replace(recordedBefore, "rate(x[5m])", "rate(x[1m])", 1)
	md, rep := b.done(t, b.plain, btBody(recordedBefore, after, map[string]any{"days": 3}))
	sum, _ := rep["summary"].(map[string]any)
	if sum == nil || sum["recording_changed"] != float64(1) || sum["recording_read"] != float64(1) || sum["changed"] != float64(0) ||
		sum["recording_not_replayed"] != float64(0) || sum["same"] != float64(0) || sum["nothing_changed"] != false {
		t.Errorf("summary %v", sum)
	}
	if sum["firings_before"] == float64(0) || sum["firings_after"] != float64(0) {
		t.Errorf("the firings: %v", sum)
	}
	if !strings.Contains(md, "1 read a recording rule that differs") || !strings.Contains(md, "`ApiErrors` (through `r`)") {
		t.Errorf("the comment:\n%s", md)
	}
	if !strings.HasPrefix(md, verdict.SummaryLine) {
		t.Errorf("no summary line:\n%s", md)
	}
}

// A rule whose written query is past the bounds on a backtested rule (a
// recording rule that reads back far more than a pull request's rule may)
// doesn't refuse the backtest: it is replayed against what was recorded,
// said under the recording rule, with why.
func TestBacktestRecordingRuleRefusedBounds(t *testing.T) {
	if inliningStub {
		t.Skip("needs rules.Inlining")
	}
	parallel(t)
	b := btServer(t, &history{}, "", nil)
	before := strings.Replace(recordedBefore, "rate(x[5m])", "rate(x[400d])", 1)
	md, rep := b.done(t, b.plain, btBody(before, recordedBefore, map[string]any{"days": 3}))
	sum, _ := rep["summary"].(map[string]any)
	if sum == nil || sum["recording_changed"] != float64(1) || sum["recording_read"] != float64(0) || sum["recording_not_replayed"] != float64(1) {
		t.Errorf("summary %v", sum)
	}
	if !strings.Contains(md, "`ApiErrors`: replayed against what was recorded, `lapilli serve's bounds on a backtested rule refuse") {
		t.Errorf("the comment:\n%s", md)
	}
}
