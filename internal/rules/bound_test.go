package rules

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/sse"
)

func TestBound(t *testing.T) {
	for _, c := range []struct {
		expr, value, op string
		n               float64
		ok              bool
		with            string // the expression with 0.5 for the number
	}{
		{"errors > 0.9", "errors", ">", 0.9, true, "errors > 0.5"},
		{`sum by (job) (rate(http_errors{code=~"5.."}[5m])) / sum by (job) (rate(http_requests[5m])) >= 0.05`,
			`sum by (job) (rate(http_errors{code=~"5.."}[5m])) / sum by (job) (rate(http_requests[5m]))`, ">=", 0.05, true,
			`sum by (job) (rate(http_errors{code=~"5.."}[5m])) / sum by (job) (rate(http_requests[5m])) >= 0.5`},
		{"0.9 < errors", "errors", ">", 0.9, true, "0.5 < errors"},
		{"up{job=\"a>b\"} <= 0", `up{job="a>b"}`, "<=", 0, true, `up{job="a>b"} <= 0.5`},
		{"free_bytes < 1e+09 # under a gigabyte", "free_bytes", "<", 1e9, true, "free_bytes < 0.5 # under a gigabyte"},
		{"x > -3", "x", ">", -3, true, "x > 0.5"},
		{"orders_total > 10", "orders_total", ">", 10, true, "orders_total > 0.5"},
		{"(errors > 0.9)", "errors", ">", 0.9, true, "(errors > 0.5)"},                     // a whole in brackets
		{"(errors > 0.9) * 2", "errors", ">", 0.9, true, "(errors > 0.5) * 2"},             // arithmetic over a filter
		{"errors > bool 0.9", "", "", 0, false, ""},                                        // returns every series
		{"errors > 0.9 and on() up", "errors", ">", 0.9, true, "errors > 0.5 and on() up"}, // a set operation
		{"errors > 0.9 unless maintenance", "errors", ">", 0.9, true, "errors > 0.5 unless maintenance"},
		{"errors > other", "", "", 0, false, ""}, // no number
		{"0 < errors < 1", "", "", 0, false, ""}, // two comparisons
		{"errors == 1", "", "", 0, false, ""},    // not above or below
		{"errors > Inf", "", "", 0, false, ""},
		{`absent(up{job="a"})`, "", "", 0, false, ""},
		{`errors > 0.9 or vector(0)`, "errors", ">", 0.9, true, "errors > 0.5 or vector(0)"},
		{"x > 0.9 # high\n + 1", "", "", 0, false, ""}, // the comment ends, the expression goes on
		{"0.9 # c\n + 0.1 < x", "", "", 0, false, ""},
		{"x > 0.9 # high\n# and more\n", "x", ">", 0.9, true, "x > 0.5 # high\n# and more\n"},
		{"x > 1e-310", "", "", 0, false, ""}, // too small to be a number to come near
		{"x > 0", "x", ">", 0, true, "x > 0.5"},
		{"(x > 1", "", "", 0, false, ""},
		{`x{a="b} > 1`, "", "", 0, false, ""},
	} {
		r := Rule{Name: "R", Expr: c.expr}
		bs := r.Bounds()
		ok := len(bs) == 1
		if ok != c.ok || ok && (bs[0].Op != c.op || bs[0].Value != c.n || comparisons(c.expr)[0].value != c.value) {
			t.Errorf("%s: %+v, want %v %s %v %q", c.expr, bs, c.ok, c.op, c.n, c.value)
			continue
		}
		if !ok {
			continue
		}
		if got := r.WithBound(bs[0], 0.5); got.Expr != c.with {
			t.Errorf("%s: with 0.5 %q, want %q", c.expr, got.Expr, c.with)
		}
		if v, ok := r.ValueOf(bs[0]); bs[0].Values && (!ok || v.Expr != r.WithBound(bs[0], bs[0].Furthest()).Expr) {
			t.Errorf("%s: value %v %q", c.expr, ok, v.Expr)
		}
	}
	// Not one of the rule's: the rule as it is.
	r := Rule{Name: "R", Expr: "x > 1"}
	if got := r.WithBound(Bound{Op: "<", Value: 1}, 2); got.Expr != r.Expr {
		t.Errorf("another's bound: %q", got.Expr)
	}
}

