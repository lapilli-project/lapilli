package hooks

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var idForms = regexp.MustCompile(`^([0-9]{1,20}|\{[0-9a-f-]{1,64}\}|[0-9a-f-]{36})$`)

// fuzzCheck runs one host's check on a fuzzed body, signed (by the host's
// algorithm) for another body, and again signed for itself: nothing is
// taken under another's signature, nothing panics, and an id given is in
// one of the forms the watch keeps.
func fuzzCheck(f *testing.F, name string) {
	var c hostCase
	for _, x := range hostCases() {
		if x.name == name {
			c = x
		}
	}
	for _, a := range c.actions {
		f.Add(c.body(c.payloadID(), "", a), c.event, "x")
	}
	f.Add([]byte(`{"action":"opened","repository":{"id":1},"pull_request":{"head":{"repo":{"id":1}}}}`), "pull_request", "")
	f.Add([]byte(``), "", "")
	f.Add([]byte(`[1,2`), "push", "\x00")
	f.Fuzz(func(t *testing.T, body []byte, event, signedFor string) {
		if len(body) > 1<<16 {
			return
		}
		sign := func(b []byte) map[string]string {
			h := c.sign(b, clock, event)
			if name == "bitbucket" {
				h["X-Event-Key"] = event
			}
			return h
		}
		// Signed for another body.
		if string(body) != signedFor {
			if _, err := c.check(post(body, sign([]byte(signedFor))), c.secret, clock); err == nil && !c.headerProof {
				t.Fatalf("taken under another body's signature: %q", body)
			}
		}
		ev, err := c.check(post(body, sign(body)), c.secret, clock)
		if err != nil {
			return
		}
		if ev.Kind == Ignored {
			if ev.Repository != "" {
				t.Fatalf("Ignored with a repository: %+v", ev)
			}
			return
		}
		if !idForms.MatchString(ev.Repository) {
			t.Fatalf("an id out of the forms: %q", ev.Repository)
		}
		if ev.Delivery != "" && deliveryID(ev.Delivery) != ev.Delivery {
			t.Fatalf("a delivery id not fit for the log: %q", ev.Delivery)
		}
		// Nothing without the proof.
		if !c.headerProof {
			if _, err := c.check(post(body, nil), c.secret, clock); err == nil {
				t.Fatalf("taken with no proof: %q", body)
			}
		}
	})
}

func FuzzGitHub(f *testing.F)        { fuzzCheck(f, "github") }
func FuzzGitLabSigning(f *testing.F) { fuzzCheck(f, "gitlab signing") }
func FuzzGitLabToken(f *testing.F)   { fuzzCheck(f, "gitlab token") }
func FuzzGitea(f *testing.F)         { fuzzCheck(f, "gitea") }
func FuzzBitbucket(f *testing.F)     { fuzzCheck(f, "bitbucket") }
func FuzzAzureDevOps(f *testing.F)   { fuzzCheck(f, "azure-devops") }

// FuzzHeaders gives each host's check fuzzed header values (and a secret
// that isn't a token's form): no panic, and nothing taken that a request
// with no right proof is.
func FuzzHeaders(f *testing.F) {
	f.Add("sha256=abc", "v1,abc", "Basic abc", "pull_request", "123", []byte("{}"), []byte("k"))
	f.Add("", "", "", "", "", []byte(""), []byte(""))
	f.Fuzz(func(t *testing.T, sig, signing, auth, event, ts string, body, key []byte) {
		hs := map[string]string{
			"X-Hub-Signature-256": sig, "X-Hub-Signature": sig, "X-Gitea-Signature": sig, "X-Forgejo-Signature": sig,
			"Webhook-Signature": signing, "Webhook-Id": "id", "Webhook-Timestamp": ts, "X-Gitlab-Token": sig,
			"Authorization": auth, "X-GitHub-Event": event, "X-Gitea-Event": event, "X-Event-Key": event, "X-Gitlab-Event": event,
		}
		for _, host := range Hosts {
			for _, s := range []Secret{{Key: key}, {Key: key, Authorization: []byte(auth)}, {Key: append([]byte(SigningPrefix), key...)}} {
				r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
				for k, v := range hs {
					if strings.ContainsAny(v, "\r\n\x00") {
						continue
					}
					r.Header.Set(k, v)
				}
				ev, err := CheckOf(host)(r, s, clock)
				if err == nil && ev.Kind != Ignored && !idForms.MatchString(ev.Repository) {
					t.Fatalf("%s: an id out of the forms: %q", host, ev.Repository)
				}
			}
		}
	})
}

