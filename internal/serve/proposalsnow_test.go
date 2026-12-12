package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// bodyOf is a proposal's pull request's description, with what its
// evidence says now, as its page and the recipes are given it.
func bodyOf(t *testing.T, s *Server, p ledger.Proposal) string {
	t.Helper()
	ls, err := s.linesNow(context.Background(), []ledger.Proposal{p})
	if err != nil {
		t.Fatal(err)
	}
	return s.prBody(ls[0])
}

// restartsFile is the restart rule of 0.41.0's deployment: a condition that
// counts events over 30m, its for a minute.
const restartsFile = `groups:
  - name: pods
    rules:
      - alert: RestartsNow
        expr: increase(restarts[30m]) > 0.5
        for: 1m
        labels: {severity: page}
`

// unrecordedFrom and unrecordedTo are a period with no incident in it or in
// the two weeks before it, long before the test servers' INC-1.
var (
	unrecordedFrom = time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
	unrecordedTo   = time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
)

// keptAs keeps a proposal of RestartsNow's for, 1m → 1h, with evidence as
// another lapilli kept it: semantics and version (0 and "" for one before
// they were kept), and its backtest over [from, to), 141 firings → 3,
// none catching anything, noRecord as it kept it (nil, not kept). It keeps
// no for_outlasts, as 0.40 didn't.
func keptAs(t *testing.T, s *Server, semantics int, version string, from, to time.Time, noRecord *bool) int64 {
	t.Helper()
	return keptFor(t, s, "RestartsNow", semantics, version, from, to, noRecord)
}

// keptFor is keptAs of another rule of the pods group, by its name.
func keptFor(t *testing.T, s *Server, rule string, semantics int, version string, from, to time.Time, noRecord *bool) int64 {
	t.Helper()
	ctx := context.Background()
	f, err := s.current(ctx, rule, false)
	if err != nil {
		t.Fatal(err)
	}
	hour := time.Hour
	want := f.rule
	want.For = hour
	ev := evidence{From: "suggestion", Edit: &rules.Edit{Name: rule, Group: "pods", For: &hour}, For: hour, Semantics: semantics, Version: version,
		Backtest: &backtest{From: from, To: to, Before: side{Firings: 141}, After: side{Firings: 3}, Lost: []string{}, Gained: []string{}, Later: []string{}, NoRecord: noRecord}}
	raw, _ := json.Marshal(ev)
	id, err := s.l.Propose(ctx, ledger.Proposal{Rule: rule, Kind: ledger.KindFor, Path: ledger.PathGit, MadeBy: ledger.Proposer,
		Source: f.doc.Source, DocHash: rules.Hash(f.doc.Data), Before: ruleText(f.rule), BeforeHash: ruleHash(f.rule),
		After: ruleText(want), AfterHash: ruleHash(want), Diff: rules.Diff("restarts.yaml", []byte(ruleText(f.rule)), []byte(ruleText(want))), Evidence: raw})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// restartsServer is a changes server with the restart rule beside Errors.
func restartsServer(t *testing.T, more func(*Config)) (*Server, string) {
	t.Helper()
	s, dir := changesServer(t, more)
	if err := os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(restartsFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.look(context.Background(), new(string)); err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func apiProposalOf(t *testing.T, h http.Handler, id int64) map[string]any {
	t.Helper()
	code, body, _ := ui(t, h, http.MethodGet, "/api/v1/proposals/"+itoa(id), bo, "", nil)
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); code != 200 || err != nil {
		t.Fatalf("the API: %d %v %s", code, err, body)
	}
	return out
}

// TestOldProposalReadNow: a proposal 0.40 made of the restart rule's for,
// 1m → 1h, kept no for_outlasts, no version and no record of its period,
// which had no incident written down. Read now, its page, the proposals
// list, the API, its pull request's description and MCP say its for
// outlasts one event; its backtest counts its firings, 141 → 3, and calls
// that neither better nor worse, with "–" for what it caught or missed;
// and it is stale, its approval held until it is backtested again, on the
// page and by the server.
func TestOldProposalReadNow(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, nil)
	h := s.Handler()
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	page := func(who string) string {
		t.Helper()
		code, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), who, "", nil)
		if code != 200 {
			t.Fatalf("its page: %d", code)
		}
		return html.UnescapeString(body)
	}
	body := page(cy)
	outlast := "As proposed, its for (1h) is as long as the 30m its condition counts over, or longer: one event alone could never fire it; only events that keep coming for 1h would."
	noRecord := "No incident was written down, or found from user impact, in the period or the two weeks before it: the firings are counted, not judged. Fewer firings aren't better, nor more worse: fewer may be events that happened, hidden."
	stale := "It is stale, so it isn't approved until it is backtested again: it was backtested by an earlier lapilli, before backtests were numbered by how they run and judge."
	for _, want := range []string{outlast, noRecord, stale, offButton("Approve", "approve-why", "Held until it is backtested again: it is stale"),
		`<tr><th scope="row">Fired</th><td class="n">141</td><td class="n">3</td><td class="n"> <span class="delta">Down 138</span></td></tr>`,
		`<tr><th scope="row">Caught something</th><td class="n">–</td><td class="n">–</td><td class="n">–</td></tr>`} {
		if !strings.Contains(body, want) {
			t.Errorf("its page doesn't say %q", want)
		}
	}
	if i := strings.Index(body, `id="backtest"`); i < 0 || strings.Contains(body[i:strings.Index(body, `id="approval"`)], "delta better") ||
		strings.Contains(body[i:strings.Index(body, `id="approval"`)], "delta worse") {
		t.Error("its backtest calls fewer firings better")
	}
	if keyFor(t, h, id, cy, "approve") != "" {
		t.Error("a stale proposal can be approved from its page")
	}
	// An editor is offered to backtest it again; a viewer sees why not.
	if !strings.Contains(page(bo), `action="/proposals/`+itoa(id)+`/backtest"`) {
		t.Error("an editor isn't offered to backtest it again")
	}
	// An approval with a key from before it was found stale is refused.
	p := state(t, s, id)
	code, _, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/approve", cy, "same-origin", url.Values{"key": {s.formKey(p, cy, "approve")}, "read": {"1"}})
	if p = state(t, s, id); code != http.StatusBadRequest || p.State != ledger.StateProposed || len(p.Approvals) != 0 {
		t.Errorf("approving it: %d, %s with %d approvals", code, p.State, len(p.Approvals))
	}
	// The list: a badge, and the for that outlasts one event.
	_, rows, _ := ui(t, h, http.MethodGet, "/proposals", cy, "", nil)
	for _, want := range []string{"stale: backtest it again", "as proposed, one event alone can&#39;t fire it"} {
		if !strings.Contains(rows, want) {
			t.Errorf("the list doesn't say %q", want)
		}
	}
	// The API, one and all.
	one := apiProposalOf(t, h, id)
	if one["stale"] != staleNoVersion || one["no_record"] != true || mustJSON(one["for_outlasts"]) != `{"for_ns":3600000000000,"window_ns":1800000000000}` {
		t.Errorf("the API: stale %v, no_record %v, for_outlasts %v", one["stale"], one["no_record"], one["for_outlasts"])
	}
	_, all, _ := ui(t, h, http.MethodGet, "/api/v1/proposals", bo, "", nil)
	var list struct{ Proposals []map[string]any }
	if json.Unmarshal([]byte(all), &list); len(list.Proposals) != 1 || list.Proposals[0]["stale"] != staleNoVersion || list.Proposals[0]["no_record"] != true {
		t.Errorf("the API's list: %s", all)
	}
	// Its pull request's description: counted, not judged, as --compare
	// says of such a period, and what its for means.
	pr := bodyOf(t, s, p)
	if !strings.Contains(pr, "fired 141 times as it is, 3 as proposed. "+verdict.NoRecordCompared+" "+noRecordFewer) || strings.Contains(pr, "catching an incident") ||
		!strings.Contains(pr, outlast) {
		t.Errorf("its description:\n%s", pr)
	}
	// MCP.
	_, out, err := s.toolRule(ctx, nil, ruleIn{Name: "RestartsNow"})
	if err != nil || len(out.Proposals) != 1 {
		t.Fatalf("MCP: %+v %v", out.Proposals, err)
	}
	x := out.Proposals[0]
	if x.Stale != staleNoVersion || x.Outlasts != outlast || x.Backtest == nil || !x.Backtest.NoRecord || x.Backtest.Caught != nil || x.Backtest.Fired != [2]int{141, 3} {
		t.Errorf("MCP's proposal: %+v %+v", x, x.Backtest)
	}
}

// TestBacktestAgain: an editor backtests a stale proposal again, with this
// lapilli, against the rule in effect, over the twelve weeks to now. Its
// evidence is replaced, with this version and whether its period had a
// record; the old backtest is in its history, with who backtested it
// again; the approval it had, given to the old one, is taken back; and it
// is no longer stale, so it is approved. A fresh one isn't backtested
// again.
func TestBacktestAgain(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, func(c *Config) { c.Approvals = 2 })
	h := s.Handler()
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	// Approved once before it was found stale, as before an upgrade.
	if _, err := s.l.Approve(ctx, id, ana, 2, time.Time{}); err != nil {
		t.Fatal(err)
	}
	code, body, hd := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/backtest", bo, "same-origin", url.Values{})
	if code != http.StatusSeeOther || hd.Get("Location") != "/proposals/"+itoa(id)+"#backtest" {
		t.Fatalf("backtesting it again: %d %s %v", code, body, hd)
	}
	p := state(t, s, id)
	ev := proposalEvidence(p)
	if p.State != ledger.StateProposed || len(p.Approvals) != 0 || ev.Version != "test" || ev.Backtest == nil || ev.Backtest.NoRecord == nil ||
		!ev.Backtest.To.After(unrecordedTo) || ev.Outlasts == nil || ev.Outlasts.Window != 30*time.Minute || ev.From != "suggestion" {
		t.Fatalf("backtested again: %+v %s", p, p.Evidence)
	}
	// Its history keeps the old backtest, and who ran it again.
	_, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), cy, "", nil)
	page = html.UnescapeString(page)
	for _, want := range []string{"Backtested again by <bdi>bo@example.com</bdi>, with lapilli <bdi>test</bdi>",
		"The backtest it replaced, from 2026-07-06 to 2026-09-28: fired 141 times as it was, 3 as proposed.",
		"Approvals withdrawn, given to the backtest it replaced: <bdi>ana@example.com</bdi>. Approve it again."} {
		if !strings.Contains(page, want) {
			t.Errorf("its history doesn't say %q", want)
		}
	}
	if strings.Contains(page, "It is stale") {
		t.Error("still stale once backtested again")
	}
	// Fresh, it is approved, by two.
	if code, body := approve(t, h, id, ana); code != http.StatusSeeOther {
		t.Fatalf("approving: %d %s", code, body)
	}
	// A fresh one isn't backtested again, and the page offers it no form.
	if code, _, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/backtest", bo, "same-origin", url.Values{}); code != http.StatusBadRequest {
		t.Errorf("a fresh proposal backtested again: %d", code)
	}
	if _, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), bo, "", nil); strings.Contains(page, "/backtest\"") {
		t.Error("a fresh proposal offers to be backtested again")
	}
}

