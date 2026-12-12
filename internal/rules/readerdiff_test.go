package rules

import (
	"slices"
	"testing"
	"time"
)

// A sign before an offset's duration may be followed by space, as
// Prometheus reads it: x offset - 5m is x offset -5m, not an offset of "-".
func TestSelectorsOffsetSignThenSpace(t *testing.T) {
	for expr, want := range map[string]string{
		`x offset - 5m`:         `x offset -5m`,
		`x offset -5m`:          `x offset -5m`,
		"x offset -\n 5m":       `x offset -5m`,
		`x offset + 1h`:         `x offset +1h`,
		`x offset - 5m @ 10`:    `x offset -5m @ 10`,
		`x @ end() offset - 1h`: `x @ end() offset -1h`,
	} {
		got, err := Selectors(expr)
		if err != nil || !slices.Equal(got, []string{want}) {
			t.Errorf("Selectors(%q) = %q, %v; want %q", expr, got, err, want)
		}
	}
}

// 010 is 8 to Prometheus (an integer with a leading 0 is octal) and 10 to
// a decimal reading: a condition that compares with it has no number to
// hold to. Where the two agree (00, 05, 007, 08, 09) it keeps its number.
func TestBoundsLeadingZeroIsNoNumber(t *testing.T) {
	for _, expr := range []string{`x > 010`, `010 < x`, `x > -010`, `x > 0_10`, `x > 017`, `x > 0777`} {
		if bs := (Rule{Expr: expr}).Bounds(); len(bs) != 0 {
			t.Errorf("Bounds of %q = %v, want none", expr, bs)
		}
	}
	for expr, want := range map[string]float64{`x > 10`: 10, `x > 0.5`: 0.5, `x > 0`: 0, `x > 0.010`: 0.01, `x > 1e3`: 1000, `x > 100`: 100,
		`x > 00`: 0, `x > 05`: 5, `x > 007`: 7, `x >= +08`: 8, `x > 09`: 9, `x > 0_0`: 0} {
		bs := (Rule{Expr: expr}).Bounds()
		if len(bs) != 1 || bs[0].Value != want {
			t.Errorf("Bounds of %q = %v, want %v", expr, bs, want)
		}
	}
}

// Names as Prometheus 3.17's lexer reads them: letters of any script, digits,
// _, : and ., one word. A label list was always read as it is, and still is;
// a metric name with a dot or a letter that isn't ASCII was split in two.
func TestSelectorsReadWholeNames(t *testing.T) {
	for expr, want := range map[string][]string{
		`sum by (service.name) (x)`:                {"x"},
		`sum by (équipe) (x)`:                      {"x"},
		`a / on (service.name) group_left (b.c) b`: {"a", "b"},
		`sum(x) by (service.name) > 0`:             {"x"},
		`Expresión`:                                {"Expresión"},
		`éx`:                                       {"éx"},
		`x.y`:                                      {"x.y"},
		`x.y.z{a="b"}`:                             {`x.y.z{a="b"}`},
		`sum(a.b)`:                                 {"a.b"},
		`x > é`:                                    {"x", "é"},
		`rate(http.server.requests{code="5"}[5m])`: {`http.server.requests{code="5"}`},
		`x{a="b"} / é`:         {`x{a="b"}`, "é"},
		`x1.5`:                 {"x1.5"},
		`{"é"}`:                {`{"é"}`},
		`x{a="é.é"}`:           {`x{a="é.é"}`},
		"x # é.é\n > 1":        {"x"},
		`x > 1.5`:              {"x"},
		`rate(x[5m]) > .5`:     {"x"},
		`x{a="b"} offset 1.5h`: {`x{a="b"} offset 1.5h`},
		`label_replace(x, "é", "$1", "a.b", "(.*)")`: {"x"},
		`rate(x[5m] smoothed) > 1`:                   {"x"},
		`rate(x[5m] anchored) > 1`:                   {"x"},
		`a bitand b`:                                 {"a", "b"},
		`a bitor on (x.y) b`:                         {"a", "b"},
		`a bitxor b > 1`:                             {"a", "b"},
	} {
		got, err := Selectors(expr)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Selectors(%q) = %q, %v; want %q", expr, got, err, want)
		}
	}
}

