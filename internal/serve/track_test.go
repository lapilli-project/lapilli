package serve

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/verdict"
)

// seedOutcomes puts outcomes of these changes in the cache the outcomes
// are read from, for the hour: a ledger write after it, which moves the
// generation, drops it.
func seedOutcomes(s *Server, changes ...ruleOutcome) {
	e := effect{Changes: changes}
	for _, x := range changes {
		switch x.State {
		case "as-predicted":
			e.Measured++
			e.AsPredicted++
		case "otherwise":
			e.Measured++
		}
	}
	s.outs.Lock()
	s.outs.key, s.outs.v = fmt.Sprint(s.l.Gen(), s.now().Truncate(time.Hour).Unix()), &outcomes{Effect: e}
	s.outs.Unlock()
}

// Of "Errors" one as predicted, one that fired more; of "Other" two as
// predicted and one that fired fewer; and what isn't measured.
func someOutcomes(s *Server) {
	seedOutcomes(s,
		ruleOutcome{Rule: "Errors", State: "as-predicted"},
		ruleOutcome{Rule: "Errors", State: "otherwise", Off: "more"},
		ruleOutcome{Rule: "Other", State: "as-predicted"},
		ruleOutcome{Rule: "Other", State: "as-predicted"},
		ruleOutcome{Rule: "Other", State: "otherwise", Off: "fewer"},
		ruleOutcome{Rule: "Other", State: "measuring"},
		ruleOutcome{Rule: "Other", State: "added"})
}

// A proposal's page says how the changes measured came out, and its own
// rule's, under its backtest, with a link to the outcomes; nothing when
// none is measured, nor of the rule's when it has none.
func TestProposalTrackRecord(t *testing.T) {
	parallel(t)
	// A page is kept until the ledger changes, so each is its own server.
	page := func(seed func(*Server)) string {
		t.Helper()
		s, _ := changesServer(t, nil)
		h := s.Handler()
		id := proposeFor(t, h, "15m")
		if seed != nil {
			seed(s)
		}
		code, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
		if code != 200 {
			t.Fatalf("the page: %d", code)
		}
		return body
	}
	if body := page(nil); strings.Contains(body, "measured so far") || strings.Contains(body, "this rule&#39;s own") {
		t.Error("nothing is measured, and the page says something of it")
	}
	body := page(someOutcomes)
	i := strings.Index(body, `id="backtest"`)
	if i < 0 || !containsPlain(body[i:], "Of the changes to rules measured so far (5), 3 came out as predicted, 1 fired more than predicted and 1 fewer.") ||
		!containsPlain(body[i:], "Of this rule&#39;s own (2), 1 came out as predicted, 1 fired more than predicted and 0 fewer.") ||
		!strings.Contains(body, `href="/outcomes"`) || !strings.Contains(body, `<p class="quiet">Of the changes`) {
		t.Errorf("the track record:\n%s", body[max(0, i):])
	}
	// Measured, but none of this rule's.
	body = page(func(s *Server) { seedOutcomes(s, ruleOutcome{Rule: "Other", State: "as-predicted"}) })
	if !containsPlain(body, "Of the changes to rules measured so far (1), 1 came out as predicted, 0 fired more than predicted and 0 fewer.") ||
		strings.Contains(body, "this rule&#39;s own") {
		t.Error("only the overall line should be there")
	}
}

// compare answers with the track record, counts only, when changes are
// measured, and leaves it out when none is.
func TestCompareTrackRecord(t *testing.T) {
	parallel(t)
	s, _ := server(t, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		c.Editors = []string{"ed@example.com"}
		c.MCPCompare = "editors"
	})
	raw := ""
	if err := s.look(context.Background(), &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(context.Background(), true)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	edit := connect(t, ts.URL, "ed@example.com")
	const longer = `groups:
  - name: shop
    rules:
      - alert: Errors
        expr: errors > 5
        for: 15m
        labels: {severity: page}
`
	var cmp compareOut
	if failed, text := call(t, edit, "compare", map[string]any{"rules": longer}, &cmp); failed || len(cmp.Rules) != 1 || cmp.TrackRecord != nil {
		t.Fatalf("nothing measured: %s %+v", text, cmp)
	}
	someOutcomes(s)
	cmp = compareOut{}
	if failed, text := call(t, edit, "compare", map[string]any{"rules": longer}, &cmp); failed || len(cmp.Rules) != 1 ||
		cmp.TrackRecord == nil || *cmp.TrackRecord != (verdict.TrackRecord{Measured: 5, AsPredicted: 3, More: 1, Fewer: 1}) {
		t.Errorf("measured: %s %+v", text, cmp)
	}
}

// A pull request's comment ends in the track record, and its report has it;
// with none measured, neither: the comment is as it was.
func TestBacktestTrackRecord(t *testing.T) {
	parallel(t)
	b := btServer(t, nil, "", nil)
	md, rep := b.done(t, b.github(nil), btBody(ruleFile, changedRules, nil))
	if strings.Contains(md, "Track record") || rep["track_record"] != nil {
		t.Errorf("nothing measured, and the comment says so:\n%s\n%v", md, rep["track_record"])
	}
	// The same with something measured: seeded after the job is taken,
	// which writes to the ledger.
	code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.github(map[string]any{"jti": "2"}), btBody(ruleFile, changedRules, nil))
	if code != http.StatusAccepted {
		t.Fatalf("POST: %d %v", code, m)
	}
	ctx := replay.Tracking(prom.Counting(context.Background(), &b.s.btPort.asked), &b.s.btPort.progress)
	job, body, ok, err := b.s.l.StartBacktest(ctx, b.s.now())
	if err != nil || !ok {
		t.Fatalf("nothing to run: %t %v", ok, err)
	}
	someOutcomes(b.s)
	b.s.runBacktest(ctx, job, body)
	code, res, _ := btAsk(t, b.h, "GET", "/v1/backtests/"+m["id"].(string), m["key"].(string), nil)
	md, _ = res["markdown"].(string)
	rep, _ = res["report"].(map[string]any)
	const line = "Track record of this deployment's backtests: 5 changes measured after they were carried out, 3 fired as predicted, 1 more than predicted, 1 fewer."
	tr, _ := rep["track_record"].(map[string]any)
	if code != http.StatusOK || !strings.HasSuffix(md, "\n\n"+line+"\n") || tr["measured"] != 5.0 || tr["as_predicted"] != 3.0 ||
		tr["fired_more"] != 1.0 || tr["fired_fewer"] != 1.0 {
		t.Errorf("the comment:\n%s\n%v", md, rep["track_record"])
	}
	if strings.Contains(md+fmt.Sprint(rep["track_record"]), "Other") {
		t.Error("a rule's name is in the track record")
	}
}
