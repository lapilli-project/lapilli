package serve

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// A team's editor of two teams can't pass "10 of a team's by its editors"
// by moving goals: a goal moved to another team they edit is counted there.
func TestGoalsTeamEditorMovingPastTen(t *testing.T) {
	parallel(t)
	s, h := goalUIServer(t, nil)
	ctx := context.Background()
	own, err := s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	search, _ := own.team("search")
	if _, err := s.l.PutGrant(ctx, ledger.Grant{Who: "user:pat@example.com", TeamID: search.ID}, "boss"); err != nil {
		t.Fatal(err)
	}
	const pat = "pat@example.com"
	moved, refused := 0, 0
	for i := 0; i < 2*ledger.MaxTeamGoals; i++ {
		name := fmt.Sprintf("g-%d", i)
		if code, body := goalAPIAs(t, h, "POST", "/api/v1/goals", pat, `{"name":"`+name+`","team":"payments","measure":"firings","at_most":1}`); code != http.StatusCreated {
			t.Fatalf("make %s: %d %s", name, code, body)
		}
		switch code, body := goalAPIAs(t, h, "PUT", "/api/v1/goals/"+name, pat, `{"team":"search","measure":"firings","at_most":1}`); code {
		case http.StatusOK:
			moved++
		case http.StatusBadRequest:
			refused++
			if !strings.Contains(body, "a team's editors make 10 of its goals at most") {
				t.Errorf("refused as %s", body)
			}
		default:
			t.Fatalf("move %s: %d %s", name, code, body)
		}
	}
	gs, _ := s.l.Goals(ctx)
	inSearch := 0
	for _, g := range gs {
		if !g.Declared && g.TeamID == search.ID && !g.EveryTeam {
			inSearch++
		}
	}
	if inSearch != ledger.MaxTeamGoals || moved != ledger.MaxTeamGoals || refused != ledger.MaxTeamGoals {
		t.Errorf("search holds %d goals, %d moved, %d refused: want %d each", inSearch, moved, refused, ledger.MaxTeamGoals)
	}
	// An edit that leaves a goal in its team isn't a move, at the limit too.
	if code, body := goalAPIAs(t, h, "PUT", "/api/v1/goals/g-0", pat, `{"team":"search","measure":"firings","at_most":2}`); code != http.StatusOK {
		t.Errorf("a goal edited in its team: %d %s", code, body)
	}
	// An admin makes more, and moves more.
	if code, body := goalAPIAs(t, h, "PUT", "/api/v1/goals/g-19", "boss@example.com", `{"team":"search","measure":"firings","at_most":1}`); code != http.StatusOK {
		t.Errorf("an admin moves one more: %d %s", code, body)
	}
}

var criticalText = regexp.MustCompile(`counted as critical: [^<]*(?:<bdi>.*?</bdi>[^<]*)*`)

// A severity is an editor's text, set apart on the pages as any is: each in
// a <bdi> of its own, so that right-to-left text doesn't turn what is
// beside it.
func TestGoalsCriticalSeveritiesAreIsolated(t *testing.T) {
	parallel(t)
	_, h := goalUIServer(t, nil)
	const boss = "boss@example.com"
	body := `{"name":"rtl","team":"payments","measure":"critical.firings","at_most":5,"critical":["page","אב 1","2"]}`
	if code, b := goalAPIAs(t, h, "POST", "/api/v1/goals", boss, body); code != http.StatusCreated {
		t.Fatalf("%d %s", code, b)
	}
	for _, path := range []string{"/goals/rtl", "/goals"} {
		code, page := getAs(t, h, path, "viewer@example.com")
		if code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
		if !strings.Contains(page, "<bdi>page</bdi>, <bdi>אב 1</bdi>, <bdi>2</bdi>") {
			t.Errorf("%s: the severities aren't each in a <bdi>: %q", path, criticalText.FindString(page))
		}
	}
}

// No severity holds a comma, which the form lists severities by: "sev, page"
// is refused, in the API and the form, and so a goal saved unchanged keeps
// its list.
func TestGoalsSeverityHoldsNoComma(t *testing.T) {
	parallel(t)
	s, h := goalUIServer(t, nil)
	const boss = "boss@example.com"
	code, b := goalAPIAs(t, h, "POST", "/api/v1/goals", boss, `{"name":"one","team":"payments","measure":"critical.firings","at_most":5,"critical":["sev, page"]}`)
	if code != http.StatusBadRequest || !strings.Contains(b, "no comma") {
		t.Errorf("one severity with a comma: %d %s", code, b)
	}
	if _, err := s.l.GoalByName(context.Background(), "one"); err == nil {
		t.Error("a goal with a comma in a severity was made")
	}
	if code, b := goalAPIAs(t, h, "POST", "/api/v1/goals", boss, `{"name":"two","team":"payments","measure":"critical.firings","at_most":5,"critical":["sev","page"]}`); code != http.StatusCreated {
		t.Fatalf("%d %s", code, b)
	}
	_, edit := getAs(t, h, "/goals/two?edit=1", boss)
	if !regexp.MustCompile(`id="f-critical" name="critical" maxlength="2000" value="sev, page"`).MatchString(edit) {
		t.Errorf("the form's prefill: %s", edit)
	}
	form := url.Values{"edit": {"1"}, "name": {"two"}, "team": {"1"}, "measure": {"critical.firings"}, "bound": {"at_most"}, "value": {"5"}, "critical": {"sev, page"}, "each": {"week"}}
	formAs(t, h, "/goals", form, boss, "")
	g, err := s.l.GoalByName(context.Background(), "two")
	if err != nil || len(g.Critical) != 2 || g.Critical[0] != "sev" || g.Critical[1] != "page" {
		t.Errorf("saved unchanged: %v %v", g.Critical, err)
	}
}

// The API trims a name as the ledger does and answers with the goal it made;
// a goal that isn't there is said as a goal.
func TestGoalsAPINameTrimmedAndMissingGoal(t *testing.T) {
	parallel(t)
	_, h := goalUIServer(t, nil)
	const boss = "boss@example.com"
	code, body := goalAPIAs(t, h, "POST", "/api/v1/goals", boss, `{"name":" spaced ","measure":"firings","at_most":1}`)
	if code != http.StatusCreated || !strings.Contains(body, `"name": "spaced"`) {
		t.Errorf("a name with spaces: %d %s", code, body)
	}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/goals/nope", ""},
		{"PUT", "/api/v1/goals/nope", `{"measure":"firings","at_most":1}`},
		{"DELETE", "/api/v1/goals/nope", ""},
	} {
		code, body := goalAPIAs(t, h, c.method, c.path, boss, c.body)
		if code != http.StatusNotFound || !strings.Contains(body, "no such goal") {
			t.Errorf("%s %s: %d %s", c.method, c.path, code, body)
		}
	}
}