// Scope writes its matchers into a name as Prometheus reads it, whole.
func TestScopeWholeNames(t *testing.T) {
	ns := map[string]string{"namespace": "shop"}
	for in, want := range map[string]string{
		`sum by (service.name) (x) > 0`:          `sum by (service.name) (x{namespace="shop"}) > 0`,
		`sum by (équipe) (x)`:                    `sum by (équipe) (x{namespace="shop"})`,
		`a / on (service.name) group_left (b) b`: `a{namespace="shop"} / on (service.name) group_left (b) b{namespace="shop"}`,
		`rate(http.server.requests[5m]) > 1`:     `rate(http.server.requests{namespace="shop"}[5m]) > 1`,
		`éerrors > 1`:                            `éerrors{namespace="shop"} > 1`,
		`x.y{a="b"} > 1`:                         `x.y{a="b",namespace="shop"} > 1`,
		`rate(x[5m] smoothed) > 1`:               `rate(x{namespace="shop"}[5m] smoothed) > 1`,
		`a bitand b`:                             `a{namespace="shop"} bitand b{namespace="shop"}`,
		`offset{a="b"} > 1`:                      `offset{a="b",namespace="shop"} > 1`,
		`x offset 5m-y`:                          `x{namespace="shop"} offset 5m-y{namespace="shop"}`,
	} {
		got, err := Scope(in, ns)
		if err != nil || got != want {
			t.Errorf("Scope(%s)\n got %s, %v\nwant %s", in, got, err, want)
		}
	}
}

// A sign comes first in an offset's or an @'s number, or right after an
// exponent's e, and nowhere else: x offset 5m-y is a subtraction, so y is
// a selector of its own. A space after the sign is read past.
func TestSelectorsOffsetThenSubtraction(t *testing.T) {
	for expr, want := range map[string][]string{
		`x offset 5m-y`:                      {"x offset 5m", "y"},
		`x offset 5m+y`:                      {"x offset 5m", "y"},
		`x @ 5-y`:                            {"x @ 5", "y"},
		`x @ end()-y`:                        {"x @ end()", "y"},
		`x offset -5m-y`:                     {"x offset -5m", "y"},
		`x offset - 5m - y`:                  {"x offset -5m", "y"},
		`x offset - 5m`:                      {"x offset -5m"},
		"x offset -\n 5m":                    {"x offset -5m"},
		`x offset + 1h`:                      {"x offset +1h"},
		`x offset - 5m @ 10`:                 {"x offset -5m @ 10"},
		`x @ end() offset - 1h`:              {"x @ end() offset -1h"},
		`x @ 1e-3-y`:                         {"x @ 1e-3", "y"},
		`x @ end()offset 1h`:                 {"x @ end() offset 1h"},
		`offset{a="b"}`:                      {`offset{a="b"}`},
		`offset{a="b"} > 1`:                  {`offset{a="b"}`},
		`or{a="b"}`:                          {`or{a="b"}`},
		`x and {a="b"}`:                      {"x", `{a="b"}`},
		`x or and{a="b"}`:                    {"x", `and{a="b"}`},
		`x > bool {a="b"}`:                   {"x", `{a="b"}`},
		`x offset 5m`:                        {"x offset 5m"},
		`x{a="b"} offset 5m + offset{c="d"}`: {`x{a="b"} offset 5m`, `offset{c="d"}`},
		`x @ end( )`:                         {"x @ end()"},
		`x @ end( ) - y`:                     {"x @ end()", "y"},
		`x @ 1e+3 - y`:                       {"x @ 1e+3", "y"},
	} {
		got, err := Selectors(expr)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Selectors(%q) = %q, %v; want %q", expr, got, err, want)
		}
	}
}

