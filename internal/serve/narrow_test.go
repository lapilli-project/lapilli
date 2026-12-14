package serve

// Narrow screens and touch (docs/design/ui.md, "Narrow screens and touch"):
// a one-row header that stays put only where the window is tall enough, a
// menu that ends with the language and who is signed in, fields a finger can
// press without the page zooming, and a breadcrumb only on an item's page.

import (
	"regexp"
	"strings"
	"testing"
)

// mediaBlocks returns each top-level @media block of the stylesheet: its
// query, and what is in it.
func mediaBlocks(css string) (queries, bodies []string) {
	for i := 0; ; {
		j := strings.Index(css[i:], "@media")
		if j < 0 {
			return
		}
		j += i
		open := strings.Index(css[j:], "{")
		if open < 0 {
			return
		}
		open += j
		depth, k := 1, open+1
		for ; k < len(css) && depth > 0; k++ {
			switch css[k] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		queries = append(queries, strings.TrimSpace(css[j+len("@media"):open]))
		bodies = append(bodies, css[open+1:k-1])
		i = k
	}
}

func TestNarrowCSS(t *testing.T) {
	parallel(t)
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	queries, bodies := mediaBlocks(string(b))

	// The header sticks only inside a query that is narrow and tall enough:
	// a one-row header over a window 256 px tall (a page zoomed to 400%)
	// would cover most of it (WCAG 1.4.10), and nowhere else is it fixed.
	var sticky int
	for i, q := range queries {
		if strings.Contains(bodies[i], "header.side { position: sticky;") {
			sticky++
			if !strings.Contains(q, "max-width: 959.98px") || !strings.Contains(q, "min-height: 480px") {
				t.Errorf("the header sticks in %q", q)
			}
		}
	}
	if sticky != 1 {
		t.Errorf("the header sticks in %d queries, want 1", sticky)
	}
	if strings.Count(string(b), "position: sticky; top: 0") != 2 { // the sidebar, from 960 px, and this
		t.Errorf("something else is stuck to the top of the window")
	}

	// The touch query makes a control 44 px and a field 16 px.
	const touch = "(max-width: 959.98px), (pointer: coarse)"
	var found bool
	for i, q := range queries {
		if q != touch {
			continue
		}
		found = true
		body := bodies[i]
		if !strings.Contains(body, "--control-h: 2.75rem") {
			t.Errorf("the touch query doesn't make a control 44 px: %s", body)
		}
		for _, want := range []string{
			"input, select, textarea, td.said select, .criteria textarea { font-size: 1rem; }",
			"input[type=checkbox], input[type=radio], td.pick input { width: 1.25rem; height: 1.25rem; }",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the touch query lacks %q", want)
			}
		}
	}
	if !found {
		t.Errorf("no query %q", touch)
	}
}

func TestNarrowPages(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	h := s.Handler()

	_, body, _ := get(t, h, "/")
	menu := regexp.MustCompile(`(?s)<details class="menu">.*?</details>`).FindString(body)
	if menu == "" {
		t.Fatal("no menu")
	}
	// The menu holds every language, as links, and the find link follows it.
	for _, n := range names {
		if !strings.Contains(menu, `lang="`+n.Code+`" hreflang="`+n.Code+`"`) || !strings.Contains(menu, ">"+n.Name+"</a>") {
			t.Errorf("no %s in the menu", n.Name)
		}
	}
	if !strings.Contains(menu, `<div class="menu-panel">`) || !strings.Contains(menu, `<div class="menu-end">`) {
		t.Errorf("the menu isn't a panel ending with the language: %s", menu)
	}
	after := strings.TrimPrefix(body[strings.Index(body, "</details>"):], "</details>")
	// The frame's notices, where there are any, are a chip before it.
	if strings.HasPrefix(strings.TrimSpace(after), `<details class="statuses-fold">`) {
		after = after[strings.Index(after, `<a class="find-link"`):]
	}
	if !strings.HasPrefix(strings.TrimSpace(after), `<a class="find-link" href="/search">`) || !strings.Contains(after, `<span class="vh">Search</span></a>`) {
		t.Errorf("no search link after the menu: %.200s", after)
	}
	// The word beside the mark is its own element, for a screen of 600 px or
	// less to hide it and leave the link its name.
	if !strings.Contains(body, `<span class="brand-word">Lapilli</span></a>`) {
		t.Error("the brand's word isn't its own element")
	}

	// A breadcrumb is deep on an item's page and not on a list or the overview.
	crumbs := regexp.MustCompile(`<nav class="crumbs[^"]*"`)
	if c := crumbs.FindString(body); c != `<nav class="crumbs"` {
		t.Errorf("the overview's breadcrumb: %s", c)
	}
	_, list, _ := get(t, h, "/rules")
	if c := crumbs.FindString(list); strings.Contains(c, "deep") {
		t.Errorf("the rules list's breadcrumb: %s", c)
	}
	_, rule, _ := get(t, h, "/rules/Errors")
	if c := crumbs.FindString(rule); c != `<nav class="crumbs deep"` {
		t.Errorf("a rule's breadcrumb: %s", c)
	}

	// The search form is the search page's own at narrow widths, and only its.
	for path, want := range map[string]bool{"/": false, "/rules": false, "/search?q=zzz": true, "/search": true} {
		_, pg, _ := get(t, h, path)
		f := regexp.MustCompile(`<form method="get" action="/search" role="search" class="find[^"]*"`).FindString(pg)
		if f == "" {
			t.Errorf("%s: no search form", path)
			continue
		}
		if got := strings.Contains(f, "find here"); got != want {
			t.Errorf("%s: the search form is here: %v, want %v (%s)", path, got, want, f)
		}
	}
}

