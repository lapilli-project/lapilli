package promqldiff

// A generator of expressions, each an operand (what comes before an
// operator, in every way it can end), an operator and a selector, nested in
// a call and in a subquery, judged by Prometheus's parser: Findings must
// give no difference over them, and every selector with no name that
// Prometheus reads must be refused by the checks of the backtest port (the
// one-metric check, Wide), so that a mistake in telling an operand from a
// metric's name can't read every series.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/promql/parser"
	"lapilli.dev/internal/rules"
)

func portTakes(e string) bool {
	_, err := rules.Selectors(e)
	_, wide := rules.Wide(e)
	return err == nil && !wide && rules.Unalike(e) == "" && rules.Unnamed(e) == "" && rules.Reach(e, 168*time.Hour, 11000) == ""
}

func hasNameless(pe parser.Expr) bool {
	found := false
	parser.Inspect(pe, func(n parser.Node, _ []parser.Node) error {
		if v, ok := n.(*parser.VectorSelector); ok {
			named := false
			for _, m := range v.LabelMatchers {
				if m.Name == "__name__" && m.Type.String() == "=" && m.Value != "" {
					named = true
				}
			}
			found = found || !named
		}
		return nil
	})
	return found
}

// What comes before the operator: each ends another way.
var lefts = []string{
	`x`, `x{a="b"}`, `x > 5`, `x > 1.`, `x > .5`, `x > 1e3`, `x > 1e+3`, `x > 0x1`, `x > 0x1f`, `x > Inf`, `x > +Inf`, `x > -inf`, `x > NaN`, `x > nan`, `x < INF`,
	`x * Inf`, `x > bool 1`, `x > bool Inf`, `x > bool 1.`, `-x`, `- x > -1.`, `(x)`, `((x))`, `(x > 1.)`, `(x > Inf)`, `sum(x)`, `sum(x) by (a)`, `sum(x) by ()`, `sum(x) by (a, b)`, `sum(x) without (a)`,
	`sum(x) by (a) > 1.`, `sum(x) by (a) > Inf`, `sum by (a) (x)`, `topk(3, x) by (a)`, `quantile(0.9, x) by (a)`, `count_values("v", x) by (a)`, `sum(x) BY (a)`, "sum(x) by (a) # or (",
	`rate(x[5m])`, `rate(x[5m:1m])`, `max_over_time(x[1h:1m])`, `x offset 5m`, `x offset -5m`, `x offset - 5m`, `x offset 1h30m`, `x offset 1.5h`, `x offset 5`, `x offset 0`, `x @ 5`, `x @ 1.`, `x @ 1e3`, `x @ end()`, `x @ start() offset 5m`,
	`x smoothed`, `x anchored`, `x offset 5m smoothed`, `rate(x[5m] smoothed)`, `x and y`, `x and on (a) y`, `x and on () y`, `x * on (a) group_left (b) y`, `x * on (a) group_left y`, `x * on (a) group_left () y`, `x / ignoring (a) y`,
	`vector(1)`, `time() > 1.`, `label_replace(x, "a", "or", "b", "(.*)")`, `label_replace(x, "a", "or {", "b", "")`, "x # and (\n", "x > 1. # and\n", "x > Inf # (\n", `x{a="or"}`, `x{a="}"}`, "x{a=`or`}", `{"x"}`, `{__name__="x"}`,
	`and`, `or`, `unless`, `offset`, `bitand`, `bitor`, `bitxor`, `smoothed`, `anchored`, `x and and`, `x or offset`, `smoothed smoothed`, `offset offset 5m`, `sum(or) by (or)`, `by`, `sum`, `start`, `end`, `group`, `step`, `range`, `fill`, `limitk`, `on`, `ignoring`, `without`, `info`, `x + by`, `x + sum`, `x + without`, `x + start`, `x atan2 y`, `x % 1.`, `x ^ 2.`, `x ^ -1.`, `x - 1`, `x-1`, `x>1.`, `x*-Inf`, `a:b`, `x1`, `_`, `:x`,
	`bool`, `group_left`, `group_right`, `x + on`, `x + ignoring`, `x + group_left`, `x + group_right`, `x > bool bool`, `x > bool on`, `x > bool by`, `x > bool without`, `x > bool group_left`, `x * on (a) group_left (b) bool`, `"a" == bool "b"`, `x @ end() offset 5m`, `x @ start()`, `sum(x) by (by)`, `sum(x) without (without) > Inf`, `sum without (a) (x)`, `rate(x[5m]) > bool Inf`, `x > bool NaN`,
	`x[5m]`, `"a"`, `1.`, `Inf`, `x fill (0)`, `x > 5m`, `x > 1h`, `max_of(1, 2)`, `x > 1_0.`, `x > 5e`, `x > 08.`, `pi()`, `x > pi()`,
}

