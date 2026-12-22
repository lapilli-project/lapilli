package report

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"unicode/utf8"
)

// The formats a chat takes a post in (--chat-format); "" is SlackFormat.
const (
	SlackFormat      = "slack"
	TeamsFormat      = "teams"
	GoogleChatFormat = "google-chat"
)

// Formats are the formats --chat-format takes.
var Formats = []string{SlackFormat, TeamsFormat, GoogleChatFormat}

// Chat is a chat's incoming webhook: the file holding its URL, which is a
// secret, the flag that named the file, which errors say, and the format
// the chat takes.
type Chat struct {
	File, Flag, Format string
}

// slackMax is how much of a report goes in one Slack message, which takes
// 40,000 characters at most.
const slackMax = 39_000

// How big a post's body is, at most, in bytes: Teams takes 28 KB in all,
// Google Chat 32,000 bytes.
const (
	teamsMax  = 27_000
	googleMax = 31_000
)

// SlackText is a report as Slack takes it: in a code block, cut to what one
// message holds, and with what Slack reads as links and mentions escaped,
// which it reads even in a code block: a rule named <!channel> would notify
// everyone.
func SlackText(report string) string {
	text := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "```", "'''").Replace(report)
	if len(text) > slackMax {
		text = strings.ToValidUTF8(text[:slackMax], "") + "\n…"
	}
	return "```\n" + text + "\n```"
}

// Report posts a text report, in a fixed-width font so its columns line up.
func (c Chat) Report(ctx context.Context, report string) error {
	switch c.Format {
	case TeamsFormat:
		return c.postCut(ctx, report, teamsMax, func(t string) any { return teamsCard(teamsRuns(t, "Monospace")) })
	case GoogleChatFormat:
		return c.postCut(ctx, report, googleMax, func(t string) any {
			return googleText("```\n" + strings.NewReplacer("```", "'''", "<", "<\u200b").Replace(t) + "\n```")
		})
	}
	return c.post(ctx, map[string]string{"text": SlackText(report)})
}

// Line posts one line of text, not a report, for what happened, as it
// happens, and after it the page it is about, if any. It is shown as
// written: a name in it from outside, a rule's or a task's, makes no
// mention, link or preview of one.
func (c Chat) Line(ctx context.Context, text, link string) error {
	switch c.Format {
	case TeamsFormat:
		return c.postCut(ctx, text, teamsMax, func(t string) any {
			blocks := []any{teamsRuns(t, "")}
			if link != "" {
				l := strings.NewReplacer("(", "%28", ")", "%29").Replace(link)
				blocks = append(blocks, teamsTextBlock{"TextBlock", "[" + l + "](" + l + ")", true})
			}
			return teamsCard(blocks...)
		})
	case GoogleChatFormat:
		return c.postCut(ctx, text, googleMax, func(t string) any {
			t = strings.NewReplacer("<", "<\u200b", "`", "'").Replace(t)
			if link != "" {
				t += " " + link
			}
			return googleText(t)
		})
	}
	if link != "" {
		text += " " + link
	}
	text = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
	return c.slackPost(ctx, text, false)
}

// Markup posts an admin's template as the chat's markup, its links and
// mentions read as such, with everything in it from outside escaped
// already, for this format, by the caller. No link is previewed in Slack.
func (c Chat) Markup(ctx context.Context, text string) error {
	switch c.Format {
	case TeamsFormat:
		return c.postCut(ctx, text, teamsMax, func(t string) any { return teamsCard(teamsTextBlock{"TextBlock", t, true}) })
	case GoogleChatFormat:
		return c.postCut(ctx, text, googleMax, func(t string) any { return googleText(t) })
	}
	return c.slackPost(ctx, text, true)
}

func (c Chat) slackPost(ctx context.Context, text string, mrkdwn bool) error {
	return c.post(ctx, map[string]any{"text": text, "mrkdwn": mrkdwn, "unfurl_links": false, "unfurl_media": false})
}

func googleText(text string) any { return map[string]string{"text": text} }

type teamsTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Wrap bool   `json:"wrap"`
}

type teamsRun struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	FontType string `json:"fontType,omitempty"`
}