// TestBacktestAgainRefused: backtesting again is an editor's, from this
// site, as proposing is; never a viewer's, anyone's who isn't signed in,
// another site's, or a read-only server's; counted against the reader's
// tries an hour; and refused when the rule changed since, which the page
// says, as the API does.
func TestBacktestAgainRefused(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := restartsServer(t, func(c *Config) { c.Editors = []string{bo} })
	h := s.Handler()
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	path := "/proposals/" + itoa(id) + "/backtest"
	for name, c := range map[string]struct {
		who, site string
		want      int
	}{
		"a viewer":          {"viewer@example.com", "same-origin", http.StatusForbidden},
		"no one signed in":  {"", "same-origin", http.StatusForbidden},
		"from another site": {bo, "cross-site", http.StatusForbidden},
	} {
		if code, _, _ := ui(t, h, http.MethodPost, path, c.who, c.site, url.Values{}); code != c.want {
			t.Errorf("%s: %d, want %d", name, code, c.want)
		}
	}
	if _, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), "viewer@example.com", "", nil); !strings.Contains(page, offButton("Backtest again", "again-why", "Editors only")) {
		t.Error("a viewer isn't shown why they can't backtest it again")
	}
	// The reader's tries an hour, as proposing counts them.
	for range triesAnHour {
		s.tries.take(bo, false, time.Now())
	}
	if code, _, _ := ui(t, h, http.MethodPost, path, bo, "same-origin", url.Values{}); code != http.StatusTooManyRequests {
		t.Errorf("past the tries an hour: %d", code)
	}
	s.tries = tries{}
	// Read-only: no one's.
	s.cfg.ReadOnly = true
	if code, _, _ := ui(t, h, http.MethodPost, path, bo, "same-origin", url.Values{}); code != http.StatusForbidden {
		t.Errorf("read-only: %d", code)
	}
	s.cfg.ReadOnly = false
	if p := state(t, s, id); proposalEvidence(p).Version != "" {
		t.Fatalf("backtested again by one refused: %s", p.Evidence)
	}
	// The rule changed since: refused, and said so, its approval held.
	if err := os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(strings.Replace(restartsFile, "> 0.5", "> 1.5", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	code, body, _ := ui(t, h, http.MethodPost, path, bo, "same-origin", url.Values{})
	if code != http.StatusBadRequest || !strings.Contains(html.UnescapeString(body), "the rule changed since it was proposed, so the proposal no longer applies to the rule as it is") {
		t.Errorf("the rule changed since: %d %s", code, body)
	}
	_, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
	if !strings.Contains(html.UnescapeString(page), "it changed since, so this is refused when checked again. Propose it again from the rule's page.") {
		t.Error("its page doesn't say the rule changed since")
	}
	if one := apiProposalOf(t, h, id); one["stale"] != staleRule {
		t.Errorf("the API: %v", one["stale"])
	}
	// The rule changed and nothing else: refused, as it says, not as
	// fresh.
	if p := state(t, s, id); proposalEvidence(p).Version != "" {
		t.Fatalf("backtested again: %s", p.Evidence)
	}
	s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateDropped, "ana", ledger.Step{})
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(restartsFile), 0o644)
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	fresh := keptAs(t, s, verdict.Semantics, "test", unrecordedFrom, unrecordedTo, nil)
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(strings.Replace(restartsFile, "> 0.5", "> 1.5", 1)), 0o644)
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(fresh)+"/backtest", bo, "same-origin", url.Values{}); code != http.StatusBadRequest ||
		!strings.Contains(html.UnescapeString(body), "the rule changed since it was proposed") {
		t.Errorf("only the rule changed since: %d %s", code, body)
	}
}

// TestStaleWhy: a proposal waiting for approval is stale when the lapilli
// that made it is of another minor version, or when its period's record
// changed since: an incident written down in it, or none keeping it any
// more. One of the same minor version, of its period's record as it is,
// isn't; nor is one approved, or one with no backtest.
func TestStaleWhy(t *testing.T) {
	ctx := context.Background()
	s, _ := restartsServer(t, nil)
	why := func(id int64) string {
		t.Helper()
		ls, err := s.linesNow(ctx, []ledger.Proposal{state(t, s, id)})
		if err != nil {
			t.Fatal(err)
		}
		if ls[0].StaleWhy == nil {
			return ""
		}
		return ls[0].StaleWhy.Text("en")
	}
	yes, no := true, false
	drop := func(id int64) {
		s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateDropped, "ana", ledger.Step{})
	}
	s.cfg.Version = "v0.42.0"
	id := keptAs(t, s, verdict.Semantics+1, "v0.43.0", unrecordedFrom, unrecordedTo, &yes)
	if got := why(id); got != "it was backtested by lapilli v0.43.0, which runs or judges as a newer lapilli does: approve it once this one is as new, or backtest it again here" {
		t.Errorf("a newer number for how it backtests: %q", got)
	}
	drop(id)
	// This one of the third number: one of the second is older.
	defer func(was int) { semantics = was }(semantics)
	semantics = 3
	id = keptAs(t, s, 2, "v0.41.0", unrecordedFrom, unrecordedTo, &yes)
	if got := why(id); got != "it was backtested by lapilli v0.41.0, which runs or judges as an earlier lapilli did" {
		t.Errorf("an older number for how it backtests: %q", got)
	}
	drop(id)
	semantics = verdict.Semantics
	// Another version that replays and judges alike: not stale, whatever
	// its number, as an upgrade that changes neither leaves it.
	id = keptAs(t, s, verdict.Semantics, "v0.40.1", unrecordedFrom, unrecordedTo, &yes)
	if got := why(id); got != "" {
		t.Errorf("another version, backtesting alike: %q", got)
	}
	// An incident written down in its period since.
	if _, err := s.l.Put(ctx, incident.Incident{ID: "INC-8", Title: "Written down late", Start: unrecordedFrom.Add(30 * 24 * time.Hour),
		End: unrecordedFrom.Add(30*24*time.Hour + time.Hour)}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if got := why(id); got != "an incident was written down in its period's weeks since it was backtested" {
		t.Errorf("an incident written down since: %q", got)
	}
	drop(id)
	// Kept then, none keeping it now.
	id = keptAs(t, s, verdict.Semantics, "v0.41.0", unrecordedFrom.AddDate(0, 0, -100), unrecordedFrom.AddDate(0, 0, -16), &no)
	if got := why(id); got != "no incident keeps the record of its period's weeks any more" {
		t.Errorf("no record any more: %q", got)
	}
	// Approved, it isn't held: it is backtested again when carried out.
	s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateApproved, "ana", ledger.Step{})
	if got := why(id); got != "" {
		t.Errorf("approved: %q", got)
	}
}

// TestStaleNotByVersion: a proposal made by a lapilli of no version, or of
// one that backtests as this one does, isn't stale: what decides is how it
// was backtested (verdict.Semantics), the version kept only to be shown,
// as dev when there is none. The demo's proposal, made by one of no
// version, isn't either.
func TestStaleNotByVersion(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, func(c *Config) { c.Version = "" })
	id, err := s.propose(ctx, ask{Rule: "RestartsNow", Kind: ledger.KindFor, For: 10 * time.Minute, From: "person"}, bo, false, true)
	if err != nil {
		t.Fatal(err)
	}
	p := state(t, s, id)
	ls, err := s.linesNow(ctx, []ledger.Proposal{p})
	if ev := proposalEvidence(p); err != nil || ls[0].StaleWhy != nil || ev.Version != "dev" || ev.Semantics != verdict.Semantics {
		t.Errorf("made with no version: %v %+v %s", err, ls[0].StaleWhy, p.Evidence)
	}
	s.cfg.Version = "v9.9.9"
	if ls, _ := s.linesNow(ctx, []ledger.Proposal{p}); ls[0].StaleWhy != nil {
		t.Errorf("upgraded, backtesting alike: %+v", ls[0].StaleWhy)
	}
	d := demoServer(t)
	ps, err := d.l.Proposals(ctx, ledger.ProposalQuery{States: []string{ledger.StateProposed}})
	if err != nil || len(ps) == 0 {
		t.Fatalf("the demo's proposals: %v %v", ps, err)
	}
	if ls, err := d.linesNow(ctx, ps); err != nil || ls[0].StaleWhy != nil || ls[0].Stale {
		t.Errorf("the demo's proposal is stale: %v %+v", err, ls[0].StaleWhy)
	}
}

// TestProposalsStaleFilter: stale=1 lists the proposals waiting for
// approval that are stale alone, counted, with a chip that takes it away,
// carried by the form and the other links; with none, says so.
func TestProposalsStaleFilter(t *testing.T) {
	parallel(t)
	s, _ := restartsServer(t, nil)
	h := s.Handler()
	fresh := proposeFor(t, h, "15m")
	old := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	if _, body, _ := ui(t, h, http.MethodGet, "/proposals", cy, "", nil); !strings.Contains(body, `<a href="/proposals?stale=1">Show the stale ones alone</a>`) {
		t.Error("the list doesn't link to its stale ones")
	}
	_, body, _ := ui(t, h, http.MethodGet, "/proposals?stale=1", cy, "", nil)
	if !strings.Contains(body, `href="/proposals/`+itoa(old)+`"`) || strings.Contains(body, `href="/proposals/`+itoa(fresh)+`"`) {
		t.Errorf("stale=1 lists #%d alone", old)
	}
	for _, want := range []string{"1 of 1 proposal", `<input type="hidden" name="stale" value="1">`, `Proposals: stale`} {
		if !strings.Contains(html.UnescapeString(body), want) {
			t.Errorf("stale=1 doesn't have %q", want)
		}
	}
	if _, body, _ := ui(t, h, http.MethodGet, "/proposals?stale=1&kind=threshold", cy, "", nil); !strings.Contains(body, "No proposal matches these filters.") {
		t.Error("stale=1 with another kind")
	}
	s.l.Move(context.Background(), old, []string{ledger.StateProposed}, ledger.StateDropped, "ana", ledger.Step{})
	if _, body, _ := ui(t, h, http.MethodGet, "/proposals?stale=1", cy, "", nil); !strings.Contains(body, "No proposal waiting for approval is stale.") {
		t.Error("stale=1 with none stale doesn't say so")
	}
}

