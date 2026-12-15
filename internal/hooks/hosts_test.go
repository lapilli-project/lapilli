package hooks

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var clock = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

// The host's documented algorithm, written again here and not taken from
// the code under test.
func hexMAC(key, msg []byte) string {
	h := hmac.New(sha256.New, key)
	h.Write(msg)
	return hex.EncodeToString(h.Sum(nil))
}

func b64MAC(key, msg []byte) string {
	h := hmac.New(sha256.New, key)
	h.Write(msg)
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// countBody counts what is read of it.
type countBody struct {
	r io.Reader
	n int
}

func (c *countBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}
func (c *countBody) Close() error { return nil }

func post(body []byte, h map[string]string) *http.Request {
	r := httptest.NewRequest("POST", "/v1/hooks", bytes.NewReader(body))
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return r
}

var (
	secret32  = []byte("0123456789abcdef0123456789abcdef")
	gitlabKey = bytes.Repeat([]byte{7}, 32)
)

// hostCase is one host: how a delivery is made for it, and what it takes.
type hostCase struct {
	name   string
	check  Check
	secret Secret
	// sign gives the headers of a delivery of body made at now, of event.
	sign func(body []byte, now time.Time, event string) map[string]string
	// body is the pull request's event for repository id, whose head is in
	// repository head ("" for the same), with action.
	body func(id, head, action string) []byte
	// id is the repository id as the watch keeps it; a form of it that the
	// payload writes (Bitbucket's and Azure DevOps' upper case).
	id, written string
	// event is the header value (or "") of a pull request kind.
	event string
	// actions taken, and one that isn't.
	actions []string
	other   string
	// headerProof is the host checks a header before the body.
	headerProof bool
	// sigHeader is the header that holds the signature, for the byte tests.
	sigHeader string
}

func hostCases() []hostCase {
	ghBody := func(id, head, action string) []byte {
		if head == "" {
			head = id
		}
		return []byte(fmt.Sprintf(`{"action":%q,"repository":{"id":%s},"pull_request":{"head":{"repo":{"id":%s}}},"number":3}`, action, id, head))
	}
	gh := hostCase{
		name: "github", check: GitHub, secret: Secret{Key: secret32}, id: "4242", written: "4242", event: "pull_request",
		actions: []string{"opened", "reopened", "synchronize", "edited", "ready_for_review"}, other: "closed", sigHeader: "X-Hub-Signature-256",
		body: ghBody,
		sign: func(body []byte, now time.Time, event string) map[string]string {
			return map[string]string{"X-Hub-Signature-256": "sha256=" + hexMAC(secret32, body), "X-GitHub-Event": event, "X-GitHub-Delivery": "0aa7e8b0-1111-4f6e-9a3e-aaaaaaaaaaaa"}
		},
	}
	glBody := func(id, head, action string) []byte {
		if head == "" {
			head = id
		}
		return []byte(fmt.Sprintf(`{"object_kind":"merge_request","object_attributes":{"action":%q,"target_project_id":%s,"source_project_id":%s}}`, action, id, head))
	}
	whsec := append([]byte(SigningPrefix), base64.StdEncoding.EncodeToString(gitlabKey)...)
	gl := hostCase{
		name: "gitlab signing", check: GitLab, secret: Secret{Key: whsec}, id: "77", written: "77", event: "Merge Request Hook",
		actions: []string{"open", "reopen", "update"}, other: "close", sigHeader: "Webhook-Signature", body: glBody,
		sign: func(body []byte, now time.Time, event string) map[string]string {
			ts := fmt.Sprint(now.Unix())
			return map[string]string{
				"Webhook-Id": "msg_2KWPBgLlAfxdpx2AI54pPJ85f4W", "Webhook-Timestamp": ts,
				"Webhook-Signature": "v1," + b64MAC(gitlabKey, []byte("msg_2KWPBgLlAfxdpx2AI54pPJ85f4W."+ts+"."+string(body))),
				"X-Gitlab-Event":    event,
			}
		},
	}
	gls := hostCase{
		name: "gitlab token", check: GitLab, secret: Secret{Key: secret32}, id: "77", written: "77", event: "Merge Request Hook",
		actions: gl.actions, other: "close", headerProof: true, body: glBody,
		sign: func(body []byte, now time.Time, event string) map[string]string {
			return map[string]string{"X-Gitlab-Token": string(secret32), "X-Gitlab-Event": event}
		},
	}
	gtBody := func(id, head, action string) []byte {
		if head == "" {
			head = id
		}
		return []byte(fmt.Sprintf(`{"action":%q,"repository":{"id":%s},"pull_request":{"head":{"repo":{"id":%s}}}}`, action, id, head))
	}
	gt := hostCase{
		name: "gitea", check: Gitea, secret: Secret{Key: secret32}, id: "9", written: "9", event: "pull_request",
		actions: []string{"opened", "reopened", "edited", "synchronized"}, other: "closed", sigHeader: "X-Gitea-Signature", body: gtBody,
		sign: func(body []byte, now time.Time, event string) map[string]string {
			return map[string]string{"X-Gitea-Signature": hexMAC(secret32, body), "X-Gitea-Event-Type": event, "X-Gitea-Delivery": "d-1"}
		},
	}
	bbBody := func(id, head, action string) []byte {
		if head == "" {
			head = id
		}
		return []byte(fmt.Sprintf(`{"repository":{"uuid":%q},"pullrequest":{"source":{"repository":{"uuid":%q}}}}`, id, head))
	}
	bb := hostCase{
		name: "bitbucket", check: Bitbucket, secret: Secret{Key: secret32}, id: "{b5a8c0de-0000-4000-8000-0000000000ab}", written: "{B5A8C0DE-0000-4000-8000-0000000000AB}",
		event: "pullrequest:created", actions: []string{"pullrequest:created", "pullrequest:updated"}, other: "pullrequest:fulfilled", sigHeader: "X-Hub-Signature", body: bbBody,
		sign: func(body []byte, now time.Time, event string) map[string]string {
			return map[string]string{"X-Hub-Signature": "sha256=" + hexMAC(secret32, body), "X-Event-Key": event}
		},
	}
	adoKey := []byte("hook:0123456789abcdef0123456789abcdef")
	adoBody := func(id, head, action string) []byte {
		return []byte(fmt.Sprintf(`{"id":"b1f2-3","eventType":%q,"resource":{"repository":{"id":%q}}}`, action, id))
	}
	ado := hostCase{
		name: "azure-devops", check: AzureDevOps, secret: Secret{Key: adoKey}, id: "3f1c2d4e-0000-4000-8000-00000000abcd", written: "3F1C2D4E-0000-4000-8000-00000000ABCD",
		event: "", actions: []string{"git.pullrequest.created", "git.pullrequest.updated"}, other: "git.pullrequest.merged", headerProof: true, body: adoBody,
		sign: func(body []byte, now time.Time, event string) map[string]string {
			return map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString(adoKey)}
		},
	}
	return []hostCase{gh, gl, gls, gt, bb, ado}
}

