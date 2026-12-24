package serve

// Pages of what waits or ran out, for TestA11yServe: an alert's link before
// its firing is recorded, an approved change Grafana couldn't be read for,
// an incident's backtest the time to search ran out for.

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// waitingPage is one of waitingPages', and words of it in English.
type waitingPage struct{ path, says string }

// waitingPages serves on mux, each under a path of its own, the pages of
// what waits or ran out, to someone who may answer.
func waitingPages(t *testing.T, mux *http.ServeMux) []waitingPage {
	t.Helper()
	ctx := context.Background()
	serve := func(prefix, who string, s *Server) http.Handler {
		s.cfg.AllowedHosts = append(s.cfg.AllowedHosts, "host.docker.internal")
		h := namedAs(s.Handler(), who)
		mux.Handle(prefix+"/", http.StripPrefix(prefix, h))
		return h
	}
	answer := func(h http.Handler, link string) string {
		code, body, head := postAs(t, h, "/firing/answer", answerForm(link, "yes", "restarted it"), vEditor, "same-origin")
		if code != http.StatusSeeOther {
			t.Fatalf("%s: %d %.300s", link, code, body)
		}
		return head.Get("Location")
	}

	// A link to a firing not recorded yet: asked, kept, and one that can't
	// be; and a change that waits as Grafana couldn't be read.
	s := verdictServer(t, nil)
	h := serve("/unrecorded", vEditor, s)
	_, link := notYet(checkout())
	group := "/firing?at=" + strconv.FormatInt(now.Add(time.Minute).Unix(), 10) + "&l.alertname=Errors&l.service=checkout"
	_, other := notYet(map[string]string{"service": "search", "severity": "page"})
	kept := answer(h, other)
	id, err := s.propose(ctx, ask{Rule: "Errors", Kind: ledger.KindFor, For: 15 * time.Minute}, "ana", false, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct{ from, reason string }{{ledger.StateProposed, ""}, {ledger.StateApproved, unreadNote}} {
		if _, err := s.l.Move(ctx, id, []string{m.from}, ledger.StateApproved, ledger.Proposer, ledger.Step{Reason: m.reason}); err != nil {
			t.Fatal(err)
		}
	}
	pages := []waitingPage{
		{"/unrecorded" + link, "Did this need someone to act?"},
		{"/unrecorded" + kept, `value="yes" aria-pressed="true"`},
		{"/unrecorded" + group, "Lapilli keeps no answer from this link"},
		{"/unrecorded/proposals/" + strconv.FormatInt(id, 10), "waits: Grafana couldn't be read"},
	}

	// The same link once the firing is recorded, and the answers counted.
	s = verdictServer(t, nil)
	h = serve("/recorded", vEditor, s)
	f, link := notYet(checkout())
	answer(h, link)
	recordRun(t, s, now.Add(2*time.Hour), f)
	pages = append(pages, waitingPage{"/recorded" + link, "Needed action"},
		waitingPage{"/recorded/outcomes", "Firings answered from a notification's link in four weeks: 1, by 1 people."})

	// An incident's backtest is a form's answer: a page to read here.
	s = searchedIncident(t, newErrorsGrafana(), 100_000, 100_000)
	if _, err := s.searchedSources(ctx, []string{"es"}); err != nil {
		t.Fatal(err)
	}
	s.cfg.Searches.Time = time.Nanosecond
	h = serve("/outoftime", ana, s)
	mux.HandleFunc("GET /outoftime/backtested", func(w http.ResponseWriter, r *http.Request) {
		p := r.Clone(r.Context())
		p.Method, p.URL = http.MethodPost, &url.URL{Path: "/incidents/ES-1/backtest"}
		p.Header.Set("Sec-Fetch-Site", "same-origin")
		h.ServeHTTP(w, p)
	})
	return append(pages, waitingPage{"/outoftime/backtested", "Rules the time to search ran out for: 1"})
}

// The incident's page says in its language why a rule wasn't replayed.
func TestIncidentBacktestTimeoutTranslated(t *testing.T) {
	parallel(t)
	s := searchedIncident(t, newErrorsGrafana(), 100_000, 100_000)
	if _, err := s.searchedSources(context.Background(), []string{"es"}); err != nil {
		t.Fatal(err)
	}
	s.cfg.Searches.Time = time.Nanosecond
	for _, n := range names {
		r := httptest.NewRequest(http.MethodPost, "/incidents/ES-1/backtest", nil)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("X-Forwarded-Email", ana)
		r.Header.Set("Accept-Language", n.Code)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if want := "(<bdi>" + tr(n.Code, rules.Unfinished) + "</bdi>)"; !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d, without %q", n.Code, w.Code, want)
		}
		if n.Code != "en" && tr(n.Code, rules.Unfinished) == rules.Unfinished {
			t.Errorf("%s has no translation of %q", n.Code, rules.Unfinished)
		}
	}
}

// Each of them says what it is there for, and is accessible.
func TestWaitingPagesAccessible(t *testing.T) {
	parallel(t)
	mux := http.NewServeMux()
	for _, p := range waitingPages(t, mux) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p.path, nil))
		if body := html.UnescapeString(w.Body.String()); !strings.Contains(body, p.says) {
			t.Errorf("%s: %d, without %q", p.path, w.Code, p.says)
		}
		pageA11y(t, mux, "", p.path)
	}
}
