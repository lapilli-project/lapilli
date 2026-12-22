package serve

import (
	"strings"
	"testing"
)

// TestLayersNamedForTransitions: what has a view-transition-name is a
// stacking context, so a z-index inside it says nothing of what is outside:
// it has a layer of its own (--z-*), or the page is drawn over the list it
// opens, as it was over the account's.
func TestLayersNamedForTransitions(t *testing.T) {
	parallel(t)
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := cssRules(string(b))
	named := 0
	for _, r := range rules {
		if v, ok := declared(r.Body)["view-transition-name"]; !ok || v == "none" {
			continue
		}
		named++
		// Each rule that places it says its layer: one in a media query says
		// nothing of the widths outside it.
		placed := 0
		for _, o := range rules {
			d := declared(o.Body)
			if o.Sel != r.Sel || d["position"] == "" {
				continue
			}
			placed++
			if !strings.HasPrefix(d["z-index"], "var(--z-") {
				t.Errorf("%s has a view-transition-name, and is placed with no z-index: var(--z-…): { %s }", o.Sel, o.Body)
			}
		}
		if placed == 0 {
			t.Errorf("%s has a view-transition-name and no position", r.Sel)
		}
	}
	if named == 0 {
		t.Error("nothing has a view-transition-name: the test reads nothing")
	}
}