// An alert rule that reads a recording rule that differs is listed as
// reading it, whatever names the expression has: the label lists of
// sum by (service.name) were never split, and a metric's name with a dot is
// one word. One that can't be read at all is listed as unreadable, not as
// reading nothing.
func TestInlineReadsDottedAndNonASCIINames(t *testing.T) {
	in := Inlining{Every: time.Minute}
	was := []Recording{{Record: "r:a", Expr: "rate(e[5m])"}}
	is := []Recording{{Record: "r:a", Expr: "rate(e[10m])"}}
	for name, c := range map[string]struct {
		rule    Rule
		was, is []Recording
		records []string
		why     string
	}{
		"by a dotted label":    {Rule{Name: "A", Expr: `sum by (service.name) (r:a) > 1`}, was, is, []string{"r:a"}, ""},
		"by a non-ASCII label": {Rule{Name: "A", Expr: `sum by (équipe) (r:a) > 1`}, was, is, []string{"r:a"}, ""},
		"on a dotted label":    {Rule{Name: "A", Expr: `r:a / on (service.name) group_left (b) up`}, was, is, []string{"r:a"}, ""},
		"offset then a read":   {Rule{Name: "A", Expr: `r:a offset 5m-up`}, was, is, []string{"r:a"}, ""},
		"a sign and a space":   {Rule{Name: "A", Expr: `r:a offset - 5m`}, was, is, []string{"r:a"}, ""},
		"through a recording rule that groups by a dotted label": {Rule{Name: "A", Expr: `mid > 5`},
			[]Recording{{Record: "r:a", Expr: "rate(e[5m])"}, {Record: "mid", Expr: "sum by (service.name) (r:a)"}}, is, []string{"mid", "r:a"}, ""},
		"unreadable": {Rule{Name: "A", Expr: `sum by (service.name) (r:a`}, was, is, nil, whyUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, reads := in.Recorded([]Rule{c.rule}, nil, nil, c.was, c.is)
			if len(reads) != 1 || reads[0].Why != c.why || !slices.Equal(reads[0].Records, c.records) {
				t.Fatalf("%+v", reads)
			}
		})
	}
}

// Prometheus's lexer takes an e or E after a hex number's first digit for an
// exponent's: 0x0e and 0x1E are no number to it. They aren't read, and 0x10,
// 0xe1, 0XFF and 0xabc still are.
func TestParsedExprHexWithAnExponent(t *testing.T) {
	for _, expr := range []string{`x > 0x0e`, `x > 0x1E`, `x > 0X0e`, `x > 0x1e5`, `x > 0x1ee`, `x > 0xfe`} {
		if got, ok := ParsedExpr(expr); ok {
			t.Errorf("ParsedExpr(%q) = %q, want it refused", expr, got)
		}
	}
	for _, expr := range []string{`x > 0x10`, `x > 0xe1`, `x > 0XFF`, `x > 0xabc`, `x > 0xE`, `x > 0x0`} {
		if _, ok := ParsedExpr(expr); !ok {
			t.Errorf("ParsedExpr(%q) is refused, want it read", expr)
		}
	}
}

// >/ and </ are Prometheus's operators that trim a histogram: neither is a
// comparison with a number, whichever side the number is on.
func TestBoundsTrimOperatorsAreNoComparison(t *testing.T) {
	for _, expr := range []string{`0 >/ x`, `0>/x`, `0 </ x`, `x >/ 5`, `x </ 5`, `5 </ x`} {
		if bs := (Rule{Expr: expr}).Bounds(); len(bs) != 0 {
			t.Errorf("Bounds of %q = %v, want none", expr, bs)
		}
	}
	if bs := (Rule{Expr: `0 > x`}).Bounds(); len(bs) != 1 || bs[0].Op != "<" {
		t.Errorf("Bounds of %q = %v, want < 0", `0 > x`, bs)
	}
}

// A Google Cloud Rules resource scopes each alert's selectors by its
// namespace, and a rule that groups by a dotted or non-ASCII label, or
// reads a metric with a dot, is read and scoped, not refused.
func TestParseGoogleRulesWithDottedNames(t *testing.T) {
	doc := "apiVersion: monitoring.googleapis.com/v1\nkind: Rules\nmetadata: {name: r, namespace: shop}\nspec:\n  groups:\n  - name: g\n    rules:\n" +
		"    - {alert: A, expr: 'sum by (service.name) (x) > 0'}\n" +
		"    - {alert: B, expr: 'sum by (équipe) (http.server.requests) > 0'}\n"
	rs, err := Parse([]byte(doc))
	if err != nil || len(rs) != 2 {
		t.Fatalf("%+v, %v", rs, err)
	}
	for i, want := range []string{`sum by (service.name) (x{namespace="shop"}) > 0`, `sum by (équipe) (http.server.requests{namespace="shop"}) > 0`} {
		if rs[i].Expr != want {
			t.Errorf("rule %d: %s, want %s", i, rs[i].Expr, want)
		}
	}
}

