package replay

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// Math over two range queries is series math to Grafana: its estimate adds
// 40 bytes a point to each pair's labels and 500, and 88 a point more when
// both sides are series (docs/design/states.md, section 6). The reduce over this
// math is worked out on the points its range returns, which the estimate
// counts: the history here has one a minute, whatever step it is asked at,
// so an hour holds 61 of them, its ends both in.
func TestGrafanaSeriesMathEstimate(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    interval: 1m
    rules:
      - title: Quotient
        condition: C
        noDataState: OK
        execErrState: OK
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 3600, to: 0}, model: {expr: top}}
          - {refId: B, datasourceUid: gmp, relativeTimeRange: {from: 3600, to: 0}, model: {expr: bottom}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}
          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: max}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [0]}}]}
`))
	if err != nil || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	const n, points = 100, 61
	h := history{}
	labels := 0
	for i := 0; i < n; i++ {
		l := map[string]string{"pod": strconv.Itoa(i)}
		labels += len("pod") + len(l["pod"])
		h["top"] = append(h["top"], from(l, -120, 200))
		h["bottom"] = append(h["bottom"], from(l, -120, 200))
	}
	grafana := int64(labels + n*(500+(40+88)*points))
	for _, c := range []struct {
		limit int64
		errs  bool
	}{
		{grafana, false},
		{grafana - 1, true},
		{int64(labels+n*500) * 2, true}, // over the estimate without the points
		{0, false},
	} {
		ran, _ := Run(context.Background(), limited{h, c.limit}, one(rs), t0, t0.Add(30*time.Minute), time.Minute, 2)
		if got := ran[0].Errored != nil; got != c.errs {
			t.Errorf("limit %d (estimate %d): errored %+v, want error %v", c.limit, grafana, ran[0].Errored, c.errs)
		}
	}
}

// ctxCount is a context that is cancelled after it has been asked n times.
type ctxCount struct {
	context.Context
	asked, after atomic.Int64
}

func (c *ctxCount) Err() error {
	if c.asked.Add(1) > c.after.Load() {
		return context.Canceled
	}
	return nil
}

// A Grafana rule's condition looks at its context once an evaluation, so
// that a backtest that has timed out stops in its range, not at its end.
func TestGrafanaConditionStopsOnContext(t *testing.T) {
	pod := map[string]string{"pod": "a"}
	h := history{"top": {from(pod, 0, 200)}, "bottom": {from(pod, 0, 200)}}
	ctx := &ctxCount{Context: context.Background()}
	ctx.after.Store(5)
	_, err := Condition(ctx, h, pairDoc(t, "OK")[0], t0, t0.Add(150*time.Minute), time.Minute)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a condition over 150 evaluations, cancelled at the sixth look: %v", err)
	}
	if asked := ctx.asked.Load(); asked > 20 {
		t.Errorf("looked at its context %d times after it was cancelled", asked)
	}
}
