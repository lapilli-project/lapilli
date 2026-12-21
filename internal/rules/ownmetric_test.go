package rules

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func metricText(ms []Metric) string {
	var out []string
	for _, m := range ms {
		s := m.Name
		for _, k := range slices.Sorted(maps.Keys(m.Eq)) {
			s += fmt.Sprintf(" %s=%q", k, m.Eq[k])
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func TestExprMetrics(t *testing.T) {
	for _, c := range []struct{ name, expr, want string }{
		{"bare", `up`, `up`},
		{"matchers", `http_requests_total{job="api", code=~"5..", env!="dev"}`, `http_requests_total job="api"`},
		{"name in braces", `{__name__="x", job="a"}`, `x job="a"`},
		{"regex name", `{__name__=~"x.*"}`, ``},
		{"no name", `{job="a"}`, ``},
		{"function", `sum(rate(errors_total{job="a"}[5m])) / sum(rate(requests_total{job="a"}[5m])) > 0.05`, `errors_total job="a"; requests_total job="a"`},
		{"subquery and offset", `max_over_time(rate(x[5m])[1h:1m] offset 1d) > 3`, `x`},
		{"label name that looks like a metric", `sum by (http_requests_total) (up) / on (foo_total) group_left (bar_total) count without (baz_total) (down)`, `up; down`},
		{"comment", "up # not_a_metric{job=\"x\"}\n+ down", `up; down`},
		{"each once", `x + x + x{job="a"}`, `x; x job="a"`},
		{"single quotes and backticks", "x{job='a', env=`b`}", `x env="b" job="a"`},
		{"does not read", `sum(`, ``},
	} {
		if got := metricText(ExprMetrics(c.expr)); got != c.want {
			t.Errorf("%s: %q reads %q, want %q", c.name, c.expr, got, c.want)
		}
	}
}

func TestShared(t *testing.T) {
	read := ExprMetrics
	for _, c := range []struct{ name, a, b, want string }{
		{"same name", `rate(x[5m]) > 1`, `x > 0`, `x`},
		{"another name", `x`, `y`, ``},
		{"one label, two values", `x{job="a"}`, `x{job="b"}`, ``},
		{"one label, one value", `x{job="a"}`, `x{job="a", env="p"}`, `x`},
		{"a label in one only", `x{job="a"}`, `x{env="p"}`, `x`},
		{"regex matcher does not tell them apart", `x{job=~"a"}`, `x{job=~"b"}`, `x`},
		{"regex against equality", `x{job=~"a"}`, `x{job="b"}`, `x`},
		{"not-equal does not tell them apart", `x{job!="a"}`, `x{job="a"}`, `x`},
		{"one of several", `x{job="a"} + y`, `y + z`, `y`},
		{"sorted, each once", `b + a + a`, `a + b + b`, `a,b`},
	} {
		if got := strings.Join(Shared(read(c.a), read(c.b)), ","); got != c.want {
			t.Errorf("%s: %q and %q share %q, want %q", c.name, c.a, c.b, got, c.want)
		}
	}
}

func TestReadsThroughRecordings(t *testing.T) {
	rec := func(record, expr string, labels map[string]string) Recording {
		return Recording{Record: record, Expr: expr, Labels: labels}
	}
	g := NewReads([]Recording{
		rec("job:errors:rate5m", `sum by (job) (rate(errors_total{job="a"}[5m]))`, nil),
		rec("job:ratio", `job:errors:rate5m / job:requests:rate5m`, nil),
		rec("job:requests:rate5m", `sum by (job) (rate(requests_total[5m]))`, nil),
		// A cycle.
		rec("loop:a", `loop:b`, nil),
		rec("loop:b", `loop:a + other_total`, nil),
		// Not read through.
		rec("logs:rate", `sum(rate({app="x"}[5m]))`, nil),
		{Record: "off:rec", Expr: `hidden_total`, Off: true},
		{Record: "grafana:rec", Expr: `hidden2_total`, From: RecordedGrafana},
	})
	for _, c := range []struct{ expr, want string }{
		{`job:errors:rate5m > 1`, `errors_total job="a"`},
		{`job:ratio > 0.1`, `errors_total job="a"; requests_total`},
		{`loop:a`, `loop:a; other_total`},
		{`off:rec`, `off:rec`},
		{`grafana:rec`, `grafana:rec`},
		{`unrecorded`, `unrecorded`},
		// A matcher on the recorded series is one on what it reads.
		{`job:requests:rate5m{env="p"}`, `requests_total env="p"`},
	} {
		if got := metricText(g.Expr(c.expr)); got != c.want {
			t.Errorf("%q reads %q, want %q", c.expr, got, c.want)
		}
	}
	// A recording the labels of which a matcher is on is the recorded
	// series' own label, not its source's.
	h := NewReads([]Recording{rec("job:x", `x`, map[string]string{"tier": "gold"})})
	if got := metricText(h.Expr(`job:x{tier="gold", job="a"}`)); got != `x job="a"` {
		t.Errorf("a label the recording sets: %q", got)
	}
	// Ten deep, and no deeper.
	var chain []Recording
	for i := 0; i < 12; i++ {
		chain = append(chain, rec(fmt.Sprintf("r%d", i), fmt.Sprintf("r%d", i+1), nil))
	}
	deep := NewReads(chain)
	if got := metricText(deep.Expr(`r0`)); got != `r10` {
		t.Errorf("a chain of twelve is followed to %q, want r10", got)
	}
	short := NewReads(chain[:3]) // r0 -> r1 -> r2 -> r3
	if got := metricText(short.Expr(`r0`)); got != `r3` {
		t.Errorf("a chain of three: %q", got)
	}
	var none *Reads
	if got := metricText(none.Expr(`r0 + x`)); got != `r0; x` {
		t.Errorf("no recording known: %q", got)
	}
	if NewReads(nil) != nil {
		t.Error("recordings none: not nil")
	}
}

func TestRuleMetrics(t *testing.T) {
	var g *Reads
	if got := metricText(g.Rule(Rule{Name: "A", Expr: `errors > 5`})); got != `errors` {
		t.Errorf("a Prometheus rule: %q", got)
	}
	// A condition over one of two queries: the other is read by no one.
	gr := &Graph{
		Queries: map[string]string{"A": `sum(rate(errors_total[5m]))`, "B": `sum(rate(requests_total[5m]))`, "L": `{app="x"}`, "S": `searched_total`, "O": `other_total`},
		Steps:   map[string]Step{"C": {Threshold: &Threshold{Input: "A", Type: "gt", A: 1}}},
		Cond:    "C",
		Asks:    map[string]Ask{"K": {Expr: `asked_total`}, "LK": {Expr: `logs_total`, Logs: true}},
		Aside:   map[string]string{"O": "loki"},
		Other:   map[string]string{"X": "loki"},
	}
	if got := metricText(g.Rule(Rule{Graph: gr})); got != `errors_total` {
		t.Errorf("a condition over one of two queries: %q", got)
	}
	gr.Steps["C"] = Step{Threshold: &Threshold{Input: "R"}}
	gr.Steps["R"] = Step{Reduce: &Reduce{Input: "A"}}
	if got := metricText(g.Rule(Rule{Graph: gr})); got != `errors_total` {
		t.Errorf("through a reduce: %q", got)
	}
	gr.Steps["C"] = Step{Classic: &Classic{}}
	// A condition on a query that is Aside, an ask that is logs, and one searched.
	gr.Cond = "O"
	delete(gr.Steps, "C")
	if got := metricText(g.Rule(Rule{Graph: gr})); got != `` {
		t.Errorf("a query beside the condition: %q", got)
	}
	gr.Cond = "K"
	if got := metricText(g.Rule(Rule{Graph: gr})); got != `asked_total` {
		t.Errorf("an ask: %q", got)
	}
	gr.Cond = "LK"
	if got := metricText(g.Rule(Rule{Graph: gr})); got != `` {
		t.Errorf("an ask of logs: %q", got)
	}
	for _, r := range []Rule{
		{Expr: `x`, Logs: LokiRuler},
		{Expr: `x`, Cloud: CloudDatadog},
		{Expr: `x`, Monitor: &Monitor{}},
		{Name: "unread", Unsupported: "no"},
		{Graph: &Graph{Logs: "uid", Queries: map[string]string{"A": `x`}, Cond: "A"}},
	} {
		if got := metricText(g.Rule(r)); got != `` {
			t.Errorf("%+v reads %q, want none", r, got)
		}
	}
}

// Recordings that say the same are one, so a rules history, which holds
// each once for every version, doesn't multiply what is followed.
func TestReadsOnceForRecordingsThatSayTheSame(t *testing.T) {
	var recs []Recording
	for v := 0; v < 4; v++ { // four versions
		for i := 0; i < 9; i++ {
			recs = append(recs, Recording{Record: fmt.Sprintf("r%d", i), Expr: fmt.Sprintf("r%d", i+1), Labels: map[string]string{"a": "b"}})
		}
	}
	g := NewReads(recs)
	ms, visits, ok := g.walk(ExprMetrics(`r0`))
	if !ok || metricText(ms) != `r9` || visits != 9 {
		t.Errorf("%q, %d visits, read in full %v: want r9 in 9", metricText(ms), visits, ok)
	}
}

// Recordings of one name that differ multiply as deep as they go: past the
// budget the call answers none, never a part; within it, all.
func TestReadsBudget(t *testing.T) {
	chain := func(width, depth int) *Reads {
		var recs []Recording
		for d := 0; d < depth; d++ {
			for w := 0; w < width; w++ {
				recs = append(recs, Recording{Record: fmt.Sprintf("r%d", d), Expr: fmt.Sprintf("r%d + pad%d_%d", d+1, d, w)})
			}
		}
		return NewReads(recs)
	}
	// 3 a level, 7 deep: 3^7 reads of the ends, well within.
	ms, visits, ok := chain(3, 7).walk(ExprMetrics(`r0`))
	if !ok || visits == 0 || visits > readBudget || len(ms) == 0 {
		t.Errorf("within: %d metrics, %d visits, %v", len(ms), visits, ok)
	}
	// 4 a level, 10 deep: 4^10 visits, far past it.
	ms, visits, ok = chain(4, 10).walk(ExprMetrics(`r0`))
	if ok || ms != nil || visits > readBudget+1 {
		t.Errorf("past it: %d metrics, %d visits, %v", len(ms), visits, ok)
	}
	if got := chain(4, 10).Expr(`r0 + x`); got != nil {
		t.Errorf("Expr past it: %v", metricText(got))
	}
	if got := chain(4, 10).Rule(Rule{Expr: `r0 + x`}); got != nil {
		t.Errorf("Rule past it: %v", metricText(got))
	}
}

// A cycle of recordings is followed once round, not as deep as the depth
// goes at each name: counted by what it visits.
func TestReadsCycleVisitsOnce(t *testing.T) {
	var recs []Recording
	for w := 0; w < 3; w++ {
		recs = append(recs,
			Recording{Record: "loop:a", Expr: fmt.Sprintf("loop:b + a%d", w)},
			Recording{Record: "loop:b", Expr: fmt.Sprintf("loop:a + b%d", w)})
	}
	ms, visits, ok := NewReads(recs).walk(ExprMetrics(`loop:a`))
	if !ok || visits > 20 || len(ms) == 0 {
		t.Errorf("%d metrics, %d visits, %v", len(ms), visits, ok)
	}
}

// The metrics a rule and a signal share, of the versions of a history: each
// rule by its own condition, of Prometheus or of Grafana, each version by its
// own recording rules, and of several versions what every one shares.
func TestOwnMetricFunc(t *testing.T) {
	graph := func(expr string) *Graph { return &Graph{Cond: "A", Queries: map[string]string{"A": expr}} }
	errs := NewReads([]Recording{{Record: "job:bad:rate5m", Expr: "rate(errors_total[5m])"}})
	slow := NewReads([]Recording{{Record: "job:bad:rate5m", Expr: "rate(slow_total[5m])"}})
	rs := []Rule{
		{Name: "Errors", Expr: "errors_total > 5"},
		{Name: "Disk", Expr: "disk_used > 5"},
		{Name: "ErrorsG", Graph: graph("errors_total > 5")},
		{Name: "DiskG", Graph: graph("disk_used > 5")},
		{Name: "Recorded", Expr: "job:bad:rate5m > 5"},
		{Name: "Logs", Expr: "errors_total > 5", Logs: "loki"},
	}
	signals := map[string]string{"errors": "errors_total > 1", "disk": "disk_used > 1"}
	want := func(when string, f func(rule, signal string) []string, all map[string]string) {
		t.Helper()
		for _, r := range rs {
			for _, sg := range []string{"errors", "disk", "gone"} {
				if got := strings.Join(f(r.Name, sg), " "); got != all[r.Name+" "+sg] {
					t.Errorf("%s: %s and %s share %q, want %q", when, r.Name, sg, got, all[r.Name+" "+sg])
				}
			}
		}
	}
	both := map[string]string{"Errors errors": "errors_total", "Disk disk": "disk_used", "ErrorsG errors": "errors_total", "DiskG disk": "disk_used", "Recorded errors": "errors_total"}
	want("one version", OwnMetricFunc([]OwnSet{{errs, rs}}, signals), both)
	want("two alike", OwnMetricFunc([]OwnSet{{errs, rs}, {errs, rs}}, signals), both)
	delete(both, "Recorded errors")
	want("recorded otherwise in one", OwnMetricFunc([]OwnSet{{errs, rs}, {slow, rs}}, signals), both)
	want("and the other way", OwnMetricFunc([]OwnSet{{slow, rs}, {errs, rs}}, signals), both)
	want("without the recordings", OwnMetricFunc([]OwnSet{{nil, rs}}, signals), both)
	if OwnMetricFunc(nil, signals) != nil || OwnMetricFunc([]OwnSet{{errs, rs}}, nil) != nil {
		t.Error("with no version, or no signal: a function")
	}
}
