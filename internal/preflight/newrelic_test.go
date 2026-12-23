package preflight

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"lapilli.dev/internal/nrql"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/serve"
	"lapilli.dev/internal/source"
)

const nrURL = "https://api.newrelic.com/graphql?account=42"

// nrPost is a POST to NerdGraph of a body, with an API key.
func nrPost(t *testing.T, raw string, body any, key bool) *http.Request {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequest(http.MethodPost, raw, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if key {
		r.Header.Set("API-Key", "NRAK-TEST")
	}
	return r
}

// The preflight sends New Relic one of Lapilli's two documents, to its
// account, with a key: not another document, another account, a mutation,
// nor another host.
func TestAllowNewRelic(t *testing.T) {
	now := time.Now()
	c := Config{Serve: serve.Config{Alarms: []serve.AlarmsAt{{Source: "newrelic-prod", URL: nrURL}}}}
	p := &run{c: c, al: newAllowlist(func() time.Time { return now }), now: now}
	p.allowAll()
	cond, hist := source.NerdGraphDocuments[0], source.NerdGraphDocuments[1]
	for _, x := range []struct {
		what string
		url  string
		body any
		key  bool
		ok   bool
	}{
		{"the conditions", nrURL, map[string]any{"query": cond, "variables": map[string]any{"account": 42}}, true, true},
		{"a history", nrURL, map[string]any{"query": hist, "variables": map[string]any{"account": 42, "nrql": "SELECT 1"}}, true, true},
		{"a mutation", nrURL, map[string]any{"query": "mutation { x }"}, true, false},
		{"a document with more", nrURL, map[string]any{"query": cond + " mutation { x }"}, true, false},
		{"another account", "https://api.newrelic.com/graphql?account=43", map[string]any{"query": cond}, true, false},
		{"another host", "https://api.eu.newrelic.com/graphql?account=42", map[string]any{"query": cond}, true, false},
		{"without a key", nrURL, map[string]any{"query": cond}, false, false},
		{"another path", "https://api.newrelic.com/v2/graphql?account=42", map[string]any{"query": cond}, true, false},
	} {
		if err := p.al.check(nrPost(t, x.url, x.body, x.key)); (err == nil) != x.ok {
			t.Errorf("%s: %v, want allowed %v", x.what, err, x.ok)
		}
	}
	if a := p.al.asked(); a.By["alarms:newrelic-prod"] != 2 {
		t.Errorf("%+v", a)
	}
}

// New Relic's conditions are asked of New Relic, not Prometheus: beside the
// runs they cost a condition's chunks of its day and, each hour, the first
// day New Relic keeps of each data type.
func TestEstimateNewRelic(t *testing.T) {
	q, err := nrql.Parse("SELECT average(duration) FROM Transaction FACET service")
	if err != nil {
		t.Fatal(err)
	}
	cond := func(id string, w time.Duration) rules.Rule {
		return rules.Rule{Name: "n" + id, Cloud: rules.CloudNewRelic, NRQL: &nrql.Condition{ID: id, Window: w, Query: q}}
	}
	rs := []rules.Rule{cond("1", time.Minute), cond("1", time.Minute), cond("2", 5*time.Minute), cond("3", 30*time.Second)}
	// 4 (a minute) + 1 (five minutes) + 8 (thirty seconds), and the type's
	// first day each of the 24 hours.
	if got := newRelicRequests(rs); got != 4+1+8+24 {
		t.Errorf("%d requests", got)
	}
	if got := replayable(rs); len(got) != 0 {
		t.Errorf("New Relic's conditions are replayable against Prometheus: %v", got)
	}
	c := config()
	c.Serve.Alarms = []serve.AlarmsAt{{Source: "newrelic-prod", URL: nrURL}}
	p := newRun(c)
	p.beside(context.Background(), &read{all: rs})
	if b := p.r.Estimates.Beside; b == nil || b.By["newrelic"] != 4+1+8+24 || b.By["alarms"] != 144 {
		t.Errorf("%+v", b)
	}
}
