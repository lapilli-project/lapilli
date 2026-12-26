package serve

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/verdict"
)

type heldSpan struct{ from, to time.Time }

// checkHistory answers each expression in spans with a checkout series true
// over them, and nothing else: what the rules fire after a change.
type checkHistory struct {
	sync.Mutex
	spans map[string][]heldSpan
	// fail, when set, is what asking for errors > 5 gets.
	fail error
	// asked counts the requests for errors > 5.
	asked int
}

func (h *checkHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.Lock()
	defer h.Unlock()
	if strings.Contains(expr, "errors > 5") && !strings.HasPrefix(expr, "count(") {
		h.asked++
		if h.fail != nil {
			return nil, h.fail
		}
	}
	var out []prom.Series
	for e, spans := range h.spans {
		if !strings.Contains(expr, e) || strings.HasPrefix(expr, "count(") {
			continue
		}
		s := prom.Series{Labels: map[string]string{"service": "checkout"}}
		for _, x := range spans {
			for t := x.from; !t.After(x.to); t = t.Add(step) {
				if !t.Before(start) && !t.After(end) {
					s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
				}
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

func (h *checkHistory) holds(expr string, from time.Time, d time.Duration) {
	h.Lock()
	defer h.Unlock()
	h.spans[expr] = append(h.spans[expr], heldSpan{from, from.Add(d)})
}

func (h *checkHistory) failing(err error) int {
	h.Lock()
	defer h.Unlock()
	h.fail = err
	return h.asked
}

// changed is a server with one change in effect since now.
type changed struct {
	t    *testing.T
	s    *Server
	h    *checkHistory
	id   int64
	file string
}

const alsoRule = `      - alert: Also
        expr: also > 1
        for: 1m
`

// appliedChange proposes form over rules, has it approved and made, as of
// now, and only then has h answer for the history.
func appliedChange(t *testing.T, ruleText string, form url.Values) *changed {
	t.Helper()
	return appliedWith(t, ruleText, form, nil, func(c *changed) { approve(c.t, c.s.Handler(), c.id, cy) })
}

// appliedWith is appliedChange with the server set up first by setup, when
// given, and the change approved as approved does.
func appliedWith(t *testing.T, ruleText string, form url.Values, setup func(*Server), approved func(*changed)) *changed {
	t.Helper()
	ctx := context.Background()
	s, dir := changesServer(t, nil)
	c := &changed{t: t, s: s, h: &checkHistory{spans: map[string][]heldSpan{}}, file: filepath.Join(dir, "shop.yaml")}
	reads(t, s, c.file, ruleText)
	if setup != nil {
		setup(s)
	}
	h := s.Handler()
	code, body, hd := ui(t, h, http.MethodPost, "/proposals", ana, "same-origin", form)
	if code != http.StatusSeeOther {
		t.Fatalf("proposing: %d %s", code, body)
	}
	c.id = locID(hd)
	approved(c)
	s.jobs(ctx, false)
	p := state(t, s, c.id)
	if p.State != ledger.StateReady {
		t.Fatalf("ready: %s %s", p.State, p.Reason)
	}
	reads(t, s, c.file, p.Document)
	s.jobs(ctx, false)
	if p = state(t, s, c.id); p.State != ledger.StateApplied {
		t.Fatalf("applied: %s %s", p.State, p.Reason)
	}
	c.tookEffect(now)
	s.h = c.h
	return c
}

func (c *changed) tookEffect(at time.Time) {
	ledgerExec(c.t, c.s, "UPDATE proposals SET updated = ? WHERE id = ?", at.Unix(), c.id)
}

// incident writes down an incident of checkout's.
func (c *changed) incident(id string, start time.Time) {
	c.t.Helper()
	if _, err := c.s.l.Put(context.Background(), incident.Incident{ID: id, Start: start, End: start.Add(30 * time.Minute),
		Labels: incident.Labels{"service": {"checkout"}}}, "ana", c.s.cfg.Options); err != nil {
		c.t.Fatal(err)
	}
}

// edited marks an incident as changed again.
func (c *changed) edited(id string, n int) {
	ledgerExec(c.t, c.s, "UPDATE incidents SET updated = ? WHERE key = ?", now.Add(time.Duration(n)*time.Hour).Unix(), id)
}

// round moves the clock to at and has the leader do a round with a run.
func (c *changed) round(at time.Time) {
	c.t.Helper()
	c.s.now = func() time.Time { return at }
	c.s.jobs(context.Background(), true)
	c.check(at)
}

// check moves the clock to at and checks, with no run.
func (c *changed) check(at time.Time) {
	c.t.Helper()
	ctx := context.Background()
	c.s.now = func() time.Time { return at }
	o, err := c.s.options(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := c.s.checkApplied(ctx, o); err != nil {
		c.t.Fatal(err)
	}
}

func (c *changed) kept() appliedCheck {
	c.t.Helper()
	k, _, err := c.s.appliedCheckKept(context.Background(), c.id)
	if err != nil {
		c.t.Fatal(err)
	}
	return k
}

func (c *changed) outcome(id string) string {
	c.t.Helper()
	return c.kept().Incidents[id].Outcome
}

var tags = regexp.MustCompile(`<[^>]*>`)

// since is what the change's page says since it took effect, as text.
func (c *changed) since() string {
	c.t.Helper()
	code, body, _ := ui(c.t, c.s.Handler(), http.MethodGet, "/proposals/"+itoa(c.id), ana, "", nil)
	if code != 200 {
		c.t.Fatalf("the page: %d", code)
	}
	_, after, ok := strings.Cut(html.UnescapeString(body), `<section id="since">`)
	if !ok {
		return ""
	}
	said, _, _ := strings.Cut(after, "</section>")
	return strings.Join(strings.Fields(tags.ReplaceAllString(said, "")), " ")
}

func (c *changed) incidentSays(id string) string {
	c.t.Helper()
	code, body, _ := ui(c.t, c.s.Handler(), http.MethodGet, "/incidents/"+id, ana, "", nil)
	if code != 200 {
		c.t.Fatalf("the incident's page: %d", code)
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "the rule would have caught this") {
			return strings.Join(strings.Fields(tags.ReplaceAllString(line, "")), " ")
		}
	}
	return ""
}

func (c *changed) api() *checkView {
	c.t.Helper()
	code, body, _ := ui(c.t, c.s.Handler(), http.MethodGet, "/api/v1/proposals/"+itoa(c.id), ana, "", nil)
	if code != 200 {
		c.t.Fatalf("the API: %d %s", code, body)
	}
	var out struct {
		Check *checkView `json:"applied_check"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		c.t.Fatal(err)
	}
	return out.Check
}

func (c *changed) proposals() int {
	c.t.Helper()
	ps, err := c.s.l.Proposals(context.Background(), ledger.ProposalQuery{})
	if err != nil {
		c.t.Fatal(err)
	}
	return len(ps)
}

func wantSaid(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("the page doesn't say %q:\n%s", w, got)
		}
	}
}

// at is when the incidents of these tests start, after the change took
// effect, and later when they are looked at.
var (
	checkAt    = now.Add(5 * time.Hour)
	checkLater = now.Add(24 * time.Hour)
)

// A for made longer loses an incident nothing else caught: the change's
// page, the incident's and the API say so, and nothing is written.
func TestChangeMissedAnIncident(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	wantSaid(t, c.since(), "It has nothing to check until an incident is written down.", "It is checked against incidents that start before 2026-12-01.")
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	wantSaid(t, c.since(), "1 incident isn't checked yet")
	rules, _ := os.ReadFile(c.file)
	n := c.proposals()
	// A run, and the round's own check.
	c.s.now = func() time.Time { return checkLater }
	c.s.jobs(context.Background(), true)
	k := c.kept().Incidents["INC-2"]
	if k.Outcome != checkMissed || k.Delay != 2*time.Minute || k.At != checkLater.Unix() || len(k.Others) != 0 {
		t.Fatalf("checked: %+v", c.kept())
	}
	said := c.since()
	wantSaid(t, said, "The rule as it was would have caught an incident this change missed: INC-2. No other rule caught it. It can be undone below.")
	if strings.Contains(said, "nothing to check") || strings.Contains(said, "missed none") {
		t.Errorf("said beside it:\n%s", said)
	}
	// And under the page's title, with a link to it.
	top := `<a href="#since">Since it took effect, it missed an incident`
	if _, body, _ := ui(t, c.s.Handler(), http.MethodGet, "/proposals/"+itoa(c.id), ana, "", nil); strings.Count(html.UnescapeString(body), top) != 1 {
		t.Error("not said under the title")
	}
	if got := c.incidentSays("INC-2"); !strings.Contains(got, "#"+itoa(c.id)+" changed Errors: as it was, the rule would have caught this.") {
		t.Errorf("the incident's page: %q", got)
	}
	v := c.api()
	if v == nil || len(v.Incidents) != 1 || v.Incidents[0].ID != "INC-2" || v.Incidents[0].Outcome != checkMissed || v.Incidents[0].Delay != 2*time.Minute ||
		!v.Until.Equal(now.Add(28*24*time.Hour)) || v.Over {
		t.Errorf("the API: %+v", v)
	}
	if after, _ := os.ReadFile(c.file); string(after) != string(rules) || c.proposals() != n {
		t.Errorf("written: %d proposals, was %d", c.proposals(), n)
	}
	if p := state(t, c.s, c.id); p.State != ledger.StateApplied {
		t.Errorf("the change: %s", p.State)
	}
	// Checked once: nothing is asked again.
	asked := c.h.failing(nil)
	c.check(checkLater.Add(time.Hour))
	if got := c.h.failing(nil); got != asked {
		t.Errorf("replayed again: %d requests, was %d", got, asked)
	}
	// Each language has its words.
	for _, lang := range []string{"es", "ja", "ko"} {
		for _, path := range []string{"/proposals/" + itoa(c.id), "/incidents/INC-2"} {
			body := checkPageIn(t, c.s, path, lang)
			for _, en := range []string{"Since it took effect", "No other rule caught it.", "the rule would have caught this", "It is checked against"} {
				if strings.Contains(body, en) {
					t.Errorf("%s %s says %q in English", lang, path, en)
				}
			}
		}
	}
}

func checkPageIn(t *testing.T, s *Server, path, lang string) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("X-Forwarded-Email", ana)
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	body := w.Body.String()
	if !strings.Contains(body, `<html lang="`+lang+`"`) {
		t.Fatalf("%s isn't in %s", path, lang)
	}
	return body
}

// An incident the ledger has no catch of, as when its samples came after the
// run, but which the rule as it is catches when replayed too: not missed.
func TestCheckBothCatchIt(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	c.round(checkLater)
	c.h.holds("errors > 5", checkAt, 25*time.Minute)
	c.incident("INC-2", checkAt)
	c.check(checkLater)
	if got := c.outcome("INC-2"); got != checkSame {
		t.Errorf("checked: %q, want %q", got, checkSame)
	}
}

// Every text the checks can show is translated, whichever state shows it.
func TestCheckTexts(t *testing.T) {
	parallel(t)
	var src string
	for _, f := range []string{"templates/proposals.html", "templates/incidents.html"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, after, ok := strings.Cut(string(b), `<section id="since">`); ok {
			said, _, _ := strings.Cut(after, "</section>")
			src += said
		} else {
			for _, line := range strings.Split(string(b), "\n") {
				if strings.Contains(line, "MissedBy") || strings.Contains(line, "the rule would have caught") {
					src += line
				}
			}
		}
	}
	found := regexp.MustCompile(`\{\{(?:t|tbdi) "([^"]+)"`).FindAllStringSubmatch(src, -1)
	if len(found) < 20 {
		t.Fatalf("%d texts found", len(found))
	}
	for _, m := range found {
		for lang, words := range catalogs {
			if words[m[1]] == "" {
				t.Errorf("%s has no %q", lang, m[1])
			}
		}
	}
}

// What each incident comes to.
func TestCheckOutcomes(t *testing.T) {
	parallel(t)
	t.Run("covered by another rule", func(t *testing.T) {
		parallel(t)
		c := appliedChange(t, ruleFile+alsoRule, forForm("15m"))
		c.h.holds("errors > 5", checkAt, 10*time.Minute)
		c.h.holds("also > 1", checkAt, 10*time.Minute)
		c.incident("INC-2", checkAt)
		c.round(checkLater)
		if k := c.kept().Incidents["INC-2"]; k.Outcome != checkCovered || len(k.Others) != 1 || k.Others[0] != "Also" {
			t.Fatalf("checked: %+v", k)
		}
		said := c.since()
		wantSaid(t, said, "would have caught this, and this change missed it: INC-2. Other rules caught it: Also. The change needn't be undone for it.")
		if strings.Contains(said, "No other rule") || c.incidentSays("INC-2") != "" {
			t.Errorf("said missed:\n%s", said)
		}
		if v := c.api(); len(v.Incidents) != 1 || v.Incidents[0].Outcome != checkCovered || len(v.Incidents[0].Others) != 1 {
			t.Errorf("the API: %+v", v)
		}
	})
	t.Run("same on both", func(t *testing.T) {
		parallel(t)
		c := appliedChange(t, ruleFile, forForm("15m"))
		c.incident("INC-2", checkAt)
		c.round(checkLater)
		if got := c.outcome("INC-2"); got != checkSame {
			t.Fatalf("checked: %q", got)
		}
		wantSaid(t, c.since(), "1 incident checked: this change missed none")
		c.incident("INC-3", checkAt.Add(2*time.Hour))
		c.check(checkLater)
		wantSaid(t, c.since(), "2 incidents checked: this change missed none")
	})
	t.Run("caught by the rule", func(t *testing.T) {
		parallel(t)
		c := appliedChange(t, ruleFile, forForm("15m"))
		c.h.holds("errors > 5", checkAt, 20*time.Minute)
		c.incident("INC-2", checkAt)
		c.s.now = func() time.Time { return checkLater }
		c.s.cfg.Changes = false
		c.s.jobs(context.Background(), true) // the run, with no check
		c.s.cfg.Changes = true
		asked := c.h.failing(nil)
		c.check(checkLater)
		if got := c.outcome("INC-2"); got != checkCaught {
			t.Fatalf("checked: %q", got)
		}
		if got := c.h.failing(nil); got != asked {
			t.Errorf("replayed though it was caught: %d requests, was %d", got, asked)
		}
		wantSaid(t, c.since(), "1 incident checked: this change missed none")
	})
	t.Run("before the change, or after four weeks", func(t *testing.T) {
		parallel(t)
		c := appliedChange(t, ruleFile, forForm("15m"))
		late := now.Add(28*24*time.Hour + time.Hour)
		c.h.holds("errors > 5", now.Add(-5*time.Hour), 10*time.Minute)
		c.h.holds("errors > 5", late, 10*time.Minute)
		c.incident("BEFORE", now.Add(-5*time.Hour))
		c.incident("AFTER", late)
		c.round(late.Add(24 * time.Hour))
		if k := c.kept(); len(k.Incidents) != 0 {
			t.Fatalf("checked: %+v", k)
		}
		wantSaid(t, c.since(), "It has nothing to check")
		c.check(now.Add(35 * 24 * time.Hour))
		wantSaid(t, c.since(), "No incident started in the weeks it was checked for.")
	})
	t.Run("an undecided impact window", func(t *testing.T) {
		parallel(t)
		c := appliedChange(t, ruleFile, forForm("15m"))
		c.h.holds("impact", checkAt, 10*time.Minute)
		c.round(checkLater)
		ins, err := c.s.l.Incidents(context.Background(), now, checkLater, false)
		if err != nil || len(ins) != 1 || !ins[0].Candidate {
			t.Fatalf("the window: %+v %v", ins, err)
		}
		if k := c.kept(); len(k.Incidents) != 0 {
			t.Fatalf("checked: %+v", k)
		}
		wantSaid(t, c.since(), "It has nothing to check")
	})
}

// One written down late is checked, up to a week past the four.
func TestCheckWrittenLate(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.round(now.Add(34 * 24 * time.Hour))
	c.incident("LATE", checkAt)
	c.check(now.Add(35*24*time.Hour - time.Second))
	if got := c.outcome("LATE"); got != checkMissed {
		t.Fatalf("written late: %q", got)
	}
	c.h.holds("errors > 5", checkAt.Add(2*time.Hour), 10*time.Minute)
	c.incident("TOO-LATE", checkAt.Add(2*time.Hour))
	c.check(now.Add(35 * 24 * time.Hour))
	if got := c.outcome("TOO-LATE"); got != "" {
		t.Errorf("checked past the weeks: %q", got)
	}
	if v := c.api(); !v.Over {
		t.Errorf("not said over: %+v", v)
	}
}

// Not before the runs, and --settle, are past the incident's end and the
// pad after it, which a long for takes further.
func TestCheckWaitsForTheRuns(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("3h"))
	c.h.holds("errors > 5", checkAt, 2*time.Hour+30*time.Minute)
	c.incident("INC-2", checkAt)
	end := checkAt.Add(30 * time.Minute)
	for _, d := range []time.Duration{90 * time.Minute, 3 * time.Hour} {
		c.round(end.Add(d))
		if got := c.outcome("INC-2"); got != "" {
			t.Fatalf("%s after its end: %q", d, got)
		}
	}
	// The pad the rules take is kept, so that they aren't read again until
	// it is past.
	if got := c.kept().Pad; got <= 3*time.Hour {
		t.Fatalf("the pad kept: %s", got)
	}
	// The clock alone, the runs not there yet.
	c.check(end.Add(8 * time.Hour))
	if got := c.outcome("INC-2"); got != "" {
		t.Fatalf("before the runs got there: %q", got)
	}
	c.round(end.Add(5 * time.Hour))
	if got := c.outcome("INC-2"); got != checkMissed {
		t.Errorf("once they are past it: %q", got)
	}
}

// A replay that fails decides nothing, and is tried again, waiting longer
// each time.
func TestCheckFailedThenTriedAgain(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	c.s.cfg.Changes = false
	c.round(checkLater)
	c.s.cfg.Changes = true
	c.h.failing(&prom.APIError{Status: 422, Msg: "query timed out\x1b[31m " + strings.Repeat("x", 500)})
	c.check(checkLater)
	k := c.kept().Incidents["INC-2"]
	if k.Outcome != checkFailed || k.Tries != 1 || !strings.Contains(k.Reason, "query timed out") || strings.Contains(k.Reason, "\x1b") || len(k.Reason) > checkReasonMost+3 {
		t.Fatalf("failed: %+v", k)
	}
	wantSaid(t, c.since(), "This incident couldn't be checked: INC-2.", "It is tried again later.")
	if c.incidentSays("INC-2") != "" {
		t.Error("the incident's page says it of a check that failed")
	}
	at := checkLater
	for i, wait := range []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour} {
		c.check(at.Add(wait - time.Second))
		if got := c.kept().Incidents["INC-2"].Tries; got != i+1 {
			t.Fatalf("tried before %s was up: %d tries", wait, got)
		}
		at = at.Add(wait)
		c.check(at)
		if got := c.kept().Incidents["INC-2"].Tries; got != i+2 {
			t.Fatalf("not tried once %s was up: %d tries", wait, got)
		}
	}
	c.h.failing(nil)
	c.check(at.Add(8 * time.Hour))
	if k := c.kept().Incidents["INC-2"]; k.Outcome != checkMissed || k.Tries != 0 || k.Reason != "" {
		t.Fatalf("then: %+v", k)
	}
	for tries, want := range map[int]time.Duration{1: time.Hour, 5: 16 * time.Hour, 6: 24 * time.Hour, 80: 24 * time.Hour} {
		if got := checkWait(tries); got != want {
			t.Errorf("after %d tries: %s, want %s", tries, got, want)
		}
	}
}

// A rule changed since is no longer checked; one not yet read as changed
// says nothing.
func TestCheckRuleChangedSince(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	doc, _ := os.ReadFile(c.file)
	// The version in effect is from before the change took effect, as it was.
	c.s.now = func() time.Time { return now.Add(-time.Hour) }
	reads(t, c.s, c.file, ruleFile)
	c.check(checkLater)
	if k := c.kept(); k.Changed || len(k.Incidents) != 0 {
		t.Fatalf("not read yet: %+v", k)
	}
	c.s.now = func() time.Time { return now.Add(time.Minute) }
	reads(t, c.s, c.file, strings.Replace(string(doc), "15m", "20m", 1))
	c.round(checkLater)
	if k := c.kept(); !k.Changed || len(k.Incidents) != 0 {
		t.Fatalf("changed since: %+v", k)
	}
	said := c.since()
	wantSaid(t, said, "The rule changed since, so this change is no longer checked against incidents.")
	if strings.Contains(said, "nothing to check") || strings.Contains(said, "start before") {
		t.Errorf("said as if checked:\n%s", said)
	}
	if v := c.api(); !v.Changed {
		t.Errorf("the API: %+v", v)
	}
}

// An incident edited is checked again; one deleted, or edited and not yet
// checked again, isn't said of.
func TestCheckIncidentEditedOrDeleted(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	c.round(checkLater)
	c.edited("INC-2", 1)
	if said := c.since(); strings.Contains(said, "would have caught an incident") || c.incidentSays("INC-2") != "" || len(c.api().Incidents) != 0 {
		t.Errorf("edited, not yet checked:\n%s", said)
	}
	asked := c.h.failing(nil)
	c.check(checkLater)
	if got := c.h.failing(nil); got == asked || c.outcome("INC-2") != checkMissed {
		t.Errorf("not checked again: %d requests, %q", got, c.outcome("INC-2"))
	}
	wantSaid(t, c.since(), "would have caught an incident this change missed")
	if err := c.s.l.Delete(context.Background(), "INC-2", "ana", c.s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if said := c.since(); strings.Contains(said, "INC-2") || len(c.api().Incidents) != 0 {
		t.Errorf("deleted:\n%s", said)
	}
	c.check(checkLater)
	if k := c.kept(); len(k.Incidents) != 0 {
		t.Errorf("kept of one deleted: %+v", k)
	}
}

// Three incidents are replayed in a round at most, and none while another
// comparison runs.
func TestCheckARound(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	for i := range 5 {
		c.incident("INC-"+itoa(int64(i+2)), checkAt.Add(time.Duration(i)*time.Hour))
	}
	c.s.cfg.Changes = false
	c.round(checkLater)
	c.s.cfg.Changes = true
	c.s.comparing.Lock()
	c.check(checkLater)
	c.s.comparing.Unlock()
	if k := c.kept(); len(k.Incidents) != 0 {
		t.Fatalf("while another comparison runs: %+v", k)
	}
	for _, want := range []int{3, 5} {
		c.check(checkLater)
		if got := len(c.kept().Incidents); got != want {
			t.Fatalf("checked %d, want %d", got, want)
		}
	}
	wantSaid(t, c.since(), "5 incidents checked")
}

// A change's record holds so many incidents at most.
func TestCheckRecordBounded(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	for i := range checkIncidentsMost + 2 {
		at := checkAt.Add(time.Duration(i) * time.Hour)
		c.h.holds("errors > 5", at, 20*time.Minute)
		c.incident("I-"+itoa(int64(i)), at)
	}
	c.round(now.Add(10 * 24 * time.Hour))
	if got := len(c.kept().Incidents); got != checkIncidentsMost {
		t.Errorf("%d kept", got)
	}
}

// What can't be checked says why, and nothing is replayed.
func TestCheckCant(t *testing.T) {
	parallel(t)
	for _, x := range []struct{ name, cant, said string }{
		{"the rule as it was isn't kept", checkNoRule, "the rule as it was isn't kept."},
		{"searched", checkSearched, "its rule is replayed by searching."},
	} {
		t.Run(x.name, func(t *testing.T) {
			parallel(t)
			c := appliedChange(t, ruleFile, forForm("15m"))
			if x.cant == checkNoRule {
				ledgerExec(t, c.s, "UPDATE proposals SET before_hash = 'none' WHERE id = ?", c.id)
			} else {
				var ev map[string]any
				json.Unmarshal(state(t, c.s, c.id).Evidence, &ev)
				ev["backtest"].(map[string]any)["searched"] = map[string]any{}
				b, _ := json.Marshal(ev)
				ledgerExec(t, c.s, "UPDATE proposals SET evidence = ? WHERE id = ?", string(b), c.id)
			}
			c.h.holds("errors > 5", checkAt, 10*time.Minute)
			c.incident("INC-2", checkAt)
			c.round(checkLater)
			if k := c.kept(); k.Cant != x.cant || len(k.Incidents) != 0 {
				t.Fatalf("kept: %+v", k)
			}
			wantSaid(t, c.since(), x.said)
			if v := c.api(); v.Cant != x.cant {
				t.Errorf("the API: %+v", v)
			}
		})
	}
}

// A rule turned off catches nothing as it is.
func TestCheckRuleTurnedOff(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	g := &grafanaStandIn{t: t, rules: grafanaRules(), provenance: map[string]string{}}
	s := grafanaServer(t, g)
	h := s.Handler()
	id := proposeRule(t, h, "Errors", "disable", nil)
	approve(t, h, id, ana)
	s.jobs(ctx, false)
	if p := state(t, s, id); p.State != ledger.StateApplied {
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
	if k := c.kept(); k.Incidents["INC-2"].Outcome != checkMissed {
		t.Fatalf("checked: %+v", k)
	}
	wantSaid(t, c.since(), "would have caught an incident this change missed: INC-2.")
}

// Without --changes nothing is checked or said.
func TestCheckWithoutChanges(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("15m"))
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	c.round(checkLater)
	c.s.cfg.Changes = false
	if said := c.since(); said != "" || c.api() != nil || c.incidentSays("INC-2") != "" {
		t.Errorf("said without --changes: %q", said)
	}
	c.incident("INC-3", checkAt.Add(2*time.Hour))
	c.check(checkLater)
	if got := c.outcome("INC-3"); got != "" {
		t.Errorf("checked without --changes: %q", got)
	}
}

// A catch through the service graph alone counts where it is said to.
func TestCheckCountedCatch(t *testing.T) {
	parallel(t)
	in := ledger.Incident{CaughtBy: []verdict.Catch{{Rule: "Errors", Dependency: []string{"checkout", "cart"}}, {Rule: "Also"}}}
	var o verdict.Options
	if own, others := caughtOf(in, "Errors", o); own || len(others) != 1 {
		t.Errorf("not counted: %v %v", own, others)
	}
	o.Depends = &verdict.Dependencies{CountCatches: true}
	if own, _ := caughtOf(in, "Errors", o); !own {
		t.Error("counted")
	}
}

// unreadable leaves a version of the rules with a document the ledger
// doesn't have.
const unreadableDocs = `'[{"source":"gone","hash":"gone"}]'`

// The rule as it was is read only once an incident is past the pad the
// rules take, not in every round until then.
func TestCheckReadsTheRulesOnce(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, forForm("3h"))
	c.incident("INC-2", checkAt)
	end := checkAt.Add(30 * time.Minute)
	c.s.cfg.Changes = false
	c.round(end.Add(2 * time.Hour))
	c.s.cfg.Changes = true
	c.check(end.Add(2 * time.Hour))
	ledgerExec(t, c.s, "UPDATE versions SET docs = "+unreadableDocs+" WHERE id <> (SELECT id FROM versions ORDER BY since DESC, id DESC LIMIT 1)")
	c.check(end.Add(2*time.Hour + time.Minute))
	// Past it, they are read.
	c.s.cfg.Changes = false
	c.round(end.Add(5 * time.Hour))
	c.s.cfg.Changes = true
	o, err := c.s.options(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.s.checkApplied(context.Background(), o); err == nil {
		t.Error("not read once past the pad")
	}
}

// One change whose rules can't be read doesn't keep the others from being
// checked.
func TestCheckGoesOnPastOneThatFails(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	c := appliedChange(t, ruleFile+alsoRule, forForm("15m"))
	h := c.s.Handler()
	id := proposeRule(t, h, "Also", "for", url.Values{"for": {"10m"}})
	s := c.s
	s.h = &history{}
	s.now = func() time.Time { return now }
	approve(t, h, id, cy)
	s.jobs(ctx, false)
	p := state(t, s, id)
	if p.State != ledger.StateReady {
		t.Fatalf("ready: %s %s", p.State, p.Reason)
	}
	reads(t, s, c.file, p.Document)
	s.jobs(ctx, false)
	if p = state(t, s, id); p.State != ledger.StateApplied {
		t.Fatalf("applied: %s %s", p.State, p.Reason)
	}
	s.h = c.h
	// The newest version before the first took effect can't be read; the
	// second took effect after ones that can.
	c.tookEffect(now.Add(-time.Hour))
	ledgerExec(t, s, "UPDATE proposals SET updated = ? WHERE id = ?", now.Add(time.Minute).Unix(), id)
	c.incident("INC-2", checkAt)
	s.cfg.Changes = false
	c.round(checkLater)
	s.cfg.Changes = true
	ledgerExec(t, s, "INSERT INTO versions (since, digest, docs, names) VALUES (?, 'gone', "+unreadableDocs+", '[]')", now.Add(-2*time.Hour).Unix())
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = s.checkApplied(ctx, o)
	if err == nil || !strings.Contains(err.Error(), "proposal "+itoa(c.id)) {
		t.Fatalf("the first's error: %v", err)
	}
	k, _, err := s.appliedCheckKept(ctx, id)
	if err != nil || k.Incidents["INC-2"].Outcome == "" {
		t.Errorf("the second not checked: %+v %v", k, err)
	}
	if k := c.kept(); len(k.Incidents) != 0 {
		t.Errorf("the first: %+v", k)
	}
}

// Who else caught it is what the ledger says now, counted as a catch is: one
// through the service graph alone covers nothing without
// --depends-count-catches, in the check or on the page.
func TestCheckCoveredAsTheLedgerSays(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile+alsoRule, forForm("15m"))
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.h.holds("also > 1", checkAt.Add(5*time.Hour), 10*time.Minute) // it has fired, and so has an id
	c.incident("INC-2", checkAt)
	c.s.cfg.Changes = false
	c.round(checkLater)
	c.s.cfg.Changes = true
	caught := func(dependency string) {
		ledgerExec(t, c.s, "DELETE FROM catches WHERE incident_id = (SELECT id FROM incidents WHERE key = 'INC-2')")
		ledgerExec(t, c.s, "INSERT INTO catches (incident_id, rule_id, delay, linked, loose, dependency) SELECT i.id, r.id, 60, 0, '', ? FROM incidents i, rules r WHERE i.key = 'INC-2' AND r.name = 'Also'", dependency)
		// As judging again does, which moves the pages on.
		if err := c.s.l.SetMeta(context.Background(), "test.judged", dependency); err != nil {
			t.Fatal(err)
		}
		if in, err := c.s.l.IncidentByID(context.Background(), "INC-2"); err != nil || len(in.CaughtBy) != 1 || in.CaughtBy[0].Rule != "Also" {
			t.Fatalf("the catch: %+v %v", in.CaughtBy, err)
		}
	}
	caught(`["cart","checkout"]`)
	c.check(checkLater)
	if k := c.kept().Incidents["INC-2"]; k.Outcome != checkMissed || len(k.Others) != 0 {
		t.Fatalf("caught through the graph alone: %+v", k)
	}
	wantSaid(t, c.since(), "No other rule caught it.")
	if c.incidentSays("INC-2") == "" {
		t.Error("the incident's page doesn't say it")
	}
	asked := c.h.failing(nil)
	caught("")
	wantSaid(t, c.since(), "Other rules caught it: Also.")
	if said := c.since(); strings.Contains(said, "No other rule") || c.incidentSays("INC-2") != "" {
		t.Errorf("still said missed:\n%s", said)
	}
	if v := c.api(); len(v.Incidents) != 1 || v.Incidents[0].Outcome != checkCovered {
		t.Errorf("the API: %+v", v)
	}
	if c.h.failing(nil) != asked {
		t.Error("replayed again")
	}
}

// A threshold moved is checked as a for is; a deletion, a change of words
// and a change undone aren't.
func TestCheckWhichChanges(t *testing.T) {
	parallel(t)
	c := appliedChange(t, ruleFile, url.Values{"rule": {"Errors"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}})
	c.h.holds("errors > 5", checkAt, 10*time.Minute)
	c.incident("INC-2", checkAt)
	c.round(checkLater)
	if got := c.outcome("INC-2"); got != checkMissed {
		t.Fatalf("a threshold: %q", got)
	}
	_, page, _ := ui(t, c.s.Handler(), http.MethodGet, "/proposals/"+itoa(c.id), "dee@example.com", "", nil)
	if !strings.Contains(page, "No other rule caught it.") || strings.Contains(page, "It can be undone below.") {
		t.Error("to one who can't undo it, it isn't said without the undo")
	}
	for i, set := range []string{"kind = 'delete'", "kind = 'says'", "kind = 'add'", "state = 'undone'"} {
		ledgerExec(t, c.s, "UPDATE proposals SET kind = 'threshold', state = 'applied' WHERE id = ?", c.id)
		ledgerExec(t, c.s, "UPDATE proposals SET "+set+" WHERE id = ?", c.id)
		c.edited("INC-2", i+1)
		was := c.kept().Incidents["INC-2"]
		c.check(checkLater)
		if got := c.kept().Incidents["INC-2"]; got.Updated != was.Updated {
			t.Errorf("%s: checked %+v", set, got)
		}
		if c.api() != nil || c.since() != "" || c.incidentSays("INC-2") != "" {
			t.Errorf("%s: said", set)
		}
	}
}