// delivery is a request for the case's host: action is a kind taken unless
// said, repo and head the ids as the payload writes them.
func (c hostCase) delivery(id, head, action string) (*http.Request, []byte) {
	body := c.body(id, head, action)
	ev := c.event
	if c.name == "bitbucket" {
		ev, body = action, c.body(id, head, action)
	}
	r := post(body, c.sign(body, clock, ev))
	return r, body
}

func (c hostCase) payloadID() string {
	if c.name == "github" || c.name == "gitlab signing" || c.name == "gitlab token" || c.name == "gitea" {
		return c.id
	}
	return c.written
}

func TestEachKindTakenGivesTheRepositoryInTheWatchsForm(t *testing.T) {
	for _, c := range hostCases() {
		for _, a := range c.actions {
			r, _ := c.delivery(c.payloadID(), "", a)
			ev, err := c.check(r, c.secret, clock)
			if err != nil {
				t.Fatalf("%s %s: %v", c.name, a, err)
			}
			if ev.Kind != PullRequest || ev.Repository != c.id {
				t.Errorf("%s %s: got %+v, want a pull request of %s", c.name, a, ev, c.id)
			}
		}
	}
}

func TestKindsNotTakenForksAndNonJSONAreIgnored(t *testing.T) {
	for _, c := range hostCases() {
		ignored := func(what string, r *http.Request) {
			t.Helper()
			ev, err := c.check(r, c.secret, clock)
			if err != nil || ev.Kind != Ignored || ev.Repository != "" {
				t.Errorf("%s: %s: got %+v, %v; want Ignored", c.name, what, ev, err)
			}
		}
		r, _ := c.delivery(c.payloadID(), "", c.other)
		ignored("an action not taken", r)
		if c.name != "azure-devops" {
			// A fork's: the head's repository is another.
			other := map[string]string{"github": "5", "gitlab signing": "5", "gitlab token": "5", "gitea": "5", "bitbucket": "{00000000-0000-4000-8000-000000000001}"}[c.name]
			r, _ = c.delivery(c.payloadID(), other, c.actions[0])
			ignored("a fork's", r)
		}
		// Not JSON, verified.
		body := []byte("not json at all")
		h := c.sign(body, clock, c.event)
		if c.name == "bitbucket" {
			h = c.sign(body, clock, "pullrequest:created")
		}
		ignored("a body that isn't JSON", post(body, h))
		// The wrong event header.
		if c.event != "" {
			body := c.body(c.payloadID(), "", c.actions[0])
			ignored("another event", post(body, c.sign(body, clock, "push")))
		}
	}
}