// TestBacktestAgainByAgent: an agent backtests a stale proposal again only
// where --mcp-propose lets it propose, for the person it acts for, its
// tries counted apart from theirs; without it, there is no such tool.
func TestBacktestAgainByAgent(t *testing.T) {
	parallel(t)
	s, _ := restartsServer(t, func(c *Config) { c.MCPPropose = "editors" })
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	cs := connect(t, ts.URL, bo)
	// It withdraws approvals, and isn't the same twice: an agent is told so.
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tools.Tools, func(x *mcp.Tool) bool { return x.Name == "backtest_again" })
	if i < 0 || tools.Tools[i].Annotations == nil || tools.Tools[i].Annotations.IdempotentHint || tools.Tools[i].Annotations.DestructiveHint == nil ||
		!*tools.Tools[i].Annotations.DestructiveHint {
		t.Errorf("backtest_again's hints: %+v", tools.Tools)
	}
	// Its tries used up: refused, the person's own left as they were.
	for range triesAnHour {
		s.tries.take(bo, true, time.Now())
	}
	var out backtestAgainOut
	if failed, text := call(t, cs, "backtest_again", map[string]any{"id": id}, &out); !failed || !strings.Contains(text, "as many proposals in the last hour") {
		t.Errorf("past its tries: %v %s", failed, text)
	}
	if !s.tries.may(bo, false, time.Now()) {
		t.Error("an agent's tries counted against the person's")
	}
	s.tries = tries{}
	if failed, text := call(t, cs, "backtest_again", map[string]any{"id": id}, &out); failed {
		t.Fatalf("backtest_again: %s", text)
	}
	p := state(t, s, id)
	if proposalEvidence(p).Version != "test" {
		t.Errorf("not backtested again: %s", p.Evidence)
	}
	steps, _, _ := s.l.ProposalSteps(context.Background(), id, 10)
	if len(steps) == 0 || steps[len(steps)-1].By != bo || !strings.HasSuffix(steps[len(steps)-1].What, "backtested again") ||
		!strings.Contains(steps[len(steps)-1].After, `"agent":true`) {
		t.Errorf("its history: %+v", steps)
	}
	// An agent's, for whom, on its page and through MCP.
	if _, page, _ := ui(t, s.Handler(), http.MethodGet, "/proposals/"+itoa(id), cy, "", nil); !strings.Contains(html.UnescapeString(page),
		"Backtested again by an agent, for <bdi>bo@example.com</bdi>, with lapilli <bdi>test</bdi>") {
		t.Error("its page doesn't say an agent backtested it again")
	}
	var rule ruleDetailOut
	if failed, text := call(t, cs, "rule", map[string]any{"name": "RestartsNow"}, &rule); failed || len(rule.Proposals) != 1 || rule.Proposals[0].Again == nil ||
		!rule.Proposals[0].Again.Agent || rule.Proposals[0].Again.By != bo {
		t.Errorf("MCP's rule: %s %+v", text, rule.Proposals)
	}
	// A fresh one: refused.
	if failed, _ := call(t, cs, "backtest_again", map[string]any{"id": id}, &out); !failed {
		t.Error("a fresh one backtested again")
	}
	// Without --mcp-propose, or for a role it doesn't give, no tool.
	for _, c := range []struct {
		more func(*Config)
		who  string
	}{{nil, ana}, {func(c *Config) { c.MCPPropose = "admins" }, bo}} {
		s2, _ := restartsServer(t, c.more)
		ts2 := httptest.NewServer(s2.Handler())
		defer ts2.Close()
		tools, err := connect(t, ts2.URL, c.who).ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range tools.Tools {
			if x.Name == "backtest_again" {
				t.Errorf("backtest_again for %s with --mcp-propose %q", c.who, s2.cfg.MCPPropose)
			}
		}
	}
}

// TestOutlastsReadOnce: what a proposal's for proposes is worked out once
// while serve runs: a rule found only in the version in effect when it was
// made is read once, not on every list.
func TestOutlastsReadOnce(t *testing.T) {
	ctx := context.Background()
	s, dir := restartsServer(t, nil)
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	// Made when the version it was made against was in effect, as the
	// tests' clock has it.
	ledgerExec(t, s, "UPDATE proposals SET made = ? WHERE id = ?", now.Unix(), id)
	// The rule changed since: the rule it was made against is only in the
	// version before.
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(strings.Replace(restartsFile, "for: 1m", "for: 2m", 1)), 0o644)
	s.now = func() time.Time { return now.Add(time.Minute) }
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	p := state(t, s, id)
	for i := 0; i < 3; i++ {
		before := namedReads.Load()
		ls, err := s.linesNow(ctx, []ledger.Proposal{p})
		if err != nil {
			t.Fatal(err)
		}
		if ls[0].Outlasts == nil || ls[0].Outlasts.Window != 30*time.Minute {
			t.Fatalf("read %d: %+v", i, ls[0].Outlasts)
		}
		// The latest, for whether it is stale; the version it was made
		// against, the first time alone.
		if n, most := namedReads.Load()-before, map[bool]int64{true: 2, false: 1}[i == 0]; n > most {
			t.Errorf("read %d: %d versions parsed, want %d at most", i, n, most)
		}
	}
}

// TestStalePagesTranslated: the pages a stale proposal, one backtested
// again and the stale filter are shown on are in every language, and
// accessible, as an approver, an editor and an admin see them.
func TestStalePagesTranslated(t *testing.T) {
	ctx := context.Background()
	s, dir := restartsServer(t, func(c *Config) { c.Approvals = 2 })
	h := s.Handler()
	stale := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	s.l.Approve(ctx, stale, ana, 2, time.Time{})
	if code, body, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(stale)+"/backtest", bo, "same-origin", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("backtesting again: %d %s", code, body)
	}
	// Backtested again, then stale by the rule.
	again := stale
	s.l.Move(ctx, again, []string{ledger.StateProposed}, ledger.StateDropped, "ana", ledger.Step{})
	other := keptAs(t, s, verdict.Semantics+1, "v0.40.1", unrecordedFrom, unrecordedTo, nil)
	paths := []string{"/proposals", "/proposals?stale=1", "/proposals?state=all", "/proposals/" + itoa(again), "/proposals/" + itoa(other), "/rules/RestartsNow?tab=proposals"}
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	for _, who := range []string{ana, bo, cy} {
		pageA11y(t, h, who, paths...)
	}
	// One whose rule changed since.
	s.l.Move(ctx, other, []string{ledger.StateProposed}, ledger.StateDropped, "ana", ledger.Step{})
	changed := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(strings.Replace(restartsFile, "> 0.5", "> 1.5", 1)), 0o644)
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{ana, bo, cy} {
		pageA11y(t, h, who, "/proposals/"+itoa(changed), "/proposals?stale=1")
	}
	for _, x := range []string{staleRule, staleNoVersion, staleVersion, staleRecorded, staleUnrecorded, staleSaid} {
		for lang := range catalogs {
			tr(lang, x)
		}
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
}

// TestOutlastsFinishedKept: a proposal finished with (applied, dropped,
// refused, failed) says the for_outlasts it kept, and no version is read
// for it: its rule is as it was, or gone, and its page records what was.
func TestOutlastsFinishedKept(t *testing.T) {
	ctx := context.Background()
	s, dir := restartsServer(t, nil)
	ids := againstVersions(t, s, dir, 3, 5, ledger.StateApplied)
	// One kept none, though its for outlasts one event: it says none.
	var ps []ledger.Proposal
	for _, id := range ids {
		ps = append(ps, state(t, s, id))
	}
	before := namedReads.Load()
	ls, err := s.linesNow(ctx, ps)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.Outlasts != nil {
			t.Errorf("#%d, applied: worked out anew: %+v", l.ID, l.Outlasts)
		}
	}
	if n := namedReads.Load() - before; n != 1 {
		t.Errorf("%d versions parsed, want the latest alone", n)
	}
}

// TestOutlastsOldVersionsBounded: open proposals made against older
// versions have them parsed oldVersionsMost at a time: the rest say what
// they kept, and are worked out by the reads after.
func TestOutlastsOldVersionsBounded(t *testing.T) {
	ctx := context.Background()
	s, dir := restartsServer(t, nil)
	ids := againstVersions(t, s, dir, oldVersionsMost+2, oldVersionsMost+3, ledger.StateApproved)
	var ps []ledger.Proposal
	for _, id := range ids {
		ps = append(ps, state(t, s, id))
	}
	worked := func() int {
		t.Helper()
		before := namedReads.Load()
		ls, err := s.linesNow(ctx, ps)
		if err != nil {
			t.Fatal(err)
		}
		if n := namedReads.Load() - before; n > 1+oldVersionsMost {
			t.Errorf("%d versions parsed in one read, want %d at most", n, 1+oldVersionsMost)
		}
		k := 0
		for _, l := range ls {
			if l.Outlasts != nil && l.Outlasts.Window == 30*time.Minute {
				k++
			}
		}
		return k
	}
	if k := worked(); k != oldVersionsMost {
		t.Errorf("the first read worked out %d, want %d", k, oldVersionsMost)
	}
	if k := worked(); k != len(ids) {
		t.Errorf("the second read worked out %d, want all %d", k, len(ids))
	}
}

// TestOutlastsByEvidence: what a proposal's for_outlasts says is kept by
// its evidence too: evidence kept anew, as backtesting again keeps it, is
// read anew.
func TestOutlastsByEvidence(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, nil)
	id := keptAs(t, s, verdict.Semantics, "test", unrecordedFrom, unrecordedTo, nil)
	read := func() *verdict.Outlast {
		t.Helper()
		ls, err := s.linesNow(ctx, []ledger.Proposal{state(t, s, id)})
		if err != nil {
			t.Fatal(err)
		}
		return ls[0].Outlasts
	}
	if read() == nil {
		t.Fatal("a for of 1h over 30m doesn't outlast")
	}
	ten := 10 * time.Minute
	ev, _ := json.Marshal(evidence{From: "suggestion", Edit: &rules.Edit{Name: "RestartsNow", Group: "pods", For: &ten}, For: ten, Semantics: verdict.Semantics, Version: "test"})
	ledgerExec(t, s, "UPDATE proposals SET evidence = ? WHERE id = ?", string(ev), id)
	if o := read(); o != nil {
		t.Errorf("evidence kept anew, read as before: %+v", o)
	}
}

