package replay

import (
	"context"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
)

// A condition that reads Prometheus and Loki together: the rule is
// replayed on Prometheus with its Loki queries asked of the Loki, each at
// the same evaluation seconds (docs/design/loki.md).

const mixedCond = `apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: mx
        title: Together
        condition: C
        noDataState: NoData
        data:
          - {refId: A, datasourceUid: loki, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: loki, uid: loki}, expr: 'sum(count_over_time({app="shop"}[5m]))', queryType: instant}}
          - {refId: B, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: prometheus, uid: prom}, expr: 'sum(up)', instant: true}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`

func together(t *testing.T, doc string) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(doc))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %+v", err, rs)
	}
	rules.Replaying{Kinds: map[string]string{"loki": rules.KindLoki, "prom": "prometheus"}}.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Fatal(rs[0].Unsupported)
	}
	return rs[0]
}

func TestTogetherRouting(t *testing.T) {
	r := together(t, mixedCond)
	// Loki: 10 per minute; Prometheus: 2 up, but nothing at minutes 4 and 5.
	lokiP := &points{name: "loki", v: func(time.Time) (float64, bool) { return 10, true }}
	promP := &points{name: "prom", v: func(x time.Time) (float64, bool) {
		m := int(x.Sub(t0) / time.Minute)
		return 2, m != 4 && m != 5
	}}
	h := logsAt2(t, promP, lokiP)
	_, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(8*time.Minute), time.Minute, 1)
	for _, a := range promP.asked {
		if strings.Contains(a, "count_over_time") {
			t.Errorf("Prometheus asked LogQL: %s", a)
		}
	}
	for _, a := range lokiP.asked {
		if !strings.HasPrefix(a, "sum(count_over_time(") {
			t.Errorf("Loki asked PromQL: %s", a)
		}
	}
	if len(promP.asked) == 0 || len(lokiP.asked) == 0 {
		t.Fatalf("asked prom %d, loki %d", len(promP.asked), len(lokiP.asked))
	}
	// 10/2 = 5 > 3 fires, one series a side with unrelated labels pairing;
	// NoData where the Prometheus side is empty.
	got := spans(fs)
	if !strings.Contains(got, "0-5[]") || !strings.Contains(got, "4-6[datasource_uid=prom ref_id=B grafana_alertstate=nodata]") || !strings.Contains(got, "6-on[]") {
		t.Errorf("firings %s", got)
	}
}

// logsAt2 is logsAt for a rule whose own history is Prometheus.
func logsAt2(t *testing.T, promH, lokiH History) History {
	t.Helper()
	return WithLogs(promH, func(r rules.Rule) (History, error) { return lokiH, nil })
}

// A Loki condition with a Prometheus query beside it that returns nothing
// half the time: NoData for Prometheus's query, as in Grafana.
func TestTogetherBesideNoData(t *testing.T) {
	doc := strings.Replace(mixedCond, `'$A / $B'`, `'$A'`, 1)
	r := together(t, doc)
	lokiP := &points{name: "loki", v: func(time.Time) (float64, bool) { return 10, true }}
	promP := &points{name: "prom", v: func(x time.Time) (float64, bool) { return 1, int(x.Sub(t0)/time.Minute)%4 < 2 }}
	_, fs := Run(context.Background(), logsAt2(t, promP, lokiP), one([]rules.Rule{r}), t0, t0.Add(8*time.Minute), time.Minute, 1)
	got := spans(fs)
	if !strings.Contains(got, "2-4[datasource_uid=prom ref_id=B grafana_alertstate=nodata]") {
		t.Errorf("firings %s", got)
	}
}

// A classic condition over one query of each reads what the PromQL
// equivalent does.
func TestTogetherClassicAgrees(t *testing.T) {
	cl := strings.Replace(mixedCond, `          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`, `          - refId: C
            datasourceUid: __expr__
            model: {type: classic_conditions, conditions: [
              {evaluator: {type: gt, params: [5]}, operator: {type: and}, query: {params: [A]}, reducer: {type: last}},
              {evaluator: {type: gt, params: [0]}, operator: {type: and}, query: {params: [B]}, reducer: {type: last}}]}
`, 1)
	cl = strings.Replace(strings.Replace(cl, "queryType: instant}}", "queryType: range, intervalMs: 60000}}", 1), "instant: true", "queryType: range", 1)
	val := func(x time.Time) (float64, bool) { return float64(int(x.Sub(t0)/time.Minute) % 4 * 4), true }
	mk := func() (*points, *points) {
		return &points{name: "prom", v: func(x time.Time) (float64, bool) { return 1, true }}, &points{name: "loki", v: val}
	}
	pp, lp := mk()
	got := spans(runFirings(t, logsAt2(t, pp, lp), together(t, cl)))
	// The same condition, both queries PromQL on one history.
	both := &points{name: "x", v: val}
	eq := strings.Replace(strings.Replace(cl, "datasourceUid: loki", "datasourceUid: prom", 1), `{type: loki, uid: loki}`, `{type: prometheus, uid: prom}`, 1)
	want := spans(runFirings(t, both, together(t, eq)))
	// Minutes 2 and 3 of every four are over 5, and the Prometheus side is
	// on throughout, as the same condition reads on one history.
	if got != want || !strings.Contains(got, "2-4[]") {
		t.Errorf("firings %s, on one history %s", got, want)
	}
}

// A Loki range query whose window ends off its step's grid (to 7s before
// the evaluation, a step of 5s) is read at the same evaluations as the
// Prometheus query beside it. Each value is its point's seconds since t0:
// Loki's last point of an evaluation's window is the first on its 5s grid
// at or after the window's end (docs/design/loki.md), 5s before the
// evaluation, and the Prometheus answer is the evaluation's own, so the
// two differ by 5 at every evaluation they are read at alike.
func TestTogetherLateOffGrid(t *testing.T) {
	doc := strings.Replace(mixedCond,
		`relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: loki, uid: loki}, expr: 'sum(count_over_time({app="shop"}[5m]))', queryType: instant}}`,
		`relativeTimeRange: {from: 67, to: 7}, model: {datasource: {type: loki, uid: loki}, expr: 'sum(count_over_time({app="shop"}[5m]))', queryType: range, step: 5s}}`, 1)
	doc = strings.Replace(doc, `          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}`,
		`          - {refId: R, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: max}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$B - $R == 5'}}`, 1)
	doc = strings.Replace(doc, `params: [3]`, `params: [0]`, 1)
	r := together(t, doc)
	since := func(x time.Time) (float64, bool) { return x.Sub(t0).Seconds(), true }
	lokiP := &points{name: "loki", v: since}
	promP := &points{name: "prom", v: since}
	_, fs := Run(context.Background(), logsAt2(t, promP, lokiP), one([]rules.Rule{r}), t0, t0.Add(8*time.Minute), time.Minute, 1)
	if got := spans(fs); got != "0-on[]" {
		t.Errorf("firings %q, want one from the start on", got)
	}
	var fives bool
	for _, a := range lokiP.asked {
		fives = fives || strings.HasSuffix(a, " 5s")
	}
	if !fives {
		t.Errorf("Loki wasn't asked at its 5s step: %q", lokiP.asked)
	}
	for _, a := range promP.asked {
		if strings.Contains(a, "count_over_time") {
			t.Errorf("Prometheus asked LogQL: %s", a)
		}
	}
}

func runFirings(t *testing.T, h History, r rules.Rule) (fs []firing.Firing) {
	t.Helper()
	ran, f := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(12*time.Minute), time.Minute, 1)
	if ran[0].Unsupported != "" {
		t.Fatal(ran[0].Unsupported)
	}
	return f
}
