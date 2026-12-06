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
// (Graph.AtTheScrape) it is asked at the scrape interval again, as before
// 0.76, and a median stays at the query's step, which a mean's weighing is
// not; the fallback past a bound (Graph.OnSteps) leaves a mean at the step:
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
	// asks is the rule's ask, the same of the rule with the option
	// (Graph.OnSteps then AtTheScrape), and the same of the rule past a bound
	// (Graph.OnSteps alone), read as the replay reads one: the graph's Expr,
	// with the step Rule.AskStep gives.
	asks := func(d string, scrape time.Duration) (on, off, bound string) {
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
				// Worked out in Go on Grafana's points, which asks nothing
				// of this: the Folded ask is only what OnSteps falls back to
				// (read here for what it is, not as the replay asks it), so
				// the half of this test that means something for a moved
				// grid is the ask after OnSteps, not this one.
				return rd.Folded.Ask.PromQL(scrape)
			}
			e, ok := g.Expr(ref, scrape)
			if !ok {
				t.Fatalf("no ask %q", ref)
			}
			return e
		}
		return of(rs[0].Graph), of(rs[0].Graph.OnSteps().AtTheScrape()), of(rs[0].Graph.OnSteps())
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
			on, off, bound := asks(c.doc, scrape)
			// Past a bound the mean's ask isn't what passed it: it stays at
			// the query's step, as on points.
			if !strings.HasSuffix(rng(bound), ":"+c.step) || rng(bound) != rng(on) {
				t.Errorf("%s at scrape %s past a bound: a mean asked as %s, on points %s", c.name, scrape, bound, on)
			}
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
			if on, off, bound := asks(d, scrape); on != off || on != bound || !strings.HasSuffix(rng(on), ":1s") {
				t.Errorf("a median at scrape %s: %s, on steps %s, past a bound %s, want the same, at 1s", scrape, on, off, bound)
			}
		}
		// A max keeps the scrape interval either way.
		if on, off, _ := asks(doc("", red("max", "")), scrape); on != off {
			t.Errorf("a max at scrape %s: %s, on steps %s", scrape, on, off)
		}
	}
}

// The option's graph differs from the default's where a mean is asked (so a
// rule on points and the same with the option are not one form), and is the
// graph itself where none is. The text of a mean's query is the same either
// way (PromQL(0) asks at the step), so the option changes the ask alone.
func TestAtTheScrapeOfAMeanIsAnotherGraphOfAMaxTheSame(t *testing.T) {
	read := func(fn string, extra ...string) *Graph {
		rs, err := Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: R
        condition: B
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false` + strings.Join(extra, "") + `}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: ` + fn + `}}
`))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%v %+v", err, rs)
		}
		return rs[0].Graph
	}
	if g := read("max"); g.AtTheScrape() != g {
		t.Error("a max's graph isn't its own at the scrape")
	}
	g := read("mean")
	s := g.AtTheScrape()
	if s == g || !g.Asks["B"].Weighs || s.Asks["B"].Weighs || s.Queries["B"] != g.Queries["B"] {
		t.Errorf("a mean at the scrape: %+v, %+v", g.Asks["B"], s.Asks["B"])
	}
	if !g.Asks["B"].Weighs {
		t.Error("AtTheScrape changed the graph it was called on")
	}
	// On a moved grid the mean is worked out in Go, with the ask it falls
	// back to (Folded): at the scrape too, whichever way it is reached.
	m := read("mean", ", utcOffsetSec: 1800, intervalMs: 7000")
	if rd := m.Steps["B"].Reduce; rd == nil || rd.Folded == nil || !rd.Folded.Ask.Weighs {
		t.Fatalf("a moved grid's mean has no folded ask: %+v", m.Steps["B"])
	}
	if rd := m.AtTheScrape().Steps["B"].Reduce; rd == nil || rd.Folded == nil || rd.Folded.Ask.Weighs || !m.Steps["B"].Reduce.Folded.Ask.Weighs {
		t.Errorf("the folded ask at the scrape: %+v", rd)
	}
	// Past a bound (OnSteps) the ask is the same as on points, at the step.
	for _, c := range []*Graph{g, m} {
		if b := c.OnSteps(); !b.Asks["B"].Weighs {
			t.Errorf("past a bound, a mean's ask: %+v", b.Asks["B"])
		}
		if b := c.OnSteps().AtTheScrape(); b.Asks["B"].Weighs {
			t.Errorf("the option's mean's ask: %+v", b.Asks["B"])
		}
	}
}