func TestAHeadWhoseRepositoryIsNullOrMissingIsAForks(t *testing.T) {
	for _, tc := range []struct {
		host string
		raw  string
	}{
		{"github", `{"action":"opened","repository":{"id":4242},"pull_request":{"head":{"repo":null}}}`},
		{"github", `{"action":"opened","repository":{"id":4242},"pull_request":{"head":{}}}`},
		{"github", `{"action":"opened","repository":{"id":4242},"pull_request":{}}`},
		{"github", `{"action":"opened","repository":{"id":4242},"pull_request":{"head":{"repo":"x"}}}`},
		{"gitea", `{"action":"opened","repository":{"id":9},"pull_request":{"head":{"repo":null}}}`},
		{"gitea", `{"action":"opened","repository":{"id":9}}`},
	} {
		var c hostCase
		for _, x := range hostCases() {
			if x.name == tc.host {
				c = x
			}
		}
		body := []byte(tc.raw)
		ev, err := c.check(post(body, c.sign(body, clock, c.event)), c.secret, clock)
		if err != nil || ev.Kind != Ignored {
			t.Errorf("%s %s: got %+v, %v; want Ignored", tc.host, tc.raw, ev, err)
		}
	}
}

func TestIdsOfAnotherFormAreNotTaken(t *testing.T) {
	for _, id := range []string{`"4242"`, `4242.0`, `-1`, `0`, `1e3`, `04242`, `123456789012345678901`, `null`, `true`, `{}`} {
		for _, name := range []string{"github", "gitea"} {
			var c hostCase
			for _, x := range hostCases() {
				if x.name == name {
					c = x
				}
			}
			body := c.body(id, id, "opened")
			ev, err := c.check(post(body, c.sign(body, clock, c.event)), c.secret, clock)
			if err != nil || ev.Kind != Ignored {
				t.Errorf("%s id %s: got %+v, %v", name, id, ev, err)
			}
		}
	}
}

