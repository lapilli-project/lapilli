package rules

import (
	"strings"
	"testing"
	"time"
)

// A mean is asked at the query's step whatever the scrape interval: Grafana's
// mean weighs a sample by the seconds it was the newest, which an ask at the
// scrape interval (each sample once) doesn't. Each place a mean's ask is
// built: straight over a query in each mode, on a moved grid (a subquery
// where it falls back), and a classic condition's avg. With the option
// (Graph.OnSteps) it is asked at the scrape interval again, as before 0.76,
// and a median stays at the query's step, which a mean's weighing is not:
// docs/design/states.md, 2 and 11.
func TestMeanAskedAtTheQueryStepAndOnStepsAtTheScrape(t *testing.T) {
	doc := func(extra, reduce string) string {
		return `apiVersion: 1
groups:
  - name: g
    rules:
      - title: R
        condition: B
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false` + extra + `}}
          - {refId: B, datasourceUid: __expr__, model: ` + reduce + `}
`
	}
	red := func(fn, mode string) string {
		return `{type: reduce, expression: A, reducer: ` + fn + `, settings: {mode: "` + mode + `"}}`
	}
	classicOf := func(fn string) string {
		return `{type: classic_conditions, conditions: [{evaluator: {type: gt, params: [5]}, operator: {type: and}, query: {params: [A]}, reducer: {type: ` + fn + `}}]}`
	}
	// asks is the rule's ask, and the same of the rule on the replay's
	// steps (Graph.OnSteps), read as the replay reads one: the graph's
	// Expr, with the step Rule.AskStep gives.
	asks := func(d string, scrape time.Duration) (on, off string) {
		t.Helper()
		rs, err := Parse([]byte(d))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%v %+v\n%s", err, rs, d)
		}
		ref := "B"
		if c := rs[0].Graph.Steps["B"].Classic; c != nil {
			ref = c.Conds[0].Value
		}
		of := func(g *Graph) string {
			t.Helper()
			if rd := g.Steps[ref].Reduce; rd != nil && rd.Folded != nil {
				// Worked out on the points, with this to fall back to.
				return rd.Folded.Ask.PromQL(scrape)
			}
			e, ok := g.Expr(ref, scrape)
			if !ok {
				t.Fatalf("no ask %q", ref)
			}
			return e
		}
		return of(rs[0].Graph), of(rs[0].Graph.OnSteps())
	}
	rng := func(s string) string { return strings.SplitN(s, "]", 2)[0] }
	for _, scrape := range []time.Duration{0, 15 * time.Second, time.Minute} {
		for _, c := range []struct {
			name, doc, step string
		}{
			{"strict", doc("", red("mean", "")), "1s"},
			{"dropNN", doc("", red("mean", "dropNN")), "1s"},
			{"replaceNN", doc("", red("mean", "replaceNN")), "1s"},
			{"moved grid", doc(", utcOffsetSec: 1800, intervalMs: 7000", red("mean", "dropNN")), "7s"},
			{"own interval", doc(", interval: 5s", red("mean", "")), "5s"},
			{"classic", doc("", classicOf("avg")), "1s"},
		} {
			on, off := asks(c.doc, scrape)
			if !strings.HasSuffix(rng(on), ":"+c.step) || !strings.Contains(on, "avg_over_time(") {
				t.Errorf("%s at scrape %s: a mean asked as %s, want its step %s", c.name, scrape, on, c.step)
			}
			// On the replay's steps: the scrape interval where it is the
			// longer, and the query's step where it isn't, or isn't known.
			want := c.step
			if d, _ := time.ParseDuration(c.step); scrape > 0 && scrape >= d {
				want = map[time.Duration]string{15 * time.Second: "15s", time.Minute: "1m"}[scrape]
			}
			if !strings.HasSuffix(rng(off), ":"+want) || !strings.Contains(off, "avg_over_time(") {
				t.Errorf("%s at scrape %s on steps: a mean asked as %s, want step %s", c.name, scrape, off, want)
			}
			if scrape == 0 && on != off {
				t.Errorf("%s at no scrape interval: on points %s, on steps %s", c.name, on, off)
			}
		}
		// A median keeps the query's step with the option, at every scrape.
		for _, d := range []string{doc("", red("median", "")), doc("", red("median", "dropNN")), doc("", classicOf("median"))} {
			if on, off := asks(d, scrape); on != off || !strings.HasSuffix(rng(on), ":1s") {
				t.Errorf("a median at scrape %s: %s, on steps %s, want the same, at 1s", scrape, on, off)
			}
		}
		// A max keeps the scrape interval either way.
		if on, off := asks(doc("", red("max", "")), scrape); on != off {
			t.Errorf("a max at scrape %s: %s, on steps %s", scrape, on, off)
		}
	}
}

// The option's graph differs from the default's where a mean is asked (so a
// rule on points and the same on steps are not one form), and is the graph
// itself where none is.
func TestOnStepsOfAMeanIsAnotherGraphOfAMaxTheSame(t *testing.T) {
	read := func(fn string) *Graph {
		rs, err := Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: R
        condition: B
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: ` + fn + `}}
`))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%v %+v", err, rs)
		}
		return rs[0].Graph
	}
	if g := read("max"); g.OnSteps() != g {
		t.Error("a max's graph isn't its own on steps")
	}
	g := read("mean")
	s := g.OnSteps()
	if s == g || !g.Asks["B"].Weighs || s.Asks["B"].Weighs || s.Queries["B"] != s.Asks["B"].PromQL(0) {
		t.Errorf("a mean on steps: %+v, %+v", g.Asks["B"], s.Asks["B"])
	}
	// The default graph is left as it was.
	if !g.Asks["B"].Weighs {
		t.Error("OnSteps changed the graph it was called on")
	}
}
