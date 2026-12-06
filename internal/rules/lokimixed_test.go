package rules

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// mixedDoc is a Grafana rule with a Loki query (lk) and a Prometheus one
// (prom), the data of the rule from the model's types; body adds the rule's
// own expressions.
func mixedDoc(data, noData string) string {
	return `apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: F
    interval: 1m
    rules:
      - uid: mixed
        title: Mixed
        condition: C
        noDataState: ` + noData + `
        data:
` + data
}

const (
	mixedLoki = `          - refId: A
            queryType: instant
            relativeTimeRange: {from: 600, to: 0}
            datasourceUid: lk
            model: {datasource: {type: loki, uid: lk}, expr: 'sum by (app) (count_over_time({level="error"}[5m]))', queryType: instant}
`
	mixedProm = `          - refId: B
            relativeTimeRange: {from: 600, to: 0}
            datasourceUid: prom
            model: {datasource: {type: prometheus, uid: prom}, expr: 'sum by (app) (up)', instant: true}
`
	mixedRatio = `          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '$A / $B'}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
)

func readMixed(t *testing.T, doc string, kinds map[string]string) Rule {
	t.Helper()
	rs, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	Replaying{Kinds: kinds}.Apply(rs)
	return rs[0]
}

// A condition that reads Prometheus and Loki together is replayed: the rule
// is on Prometheus, its Loki queries asked of their Loki, beside it.
func TestGrafanaMixedRead(t *testing.T) {
	r := readMixed(t, mixedDoc(mixedLoki+mixedProm+mixedRatio, "OK"), nil)
	g := r.Graph
	if r.Unsupported != "" || r.Logs != "" || g.Logs != "" || !g.Together {
		t.Fatalf("%q logs %q %q, together %v", r.Unsupported, r.Logs, g.Logs, g != nil && g.Together)
	}
	if g.Aside["A"] != "lk" || g.Aside["B"] != "" || !g.LokiOf("A") || g.LokiOf("B") || g.LokiOf("M") {
		t.Errorf("aside %v", g.Aside)
	}
	if g.Data["A"].UID != "lk" || g.Data["B"].UID != "prom" {
		t.Errorf("data %+v", g.Data)
	}
	if got := strings.Join(g.AsideUIDs(), ","); got != "lk" {
		t.Errorf("Lokis %q", got)
	}
	if got := strings.Join(HistoryUIDs([]Rule{r}), ","); got != "prom" {
		t.Errorf("the Prometheus history's data sources: %q, want prom alone", got)
	}
	// The same read again, once Grafana says what its data sources are.
	bare := strings.ReplaceAll(strings.ReplaceAll(mixedDoc(mixedLoki+mixedProm+mixedRatio, "OK"), "{datasource: {type: loki, uid: lk}, ", "{"), "{datasource: {type: prometheus, uid: prom}, ", "{")
	// Types unknown, every query is PromQL: a range query by default, whose
	// time series a condition can't be.
	if r := readMixed(t, bare, nil); r.Graph != nil || !strings.Contains(r.Unsupported, "time series") {
		t.Errorf("types unknown: every query is PromQL: %q", r.Unsupported)
	}
	if r := readMixed(t, bare, map[string]string{"lk": KindLoki, "prom": "prometheus"}); !r.Graph.Together || r.Graph.Aside["A"] != "lk" || r.Unsupported != "" {
		t.Errorf("types known: %q %v", r.Unsupported, r.Graph.Aside)
	}
}

// A Loki range query reduced, beside a Prometheus one: the reduce is asked
// of the Loki too, and a classic condition reduces each query in its own
// history.
func TestGrafanaMixedReduceAndClassic(t *testing.T) {
	lokiRange := strings.Replace(strings.Replace(mixedLoki, "queryType: instant}", "queryType: range}", 1), "from: 600, to: 0", "from: 120, to: 0", 1)
	promRange := strings.Replace(strings.Replace(mixedProm, "instant: true", "queryType: range", 1), "from: 600, to: 0", "from: 120, to: 0", 1)
	reduced := `          - refId: R
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: max}
          - refId: S
            datasourceUid: __expr__
            model: {type: reduce, expression: B, reducer: max}
          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '$R / $S'}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
	r := readMixed(t, mixedDoc(lokiRange+promRange+reduced, "OK"), nil)
	g := r.Graph
	if r.Unsupported != "" || !g.Together {
		t.Fatalf("%q", r.Unsupported)
	}
	if a, ok := g.Asks["R"]; !ok || !a.Logs || g.Aside["R"] != "lk" {
		t.Errorf("the Loki reduce: %+v, aside %v", g.Asks["R"], g.Aside)
	}
	if a := g.Asks["S"]; a.Logs || g.Aside["S"] != "" {
		t.Errorf("the Prometheus reduce is asked of Prometheus: %+v %v", a, g.Aside)
	}
	if g.Data["A"].Present != "R" || g.Data["B"].Present != "S" {
		t.Errorf("what says each returned something: %+v", g.Data)
	}
	// A classic condition over one query of each.
	classic := `          - refId: C
            datasourceUid: __expr__
            model: {type: classic_conditions, conditions: [
              {evaluator: {type: gt, params: [5]}, operator: {type: and}, query: {params: [A]}, reducer: {type: max}},
              {evaluator: {type: gt, params: [0]}, operator: {type: and}, query: {params: [B]}, reducer: {type: avg}}]}
`
	r = readMixed(t, mixedDoc(lokiRange+promRange+classic, "OK"), nil)
	g = r.Graph
	if r.Unsupported != "" {
		t.Fatalf("%q", r.Unsupported)
	}
	cs := g.Steps["C"].Classic.Conds
	if len(cs) != 2 || !cs[0].Reduced || cs[1].Reduced {
		t.Fatalf("conditions %+v", cs)
	}
	for _, k := range []string{cs[0].Value, cs[0].Present} {
		if g.Aside[k] != "lk" || !g.Asks[k].Logs {
			t.Errorf("the Loki condition's ask %q: aside %q, %+v", k, g.Aside[k], g.Asks[k])
		}
	}
	for _, k := range []string{cs[1].Value, cs[1].Present} {
		if g.Aside[k] != "" || g.Asks[k].Logs {
			t.Errorf("the Prometheus condition's ask %q: aside %q", k, g.Aside[k])
		}
	}
}

