package rules

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// searchRuleFile is a rule file of one Grafana rule whose query A is model, on
// the data source es, reduced by sum and compared with 5.
func searchRuleFile(model, b string) string {
	if b == "" {
		b = "{refId: B, type: reduce, expression: A, reducer: sum}"
	}
	return `apiVersion: 1
groups:
  - name: shop
    folder: Ops
    interval: 1m
    rules:
      - uid: errors
        title: Errors logged
        condition: C
        data:
          - {refId: A, datasourceUid: es, relativeTimeRange: {from: 300, to: 60}, model: ` + model + `}
          - {refId: B, datasourceUid: __expr__, model: ` + b + `}
          - {refId: C, datasourceUid: __expr__, model: {refId: C, type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`
}

const countModel = `{refId: A, query: "status:500", timeField: "@timestamp", metrics: [{id: "1", type: count}], bucketAggs: [{id: "2", type: terms, field: host, settings: {size: "10"}}, {id: "3", type: date_histogram, field: "@timestamp", settings: {interval: auto}}]}`

func readSearched(t *testing.T, file, kind string, searches bool) Rule {
	t.Helper()
	rs, err := Parse([]byte(file))
	if err != nil || len(rs) != 1 {
		t.Fatal(len(rs), err)
	}
	Replaying{Searches: searches, SearchBatches: true, Kinds: map[string]string{"es": kind}}.Apply(rs)
	return rs[0]
}

func TestSearchRules(t *testing.T) {
	r := readSearched(t, searchRuleFile(countModel, ""), KindElasticsearch, true)
	if r.Unsupported != "" || !slices.Equal(r.Graph.SearchedRefs(), []string{"A"}) {
		t.Fatalf("%q %+v", r.Unsupported, r.Graph)
	}
	q := r.Graph.Searched["A"]
	if q.UID != "es" || q.From != 5*time.Minute || q.To != time.Minute || !q.Batched || q.Window() != 4*time.Minute || q.IntervalMs() != 1000 || !q.CountsNothingAsZero() {
		t.Errorf("search %+v", q)
	}
	// 4 minutes of one-second buckets at least, for each of 10 terms.
	if p := q.Points(); p != 241*10 {
		t.Errorf("points %d", p)
	}
	if a := r.Graph.Asks["B"]; !a.Searched || a.Of != "A" || a.Fn != "sum" || a.Window != 4*time.Minute {
		t.Errorf("ask %+v", a)
	}
	if !slices.Contains(r.Unseen(), UnseenSearch) {
		t.Errorf("unseen %v", r.Unseen())
	}
	if o := readSearched(t, searchRuleFile(countModel, ""), KindOpenSearch, true); o.Unsupported != "" || o.Graph.Searched["A"].Batched {
		t.Errorf("OpenSearch %q %+v", o.Unsupported, o.Graph)
	}
	classic := `{refId: B, type: classic_conditions, conditions: [{evaluator: {type: gt, params: [5]}, operator: {type: and}, query: {params: [A]}, reducer: {type: avg}}]}`
	if c := readSearched(t, strings.Replace(searchRuleFile(countModel, classic), "condition: C", "condition: B", 1), KindElasticsearch, true); c.Unsupported != "" {
		t.Errorf("classic: %q", c.Unsupported)
	}

	// Without --grafana-searches the rule reads as it did.
	off := readSearched(t, searchRuleFile(countModel, ""), KindElasticsearch, false)
	rs, _ := Parse([]byte(searchRuleFile(countModel, "")))
	Replaying{Kinds: map[string]string{"es": KindElasticsearch}}.Apply(rs)
	if off.Unsupported == "" || off.Unsupported != rs[0].Unsupported || !off.FromHistory() && off.UID != "" {
		t.Errorf("off %q, before %q", off.Unsupported, rs[0].Unsupported)
	}
}

func TestSearchRefusals(t *testing.T) {
	model := func(more string) string {
		return `{refId: A, query: x, metrics: [{id: "1", type: count}], ` + more + `}`
	}
	for _, tc := range []struct{ kind, file, want string }{
		{KindElasticsearch, searchRuleFile(model("queryType: esql"), ""), "ES|QL"},
		{KindElasticsearch, searchRuleFile(model("queryType: dsl"), ""), "raw DSL"},
		{KindOpenSearch, searchRuleFile(model("queryType: PPL"), ""), "only a Lucene metric query"},
		{KindOpenSearch, searchRuleFile(model("luceneQueryType: Traces"), ""), "only a Lucene metric query"},
		{KindElasticsearch, searchRuleFile(`{refId: A, metrics: [{id: "1", type: logs}]}`, ""), "answers documents"},
		{KindElasticsearch, searchRuleFile(`{refId: A, metrics: [{id: "1", type: raw_document}]}`, ""), "answers documents"},
		{KindElasticsearch, searchRuleFile(`{refId: A, metrics: [{id: "1", type: avg}, {id: "2", type: max}]}`, ""), "shows 2 metrics"},
		{KindElasticsearch, searchRuleFile(`{refId: A, metrics: [{id: "1", type: avg, hide: true}]}`, ""), "no visible metric"},
		{KindElasticsearch, strings.Replace(searchRuleFile(countModel, ""), "relativeTimeRange: {from: 300, to: 60}, ", "", 1), "relativeTimeRange"},
		{KindElasticsearch, strings.Replace(searchRuleFile(countModel, ""), "from: 300, to: 60", "from: 60, to: 300", 1), "relativeTimeRange"},
		{KindElasticsearch, searchRuleFile(countModel, "{refId: B, type: math, expression: '$A > 1'}"), "series directly"},
		{KindElasticsearch, strings.Replace(strings.Replace(searchRuleFile(countModel, ""),
			"- {refId: C,", "- {refId: P, datasourceUid: prom, relativeTimeRange: {from: 60, to: 0}, model: {expr: up, instant: true}}\n          - {refId: C,", 1),
			"{refId: C, type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}", "{refId: C, type: math, expression: '$B + $P'}", 1), "together"},
	} {
		rs, err := Parse([]byte(tc.file))
		if err != nil {
			t.Fatal(err)
		}
		Replaying{Searches: true, Kinds: map[string]string{"es": tc.kind, "prom": "prometheus"}}.Apply(rs)
		if !strings.Contains(rs[0].Unsupported, tc.want) {
			t.Errorf("%q, want %q", rs[0].Unsupported, tc.want)
		}
	}
}
