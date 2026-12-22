package serve

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/verdict"
)

// A rule's number and "for" swept on its page and over MCP
// (docs/design/servequestions.md): what lapilli verdict --sweep says of the
// rule in effect, over a proposal's backtest's period, judged by the ledger.

// valued is a history whose "errors > N" answers with the values that are
// past N: a checkout series at 20 for an hour from 30h ago, over INC-1; and,
// in each of the twenty hours before that, a search series at 5.5 for three
// minutes (a number of 5.5 or more drops it, a "for" of 5m does too) and
// another at 20 for a minute (a "for" of 1m or more drops it, no number
// does). The best row is a number of 5.5 or more with a "for" of 1m: it
// differs from the rule as it is, 5 and 2m, in both.
type valued struct{ *history }

func (v valued) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	rest, ok := strings.CutPrefix(expr, "errors > ")
	if !ok {
		return v.history.QueryRange(ctx, expr, start, end, step)
	}
	x, err := strconv.ParseFloat(rest, 64)
	if err != nil {
		return nil, err
	}
	run := func(labels map[string]string, from, to time.Time, val float64) (s prom.Series) {
		s.Labels = labels
		for t := from; !t.After(to); t = t.Add(step) {
			if val > x && !t.Before(start) && !t.After(end) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: val})
			}
		}
		return s
	}
	out := []prom.Series{run(map[string]string{"service": "checkout"}, now.Add(-30*time.Hour), now.Add(-29*time.Hour), 20)}
	for k := 0; k < 20; k++ {
		at := now.Add(-50*time.Hour + time.Duration(k)*time.Hour)
		out = append(out, run(map[string]string{"service": "search"}, at, at.Add(2*time.Minute), 5.5),
			run(map[string]string{"service": "search"}, at.Add(30*time.Minute), at.Add(30*time.Minute), 20))
	}
	var kept []prom.Series
	for _, s := range out {
		if len(s.Samples) > 0 {
			kept = append(kept, s)
		}
	}
	return kept, nil
}

// sweepServer is a server with changes on and the sweep's history, its
// rules read and replayed.
func sweepServer(t *testing.T, more func(*Config)) *Server {
	t.Helper()
	s, _ := server(t, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		c.Editors = []string{"*"}
		c.Admins = []string{ana}
		c.Approvers = []string{ana, cy}
		c.Changes = true
		c.ChangesToken = tokenFile(t, changesToken)
		c.MCPCompare, c.MCPPropose = "editors", "editors"
		keepRecord(c)
		c.Backfill = 20 * 24 * time.Hour // a period long enough to keep the last 7 days apart
		if more != nil {
			more(c)
		}
	})
	s.h = valued{&history{}}
	ctx := context.Background()
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	// Ten days on: the history's days are among those the rows are chosen
	// on, and the last 7 days kept apart have none.
	s.now = func() time.Time { return now.Add(10 * 24 * time.Hour) }
	return s
}

func sweepRowAt(t *testing.T, rep *verdict.SweepReport, number float64, forOf time.Duration) verdict.SweepRow {
	t.Helper()
	for _, r := range rep.Rows {
		if r.Number == number && r.For == forOf {
			return r
		}
	}
	t.Fatalf("no row with number %v and for %s in %d rows", number, forOf, len(rep.Rows))
	return verdict.SweepRow{}
}