// The shapes still refused, each with its reason.
func TestGrafanaMixedRefused(t *testing.T) {
	second := `          - refId: X
            relativeTimeRange: {from: 600, to: 0}
            datasourceUid: other
            model: {datasource: {type: loki, uid: other}, expr: 'sum(count_over_time({app="x"}[5m]))', queryType: instant}
`
	twoLokis := `          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '$A + $X'}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
	logQuery := strings.Replace(mixedLoki, `sum by (app) (count_over_time({level="error"}[5m]))`, `{level="error"}`, 1)
	fine := strings.Replace(strings.Replace(mixedLoki, "queryType: instant}", "queryType: range, step: 500ms}", 1), "from: 600, to: 0", "from: 120, to: 0", 1)
	for name, c := range map[string]struct{ doc, want string }{
		"two Lokis":   {mixedDoc(mixedLoki+second+mixedProm+twoLokis, "OK"), "its condition reads two Loki data sources"},
		"a log query": {mixedDoc(logQuery+mixedProm+mixedRatio, "OK"), "query A is a log query"},
		"a step under": {mixedDoc(fine+mixedProm+`          - refId: R
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: max}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [3]}}]}
`, "OK"), "query A asks Loki for a point every 500ms"},
	} {
		r := readMixed(t, c.doc, nil)
		if !strings.Contains(r.Unsupported, c.want) {
			t.Errorf("%s: %q, want %q", name, r.Unsupported, c.want)
		}
	}
	// No way to the Loki: listed, as a rule on Loki is.
	rs, _ := Parse([]byte(mixedDoc(mixedLoki+mixedProm+mixedRatio, "OK")))
	Replaying{NoGrafanaLoki: true}.Apply(rs)
	if !strings.Contains(rs[0].Unsupported, "reads Prometheus and Loki together: read the rules with --grafana, or give --loki URL") {
		t.Errorf("no way to the Loki: %q", rs[0].Unsupported)
	}
	// A Loki query beside the condition only is left as before.
	beside := mixedDoc(mixedProm+strings.Replace(mixedLoki, "refId: A", "refId: L", 1)+strings.ReplaceAll(strings.Replace(mixedRatio, "$A / $B", "$B", 1), "M", "M"), "OK")
	rs, _ = Parse([]byte(beside))
	Replaying{NoGrafanaLoki: true}.Apply(rs)
	if rs[0].Unsupported != "" || len(rs[0].Graph.Aside) != 0 || rs[0].Graph.Other["L"] != "lk" || rs[0].Graph.Together {
		t.Errorf("a query beside, no way to Loki: %q %+v", rs[0].Unsupported, rs[0].Graph.Other)
	}
}

// A Loki condition with a Prometheus query beside it is a rule on
// Prometheus, the Loki queries aside, and the Prometheus query is asked:
// when it returns nothing, Grafana's rule has no data.
func TestGrafanaLokiConditionPromBeside(t *testing.T) {
	cond := `          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
	r := readMixed(t, mixedDoc(mixedLoki+mixedProm+cond, "NoData"), nil)
	g := r.Graph
	if r.Unsupported != "" || r.Logs != "" || !g.Together || g.Aside["A"] != "lk" {
		t.Fatalf("%q logs %q aside %v", r.Unsupported, r.Logs, g.Aside)
	}
	if g.Data["B"].UID != "prom" || g.Aside["B"] != "" || len(g.Other) != 0 {
		t.Errorf("the query beside: %+v, other %v", g.Data, g.Other)
	}
	if got := strings.Join(HistoryUIDs([]Rule{r}), ","); got != "prom" {
		t.Errorf("history %q", got)
	}
	// Without a Prometheus query, it is a rule on Loki, as it was.
	only := readMixed(t, mixedDoc(mixedLoki+cond, "NoData"), nil)
	if only.Logs != "lk" || only.Graph.Together || len(only.Graph.Aside) != 0 {
		t.Errorf("a Loki rule: %q %v", only.Logs, only.Graph.Aside)
	}
}

