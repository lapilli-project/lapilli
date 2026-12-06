package replay

import (
	"context"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// Two Loki data sources in one condition (docs/design/loki.md): each query is
// asked of its own data source, through Grafana's data source proxy by its
// uid. The stand-ins answer from each Loki by the uid the rule's history is
// asked for.

// twoLokisDoc is a rule whose condition reads Loki queries A (data source
// lk) and X (data source other), and, with prom, a Prometheus query B.
func twoLokisDoc(prom bool, math string) string {
	data := `          - {refId: A, datasourceUid: lk, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: loki, uid: lk}, expr: 'sum(count_over_time({app="shop"}[5m]))', queryType: instant}}
          - {refId: X, datasourceUid: other, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: loki, uid: other}, expr: 'sum(count_over_time({app="cart"}[5m]))', queryType: instant}}
`
	if prom {
		data += `          - {refId: B, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {datasource: {type: prometheus, uid: prom}, expr: 'sum(up)', instant: true}}
`
	}
	return `apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: two
        title: Two
        condition: C
        noDataState: OK
        data:
` + data + `          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '` + math + `'}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [2]}}]}}
`
}

func twoLokis(t *testing.T, doc string) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(doc))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %+v", err, rs)
	}
	rules.Replaying{Kinds: map[string]string{"lk": rules.KindLoki, "other": rules.KindLoki, "prom": "prometheus"}}.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Fatal(rs[0].Unsupported)
	}
	return rs[0]
}

// byUID is the Grafana Lokis' stand-ins, the one asked for by the data
// source's uid, as asideFor and historyFor ask them.
func byUID(lokis map[string]*points) func(rules.Rule) (History, error) {
	return func(r rules.Rule) (History, error) { return lokis[r.Logs], nil }
}

func constant(v float64) func(time.Time) (float64, bool) {
	return func(time.Time) (float64, bool) { return v, true }
}

// Each query is asked of its own Loki, and the condition reads both: A's 1
// and X's 2 are 3 together, which is over 2; neither is alone, nor 1 and 1.
func TestTwoLokisAreAskedEachOfItsOwn(t *testing.T) {
	r := twoLokis(t, twoLokisDoc(false, "$A + $X"))
	if r.Graph.Logs != "lk" || r.Graph.Aside["X"] != "other" {
		t.Fatalf("logs %q, aside %v", r.Graph.Logs, r.Graph.Aside)
	}
	for _, c := range []struct {
		name  string
		a, x  float64
		fires bool
	}{{"1 and 2", 1, 2, true}, {"1 and 1", 1, 1, false}, {"2 and 0", 2, 0, false}, {"0 and 3", 0, 3, true}} {
		lk := &points{name: "lk", v: constant(c.a)}
		other := &points{name: "other", v: constant(c.x)}
		h := WithLogs(history{}, byUID(map[string]*points{"lk": lk, "other": other}))
		ran, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(5*time.Minute), time.Minute, 1)
		if ran[0].Unsupported != "" {
			t.Fatalf("%s: %s", c.name, ran[0].Unsupported)
		}
		if (len(fs) > 0) != c.fires {
			t.Errorf("%s: firings %v, want some %v", c.name, spans(fs), c.fires)
		}
		for _, a := range lk.asked {
			if !strings.Contains(a, `app="shop"`) {
				t.Errorf("%s: lk asked %q", c.name, a)
			}
		}
		for _, a := range other.asked {
			if !strings.Contains(a, `app="cart"`) {
				t.Errorf("%s: other asked %q", c.name, a)
			}
		}
		if len(lk.asked) == 0 || len(other.asked) == 0 {
			t.Errorf("%s: lk asked %d, other %d", c.name, len(lk.asked), len(other.asked))
		}
	}
}

// With a Prometheus query too, the rule is on Prometheus and each Loki is
// asked beside it, by its uid.
func TestTwoLokisBesidePrometheus(t *testing.T) {
	r := twoLokis(t, twoLokisDoc(true, "$A + $X + $B"))
	if !r.Graph.Together || r.Graph.Aside["A"] != "lk" || r.Graph.Aside["X"] != "other" {
		t.Fatalf("together %v aside %v", r.Graph.Together, r.Graph.Aside)
	}
	prom := &points{name: "prom", v: constant(1)}
	lk := &points{name: "lk", v: constant(1)}
	other := &points{name: "other", v: constant(1)}
	h := WithLogs(prom, byUID(map[string]*points{"lk": lk, "other": other}))
	_, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(5*time.Minute), time.Minute, 1)
	// 1 + 1 + 1 is over 2, with a number from each of the three.
	if len(fs) == 0 {
		t.Error("no firing: 1 + 1 + 1 is over 2")
	}
	for _, p := range []*points{prom, lk, other} {
		if len(p.asked) == 0 {
			t.Errorf("%s was not asked", p.name)
		}
	}
	for _, a := range prom.asked {
		if strings.Contains(a, "count_over_time") {
			t.Errorf("Prometheus asked LogQL: %s", a)
		}
	}
}

