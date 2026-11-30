package serve

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The Administration summary's Settings card links each warning to where it
// is said in full, and leaves the card's own link at the Settings page.
func TestManageSettingsCardLinksItsWarnings(t *testing.T) {
	parallel(t)
	cfg := configFile + "  - user: mallory@example.com\n    team: nobody\n"
	s, _ := configServer(t, cfg, nil)
	_, body := callAs(t, s.Handler(), "GET", "/manage", "boss@example.com", "", "", "")
	if !strings.Contains(body, `<a href="/settings?tab=status#config">Some of what the config file declares can&#39;t be kept.</a>`) ||
		!strings.Contains(body, `<h2><a href="/settings">Settings</a></h2>`) {
		t.Errorf("a config problem isn't linked to the Status tab:\n%s", between(body, "<main", "</main>"))
	}

	at := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	f, _ := boundsServer(t, teamsConfig, nil)
	f.wall = func() time.Time { return at }
	declare(t, f, teamsConfig+"freezes:\n  - {title: Black Friday, start: 2026-11-27T00:00, end: 2026-11-30T00:00}\n")
	_, body, _ = ui(t, f.Handler(), http.MethodGet, "/manage", ana, "", nil)
	if !strings.Contains(body, `<a href="/settings?tab=changes#changes-to-rules">A change freeze holds changes to the rules until `) {
		t.Errorf("a freeze isn't linked to the Changes tab:\n%s", between(body, "<main", "</main>"))
	}
}

// Pause and Resume asked on the Settings page's Changes tab land on that
// tab, saying so; asked on the proposals page, or with an address that
// isn't this site's, on the proposals.
func TestPauseLandsWhereItWasAsked(t *testing.T) {
	parallel(t)
	s, _ := changesServer(t, nil)
	h := s.Handler()
	for _, c := range []struct{ back, want string }{
		{"/settings?tab=changes#changes-to-rules", "/settings?saved=settings&tab=changes#changes-to-rules"},
		{"", "/proposals"},
		{"//elsewhere.example/x", "/proposals?saved=settings"},
		{"https://elsewhere.example/x", "/proposals?saved=settings"},
	} {
		code, _, hd := ui(t, h, http.MethodPost, "/settings/changes", ana, "same-origin", url.Values{"paused": {"1"}, "back": {c.back}})
		if code != http.StatusSeeOther || hd.Get("Location") != c.want {
			t.Errorf("back %q: %d, landed on %q, want %q", c.back, code, hd.Get("Location"), c.want)
		}
	}
	_, body, _ := ui(t, h, http.MethodGet, "/settings?tab=changes", ana, "", nil)
	if !strings.Contains(body, `<input type="hidden" name="back" value="/settings?tab=changes#changes-to-rules">`) {
		t.Error("the Changes tab's form doesn't say where it was asked")
	}
}

// A hand-made address with two tries runs the one the chosen tab shows, and
// not the settings' try, which the criteria tab doesn't show.
func TestOnlyTheTabsTryRuns(t *testing.T) {
	parallel(t)
	s := criteriaServer(t, true, nil)
	h := s.Handler()
	// What a settings' try shows, and, where the ledger isn't shared (a
	// shared one counts tries in the ledger), the tries counted.
	tried := func(body string) bool { return strings.Contains(body, `id="tried-h"`) }
	counted := func() int { return len(s.settingsTries.at) }
	code, body := askAs(t, h, http.MethodGet, "/settings?impact-try=1&impact=impact+%3E+1&impact-for=5m&try=1", nil, "ana@example.com", "same-origin")
	if code != 200 || !strings.Contains(body, "windows found") {
		t.Fatalf("the criteria try: %d", code)
	}
	if tried(body) || (!s.l.Shared() && counted() != 0) {
		t.Errorf("the settings' try ran beside it: %d", counted())
	}
	// Alone, on its own tab, it does.
	code, body = askAs(t, h, http.MethodGet, "/settings?tab=matching&try=1", nil, "ana@example.com", "same-origin")
	if code != 200 {
		t.Fatalf("the settings' try: %d", code)
	}
	if !tried(body) || (!s.l.Shared() && counted() != 1) {
		t.Errorf("the settings' try on its tab: %d", counted())
	}

	d := dependsServer(t, DependsConfig{})
	_, body = askAs(t, d.Handler(), http.MethodGet, "/settings?depends-try=1&depends=calls&depends-labels=caller%2Ccallee&signal-try=1&name=x&expr=up", nil, "ana@example.com", "same-origin")
	if strings.Contains(body, "pairs of services call each other") {
		t.Error("the service graph's try ran beside a signal's")
	}
}

// A refused named signal comes back open with what was typed, and a refused
// change of one with its form open and as typed.
func TestRefusedSignalKeepsWhatWasTyped(t *testing.T) {
	parallel(t)
	s := signalServer(t, shopHistory(), nil)
	code, body := adminPost(t, s, "/settings/signals", signalPost("", "latency", "sum(rate(x[5m])", "10m", "service", true), "ana@example.com")
	if code != http.StatusBadRequest {
		t.Fatalf("refused: %d", code)
	}
	for _, want := range []string{`<details id="add-signal" open>`, `value="latency"`, "sum(rate(x[5m])"} {
		if !strings.Contains(body, want) {
			t.Errorf("the add form lacks %q", want)
		}
	}
	code, body = adminPost(t, s, "/settings/signals", signalPost("probe", "probe", "probe_success == 0 and (", "2m", "service", true), "ana@example.com")
	if code != http.StatusBadRequest || !strings.Contains(body, "probe_success == 0 and (") || !strings.Contains(body, "<details open><summary>Change it, or rename it") {
		t.Errorf("a refused change: %d\n%s", code, between(body, "<main", "</main>"))
	}
}
