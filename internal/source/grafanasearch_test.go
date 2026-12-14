package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

var searchAt = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func countSearch(batched bool) rules.Search {
	return rules.Search{Ref: "A", UID: "es", Type: rules.KindElasticsearch, From: 5 * time.Minute, Batched: batched,
		Model: map[string]any{"refId": "A", "query": "status:500", "timeField": "@timestamp",
			"metrics":    []any{map[string]any{"id": "1", "type": "count"}},
			"bucketAggs": []any{map[string]any{"id": "2", "type": "date_histogram", "settings": map[string]any{"interval": "1m"}}}}}
}

func windowsOf(q rules.Search, n int) []replay.SearchWindow {
	var out []replay.SearchWindow
	for i := range n {
		to := searchAt.Add(time.Duration(i) * time.Minute)
		out = append(out, replay.SearchWindow{From: to.Add(-q.Window()), To: to})
	}
	return out
}

// The body of an evaluation is the stored model with what Grafana's alert
// path sets (AlertQuery.GetModel), and nothing else; the model itself is left
// as it was.
func TestSearchRequestBody(t *testing.T) {
	q := countSearch(true)
	before, _ := json.Marshal(q.Model)
	req, err := NewSearchRequest(q, windowsOf(q, 1))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Queries  []map[string]any `json:"queries"`
		From, To string
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{}
	json.Unmarshal(before, &want)
	want["datasource"] = map[string]any{"uid": "es", "type": rules.KindElasticsearch}
	want["intervalMs"], want["maxDataPoints"] = 1000.0, 43200.0
	if len(body.Queries) != 1 || !reflect.DeepEqual(body.Queries[0], want) {
		t.Errorf("query %v\nwant %v", body.Queries, want)
	}
	if body.From != strconv.FormatInt(searchAt.Add(-5*time.Minute).UnixMilli(), 10) || body.To != strconv.FormatInt(searchAt.UnixMilli(), 10) {
		t.Errorf("range %s %s", body.From, body.To)
	}
	if after, _ := json.Marshal(q.Model); string(after) != string(before) {
		t.Errorf("the model was changed: %s", after)
	}
	if !reflect.DeepEqual(req.Headers, [][2]string{{"X-Grafana-From-Expr", "true"}, {"X-Cache-Skip", "true"}}) {
		t.Errorf("headers %v", req.Headers)
	}

	// A range the model holds never goes.
	q.Model["timeRange"] = map[string]any{"from": "0", "to": "1"}
	if held, _ := NewSearchRequest(q, windowsOf(q, 1)); strings.Contains(string(held.Body), "timeRange") {
		t.Errorf("the model's own range goes: %s", held.Body)
	}
	delete(q.Model, "timeRange")

	// Values the rule has are kept; the alert query's queryType moves in.
	q.Model["intervalMs"], q.Model["maxDataPoints"], q.QueryType = 15000.0, 100.0, "lucene"
	req, _ = NewSearchRequest(q, windowsOf(q, 1))
	body.Queries = nil
	json.Unmarshal(req.Body, &body)
	if m := body.Queries[0]; m["intervalMs"] != 15000.0 || m["maxDataPoints"] != 100.0 || m["queryType"] != "lucene" {
		t.Errorf("query %v", m)
	}

	// Several windows go each with its own range, of a batched source alone.
	q = countSearch(true)
	req, err = NewSearchRequest(q, windowsOf(q, 3))
	if err != nil {
		t.Fatal(err)
	}
	body.Queries = nil
	json.Unmarshal(req.Body, &body)
	if len(body.Queries) != 3 || body.Queries[2]["refId"] != "A~2" || body.Queries[2]["timeRange"] == nil {
		t.Errorf("batch %v", body.Queries)
	}
	if len(req.Headers) != 3 || req.Headers[2] != [2]string{"X-Query-V2", "true"} {
		t.Errorf("headers %v", req.Headers)
	}
	if _, err := NewSearchRequest(countSearch(false), windowsOf(q, 2)); err == nil {
		t.Error("two windows of a source that isn't batched")
	}
}

