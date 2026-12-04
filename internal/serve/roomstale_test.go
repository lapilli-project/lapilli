package serve

import (
	"context"
	"html"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// An incident rewritten while its week's rooms wait out a backoff doesn't
// keep the room it had: not while they wait, and not when the whole week is
// caught up after.
func TestRoomNotKeptForAnIncidentRewrittenDuringBackoff(t *testing.T) {
	ctx := context.Background()
	s, _ := keptRoomServer(t, nil)
	kept, _ := s.roomsKept(ctx)
	if len(kept["INC-1"]) != 1 || kept["INC-1"][0].Rule != "Errors" {
		t.Fatalf("setup: %+v", kept)
	}
	// A round before was cut short: the week is marked, its backoff not past.
	w := ledger.Week(s.l.Day(thisWeek))
	if err := s.setRoomsTodo(ctx, w, &roomsTodo{At: s.now().Unix(), Tries: 1}); err != nil {
		t.Fatal(err)
	}
	// INC-1 is rewritten: another service's, which Errors doesn't catch (a
	// second on, so that it reads as changed).
	time.Sleep(1100 * time.Millisecond)
	if err := os.WriteFile(s.cfg.Incidents, []byte("incidents:\n  - {id: INC-1, title: Checkout down, start: 2026-11-02T06:01:00Z, end: 2026-11-02T06:40:00Z, labels: {service: search}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, false) // near misses worked out again; rooms wait (backoff)
	kept, _ = s.roomsKept(ctx)
	if len(kept["INC-1"]) != 0 {
		t.Errorf("waiting out the backoff, the room of the old incident is kept: %+v", kept["INC-1"])
	}
	// The backoff passes: the whole week is caught up.
	s.setRoomsTodoNow(t, thisWeek)
	s.jobs(ctx, false)
	s.jobs(ctx, false)
	in, err := s.l.IncidentByID(ctx, "INC-1")
	if err != nil {
		t.Fatal(err)
	}
	caughtByErrors := slices.ContainsFunc(in.CaughtBy, func(c verdict.Catch) bool { return c.Rule == "Errors" })
	kept, _ = s.roomsKept(ctx)
	if !caughtByErrors && len(kept["INC-1"]) > 0 {
		t.Errorf("INC-1 isn't caught by Errors, yet its room by Errors is kept: %+v", kept["INC-1"])
	}
	rule := html.UnescapeString(htmlTags.ReplaceAllString(getIn(t, s.Handler(), "/rules/Errors", "en"), ""))
	if !caughtByErrors && strings.Contains(rule, "Caught with little room: 1 of the 1 incident it caught") {
		t.Errorf("the rule's page says Errors caught INC-1 with little room")
	}
}

// The control: the same rewrite with no backoff pending is worked out again,
// and the room it no longer has is dropped.
func TestRoomNotKeptForARewrittenIncident(t *testing.T) {
	ctx := context.Background()
	s, _ := keptRoomServer(t, nil)
	time.Sleep(1100 * time.Millisecond)
	if err := os.WriteFile(s.cfg.Incidents, []byte("incidents:\n  - {id: INC-1, title: Checkout down, start: 2026-11-02T06:01:00Z, end: 2026-11-02T06:40:00Z, labels: {service: search}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, false)
	in, _ := s.l.IncidentByID(ctx, "INC-1")
	kept, _ := s.roomsKept(ctx)
	_ = in
	if len(kept["INC-1"]) != 0 {
		t.Errorf("control kept a stale room too")
	}
}
