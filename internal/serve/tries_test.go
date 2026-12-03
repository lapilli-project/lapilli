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
	s, _ := incidentServer(t, nil)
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

// An agent's compare refused for what it is given costs no try, and one
// that finds another comparison running gives its try back.
func TestMCPCompareRefusedCostsNoTry(t *testing.T) {
	parallel(t)
	s, _ := incidentServer(t, nil)
	s.tries.limit = 3
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	edit := connect(t, ts.URL, incEditor)
	used := func() int { return len(s.tries.inHour(triesKey(incEditor, true), time.Now())) }
	var cmp compareOut
	for _, in := range []map[string]any{
		{"days": 7, "rules": "groups: [not: a rule file"},
		{"days": 7},
		{"days": 99, "rules": incRules("up > 0", "5m")},
	} {
		if failed, text := call(t, edit, "compare", in, &cmp); !failed {
			t.Fatalf("%v not refused: %s", in, text)
		}
	}
	if n := used(); n != 0 {
		t.Errorf("%d tries spent on requests refused as given", n)
	}
	if failed, text := call(t, edit, "test_expectation", map[string]any{"rule": "Errors", "tests": map[string]string{"x.yaml": "t"}}, new(testExpectOut)); !failed {
		t.Fatalf("test files without expectations not refused: %s", text)
	}
	if n := used(); n != 0 {
		t.Errorf("%d tries spent on test_expectation refused as given", n)
	}
	// Another comparison running.
	s.comparing.Lock()
	failed, text := call(t, edit, "compare", map[string]any{"days": 7, "rules": incRules("up > 0", "5m")}, &cmp)
	if !failed || !strings.Contains(text, "another comparison is running") {
		t.Errorf("compare while one runs: %v %s", failed, text)
	}
	failed, text = call(t, edit, "test_expectation", map[string]any{"rule": "Errors", "expectations": errorsHeld}, new(testExpectOut))
	if !failed || !strings.Contains(text, "another comparison is running") {
		t.Errorf("test_expectation while one runs: %v %s", failed, text)
	}
	s.comparing.Unlock()
	if n := used(); n != 0 {
		t.Errorf("%d tries spent on replays that didn't run", n)
	}
}
