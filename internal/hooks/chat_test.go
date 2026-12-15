package hooks

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	slackSecret = []byte("8f742231b10e8888abcd99yyyzzz85a5")
	mmToken     = []byte("mm-token-0123456789abcdef0123456789")
	teamsKey    = bytes.Repeat([]byte{9}, 32)
	teamsToken  = []byte(base64.StdEncoding.EncodeToString(teamsKey))
)

func slackReq(text string, now time.Time, extra string) (*http.Request, []byte) {
	form := url.Values{"text": {text}, "team_id": {"T0001"}, "user_id": {"U2147483697"}, "command": {"/lapilli"}}
	body := []byte(form.Encode() + extra)
	ts := fmt.Sprint(now.Unix())
	r := httptest.NewRequest("POST", "/v1/chat/slack", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Slack-Request-Timestamp", ts)
	r.Header.Set("X-Slack-Signature", "v0="+hexMAC(slackSecret, []byte("v0:"+ts+":"+string(body))))
	return r, body
}

func mmReq(text, bodyToken string) *http.Request {
	form := url.Values{"text": {text}, "user_id": {"u1x"}}
	if bodyToken != "" {
		form.Set("token", bodyToken)
	}
	r := httptest.NewRequest("POST", "/v1/chat/mattermost", strings.NewReader(form.Encode()))
	r.Header.Set("Authorization", "Token "+string(mmToken))
	return r
}

func teamsReq(text string) (*http.Request, []byte) {
	body, _ := json.Marshal(map[string]any{"type": "message", "text": text, "from": map[string]string{"id": "29:1abc", "name": "Someone"}})
	r := httptest.NewRequest("POST", "/v1/chat/teams", bytes.NewReader(body))
	r.Header.Set("Authorization", "HMAC "+b64MAC(teamsKey, body))
	return r, body
}

func TestSlackVerifiesAndReadsTheWords(t *testing.T) {
	r, _ := slackReq("backtest <https://github.com/example/rules/pull/42|the PR>", clock, "")
	a, err := Slack(r, slackSecret, clock)
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != "backtest https://github.com/example/rules/pull/42" || a.User != "T0001:U2147483697" || a.Check {
		t.Errorf("got %+v", a)
	}
	r, _ = slackReq("rule a &amp; b <@U1> <#C1|x> <!here>", clock, "&ssl_check=1")
	if a, err = Slack(r, slackSecret, clock); err != nil || a.Text != "rule a & b" && strings.Join(strings.Fields(a.Text), " ") != "rule a & b" || !a.Check {
		t.Errorf("got %+v, %v", a, err)
	}
}

func TestSlackEveryByteOfTheSignatureAndOfASmallBodyChangedIsRefused(t *testing.T) {
	r, body := slackReq("rule x", clock, "")
	sig := r.Header.Get("X-Slack-Signature")
	mk := func(sig string, body []byte, ts string) *http.Request {
		r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
		r.Header.Set("X-Slack-Request-Timestamp", ts)
		r.Header.Set("X-Slack-Signature", sig)
		return r
	}
	ts := r.Header.Get("X-Slack-Request-Timestamp")
	for i := range sig {
		b := []byte(sig)
		b[i] = other(b[i])
		if _, err := Slack(mk(string(b), body, ts), slackSecret, clock); err == nil {
			t.Errorf("signature byte %d changed was taken", i)
		}
	}
	for i := range body {
		b := bytes.Clone(body)
		b[i] ^= 1
		if _, err := Slack(mk(sig, b, ts), slackSecret, clock); err == nil {
			t.Errorf("body byte %d changed was taken", i)
		}
	}
	for _, v := range []string{"", "v1=" + sig[3:], sig[:len(sig)-2], strings.ToUpper(sig)} {
		if _, err := Slack(mk(v, body, ts), slackSecret, clock); err == nil {
			t.Errorf("signature %q was taken", v)
		}
	}
	// The timestamp is in what is signed.
	if _, err := Slack(mk(sig, body, fmt.Sprint(clock.Unix()+1)), slackSecret, clock); err == nil {
		t.Errorf("another timestamp was taken")
	}
	if _, err := Slack(mk(sig, body, ts), []byte("another secret another secret 123"), clock); err == nil {
		t.Errorf("another secret was taken")
	}
}

func TestSlackTimestampAt300And301Seconds(t *testing.T) {
	for _, tc := range []struct {
		off int
		ok  bool
	}{{0, true}, {300, true}, {-300, true}, {301, false}, {-301, false}} {
		r, _ := slackReq("rule x", clock.Add(time.Duration(tc.off)*time.Second), "")
		if _, err := Slack(r, slackSecret, clock); (err == nil) != tc.ok {
			t.Errorf("%d seconds: %v, want ok %v", tc.off, err, tc.ok)
		}
	}
	for _, ts := range []string{"", "x", "1.5", "-5", strings.Repeat("9", 13)} {
		r, _ := slackReq("rule x", clock, "")
		r.Header.Set("X-Slack-Request-Timestamp", ts)
		if _, err := Slack(r, slackSecret, clock); err == nil {
			t.Errorf("timestamp %q was taken", ts)
		}
	}
}

func TestMattermostTokenIsCheckedBeforeTheBodyAndInIt(t *testing.T) {
	a, err := Mattermost(mmReq("backtest x", ""), mmToken)
	if err != nil || a.Text != "backtest x" || a.User != "u1x" {
		t.Errorf("got %+v, %v", a, err)
	}
	if _, err = Mattermost(mmReq("x", string(mmToken)), mmToken); err != nil {
		t.Errorf("the token in the body too: %v", err)
	}
	if _, err = Mattermost(mmReq("x", "wrong"), mmToken); err == nil {
		t.Errorf("a wrong token in the body was taken")
	}
	r := mmReq("x", "")
	r.Header.Set("Authorization", "Bearer "+string(mmToken))
	if _, err = Mattermost(r, mmToken); err != nil {
		t.Errorf("Bearer: %v", err)
	}
	for _, h := range []string{"", "Token", "Token " + string(mmToken) + "x", "Basic " + string(mmToken), "token " + string(mmToken), string(mmToken), "Token  " + string(mmToken)} {
		cb := &countBody{r: strings.NewReader("text=x")}
		r := httptest.NewRequest("POST", "/", cb)
		if h != "" {
			r.Header.Set("Authorization", h)
		}
		if _, err := Mattermost(r, mmToken); err == nil || cb.n != 0 {
			t.Errorf("authorization %q: %v, read %d bytes", h, err, cb.n)
		}
	}
}

func TestTeamsUsesTheKeyDecodedAndEveryByteMatters(t *testing.T) {
	r, body := teamsReq("<at>Lapilli</at>&nbsp;rule&nbsp;checkout_errors")
	a, err := Teams(r, teamsToken)
	if err != nil || strings.Join(strings.Fields(a.Text), " ") != "rule checkout_errors" || a.User != "29:1abc" {
		t.Fatalf("got %+v, %v", a, err)
	}
	// The token used as it is, in place of decoded, is refused.
	asIs := httptest.NewRequest("POST", "/", bytes.NewReader(body))
	asIs.Header.Set("Authorization", "HMAC "+b64MAC(teamsToken, body))
	if _, err := Teams(asIs, teamsToken); err == nil {
		t.Errorf("a signature by the token as it is was taken")
	}
	sig := r.Header.Get("Authorization")
	mk := func(a string, b []byte) *http.Request {
		r := httptest.NewRequest("POST", "/", bytes.NewReader(b))
		r.Header.Set("Authorization", a)
		return r
	}
	for i := len("HMAC "); i < len(sig); i++ {
		b := []byte(sig)
		b[i] = other(b[i])
		if string(b) == sig {
			continue
		}
		if _, err := Teams(mk(string(b), body), teamsToken); err == nil {
			t.Errorf("signature byte %d changed was taken", i)
		}
	}
	for i := range body {
		b := bytes.Clone(body)
		b[i] ^= 1
		if _, err := Teams(mk(sig, b), teamsToken); err == nil {
			t.Errorf("body byte %d changed was taken", i)
		}
	}
	if _, err := Teams(mk(sig, body), []byte("not base64 !!")); err == nil {
		t.Errorf("a token that isn't base64 was taken")
	}
	for _, h := range []string{"", "HMAC", "hmac " + sig[5:], "Bearer " + sig[5:], sig + "="} {
		if _, err := Teams(mk(h, body), teamsToken); err == nil {
			t.Errorf("authorization %q was taken", h)
		}
	}
}

func TestBodiesPastTheChatBoundAreTooLarge(t *testing.T) {
	big := bytes.Repeat([]byte{'a'}, MaxChatBody+1)
	r := httptest.NewRequest("POST", "/", bytes.NewReader(big))
	r.Header.Set("Authorization", "Token "+string(mmToken))
	if _, err := Mattermost(r, mmToken); !TooLarge(err) {
		t.Errorf("mattermost: %v", err)
	}
	ts := fmt.Sprint(clock.Unix())
	r = httptest.NewRequest("POST", "/", bytes.NewReader(big))
	r.Header.Set("X-Slack-Request-Timestamp", ts)
	r.Header.Set("X-Slack-Signature", "v0="+hexMAC(slackSecret, []byte("v0:"+ts+":"+string(big))))
	if _, err := Slack(r, slackSecret, clock); !TooLarge(err) {
		t.Errorf("slack: %v", err)
	}
	r = httptest.NewRequest("POST", "/", bytes.NewReader(big))
	r.Header.Set("Authorization", "HMAC "+b64MAC(teamsKey, big))
	if _, err := Teams(r, teamsToken); !TooLarge(err) {
		t.Errorf("teams: %v", err)
	}
}

func u(s string) *url.URL {
	x, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return x
}

var (
	ext     = u("https://lapilli.example.com")
	watched = []Repository{{ID: "4242", Name: "Example/Rules"}, {ID: "77", Name: "example/other"}}
)

func TestReplyBacktestLinksOfEachHostWakeTheWatchedRepository(t *testing.T) {
	az := []Repository{{ID: "3f1c2d4e-0000-4000-8000-00000000abcd", Name: "rules", Project: "Team-A"}}
	gl := []Repository{{ID: "77", Name: "group/sub/project"}}
	bb := []Repository{{ID: "{b5a8c0de-0000-4000-8000-0000000000ab}", Name: "ws/rules"}}
	for _, tc := range []struct {
		host, web, text string
		repos           []Repository
		n, wake         string
	}{
		{"github", "https://github.com", "backtest https://github.com/example/rules/pull/42", watched, "42", "4242"},
		{"github", "https://github.com", "backtest https://github.com/example/rules/pull/42/files", watched, "42", "4242"},
		{"github", "https://github.com", "backtest https://github.com/example/rules/pull/42?diff=split#discussion_r1", watched, "42", "4242"},
		{"github", "https://github.com", "backtest https://GitHub.com/EXAMPLE/rules/pull/9/", watched, "9", "4242"},
		{"github", "https://github.com", "BACKTEST https://github.com/example/other/pull/1", watched, "1", "77"},
		{"github", "https://github.com", "backtest https://github.com/example/unwatched/pull/42", watched, "42", ""},
		{"github", "https://github.example.org/git", "backtest https://github.example.org/git/example/rules/pull/42", watched, "42", "4242"},
		{"gitlab", "https://gitlab.com", "backtest https://gitlab.com/group/sub/project/-/merge_requests/5/diffs", gl, "5", "77"},
		{"gitlab", "https://gitlab.com", "backtest https://gitlab.com/group/sub/other/-/merge_requests/5", gl, "5", ""},
		{"gitea", "https://git.example.com", "backtest https://git.example.com/example/rules/pulls/12", watched, "12", "4242"},
		{"bitbucket", "https://bitbucket.org", "backtest https://bitbucket.org/ws/rules/pull-requests/3/overview", bb, "3", "{b5a8c0de-0000-4000-8000-0000000000ab}"},
		{"azure-devops", "https://dev.azure.com/org", "backtest https://dev.azure.com/org/Team-A/_git/rules/pullrequest/8", az, "8", "3f1c2d4e-0000-4000-8000-00000000abcd"},
		{"azure-devops", "https://dev.azure.com/org", "backtest https://dev.azure.com/org/team-a/_git/other/pullrequest/8", az, "8", ""},
	} {
		got := Reply(tc.text, tc.host, u(tc.web), ext, tc.repos)
		if got.Kind != "wake" || got.Number != tc.n || got.Wake != tc.wake {
			t.Errorf("%s: got %+v, want wake #%s of %q", tc.text, got, tc.n, tc.wake)
		}
	}
}

func TestAWatchedAndAnUnwatchedLinkAreAnsweredWithTheSameBytes(t *testing.T) {
	a := Reply("backtest https://github.com/example/rules/pull/42", "github", u("https://github.com"), ext, watched)
	b := Reply("backtest https://github.com/example/nobody/pull/42", "github", u("https://github.com"), ext, watched)
	if a.Wake == "" || b.Wake != "" {
		t.Fatalf("wakes %q, %q", a.Wake, b.Wake)
	}
	for name, f := range map[string]func(Answer) []byte{"slack": Answer.Slack, "mattermost": Answer.Mattermost, "teams": Answer.Teams} {
		if !bytes.Equal(f(a), f(b)) {
			t.Errorf("%s: %s and %s differ", name, f(a), f(b))
		}
	}
}

func TestReplyHelpForWhatIsntALinkOfTheHost(t *testing.T) {
	web := u("https://github.com")
	for _, text := range []string{
		"", "help", "HELP me", "backtest", "backtest a b",
		"backtest https://gitlab.com/example/rules/pull/42",
		"backtest http://github.com/example/rules/pull/42",
		"backtest https://user:pw@github.com/example/rules/pull/42",
		"backtest https://github.com@evil.example/example/rules/pull/42",
		"backtest https://github.com/example/../rules/pull/42",
		"backtest https://github.com/example/%2e%2e/pull/42",
		"backtest https://github.com/example/rules/pull/4x",
		"backtest https://github.com/example/rules/pull/0",
		"backtest https://github.com/example/rules/pull/042",
		"backtest https://github.com/example/rules/pull/99999999999",
		"backtest https://github.com/example/rules/pull/",
		"backtest https://github.com/example/rules/issues/42",
		"backtest https://github.com//rules/pull/42",
		"backtest https://github.com/example/rules/pull/42\x00",
		"backtest https://github.example.org/example/rules/pull/42",
		"backtest example/rules#42",
		"rule a b",
		"backtest " + strings.Repeat("a", 1100),
		"\xff\xfe",
	} {
		if got := Reply(text, "github", web, ext, watched); got.Kind != "help" {
			t.Errorf("%q: got %+v, want the help", text, got)
		}
	}
	if got := Reply("backtest https://github.com/example/rules/pull/42", "github", nil, ext, watched); got.Kind != "help" {
		t.Errorf("no web URL: %+v", got)
	}
}

func TestReplyRuleNamesAreLinkedAsServeLinksThem(t *testing.T) {
	for _, name := range []string{"checkout_errors", "HighLatency", "a.b:c-d", "_x", "9lives", "node:cpu:rate5m", strings.Repeat("a", 200)} {
		for _, text := range []string{"rule " + name, name, "RULE " + name} {
			got := Reply(text, "github", u("https://github.com"), ext, watched)
			want := "https://lapilli.example.com/rules/" + url.PathEscape(name)
			if got.Kind != "rule" || got.Name != name || got.URL != want {
				t.Errorf("%q: got %+v, want a rule link %s", text, got, want)
			}
		}
	}
	for _, name := range []string{"has space", "a<b", "a`b", "a|b", "a*b", ".hidden", "-x", ":x", "a/b", "a%2Fb", "a\\b", strings.Repeat("a", 201), "ünï", "..", "a\"b", "a&b", "a_b*"} {
		got := Reply("rule "+name, "github", u("https://github.com"), ext, watched)
		if strings.Contains(name, " ") {
			if got.Kind != "help" {
				t.Errorf("%q: %+v", name, got)
			}
			continue
		}
		if got.Kind != "search" || got.URL != "https://lapilli.example.com/search" || got.Name != "" {
			t.Errorf("%q: got %+v, want the search link", name, got)
		}
		for _, b := range [][]byte{got.Slack(), got.Mattermost(), got.Teams()} {
			if strings.Contains(string(b), name) && len(name) > 1 {
				t.Errorf("%q: the answer says it: %s", name, b)
			}
		}
	}
}

var slackBrackets = regexp.MustCompile(`<https://lapilli\.example\.com[^<>|\s]*\|[^<>|]*>`)

func TestEachAnswerIsValidJSONOfItsToolsFormAndSmall(t *testing.T) {
	web := u("https://github.com")
	for _, text := range []string{"help", "backtest https://github.com/example/rules/pull/42", "rule checkout_errors", "rule bad name!", "x<y&z>", "backtest"} {
		a := Reply(text, "github", web, ext, watched)
		for _, f := range []struct {
			tool string
			body []byte
		}{{"slack", a.Slack()}, {"mattermost", a.Mattermost()}, {"teams", a.Teams()}} {
			var m map[string]string
			if err := json.Unmarshal(f.body, &m); err != nil {
				t.Fatalf("%s %q: %v", f.tool, text, err)
			}
			if len(f.body) > 4096 {
				t.Errorf("%s %q: %d bytes", f.tool, text, len(f.body))
			}
			switch f.tool {
			case "teams":
				if m["type"] != "message" || m["response_type"] != "" {
					t.Errorf("teams: %v", m)
				}
			default:
				if m["response_type"] != "ephemeral" {
					t.Errorf("%s %q: %v", f.tool, text, m)
				}
			}
			if f.tool == "slack" {
				rest := slackBrackets.ReplaceAllString(m["text"], "")
				if strings.ContainsAny(rest, "<>&") {
					t.Errorf("slack %q: text %q holds < > or & beside its link", text, m["text"])
				}
			}
			if m["text"] == "" {
				t.Errorf("%s %q: no text", f.tool, text)
			}
		}
	}
	if string(Busy().Slack()) == "" || !strings.Contains(string(Busy().Teams()), "busy") {
		t.Errorf("busy: %s", Busy().Teams())
	}
	// Slack's link is <URL|text>, Mattermost's and Teams' [text](URL).
	a := Reply("rule checkout_errors", "github", web, ext, watched)
	var sm, mm map[string]string
	_ = json.Unmarshal(a.Slack(), &sm)
	_ = json.Unmarshal(a.Mattermost(), &mm)
	if !strings.HasSuffix(sm["text"], " <https://lapilli.example.com/rules/checkout_errors|open its page>") || !strings.HasSuffix(mm["text"], " [open its page](https://lapilli.example.com/rules/checkout_errors)") {
		t.Errorf("slack %q mattermost %q", sm["text"], mm["text"])
	}
}

func TestTheWakeAnswerIsWordForWord(t *testing.T) {
	a := Reply("backtest https://github.com/example/rules/pull/42", "github", u("https://github.com"), ext, watched)
	var m map[string]string
	_ = json.Unmarshal(a.Mattermost(), &m)
	want := "Asked the watch to look at pull request #42's repository again: a head it hasn't backtested is backtested, and the pull request's comment and status say how it went. A head already backtested isn't run again: push a commit to ask again."
	if m["text"] != want {
		t.Errorf("got %q", m["text"])
	}
}

func TestTeamsMarkupIsTakenOff(t *testing.T) {
	for in, want := range map[string]string{
		"<at>Lapilli</at> rule x":                                         "rule x",
		"<at>Lapilli</at>&nbsp;rule&nbsp;x":                               "rule x",
		`<p>rule <b>x</b></p>`:                                            "rule x",
		`backtest <a href="https://h.example/a?b=1&amp;c=2">the link</a>`: "backtest https://h.example/a?b=1&c=2",
		"rule &lt;x&gt; &amp;amp; &quot;q&quot;":                          `rule <x> &amp; "q"`,
		"rule x <unclosed":                                                "rule x",
		"<at>Lapilli rule x":                                              "",
	} {
		if got := strings.Join(strings.Fields(htmlText(in)), " "); got != want {
			t.Errorf("htmlText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRateByTheClockGiven(t *testing.T) {
	r := NewRate(5)
	// Everyone's: 10 at once, then 5 a second.
	n := 0
	for i := 0; i < 20; i++ {
		if r.Allow(fmt.Sprintf("user-%d", i), clock) {
			n++
		}
	}
	if n != 10 {
		t.Errorf("%d answers at once, want 10", n)
	}
	if r.Allow("late", clock.Add(199*time.Millisecond)) { // 0.995 of a token
		t.Errorf("answered before a token was back")
	}
	if !r.Allow("late", clock.Add(200*time.Millisecond)) {
		t.Errorf("not answered 200 ms later")
	}
	r = NewRate(5)
	n = 0
	for i := 0; i < 50; i++ {
		if r.Allow(fmt.Sprintf("u%d", i), clock.Add(time.Duration(i)*time.Second)) {
			n++
		}
	}
	if n != 50 {
		t.Errorf("one an second is %d of 50", n)
	}
}

func TestRateOfAUser(t *testing.T) {
	r := NewRate(50)
	n := 0
	for i := 0; i < 10; i++ {
		if r.Allow("alice", clock) {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d at once, want 3", n)
	}
	if r.Allow("alice", clock.Add(999*time.Millisecond)) {
		t.Errorf("answered before a second")
	}
	if !r.Allow("alice", clock.Add(time.Second)) {
		t.Errorf("not answered after a second")
	}
	if !r.Allow("bob", clock) {
		t.Errorf("another user was held")
	}
	// A clock that goes back never gives a token.
	if r.Allow("alice", clock.Add(-time.Hour)) {
		t.Errorf("a clock gone back gave a token")
	}
}

func TestRateTableOf4096UsersIsFullThenFreesTheIdleOnes(t *testing.T) {
	r := NewRate(50)
	// 4096 users, each asking once, at different seconds so the all-rate holds.
	at := clock
	for i := 0; i < MostUsers; i++ {
		at = at.Add(100 * time.Millisecond)
		if !r.Allow(fmt.Sprintf("u%d", i), at) {
			t.Fatalf("user %d was refused", i)
		}
	}
	if len(r.users) != MostUsers {
		t.Fatalf("%d users kept", len(r.users))
	}
	// A new one, at once: nobody's bucket has filled again but the first
	// ones' (a user's bucket fills in 2 seconds): the last 20 are still not.
	if !r.Allow("new", at.Add(10*time.Millisecond)) {
		t.Errorf("a new user was refused while old buckets had filled")
	}
	// A table of users all busy: a new one is refused.
	r = NewRate(50)
	for i := 0; i < MostUsers; i++ {
		r.users[fmt.Sprintf("u%d", i)] = &bucket{tokens: 0, at: clock}
	}
	if r.Allow("new", clock) {
		t.Errorf("a user new to a full table was answered")
	}
	if len(r.users) != MostUsers {
		t.Errorf("%d users", len(r.users))
	}
	if !r.Allow("u1", clock.Add(time.Second)) {
		t.Errorf("a user in the table was refused after a second")
	}
}