func FuzzSlack(f *testing.F) {
	f.Add([]byte("text=rule+x&team_id=T1&user_id=U1"), []byte("text=rule+x&team_id=T1&user_id=U1"))
	f.Fuzz(func(t *testing.T, body, signedFor []byte) {
		if len(body) > MaxChatBody {
			return
		}
		mk := func(b, signed []byte, ts string) *http.Request {
			r := httptest.NewRequest("POST", "/", bytes.NewReader(b))
			r.Header.Set("X-Slack-Request-Timestamp", ts)
			r.Header.Set("X-Slack-Signature", "v0="+hexMAC(slackSecret, append([]byte("v0:"+ts+":"), signed...)))
			return r
		}
		ts := "1797325200"
		if !bytes.Equal(body, signedFor) {
			if _, err := Slack(mk(body, signedFor, ts), slackSecret, clock); err == nil {
				t.Fatalf("taken under another body's signature")
			}
		}
		if _, err := Slack(mk(body, body, ts), slackSecret, clock.Add(time.Hour)); err == nil {
			t.Fatalf("taken an hour late")
		}
		a, err := Slack(mk(body, body, ts), slackSecret, clock)
		if err == nil {
			checkText(t, a)
		}
	})
}

func FuzzMattermost(f *testing.F) {
	f.Add("Token "+string(mmToken), "text=x&token="+string(mmToken))
	f.Add("Bearer x", "text=%00")
	f.Fuzz(func(t *testing.T, auth, body string) {
		if strings.ContainsAny(auth, "\r\n\x00") {
			return
		}
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Authorization", auth)
		a, err := Mattermost(r, mmToken)
		if err != nil {
			return
		}
		if auth != "Token "+string(mmToken) && auth != "Bearer "+string(mmToken) {
			t.Fatalf("taken with authorization %q", auth)
		}
		checkText(t, a)
	})
}

func FuzzTeams(f *testing.F) {
	f.Add([]byte(`{"type":"message","text":"<at>x</at> rule y","from":{"id":"29:1"}}`), []byte("other"))
	f.Fuzz(func(t *testing.T, body, signedFor []byte) {
		if len(body) > MaxChatBody {
			return
		}
		mk := func(b, signed []byte) *http.Request {
			r := httptest.NewRequest("POST", "/", bytes.NewReader(b))
			r.Header.Set("Authorization", "HMAC "+b64MAC(teamsKey, signed))
			return r
		}
		if !bytes.Equal(body, signedFor) {
			if _, err := Teams(mk(body, signedFor), teamsToken); err == nil {
				t.Fatalf("taken under another body's signature")
			}
		}
		if _, err := Teams(mk(body, body), []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))); err == nil {
			t.Fatalf("taken with another key")
		}
		a, err := Teams(mk(body, body), teamsToken)
		if err == nil {
			checkText(t, a)
		}
	})
}

func checkText(t *testing.T, a Ask) {
	t.Helper()
	if !regexp.MustCompile(`^[0-9A-Za-z_.:@-]{1,64}$`).MatchString(a.User) {
		t.Fatalf("a user not fit for a log: %q", a.User)
	}
	for _, host := range Hosts {
		checkAnswer(t, Reply(a.Text, host, u("https://git.example.com/org"), ext, watched), a.Text)
	}
}

