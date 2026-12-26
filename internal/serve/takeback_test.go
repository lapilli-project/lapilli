package serve

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/signin"
)

// The undo approved in advance (docs/design/rollback.md, step 3): the
// guards are what would write a rule no one asked for, each with a test.

// tick approves a proposal with the box that has it taken back ticked.
func tickBox(t *testing.T, h http.Handler, id int64, who string) (int, string) {
	t.Helper()
	key := keyFor(t, h, id, who, "approve")
	if key == "" {
		t.Fatalf("no approval form for %s", who)
	}
	code, body, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/approve", who, "same-origin",
		url.Values{"key": {key}, "read": {"1"}, "take_back": {"1"}})
	return code, body
}

// appliedTicked is appliedChange with the box ticked by cy.
func appliedTicked(t *testing.T, ruleText string, form url.Values) *changed {
	t.Helper()
	return appliedWith(t, ruleText, form, nil, func(c *changed) {
		if code, body := tickBox(c.t, c.s.Handler(), c.id, cy); code != http.StatusSeeOther {
			c.t.Fatalf("ticked: %d %s", code, zzMsg(body))
		}
	})
}

// missed has checkout's INC-2 be one only the rule as it was would catch,
// checked and not yet acted on.
func (c *changed) missed() {
	c.t.Helper()
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	c.s.cfg.Changes = false
	c.round(checkLater) // the run, with no check
	c.s.cfg.Changes = true
	c.check(checkLater)
	if got := c.outcome("INC-2"); got != checkMissed {
		c.t.Fatalf("checked: %q", got)
	}
}

// takeBack has the changes due taken back, with no run and no check.
func (c *changed) takeBack() {
	c.t.Helper()
	o, err := c.s.options(context.Background())
	if err != nil {
		c.t.Fatal(err)
	}
	if err := c.s.takeBackMissed(context.Background(), o); err != nil {
		c.t.Fatal(err)
	}
}

// undos are the undos Lapilli made.
func (c *changed) undos() []ledger.Proposal {
	c.t.Helper()
	ps, err := c.s.l.Proposals(context.Background(), ledger.ProposalQuery{})
	if err != nil {
		c.t.Fatal(err)
	}
	return slices.DeleteFunc(ps, func(p ledger.Proposal) bool { return p.Kind != ledger.KindUndo || p.MadeBy != ledger.Proposer })
}

func (c *changed) none(why string) {
	c.t.Helper()
	c.takeBack()
	if u := c.undos(); len(u) != 0 {
		c.t.Errorf("%s: made %+v", why, u)
	}
}

func (c *changed) one() ledger.Proposal {
	c.t.Helper()
	u := c.undos()
	if len(u) != 1 {
		c.t.Fatalf("%d undos made", len(u))
	}
	return u[0]
}

// pageText is a page as who reads it, as text.
func pageText(t *testing.T, s *Server, path, who string) string {
	t.Helper()
	code, body, _ := ui(t, s.Handler(), http.MethodGet, path, who, "", nil)
	if code != 200 {
		t.Fatalf("%s: %d", path, code)
	}
	body = regexp.MustCompile(`(?s)<(script|style)\b.*?</(script|style)>`).ReplaceAllString(body, "")
	return strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(body, ""))), " ")
}

func proposalText(t *testing.T, s *Server, id int64, who string) string {
	t.Helper()
	return pageText(t, s, "/proposals/"+itoa(id), who)
}

const tickText = "Take it back if, within four weeks, it misses an incident the rule as it was would have caught."