// fakeQueries answers /api/ds/query with answer for each query of a request.
type fakeQueries struct {
	mu    sync.Mutex
	sizes []int
	// answer is one query's result, by its index in the request and its
	// window; status other than 200 is the whole response's.
	answer func(n, i int, from, to int64) (string, int)
}

func (f *fakeQueries) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/api/ds/query" || r.Header.Get("Authorization") != "Bearer glsa_viewer" {
		http.Error(w, "no", http.StatusForbidden)
		return
	}
	b, _ := io.ReadAll(r.Body)
	var body struct {
		Queries []struct {
			RefID     string
			TimeRange *struct{ From, To string }
		}
		From, To string
	}
	json.Unmarshal(b, &body)
	f.mu.Lock()
	f.sizes = append(f.sizes, len(body.Queries))
	f.mu.Unlock()
	results, code := []string{}, http.StatusOK
	for i, q := range body.Queries {
		from, to := body.From, body.To
		if q.TimeRange != nil {
			from, to = q.TimeRange.From, q.TimeRange.To
		}
		a, _ := strconv.ParseInt(from, 10, 64)
		b, _ := strconv.ParseInt(to, 10, 64)
		res, status := f.answer(len(body.Queries), i, a, b)
		if status != http.StatusOK {
			code = status
		}
		results = append(results, fmt.Sprintf("%q: %s", q.RefID, res))
	}
	w.WriteHeader(code)
	fmt.Fprintf(w, `{"results": {%s}}`, strings.Join(results, ", "))
}

// series is a result of one series of one point, at the window's end.
func series(at int64, v string) string {
	return fmt.Sprintf(`{"status": 200, "frames": [{"schema": {"fields": [{"name": "time", "type": "time"}, {"name": "Value", "type": "number", "labels": {"host": "a"}}]}, "data": {"values": [[%d], [%s]]}}]}`, at, v)
}

func listedAsElastic(string) string { return rules.KindElasticsearch }

func searching(t *testing.T, f *fakeQueries) (*GrafanaSearch, *[]string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("glsa_viewer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	warned := []string{}
	return &GrafanaSearch{Base: srv.URL, TokenFile: token, Agent: "lapilli/test", PluginOf: listedAsElastic, Warn: func(s string) { warned = append(warned, s) }}, &warned
}

func search(g *GrafanaSearch, q rules.Search, n int) ([]replay.SearchAnswer, error) {
	out := make([]replay.SearchAnswer, 0, n)
	err := g.Search(context.Background(), q, windowsOf(q, n), func(i int, a replay.SearchAnswer) error {
		if i != len(out) {
			return fmt.Errorf("answer %d out of order", i)
		}
		out = append(out, a)
		return nil
	})
	return out, err
}

func TestSearchBatches(t *testing.T) {
	// Each window's answer is its own: the minutes it ends after searchAt.
	ok := func(_, _ int, _, to int64) (string, int) {
		return series(to, strconv.FormatInt((to-searchAt.UnixMilli())/60_000, 10)), 200
	}
	t.Run("batched", func(t *testing.T) {
		f := &fakeQueries{answer: ok}
		g, _ := searching(t, f)
		got, err := search(g, countSearch(true), 130)
		if err != nil || len(got) != 130 {
			t.Fatal(len(got), err)
		}
		// The first batch is checked once: one of its evaluations asked alone.
		if !reflect.DeepEqual(f.sizes, []int{60, 1, 60, 10}) {
			t.Errorf("requests of %v", f.sizes)
		}
		if a := got[61]; len(a.Series) != 1 || a.Series[0].Labels["host"] != "a" || a.Series[0].Values[0] != 61 || !a.Documents {
			t.Errorf("answer %+v", a)
		}
	})
	t.Run("one a request", func(t *testing.T) {
		f := &fakeQueries{answer: ok}
		g, _ := searching(t, f)
		if _, err := search(g, countSearch(false), 3); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f.sizes, []int{1, 1, 1}) {
			t.Errorf("requests of %v", f.sizes)
		}
	})
	t.Run("a failed query splits the batch", func(t *testing.T) {
		f := &fakeQueries{answer: func(n, i int, from, to int64) (string, int) {
			if n > 1 {
				return `{"status": 400, "error": "Trying to create too many buckets"}`, 400
			}
			return series(to, "1"), 200
		}}
		g, _ := searching(t, f)
		got, err := search(g, countSearch(true), 4)
		if err != nil || len(got) != 4 {
			t.Fatal(len(got), err)
		}
		if !reflect.DeepEqual(f.sizes, []int{4, 2, 1, 1, 2, 1, 1}) {
			t.Errorf("requests of %v", f.sizes)
		}
	})
	t.Run("one that fails alone is the rule's", func(t *testing.T) {
		f := &fakeQueries{answer: func(n, i int, from, to int64) (string, int) {
			return `{"status": 400, "error": "failed to parse query\u001b[31m"}`, 400
		}}
		g, _ := searching(t, f)
		_, err := search(g, countSearch(false), 2)
		if err == nil || !strings.Contains(err.Error(), "failed to parse query") || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("err %q", err)
		}
		if len(f.sizes) != 1 {
			t.Errorf("requests of %v", f.sizes)
		}
	})
	t.Run("times outside their windows unbatch the source", func(t *testing.T) {
		// A source that hands every query the request's range, as one with
		// no X-Query-V2 does.
		var last int64
		f := &fakeQueries{}
		f.answer = func(n, i int, from, to int64) (string, int) {
			if n > 1 {
				if i == 0 {
					last = to + int64(n-1)*60_000
				}
				return series(last, "1"), 200
			}
			return series(to, "1"), 200
		}
		g, warned := searching(t, f)
		got, err := search(g, countSearch(true), 4)
		if err != nil || len(got) != 4 {
			t.Fatal(len(got), err)
		}
		if _, err := search(g, countSearch(true), 2); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f.sizes, []int{4, 1, 1, 1, 1, 1, 1}) {
			t.Errorf("requests of %v", f.sizes)
		}
		if len(*warned) != 1 || !strings.Contains((*warned)[0], "es") {
			t.Errorf("warned %v", *warned)
		}
	})
}

