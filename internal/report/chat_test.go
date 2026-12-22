package report

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// hook is a test server's URL in a file, and the last body posted to it.
func hook(t *testing.T) (file string, body *string) {
	t.Helper()
	body = new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*body = string(b)
	}))
	t.Cleanup(srv.Close)
	file = filepath.Join(t.TempDir(), "hook")
	os.WriteFile(file, []byte(srv.URL+"\n"), 0o600)
	return file, body
}

// What goes to Slack, byte for byte: a report, a line and a template.
func TestSlackBodies(t *testing.T) {
	file, body := hook(t)
	ctx := context.Background()
	for _, c := range []struct {
		name string
		send func() error
		want string
	}{
		{"report", func() error { return Chat{File: file}.Report(ctx, "a  <!channel> & ```x```\n  b") },
			`{"text":"` + "```" + `\na  \u0026lt;!channel\u0026gt; \u0026amp; '''x'''\n  b\n` + "```" + `"}`},
		{"line", func() error {
			return Chat{File: file, Format: SlackFormat}.Line(ctx, "lapilli: <@U1> & *x*", "https://l.example/a")
		},
			`{"mrkdwn":false,"text":"lapilli: \u0026lt;@U1\u0026gt; \u0026amp; *x* https://l.example/a","unfurl_links":false,"unfurl_media":false}`},
		{"template", func() error {
			return Chat{File: file}.Markup(ctx, "*new* <https://l.example|open> <!here>")
		},
			`{"mrkdwn":true,"text":"*new* \u003chttps://l.example|open\u003e \u003c!here\u003e","unfurl_links":false,"unfurl_media":false}`},
	} {
		if err := c.send(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if *body != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, *body, c.want)
		}
	}
}

// card is a Teams post's body around its blocks.
func card(blocks string) string {
	return `{"type":"message","attachments":[{"contentType":"application/vnd.microsoft.card.adaptive","contentUrl":null,` +
		`"content":{"$schema":"http://adaptivecards.io/schemas/adaptive-card.json","type":"AdaptiveCard","version":"1.2","body":[` +
		blocks + `],"msteams":{"width":"Full"}}}]}`
}

// What goes to Teams and Google Chat: a report, a line and a template.
func TestOtherChatBodies(t *testing.T) {
	file, body := hook(t)
	ctx := context.Background()
	teams, google := Chat{File: file, Format: TeamsFormat}, Chat{File: file, Format: GoogleChatFormat}
	nb := "\u00a0"
	link := "https://l.example/a_(b)"
	for _, c := range []struct {
		name string
		send func() error
		want string
	}{
		{"teams report", func() error { return teams.Report(ctx, " a  b c\n  d ```") },
			card(`{"type":"RichTextBlock","inlines":[{"type":"TextRun","text":"` + nb + `a` + nb + nb + `b c\n` + nb + nb + "d ```" + `","fontType":"Monospace"}]}`)},
		{"teams line", func() error { return teams.Line(ctx, "lapilli: *x*\n [y](z)", link) },
			card(`{"type":"RichTextBlock","inlines":[{"type":"TextRun","text":"lapilli: *x*\n` + nb + `[y](z)"}]},` +
				`{"type":"TextBlock","text":"[https://l.example/a_%28b%29](https://l.example/a_%28b%29)","wrap":true}`)},
		{"teams line without a link", func() error { return teams.Line(ctx, "x", "") },
			card(`{"type":"RichTextBlock","inlines":[{"type":"TextRun","text":"x"}]}`)},
		{"teams template", func() error { return teams.Markup(ctx, "**new**  [open](https://l.example)") },
			card(`{"type":"TextBlock","text":"**new**  [open](https://l.example)","wrap":true}`)},
		{"google report", func() error { return google.Report(ctx, "a  <users/all> ``` `x`") },
			"{\"text\":\"```\\na  \\u003c\u200busers/all\\u003e ''' `x`\\n```\"}"},
		{"google line", func() error { return google.Line(ctx, "made `<users/all>` *x*", link) },
			"{\"text\":\"made '\\u003c\u200busers/all\\u003e' *x* " + link + "\"}"},
		{"google template", func() error { return google.Markup(ctx, "*new* <https://l.example|open> <users/all>") },
			`{"text":"*new* \u003chttps://l.example|open\u003e \u003cusers/all\u003e"}`},
	} {
		if err := c.send(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if *body != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, *body, c.want)
		}
	}
}