// A ticked change that misses an incident gets one undo, made by Lapilli,
// approved by who ticked it when they did, carried out as any: by pull
// request, ready for the recipe, then opened, merged and read back.
func TestTakeBackByPullRequest(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	c := appliedTicked(t, ruleFile, forForm("15m"))
	c.s.l.TellTo([]string{"webhook"})
	ticked, ok, err := c.s.l.TakeBackOf(ctx, c.id)
	if err != nil || !ok || ticked.By != cy {
		t.Fatalf("ticked: %+v %v %v", ticked, ok, err)
	}
	wantSaid(t, proposalText(t, c.s, c.id, ana), cy+" chose, on ", "to have it taken back if, within four weeks", "Chose to have it taken back if it misses", "Don't take it back")
	n := c.proposals()
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	c.round(checkLater)
	u := c.one()
	if c.proposals() != n+1 || u.State != ledger.StateReady || u.Follows != c.id || u.MadeBy != ledger.Proposer ||
		len(u.Approvals) != 1 || u.Approvals[0].By != cy || !u.Approvals[0].At.Equal(state(t, c.s, c.id).Approvals[0].At) || u.Document != ruleFile {
		t.Fatalf("the undo: %+v", u)
	}
	ev := proposalEvidence(u)
	if ev.TakenBack == nil || ev.TakenBack.Incident != "INC-2" || ev.TakenBack.By != cy || !ev.TakenBack.At.Equal(ticked.At) {
		t.Fatalf("its evidence: %+v", ev.TakenBack)
	}
	// Once: another round makes nothing more.
	c.round(checkLater.Add(time.Hour))
	c.one()

	uid := "/proposals/" + itoa(u.ID)
	said := proposalText(t, c.s, u.ID, ana)
	wantSaid(t, said, "Lapilli made it, as #"+itoa(c.id)+" missed INC-2, which the rule as it was would have caught. It was approved in advance by "+cy+".",
		"Given in advance, as the change it undoes was approved.", "Approved in advance by "+cy, "1 of 1 approval", "made by Lapilli")
	if strings.Contains(said, "An undo is approved by the approver who asks for it.") {
		t.Error("the undo's page says whoever asked approved it")
	}
	if a, m := strings.Index(said, "Approved in advance by"), strings.Index(said, "Made by Lapilli"); a < 0 || m < 0 || a > m {
		t.Error("the approval given in advance isn't before the making")
	}
	change := proposalText(t, c.s, c.id, ana)
	wantSaid(t, change, "Lapilli made #"+itoa(u.ID)+" to take it back, as it missed INC-2.", "Lapilli asked to undo it, as #"+itoa(u.ID))
	if strings.Contains(change, "Don't take it back") {
		t.Error("offered to withdraw it once made")
	}

	// The API.
	var got struct {
		TakeBack *takeBackJSON `json:"take_back"`
		Evidence evidence      `json:"evidence"`
	}
	_, body, _ := ui(t, c.s.Handler(), http.MethodGet, "/api/v1/proposals/"+itoa(c.id), ana, "", nil)
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.TakeBack == nil || got.TakeBack.By != cy || got.TakeBack.Undo != u.ID ||
		got.TakeBack.UndoState != ledger.StateReady {
		t.Errorf("the change in the API: %+v %v", got.TakeBack, err)
	}
	got.TakeBack = nil
	_, body, _ = ui(t, c.s.Handler(), http.MethodGet, "/api/v1"+uid, ana, "", nil)
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.TakeBack != nil || got.Evidence.TakenBack == nil || got.Evidence.TakenBack.Incident != "INC-2" {
		t.Errorf("the undo in the API: %s %v", body, err)
	}

	// The pull request's description, and the notice.
	port := c.s.IncidentsHandler()
	var desc string
	for _, x := range handed(t, port) {
		if x.ID == u.ID {
			desc = x.Body
		}
	}
	wantSaid(t, desc, "Lapilli takes the change back: proposal "+itoa(c.id)+" missed the incident `INC-2`, which the rule as it was would have caught.",
		"Approved in advance, with that change, by `"+cy+"` on "+ticked.At.UTC().Format("2006-01-02 15:04")+" UTC.")
	ns, err := c.s.l.Due(ctx, "webhook", time.Now().Add(time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, x := range ns {
		var note notice
		json.Unmarshal(x.Body, &note)
		lines = append(lines, c.s.line(note))
	}
	want := "lapilli: takes back #" + itoa(c.id) + " on Errors, which missed INC-2 where the rule as it was would have caught it: #" + itoa(u.ID) + " puts the rule back"
	if !slices.Contains(lines, want) {
		t.Errorf("told: %q, want %q", lines, want)
	}

	// Each language has its words.
	for _, lang := range []string{"es", "ja", "ko"} {
		for _, path := range []string{"/proposals/" + itoa(c.id), uid} {
			b := checkPageIn(t, c.s, path, lang)
			for _, en := range []string{"chose, on", "to take it back", "Lapilli made it", "Approved in advance", "Given in advance", "Chose to have it"} {
				if strings.Contains(b, en) {
					t.Errorf("%s %s says %q in English", lang, path, en)
				}
			}
		}
	}

	// Carried out as any: opened, merged, read back.
	for _, st := range []string{"opened", "merged"} {
		in := map[string]string{"state": st}
		if st == "opened" {
			in["link"] = "https://git.example.com/shop/pull/2"
		}
		if code, body := recipe(t, port, http.MethodPatch, "/api/v1/changes/"+itoa(u.ID), changesToken, in); code != 200 {
			t.Fatalf("%s: %d %s", st, code, body)
		}
	}
	reads(t, c.s, c.file, u.Document)
	c.s.jobs(ctx, false)
	if u, p := state(t, c.s, u.ID), state(t, c.s, c.id); u.State != ledger.StateApplied || p.State != ledger.StateUndone {
		t.Errorf("the undo %s %s, the change %s", u.State, u.Reason, p.State)
	}
	wantSaid(t, proposalText(t, c.s, c.id, ana), cy+" chose, on ", "Lapilli made #"+itoa(u.ID)+" to take it back")
}

// Through Grafana's API: a rule turned off that misses is turned back on.
func TestTakeBackInGrafana(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	g := &grafanaStandIn{t: t, rules: grafanaRules(), provenance: map[string]string{}}
	s := grafanaServer(t, g)
	h := s.Handler()
	id := proposeRule(t, h, "Errors", "disable", nil)
	wantSaid(t, proposalText(t, s, id, ana), tickText)
	if code, body := tickBox(t, h, id, ana); code != http.StatusSeeOther {
		t.Fatalf("ticked: %d %s", code, zzMsg(body))
	}
	s.jobs(ctx, false)
	if p := state(t, s, id); p.State != ledger.StateApplied || g.rules["abc"]["isPaused"] != true {
		t.Fatalf("applied: %s %s", p.State, p.Reason)
	}
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	c := &changed{t: t, s: s, h: &checkHistory{spans: map[string][]heldSpan{}}, id: id}
	c.tookEffect(now)
	s.h = c.h
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	c.round(checkLater)
	u := c.one()
	if u.State != ledger.StateApplied || g.rules["abc"]["isPaused"] == true {
		t.Fatalf("the undo: %s %s, paused %v", u.State, u.Reason, g.rules["abc"]["isPaused"])
	}
	if p := state(t, s, id); p.State != ledger.StateUndone {
		t.Errorf("the change: %s", p.State)
	}
}

// What makes nothing: whatever is in doubt.
func TestTakeBackNothing(t *testing.T) {
	parallel(t)
	t.Run("not ticked", func(t *testing.T) {
		parallel(t)
		c := appliedChange(t, ruleFile, forForm("15m"))
		c.missed()
		c.none("not ticked")
		if said := proposalText(t, c.s, c.id, ana); strings.Contains(said, "taken back") {
			t.Errorf("said of the box:\n%s", said)
		}
	})
	t.Run("covered", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile+alsoRule, forForm("15m"))
		c.h.holds("also > 1", checkAt, 10*time.Minute)
		c.h.holds("errors > 5", checkAt, 10*time.Minute)
		c.incident("INC-2", checkAt)
		c.round(checkLater)
		if got := c.outcome("INC-2"); got != checkCovered {
			t.Fatalf("checked: %q", got)
		}
		c.none("covered")
		// The catch gone, as the ledger says now.
		ledgerExec(t, c.s, "DELETE FROM catches WHERE incident_id = (SELECT id FROM incidents WHERE key = 'INC-2')")
		c.takeBack()
		c.one()
	})
	t.Run("caught since, as the ledger says", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile+alsoRule, forForm("15m"))
		c.h.holds("also > 1", checkAt.Add(5*time.Hour), 10*time.Minute) // it has fired, and so has an id
		c.missed()
		ledgerExec(t, c.s, "INSERT INTO catches (incident_id, rule_id, delay, linked, loose, dependency) SELECT i.id, r.id, 60, 0, '', '' FROM incidents i, rules r WHERE i.key = 'INC-2' AND r.name = 'Also'")
		c.none("caught by another since its check")
	})
	for _, x := range []struct{ name, set string }{
		{"a candidate", "origin = 'impact'"},
		{"not counting", "counts = 0"},
		{"edited since its check", "updated = updated + 3600"},
	} {
		t.Run(x.name, func(t *testing.T) {
			parallel(t)
			c := appliedTicked(t, ruleFile, forForm("15m"))
			c.missed()
			ledgerExec(t, c.s, "UPDATE incidents SET "+x.set+" WHERE key = 'INC-2'")
			c.none(x.name)
		})
	}
	t.Run("a check that failed", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.h.holds("errors > 5", checkAt, 10*time.Minute)
		c.incident("INC-2", checkAt)
		c.s.cfg.Changes = false
		c.round(checkLater)
		c.s.cfg.Changes = true
		c.h.failing(&prom.APIError{Status: 422, Msg: "query timed out"})
		c.round(checkLater)
		if got := c.outcome("INC-2"); got != checkFailed {
			t.Fatalf("checked: %q", got)
		}
		c.none("failed")
	})
	t.Run("the rule changed since, not yet checked so", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		doc, _ := os.ReadFile(c.file)
		c.s.now = func() time.Time { return checkLater }
		reads(t, c.s, c.file, strings.Replace(string(doc), "15m", "20m", 1))
		c.none("changed")
		c.check(checkLater)
		c.none("changed, and checked so")
		wantSaid(t, proposalText(t, c.s, c.id, ana), "The rule changed since, so it won't be taken back.")
	})
	t.Run("the weeks over", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		c.s.now = func() time.Time { return now.Add(35 * 24 * time.Hour) }
		c.none("over")
		said := proposalText(t, c.s, c.id, ana)
		wantSaid(t, said, "The four weeks are over, so it won't be taken back.")
		if strings.Contains(said, "Don't take it back") {
			t.Error("offered to withdraw it")
		}
	})
	t.Run("the file as it was not kept", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		ledgerExec(t, c.s, "UPDATE proposals SET backup = '' WHERE id = ?", c.id)
		c.none("no backup")
		wantSaid(t, proposalText(t, c.s, c.id, ana), "It won't be taken back: the file as it was isn't kept.")
	})
	t.Run("made by hand before it was approved", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		c.s.cfg.Approvals = 2
		ledgerExec(t, c.s, "UPDATE proposals SET applied = NULL WHERE id = ?", c.id)
		c.none("one approval of two, never carried out")
		wantSaid(t, proposalText(t, c.s, c.id, ana), "before it had the approvals it needs, so it won't be taken back.")
	})
	t.Run("without --changes", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		c.s.cfg.Changes = false
		c.none("no --changes")
	})
}

