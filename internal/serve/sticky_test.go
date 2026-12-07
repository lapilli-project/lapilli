package serve

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// Where a Loki's ruler runs a group is read again at each look, from the
// group's last evaluation, which comes a little later each time, a
// millisecond across at times. The place held stays for a move of a
// millisecond, so the key rules are kept under (it carries the places)
// stays, and nothing is parsed again; one that moves more is the new place.
func TestServeLokiPlacesStickWithinAMillisecond(t *testing.T) {
	// Not parallel: it counts namedReads, which every test adds to.
	var last atomic.Value
	last.Store("2026-11-13T09:00:17.0004Z")
	lokiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loki/api/v1/rules":
			fmt.Fprint(w, "shop:\n    - name: api\n      rules:\n        - alert: LogErrors\n          expr: sum(count_over_time({app=\"c\"} |= \"error\" [5m])) > 5\n")
		case "/prometheus/api/v1/rules":
			fmt.Fprintf(w, `{"status":"success","data":{"groups":[{"name":"api","file":"shop","interval":60,"lastEvaluation":%q}]}}`, last.Load())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lokiSrv.Close()
	s, _ := server(t, func(c *Config) { c.Loki, c.LokiLoaded = lokiSrv.URL, true })
	ctx := context.Background()
	raw := ""
	look := func(at string) time.Duration {
		t.Helper()
		last.Store(at)
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		s.places.Lock()
		defer s.places.Unlock()
		return s.places.m[rules.Place{Namespace: "shop", Group: "api"}]
	}
	reads := func() int64 {
		t.Helper()
		before := namedReads.Load()
		if _, err := s.versions(ctx, now.Add(-time.Hour), now); err != nil {
			t.Fatal(err)
		}
		return namedReads.Load() - before
	}
	if got := look("2026-11-13T09:00:17.0004Z"); got != 17*time.Second {
		t.Fatalf("placed at %v", got)
	}
	if reads() == 0 {
		t.Fatal("the first parse read nothing")
	}
	// A millisecond later by the floor, 0.6 of one by the clock.
	if got := look("2026-11-13T09:00:17.0010Z"); got != 17*time.Second {
		t.Errorf("moved to %v by a millisecond", got)
	}
	if n := reads(); n != 0 {
		t.Errorf("%d versions parsed again for a millisecond", n)
	}
	// Later by the minute, the same lag.
	if got := look("2026-11-13T09:01:17.0010Z"); got != 17*time.Second || reads() != 0 {
		t.Errorf("a minute on: %v", got)
	}
	// Three milliseconds: the group runs elsewhere.
	if got := look("2026-11-13T09:02:17.0034Z"); got != 17*time.Second+3*time.Millisecond {
		t.Errorf("moved by 3ms: placed at %v", got)
	}
	if n := reads(); n == 0 {
		t.Error("a group moved by 3ms and nothing was parsed again")
	}
}

// A listing of a Prometheus-style server, read again, keeps a group where it
// was within a millisecond; the tag follows.
func TestListingSticky(t *testing.T) {
	read := func(last string) *rules.Listing {
		l, err := rules.ReadListing([]byte(`{"status":"success","data":{"groups":[{"name":"a","file":"/f","interval":60,"lastEvaluation":"` + last + `"},{"name":"b","file":"/f","interval":60,"lastEvaluation":"` + last + `"}]}}`))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	held := read("2026-11-13T09:00:17.9996Z")
	for _, c := range []struct {
		last string
		same bool
	}{
		{"2026-11-13T09:00:17.9996Z", true},
		{"2026-11-13T09:01:17.9999Z", true},
		// Past the second's end: a millisecond on, and the tag as it was.
		{"2026-11-13T09:02:18.0004Z", true},
		{"2026-11-13T09:02:18.0034Z", false},
	} {
		got := read(c.last).Sticky(held)
		if (got.Tag() == held.Tag()) != c.same {
			t.Errorf("%s: tag same %v, want %v", c.last, got.Tag() == held.Tag(), c.same)
		}
	}
}
