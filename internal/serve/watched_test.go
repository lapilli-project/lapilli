package serve

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// How often serve runs, and when a run last didn't fail, are there where it
// has something to run for, and not on firings copied in alone.
func TestEverySeconds(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	_, body, _ := get(t, s.Handler(), "/metrics")
	for _, want := range []string{"lapilli_serve_every_seconds 3600\n", "lapilli_serve_last_ok_run_timestamp_seconds 0\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("with rules, before a run, /metrics lacks %q:\n%s", want, body)
		}
	}
	alone, _ := server(t, func(c *Config) {
		c.RulesPath, c.Impact, c.ImpactFor = "", "", 0
		c.FiringsToken = "token"
	})
	if alone.running(t.Context()) {
		t.Fatal("a serve with firings copied in alone has runs to make")
	}
	_, body, _ = get(t, alone.Handler(), "/metrics")
	for _, name := range []string{"lapilli_serve_every_seconds", "lapilli_serve_last_ok_run_timestamp_seconds"} {
		if strings.Contains(body, name) {
			t.Errorf("without rules or an impact signal, /metrics has %s:\n%s", name, body)
		}
	}
}

// With a history that doesn't answer, the runs are recorded and the cursor
// moves on, and only lapilli_serve_last_ok_run_timestamp_seconds stays: it is
// what LapilliBehind reads.
func TestLastOKRunStaysWhileRunsFail(t *testing.T) {
	parallel(t)
	ctx := t.Context()
	s, _ := server(t, func(c *Config) { c.Backfill = 3 * time.Hour; c.Impact = "" })
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	at := func(name string) string {
		t.Helper()
		_, body, _ := get(t, s.Handler(), "/metrics")
		for line := range strings.Lines(body) {
			if v, ok := strings.CutPrefix(line, name+" "); ok {
				return strings.TrimSpace(v)
			}
		}
		t.Fatalf("no %s", name)
		return ""
	}
	const ok, cursor = "lapilli_serve_last_ok_run_timestamp_seconds", "lapilli_serve_cursor_timestamp_seconds"
	run := func(after time.Duration) string {
		t.Helper()
		s.now = func() time.Time { return now.Add(after) }
		s.jobs(ctx, true)
		return strconv.FormatInt(now.Add(after).Unix(), 10)
	}
	first := run(0)
	if got := at(ok); got != first {
		t.Errorf("after a run: %s, want %s", got, first)
	}
	s.h = nothingAnswers{&history{}}
	failed := run(2 * time.Hour)
	if got := at(ok); got != first {
		t.Errorf("after a run that failed: %s, want still %s", got, first)
	}
	if got := at(cursor); got != failed {
		t.Errorf("the cursor after a run that failed: %s, want %s", got, failed)
	}
	s.h = &history{}
	again := run(4 * time.Hour)
	if got := at(ok); got != again {
		t.Errorf("after a run that succeeded again: %s, want %s", got, again)
	}
}

// Every place notices go to has its sent and failed at 0 from the start, so
// that increase() sees the first success after failures.
func TestNoticesZeroFromStart(t *testing.T) {
	parallel(t)
	hook, slack, ops, team := newSignedHook(t), newSignedHook(t), newSignedHook(t), newSignedHook(t)
	s, _ := server(t, func(c *Config) {
		c.NotifyWebhook, c.Slack, c.NotifySlack = hook.file, slack.file, true
		c.ReportDests = map[string]string{"ops": ops.file}
		c.TeamDigests = map[string]string{"payments": team.file}
	})
	_, body, _ := get(t, s.MetricsHandler(), "/metrics")
	for _, to := range s.sendsTo() {
		for _, result := range []string{"sent", "failed"} {
			if want := `lapilli_serve_notices_total{to="` + to + `",result="` + result + `"} 0` + "\n"; !strings.Contains(body, want) {
				t.Errorf("/metrics lacks %q", want)
			}
		}
	}
	for _, to := range []string{"webhook", "slack", "team", "report"} {
		if want := `lapilli_serve_notices_total{to="` + to + `",result="failed"} 0`; !strings.Contains(body, want) {
			t.Errorf("no series for %s: want %q", to, want)
		}
	}
}