// The pause, a freeze and another proposal of the rule hold it; refused or
// dropped, it isn't made again.
func TestTakeBackHeld(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	t.Run("paused", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		pause := func(on string) {
			if code, _, _ := ui(t, c.s.Handler(), http.MethodPost, "/settings/changes", ana, "same-origin", url.Values{"paused": {on}}); code != http.StatusSeeOther {
				t.Fatalf("pausing: %d", code)
			}
		}
		pause("1")
		c.round(checkLater)
		if u := c.one(); u.State != ledger.StateApproved {
			t.Fatalf("paused: %s %s", u.State, u.Reason)
		}
		// Dropped, it isn't made again.
		u := c.one()
		if _, err := c.s.l.Move(ctx, u.ID, []string{ledger.StateApproved}, ledger.StateDropped, ana, ledger.Step{Reason: "dropped"}); err != nil {
			t.Fatal(err)
		}
		pause("0")
		c.round(checkLater.Add(time.Hour))
		if u := c.one(); u.State != ledger.StateDropped {
			t.Errorf("after it was dropped: %s", u.State)
		}
		wantSaid(t, proposalText(t, c.s, c.id, ana), "Lapilli made #"+itoa(u.ID)+" to take it back")
	})
	t.Run("frozen", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		c.s.wall = func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) }
		declare(t, c.s, "freezes:\n  - {title: Month end, start: 2026-11-27T00:00, end: 2026-11-30T00:00}\n")
		c.round(checkLater)
		if u := c.one(); u.State != ledger.StateApproved || !frozeNote(u.Reason) {
			t.Fatalf("frozen: %s %q", u.State, u.Reason)
		}
		c.s.wall = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
		c.round(checkLater.Add(time.Hour))
		if u := c.one(); u.State != ledger.StateReady {
			t.Errorf("thawed: %s %q", u.State, u.Reason)
		}
	})
	t.Run("another proposal unfinished", func(t *testing.T) {
		parallel(t)
		c := appliedTicked(t, ruleFile, forForm("15m"))
		c.missed()
		other := proposeRule(t, c.s.Handler(), "Errors", "for", url.Values{"for": {"20m"}})
		c.none("another unfinished")
		wantSaid(t, proposalText(t, c.s, c.id, ana), "is taken back once #"+itoa(other)+", another proposal for this rule, is finished with.", "Don't take it back")
		if _, err := c.s.l.Move(ctx, other, []string{ledger.StateProposed}, ledger.StateDropped, ana, ledger.Step{Reason: "dropped"}); err != nil {
			t.Fatal(err)
		}
		c.takeBack()
		c.one()
	})
}