// An answer past a bound, or of a shape that isn't read, fails the rule's
// search and is never guessed at.
func TestSearchBounds(t *testing.T) {
	frame := func(fields, values string) string {
		return fmt.Sprintf(`{"status": 200, "frames": [{"schema": {"fields": [%s]}, "data": {"values": [%s]}}]}`, fields, values)
	}
	num := `{"name": "Value", "type": "number"}`
	tm := `{"name": "time", "type": "time"}`
	at := strconv.FormatInt(searchAt.UnixMilli(), 10)
	long := strings.Repeat("v", maxLabelBytes+1)
	many := map[string]string{}
	for i := range maxSeriesLabels + 1 {
		many["l"+strconv.Itoa(i)] = "v"
	}
	manyJSON, _ := json.Marshal(many)
	column := func(n int, v string) string { return "[" + strings.TrimSuffix(strings.Repeat(v+",", n), ",") + "]" }
	for name, tc := range map[string]struct{ result, want string }{
		"two numbers":    {frame(tm+","+num+","+num, "["+at+"],[1],[1]"), "isn't a shape"},
		"a boolean":      {frame(tm+`,{"name": "b", "type": "boolean"}`, "["+at+"],[true]"), "isn't a shape"},
		"values short":   {frame(tm+","+num, "["+at+"]"), "don't match"},
		"times short":    {frame(tm+","+num, "["+at+"],[1,2]"), "times don't match"},
		"a long label":   {frame(tm+`,{"name": "Value", "type": "number", "labels": {"host": "`+long+`"}}`, "["+at+"],[1]"), "label"},
		"many labels":    {frame(tm+`,{"name": "Value", "type": "number", "labels": `+string(manyJSON)+`}`, "["+at+"],[1]"), "label"},
		"many points":    {frame(tm+","+num, column(8, at)+","+column(8, "1")), "points a series"},
		"a long table":   {frame(`{"name": "host", "type": "string"},`+num, column(maxSearchFrames+1, `"a"`)+","+column(maxSearchFrames+1, "1")), "points a series"},
		"not the answer": {`"nonsense"`, "isn't what its query API answers"},
	} {
		f := &fakeQueries{answer: func(int, int, int64, int64) (string, int) { return tc.result, 200 }}
		g, _ := searching(t, f)
		if _, err := search(g, countSearch(false), 1); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want %q", name, err, tc.want)
		}
	}

	// Frames of no rows or fields are no data; NaN and the infinities, which
	// frame JSON writes as null, are read back; a table's strings are labels.
	f := &fakeQueries{answer: func(int, int, int64, int64) (string, int) {
		return `{"status": 200, "frames": [{"schema": {"fields": []}, "data": {"values": []}},
			{"schema": {"fields": [{"name": "host", "type": "string"}, ` + num + `]}, "data": {"values": [["a", "b"], [null, 2]], "entities": [null, {"NaN": [0]}]}}]}`, 200
	}}
	g, _ := searching(t, f)
	got, err := search(g, countSearch(false), 1)
	if err != nil {
		t.Fatal(err)
	}
	if a := got[0]; len(a.Series) != 2 || !a.Series[0].Number || a.Series[0].Labels["host"] != "a" || a.Series[0].Values[0] == a.Series[0].Values[0] || a.Series[1].Values[0] != 2 {
		t.Errorf("answer %+v", a)
	}

	// The points of an answer's evaluations together count against
	// --max-samples: a batch past it is split, and one evaluation past it is
	// the rule's error.
	f = &fakeQueries{answer: func(_, i int, _, to int64) (string, int) { return series(to, "1"), 200 }}
	g, _ = searching(t, f)
	g.MaxSamples = 3
	if got, err := search(g, countSearch(true), 4); err != nil || len(got) != 4 || f.sizes[0] != 4 || f.sizes[1] != 2 {
		t.Errorf("a batch past --max-samples: %d %v %v", len(got), err, f.sizes)
	}
	f = &fakeQueries{answer: func(_, _ int, _, to int64) (string, int) {
		at := fmt.Sprintf("%d,%d,%d,%d", to, to, to, to)
		return fmt.Sprintf(`{"status": 200, "frames": [{"schema": {"fields": [%s, %s]}, "data": {"values": [[%s], [1,2,3,4]]}}]}`, tm, num, at), 200
	}}
	g, _ = searching(t, f)
	g.MaxSamples = 3
	if _, err := search(g, countSearch(true), 2); err == nil || !strings.Contains(err.Error(), "--max-samples 3") {
		t.Errorf("past --max-samples: %v", err)
	}

	g.Base = "http://grafana.example.com"
	if _, err := search(g, countSearch(false), 1); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("plain http: %v", err)
	}
}