// TestFlightsOnce: those who ask for the same while it is worked out wait
// for it, worked out once; asked once it is done, it is worked out again.
func TestFlightsOnce(t *testing.T) {
	var f flights[int]
	var released atomic.Bool
	release, started := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		f.do(context.Background(), 7, time.Minute, func(context.Context) (int, error) {
			close(started)
			<-release
			return 42, nil
		})
	}()
	<-started
	got := make([]int, 4)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _ = f.do(context.Background(), 7, time.Minute, func(context.Context) (int, error) {
				if !released.Load() {
					t.Error("worked out again while it was being worked out")
				}
				return 42, nil
			})
		}()
	}
	time.Sleep(20 * time.Millisecond) // the others ask meanwhile
	released.Store(true)
	close(release)
	waitGroup(t, &wg)
	for i, v := range got {
		if v != 42 {
			t.Errorf("%d got %d", i, v)
		}
	}
	// Once done, it is kept a while, then worked out again.
	if v, _ := f.do(context.Background(), 7, time.Minute, func(context.Context) (int, error) { return 1, nil }); v != 42 {
		t.Errorf("asked again at once: %d, not as kept", v)
	}
	f.Lock()
	f.kept[7] = keptFlight[int]{42, time.Now().Add(-flightKeptFor)}
	f.Unlock()
	if v, _ := f.do(context.Background(), 7, time.Minute, func(context.Context) (int, error) { return 1, nil }); v != 1 {
		t.Errorf("asked again once no longer kept: %d", v)
	}
}

// waitGroup waits for wg, failing the test after minutes rather than
// hanging.
func waitGroup(t *testing.T, wg *sync.WaitGroup) {
	t.Helper()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Minute):
		t.Fatal("hung")
	}
}

// TestFlightsFail: what is worked out fails each who asks, an error or a
// panic alike, and is worked out afresh when asked again; one who leaves
// fails none of the others, nor what is worked out for them; and each
// waits as long as its own context lets it. None hangs.
func TestFlightsFail(t *testing.T) {
	var logged strings.Builder
	f := flights[int]{log: slog.New(slog.NewTextHandler(&logged, nil))}
	boom := errors.New("boom")
	if _, err := f.do(context.Background(), 1, time.Minute, func(context.Context) (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Errorf("an error: %v", err)
	}
	if _, err := f.do(context.Background(), 1, time.Minute, func(context.Context) (int, error) { panic("lost") }); err == nil || !strings.Contains(err.Error(), "lost") {
		t.Errorf("a panic: %v", err)
	}
	if l := logged.String(); !strings.Contains(l, "level=ERROR") || !strings.Contains(l, "panic=lost") || !strings.Contains(l, "goroutine") {
		t.Errorf("a panic, logged: %q", l)
	}
	if v, err := f.do(context.Background(), 1, time.Minute, func(context.Context) (int, error) { return 5, nil }); v != 5 || err != nil {
		t.Errorf("asked again after a panic: %d %v", v, err)
	}
	// The first to ask leaves; the second, still there, gets it, worked
	// out under a context the first's leaving didn't cancel.
	first, leave := context.WithCancel(context.Background())
	release, started := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	var firstErr, secondErr, fnErr error
	var second int
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, firstErr = f.do(first, 2, time.Minute, func(ctx context.Context) (int, error) {
			close(started)
			<-release
			fnErr = ctx.Err()
			return 9, nil
		})
	}()
	<-started
	wg.Add(1)
	go func() {
		defer wg.Done()
		second, secondErr = f.do(context.Background(), 2, time.Minute, func(context.Context) (int, error) { return 0, errors.New("asked again") })
	}()
	// One who can't wait that long leaves on time.
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := f.do(short, 2, time.Minute, func(context.Context) (int, error) { return 0, nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("one who can't wait: %v", err)
	}
	leave()
	time.Sleep(20 * time.Millisecond)
	close(release)
	waitGroup(t, &wg)
	if !errors.Is(firstErr, context.Canceled) || second != 9 || secondErr != nil || fnErr != nil {
		t.Errorf("the first left (%v); the second got %d (%v); worked out under %v", firstErr, second, secondErr, fnErr)
	}
	// Within its own time at most.
	if _, err := f.do(context.Background(), 3, 10*time.Millisecond, func(ctx context.Context) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("past its time: %v", err)
	}
}

// TestOldNoRecordJudged: a backtest made before no_record was kept that
// caught an incident, or would miss one, judged its firings: its period
// had a record then, whatever the ledger says of it now, and its page
// says what it would miss, never that its firings were counted, not
// judged.
func TestOldNoRecordJudged(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, nil)
	f, err := s.current(ctx, "RestartsNow", false)
	if err != nil {
		t.Fatal(err)
	}
	hour := time.Hour
	for _, bt := range []backtest{
		{Before: side{Firings: 141, White: 2}, After: side{Firings: 3, White: 1}, Lost: []string{"INC-9"}, Gained: []string{}, Later: []string{}},
		{Before: side{Firings: 141}, After: side{Firings: 3}, Lost: []string{}, Gained: []string{"INC-9"}, Later: []string{}},
	} {
		bt.From, bt.To = unrecordedFrom, unrecordedTo
		ev, _ := json.Marshal(evidence{From: "suggestion", Edit: &rules.Edit{Name: "RestartsNow", Group: "pods", For: &hour}, For: hour, Backtest: &bt})
		id, err := s.l.Propose(ctx, ledger.Proposal{Rule: "RestartsNow", Kind: ledger.KindFor, Path: ledger.PathNone, MadeBy: ledger.Proposer,
			Before: ruleText(f.rule), BeforeHash: ruleHash(f.rule), After: "for: 1h\n", Evidence: ev})
		if err != nil {
			t.Fatal(err)
		}
		ls, err := s.linesNow(ctx, []ledger.Proposal{state(t, s, id)})
		if err != nil || ls[0].NoRecord {
			t.Errorf("%+v: taken as having no record: %v", bt, err)
		}
		if _, body, _ := ui(t, s.Handler(), http.MethodGet, "/proposals/"+itoa(id), cy, "", nil); strings.Contains(body, "counted, not judged") {
			t.Errorf("%+v: its page says it was counted, not judged", bt)
		}
		if no, err := s.spanNoRecord(ctx, &bt); err != nil || no {
			t.Errorf("%+v: an undo's page would take it as having no record", bt)
		}
		s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateDropped, "ana", ledger.Step{})
	}
}

// TestEarlierMissKept: a backtest run again over the twelve weeks to now
// can leave out an incident the one before it said the change misses, as
// the weeks move on. The proposal keeps it, and says so on its page, in
// its pull request's description and through MCP; its history says what
// the backtest replaced named; and what is checked again when it is
// carried out isn't refused for missing it, which was said.
func TestEarlierMissKept(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, nil)
	h := s.Handler()
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	p := state(t, s, id)
	ev := proposalEvidence(p)
	ev.Backtest.Before.White, ev.Backtest.Lost, ev.Backtest.Later = 3, []string{"INC-OLD"}, []string{"INC-LATE"}
	raw, _ := json.Marshal(ev)
	ledgerExec(t, s, "UPDATE proposals SET evidence = ? WHERE id = ?", string(raw), id)
	if code, body, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/backtest", bo, "same-origin", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("backtesting again: %d %s", code, body)
	}
	p = state(t, s, id)
	if got := proposalEvidence(p); len(got.EarlierLost) != 1 || got.EarlierLost[0] != "INC-OLD" || slices.Contains(got.Backtest.Lost, "INC-OLD") {
		t.Fatalf("kept: %s", p.Evidence)
	}
	_, page, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), cy, "", nil)
	for _, want := range []string{"An earlier backtest of it, before it was backtested again, said that as proposed it misses: <a href=\"/incidents/INC-OLD\"><bdi>INC-OLD</bdi></a>.",
		"It said that as proposed it misses: <a href=\"/incidents/INC-OLD\"><bdi>INC-OLD</bdi></a>.", "Caught later as proposed: <a href=\"/incidents/INC-LATE\"><bdi>INC-LATE</bdi></a>."} {
		if !strings.Contains(page, want) {
			t.Errorf("its page doesn't say %q", want)
		}
	}
	if pr := bodyOf(t, s, p); !strings.Contains(pr, "An earlier backtest said that as proposed it misses: `INC-OLD`.") {
		t.Errorf("its description:\n%s", pr)
	}
	_, out, err := s.toolRule(ctx, nil, ruleIn{Name: "RestartsNow"})
	if err != nil || len(out.Proposals) != 1 || out.Proposals[0].Backtest == nil || !slices.Equal(out.Proposals[0].Backtest.EarlierMissed, []string{"INC-OLD"}) {
		t.Errorf("MCP: %+v %v", out.Proposals, err)
	}
	// Checked again: an incident an earlier backtest named was approved
	// as missed; one none named is refused.
	was := proposalEvidence(p)
	if why := worse(was, evidence{Backtest: &backtest{Lost: []string{"INC-OLD"}}}); why != "" {
		t.Errorf("missing what an earlier backtest said: %q", why)
	}
	if why := worse(was, evidence{Backtest: &backtest{Lost: []string{"INC-NEW"}}}); why == "" {
		t.Error("missing what none said: not refused")
	}
}