// Its rule another team's since: the undo keeps the teams the change was
// approved for, and is refused; it isn't made again.
func TestTakeBackTeamMoved(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	note := func(s *Server, team string) {
		t.Helper()
		o, err := s.owners(ctx)
		if err != nil {
			t.Fatal(err)
		}
		x, ok := o.team(team)
		if !ok {
			t.Fatalf("no team %s", team)
		}
		if err := s.l.PutNote(ledger.AsAdmin(ctx), ledger.Note{Rule: "Errors", TeamID: x.ID}, ana); err != nil {
			t.Fatal(err)
		}
	}
	c := appliedWith(t, ruleFile, forForm("15m"), func(s *Server) {
		declare(t, s, teamsConfig)
		note(s, "payments")
	}, func(c *changed) { tickBox(c.t, c.s.Handler(), c.id, cy) })
	if w := proposalEvidence(state(t, c.s, c.id)).ownedBy; len(w.Owners) != 1 || w.Owners[0].Name != "payments" {
		t.Fatalf("the change's: %+v", w)
	}
	// Another team's approver doesn't withdraw it.
	form := url.Values{"key": {c.s.formKey(state(t, c.s, c.id), rob, "keep")}}
	if code, _, _ := ui(t, c.s.Handler(), http.MethodPost, "/proposals/"+itoa(c.id)+"/keep", rob, "same-origin", form); code != http.StatusForbidden {
		t.Errorf("checkout's approver withdrew payments's: %d", code)
	}
	c.missed()
	note(c.s, "checkout")
	c.round(checkLater)
	u := c.one()
	if u.State != ledger.StateRefused || u.Reason != teamMovedText("payments", "checkout") {
		t.Fatalf("its rule moved: %s %q", u.State, u.Reason)
	}
	c.round(checkLater.Add(time.Hour))
	c.one()
}