func TestEveryByteOfASignatureAndOfABodyChangedIsRefused(t *testing.T) {
	for _, c := range hostCases() {
		r, body := c.delivery(c.payloadID(), "", c.actions[0])
		if _, err := c.check(r, c.secret, clock); err != nil {
			t.Fatalf("%s: the unchanged delivery: %v", c.name, err)
		}
		refused := func(what string, r *http.Request) {
			t.Helper()
			_, err := c.check(r, c.secret, clock)
			var ref *Refused
			if err == nil || !asRefused(err, &ref) {
				t.Errorf("%s: %s: got %v, want a refusal", c.name, what, err)
			}
		}
		h := c.sign(body, clock, c.event)
		if c.name == "bitbucket" {
			h = c.sign(body, clock, c.actions[0])
		}
		if !c.headerProof {
			// Every byte of the body, with the signature of the one before.
			for i := range body {
				b := bytes.Clone(body)
				b[i] ^= 1
				refused(fmt.Sprintf("body byte %d", i), post(b, h))
			}
		}
		if c.sigHeader != "" {
			sig := h[c.sigHeader]
			for i := 0; i < len(sig); i++ {
				m := map[string]string{}
				for k, v := range h {
					m[k] = v
				}
				b := []byte(sig)
				b[i] = other(b[i])
				m[c.sigHeader] = string(b)
				refused(fmt.Sprintf("signature byte %d", i), post(body, m))
			}
			// Another length, empty, another prefix.
			for _, v := range []string{"", sig[:len(sig)-1], sig + "0", strings.Replace(sig, "sha256=", "sha1=", 1), strings.Replace(sig, "v1,", "v2,", 1), strings.ToUpper(sig)} {
				if v == sig {
					continue
				}
				m := map[string]string{}
				for k, x := range h {
					m[k] = x
				}
				m[c.sigHeader] = v
				refused("signature "+v, post(body, m))
			}
			// Given twice.
			r := post(body, h)
			r.Header.Add(c.sigHeader, sig)
			refused("the signature given twice", r)
			// Missing.
			m := map[string]string{}
			for k, x := range h {
				if k != c.sigHeader {
					m[k] = x
				}
			}
			refused("no signature", post(body, m))
		}
		// Another secret.
		s := c.secret
		s.Key = append([]byte{}, s.Key...)
		s.Key[len(s.Key)-1] ^= 1
		if _, err := c.check(post(body, h), s, clock); err == nil {
			t.Errorf("%s: another secret was taken", c.name)
		}
		if _, err := c.check(post(body, h), Secret{}, clock); err == nil {
			t.Errorf("%s: no secret was taken", c.name)
		}
	}
}

func asRefused(err error, into **Refused) bool {
	r, ok := err.(*Refused)
	*into = r
	return ok
}

func other(c byte) byte {
	if c == 'a' {
		return 'b'
	}
	return 'a'
}

func TestAHeaderTokenThatDoesntMatchIsRefusedWithNothingOfTheBodyRead(t *testing.T) {
	for _, c := range hostCases() {
		if !c.headerProof {
			continue
		}
		body := c.body(c.payloadID(), "", c.actions[0])
		h := c.sign(body, clock, c.event)
		for k, v := range h {
			if k == "X-Gitlab-Event" {
				continue
			}
			h[k] = v + "x"
		}
		cb := &countBody{r: bytes.NewReader(body)}
		r := httptest.NewRequest("POST", "/v1/hooks", cb)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		if _, err := c.check(r, c.secret, clock); err == nil {
			t.Errorf("%s: a wrong token was taken", c.name)
		}
		if cb.n != 0 {
			t.Errorf("%s: %d bytes of the body were read before the token matched", c.name, cb.n)
		}
		// And no token at all.
		cb = &countBody{r: bytes.NewReader(body)}
		r = httptest.NewRequest("POST", "/v1/hooks", cb)
		if _, err := c.check(r, c.secret, clock); err == nil || cb.n != 0 {
			t.Errorf("%s: no token: err %v, read %d", c.name, err, cb.n)
		}
	}
}

func TestGiteaAndForgejoHeaders(t *testing.T) {
	body := ghLikeGitea("9")
	good := hexMAC(secret32, body)
	bad := strings.Repeat("0", 64)
	for _, tc := range []struct {
		name    string
		headers map[string]string
		ok      bool
	}{
		{"gitea's", map[string]string{"X-Gitea-Signature": good}, true},
		{"forgejo's", map[string]string{"X-Forgejo-Signature": good}, true},
		{"both", map[string]string{"X-Gitea-Signature": good, "X-Forgejo-Signature": good}, true},
		{"both, one wrong", map[string]string{"X-Gitea-Signature": good, "X-Forgejo-Signature": bad}, false},
		{"both, the other wrong", map[string]string{"X-Gitea-Signature": bad, "X-Forgejo-Signature": good}, false},
		{"neither", map[string]string{}, false},
		{"one wrong", map[string]string{"X-Gitea-Signature": bad}, false},
		{"with a prefix", map[string]string{"X-Gitea-Signature": "sha256=" + good}, false},
	} {
		tc.headers["X-Gitea-Event"] = "pull_request"
		ev, err := Gitea(post(body, tc.headers), Secret{Key: secret32}, clock)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err %v, want ok %v", tc.name, err, tc.ok)
		}
		if tc.ok && (ev.Kind != PullRequest || ev.Repository != "9") {
			t.Errorf("%s: %+v", tc.name, ev)
		}
	}
}

