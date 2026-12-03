package serve

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

const (
	hidPromURL  = "http://prom.internal.example:9090"
	hidGrafana  = "https://grafana.internal.example/"
	hidRulerURL = "http://ruler.internal.example:8080/prometheus"
)

// addressed is a server given the addresses of the services it reads.
func addressed(t *testing.T) *Server {
	t.Helper()
	s := dependsServer(t, onCalls)
	s.cfg.Prometheus, s.cfg.Grafana, s.cfg.Ruler = hidPromURL, hidGrafana, hidRulerURL
	return s
}

// Each address serve was given, and its host, is said by the flag that gave
// it to a reader who isn't an admin, once for each place it is said; an
// admin reads the text as it is.
func TestHideAddresses(t *testing.T) {
	parallel(t)
	s := addressed(t)
	text := `Get "http://prom.internal.example:9090/api/v1/query_range?query=up": dial tcp prom.internal.example:9090: refused; ` +
		`https://grafana.internal.example/api/x and ruler.internal.example:8080 via http://ruler.internal.example:8080/prometheus`
	got := s.hideAddresses(text, false)
	for _, leak := range []string{"internal.example", "9090", "8080"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q is still said: %s", leak, got)
		}
	}
	if strings.Count(got, "--prometheus") != 2 || strings.Count(got, "--grafana") != 1 || strings.Count(got, "--ruler") != 2 {
		t.Errorf("each place says its flag once: %s", got)
	}
	if !strings.Contains(got, "/api/v1/query_range?query=up") {
		t.Errorf("the rest of the text is kept: %s", got)
	}
	if s.hideAddresses(text, true) != text {
		t.Error("an admin doesn't read the text as it is")
	}
}

// An in-cluster service's name with no dot and no port is hidden where its
// URL is said, and not where the same word is the text's own.
func TestHideAddressesBareHost(t *testing.T) {
	parallel(t)
	s := addressed(t)
	s.cfg.Prometheus = "http://prometheus"
	got := s.hideAddresses(`prometheus answered 503: Get "http://prometheus/api/v1/query": EOF`, false)
	if want := `prometheus answered 503: Get "--prometheus/api/v1/query": EOF`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The banner's errors that aren't classified, a run's error and a rule's
// failure on the run history and in the API, the service graph's error on the
// Settings page, and the impact signals' read again: a viewer and an editor
// read the flag where an admin reads the address.
func TestAddressesAnAdminsAlone(t *testing.T) {
	parallel(t)
	s := addressed(t)
	ctx := context.Background()
	bad := `reading the rules: Get "` + hidPromURL + `/api/v1/rules": dial tcp 10.9.8.7:9090: i/o timeout (` + hidRulerURL + `)`
	s.fail("reading the rules", errors.New(bad))
	if err := s.l.AddRun(ctx, ledger.Run{Kind: "hourly", Started: s.now(), Finished: s.now(), From: s.now().Add(-time.Hour), To: s.now(),
		Error: bad, Failed: map[string]string{"SomeRule": bad}}); err != nil {
		t.Fatal(err)
	}
	if err := s.l.SetEdgesStatus(ctx, ledger.EdgesStatus{Key: s.dependsOf(nil).graphKey(), Error: bad, At: s.now(), Tries: 1, Next: s.now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for _, p := range []string{"/", "/runs", "/api/v1/runs", "/settings?tab=graph"} {
		for _, who := range []string{"carl@example.com", "bo@example.com"} {
			code, body := askAs(t, h, http.MethodGet, p, nil, who, "same-origin")
			if code != http.StatusOK || strings.Contains(body, "prom.internal.example") || strings.Contains(body, "ruler.internal.example") {
				t.Errorf("%s, %s: %d, an address is shown", who, p, code)
			}
			if !strings.Contains(body, "--prometheus") {
				t.Errorf("%s, %s: the flag isn't said", who, p)
			}
		}
		if _, body := askAs(t, h, http.MethodGet, p, nil, "ana@example.com", "same-origin"); !strings.Contains(body, "prom.internal.example") {
			t.Errorf("%s: an admin doesn't read the address", p)
		}
	}
}

// The read again of the impact criteria, a named signal's, and a try's error,
// said to someone who isn't an admin, hide the addresses.
func TestSettingsViewHidesAddresses(t *testing.T) {
	parallel(t)
	s := addressed(t)
	bad := "Get \"" + hidPromURL + "/api/v1/query_range\": refused"
	v := settingsView{Criteria: &criteriaView{
		Again: &againView{Err: bad}, Named: []namedView{{Again: &againView{Err: bad}}}, Tried: &impactTry{Err: bad},
		SignalsTried: &signalsTry{Err: bad}, Depends: &dependsView{Err: bad, Tried: &dependsTry{Err: bad}}}}
	s.hideSettingsAddresses(&v)
	c := v.Criteria
	for what, got := range map[string]string{"again": c.Again.Err, "named": c.Named[0].Again.Err, "try": c.Tried.Err, "signals": c.SignalsTried.Err,
		"graph": c.Depends.Err, "graph try": c.Depends.Tried.Err} {
		if strings.Contains(got, "internal.example") || !strings.Contains(got, "--prometheus") {
			t.Errorf("%s: %q", what, got)
		}
	}
}