func TestBounds(t *testing.T) {
	type b struct {
		op     string
		n      float64
		of     string
		unless bool
		values bool
	}
	for _, c := range []struct {
		expr string
		want []b
		with string // the expression with the last number at 7
	}{
		{"rate(errors[5m]) > 0.05 and rate(requests[5m]) > 10",
			[]b{{">", 0.05, "rate(errors[5m])", false, true}, {">", 10, "rate(requests[5m])", false, false}},
			"rate(errors[5m]) > 0.05 and rate(requests[5m]) > 7"},
		{"errors > 0.9 unless on(job) requests < 10",
			[]b{{">", 0.9, "errors", false, true}, {"<", 10, "requests", true, false}},
			"errors > 0.9 unless on(job) requests < 7"},
		{"a > 1 or b < 2", []b{{">", 1, "a", false, false}, {"<", 2, "b", false, false}}, "a > 1 or b < 7"},
		{"(a > 1 and b > 2) unless (c < 3)",
			[]b{{">", 1, "a", false, true}, {">", 2, "b", false, false}, {"<", 3, "c", true, false}}, "(a > 1 and b > 2) unless (c < 7)"},
		{"a > 1 and b > 2 or c > 3", []b{{">", 1, "a", false, false}, {">", 2, "b", false, false}, {">", 3, "c", false, false}}, "a > 1 and b > 2 or c > 7"},
		// (x unless y > 5) and z > 1.
		{"x unless y > 5 and z > 1", []b{{">", 5, "y", true, false}, {">", 1, "z", false, false}}, "x unless y > 5 and z > 7"},
		// a unless (b unless c): c holding keeps b from keeping a quiet.
		{"a > 1 unless (b > 2 unless c > 3)", []b{{">", 1, "a", false, true}, {">", 2, "b", true, false}, {">", 3, "c", false, false}}, "a > 1 unless (b > 2 unless c > 7)"},
		{"a{job=\"x and y\"} > 1 # or so\n and b > 2", []b{{">", 1, `a{job="x and y"}`, false, true}, {">", 2, "b", false, false}}, "a{job=\"x and y\"} > 1 # or so\n and b > 7"},
		{"a > 1 AND IGNORING (instance) b > 2", []b{{">", 1, "a", false, true}, {">", 2, "b", false, false}}, "a > 1 AND IGNORING (instance) b > 7"},
		{"a > bool 1 and b > 2", []b{{">", 2, "b", false, false}}, "a > bool 1 and b > 7"},
		{"orders > 1 and ordered > 2", []b{{">", 1, "orders", false, true}, {">", 2, "ordered", false, false}}, "orders > 1 and ordered > 7"},
		{"sum by (job) (rate(a[5m]))\n  > 0.5\nand on (job)\n  sum by (job) (rate(b[5m])) > 100",
			[]b{{">", 0.5, "sum by (job) (rate(a[5m]))", false, true}, {">", 100, "sum by (job) (rate(b[5m]))", false, false}},
			"sum by (job) (rate(a[5m]))\n  > 0.5\nand on (job)\n  sum by (job) (rate(b[5m])) > 7"},
	} {
		r := Rule{Name: "R", Expr: c.expr}
		bs := r.Bounds()
		var got []b
		for i, x := range bs {
			if x.At != i {
				t.Errorf("%s: %d at %d", c.expr, i, x.At)
			}
			got = append(got, b{x.Op, x.Value, x.Of, x.Unless, x.Values})
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.expr, got, c.want)
			continue
		}
		if w := r.WithBound(bs[len(bs)-1], 7); w.Expr != c.with {
			t.Errorf("%s: with 7 %q, want %q", c.expr, w.Expr, c.with)
		}
	}
	// A long expression is cut short.
	long := Rule{Name: "R", Expr: "sum by (namespace, pod) (rate(container_cpu_usage_seconds_total[5m])) > 2 and up > 0.5"}
	if of := long.Bounds()[0].Of; of != "sum by (namespace, pod) (rate(container…" {
		t.Errorf("long: %q", of)
	}
}

