package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

const (
	incEditor = "ed@example.com"
	incViewer = "viewer@example.com"
)

// incidentServer is a server whose runs have replayed the rules, so that
// INC-1 (checkout, 06:01 to 06:40) was caught by Errors as it stood.
func incidentServer(t *testing.T, change func(*Config)) (*Server, string) {
	t.Helper()
	s, dir := server(t, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		c.Editors = []string{incEditor}
		c.MCPCompare = "editors"
		if change != nil {
			change(c)
		}
	})
	ctx := context.Background()
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	s.ready.Store(true)
	return s, dir
}

// rulesNow writes the rule file and has serve read it, as the rules in
// effect from now on: the ledger keeps how the incident was caught before.
func rulesNow(t *testing.T, s *Server, dir, file string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "shop.yaml"), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.look(context.Background(), new(string)); err != nil {
		t.Fatal(err)
	}
}

func incRules(expr, forr string) string {
	return "groups:\n  - name: shop\n    rules:\n      - alert: Errors\n        expr: " + expr + "\n        for: " + forr + "\n        labels: {severity: page}\n"
}

// The incident is replayed against the rules in effect now: caught as it
// was then, by the same rule as soon; later with a longer "for"; sooner
// with none; and no longer when the rule changed so that it doesn't fire.
func TestBacktestIncident(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := incidentServer(t, nil)
	in, err := s.l.IncidentByID(ctx, "INC-1")
	if err != nil || len(in.CaughtBy) != 1 || in.CaughtBy[0].Rule != "Errors" {
		t.Fatalf("INC-1 then: %+v %v", in, err)
	}
	then := in.CaughtBy[0].Delay
	got := func() *incidentNow {
		t.Helper()
		b, err := s.backtestIncident(ctx, "INC-1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if b.View == nil || b.View.Incident.ID != "INC-1" {
			t.Fatalf("the view: %+v", b)
		}
		return incidentNowOf("en", in, b)
	}
	n := got()
	if n.State != nowSame || n.Now == nil || n.Now.Rule != "Errors" || n.Now.Delay != then || n.Then == nil || n.Then.Delay != then {
		t.Fatalf("caught then and now: %+v", n)
	}
	// Its hours: from its start less the lead and an hour, to its end and
	// an hour at least, on whole steps.
	if want := time.Date(2026, 11, 2, 4, 46, 0, 0, time.UTC); !n.From.Equal(want) || n.To.Before(time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC)) {
		t.Errorf("its hours: %s to %s", n.From, n.To)
	}
	rulesNow(t, s, dir, incRules("errors > 5", "10m"))
	if n := got(); n.State != nowLater || n.By != "8m" || n.Now.Delay != then+8*time.Minute {
		t.Errorf("a longer for: %+v", n)
	}
	rulesNow(t, s, dir, incRules("errors > 5", "0s"))
	if n := got(); n.State != nowSooner || n.By != "2m" {
		t.Errorf("no for: %+v", n)
	}
	rulesNow(t, s, dir, incRules("errors > 500", "2m"))
	if n := got(); n.State != nowLost || n.Now != nil || n.Then == nil || len(n.Unreplayed) != 0 {
		t.Errorf("caught then, not now: %+v", n)
	}
	// A rule that fired once it was over isn't a catch: nothing is made up.
	b, err := s.backtestIncident(ctx, "INC-1", nil)
	if err != nil || len(b.View.CaughtBy) != 0 || b.View.NotKnown {
		t.Errorf("nothing caught it now: %+v %v", b, err)
	}
}

