package hooks

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Ask is a verified chat request.
type Ask struct {
	User  string // the tool's id of the asker: a rate's key, and the log's
	Text  string // the words asked, markup taken off
	Check bool   // Slack's ssl_check: answered with an empty 200
}

// MostAskBytes is the most words an ask is read as: past it, the help.
const MostAskBytes = 1000

// userID is the tool's id as a rate may key on it and the log may say it:
// the id itself when it is 64 characters of [0-9A-Za-z_.:@-] at most, else
// "h-" and the first 16 hex characters of its SHA-256 (a Teams from.id is
// some 87 characters, "29:" and a long token), so that every id that is
// present has a key of its own, in a form the log may say. Only an id that
// is absent is "unknown".
func userID(parts ...string) string {
	s := strings.Join(parts, ":")
	if strings.Trim(s, ":") == "" {
		return "unknown"
	}
	plain := len(s) <= 64
	for i := 0; plain && i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && !strings.ContainsRune("_.:@-", rune(c)) {
			plain = false
		}
	}
	if plain {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return "h-" + hex.EncodeToString(sum[:8])
}

// Slack checks a slash command: X-Slack-Request-Timestamp within five
// minutes of the clock either way, and X-Slack-Signature, "v0=" and the hex
// HMAC-SHA256, keyed by the signing secret, of "v0:", the timestamp, ":"
// and the raw body. The deprecated verification token isn't read.
func Slack(r *http.Request, secret []byte, now time.Time) (Ask, error) {
	if len(secret) == 0 {
		return Ask{}, refuse("secret")
	}
	ts, ok := one(r.Header, "X-Slack-Request-Timestamp")
	if !ok || len(ts) < 1 || len(ts) > 12 || !allDigits(ts) {
		return Ask{}, refuse("timestamp")
	}
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || !within(now, time.Unix(secs, 0)) {
		return Ask{}, refuse("timestamp")
	}
	v, ok := one(r.Header, "X-Slack-Signature")
	if !ok {
		return Ask{}, refuse("signature")
	}
	want, ok := prefixed(v, "v0=")
	if !ok {
		return Ask{}, refuse("signature")
	}
	body, err := readBody(r, MaxChatBody)
	if err != nil {
		return Ask{}, err
	}
	if !sameMAC(want, mac(secret, []byte("v0:"+ts+":"), body)) {
		return Ask{}, refuse("signature")
	}
	form, _ := url.ParseQuery(string(body))
	return Ask{
		User:  userID(form.Get("team_id"), form.Get("user_id")),
		Text:  slackText(form.Get("text")),
		Check: form.Get("ssl_check") == "1",
	}, nil
}

// Mattermost checks a custom slash command: the command's token in an
// Authorization header, "Bearer" or "Token" and the token, compared before
// the body is read; and a token field in the body, where there is one, must
// match too.
func Mattermost(r *http.Request, token []byte) (Ask, error) {
	if len(token) == 0 {
		return Ask{}, refuse("secret")
	}
	a, ok := one(r.Header, "Authorization")
	if !ok {
		return Ask{}, refuse("header token")
	}
	word, given, ok := strings.Cut(a, " ")
	if !ok || (word != "Bearer" && word != "Token") || !sameBytes([]byte(given), token) {
		return Ask{}, refuse("header token")
	}
	body, err := readBody(r, MaxChatBody)
	if err != nil {
		return Ask{}, err
	}
	form, _ := url.ParseQuery(string(body))
	if t, ok := form["token"]; ok {
		for _, v := range t {
			if !sameBytes([]byte(v), token) {
				return Ask{}, refuse("body token")
			}
		}
	}
	return Ask{User: userID(form.Get("user_id")), Text: form.Get("text")}, nil
}