func TestBoundGrafana(t *testing.T) {
	g := &Graph{Queries: map[string]string{"A": "latency"}, Cond: "C",
		Steps: map[string]Step{"C": {Threshold: &Threshold{Input: "A", Type: "gt", A: 0.9}}}}
	r := Rule{Name: "R", Graph: g, Digest: "d"}
	bs := r.Bounds()
	if len(bs) != 1 || bs[0] != (Bound{Op: ">", Value: 0.9, Values: true}) {
		t.Fatalf("threshold: %+v", bs)
	}
	if v, ok := r.ValueOf(bs[0]); !ok || v.Graph.Cond != "A" {
		t.Fatalf("threshold's value: %v %+v", ok, v.Graph)
	}
	w := r.WithBound(bs[0], 0.8)
	if w.Graph.Steps["C"].Threshold.A != 0.8 || g.Steps["C"].Threshold.A != 0.9 || w.Digest == r.Digest {
		t.Errorf("with 0.8: %+v, the rule's own %+v, digest %q", w.Graph.Steps["C"].Threshold, g.Steps["C"].Threshold, w.Digest)
	}
	// A number that isn't one.
	g.Steps["C"] = Step{Threshold: &Threshold{Input: "A", Type: "gt", A: math.NaN()}}
	if bs := r.Bounds(); len(bs) != 0 {
		t.Errorf("NaN is a bound: %+v", bs)
	}
	// A range has two numbers, each with the other end as it is.
	g.Steps["C"] = Step{Threshold: &Threshold{Input: "A", Type: "within_range", A: 10, B: 20}}
	bs = r.Bounds()
	if len(bs) != 2 || bs[0].Op != ">" || bs[0].Value != 10 || bs[0].Rest == nil || *bs[0].Rest != (Bound{Op: "<", Value: 20}) || bs[0].Either ||
		bs[1].Op != "<" || bs[1].Value != 20 || bs[1].At != 1 || *bs[1].Rest != (Bound{Op: ">", Value: 10}) {
		t.Fatalf("within: %+v", bs)
	}
	if !bs[0].Whole(8, 9) || bs[0].Whole(8, 21) || bs[0].Whole(10, 9) {
		t.Error("within, the lower end at 8")
	}
	if w := r.WithBound(bs[1], 24); w.Graph.Steps["C"].Threshold.B != 24 || w.Graph.Steps["C"].Threshold.A != 10 || w.Digest == r.WithBound(bs[0], 24).Digest {
		t.Errorf("within, the upper end at 24: %+v", w.Graph.Steps["C"].Threshold)
	}
	g.Steps["C"] = Step{Threshold: &Threshold{Input: "A", Type: "outside_range_included", A: 10, B: 20}}
	bs = r.Bounds()
	if len(bs) != 2 || bs[0].Op != "<=" || bs[1].Op != ">=" || !bs[0].Either || !bs[0].Whole(12, 25) || !bs[0].Whole(12, 11) || bs[0].Whole(12, 15) {
		t.Fatalf("outside: %+v", bs)
	}
	// One end of nothing: only the other.
	g.Steps["C"] = Step{Threshold: &Threshold{Input: "A", Type: "within_range", A: 0, B: 5}}
	if bs := slices.DeleteFunc(r.Bounds(), func(b Bound) bool { return b.Value == 0 }); len(bs) != 1 || bs[0].At != 1 {
		t.Errorf("from nothing: %+v", bs)
	}
	// A math expression comparing with a number.
	m, err := sse.ParseMath("80 >= $A")
	if err != nil {
		t.Fatal(err)
	}
	g.Steps["C"] = Step{Math: m}
	bs = r.Bounds()
	if len(bs) != 1 || bs[0] != (Bound{Op: "<=", Value: 80, Values: true}) {
		t.Fatalf("math: %+v", bs)
	}
	if v, ok := r.ValueOf(bs[0]); !ok || v.Graph.Steps["C"].Math == nil || len(v.Graph.Steps["C"].Math.Refs()) != 1 {
		t.Fatalf("math's value: %v", ok)
	}
	if bs := r.WithBound(bs[0], 90).Bounds(); bs[0].Value != 90 {
		t.Errorf("math with 90: %+v", bs)
	}
	if bs := r.Bounds(); bs[0].Value != 80 {
		t.Errorf("the rule's own changed: %+v", bs)
	}
}

