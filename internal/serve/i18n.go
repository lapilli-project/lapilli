package serve

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/language"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The UI is written in English; i18n/LANG.json gives, for each English
// text, the same in another language. A text missing there is shown in
// English. To add a language, add its file and its name to names.
//
//go:embed i18n/*.json
var catalogFiles embed.FS

// names are the languages the UI speaks, as each calls itself, English
// first.
var names = []struct{ Code, Name string }{{"en", "English"}, {"es", "Español"}, {"ja", "日本語"}, {"ko", "한국어"}}

// Langs are the codes of the languages the UI and what it posts speak,
// English first.
func Langs() []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n.Code
	}
	return out
}

var (
	catalogs = map[string]map[string]string{}
	matcher  language.Matcher
	// pagesIn are the templates for each language, "t" giving its texts.
	pagesIn = map[string]*template.Template{}
)

func init() {
	var tags []language.Tag
	for _, n := range names {
		tags = append(tags, language.MustParse(n.Code))
		if n.Code == "en" {
			continue
		}
		b, err := catalogFiles.ReadFile("i18n/" + n.Code + ".json")
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			panic(fmt.Sprintf("i18n/%s.json: %v", n.Code, err))
		}
		catalogs[n.Code] = m
	}
	matcher = language.NewMatcher(tags)
	for _, n := range names {
		lang := n.Code
		t := template.Must(pages.Clone())
		pagesIn[lang] = t.Funcs(template.FuncMap{
			"t":        func(msg string, args ...any) string { return tr(lang, msg, args...) },
			"tbdi":     func(msg string, args ...any) template.HTML { return trBDI(lang, msg, args...) },
			"span":     func(n int, from string) string { return spanText(lang, n, from) },
			"unowned":  func(n, weeks int) string { return unownedNote(lang, n, weeks) },
			"n":        func(v any) string { return numText(lang, v) },
			"tin":      func(ctx, msg string) string { return trIn(lang, ctx, msg) },
			"incTitle": func(title string) string { return shownTitle(lang, title) },
			// savedWhat is a change the ledger worded, in the reader's
			// language; one left in English is marked so.
			"savedWhat": func(what string) template.HTML {
				t, en := whatIn(lang, what)
				if en {
					return template.HTML(`<span lang="en">` + template.HTMLEscapeString(t) + `</span>`)
				}
				return template.HTML(template.HTMLEscapeString(t))
			},
			// movedText is why a person's verdict is to be looked at
			// again (ledger.MovedText), its incident set apart.
			"movedText": func(moved string) template.HTML { return movedText(lang, moved) },
			// reason is a reason a proposal's step stored, in English, in
			// the reader's language (stepReason).
			"reason": func(reason string) string { return stepReason(lang, reason) },
			// why is why a rule isn't replayed, in the reader's language
			// where Lapilli worded it (a New Relic condition's).
			"why": func(reason string) string { return unsupportedText(lang, reason) },
			// who is who did something; "anonymous" in the reader's
			// language when no sign-in proxy said.
			"who": func(by string) string {
				if by == "" || by == "anonymous" {
					return tr(lang, "anonymous")
				}
				return by
			},
		})
	}
}

// missing notes texts asked for in a language that has none for them, for
// the tests to find.
var missing = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// tr is a text in a language, with args put in as fmt does.
func tr(lang, msg string, args ...any) string {
	msg, args = oneOf(msg, args)
	if lang != "en" {
		if t, ok := catalogs[lang][msg]; ok {
			msg = t
		} else {
			missing.Lock()
			missing.m[lang+"\x00"+msg] = true
			missing.Unlock()
		}
	}
	if len(args) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, args...)
}

// trIn is a text said in a context, ctx, where the same words elsewhere
// may want another translation (a rule's tabs, beside the pages of the
// sidebar): it is kept as "ctx|msg", and in English it is msg.
func trIn(lang, ctx, msg string) string {
	if lang != "en" {
		key := ctx + "|" + msg
		if t, ok := catalogs[lang][key]; ok {
			return t
		}
		missing.Lock()
		missing.m[lang+"\x00"+key] = true
		missing.Unlock()
	}
	return msg
}

// verdictSay is the Say that lets internal/verdict speak lang: each text it
// gives is looked up in the catalog as tr does, one given in a context
// ("signal|%s from %s", verdict.SayContexts) by its context's key, as trIn
// keeps it, and in English, or missing, by the text alone.
func verdictSay(lang string) verdict.Say {
	return func(f string, a ...any) string {
		ctx, msg := verdict.SplitContext(f)
		if ctx == "" {
			return tr(lang, f, a...)
		}
		msg = trIn(lang, ctx, msg)
		if len(a) == 0 {
			return msg
		}
		return fmt.Sprintf(msg, a...)
	}
}

// movedText is why a person's verdict is to be looked at again, in lang.
func movedText(lang, moved string) template.HTML {
	format, args := ledger.MovedText(moved)
	if format == "" {
		return ""
	}
	return trBDI(lang, format, args...)
}

