package serve

import (
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// The notes of versions asked at one place, for a pull request's or an
// agent's rules, aren't added to what serve logs of its own groups.
func TestAskedInOnePlaceStaysOutOfServesNotes(t *testing.T) {
	s, _ := server(t, nil)
	s.listing.Lock()
	s.listing.unplaced = &rules.Unplaced{}
	s.listing.Unlock()
	mk := func(expr string) []rules.Rule {
		return []rules.Rule{{Name: "A", Expr: expr, Logs: rules.LokiRuler, Group: "g", Namespace: "ns", Interval: time.Minute, Phase: 20*time.Second + 123*time.Millisecond}}
	}
	before, after := mk(`count_over_time({app="a"}[30s]) > 0`), mk(`rate({app="a"}[1m] offset 1.5s) > 0`)
	s.askedInOnePlace().AskInOnePlace(before, after)
	if !before[0].AtSecond || !after[0].AtSecond {
		t.Fatal("not asked in one place")
	}
	if said := s.listing.unplaced.Said("the history's rules API"); len(said) != 0 {
		t.Errorf("serve's notes: %v", said)
	}
}