func TestSteps(t *testing.T) {
	for _, c := range []struct {
		b           Bound
		first, last float64
		n           int
	}{
		{Bound{Op: ">", Value: 0.9}, 0.89, 0.72, 18},
		{Bound{Op: "<", Value: 100}, 110, 120, 2},
		{Bound{Op: "<", Value: 10, Unless: true}, 9, 8, 2}, // less of the exclusion
		{Bound{Op: ">", Value: 5, Unless: true}, 5.1, 6, 10},
		{Bound{Op: ">", Value: -3}, -3.1, -3.6, 6},
		{Bound{Op: ">=", Value: 0.955}, 0.95, 0.77, 19},
	} {
		s := c.b.Steps()
		if len(s) != c.n || s[0] != c.first || s[len(s)-1] != c.last || s[len(s)-1] != c.b.Furthest() {
			t.Errorf("%+v: %v", c.b, s)
		}
	}
}

func TestDurationsInRange(t *testing.T) {
	for _, doc := range []string{
		"groups: [{name: g, rules: [{alert: A, expr: x > 1, for: -5m}]}]",
		"groups: [{name: g, rules: [{alert: A, expr: x > 1, for: 99999999d}]}]",
		"groups: [{name: g, rules: [{alert: A, expr: x > 1, keep_firing_for: -1s}]}]",
		"groups: [{name: g, interval: -1m, rules: [{alert: A, expr: x > 1}]}]",
	} {
		if rs, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: read as %+v", doc, rs)
		}
	}
	// The rules API: nothing below nothing, nothing past a hundred years.
	rs, err := FromAPI([]byte(`{"status":"success","data":{"groups":[{"name":"g","interval":-60,"rules":[
		{"type":"alerting","name":"A","query":"x > 1","duration":-300,"keepFiringFor":1e300}]}]}}`))
	if err != nil || len(rs) != 1 || rs[0].For != 0 || rs[0].Interval != 0 || rs[0].KeepFiringFor != never {
		t.Errorf("from the API: %v %+v", err, rs)
	}
}

func TestBoundsEdges(t *testing.T) {
	// A comment between the operator and on(...).
	r := Rule{Name: "R", Expr: "a > 1 and # c\n on(job) b > 2"}
	if bs := r.Bounds(); len(bs) != 2 || bs[1].Of != "b" {
		t.Errorf("comment before on: %+v", bs)
	}
	// A number written up against a word keeps apart from it.
	r = Rule{Name: "R", Expr: "errors > 0.9 and+5 < delta"}
	bs := r.Bounds()
	if len(bs) != 2 {
		t.Fatalf("and+5: %+v", bs)
	}
	if got := r.WithBound(bs[1], 4).Expr; got != "errors > 0.9 and 4 < delta" {
		t.Errorf("and+5 at 4: %q", got)
	}
	// Deep, or long: read so far, and at once: a few passes over the text
	// at each level of brackets, to maxDepth, and nothing of one past
	// maxExpr (exprRead, counted, not timed).
	deep := strings.Repeat("(", 20000) + "latency > 0.95" + strings.Repeat(")", 20000)
	if bs, n := boundsRead(Rule{Name: "R", Expr: deep}); len(bs) != 0 || n != 0 {
		t.Errorf("deep: %+v, %d bytes read", bs, n)
	}
	nested := strings.Repeat("(", 30) + "latency > 0.95" + strings.Repeat(")", 30)
	if bs, n := boundsRead(Rule{Name: "R", Expr: nested}); len(bs) != 1 || n > readMost(nested, maxDepth) {
		t.Errorf("thirty deep: %+v, %d bytes read", bs, n)
	}
	many := strings.Repeat("up > 1 and ", 1400) + "up > 1"
	if bs, n := boundsRead(Rule{Name: "R", Expr: many}); len(bs) != 1401 || n > readMost(many, maxDepth) {
		t.Errorf("many: %d, %d bytes read, over %d", len(bs), n, readMost(many, maxDepth))
	}
	if bs := (Rule{Name: "R", Expr: strings.Repeat("up > 1 and ", 2000) + "up > 1"}).Bounds(); len(bs) != 0 {
		t.Errorf("past 16 KiB: %d", len(bs))
	}
}