// Who is signed in is in the menu too, under the same conditions as at the
// bar's end, and read-only is said there as well.
func TestNarrowMenuEnd(t *testing.T) {
	s, idp := oidcServer(t, nil)
	b := newBrowser(t, s.Handler())
	b.signIn(idp, "/", claimsOf("boss@example.com", "ops"))
	body := b.do("GET", "/rules", nil).Body.String()
	end := regexp.MustCompile(`(?s)<div class="menu-end">.*?\n</div>`).FindString(body)
	for _, want := range []string{`id="menu-end-who">Signed in as <bdi>boss@example.com</bdi>`, ">admin<", signOutFm, "Sign out"} {
		if !strings.Contains(end, want) {
			t.Errorf("the menu's end lacks %q: %s", want, end)
		}
	}
	// The language and who: each list is named by the group before it.
	for _, id := range []string{"menu-end-lang", "menu-end-who"} {
		if !strings.Contains(end, `aria-labelledby="`+id+`"`) {
			t.Errorf("no list named by %s", id)
		}
	}

	s2, _ := server(t, func(c *Config) { c.ReadOnly = true })
	_, body = getAs(t, s2.Handler(), "/rules", "")
	end = regexp.MustCompile(`(?s)<div class="menu-end">.*?\n</div>`).FindString(body)
	if !strings.Contains(end, `menu-readonly">read-only</p>`) || strings.Contains(end, "<form") {
		t.Errorf("read-only, in the menu: %s", end)
	}
	s3, _ := server(t, nil)
	_, body = getAs(t, s3.Handler(), "/rules", "")
	if end := regexp.MustCompile(`(?s)<div class="menu-end">.*?\n</div>`).FindString(body); strings.Contains(end, "read-only") || strings.Contains(end, "Signed in") {
		t.Errorf("a server anyone writes to: %s", end)
	}
}

// TestPeriodPicker: where the bar has a team and a period, the period is
// also a picker (a phone shows it in place of the links); a period alone,
// or a team alone, has none.
func TestPeriodPicker(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	h := s.Handler()
	picker := regexp.MustCompile(`(?s)<details class="picker period" name="bar-ctx">.*?</details>`)
	seg := regexp.MustCompile(`(?s)<ul class="seg"[^>]*>(.*?)</ul>`)

	_, body, _ := get(t, h, "/rules")
	p := picker.FindString(body)
	if p == "" {
		t.Fatal("/rules: no period picker")
	}
	if !strings.Contains(p, `<span class="picked">4 weeks</span></summary>`) {
		t.Errorf("the picker's summary isn't the current period: %s", p)
	}
	links := regexp.MustCompile(`(?s)<li>.*?</li>`)
	if got, want := strings.Join(links.FindAllString(p, -1), ""), strings.Join(links.FindAllString(seg.FindString(body), -1), ""); got == "" || got != want {
		t.Errorf("the picker's links are not the segment's:\n%s\n%s", got, want)
	}
	if !strings.Contains(p, `aria-current="true">4 weeks</a>`) || strings.Count(p, "aria-current") != 1 {
		t.Errorf("the picker doesn't mark one period: %s", p)
	}
	// The team's picker is in the same exclusive group, before the period's.
	if !strings.Contains(body, `<details class="picker" name="bar-ctx"><summary><span class="bar-k">Team</span>`) ||
		strings.Index(body, `class="picker" name="bar-ctx"`) > strings.Index(body, `class="picker period"`) ||
		strings.Index(body, `class="picker period"`) > strings.Index(body, `<ul class="seg"`) {
		t.Error("the team's picker isn't before the period's, before the links")
	}
	_, body, _ = get(t, h, "/rules?weeks=12")
	if !strings.Contains(picker.FindString(body), `<span class="picked">12 weeks</span>`) {
		t.Error("weeks=12: the summary isn't 12 weeks")
	}

	// A period alone keeps its links; a team alone has no period.
	_, body, _ = get(t, h, "/rules/Errors")
	if picker.MatchString(body) || !seg.MatchString(body) || strings.Contains(body, `name="bar-ctx"`) {
		t.Error("a rule's page (a period alone) has a period picker")
	}
	for _, path := range []string{"/firings", "/teams", "/proposals", "/tasks"} {
		_, body, _ = get(t, h, path)
		if picker.MatchString(body) {
			t.Errorf("%s: a period picker", path)
		}
		if strings.Contains(body, `<details class="picker"`) && seg.MatchString(body) {
			t.Errorf("%s: a team and links, and no picker for the period", path)
		}
	}

	// The stylesheet: hidden everywhere, shown on a phone in place of the links.
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	queries, bodies := mediaBlocks(css)
	outside := css
	for _, q := range bodies {
		outside = strings.Replace(outside, q, "", 1)
	}
	if !strings.Contains(outside, "details.picker.period { display: none; }") {
		t.Error("the period picker isn't hidden outside a phone")
	}
	var phone int
	for i, q := range queries {
		if q == "(max-width: 599.98px)" && strings.Contains(bodies[i], "details.picker.period { display: block;") {
			phone++
			if !strings.Contains(bodies[i], "details.period ~ ul.seg") || !strings.Contains(bodies[i], "details.picker.period > ul { left: auto; right: 0; }") {
				t.Errorf("the phone's block doesn't hide the links or open the list from the right: %s", bodies[i])
			}
		}
	}
	if phone != 1 {
		t.Errorf("the period picker is shown in %d phone blocks, want 1", phone)
	}
}