// The words that are an operator or a modifier after an operand and a
// metric's name anywhere else, as Prometheus reads them: after a number
// that ends in a dot, a name, a string or a ), ] or }, an operator; after
// an operator or an opening parenthesis, a name. A wide selector can't
// hide behind one.
func TestOperandWordsAreNamesWhereNoOperandPrecedes(t *testing.T) {
	for expr, want := range map[string][]string{
		`errors > 1. or {job=~".+"}`:                   {"errors", `{job=~".+"}`},
		`errors > 1. and {job=~".+"}`:                  {"errors", `{job=~".+"}`},
		`errors > 1. bitor {job=~".+"}`:                {"errors", `{job=~".+"}`},
		`sum by (a) (x > 1. or {b="c"})`:               {"x", `{b="c"}`},
		`and or {job=~".+"}`:                           {"and", `{job=~".+"}`},
		`or or {job=~".+"}`:                            {"or", `{job=~".+"}`},
		`bitand or {job=~".+"}`:                        {"bitand", `{job=~".+"}`},
		`x and or {a="b"}`:                             {"x", `or {a="b"}`},
		`smoothed > 5`:                                 {"smoothed"},
		`by > 1`:                                       {"by"},
		`without > 1`:                                  {"without"},
		`by anchored`:                                  {"by"},
		`sum(x) by (a) > by`:                           {"x", "by"},
		`errors > Inf or {job=~".+"}`:                  {"errors", `{job=~".+"}`},
		`errors > NaN or {job=~".+"}`:                  {"errors", `{job=~".+"}`},
		`sum(errors) by (job) or {job=~".+"}`:          {"errors", `{job=~".+"}`},
		`sum(errors) without (job) unless {job=~".+"}`: {"errors", `{job=~".+"}`},
		`by or {job=~".+"}`:                            {"by", `{job=~".+"}`},
		`sum(a) by (job) and sum(b) by (job)`:          {"a", "b"},
		`sum(a) by (job) or vector(0)`:                 {"a"},
		`a > Inf or b`:                                 {"a", "b"},
		`x * on (a) smoothed`:                          {"x", "smoothed"},
		`x > bool and or {job=~".+"}`:                  {"x", "and", `{job=~".+"}`},
		`x / ignoring (a) and`:                         {"x", "and"},
		`x * on (a) group_left (b) or`:                 {"x", "or"},
		`rate(smoothed[5m])`:                           {"smoothed"},
		`bitand > 5`:                                   {"bitand"},
		`anchored{a="b"}`:                              {`anchored{a="b"}`},
		`smoothed{a="b"}`:                              {`smoothed{a="b"}`},
		`sum by (smoothed) (x)`:                        {"x"},
		`x * on (bitor) y`:                             {"x", "y"},
		`rate(x[5m] smoothed) > smoothed`:              {"x", "smoothed"},
		`rate(x[5m] anchored offset 1h)`:               {"x offset 1h"},
		`smoothed offset 5m`:                           {"smoothed offset 5m"},
		`x offset 5m or y`:                             {"x offset 5m", "y"},
		`"a" or {b="c"}`:                               {`{b="c"}`},
	} {
		got, err := Selectors(expr)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Selectors(%q) = %q, %v; want %q", expr, got, err, want)
		}
	}
	ns := map[string]string{"namespace": "shop"}
	for in, want := range map[string]string{
		`smoothed > 5`:                                 `smoothed{namespace="shop"} > 5`,
		`by > 1`:                                       `by{namespace="shop"} > 1`,
		`sum(x) by (a) > without`:                      `sum(x{namespace="shop"}) by (a) > without{namespace="shop"}`,
		`sum(a) by (job) and sum(b) by (job)`:          `sum(a{namespace="shop"}) by (job) and sum(b{namespace="shop"}) by (job)`,
		`sum(a) by (job) or vector(0)`:                 `sum(a{namespace="shop"}) by (job) or vector(0)`,
		`a > Inf or b`:                                 `a{namespace="shop"} > Inf or b{namespace="shop"}`,
		`errors > Inf or {job=~".+"}`:                  `errors{namespace="shop"} > Inf or {job=~".+",namespace="shop"}`,
		`sum(errors) without (job) unless {job=~".+"}`: `sum(errors{namespace="shop"}) without (job) unless {job=~".+",namespace="shop"}`,
		`rate(smoothed[5m])`:                           `rate(smoothed{namespace="shop"}[5m])`,
		`bitand > 5`:                                   `bitand{namespace="shop"} > 5`,
		`sum by (smoothed) (x)`:                        `sum by (smoothed) (x{namespace="shop"})`,
		`errors > 1. or {job=~".+"}`:                   `errors{namespace="shop"} > 1. or {job=~".+",namespace="shop"}`,
		`and or {job=~".+"}`:                           `and{namespace="shop"} or {job=~".+",namespace="shop"}`,
		`x > 1 and smoothed`:                           `x{namespace="shop"} > 1 and smoothed{namespace="shop"}`,
	} {
		got, err := Scope(in, ns)
		if err != nil || got != want {
			t.Errorf("Scope(%s)\n got %s, %v\nwant %s", in, got, err, want)
		}
	}
}