// A math expression joining comparisons with && and ||, and classic
// conditions: each number is a bound of its own, named by what it
// compares.
func TestBoundGrafanaJoined(t *testing.T) {
	m, err := sse.ParseMath("$A > 0.9 && (10 > $B || $C <= 3)")
	if err != nil {
		t.Fatal(err)
	}
	g := &Graph{Queries: map[string]string{"A": "a", "B": "b", "C": "c"}, Cond: "M", Steps: map[string]Step{"M": {Math: m}}}
	r := Rule{Name: "R", Graph: g, Digest: "d"}
	bs := r.Bounds()
	if len(bs) != 3 || bs[0] != (Bound{Op: ">", Value: 0.9, Of: "$A", Values: true}) ||
		bs[1] != (Bound{Op: "<", Value: 10, At: 1, Of: "$B", Values: true}) || bs[2].Of != "$C" || bs[2].At != 2 {
		t.Fatalf("joined: %+v", bs)
	}
	// The value of $B where the rest lets it decide: all three are read.
	v, ok := r.ValueOf(bs[1])
	if !ok || v.Graph.Steps["M"].Math == nil || !slices.Contains(v.Graph.Steps["M"].Math.Refs(), "C") || g.Steps["M"].Math != m {
		t.Fatalf("value of $B: %v %+v", ok, v.Graph)
	}
	w := r.WithBound(bs[1], 12)
	if got := sse.Format(w.Graph.Steps["M"].Math); got != "$A > 0.9 && ($B < 12 || $C <= 3)" || w.Digest == r.Digest {
		t.Errorf("with 12: %s", got)
	}
	if got := sse.Format(g.Steps["M"].Math); got != "$A > 0.9 && (10 > $B || $C <= 3)" {
		t.Errorf("the rule's own changed: %s", got)
	}

	c := &Classic{Conds: []ClassicCond{
		{Query: "A", Reducer: "avg", Type: "gt", Params: []float64{5}},
		{Query: "B", Reducer: "max", Type: "within_range", Params: []float64{1, 10}, Op: "or"},
		{Query: "A", Reducer: "last", Type: "eq", Params: []float64{3}, Op: "and"},
		{Query: "A", Reducer: "count", Type: "lte", Params: []float64{7}, Op: "and"},
		{Query: "A", Reducer: "diff", Type: "no_value", Op: "and"},
		{Query: "Q", Instant: true, Reducer: "sum", Type: "lt", Params: []float64{2}, Op: "and"},
	}}
	g = &Graph{Cond: "C", Steps: map[string]Step{"C": {Classic: c}}}
	r = Rule{Name: "R", Graph: g, Digest: "d"}
	bs = r.Bounds()
	want := []Bound{
		{Op: ">", Value: 5, Of: "avg(A)", Values: true},
		{Op: ">", Value: 1, At: 1, Of: "max(B)", Rest: &Bound{Op: "<", Value: 10}},
		{Op: "<", Value: 10, At: 2, Of: "max(B)", Rest: &Bound{Op: ">", Value: 1}},
		{Op: "<=", Value: 7, At: 4, Of: "count(A)", Values: true},
		{Op: "<", Value: 2, At: 5, Of: "Q", Values: true},
	}
	if len(bs) != len(want) {
		t.Fatalf("classic: %+v", bs)
	}
	for i := range bs {
		if bs[i].Op != want[i].Op || bs[i].Value != want[i].Value || bs[i].At != want[i].At || bs[i].Of != want[i].Of ||
			bs[i].Values != want[i].Values || (bs[i].Rest == nil) != (want[i].Rest == nil) {
			t.Errorf("bound %d: %+v, want %+v", i, bs[i], want[i])
		}
	}
	if v, ok := r.ValueOf(bs[3]); !ok || v.Graph.Steps["C"].Classic.Of != 4 || c.Of != 0 {
		t.Errorf("value of count(A): %v %+v", ok, v.Graph.Steps["C"].Classic)
	}
	w = r.WithBound(bs[2], 12)
	if p := w.Graph.Steps["C"].Classic.Conds[1].Params; p[0] != 1 || p[1] != 12 || c.Conds[1].Params[1] != 10 || w.Digest == r.Digest {
		t.Errorf("with 12: %v, the rule's own %v", p, c.Conds[1].Params)
	}
	if p := r.WithBound(bs[4], 1).Graph.Steps["C"].Classic.Conds[5].Params; p[0] != 1 {
		t.Errorf("the instant one with 1: %v", p)
	}
	// A range written the other way round, as Grafana takes it too.
	c.Conds[1].Params = []float64{10, 1}
	if bs := r.Bounds(); bs[1].Value != 1 || bs[1].At != 2 || bs[1].Op != ">" || bs[2].Value != 10 || bs[2].At != 1 || bs[2].Op != "<" {
		t.Errorf("the other way round: %+v %+v", bs[1], bs[2])
	}
}