// TestBacktestedTold: backtesting again is told as proposal.backtested, to
// the webhook and Slack, naming whose approvals were withdrawn and whether
// an agent asked for it; Lapilli's own too.
func TestBacktestedTold(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, func(c *Config) { c.Approvals = 2 })
	s.l.TellTo([]string{"webhook"})
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	if _, err := s.l.Approve(ctx, id, ana, 2, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := ui(t, s.Handler(), http.MethodPost, "/proposals/"+itoa(id)+"/backtest", bo, "same-origin", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("backtesting again: %d %s", code, body)
	}
	ns, err := s.l.Due(ctx, "webhook", time.Now().Add(time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ns, func(n ledger.Notice) bool { return n.Event == "proposal.backtested" })
	if i < 0 {
		t.Fatalf("not told: %v", ns)
	}
	var n notice
	if err := json.Unmarshal(ns[i].Body, &n); err != nil || n.Proposal == nil || !slices.Equal(n.Proposal.Withdrawn, []string{ana}) || n.Proposal.ByAgent || n.By != bo {
		t.Errorf("told: %s", ns[i].Body)
	}
	for _, c := range []struct {
		agent     bool
		withdrawn []string
		want      string
	}{
		{false, []string{ana}, "lapilli: bo@example.com backtested #" + itoa(id) + ", a new \"for\" for RestartsNow, again, and withdrew the approvals of ana@example.com"},
		{true, nil, "lapilli: an agent, for bo@example.com, backtested #" + itoa(id) + ", a new \"for\" for RestartsNow, again"},
	} {
		n.Proposal.ByAgent, n.Proposal.Withdrawn = c.agent, c.withdrawn
		if got := s.line(n); got != c.want {
			t.Errorf("its line: %q, want %q", got, c.want)
		}
	}
}

// TestBacktestAgainLedgerBound: what bounds backtesting again is kept in
// the ledger, not a replica's memory: once one ran, the same proposal,
// stale again (an incident written down in its weeks and taken away, say),
// isn't backtested again for ten minutes, with this replica's tries
// forgotten as another's would be, and the reader is told why.
func TestBacktestAgainLedgerBound(t *testing.T) {
	parallel(t)
	s, _ := restartsServer(t, nil)
	h := s.Handler()
	id := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	path := "/proposals/" + itoa(id) + "/backtest"
	if code, body, _ := ui(t, h, http.MethodPost, path, bo, "same-origin", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("backtesting again: %d %s", code, body)
	}
	// Stale again, as an earlier lapilli's would be.
	ev := proposalEvidence(state(t, s, id))
	ev.Semantics = 0
	raw, _ := json.Marshal(ev)
	ledgerExec(t, s, "UPDATE proposals SET evidence = ? WHERE id = ?", string(raw), id)
	s.tries = tries{}
	code, body, _ := ui(t, h, http.MethodPost, path, cy, "same-origin", url.Values{})
	if code != http.StatusTooManyRequests || !strings.Contains(body, "less than ten minutes ago") {
		t.Errorf("again within ten minutes, by another: %d %s", code, body)
	}
	if got := proposalEvidence(state(t, s, id)); got.Semantics != 0 {
		t.Errorf("backtested again within ten minutes: %+v", got)
	}
}

// TestPromoteHoldsStale: with --approvals lowered, a proposal that has
// the approvals it now needs is approved, unless it waits to be backtested
// again: held, as an approval of it is.
func TestPromoteHoldsStale(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, func(c *Config) { c.Approvals = 2 })
	stale := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	fresh := proposeFor(t, s.Handler(), "15m")
	for _, id := range []int64{stale, fresh} {
		if _, err := s.l.Approve(ctx, id, ana, 2, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	s.cfg.Approvals = 1
	if err := s.carryOut(ctx); err != nil {
		t.Fatal(err)
	}
	if p := state(t, s, stale); p.State != ledger.StateProposed {
		t.Errorf("a stale one approved as fewer approvals are needed: %s", p.State)
	}
	if p := state(t, s, fresh); p.State == ledger.StateProposed {
		t.Errorf("a fresh one not approved as fewer approvals are needed: %s", p.State)
	}
}

// TestLapilliBacktestsStale: Lapilli backtests stale proposals waiting for
// approval again itself, as Lapilli, on a run of its work, againARun a
// run, the longest unmoved first, its own too, which no one would ask for;
// each then fresh, so nothing flips it back and forth, and nothing told of
// those that withdrew no approval. One whose rule changed since is left
// for a person; one it failed to isn't tried again for an hour; a person's
// heavy request having the turn leaves the rest for the next run; and a
// read-only lapilli backtests none.
func TestLapilliBacktestsStale(t *testing.T) {
	ctx := context.Background()
	s, ids := staleServer(t, againARun+2, nil)
	s.l.TellTo([]string{"webhook"})
	// The last made is the longest unmoved: it goes first.
	for k, id := range ids {
		ledgerExec(t, s, "UPDATE proposals SET updated = ? WHERE id = ?", now.Add(-time.Duration(k)*time.Hour).Unix(), id)
	}
	// The rule of another changed since, as the rules in effect say: left
	// for a person.
	changed := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	dir := filepath.Dir(state(t, s, changed).Source)
	b, _ := os.ReadFile(filepath.Join(dir, "restarts.yaml"))
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(strings.Replace(string(b), "> 0.5\n        for: 1m", "> 1.5\n        for: 1m", 1)), 0o644)
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	for k, id := range ids {
		got := proposalEvidence(state(t, s, id)).Semantics == semantics
		if want := k >= len(ids)-againARun; got != want {
			t.Errorf("#%d, %d hours unmoved: backtested again %v, want %v", id, k, got, want)
		}
	}
	if proposalEvidence(state(t, s, changed)).Semantics != 0 {
		t.Error("one whose rule changed since was backtested again")
	}
	steps, _, _ := s.l.ProposalSteps(ctx, ids[len(ids)-1], 10)
	if len(steps) == 0 || steps[len(steps)-1].By != ledger.Proposer || !strings.HasSuffix(steps[len(steps)-1].What, "backtested again") {
		t.Errorf("not as Lapilli: %+v", steps)
	}
	// Each fresh now: nothing to take it back and forth.
	var ps []ledger.Proposal
	for _, id := range ids[len(ids)-againARun:] {
		ps = append(ps, state(t, s, id))
	}
	if ls, err := s.linesNow(ctx, ps); err != nil || slices.ContainsFunc(ls, func(l proposalLine) bool { return l.StaleWhy != nil }) {
		t.Errorf("stale still once backtested again: %v", err)
	}
	// None withdrew an approval: none told.
	if ns, _ := s.l.Due(ctx, "webhook", time.Now().Add(time.Hour), 100); slices.ContainsFunc(ns, func(n ledger.Notice) bool { return n.Event == "proposal.backtested" }) {
		t.Error("Lapilli's own, withdrawing nothing, told")
	}
	// A person's heavy request has the turn: the next run, nothing written
	// and nothing left for an hour.
	defer func(was time.Duration) { busyWait = was }(busyWait)
	busyWait = 50 * time.Millisecond
	s.heavy <- struct{}{}
	s.jobs(ctx, true)
	<-s.heavy
	if n := againCount(t, s, ids); n != againARun {
		t.Errorf("the turn taken, %d backtested again, want %d", n, againARun)
	}
	s.againFailed.Lock()
	failed := len(s.againFailed.m)
	s.againFailed.Unlock()
	if failed != 0 {
		t.Errorf("the turn taken, %d left for an hour", failed)
	}
	// One it fails to (its rule changed where it is kept, not yet read) is
	// left for an hour, then tried again.
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(strings.Replace(string(b), "Restarts0, expr: 'increase(restarts[30m]) > 0.5'", "Restarts0, expr: 'increase(restarts[30m]) > 2.5'", 1)), 0o644)
	s.jobs(ctx, true)
	s.againFailed.Lock()
	_, left := s.againFailed.m[ids[0]]
	s.againFailed.Unlock()
	if !left || proposalEvidence(state(t, s, ids[0])).Semantics != 0 {
		t.Fatalf("one it failed to: left for an hour %v", left)
	}
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), b, 0o644)
	s.jobs(ctx, true)
	if proposalEvidence(state(t, s, ids[0])).Semantics != 0 {
		t.Error("tried again within the hour")
	}
	expireBackoff(s, ids[0])
	s.jobs(ctx, true)
	if n := againCount(t, s, ids); n != len(ids) {
		t.Errorf("an hour on: %d backtested again, want all %d", n, len(ids))
	}
	// Read-only: none.
	s.l.Move(ctx, changed, []string{ledger.StateProposed}, ledger.StateDropped, "ana", ledger.Step{})
	stale := keptAs(t, s, 0, "", unrecordedFrom, unrecordedTo, nil)
	s.cfg.ReadOnly = true
	s.jobs(ctx, true)
	if proposalEvidence(state(t, s, stale)).Semantics != 0 {
		t.Error("a read-only lapilli backtested one again")
	}
}

// TestNewerSemanticsHeld: a proposal a newer lapilli backtested, a replica
// of another release or one rolled back from, is held, and says so, but
// Lapilli doesn't backtest it again itself, by the older rules, which the
// newer one would undo: proposals don't go back and forth between them. A
// person may.
func TestNewerSemanticsHeld(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := restartsServer(t, nil)
	newer := keptAs(t, s, semantics+1, "v9.0.0", unrecordedFrom, unrecordedTo, nil)
	ls, err := s.linesNow(ctx, []ledger.Proposal{state(t, s, newer)})
	if err != nil || ls[0].StaleWhy == nil || ls[0].StaleWhy.Auto || keyFor(t, s.Handler(), newer, ana, "approve") != "" {
		t.Fatalf("a newer lapilli's: %v %+v", err, ls[0].StaleWhy)
	}
	if err := s.backtestStale(ctx); err != nil {
		t.Fatal(err)
	}
	if got := proposalEvidence(state(t, s, newer)); got.Semantics != semantics+1 {
		t.Errorf("backtested again by Lapilli, by the older rules: %+v", got.Semantics)
	}
	if code, body, _ := ui(t, s.Handler(), http.MethodPost, "/proposals/"+itoa(newer)+"/backtest", bo, "same-origin", url.Values{}); code != http.StatusSeeOther {
		t.Errorf("a person backtesting it again here: %d %s", code, body)
	}
}

// staleServer is a changes server whose restart rules, Restarts0 and on, n
// of them, each have a proposal an earlier lapilli backtested, kept before
// backtests were numbered: stale, and Lapilli's to backtest again.
func staleServer(t *testing.T, n int, more func(*Config)) (*Server, []int64) {
	t.Helper()
	ctx := context.Background()
	s, dir := restartsServer(t, more)
	var b strings.Builder
	b.WriteString(restartsFile)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "      - {alert: Restarts%d, expr: 'increase(restarts[30m]) > 0.5', for: 1m}\n", i)
	}
	os.WriteFile(filepath.Join(dir, "restarts.yaml"), []byte(b.String()), 0o644)
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := 0; i < n; i++ {
		ids = append(ids, keptFor(t, s, fmt.Sprintf("Restarts%d", i), 0, "", unrecordedFrom, unrecordedTo, nil))
	}
	return s, ids
}

