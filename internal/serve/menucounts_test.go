package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// TestMenuCountsAreTheCards: "noisy" beside Rules and "missed" beside
// Incidents are the overview's cards' numbers, for all teams and for each,
// and nothing where a card has none or doesn't know.
func TestMenuCountsAreTheCards(t *testing.T) {
	parallel(t)
	// Errors noisy, in payments; and an incident of the last whole week that
	// no rule caught, of everyone's.
	s, _, _ := rolesServer(t, nil)
	ctx := context.Background()
	if code, body := callAs(t, s.Handler(), "POST", "/api/v1/incidents", "boss@example.com", "",
		`{"id": "INC-9", "title": "Checkout down", "start": "2026-10-28T06:01:00Z", "end": "2026-10-28T06:40:00Z"}`, ""); code != http.StatusCreated {
		t.Fatalf("an incident: %d %s", code, body)
	}
	if _, err := s.l.PutTeam(ctx, ledger.Team{Name: "nothing", Rules: "^NoSuchRule$"}, "ana"); err != nil {
		t.Fatal(err)
	}
	teams, err := s.l.Teams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{""}
	for _, tm := range teams {
		names = append(names, tm.Name)
	}
	var noisy, missed bool
	for _, name := range names {
		r := httptest.NewRequest(http.MethodGet, "/?team="+name, nil)
		v, err := s.overview(r)
		if err != nil {
			t.Fatal(err)
		}
		cards := map[string]string{}
		for _, c := range v.(dashboard).Status.Cards {
			cards[c.Tile.key] = c.Tile.Value
		}
		got := s.menu(ctx, name)
		for key, n := range map[string]int{"Noisy rules": got.noisy, "Incidents missed": got.missed} {
			want, err := strconv.Atoi(cards[key])
			if err != nil {
				want = 0 // "–": not known
			}
			if n != want {
				t.Errorf("team %q: the menu counts %d, the card %q says %q", name, n, key, cards[key])
			}
		}
		noisy, missed = noisy || got.noisy > 0, missed || got.missed > 0
		_, body, _ := get(t, s.Handler(), "/teams?team="+name)
		for class, n := range map[string]int{"count noisy": got.noisy, "count missed": got.missed} {
			// The menu is drawn twice: for a narrow screen and a wide one.
			want := 0
			if n > 0 {
				want = 2
			}
			if c := strings.Count(body, `class="`+class+`"`); c != want {
				t.Errorf("team %q: %d of %q for %d", name, c, class, n)
			}
		}
	}
	if !noisy || !missed {
		t.Errorf("a count is nowhere (noisy %v, missed %v): the test compares nothing of it", noisy, missed)
	}
	// A page anyone may be shown reads none.
	_, body, _ := get(t, s.Handler(), "/no-such-page")
	_, refused, _ := get(t, s.Handler(), "/rules/NoSuchRule")
	for _, b := range []string{body, refused} {
		if strings.Contains(b, "count noisy") || strings.Contains(b, "count missed") {
			t.Error("a page that finds nothing has the menu's counts")
		}
	}
}
