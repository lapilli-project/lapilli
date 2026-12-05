package source

import (
	"testing"

	"lapilli.dev/internal/rules"
)

func grafanaWithModel(t *testing.T, model string) rules.Rule {
	t.Helper()
	got, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: errs
        title: Errors
        condition: C
        for: 5m
        data:
          - refId: A
            datasourceUid: prom
            relativeTimeRange: {from: 3600, to: 0}
            model: ` + model + `
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: min}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}
`))
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %d", err, len(got))
	}
	return got[0]
}

// A Grafana rule written differently is never taken for the same: fmt
// prints true and "true" alike, and does not quote a string that holds the
// next key.
func TestSplitTellsGrafanaRulesWrittenDifferently(t *testing.T) {
	const e = `sum(rate(errors_total[5m]))`
	for _, c := range [][2]string{
		{`{expr: "` + e + ` #", instant: true}`, `{expr: "` + e + ` # instant:true"}`},
		{`{expr: "` + e + `", instant: true}`, `{expr: "` + e + `", instant: "true"}`},
		{`{expr: "` + e + `", intervalMs: 60000}`, `{expr: "` + e + `", intervalMs: "60000"}`},
	} {
		b, a := grafanaWithModel(t, c[0]), grafanaWithModel(t, c[1])
		same, gone, came := Split([]rules.Rule{b}, []rules.Rule{a})
		if len(same) != 0 || len(gone) != 1 || len(came) != 1 {
			t.Errorf("%s -> %s: same %d, before %d, after %d; want it changed", c[0], c[1], len(same), len(gone), len(came))
		}
	}
	// The same rule, written the same, is the same, and its key is the
	// one it always had: nothing kept moves.
	b, a := grafanaWithModel(t, `{expr: "`+e+`", instant: true}`), grafanaWithModel(t, `{instant: true, expr: "`+e+`"}`)
	if same, _, _ := Split([]rules.Rule{b}, []rules.Rule{a}); len(same) != 1 {
		t.Errorf("the same rule, keys in another order, is not the same")
	}
	if b.Digest == "" || b.Key() != a.Key() {
		t.Errorf("a key moved: %q", b.Key())
	}
}
