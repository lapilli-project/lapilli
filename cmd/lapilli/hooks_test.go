package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"lapilli.dev/internal/hooks"
)

var (
	hooksClock = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	whSecret   = "wh-secret-0123456789abcdef0123456789abcdef"
	slSecret   = "slack-signing-8f742231b10e8888abcd99yyyzzz85a5"
	mmSecret   = "mattermost-token-0123456789abcdef0123456789"
	tmKey      = bytes.Repeat([]byte{9}, 32)
	tmSecret   = base64.StdEncoding.EncodeToString(tmKey)
	azSecret   = "hooks:0123456789abcdef0123456789abcdef0123"
	allSecrets = []string{whSecret, slSecret, mmSecret, tmSecret, azSecret}
)

const reposJSON = `{"repositories":[
  {"repository":"example/rules","id":4242,"PATHS":"alerts","QUEUES":"main"},
  {"repository":"example/other","id":77,"PATHS":"alerts"}]}`

// logBuf is a log that is safe to read while it is written, and tells when
// a line has a word in it.
type logBuf struct {
	mu    sync.Mutex
	b     bytes.Buffer
	wait  string
	ready chan struct{}
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.b.Write(p)
	if l.ready != nil && strings.Contains(l.b.String(), l.wait) {
		close(l.ready)
		l.ready = nil
	}
	return n, err
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// until gives a channel that closes when the log holds s.
func (l *logBuf) until(s string) <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := make(chan struct{})
	if strings.Contains(l.b.String(), s) {
		close(c)
		return c
	}
	l.wait, l.ready = s, c
	return c
}

type bell struct {
	d     *doorbell
	h     http.Handler
	log   *logBuf
	dir   string
	clock *time.Time
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func newBell(t *testing.T, mod func(*hooksConfig)) *bell {
	t.Helper()
	dir := t.TempDir()
	cfg := hooksConfig{host: "github", repositories: writeFile(t, dir, "repositories.json", reposJSON), secretFile: writeFile(t, dir, "secret", whSecret+"\n"),
		listen: ":0", wakesListen: "127.0.0.1:0", chatRate: 5,
		slackFile: writeFile(t, dir, "slack", slSecret), mattermostFile: writeFile(t, dir, "mm", mmSecret), teamsFile: writeFile(t, dir, "teams", tmSecret+"\n"),
		externalURL: "https://lapilli.example.com"}
	if mod != nil {
		mod(&cfg)
	}
	d, err := newDoorbell(cfg)
	if err != nil {
		t.Fatal(err)
	}
	l := &logBuf{}
	d.log = slogTo(l)
	now := hooksClock
	d.now = func() time.Time { return now }
	return &bell{d: d, h: d.handler(), log: l, dir: dir, clock: &now}
}

func (b *bell) do(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, r)
	return rec
}

func (b *bell) wakes() string {
	rec := httptest.NewRecorder()
	b.d.wakes.ServeHTTP(rec, httptest.NewRequest("GET", "/wakes", nil))
	return rec.Body.String()
}

func hexHMAC(key, msg string) string {
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(msg))
	return hex.EncodeToString(h.Sum(nil))
}

func ghDelivery(secret, event, action string, id int, head int) *http.Request {
	body := fmt.Sprintf(`{"action":%q,"repository":{"id":%d},"pull_request":{"head":{"repo":{"id":%d}}}}`, action, id, head)
	r := httptest.NewRequest("POST", "/v1/hooks", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-GitHub-Event", event)
	r.Header.Set("X-GitHub-Delivery", "d-1")
	r.Header.Set("X-Hub-Signature-256", "sha256="+hexHMAC(secret, body))
	return r
}

func TestADeliveryOfAWatchedRepositoryWakesItAndIsAnswered202(t *testing.T) {
	b := newBell(t, nil)
	rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242))
	if rec.Code != 202 || rec.Body.Len() != 0 {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if got := b.wakes(); got != "4242\n" {
		t.Errorf("wakes %q", got)
	}
	if !strings.Contains(b.log.String(), "a wake kept") || !strings.Contains(b.log.String(), "repository=4242") || !strings.Contains(b.log.String(), "delivery_header=d-1") || strings.Contains(b.log.String(), " delivery=") {
		t.Errorf("log: %s", b.log)
	}
	// Twice: waiting already, kept once.
	b.do(ghDelivery(whSecret, "pull_request", "synchronize", 4242, 4242))
	b.do(ghDelivery(whSecret, "pull_request", "synchronize", 4242, 4242))
	if got := b.wakes(); got != "4242\n" {
		t.Errorf("wakes %q", got)
	}
}

