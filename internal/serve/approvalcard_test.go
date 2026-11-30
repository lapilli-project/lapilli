package serve

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// The Approval card tells of every approval its history has: one Lapilli
// gave by policy is named as that, on a line of its own, and is not counted
// with the people's.
func TestApprovalCardCountsLapillisPolicy(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := changesServer(t, nil)
	h := s.Handler()
	id := proposeFor(t, h, "15m")
	card := func() string {
		code, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
		if code != 200 {
			t.Fatalf("the page: %d", code)
		}
		i := strings.Index(body, `id="approval"`)
		return body[i : i+strings.Index(body[i:], "</section>")]
	}
	if c := card(); !strings.Contains(c, "0 of 1 approval") || strings.Contains(c, "by policy") {
		t.Errorf("before any approval:\n%s", c)
	}
	if _, err := s.l.Move(ctx, id, []string{ledger.StateProposed}, ledger.StateApproved, ledger.Proposer, ledger.Step{}); err != nil {
		t.Fatal(err)
	}
	if c := card(); !strings.Contains(c, "0 of 1 approval") || !strings.Contains(c, "Approved by Lapilli, by policy") {
		t.Errorf("approved by Lapilli:\n%s", c)
	}
}

func TestPolicyApproval(t *testing.T) {
	parallel(t)
	at := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	step := func(kind, by string) proposalStep {
		return proposalStep{At: at, By: by, Kind: kind, State: ledger.StateApproved}
	}
	for _, c := range []struct {
		name       string
		steps      []proposalStep
		kept, need int
		want       bool
	}{
		{"none", []proposalStep{{Kind: "made"}}, 0, 1, false},
		{"moved by Lapilli", []proposalStep{step("state", ledger.Proposer)}, 0, 1, true},
		{"fewer needed", []proposalStep{step("promoted", ledger.Proposer)}, 0, 1, true},
		{"moved by a person", []proposalStep{step("state", "ana")}, 0, 1, false},
		{"people's are enough", []proposalStep{step("state", ledger.Proposer)}, 1, 1, false},
		{"asked again", []proposalStep{step("promoted", ledger.Proposer), step("demoted", ledger.Proposer)}, 0, 2, false},
	} {
		if got, _ := policyApproval(c.steps, c.kept, c.need); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
