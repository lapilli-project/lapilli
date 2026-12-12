package content

import (
	"maps"
	"slices"
	"testing"
)

// The labels an aggregation is grouped by are what its quoted names say:
// the quotes around a name are not part of it, and a quote inside it is.
func TestGivesQuotedLabelNames(t *testing.T) {
	for expr, want := range map[string][]string{
		`sum by (job) (x)`:          {"job"},
		`sum by ("job") (x)`:        {"job"},
		`sum by ('job') (x)`:        {"job"},
		"sum by (`job`) (x)":        {"job"},
		`sum by ("'") (x)`:          {"'"},
		`sum by ('"') (x)`:          {`"`},
		"sum by (`'\"`) (x)":        {`'"`},
		`sum by ("a.b", c) (x) > 5`: {"a.b", "c"},
		`sum by ("a\"b") (x)`:       {`a"b`},
		`sum by ("é") (x)`:          {"é"},
		`sum by ("a\x62") (x)`:      {"ab"},
		`sum(x) by ("job")`:         {"job"},
	} {
		got, ok := Gives(expr)
		if !ok || !slices.Equal(slices.Sorted(maps.Keys(got)), want) {
			t.Errorf("Gives(%q) = %v, %v; want %q", expr, got, ok, want)
		}
	}
	for _, expr := range []string{`sum by ("a\q") (x)`, `sum by ("a) (x)`} {
		if got, ok := Gives(expr); ok {
			t.Errorf("Gives(%q) = %v, want it not read", expr, got)
		}
	}
}

// A rate's selector is its whole metric name as Prometheus's lexer reads
// one: with dots, and letters of any script. Its jobs and its scrape
// interval are asked of that metric, not of the end of its name.
func TestRangesWholeNames(t *testing.T) {
	for expr, want := range map[string]string{
		`rate(http.server.requests{code="5"}[5m])`: `http.server.requests{code="5"}`,
		`rate(éerrors{code="5"}[5m])`:              `éerrors{code="5"}`,
		`rate(x.y[5m])`:                            `x.y`,
		`rate(errors_total{code="5"}[5m])`:         `errors_total{code="5"}`,
	} {
		rs := Ranges(expr)
		if len(rs) != 1 || rs[0].Selector != want {
			t.Errorf("Ranges(%q) = %+v, want the selector %s", expr, rs, want)
		}
	}
}
