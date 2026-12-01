package serve

// The top bar's right end: who is signed in, with the language in the
// account's list, or, with no one, the language as a picker at the same end, on
// every page (docs/design/ui.md).

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var (
	barEnd    = regexp.MustCompile(`(?s)<div class="top-right">.*?\n</div>`)
	whoMenu   = regexp.MustCompile(`(?s)<details class="picker end acct"><summary><span class="av" aria-hidden="true">[^<]*</span><span class="vh">Signed in as </span>.*?</details></li>.*?</details>`)
	langFoot  = regexp.MustCompile(`(?s)<nav class="side-lang"`)
	langPick  = regexp.MustCompile(`(?s)<details class="picker end acct"><summary><span class="av" aria-hidden="true"><svg.*?</details></li>.*?</details>`)
	footerRe  = regexp.MustCompile(`(?s)<footer>.*?</footer>`)
	ariaCurr  = `aria-current="true"`
	signOutFm = `<form class="signout" method="post" action="/auth/logout">`
)

func TestUserMenuSignedIn(t *testing.T) {
	s, idp := oidcServer(t, nil)
	b := newBrowser(t, s.Handler())
	b.signIn(idp, "/", claimsOf("boss@example.com", "ops"))
	w := b.do("GET", "/rules", nil)
	body := w.Body.String()
	menu := whoMenu.FindString(body)
	if menu == "" {
		t.Fatalf("no user menu in %s", barEnd.FindString(body))
	}
	for _, want := range []string{"boss@example.com", ">admin<", signOutFm, "Sign out", `id="acct-lang">Language</span>`, `class="av" aria-hidden="true">B</span>`, `hreflang="ko"`, `Browser&#39;s language`} {
		if !strings.Contains(menu, want) {
			t.Errorf("the menu lacks %q: %s", want, menu)
		}
	}
	if f := footerRe.FindString(body); strings.Contains(f, "boss@example.com") || strings.Contains(f, "Sign out") || strings.Contains(f, "form") {
		t.Errorf("the footer still says who is signed in: %s", f)
	}
	if !strings.Contains(footerRe.FindString(body), "times in") {
		t.Error("the footer lost the time zone")
	}
	// The menu is before the page's title, not after it, and the language is
	// in it, not at the sidebar's foot.
	if i := strings.Index(body, `<div class="top-right">`); i < 0 || i > strings.Index(body, "<h1") || i > strings.Index(body, "<footer>") {
		t.Error("the menu is not at the top")
	}
	if langFoot.MatchString(body) {
		t.Error("the language is also at the sidebar's foot")
	}
}

// A page with no context bar (an error) has the menu too.
func TestUserMenuWithoutBar(t *testing.T) {
	s, idp := oidcServer(t, nil)
	b := newBrowser(t, s.Handler())
	b.signIn(idp, "/", claimsOf("boss@example.com", "ops"))
	w := b.do("GET", "/rules/NoSuchRule", nil)
	body := w.Body.String()
	if w.Code != http.StatusNotFound || strings.Contains(body, `class="ctx"`) {
		t.Fatalf("not a page without a bar: %d", w.Code)
	}
	if !whoMenu.MatchString(body) || !strings.Contains(whoMenu.FindString(body), "acct-lang") {
		t.Errorf("the page has no menu: %s", barEnd.FindString(body))
	}
}