func TestVerifiedButNotTakenIsAnswered202AndWakesNothing(t *testing.T) {
	b := newBell(t, nil)
	for name, r := range map[string]*http.Request{
		"a repository not in the file": ghDelivery(whSecret, "pull_request", "opened", 5, 5),
		"a fork's":                     ghDelivery(whSecret, "pull_request", "opened", 4242, 9),
		"a kind not taken":             ghDelivery(whSecret, "issues", "opened", 4242, 4242),
		"closed":                       ghDelivery(whSecret, "pull_request", "closed", 4242, 4242),
		"a merge group, no QUEUES":     ghDelivery(whSecret, "merge_group", "checks_requested", 77, 77),
	} {
		if rec := b.do(r); rec.Code != 202 || rec.Body.Len() != 0 {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body.String())
		}
	}
	if got := b.wakes(); got != "" {
		t.Errorf("wakes %q", got)
	}
	// A merge group wakes an entry with QUEUES.
	if rec := b.do(ghDelivery(whSecret, "merge_group", "checks_requested", 4242, 4242)); rec.Code != 202 {
		t.Fatalf("%d", rec.Code)
	}
	if got := b.wakes(); got != "4242\n" {
		t.Errorf("a merge group's wake: %q", got)
	}
	m := b.metrics(t)
	for _, want := range []string{`lapilli_hooks_deliveries_total{result="taken"} 1`, `lapilli_hooks_deliveries_total{result="ignored"} 5`} {
		if !strings.Contains(m, want) {
			t.Errorf("metrics lack %s:\n%s", want, m)
		}
	}
	// A body that isn't JSON, verified.
	body := "not json"
	r := httptest.NewRequest("POST", "/v1/hooks", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Hub-Signature-256", "sha256="+hexHMAC(whSecret, body))
	if rec := b.do(r); rec.Code != 202 {
		t.Errorf("a body that isn't JSON: %d", rec.Code)
	}
}

func (b *bell) metrics(t *testing.T) string {
	t.Helper()
	rec := httptest.NewRecorder()
	b.d.metricsHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	return rec.Body.String()
}

func TestARefusalIs401WithNothingInItWhateverCheckFailed(t *testing.T) {
	b := newBell(t, nil)
	good := ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)
	bad := map[string]*http.Request{
		"another secret": ghDelivery("another-secret-another-secret-12345", "pull_request", "opened", 4242, 4242),
	}
	noSig := ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)
	noSig.Header.Del("X-Hub-Signature-256")
	bad["no signature"] = noSig
	short := ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)
	short.Header.Set("X-Hub-Signature-256", "sha256=abc")
	bad["a short one"] = short
	var first []byte
	for name, r := range bad {
		rec := b.do(r)
		if rec.Code != 401 || rec.Body.Len() != 0 {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body.String())
		}
		if first == nil {
			first = rec.Body.Bytes()
		}
		if len(rec.Header()) != 0 && rec.Header().Get("Content-Type") != "" {
			t.Errorf("%s: headers %v", name, rec.Header())
		}
	}
	if rec := b.do(good); rec.Code != 202 {
		t.Errorf("the good one: %d", rec.Code)
	}
	// A secret file that can't be read is a 401 too: nothing is said of why.
	if err := os.Remove(filepath.Join(b.dir, "secret")); err != nil {
		t.Fatal(err)
	}
	if rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)); rec.Code != 401 || rec.Body.Len() != 0 {
		t.Errorf("no secret file: %d %q", rec.Code, rec.Body.String())
	}
}

func TestASecretFileRewrittenBetweenTwoRequestsIsTakenBySecond(t *testing.T) {
	b := newBell(t, nil)
	next := "rotated-secret-0123456789abcdef0123456789abcd"
	if rec := b.do(ghDelivery(next, "pull_request", "opened", 4242, 4242)); rec.Code != 401 {
		t.Fatalf("before: %d", rec.Code)
	}
	writeFile(t, b.dir, "secret", next+"\n")
	if rec := b.do(ghDelivery(next, "pull_request", "opened", 4242, 4242)); rec.Code != 202 {
		t.Errorf("after: %d", rec.Code)
	}
	if rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)); rec.Code != 401 {
		t.Errorf("the old one: %d", rec.Code)
	}
	// A secret that went under 32 bytes is no secret.
	writeFile(t, b.dir, "secret", "short")
	if rec := b.do(ghDelivery("short", "pull_request", "opened", 4242, 4242)); rec.Code != 401 {
		t.Errorf("a short secret: %d", rec.Code)
	}
}

func TestOneLineBreakAtTheEndOfASecretIsTakenOff(t *testing.T) {
	b := newBell(t, nil)
	writeFile(t, b.dir, "secret", whSecret+"\r\n")
	if rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)); rec.Code != 202 {
		t.Errorf("a CRLF: %d", rec.Code)
	}
	writeFile(t, b.dir, "secret", whSecret+"\n\n")
	if rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)); rec.Code != 401 {
		t.Errorf("two line breaks: %d", rec.Code)
	}
}

