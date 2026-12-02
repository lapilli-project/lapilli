package parsediff

import (
	"testing"
	"time"

	"github.com/VictoriaMetrics/metricsql"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// A hand-written Prometheus AST is printed as its S-expression: so that a
// printer that went wrong (and let two ASTs read apart seem one) is caught
// here and not by a fuzzer run that finds nothing.
func TestCanonPromHandWritten(t *testing.T) {
	sel := func(ms ...*labels.Matcher) *parser.VectorSelector { return &parser.VectorSelector{LabelMatchers: ms} }
	name := labels.MustNewMatcher(labels.MatchEqual, "__name__", "up")
	job := labels.MustNewMatcher(labels.MatchRegexp, "job", "a.*")
	for _, c := range []struct {
		e    parser.Expr
		want string
	}{
		{&parser.NumberLiteral{Val: 5}, `(num 5)`},
		{&parser.StringLiteral{Val: "a"}, `(str "a")`},
		// Matchers are sorted, and a parenthesis is not there.
		{&parser.ParenExpr{Expr: sel(name, job)}, `(vs ["__name__=\"up\"" "job=~\"a.*\""] off 0)`},
		{sel(job, name), `(vs ["__name__=\"up\"" "job=~\"a.*\""] off 0)`},
		// - folds into a number, in a parenthesis too; + is nothing.
		{&parser.UnaryExpr{Op: parser.SUB, Expr: &parser.ParenExpr{Expr: &parser.NumberLiteral{Val: 5}}}, `(num -5)`},
		{&parser.UnaryExpr{Op: parser.ADD, Expr: &parser.NumberLiteral{Val: 5}}, `(num 5)`},
		{&parser.UnaryExpr{Op: parser.SUB, Expr: sel(name)}, `(neg (vs ["__name__=\"up\""] off 0))`},
		{&parser.MatrixSelector{VectorSelector: &parser.VectorSelector{LabelMatchers: []*labels.Matcher{name}, OriginalOffset: time.Hour}, Range: 5 * time.Minute},
			`(range 300000 (vs ["__name__=\"up\""] off 3600000))`},
		{&parser.AggregateExpr{Op: parser.SUM, Grouping: []string{"b", "a"}, Expr: sel(name)},
			`(agg sum by ["a" "b"] nil (vs ["__name__=\"up\""] off 0))`},
		{&parser.AggregateExpr{Op: parser.SUM, Without: true, Expr: sel(name)},
			`(agg sum without [] nil (vs ["__name__=\"up\""] off 0))`},
		{&parser.BinaryExpr{Op: parser.GTR, ReturnBool: true, LHS: sel(name), RHS: &parser.NumberLiteral{Val: 1}},
			`(bin > bool nomatch (vs ["__name__=\"up\""] off 0) (num 1))`},
	} {
		if got := CanonProm(c.e); got != c.want {
			t.Errorf("%s\nwant %s", got, c.want)
		}
	}
}

// What Prometheus evaluates apart is two; what it evaluates alike, one.
func TestCanonPromParsed(t *testing.T) {
	canon := func(s string) string {
		t.Helper()
		e, ok := PromSettings[3].Parse(s)
		if !ok {
			t.Fatalf("%q not read", s)
		}
		return CanonProm(e)
	}
	for _, c := range [][2]string{
		{`x{b="1", a="2"}`, `{a="2",__name__="x",b="1"}`},
		{`sum by (b, a) (x)`, `sum(x) by (a, b)`},
		{`(x + y) * z`, `((x + y)) * (z)`},
		{`-5`, `-(5)`},
		{`---x`, `-(x)`},
		{`--5`, `5`},
		{`---2^2`, `-2^(2)`},
		{`--2^2`, `2^(2)`},
		{`x > 1e3`, `x > 1000.0`},
		{`rate(x[90m])`, `rate(x[5400s])`},
		{`x offset 0s`, `x`},
		{`a * on(c, b) group_left(e, d) b`, `a * on(b, c) group_left(d, e) b`},
	} {
		if canon(c[0]) != canon(c[1]) {
			t.Errorf("%q and %q are two:\n%s\n%s", c[0], c[1], canon(c[0]), canon(c[1]))
		}
	}
	for _, c := range [][2]string{
		{`x{a="1"}`, `x{a=~"1"}`},
		{`sum by (a) (x)`, `sum without (a) (x)`},
		{`x + y`, `y + x`},
		{`x > 1`, `x > bool 1`},
		{`-x`, `x`},
		{`--x`, `x`},
		{`--x`, `-x`},
		{`-2 ^ 2`, `(-2) ^ 2`},
		{`x offset 5m`, `x offset -5m`},
		{`x @ 1`, `x @ 2`},
		{`x @ start()`, `x @ end()`},
		{`x[1h:5m]`, `x[1h:]`},
		{`rate(x[5m])`, `irate(x[5m])`},
		{`a * on(b) group_left c`, `a * on(b) group_right c`},
		{`a and on(b) c`, `a and ignoring(b) c`},
		{`x > 1`, `x > 1.5`},
		{`label_replace(x, "a", "$1", "b", "c")`, `label_replace(x, "a", "$1", "b", "d")`},
		// 3.16: duration expressions are held as trees, not evaluated.
		{`x[1h+1m]`, `x[1h+2m]`},
		{`x[1h+1m]`, `x[1h-1m]`},
		{`x offset (1h+1m)`, `x offset (1h+2m)`},
		{`x[1h+1m:1m]`, `x[1h+1m:2m]`},
		{`x[1h:step()]`, `x[1h:range()]`},
		{`x[1h:min_of(1m,step())]`, `x[1h:max_of(1m,step())]`},
		{`x`, `x anchored`},
		{`x`, `x smoothed`},
		{`x anchored`, `x smoothed`},
		{`a + b`, `a + fill(0) b`},
		{`a + fill_left(0) b`, `a + fill_right(0) b`},
		{`a + fill(0) b`, `a + fill(1) b`},
		{`topk(1, x)`, `limitk(1, x)`},
	} {
		if canon(c[0]) == canon(c[1]) {
			t.Errorf("%q and %q are one: %s", c[0], c[1], canon(c[0]))
		}
	}
}

func TestCanonMetricsQLHandWritten(t *testing.T) {
	filt := func(label, value string, neg, re bool) metricsql.LabelFilter {
		return metricsql.LabelFilter{Label: label, Value: value, IsNegative: neg, IsRegexp: re}
	}
	name := filt("__name__", "up", false, false)
	job := filt("job", "a.*", false, true)
	one := &metricsql.MetricExpr{LabelFilterss: [][]metricsql.LabelFilter{{name, job}}}
	flipped := &metricsql.MetricExpr{LabelFilterss: [][]metricsql.LabelFilter{{job, name}}}
	const sel = `(sel ["__name__|neg=false|re=false|\"up\"" "job|neg=false|re=true|\"a.*\""])`
	for _, c := range []struct {
		e    metricsql.Expr
		want string
	}{
		{&metricsql.NumberExpr{N: 5}, `(num 5)`},
		{&metricsql.StringExpr{S: "a"}, `(str "a")`},
		{one, sel},
		{flipped, sel},
		// An offset of 0 is none, and an or's groups are in any order.
		{&metricsql.RollupExpr{Expr: one}, sel},
		{&metricsql.FuncExpr{Name: "RATE", Args: []metricsql.Expr{one}}, `(call "rate" keep=false ` + sel + `)`},
		{&metricsql.AggrFuncExpr{Name: "sum", Modifier: metricsql.ModifierExpr{Op: "by", Args: []string{"b", "a"}}, Args: []metricsql.Expr{one}},
			`(agg "sum" by ["a" "b"] limit 0 ` + sel + `)`},
		{&metricsql.AggrFuncExpr{Name: "sum", Modifier: metricsql.ModifierExpr{Op: "by"}, Args: []metricsql.Expr{one}},
			`(agg "sum"  [] limit 0 ` + sel + `)`},
		{&metricsql.BinaryOpExpr{Op: ">", Bool: true, Left: one, Right: &metricsql.NumberExpr{N: 1}},
			`(bin ">" bool=true keep=false  []  [] prefix - - ` + sel + ` (num 1))`},
	} {
		if got := CanonMetricsQL(c.e); got != c.want {
			t.Errorf("%s\nwant %s", got, c.want)
		}
	}
}

func TestCanonMetricsQLParsed(t *testing.T) {
	canon := func(s string) string {
		t.Helper()
		e, ok := ParseMetricsQL(s)
		if !ok {
			t.Fatalf("%q not read", s)
		}
		return CanonMetricsQL(e)
	}
	for _, c := range [][2]string{
		{`x{b="1", a="2"}`, `{a="2",__name__="x",b="1"}`},
		{`sum by (b, a) (x)`, `sum(x) by (a, b)`},
		{`sum by () (x)`, `sum(x)`},
		{`(x + y) * z`, `((x + y)) * (z)`},
		{`-5`, `-(5)`},
		{`x > 1e3`, `x > 1000.0`},
		{`rate(x[90m])`, `rate(x[5400s])`},
		{`x offset 0s`, `x`},
		{`x[5m] offset 0s`, `x[5m]`},
		{`a * on(c, b) group_left(e, d) b`, `a * on(b, c) group_left(d, e) b`},
		{`a * ignoring() b`, `a * b`},
	} {
		if canon(c[0]) != canon(c[1]) {
			t.Errorf("%q and %q are two:\n%s\n%s", c[0], c[1], canon(c[0]), canon(c[1]))
		}
	}
	for _, c := range [][2]string{
		{`x{a="1"}`, `x{a=~"1"}`},
		{`sum by (a) (x)`, `sum without (a) (x)`},
		{`x + y`, `y + x`},
		{`x > 1`, `x > bool 1`},
		{`x offset 5m`, `x offset -5m`},
		{`x @ 1`, `x @ 2`},
		{`x[1h:5m]`, `x[1h:]`},
		{`x[1h:5m]`, `x[1h]`},
		{`rate(x[5m])`, `irate(x[5m])`},
		{`a * on(b) group_left c`, `a * on(b) group_right c`},
		{`a and on(b) c`, `a and ignoring(b) c`},
		{`x > 1`, `x > 1.5`},
		{`x{a="b" or c="d"}`, `x{a="b" or c="e"}`},
	} {
		if canon(c[0]) == canon(c[1]) {
			t.Errorf("%q and %q are one: %s", c[0], c[1], canon(c[0]))
		}
	}
}

// The breaches a taken expression is checked for are found in what a
// parser reads, each by its own AST.
func TestBreaches(t *testing.T) {
	type tc struct {
		expr  string
		prom  int // breaches
		mql   int
		reach time.Duration // -1: not checked
	}
	for _, c := range []tc{
		{`up`, 0, 0, 0},
		{`rate(up[5m] offset 1d)`, 0, 0, 24*time.Hour + 5*time.Minute},
		{`max_over_time(rate(up[5m])[1d:1m] offset 2d)`, 0, 0, 3*24*time.Hour + 5*time.Minute},
		{`max_over_time(rate(up[5m])[1d:])`, 1, 1, -1},
		{`{job="a"}`, 1, 1, -1},
		{`{__name__=~"up.*"}`, 1, 1, -1},
		{`up @ 100`, 1, 1, -1},
		{`up @ end()`, 1, 1, -1},
		{`max_over_time(rate(up[5m])[100d:1s])`, 1, 1, -1},
		{`up offset -2d`, 0, 0, 2 * 24 * time.Hour},
	} {
		if e, ok := ParseProm(c.expr); !ok {
			t.Errorf("%q not read by Prometheus", c.expr)
		} else if b, r := PromBreaches(e); len(b) != c.prom || c.reach >= 0 && r != c.reach {
			t.Errorf("Prometheus %q: %v %v, want %d %v", c.expr, b, r, c.prom, c.reach)
		}
		if e, ok := ParseMetricsQL(c.expr); !ok {
			t.Errorf("%q not read by MetricsQL", c.expr)
		} else if b, r := MetricsQLBreaches(e); len(b) != c.mql || c.reach >= 0 && r != c.reach {
			t.Errorf("MetricsQL %q: %v %v, want %d %v", c.expr, b, r, c.mql, c.reach)
		}
	}
	// A window over what isn't a selector is a subquery with no step to
	// MetricsQL; and an or in the braces, and __graphite__, aren't a name.
	for _, expr := range []string{`rate((up + up)[1h])`, `up{a="b" or __name__=~".+"}`, `{__graphite__="a.*"}`} {
		e, ok := ParseMetricsQL(expr)
		if !ok {
			t.Errorf("%q not read by MetricsQL", expr)
			continue
		}
		if b, _ := MetricsQLBreaches(e); len(b) == 0 {
			t.Errorf("%q: no breach", expr)
		}
	}
	// 3.16's constructs that reach further than the range, or that the gate
	// can't bound, are breaches.
	for _, expr := range []string{`rate(up[5m] anchored)`, `rate(up[5m] smoothed)`, `rate(up[1h+1m])`, `up offset (1h+1m)`, `rate(up[5m:step()])`, `rate(up[1h:1m+1m])`} {
		e, ok := PromSettings[3].Parse(expr)
		if !ok {
			t.Errorf("%q not read by Prometheus", expr)
			continue
		}
		if b, _ := PromBreaches(e); len(b) == 0 {
			t.Errorf("%q: no breach", expr)
		}
	}
	// What the port takes is read within its bounds by both.
	if !Taken(`rate(up[5m] offset 1d)`, 8*24*time.Hour) || Taken(`up @ 100`, 8*24*time.Hour) || Taken(`rate(up[9d])`, 8*24*time.Hour) {
		t.Error("the port's checks aren't as they are here")
	}
}
