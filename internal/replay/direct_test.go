package replay

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// A reduce straight over a range query is asked in its mode
// (docs/design/states.md, 9, "A reduce straight over a range query, in its
// mode"): the answers below are what Prometheus gives for the PromQL it is
// asked (test/parsediff runs that on the engine), served by the text that
// asks it. Values and counts only.

// asksSeen is a history that keeps what it was asked.
type asksSeen struct {
	history
	mu   sync.Mutex
	seen map[string]int
}

func (h *asksSeen) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.mu.Lock()
	h.seen[expr]++
	h.mu.Unlock()
	return h.history.QueryRange(ctx, expr, start, end, step)
}

// directRule is a range query x over 3 minutes, reduced straight in a mode,
// over 5, with noDataState as given.
func directRule(t *testing.T, reducer, settings, noData string) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Direct
        condition: C
        noDataState: ` + noData + `
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: ` + reducer + settings + `}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [5]}}]}
`))
	if err != nil || len(rs) != 1 || rs[0].Graph == nil || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	if a := rs[0].Graph.Asks["R"]; !a.Direct {
		t.Fatalf("the reduce isn't asked as a direct one: %+v", a)
	}
	return rs[0]
}

func runDirect(t *testing.T, r rules.Rule, answer map[string]prom.Series) (string, map[string]int) {
	t.Helper()
	q, _ := r.Graph.Expr("R", r.AskStep("R"))
	h := &asksSeen{history: history{q: {answer["a"], answer["b"]}}, seen: map[string]int{}}
	_, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(7*time.Minute), time.Minute, 4)
	return jobSpans(fs), h.seen
}

// A dropNN max over a window of NaN alone is NaN in the answer, which is no
// value: NoData for that series alone, which noDataState Alerting fires and
// OK does not, while the series with a number under the threshold doesn't.
func TestDirectDropNNReadsNaNAsNone(t *testing.T) {
	n := math.NaN()
	a, b := map[string]string{"job": "a"}, map[string]string{"job": "b"}
	answer := map[string]prom.Series{"a": values(a, 1, 1, 1, 1, 1, 1, 1, 1), "b": values(b, 1, 1, 1, 1, 1, n, 1, 1)}
	r := directRule(t, "max", ", settings: {mode: dropNN}", "Alerting")
	got, seen := runDirect(t, r, answer)
	if got != "b:5-6" {
		t.Errorf("noDataState Alerting: %q, want b:5-6", got)
	}
	// The query for the reduce is asked, in its mode.
	q, _ := r.Graph.Expr("R", 0)
	if seen[q] == 0 {
		t.Errorf("asked %v, want the reduce's query: %s", seen, q)
	}
	for ask := range seen {
		if ask != q && !isProbe(ask) {
			t.Errorf("asked %q beside the reduce's query", ask)
		}
	}
	r = directRule(t, "max", ", settings: {mode: dropNN}", "OK")
	if got, _ := runDirect(t, r, answer); got != "" {
		t.Errorf("noDataState OK: %q, want none", got)
	}
}

func isProbe(expr string) bool { _, _, ok := probeOf(expr); return ok }

// A reduce in replaceNN mode puts its number in place of a NaN answer (a
// mean past the float range, where Prometheus gives NaN), so it can fire on
// that number: 9 over a threshold of 5, with noDataState OK, which a NaN
// alone would not.
func TestDirectReplaceNNReadsNaNAsItsNumber(t *testing.T) {
	n := math.NaN()
	a, b := map[string]string{"job": "a"}, map[string]string{"job": "b"}
	answer := map[string]prom.Series{"a": values(a, 1, 1, 1, 1, 1, 1, 1, 1), "b": values(b, 1, 1, 1, 1, 1, n, 1, 1)}
	r := directRule(t, "mean", ", settings: {mode: replaceNN, replaceWithValue: 9}", "OK")
	if got, _ := runDirect(t, r, answer); got != "b:5-6" {
		t.Errorf("replaceNN 9: %q, want b:5-6", got)
	}
	// A strict reduce keeps the NaN, which is no number to pass 5.
	r = directRule(t, "mean", "", "OK")
	if got, _ := runDirect(t, r, answer); got != "" {
		t.Errorf("strict: %q, want none", got)
	}
}

// A strict max over a window that holds a NaN is NaN in Grafana, and does
// not fire on the others: the series with a spike of 10 over 5 fires where
// the window is of numbers (minutes 1 to 2), and not in the stretch whose
// windows hold a NaN (minutes 3 to 5), where it fired before, the max of the
// rest. The answers are those of the PromQL the ask is: a NaN where the
// window holds one.
func TestDirectStrictMaxIsNaNOverANaN(t *testing.T) {
	n := math.NaN()
	a := map[string]string{"job": "a"}
	answer := map[string]prom.Series{"a": values(a, 0, 10, 10, n, n, n, 0, 0), "b": {Labels: map[string]string{"job": "b"}}}
	r := directRule(t, "max", "", "OK")
	q, _ := r.Graph.Expr("R", r.AskStep("R"))
	if want := `max_over_time((x)[3m500ms:1s]) + 0 * (1 / min_over_time(((x) >= bool -Inf)[3m500ms:1s]) - 1)`; q != want {
		t.Fatalf("asked %s, want %s", q, want)
	}
	got, _ := runDirect(t, r, answer)
	if got != "a:1-3" {
		t.Errorf("strict max: %q, want a:1-3", got)
	}
}

// Each row is one query to the history: a rule's plan and its run ask as
// many requests, of as many queries, as a strict sum over the same range
// query (whose PromQL this change leaves as it was), whatever the reducer and
// the mode.
func TestDirectIsOneQueryAMode(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(30 * time.Hour)
	count := func(r rules.Rule) (planned, sent int, exprs map[string]int) {
		prometheus := &tallied{mu: &sync.Mutex{}, by: map[string]int{}, asks: map[request]int{}}
		planned = Plan(prometheus, one([]rules.Rule{r}), from, to, time.Minute).Requests
		Run(context.Background(), prometheus, one([]rules.Rule{r}), from, to, time.Minute, 1)
		for _, n := range prometheus.by {
			sent += n
		}
		exprs = map[string]int{}
		for k, n := range prometheus.asks {
			exprs[k.expr] += n
		}
		return planned, sent, exprs
	}
	basePlan, baseSent, baseExprs := count(directRule(t, "sum", "", "OK"))
	if basePlan == 0 || basePlan != baseSent {
		t.Fatalf("a strict sum plans %d requests and sends %d", basePlan, baseSent)
	}
	for _, fn := range []string{"sum", "mean", "min", "max", "count", "last"} {
		for _, settings := range []string{"", ", settings: {mode: dropNN}", ", settings: {mode: replaceNN, replaceWithValue: 3}"} {
			r := directRule(t, fn, settings, "OK")
			planned, sent, exprs := count(r)
			q, _ := r.Graph.Expr("R", 0)
			if planned != basePlan || sent != baseSent || len(exprs) != len(baseExprs) || exprs[q] == 0 {
				t.Errorf("%s%s: plans %d requests, sends %d, of %d queries (a strict sum: %d, %d, %d)", fn, settings, planned, sent, len(exprs), basePlan, baseSent, len(baseExprs))
			}
		}
	}
}

// What a direct ask's answer is, as a value of the rule: a last answers its
// last point where none is a number (dropNN) or where it isn't one
// (replaceNN), so an infinity is read as a NaN is, none in the one mode and
// the number in the other; any other reducer's infinity is a sum past the
// float range, which Grafana keeps (MapOutput changes a NaN alone).
func TestDirectAnswerReadByKind(t *testing.T) {
	inf, nan := math.Inf(1), math.NaN()
	ask := func(fn, mode string) rules.Ask {
		return rules.Ask{Fn: fn, Direct: true, Mode: mode, Replace: 7}
	}
	for _, c := range []struct {
		name string
		a    rules.Ask
		in   float64
		none bool
		want float64
	}{
		{"dropNN last, NaN", ask("last", "dropNN"), nan, true, 0},
		{"dropNN last, +Inf", ask("last", "dropNN"), inf, true, 0},
		{"dropNN last, -Inf", ask("last", "dropNN"), -inf, true, 0},
		{"dropNN last, a number", ask("last", "dropNN"), 3, false, 3},
		{"dropNN sum, +Inf kept", ask("sum_over_time", "dropNN"), inf, false, inf},
		{"dropNN sum, NaN", ask("sum_over_time", "dropNN"), nan, true, 0},
		{"replaceNN last, NaN", ask("last", "replaceNN"), nan, false, 7},
		{"replaceNN last, +Inf", ask("last", "replaceNN"), inf, false, 7},
		{"replaceNN last, -Inf", ask("last", "replaceNN"), -inf, false, 7},
		{"replaceNN mean, +Inf kept", ask("avg_over_time", "replaceNN"), inf, false, inf},
		{"replaceNN mean, NaN", ask("avg_over_time", "replaceNN"), nan, false, 7},
		{"strict last, +Inf", ask("last", ""), inf, false, inf},
	} {
		got := answered(c.a, c.in)
		if sse.IsNone(got) != c.none || !c.none && got != c.want {
			t.Errorf("%s: %v (none %v), want %v (none %v)", c.name, got, sse.IsNone(got), c.want, c.none)
		}
	}
}