func TestPortRulesBeforeAnyCheck(t *testing.T) {
	b := newBell(t, func(c *hooksConfig) { c.slackFile, c.mattermostFile, c.teamsFile = "", "", "" })
	for _, tc := range []struct {
		name string
		r    *http.Request
		code int
	}{
		{"another method", httptest.NewRequest("GET", "/v1/hooks", nil), 405},
		{"another path", httptest.NewRequest("POST", "/v1/hook", nil), 404},
		{"a chat route not enabled", httptest.NewRequest("POST", "/v1/chat/slack", nil), 404},
		{"the wakes on the deliveries' port", httptest.NewRequest("GET", "/wakes", nil), 404},
	} {
		if rec := b.do(tc.r); rec.Code != tc.code {
			t.Errorf("%s: %d, want %d", tc.name, rec.Code, tc.code)
		}
	}
	r := ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)
	r.Header.Set("Origin", "https://evil.example")
	if rec := b.do(r); rec.Code != 403 {
		t.Errorf("an Origin: %d", rec.Code)
	}
	r = ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rec := b.do(r); rec.Code != 415 {
		t.Errorf("a form: %d", rec.Code)
	}
	r = ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	if rec := b.do(r); rec.Code != 202 {
		t.Errorf("json with a charset: %d", rec.Code)
	}
	if got := b.wakes(); got != "4242\n" {
		t.Errorf("wakes %q", got)
	}
}

func TestABodyPastAMebibyteIs202AndCountedNotUsed(t *testing.T) {
	b := newBell(t, nil)
	body := strings.Repeat("x", 1<<20+1)
	r := httptest.NewRequest("POST", "/v1/hooks", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Hub-Signature-256", "sha256="+hexHMAC(whSecret, body))
	if rec := b.do(r); rec.Code != 202 || rec.Body.Len() != 0 {
		t.Errorf("%d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(b.metrics(t), `lapilli_hooks_deliveries_total{result="too_large"} 1`) || b.wakes() != "" {
		t.Errorf("not counted, or a wake kept:\n%s", b.metrics(t))
	}
}

// startedBody tells when its first read begins, and holds there until let go.
type startedBody struct {
	started chan struct{}
	pr      *io.PipeReader
	once    sync.Once
}

func (s *startedBody) Read(p []byte) (int, error) {
	s.once.Do(func() { close(s.started) })
	return s.pr.Read(p)
}
func (s *startedBody) Close() error { return nil }

// held is a request whose body blocks until the writer is closed, which has
// taken its place once started is closed.
type held struct {
	pw      *io.PipeWriter
	started chan struct{}
	done    chan int
}

func (b *bell) hold(mk func(body io.Reader) *http.Request) *held {
	pr, pw := io.Pipe()
	sb := &startedBody{started: make(chan struct{}), pr: pr}
	h := &held{pw: pw, started: sb.started, done: make(chan int, 1)}
	r := mk(sb)
	go func() { h.done <- b.do(r).Code }()
	return h
}

func holdDelivery(secret string) func(io.Reader) *http.Request {
	return func(body io.Reader) *http.Request {
		r := httptest.NewRequest("POST", "/v1/hooks", body)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Hub-Signature-256", "sha256="+hexHMAC(secret, "x"))
		return r
	}
}

func holdChat(body io.Reader) *http.Request {
	r := httptest.NewRequest("POST", "/v1/chat/teams", body)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "HMAC "+base64.StdEncoding.EncodeToString(make([]byte, 32)))
	return r
}

func (b *bell) holdN(n int, mk func(io.Reader) *http.Request) (release func()) {
	var hs []*held
	for i := 0; i < n; i++ {
		hs = append(hs, b.hold(mk))
	}
	for _, h := range hs {
		<-h.started
	}
	return func() {
		for _, h := range hs {
			h.pw.Close()
		}
		for _, h := range hs {
			<-h.done
		}
	}
}

// A fifth delivery at once finds no place: it is dropped and answered 202
// (a refusal counts toward a host switching the webhook off), counted busy;
// the watch's round finds what it missed. Chat has places of its own.
func TestAFifthDeliveryAtOnceIs202AndCountedBusyAndChatHasPlacesOfItsOwn(t *testing.T) {
	b := newBell(t, nil)
	release := b.holdN(bodiesAtOnce, holdDelivery(whSecret))
	rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242))
	if rec.Code != 202 || rec.Body.Len() != 0 || b.wakes() != "" {
		t.Errorf("a fifth delivery: %d %q, wakes %q", rec.Code, rec.Body.String(), b.wakes())
	}
	if !strings.Contains(b.metrics(t), `lapilli_hooks_deliveries_total{result="busy"} 1`) {
		t.Errorf("busy not counted:\n%s", b.metrics(t))
	}
	// Four deliveries read, chat is answered all the same.
	if rec := b.do(slackAsk(t, "rule x", *b.clock)); rec.Code != 200 || !strings.Contains(textOf(t, rec), "rules/x") {
		t.Errorf("a chat request while the deliveries' places are taken: %d %s", rec.Code, rec.Body.String())
	}
	release()
	if rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)); rec.Code != 202 || b.wakes() != "4242\n" {
		t.Errorf("after: %d, wakes %q", rec.Code, b.wakes())
	}
}