// cardText is the text of a posted card's first block, or a Google Chat
// message's.
func cardText(t *testing.T, body string) string {
	t.Helper()
	var m struct {
		Text        string
		Attachments []struct {
			Content struct {
				Body []struct {
					Text    string
					Inlines []struct{ Text string }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Attachments) == 0 {
		return m.Text
	}
	b := m.Attachments[0].Content.Body[0]
	if len(b.Inlines) > 0 {
		return b.Inlines[0].Text
	}
	return b.Text
}

// A long post is cut to what the chat takes by the size of its body, at a
// letter's end, whatever its letters take in JSON.
func TestOtherChatsCut(t *testing.T) {
	file, body := hook(t)
	ctx := context.Background()
	link := "https://l.example/a"
	for name, text := range map[string]string{
		"ascii":     strings.Repeat("a", 300_000),
		"multibyte": strings.Repeat("가나 ", 40_000),
		"escaped":   strings.Repeat("<\"\\\x01", 20_000),
		"spaces":    strings.Repeat("a  ", 40_000),
		"fences":    strings.Repeat("```<", 20_000),
	} {
		for format, most := range map[string]int{TeamsFormat: 27_000, GoogleChatFormat: 31_000} {
			chat := Chat{File: file, Format: format}
			for kind, send := range map[string]func() error{
				"report":   func() error { return chat.Report(ctx, text) },
				"line":     func() error { return chat.Line(ctx, text, link) },
				"template": func() error { return chat.Markup(ctx, text) },
			} {
				if err := send(); err != nil {
					t.Fatal(err)
				}
				// As full as it can be: within one letter's bytes, or so.
				if len(*body) > most || len(*body) < most-40 {
					t.Errorf("%s %s %s: a body of %d bytes, for %d", name, format, kind, len(*body), most)
				}
				got := cardText(t, *body)
				end := "\n…"
				if format == GoogleChatFormat && kind == "report" {
					end += "\n```"
				}
				if format == GoogleChatFormat && kind == "line" {
					end += " " + link
				}
				if !strings.HasSuffix(got, end) || !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
					t.Errorf("%s %s %s: ends %q", name, format, kind, got[max(len(got)-30, 0):])
				}
				if format == TeamsFormat && kind == "line" && !strings.Contains(*body, "["+link+"]("+link+")") {
					t.Errorf("%s: the cut line lost its link", name)
				}
			}
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A post in Slack's format that another chat's host refuses says which
// format to give; every error says the chat and the flag, never the URL.
func TestChatErrors(t *testing.T) {
	was := client
	defer func() { client = was }()
	var fail error
	client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		if fail != nil {
			return nil, fail
		}
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("no"))}, nil
	})}
	file := filepath.Join(t.TempDir(), "hook")
	ctx := context.Background()
	google, teams := "; for this chat give --chat-format google-chat", "; for this chat give --chat-format teams"
	for _, c := range []struct{ host, format, want string }{
		{"chat.googleapis.com", "", "sending to Slack: HTTP 400: no" + google},
		{"Chat.GoogleAPIs.com:443", SlackFormat, "sending to Slack: HTTP 400: no" + google},
		{"a.westus.logic.azure.com:443", "", "sending to Slack: HTTP 400: no" + teams},
		{"a.ab.environment.api.powerplatform.com", "", "sending to Slack: HTTP 400: no" + teams},
		{"hooks.slack.com", "", "sending to Slack: HTTP 400: no"},
		{"chat.googleapis.com.evil.example", "", "sending to Slack: HTTP 400: no"},
		{"notlogic.azure.com", "", "sending to Slack: HTTP 400: no"},
		{"chat.googleapis.com", GoogleChatFormat, "sending to Google Chat: HTTP 400: no"},
		{"a.logic.azure.com", TeamsFormat, "sending to Teams: HTTP 400: no"},
	} {
		os.WriteFile(file, []byte("https://"+c.host+"/v1/secret-path?key=secret-key"), 0o600)
		chat := Chat{File: file, Flag: "--report-dest ops", Format: c.format}
		for _, send := range []func() error{
			func() error { return chat.Report(ctx, "x") },
			func() error { return chat.Line(ctx, "x", "") },
			func() error { return chat.Markup(ctx, "x") },
		} {
			err := send()
			if err == nil || err.Error() != "--report-dest ops: "+c.want {
				t.Errorf("%s %s: %v", c.host, c.format, err)
			}
		}
	}
	// A post that never arrives says so too, without the URL.
	fail = errors.New("connection refused")
	os.WriteFile(file, []byte("https://chat.googleapis.com/v1/secret-path"), 0o600)
	err := Chat{File: file, Flag: "--report-dest ops"}.Report(ctx, "x")
	if err == nil || err.Error() != "--report-dest ops: sending to Slack: connection refused"+google {
		t.Errorf("%v", err)
	}
}
