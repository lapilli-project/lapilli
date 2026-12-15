package hooks

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// Only GitLab's signing token covers the delivery id: the id of any other
// host is a header (or Azure DevOps' body field) that no proof covers, so
// the log says it under a key that says so.
func TestOnlyGitLabsSigningTokenCoversTheDeliveryId(t *testing.T) {
	for _, c := range hostCases() {
		r, _ := c.delivery(c.payloadID(), "", c.actions[0])
		ev, err := c.check(r, c.secret, clock)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		wantSigned := c.name == "gitlab signing"
		if ev.Signed != wantSigned {
			t.Errorf("%s: Signed %v, want %v", c.name, ev.Signed, wantSigned)
		}
		key := "delivery_header"
		if wantSigned {
			key = "delivery"
		}
		if ev.DeliveryKey() != key {
			t.Errorf("%s: logged under %q, want %q", c.name, ev.DeliveryKey(), key)
		}
		if c.name != "bitbucket" && c.name != "gitlab token" && c.name != "gitlab signing" && ev.Delivery == "" {
			t.Errorf("%s: the delivery id isn't kept", c.name)
		}
	}
}

// A real Teams from.id is "29:" and some 87 characters, over the 64 a key
// may be: it keys on a short hash of itself, never "unknown" for everyone.
func TestAUserIdTooLongOrOutsideTheCharsetKeysOnItsHash(t *testing.T) {
	long1 := "29:1KgMxqRAAJmwOeCZY7jFSdXL5HUlJGZQDjjpqdIG7nKpVzWNAeCVtVGPaHSevtEcU-9ytfLEcE2cTTQ0h7XqSRA"
	long2 := "29:1Ek0kv6oO-hnAgfbJS3cYGEhyRvfYXwDmc9VVIjNl0BBklxQAgmvzBqQjfuO6Q3RrAWxu3FeqIjIhndANx4C0gA"
	if len(long1) <= 64 || len(long2) <= 64 {
		t.Fatal("the ids aren't long")
	}
	safe := regexp.MustCompile(`^[0-9A-Za-z_.:@-]{1,64}$`)
	seen := map[string]string{}
	for _, id := range []string{long1, long2, "has space", "ünï", "a\nb", "a=b", strings.Repeat("x", 65)} {
		got := userID(id)
		if got == "unknown" || !safe.MatchString(got) || len(got) > 24 {
			t.Errorf("userID(%q) = %q", id, got)
		}
		if got != userID(id) {
			t.Errorf("userID(%q) isn't the same twice", id)
		}
		if other, dup := seen[got]; dup {
			t.Errorf("%q and %q share a key %q", id, other, got)
		}
		seen[got] = id
	}
	for _, id := range []string{"U1", "29:abc", strings.Repeat("x", 64)} {
		if got := userID(id); got != id {
			t.Errorf("a plain id %q was changed into %q", id, got)
		}
	}
	if userID("") != "unknown" || userID("", "") != "unknown" {
		t.Errorf("an id that is absent is unknown")
	}
	if userID("T1", "U1") != "T1:U1" {
		t.Errorf("slack's team and user: %q", userID("T1", "U1"))
	}
}

func TestTeamsRequestsOfTwoLongUserIdsHaveTwoKeys(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	var users []string
	for _, id := range []string{
		"29:1KgMxqRAAJmwOeCZY7jFSdXL5HUlJGZQDjjpqdIG7nKpVzWNAeCVtVGPaHSevtEcU-9ytfLEcE2cTTQ0h7XqSRA",
		"29:1Ek0kv6oO-hnAgfbJS3cYGEhyRvfYXwDmc9VVIjNl0BBklxQAgmvzBqQjfuO6Q3RrAWxu3FeqIjIhndANx4C0gA",
	} {
		body, _ := json.Marshal(map[string]any{"type": "message", "text": "<at>L</at> rule x", "from": map[string]string{"id": id}})
		m := hmac.New(sha256.New, key)
		m.Write(body)
		r := httptest.NewRequest("POST", "/v1/chat/teams", bytes.NewReader(body))
		r.Header.Set("Authorization", "HMAC "+base64.StdEncoding.EncodeToString(m.Sum(nil)))
		a, err := Teams(r, []byte(base64.StdEncoding.EncodeToString(key)))
		if err != nil {
			t.Fatal(err)
		}
		users = append(users, a.User)
	}
	if users[0] == "unknown" || users[1] == "unknown" || users[0] == users[1] {
		t.Errorf("keys %v", users)
	}
}

// A bare link in Markdown loses a trailing "." or ":" or "_" to the
// autolinker, so that "rule cpu_high." linked to /rules/cpu_high: a link is
// written in each tool's explicit form.
func TestARuleLinkIsWrittenInEachToolsExplicitForm(t *testing.T) {
	web := u("https://github.com")
	for _, name := range []string{"cpu_high.", "cpu_high:", "cpu_high_", "checkout-errors", "a.b:c_"} {
		a := Reply("rule "+name, "github", web, ext, watched)
		if a.Kind != "rule" {
			t.Fatalf("%q: %+v", name, a)
		}
		url := "https://lapilli.example.com/rules/" + name
		var sm, mm, tm map[string]string
		_ = json.Unmarshal(a.Slack(), &sm)
		_ = json.Unmarshal(a.Mattermost(), &mm)
		_ = json.Unmarshal(a.Teams(), &tm)
		if want := "<" + url + "|open its page>"; !strings.HasSuffix(sm["text"], " "+want) {
			t.Errorf("slack %q: %q, want it to end with %q", name, sm["text"], want)
		}
		for tool, m := range map[string]map[string]string{"mattermost": mm, "teams": tm} {
			if want := "[open its page](" + url + ")"; !strings.HasSuffix(m["text"], " "+want) {
				t.Errorf("%s %q: %q, want it to end with %q", tool, name, m["text"], want)
			}
			if regexp.MustCompile(`(^|[\s])https://`).MatchString(m["text"]) {
				t.Errorf("%s %q: a bare link in %q", tool, name, m["text"])
			}
		}
	}
	s := Reply("rule a/b", "github", web, ext, watched)
	var sm, mm map[string]string
	_ = json.Unmarshal(s.Slack(), &sm)
	_ = json.Unmarshal(s.Mattermost(), &mm)
	if !strings.HasSuffix(sm["text"], " <https://lapilli.example.com/search|open the search page>") || !strings.HasSuffix(mm["text"], " [open the search page](https://lapilli.example.com/search)") {
		t.Errorf("search: %q, %q", sm["text"], mm["text"])
	}
	// A URL that held a bracket, a bar or a space couldn't end its link early.
	bad := Answer{Kind: "rule", Name: "x", URL: "https://e.example/a)b(c|d e>f"}
	var bm, bs map[string]string
	_ = json.Unmarshal(bad.Mattermost(), &bm)
	_ = json.Unmarshal(bad.Slack(), &bs)
	if !strings.HasSuffix(bm["text"], "[open its page](https://e.example/a%29b%28c%7Cd%20e%3Ef)") {
		t.Errorf("mattermost: %q", bm["text"])
	}
	if !strings.HasSuffix(bs["text"], "<https://e.example/a)b(c%7Cd%20e&gt;f|open its page>") {
		t.Errorf("slack: %q", bs["text"])
	}
}
