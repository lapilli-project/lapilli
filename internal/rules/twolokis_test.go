package rules

import (
	"slices"
	"strings"
	"testing"
)

// Two Loki data sources in one condition (docs/design/loki.md): each query
// is asked of its own data source, the rule's history being one of them.

const (
	// twoLokisY is query X, on a second Loki (uid other).
	twoLokisY = `          - refId: X
            relativeTimeRange: {from: 600, to: 0}
            datasourceUid: other
            model: {datasource: {type: loki, uid: other}, expr: 'sum(count_over_time({app="cart"}[5m]))', queryType: instant}
`
	twoLokisMath = `          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '$A + $X'}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
)

func TestTwoLokisRead(t *testing.T) {
	// With a Prometheus query: the rule is on Prometheus, and every Loki
	// query is asked of its own Loki, beside it.
	r := readMixed(t, mixedDoc(mixedLoki+twoLokisY+mixedProm+strings.Replace(twoLokisMath, "$A + $X", "$A + $X + $B", 1), "OK"), nil)
	g := r.Graph
	if r.Unsupported != "" || !g.Together || g.Logs != "" {
		t.Fatalf("%q together %v logs %q", r.Unsupported, g != nil && g.Together, g.Logs)
	}
	if g.Aside["A"] != "lk" || g.Aside["X"] != "other" || g.Aside["B"] != "" {
		t.Errorf("aside %v", g.Aside)
	}
	if want := []string{"lk", "other"}; !slices.Equal(g.Lokis, want) || !slices.Equal(g.AsideUIDs(), want) {
		t.Errorf("Lokis %v, aside %v, want %v", g.Lokis, g.AsideUIDs(), want)
	}
	if g.Data["A"].UID != "lk" || g.Data["X"].UID != "other" {
		t.Errorf("data %+v", g.Data)
	}
	if got := strings.Join(HistoryUIDs([]Rule{r}), ","); got != "prom" {
		t.Errorf("the Prometheus history's data sources: %q, want prom alone", got)
	}

	// With none: the history is the Loki of the first query by refId, the
	// other's queries are beside it, whichever the document lists first.
	for name, c := range map[string]struct{ doc, logs, aside string }{
		"A on lk":    {mixedDoc(twoLokisY+mixedLoki+twoLokisMath, "OK"), "lk", "other"},
		"A on other": {mixedDoc(strings.Replace(twoLokisY, "refId: X", "refId: A", 1)+strings.Replace(mixedLoki, "refId: A", "refId: X", 1)+twoLokisMath, "OK"), "other", "lk"},
	} {
		r := readMixed(t, c.doc, nil)
		g := r.Graph
		if r.Unsupported != "" || g.Together || g.Logs != c.logs || r.Logs != c.logs {
			t.Errorf("%s: %q together %v logs %q (rule %q), want %s", name, r.Unsupported, g.Together, g.Logs, r.Logs, c.logs)
			continue
		}
		if got := strings.Join(g.AsideUIDs(), ","); got != c.aside || len(g.Aside) != 1 {
			t.Errorf("%s: aside %v, want %s alone", name, g.Aside, c.aside)
		}
		if !g.LokiUID("lk") || !g.LokiUID("other") || !g.LokiOf("A") || !g.LokiOf("X") {
			t.Errorf("%s: not LogQL throughout", name)
		}
	}
}

// A reduce over the second Loki's range query is asked of that Loki too.
func TestTwoLokisReduceIsAsideLikeItsQuery(t *testing.T) {
	rng := func(s string) string {
		return strings.Replace(strings.Replace(s, "queryType: instant}", "queryType: range}", 1), "from: 600, to: 0", "from: 120, to: 0", 1)
	}
	doc := rng(mixedLoki) + rng(twoLokisY) + `          - refId: R
            datasourceUid: __expr__
            model: {type: reduce, expression: X, reducer: max}
          - refId: S
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: max}
          - refId: M
            datasourceUid: __expr__
            model: {type: math, expression: '$R + $S'}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [3]}}]}
`
	r := readMixed(t, mixedDoc(doc, "OK"), nil)
	g := r.Graph
	if r.Unsupported != "" || g.Logs != "lk" {
		t.Fatalf("%q logs %q", r.Unsupported, g.Logs)
	}
	if a := g.Asks["R"]; !a.Logs || g.Aside["R"] != "other" {
		t.Errorf("the second Loki's reduce: %+v aside %v", a, g.Aside)
	}
	if a := g.Asks["S"]; !a.Logs || g.Aside["S"] != "" {
		t.Errorf("the first Loki's reduce is the rule's own: %+v aside %v", a, g.Aside)
	}
}

// Rules read from files with one --loki have one Loki, not two data
// sources: refused, naming them, with the way out. With --grafana, or for a
// condition of one Loki, they are replayed.
func TestTwoLokisRefusedWithOneLoki(t *testing.T) {
	doc := mixedDoc(mixedLoki+twoLokisY+twoLokisMath, "OK")
	rs, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	Replaying{OneLoki: true}.Apply(rs)
	for _, want := range []string{"reads 2 Loki data sources (lk, other)", "one --loki can't tell apart", "read the rules with --grafana"} {
		if !strings.Contains(rs[0].Unsupported, want) {
			t.Errorf("%q, want it to say %q", rs[0].Unsupported, want)
		}
	}
	// With --grafana (OneLoki is false), each is asked of its own.
	rs, _ = Parse([]byte(doc))
	Replaying{}.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Errorf("with --grafana: %q", rs[0].Unsupported)
	}
	// One Loki data source, however many queries: replayed with one --loki.
	rs, _ = Parse([]byte(mixedDoc(mixedLoki+strings.Replace(twoLokisY, "other", "lk", 2)+twoLokisMath, "OK")))
	Replaying{OneLoki: true}.Apply(rs)
	if rs[0].Unsupported != "" || len(rs[0].Graph.Lokis) != 0 {
		t.Errorf("one Loki data source: %q %v", rs[0].Unsupported, rs[0].Graph.Lokis)
	}
}

// Where no way to the Loki is given (rules read from files, no --loki), a
// rule that reads two Loki data sources is refused naming --grafana alone:
// one --loki URL can't serve two, so it isn't advice. A rule of one Loki
// still names both ways.
func TestTwoLokisRefusalNamesGrafanaAlone(t *testing.T) {
	together := mixedDoc(mixedLoki+twoLokisY+mixedProm+strings.Replace(twoLokisMath, "$A + $X", "$A + $X + $B", 1), "OK")
	lokiOnly := mixedDoc(mixedLoki+twoLokisY+twoLokisMath, "OK")
	for name, doc := range map[string]string{"with Prometheus": together, "Loki alone": lokiOnly} {
		rs, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		Replaying{NoGrafanaLoki: true}.Apply(rs)
		u := rs[0].Unsupported
		if !strings.Contains(u, "--grafana") || strings.Contains(u, "--loki URL") || !strings.Contains(u, "2 Loki data sources (lk, other)") {
			t.Errorf("%s: %q", name, u)
		}
	}
	rs, _ := Parse([]byte(mixedDoc(mixedLoki+mixedProm+mixedRatio, "OK")))
	Replaying{NoGrafanaLoki: true}.Apply(rs)
	if u := rs[0].Unsupported; !strings.Contains(u, "--grafana, or give --loki URL") {
		t.Errorf("one Loki: %q", u)
	}
}
