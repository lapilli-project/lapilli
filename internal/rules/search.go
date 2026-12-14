package rules

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The types of Grafana's data sources whose queries are searches, replayed
// through Grafana's query API (docs/design/grafanadatasources.md): their
// plugins' ids.
const (
	KindElasticsearch = "elasticsearch"
	KindOpenSearch    = "grafana-opensearch-datasource"
)

// SearchKind reports whether a data source of this type is searched through
// Grafana's query API, with --grafana-searches.
func SearchKind(kind string) bool { return kind == KindElasticsearch || kind == KindOpenSearch }

// SearchName is a searched kind as a person calls it.
func SearchName(kind string) string {
	if kind == KindOpenSearch {
		return "OpenSearch"
	}
	return "Elasticsearch"
}

// SearchLeftOut begins the reason of a rule that would be searched and was
// left out: a cap, a search that failed, an answer past a bound. It isn't
// Unanswered, so FromHistory holds of it, and the rule is judged from
// Grafana's alert state history.
const SearchLeftOut = "replayed through Grafana's query API, left out: "

// A Search is a Grafana rule's query on a data source that is searched: what
// is sent to Grafana's query API for each evaluation.
type Search struct {
	// Ref is the query's refId.
	Ref string
	// UID is the data source's, and Type its plugin's id, as Grafana said.
	UID, Type string
	// Model is the rule's stored query model, a copy of it, never changed:
	// what the body of a request sets is set on another copy.
	Model map[string]any
	// QueryType is the alert query's own queryType, beside the model.
	QueryType string
	// From and To are the query's relativeTimeRange: from t−From to t−To,
	// nothing rounded.
	From, To time.Duration
	// Batched says several evaluations of it go in one request.
	Batched bool
}

// searchOptions is how a rule's searched queries are read.
type searchOptions struct {
	batched bool
}

// The model's keys that are read or set, as they are written.
var readKeys = []string{"queryType", "luceneQueryType", "refId", "datasource", "timeRange", "intervalMs", "maxDataPoints", "metrics", "bucketAggs"}

// A query's model is sent once per evaluation of a request: how large one
// may be, how large a request's body is let grow, and a name's length.
const (
	maxSearchModel = 64 << 10
	maxSearchBody  = 1 << 20
	maxSearchName  = 100
	// what a query of a request holds beside its model.
	searchQueryBytes = 512
)

// modelBytes is how long the model is as sent.
func (s Search) modelBytes() int {
	b, err := json.Marshal(s.Model)
	if err != nil {
		return maxSearchModel + 1
	}
	return len(b)
}

// The Elasticsearch and OpenSearch metric types that are no metric: their
// queries answer documents.
var documentMetrics = []string{"logs", "raw_data", "raw_document"}

