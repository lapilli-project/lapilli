package serve

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// A goal whose severity isn't plain text is skipped, and said why; the rest
// of the file (its teams, and the goals before and after) applies.
func TestConfigSeverityNotPlainSkipsOneGoal(t *testing.T) {
	parallel(t)
	s, _, _ := bulkServer(t, nil)
	for _, sev := range []string{`"P1, page"`, "\"sev\\t1\"", "\"P1‚ P2\"", "\"P1， P2\""} {
		cfg := "teams:\n  - {name: alpha, rules: ^a-}\n" +
			"goals:\n  - {name: first, measure: firings, at_most: 9}\n" +
			"  - {name: odd, measure: critical.firings, critical: [" + sev + "], at_most: 40}\n" +
			"  - {name: last, team: alpha, measure: firings, at_most: 8}\n"
		d, err := ParseConfig([]byte(cfg), time.UTC)
		if err != nil {
			t.Fatalf("%s: the file is refused whole: %v", sev, err)
		}
		_, skipped, err := s.l.Reconcile(context.Background(), d, ledger.Leave{}, s.cfg.Options)
		if err != nil {
			t.Fatal(err)
		}
		if len(skipped) != 1 || skipped[0].Kind != ledger.KindGoal || skipped[0].Name != "odd" || skipped[0].Line != 5 ||
			!strings.Contains(skipped[0].Err.Error(), "a severity is plain text") {
			t.Errorf("%s: skipped %v", sev, skipped)
		}
		for _, name := range []string{"first", "last"} {
			if _, err := s.l.GoalByName(context.Background(), name); err != nil {
				t.Errorf("%s: goal %s not applied: %v", sev, name, err)
			}
		}
		if _, err := s.l.GoalByName(context.Background(), "odd"); err == nil {
			t.Errorf("%s: the goal with the odd severity was made", sev)
		}
	}
}

// A character that reads as a comma makes a severity look like a list of
// two, in the form's API as in a file.
func TestGoalsSeverityHoldsNoCommaLookalike(t *testing.T) {
	parallel(t)
	s, h := goalUIServer(t, nil)
	const boss = "boss@example.com"
	for i, r := range []rune("‚﹐﹑，､、،⹁⹌¸„\U00010100") {
		name := "look" + string(rune('a'+i))
		body := `{"name":"` + name + `","team":"payments","measure":"critical.firings","at_most":5,"critical":["P1` + string(r) + ` P2"]}`
		code, b := goalAPIAs(t, h, "POST", "/api/v1/goals", boss, body)
		if code != http.StatusBadRequest || !strings.Contains(b, "no comma") {
			t.Errorf("U+%04X: %d %s", r, code, b)
		}
		if _, err := s.l.GoalByName(context.Background(), name); err == nil {
			t.Errorf("U+%04X: a goal was made", r)
		}
	}
}

// The path's name and the body's are trimmed once, the same for GET, PUT and
// DELETE.
func TestGoalsAPIPathNameTrimmed(t *testing.T) {
	parallel(t)
	s, h := goalUIServer(t, nil)
	const boss = "boss@example.com"
	if code, b := goalAPIAs(t, h, "POST", "/api/v1/goals", boss, `{"name":"spaced","measure":"firings","at_most":1}`); code != http.StatusCreated {
		t.Fatalf("%d %s", code, b)
	}
	if code, b := goalAPIAs(t, h, "GET", "/api/v1/goals/%20spaced%20", boss, ""); code != http.StatusOK || !strings.Contains(b, `"name": "spaced"`) {
		t.Errorf("GET: %d %s", code, b)
	}
	if code, b := goalAPIAs(t, h, "PUT", "/api/v1/goals/spaced", boss, `{"name":"spaced ","measure":"firings","at_most":3}`); code != http.StatusOK {
		t.Errorf("PUT, a body name with a space: %d %s", code, b)
	}
	if code, b := goalAPIAs(t, h, "PUT", "/api/v1/goals/%20spaced%20", boss, `{"measure":"firings","at_most":2}`); code != http.StatusOK {
		t.Errorf("PUT, a path with spaces: %d %s", code, b)
	}
	if g, err := s.l.GoalByName(context.Background(), "spaced"); err != nil || g.AtMost != "2" {
		t.Errorf("after PUT: %v %v", g, err)
	}
	if code, b := goalAPIAs(t, h, "PUT", "/api/v1/goals/spaced", boss, `{"name":" other ","measure":"firings","at_most":3}`); code != http.StatusBadRequest || !strings.Contains(b, "can't be renamed") {
		t.Errorf("PUT, another name: %d %s", code, b)
	}
	if code, b := goalAPIAs(t, h, "DELETE", "/api/v1/goals/%20spaced%20", boss, ""); code != http.StatusNoContent {
		t.Errorf("DELETE: %d %s", code, b)
	}
	if _, err := s.l.GoalByName(context.Background(), "spaced"); err == nil {
		t.Error("the goal is still there after DELETE")
	}
}
