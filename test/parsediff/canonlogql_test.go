package parsediff

import (
	"math"
	"testing"
	"time"

	"github.com/grafana/loki/v3/pkg/logql/syntax"
	"github.com/prometheus/prometheus/model/labels"
)

// A hand-written Loki AST is printed as written, field by field, so that a
// printer that went wrong (and let two ASTs read apart seem one) is caught
// here and not by a fuzzer run that finds nothing.
func TestCanonLokiHandWritten(t *testing.T) {
	app := labels.MustNewMatcher(labels.MatchEqual, "app", "a")
	env := labels.MustNewMatcher(labels.MatchRegexp, "env", "p.*")
	sel := func(ms ...*labels.Matcher) *syntax.MatchersExpr { return &syntax.MatchersExpr{Mts: ms} }
	for _, c := range []struct {
		e    syntax.Expr
		want string
	}{
		{&syntax.LiteralExpr{Val: 5}, `(syntax.LiteralExpr Val=5 err=nil)`},
		// -0 is not 0, and any NaN is one.
		{&syntax.LiteralExpr{Val: math.Copysign(0, -1)}, `(syntax.LiteralExpr Val=-0 err=nil)`},
		{&syntax.LiteralExpr{Val: math.NaN()}, `(syntax.LiteralExpr Val=NaN err=nil)`},
		// Matchers are a set: sorted. The compiled regular expression is not written.
		{sel(env, app), `(syntax.MatchersExpr Mts={(labels.Matcher Type=0 Name="app" Value="a") (labels.Matcher Type=2 Name="env" Value="p.*")})`},
		{sel(app, env), `(syntax.MatchersExpr Mts={(labels.Matcher Type=0 Name="app" Value="a") (labels.Matcher Type=2 Name="env" Value="p.*")})`},
		{&syntax.RangeAggregationExpr{
			Left:      &syntax.LogRangeExpr{Left: sel(app), Interval: 5 * time.Minute, Offset: time.Hour},
			Operation: "rate",
		}, `(syntax.RangeAggregationExpr Left=(syntax.LogRangeExpr Left=(syntax.MatchersExpr Mts={(labels.Matcher Type=0 Name="app" Value="a")}) Interval=300000000000 Offset=3600000000000 Unwrap=nil) Operation="rate" Params=nil Grouping=nil err=nil)`},
		// A grouping's labels are a set; without is not by.
		{&syntax.VectorAggregationExpr{Grouping: &syntax.Grouping{Groups: []string{"b", "a"}}},
			`(syntax.VectorAggregationExpr Left=nil Grouping=(syntax.Grouping Groups={"a" "b"} Without=false) Params=0 Operation="" err=nil)`},
		{&syntax.VectorAggregationExpr{Grouping: &syntax.Grouping{Groups: []string{"a", "b"}, Without: true}},
			`(syntax.VectorAggregationExpr Left=nil Grouping=(syntax.Grouping Groups={"a" "b"} Without=true) Params=0 Operation="" err=nil)`},
	} {
		if got := CanonLoki(c.e); got != c.want {
			t.Errorf("%s\nwant %s", got, c.want)
		}
	}
}

// What Loki evaluates apart is two; what it evaluates alike, one.
func TestCanonLokiParsed(t *testing.T) {
	canon := func(s string) string {
		t.Helper()
		e, ok := ParseLoki(s)
		if !ok {
			t.Fatalf("%q not read", s)
		}
		return CanonLoki(e)
	}
	for _, c := range [][2]string{
		{`rate({b="1", a="2"}[5m])`, `rate({a="2", b="1"}[300s])`},
		{`sum by (b, a) (rate({x="y"}[5m]))`, `sum(rate({x="y"}[5m])) by (a, b)`},
		{`rate({a="b"}[5m]) > 1`, `rate({a="b"}[5m]) > 1.0`},
		{`rate({a="b"}[5m])`, "RATE({a=`b`}[5m]) # a note\n"},
	} {
		if canon(c[0]) != canon(c[1]) {
			t.Errorf("%q and %q read apart:\n  %s\n  %s", c[0], c[1], canon(c[0]), canon(c[1]))
		}
	}
	for _, c := range [][2]string{
		{`rate({a="b"}[5m])`, `rate({a="b"}[10m])`},
		{`rate({a="b"}[5m])`, `rate({a="b"}[5m] offset 1m)`},
		{`rate({a="b"}[5m])`, `rate({a=~"b"}[5m])`},
		{`rate({a="b"}[5m])`, `count_over_time({a="b"}[5m])`},
		{`rate({a="b"}[5m]) > 1`, `rate({a="b"}[5m]) > bool 1`},
		{`rate({a="b"}[5m]) > 1`, `rate({a="b"}[5m]) >= 1`},
		{`sum by (a) (rate({x="y"}[5m]))`, `sum without (a) (rate({x="y"}[5m]))`},
		{`rate({a="b"} |= "x" [5m])`, `rate({a="b"} != "x" [5m])`},
		{`rate({a="b"} |= "x" [5m])`, `rate({a="b"} |= "y" [5m])`},
		{`rate({a="b"} | json [5m])`, `rate({a="b"} | logfmt [5m])`},
		{`rate({a="b"} | foo > 1 [5m])`, `rate({a="b"} | foo > 2 [5m])`},
		{`rate({a="b"} | foo = "1" [5m])`, `rate({a="b"} | foo = "2" [5m])`},
		{`rate({a="b"} | foo > 1 | bar > 2 [5m])`, `rate({a="b"} | bar > 2 | foo > 1 [5m])`},
		// A drop's and a keep's labels are in fields Loki doesn't export.
		{`rate({a="b"} | drop x [5m])`, `rate({a="b"} | drop y [5m])`},
		{`rate({a="b"} | keep x [5m])`, `rate({a="b"} | keep y [5m])`},
		{`rate({a="b"} | drop x [5m])`, `rate({a="b"} | keep x [5m])`},
		{`rate({a="b"} | line_format "{{.x}}" [5m])`, `rate({a="b"} | line_format "{{.y}}" [5m])`},
		{`rate({a="b"} | label_format x=y [5m])`, `rate({a="b"} | label_format x="y" [5m])`},
		{`label_replace(rate({a="b"}[5m]), "x", "$1", "y", "(.*)")`, `label_replace(rate({a="b"}[5m]), "x", "$1", "y", "(.+)")`},
	} {
		x, ok1 := ParseLoki(c[0])
		y, ok2 := ParseLoki(c[1])
		if !ok1 || !ok2 {
			t.Errorf("%q or %q not read", c[0], c[1])
			continue
		}
		if CanonLoki(x) == CanonLoki(y) {
			t.Errorf("%q and %q read as one: %s", c[0], c[1], CanonLoki(x))
		}
	}
}

// ParseLoki reads what Loki reads, and refuses what it refuses, a log query
// being read.
func TestParseLoki(t *testing.T) {
	for s, want := range map[string]bool{
		`rate({a="b"}[5m])`:      true,
		`{a="b"}`:                true,
		`rate({a="b"}[5m]`:       false,
		`rate({}[5m])`:           false,
		`sum(rate({a="b"}[5m]))`: true,
		``:                       false,
	} {
		if _, ok := ParseLoki(s); ok != want {
			t.Errorf("%q: read %t, want %t", s, ok, want)
		}
	}
}