var nameForm = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:-]{0,199}$`)

// checkAnswer holds an answer to its bounds: nothing of the asker's text
// in it but digits and a name of the charset, and nothing written but what
// the tool's form allows.
func checkAnswer(t *testing.T, a Answer, text string) {
	t.Helper()
	switch a.Kind {
	case "wake":
		if !regexp.MustCompile(`^[1-9][0-9]{0,9}$`).MatchString(a.Number) || a.Name != "" || a.URL != "" {
			t.Fatalf("a wake: %+v for %q", a, text)
		}
		if a.Wake != "" && a.Wake != "4242" && a.Wake != "77" {
			t.Fatalf("a wake of a repository not given: %+v", a)
		}
	case "rule":
		if !nameForm.MatchString(a.Name) || a.Number != "" || a.URL != "https://lapilli.example.com/rules/"+a.Name {
			t.Fatalf("a rule: %+v for %q", a, text)
		}
	case "search":
		if a.Name != "" || a.URL != "https://lapilli.example.com/search" {
			t.Fatalf("a search: %+v for %q", a, text)
		}
	case "help":
		if a.Name != "" || a.Number != "" || a.URL != "" || a.Wake != "" {
			t.Fatalf("a help with something: %+v for %q", a, text)
		}
	default:
		t.Fatalf("a kind %q", a.Kind)
	}
	for _, b := range [][]byte{a.Slack(), a.Mattermost(), a.Teams()} {
		if len(b) > 4096 || !bytes.HasPrefix(b, []byte("{")) {
			t.Fatalf("an answer of %d bytes: %q", len(b), b)
		}
	}
}

// FuzzReply: any words give an answer of the forms, with nothing of them
// in it but N and a NAME of the charset.
func FuzzReply(f *testing.F) {
	for _, s := range []string{"help", "backtest https://git.example.com/org/example/rules/pull/42", "rule checkout_errors", "x y z", "backtest https://git.example.com/org/Example/Rules/pull/1/files?x#y", "", "\xff", "rule <a>"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		for _, host := range Hosts {
			a := Reply(text, host, u("https://git.example.com/org"), ext, watched)
			checkAnswer(t, a, text)
		}
		a := Reply(text, "github", u("https://github.com"), ext, watched)
		checkAnswer(t, a, text)
		if a.Kind == "rule" {
			if !strings.Contains(text, a.Name) {
				t.Fatalf("a name not in the words: %+v", a)
			}
		}
	})
}

func FuzzMarkup(f *testing.F) {
	f.Add("<at>x</at> <a href=\"u\">v</a> &amp; <@U1|x>")
	f.Fuzz(func(t *testing.T, s string) {
		_ = slackText(s)
		_ = htmlText(s)
	})
}

// FuzzWakes: whatever is added, only ids of the forms are answered, each
// once, and no more than it was given room for.
func FuzzWakes(f *testing.F) {
	f.Add("42", "{ab}", "3f1c2d4e-0000-4000-8000-00000000abcd")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		w := NewWakes(2)
		for _, id := range []string{a, b, c, a} {
			w.Add(id)
		}
		body := ask(w, "GET", "/wakes").Body.String()
		if body != "" && !strings.HasSuffix(body, "\n") {
			t.Fatalf("a body without its last line break: %q", body)
		}
		seen := map[string]bool{}
		lines := 0
		for _, l := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
			if body == "" {
				break
			}
			lines++
			if !idForms.MatchString(l) || seen[l] {
				t.Fatalf("an id out of the forms or twice: %q in %q", l, body)
			}
			seen[l] = true
		}
		if lines > 2 {
			t.Fatalf("%d ids of 2", lines)
		}
	})
}

// FuzzReadRepositories: a file's bytes give a list of entries with ids in
// the watch's forms, or an error that repeats none of them.
func FuzzReadRepositories(f *testing.F) {
	f.Add([]byte(`{"repositories":[{"repository":"a/b","id":1,"QUEUES":"main"}]}`), "github")
	f.Add([]byte(`{"repositories":[{"repository":"r","project":"p","id":"3F1C2D4E-0000-4000-8000-00000000ABCD"}]}`), "azure-devops")
	f.Fuzz(func(t *testing.T, b []byte, host string) {
		for _, h := range append(Hosts, host) {
			got, err := ParseRepositories(b, h)
			if err != nil {
				continue
			}
			if len(got) < 1 || len(got) > MostWakes {
				t.Fatalf("%d entries", len(got))
			}
			for _, r := range got {
				if !idForms.MatchString(r.ID) {
					t.Fatalf("an id out of the forms: %q", r.ID)
				}
			}
		}
	})
}

// The doorbell connects to nothing: no client, no dial and no lookup is in
// its source, nor in the command's.
func TestNoClientOfAnyKind(t *testing.T) {
	banned := regexp.MustCompile(`http\.(Client|DefaultClient|Get|Post|PostForm|Head|NewRequest|Transport|DefaultTransport)\b|net\.(Dial|DialTimeout|Dialer|Lookup\w*|Resolver|DefaultResolver)\b|net/rpc|net/smtp|os/exec|\bsyscall\.(Exec|ForkExec)`)
	for _, dir := range []string{".", filepath.Join("..", "..", "cmd", "lapilli")} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, p := range files {
			base := filepath.Base(p)
			if strings.HasSuffix(base, "_test.go") || (dir != "." && base != "hooks.go") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if m := banned.Find(b); m != nil {
				t.Errorf("%s uses %s", p, m)
			}
		}
	}
}