// A chat request that finds no place is answered 200 with the fixed busy
// answer in the tool's own form (the tool shows the asker a line, where a 503
// it shows as an error), and counted in chat_busy alone.
func TestAFifthChatRequestAtOnceIsTheBusyAnswerCountedInItsOwnMetricAndDeliveriesAreNotRefused(t *testing.T) {
	b := newBell(t, nil)
	release := b.holdN(bodiesAtOnce, holdChat)
	rec := b.do(slackAsk(t, "rule x", *b.clock))
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || string(hooks.Busy().Slack()) != rec.Body.String() ||
		!strings.Contains(textOf(t, rec), "busy") {
		t.Errorf("a fifth chat request: %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	m := b.metrics(t)
	if !strings.Contains(m, `lapilli_hooks_chat_busy_total{tool="slack"} 1`) || !strings.Contains(m, `lapilli_hooks_deliveries_total{result="busy"} 0`) {
		t.Errorf("chat busy not counted apart:\n%s", m)
	}
	// Four chat bodies read, a delivery is taken.
	if rec := b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)); rec.Code != 202 || b.wakes() != "4242\n" {
		t.Errorf("a delivery while the chat's places are taken: %d, wakes %q", rec.Code, b.wakes())
	}
	release()
}

// Azure DevOps retries a 503 and counts it as transient, and puts a
// subscription on probation on another answer that isn't 2xx: it keeps the
// 503 for a delivery that found no place, and for a body past 1 MiB.
func TestAzureDevOpsIsAnswered503WhereTheOthersAre202(t *testing.T) {
	dir := t.TempDir()
	repos := writeFile(t, dir, "r.json", `{"repositories":[{"repository":"rules","project":"team-a","id":"3f1c2d4e-0000-4000-8000-00000000abcd"}]}`)
	b := newBell(t, func(c *hooksConfig) {
		c.host, c.repositories, c.secretFile, c.webURL = "azure-devops", repos, writeFile(t, dir, "az", azSecret), "https://dev.azure.com/example"
	})
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(azSecret))
	mk := func(body io.Reader) *http.Request {
		r := httptest.NewRequest("POST", "/v1/hooks", body)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", auth)
		return r
	}
	release := b.holdN(bodiesAtOnce, mk)
	rec := b.do(mk(strings.NewReader("{}")))
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "1" {
		t.Errorf("a delivery that found no place: %d %v", rec.Code, rec.Header())
	}
	release()
	rec = b.do(mk(strings.NewReader(strings.Repeat("x", 1<<20+1))))
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "1" {
		t.Errorf("a body past 1 MiB: %d %v", rec.Code, rec.Header())
	}
	if m := b.metrics(t); !strings.Contains(m, `{result="busy"} 1`) || !strings.Contains(m, `{result="too_large"} 1`) {
		t.Errorf("not counted:\n%s", m)
	}
}

func TestNoSecretIsInALogAnAnswerOrAnError(t *testing.T) {
	b := newBell(t, nil)
	var all strings.Builder
	for _, r := range []*http.Request{
		ghDelivery(whSecret, "pull_request", "opened", 4242, 4242),
		ghDelivery("another-secret-another-secret-12345", "pull_request", "opened", 4242, 4242),
		slackAsk(t, "backtest https://github.com/example/rules/pull/4", *b.clock),
		mattermostAsk("rule x", "wrong"),
		teamsAsk(t, "<at>x</at> rule x"),
	} {
		rec := b.do(r)
		all.WriteString(rec.Body.String())
		for k, v := range rec.Header() {
			all.WriteString(k + strings.Join(v, ","))
		}
	}
	all.WriteString(b.log.String())
	all.WriteString(b.metrics(t))
	// And the flags' errors.
	var out, errb bytes.Buffer
	for _, args := range [][]string{
		{"--host", "github", "--repositories", b.d.cfg.repositories, "--secret-file", writeFile(t, b.dir, "short", "tooshort")},
		{"--host", "azure-devops", "--repositories", b.d.cfg.repositories, "--secret-file", b.d.cfg.secretFile},
		{"--host", "github", "--repositories", writeFile(t, b.dir, "bad.json", `{"repositories":[{"repository":"a/b","id":"`+whSecret+`"}]}`), "--secret-file", b.d.cfg.secretFile},
	} {
		hooksOn(args, nil, &out, &errb)
	}
	all.WriteString(errb.String())
	for _, s := range append(allSecrets, "tooshort") {
		if strings.Contains(all.String(), s) {
			t.Errorf("%q is in what was written", s)
		}
	}
	if errb.Len() == 0 {
		t.Errorf("no error was written")
	}
}

func TestRefusalsAreLoggedOnceAMinuteForEachKindWithTheirCount(t *testing.T) {
	b := newBell(t, nil)
	refuse := func() { b.do(ghDelivery("another-secret-another-secret-12345", "pull_request", "opened", 4242, 4242)) }
	refuse()
	refuse()
	refuse()
	if n := strings.Count(b.log.String(), "not verified"); n != 1 {
		t.Fatalf("%d lines of 3 refusals: %s", n, b.log)
	}
	*b.clock = b.clock.Add(59 * time.Second)
	refuse()
	if n := strings.Count(b.log.String(), "not verified"); n != 1 {
		t.Errorf("%d lines at 59 seconds", n)
	}
	*b.clock = b.clock.Add(time.Second)
	refuse()
	if n := strings.Count(b.log.String(), "not verified"); n != 2 || !strings.Contains(b.log.String(), "count=4") {
		t.Errorf("%d lines at 60 seconds: %s", n, b.log)
	}
}