// A recording rule named for one of those words is read by the alert that
// names it, and a wide selector after an operand is no name.
func TestInlineReadsRecordingRulesNamedForOperandWords(t *testing.T) {
	in := Inlining{Every: time.Minute}
	for _, name := range []string{"smoothed", "anchored", "bitand", "bitor", "bitxor"} {
		was := []Recording{{Record: name, Expr: "rate(e[5m])"}}
		is := []Recording{{Record: name, Expr: "rate(e[10m])"}}
		for _, expr := range []string{name + " > 5", `sum(` + name + `{job="a"})`} {
			_, _, _, reads := in.Recorded([]Rule{{Name: "A", Expr: expr}}, nil, nil, was, is)
			if len(reads) != 1 || !slices.Equal(reads[0].Records, []string{name}) || reads[0].Why != "" {
				t.Errorf("%s: %+v", expr, reads)
			}
			if len(reads) == 1 && reads[0].ByPattern {
				t.Errorf("%s: listed for a pattern of names: %+v", expr, reads)
			}
		}
	}
}

// The port refuses a range's anchored and smoothed, whatever the history
// (3.7's modifiers, no other history reads them), and takes a metric or a
// label that has the name.
func TestUnalikeAnchoredAndSmoothed(t *testing.T) {
	for _, expr := range []string{`by anchored`, `without smoothed`, `A offset 0y smoothed`, `x offset 5m anchored`, `A smoothed`, `x{a="b"} anchored`, `rate(x[5m] smoothed)`, `rate(x[5m] anchored)`, `rate(x[5m] smoothed offset 1h)`} {
		if Unalike(expr) == "" {
			t.Errorf("Unalike(%q) takes it", expr)
		}
	}
	for _, expr := range []string{`sum by (smoothed) (x)`, `x * on (a) smoothed`, `x * on (a) group_left (b) smoothed`, `sum(a) by (job) and sum(b) by (job)`, `a > Inf or b`, `smoothed > 5`, `rate(anchored[5m])`, `x * on (bitand) y`, `smoothed{a="b"}`} {
		if why := Unalike(expr); why != "" {
			t.Errorf("Unalike(%q) refuses it: %s", expr, why)
		}
	}
}

// and, or and unless are operators after an operand, and metrics' names
// first or after an operator: and +1_0 > (a) is a metric named and, plus
// 10, compared with a: no comparison with a number to hold to. After a
// number that ends in a dot, they are operators.
func TestBoundsSetWordsAreNamesBeforeAnOperand(t *testing.T) {
	if bs := (Rule{Expr: `x > 1. or y > 2`}).Bounds(); len(bs) != 2 {
		t.Errorf("Bounds of a number ending in a dot, then or: %+v", bs)
	}
	if bs := (Rule{Expr: `and +1_0 > (a)`}).Bounds(); len(bs) != 0 {
		t.Errorf("Bounds of and +1_0 > (a): %+v", bs)
	}
}
