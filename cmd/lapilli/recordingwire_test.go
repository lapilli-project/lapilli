package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
)

// inliningStub says rules.Inlining is still the stub that writes nothing:
// the tests that need the real one are skipped until it is false.
const inliningStub = false

// writtenHistory answers what rules.Inlining writes of an alert that reads
// the recording rule sum by (job) (rate(x[5m])): the query holds the
// recording rule's query, with the label_replace that names the series. The
// rule's own text, and the query written from the proposed recording rule
// (rate over a minute), are answered with nothing.
type writtenHistory struct{}

func (writtenHistory) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if !strings.Contains(expr, "label_replace(") || !strings.Contains(expr, "rate(x[5m])") {
		return nil, nil
	}
	s := prom.Series{Labels: map[string]string{"job": "api"}}
	for t := t0.Add(-3 * time.Hour); !t.After(t0.Add(-2 * time.Hour)); t = t.Add(step) {
		if !t.Before(start) && !t.After(end) {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
	}
	return []prom.Series{s}, nil
}

// A change that only edits a recording rule is a change to the alert that
// reads it: the alert, alike in text in both sets, is replayed on each side
// with the recording rule's query written in, counted apart (by_recording),
// and no longer among those the same.
func TestCompareRecordingRuleRead(t *testing.T) {
	if inliningStub {
		t.Skip("needs rules.Inlining")
	}
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return writtenHistory{}, nil }
	now = func() time.Time { return t0 }
	base := `groups:
  - name: slo
    interval: 1m
    rules:
      - record: r
        expr: sum by (job) (rate(x[5m]))
      - alert: ApiErrors
        expr: r{job="api"} > 1
        labels: {severity: page}
      - alert: Other
        expr: up == 0
`
	inPlace := write(t, "base.yaml", base)
	proposed := write(t, "proposed.yaml", strings.Replace(base, "rate(x[5m])", "rate(x[1m])", 1))
	var out, errs strings.Builder
	if code := run([]string{"verdict", "--rules", proposed, "--compare", inPlace, "--prometheus", "http://p", "--json"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d\n%s", code, errs.String())
	}
	var c struct {
		Summary struct {
			NothingChanged       bool `json:"nothing_changed"`
			Changed              int  `json:"changed"`
			Same                 int  `json:"same"`
			RecordingChanged     int  `json:"recording_changed"`
			RecordingRead        int  `json:"recording_read"`
			RecordingNotReplayed int  `json:"recording_not_replayed"`
			FiringsBefore        int  `json:"firings_before"`
			FiringsAfter         int  `json:"firings_after"`
		}
		Rules []struct {
			Rule        string   `json:"rule"`
			Recording   []string `json:"recording"`
			ByRecording bool     `json:"by_recording"`
		}
	}
	if err := json.Unmarshal([]byte(out.String()), &c); err != nil {
		t.Fatal(err)
	}
	s := c.Summary
	if s.NothingChanged || s.Changed != 0 || s.Same != 1 || s.RecordingChanged != 1 || s.RecordingRead != 1 || s.RecordingNotReplayed != 0 ||
		s.FiringsBefore == 0 || s.FiringsAfter != 0 {
		t.Errorf("summary %+v", s)
	}
	if len(c.Rules) != 1 || c.Rules[0].Rule != "ApiErrors" || !c.Rules[0].ByRecording || len(c.Rules[0].Recording) != 1 || c.Rules[0].Recording[0] != "r" {
		t.Errorf("rules %+v", c.Rules)
	}
	// And as the comment says it.
	out.Reset()
	if code := run([]string{"verdict", "--rules", proposed, "--compare", inPlace, "--prometheus", "http://p", "--markdown"}, &out, &errs); code != 0 {
		t.Fatalf("markdown: exit %d\n%s", code, errs.String())
	}
	if !strings.Contains(out.String(), "1 read a recording rule that differs, 1 the same.") || !strings.Contains(out.String(), "`ApiErrors` (through `r`)") {
		t.Errorf("markdown:\n%s", out.String())
	}
}