// searchQuery reads a rule's query on a searched data source, or says why it
// can't be replayed: ES|QL and raw DSL, which aren't the query the plugin
// builds; logs and documents, which are no number; more than one visible
// metric, whose series Grafana can't tell apart.
func searchQuery(ref, kind, uid string, dm, model map[string]any) (Search, error) {
	s := Search{Ref: ref, UID: uid, Type: kind, QueryType: str(dm["queryType"])}
	name := SearchName(kind)
	if model == nil {
		return s, fmt.Errorf("query %s has no model: it isn't replayed", ref)
	}
	if len(ref) > maxSearchName {
		return s, fmt.Errorf("a query's refId of more than %d bytes: it isn't replayed", maxSearchName)
	}
	// What picks how a query is run is read as written, or not at all: a
	// value that isn't text, or a key in another case, might be read by a
	// plugin as something no check here saw.
	for k, v := range model {
		for _, name := range readKeys {
			if k != name && strings.EqualFold(k, name) {
				return s, fmt.Errorf("query %s writes %s in another case: it isn't replayed", ref, name)
			}
		}
		if _, text := v.(string); !text && v != nil && (k == "queryType" || k == "luceneQueryType") {
			return s, fmt.Errorf("query %s: its %s isn't text: it isn't replayed", ref, k)
		}
	}
	if v, ok := dm["queryType"]; ok && v != nil {
		if _, text := v.(string); !text {
			return s, fmt.Errorf("query %s: its queryType isn't text: it isn't replayed", ref)
		}
	}
	// The queryType the request will carry: the alert query's, which is put
	// in the model Grafana sends, else the model's own.
	own := str(model["queryType"])
	if s.QueryType != "" && own != "" && s.QueryType != own {
		return s, fmt.Errorf("query %s: the alert query's queryType and its model's differ: it isn't replayed", ref)
	}
	qt := s.QueryType
	if qt == "" {
		qt = own
	}
	if len(qt) > maxSearchName {
		return s, fmt.Errorf("query %s: a queryType of more than %d bytes: it isn't replayed", ref, maxSearchName)
	}
	switch strings.ToLower(qt) {
	case "esql":
		return s, fmt.Errorf("query %s is ES|QL, which %s runs as its own language: only a metric query over a query string is replayed", ref, name)
	case "dsl":
		return s, fmt.Errorf("query %s is raw DSL (Code mode): only a metric query over a query string is replayed", ref)
	}
	// OpenSearch's query languages other than Lucene's, and its own trace
	// and log queries.
	if kind == KindOpenSearch && qt != "" && !strings.EqualFold(qt, "lucene") {
		return s, fmt.Errorf("query %s is a %s query on OpenSearch: only a Lucene metric query is replayed", ref, qt)
	}
	if v := str(model["luceneQueryType"]); kind == KindOpenSearch && v != "" && !strings.EqualFold(v, "metric") {
		return s, fmt.Errorf("query %s is a %s query on OpenSearch: only a Lucene metric query is replayed", ref, v)
	}
	visible := 0
	for _, m := range list(model["metrics"]) {
		mm, _ := m.(map[string]any)
		typ := str(mm["type"])
		if slices.Contains(documentMetrics, typ) {
			return s, fmt.Errorf("query %s is a %s query, which answers documents, not numbers: only a metric query is replayed", ref, typ)
		}
		if !truthy(mm["hide"]) {
			visible++
		}
	}
	switch {
	case visible == 0:
		return s, fmt.Errorf("query %s has no visible metric: it isn't replayed", ref)
	case visible > 1:
		return s, fmt.Errorf("query %s shows %d metrics, whose series Grafana can't tell apart once their names are gone: a query with one visible metric is replayed", ref, visible)
	}
	rt, ok := dm["relativeTimeRange"].(map[string]any)
	if !ok {
		return s, fmt.Errorf("query %s has no relativeTimeRange: it isn't replayed", ref)
	}
	from, _ := toFloat(rt["from"])
	to, _ := toFloat(rt["to"])
	if from <= 0 || to < 0 || from > 1e9 || to >= from {
		return s, fmt.Errorf("query %s: relativeTimeRange from %v to %v", ref, rt["from"], rt["to"])
	}
	s.From, s.To = time.Duration(from)*time.Second, time.Duration(to)*time.Second
	// Whole seconds are kept, so two times a fraction apart are one.
	if s.Window() < time.Second {
		return s, fmt.Errorf("query %s: relativeTimeRange from %v to %v, a window under 1 s: it isn't replayed", ref, rt["from"], rt["to"])
	}
	s.Model = copyModel(model)
	if n := s.modelBytes(); n > maxSearchModel {
		return s, fmt.Errorf("query %s has a model of more than %d KiB: it isn't replayed", ref, maxSearchModel>>10)
	}
	return s, nil
}

// copyModel is a deep copy of a query model as JSON was read.
func copyModel(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = copyValue(v)
	}
	return out
}

func copyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return copyModel(t)
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = copyValue(x)
		}
		return out
	}
	return v
}

// searchReads checks that each searched query is read by a reduce or a
// classic condition alone: a threshold or a math straight on its series is
// what Grafana's evaluation refuses.
func (g *Graph) searchReads() error {
	for _, ref := range slices.Sorted(maps.Keys(g.Steps)) {
		st := g.Steps[ref]
		if st.Reduce != nil || st.Classic != nil {
			continue
		}
		for _, u := range st.Uses() {
			if _, ok := g.Searched[u]; ok {
				return fmt.Errorf("%s reads query %s's series directly: Grafana can't alert on time series, and only a reduce or a classic condition over a searched query is replayed", ref, u)
			}
		}
	}
	return nil
}

// SearchedRefs are the refIds of a graph's searched data sources, in the order
// of their refIds; none for a rule of none.
func (g *Graph) SearchedRefs() []string {
	if g == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(g.Searched))
}

// The most evaluations and points one request of a batched search asks for.
const (
	maxSearchBatch  = 60
	maxSearchPoints = 100_000
)

// The size a terms aggregation saved with none takes
// (grafana-elasticsearch-datasource's defaultSize).
const defaultTermsSize = 500