// The function sweeps a rule in effect as lapilli verdict --sweep does: its
// report is what verdict.SweepJudge says of replay.Sweep's firings of the
// same rule, numbers and "for"s, judged by the same incidents, record and
// verdicts over the same period.
func TestSweepRuleLikeTheCLI(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := sweepServer(t, nil)
	rep, r, err := s.sweepRule(ctx, "Errors", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.NumberSwept || rep.Op != ">" || rep.Rule != "Errors" || len(rep.Rows) < 10 {
		t.Fatalf("the report: %+v", rep)
	}
	from, to, err := s.backtestSpan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.From.Equal(from) || !rep.To.Equal(to) || !rep.CheckFrom.Equal(to.Add(-verdict.SweepKept)) {
		t.Errorf("the period %s to %s, check from %s; want %s to %s", rep.From, rep.To, rep.CheckFrom, from, to)
	}
	// The same, put together by hand from the pieces the CLI is made of.
	b, _, ok := verdict.SweepBound(r)
	if !ok {
		t.Fatal("the rule's number should be swept")
	}
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	incs, o, err := s.judgedAgainst(ctx, from, to, o)
	if err != nil {
		t.Fatal(err)
	}
	o.SomeRules = true
	numbers, fors := b.Sweep(), replay.SweepFors(r, s.cfg.Step)
	in := verdict.SweepInput{Rule: r, Bound: &b, Incidents: incs, Options: o}
	for _, n := range numbers {
		for _, d := range fors {
			in.Runs = append(in.Runs, verdict.SweepRun{Number: n, For: d})
		}
	}
	judge := verdict.NewSweepJudge(in)
	if err := replay.Sweep(ctx, s.h, r, &b, numbers, fors, from, to, s.cfg.Step, func(k replay.SweepKey, fs []firing.Firing) { judge.Add(k.Number, k.For, fs) }); err != nil {
		t.Fatal(err)
	}
	// Its keep_firing_fors are tried beside the grid, and the grid is what it is
	// without them (TestSweepKeepsInServe).
	grid := *rep
	grid.Keeps, grid.KeepWhyNot = nil, ""
	if want := judge.Report(); !reflect.DeepEqual(&grid, want) {
		t.Errorf("the sweep isn't what verdict says of the same firings:\n got %+v\nwant %+v", rep, want)
	}
	// What it says: the rule as it is, firing as often as the rule did,
	// and a number past the searches' blips dropping their black stones
	// while the catch of INC-1 stays.
	cur := sweepRowAt(t, rep, 5, 2*time.Minute)
	if !cur.Now || cur.Chosen.Firings != 21 || cur.Chosen.Black != 20 || cur.Chosen.Caught != 1 || cur.Chosen.About != 2 {
		t.Errorf("the rule as it is: %+v", cur)
	}
	best := sweepRowAt(t, rep, 5.5, time.Minute)
	if best.Now || !best.OnFront || best.Chosen.Firings != 1 || best.Chosen.Black != 0 || best.Chosen.Caught != 1 || *best.Chosen.Delay != 0 {
		t.Errorf("a number of 5.5 with a for of 1m should fire for the catch alone: %+v", best)
	}
	if early := sweepRowAt(t, rep, 5.5, 0); early.Chosen.Black != 20 {
		t.Errorf("no for fires the searches' spikes: %+v", early)
	}
	if cur.Checked == nil || cur.CheckedVsNow != "same" {
		t.Errorf("the last 7 days: %+v %q", cur.Checked, cur.CheckedVsNow)
	}
}

// The sweep of a rule in effect has its keep_firing_fors too, beside the
// rows and in no way changing them (TestSweepRuleLikeTheCLI): the rule with
// its own number and "for" and each keep, its own marked now; a rule whose
// source has none to set has none and says why.
func TestSweepKeepsInServe(t *testing.T) {
	parallel(t)
	s := sweepServer(t, nil)
	rep, r, err := s.sweepRule(context.Background(), "Errors", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Keeps) != 6 || rep.KeepWhyNot != "" {
		t.Fatalf("keeps: %+v, why %q", rep.Keeps, rep.KeepWhyNot)
	}
	now := sweepRowAt(t, rep, 5, 2*time.Minute)
	if !rep.Keeps[0].Now || !reflect.DeepEqual(rep.Keeps[0].Chosen, now.Chosen) {
		t.Errorf("the rule's own keep: %+v, the row of the rule as it is: %+v", rep.Keeps[0], now)
	}
	v := sweepViewOf(rep, r)
	if len(v.Keeps) != 6 || !v.Keeps[0].Now || v.Keeps[0].Keep != "0s" || v.Keeps[5].Keep != "1h" {
		t.Errorf("the page's keeps: %+v", v.Keeps)
	}
}

// What can't be swept is said: a rule not in effect, one whose number
// can't be, which has its "for" swept alone, another comparison running,
// and a ledger whose runs haven't begun.
func TestSweepRuleRefusals(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := sweepServer(t, nil)
	if _, _, err := s.sweepRule(ctx, "Nope", false, false); err == nil || !strings.Contains(err.Error(), `no rule in effect is called "Nope"`) {
		t.Errorf("an unknown rule: %v", err)
	}
	s.comparing.Lock()
	_, _, err := s.sweepRule(ctx, "Errors", false, false)
	s.comparing.Unlock()
	if err == nil || err.Error() != comparingBusy {
		t.Errorf("while another comparison runs: %v", err)
	}
	// Before the runs began: the period is empty.
	s.now = func() time.Time { return now.Add(-30 * 24 * time.Hour) }
	if _, _, err := s.sweepRule(ctx, "Errors", false, false); err == nil || !strings.Contains(err.Error(), "no backtest has run yet") {
		t.Errorf("before the runs began: %v", err)
	}
}

// A rule whose condition has no number to sweep has its "for" swept alone,
// and says why.
func TestSweepRuleForAlone(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := server(t, func(c *Config) { keepRecord(c) })
	os.WriteFile(filepath.Join(dir, "shop.yaml"), []byte("groups:\n  - name: shop\n    rules:\n      - alert: Busy\n        expr: busy > 1 and errors > 5\n        for: 2m\n"), 0o644)
	s.h = &history{}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	rep, _, err := s.sweepRule(ctx, "Busy", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.NumberSwept || !strings.Contains(rep.WhyNot, "more than one number") || len(rep.Rows) < 3 {
		t.Fatalf("a rule with two numbers: %+v", rep)
	}
	for _, row := range rep.Rows {
		if row.Number != 0 {
			t.Errorf("a number in a row of a rule whose number isn't swept: %+v", row)
		}
	}
	sweepRowAt(t, rep, 0, 2*time.Minute)
	f, err := s.current(ctx, "Busy", false)
	if err != nil {
		t.Fatal(err)
	}
	if v := sweepViewOf(rep, f.rule); v.NumberSwept || len(v.Rows) == 0 || v.Rows[0].ProposeNumber {
		t.Errorf("no number to propose for it: %+v", v)
	}
}

// postForms are the forms a page's HTML posts to path, each as the fields a
// browser would send.
func postForms(body, path string) []url.Values {
	var out []url.Values
	for _, m := range regexp.MustCompile(`(?s)<form method="post" action="`+regexp.QuoteMeta(path)+`"[^>]*>(.*?)</form>`).FindAllStringSubmatch(body, -1) {
		f := url.Values{}
		for _, in := range regexp.MustCompile(`<input type="hidden" name="(\w+)" value="([^"]*)">`).FindAllStringSubmatch(m[1], -1) {
			f.Set(in[1], html.UnescapeString(in[2]))
		}
		out = append(out, f)
	}
	return out
}

// The rule's tab offers the sweep to the rule's team's editors, with a line
// saying who can to the rest; the answer to it shows the rows, the rule as it
// is first, and picks nothing.
func TestSweepTabAndAnswer(t *testing.T) {
	parallel(t)
	s := sweepServer(t, func(c *Config) { c.Editors = []string{bo} })
	h := s.Handler()
	// Seen by a viewer: the tab, no form, and who can.
	code, body, _ := ui(t, h, http.MethodGet, "/rules/Errors?tab=sweep", "viewer@example.com", "none", nil)
	if code != 200 || !strings.Contains(body, "The number and the &#34;for&#34;") || strings.Contains(body, `action="/rules/Errors/sweep"`) || !strings.Contains(body, "Editors only") {
		t.Errorf("a viewer's tab: %d %.300s", code, body)
	}
	if !strings.Contains(body, `>Number and for`) {
		t.Errorf("the tab isn't named: %s", body)
	}
	if code, _, _ := ui(t, h, http.MethodPost, "/rules/Errors/sweep", "viewer@example.com", "same-origin", url.Values{}); code != http.StatusForbidden {
		t.Errorf("a viewer sweeping: %d", code)
	}
	// An editor's: the form, and nothing swept until it is sent.
	code, body, _ = ui(t, h, http.MethodGet, "/rules/Errors?tab=sweep", bo, "none", nil)
	if code != 200 || !strings.Contains(body, `action="/rules/Errors/sweep"`) || strings.Contains(body, "What each would have done") {
		t.Errorf("an editor's tab: %d %.300s", code, body)
	}
	code, body, hd := ui(t, h, http.MethodPost, "/rules/Errors/sweep", bo, "same-origin", url.Values{})
	if code != 200 || hd.Get("Cache-Control") != "no-store" {
		t.Fatalf("sweeping: %d %v %.300s", code, hd, body)
	}
	for _, want := range []string{"What each would have done", "Numbers tried: &gt; 5 as it is", "the rule as it is", "Fewer than 5 incidents are about this rule", "Last 7 days: black stones", "It picks nothing",
		"With each keep_firing_for, its number and &#34;for&#34; as they are:", "KEEP_FIRING_FOR", "<td>5m</td>", "<td>1h</td>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the answer lacks %q", want)
		}
	}
	// The rule as it is is the first row, with no button of its own.
	rows := strings.Split(body[strings.Index(body, "<tbody>"):], "<tr>")
	if len(rows) < 3 || !strings.Contains(rows[1], "the rule as it is") || strings.Contains(rows[1], "<form") {
		t.Errorf("the first row: %.400s", rows[1])
	}
	// A row that differs in its number and its "for" has two buttons and the line.
	if !strings.Contains(body, "Propose the number") || !strings.Contains(body, "Propose the &#34;for&#34;") || !strings.Contains(body, "Each is backtested on its own") {
		t.Errorf("no row with two buttons")
	}
	// Not kept: the page asked for again has none of it.
	if _, body, _ := ui(t, h, http.MethodGet, "/rules/Errors?tab=sweep", bo, "none", nil); strings.Contains(body, "What each would have done") {
		t.Error("a sweep is kept")
	}
	// A rule not in effect is refused, not swept.
	if code, _, _ := ui(t, h, http.MethodPost, "/rules/Nope/sweep", bo, "same-origin", url.Values{}); code != http.StatusBadRequest {
		t.Errorf("an unknown rule: %d", code)
	}
	if code, _, _ := ui(t, h, http.MethodPost, "/rules/Errors", bo, "same-origin", url.Values{}); code != http.StatusNotFound {
		t.Errorf("a post to the rule's page: %d", code)
	}
}