type teamsRichText struct {
	Type    string     `json:"type"`
	Inlines []teamsRun `json:"inlines"`
}

// teamsRuns is text shown as written, in a RichTextBlock: Markdown isn't
// read in a TextRun.
func teamsRuns(text, font string) teamsRichText {
	return teamsRichText{"RichTextBlock", []teamsRun{{"TextRun", holdSpaces(text), font}}}
}

// holdSpaces makes each run of two spaces or more, and each that starts a
// line, no-break spaces, which a card doesn't collapse: columns line up.
func holdSpaces(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != ' ' {
			b.WriteByte(s[i])
			i++
			continue
		}
		n := len(s[i:]) - len(strings.TrimLeft(s[i:], " "))
		if n > 1 || i == 0 || s[i-1] == '\n' {
			b.WriteString(strings.Repeat("\u00a0", n))
		} else {
			b.WriteByte(' ')
		}
		i += n
	}
	return b.String()
}

type teamsContent struct {
	Schema  string            `json:"$schema"`
	Type    string            `json:"type"`
	Version string            `json:"version"`
	Body    []any             `json:"body"`
	MSTeams map[string]string `json:"msteams"`
}

type teamsAttachment struct {
	ContentType string       `json:"contentType"`
	ContentURL  *string      `json:"contentUrl"`
	Content     teamsContent `json:"content"`
}

// teamsCard is a message of one Adaptive Card, as a Teams Workflows
// webhook takes it.
func teamsCard(blocks ...any) any {
	return struct {
		Type        string            `json:"type"`
		Attachments []teamsAttachment `json:"attachments"`
	}{"message", []teamsAttachment{{ContentType: "application/vnd.microsoft.card.adaptive", Content: teamsContent{
		Schema: "http://adaptivecards.io/schemas/adaptive-card.json", Type: "AdaptiveCard", Version: "1.2",
		Body: blocks, MSTeams: map[string]string{"width": "Full"}}}}}
}

// postCut posts what body makes of text, the text cut, at a letter's end,
// until the whole body is most bytes at most: what JSON escapes takes more
// than it does in the text.
func (c Chat) postCut(ctx context.Context, text string, most int, body func(string) any) error {
	b, err := json.Marshal(body(text))
	if err != nil {
		return err
	}
	if len(b) > most {
		// No byte of the text takes less than one of the body.
		text = text[:min(len(text), most)]
		cut := func(n int) []byte {
			for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
				n--
			}
			b, _ = json.Marshal(body(text[:n] + "\n…"))
			return b
		}
		// A longer cut never makes a shorter body.
		n := sort.Search(len(text)+1, func(n int) bool { return len(cut(n)) > most })
		b = cut(max(n-1, 0))
	}
	return c.send(ctx, b)
}

func (c Chat) post(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.send(ctx, b)
}

// send posts body to the webhook. Its errors say the chat's name and the
// flag, never the URL.
func (c Chat) send(ctx context.Context, body []byte) error {
	b, err := os.ReadFile(c.File)
	if err != nil {
		return fmt.Errorf("%s: %w", c.Flag, err)
	}
	hook := strings.TrimSpace(string(b))
	u, err := url.Parse(hook)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("%s: the file should hold the webhook's URL", c.Flag)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: the file should hold the webhook's URL", c.Flag)
	}
	req.Header.Set("Content-Type", "application/json")
	name, hint := "Slack", ""
	switch c.Format {
	case TeamsFormat:
		name = "Teams"
	case GoogleChatFormat:
		name = "Google Chat"
	default:
		hint = formatHint(u.Hostname())
	}
	if err := send(req, name); err != nil {
		return fmt.Errorf("%s: %w%s", c.Flag, err, hint)
	}
	return nil
}

// formatHint names the format a webhook's host takes, when it isn't
// Slack's.
func formatHint(host string) string {
	host = strings.ToLower(host)
	switch {
	case host == "chat.googleapis.com":
		return "; for this chat give --chat-format " + GoogleChatFormat
	case strings.HasSuffix(host, ".logic.azure.com"), strings.HasSuffix(host, ".api.powerplatform.com"):
		return "; for this chat give --chat-format " + TeamsFormat
	}
	return ""
}