func ghLikeGitea(id string) []byte {
	return []byte(`{"action":"opened","repository":{"id":` + id + `},"pull_request":{"head":{"repo":{"id":` + id + `}}}}`)
}

func TestGiteaAuthorizationIsCheckedFirstWithNothingOfTheBodyRead(t *testing.T) {
	body := ghLikeGitea("9")
	s := Secret{Key: secret32, Authorization: []byte("Bearer hunter2hunter2hunter2hunter2hunter2")}
	sigs := map[string]string{"X-Gitea-Signature": hexMAC(secret32, body), "X-Gitea-Event": "pull_request"}
	for _, a := range []string{"", "Bearer hunter2hunter2hunter2hunter2hunter3", "bearer hunter2hunter2hunter2hunter2hunter2"} {
		cb := &countBody{r: bytes.NewReader(body)}
		r := httptest.NewRequest("POST", "/", cb)
		for k, v := range sigs {
			r.Header.Set(k, v)
		}
		if a != "" {
			r.Header.Set("Authorization", a)
		}
		if _, err := Gitea(r, s, clock); err == nil || cb.n != 0 {
			t.Errorf("authorization %q: err %v, read %d", a, err, cb.n)
		}
	}
	h := map[string]string{"Authorization": string(s.Authorization)}
	for k, v := range sigs {
		h[k] = v
	}
	if ev, err := Gitea(post(body, h), s, clock); err != nil || ev.Kind != PullRequest {
		t.Errorf("the right authorization: %+v, %v", ev, err)
	}
}

func TestGitLabSigningTokenNeedsOneRightV1AmongSeveral(t *testing.T) {
	var c hostCase
	for _, x := range hostCases() {
		if x.name == "gitlab signing" {
			c = x
		}
	}
	body := c.body("77", "", "open")
	h := c.sign(body, clock, c.event)
	right := h["Webhook-Signature"]
	wrong := "v1," + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	for _, tc := range []struct {
		sig string
		ok  bool
	}{
		{right, true},
		{wrong + " " + right, true},
		{right + " " + wrong, true},
		{"v2,AAAA " + right, true},
		{wrong, false},
		{"v2," + strings.TrimPrefix(right, "v1,"), false},
		{"", false},
		{"v1,", false},
		{"v1,%%%", false},
	} {
		h["Webhook-Signature"] = tc.sig
		_, err := c.check(post(body, h), c.secret, clock)
		if (err == nil) != tc.ok {
			t.Errorf("signature %q: err %v, want ok %v", tc.sig, err, tc.ok)
		}
	}
	// The key is the token base64-decoded, not the token as it is.
	asIs := Secret{Key: []byte(string(c.secret.Key))}
	h = c.sign(body, clock, c.event)
	h["Webhook-Signature"] = "v1," + b64MAC(c.secret.Key, []byte(h["Webhook-Id"]+"."+h["Webhook-Timestamp"]+"."+string(body)))
	if _, err := c.check(post(body, h), asIs, clock); err == nil {
		t.Errorf("a signature by the token as it is was taken")
	}
	// A token whose key is under 32 bytes is no token.
	short := Secret{Key: append([]byte(SigningPrefix), base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 31))...)}
	if _, err := c.check(post(body, c.sign(body, clock, c.event)), short, clock); err == nil {
		t.Errorf("a short signing token was taken")
	}
}

func TestGitLabSigningTimestampIsHeldToFiveMinutesEitherWay(t *testing.T) {
	var c hostCase
	for _, x := range hostCases() {
		if x.name == "gitlab signing" {
			c = x
		}
	}
	body := c.body("77", "", "open")
	for _, tc := range []struct {
		off int
		ok  bool
	}{{0, true}, {300, true}, {-300, true}, {301, false}, {-301, false}, {86400, false}} {
		now := clock.Add(time.Duration(tc.off) * time.Second)
		h := c.sign(body, now, c.event)
		_, err := c.check(post(body, h), c.secret, clock)
		if (err == nil) != tc.ok {
			t.Errorf("%d seconds off: err %v, want ok %v", tc.off, err, tc.ok)
		}
	}
	for _, ts := range []string{"", "abc", "1.5", "-1", "+5", "99999999999999999999"} {
		h := c.sign(body, clock, c.event)
		h["Webhook-Timestamp"] = ts
		if _, err := c.check(post(body, h), c.secret, clock); err == nil {
			t.Errorf("timestamp %q was taken", ts)
		}
	}
}