// table is a result of a numeric table of one row.
func table(v int64) string {
	return fmt.Sprintf(`{"status": 200, "frames": [{"schema": {"fields": [{"name": "host", "type": "string"}, {"name": "Count", "type": "number"}]}, "data": {"values": [["a"], [%d]]}}]}`, v)
}

// A Grafana that doesn't give each query of a batch its own range answers
// tables, which have no times, alike and wrong: a batch is checked until one
// shows it can tell its evaluations apart.
func TestSearchBatchCheck(t *testing.T) {
	want := func(t *testing.T, got []replay.SearchAnswer, err error, q rules.Search, n int) {
		t.Helper()
		if err != nil || len(got) != n {
			t.Fatal(len(got), err)
		}
		for i, w := range windowsOf(q, n) {
			if v := got[i].Series[0].Values[0]; v != float64(w.To.UnixMilli()) {
				t.Fatalf("evaluation %d answered another window's %v", i, v)
			}
		}
	}
	for name, broken := range map[string]func(body, n int, from, to int64) int64{
		"the first query's range for all": func(_, _ int, from, to int64) int64 { return to },
		// A proxy that drops X-Query-V2: every query has the request's.
		"the request's range for all": func(_, n int, from, to int64) int64 { return to + int64(n-1)*60_000 },
	} {
		t.Run(name, func(t *testing.T) {
			var at int64
			f := &fakeQueries{}
			f.answer = func(n, i int, from, to int64) (string, int) {
				if n == 1 {
					return table(to), 200
				}
				if i == 0 {
					at = broken(0, n, from, to)
				}
				return table(at), 200
			}
			g, warned := searching(t, f)
			got, err := search(g, countSearch(true), 60)
			want(t, got, err, countSearch(true), 60)
			if len(*warned) != 1 {
				t.Errorf("warned %v", *warned)
			}
		})
	}
	t.Run("answers that can't tell are checked again", func(t *testing.T) {
		f := &fakeQueries{answer: func(_, _ int, _, _ int64) (string, int) { return table(7), 200 }}
		g, _ := searching(t, f)
		if _, err := search(g, countSearch(true), 130); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f.sizes, []int{60, 1, 60, 1, 10, 1}) {
			t.Errorf("requests of %v", f.sizes)
		}
	})
	t.Run("an earlier window's range ends short of the later ones'", func(t *testing.T) {
		var n, first atomic.Int64
		f := &fakeQueries{}
		f.answer = func(size, i int, from, to int64) (string, int) {
			// Honest until the check is done.
			if size == 1 || n.Load() < 60 {
				n.Add(1)
				return series(to, strconv.FormatInt(to, 10)), 200
			}
			if i == 0 {
				first.Store(to)
			}
			return series(first.Load(), "1"), 200
		}
		g, warned := searching(t, f)
		got, err := search(g, countSearch(true), 120)
		want(t, got, err, countSearch(true), 120)
		if len(*warned) != 1 {
			t.Errorf("warned %v", *warned)
		}
	})
}

