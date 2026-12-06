package replay

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// A mean is asked of the server at Grafana's step, every 1s, whatever the
// scrape interval (a reduce straight over a query in any mode, and a classic
// condition's avg); --grafana-points=false asks it at the scrape interval as
// before 0.76, and a median is asked at Grafana's step either way
// (docs/design/states.md, 2 and 11).
func TestMeanAskedAtGrafanasStepAndTheOptionAtTheScrape(t *testing.T) {
	doc := func(second string) string {
		return `apiVersion: 1
groups:
  - name: g
    rules:
      - title: Mean
        condition: C
        noDataState: OK
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false}}
          - ` + second + `
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`
	}
	reduce := func(fn, mode string) string {
		return `{refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: ` + fn + `, settings: {mode: "` + mode + `"}}}`
	}
	classicOf := `{refId: B, datasourceUid: __expr__, model: {type: classic_conditions, conditions: [{evaluator: {type: gt, params: [5]}, operator: {type: and}, query: {params: [A]}, reducer: {type: avg}}]}}`
	classicMedian := strings.Replace(classicOf, "type: avg", "type: median", 1)
	// Each ask the replay makes of the history is a subquery of the rule's
	// query: its step is what comes after the colon in the range. The ones
	// that tell which series have a point (count_over_time) are asked at
	// the scrape interval, and are left out: it is the reducer's own ask
	// that is looked at.
	steps := func(d string, off bool, fn string) map[string]bool {
		t.Helper()
		rs, err := rules.Parse([]byte(d))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%v %+v", err, rs)
		}
		rules.Replaying{Scrape: 15 * time.Second, NoGrafanaPoints: off}.Apply(rs)
		h := &asksSeen{history: history{}, seen: map[string]int{}}
		Run(context.Background(), h, one(rs), t0, t0.Add(5*time.Minute), time.Minute, 1)
		got := map[string]bool{}
		for q := range h.seen {
			if i := strings.LastIndex(q, "]"); i > 0 {
				if j := strings.LastIndex(q[:i], ":"); j > 0 && strings.Contains(q, fn+"(") {
					got[q[j+1:i]] = true
				}
			}
		}
		return got
	}
	for _, c := range []struct {
		name, doc, fn string
		on, off       string
	}{
		{"strict mean", doc(reduce("mean", "")), "avg_over_time", "1s", "15s"},
		{"dropNN mean", doc(reduce("mean", "dropNN")), "avg_over_time", "1s", "15s"},
		{"replaceNN mean", doc(reduce("mean", "replaceNN")), "avg_over_time", "1s", "15s"},
		{"classic avg", doc(classicOf), "avg_over_time", "1s", "15s"},
		{"strict median", doc(reduce("median", "")), "quantile_over_time", "1s", "1s"},
		{"classic median", doc(classicMedian), "quantile_over_time", "1s", "1s"},
		{"max", doc(reduce("max", "")), "max_over_time", "15s", "15s"},
	} {
		for _, o := range []struct {
			opt  string
			off  bool
			want string
		}{{"on points", false, c.on}, {"--grafana-points=false", true, c.off}} {
			got := steps(c.doc, o.off, c.fn)
			if len(got) != 1 || !got[o.want] {
				t.Errorf("%s, %s: asked at %v, want %s", c.name, o.opt, got, o.want)
			}
		}
	}
}

// seenHist records the expressions it is asked.
type seenHist struct {
	boundHist
	mu   sync.Mutex
	seen map[string]bool
}

func (h *seenHist) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.mu.Lock()
	h.seen[expr] = true
	h.mu.Unlock()
	return h.boundHist.QueryRange(ctx, expr, start, end, step)
}

// A rule past a bound is worked out on the replay's steps for the reduce
// that passed it, and a mean asked of the server beside it is still asked at
// Grafana's step (what passed the bound isn't the mean's ask); the option
// asks the mean at the scrape interval, in the same rule.
func TestMeanPastTheBoundStaysAtGrafanasStepAndTheOptionMovesIt(t *testing.T) {
	extra := `
          - {refId: B, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: x, instant: false}}
          - {refId: F, datasourceUid: __expr__, model: {type: reduce, expression: B, reducer: mean}}`
	doc := boundDoc(3000, "$A * 2", "max", extra, `{type: math, expression: '$D + $F > 0'}`)
	steps := func(as rules.Replaying) (map[string]bool, string) {
		t.Helper()
		as.Scrape = 15 * time.Second
		h := &seenHist{boundHist: boundHist{n: 40}, seen: map[string]bool{}}
		from := t0.Add(48 * time.Hour)
		ran, _ := Run(context.Background(), h, one([]rules.Rule{ruleOf(t, doc, as)}), from, from.Add(5*time.Minute), time.Minute, 1)
		if ran[0].Unsupported != "" {
			t.Fatalf("unsupported %q", ran[0].Unsupported)
		}
		got := map[string]bool{}
		for q := range h.seen {
			if i := strings.LastIndex(q, "]"); i > 0 && strings.HasPrefix(q, "avg_over_time(") {
				got[q[strings.LastIndex(q[:i], ":")+1:i]] = true
			}
		}
		return got, ran[0].OnSteps
	}
	if got, note := steps(rules.Replaying{}); note != rules.OnStepsBound || len(got) != 1 || !got["1s"] {
		t.Errorf("past the bound: mean asked at %v, on steps %q; want only 1s, with the note", got, note)
	}
	if got, note := steps(rules.Replaying{NoGrafanaPoints: true}); note != "" || len(got) != 1 || !got["15s"] {
		t.Errorf("by the option: mean asked at %v, on steps %q; want only 15s, no note", got, note)
	}
}
