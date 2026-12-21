package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/slogtest"
	"time"
)

// logLines are what a handler wrote, one JSON object a line.
func logLines(t *testing.T, b *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		m := map[string]any{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("not a JSON object: %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// keysOf are the top-level keys of a JSON object, in the order it has them.
func keysOf(t *testing.T, line string) []string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(line))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return keys
}

// Text is slog's own, unchanged; anything but json is text.
func TestLogHandlerTextIsSlogs(t *testing.T) {
	parallel(t)
	for _, format := range []string{"text", ""} {
		var got, want bytes.Buffer
		write := func(h slog.Handler) {
			l := slog.New(h)
			l.Info("serving", "listen", ":8080", "every", time.Hour, "err", errors.New("boom"))
			l.Debug("not shown")
			l.Warn("a \"quoted\"\nline", slog.Group("g", "level", 1))
		}
		write(newLogHandler(&got, slog.LevelInfo, format))
		write(slog.NewTextHandler(&want, &slog.HandlerOptions{Level: slog.LevelInfo}))
		untimed := func(s string) string { return regexp.MustCompile(`(?m)^time=\S+ `).ReplaceAllString(s, "") }
		if untimed(got.String()) != untimed(want.String()) {
			t.Errorf("format %q:\n%s\nwant\n%s", format, got.String(), want.String())
		}
	}
}

func TestLogHandlerJSON(t *testing.T) {
	parallel(t)
	var b bytes.Buffer
	l := slog.New(newLogHandler(&b, slog.LevelDebug, "json"))
	l.Debug("d")
	l.Info("i")
	l.Warn("w")
	l.Error("e")
	want := [][2]string{{"DEBUG", "DEBUG"}, {"INFO", "INFO"}, {"WARN", "WARNING"}, {"ERROR", "ERROR"}}
	lines := logLines(t, &b)
	if len(lines) != 4 {
		t.Fatalf("%d lines: %s", len(lines), b.String())
	}
	for i, m := range lines {
		if m["level"] != want[i][0] || m["severity"] != want[i][1] || m["message"] != strings.ToLower(want[i][0][:1]) {
			t.Errorf("line %d: %v, want level %s and severity %s", i, m, want[i][0], want[i][1])
		}
		if _, has := m["msg"]; has {
			t.Errorf("line %d has msg: %v", i, m)
		}
	}
	// The keys, in their order.
	b.Reset()
	slog.New(newLogHandler(&b, slog.LevelInfo, "json")).Warn("w", "a", 1, "b", "x")
	if got, want := strings.Join(keysOf(t, strings.TrimSpace(b.String())), ","), "time,level,severity,message,a,b"; got != want {
		t.Errorf("keys %s, want %s", got, want)
	}
	// A level raised is still not shown below it.
	b.Reset()
	slog.New(newLogHandler(&b, slog.LevelWarn, "json")).Info("not shown")
	if b.Len() != 0 {
		t.Errorf("an INFO line at WARN: %s", b.String())
	}
}

// An error is its text, a duration its text as the text format has it, and
// an attribute of the caller's named level or msg in a group is its own.
func TestLogHandlerJSONAttributes(t *testing.T) {
	parallel(t)
	var b bytes.Buffer
	l := slog.New(newLogHandler(&b, slog.LevelInfo, "json"))
	l.Warn("a message with \"quotes\"\nand a new line", "err", errors.New("it broke: \"x\""), "every", time.Hour, slog.Group("g", "level", "mine", "msg", "mine too", "wait", 90*time.Second))
	if strings.Count(strings.TrimSuffix(b.String(), "\n"), "\n") != 0 {
		t.Errorf("more than one line: %q", b.String())
	}
	m := logLines(t, &b)[0]
	g, _ := m["g"].(map[string]any)
	if m["message"] != "a message with \"quotes\"\nand a new line" || m["err"] != "it broke: \"x\"" || m["every"] != "1h0m0s" ||
		g["level"] != "mine" || g["msg"] != "mine too" || g["wait"] != "1m30s" || m["level"] != "WARN" || m["severity"] != "WARNING" {
		t.Errorf("%v", m)
	}
	// And with attributes of the handler's own (With), and a group of it.
	b.Reset()
	slog.New(newLogHandler(&b, slog.LevelInfo, "json")).With("replica", "r1").WithGroup("req").Info("i", "level", "x")
	m = logLines(t, &b)[0]
	r, _ := m["req"].(map[string]any)
	if m["replica"] != "r1" || r["level"] != "x" || m["level"] != "INFO" {
		t.Errorf("%v", m)
	}
}

// slog's own conformance tests for a handler, but for what json changes:
// the message's key, and the level's, which has a sibling.
func TestLogHandlerJSONConforms(t *testing.T) {
	parallel(t)
	var b bytes.Buffer
	h := newLogHandler(&b, slog.LevelInfo, "json")
	err := slogtest.TestHandler(h, func() []map[string]any {
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
			m := map[string]any{}
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatal(err)
			}
			// Back to slog's own names, which the test looks for.
			m["msg"] = m["message"]
			delete(m, "message")
			delete(m, "severity")
			out = append(out, m)
		}
		return out
	})
	if err != nil {
		t.Error(err)
	}
}

