package parsediff

import (
	"testing"
	"time"
)

// FuzzPortGate: whatever the backtest port's checks take, a parser that
// reads reads within what they promise: each selector one metric by its
// name, no @, no more reach back than most, every subquery with a step and
// no more than Points points. A parser that refuses the expression is no
// disagreement: the history would answer an error.
func FuzzPortGate(f *testing.F) {
	all, _ := testStrings(f, "alike_test.go", "TestUnalikeRefused", "TestUnalikeTakesRules")
	more, _ := testStrings(f, "parsed_test.go", "TestParsedExprAlike", "TestParsedExprUnalike", "TestParsedExprNotKnownAlike", "TestParsedExprRefused")
	for _, s := range append(append(all, more...), ruleExprs(f)...) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		var taken []time.Duration
		for _, m := range Reaches {
			if Taken(expr, m) {
				taken = append(taken, m)
			}
		}
		if len(taken) == 0 {
			return
		}
		check := func(who string, breaches []string, reach time.Duration) {
			for _, b := range breaches {
				t.Errorf("%s reads %s in %q, taken", who, b, expr)
			}
			for _, m := range taken {
				if reach > m {
					t.Errorf("%s reads %v back in %q, taken with %v", who, reach, expr, m)
				}
			}
		}
		for _, s := range PromSettings {
			func() {
				defer s.Use()()
				if e, ok := ParseProm(expr); ok {
					b, r := PromBreaches(e)
					check("Prometheus ("+s.Name+")", b, r)
				}
			}()
		}
		if e, ok := ParseMetricsQL(expr); ok {
			b, r := MetricsQLBreaches(e)
			check("MetricsQL", b, r)
		}
	})
}

// FuzzParsedSame: two expressions that Lapilli's rule comparison
// (rules.ParsedExpr) reads as one are one AST to each parser that reads
// both, by the independent printers of canon.go. What a parser reads apart
// that Lapilli reads as one could change what a rule fires, with no
// backtest to say so.
func FuzzParsedSame(f *testing.F) {
	_, alike := testStrings(f, "parsed_test.go", "TestParsedExprAlike", "TestParsedExprUnalike", "TestParsedExprNotKnownAlike")
	for _, p := range alike {
		f.Add(p[0], p[1])
	}
	all, _ := testStrings(f, "alike_test.go", "TestUnalikeRefused", "TestUnalikeTakesRules")
	for _, s := range append(all, ruleExprs(f)...) {
		f.Add(s, s)
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if a == b {
			return
		}
		for _, p := range SameParsed(a, b) {
			t.Errorf("%q and %q: %s", a, b, p)
		}
	})
}