// "Propose this" posts what a person's form posts: the proposal made has
// the row's number, or its "for", is backtested and held for approval as
// any is; while it waits, the buttons are drawn off.
func TestSweepProposeButtons(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := sweepServer(t, nil)
	h := s.Handler()
	_, body, _ := ui(t, h, http.MethodPost, "/rules/Errors/sweep", ana, "same-origin", url.Values{})
	forms := postForms(body, "/proposals")
	var number, forOnly url.Values
	for _, f := range forms {
		switch f.Get("kind") {
		case "threshold":
			if number == nil {
				number = f
			}
		case "for":
			if forOnly == nil {
				forOnly = f
			}
		}
	}
	// The best row differs from the rule in both: a button for each.
	if number == nil || forOnly == nil {
		t.Fatalf("the forms: %v", forms)
	}
	for _, f := range forms {
		if f.Get("rule") != "Errors" || f.Get("from") != "" || f.Get("kind") == "for" && f.Get("for") == "" || f.Get("kind") == "threshold" && (f.Get("bound") != "0" || f.Get("value") == "") {
			t.Errorf("a form posts what no person's does: %v", f)
		}
	}
	code, _, hd := ui(t, h, http.MethodPost, "/proposals", ana, "same-origin", number)
	if code != http.StatusSeeOther {
		t.Fatalf("proposing the number: %d", code)
	}
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{Rule: "Errors"})
	if err != nil || len(ps) != 1 {
		t.Fatalf("proposals: %v %v (%s)", ps, err, hd.Get("Location"))
	}
	ev := proposalEvidence(ps[0])
	if ps[0].Kind != ledger.KindThreshold || ev.Value == nil || strconv.FormatFloat(*ev.Value, 'g', -1, 64) != number.Get("value") || ps[0].MadeBy != ana || ps[0].State != ledger.StateProposed || ev.Backtest == nil {
		t.Errorf("the proposal: %+v %+v", ps[0], ev)
	}
	// While it waits, no other: the buttons are off, with the one waiting.
	_, body, _ = ui(t, h, http.MethodPost, "/rules/Errors/sweep", ana, "same-origin", url.Values{})
	if len(postForms(body, "/proposals")) != 0 || !strings.Contains(body, `id="sweep-open"`) {
		t.Errorf("buttons while a proposal waits: %v", postForms(body, "/proposals"))
	}
	// Once it is dropped, the "for" of a row proposes as the form would.
	if _, err := s.l.Move(ctx, ps[0].ID, []string{ledger.StateProposed}, ledger.StateDropped, ana, ledger.Step{}); err != nil {
		t.Fatal(err)
	}
	code, _, _ = ui(t, h, http.MethodPost, "/proposals", ana, "same-origin", forOnly)
	if code != http.StatusSeeOther {
		t.Fatalf("proposing the for: %d", code)
	}
	ps, _ = s.l.Proposals(ctx, ledger.ProposalQuery{Rule: "Errors", States: []string{ledger.StateProposed}})
	if len(ps) != 1 || ps[0].Kind != ledger.KindFor {
		t.Fatalf("the for proposal: %+v", ps)
	}
	if ev := proposalEvidence(ps[0]); ev.For.String() != forOnly.Get("for") && verdict.Duration(ev.For) != forOnly.Get("for") {
		t.Errorf("its for: %v, the row's %s", ev.For, forOnly.Get("for"))
	}
}

