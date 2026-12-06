package rules

import (
	"fmt"
	"testing"
	"time"
)

// A reduce over math or a threshold of one kind's range queries is worked
// out on Grafana's points (docs/design/loki.md); what a replay can't pair
// is left on the replay's steps, not refused.

func oneKindRule(t *testing.T, a, step, reduce string, as Replaying) Rule {
	return oneKindOf(t, a, step, "M", reduce, as)
}

func oneKindOf(t *testing.T, a, step, input, reduce string, as Replaying) Rule {
	t.Helper()
	doc := fmt.Sprintf(`apiVersion: 1
groups:
  - name: g
    interval: 1m
    rules:
      - title: One
        uid: one
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 3600, to: 0}, model: {expr: x, %s}}%s
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: %s, reducer: max%s}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0]}}]}}
`, a, step, input, reduce)
	rs, err := Parse([]byte(doc))
	if err != nil || len(rs) != 1 {
		t.Fatalf("%v %+v", err, rs)
	}
	as.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Fatal(rs[0].Unsupported)
	}
	return rs[0]
}

const mathM = "\n          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A * 2'}}"

func TestOneKindPairedSources(t *testing.T) {
	r := oneKindRule(t, "intervalMs: 1000", mathM, "", Replaying{})
	rd := r.Graph.Steps["D"].Reduce
	if rd == nil || !rd.OneKind || len(rd.Paired) != 1 {
		t.Fatalf("%+v", rd)
	}
	if p := rd.Paired[0]; p.Ref != "A" || p.Loki || p.Step != time.Second || p.Window != time.Hour {
		t.Errorf("%+v", p)
	}
	if _, ok := r.Graph.PairedReduce(); ok {
		t.Error("a reduce over one kind is not one over Prometheus and Loki together")
	}
	// The option: on the replay's steps, as before.
	r = oneKindRule(t, "intervalMs: 1000", mathM, "", Replaying{NoGrafanaPoints: true})
	if rd := r.Graph.Steps["D"].Reduce; rd == nil || rd.OneKind || len(rd.Paired) != 0 {
		t.Errorf("--grafana-points=false: %+v", rd)
	}
	// dropNN is worked out on the points like any mode: a series it empties
	// is a result of none.
	r = oneKindRule(t, "intervalMs: 1000", mathM, ", settings: {mode: dropNN}", Replaying{})
	if rd := r.Graph.Steps["D"].Reduce; rd == nil || !rd.OneKind || len(rd.Paired) != 1 {
		t.Errorf("dropNN: %+v", rd)
	}
	// Left on steps, not refused: a step under a second.
	for name, c := range map[string]struct{ q, settings string }{
		"500ms":  {"interval: 500ms", ""},
		"offset": {"intervalMs: 1000, utcOffsetSec: 0.5", ""},
	} {
		r := oneKindRule(t, c.q, mathM, c.settings, Replaying{})
		if rd := r.Graph.Steps["D"].Reduce; rd == nil || len(rd.Paired) != 0 {
			t.Errorf("%s: %+v", name, rd)
		}
	}
}

// The estimate counts a range query's points at its step, as Grafana's
// frame has them, however seldom the series is scraped.
func TestPointsAtTheStep(t *testing.T) {
	for _, c := range []struct {
		model string
		want  int
	}{{"intervalMs: 1000", 3601}, {"interval: 30s", 121}, {"intervalMs: 1000, maxDataPoints: 100", 121}} {
		r := oneKindRule(t, c.model, mathM, "", Replaying{Scrape: time.Minute})
		if got := r.Graph.Points["A"]; got != c.want {
			t.Errorf("%s: %d points, want %d", c.model, got, c.want)
		}
	}
}

// A reduce straight over a Prometheus range query is on Grafana's grid, which
// its utcOffsetSec moves, when its step doesn't divide the offset; else a
// subquery, whose grid is the epoch's. Either way it is a subquery again on
// the replay's steps. A reduce in dropNN mode is one too, as any mode is.
func TestDirectReduceOffset(t *testing.T) {
	if rd := oneKindOf(t, "interval: 7s, utcOffsetSec: 3600", "", "A", ", settings: {mode: dropNN}", Replaying{}).Graph.Steps["D"].Reduce; rd == nil || len(rd.Paired) != 1 || rd.Folded == nil {
		t.Errorf("dropNN: %+v", rd)
	}
	for _, c := range []struct {
		model  string
		points bool
	}{{"interval: 7s, utcOffsetSec: 3600", true}, {"interval: 15s, utcOffsetSec: 3600", false}, {"interval: 7s", false},
		{"interval: 500ms, utcOffsetSec: 3600", false}, {"interval: 7s, utcOffsetSec: 3600.5", false}} {
		r := oneKindOf(t, c.model, "", "A", "", Replaying{})
		rd := r.Graph.Steps["D"].Reduce
		if got := rd != nil && len(rd.Paired) == 1 && rd.Folded != nil; got != c.points {
			t.Errorf("%s: on points %v, want %v (%+v)", c.model, got, c.points, rd)
		}
		if (r.Graph.Asks["D"].Expr == "") != c.points {
			t.Errorf("%s: a subquery is asked %v, want %v", c.model, r.Graph.Asks["D"].Expr != "", !c.points)
		}
		off := oneKindOf(t, c.model, "", "A", "", Replaying{NoGrafanaPoints: true})
		if off.Graph.Steps["D"].Reduce != nil || off.Graph.Asks["D"].Expr == "" {
			t.Errorf("%s: option off: %+v", c.model, off.Graph.Steps["D"])
		}
	}
}