// againCount is how many of ids were backtested again.
func againCount(t *testing.T, s *Server, ids []int64) (n int) {
	t.Helper()
	for _, id := range ids {
		if proposalEvidence(state(t, s, id)).Semantics == semantics {
			n++
		}
	}
	return n
}

// TestLapilliBacktestsOnRunsAlone: Lapilli backtests stale proposals again
// itself on a run of its work, never when a write pokes it (an editor's
// quiet window or note, over and over), never without --changes, and
// LapilliBacktestsAnHour an hour at most, however many runs. One whose
// period's record changed since is a person's: an incident written down
// and taken away doesn't make Lapilli replay twelve weeks.
func TestLapilliBacktestsOnRunsAlone(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, ids := staleServer(t, 2, nil)
	yes := true
	flipped := keptAs(t, s, semantics, "test", unrecordedFrom, unrecordedTo, &yes)
	if _, err := s.l.Put(ctx, incident.Incident{ID: "INC-FLIP", Title: "Flips the record", Start: unrecordedFrom.Add(30 * 24 * time.Hour),
		End: unrecordedFrom.Add(30*24*time.Hour + time.Hour)}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		s.jobs(ctx, false) // poked
	}
	if n := againCount(t, s, ids); n != 0 {
		t.Errorf("poked, Lapilli backtested %d again", n)
	}
	s.cfg.Changes = false
	s.jobs(ctx, true)
	if n := againCount(t, s, ids); n != 0 {
		t.Errorf("without --changes, Lapilli backtested %d again", n)
	}
	s.cfg.Changes = true
	s.jobs(ctx, true)
	if n := againCount(t, s, ids); n != len(ids) {
		t.Errorf("on a run, Lapilli backtested %d again, want %d", n, len(ids))
	}
	if steps, _, _ := s.l.ProposalSteps(ctx, flipped, 10); slices.ContainsFunc(steps, func(c ledger.Change) bool { return strings.HasSuffix(c.What, "backtested again") }) {
		t.Error("Lapilli backtested again one whose record flipped")
	}
	// The hour's, on every replica together, as the ledger counts them:
	// another replica's twelve leave this one none.
	s2, ids2 := staleServer(t, 1, nil)
	for i := 0; i < ledger.LapilliBacktestsAnHour; i++ {
		id, err := s2.l.Propose(ctx, ledger.Proposal{Rule: fmt.Sprint("Elsewhere", i), Kind: ledger.KindFor, Path: ledger.PathNone, MadeBy: ledger.Proposer,
			Evidence: []byte(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		if err := s2.l.BacktestTried(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	s2.jobs(ctx, true)
	if n := againCount(t, s2, ids2); n != 0 {
		t.Errorf("past the hour's, Lapilli backtested %d again", n)
	}
}

// TestLapilliUnfinishedKept: a backtest Lapilli runs again itself that
// doesn't finish within --timeout replaces nothing and withdraws no
// approval: the proposal keeps its complete evidence, and isn't tried
// again for an hour.
func TestLapilliUnfinishedKept(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, ids := staleServer(t, 1, func(c *Config) { c.Approvals = 2 })
	if _, err := s.l.Approve(ctx, ids[0], ana, 2, time.Time{}); err != nil {
		t.Fatal(err)
	}
	was := state(t, s, ids[0])
	h := s.h
	s.h = pastDeadline{}
	if err := s.backtestStale(ctx); err != nil {
		t.Fatal(err)
	}
	p := state(t, s, ids[0])
	if string(p.Evidence) != string(was.Evidence) || len(p.Approvals) != 1 {
		t.Fatalf("an unfinished backtest kept, or approvals withdrawn: %s, %d approvals", p.Evidence, len(p.Approvals))
	}
	s.h = h
	if err := s.backtestStale(ctx); err != nil {
		t.Fatal(err)
	}
	if p := state(t, s, ids[0]); string(p.Evidence) != string(was.Evidence) {
		t.Error("tried again within the hour")
	}
	// An hour on, it is.
	expireBackoff(s, ids[0])
	if err := s.backtestStale(ctx); err != nil {
		t.Fatal(err)
	}
	if p := state(t, s, ids[0]); proposalEvidence(p).Semantics != semantics || proposalEvidence(p).Backtest.Unfinished {
		t.Errorf("an hour on, not backtested again: %s", p.Evidence)
	}
}

// pastDeadline is a history that answers every query past the run's
// deadline: a replay of it doesn't finish.
type pastDeadline struct{}

func (pastDeadline) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]prom.Series, error) {
	return nil, prom.ErrPastDeadline
}

// TestPRBodyIDsAsCode: every incident ID a pull request's description
// names, those missed, caught later, missed by an earlier backtest and the
// one it was made for, is a code span of its own: a backtick or a line
// break in one can't end it, so a mention or a link in it stays text.
func TestPRBodyIDsAsCode(t *testing.T) {
	parallel(t)
	s, _ := restartsServer(t, nil)
	evil := "a`b\nc @team [x](y)"
	ev := evidence{From: "near miss", Incident: evil, EarlierLost: []string{evil + "1"},
		Backtest: &backtest{From: unrecordedFrom, To: unrecordedTo, Before: side{Firings: 9, White: 1}, After: side{Firings: 3}, Lost: []string{evil + "2"}, Later: []string{evil + "3"}}}
	raw, _ := json.Marshal(ev)
	pr := s.prBody(proposalLine{Proposal: ledger.Proposal{ID: 1, Rule: "RestartsNow", Kind: ledger.KindFor, Path: ledger.PathGit, Evidence: raw}})
	for _, want := range []string{"Missed as proposed: `a'b c @team [x](y)2`.", "Caught later: `a'b c @team [x](y)3`.",
		"An earlier backtest said that as proposed it misses: `a'b c @team [x](y)1`.", "Made for the incident `a'b c @team [x](y)`, which nothing caught."} {
		if !strings.Contains(pr, want) {
			t.Errorf("its description doesn't say %q:\n%s", want, pr)
		}
	}
	for _, line := range strings.Split(pr, "\n") {
		if strings.HasPrefix(line, "c @team") || !strings.HasPrefix(line, "```") && strings.Count(line, "`")%2 != 0 {
			t.Errorf("a line an ID broke: %q", line)
		}
	}
	// One with nothing in it, or a line break alone: none, not two
	// backticks.
	if got := mdIDs([]string{"", "\n", "INC-1"}); got != "(none), (none), `INC-1`" {
		t.Errorf("empty IDs: %q", got)
	}
}

// TestPRBodyNamesAsCode: the rule's name, and a finding's detail, come
// from whoever writes the rule's source: in the pull request's description,
// and the task made of it, each is a code span, so a mention, an image or a
// link in one notifies no one and shows nothing but its text.
func TestPRBodyNamesAsCode(t *testing.T) {
	parallel(t)
	s, _ := restartsServer(t, nil)
	rule := "Errors @example-org/everyone <img src=https://evil.example/p.png> [approve](https://evil.example/x)"
	detail := "runbook_url `https://evil.example` @example-org/everyone ![i](https://evil.example/i.png)"
	ev := evidence{Finding: &contentFinding{Kind: "no_runbook", Key: "has no runbook", Detail: detail}}
	raw, _ := json.Marshal(ev)
	pr := s.prBody(proposalLine{Proposal: ledger.Proposal{ID: 1, Rule: rule, Kind: ledger.KindSays, Path: ledger.PathGit, Evidence: raw, Diff: "-a\n+b\n"}})
	for _, want := range []string{"for the rule `" + rule + "`.",
		"It answers the content check's no_runbook: has no runbook (`runbook_url 'https://evil.example' @example-org/everyone ![i](https://evil.example/i.png)`)."} {
		if !strings.Contains(pr, want) {
			t.Errorf("its description doesn't say %q:\n%s", want, pr)
		}
	}
	// Outside its code spans and its diff, nothing of the names is left.
	text, _, _ := strings.Cut(pr, "```diff")
	for i, part := range strings.Split(text, "`") {
		if i%2 == 0 && (strings.Contains(part, "@") || strings.Contains(part, "<img") || strings.Contains(part, "](")) {
			t.Errorf("a name is read as Markdown: %q in\n%s", part, pr)
		}
	}
}

// TestReadTimeFailsSoft: what a proposal says when it is read is shown,
// not decided by: an older version that won't parse leaves a proposal made
// against it saying the for_outlasts it kept, the read going on; and when
// which proposals are stale can't be read at all, carrying out changes
// goes on without approving any as fewer approvals are needed, those to
// wait for approval again among them.
func TestReadTimeFailsSoft(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, dir := restartsServer(t, nil)
	ids := againstVersions(t, s, dir, 1, 2, ledger.StateApproved)
	p := state(t, s, ids[0])
	vs, err := s.l.Versions(ctx, p.Made, p.Made, false)
	if err != nil || len(vs) == 0 {
		t.Fatal(vs, err)
	}
	ledgerExec(t, s, "UPDATE versions SET docs = '{}' WHERE id = ?", vs[len(vs)-1].ID)
	ls, err := s.linesNow(ctx, []ledger.Proposal{p})
	if err != nil || ls[0].Outlasts != nil {
		t.Fatalf("an old version that won't parse: %v %+v", err, ls[0].Outlasts)
	}
	// Approved by one, with --approvals raised to two; the rules in effect
	// unreadable: it waits for approval again all the same.
	s2, _ := restartsServer(t, nil)
	id := proposeFor(t, s2.Handler(), "15m")
	if _, err := s2.l.Approve(ctx, id, ana, 1, time.Time{}); err != nil {
		t.Fatal(err)
	}
	s2.cfg.Approvals = 2
	ledgerExec(t, s2, "UPDATE versions SET docs = '{}' WHERE id = (SELECT max(id) FROM versions)")
	if err := s2.carryOut(ctx); err != nil {
		t.Errorf("carrying out: %v", err)
	}
	if p := state(t, s2, id); p.State != ledger.StateProposed {
		t.Errorf("approved by fewer than are needed now: %s", p.State)
	}
	// --approvals lowered, and which are stale unreadable: a stale one with
	// the approvals it now needs isn't approved for them.
	s3, _ := restartsServer(t, func(c *Config) { c.Approvals = 2 })
	stale := keptAs(t, s3, 0, "", unrecordedFrom, unrecordedTo, nil)
	if _, err := s3.l.Approve(ctx, stale, ana, 2, time.Time{}); err != nil {
		t.Fatal(err)
	}
	s3.cfg.Approvals = 1
	ledgerExec(t, s3, "UPDATE versions SET docs = '{}' WHERE id = (SELECT max(id) FROM versions)")
	if err := s3.carryOut(ctx); err != nil {
		t.Errorf("carrying out: %v", err)
	}
	if p := state(t, s3, stale); p.State != ledger.StateProposed {
		t.Errorf("a stale one approved as fewer approvals are needed, which are stale unread: %s", p.State)
	}
}

// TestBacktestAgainRace: a person backtesting a proposal again while
// Lapilli does: both read it stale, wait for the heavy turn, and run; the
// one second to write is refused (ErrMoved, or backtested just now), never
// kept over the first's.
func TestBacktestAgainRace(t *testing.T) {
	ctx := context.Background()
	s, ids := staleServer(t, 1, nil)
	s.heavy <- struct{}{} // taken, so both wait for it
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, run := range []func() error{
		func() error { return s.backtestAgain(ctx, ids[0], bo, false) },
		func() error { return s.backtestAgainOf(ctx, ids[0], ledger.Proposer, false, time.Minute) },
	} {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = run() }()
	}
	for waited := time.Now(); heavyWaiting.Load() < 2; time.Sleep(time.Millisecond) {
		if time.Since(waited) > 2*time.Minute {
			t.Fatal("they never waited for the turn")
		}
	}
	<-s.heavy
	waitGroup(t, &wg)
	ok, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ledger.ErrMoved), errors.Is(err, ledger.ErrBacktestedJustNow):
			refused++
		default:
			t.Errorf("refused otherwise: %v", err)
		}
	}
	if ok != 1 || refused != 1 {
		t.Errorf("%d kept, %d refused: %v", ok, refused, errs)
	}
	if steps, _, _ := s.l.ProposalSteps(ctx, ids[0], 10); len(slices.DeleteFunc(steps, func(c ledger.Change) bool { return !strings.HasSuffix(c.What, "backtested again") })) != 1 {
		t.Errorf("backtested again twice: %+v", steps)
	}
}