// A comparison beside something else in a condition, as $A > 5 && $B: one
// number, read by what it decides, and named by what it compares.
func TestBoundBesideOther(t *testing.T) {
	m, err := sse.ParseMath("$A > 5 && $B")
	if err != nil {
		t.Fatal(err)
	}
	r := Rule{Name: "R", Graph: &Graph{Queries: map[string]string{"A": "a", "B": "b"}, Cond: "C", Steps: map[string]Step{"C": {Math: m}}}}
	bs := r.Bounds()
	if len(bs) != 1 || !bs[0].Values || bs[0].Of != "$A" {
		t.Fatalf("bounds %+v", bs)
	}
	v, ok := r.ValueOf(bs[0])
	if !ok || !slices.Contains(v.Graph.Steps["C"].Math.Refs(), "B") {
		t.Errorf("value of $A: %v", ok)
	}
}

// A condition's bounds decide it when it holds only where they let it, so
// that each set further the way it holds less makes a condition that holds
// for no alert the rule's doesn't: one comparison, a range, comparisons
// joined by and (either side), or (both), unless (its left); in Grafana, a
// threshold, math of comparisons joined by && and ||, classic conditions
// every one of which compares. What beside them decides it whatever the
// numbers doesn't.
func TestBoundsDecide(t *testing.T) {
	for _, c := range []struct {
		expr string
		ok   bool
	}{
		{"errors > 5", true},
		{"x > 1 and x < 5", true},
		{"(x > 1) and (x < 5)", true},
		{"errors > 5 and latency > 0.5", true},
		{"up == 1 and errors > 5", true},
		{"errors > 5 and on(job) up == 1", true},
		{"errors > 5 or latency > 0.5", true},
		{"x < 1 or x > 5", true},
		{"(errors > 5 and up == 1) or latency > 0.5", true},
		{"errors > 5 unless requests < 10", true},
		{"errors > 5 unless on(job) maintenance == 1", true},
		{"errors > 5 and latency > 0.5 unless requests < 10", true},
		{"sum(errors > 1) > 5", true}, // a comparison inside is part of its value
		// What decides it whatever the numbers.
		{"errors > 5 or up == 0", false},
		{"up == 0 or errors > 5", false},
		{"up == 1 unless errors > 5", false},
		{"up == 1 and on() up", false},
		{"errors", false},
		{"errors > bool 5", false},
		{"errors > 5 or 1 < # c\n bool up", false}, // a value, its bool behind a comment
		{"errors > 5 or 1 < # c\n up", true},
		{"(errors > 5) * 2", true},
		{"errors > 1e-310 and x > 1", false}, // a number a float doesn't hold to the full, not among Bounds
		{"errors > 5 and", false},
		{"and errors > 5", false},
	} {
		r := Rule{Name: "R", Expr: c.expr}
		if got := r.BoundsDecide(); got != c.ok {
			t.Errorf("%s: %v, want %v", c.expr, got, c.ok)
		}
	}
	if (Rule{Expr: "errors > 5", Unsupported: Paused}).BoundsDecide() {
		t.Error("a rule not replayed")
	}
	// A Loki rule's bound behind a comment Loki reads and PromQL doesn't is
	// Loki's comment, not a bound; one PromQL reads too, a bound.
	for _, c := range []struct {
		expr string
		ok   bool
	}{
		{"sum(count_over_time({app=\"x\"} |= \"error\" [5m]))\n// > 10", false},
		{"sum(count_over_time({app=\"x\"} |= \"error\" [5m])) /* > 10 */ > 20", false},
		{"sum(count_over_time({app=\"x\"} |= \"error\" [5m])) # x\n > 10", true},
		{"sum(count_over_time({app=\"x\"} |= \"a//b\" [5m])) > 10", true},
	} {
		if got := (Rule{Name: "R", Expr: c.expr, Logs: LokiRuler}).BoundsDecide(); got != c.ok {
			t.Errorf("Loki %q: %v, want %v", c.expr, got, c.ok)
		}
	}

	graph := func(st Step) Rule {
		return Rule{Name: "R", Graph: &Graph{Queries: map[string]string{"A": "a", "B": "b"}, Cond: "C", Steps: map[string]Step{"C": st}}}
	}
	for _, typ := range []string{"gt", "within_range", "outside_range_included"} {
		if !graph(Step{Threshold: &Threshold{Input: "A", Type: typ, A: 1, B: 5}}).BoundsDecide() {
			t.Errorf("a threshold %s", typ)
		}
	}
	for _, c := range []struct {
		math string
		ok   bool
	}{
		{"$A > 5", true},
		{"$A > 5 && $B < 3", true},
		{"$A > 5 || $B < 3", true},
		{"$A > 5 && $B", true},
		{"$A > 5 || $B", false},
		{"!($A > 5)", true},
		{"($A > 5) * 2 > 1", true},
		{"$A", false},
	} {
		m, err := sse.ParseMath(c.math)
		if err != nil {
			t.Fatal(err)
		}
		if got := graph(Step{Math: m}).BoundsDecide(); got != c.ok {
			t.Errorf("math %s: %v, want %v", c.math, got, c.ok)
		}
	}
	classic := func(conds ...ClassicCond) Rule { return graph(Step{Classic: &Classic{Conds: conds}}) }
	gt := ClassicCond{Query: "A", Reducer: "avg", Type: "gt", Params: []float64{5}}
	within := ClassicCond{Query: "B", Reducer: "max", Type: "within_range", Params: []float64{1, 10}, Op: "or"}
	eq := ClassicCond{Query: "A", Reducer: "last", Type: "eq", Params: []float64{3}, Op: "and"}
	none := ClassicCond{Query: "A", Reducer: "diff", Type: "no_value", Op: "or"}
	if !classic(gt, within).BoundsDecide() || classic(gt, eq).BoundsDecide() || classic(gt, none).BoundsDecide() {
		t.Error("classic conditions")
	}
}

