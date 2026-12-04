package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

// asking counts the questions asked of the history.
type asking struct {
	replay.History
	n atomic.Int64
}

func (h *asking) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.n.Add(1)
	return h.History.QueryRange(ctx, expr, start, end, step)
}

// A proposal's backtest looks at the room of the incidents its rule still
// catches as proposed, keeps the rows with it, and its page shows "Still
// caught, with little room now" under it, in every language. A "for" of 30m
// still catches INC-1, with little room: a step longer would miss it. It
// reads the translation recorder, so it doesn't run in parallel.
func TestProposalBacktestRooms(t *testing.T) {
	s, _ := changesServer(t, nil)
	h := s.Handler()
	id := proposeFor(t, h, "30m")
	ev := proposalEvidence(state(t, s, id))
	if ev.Backtest == nil || ev.Backtest.Rooms == nil {
		t.Fatalf("no rooms kept: %+v", ev.Backtest)
	}
	r := ev.Backtest.Rooms
	if len(r.Rows) != 1 || r.Tally.Looked != 1 || r.Tally.LittleNow != 1 || r.Tally.LittleBefore != 0 || r.Tally.Cut {
		t.Fatalf("rooms: %+v", r)
	}
	if row := r.Rows[0]; row.Incident != "INC-1" || row.Rule != "Errors" || row.Now != "for 30m → 40m at most" {
		t.Errorf("row: %+v", row)
	}
	// Kept as the other results are, in the evidence.
	if kept := string(state(t, s, id).Evidence); !strings.Contains(kept, `"rooms":{"rows":[{"incident":"INC-1"`) {
		t.Errorf("not in the evidence: %s", kept)
	}
	_, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), bo, "", nil)
	i := strings.Index(body, `id="backtest-rooms"`)
	if i < 0 {
		t.Fatalf("no rooms on the page:\n%s", body)
	}
	sec := body[i : i+strings.Index(body[i:], "</section>")]
	for _, want := range []string{"Still caught, with little room now", "INC-1", "for 30m → 40m at most", "As proposed", "Also caught by",
		"Looked at for room: 1 incidents the rule still catches; 1 have little room as proposed, 0 had little room before too (not listed)."} {
		if !strings.Contains(sec, want) {
			t.Errorf("no %q in\n%s", want, sec)
		}
	}
	// In each language, each text translated.
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	for _, n := range names {
		req := httptest.NewRequest(http.MethodGet, "/proposals/"+itoa(id), nil)
		req.Header.Set("Accept-Language", n.Code)
		req.Header.Set("X-Forwarded-Email", bo)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `<html lang="`+n.Code+`">`) || !strings.Contains(w.Body.String(), `id="backtest-rooms"`) {
			t.Errorf("%s: %d", n.Code, w.Code)
		}
		if n.Code == "ko" && !strings.Contains(w.Body.String(), "여전히 탐지하지만 여유가 적어진 인시던트") {
			t.Errorf("ko heading missing")
		}
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()

	// A backtest kept before rooms were has none, and the page says nothing.
	five := 5 * time.Minute
	from := now.Add(-3 * 7 * 24 * time.Hour)
	old, _ := json.Marshal(evidence{Semantics: semantics, Edit: &rules.Edit{Name: "Old", For: &five}, For: five,
		Backtest: &backtest{From: from, To: now, Before: side{Firings: 18, White: 7}, After: side{Firings: 5, White: 5}}})
	oid, err := s.l.Propose(context.Background(), ledger.Proposal{Rule: "Old", Kind: ledger.KindFor, Path: ledger.PathGrafana, MadeBy: bo,
		Before: "Old ()\nfor: 0s\n", After: "Old ()\nfor: 5m\n", Evidence: old})
	if err != nil {
		t.Fatal(err)
	}
	if _, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(oid), ana, "", nil); strings.Contains(body, "Still caught") || !strings.Contains(body, `id="backtest"`) {
		t.Errorf("a backtest kept before rooms were:\n%s", body)
	}
}

// With --rooms=false the proposal's backtest asks the history nothing for
// room, keeps none and its page shows none.
func TestProposalBacktestNoRooms(t *testing.T) {
	questions := func(noRooms bool) (n int64, rooms *btRooms, page string) {
		s, _ := changesServer(t, func(c *Config) { c.NoRooms = noRooms })
		h := s.Handler()
		counted := &asking{History: s.h}
		s.h = counted
		id := proposeFor(t, h, "30m")
		_, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), bo, "", nil)
		return counted.n.Load(), proposalEvidence(state(t, s, id)).Backtest.Rooms, body
	}
	on, kept, page := questions(false)
	off, none, bare := questions(true)
	if kept == nil || !strings.Contains(page, "Still caught, with little room now") {
		t.Fatalf("rooms on: %+v", kept)
	}
	if none != nil || strings.Contains(bare, "Still caught") || strings.Contains(bare, "backtest-rooms") {
		t.Errorf("rooms off: %+v\n%s", none, bare)
	}
	if off == 0 || on <= off {
		t.Errorf("questions asked: %d with rooms on, %d with them off: rooms should be the difference", on, off)
	}
}
