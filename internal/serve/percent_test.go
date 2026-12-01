package serve

import "testing"

// The REST API says its shares in whole percents, as it always did, where a
// page says "<1%" and ">99%".
func TestPlainPctIsTheAPIsWholePercent(t *testing.T) {
	for _, c := range []struct {
		n, of     int
		page, api string
	}{{1, 221, "<1%", "0%"}, {220, 221, ">99%", "100%"}, {0, 0, "–", "–"}, {1, 3, "33%", "33%"}} {
		if got := pct(c.n, c.of); got != c.page {
			t.Errorf("pct(%d, %d) = %s, want %s", c.n, c.of, got, c.page)
		}
		if got := plainPct(c.n, c.of); got != c.api {
			t.Errorf("plainPct(%d, %d) = %s, want %s", c.n, c.of, got, c.api)
		}
	}
}

// A share under the noisy line is floored only where rounding as usual would
// reach the line; otherwise it is rounded as usual, and the page and the API
// say the same.
func TestShareUnderTheLineIsFlooredOnlyAtTheLine(t *testing.T) {
	for _, c := range []struct {
		n, of int
		line  float64
		want  string
	}{
		{19570, 100000, 0.2, "19%"}, // rounds to 20: the line it is under
		{19500, 100000, 0.2, "19%"}, // half to even reaches 20
		{1650, 100000, 0.2, "2%"},   // far under: rounded as usual
		{1, 3, 0.2, "33%"},          // over the line
		{19490, 100000, 0.2, "19%"}, // rounds to 19
		{12, 100, 0.2, "12%"},
		{1650, 100000, 0, "2%"}, // no line
	} {
		if got := pctAt(c.n, c.of, c.line); got != c.want {
			t.Errorf("pctAt(%d, %d, %v) = %s, want %s", c.n, c.of, c.line, got, c.want)
		}
	}
}
