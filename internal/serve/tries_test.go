package serve

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A reader whose backtests have held the heavy turn for heldAnHour in the
// last hour waits, however few tries they have used; an agent's time is
// counted apart from the person's it acts for, and it passes with the hour.
func TestReplayHeldTimeIsBounded(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	now := time.Now()
	s.tries.clock = func() time.Time { return now }
	ctx := context.Background()
	done, err := s.mayReplay(ctx, "ed@example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(heldAnHour - time.Second)
	done()
	// Not yet.
	done, err = s.mayReplay(ctx, "ed@example.com", true)
	if err != nil {
		t.Fatalf("held less than the most: %v", err)
	}
	now = now.Add(time.Second)
	done()
	if _, err = s.mayReplay(ctx, "ed@example.com", true); err == nil || !strings.Contains(err.Error(), "held backtests") {
		t.Errorf("held for the most: %v", err)
	}
	// The person's own, and another's, are not.
	for _, c := range []struct {
		who   string
		agent bool
	}{{"ed@example.com", false}, {"other@example.com", true}} {
		d, err := s.mayReplay(ctx, c.who, c.agent)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		d()
	}
	// The hour passes.
	now = now.Add(time.Hour)
	d, err := s.mayReplay(ctx, "ed@example.com", true)
	if err != nil {
		t.Fatalf("an hour later: %v", err)
	}
	d()
}

// Held time is counted over what replays ended in the last hour: one long
// replay, or many short ones.
func TestReplayHeldTimeAddsUp(t *testing.T) {
	var tr tries
	end := time.Now()
	for i := 0; i < 14; i++ {
		tr.hold("a", true, end.Add(-time.Minute), end)
		end = end.Add(time.Minute)
	}
	if tr.heldOut("a", true, end) {
		t.Errorf("14 minutes held is out")
	}
	tr.hold("a", true, end.Add(-time.Minute), end)
	if !tr.heldOut("a", true, end) {
		t.Errorf("15 minutes held is not out")
	}
}

// A try taken for a replay that finds the heavy turn busy is given back.
func TestReplayBusyGivesTheTryBack(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	now := time.Now()
	s.tries.clock = func() time.Time { return now }
	// The turn is taken, and the wait for it ends at once.
	s.heavy <- struct{}{}
	defer func() { <-s.heavy }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.mayReplay(ctx, "ed@example.com", true); err == nil {
		t.Fatal("a busy turn was given")
	}
	if n := len(s.tries.inHour(triesKey("ed@example.com", true), now)); n != 0 {
		t.Errorf("%d tries kept of a replay that didn't run", n)
	}
}

// An agent's compare, test_expectation and propose_expectation are tries
// of its own: past them each is refused with the tries error, and the
// tries of the person it acts for are untouched.
func TestMCPCompareTries(t *testing.T) {
	parallel(t)
	s, _, _ := draftServer(t, "expectations: []\n", nil)
	s.tries.limit = 2
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	edit := connect(t, ts.URL, "ed@example.com")
	var cmp compareOut
	var exp testExpectOut
	args := map[string]any{"days": 7, "rules": heldRules("5m")}
	for i := range 2 {
		if failed, text := call(t, edit, "compare", args, &cmp); failed {
			t.Fatalf("compare %d refused within the limit: %s", i, text)
		}
	}
	if failed, text := call(t, edit, "compare", args, &cmp); !failed || !strings.Contains(text, "as many backtests in the last hour") {
		t.Errorf("compare past the limit: %v %s", failed, text)
	}
	if failed, text := call(t, edit, "test_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld}, &exp); !failed || !strings.Contains(text, "as many backtests in the last hour") {
		t.Errorf("test_expectation past the limit: %v %s", failed, text)
	}
	if failed, text := call(t, edit, "propose_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld}, new(proposeExpectOut)); !failed || !strings.Contains(text, "as many backtests in the last hour") {
		t.Errorf("propose_expectation past the limit: %v %s", failed, text)
	}
	now := time.Now()
	if !s.tries.may("ed@example.com", false, now) {
		t.Errorf("the person's tries were used by their agent's")
	}
	if s.tries.may("ed@example.com", true, now) {
		t.Errorf("the agent's tries are not used up")
	}
}

// heldRules is a rule file of one rule, its wait given.
func heldRules(wait string) string {
	return "groups:\n  - name: shop\n    rules:\n      - alert: Errors\n        expr: errors > 5\n        for: " + wait + "\n        labels: {severity: page}\n"
}

// An agent's replay refused for what it is given costs no try, and one that
// finds another comparison running gives its try back.
func TestMCPReplayRefusedCostsNoTry(t *testing.T) {
	parallel(t)
	s, _, _ := draftServer(t, "expectations: []\n", nil)
	s.tries.limit = 3
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	edit := connect(t, ts.URL, "ed@example.com")
	used := func() int { return len(s.tries.inHour(triesKey("ed@example.com", true), time.Now())) }
	var cmp compareOut
	for _, in := range []map[string]any{
		{"days": 7, "rules": "groups: [not: a rule file"},
		{"days": 7},
		{"days": 99, "rules": heldRules("5m")},
	} {
		if failed, text := call(t, edit, "compare", in, &cmp); !failed {
			t.Fatalf("%v not refused: %s", in, text)
		}
	}
	if n := used(); n != 0 {
		t.Errorf("%d tries spent on requests refused as given", n)
	}
	tests := map[string]string{"x.yaml": "t"}
	if failed, text := call(t, edit, "test_expectation", map[string]any{"rule": "Errors", "tests": tests}, new(testExpectOut)); !failed {
		t.Fatalf("test files without expectations not refused: %s", text)
	}
	if failed, text := call(t, edit, "propose_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld, "tests": map[string]string{"x.yaml": strings.Repeat("x", maxAgentExpect+1)}}, new(proposeExpectOut)); !failed {
		t.Fatalf("a test file too long not refused: %s", text)
	}
	if n := used(); n != 0 {
		t.Errorf("%d tries spent on test_expectation or propose_expectation refused as given", n)
	}
	// Another comparison running.
	s.comparing.Lock()
	failed, text := call(t, edit, "compare", map[string]any{"days": 7, "rules": heldRules("5m")}, &cmp)
	if !failed || !strings.Contains(text, "another comparison is running") {
		t.Errorf("compare while one runs: %v %s", failed, text)
	}
	failed, text = call(t, edit, "test_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld}, new(testExpectOut))
	if !failed || !strings.Contains(text, "another comparison is running") {
		t.Errorf("test_expectation while one runs: %v %s", failed, text)
	}
	failed, text = call(t, edit, "propose_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld}, new(proposeExpectOut))
	if !failed || !strings.Contains(text, "another comparison is running") {
		t.Errorf("propose_expectation while one runs: %v %s", failed, text)
	}
	s.comparing.Unlock()
	if n := used(); n != 0 {
		t.Errorf("%d tries spent on replays that didn't run", n)
	}
	// Run, it is a try.
	if failed, text := call(t, edit, "test_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld}, new(testExpectOut)); failed {
		t.Fatalf("test_expectation: %s", text)
	}
	if n := used(); n != 1 {
		t.Errorf("%d tries spent on one replay", n)
	}
}
