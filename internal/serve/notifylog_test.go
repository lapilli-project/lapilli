package serve

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// What the log says of a notice tried again: the first failed try is told
// at INFO, those between at WARN as tried again later, the last, after which
// it isn't tried again, at WARN as that; and a notice that goes through after
// a failed try says so, once, with the tries counted. One sent at the first
// try says nothing.
func TestNoticeLogsEachTry(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	// run sends one notice to a hook that fails the first fail posts, in as
	// many rounds as asked, and returns the lines of the log about it.
	run := func(fail, rounds int) []string {
		sh := newSignedHook(t)
		sh.fail = fail
		s, _ := server(t, func(c *Config) { c.NotifyWebhook = sh.file })
		var logged bytes.Buffer
		s.log = slog.New(slog.NewTextHandler(&logged, nil))
		if code, body := api(t, s.Handler(), "POST", "/api/v1/tasks", `{"title": "tune Errors", "rule": "Errors"}`); code != http.StatusCreated {
			t.Fatalf("task: %d %s", code, body)
		}
		for i := 1; i <= rounds; i++ {
			if err := s.sendDue(ctx, "webhook", time.Now().Add(time.Duration(i)*1000*time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		var lines []string
		for _, l := range strings.Split(logged.String(), "\n") {
			if strings.Contains(l, "a notice w") {
				lines = append(lines, l)
			}
		}
		return lines
	}
	has := func(line string, parts ...string) bool {
		for _, p := range parts {
			if !strings.Contains(line, p) {
				return false
			}
		}
		return true
	}

	// Never sent: ten tries, as many as the ledger makes.
	lines := run(100, ledger.GiveUpAfter+2)
	if len(lines) != ledger.GiveUpAfter {
		t.Fatalf("%d lines for %d tries:\n%s", len(lines), ledger.GiveUpAfter, strings.Join(lines, "\n"))
	}
	if !has(lines[0], "level=INFO", `msg="a notice wasn't sent; it is tried again later"`, "attempts=1 ", "event=task.created") {
		t.Errorf("the first try: %s", lines[0])
	}
	for i := 1; i < ledger.GiveUpAfter-1; i++ {
		if !has(lines[i], "level=WARN", `msg="a notice wasn't sent; it is tried again later"`) {
			t.Errorf("try %d: %s", i+1, lines[i])
		}
	}
	if last := lines[ledger.GiveUpAfter-1]; !has(last, "level=WARN", `msg="a notice wasn't sent, and isn't tried again"`, "attempts=10 ", "event=task.created", "to=webhook") {
		t.Errorf("the last try: %s", last)
	}

	// Sent at the third try.
	lines = run(2, 4)
	if len(lines) != 3 || !has(lines[0], "level=INFO", "attempts=1 ") || !has(lines[1], "level=WARN", "attempts=2 ") ||
		!has(lines[2], "level=INFO", `msg="a notice was sent, after tries that failed"`, "attempts=3", "event=task.created", "to=webhook") {
		t.Errorf("sent at the third try:\n%s", strings.Join(lines, "\n"))
	}

	// Sent at the first: nothing said.
	if lines = run(0, 2); len(lines) != 0 {
		t.Errorf("sent at once, and the log says:\n%s", strings.Join(lines, "\n"))
	}
}