// With --approvals 2 the first approver's choice is shown to the second,
// who approves it with the change, and can't add it.
func TestTakeBackTwoApprovals(t *testing.T) {
	parallel(t)
	const dee = "dee@example.com" // the second approver: ana proposed it
	two := func(s *Server) { s.cfg.Approvals, s.cfg.Approvers = 2, []string{ana, cy, dee} }
	const chose, didNot = "The first approver chose to have it taken back", "It isn't taken back by itself: the first approver didn't choose that."
	// refused is the box sent though the page doesn't offer it.
	refused := func(c *changed, who string) {
		t.Helper()
		n := len(state(t, c.s, c.id).Approvals)
		code, body := tickBox(t, c.s.Handler(), c.id, who)
		if code != http.StatusBadRequest || !strings.Contains(body, "approve it without that box") {
			t.Errorf("the second ticking: %d %s", code, zzMsg(body))
		}
		if got := len(state(t, c.s, c.id).Approvals); got != n {
			t.Errorf("approved all the same: %d", got)
		}
	}
	t.Run("ticked", func(t *testing.T) {
		parallel(t)
		c := appliedWith(t, ruleFile, forForm("15m"), two, func(c *changed) {
			h := c.s.Handler()
			wantSaid(c.t, proposalText(c.t, c.s, c.id, cy), tickText)
			tickBox(c.t, h, c.id, cy)
			said := proposalText(c.t, c.s, c.id, dee)
			wantSaid(c.t, said, chose, "Approving approves that too.")
			if strings.Contains(said, tickText) || strings.Contains(said, didNot) {
				c.t.Errorf("to the second:\n%s", said)
			}
			refused(c, dee)
			approve(c.t, h, c.id, dee)
		})
		c.missed()
		c.round(checkLater)
		u := c.one()
		if len(u.Approvals) != 2 || u.State != ledger.StateReady {
			t.Fatalf("the undo: %+v", u)
		}
		wantSaid(t, proposalText(t, c.s, u.ID, ana), "2 of 2 approvals", "It was approved in advance by "+cy+", "+dee+".")
	})
	t.Run("not ticked", func(t *testing.T) {
		parallel(t)
		c := appliedWith(t, ruleFile, forForm("15m"), two, func(c *changed) {
			approve(c.t, c.s.Handler(), c.id, cy)
			said := proposalText(c.t, c.s, c.id, dee)
			wantSaid(c.t, said, didNot)
			if strings.Contains(said, tickText) || strings.Contains(said, chose) {
				c.t.Errorf("to the second:\n%s", said)
			}
			refused(c, dee)
			approve(c.t, c.s.Handler(), c.id, dee)
		})
		c.missed()
		c.none("not ticked")
	})
}