// Teams checks an outgoing webhook: "Authorization: HMAC" and the base64
// HMAC-SHA256 of the raw body, keyed by the security token base64-decoded,
// compared as bytes in constant time. The body is read first.
func Teams(r *http.Request, token []byte) (Ask, error) {
	key, err := base64.StdEncoding.DecodeString(string(token))
	if err != nil || len(key) == 0 {
		return Ask{}, refuse("secret")
	}
	a, ok := one(r.Header, "Authorization")
	if !ok {
		return Ask{}, refuse("signature")
	}
	b64, ok := strings.CutPrefix(a, "HMAC ")
	if !ok {
		return Ask{}, refuse("signature")
	}
	want, err := base64.StdEncoding.Strict().DecodeString(b64)
	if err != nil || len(want) != 32 {
		return Ask{}, refuse("signature")
	}
	body, err := readBody(r, MaxChatBody)
	if err != nil {
		return Ask{}, err
	}
	if !sameMAC(want, mac(key, body)) {
		return Ask{}, refuse("signature")
	}
	var m struct {
		Text string `json:"text"`
		From struct {
			ID string `json:"id"`
		} `json:"from"`
	}
	_ = json.Unmarshal(body, &m)
	return Ask{User: userID(m.From.ID), Text: htmlText(m.Text)}, nil
}

var entities = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&nbsp;", " ")

// slackText is Slack's text with its markup read as the words: <URL> and
// <URL|text> are URL, a mention, channel or special <@…>, <#…> or <!…> is
// dropped, and &amp; &lt; &gt; are read.
func slackText(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			break
		}
		inner := s[i+1 : i+j]
		s = s[i+j+1:]
		if inner == "" || strings.ContainsRune("@#!", rune(inner[0])) {
			b.WriteByte(' ')
			continue
		}
		if k := strings.IndexByte(inner, '|'); k >= 0 {
			inner = inner[:k]
		}
		b.WriteString(inner)
	}
	return entities.Replace(b.String())
}

// htmlText is Teams' text with its markup taken off: <at>…</at> is dropped
// with what it holds, <a href="URL">…</a> is URL, every other tag is
// dropped and its text kept; &amp; &lt; &gt; &quot; and &nbsp; are read.
func htmlText(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			break
		}
		tag := s[i+1 : i+j]
		s = s[i+j+1:]
		name := asciiLower(tagName(tag))
		switch name {
		case "at":
			s = after(s, "</at>")
			b.WriteByte(' ')
		case "a":
			if h := href(tag); h != "" {
				b.WriteString(" " + h + " ")
			}
			s = after(s, "</a>")
		default:
			b.WriteByte(' ')
		}
	}
	return entities.Replace(b.String())
}

func tagName(tag string) string {
	for i := 0; i < len(tag); i++ {
		if c := tag[i]; c == ' ' || c == '/' || c == '\t' || c == '\n' {
			return tag[:i]
		}
	}
	return tag
}

// after is what follows closing, found whatever its case (in ASCII, so
// that no byte of s moves), or nothing.
func after(s, closing string) string {
	for i := 0; i+len(closing) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(closing)], closing) {
			return s[i+len(closing):]
		}
	}
	return ""
}

func href(tag string) string {
	i := strings.Index(asciiLower(tag), "href=")
	if i < 0 || i+5 >= len(tag) {
		return ""
	}
	q := tag[i+5]
	if q != '"' && q != '\'' {
		return ""
	}
	rest := tag[i+6:]
	if j := strings.IndexByte(rest, q); j >= 0 {
		return rest[:j]
	}
	return ""
}

// Answer is what the chat command answers. Reply reads and writes nothing;
// the caller wakes Wake, when it isn't empty.
type Answer struct {
	Kind   string // "wake", "rule", "search", "help" or "busy"
	Number string // (a)'s N
	Wake   string // (a)'s repository id when watched; never shown
	Name   string // (b)'s NAME, of the charset
	URL    string // made of --external-url
	Form   string // help's example of a pull request's link, made of --web-url
}

// Busy is the answer past a rate.
func Busy() Answer { return Answer{Kind: "busy"} }