func TestUserMenuReadOnlyAndNobody(t *testing.T) {
	s, _, _ := rolesServer(t, nil)
	h := s.Handler()
	// Named by the proxy, but no sign-out: the person, no button.
	_, body := getAs(t, h, "/rules", "ed@example.com")
	menu := whoMenu.FindString(body)
	if !strings.Contains(menu, "ed@example.com") || strings.Contains(menu, "<form") {
		t.Errorf("a proxy's user: %s", menu)
	}
	// A viewer is read-only, and no one named has the quiet label at most.
	_, body = getAs(t, h, "/rules", "")
	end := barEnd.FindString(body)
	if strings.Contains(end, "Sign out") || strings.Contains(strings.ReplaceAll(end, `<form method="get" action="/search"`, ""), "<form") {
		t.Errorf("nobody signed in, and a sign-out: %s", end)
	}
	if !langPick.MatchString(body) || langFoot.MatchString(body) {
		t.Error("nobody signed in, and the languages aren't a picker at the top bar's end")
	}
	s2, _ := server(t, func(c *Config) { c.ReadOnly = true })
	_, body = getAs(t, s2.Handler(), "/rules", "")
	end = barEnd.FindString(body)
	if !strings.Contains(end, `<span class="quiet read-only">read-only</span>`) || whoMenu.MatchString(end) {
		t.Errorf("read-only, nobody named: %s", end)
	}
	s3, _ := server(t, nil)
	_, body = getAs(t, s3.Handler(), "/rules", "")
	if end := barEnd.FindString(body); strings.Contains(end, "read-only") || whoMenu.MatchString(end) {
		t.Errorf("a server anyone writes to says who or read-only: %s", end)
	}
}

// Nobody signed in is not "Signed in as anonymous": on a server that
// names people, a request with no one (signed out, a doubled header) has no
// user menu.
func TestUserMenuNotAnonymous(t *testing.T) {
	s, _ := oidcServer(t, nil)
	b := newBrowser(t, s.Handler())
	w := b.do("GET", "/auth/signed-out", nil)
	if body := w.Body.String(); w.Code != http.StatusOK || !langPick.MatchString(body) || whoMenu.MatchString(body) || strings.Contains(body, "Signed in as") {
		t.Errorf("signed out: %d %s", w.Code, barEnd.FindString(body))
	}
	// A proxy's header given twice names no one.
	ps, _, _ := rolesServer(t, nil)
	r := httptest.NewRequest(http.MethodGet, "/rules", nil)
	r.Header.Add("X-Forwarded-Email", "ed@example.com")
	r.Header.Add("X-Forwarded-Email", "boss@example.com")
	rec := httptest.NewRecorder()
	ps.Handler().ServeHTTP(rec, r)
	if body := rec.Body.String(); rec.Code != http.StatusOK || !langPick.MatchString(body) || strings.Contains(body, "Signed in as") || strings.Contains(body, "anonymous") {
		t.Errorf("a doubled header: %d %s", rec.Code, barEnd.FindString(body))
	}
}

