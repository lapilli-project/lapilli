package source

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/datadog"
	"lapilli.dev/internal/prom"
)

// TestCountedByAPI: what Grafana's data source proxy is asked is counted
// as Grafana's, --loki's as Loki's, and --prometheus's as Prometheus's, and
// Datadog's and New Relic's as their own, never by a URL or a data source's name.
func TestCountedByAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	defer srv.Close()
	var n prom.Counts
	ctx := prom.Counting(context.Background(), &n)
	t0 := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	p, err := Prometheus{URL: srv.URL}.History(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []interface {
		QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]prom.Series, error)
	}{GrafanaLoki(srv.URL, "", "test", "lk", nil), Loki{URL: srv.URL}.History("test"), p, datadogAt(t), newRelicAt(t)} {
		if _, err := h.QueryRange(ctx, `count_over_time({app="shop"}[5m])`, t0, t0.Add(time.Hour), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	for _, api := range prom.APIs {
		if got := n.Of(api).Answers["2xx"]; got != 1 {
			t.Errorf("%s: %d", api, got)
		}
	}
}

type answering string

func (a answering) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(a)))}, nil
}

// datadogAt is a Datadog that answers no series.
func datadogAt(t *testing.T) *datadog.Client {
	t.Helper()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("made-up-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := datadog.New(datadog.Options{Base: "https://api.datadoghq.com", Keys: datadog.Keys{TokenFile: token}, PerHour: 3600000,
		Transport: answering(`{"data":{"attributes":{"series":[],"times":[],"values":[]}}}`), Now: func() time.Time { return time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type askedOnce struct{ n *NerdGraph }

func (a askedOnce) QueryRange(ctx context.Context, _ string, _, _ time.Time, _ time.Duration) ([]prom.Series, error) {
	_, err := a.n.Conditions(ctx)
	return nil, err
}

// newRelicAt is a New Relic with no conditions, asked for them once.
func newRelicAt(t *testing.T) askedOnce {
	t.Helper()
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("made-up-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := NewNerdGraph("https://api.newrelic.com/graphql?account=1", key, "test")
	if err != nil {
		t.Fatal(err)
	}
	n.Transport = answering(`{"data":{"actor":{"account":{"alerts":{"nrqlConditionsSearch":{"nrqlConditions":[],"nextCursor":null}}}}}}`)
	return askedOnce{n}
}
