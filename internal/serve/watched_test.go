package serve

import (
	"strings"
	"testing"
)

// lapilli_serve_every_seconds is there where serve has something to run for,
// to set the cursor beside, and not on firings copied in alone.
func TestEverySeconds(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	if _, body, _ := get(t, s.Handler(), "/metrics"); !strings.Contains(body, "lapilli_serve_every_seconds 3600\n") {
		t.Errorf("with rules, /metrics lacks the gauge:\n%s", body)
	}
	alone, _ := server(t, func(c *Config) {
		c.RulesPath, c.Impact, c.ImpactFor = "", "", 0
		c.FiringsToken = "token"
	})
	if alone.running(t.Context()) {
		t.Fatal("a serve with firings copied in alone has runs to make")
	}
	if _, body, _ := get(t, alone.Handler(), "/metrics"); strings.Contains(body, "lapilli_serve_every_seconds") {
		t.Errorf("without rules or an impact signal, /metrics has the gauge:\n%s", body)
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