// Reply is the answer to the words asked. host is --host, web --web-url,
// external --external-url (the code host's address and serve's).
func Reply(text, host string, web, external *url.URL, repos []Repository) Answer {
	help := Answer{Kind: "help", Form: webForm(host, web)}
	if len(text) > MostAskBytes || !utf8.ValidString(text) {
		return help
	}
	f := strings.Fields(text)
	ext := ""
	if external != nil {
		ext = strings.TrimRight(external.String(), "/")
	}
	word := func(i int, w string) bool { return i < len(f) && strings.EqualFold(f[i], w) }
	switch {
	case len(f) == 0 || word(0, "help"):
		return help
	case word(0, "backtest"):
		if len(f) != 2 || web == nil {
			return help
		}
		n, repo, ok := parseLink(host, web, f[1])
		if !ok {
			return help
		}
		a := Answer{Kind: "wake", Number: n}
		for _, r := range repos {
			if sameRepo(host, r, repo) {
				a.Wake = r.ID
				break
			}
		}
		return a
	}
	var name string
	switch {
	case len(f) == 2 && word(0, "rule"):
		name = f[1]
	case len(f) == 1:
		name = f[0]
	default:
		return help
	}
	if ruleName(name) {
		return Answer{Kind: "rule", Name: name, URL: ext + "/rules/" + url.PathEscape(name)}
	}
	return Answer{Kind: "search", URL: ext + "/search"}
}

// ruleName is a NAME of letters, digits and _ . : -, 1 to 200 of them, the
// first a letter, a digit or _.
func ruleName(s string) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 && !alnum && c != '_' {
			return false
		}
		if !alnum && c != '_' && c != '.' && c != ':' && c != '-' {
			return false
		}
	}
	return true
}

func webForm(host string, web *url.URL) string {
	if web == nil {
		return ""
	}
	base := strings.TrimRight(web.String(), "/")
	switch host {
	case "gitlab":
		return base + "/GROUP/PROJECT/-/merge_requests/N"
	case "gitea":
		return base + "/OWNER/REPO/pulls/N"
	case "bitbucket":
		return base + "/WORKSPACE/REPO/pull-requests/N"
	case "azure-devops":
		return base + "/PROJECT/_git/REPO/pullrequest/N"
	}
	return base + "/OWNER/REPO/pull/N"
}

// repoOf is what a link names of its repository.
type repoOf struct{ path, project, name string }

func sameRepo(host string, r Repository, l repoOf) bool {
	if host == "azure-devops" {
		return strings.EqualFold(r.Project, l.project) && strings.EqualFold(r.Name, l.name)
	}
	return strings.EqualFold(r.Name, l.path)
}