func TestABodyPastItsBoundIsTooLargeAndNeverReadWhole(t *testing.T) {
	for _, c := range hostCases() {
		big := bytes.Repeat([]byte{'x'}, MaxBody+10)
		h := c.sign(big, clock, c.event)
		cb := &countBody{r: bytes.NewReader(big)}
		r := httptest.NewRequest("POST", "/", cb)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		_, err := c.check(r, c.secret, clock)
		if c.headerProof && c.name != "azure-devops" && c.name != "gitlab token" {
			continue
		}
		if err == nil || !TooLarge(err) {
			t.Errorf("%s: a body past 1 MiB: %v", c.name, err)
		}
		if cb.n > MaxBody+4096 {
			t.Errorf("%s: read %d bytes of it", c.name, cb.n)
		}
	}
}

func TestCheckOf(t *testing.T) {
	for _, h := range Hosts {
		if CheckOf(h) == nil {
			t.Errorf("%s has no check", h)
		}
	}
	for _, h := range []string{"", "forgejo", "GitHub", "gerrit"} {
		if CheckOf(h) != nil {
			t.Errorf("%q has a check", h)
		}
	}
}

func TestGitHubMergeGroupIsAKindOfItsOwn(t *testing.T) {
	body := []byte(`{"action":"checks_requested","repository":{"id":4242},"merge_group":{"head_sha":"` + strings.Repeat("a", 40) + `"}}`)
	h := map[string]string{"X-Hub-Signature-256": "sha256=" + hexMAC(secret32, body), "X-GitHub-Event": "merge_group", "X-GitHub-Delivery": "x-1"}
	ev, err := GitHub(post(body, h), Secret{Key: secret32}, clock)
	if err != nil || ev.Kind != MergeGroup || ev.Repository != "4242" || ev.Delivery != "x-1" {
		t.Errorf("got %+v, %v", ev, err)
	}
	for _, other := range []string{"destroyed", "", "CHECKS_REQUESTED"} {
		b := bytes.Replace(body, []byte("checks_requested"), []byte(other), 1)
		h["X-Hub-Signature-256"] = "sha256=" + hexMAC(secret32, b)
		if ev, err := GitHub(post(b, h), Secret{Key: secret32}, clock); err != nil || ev.Kind != Ignored {
			t.Errorf("action %q: %+v, %v", other, ev, err)
		}
	}
	// ping is answered and dropped.
	ping := []byte(`{"zen":"x","hook_id":1,"repository":{"id":4242}}`)
	h = map[string]string{"X-Hub-Signature-256": "sha256=" + hexMAC(secret32, ping), "X-GitHub-Event": "ping"}
	if ev, err := GitHub(post(ping, h), Secret{Key: secret32}, clock); err != nil || ev.Kind != Ignored {
		t.Errorf("ping: %+v, %v", ev, err)
	}
}

func TestOnlyTheSHA256HeaderIsTaken(t *testing.T) {
	body := (hostCases()[0]).body("4242", "", "opened")
	h := map[string]string{"X-Hub-Signature": "sha1=" + hex.EncodeToString(sha1MAC(secret32, body)), "X-GitHub-Event": "pull_request"}
	if _, err := GitHub(post(body, h), Secret{Key: secret32}, clock); err == nil {
		t.Errorf("the legacy header was taken")
	}
}

func TestADeliveryIdIsKeptOnlyWhereItsSafeToLog(t *testing.T) {
	for in, want := range map[string]string{"0aa7-BB": "0aa7-BB", "msg_2KWPBgLlAfxdpx2AI54pPJ85f1W": "msg_2KWPBgLlAfxdpx2AI54pPJ85f1W", "a.b": "", "a;b": "", "": "", "has space": "", "a\nb": "", strings.Repeat("a", 64): strings.Repeat("a", 64), strings.Repeat("a", 65): "", "ünï": ""} {
		if got := deliveryID(in); got != want {
			t.Errorf("deliveryID(%q) = %q, want %q", in, got, want)
		}
	}
}