// Window is how long each evaluation's search reads.
func (s Search) Window() time.Duration { return s.From - s.To }

// IntervalMs is the intervalMs the search is sent with: the model's, or
// Grafana's 1,000 where it has none or 0, as AlertQuery.GetModel writes it.
func (s Search) IntervalMs() float64 {
	if f, ok := s.Model["intervalMs"].(float64); ok && f != 0 {
		return f
	}
	return 1000
}

// Bucket is the shortest interval a point of the search's date histogram can
// be apart, and how far before the window's start a bucket's time may be: a
// date histogram's first bucket starts at or before the window does. An
// interval that isn't a fixed one is taken to be a month and more.
func (s Search) Bucket() (least, slack time.Duration) {
	least = time.Duration(s.IntervalMs() * float64(time.Millisecond))
	if least < time.Millisecond {
		least = time.Millisecond
	}
	var interval, offset string
	for _, a := range list(s.Model["bucketAggs"]) {
		am, _ := a.(map[string]any)
		if str(am["type"]) != "date_histogram" {
			continue
		}
		set, _ := am["settings"].(map[string]any)
		interval, offset = str(set["interval"]), str(set["offset"])
	}
	// An auto interval is widened from the range, to keep the buckets under
	// Elasticsearch's and OpenSearch's limits: never past a tenth of it.
	slack = max(least, s.Window()/10)
	switch {
	case interval == "", interval == "auto", strings.HasPrefix(interval, "$"):
	default:
		if d, ok := bucketInterval(interval); ok {
			least, slack = d, d
		} else {
			slack = 367 * 24 * time.Hour
		}
	}
	if offset != "" {
		slack *= 2
	}
	return least, slack
}

// bucketInterval reads a date histogram's fixed interval: 500ms, 10s, 5m,
// 1h, 1d, 1w.
func bucketInterval(v string) (time.Duration, bool) {
	units := []struct {
		suffix string
		d      time.Duration
	}{{"ms", time.Millisecond}, {"s", time.Second}, {"m", time.Minute}, {"h", time.Hour}, {"d", 24 * time.Hour}, {"w", 7 * 24 * time.Hour}}
	for _, u := range units {
		n, ok := strings.CutSuffix(v, u.suffix)
		if !ok {
			continue
		}
		i, err := strconv.Atoi(n)
		if err != nil || i <= 0 || i > 1e6 {
			return 0, false
		}
		return time.Duration(i) * u.d, true
	}
	return 0, false
}

// Points is how many points one evaluation's answer of the search can be, as
// its model says, before anything is asked: the window over the date
// histogram's interval, plus one, times the size of each terms aggregation
// and the number of percentiles.
func (s Search) Points() int {
	least, _ := s.Bucket()
	n := float64(s.Window()/least) + 1
	for _, a := range list(s.Model["bucketAggs"]) {
		am, _ := a.(map[string]any)
		set, _ := am["settings"].(map[string]any)
		switch str(am["type"]) {
		case "terms":
			size := float64(defaultTermsSize)
			if f, ok := toFloat(set["size"]); ok && f > 0 {
				size = f
			}
			n *= size
		case "filters":
			n *= float64(max(len(list(set["filters"])), 1))
		}
	}
	for _, m := range list(s.Model["metrics"]) {
		mm, _ := m.(map[string]any)
		if str(mm["type"]) == "percentiles" && !truthy(mm["hide"]) {
			set, _ := mm["settings"].(map[string]any)
			n *= float64(max(len(list(set["percents"])), 1))
		}
	}
	return int(min(n, 1<<31))
}

// Batch is how many evaluations of the search one request asks for.
func (s Search) Batch() int {
	if !s.Batched {
		return 1
	}
	return max(1, min(BatchFor(s.Points()), maxSearchBody/(s.modelBytes()+searchQueryBytes)))
}

// BatchFor is how many evaluations answering points each one request asks
// for.
func BatchFor(points int) int {
	return max(1, min(maxSearchBatch, maxSearchPoints/max(points, 1)))
}

// CountsNothingAsZero reports whether the search's metric answers 0 where
// there was no document: a count, a cardinality or a sum of nothing is 0, and
// any other metric of nothing is null.
func (s Search) CountsNothingAsZero() bool {
	for _, m := range list(s.Model["metrics"]) {
		mm, _ := m.(map[string]any)
		if !truthy(mm["hide"]) {
			switch str(mm["type"]) {
			case "count", "cardinality", "sum":
				return true
			}
		}
	}
	return false
}