// parseLink reads a pull request's link under web, of the host's form:
// what follows N (/files, ?…, #…) is ignored. A link with credentials, of
// another host, with a path of . or .. or an empty part, or a number that
// isn't digits, is none.
func parseLink(host string, web *url.URL, raw string) (string, repoOf, bool) {
	var none repoOf
	for i := 0; i < len(raw); i++ {
		if raw[i] <= 0x20 || raw[i] >= 0x7f {
			return "", none, false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || !strings.EqualFold(u.Scheme, web.Scheme) || !strings.EqualFold(u.Host, web.Host) {
		return "", none, false
	}
	segs := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(segs) > 1 && segs[len(segs)-1] == "" {
		segs = segs[:len(segs)-1]
	}
	for _, s := range segs {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `\`) {
			return "", none, false
		}
	}
	if w := strings.Trim(web.Path, "/"); w != "" {
		ws := strings.Split(w, "/")
		if len(segs) < len(ws) {
			return "", none, false
		}
		for i, s := range ws {
			if !strings.EqualFold(segs[i], s) {
				return "", none, false
			}
		}
		segs = segs[len(ws):]
	}
	at := func(i int, s string) bool { return i < len(segs) && segs[i] == s }
	var n string
	var l repoOf
	switch host {
	case "github", "gitea", "bitbucket":
		word := map[string]string{"github": "pull", "gitea": "pulls", "bitbucket": "pull-requests"}[host]
		if len(segs) < 4 || !at(2, word) {
			return "", none, false
		}
		l.path, n = segs[0]+"/"+segs[1], segs[3]
	case "gitlab":
		d := -1
		for i, s := range segs {
			if s == "-" {
				d = i
				break
			}
		}
		if d < 2 || !at(d+1, "merge_requests") || len(segs) < d+3 {
			return "", none, false
		}
		l.path, n = strings.Join(segs[:d], "/"), segs[d+2]
	case "azure-devops":
		if len(segs) < 5 || !at(1, "_git") || !at(3, "pullrequest") {
			return "", none, false
		}
		l.project, l.name, n = segs[0], segs[2], segs[4]
	default:
		return "", none, false
	}
	if len(n) < 1 || len(n) > 10 || n[0] == '0' || !allDigits(n) {
		return "", none, false
	}
	if v, err := strconv.ParseInt(n, 10, 64); err != nil || v < 1 || v > 1<<31-1 {
		return "", none, false
	}
	return n, l, true
}

// Each tool's response body: JSON, escaped for its markup.

type reply struct {
	ResponseType string `json:"response_type,omitempty"`
	Type         string `json:"type,omitempty"`
	Text         string `json:"text"`
}

// text is the answer's words, markdown (Mattermost's and Teams') and
// Slack's mrkdwn, whose fixed text has & < > written &amp; &lt; &gt;. A link
// is written in the tool's explicit form, never bare: a bare link in
// Markdown loses a trailing "." or ":" (or "_") to the autolinker, so that
// "rule cpu_high." would link to /rules/cpu_high. Slack's is <URL|text>,
// Mattermost's and Teams' [text](URL).
func (a Answer) text(slack bool) string {
	esc := func(s string) string { return s }
	link := func(u, label string) string {
		u = strings.NewReplacer("(", "%28", ")", "%29", " ", "%20", "<", "%3C", ">", "%3E", "|", "%7C").Replace(u)
		return "[" + label + "](" + u + ")"
	}
	if slack {
		esc = func(s string) string {
			return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
		}
		link = func(u, label string) string {
			return "<" + esc(strings.NewReplacer("|", "%7C", " ", "%20").Replace(u)) + "|" + esc(label) + ">"
		}
	}
	switch a.Kind {
	case "wake":
		return "Asked the watch to look at pull request #" + a.Number + "'s repository again: a head it hasn't backtested is backtested, and the pull request's comment and status say how it went. A head already backtested isn't run again: push a commit to ask again."
	case "rule":
		return "Rule `" + a.Name + "` in Lapilli: " + link(a.URL, "open its page")
	case "search":
		return "Search Lapilli's rules: " + link(a.URL, "open the search page")
	case "busy":
		return "Lapilli is busy: ask again in a moment."
	}
	t := "Ask the watch to look at a pull request's repository again: `backtest LINK`"
	if a.Form != "" {
		t += ", a link such as " + esc(a.Form)
	}
	return t + ". Or ask for a rule's page: `rule NAME`."
}

func jsonOf(v reply) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"text":""}`)
	}
	return b
}

// Slack is the response body of Slack's slash command: shown to the asker
// alone.
func (a Answer) Slack() []byte {
	return jsonOf(reply{ResponseType: "ephemeral", Text: a.text(true)})
}

// Mattermost is the response body of a custom slash command: shown to the
// asker alone.
func (a Answer) Mattermost() []byte {
	return jsonOf(reply{ResponseType: "ephemeral", Text: a.text(false)})
}

// Teams is the response body of an outgoing webhook: a message its channel
// reads.
func (a Answer) Teams() []byte {
	return jsonOf(reply{Type: "message", Text: a.text(false)})
}

// asciiLower lowers A-Z alone, so that a string keeps its length.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