// A rule that can't be replayed may catch it: with nothing replayed
// catching it, it isn't known, and is never said lost or missed.
func TestBacktestIncidentNotKnown(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := incidentServer(t, nil)
	in, err := s.l.IncidentByID(ctx, "INC-1")
	if err != nil {
		t.Fatal(err)
	}
	rulesNow(t, s, dir, incRules("errors > 500", "2m")+"      - alert: Odd\n        expr: nope(up)\n        for: 1m\n")
	b, err := s.backtestIncident(ctx, "INC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !b.View.NotKnown || len(b.View.CaughtBy) != 0 || len(b.Unreplayed) != 1 || !strings.HasPrefix(b.Unreplayed[0], "Odd (") {
		t.Fatalf("a rule that can't be replayed: %+v %v", b.View, b.Unreplayed)
	}
	if n := incidentNowOf("en", in, b); n.State != nowNotKnown {
		t.Errorf("not known, said %q", n.State)
	}
}

// What the function refuses: an incident that doesn't count, one that is
// unknown, one before the runs began, one too recent, and a person while
// another comparison runs.
func TestBacktestIncidentRefused(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := incidentServer(t, nil)
	o := s.cfg.Options
	put := func(id string, start time.Time) {
		t.Helper()
		if _, err := s.l.Put(ctx, incident.Incident{ID: id, Start: start, End: start.Add(20 * time.Minute), Labels: incident.Labels{"service": {"checkout"}}}, "ana", o); err != nil {
			t.Fatal(err)
		}
	}
	put("OLD", time.Date(2026, 9, 1, 6, 0, 0, 0, time.UTC))
	put("NEW", now.Add(-20*time.Minute))
	long := time.Date(2026, 11, 2, 1, 0, 0, 0, time.UTC)
	if _, err := s.l.Put(ctx, incident.Incident{ID: "LONG", Start: long, End: long.Add(15 * 24 * time.Hour), Labels: incident.Labels{"service": {"checkout"}}}, "ana", o); err != nil {
		t.Fatal(err)
	}
	if _, err := s.backtestIncident(ctx, "LONG", nil); err == nil || !strings.Contains(err.Error(), "lasted over 14 days") {
		t.Errorf("an incident of fifteen days: %v", err)
	}
	// An impact window not yet confirmed is judged as the signal's, not as
	// an incident of its own: refused, not replayed to no answer.
	const window = "impact-20261103T0600Z"
	if x, err := s.l.IncidentByID(ctx, window); err != nil || !x.Candidate {
		t.Fatalf("the window undecided: %+v %v", x, err)
	}
	if _, err := s.backtestIncident(ctx, window, nil); err == nil || !strings.Contains(err.Error(), "not yet confirmed") {
		t.Errorf("an undecided window: %v", err)
	}
	// An impact window people dismissed isn't judged against.
	if _, err := s.l.Decide(ctx, window, "dismissed", "", "ana", o); err != nil {
		t.Fatal(err)
	}
	if x, err := s.l.IncidentByID(ctx, window); err != nil || x.Counts {
		t.Fatalf("the window dismissed: %+v %v", x, err)
	}
	for id, want := range map[string]string{
		window:    "isn't judged against",
		"OLD":     "before the runs began",
		"NEW":     "too recent",
		"no-such": ledger.ErrNotFound.Error(),
	} {
		if _, err := s.backtestIncident(ctx, id, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", id, err, want)
		}
	}
	// A comparison running: a person's is refused to be asked again.
	s.comparing.Lock()
	_, err := s.backtestIncident(ctx, "INC-1", nil)
	s.comparing.Unlock()
	if err == nil || err.Error() != comparingBusy {
		t.Errorf("while another comparison runs: %v", err)
	}
	if _, err := s.backtestIncident(ctx, "INC-1", nil); err != nil {
		t.Errorf("once it is over: %v", err)
	}
}

// With a change to one rule, the incident is replayed with every rule as
// they are and as changed, and the answer says how the change moves it.
func TestBacktestIncidentChange(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := incidentServer(t, nil)
	later := 10 * time.Minute
	for _, c := range []struct {
		change incidentChange
		want   string
		sooner time.Duration
	}{
		{incidentChange{Rule: "Errors", For: &later}, verdict.ChangeCaughtBoth, -8 * time.Minute},
		{incidentChange{Rule: "Errors", Expr: "errors > 500"}, verdict.ChangeLost, 0},
	} {
		b, err := s.backtestIncident(ctx, "INC-1", &c.change)
		if err != nil || b.Change == nil || b.Change.Change != c.want {
			t.Fatalf("%+v: %+v %v", c.change, b, err)
		}
		if c.sooner != 0 && (b.Change.SoonerNS == nil || *b.Change.SoonerNS != c.sooner) {
			t.Errorf("%+v: sooner %v", c.change, b.Change.SoonerNS)
		}
	}
	same := 2 * time.Minute
	if b, err := s.backtestIncident(ctx, "INC-1", &incidentChange{Rule: "Errors", For: &same}); err != nil || b.Unchanged == nil || b.Unchanged.Replayed {
		t.Errorf("a change to nothing: %+v %v", b, err)
	}
	for name, c := range map[string]incidentChange{
		"no such rule": {Rule: "Nope", Expr: "x > 1"},
		"no change":    {Rule: "Errors"},
	} {
		if _, err := s.backtestIncident(ctx, "INC-1", &c); err == nil {
			t.Errorf("%s: no refusal", name)
		}
	}
}

// The page offers the backtest to those who may and only for an incident
// that counts; the POST answers on the page and keeps nothing; a viewer is
// refused.
func TestIncidentPageBacktest(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := incidentServer(t, func(c *Config) { c.Admins = []string{"boss@example.com"} })
	tid, err := s.l.PutTeam(ctx, ledger.Team{Name: "checkout", Labels: incident.Labels{"service": {"checkout"}}}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.l.PutTeam(ctx, ledger.Team{Name: "search", Labels: incident.Labels{"service": {"search"}}}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	for who, team := range map[string]int64{"co@example.com": tid, "se@example.com": other} {
		if _, err := s.l.PutGrant(ctx, ledger.Grant{Who: "user:" + who, TeamID: team}, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()
	const action = `action="/incidents/INC-1/backtest"`
	page := func(who, path string) string {
		t.Helper()
		code, body, _ := ui(t, h, http.MethodGet, path, who, "", nil)
		if code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		return body
	}
	if body := page(incEditor, "/incidents/INC-1"); !strings.Contains(body, action) || strings.Contains(body, "The rules in effect now") {
		t.Error("an editor should be offered it, with no answer before it is asked")
	}
	if body := page("co@example.com", "/incidents/INC-1"); !strings.Contains(body, action) {
		t.Error("an editor of a team that owns it should be offered it")
	}
	// Shown, not hidden: a disabled button and why; no form.
	for _, who := range []string{incViewer, "se@example.com"} {
		body := page(who, "/incidents/INC-1")
		if strings.Contains(body, action) || !strings.Contains(body, offButton("Backtest it with the rules in effect now", "incident-backtest-why", "Editors only")) {
			t.Errorf("%s: no disabled button with why", who)
		}
	}
	// One that doesn't count: nothing offered.
	const window = "impact-20261103T0600Z"
	if _, err := s.l.Decide(ctx, window, "dismissed", "", "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if body := page(incEditor, "/incidents/"+window); strings.Contains(body, "/backtest") || strings.Contains(body, "Backtest it with") {
		t.Error("a window that doesn't count is offered a backtest")
	}
	// The answer, on the page, in the response, kept nowhere.
	code, body, _ := ui(t, h, http.MethodPost, "/incidents/INC-1/backtest", incEditor, "same-origin", url.Values{})
	if code != 200 || !strings.Contains(body, "The rules in effect now catch it as soon as the rules did then.") || !strings.Contains(body, "Caught now by") ||
		!strings.Contains(body, "Then, from the ledger") {
		t.Fatalf("the answer: %d\n%s", code, body)
	}
	rulesNow(t, s, dir, incRules("errors > 500", "2m"))
	_, body, _ = ui(t, h, http.MethodPost, "/incidents/INC-1/backtest", "co@example.com", "same-origin", url.Values{})
	if !strings.Contains(body, "The rules in effect now no longer catch it.") {
		t.Errorf("no longer caught:\n%s", body)
	}
	if body := page(incEditor, "/incidents/INC-1"); strings.Contains(body, "no longer catch it") {
		t.Error("the answer was kept")
	}
	// Another team's editor is told whose it is to change, not what an
	// editor of every team may; the owning team's editor was let (above).
	code, body, _ = ui(t, h, http.MethodPost, "/incidents/INC-1/backtest", "se@example.com", "same-origin", url.Values{})
	if code != http.StatusForbidden || !strings.Contains(body, "the team whose it is") || strings.Contains(body, "editor of every team") {
		t.Errorf("another team's editor: %d\n%s", code, body)
	}
	// Refused: a viewer, another team's editor, no one signed in, another
	// site, an incident that doesn't exist; and a busy server says so.
	for name, c := range map[string]struct {
		who, site, path string
		want            int
	}{
		"a viewer":       {incViewer, "same-origin", "/incidents/INC-1/backtest", http.StatusForbidden},
		"another team's": {"se@example.com", "same-origin", "/incidents/INC-1/backtest", http.StatusForbidden},
		"no one":         {"", "same-origin", "/incidents/INC-1/backtest", http.StatusForbidden},
		"another site":   {incEditor, "cross-site", "/incidents/INC-1/backtest", http.StatusForbidden},
		"unknown":        {incEditor, "same-origin", "/incidents/nope/backtest", http.StatusNotFound},
	} {
		if code, _, _ := ui(t, h, http.MethodPost, c.path, c.who, c.site, url.Values{}); code != c.want {
			t.Errorf("%s: %d, want %d", name, code, c.want)
		}
	}
	s.comparing.Lock()
	code, body, _ = ui(t, h, http.MethodPost, "/incidents/INC-1/backtest", incEditor, "same-origin", url.Values{})
	s.comparing.Unlock()
	if code != 200 || !strings.Contains(body, "Another comparison is running: try again in a minute.") {
		t.Errorf("busy: %d\n%s", code, body)
	}
}

// An incident whose id holds a slash is backtested through its escaped path.
func TestIncidentBacktestSlashID(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := incidentServer(t, nil)
	if _, err := s.l.Put(ctx, incident.Incident{ID: "team/INC-9", Start: time.Date(2026, 11, 2, 6, 5, 0, 0, time.UTC), End: time.Date(2026, 11, 2, 6, 30, 0, 0, time.UTC),
		Labels: incident.Labels{"service": {"checkout"}}}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	code, body, _ := ui(t, h, http.MethodPost, "/incidents/"+url.PathEscape("team/INC-9")+"/backtest", incEditor, "same-origin", url.Values{})
	if code != 200 || !strings.Contains(body, "team/INC-9") {
		t.Fatalf("an id with a slash: %d\n%s", code, body)
	}
	// Its links back (the languages') are the page's own, as a GET has them.
	back := regexp.MustCompile(`back=[^"&]*`)
	_, page, _ := ui(t, h, http.MethodGet, "/incidents/"+url.PathEscape("team/INC-9"), incEditor, "", nil)
	if got, want := back.FindString(body), back.FindString(page); got == "" || got != want {
		t.Errorf("the answer links back to %q, the page to %q", got, want)
	}
}

// A person's backtests of incidents count against their tries an hour, as
// backtesting a proposal again does: past them, refused on the page.
func TestIncidentBacktestTries(t *testing.T) {
	parallel(t)
	s, _ := incidentServer(t, nil)
	s.tries.limit = 1
	h := s.Handler()
	if code, body, _ := ui(t, h, http.MethodPost, "/incidents/INC-1/backtest", incEditor, "same-origin", url.Values{}); code != 200 || strings.Contains(body, "as many backtests") {
		t.Fatalf("the first: %d\n%s", code, body)
	}
	if code, body, _ := ui(t, h, http.MethodPost, "/incidents/INC-1/backtest", incEditor, "same-origin", url.Values{}); code != 200 || !strings.Contains(body, "You have asked for as many backtests in the last hour as anyone may") {
		t.Errorf("the second: %d\n%s", code, body)
	}
}

// The answer is in each language, with none of its words missing.
func TestIncidentBacktestTranslated(t *testing.T) {
	s, dir := incidentServer(t, nil)
	h := s.Handler()
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	for _, file := range []string{incRules("errors > 5", "2m"), incRules("errors > 5", "10m"), incRules("errors > 5", "0s"), incRules("errors > 500", "2m"),
		incRules("errors > 500", "2m") + "      - alert: Odd\n        expr: nope(up)\n        for: 1m\n"} {
		rulesNow(t, s, dir, file)
		for _, n := range names {
			r := httptest.NewRequest(http.MethodPost, "/incidents/INC-1/backtest", strings.NewReader(""))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("X-Forwarded-Email", incEditor)
			r.Header.Set("Accept-Language", n.Code)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 || !strings.Contains(w.Body.String(), `<html lang="`+n.Code+`">`) {
				t.Errorf("%s: %d", n.Code, w.Code)
			}
		}
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
}

// The tool is an editor's agent's, under --mcp-compare, with and without a
// change; without the opt-in it isn't there.
func TestMCPIncident(t *testing.T) {
	parallel(t)
	s, dir := incidentServer(t, nil)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	edit := connect(t, ts.URL, incEditor)
	var out incidentAskedOut
	if failed, text := call(t, edit, "incident", map[string]any{"id": "INC-1"}, &out); failed || out.View == nil || len(out.View.CaughtBy) != 1 ||
		out.View.CaughtBy[0].Rule != "Errors" || out.Then == nil || out.Then.Rule != "Errors" || out.Change != nil {
		t.Fatalf("the rules in effect: %s %+v", text, out)
	}
	out = incidentAskedOut{}
	if failed, text := call(t, edit, "incident", map[string]any{"id": "INC-1", "rule": "Errors", "for": "10m"}, &out); failed || out.Change == nil || out.View != nil ||
		out.Change.Change != verdict.ChangeCaughtBoth || out.Change.SoonerNS == nil || *out.Change.SoonerNS != -8*time.Minute {
		t.Fatalf("with a change: %s %+v", text, out)
	}
	out = incidentAskedOut{}
	if failed, text := call(t, edit, "incident", map[string]any{"id": "INC-1", "rule": "Errors", "expr": "errors > 500"}, &out); failed || out.Change == nil || out.Change.Change != verdict.ChangeLost {
		t.Errorf("a change that loses it: %s %+v", text, out)
	}
	for name, args := range map[string]map[string]any{
		"unknown":       {"id": "nope"},
		"no id":         {"id": ""},
		"expr no rule":  {"id": "INC-1", "expr": "x > 1"},
		"bad for":       {"id": "INC-1", "rule": "Errors", "for": "soon"},
		"unknown rule":  {"id": "INC-1", "rule": "Nope", "for": "5m"},
		"for too long":  {"id": "INC-1", "rule": "Errors", "for": "9999h"},
		"rule, no what": {"id": "INC-1", "rule": "Errors"},
	} {
		if failed, _ := call(t, edit, "incident", args, &out); !failed {
			t.Errorf("%s: no refusal", name)
		}
	}
	rulesNow(t, s, dir, incRules("errors > 5", "2m"))
	// Without --mcp-compare, or for a viewer, no such tool.
	s2, _ := incidentServer(t, func(c *Config) { c.MCPCompare = "" })
	ts2 := httptest.NewServer(s2.Handler())
	defer ts2.Close()
	for name, cs := range map[string]string{"viewer": ts.URL, "no opt-in": ts2.URL} {
		who := incViewer
		if name == "no opt-in" {
			who = incEditor
		}
		res, err := connect(t, cs, who).ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range res.Tools {
			if x.Name == "incident" {
				t.Errorf("%s has the incident tool", name)
			}
		}
	}
}

// The rule that caught it then, not replayed now (not one judged from its
// history, nor one that can't fire): what the rules now do isn't known but
// sooner, and never later, as soon or lost.
func TestIncidentNowThenNotReplayed(t *testing.T) {
	then := ledger.Incident{Incident: incident.Incident{ID: "INC-1"}, CaughtBy: []verdict.Catch{{Rule: "Errors", Delay: 2 * time.Minute}}}
	for name, c := range map[string]struct {
		now        []verdict.Catch
		unreplayed []string
		want       string
	}{
		"later":                    {[]verdict.Catch{{Rule: "Slow", Delay: 9 * time.Minute}}, []string{"Errors"}, nowNotKnown},
		"as soon":                  {[]verdict.Catch{{Rule: "Other", Delay: 2 * time.Minute}}, []string{"Errors"}, nowNotKnown},
		"lost":                     {nil, []string{"Errors"}, nowNotKnown},
		"sooner":                   {[]verdict.Catch{{Rule: "Fast", Delay: time.Minute}}, []string{"Errors"}, nowSooner},
		"later, the rule replayed": {[]verdict.Catch{{Rule: "Errors", Delay: 9 * time.Minute}}, []string{"Odd"}, nowLater},
		"lost, the rule replayed":  {nil, []string{"Odd"}, nowLost},
	} {
		b := &incidentBacktest{View: &verdict.IncidentView{CaughtBy: c.now}}
		for _, name := range c.unreplayed {
			b.unreplayed = append(b.unreplayed, unreplayedLine{Rule: name})
		}
		if n := incidentNowOf("en", then, b); n.State != c.want {
			t.Errorf("%s: %q, want %q", name, n.State, c.want)
		}
	}
}

// An agent's compare and test_expectation are tries of its own, as
// incident and sweep are: past them each is refused with the tries error,
// and the tries of the person it acts for are untouched.
func TestMCPCompareTries(t *testing.T) {
	parallel(t)
	s, _ := incidentServer(t, nil)
	s.tries.limit = 2
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	edit := connect(t, ts.URL, incEditor)
	var cmp compareOut
	var exp testExpectOut
	for i := range 2 {
		if _, text := call(t, edit, "compare", map[string]any{"days": 7, "rules": incRules("up > 0", "5m")}, &cmp); strings.Contains(text, "as many backtests") {
			t.Fatalf("compare %d refused within the limit: %s", i, text)
		}
	}
	if failed, text := call(t, edit, "compare", map[string]any{"days": 7, "rules": incRules("up > 0", "5m")}, &cmp); !failed || !strings.Contains(text, "as many backtests in the last hour") {
		t.Errorf("compare past the limit: %v %s", failed, text)
	}
	if failed, text := call(t, edit, "test_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld}, &exp); !failed || !strings.Contains(text, "as many backtests in the last hour") {
		t.Errorf("test_expectation past the limit: %v %s", failed, text)
	}
	now := time.Now()
	if !s.tries.may(incEditor, false, now) {
		t.Errorf("the person's tries were used by their agent's")
	}
	if s.tries.may(incEditor, true, now) {
		t.Errorf("the agent's tries are not used up")
	}
}