// A batch is never larger than the model's own estimate allows, however
// little the answers before it held.
func TestSearchBatchNeverGrows(t *testing.T) {
	q := countSearch(true)
	q.Model["bucketAggs"] = []any{map[string]any{"id": "3", "type": "terms", "field": "host", "settings": map[string]any{"size": "500"}},
		map[string]any{"id": "2", "type": "date_histogram", "settings": map[string]any{"interval": "1s"}}}
	f := &fakeQueries{answer: func(_, _ int, _, to int64) (string, int) { return series(to, "1"), 200 }}
	g, _ := searching(t, f)
	if _, err := search(g, q, 12); err != nil {
		t.Fatal(err)
	}
	if most := slices.Max(f.sizes); most > q.Batch() {
		t.Errorf("requests of %v, the model allows %d", f.sizes, q.Batch())
	}
}

// An answer of far more values than the query asks for is refused before it
// is read, and a batch of them split.
func TestSearchAnswerValues(t *testing.T) {
	nulls := strings.Repeat("null,", 3_000_000) + "null"
	f := &fakeQueries{answer: func(_, _ int, _, _ int64) (string, int) {
		return fmt.Sprintf(`{"status": 200, "frames": [{"schema": {"fields": [{"name": "Value", "type": "number"}]}, "data": {"values": [[%s]]}}]}`, nulls), 200
	}}
	g, _ := searching(t, f)
	_, err := search(g, countSearch(true), 2)
	if err == nil || !strings.Contains(err.Error(), "more values than") {
		t.Errorf("err %v", err)
	}
	if !reflect.DeepEqual(f.sizes, []int{2, 1}) {
		t.Errorf("requests of %v", f.sizes)
	}
	if n := jsonValues([]byte(`{"a":"[,{\\\",","b":[1,2]}`)); n != 4 {
		t.Errorf("counted %d", n)
	}
}

// A data source is searched only while Grafana's frontend settings list it
// as of the rule's type.
func TestSearchListedPlugin(t *testing.T) {
	for name, of := range map[string]func(string) string{
		"not listed":     nil,
		"another type":   func(string) string { return "postgres" },
		"another uid":    func(uid string) string { return map[string]string{"other": rules.KindElasticsearch}[uid] },
		"the other kind": func(string) string { return rules.KindOpenSearch },
	} {
		f := &fakeQueries{answer: func(_, _ int, _, to int64) (string, int) { return series(to, "1"), 200 }}
		g, _ := searching(t, f)
		g.PluginOf = of
		if _, err := search(g, countSearch(true), 2); err == nil || len(f.sizes) != 0 {
			t.Errorf("%s: %v, requests %v", name, err, f.sizes)
		}
	}
}
