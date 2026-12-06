package rules

import (
	"strings"
	"testing"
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
