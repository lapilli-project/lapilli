package main

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// --chat-format says what each of serve's Slack-style destinations takes: a
// bare FORMAT all of them, NAME=FORMAT one, over it, in whatever order.
func TestServeChatFormat(t *testing.T) {
	parallel(t)
	rules := write(t, "rules.yaml", "groups:\n  - name: shop\n    rules:\n      - {alert: Errors, expr: errors > 1}\n")
	config := write(t, "config.yaml", "teams: []\n")
	hook := write(t, "hook", "https://chat.example/hook\n")
	base := []string{"--prometheus", "http://127.0.0.1:1", "--rules", rules, "--config", config}
	with := []string{"--slack-webhook-file", hook, "--team-digest", "payments=" + hook, "--report-dest", "ops=" + hook,
		"--notify-webhook-file", hook, "--webhook-dest", "shop-hook=" + hook}
	read := func(args ...string) (map[string]string, error) {
		st, err := readServe(append(append([]string{}, base...), args...), false)
		return st.cfg.ChatFormats, err
	}
	for _, c := range []struct {
		args []string
		want map[string]string
	}{
		{nil, map[string]string{}},
		{[]string{"--chat-format", "teams"}, map[string]string{"slack": "teams", "team:payments": "teams", "ops": "teams"}},
		{[]string{"--chat-format", "ops=google-chat", "--chat-format=teams", "--chat-format=team:payments=slack"},
			map[string]string{"slack": "teams", "team:payments": "slack", "ops": "google-chat"}},
		{[]string{"--chat-format", "slack=google-chat", "--chat-format", "slack=google-chat"}, map[string]string{"slack": "google-chat"}},
	} {
		got, err := read(append(append([]string{}, with...), c.args...)...)
		if err != nil || !maps.Equal(got, c.want) {
			t.Errorf("%v: %v %v, want %v", c.args, got, err, c.want)
		}
	}
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"--chat-format", "mattermost"}, "want a format, one of slack, teams, google-chat"},
		{[]string{"--chat-format", "ops=mattermost"}, "want a format, one of"},
		{[]string{"--chat-format", "ops="}, "want a format, one of"},
		{[]string{"--chat-format", "nobody=teams"}, `no flag gives a chat destination called "nobody"`},
		{[]string{"--chat-format", "team:shop=teams"}, `no flag gives a chat destination called "team:shop"`},
		{[]string{"--chat-format", "=teams"}, `no flag gives a chat destination called ""`},
		{[]string{"--chat-format", "webhook=teams"}, "webhook takes JSON"},
		{[]string{"--chat-format", "shop-hook=teams"}, "shop-hook takes JSON"},
		{[]string{"--chat-format", "ops=teams", "--chat-format", "ops=slack"}, "given as teams already"},
		{[]string{"--chat-format", "teams", "--chat-format", "slack"}, "given as teams already"},
	} {
		if _, err := read(append(append([]string{}, with...), c.args...)...); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%v: %v, want %q", c.args, err, c.says)
		}
	}
	if _, err := read("--notify-webhook-file", hook, "--chat-format", "teams"); err == nil || !strings.Contains(err.Error(), "--chat-format is for a chat's webhook") {
		t.Errorf("with no chat: %v", err)
	}
	// Read where the secrets aren't, as preflight --offline does.
	st, err := readServe(append(append([]string{}, base...), "--chat-format", "slack=teams", "--slack-webhook-file", "/not/here"), true)
	if err != nil || st.cfg.ChatFormats["slack"] != "teams" {
		t.Errorf("offline: %v %v", st.cfg.ChatFormats, err)
	}
}

// verdict posts its report as --chat-format's chat takes it.
func TestVerdictChatFormat(t *testing.T) {
	parallel(t)
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer srv.Close()
	firings := write(t, "firings.jsonl", `{"rule":"Errors","start":"2026-11-01T21:01:00Z","end":"2026-11-01T21:30:00Z"}`+"\n")
	incidents := write(t, "incidents.yaml", "incidents:\n  - {id: INC-7, start: 2026-11-01T21:00:00Z}\n")
	hook := write(t, "hook", srv.URL)
	base := "verdict --firings " + firings + " --incidents " + incidents + " --from 2026-11-01T00:00:00Z --to 2026-11-02T00:00:00Z"
	for format, starts := range map[string]string{
		"slack":       `{"text":"` + "```" + `\nLapilli`,
		"google-chat": `{"text":"` + "```" + `\nLapilli`,
		"teams":       `{"type":"message","attachments":[`,
	} {
		var stdout, stderr bytes.Buffer
		if code := run(strings.Fields(base+" --slack-webhook-file "+hook+" --chat-format "+format), &stdout, &stderr); code != 0 || !strings.HasPrefix(body, starts) {
			t.Errorf("%s: exit %d, %s, posted %.80s", format, code, stderr.String(), body)
		}
	}
	for args, want := range map[string]string{
		" --chat-format teams":                                                       "give it too",
		" --slack-webhook-file " + hook + " --chat-format x":                         "want a format",
		" --slack-webhook-file " + hook + " --chat-format a=teams":                   "want a format",
		" --slack-webhook-file " + hook + " --chat-format teams --chat-format slack": "given as teams already",
	} {
		var stdout, stderr bytes.Buffer
		if code := run(strings.Fields(base+args), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", args, code, stderr.String(), want)
		}
	}
}