// What a bound compares is one value however it is bracketed, spaced or
// commented around: as Grafana's are written out afresh.
func TestCompares(t *testing.T) {
	r := Rule{Name: "R", Expr: "(x) > 1 and ( x  # the same\n) < 5 or rate(y[5m]) > 2"}
	bs := r.Bounds()
	if len(bs) != 3 {
		t.Fatalf("%+v", bs)
	}
	if a, b, c := r.Compares(bs[0]), r.Compares(bs[1]), r.Compares(bs[2]); a != "x" || b != "x" || c != "rate(y[5m])" {
		t.Errorf("%q %q %q", a, b, c)
	}
	if got := r.Compares(Bound{At: 9}); got != "" {
		t.Errorf("not the rule's: %q", got)
	}
}

// boundsRead is r's Bounds, and how many bytes of its expression reading
// them read (exprRead).
func boundsRead(r Rule) ([]Bound, int) {
	n := 0
	exprRead = func(k int) { n += k }
	defer func() { exprRead = nil }()
	bs := r.Bounds()
	return bs, n
}

// Arithmetic of many operands in brackets is read once an operand, not from
// its start at each.
func TestArithmeticBracketsReadLinearly(t *testing.T) {
	for _, expr := range []string{
		strings.Repeat("(up > 1) * ", 1000) + "(up > 1)",
		strings.Repeat("(up > 1) * on (job) ", 500) + "(up > 1)",
	} {
		n := 0
		exprRead = func(k int) { n += k }
		found := len(groups(expr))
		exprRead = nil
		if want := strings.Count(expr, "(up"); found != want || n > 2*len(expr) {
			t.Errorf("%.20s...: %d operands of %d, %d bytes read of %d", expr, found, want, n, len(expr))
		}
		r := Rule{Name: "R", Expr: expr}
		if _, n := boundsRead(r); n > readMost(expr, maxDepth) {
			t.Errorf("%.20s...: bounds read %d bytes, over %d", expr, n, readMost(expr, maxDepth))
		}
	}
}