// A query beside a Loki condition on a data source that isn't known (deleted,
// or with no type) doesn't make the rule one on Prometheus: it stays a rule
// on Loki, as a Prometheus kind alone widens it.
func TestGrafanaLokiConditionUnknownBeside(t *testing.T) {
	cond := `          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
	gone := `          - refId: B
            relativeTimeRange: {from: 600, to: 0}
            datasourceUid: gone
            model: {expr: 'sum by (app) (up)', instant: true}
`
	r := readMixed(t, mixedDoc(mixedLoki+gone+cond, "NoData"), nil)
	if r.Unsupported != "" || r.Logs != "lk" || r.Graph.Together || len(r.Graph.Aside) != 0 {
		t.Errorf("a query on an unknown data source: %q logs %q together %v", r.Unsupported, r.Logs, r.Graph.Together)
	}
}

// HistoryUIDs leaves out what is asked of a Loki beside the rule's own
// history, whether the condition reads it or not.
func TestHistoryUIDsAside(t *testing.T) {
	beside := mixedDoc(mixedProm+strings.Replace(mixedLoki, "refId: A", "refId: L", 1)+strings.Replace(mixedRatio, "$A / $B", "$B", 1), "OK")
	together := mixedDoc(mixedLoki+mixedProm+mixedRatio, "OK")
	for name, doc := range map[string]string{"beside": beside, "together": together} {
		rs, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		Replaying{Kinds: map[string]string{"lk": KindLoki, "prom": "prometheus"}}.Apply(rs)
		if got := HistoryUIDs(rs); !slices.Equal(got, []string{"prom"}) {
			t.Errorf("%s: %v, want [prom]", name, got)
		}
	}
}

// pairedDoc is a Grafana rule whose reduce R reads a Loki range query (A) and
// a Prometheus one (B) together, by math: lokiOpts and promOpts are what the
// two models have besides their expression and range, and mode the reduce's
// settings.
func pairedDoc(lokiOpts, promOpts, mode string) string {
	loki := strings.Replace(strings.Replace(mixedLoki, "queryType: instant}", "queryType: range"+lokiOpts+"}", 1), "from: 600, to: 0", "from: 120, to: 0", 1)
	prom := strings.Replace(strings.Replace(mixedProm, "instant: true", "queryType: range"+promOpts, 1), "from: 600, to: 0", "from: 120, to: 0", 1)
	settings := ""
	if mode != "" {
		settings = ", settings: {mode: " + mode + "}"
	}
	return mixedDoc(loki+prom+`          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '$A / $B'}
          - refId: R
            datasourceUid: __expr__
            model: {type: reduce, expression: M, reducer: mean`+settings+`}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: R, conditions: [{evaluator: {type: gt, params: [3]}}]}
