package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Tests of what an attacker's review of the doorbell found (docs/design/hooks.md,
// "After the security review (2026-12-15)"): each decides by what is
// answered and counted, never by how long anything took.

// serveBell serves the bell's handler as lapilli hooks does, with its
// limits, on a real port, so that a body can trickle. bodyWithin is the
// deadline of a body's read once it has a place.
func serveBell(t *testing.T, b *bell, bodyWithin time.Duration) string {
	t.Helper()
	b.d.bodyWithin = bodyWithin
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: b.h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	return ln.Addr().String()
}

// trickle opens n connections, each of a request that says its body is
// 1,000,000 bytes and sends one.
func trickle(t *testing.T, addr string, n int, head string) {
	t.Helper()
	for i := 0; i < n; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		fmt.Fprintf(c, "%sContent-Length: 1000000\r\n\r\n{", head)
	}
}

// places waits until gate holds n places, or until the test is lost:
// polled by state, not bounded by a time the test asserts.
func places(t *testing.T, gate chan struct{}, n int) {
	t.Helper()
	for i := 0; i < 5000; i++ {
		if len(gate) == n {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("the gate holds %d places, wanted %d", len(gate), n)
}

func post(t *testing.T, addr, path string, hdr map[string]string, body string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", "http://"+addr+path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func ghHeaders(body string) map[string]string {
	return map[string]string{"Content-Type": "application/json", "X-GitHub-Event": "pull_request", "X-GitHub-Delivery": "d-1", "X-Hub-Signature-256": "sha256=" + hexHMAC(whSecret, body)}
}

const ghOpened = `{"action":"opened","repository":{"id":4242},"pull_request":{"head":{"repo":{"id":4242}}}}`

// Four trickled bodies, with a well-formed wrong signature, held every
// place for the request's 20 seconds: now a body's read has a deadline of
// its own once it has a place, and the places are free when it passes.
func TestAPlaceIsHeldForTheBodysReadDeadlineAndNoLonger(t *testing.T) {
	b := newBell(t, nil)
	addr := serveBell(t, b, 50*time.Millisecond)
	trickle(t, addr, bodiesAtOnce, "POST /v1/hooks HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nX-Hub-Signature-256: sha256="+strings.Repeat("0", 64)+"\r\n")
	// The four readers end by their deadline (each is counted busy and
	// answered as a delivery dropped: a 400 would count toward GitLab
	// switching the hook off), and a true delivery is then taken.
	for i := 0; i < 5000 && !strings.Contains(b.metrics(t), `{result="busy"} 4`); i++ {
		time.Sleep(2 * time.Millisecond)
	}
	if m := b.metrics(t); !strings.Contains(m, `{result="busy"} 4`) || !strings.Contains(m, `{result="refused"} 0`) {
		t.Fatalf("the four slow bodies didn't end as busy:\n%s", m)
	}
	if code := post(t, addr, "/v1/hooks", ghHeaders(ghOpened), ghOpened); code != 202 || b.wakes() != "4242\n" {
		t.Errorf("a true delivery after the deadline: %d, wakes %q", code, b.wakes())
	}
	if m := b.metrics(t); !strings.Contains(m, `{result="taken"} 1`) || !strings.Contains(m, `{result="busy"} 4`) {
		t.Errorf("counts:\n%s", m)
	}
}

// A body cut by the read deadline is answered as a delivery dropped (202,
// and for Azure DevOps 503 with Retry-After), counted busy: a 400 counts
// toward GitLab switching the hook off, and anyone who reaches the port
// can send a body slowly.
func TestABodyCutByTheReadDeadlineIsAnsweredAsADroppedDelivery(t *testing.T) {
	for _, host := range []string{"gitlab", "azure-devops"} {
		auth := "X-Gitlab-Token: " + whSecret
		var b *bell
		if host == "gitlab" {
			b = newBell(t, func(c *hooksConfig) { c.host = host })
		} else {
			dir := t.TempDir()
			repos := writeFile(t, dir, "r.json", `{"repositories":[{"repository":"rules","project":"team-a","id":"3f1c2d4e-0000-4000-8000-00000000abcd"}]}`)
			b = newBell(t, func(c *hooksConfig) {
				c.host, c.repositories, c.secretFile, c.webURL = host, repos, writeFile(t, dir, "az", azSecret), "https://dev.azure.com/example"
			})
			auth = "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(azSecret))
		}
		addr := serveBell(t, b, 50*time.Millisecond)
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "POST /v1/hooks HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\n%s\r\nContent-Length: 1000000\r\n\r\n{", auth)
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		resp.Body.Close()
		c.Close()
		want := 202
		if host == "azure-devops" {
			want = 503
		}
		if resp.StatusCode != want {
			t.Errorf("%s: a body cut by the read deadline was answered %d, want %d", host, resp.StatusCode, want)
		}
		if m := b.metrics(t); !strings.Contains(m, `{result="busy"} 1`) || !strings.Contains(m, `{result="refused"} 0`) {
			t.Errorf("%s: counts:\n%s", host, m)
		}
	}
}

// While the four places are held by bodies that haven't ended, a true
// delivery is answered 202 (no failure for GitLab to count) and counted
// busy; the watch's round finds the pull request.
func TestWhileFourSlowBodiesHoldTheirPlacesATrueDeliveryIs202AndBusy(t *testing.T) {
	b := newBell(t, nil)
	addr := serveBell(t, b, time.Hour)
	trickle(t, addr, bodiesAtOnce, "POST /v1/hooks HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nX-Hub-Signature-256: sha256="+strings.Repeat("0", 64)+"\r\n")
	places(t, b.d.gate, bodiesAtOnce)
	if code := post(t, addr, "/v1/hooks", ghHeaders(ghOpened), ghOpened); code != 202 {
		t.Errorf("a delivery with the places held: %d", code)
	}
	if m := b.metrics(t); !strings.Contains(m, `{result="busy"} 1`) {
		t.Errorf("busy not counted:\n%s", m)
	}
}

// Chat has places of its own: four slow chat bodies, whose Slack signature is
// read after the body, don't refuse a GitLab delivery whose header token is
// right.
func TestSlowChatBodiesDontRefuseAGitLabDeliveryWithTheRightToken(t *testing.T) {
	b := newBell(t, func(c *hooksConfig) {
		c.host = "gitlab"
		c.repositories = writeFile(t, t.TempDir(), "r.json", `{"repositories":[{"repository":"g/p","id":4242}]}`)
	})
	addr := serveBell(t, b, time.Hour)
	trickle(t, addr, bodiesAtOnce, fmt.Sprintf("POST /v1/chat/slack HTTP/1.1\r\nHost: x\r\nContent-Type: application/x-www-form-urlencoded\r\nX-Slack-Request-Timestamp: %d\r\nX-Slack-Signature: v0=%s\r\n", hooksClock.Unix(), strings.Repeat("0", 64)))
	places(t, b.d.chatGate, bodiesAtOnce)
	body := `{"object_kind":"merge_request","object_attributes":{"action":"update","target_project_id":4242,"source_project_id":4242}}`
	hdr := map[string]string{"Content-Type": "application/json", "X-Gitlab-Event": "Merge Request Hook", "X-Gitlab-Token": whSecret}
	if code := post(t, addr, "/v1/hooks", hdr, body); code != 202 || b.wakes() != "4242\n" {
		t.Errorf("a GitLab delivery with the chat's places held: %d, wakes %q", code, b.wakes())
	}
	if m := b.metrics(t); !strings.Contains(m, `{result="taken"} 1`) || !strings.Contains(m, `{result="busy"} 0`) {
		t.Errorf("counts:\n%s", m)
	}
	// And chat's fifth request is its own busy.
	form := url.Values{"text": {"rule x"}, "team_id": {"T1"}, "user_id": {"U1"}}
	r := slackFor(form, hooksClock, slSecret)
	var hdrs = map[string]string{}
	for k := range r.Header {
		hdrs[k] = r.Header.Get(k)
	}
	if code := post(t, addr, "/v1/chat/slack", hdrs, form.Encode()); code != 200 {
		t.Errorf("a fifth chat request: %d", code)
	}
	if m := b.metrics(t); !strings.Contains(m, `lapilli_hooks_chat_busy_total{tool="slack"} 1`) {
		t.Errorf("chat busy:\n%s", m)
	}
}

// A GitLab merge request whose description is near 1 MB, edited, sends
// update deliveries past 1 MiB: each is dropped as a delivery is, 202, and
// counted, not 413, four of which in a row GitLab counts to disable the
// webhook.
func TestAGitLabUpdateOfAMebibyteIs202ForBothProofs(t *testing.T) {
	desc := strings.Repeat("d", 1<<20)
	body := `{"object_kind":"merge_request","object_attributes":{"action":"update","description":"` + desc + `","target_project_id":4242,"source_project_id":4242},"changes":{"description":{"previous":"` + desc + `","current":"` + desc + `"}}}`
	key := bytes.Repeat([]byte{7}, 32)
	for name, secret := range map[string]string{"token": whSecret, "signing": "whsec_" + base64.StdEncoding.EncodeToString(key)} {
		b := newBell(t, func(c *hooksConfig) {
			c.host = "gitlab"
			dir := t.TempDir()
			c.repositories = writeFile(t, dir, "r.json", `{"repositories":[{"repository":"g/p","id":4242}]}`)
			c.secretFile = writeFile(t, dir, "s", secret)
		})
		r := httptest.NewRequest("POST", "/v1/hooks", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Gitlab-Event", "Merge Request Hook")
		if name == "token" {
			r.Header.Set("X-Gitlab-Token", secret)
		} else {
			ts := fmt.Sprint(hooksClock.Unix())
			h := hmac.New(sha256.New, key)
			h.Write([]byte("wh-1." + ts + "." + body))
			r.Header.Set("Webhook-Id", "wh-1")
			r.Header.Set("Webhook-Timestamp", ts)
			r.Header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(h.Sum(nil)))
		}
		if rec := b.do(r); rec.Code != 202 || rec.Body.Len() != 0 {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body.String())
		}
		if m := b.metrics(t); !strings.Contains(m, `{result="too_large"} 1`) || !strings.Contains(m, `{result="taken"} 0`) || b.wakes() != "" {
			t.Errorf("%s: counts, or a wake kept:\n%s", name, m)
		}
	}
}