func slackAsk(t *testing.T, text string, now time.Time) *http.Request {
	t.Helper()
	form := url.Values{"text": {text}, "team_id": {"T1"}, "user_id": {"U1"}}
	return slackFor(form, now, slSecret)
}

func slackFor(form url.Values, now time.Time, secret string) *http.Request {
	body := form.Encode()
	ts := fmt.Sprint(now.Unix())
	r := httptest.NewRequest("POST", "/v1/chat/slack", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Slack-Request-Timestamp", ts)
	r.Header.Set("X-Slack-Signature", "v0="+hexHMAC(secret, "v0:"+ts+":"+body))
	return r
}

func mattermostAsk(text, token string) *http.Request {
	form := url.Values{"text": {text}, "user_id": {"mm1"}}
	r := httptest.NewRequest("POST", "/v1/chat/mattermost", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token == "" {
		token = mmSecret
	}
	r.Header.Set("Authorization", "Token "+token)
	return r
}

func teamsAsk(t *testing.T, text string) *http.Request {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"type": "message", "text": text, "from": map[string]string{"id": "29:abc"}})
	r := httptest.NewRequest("POST", "/v1/chat/teams", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	h := hmac.New(sha256.New, tmKey)
	h.Write(body)
	r.Header.Set("Authorization", "HMAC "+base64.StdEncoding.EncodeToString(h.Sum(nil)))
	return r
}

func textOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("%v: %q", err, rec.Body.String())
	}
	return m["text"]
}

func TestTheChatCommandOnEachToolWakesAWatchedRepositoryAndAnswersTheSame(t *testing.T) {
	link := "https://github.com/example/rules/pull/42"
	for _, tool := range []struct {
		name string
		ask  func(b *bell, text string) *http.Request
	}{
		{"slack", func(b *bell, text string) *http.Request { return slackAsk(t, text, *b.clock) }},
		{"mattermost", func(b *bell, text string) *http.Request { return mattermostAsk(text, "") }},
		{"teams", func(b *bell, text string) *http.Request { return teamsAsk(t, "<at>Lapilli</at> "+text) }},
	} {
		b := newBell(t, nil)
		watched := b.do(tool.ask(b, "backtest "+link))
		if watched.Code != 200 || !strings.Contains(textOf(t, watched), "pull request #42's repository") {
			t.Fatalf("%s: %d %s", tool.name, watched.Code, watched.Body)
		}
		if got := b.wakes(); got != "4242\n" {
			t.Errorf("%s: wakes %q", tool.name, got)
		}
		*b.clock = b.clock.Add(time.Minute)
		unwatched := b.do(tool.ask(b, "backtest https://github.com/example/nobody/pull/42"))
		if !bytes.Equal(watched.Body.Bytes(), unwatched.Body.Bytes()) {
			t.Errorf("%s: a watched and an unwatched repository are answered differently:\n%s\n%s", tool.name, watched.Body, unwatched.Body)
		}
		if got := b.wakes(); got != "" {
			t.Errorf("%s: an unwatched link woke %q", tool.name, got)
		}
		*b.clock = b.clock.Add(time.Minute)
		rule := textOf(t, b.do(tool.ask(b, "rule checkout_errors")))
		if !strings.Contains(rule, "https://lapilli.example.com/rules/checkout_errors") {
			t.Errorf("%s: %q", tool.name, rule)
		}
		*b.clock = b.clock.Add(time.Minute)
		search := textOf(t, b.do(tool.ask(b, "rule has/slash")))
		if !strings.Contains(search, "https://lapilli.example.com/search") || strings.Contains(search, "slash") {
			t.Errorf("%s: %q", tool.name, search)
		}
		if got := textOf(t, b.do(tool.ask(b, "help"))); !strings.Contains(got, "https://github.com/OWNER/REPO/pull/N") {
			t.Errorf("%s: help %q", tool.name, got)
		}
		if !strings.Contains(b.log.String(), "a chat answer") || !strings.Contains(b.log.String(), "tool="+tool.name) {
			t.Errorf("%s: log %s", tool.name, b.log)
		}
	}
}

func TestEachToolsAnswerIsOfItsFormAndShownToTheAskerWhereTheToolAllows(t *testing.T) {
	b := newBell(t, nil)
	for _, tool := range []struct {
		r    *http.Request
		want map[string]string
	}{
		{slackAsk(t, "rule x", *b.clock), map[string]string{"response_type": "ephemeral"}},
		{mattermostAsk("rule x", ""), map[string]string{"response_type": "ephemeral"}},
		{teamsAsk(t, "rule x"), map[string]string{"type": "message"}},
	} {
		rec := b.do(tool.r)
		var m map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		for k, v := range tool.want {
			if m[k] != v {
				t.Errorf("%s: %s = %q, want %q", tool.r.URL.Path, k, m[k], v)
			}
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" || rec.Body.Len() > 4096 {
			t.Errorf("%s: %s, %d bytes", tool.r.URL.Path, ct, rec.Body.Len())
		}
		*b.clock = b.clock.Add(time.Minute)
	}
}

