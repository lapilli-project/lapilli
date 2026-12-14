package preflight

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/serve"
	"lapilli.dev/internal/source"
)

// The one POST of a search goes with the body built from the rule, byte for
// byte, and the replay's headers; nothing else does.
func TestSearchAllowlist(t *testing.T) {
	q := rules.Search{Ref: "A", UID: "es", Type: rules.KindElasticsearch, From: 5 * time.Minute,
		Model: map[string]any{"refId": "A", "query": "status:500", "metrics": []any{map[string]any{"id": "1", "type": "count"}}}}
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	w := replay.SearchWindow{From: at.Add(-5 * time.Minute), To: at}
	p := &run{al: newAllowlist(time.Now), c: Config{Serve: serve.Config{Grafana: "https://grafana.example.com/g"}}}
	if err := p.allowSearch(&queryAsk{uid: "es", search: &q, window: w}); err != nil {
		t.Fatal(err)
	}
	built, err := source.NewSearchRequest(q, []replay.SearchWindow{w})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, url string, body []byte, more ...string) error {
		t.Helper()
		req, err := http.NewRequest(method, url, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "lapilli/test")
		req.Header.Set("Authorization", "Bearer glsa_viewer")
		for _, h := range built.Headers {
			req.Header.Set(h[0], h[1])
		}
		for i := 0; i+1 < len(more); i += 2 {
			req.Header.Set(more[i], more[i+1])
		}
		return p.al.check(req)
	}
	const url = "https://grafana.example.com/g/api/ds/query"
	if err := send(http.MethodPost, url, built.Body); err != nil {
		t.Fatalf("the search itself: %v", err)
	}
	other := bytes.Replace(built.Body, []byte("status:500"), []byte("status:200"), 1)
	for name, err := range map[string]error{
		"another body":   send(http.MethodPost, url, other),
		"more body":      send(http.MethodPost, url, append(bytes.Clone(built.Body), ' ')),
		"another header": send(http.MethodPost, url, built.Body, "X-Query-V2", "true"),
		"a changed one":  send(http.MethodPost, url, built.Body, "X-Cache-Skip", "false"),
		"another path":   send(http.MethodPost, "https://grafana.example.com/g/api/ds/query/x", built.Body),
		"a query":        send(http.MethodPost, url+"?ds_type=x", built.Body),
		"another host":   send(http.MethodPost, "https://other.example.com/g/api/ds/query", built.Body),
		"a PUT":          send(http.MethodPut, url, built.Body),
	} {
		if err != ErrOffList {
			t.Errorf("%s: %v", name, err)
		}
	}
}