// A team's editor sweeps their team's rules, as they propose for them, and
// no one else's.
func TestSweepTeamEditor(t *testing.T) {
	parallel(t)
	s, _ := boundsServer(t, teamsConfig, nil)
	h := s.Handler()
	if code, body, _ := ui(t, h, http.MethodGet, "/rules/PayDown?tab=sweep", pat, "none", nil); code != 200 || !strings.Contains(body, `action="/rules/PayDown/sweep"`) {
		t.Errorf("their team's tab: %d", code)
	}
	code, body, _ := ui(t, h, http.MethodGet, "/rules/CartSlow?tab=sweep", pat, "none", nil)
	if code != 200 || strings.Contains(body, `action="/rules/CartSlow/sweep"`) || !strings.Contains(body, "<bdi>checkout</bdi>") {
		t.Errorf("another team's tab: %d", code)
	}
	if code, body, _ := ui(t, h, http.MethodPost, "/rules/PayDown/sweep", pat, "same-origin", url.Values{}); code != 200 || !strings.Contains(body, "What each would have done") {
		t.Errorf("sweeping their team's: %d", code)
	}
	if code, _, _ := ui(t, h, http.MethodPost, "/rules/CartSlow/sweep", pat, "same-origin", url.Values{}); code < 400 {
		t.Errorf("sweeping another team's: %d", code)
	}
}

