package serve

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestFrameRows: on every page the top bar has the breadcrumb, then what the
// server is doing, the search and, where someone is signed in, the account:
// global tools before the page's scope, which is the team and the period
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
	crumbs, find, acct, bar := at(`<nav class="crumbs`), at(`<form method="get" action="/search"`), at(`<details class="picker end acct"`), at(`<div class="bar">`)
	if !(crumbs < find && find < acct && acct < bar) {
		t.Errorf("the frame's rows are out of order: crumbs %d, search %d, account %d, scope %d", crumbs, find, acct, bar)
	}
	if strings.Contains(body, "bar-end") || strings.Contains(body, "bar-right") {
		t.Error("the bar still has its end")
	}
	// Signed in, the language is a group of the account's list, and not the
	// sidebar's foot.
	list := body[acct:]
	list = list[:strings.Index(list, "</details>")]
	for _, x := range []string{`id="acct-lang">Language</span>`, `<ul aria-labelledby="acct-lang">`, `hreflang="ko"`} {
		if !strings.Contains(list, x) {
			t.Errorf("the account's list lacks %q", x)
		}
	}
	if strings.Contains(body, `class="side-lang"`) {
		t.Error("signed in, the sidebar's foot also has the languages")
	}
	// Signed out: the languages are a picker at the top bar's end, where
	// the account is when someone is signed in, and not the sidebar's foot.
	_, body, _ = get(t, newPlain(t).Handler(), "/rules")
	if !strings.Contains(body, `<details class="picker end acct"><summary><span class="av" aria-hidden="true"><svg`) || strings.Contains(body, `class="side-lang"`) || !strings.Contains(body, `<details class="sub" open>`) {
		t.Error("signed out, the languages aren't a picker at the top bar's end alone")
	}
	if tr, pk, bar := strings.Index(body, `class="top-right"`), strings.Index(body, `picker end acct`), strings.Index(body, `<div class="bar">`); !(tr < pk && (bar < 0 || pk < bar)) {
		t.Error("the language picker is not in the top bar")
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
// bar's right end, before the search, verb first; not a box above the page.
func TestFrameDoing(t *testing.T) {
	parallel(t)
	s := newPlain(t)
	s.status.set("Sending the weekly digest")
	_, body, _ := get(t, s.Handler(), "/rules")
	i, j := strings.Index(body, `<p class="doing status-info"><span class="sign" aria-hidden="true">↻</span> Sending the weekly digest…</p>`), strings.Index(body, `<form method="get" action="/search"`)
	if i < 0 || j < i {
		t.Errorf("the line of what is being done isn't before the search: %d, %d", i, j)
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