// Mattermost's token is 26 characters; the other secrets keep 32 bytes.
func TestMattermostsTokenOf26BytesIsTakenAndTheOthersKeep32(t *testing.T) {
	const token = "qzgakf1nx3yt9dr4n8585ihbxy" // the form of Mattermost's documentation
	if len(token) != 26 {
		t.Fatal(len(token))
	}
	dir := t.TempDir()
	cfg := func(mod func(*hooksConfig)) error {
		c := hooksConfig{host: "github", repositories: writeFile(t, dir, "r.json", reposJSON), secretFile: writeFile(t, dir, "s", whSecret),
			listen: ":0", wakesListen: "127.0.0.1:0", chatRate: 5, externalURL: "https://lapilli.example.com"}
		mod(&c)
		_, err := newDoorbell(c)
		return err
	}
	if err := cfg(func(c *hooksConfig) { c.mattermostFile = writeFile(t, dir, "mm", token+"\n") }); err != nil {
		t.Errorf("a 26-byte Mattermost token: %v", err)
	}
	if err := cfg(func(c *hooksConfig) { c.mattermostFile = writeFile(t, dir, "mm", token[:25]) }); err == nil || !strings.Contains(err.Error(), "--mattermost-token-file") || !strings.Contains(err.Error(), "26 bytes") || strings.Contains(err.Error(), token[:25]) {
		t.Errorf("a 25-byte token: %v", err)
	}
	if err := cfg(func(c *hooksConfig) { c.slackFile = writeFile(t, dir, "sl", token) }); err == nil || !strings.Contains(err.Error(), "32 bytes") {
		t.Errorf("a 26-byte Slack secret: %v", err)
	}
	if err := cfg(func(c *hooksConfig) { c.secretFile = writeFile(t, dir, "s2", token) }); err == nil {
		t.Errorf("a 26-byte webhook secret was taken")
	}
	// It answers with that token, and refuses another.
	b := newBell(t, func(c *hooksConfig) { c.mattermostFile = writeFile(t, dir, "mm2", token) })
	if rec := b.do(mattermostAsk("rule x", token)); rec.Code != 200 || !strings.Contains(textOf(t, rec), "rules/x") {
		t.Errorf("mattermost with its 26-byte token: %d %s", rec.Code, rec.Body.String())
	}
	if rec := b.do(mattermostAsk("rule x", "another-token-another-token-12345")); rec.Code != 401 {
		t.Errorf("another token: %d", rec.Code)
	}
}