// The answer is in each language, with nothing left in English.
func TestSweepInEachLanguage(t *testing.T) {
	s := sweepServer(t, nil)
	h := s.Handler()
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	for _, n := range names {
		r := httptest.NewRequest(http.MethodPost, "/rules/Errors/sweep", strings.NewReader(""))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("X-Forwarded-Email", ana)
		r.Header.Set("Accept-Language", n.Code)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `<html lang="`+n.Code+`">`) || !strings.Contains(w.Body.String(), `id="sweep-rows"`) {
			t.Errorf("%s: %d", n.Code, w.Code)
		}
		if n.Code == "ko" && !strings.Contains(w.Body.String(), "임계값과 &#34;for&#34;는 지금 그대로 두고 keep_firing_for만 바꿔 본 결과예요:") {
			t.Errorf("ko: no keep_firing_for table in %s", w.Body.String())
		}
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
}

// MCP's sweep is under --mcp-compare and its role, answers the report with
// every pair, and is refused while another comparison runs.
func TestSweepMCP(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := sweepServer(t, func(c *Config) { c.Editors = []string{"ed@example.com"} })
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	has := func(cs *mcp.ClientSession) bool {
		res, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range res.Tools {
			if x.Name == "sweep" {
				if x.Annotations == nil || !x.Annotations.ReadOnlyHint {
					t.Error("sweep should say it only reads")
				}
				return true
			}
		}
		return false
	}
	if has(connect(t, ts.URL, "viewer@example.com")) || !has(connect(t, ts.URL, "ed@example.com")) {
		t.Error("sweep is for the editors --mcp-compare names")
	}
	edit := connect(t, ts.URL, "ed@example.com")
	var out verdict.SweepReport
	if failed, text := call(t, edit, "sweep", map[string]any{"rule": "Errors"}, &out); failed {
		t.Fatalf("sweep: %s", text)
	}
	want, _, err := s.sweepRule(ctx, "Errors", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rule != "Errors" || !out.NumberSwept || len(out.Rows) != len(want.Rows) || len(out.Rows) < 10 {
		t.Errorf("sweep: %d rows, want %d: %+v", len(out.Rows), len(want.Rows), out)
	}
	// Its keep_firing_fors are in the answer, beside the rows: the rule's own
	// marked now, shortest first.
	if len(out.Keeps) != 6 || !out.Keeps[0].Now || out.Keeps[5].Keep != time.Hour || out.Keeps[1].Keep != 5*time.Minute || out.Keeps[0].OnFront {
		t.Errorf("sweep's keep_firing_for: %+v", out.Keeps)
	}
	if failed, text := call(t, edit, "sweep", map[string]any{"rule": "Nope"}, &out); !failed || !strings.Contains(text, `no rule in effect is called "Nope"`) {
		t.Errorf("an unknown rule: %s", text)
	}
	s.comparing.Lock()
	failed, text := call(t, edit, "sweep", map[string]any{"rule": "Errors"}, &out)
	s.comparing.Unlock()
	if !failed || !strings.Contains(text, "another comparison is running") {
		t.Errorf("while another comparison runs: %v %s", failed, text)
	}
	// Without --mcp-compare no one has it.
	plain := sweepServer(t, func(c *Config) { c.Editors = []string{"ed@example.com"}; c.MCPCompare = "" })
	ts2 := httptest.NewServer(plain.Handler())
	defer ts2.Close()
	if has(connect(t, ts2.URL, "ed@example.com")) {
		t.Error("sweep with no --mcp-compare")
	}
}

// A row differs from the rule as it is in its number, its "for" or both, and
// has a button for each: none for the rule as it is, and none for a "for" of
// none, which no proposal sets.
func TestSweepRowButtons(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := sweepServer(t, nil)
	rep, r, err := s.sweepRule(ctx, "Errors", false, false)
	if err != nil {
		t.Fatal(err)
	}
	// The rule as it is and one of each kind, all on the front.
	var some []verdict.SweepRow
	for _, p := range []struct {
		n float64
		d time.Duration
	}{{5, 2 * time.Minute}, {5, 0}, {6, 0}, {6, 2 * time.Minute}, {5, 15 * time.Minute}, {6, 15 * time.Minute}} {
		row := sweepRowAt(t, rep, p.n, p.d)
		row.OnFront = true
		some = append(some, row)
	}
	rep.Rows = some
	v := sweepViewOf(rep, r)
	seen := map[string]bool{}
	for _, row := range v.Rows {
		number := row.Number != "5"
		forOf := row.For != "2m"
		switch {
		case row.Now:
			if row.ProposeNumber || row.ProposeFor || row.NoFor {
				t.Errorf("the rule as it is has a button: %+v", row)
			}
			seen["now"] = true
		case row.Number == "5" && row.For == "":
			seen["for none"] = row.NoFor && !row.ProposeFor && !row.ProposeNumber
		case row.Number != "5" && row.For == "":
			seen["both, for none"] = row.NoFor && row.ProposeNumber && row.DiffFor && !row.ProposeFor
		case number && !forOf:
			seen["number"] = row.ProposeNumber && !row.ProposeFor && !row.DiffFor && row.Value != "" && row.Bound == 0
		case !number && forOf:
			seen["for"] = row.ProposeFor && !row.ProposeNumber && row.ForValue == row.For
		default:
			seen["both"] = row.ProposeNumber && row.ProposeFor && row.DiffFor
		}
	}
	for _, k := range []string{"now", "for none", "both, for none", "number", "for", "both"} {
		if !seen[k] {
			t.Errorf("no row of kind %q with its buttons right", k)
		}
	}
}
