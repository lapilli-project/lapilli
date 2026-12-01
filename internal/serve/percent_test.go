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