func TestLogFormatIsRefused(t *testing.T) {
	parallel(t)
	rules := write(t, "rules.yaml", "groups: []\n")
	for _, c := range []struct {
		args []string
		cmd  string
	}{
		{[]string{"serve", "--prometheus", "http://127.0.0.1:1", "--rules", rules, "--log-format", "yaml"}, "serve"},
		{[]string{"serve", "--prometheus", "http://127.0.0.1:1", "--rules", rules, "--log-format="}, "serve"},
		{append([]string{"hooks"}, hooksArgs(t, t.TempDir(), "--log-format", "JSON")...), "hooks"},
		{append([]string{"hooks"}, hooksArgs(t, t.TempDir(), "--log-format=")...), "hooks"},
	} {
		var out, errs bytes.Buffer
		code := run(c.args, &out, &errs)
		if code != 2 || !strings.Contains(errs.String(), "--log-format") || !strings.Contains(errs.String(), "text or json") {
			t.Errorf("%s %v: exit %d: %s", c.cmd, c.args[len(c.args)-1], code, errs.String())
		}
	}
	for _, usage := range []string{serveUsage, hooksUsage} {
		if !strings.Contains(usage, "--log-format FORMAT") {
			t.Error("a usage doesn't say --log-format")
		}
	}
	// text and json are taken, by serve's reader, which lapilli preflight uses.
	for _, f := range []string{"text", "json"} {
		st, err := readServe([]string{"--prometheus", "http://127.0.0.1:1", "--rules", rules, "--log-format", f}, true)
		if err != nil || st.logFormat != f {
			t.Errorf("%s: %q, %v", f, st.logFormat, err)
		}
	}
	if st, err := readServe([]string{"--prometheus", "http://127.0.0.1:1", "--rules", rules}, true); err != nil || st.logFormat != "text" {
		t.Errorf("by default: %q, %v", st.logFormat, err)
	}
}

// serve writes its log as JSON lines with --log-format json, and text without it;
// what it writes before the log is up is text either way.
func TestServeLogFormat(t *testing.T) {
	parallel(t)
	rules := write(t, "rules.yaml", "groups: []\n")
	token := write(t, "token", "glsa_viewer\n")
	// A ledger that can't be made stops serve after its first line of log.
	notDir := write(t, "file", "x")
	args := func(more ...string) []string {
		return append([]string{"serve", "--prometheus", "http://127.0.0.1:1", "--rules", rules, "--check-grafana", "http://127.0.0.1:1", "--grafana-token-file", token,
			"--ledger", filepath.Join(notDir, "ledger")}, more...)
	}
	var out, text bytes.Buffer
	if code := run(args(), &out, &text); code != 1 || !strings.Contains(text.String(), "level=WARN msg=\"--check-grafana is plain http") {
		t.Fatalf("text: exit %d: %s", code, text.String())
	}
	var js bytes.Buffer
	if code := run(args("--log-format=json"), &out, &js); code != 1 {
		t.Fatalf("json: exit %d: %s", code, js.String())
	}
	lines := strings.Split(strings.TrimSuffix(js.String(), "\n"), "\n")
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &m); err != nil {
		t.Fatalf("the first line isn't JSON: %q", lines[0])
	}
	if m["level"] != "WARN" || m["severity"] != "WARNING" || !strings.HasPrefix(m["message"].(string), "--check-grafana is plain http") {
		t.Errorf("%v", m)
	}
	// The failure to start comes after, as it always was.
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "lapilli serve: ") {
		t.Errorf("the failure to start: %q", last)
	}
}

// hooks writes JSON lines on stderr with --log-format json.
func TestHooksLogFormatJSON(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	log := &logBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan net.Addr, 1)
	exit := make(chan int, 1)
	args := hooksArgs(t, dir, "--log-format", "json", "--listen", "127.0.0.1:0", "--wakes-listen", "127.0.0.1:0")
	go func() {
		exit <- hooksOn(args, &hooksWith{ctx: ctx, listening: func(d, _, _ net.Addr) { got <- d }}, io.Discard, log)
	}()
	<-got
	cancel()
	if code := <-exit; code != 0 {
		t.Fatalf("exit %d: %s", code, log)
	}
	line := strings.TrimSpace(strings.SplitN(log.String(), "\n", 2)[0])
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("not JSON: %q", line)
	}
	if m["level"] != "INFO" || m["severity"] != "INFO" || m["message"] != "lapilli hooks listening" || m["host"] != "github" {
		t.Errorf("%v", m)
	}
	if got, want := strings.Join(keysOf(t, line), ","), "time,level,severity,message,host"; !strings.HasPrefix(got, want) {
		t.Errorf("keys %s", got)
	}
}
