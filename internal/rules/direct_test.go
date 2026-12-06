package rules

import (
	"strings"
	"testing"
	"time"
)

// What a reduce straight over a range query is asked as, row by row of the
// table in docs/design/states.md (9): a window of 1m at a step of 5s over
// the query m, a replaceWithValue of 7. Strict sum, mean, count and last are
// the plain subquery, as they always were. test/parsediff runs each of these
// on Prometheus's engine against Grafana's reducers.
func TestDirectReducePromQL(t *testing.T) {
	pfn := map[string]string{"sum": "sum_over_time", "mean": "avg_over_time", "min": "min_over_time",
		"max": "max_over_time", "count": "count_over_time", "last": "last", "median": "quantile_over_time"}
	for _, c := range []struct{ fn, mode, want string }{
		{"sum", "", `sum_over_time((m)[1m4s999ms:5s])`},
		{"sum", "dropNN", `sum_over_time(((m) + 0 > -Inf < +Inf)[1m4s999ms:5s]) or count_over_time((m)[1m4s999ms:5s]) * 0`},
		{"sum", "replaceNN", `sum_over_time((((m) + 0 > -Inf < +Inf) or timestamp((m)) * 0 + 7)[1m4s999ms:5s])`},
		{"mean", "", `avg_over_time((m)[1m4s999ms:5s])`},
		{"mean", "dropNN", `avg_over_time(((m) + 0 > -Inf < +Inf)[1m4s999ms:5s]) or count_over_time((m)[1m4s999ms:5s]) * NaN`},
		{"mean", "replaceNN", `avg_over_time((((m) + 0 > -Inf < +Inf) or timestamp((m)) * 0 + 7)[1m4s999ms:5s])`},
		{"min", "", `min_over_time((m)[1m4s999ms:5s]) + 0 * (1 / min_over_time(((m) >= bool -Inf)[1m4s999ms:5s]) - 1)`},
		{"min", "dropNN", `min_over_time(((m) + 0 > -Inf < +Inf)[1m4s999ms:5s]) or count_over_time((m)[1m4s999ms:5s]) * NaN`},
		{"min", "replaceNN", `min_over_time((((m) + 0 > -Inf < +Inf) or timestamp((m)) * 0 + 7)[1m4s999ms:5s])`},
		{"max", "", `max_over_time((m)[1m4s999ms:5s]) + 0 * (1 / min_over_time(((m) >= bool -Inf)[1m4s999ms:5s]) - 1)`},
		{"max", "dropNN", `max_over_time(((m) + 0 > -Inf < +Inf)[1m4s999ms:5s]) or count_over_time((m)[1m4s999ms:5s]) * NaN`},
		{"max", "replaceNN", `max_over_time((((m) + 0 > -Inf < +Inf) or timestamp((m)) * 0 + 7)[1m4s999ms:5s])`},
		{"count", "", `count_over_time((m)[1m4s999ms:5s])`},
		{"count", "dropNN", `count_over_time(((m) + 0 > -Inf < +Inf)[1m4s999ms:5s]) or count_over_time((m)[1m4s999ms:5s]) * 0`},
		{"count", "replaceNN", `count_over_time((((m) + 0 > -Inf < +Inf) or timestamp((m)) * 0 + 7)[1m4s999ms:5s])`},
		{"median", "", `quantile_over_time(0.5, (m)[1m4s999ms:5s]) + 0 * (1 / min_over_time(((m) >= bool -Inf)[1m4s999ms:5s]) - 1)`},
		{"median", "dropNN", `quantile_over_time(0.5, ((m) + 0 > -Inf < +Inf)[1m4s999ms:5s]) or count_over_time((m)[1m4s999ms:5s]) * NaN`},
		{"median", "replaceNN", `quantile_over_time(0.5, (((m) + 0 > -Inf < +Inf) or timestamp((m)) * 0 + 7)[1m4s999ms:5s])`},
		{"last", "", `(m) or last_over_time((m)[1m4s999ms:5s])`},
		{"last", "dropNN", `((m) > -Inf < +Inf) or last_over_time(((m) > -Inf < +Inf)[1m4s999ms:5s]) or last_over_time((m)[1m4s999ms:5s])`},
		{"last", "replaceNN", `(m) or last_over_time((m)[1m4s999ms:5s])`},
	} {
		a := Ask{Fn: pfn[c.fn], Expr: "m", Window: time.Minute, Res: 5 * time.Second, Counts: c.fn == "sum" || c.fn == "count",
			Direct: true, Mode: c.mode, Replace: 7}
		if got := a.PromQL(0); got != c.want {
			t.Errorf("%s in mode %q:\n got %s\nwant %s", c.fn, c.mode, got, c.want)
		}
		// quantile_over_time takes the quantile first: no text leaves it out.
		if strings.Contains(a.PromQL(0), "quantile_over_time(") != (c.fn == "median") || strings.Contains(a.PromQL(0), "quantile_over_time(0.5, ") != (c.fn == "median") {
			t.Errorf("%s in mode %q: %s", c.fn, c.mode, a.PromQL(0))
		}
		// Not Direct (a classic condition's reducer, or a reduce as it was
		// asked): the plain subquery, whatever the mode says.
		a.Direct = false
		if got := a.PromQL(0); got == c.want && (c.mode != "" || c.fn == "min" || c.fn == "max") && !(c.fn == "last" && c.mode == "replaceNN") {
			t.Errorf("%s in mode %q asked as a direct one without being one", c.fn, c.mode)
		}
	}
}

