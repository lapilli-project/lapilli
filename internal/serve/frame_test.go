package serve

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestFrameRows: on every page the sidebar has the search, then the pages,
// then, at its foot, the account or the language: the global tools, before
// the page, which has the breadcrumb, then its scope, the team and the period
// alone, in a row of their own, after the status notices.
func TestFrameRows(t *testing.T) {
	parallel(t)
	s, _, _ := rolesServer(t, nil)
	h := s.Handler()
	_, body := as(t, h, http.MethodGet, "/rules", "boss@example.com", "", nil)
	at := func(part string) int {
		i := strings.Index(body, part)
		if i < 0 {
			t.Errorf("/rules lacks %q", part)
		}
		return i
	}
	find, pages, acct := at(`<form method="get" action="/search"`), at(`<nav class="nav-side"`), at(`<details class="picker end acct"`)
	end, crumbs, bar := at(`</header>`), at(`<nav class="crumbs`), at(`<div class="bar">`)
	if !(find < pages && pages < acct && acct < end && end < crumbs && crumbs < bar) {
		t.Errorf("the frame is out of order: search %d, pages %d, account %d, sidebar's end %d, crumbs %d, scope %d", find, pages, acct, end, crumbs, bar)
	}
	// One search and one account on a page.
	if n, m := strings.Count(body, `role="search"`), strings.Count(body, `picker end acct`); n != 1 || m != 1 {
		t.Errorf("%d searches and %d account menus", n, m)
	}
	if strings.Contains(body, "bar-end") || strings.Contains(body, "bar-right") {
		t.Error("the bar still has its end")
	}
	// Signed in, the language is a group of the account's list, and not a
	// list of its own.
	list := body[acct:]
	list = list[:strings.Index(list, "</details>")]
	for _, x := range []string{`id="acct-lang">Language</span>`, `<ul aria-labelledby="acct-lang">`, `hreflang="ko"`} {
		if !strings.Contains(list, x) {
			t.Errorf("the account's list lacks %q", x)
		}
	}
	if strings.Contains(body, `class="side-lang"`) {
		t.Error("signed in, the languages have a list of their own too")
	}
	// Signed out: the languages are a picker at the sidebar's foot, where
	// the account is when someone is signed in.
	_, body, _ = get(t, newPlain(t).Handler(), "/rules")
	if !strings.Contains(body, `<details class="picker end acct"><summary><span class="av" aria-hidden="true"><svg`) || strings.Contains(body, `class="side-lang"`) || !strings.Contains(body, `<details class="sub" open>`) {
		t.Error("signed out, the languages aren't a picker at the sidebar's foot alone")
	}
	if foot, pk, end := strings.Index(body, `<div class="side-foot">`), strings.Index(body, `picker end acct`), strings.Index(body, `</header>`); !(0 <= foot && foot < pk && pk < end) {
		t.Error("the language picker is not at the sidebar's foot")
	}
	// A page with neither team nor period has no scope row.
	_, body, _ = get(t, newPlain(t).Handler(), "/teams")
	if strings.Contains(body, `<div class="bar">`) {
		t.Error("a page with neither team nor period has a scope row")
	}
}

func newPlain(t *testing.T) *Server {
	t.Helper()
	s, _ := server(t, nil)
	return s
}

// TestFrameDoing: what the server is doing is one quiet line at the top
// bar's right end, before the page's title, verb first; not a box above the
// page.
func TestFrameDoing(t *testing.T) {
	parallel(t)
	s := newPlain(t)
	s.status.set("Sending the weekly digest")
	_, body, _ := get(t, s.Handler(), "/rules")
	bar, i, j := strings.Index(body, `<div class="top-right">`), strings.Index(body, `<p class="doing status-info"><span class="sign" aria-hidden="true">↻</span> Sending the weekly digest…</p>`), strings.Index(body, `<h1`)
	if bar < 0 || i < bar || j < i {
		t.Errorf("the line of what is being done isn't in the top bar, before the title: %d, %d, %d", bar, i, j)
	}
	if strings.Contains(body, `status notice status-info`) {
		t.Error("what is being done is still a notice")
	}
	// A narrow screen draws it with the notices, which is shown there alone.
	if !strings.Contains(body, `<section class="statuses" aria-label="Status">`) || !strings.Contains(body, `<p class="doing status-info doing-narrow">`) {
		t.Error("the line of what is being done isn't also among the notices, for a narrow screen")
	}
}

// TestFrameError: an error leads with what it means for the reader, and its
// raw text is behind "The error".
func TestFrameError(t *testing.T) {
	parallel(t)
	s := newPlain(t)
	s.fail("incidents", errors.New("the incidents file: yaml: line 1: did not find expected key"))
	_, body, _ := get(t, s.Handler(), "/rules")
	i := strings.Index(body, `<div class="status notice status-bad">`)
	if i < 0 {
		t.Fatal("no error notice")
	}
	note := body[i:]
	note = note[:strings.Index(note, "</div>")]
	if !strings.Contains(note, "Lapilli hit a problem in <bdi>incidents</bdi>: what these pages show may be out of date") ||
		!strings.Contains(note, `<details class="why"><summary>The error</summary><p>`) ||
		strings.Index(note, "yaml: line 1") < strings.Index(note, "<details") {
		t.Errorf("the error doesn't lead with what it means, with its text behind The error: %s", note)
	}
}

// TestFrameSourceDown: a data source down is said on every page, in the
// frame, with a link to Data sources, and the sidebar's item carries a mark
// that says how many fail.
func TestFrameSourceDown(t *testing.T) {
	parallel(t)
	s := newPlain(t)
	h := s.Handler()
	for _, p := range []string{"/rules", "/", "/teams"} {
		if _, body, _ := get(t, h, p); strings.Contains(body, "has been down since") || strings.Contains(body, "failing</span>") {
			t.Errorf("%s: a source is said down before any failed", p)
		}
	}
	for range 3 {
		s.noteRead("rules", time.Now(), 2, errors.New("the ruler answered 503"))
	}
	for _, p := range []string{"/rules", "/", "/teams", "/incidents"} {
		_, body, _ := get(t, h, p)
		if !strings.Contains(body, "has been down since") || !strings.Contains(body, "what it holds after that is missing.") || !strings.Contains(body, `<a href="/sources">Data sources</a>`) {
			t.Errorf("%s: the notice doesn't say what is down, since when, or link to Data sources", p)
		}
		if !strings.Contains(body, `Data sources <span class="count bad" aria-hidden="true">✕</span><span class="vh">, 1 failing</span>`) {
			t.Errorf("%s: the sidebar's Data sources has no mark", p)
		}
	}
	// A stranger, shown the frame alone, is told nothing of it.
	if _, body, _ := get(t, h, "/no-such-page"); strings.Contains(body, "has been down since") {
		t.Error("an error page says which source is down")
	}
}

// TestFrameSearchMenu: on the search page the phone's menu names it.
func TestFrameSearchMenu(t *testing.T) {
	parallel(t)
	_, body, _ := get(t, newPlain(t).Handler(), "/search")
	if !strings.Contains(body, `<summary>Menu<span class="menu-here"><span aria-hidden="true"> · </span><span class="vh">: </span>Search</span></summary>`) {
		t.Error("the menu doesn't say Menu · Search on the search page")
	}
}
