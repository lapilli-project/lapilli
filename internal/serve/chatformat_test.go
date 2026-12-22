package serve

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// Each Slack-style destination takes what it is sent in its own format:
// the line, a team's digest, a report's text, a routed line, a template,
// its fields escaped for that chat, and the week's digest.
func TestChatFormatByDestination(t *testing.T) {
	parallel(t)
	const config = `notify:
  default: [slack]
  templates:
    team:payments: "**{{.Title}}**"
    ops: "*{{.Title}}*"
`
	s, hs, _ := routedServer(t, config, func(c *Config) {
		c.ChatFormats = map[string]string{"team:payments": "teams", "ops": "google-chat"}
	})
	ctx := context.Background()
	const hostile = "<users/all> [x](https://evil.example) `"
	last := func(h *signedHook) string {
		t.Helper()
		all := h.all()
		if len(all) == 0 {
			t.Fatal("nothing posted")
		}
		return string(all[len(all)-1].body)
	}
	sends := func(event, dest string, n notice) {
		t.Helper()
		b, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.send(ctx, ledger.Notice{ID: 1, Event: event, Dest: dest, Body: b}); err != nil {
			t.Fatalf("%s to %s: %v", event, dest, err)
		}
	}
	task := notice{Event: "task.created", Task: &ledger.Task{ID: 1, Title: hostile}}
	has := func(what, got string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s: no %q in %s", what, want, got)
			}
		}
	}
	// The line, to slack, which no format is given: as before.
	sends("task.created", "slack", task)
	has("slack line", last(hs.slack), `"mrkdwn":false`, `\u0026lt;users/all\u0026gt;`)
	sends("digest.ready", teamDest, notice{Team: "payments", Text: "a  b"})
	has("team digest", last(hs.teamPay), `"type":"RichTextBlock"`, "a\u00a0\u00a0b", `"fontType":"Monospace"`)
	sends("report.ready", reportDest, notice{To: "ops", Text: "<users/all>"})
	has("report", last(hs.ops), "```", "\\u003c\u200busers/all")
	// Routed, with the destination's own template.
	sends("task.created", routedPrefix+"team:payments", task)
	has("teams template", last(hs.teamPay), `"type":"TextBlock"`, "**\\u003cusers/all\\u003e [x]\u200b(https://evil.example) '**")
	sends("task.created", routedPrefix+"ops", task)
	has("google template", last(hs.ops), "*\\u003c\u200busers/all\\u003e [x](https://evil.example) '*")
	// A report's text to slack, and the week's digest.
	sends("report.ready", reportDest, notice{To: "slack", Text: "r"})
	has("slack report", last(hs.slack), `{"text":"`+"```"+`\nr\n`+"```"+`"}`)
	s.cfg.ChatFormats["slack"] = "google-chat"
	before := len(hs.slack.all())
	to := s.now().UTC().Truncate(24 * time.Hour)
	if err := s.postDigest(ctx, digestIn{On: true, Dests: []string{"slack"}}, "2950", to.Add(-7*24*time.Hour), to, s.cfg.Options, nil); err != nil {
		t.Fatal(err)
	}
	if got := last(hs.slack); len(hs.slack.all()) != before+1 || !strings.HasPrefix(got, `{"text":"`+"```"+`\n`) || strings.Contains(got, "mrkdwn") {
		t.Errorf("the digest as Google Chat takes it: %s", got)
	}
	// A routed line, with no template of its own, and its link.
	s.cfg.ChatFormats["slack"] = "teams"
	sends("task.created", routedPrefix+"slack", task)
	has("teams routed line", last(hs.slack), `"type":"RichTextBlock"`, `"type":"TextBlock","text":"[https://lapilli.example.com/`)
}

// A value from outside makes no link, mention or code in another chat's
// template, and takes no line of its own.
func TestChatEscape(t *testing.T) {
	for _, c := range []struct{ format, in, want string }{
		{"teams", "<at>x</at>\n```", "<at>x</at> '''"},
		{"teams", "[x](https://evil.example)", "[x]\u200b(https://evil.example)"},
		{"teams", "[x]\u200b(y)", "[x]\u200b(y)"},
		{"teams", "[x]", "[x]\u200b"}, // no link made with a "(" after it
		{"teams", "a\u202eb", "ab"},
		{"google-chat", "<!channel> <users/all>\n```", "<\u200b!channel> <\u200busers/all> '''"},
		{"google-chat", "<https://evil.example|x>\u202e", "<\u200bhttps://evil.example|x>"},
		{"slack", "<!channel> `", "&lt;!channel&gt; '"},
		{"", "<", "&lt;"},
	} {
		if got := chatEscape(c.format)(c.in); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.format, c.in, got, c.want)
		}
	}
}
