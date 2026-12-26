package preflight

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/datadog"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/serve"
)

const ddSiteURL = "https://api.datadoghq.com"

// The preflight sends Datadog the three reads Lapilli makes, signed, to its
// site, and nothing else.
func TestAllowDatadog(t *testing.T) {
	now := time.Now()
	c := Config{Serve: serve.Config{Alarms: []serve.AlarmsAt{{Source: "datadog-prod", URL: ddSiteURL}}}}
	p := &run{c: c, al: newAllowlist(func() time.Time { return now }), now: now}
	p.allowAll()
	query := `{"data":{"type":"timeseries_request","attributes":{"from":1,"to":2,"interval":1,"queries":[{"data_source":"metrics","name":"a","query":"q"}]}}}`
	for _, x := range []struct {
		what, method, url, body, keys string
		ok                            bool
	}{
		{"the list", "GET", "/api/v1/monitor?id_offset=0&page_size=100", "", "keys", true},
		{"a metric", "GET", "/api/v1/metrics/checkout.latency", "", "token", true},
		{"a query", "POST", "/api/v2/query/timeseries", query, "keys", true},
		{"unsigned", "GET", "/api/v1/monitor?id_offset=0&page_size=100", "", "", false},
		{"by page", "GET", "/api/v1/monitor?page=0&page_size=100", "", "keys", false},
		{"one monitor", "GET", "/api/v1/monitor/7", "", "keys", false},
		{"more of a list", "GET", "/api/v1/monitor?id_offset=0&page_size=1000", "", "keys", false},
		{"another parameter", "GET", "/api/v1/monitor?id_offset=0&page_size=100&with_downtimes=true", "", "keys", false},
		{"a monitor made", "POST", "/api/v1/monitor", `{}`, "keys", false},
		{"a metric changed", "PUT", "/api/v1/metrics/checkout.latency", `{}`, "keys", false},
		{"under a metric", "GET", "/api/v1/metrics/a/b", "", "keys", false},
		{"another query", "POST", "/api/v2/query/timeseries", strings.Replace(query, "metrics", "logs", 1), "keys", false},
		{"a query with more", "POST", "/api/v2/query/timeseries", strings.Replace(query, `"from"`, `"formulas":[],"from"`, 1), "keys", false},
	} {
		r, err := http.NewRequest(x.method, ddSiteURL+x.url, strings.NewReader(x.body))
		if err != nil {
			t.Fatal(err)
		}
		switch x.keys {
		case "keys":
			r.Header.Set("DD-API-KEY", "k")
			r.Header.Set("DD-APPLICATION-KEY", "a")
		case "token":
			r.Header.Set("Authorization", "Bearer t")
		}
		if err := p.al.check(r); (err == nil) != x.ok {
			t.Errorf("%s: %v, want allowed %v", x.what, err, x.ok)
		}
	}
	r, _ := http.NewRequest("GET", "https://api.datadoghq.eu/api/v1/metrics/a", nil)
	r.Header.Set("Authorization", "Bearer t")
	if p.al.check(r) == nil {
		t.Error("another site is asked")
	}
}

// A monitor isn't a Prometheus rule: beside the runs it costs, each run, its
// lookback and two hourly counts, and each metric's type once a day; a long
// list is read in more than one page.
func TestEstimateDatadog(t *testing.T) {
	monitor := func(id int64, why string) rules.Rule {
		return rules.Rule{Name: "m", Cloud: rules.CloudDatadog, Unsupported: why, Namespace: "datadog-prod", Monitor: &rules.Monitor{
			ID: id, Query: rules.MonitorQuery{TimeAgg: "avg", Window: 5 * time.Minute, Unit: "m", SpaceAgg: "avg", Metric: "a.b", Op: ">"}}}
	}
	rs := []rules.Rule{monitor(1, "")}
	if got := replayable(rs); len(got) != 0 {
		t.Errorf("a monitor is replayable against Prometheus: %v", got)
	}
	c := config()
	c.Serve.Alarms = []serve.AlarmsAt{{Source: "datadog-prod", URL: ddSiteURL}}
	p := newRun(c)
	p.beside(context.Background(), &read{all: rs})
	b := p.r.Estimates.Beside
	// A day of hourly runs, three requests each, and one type.
	if b == nil || b.By["datadog"] != 24*3+1 || b.By["alarms"] != 144 {
		t.Errorf("%+v", b)
	}
	for i := range 150 {
		rs = append(rs, monitor(int64(i+2), "it isn't"))
	}
	p = newRun(c)
	p.beside(context.Background(), &read{all: rs})
	if b := p.r.Estimates.Beside; b == nil || b.By["datadog"] != 24*3+1 || b.By["alarms"] != 2*144 {
		t.Errorf("%+v", b)
	}
}

// What the client itself sends, every kind of request it makes, is allowed.
func TestAllowDatadogClient(t *testing.T) {
	now := time.Now()
	c := Config{Serve: serve.Config{Alarms: []serve.AlarmsAt{{Source: "datadog-prod", URL: ddSiteURL}}}}
	p := &run{c: c, al: newAllowlist(func() time.Time { return now }), now: now}
	p.allowAll()
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("test-key-0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, keys := range []datadog.Keys{{TokenFile: key}, {APIKeyFile: key, AppKeyFile: key}} {
		sent := map[string]int{}
		dd, err := datadog.New(datadog.Options{Base: ddSiteURL, UserAgent: "lapilli/test", Keys: keys, PerHour: 36000000, Now: func() time.Time { return now },
			Transport: sends(func(r *http.Request) (*http.Response, error) {
				if err := p.al.check(r); err != nil {
					t.Errorf("%s %s: %v", r.Method, r.URL, err)
				}
				sent[r.URL.Path]++
				body := `{"data":{"attributes":{"series":[{"group_tags":[],"query_index":0}],"times":[1777593600000,1777593900000],"values":[[1,1]]}}}`
				switch r.URL.Path {
				case "/api/v1/monitor":
					body = `[]`
				case "/api/v1/metrics/a.b":
					body = `{"type":"gauge"}`
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})})
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		if _, err := dd.Monitors(ctx); err != nil {
			t.Error(err)
		}
		if _, _, err := dd.MetricType(ctx, "a.b"); err != nil {
			t.Error(err)
		}
		// Too coarse for a minute: whether it is, is asked too.
		_, _ = dd.QueryRange(ctx, "avg:a.b{*}", now.Add(-time.Hour).Truncate(time.Hour), now.Truncate(time.Hour), time.Minute)
		if len(sent) != 3 || sent["/api/v2/query/timeseries"] < 1 {
			t.Errorf("sent %v", sent)
		}
	}
}

type sends func(*http.Request) (*http.Response, error)

func (f sends) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
