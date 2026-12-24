package serve

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// The Settings page shows the routes in force, read-only, as --config
// declares them, said to be changed there; each destination an event goes
// to, when it was last sent to, what waits and failed; why the latest still
// unsent failed to an admin alone; no URL. Its words in every language, and
// its parts where assistive technology looks for them.
func TestRoutesShown(t *testing.T) {
	ctx := context.Background()
	s, hs, _ := routedServer(t, routesConfig, func(c *Config) {
		c.UserHeader, c.Admins, c.Editors = "X-Forwarded-Email", []string{ana}, []string{"*"}
	})
	hs.ops.fail = 1
	if _, err := s.l.PutTask(ctx, ledger.Task{Title: "tune Errors", Kind: "tune"}, "ana"); err != nil {
		t.Fatal(err)
	}
	if err := s.sendDue(ctx, "route:ops", time.Now()); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	page := func(who string) string {
		r := httptest.NewRequest(http.MethodGet, "/settings?tab=notifications", nil)
		r.Header.Set("X-Forwarded-Email", who)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		b, _ := io.ReadAll(w.Body)
		return string(b)
	}
	admin, editor := page(ana), page(cy)
	for _, body := range []string{admin, editor} {
		for _, want := range []string{`<h4 id="routes">Routes</h4>`, "What happens is told where the routes below send it.",
			"Declared in <code class=\"nb\"><bdi>--config</bdi></code>, under notify:, and changed there, not here.",
			"<td><code>task.*</code></td><td><bdi>payments</bdi></td><td>any</td><td><code>payments-hook</code>, <code>team:payments</code></td><td>goes on to the next</td>",
			"what no route takes (the default)", "<code>ops</code> <span class=\"quiet\">(<code class=\"nb\">--report-dest</code>)</span><br><span class=\"quiet\">in words of its own</span>",
			"<code>payments-hook</code> <span class=\"quiet\">(<code class=\"nb\">--webhook-dest</code>)</span>", "a line, Slack&#39;s way"} {
			if !strings.Contains(body, want) {
				t.Errorf("/settings lacks %q", want)
			}
		}
		for _, url := range []string{hs.ops.file, "127.0.0.1"} {
			if strings.Contains(body, url) {
				t.Errorf("/settings shows %s", url)
			}
		}
		if strings.Contains(body, "<form") && strings.Contains(body, "notify") && strings.Contains(body, `name="route`) {
			t.Error("/settings has a form for routes")
		}
	}
	why := "sending to Slack: HTTP 500: down"
	if !strings.Contains(admin, why) || strings.Contains(editor, why) || !strings.Contains(editor, "failed: an admin sees why") {
		t.Errorf("why a notice failed: to the admin %v, to an editor %v", strings.Contains(admin, why), strings.Contains(editor, why))
	}
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	pageA11y(t, h, ana, "/settings?tab=notifications", "/manage")
	pageA11y(t, h, cy, "/settings?tab=notifications")
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
}

// Routes that can't be used are said, with their line, to an admin, and
// the line alone to anyone else; with none read since the start, that what
// happens is told as without them; and the events no route sent anywhere,
// on the page and in /metrics, beside each routed place's sent and failed
// at 0 from the start.
func TestRoutesBrokenShown(t *testing.T) {
	parallel(t)
	s, _, _ := routedServer(t, "notify:\n  routes:\n    - {kinds: [task.nope], to: [ops]}\n  default: [slack]\n", func(c *Config) {
		c.UserHeader, c.Admins, c.Editors = "X-Forwarded-Email", []string{ana}, []string{"*"}
	})
	if _, err := s.l.PutTask(context.Background(), ledger.Task{Title: "t", Kind: "tune"}, "ana"); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	_, admin := getAs(t, h, "/settings?tab=notifications", ana)
	_, editor := getAs(t, h, "/settings?tab=notifications", cy)
	said := `unknown kind &#34;task.nope&#34;`
	if !strings.Contains(admin, "line 3: "+said) || strings.Contains(editor, said) || !strings.Contains(editor, "Line 3 of <code class=\"nb\">--config</code>&#39;s notify: can&#39;t be used: an admin sees why.") {
		t.Errorf("why: admin %v, editor %v", strings.Contains(admin, said), strings.Contains(editor, said))
	}
	for _, want := range []string{"No routes have been read since lapilli serve started: what happens is told as without them.",
		"1 event since lapilli serve started went where no route sent it: to the default, or else as without routes"} {
		if !strings.Contains(admin, want) {
			t.Errorf("/settings lacks %q", want)
		}
	}
	_, card, _ := get(t, h, "/manage")
	if !strings.Contains(card, "<code class=\"nb\">--config</code>&#39;s notify: can&#39;t be used.") || !strings.Contains(card, "1 event went where no route sent it.") {
		t.Error("/manage doesn't say the routes can't be used")
	}
	_, metrics, _ := get(t, s.MetricsHandler(), "/metrics")
	for _, want := range []string{"lapilli_serve_notices_unrouted_total 1", `lapilli_serve_notices_total{to="route:payments-hook",result="sent"} 0`,
		`lapilli_serve_notices_total{to="route:team:payments",result="failed"} 0`} {
		if !strings.Contains(metrics, want) {
			t.Errorf("/metrics lacks %s", want)
		}
	}
	// The webhook's is at 0 as well, as every place notices go to is.
	if !strings.Contains(metrics, `lapilli_serve_notices_total{to="webhook",result="sent"} 0`) {
		t.Error("/metrics lacks the webhook's series at 0")
	}
}

// A destination the flags here don't give is left out, the routes kept in
// force, and said, with its line, to anyone who may read the Settings
// page, and on the card; what a route left with none took went to the
// default, counted, in each language.
func TestRoutesUnknownShown(t *testing.T) {
	s, _, _ := routedServer(t, "notify:\n  routes:\n    - {to: [nowhere]}\n  default: [slack]\n", func(c *Config) {
		c.UserHeader, c.Admins, c.Editors = "X-Forwarded-Email", []string{ana}, []string{"*"}
	})
	if _, err := s.l.PutTask(context.Background(), ledger.Task{Title: "t", Kind: "tune"}, "ana"); err != nil {
		t.Fatal(err)
	}
	if got := outbox(t, s); len(got) != 1 || len(got["slack"]) != 1 {
		t.Errorf("told to %v, want the default's", got)
	}
	h := s.Handler()
	said := "<code class=\"nb\">--config</code>&#39;s notify: names a destination this replica&#39;s flags don&#39;t give, left out of the routes here: <bdi>line 3: there is no destination called &#34;nowhere&#34;: <code class=\"nb\">--notify-webhook-file</code> names webhook"
	for _, who := range []string{ana, cy} {
		_, page := getAs(t, h, "/settings?tab=notifications", who)
		for _, want := range []string{said, "What happens is told where the routes below send it.", "1 event since lapilli serve started went where no route sent it"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: /settings lacks %q", who, want)
			}
		}
		if strings.Contains(page, "No routes have been read since") {
			t.Errorf("%s: /settings says no routes were read", who)
		}
	}
	_, card, _ := get(t, h, "/manage")
	if !strings.Contains(card, "<code class=\"nb\">--config</code>&#39;s notify: names destinations this replica&#39;s flags don&#39;t give.") || strings.Contains(card, "can&#39;t be used") {
		t.Error("/manage doesn't say the routes name a destination not given")
	}
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	pageA11y(t, h, ana, "/settings?tab=notifications", "/manage")
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
}
