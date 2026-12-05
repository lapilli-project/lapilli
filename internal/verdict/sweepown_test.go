package verdict

import (
	"testing"

	"lapilli.dev/internal/rules"
)

func grafanaThreshold(t *testing.T, node, expr, number string) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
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
	if err != nil || rs[0].Unsupported != "" {
		t.Fatalf("%v %q", err, rs[0].Unsupported)
	}
	return rs[0]
}

// A Grafana rule that differs from itself in its number alone is a sweep
// whatever its query's range or PromQL is: one range with a from and no to,
// and a PromQL that Lapilli's own parser doesn't read.
func TestSweepOfGrafanaRulesWithUnreadQueries(t *testing.T) {
	for _, c := range []struct{ node, expr string }{
		{"relativeTimeRange: {from: 600, to: 0}, ", "rate(x[5m])"},
		{"relativeTimeRange: {from: 600}, ", "rate(x[5m])"},
		{"relativeTimeRange: {from: 600, to: 0}, ", "rate(x[5m+1m])"},
	} {
		tuned, _ := Tunings([]rules.Rule{grafanaThreshold(t, c.node, c.expr, "5")}, []rules.Rule{grafanaThreshold(t, c.node, c.expr, "10")})
		if len(tuned) != 1 {
			t.Errorf("%s%s: threshold 5 to 10: %d sweeps, want 1", c.node, c.expr, len(tuned))
		}
	}
}