var operators = []string{`or`, `and`, `unless`, `OR`, `bitand`, `bitor`, `bitxor`, `atan2`, `+`, `>`, `> bool`, `== bool`, `or on (a)`, `and on ()`, `and ignoring (a)`, `unless on (a, b)`, `* on (a) group_left (b)`, `* on (a) group_left`, `* on (a) group_right ()`, `/ ignoring (a) group_left (or)`, `or fill (0)`, `+ -`, `or # or`, `and on (or)`, `and on (and, or)`, `* on (smoothed) group_left (offset)`}

var wides = []string{`{job=~".+"}`, ` {job=~".+"}`, ` {__name__=~".+"}`, ` {job!=""} offset 5m`, ` rate({job!=""}[5m])`, ` sum({job!=""}) by (a)`, ` ({job!=""})`, ` -{job!=""}`, ` y or {job!=""}`, ` and or {job!=""}`, ` smoothed or {job!=""}`, ` Inf or {job!=""}`, ` sum(y) by (b) or {job!=""}`}

func TestGenerated(t *testing.T) {
	made, nameless, bad, shown := 0, 0, 0, 0
	for _, l := range lefts {
		for _, o := range operators {
			nl := ""
			if strings.Contains(o, "#") {
				nl = "\n"
			}
			for _, w := range wides {
				for _, wrap := range []string{"%s", "sum by (a) (%s)", "max_over_time((%s)[1h:1m])"} {
					sep := " "
					if strings.HasSuffix(l, "# or (") {
						sep = "\n"
					}
					e := fmt.Sprintf(wrap, l+sep+o+nl+w)
					made++
					if ds := Findings(e); len(ds) > 0 {
						bad++
						if shown++; shown <= 10 {
							t.Errorf("%q: %v", e, ds[0])
						}
					}
					pe, ok := ParseAny(e)
					if !ok || !hasNameless(pe) {
						continue
					}
					nameless++
					if portTakes(e) {
						bad++
						if shown++; shown <= 10 {
							t.Errorf("the port takes %q, which has a selector with no name", e)
						}
					}
				}
			}
		}
	}
	if nameless < made/2 {
		t.Errorf("Prometheus reads a nameless selector in %d of %d: the generator has drifted", nameless, made)
	}
	if bad > 0 {
		t.Errorf("%d of %d expressions", bad, made)
	}
}

// Ordinary rules, which end an aggregation with by or without, or compare
// with Inf or NaN, before an operator: read as Prometheus reads them, and
// scoped as it reads them.
func TestOperatorsAfterOperandsAreRead(t *testing.T) {
	for _, e := range []string{
		`sum(a) by (job) and sum(b) by (job)`, `sum(a) by (job) > 5 and sum(b) by (job) > 1`, `sum(a) by (job) or b`,
		`sum(a) by (job) unless b`, `sum(rate(a[5m])) by (job) or vector(0)`, `sum(a) without (pod) and on (job) b > 0`,
		`a > Inf or b`, `a * Inf and b`, `a > NaN or b`, `max(a) by (x) bitand 1`, `count(up == 0) by (job) or on () vector(0)`,
		`a / on (x) group_left (y) b and c`, `sum(a) by (job) / sum(b) by (job) > 0.5 and c`, `x * on (a) smoothed`,
	} {
		if ds := Findings(e); len(ds) > 0 {
			t.Errorf("%q: %v", e, ds)
		}
		if portTakes(e) == false && rules.Unalike(e) != "" {
			t.Errorf("the port refuses %q: %s", e, rules.Unalike(e))
		}
	}
}