// An approver withdraws the box; no one else, and not once it was acted on.
func TestTakeBackWithdrawn(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	c := appliedTicked(t, ruleFile, forForm("15m"))
	c.missed()
	h := c.s.Handler()
	form := regexp.MustCompile(`action="/proposals/\d+/keep"><input type="hidden" name="key" value="([0-9a-f]+)"`)
	_, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(c.id), ana, "", nil)
	m := form.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no form to withdraw it")
	}
	path := "/proposals/" + itoa(c.id) + "/keep"
	if _, b, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(c.id), bo, "", nil); form.MatchString(b) {
		t.Error("offered to an editor")
	}
	for _, x := range []struct{ who, site, key string }{
		{bo, "same-origin", c.s.formKey(state(t, c.s, c.id), bo, "keep")},
		{ana, "cross-site", m[1]},
		{ana, "same-origin", c.s.formKey(state(t, c.s, c.id), ana, "undo")},
	} {
		if code, _, _ := ui(t, h, http.MethodPost, path, x.who, x.site, url.Values{"key": {x.key}}); code != http.StatusForbidden {
			t.Errorf("%+v: %d", x, code)
		}
	}
	if _, ok, _ := c.s.l.TakeBackOf(ctx, c.id); !ok {
		t.Fatal("withdrawn by one who may not")
	}
	// A freeze doesn't hold it.
	c.s.wall = func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) }
	declare(t, c.s, "freezes:\n  - {title: Month end, start: 2026-11-27T00:00, end: 2026-11-30T00:00}\n")
	if code, b, _ := ui(t, h, http.MethodPost, path, ana, "same-origin", url.Values{"key": {m[1]}}); code != http.StatusSeeOther {
		t.Fatalf("withdrawing: %d %s", code, zzMsg(b))
	}
	c.none("withdrawn")
	said := proposalText(t, c.s, c.id, ana)
	wantSaid(t, said, ana+" chose that it isn't taken back")
	if strings.Contains(said, "chose, on ") || strings.Contains(said, "Don't take it back") {
		t.Errorf("still said ticked:\n%s", said)
	}
	for _, lang := range []string{"es", "ja", "ko"} {
		if strings.Contains(checkPageIn(t, c.s, "/proposals/"+itoa(c.id), lang), "chose that") {
			t.Errorf("%s: in English", lang)
		}
	}
	if code, _, _ := ui(t, h, http.MethodPost, path, ana, "same-origin", url.Values{"key": {m[1]}}); code != http.StatusConflict {
		t.Errorf("withdrawn twice: %d", code)
	}
}

