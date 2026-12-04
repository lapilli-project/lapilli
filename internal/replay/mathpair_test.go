package replay

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// pairDoc is a Grafana rule dividing two queries, alerting where the
// quotient is above 0.
func pairDoc(t *testing.T, execErr string) []rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Quotient
        condition: C
        noDataState: OK
        execErrState: ` + execErr + `
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: top, instant: true}}
          - {refId: B, datasourceUid: gmp, model: {expr: bottom, instant: true}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A / $B'}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [0]}}]}
`))
	if err != nil || rs[0].Graph == nil || rs[0].Graph.ExecErr != execErr {
		t.Fatalf("%+v %v", rs, err)
	}
	return rs
}

// from is a series with a value a minute from minute m on, for n of them.
func from(labels map[string]string, m, n int) prom.Series {
	s := prom.Series{Labels: labels}
	for i := m; i < m+n; i++ {
		s.Samples = append(s.Samples, prom.Sample{T: t0.Add(time.Duration(i) * time.Minute), V: 1})
	}
	return s
}

func span(fs []firing.Firing) string {
	var out []string
	firing.Sort(fs)
	for _, f := range fs {
		end := "on"
		if !f.End.IsZero() {
			end = strconv.Itoa(int(f.End.Sub(t0) / time.Minute))
		}
		out = append(out, fmt.Sprintf("%s %d-%s", f.Labels["pod"], int(f.Start.Sub(t0)/time.Minute), end))
	}
	return strings.Join(out, ", ")
}

// A pair of one series a side with nothing in common is made, with no
// labels, as Grafana makes it so that two data sources' series combine.
func TestGrafanaPairOfOneASide(t *testing.T) {
	rs := pairDoc(t, "Alerting")
	h := history{
		"top":    {from(map[string]string{"pod": "a"}, 0, 5)},
		"bottom": {from(map[string]string{"job": "x"}, 0, 5)},
	}
	ran, fs := Run(context.Background(), h, one(rs), t0, t0.Add(4*time.Minute), time.Minute, 2)
	if ran[0].Unsupported != "" || ran[0].Errored != nil {
		t.Fatalf("%+v", ran[0])
	}
	if got := span(fs); got != " 0-on" {
		t.Errorf("firings %q: the pair has no labels, and holds throughout", got)
	}
}

// A condition that gives two results of the same labels is Grafana's Error
// at each evaluation it does so, and the rule's execErrState says what that
// does.
func TestGrafanaRepeatedLabels(t *testing.T) {
	pod := map[string]string{"pod": "a"}
	// From minute 3 each query has a series with no labels too, which pairs
	// with the other's pod="a", repeating it.
	h := history{
		"top":    {from(pod, 0, 8), from(nil, 3, 5)},
		"bottom": {from(pod, 0, 8), from(nil, 3, 5)},
	}
	for execErr, want := range map[string]string{
		"Alerting": "a 0-on", // held alerting, then every alert moved to it
		"KeepLast": "a 0-on", // as it was
		"OK":       "a 0-3",  // resolved at the first
		"Error":    "a 0-4",  // missing, until stale
	} {
		ran, fs := Run(context.Background(), h, one(pairDoc(t, execErr)), t0, t0.Add(7*time.Minute), time.Minute, 2)
		if got := span(fs); got != want {
			t.Errorf("execErrState %s: firings %q, want %q", execErr, got, want)
		}
		e := ran[0].Errored
		if e == nil || e.Count != 5 || e.Why != `its condition gives two results labelled {pod="a"}` {
			t.Errorf("execErrState %s: errored %+v", execErr, e)
		}
	}
	// With none, an alert with no labels takes the result.
	none := history{
		"top":    {from(pod, 0, 8), from(nil, 0, 8)},
		"bottom": {from(pod, 0, 8), from(nil, 0, 8)},
	}
	_, fs := Run(context.Background(), none, one(pairDoc(t, "Alerting")), t0, t0.Add(7*time.Minute), time.Minute, 2)
	if got := span(fs); got != " 0-on" {
		t.Errorf("Alerting with no alerts: %q", got)
	}
	_, fs = Run(context.Background(), none, one(pairDoc(t, "OK")), t0, t0.Add(7*time.Minute), time.Minute, 2)
	if len(fs) != 0 {
		t.Errorf("OK with no alerts: %q", span(fs))
	}
}

// limited is a history that says its math limit, as a client does.
type limited struct {
	history
	limit int64
}

func (l limited) GrafanaMathLimit() int64 { return l.limit }

// A step past --grafana-math-limit is Grafana's Error, estimated from the
// labels' bytes and 500 a pair.
func TestGrafanaMathLimit(t *testing.T) {
	two := func(name string) []prom.Series {
		return []prom.Series{from(map[string]string{"pod": "a"}, 0, 4), from(map[string]string{"pod": "b"}, 0, 4)}
	}
	h := history{"top": two("top"), "bottom": two("bottom")}
	rs := pairDoc(t, "OK")
	run := func(limit int64) (string, *rules.Errored) {
		ran, fs := Run(context.Background(), limited{h, limit}, one(rs), t0, t0.Add(3*time.Minute), time.Minute, 2)
		return span(fs), ran[0].Errored
	}
	// Two pairs of 'pod' and 'a': 2 * (4 + 500) = 1008, past a limit under it.
	if got, e := run(1007); got != "" || e == nil || e.Count != 4 || !strings.Contains(e.Why, "--grafana-math-limit") {
		t.Errorf("past the limit: %q, %+v", got, e)
	}
	if got, e := run(1008); got != "a 0-on, b 0-on" || e != nil {
		t.Errorf("under the limit: %q, %+v", got, e)
	}
	if got, e := run(0); got != "a 0-on, b 0-on" || e != nil {
		t.Errorf("no limit: %q, %+v", got, e)
	}
}

// Grafana's frames carry a Prometheus series' __name__ among their labels,
// so its pairing and its check for repeats see it: two series that differ
// only by their names are two results, not an Error, and the alerts Lapilli
// writes leave the name out as they always have.
func TestGrafanaPairsByMetricName(t *testing.T) {
	run := func(h history) ([]rules.Rule, string) {
		ran, fs := Run(context.Background(), h, one(pairDoc(t, "Error")), t0, t0.Add(4*time.Minute), time.Minute, 2)
		if ran[0].Errored != nil || ran[0].Unsupported != "" {
			t.Fatalf("errored %+v, unsupported %q", ran[0].Errored, ran[0].Unsupported)
		}
		for _, f := range fs {
			if _, ok := f.Labels["__name__"]; ok {
				t.Errorf("the alert's labels hold the name: %v", f.Labels)
			}
		}
		return ran, span(fs)
	}
	named := func(name, pod string) prom.Series {
		return from(map[string]string{"__name__": name, "pod": pod}, 0, 5)
	}
	// Two series of one pod that differ by their names, against one with no
	// labels (what rate() gives): each pairs with it, and the two results
	// differ by name, so they aren't a repeat. They are two alerts, written
	// with the same labels: one firing.
	_, got := run(history{
		"top":    {named("orders_failed", "a"), named("orders_slow", "a")},
		"bottom": {from(nil, 0, 5)},
	})
	if got != "a 0-on" {
		t.Errorf("two names against none: %q", got)
	}
	// Equal sets pair by name too: each series meets its own.
	_, got = run(history{
		"top":    {named("orders_failed", "a"), named("orders_slow", "a")},
		"bottom": {named("orders_failed", "a"), named("orders_slow", "a")},
	})
	if got != "a 0-on" {
		t.Errorf("each with its own: %q", got)
	}
	// Raw selectors of two metrics, several series each, pair nothing, as
	// Grafana's: as many labels that differ never pair.
	_, got = run(history{
		"top":    {named("orders_failed", "a"), named("orders_failed", "b")},
		"bottom": {named("orders_slow", "a"), named("orders_slow", "b")},
	})
	if got != "" {
		t.Errorf("two metrics, two series each: %q", got)
	}
	// Except one a side, which pair anyway, with no labels.
	_, got = run(history{
		"top":    {named("orders_failed", "a")},
		"bottom": {named("orders_slow", "a")},
	})
	if got != " 0-on" {
		t.Errorf("one a side: %q", got)
	}
	// A series with a name against one without (rate): its labels contain
	// the other's, so they pair, with the bigger's.
	_, got = run(history{
		"top":    {named("orders_failed", "a"), named("orders_failed", "b")},
		"bottom": {from(map[string]string{"pod": "a"}, 0, 5)},
	})
	if got != "a 0-on" {
		t.Errorf("a name against none: %q", got)
	}
}

// Two series of one instance that differ by their names, under a threshold
// that one of them passes: Grafana's state cache tells their alerts apart by
// the name, so the one above fires whatever order they come in, and its
// alert's labels leave the name out (as Lapilli's always have).
func TestGrafanaAlertsToldApartByName(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Named
        condition: B
        noDataState: OK
        execErrState: Error
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: names, instant: true}}
          - refId: B
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [5]}}]}
`))
	if err != nil {
		t.Fatal(err)
	}
	valued := func(name string, v float64) prom.Series {
		s := from(map[string]string{"__name__": name, "instance": "localhost:9090", "job": "self"}, 0, 5)
		for i := range s.Samples {
			s.Samples[i].V = v
		}
		return s
	}
	for _, order := range [][2]string{{"queue_capacity", "ready"}, {"ready", "queue_capacity"}} {
		value := map[string]float64{"queue_capacity": 10000, "ready": 1}
		h := history{"names": {valued(order[0], value[order[0]]), valued(order[1], value[order[1]])}}
		ran, fs := Run(context.Background(), h, one(rs), t0, t0.Add(4*time.Minute), time.Minute, 2)
		if ran[0].Errored != nil || ran[0].Unsupported != "" {
			t.Fatalf("%v: errored %+v, unsupported %q", order, ran[0].Errored, ran[0].Unsupported)
		}
		if len(fs) != 1 {
			t.Fatalf("%v: %d firings, want the one above: %+v", order, len(fs), fs)
		}
		if _, ok := fs[0].Labels["__name__"]; ok || fs[0].Labels["instance"] != "localhost:9090" {
			t.Errorf("%v: the alert's labels: %v", order, fs[0].Labels)
		}
	}
}

