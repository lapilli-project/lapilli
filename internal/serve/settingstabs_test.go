package serve

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The Settings page is tabs, as a rule's page is: each section on a tab of
// its own, its own page load, the first when none is asked, and the one
// shown marked as the current page.

// settingsMarks are what each tab shows and no other does: its section's
// heading.
var settingsMarks = map[string]string{
	"matching": `id="matching-h"`, "noise": `id="noise-h"`, "criteria": `id="incident-criteria"`,
	"graph": `id="service-graph"`, "changes": `id="changes-to-rules-h"`, "status": `id="status-h"`, "notifications": `id="notification-channels-h"`,
}

// settingsAs asks for a path as an admin, from this site, and gives the
// answer's status, where it goes and its body.
func settingsAs(t *testing.T, h http.Handler, method, path string, form url.Values) (int, string, string) {
	t.Helper()
	var r *http.Request
	if method == http.MethodPost {
		r = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r.Header.Set("X-Forwarded-Email", "ana@example.com")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Header().Get("Location"), w.Body.String()
}

func TestSettingsTabsShowTheirSection(t *testing.T) {
	parallel(t)
	h := dependsServer(t, DependsConfig{}).Handler()
	for tab := range settingsMarks {
		for _, path := range []string{"/settings?tab=" + tab, "/settings?tab=" + tab + "&team=payments"} {
			code, _, body := settingsAs(t, h, http.MethodGet, path, nil)
			if code != http.StatusOK {
				t.Fatalf("%s: %d", path, code)
			}
			for other, m := range settingsMarks {
				if has := strings.Contains(body, m); has != (other == tab) {
					t.Errorf("%s: shows %s's heading %q: %v", path, other, m, has)
				}
			}
			if !strings.Contains(body, "<h1>Settings</h1>") {
				t.Errorf("%s: the title isn't Settings", path)
			}
			current := strings.Count(between(body, `<nav class="ruletabs"`, "</nav>"), `aria-current="page"`)
			if cur := between(body, `<nav class="ruletabs"`, "</nav>"); current != 1 || !strings.Contains(between(cur, `href="/settings?tab=`+tab, "</a>"), `aria-current="page"`) {
				t.Errorf("%s: the current tab isn't %s alone:\n%s", path, tab, cur)
			}
		}
	}
	// The first when none is asked, or one is not a tab.
	for _, path := range []string{"/settings", "/settings?tab=", "/settings?tab=nowhere"} {
		_, _, body := settingsAs(t, h, http.MethodGet, path, nil)
		if !strings.Contains(body, settingsMarks["matching"]) || strings.Contains(body, settingsMarks["noise"]) || strings.Contains(body, `id="status-h"`) {
			t.Errorf("%s isn't the first tab", path)
		}
	}
	// Signals are the criteria's tab where none is named.
	if _, _, body := settingsAs(t, h, http.MethodGet, "/settings?tab=signals", nil); !strings.Contains(body, settingsMarks["criteria"]) {
		t.Error("?tab=signals, with none named, isn't the incident criteria")
	}
	// The tabs are the sections the deployment has, in order.
	_, _, body := settingsAs(t, h, http.MethodGet, "/settings", nil)
	last := -1
	for _, tab := range []string{"matching", "noise", "criteria", "graph", "changes", "notifications", "status"} {
		at := strings.Index(body, `href="/settings?tab=`+tab+`"`)
		if at <= last {
			t.Errorf("tab %s is out of its place or missing", tab)
		}
		last = at
	}
	if strings.Contains(body, `tab=signals`) {
		t.Error("a tab of impact signals with none named")
	}
}

// With named impact signals, they are the tab, in place of the criterion
// with no name; an address of either opens it.
func TestSettingsTabNamedSignals(t *testing.T) {
	parallel(t)
	h := signalServer(t, shopHistory(), nil).Handler()
	for _, path := range []string{"/settings?tab=signals", "/settings?tab=criteria"} {
		_, _, body := settingsAs(t, h, http.MethodGet, path, nil)
		cur := between(body, `<nav class="ruletabs"`, "</nav>")
		if !strings.Contains(between(cur, `href="/settings?tab=signals"`, "</a>"), `aria-current="page"`) || strings.Contains(cur, "tab=criteria") {
			t.Errorf("%s: not the signals' tab:\n%s", path, cur)
		}
		if !strings.Contains(body, `<table id="impact-signals">`) || strings.Contains(body, settingsMarks["matching"]) || strings.Contains(body, `action="/settings/impact"`) {
			t.Errorf("%s doesn't show the signals alone", path)
		}
	}
}

// A try is on the tab of what it tries, with ?tab= or without it.
func TestSettingsTriesOpenTheirTab(t *testing.T) {
	parallel(t)
	cs := criteriaServer(t, true, nil).Handler()
	ds := dependsServer(t, DependsConfig{}).Handler()
	for _, c := range []struct {
		h              http.Handler
		path, tab, has string
	}{
		{cs, "/settings?try=1&lead=1h", "matching", `id="tried-h"`},
		{cs, "/settings?try=1&lead=1h&tab=status", "matching", `id="tried-h"`},
		{cs, "/settings?try=1&noisy-firings=2", "noise", `id="tried-h"`},
		{cs, "/settings?tab=noise&try=1&noisy-firings=2", "noise", `id="tried-h"`},
		{cs, "/settings?impact-try=1&impact=impact+%3E+1&impact-for=5m", "criteria", `id="impact-tried"`},
		{cs, "/settings?tab=status&impact-try=1&impact=impact+%3E+1&impact-for=5m", "criteria", `id="impact-tried"`},
		{ds, "/settings?depends-try=1&depends=calls&depends-labels=caller%2Ccallee", "graph", `id="depends-tried"`},
		{ds, "/settings?tab=noise&depends-try=1&depends=calls&depends-labels=caller%2Ccallee", "graph", `id="depends-tried"`},
	} {
		code, _, body := settingsAs(t, c.h, http.MethodGet, c.path, nil)
		if code != http.StatusOK {
			t.Errorf("%s: %d", c.path, code)
			continue
		}
		cur := between(body, `<nav class="ruletabs"`, "</nav>")
		if !strings.Contains(between(cur, `href="/settings?tab=`+c.tab+`"`, "</a>"), `aria-current="page"`) || !strings.Contains(body, c.has) {
			t.Errorf("%s: not its tab %s, or its try not there (%s)", c.path, c.tab, c.has)
		}
	}
	// The named signals' tries are the signals' tab.
	sh := signalServer(t, shopHistory(), nil).Handler()
	q := signalPost("", "latency", "latency_p99 > 1", "10m", "service", true)
	q.Set("signal-try", "1")
	_, _, body := settingsAs(t, sh, http.MethodGet, "/settings?tab=status&"+q.Encode(), nil)
	if cur := between(body, `<nav class="ruletabs"`, "</nav>"); !strings.Contains(between(cur, `href="/settings?tab=signals"`, "</a>"), `aria-current="page"`) || !strings.Contains(body, `id="signals-tried"`) {
		t.Error("a try of a signal isn't on the signals' tab")
	}
}

// A save lands on its tab, saying so; a form that comes back with what
// was typed is its tab too.
func TestSettingsSavesLandOnTheirTab(t *testing.T) {
	parallel(t)
	cs := criteriaServer(t, true, nil).Handler()
	ds := dependsServer(t, DependsConfig{}).Handler()
	for _, c := range []struct {
		h          http.Handler
		path, tab  string
		form       url.Values
		want, mark string
	}{
		{cs, "/settings", "matching", url.Values{"lead": {"20m"}, "tab": {"matching"}}, "/settings?saved=settings&tab=matching", "matching"},
		{cs, "/settings", "noise", url.Values{"noisy-firings": {"7"}, "tab": {"noise"}}, "/settings?saved=settings&tab=noise", "noise"},
		{cs, "/settings", "matching", url.Values{"lead": {"20m"}}, "/settings?saved=settings&tab=matching", "matching"},
		{cs, "/settings/impact", "criteria", url.Values{"impact": {"impact > 1"}, "impact-for": {"10m"}}, "/settings?saved=settings&tab=criteria#incident-criteria", "criteria"},
		{ds, "/settings/depends", "graph", url.Values{"depends": {"calls"}, "depends-labels": {"caller,callee"}, "depends-depth": {"1"}, "depends-direction": {"down"}},
			"/settings?saved=settings&tab=graph#service-graph", "graph"},
	} {
		code, to, body := settingsAs(t, c.h, http.MethodPost, c.path, c.form)
		if code != http.StatusSeeOther || to != c.want {
			t.Errorf("%s %v: %d to %q, not %q\n%.300s", c.path, c.form, code, to, c.want, body)
			continue
		}
		u, _ := url.Parse(to)
		_, _, page := settingsAs(t, c.h, http.MethodGet, u.Path+"?"+u.RawQuery, nil)
		if !strings.Contains(page, `class="notice status-ok"`) || !strings.Contains(page, settingsMarks[c.mark]) {
			t.Errorf("%s: the page it lands on doesn't say it was saved, or isn't %s", to, c.tab)
		}
	}
	// A refusal comes back as its tab, with what was typed.
	for _, c := range []struct {
		h          http.Handler
		path, mark string
		form       url.Values
		typed      string
	}{
		{cs, "/settings", "matching", url.Values{"lead": {"soon"}, "tab": {"matching"}}, `value="soon"`},
		{cs, "/settings", "noise", url.Values{"noisy-firings": {"many"}, "tab": {"noise"}}, `value="many"`},
		{cs, "/settings/impact", "criteria", url.Values{"impact": {"sum("}, "impact-for": {"10m"}}, "sum("},
		{ds, "/settings/depends", "graph", url.Values{"depends": {"calls"}, "depends-labels": {"caller"}}, `value="caller"`},
	} {
		code, _, body := settingsAs(t, c.h, http.MethodPost, c.path, c.form)
		if code != http.StatusBadRequest || !strings.Contains(body, settingsMarks[c.mark]) || !strings.Contains(body, c.typed) {
			t.Errorf("%s %v: %d, not its tab %s with %q typed", c.path, c.form, code, c.mark, c.typed)
		}
		for tab, m := range settingsMarks {
			if tab != c.mark && strings.Contains(body, m) {
				t.Errorf("%s %v: shows %s's heading too", c.path, c.form, tab)
			}
		}
	}
}

// What another page says of a part of Settings links to its tab.
func TestSettingsLinksCarryTheTab(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	h := s.Handler()
	for _, c := range []struct{ page, link string }{
		{"/manage", `href="/settings?tab=notifications"`},
		{"/sources", `href="/settings?tab=status#incident-sources"`},
		{"/incidents", `href="/settings?tab=status#incident-sources"`},
	} {
		if _, body, _ := get(t, h, c.page); !strings.Contains(body, c.link) {
			t.Errorf("%s doesn't link to %s", c.page, c.link)
		}
	}
	// Every such link goes to a tab that shows the part it names.
	for _, anchor := range []string{"incident-sources", "config"} {
		if _, body, _ := get(t, h, "/settings?tab=status"); !strings.Contains(body, `id="`+anchor+`"`) {
			t.Errorf("the Status tab lacks #%s", anchor)
		}
	}
	// The notification channels have a tab of their own; the old address,
	// with its anchor, lands on a line that says so and links there.
	if _, body, _ := get(t, h, "/settings?tab=notifications"); !strings.Contains(body, `id="notification-channels-h"`) || !strings.Contains(body, `<h3 id="notifications">`) {
		t.Error("the Notification channels tab doesn't show the channels")
	}
	_, status, _ := get(t, h, "/settings?tab=status")
	if !strings.Contains(status, `id="notifications">Notification channels have their own tab now. <a href="/settings?tab=notifications">Notification channels</a>`) || strings.Contains(status, `<h3 id="notifications">`) {
		t.Error("the Status tab doesn't point to the Notification channels tab where the channels were")
	}
}

// A link in a template to a part of Settings, with an anchor, names its
// tab: the anchor alone opens the first.
func TestSettingsLinksInTemplatesNameATab(t *testing.T) {
	parallel(t)
	files, _ := filepath.Glob("templates/*.html")
	link := regexp.MustCompile(`Link "/settings(#[a-z-]*)?"\}\}#?[a-z-]*|Link "/settings#[a-z-]+"[^}]*`)
	for _, f := range files {
		if filepath.Base(f) == "settings.html" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range link.FindAllString(string(b), -1) {
			if m == `Link "/settings"}}` && filepath.Base(f) == "manage.html" {
				continue // a card's own link, to the first tab
			}
			if !strings.Contains(m, `"tab"`) {
				t.Errorf("%s: %s links to a part of Settings with no tab", f, m)
			}
		}
	}
}