// The box is offered only where it can act, and refused elsewhere; a
// bearer token ticks nothing.
func TestTakeBackForm(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := changesServer(t, nil)
	h := s.Handler()
	id := proposeFor(t, h, "15m")
	const none = "No incident was written down in the last twelve weeks. Without incidents, it is never taken back."
	said := proposalText(t, s, id, cy)
	wantSaid(t, said, tickText)
	if strings.Contains(said, none) {
		t.Error("said with an incident in the twelve weeks")
	}
	was := s.now
	s.now = func() time.Time { return now.Add(13 * 7 * 24 * time.Hour) }
	wantSaid(t, proposalText(t, s, id, cy), tickText, none)
	s.now = was
	_, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), cy, "", nil)
	if !strings.Contains(body, `<input type="checkbox" name="take_back" value="1">`) {
		t.Error("the box is ticked, or required, before anyone ticks it")
	}
	for _, lang := range []string{"es", "ja", "ko"} {
		r := httptest.NewRequest(http.MethodGet, "/proposals/"+itoa(id), nil)
		r.Header.Set("X-Forwarded-Email", cy)
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		for _, en := range []string{"Take it back if", "Without incidents"} {
			if strings.Contains(w.Body.String(), en) {
				t.Errorf("%s says %q in English", lang, en)
			}
		}
	}

	// A bearer token's request.
	form := url.Values{"key": {s.formKey(state(t, s, id), cy, "approve")}, "read": {"1"}, "take_back": {"1"}}
	r := httptest.NewRequest(http.MethodPost, "/proposals/"+itoa(id)+"/approve", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.SetPathValue("id", itoa(id))
	w := httptest.NewRecorder()
	s.person(s.postApprove)(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, who{Identity: signin.Identity{User: cy}, by: byBearer})))
	if _, ok, _ := s.l.TakeBackOf(ctx, id); w.Code != http.StatusForbidden || ok || len(state(t, s, id).Approvals) != 0 {
		t.Errorf("a bearer token: %d, ticked %v", w.Code, ok)
	}

	// Where the page doesn't offer it: searched, off only, a change of
	// words, and without --changes' replay.
	refused := func(id int64, why string) {
		t.Helper()
		if said := proposalText(t, s, id, cy); strings.Contains(said, tickText) {
			t.Errorf("%s: offered", why)
		}
		if code, body := tickBox(t, h, id, cy); code != http.StatusBadRequest || !strings.Contains(body, "approve it without that box") {
			t.Errorf("%s: %d %s", why, code, zzMsg(body))
		}
		if _, ok, _ := s.l.TakeBackOf(ctx, id); ok || len(state(t, s, id).Approvals) != 0 {
			t.Errorf("%s: approved", why)
		}
	}
	for _, x := range []struct {
		why string
		set func(map[string]any)
	}{
		{"searched", func(ev map[string]any) { ev["backtest"].(map[string]any)["searched"] = map[string]any{} }},
		{"off only", func(ev map[string]any) { ev["off_only"] = true }},
	} {
		was := state(t, s, id).Evidence
		var ev map[string]any
		json.Unmarshal(was, &ev)
		x.set(ev)
		b, _ := json.Marshal(ev)
		ledgerExec(t, s, "UPDATE proposals SET evidence = ? WHERE id = ?", string(b), id)
		// As a write would, which moves the pages on.
		if err := s.l.SetMeta(ctx, "test.moved", x.why); err != nil {
			t.Fatal(err)
		}
		refused(id, x.why)
		ledgerExec(t, s, "UPDATE proposals SET evidence = ? WHERE id = ?", string(was), id)
	}
	if _, err := s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateDropped, ana, ledger.Step{Reason: "dropped"}); err != nil {
		t.Fatal(err)
	}
	refused(proposeRule(t, h, "Errors", "says", url.Values{"annotation": {"summary"}, "text": {"checkout errors"}}), "a change of words")
}