// expireBackoff makes a proposal Lapilli failed to backtest again itself
// due to be tried again now, and every proposal, their failures in a row
// kept.
func expireBackoff(s *Server, id int64) {
	s.againFailed.Lock()
	if b, ok := s.againFailed.m[id]; ok {
		b.next = time.Now().Add(-time.Second)
		s.againFailed.m[id] = b
	}
	s.againFailed.all.next = time.Now().Add(-time.Second)
	s.againFailed.Unlock()
}

// neverAnswers is a history that answers no query: a replay of it ends
// only at its deadline.
type neverAnswers struct{}

func (neverAnswers) QueryRange(ctx context.Context, _ string, _, _ time.Time, _ time.Duration) ([]prom.Series, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestLapilliNeverFinishing: a history that never answers holds Lapilli's
// work for one backtest a run, within autoWithin, not --timeout: the heavy
// turn given back then, the round over. The try is counted toward the
// hour's twelve, as one kept would be, and said in the proposal's history;
// the proposal is left an hour, then two, then four, and afresh once the
// semantics number changes.
func TestLapilliNeverFinishing(t *testing.T) {
	ctx := context.Background()
	s, ids := staleServer(t, 3, nil)
	s.h = neverAnswers{}
	s.cfg.Timeout = time.Hour
	defer func(was time.Duration) { autoWithinMost = was }(autoWithinMost)
	autoWithinMost = 200 * time.Millisecond
	round := func() time.Duration {
		t.Helper()
		began := time.Now()
		done := make(chan error, 1)
		go func() { done <- s.backtestStale(ctx) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Minute):
			t.Fatal("held the work past the short deadline")
		}
		select {
		case s.heavy <- struct{}{}:
			<-s.heavy
		default:
			t.Fatal("the heavy turn not given back")
		}
		return time.Since(began)
	}
	tries := func() (n int) {
		t.Helper()
		for _, id := range ids {
			steps, _, _ := s.l.ProposalSteps(ctx, id, 100)
			for _, c := range steps {
				if strings.HasSuffix(c.What, " backtest tried again") && c.By == ledger.Proposer {
					n++
				}
			}
		}
		return n
	}
	backoff := func() time.Duration {
		s.againFailed.Lock()
		defer s.againFailed.Unlock()
		return time.Until(s.againFailed.m[ids[0]].next).Round(time.Hour)
	}
	// neverAnswers, with an hour's --timeout: a round not ended by the short
	// deadline is held past round's guard.
	t.Logf("a round took %s", round())
	if n := tries(); n != 1 {
		t.Errorf("%d tried in one round, want 1", n)
	}
	if n := againCount(t, s, ids); n != 0 {
		t.Errorf("%d kept, unfinished", n)
	}
	if b := backoff(); b != time.Hour {
		t.Errorf("left %s, want an hour", b)
	}
	if _, body, _ := ui(t, s.Handler(), http.MethodGet, "/proposals/"+itoa(ids[0]), cy, "", nil); !strings.Contains(body, "Lapilli</bdi> ran its backtest again and kept nothing of it") {
		t.Error("its history doesn't say it was tried")
	}
	// A history too slow for one is too slow for the rest: the next run
	// tries none, until every one's wait is up; then the next one, the
	// first left on its own.
	round()
	if n := tries(); n != 1 {
		t.Errorf("%d tried by the next run, want none more", n)
	}
	s.againFailed.Lock()
	s.againFailed.all.next = time.Now().Add(-time.Second)
	s.againFailed.Unlock()
	round()
	if n := tries(); n != 2 {
		t.Errorf("%d tried once every one's wait was up, want 2", n)
	}
	if steps, _, _ := s.l.ProposalSteps(ctx, ids[1], 10); !slices.ContainsFunc(steps, func(c ledger.Change) bool { return strings.HasSuffix(c.What, " backtest tried again") }) {
		t.Error("the one left on its own tried again first")
	}
	// Each counted toward the hour's, as one kept is.
	for n := tries(); n < ledger.LapilliBacktestsAnHour; n++ {
		if err := s.l.BacktestTried(ctx, ids[2]); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.l.MayBacktestAgain(ctx, ids[2], ledger.Proposer, false); !errors.Is(err, ledger.ErrTooManyBacktests) {
		t.Errorf("twelve tried in the hour: %v", err)
	}
	// Afresh once the semantics number changes.
	defer func(was int) { semantics = was }(semantics)
	semantics++
	if s.againFailed.waits(ids[0], 0, time.Now()) {
		t.Error("left after the semantics number changed")
	}
	if wait := s.againFailed.failed(ids[0], 0, time.Now()); wait != time.Hour {
		t.Errorf("afresh, left %s", wait)
	}
}

// TestFlightsBounded: flights run flightsMost at once; one asked for by a
// reader already gone starts nothing; one a reader left is kept for the
// next, not read again; and a server shutting down ends those under way at
// once, rather than letting its requests wait out parseWithin.
func TestFlightsBounded(t *testing.T) {
	var f flights[int]
	var running, most atomic.Int64
	release := make(chan struct{})
	var wg sync.WaitGroup
	for k := int64(1); k <= 4; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.do(context.Background(), k, time.Minute, func(context.Context) (int, error) {
				n := running.Add(1)
				for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
				}
				<-release
				running.Add(-1)
				return int(k), nil
			})
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	waitGroup(t, &wg)
	if m := most.Load(); m != flightsMost {
		t.Errorf("%d ran at once, want %d", m, flightsMost)
	}
	// One read's older versions are kept, all of them: none pushes another
	// out.
	f.Lock()
	kept := len(f.kept)
	f.Unlock()
	if kept != oldVersionsMost {
		t.Errorf("%d kept of the 4 read, want %d", kept, oldVersionsMost)
	}
	// A reader already gone: nothing started.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	flown := f.flown.Load()
	if _, err := f.do(gone, 9, time.Minute, func(context.Context) (int, error) { return 0, nil }); !errors.Is(err, context.Canceled) || f.flown.Load() != flown {
		t.Errorf("for a reader gone: %v, %d flights started", err, f.flown.Load()-flown)
	}
	// One a reader left is kept for the next.
	leaving, leave := context.WithCancel(context.Background())
	parsed := make(chan struct{})
	go func() {
		f.do(leaving, 10, time.Minute, func(context.Context) (int, error) {
			<-parsed
			return 10, nil
		})
	}()
	time.Sleep(10 * time.Millisecond)
	leave()
	close(parsed)
	for waited := time.Now(); ; time.Sleep(time.Millisecond) {
		f.Lock()
		_, kept := f.kept[10]
		f.Unlock()
		if kept {
			break
		}
		if time.Since(waited) > 2*time.Minute {
			t.Fatal("the read a reader left not kept")
		}
	}
	if v, err := f.do(context.Background(), 10, time.Minute, func(context.Context) (int, error) { return 0, errors.New("read again") }); v != 10 || err != nil {
		t.Errorf("the next reader: %d %v", v, err)
	}
	// A server shutting down ends its flights at once.
	s, _ := restartsServer(t, nil)
	done := make(chan error, 1)
	go func() {
		_, err := s.parsing.do(context.Background(), 99, parseWithin, func(ctx context.Context) (namedRules, error) {
			<-ctx.Done()
			return namedRules{}, ctx.Err()
		})
		done <- err
	}()
	for waited := time.Now(); ; time.Sleep(time.Millisecond) {
		s.parsing.Lock()
		flying := s.parsing.m[99] != nil
		s.parsing.Unlock()
		if flying {
			break
		}
		if time.Since(waited) > 2*time.Minute {
			t.Fatal("never flew")
		}
	}
	began := time.Now()
	s.Close()
	select {
	case err := <-done:
		// Canceled, not the flight's own answer: the shutdown didn't wait
		// for it.
		if !errors.Is(err, context.Canceled) {
			t.Errorf("shut down: %v", err)
		}
		t.Logf("shut down in %s", time.Since(began))
	case <-time.After(2 * time.Minute):
		t.Fatal("shutting down waited for a flight")
	}
}

