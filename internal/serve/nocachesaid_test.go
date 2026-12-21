package serve

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// What the history's client found of nocache and alignment is said once,
// whichever counter got it: the leader's (s.asked) or a person's or an
// agent's (s.othersAsked), the client's flag being set by the first ask.
func TestNocacheAndAlignmentAreSaidFromEitherCounter(t *testing.T) {
	s, _ := server(t, nil)
	var logged bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logged, nil))
	ctx := context.Background()
	s.readListings(ctx)
	if logged.Len() != 0 {
		t.Fatalf("said before anything was found: %q", logged.String())
	}
	s.othersAsked.NoCacheRefused.Add(1)
	s.othersAsked.Aligned.Add(1)
	s.readListings(ctx)
	if logged.Len() == 0 {
		t.Fatal("a count in s.othersAsked isn't said")
	}
	s.asked.NoCacheRefused.Add(1)
	s.asked.Aligned.Add(1)
	s.readListings(ctx)
	got := logged.String()
	// The refusal is nothing to act on, a managed Prometheus makes it at
	// every start: INFO. What is off the grid is to be acted on: WARN.
	for _, l := range strings.Split(strings.TrimSpace(got), "\n") {
		switch {
		case strings.Contains(l, "refused the nocache argument") && !strings.Contains(l, "level=INFO"):
			t.Errorf("the refused nocache isn't at INFO: %q", l)
		case strings.Contains(l, "rounds a range's start to the step") && !strings.Contains(l, "level=WARN"):
			t.Errorf("the points off the grid aren't at WARN: %q", l)
		}
	}
	if n := strings.Count(got, "refused the nocache argument"); n != 1 {
		t.Errorf("nocache said %d times: %q", n, got)
	}
	if n := strings.Count(got, "rounds a range's start to the step"); n != 1 {
		t.Errorf("alignment said %d times: %q", n, got)
	}
}