// readMost is the most reading expr may read: a few passes over the text at
// each level of brackets, to depth levels.
func readMost(expr string, depth int) int { return 4 * (depth + 1) * len(expr) }

func TestSweep(t *testing.T) {
	for _, c := range []struct {
		b    Bound
		want []float64
	}{
		// Above 0.9 holds more lower: 18 steps down to 0.72, four picks
		// of them, and the same steps up.
		{Bound{Op: ">", Value: 0.9}, []float64{0.72, 0.76, 0.81, 0.85, 0.9, 0.95, 0.99, 1.04, 1.08}},
		// Below 100 holds more higher: 2 steps up to 120, two picks.
		{Bound{Op: "<", Value: 100}, []float64{120, 110, 100, 90, 80}},
		{Bound{Op: ">=", Value: 5}, []float64{4, 4.2, 4.5, 4.7, 5, 5.3, 5.5, 5.8, 6}},
		{Bound{Op: "<=", Value: 0.5}, []float64{0.6, 0.58, 0.55, 0.53, 0.5, 0.47, 0.45, 0.42, 0.4}},
		{Bound{Op: ">", Value: 0}, nil},
	} {
		got := c.b.Sweep()
		if len(got) != len(c.want) {
			t.Errorf("%+v: %v, want %v", c.b, got, c.want)
			continue
		}
		for i := range got {
			if math.Abs(got[i]-c.want[i]) > 1e-9 {
				t.Errorf("%+v: %v, want %v", c.b, got, c.want)
				break
			}
		}
		if len(got) > 0 && c.b.Value != 0 {
			// The furthest is among them, at the end that holds most.
			if f := c.b.Furthest(); math.Abs(got[0]-f) > 1e-9 {
				t.Errorf("%+v: starts at %v, want the furthest %v", c.b, got[0], f)
			}
		}
	}
}

// Past the largest number a float holds, the numbers a sweep tries are
// finite and none twice: a row of +Inf can't be written as JSON.
func TestSweepOfAHugeNumber(t *testing.T) {
	for _, b := range []Bound{
		{Op: ">", Value: 1.7e308}, {Op: "<", Value: 1.7e308}, {Op: ">", Value: 1.79e308}, {Op: "<=", Value: -1.7e308}, {Op: ">=", Value: 5e-324},
	} {
		got := b.Sweep()
		if len(got) == 0 {
			t.Errorf("%+v: no numbers", b)
		}
		for i, v := range got {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				t.Errorf("%+v: %v isn't finite", b, got)
			}
			if i > 0 && v == got[i-1] {
				t.Errorf("%+v: %v twice in %v", b, v, got)
			}
		}
	}
}

// A number whose round numbers a float can't hold (under 1e-300, down to
// the smallest it does) is no bound: no number is asked that is NaN.
func TestBoundsSkipTinyNumbers(t *testing.T) {
	for _, n := range []string{"3e-308", "2.2250738585072014e-308", "-3e-308", "1e-301"} {
		r := Rule{Name: "Tiny", Expr: "cond > " + n, For: time.Minute}
		if bs := r.Bounds(); len(bs) != 0 {
			t.Errorf("%s: bounds %+v", n, bs)
		}
	}
	for _, n := range []string{"1e-300", "0.5", "1e300"} {
		r := Rule{Name: "R", Expr: "cond > " + n, For: time.Minute}
		bs := r.Bounds()
		if len(bs) != 1 {
			t.Errorf("%s: bounds %+v", n, bs)
			continue
		}
		for _, v := range append(bs[0].Sweep(), bs[0].Stricter(), bs[0].Furthest()) {
			if math.IsNaN(v) {
				t.Errorf("%s: a NaN among its round numbers", n)
			}
		}
	}
}