// Two alerts that differ only by the metric's name are written with the same
// labels, so their samples meet in one series: the one whose name sorts first
// fires later here, and the series is still read in time order, two firings.
func TestGrafanaAlertsWrittenAlikeInTimeOrder(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Named
        condition: B
        noDataState: OK
        execErrState: Error
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: names, instant: true}}
          - refId: B
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [5]}}]}
`))
	if err != nil {
		t.Fatal(err)
	}
	valued := func(name string, vs ...float64) prom.Series {
		s := from(map[string]string{"__name__": name, "pod": "a"}, 0, len(vs))
		for i := range s.Samples {
			s.Samples[i].V = vs[i]
		}
		return s
	}
	h := history{"names": {
		valued("a_late", 1, 1, 1, 9, 9, 9, 9),
		valued("z_early", 9, 9, 1, 1, 1, 1, 1),
	}}
	ran, fs := Run(context.Background(), h, one(rs), t0, t0.Add(6*time.Minute), time.Minute, 2)
	if ran[0].Errored != nil || ran[0].Unsupported != "" {
		t.Fatalf("errored %+v, unsupported %q", ran[0].Errored, ran[0].Unsupported)
	}
	if got := span(fs); got != "a 0-2, a 3-on" {
		t.Errorf("got %q", got)
	}
}
