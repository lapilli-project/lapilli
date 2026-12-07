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
	if n := strings.Count(got, "refused the nocache argument"); n != 1 {
		t.Errorf("nocache said %d times: %q", n, got)
	}
	if n := strings.Count(got, "rounds a range's start to the step"); n != 1 {
		t.Errorf("alignment said %d times: %q", n, got)
	}
}