// A reduce is read with its mode and number, from the rule, as a direct one,
// for each place it becomes an ask: a subquery of the query, and the one on
// a moved grid that falls back to one.
func TestDirectReduceRead(t *testing.T) {
	doc := func(settings, extra string) string {
		return `apiVersion: 1
groups:
  - name: g
    rules:
      - title: R
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false` + extra + `}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max` + settings + `}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`
	}
	for _, c := range []struct {
		name, settings, extra string
		mode                  string
		replace               float64
		want                  string
	}{
		{"strict", "", "", "", 0, `max_over_time((x)[3m500ms:1s]) + 0 * (1 / min_over_time(((x) >= bool -Inf)[3m500ms:1s]) - 1)`},
		{"dropNN", ", settings: {mode: dropNN}", "", "dropNN", 0, `max_over_time(((x) + 0 > -Inf < +Inf)[3m500ms:1s]) or count_over_time((x)[3m500ms:1s]) * NaN`},
		{"replaceNN", ", settings: {mode: replaceNN, replaceWithValue: -2.5}", "", "replaceNN", -2.5, `max_over_time((((x) + 0 > -Inf < +Inf) or timestamp((x)) * 0 + -2.5)[3m500ms:1s])`},
		// A step that doesn't divide the offset: worked out on the points,
		// and where that can't be (a replay on steps), the ask the same.
		{"folded", ", settings: {mode: dropNN}", `, utcOffsetSec: 1800, intervalMs: 7000`, "dropNN", 0, ""},
	} {
		rs, err := Parse([]byte(doc(c.settings, c.extra)))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%s: %+v %v", c.name, rs, err)
		}
		g := rs[0].Graph
		a, ok := g.Asks["B"]
		if c.want == "" {
			// On points: the fold is kept for the replay on steps.
			rd := g.Steps["B"].Reduce
			if ok || rd == nil || rd.Folded == nil {
				t.Fatalf("%s: ask %v, reduce %+v", c.name, ok, rd)
			}
			a = rd.Folded.Ask
		} else if !ok {
			t.Fatalf("%s: no ask", c.name)
		}
		if !a.Direct || a.Mode != c.mode || a.Replace != c.replace || a.Logs || a.Classic {
			t.Errorf("%s: %+v", c.name, a)
		}
		if c.want != "" {
			if got := a.PromQL(0); got != c.want {
				t.Errorf("%s: asked %s, want %s", c.name, got, c.want)
			}
			if g.Queries["B"] != c.want {
				t.Errorf("%s: its query %s", c.name, g.Queries["B"])
			}
		} else if rd := g.Steps["B"].Reduce; rd.Folded.Query != a.PromQL(0) {
			t.Errorf("%s: folded query %s, ask %s", c.name, rd.Folded.Query, a.PromQL(0))
		}
	}
	// A classic condition's reducers are asked as they were.
	if a := (Ask{Fn: "max_over_time", Expr: "x", Numbers: true, Window: time.Minute, Res: time.Second}); a.PromQL(0) != "max_over_time(((x) >= -Inf)[1m500ms:1s])" {
		t.Errorf("classic: %s", a.PromQL(0))
	}
}
