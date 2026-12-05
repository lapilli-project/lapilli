package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lapilli.dev/internal/rules"
)

const zzGrafana = `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: f
    interval: 1m
    rules:
      - uid: errs
        title: Errors
        condition: C
        for: 2m
        labels: {severity: page}
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: MODEL}
          - {refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: last}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [0]}}]}
`

// A Grafana rule changed in what only Exact tells (true to "true") is a new
// version of it: a held expectation is judged again.
func TestExpectationJudgedAgainWhenGrafanaRuleIsWrittenDifferently(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "expect.yaml")
	os.WriteFile(file, []byte("expectations:\n  - rule: Errors\n    catches: [{incident: INC-1, within: 10m}]\n"), 0o600)
	s, rulesDir := server(t, func(c *Config) { keepRecord(c); c.Expect = file })
	before := strings.Replace(zzGrafana, "MODEL", `{expr: "errors > 5", instant: true}`, 1)
	after := strings.Replace(zzGrafana, "MODEL", `{expr: "errors > 5", instant: "true"}`, 1)
	os.WriteFile(filepath.Join(rulesDir, "shop.yaml"), []byte(before), 0o644)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	expectReadTwice(t, s)
	checkAgain(t, s)
	c0 := checksOf(t, s, "Errors")["catches INC-1"]
	os.WriteFile(filepath.Join(rulesDir, "shop.yaml"), []byte(after), 0o644)
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	checkAgain(t, s)
	c1 := checksOf(t, s, "Errors")["catches INC-1"]
	if c0.Result != "met" || c1.Result == c0.Result {
		t.Errorf("a catch on a Grafana rule written differently is not judged again: %q, then %q", c0.Result, c1.Result)
	}
	before1, _ := rules.Parse([]byte(before))
	after1, _ := rules.Parse([]byte(after))
	if before1[0].Whole() != after1[0].Whole() || ruleKey(before1[0]) == ruleKey(after1[0]) || c1.Version != ruleKey(after1[0]) {
		t.Errorf("version of the check %q, keys %s and %s", c1.Version, ruleKey(before1[0]), ruleKey(after1[0]))
	}
}
