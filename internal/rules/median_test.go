package rules

import (
	"strings"
	"testing"
	"time"
)

// A reduce expression with the reducer median is read (it was refused:
// reducer "median"), in each place a reduce is worked out: straight over a
// Prometheus range query (asked as quantile_over_time with its 0.5), on a
// moved grid (worked out on the points, and a subquery where that can't be),
// over math, and over a Loki range query. docs/design/states.md, 10.
func TestMedianReducerRead(t *testing.T) {
	doc := func(extra, mid, input string) string {
		return `apiVersion: 1
groups:
  - name: g
    rules:
      - title: R
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false` + extra + `}}
` + mid + `          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: ` + input + `, reducer: median, settings: {mode: dropNN}}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`
	}
	read := func(d string) Rule {
		t.Helper()
		rs, err := Parse([]byte(d))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%v %+v\n%s", err, rs, d)
		}
		return rs[0]
	}
	// Straight over a Prometheus range query.
	g := read(doc("", "", "A")).Graph
	a, ok := g.Asks["B"]
	want := `quantile_over_time(0.5, ((x) + 0 > -Inf < +Inf)[3m500ms:1s]) or count_over_time((x)[3m500ms:1s]) * NaN`
	if !ok || !a.Direct || a.Fn != "quantile_over_time" || a.Mode != "dropNN" || a.PromQL(0) != want || g.Queries["B"] != want {
		t.Errorf("straight: %+v %q", a, g.Queries["B"])
	}
	// On a moved grid: the reduce on the points, the ask kept to fall back to.
	g = read(doc(", utcOffsetSec: 1800, intervalMs: 7000", "", "A")).Graph
	rd := g.Steps["B"].Reduce
	if rd == nil || rd.Fn != "median" || rd.Folded == nil || rd.Folded.Ask.Fn != "quantile_over_time" || !strings.HasPrefix(rd.Folded.Query, "quantile_over_time(0.5, ") {
		t.Errorf("moved grid: %+v", rd)
	}
	// Over math: a reduce of a series in Go, by name.
	g = read(doc("", `          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A * 2'}}
`, "M")).Graph
	if rd := g.Steps["B"].Reduce; rd == nil || rd.Fn != "median" || rd.Input != "M" || rd.Mode != "dropNN" {
		t.Errorf("over math: %+v", g.Steps["B"])
	}
	if _, ok := g.Asks["B"]; ok {
		t.Error("over math: asked as a query")
	}
}

// Over a Loki range query the replay reduces the window's points itself, and
// the ask names Grafana's reducer.
func TestMedianReducerOverLoki(t *testing.T) {
	rng := strings.Replace(strings.Replace(mixedLoki, "queryType: instant}", "queryType: range}", 1), "from: 600, to: 0", "from: 120, to: 0", 1)
	doc := rng + `          - refId: R
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: median}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
	r := readMixed(t, mixedDoc(doc, "OK"), nil)
	if r.Unsupported != "" {
		t.Fatal(r.Unsupported)
	}
	if a := r.Graph.Asks["R"]; !a.Logs || a.Fn != "median" || a.Classic {
		t.Errorf("%+v", a)
	}
}

// A median is asked at the query's step, whatever the scrape interval: its
// middle counts each sample once for each of Grafana's points it was the
// newest at, which an ask at the scrape interval doesn't (a sample scraped
// each minute counts once, not sixty times). A max, min or avg keeps the
// scrape interval. Each place a median's ask is built: straight over a query
// in each mode, on a moved grid, and a classic condition's.
// docs/design/states.md, 2 and 10.
func TestMedianAskedAtTheQueryStepWhateverTheScrape(t *testing.T) {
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
	asks := func(d string, classic bool) (Ask, Ask) {
		t.Helper()
		rs, err := Parse([]byte(d))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%v %+v\n%s", err, rs, d)
		}
		g := rs[0].Graph
		if classic {
			a := g.Asks[g.Steps["B"].Classic.Conds[0].Value]
			return a, a
		}
		if rd := g.Steps["B"].Reduce; rd != nil && rd.Folded != nil {
			return rd.Folded.Ask, rd.Folded.Ask
		}
		return g.Asks["B"], g.Asks["B"]
	}
	for _, scrape := range []time.Duration{0, 15 * time.Second, time.Minute} {
		for _, c := range []struct {
			name, doc string
			classic   bool
			step      string
		}{
			{"strict", doc("", red("median", "")), false, "1s"},
			{"dropNN", doc("", red("median", "dropNN")), false, "1s"},
			{"replaceNN", doc("", red("median", "replaceNN")), false, "1s"},
			{"moved grid", doc(", utcOffsetSec: 1800, intervalMs: 7000", red("median", "dropNN")), false, "7s"},
			{"classic", doc("", classicOf("median")), true, "1s"},
		} {
			a, _ := asks(c.doc, c.classic)
			if got := a.PromQL(scrape); !strings.HasSuffix(strings.SplitN(got, "]", 2)[0], ":"+c.step) || !strings.Contains(got, "quantile_over_time(0.5, ") {
				t.Errorf("%s at scrape %s: a median asked as %s, want its step %s", c.name, scrape, got, c.step)
			}
		}
	}
	// A max, as before, keeps the scrape interval.
	a, _ := asks(doc("", red("max", "")), false)
	if got := a.PromQL(time.Minute); !strings.Contains(got, "[3m30s:1m]") {
		t.Errorf("a max at the scrape interval: %s", got)
	}
	if a, _ = asks(doc("", classicOf("max")), true); !strings.Contains(a.PromQL(time.Minute), ":1m]") {
		t.Errorf("a classic max at the scrape interval: %s", a.PromQL(time.Minute))
	}
}
