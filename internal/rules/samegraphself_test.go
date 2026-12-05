package rules

import "testing"

// grafanaQuotient is a Grafana rule on one PromQL query, read through a
// threshold, with the query's node as given (its relativeTimeRange, say).
func grafanaQuotient(t *testing.T, node, expr, number string) Rule {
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
        for: 5m
        data:
          - {refId: A, datasourceUid: gmp, ` + node + `model: {expr: '` + expr + `'}}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: last}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [` + number + `]}}]}
`))
	if err != nil || rs[0].Unsupported != "" || rs[0].Graph == nil {
		t.Fatalf("%v, unsupported %q", err, rs[0].Unsupported)
	}
	return rs[0]
}

// A rule is the same graph as itself read again, whatever its query's range
// has or its PromQL is, and a rule that differs in what it holds isn't.
func TestSameGraphIsAlwaysItself(t *testing.T) {
	for _, c := range []struct{ node, expr string }{
		{"relativeTimeRange: {from: 600, to: 0}, ", "rate(x[5m])"},
		{"relativeTimeRange: {from: 600}, ", "rate(x[5m])"},
		{"relativeTimeRange: {to: 0}, ", "rate(x[5m])"},
		{"relativeTimeRange: {}, ", "rate(x[5m])"},
		{"relativeTimeRange: {from: 600, to: 0}, ", "rate(x[5m+1m])"},
		{"", "rate(x[5m+1m])"},
	} {
		a, b := grafanaQuotient(t, c.node, c.expr, "5"), grafanaQuotient(t, c.node, c.expr, "5")
		if !SameGraph(a.Graph, b.Graph) {
			t.Errorf("%s%s: a rule read twice isn't the same graph", c.node, c.expr)
		}
		if SameGraph(a.Graph, grafanaQuotient(t, c.node, c.expr, "10").Graph) {
			t.Errorf("%s%s: a graph with another number is the same", c.node, c.expr)
		}
	}
	// What can't be read is told apart as written.
	a := grafanaQuotient(t, "", "rate(x[5m+1m])", "5")
	if SameGraph(a.Graph, grafanaQuotient(t, "", "rate(x[5m+2m])", "5").Graph) {
		t.Errorf("two PromQL texts Lapilli can't read, written differently, are the same graph")
	}
}

// A relativeTimeRange with a from and no to is read as Grafana reads it, a
// to of 0, and so is one the other way, and a node's range that holds
// something that isn't a number is still none.
func TestParsedRangeWithMissingBound(t *testing.T) {
	full := grafanaQuotient(t, "relativeTimeRange: {from: 600, to: 0}, ", "rate(x[5m])", "5")
	fromOnly := grafanaQuotient(t, "relativeTimeRange: {from: 600}, ", "rate(x[5m])", "5")
	pf, ok1 := full.Parsed()
	pg, ok2 := fromOnly.Parsed()
	if !ok1 || !ok2 || pf != pg {
		t.Errorf("a range with no to isn't one with a to of 0: %v %v\n%s\n%s", ok1, ok2, pf, pg)
	}
	if _, ok := grafanaQuotient(t, "relativeTimeRange: {}, ", "rate(x[5m])", "5").Parsed(); !ok {
		t.Errorf("a range with neither bound isn't read")
	}
}
