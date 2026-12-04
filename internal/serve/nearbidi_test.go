package serve

import (
	"strings"
	"testing"

	"lapilli.dev/internal/verdict"
)

// A bidi override in the expression a near miss compares is shown, not
// acted on, on an incident's page: it would move the text around it.
func TestNearTextBidi(t *testing.T) {
	reached := 0.8
	for _, v := range []*verdict.ByValue{
		{Op: ">", Bound: 0.9, Of: "errors‮{a}", Reached: &reached, New: 0.7},
		{Op: ">", Bound: 0.9, Of: "errors‮{a}", New: 0.7},
	} {
		got := nearText("en", verdict.NearMiss{Rule: "r", Value: v}).Text
		if strings.ContainsRune(got, '‮') || !strings.Contains(got, `\u{202e}`) {
			t.Errorf("%q", got)
		}
		if v.Of != "errors‮{a}" {
			t.Errorf("the near miss itself changed: %q", v.Of)
		}
	}
}
