package rules

import (
	"maps"
	"testing"
	"time"
)

// The fallback to the replay's steps (Graph.OnSteps) and the option
// (--grafana-points=false) ask the same: a direct reduce over a range query
// with an offset its step doesn't divide becomes an ask only on steps, and
// is given its scrape interval as the option's is.
func TestFallbackAsksWhatTheOptionAsks(t *testing.T) {
	doc := `apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: sf
        title: SF
        condition: C
        noDataState: OK
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 600, to: 0}, model: {expr: x, instant: false, interval: 7s, utcOffsetSec: 3600, intervalMs: 1000, maxDataPoints: 43200}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}}
`
	as := Replaying{Kinds: map[string]string{"gmp": "prometheus"}, ScrapeOf: func(string) time.Duration { return 15 * time.Second }}
	parse := func(off bool) Rule {
		rs, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		as.NoGrafanaPoints = off
		as.Apply(rs)
		return rs[0]
	}
	opt, fb := parse(true), parse(false)
	if len(opt.Scrapes) == 0 {
		t.Fatalf("the option's ask has no scrape interval: %v", opt.Scrapes)
	}
	fb.Graph = fb.Graph.OnSteps()
	if !maps.Equal(opt.Scrapes, fb.Scrapes) {
		t.Errorf("scrapes: option %v, fallback %v", opt.Scrapes, fb.Scrapes)
	}
	e1, ok1 := opt.Graph.Expr("D", opt.AskStep("D"))
	e2, ok2 := fb.Graph.Expr("D", fb.AskStep("D"))
	if e1 != e2 || ok1 != ok2 || opt.AskStep("D") != fb.AskStep("D") {
		t.Errorf("the ask: option %q at %s, fallback %q at %s", e1, opt.AskStep("D"), e2, fb.AskStep("D"))
	}
}