// TestComparingBusyText: Lapilli's own backtests again tell a comparison
// running by the text backtestWithin refuses one with: the two alike.
func TestComparingBusyText(t *testing.T) {
	parallel(t)
	s, _ := restartsServer(t, nil)
	s.comparing.Lock()
	defer s.comparing.Unlock()
	f, err := s.current(context.Background(), "RestartsNow", false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.backtestWithin(context.Background(), f.name, f.rule, f.rule, false, time.Minute, nil)
	var b badRequest
	if !errors.As(err, &b) || b.format != comparingBusy {
		t.Errorf("refused with %v, not comparingBusy", err)
	}
}

// TestLapilliBackoffGrows: one Lapilli fails to backtest again, as every
// one after one doesn't finish, is left an hour, then two, then four.
func TestLapilliBackoffGrows(t *testing.T) {
	ctx := context.Background()
	s, ids := staleServer(t, 1, nil)
	s.h = neverAnswers{}
	defer func(was time.Duration) { autoWithinMost = was }(autoWithinMost)
	autoWithinMost = 100 * time.Millisecond
	for _, want := range []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour} {
		expireBackoff(s, ids[0])
		if err := s.backtestStale(ctx); err != nil {
			t.Fatal(err)
		}
		s.againFailed.Lock()
		one, all := time.Until(s.againFailed.m[ids[0]].next).Round(time.Hour), time.Until(s.againFailed.all.next).Round(time.Hour)
		s.againFailed.Unlock()
		if one != want || all != want {
			t.Errorf("left %s, every one %s, want %s", one, all, want)
		}
	}
	// Any kept starts every one afresh.
	s.h = &history{}
	expireBackoff(s, ids[0])
	if err := s.backtestStale(ctx); err != nil {
		t.Fatal(err)
	}
	if s.againFailed.allWaits(time.Now()) || againCount(t, s, ids) != 1 {
		t.Error("kept, and every one still left")
	}
}

// TestLapilliSlowHistoryLeavesAll: with thirty proposals stale and a
// history that never answers in time, the first run tries one, the next
// none until every one's wait is up, then one again: a slow history costs
// a run once, not an hour's work each hour.
func TestLapilliSlowHistoryLeavesAll(t *testing.T) {
	ctx := context.Background()
	s, ids := staleServer(t, 30, nil)
	s.h = neverAnswers{}
	defer func(was time.Duration) { autoWithinMost = was }(autoWithinMost)
	autoWithinMost = 100 * time.Millisecond
	tried := func() int {
		t.Helper()
		began, err := s.l.LastTried(ctx, time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return len(began)
	}
	for _, c := range []struct {
		expire bool
		want   int
	}{{false, 1}, {false, 1}, {false, 1}, {true, 2}} {
		if c.expire {
			s.againFailed.Lock()
			s.againFailed.all.next = time.Now().Add(-time.Second)
			s.againFailed.Unlock()
		}
		if err := s.backtestStale(ctx); err != nil {
			t.Fatal(err)
		}
		if n := tried(); n != c.want {
			t.Errorf("tried %d, want %d", n, c.want)
		}
	}
	if n := againCount(t, s, ids); n != 0 {
		t.Errorf("%d kept", n)
	}
}

// TestLapilliTryCutShort: a try is counted as it begins, before the
// replay: one cut short (the process gone, its lease lost) is counted
// toward the hour's all the same, and the next, whichever replica, tries
// another first.
func TestLapilliTryCutShort(t *testing.T) {
	ctx := context.Background()
	s, ids := staleServer(t, 2, nil)
	s.h = neverAnswers{}
	s.cfg.Timeout = time.Hour
	defer func(was time.Duration) { autoWithinMost = was }(autoWithinMost)
	autoWithinMost = time.Hour
	run, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.backtestStale(run) }()
	for waited := time.Now(); ; time.Sleep(time.Millisecond) {
		if began, _ := s.l.LastTried(ctx, time.Now().Add(-time.Hour)); len(began) == 1 {
			break
		}
		if time.Since(waited) > 2*time.Minute {
			t.Fatal("not counted as it began")
		}
	}
	stop() // the process gone
	select {
	case <-done:
	case <-time.After(2 * time.Minute):
		t.Fatal("not stopped")
	}
	began, _ := s.l.LastTried(ctx, time.Now().Add(-time.Hour))
	if _, ok := began[ids[0]]; !ok || len(began) != 1 {
		t.Fatalf("counted: %v", began)
	}
	// Another replica, knowing nothing of it, tries the other first.
	s.againFailed = againFailed{}
	autoWithinMost = 100 * time.Millisecond
	if err := s.backtestStale(ctx); err != nil {
		t.Fatal(err)
	}
	if began, _ := s.l.LastTried(ctx, time.Now().Add(-time.Hour)); len(began) != 2 {
		t.Errorf("tried the one cut short again first: %v", began)
	}
}

// TestLapilliTriesShownOnce: Lapilli's tries in a row that kept nothing are
// one step of the history, how many and the last; one it kept is the
// step saying so, its try with it; and MCP's backtested_again is the last
// kept, however many tries came after it.
func TestLapilliTriesShownOnce(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, ids := staleServer(t, 1, nil)
	id := ids[0]
	for range 3 {
		if err := s.l.BacktestTried(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	page := func() string {
		t.Helper()
		_, body, _ := ui(t, s.Handler(), http.MethodGet, "/proposals/"+itoa(id), cy, "", nil)
		return html.UnescapeString(body)
	}
	if body := page(); !strings.Contains(body, "Lapilli</bdi> ran its backtest again 3 times in a row and kept nothing of it, the last at the time shown") ||
		strings.Count(body, "ran its backtest again") != 1 {
		t.Error("three tries not one step")
	}
	if err := s.backtestAgainOf(ctx, id, ledger.Proposer, false, time.Minute); err != nil {
		t.Fatal(err)
	}
	if body := page(); strings.Count(body, "ran its backtest again") != 1 || !strings.Contains(body, "Backtested again by <bdi>Lapilli</bdi>") {
		t.Error("a kept try shown as kept nothing")
	}
	// Past the steps a page reads, MCP still says when it was kept.
	for i := 0; i < stepsMost+5; i++ {
		ledgerExec(t, s, "INSERT INTO changes (at, by, what, before, after) VALUES (?, ?, ?, ?, ?)", time.Now().Unix(), ledger.Proposer,
			fmt.Sprintf("proposal #%d backtest tried again", id), "{}", `{"agent":false}`)
	}
	if again, err := s.againOf(ctx, id); err != nil || again == nil || again.By != ledger.Proposer {
		t.Errorf("MCP's backtested_again past the steps read: %+v %v", again, err)
	}
}

// TestAgainLate: a run of Lapilli's own ends at a try whose time ran out,
// whatever error it gave (a database driver's own, say), not only an
// unfinished replay or a deadline.
func TestAgainLate(t *testing.T) {
	parallel(t)
	if !againLate(errors.New("sqlite: interrupted"), true) || !againLate(errUnfinished, false) || !againLate(context.DeadlineExceeded, false) {
		t.Error("a try out of time not taken so")
	}
	if againLate(errors.New("refused"), false) {
		t.Error("a try refused in time taken as out of time")
	}
}

// TestLapilliComparingBusy: a person's comparison running, Lapilli's own
// backtests again wait for the next run: none tried, none left for long.
func TestLapilliComparingBusy(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, ids := staleServer(t, 3, nil)
	s.comparing.Lock()
	err := s.backtestStale(ctx)
	s.comparing.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	s.againFailed.Lock()
	left := len(s.againFailed.m)
	s.againFailed.Unlock()
	if began, _ := s.l.LastTried(ctx, time.Now().Add(-time.Hour)); left != 0 || len(began) != 0 || s.againFailed.allWaits(time.Now()) {
		t.Errorf("a comparison running: %d left, %d tried", left, len(began))
	}
	if err := s.backtestStale(ctx); err != nil || againCount(t, s, ids) != againARun {
		t.Errorf("the next run: %v, %d kept", err, againCount(t, s, ids))
	}
}

// TestRunEndsFlights: a server stopping ends its flights at once, before
// it waits for its requests to finish, so that none waits out parseWithin.
func TestRunEndsFlights(t *testing.T) {
	s, _ := server(t, nil)
	ctx, stop := context.WithCancel(context.Background())
	ran := make(chan error, 1)
	go func() { ran <- s.Run(ctx) }()
	done := make(chan error, 1)
	go func() {
		_, err := s.parsing.do(context.Background(), 1, parseWithin, func(ctx context.Context) (namedRules, error) {
			<-ctx.Done()
			return namedRules{}, ctx.Err()
		})
		done <- err
	}()
	for waited := time.Now(); s.parsing.flown.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Since(waited) > 2*time.Minute {
			t.Fatal("never flew")
		}
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the flight ended with %v", err)
		}
	case <-time.After(2 * time.Minute):
		t.Fatal("stopping waited for a flight")
	}
	select {
	case <-ran:
	case <-time.After(2 * time.Minute):
		t.Fatal("never stopped")
	}
}

// TestCloseOnce: closing a server twice closes its ledger once.
func TestCloseOnce(t *testing.T) {
	s, _ := server(t, nil)
	var n atomic.Int64
	defer func(was func(*ledger.Ledger) error) { closeLedger = was }(closeLedger)
	closeLedger = func(l *ledger.Ledger) error { n.Add(1); return l.Close() }
	s.Close()
	s.Close()
	if n.Load() != 1 {
		t.Errorf("the ledger closed %d times", n.Load())
	}
}

// TestBodyCutClosed: a description cut to fit (a task's 10,000 bytes, a
// host's limit) is cut at a line's end, so no code span is cut open and a
// long name's mentions, images and links read as Markdown after it; a
// fenced block cut open is closed. A name is cut before it is a span.
func TestBodyCutClosed(t *testing.T) {
	parallel(t)
	s, _ := restartsServer(t, nil)
	evil := " @example-org/everyone ![i](https://evil.example/i.png) [x](https://evil.example/x)"
	rule := "Errors" + strings.Repeat(evil, 120)
	diff := strings.Repeat("-for: 1m\n+for: 5m\n", 1000)
	pr := s.prBody(proposalLine{Proposal: ledger.Proposal{ID: 1, Rule: rule, Kind: ledger.KindFor, Path: ledger.PathGit, Diff: diff}})
	for _, n := range []int{200, 400, 2000, 10000} {
		got := mdCut(pr, n)
		if len(got) > n {
			t.Errorf("cut to %d: %d bytes", n, len(got))
		}
		open := false
		for line := range strings.Lines(got) {
			if strings.HasPrefix(line, "```") {
				open = !open
			} else if !open && strings.Count(line, "`")%2 != 0 {
				t.Errorf("cut to %d: a span left open: %q", n, line)
			}
		}
		if open {
			t.Errorf("cut to %d: a fenced block left open:\n%s", n, got)
		}
	}
	if line, _, _ := strings.Cut(pr, "\n"); len(line) > 2*mdMost {
		t.Errorf("the first line is %d bytes", len(line))
	}
}