// Plan counts the requests of each Loki as Run sends them.
func TestTwoLokisPlanIsRun(t *testing.T) {
	r := twoLokis(t, twoLokisDoc(false, "$A + $X"))
	lk := &points{name: "lk", v: constant(1)}
	other := &points{name: "other", v: constant(1)}
	h := WithLogs(history{}, byUID(map[string]*points{"lk": lk, "other": other}))
	to := t0.Add(3 * time.Hour)
	plan := Plan(h, one([]rules.Rule{r}), t0, to, time.Minute)
	Run(context.Background(), h, one([]rules.Rule{r}), t0, to, time.Minute, 1)
	if plan.Requests != len(lk.asked)+len(other.asked) || plan.By["grafana/lk"] != len(lk.asked) || plan.By["grafana/other"] != len(other.asked) {
		t.Errorf("Plan counts %+v, Run asked lk %d and other %d", plan, len(lk.asked), len(other.asked))
	}
	if plan.By["grafana/other"] == 0 || plan.By["grafana/lk"] == 0 {
		t.Errorf("Plan counts %+v: each Loki is asked", plan)
	}
}

// A paired reduce over a Prometheus query and two Loki queries pairs their
// points by time, each source asked of its own data source at its own step:
// 2 * 3 * 5 at every evaluation, plus the 1 of the condition.
func TestPairedReduceOverPrometheusAndTwoLokis(t *testing.T) {
	doc := `apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 10s
    rules:
      - uid: tri
        title: Tri
        condition: C
        noDataState: OK
        data:
          - {refId: A, datasourceUid: lk, relativeTimeRange: {from: 65, to: 0}, model: {datasource: {type: loki, uid: lk}, expr: 'sum(count_over_time({app="shop"}[30s]))', queryType: range, step: 10s}}
          - {refId: X, datasourceUid: other, relativeTimeRange: {from: 65, to: 0}, model: {datasource: {type: loki, uid: other}, expr: 'sum(count_over_time({app="cart"}[30s]))', queryType: range, step: 10s}}
          - {refId: B, datasourceUid: prom, relativeTimeRange: {from: 65, to: 0}, model: {datasource: {type: prometheus, uid: prom}, expr: 'vector(1)', queryType: range, interval: 15s, intervalMs: 1000, maxDataPoints: 43200}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A * $X * $B'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: M, reducer: count}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$D + 0'}}
`
	r := twoLokis(t, doc)
	pr, ok := r.Graph.PairedReduce()
	if !ok {
		t.Fatal("not a paired reduce")
	}
	srcs := pairedSourcesOf(r)
	if len(srcs) != 3 || srcs[0].side != "lk" || srcs[1].side != "" || srcs[2].side != "other" {
		t.Fatalf("%s: sources %+v", pr, srcs)
	}
	prom := &points{name: "prom", v: constant(5)}
	lk := &points{name: "lk", v: constant(2)}
	other := &points{name: "other", v: constant(3)}
	h := WithLogs(prom, byUID(map[string]*points{"lk": lk, "other": other}))
	from := t0.Add(time.Hour)
	got := pairedValues(t, h, r, from, from.Add(3*time.Minute), 10*time.Second)
	// The points all three have: the Lokis' every 10s and Prometheus's every
	// 15s meet every 30s, as sharedTimes says (the window is 65s).
	seen := 0
	for at, v := range got {
		seen++
		if want := float64(len(sharedTimes(at, 10, 15, 0, 65, 0))); v != want {
			t.Errorf("at %s: %v shared points, want %v", at.Format("15:04:05"), v, want)
		}
	}
	if seen != 19 {
		t.Errorf("%d evaluations, want 19", seen)
	}
	for _, p := range []*points{prom, lk, other} {
		if len(p.asked) == 0 {
			t.Errorf("%s was not asked", p.name)
		}
	}
	for _, a := range lk.asked {
		if !strings.Contains(a, `app="shop"`) || !strings.HasSuffix(a, " 10s") {
			t.Errorf("lk asked %q", a)
		}
	}
	for _, a := range other.asked {
		if !strings.Contains(a, `app="cart"`) || !strings.HasSuffix(a, " 10s") {
			t.Errorf("other asked %q", a)
		}
	}
	for _, a := range prom.asked {
		if !strings.HasSuffix(a, " 15s") {
			t.Errorf("Prometheus asked %q", a)
		}
	}
}