// All Teams users shared one rate key ("unknown"): one member asking in a
// loop got everyone "busy". Each from.id is its own key.
func TestOneTeamsUserAskingInALoopDoesntMakeAnotherBusy(t *testing.T) {
	b := newBell(t, func(c *hooksConfig) { c.chatRate = 50 })
	ask := func(id string) string {
		body, _ := json.Marshal(map[string]any{"type": "message", "text": "<at>L</at> rule x", "from": map[string]string{"id": id}})
		r := httptest.NewRequest("POST", "/v1/chat/teams", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		h := hmac.New(sha256.New, tmKey)
		h.Write(body)
		r.Header.Set("Authorization", "HMAC "+base64.StdEncoding.EncodeToString(h.Sum(nil)))
		return textOf(t, b.do(r))
	}
	loop := "29:1KgMxqRAAJmwOeCZY7jFSdXL5HUlJGZQDjjpqdIG7nKpVzWNAeCVtVGPaHSevtEcU-9ytfLEcE2cTTQ0h7XqSRA"
	other := "29:1Ek0kv6oO-hnAgfbJS3cYGEhyRvfYXwDmc9VVIjNl0BBklxQAgmvzBqQjfuO6Q3RrAWxu3FeqIjIhndANx4C0gA"
	busy := 0
	for i := 0; i < 10; i++ {
		if strings.Contains(ask(loop), "busy") {
			busy++
		}
	}
	if busy == 0 {
		t.Fatalf("a user asking 10 times at once was never busy")
	}
	if got := ask(other); strings.Contains(got, "busy") {
		t.Errorf("another user: %q", got)
	}
	if strings.Contains(b.log.String(), "user=unknown") || strings.Contains(b.log.String(), loop) {
		t.Errorf("the log says the user as unknown, or whole:\n%s", b.log)
	}
}

// A delivery id that no proof covers is the sender's claim: it is logged
// under delivery_header; GitLab's signed webhook-id keeps delivery.
func TestAnUnsignedDeliveryIdIsLoggedAsDeliveryHeader(t *testing.T) {
	b := newBell(t, nil)
	r := ghDelivery(whSecret, "pull_request", "opened", 4242, 4242)
	r.Header.Set("X-GitHub-Delivery", "claimed-by-the-sender")
	if rec := b.do(r); rec.Code != 202 {
		t.Fatal(rec.Code)
	}
	if l := b.log.String(); !strings.Contains(l, "delivery_header=claimed-by-the-sender") || strings.Contains(l, " delivery=") {
		t.Errorf("github: %s", l)
	}
	key := bytes.Repeat([]byte{7}, 32)
	g := newBell(t, func(c *hooksConfig) {
		c.host = "gitlab"
		dir := t.TempDir()
		c.repositories = writeFile(t, dir, "r.json", `{"repositories":[{"repository":"g/p","id":4242}]}`)
		c.secretFile = writeFile(t, dir, "s", "whsec_"+base64.StdEncoding.EncodeToString(key))
	})
	body := `{"object_kind":"merge_request","object_attributes":{"action":"open","target_project_id":4242,"source_project_id":4242}}`
	gr := httptest.NewRequest("POST", "/v1/hooks", strings.NewReader(body))
	ts := fmt.Sprint(hooksClock.Unix())
	h := hmac.New(sha256.New, key)
	h.Write([]byte("wh-7." + ts + "." + body))
	gr.Header.Set("Content-Type", "application/json")
	gr.Header.Set("X-Gitlab-Event", "Merge Request Hook")
	gr.Header.Set("Webhook-Id", "wh-7")
	gr.Header.Set("Webhook-Timestamp", ts)
	gr.Header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(h.Sum(nil)))
	if rec := g.do(gr); rec.Code != 202 {
		t.Fatal(rec.Code)
	}
	if l := g.log.String(); !strings.Contains(l, " delivery=wh-7") || strings.Contains(l, "delivery_header") {
		t.Errorf("gitlab: %s", l)
	}
}

// A rule's link is written in each tool's explicit link form, so that no
// trailing "." or ":" of a message decides what it links to.
func TestEachToolsRuleAnswerLinksInItsExplicitForm(t *testing.T) {
	b := newBell(t, nil)
	const url = "https://lapilli.example.com/rules/cpu_high."
	for _, tc := range []struct {
		tool string
		req  *http.Request
		want string
	}{
		{"slack", slackAsk(t, "rule cpu_high.", *b.clock), " <" + url + "|open its page>"},
		{"mattermost", mattermostAsk("rule cpu_high.", mmSecret), " [open its page](" + url + ")"},
		{"teams", teamsAsk(t, "<at>L</at> rule cpu_high."), " [open its page](" + url + ")"},
	} {
		// "rule cpu_high." names a rule that ends in a dot: the link keeps it.
		txt := textOf(t, b.do(tc.req))
		if !strings.HasSuffix(txt, tc.want) {
			t.Errorf("%s: %q, want it to end with %q", tc.tool, txt, tc.want)
		}
		if strings.Contains(txt, " https://") {
			t.Errorf("%s: a bare link: %q", tc.tool, txt)
		}
	}
}