func TestSlackSSLCheckIsAnEmpty200AndAnUnsignedOneIsRefused(t *testing.T) {
	b := newBell(t, nil)
	rec := b.do(slackFor(url.Values{"ssl_check": {"1"}}, *b.clock, slSecret))
	if rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("%d %q", rec.Code, rec.Body.String())
	}
	r := httptest.NewRequest("POST", "/v1/chat/slack", strings.NewReader("ssl_check=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rec := b.do(r); rec.Code != 401 {
		t.Errorf("unsigned: %d", rec.Code)
	}
}

func TestChatProofsAreChecked(t *testing.T) {
	b := newBell(t, nil)
	if rec := b.do(slackFor(url.Values{"text": {"rule x"}}, *b.clock, "another-secret-another-secret-123456")); rec.Code != 401 || rec.Body.Len() != 0 {
		t.Errorf("slack, another secret: %d %q", rec.Code, rec.Body)
	}
	for _, off := range []int{301, -301} {
		if rec := b.do(slackAsk(t, "rule x", b.clock.Add(time.Duration(off)*time.Second))); rec.Code != 401 {
			t.Errorf("slack, %d s off: %d", off, rec.Code)
		}
	}
	for _, off := range []int{300, -300} {
		if rec := b.do(slackAsk(t, "rule x", b.clock.Add(time.Duration(off)*time.Second))); rec.Code != 200 {
			t.Errorf("slack, %d s off: %d", off, rec.Code)
		}
		*b.clock = b.clock.Add(time.Minute)
	}
	// Mattermost's token wrong: nothing of the body read.
	cb := &countedBody{r: strings.NewReader("text=rule+x")}
	r := httptest.NewRequest("POST", "/v1/chat/mattermost", cb)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Token wrong")
	if rec := b.do(r); rec.Code != 401 || cb.n != 0 {
		t.Errorf("mattermost: %d, read %d", rec.Code, cb.n)
	}
	// Teams' key used as the token as it is.
	body := `{"text":"rule x"}`
	h := hmac.New(sha256.New, []byte(tmSecret))
	h.Write([]byte(body))
	r = httptest.NewRequest("POST", "/v1/chat/teams", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "HMAC "+base64.StdEncoding.EncodeToString(h.Sum(nil)))
	if rec := b.do(r); rec.Code != 401 {
		t.Errorf("teams, the token as it is: %d", rec.Code)
	}
	if !strings.Contains(b.metrics(t), `lapilli_hooks_chat_refused_total{tool="slack"} 3`) {
		t.Errorf("refusals not counted:\n%s", b.metrics(t))
	}
	// The wrong content type, and a body past 64 KiB.
	r = slackAsk(t, "rule x", *b.clock)
	r.Header.Set("Content-Type", "application/json")
	if rec := b.do(r); rec.Code != 415 {
		t.Errorf("slack as json: %d", rec.Code)
	}
	big := url.Values{"text": {strings.Repeat("a", 70000)}}
	if rec := b.do(slackFor(big, *b.clock, slSecret)); rec.Code != 413 {
		t.Errorf("a body past 64 KiB: %d", rec.Code)
	}
}

type countedBody struct {
	r io.Reader
	n int
}