func TestLanguagePicker(t *testing.T) {
	h := pagesServer(t).Handler()
	get := func(path, accept, cookie string) string {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if accept != "" {
			r.Header.Set("Accept-Language", accept)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "lang", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	body := get("/rules?weeks=12", "", "ko")
	// In Korean the label is translated.
	menu := langPick.FindString(body)
	if menu == "" {
		t.Fatal("no language picker")
	}
	for _, n := range names {
		if !strings.Contains(menu, `lang="`+n.Code+`" hreflang="`+n.Code+`"`) || !strings.Contains(menu, ">"+n.Name+"</a>") {
			t.Errorf("no %s in the picker", n.Code)
		}
	}
	if n := strings.Count(menu, ariaCurr); n != 1 {
		t.Errorf("%d current languages, not one", n)
	}
	if !strings.Contains(menu, `href="/lang?to=ko&amp;back=%2Frules%3Fweeks%3D12" lang="ko" hreflang="ko" aria-current="true"`) {
		t.Errorf("the chosen language isn't current: %s", menu)
	}
	if !strings.Contains(menu, "브라우저 언어") || strings.Contains(menu, `to=auto&amp;back=%2Frules%3Fweeks%3D12" aria-current`) {
		t.Errorf("Browser's language: %s", menu)
	}

	// Choosing the browser's language forgets the cookie, and goes back.
	r := httptest.NewRequest(http.MethodGet, "/lang?to=auto&back=/rules%3Fweeks%3D12", nil)
	r.AddCookie(&http.Cookie{Name: "lang", Value: "ko"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var gone bool
	for _, c := range w.Result().Cookies() {
		gone = gone || (c.Name == "lang" && c.MaxAge < 0 && c.Value == "" && c.Path == "/")
	}
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/rules?weeks=12" || !gone {
		t.Errorf("to=auto: %d %v", w.Code, w.Header())
	}
	r = httptest.NewRequest(http.MethodGet, "/lang?to=auto&back=//evil.example/", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if loc := w.Header().Get("Location"); loc != "/" {
		t.Errorf("an unsafe back: %q", loc)
	}
	r = httptest.NewRequest(http.MethodGet, "/lang?to=xx", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Errorf("an unknown language: %d", w.Code)
	}

	// A language the server has none of is answered in English, with the
	// browser's language the current choice.
	body = get("/rules", "xx", "")
	xmenu := langPick.FindString(body)
	if n := strings.Count(xmenu, ariaCurr); !strings.Contains(body, `<html lang="en">`) || n != 1 || !strings.Contains(xmenu, `to=auto&amp;back=%2Frules" aria-current="true">Browser&#39;s language`) {
		t.Errorf("an unknown language: %s", xmenu)
	}

	// With no cookie, the browser's language is answered in, and is the
	// current choice.
	body = get("/rules", "ja", "")
	jmenu := langPick.FindString(body)
	if !strings.Contains(body, `<html lang="ja">`) || jmenu == "" {
		t.Fatalf("not in Japanese: %s", jmenu)
	}
	if n := strings.Count(jmenu, ariaCurr); n != 1 || !strings.Contains(jmenu, `to=auto&amp;back=%2Frules" aria-current="true">ブラウザの言語`) {
		t.Errorf("Browser's language isn't the one current: %s", jmenu)
	}
}

// One account menu in both states: the language is a row of it, a
// sub-menu that names the language in use in its summary, says it is kept in
// this browser, and is open when it is all the menu holds.
func TestAccountMenuLanguageRow(t *testing.T) {
	acct := regexp.MustCompile(`(?s)<details class="picker end acct">.*?</details></li>.*?</details>`)
	sub := regexp.MustCompile(`(?s)<details class="sub"( open)?><summary><span class="sub-k" id="acct-lang">Language</span><span class="sub-v">([^<]*)</span></summary>.*?<p class="kept">Kept in this browser</p></details>`)

	// Signed out: the avatar is a globe, the sub-menu is open.
	_, body, _ := get(t, newPlain(t).Handler(), "/rules")
	menu := acct.FindString(body)
	m := sub.FindStringSubmatch(menu)
	if menu == "" || m == nil {
		t.Fatalf("signed out: no account menu with a language row: %s", barEnd.FindString(body))
	}
	if m[1] != " open" || !strings.Contains(m[2], "English") || !strings.Contains(menu, `<span class="av" aria-hidden="true"><svg`) {
		t.Errorf("signed out: open %q, current %q, in %s", m[1], m[2], menu)
	}
	if !strings.Contains(menu, `<span class="vh">Language: </span><span class="picked">English</span>`) {
		t.Errorf("signed out: the button doesn't name the language: %s", menu)
	}

	// Signed in: the sub-menu is closed, the avatar is the user's letter.
	s, idp := oidcServer(t, nil)
	b := newBrowser(t, s.Handler())
	b.signIn(idp, "/", claimsOf("zed@example.com", "ops"))
	body = b.do("GET", "/rules", nil).Body.String()
	menu = acct.FindString(body)
	m = sub.FindStringSubmatch(menu)
	if menu == "" || m == nil {
		t.Fatalf("signed in: no account menu with a language row: %s", barEnd.FindString(body))
	}
	if m[1] != "" || !strings.Contains(m[2], "Browser&#39;s language (English)") {
		t.Errorf("signed in: open %q, current %q", m[1], m[2])
	}
	if !strings.Contains(menu, `<span class="av" aria-hidden="true">Z</span><span class="vh">Signed in as </span><span class="picked"><bdi>zed@example.com</bdi>`) {
		t.Errorf("signed in: the avatar isn't the user's letter: %s", menu)
	}
	// The phone's menu foot has the note too.
	if foot := regexp.MustCompile(`(?s)<div class="menu-end">.*?\n</div>`).FindString(body); !strings.Contains(foot, `<p class="kept">Kept in this browser</p>`) {
		t.Errorf("the menu's foot lacks the note: %s", foot)
	}
}