// trBDI is tr with each argument set apart in <bdi>, as a name within a
// sentence is: one written right to left, or holding what turns text
// around, doesn't turn the sentence around it. The text is escaped, the
// translation's and each argument's. A number is as its verb (%d) has it:
// digits, nothing to set apart. One given as asCode is set in <code> too;
// one given as template.HTML (flagsAsCode's) is kept as it is, in a <bdi>.
// setApart is HTML whose parts are each set apart already (severitiesHTML):
// tbdi gives it as it is, with no <bdi> round the whole.
type setApart template.HTML

func trBDI(lang, msg string, args ...any) template.HTML {
	// Without arguments, the translation as it is, its verbs too, as tr
	// gives it: a why of a team not found ("Only %s's editors") is said as
	// t said it, not as Sprintf's %!s(MISSING).
	if len(args) == 0 {
		return template.HTML(codeFlags(template.HTMLEscapeString(tr(lang, msg))))
	}
	set := make([]any, len(args))
	for i, a := range args {
		switch a := a.(type) {
		case int, int64:
			set[i] = a
		case asCode:
			tag := "<code>"
			if flagAlone.MatchString(string(a)) {
				tag = `<code class="nb">`
			}
			set[i] = template.HTML(tag + "<bdi>" + template.HTMLEscapeString(string(a)) + "</bdi></code>")
		case setApart:
			// Each part already in a <bdi> of its own.
			set[i] = template.HTML(a)
		case template.HTML:
			// Already escaped, as flagsAsCode gives a text said: its own
			// direction still set apart.
			set[i] = template.HTML("<bdi>" + string(a) + "</bdi>")
		default:
			set[i] = template.HTML("<bdi>" + template.HTMLEscapeString(fmt.Sprint(a)) + "</bdi>")
		}
	}
	return template.HTML(fmt.Sprintf(codeFlags(template.HTMLEscapeString(tr(lang, msg))), set...))
}

// flagName is a flag's name in a sentence: --impact, --changes-in.
var flagName = regexp.MustCompile(`(^|[^\w/=-])(--[a-z][a-z0-9-]*)`)

// flagAlone is a text that is a flag's name and no more.
var flagAlone = regexp.MustCompile(`^--[a-z][a-z0-9-]*$`)

// codeFlags sets each flag's name in an escaped text as code: in the
// pages' font two hyphens read as one dash, and a flag is typed as it is
// (docs/design/ui.md). It is kept on one line (code.nb): a line ends after a
// hyphen otherwise, and "--read-" isn't a flag.
func codeFlags(escaped string) string {
	return flagName.ReplaceAllString(escaped, `$1<code class="nb">$2</code>`)
}

// flagsAsCode is a text already said, a refusal or a failure, escaped,
// with each flag's name in it as code, as codeFlags sets them in a
// translation (bundle 67): "a flag in a URL's path or query" stays text.
func flagsAsCode(text string) template.HTML {
	return template.HTML(codeFlags(template.HTMLEscapeString(text)))
}

// asCode is an argument trBDI sets in <code>: a selector or an expression
// within a sentence, set as the page sets one beside it.
type asCode string

// lang is the language to answer a request in: the one chosen on the page,
// or else the browser's.
func lang(r *http.Request) string {
	if c, ok := langCookie(r); ok {
		return c
	}
	tag, _ := language.MatchStrings(matcher, r.Header.Get("Accept-Language"))
	base, _ := tag.Base()
	if known(base.String()) {
		return base.String()
	}
	return "en"
}

// langCookie is the language chosen on a page, if the cookie names one.
func langCookie(r *http.Request) (string, bool) {
	if c, err := r.Cookie("lang"); err == nil && known(c.Value) {
		return c.Value, true
	}
	return "", false
}

// langChosen says a language was chosen on a page, not left to the browser.
func langChosen(r *http.Request) bool {
	_, ok := langCookie(r)
	return ok
}

func known(code string) bool {
	for _, n := range names {
		if n.Code == code {
			return true
		}
	}
	return false
}

// chooseLang keeps the language chosen on the page (or forgets it, for "auto"), and goes back to the
// page it was chosen on.
func chooseLang(w http.ResponseWriter, r *http.Request) {
	to := r.URL.Query().Get("to")
	if to != "auto" && !known(to) {
		http.Error(w, "unknown language", http.StatusBadRequest)
		return
	}
	// Secure when the page came over HTTPS, here or at a proxy in front.
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	c := &http.Cookie{Name: "lang", Value: to, Path: "/", MaxAge: int(365 * 24 * time.Hour / time.Second),
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode}
	if to == "auto" {
		// The browser's language again: the cookie is deleted, with the
		// attributes it was set with.
		c.Value, c.MaxAge = "", -1
	}
	http.SetCookie(w, c)
	http.Redirect(w, r, safeBack(r.URL.Query().Get("back"), "/"), http.StatusSeeOther)
}

// safeBack is a page on this server to go back to, or else.
func safeBack(back, or string) string {
	u, err := url.Parse(back)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(back, "/") ||
		strings.HasPrefix(back, "//") || strings.HasPrefix(back, "/\\") {
		return or
	}
	back = path.Clean(u.EscapedPath())
	if u.RawQuery != "" {
		back += "?" + u.RawQuery
	}
	return back
}
