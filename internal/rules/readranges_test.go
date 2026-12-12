package rules

import (
	"maps"
	"testing"
)

// The window a selector is read through: a range's, or the innermost
// subquery's; none for one read at an instant.
func TestReadRanges(t *testing.T) {
	for expr, want := range map[string]map[string]string{
		`batch_failed > 0`:                                    {},
		`max_over_time(x[26h]) > 0`:                           {"x": "26h"},
		`rate(x{job="a"}[5m]) > 1`:                            {`x{job="a"}`: "5m"},
		`max_over_time((x > 0)[26h:1m]) > 0`:                  {"x": "26h:1m"},
		`max_over_time(x[1h:5m])`:                             {"x": "1h:5m"},
		`max_over_time(batch_failed[26h:1h])`:                 {"batch_failed": "26h:1h"},
		`max_over_time(max_over_time((y > 0)[2h:1m])[1d:1h])`: {"y": "2h:1m"},
		`x > 0 and max_over_time(z[3h]) > 1`:                  {"z": "3h"},
		`max_over_time(x[26h] offset 1w)`:                     {"x offset 1w": "26h"},
		`max_over_time(x{a=")"}[26h])`:                        {`x{a=")"}`: "26h"},
		`sum(x) > on() max_over_time((y)[3h:1m])`:             {"y": "3h:1m"},
		// Read at an instant too: none. Read through two ranges: the narrowest, in either order.
		`x > 0 and max_over_time(x[26h]) > 0`:           {},
		`max_over_time(x[26h]) > 0 and x > 0`:           {},
		`rate(x[5m]) > 0 and max_over_time(x[26h]) > 0`: {"x": "5m"},
		`max_over_time(x[26h]) > 0 and rate(x[5m]) > 0`: {"x": "5m"},
		// Not a duration: none.
		`max_over_time(x[93600])`: {},
	} {
		got, err := ReadRanges(expr)
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("%s: %v, %v; want %v", expr, got, err, want)
		}
	}
}
