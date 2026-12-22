package serve

// The design review's frame and list fixes: no placeholders, the rules list
// says what it hides and sorts by episodes, and the default order is marked.

import (
	"html/template"
	"lapilli.dev/internal/ledger"
	"regexp"
	"strings"
	"testing"
)

// A hint is text under a field, never a placeholder in it: only the search
// boxes, whose field is a search, have one.
func TestNoPlaceholdersButSearch(t *testing.T) {
	parallel(t)
	tpls, err := files.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	input := regexp.MustCompile(`<input[^>]*placeholder=[^>]*>`)
	for _, f := range tpls {
		b, err := files.ReadFile("templates/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range input.FindAllString(string(b), -1) {
			if !strings.Contains(m, `type="search"`) {
				t.Errorf("%s has a placeholder outside a search box: %s", f.Name(), m)
			}
		}
		if n := strings.Count(string(b), "placeholder=") - len(input.FindAllString(string(b), -1)); n > 0 {
			t.Errorf("%s has %d placeholders outside an input", f.Name(), n)
		}
	}
}

// The list's count says what it counts when rules that didn't fire are
// left out of it, and its Episodes column sorts; with no order chosen, the
// column of the default order has the arrow.
func TestRulesCountSortAndDefaultOrder(t *testing.T) {
	parallel(t)
	s := facetServer(t)
	_, body, _ := get(t, s.Handler(), "/rules?weeks=4")
	if !strings.Contains(body, "17 that fired, of 25 rules") {
		t.Error("the count doesn't say it is of the rules that fired")
	}
	// The default order is by state, which no column says; with every
	// column shown, what caught nothing has the arrow of the order in them.
	_, every, _ := get(t, s.Handler(), "/rules?weeks=4&cols=all")
	if !strings.Contains(every, `aria-sort="descending"><a class="sort"`) {
		t.Error("the default order has no aria-sort")
	}
	if v := rulesFor(t, s, "weeks=4&sort=episodes"); v.Sort != "episodes" {
		t.Errorf("sort=episodes is %q", v.Sort)
	}
	if v := rulesFor(t, s, "weeks=4"); v.Heads["episodes"].Href == "" || v.Heads["nothing"].Dir != "descending" {
		t.Errorf("heads: %+v", v.Heads)
	}
	_, body, _ = get(t, s.Handler(), "/rules?weeks=4&sort=-episodes")
	if !strings.Contains(body, `aria-sort="ascending"><a class="sort" href="/rules?`) {
		t.Error("episodes isn't marked as the order in force")
	}
}

// The frame's notices are one chip on a narrow screen: the worst kind and
// how many, from what the frame knows.
func TestFrameNoticeChip(t *testing.T) {
	parallel(t)
	if v := (statusView{}); v.HasNotices() || v.Problems() != 0 {
		t.Error("a quiet frame has notices")
	}
	if v := (statusView{ChangesPaused: true}); !v.HasNotices() || v.Problems() != 0 {
		t.Error("changes paused is a notice, not a problem")
	}
	if v := (statusView{HealthLines: make([]template.HTML, 1), HealthMore: 1, Err: "x"}); v.Problems() != 3 {
		t.Errorf("%d problems, want 3", v.Problems())
	}
}

// A rule's rows in What to look at don't say its name in Why.
func TestExpectReasonHasNoName(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	c := ledger.ExpectCheck{Rule: "Paged", What: "budget asleep", Held: "4", Week: 1}
	n := 5
	c.N = &n
	if got := s.expectReason("en", c, 2); strings.Contains(got, "Paged") || !strings.HasPrefix(got, "fired 5 times while people slept") {
		t.Errorf("reason: %q", got)
	}
	if got := s.expectSentence("en", c, 2); !strings.HasPrefix(got, "Paged fired 5 times") {
		t.Errorf("sentence: %q", got)
	}
}
