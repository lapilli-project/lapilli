package rules

import (
	"strings"
	"testing"
)

func thresholdRule(t *testing.T, node, modelExtra, cond string) Rule {
	t.Helper()
	rs, err := Parse([]byte(`apiVersion: 1
groups:
  - name: g
    folder: f
    interval: 1m
    rules:
      - uid: q1
        title: Quotient
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, ` + node + `model: {expr: errors, instant: true` + modelExtra + `}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [5]}` + cond + `}]}
`))
	if err != nil || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	return rs[0]
}

// A graph differs from another by what Grafana's evaluation has from the
// nodes that the Graph folds away, not by its text.
func TestSameGraphSeesWhatFiresAlike(t *testing.T) {
	base := thresholdRule(t, "", "", "")
	if !SameGraph(base.Graph, thresholdRule(t, "", "", "").Graph) {
		t.Errorf("the same text read twice is not the same graph")
	}
	for name, other := range map[string]Rule{
		"unloadEvaluator": thresholdRule(t, "", "", `, unloadEvaluator: {type: lt, params: [1]}`),
		"hide":            thresholdRule(t, "", ", hide: true", ""),
		"range":           thresholdRule(t, "relativeTimeRange: {from: 600, to: 0}, ", "", ""),
	} {
		if SameGraph(base.Graph, other.Graph) {
			t.Errorf("a graph with another %s is the same graph", name)
		}
	}
}

// Math with a function is the same graph as itself read again: a function
// value is never equal to another by reflection.
func TestSameGraphMathFunction(t *testing.T) {
	for _, m := range []string{`$A * 2`, `abs($A) * 2`, `$A > 0/0`} {
		doc := mixedDoc(mixedLoki+mixedProm+`          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '`+m+`'}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`, "OK")
		a := readMixed(t, doc, nil)
		b := readMixed(t, doc, nil)
		if a.Unsupported != "" || !SameGraph(a.Graph, b.Graph) {
			t.Errorf("%s: one text read twice (unsupported %q) is not the same graph", m, a.Unsupported)
		}
	}
}

// A query on another data source with no model is read, not panicked on.
func TestParsedOtherDataSourceWithoutModel(t *testing.T) {
	doc := `apiVersion: 1
groups:
  - name: g
    rules:
      - uid: u
        title: T
        condition: C
        data:
          - {refId: A, datasourceUid: prom, model: {expr: up, instant: true}}
          - {refId: B, datasourceUid: elsewhere}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: lt, params: [1]}}]}
`
	rs, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	p, ok := rs[0].Parsed()
	if rs[0].Unsupported == "" && (!ok || !strings.Contains(p, `"B"`)) {
		t.Errorf("parsed %v %q", ok, p)
	}
	if rs[0].Unsupported != "" {
		t.Fatalf("unsupported %q: the case doesn't reach Parsed", rs[0].Unsupported)
	}
}

// A Loki query's hide is read by Grafana's evaluation, so it tells two graphs
// apart though the Graph keeps none.
func TestSameGraphLokiHide(t *testing.T) {
	doc := mixedDoc(mixedLoki, "OK") + `          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
	a := readMixed(t, doc, nil)
	b := readMixed(t, strings.Replace(doc, "queryType: instant}", "queryType: instant, hide: true}", 1), nil)
	if a.Unsupported != "" || b.Unsupported != "" {
		t.Fatalf("unsupported %q %q", a.Unsupported, b.Unsupported)
	}
	if SameGraph(a.Graph, b.Graph) {
		t.Errorf("a hidden and a shown Loki query are the same graph")
	}
}