`, "OK")
}

// A reduce over range queries of Prometheus and Loki together is read with
// each source, at its step, over its window, and its offset: not refused.
func TestGrafanaMixedPaired(t *testing.T) {
	// Defaults: both at 1s, over two minutes.
	r := readMixed(t, pairedDoc("", "", ""), nil)
	if r.Unsupported != "" {
		t.Fatalf("a reduce over both: %q", r.Unsupported)
	}
	got := r.Graph.Steps["R"].Reduce.Paired
	want := []PairedSource{
		{Ref: "A", UID: "lk", Loki: true, Step: time.Second, Window: 2 * time.Minute},
		{Ref: "B", UID: "prom", Step: time.Second, Window: 2 * time.Minute},
	}
	if !slices.Equal(got, want) {
		t.Errorf("paired %+v, want %+v", got, want)
	}
	if ref, ok := r.Graph.PairedReduce(); !ok || ref != "R" {
		t.Errorf("PairedReduce: %q %v", ref, ok)
	}
	// Loki at 10s, Prometheus at 15s with an hour's offset: 15s and 10s.
	r = readMixed(t, pairedDoc(", step: 10s", ", interval: 15s, utcOffsetSec: 3600", ""), nil)
	if r.Unsupported != "" {
		t.Fatalf("at their own steps: %q", r.Unsupported)
	}
	want = []PairedSource{
		{Ref: "A", UID: "lk", Loki: true, Step: 10 * time.Second, Window: 2 * time.Minute},
		{Ref: "B", UID: "prom", Step: 15 * time.Second, Window: 2 * time.Minute, Offset: time.Hour},
	}
	if got := r.Graph.Steps["R"].Reduce.Paired; !slices.Equal(got, want) {
		t.Errorf("paired %+v, want %+v", got, want)
	}
	// A factor multiplies Prometheus's step, as Grafana's; it isn't refused.
	r = readMixed(t, pairedDoc("", ", interval: 5s, intervalFactor: 3", ""), nil)
	if g := r.Graph; r.Unsupported != "" || g.Steps["R"].Reduce.Paired[1].Step != 15*time.Second {
		t.Errorf("an intervalFactor: %q", r.Unsupported)
	}
	// A low maxDataPoints follows Calculate: 120s over 40 is 3s, rounded to
	// 2s, below the interval's 3s.
	r = readMixed(t, pairedDoc("", ", interval: 3s, maxDataPoints: 40", ""), nil)
	if r.Unsupported != "" || r.Graph.Steps["R"].Reduce.Paired[1].Step != 2*time.Second {
		t.Errorf("a low maxDataPoints: %q", r.Unsupported)
	}
	// A reduce over one kind alone, and one over instant queries, aren't paired.
	if r := readMixed(t, mixedDoc(mixedLoki+mixedProm+mixedRatio, "OK"), nil); len(r.Graph.Steps) > 0 {
		if _, ok := r.Graph.PairedReduce(); ok {
			t.Error("instant queries are numbers, not paired")
		}
	}
}

// What stays refused of a reduce over both, each with its reason.
func TestGrafanaMixedPairedRefused(t *testing.T) {
	for name, c := range map[string]struct{ doc, want string }{
		"a Prometheus step under a second": {pairedDoc("", ", interval: 500ms", ""),
			"query B asks Prometheus for a point every 500ms"},
		"a Loki step under a second": {pairedDoc(", step: 500ms", "", ""),
			"query A asks Loki for a point every 500ms"},
		"a utcOffsetSec with a fraction": {pairedDoc("", ", utcOffsetSec: 1.5", ""),
			"its utcOffsetSec 1.5 isn't a whole number of seconds"},
	} {
		r := readMixed(t, c.doc, nil)
		if !strings.Contains(r.Unsupported, c.want) || !strings.Contains(r.Unsupported, "reduce R is over range queries of Prometheus (B) and Loki (A) together") {
			t.Errorf("%s: %q, want %q", name, r.Unsupported, c.want)
		}
	}
	// replaceNN and dropNN are paired, not refused: a series dropNN empties
	// is a result of none, as Grafana's (docs/design/states.md, section 9).
	for _, mode := range []string{"replaceNN", "dropNN"} {
		if r := readMixed(t, pairedDoc("", "", mode), nil); r.Unsupported != "" {
			t.Errorf("%s: %q", mode, r.Unsupported)
		}
	}
}

// A change to a paired source's step or offset is a change of the rule: the
// pairs it makes are other times.
func TestGrafanaMixedPairedParsed(t *testing.T) {
	form := func(lokiOpts, promOpts string) string {
		t.Helper()
		r := readMixed(t, pairedDoc(lokiOpts, promOpts, ""), nil)
		if r.Unsupported != "" {
			t.Fatalf("%q", r.Unsupported)
		}
		s, ok := r.parsedGrafana()
		if !ok {
			t.Fatal("no parsed form")
		}
		return s
	}
	base := form(", step: 10s", ", interval: 15s")
	if base != form(", step: 10s", ", interval: 15s") {
		t.Error("the same rule has two forms")
	}
	for name, other := range map[string]string{
		"Loki's step":         form(", step: 5s", ", interval: 15s"),
		"Prometheus's step":   form(", step: 10s", ", interval: 20s"),
		"Prometheus's offset": form(", step: 10s", ", interval: 15s, utcOffsetSec: 3600"),
	} {
		if other == base {
			t.Errorf("a change to %s isn't a change of the parsed form", name)
		}
	}
}