func (c *countedBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestChatRatesByTheClockGivenAndBusyAnswersCounted(t *testing.T) {
	b := newBell(t, func(c *hooksConfig) { c.chatRate = 2 })
	busyAnswers := 0
	for i := 0; i < 8; i++ {
		form := url.Values{"text": {"rule x"}, "team_id": {"T1"}, "user_id": {fmt.Sprintf("U%d", i)}}
		rec := b.do(slackFor(form, *b.clock, slSecret))
		if rec.Code != 200 {
			t.Fatalf("%d", rec.Code)
		}
		if strings.Contains(textOf(t, rec), "busy") {
			busyAnswers++
		}
	}
	if busyAnswers != 4 {
		t.Errorf("%d busy answers of 8 at once with a rate of 2, want 4 (burst of 4)", busyAnswers)
	}
	if !strings.Contains(b.metrics(t), `lapilli_hooks_chat_answers_total{tool="slack",answer="busy"} 4`) {
		t.Errorf("busy answers not counted:\n%s", b.metrics(t))
	}
	// A user: once a second, three at once.
	*b.clock = b.clock.Add(time.Hour)
	b2 := newBell(t, func(c *hooksConfig) { c.chatRate = 50 })
	busyAnswers = 0
	for i := 0; i < 5; i++ {
		if strings.Contains(textOf(t, b2.do(slackAsk(t, "rule x", *b2.clock))), "busy") {
			busyAnswers++
		}
	}
	if busyAnswers != 2 {
		t.Errorf("a user's busy answers: %d of 5, want 2", busyAnswers)
	}
	*b2.clock = b2.clock.Add(time.Second)
	if strings.Contains(textOf(t, b2.do(slackAsk(t, "rule x", *b2.clock))), "busy") {
		t.Errorf("a second later, still busy")
	}
}

func TestAChatWakeIsAWakeTheWatchTakesOnceIn10Seconds(t *testing.T) {
	b := newBell(t, nil)
	b.do(slackAsk(t, "backtest https://github.com/example/rules/pull/1", *b.clock))
	b.do(mattermostAsk("backtest https://github.com/example/rules/pull/2", ""))
	b.do(ghDelivery(whSecret, "pull_request", "opened", 4242, 4242))
	if got := b.wakes(); got != "4242\n" {
		t.Errorf("wakes %q", got)
	}
}

func hooksArgs(t *testing.T, dir string, extra ...string) []string {
	t.Helper()
	return append([]string{"--host", "github", "--repositories", writeFile(t, dir, "repositories.json", reposJSON), "--secret-file", writeFile(t, dir, "secret", whSecret)}, extra...)
}

func TestHooksFlagsAreRefusedAsDocumented(t *testing.T) {
	dir := t.TempDir()
	short := writeFile(t, dir, "short", strings.Repeat("a", 31))
	ok := writeFile(t, dir, "ok", strings.Repeat("a", 40))
	big := writeFile(t, dir, "big", strings.Repeat("a", 4097))
	notB64 := writeFile(t, dir, "nb64", strings.Repeat("!", 40))
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"nothing":                       {nil, "--host, --repositories and --secret-file are needed"},
		"an unknown host":               {hooksArgs(t, dir, "--host", "svn"), "--host svn"},
		"an unknown option":             {hooksArgs(t, dir, "--frobnicate"), "unknown option"},
		"a value missing":               {[]string{"--host"}, "needs a value"},
		"a secret under 32 bytes":       {hooksArgs(t, dir, "--secret-file", short), "--secret-file"},
		"a secret past 4 KiB":           {hooksArgs(t, dir, "--secret-file", big), "--secret-file"},
		"a secret that isn't there":     {hooksArgs(t, dir, "--secret-file", filepath.Join(dir, "none")), "--secret-file"},
		"an authorization for github":   {hooksArgs(t, dir, "--authorization-file", ok), "gitea alone"},
		"gitlab's signing token short":  {hooksArgs(t, dir, "--host", "gitlab", "--secret-file", writeFile(t, dir, "wh", "whsec_"+base64.StdEncoding.EncodeToString(make([]byte, 8))+strings.Repeat("A", 40))), "signing token"},
		"azure without a user":          {hooksArgs(t, dir, "--host", "azure-devops", "--secret-file", ok), "USER:PASSWORD"},
		"a chat tool, no external URL":  {hooksArgs(t, dir, "--slack-signing-secret-file", ok), "--external-url is needed"},
		"an external URL with a path":   {hooksArgs(t, dir, "--slack-signing-secret-file", ok, "--external-url", "https://lapilli.example.com/ui"), "no path"},
		"an external URL over http":     {hooksArgs(t, dir, "--slack-signing-secret-file", ok, "--external-url", "http://lapilli.example.com"), "https"},
		"an external URL with <":        {hooksArgs(t, dir, "--slack-signing-secret-file", ok, "--external-url", "https://lapilli.example.com<x>"), "--external-url"},
		"an external URL with a query":  {hooksArgs(t, dir, "--slack-signing-secret-file", ok, "--external-url", "https://lapilli.example.com?x=1"), "--external-url"},
		"an external URL with a login":  {hooksArgs(t, dir, "--slack-signing-secret-file", ok, "--external-url", "https://u:p@lapilli.example.com"), "--external-url"},
		"gitea chat, no web URL":        {hooksArgs(t, dir, "--host", "gitea", "--teams-token-file", ok, "--external-url", "https://lapilli.example.com"), "--web-url is needed"},
		"azure chat, no web URL":        {hooksArgs(t, dir, "--host", "azure-devops", "--repositories", writeFile(t, dir, "az.json", `{"repositories":[{"repository":"r","project":"p","id":"3f1c2d4e-0000-4000-8000-00000000abcd"}]}`), "--secret-file", writeFile(t, dir, "az", azSecret), "--mattermost-token-file", ok, "--external-url", "https://lapilli.example.com"), "--web-url is needed"},
		"teams token not base64":        {hooksArgs(t, dir, "--teams-token-file", notB64, "--external-url", "https://lapilli.example.com"), "base64"},
		"a chat rate of 0":              {hooksArgs(t, dir, "--chat-rate", "0"), "1 to 50"},
		"a chat rate of 51":             {hooksArgs(t, dir, "--chat-rate=51"), "1 to 50"},
		"a chat rate of x":              {hooksArgs(t, dir, "--chat-rate", "x"), "1 to 50"},
		"one port for two":              {hooksArgs(t, dir, "--listen", ":9000", "--wakes-listen", ":9000"), "three ports"},
		"a listen address without port": {hooksArgs(t, dir, "--listen", "localhost"), "ADDR:PORT"},
		"a repositories file refused":   {[]string{"--host", "github", "--repositories", writeFile(t, dir, "r.json", `{"repositories":[]}`), "--secret-file", ok}, "--repositories"},
	} {
		var out, errb bytes.Buffer
		if code := run(append([]string{"hooks"}, tc.args...), &out, &errb); code != 2 || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%s: exit %d, stderr %q, want 2 and %q", name, code, errb.String(), tc.want)
		}
	}
}

func TestHooksHelp(t *testing.T) {
	for _, args := range [][]string{{"hooks", "-h"}, {"hooks", "--help"}, {"help", "hooks"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 || out.String() != hooksUsage {
			t.Errorf("%v: %d", args, code)
		}
	}
	for _, flag := range []string{"--host", "--repositories", "--secret-file", "--authorization-file", "--listen", "--wakes-listen", "--metrics-listen",
		"--slack-signing-secret-file", "--mattermost-token-file", "--teams-token-file", "--web-url", "--external-url", "--chat-rate"} {
		if !strings.Contains(hooksUsage, flag) {
			t.Errorf("the help doesn't say %s", flag)
		}
	}
}

// The command as a process: three ports, /wakes by HTTP, SIGHUP, and a
// stop by its context.
func TestHooksRunsOnItsPortsAndReadsItsFileAgainOnSIGHUP(t *testing.T) {
	dir := t.TempDir()
	log := &logBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	type addrs struct{ d, w, m net.Addr }
	got := make(chan addrs, 1)
	exit := make(chan int, 1)
	args := hooksArgs(t, dir, "--listen", "127.0.0.1:0", "--wakes-listen", "127.0.0.1:0", "--metrics-listen", "127.0.0.1:0")
	go func() {
		exit <- hooksOn(args, &hooksWith{ctx: ctx, listening: func(d, w, m net.Addr) { got <- addrs{d, w, m} }}, io.Discard, log)
	}()
	a := <-got
	c := &http.Client{Timeout: 10 * time.Second}
	get := func(addr net.Addr, path string) (int, string) {
		resp, err := c.Get("http://" + addr.String() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	deliver := func(id int) int {
		body := fmt.Sprintf(`{"action":"opened","repository":{"id":%d},"pull_request":{"head":{"repo":{"id":%d}}}}`, id, id)
		req, _ := http.NewRequest("POST", "http://"+a.d.String()+"/v1/hooks", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("X-Hub-Signature-256", "sha256="+hexHMAC(whSecret, body))
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code, body := get(a.m, "/healthz"); code != 200 || body != "ok\n" {
		t.Errorf("healthz: %d %q", code, body)
	}
	if code, body := get(a.m, "/metrics"); code != 200 || !strings.Contains(body, "lapilli_hooks_wakes_waiting 0") {
		t.Errorf("metrics: %d %q", code, body)
	}
	if code := deliver(4242); code != 202 {
		t.Errorf("a delivery: %d", code)
	}
	if code, body := get(a.w, "/wakes"); code != 200 || body != "4242\n" {
		t.Errorf("wakes: %d %q", code, body)
	}
	if code, body := get(a.w, "/wakes"); code != 200 || body != "" {
		t.Errorf("wakes again: %d %q", code, body)
	}
	// Not on the other ports.
	if code, _ := get(a.d, "/wakes"); code != 404 {
		t.Errorf("/wakes on the deliveries' port: %d", code)
	}
	if code, _ := get(a.w, "/metrics"); code != 404 {
		t.Errorf("/metrics on the wakes' port: %d", code)
	}
	// Id 5 isn't in the file yet; a file with it, read again on SIGHUP.
	deliver(5)
	if code, body := get(a.w, "/wakes"); code != 200 || body != "" {
		t.Fatalf("an unnamed id woke %q", body)
	}
	writeFile(t, dir, "repositories.json", `{"repositories":[{"repository":"example/new","id":5}]}`)
	read := log.until("the repositories file was read again")
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	<-read
	deliver(5)
	deliver(4242)
	if code, body := get(a.w, "/wakes"); code != 200 || body != "5\n" {
		t.Errorf("after SIGHUP: %d %q", code, body)
	}
	// A file that fails leaves the last one.
	writeFile(t, dir, "repositories.json", `{`)
	kept := log.until("the last one stays")
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	<-kept
	deliver(5)
	if code, body := get(a.w, "/wakes"); code != 200 || body != "5\n" {
		t.Errorf("after a bad file: %d %q", code, body)
	}
	cancel()
	if code := <-exit; code != 0 {
		t.Errorf("exit %d", code)
	}
	for _, s := range allSecrets {
		if strings.Contains(log.String(), s) {
			t.Errorf("%q is in the log", s)
		}
	}
	if !strings.Contains(log.String(), "lapilli hooks listening") {
		t.Errorf("no line at start: %s", log)
	}
}

func TestHooksTheWakesAddressIsLoopbackByDefault(t *testing.T) {
	cfg, _, err := readHooksFlags(nil)
	if err != nil || cfg.wakesListen != "127.0.0.1:8086" || cfg.listen != ":8085" || cfg.metricsListen != "" || cfg.chatRate != 5 {
		t.Errorf("%+v, %v", cfg, err)
	}
}

func slogTo(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
}
