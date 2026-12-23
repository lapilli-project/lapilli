package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/datadog"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/replay"
)

// ddHeld is a site with monitors on one metric, by service: over the
// threshold for ten minutes from over, then at after, and silent from until.
type ddHeld struct {
	over, until time.Time
	after       float64
	options     map[string]any
	many        int
	clock       func() time.Time
	stall       bool // no query is answered
	mu          sync.Mutex
	steps       map[int64]bool // the intervals asked, in milliseconds
}

func (s *ddHeld) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/api/v1/monitor" {
		after, _ := strconv.Atoi(r.URL.Query().Get("id_offset"))
		out := []any{}
		for id := max(after+1, 101); id < 101+max(s.many, 1) && len(out) < 100; id++ {
			out = append(out, map[string]any{"id": id, "name": "Checkout latency", "type": "metric alert",
				"query": "avg(last_5m):avg:checkout.latency{*} by {service} > 5", "options": s.options})
		}
		return jsonAnswer(200, out)
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/metrics/") {
		return jsonAnswer(200, map[string]any{"type": "gauge"})
	}
	if s.stall {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	var b struct {
		Data struct {
			Attributes struct {
				From, To, Interval int64
				Queries            []struct{ Query string }
			}
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		return nil, err
	}
	a := b.Data.Attributes
	s.mu.Lock()
	if s.steps == nil {
		s.steps = map[int64]bool{}
	}
	s.steps[a.Interval] = true
	s.mu.Unlock()
	var times []int64
	var values []any
	for t := a.From; t < a.To; t += a.Interval {
		at := time.UnixMilli(t)
		if !at.Before(s.until) || at.After(s.clock()) {
			break
		}
		times = append(times, t)
		switch {
		case strings.Contains(a.Queries[0].Query, "'count'"):
			values = append(values, a.Interval/10000)
		case at.Before(s.over):
			values = append(values, 1)
		case at.Before(s.over.Add(10 * time.Minute)):
			values = append(values, 9)
		default:
			values = append(values, s.after)
		}
	}
	series, all := []any{}, []any{}
	if len(times) > 0 {
		series, all = append(series, map[string]any{"group_tags": []any{"service:checkout"}, "query_index": 0}), append(all, values)
	}
	return jsonAnswer(200, map[string]any{"data": map[string]any{"attributes": map[string]any{"series": series, "times": times, "values": all}}})
}

type ddTransport func(*http.Request) (*http.Response, error)

func (f ddTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonAnswer(code int, v any) (*http.Response, error) {
	b, err := json.Marshal(v)
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b))}, err
}

// ddRuns is a server of a site's monitors, and of the usual rules with
// prom, whose clock the test moves.
func ddRuns(t *testing.T, st *ddHeld, perHour float64, prom bool) (*Server, *time.Time) {
	t.Helper()
	at := now
	clock := func() time.Time { return at }
	st.clock = clock
	dd, err := datadog.New(datadog.Options{Base: ddSite, PerHour: perHour, Transport: st, Now: clock,
		Keys: datadog.Keys{TokenFile: tokenFile(t, "test-token-0123456789")}})
	if err != nil {
		t.Fatal(err)
	}
	change := func(c *Config) {
		if !prom {
			c.RulesPath = ""
		}
		c.Impact, c.ImpactFor, c.Backfill = "", 0, 24*time.Hour
		c.Alarms, c.AlarmsEvery, c.Datadog = []AlarmsAt{{Source: "datadog-prod", URL: ddSite}}, -1, dd
	}
	var s *Server
	if prom {
		s, _ = server(t, change)
	} else {
		s, _ = serverWith(t, nil, change)
	}
	s.now = clock
	return s, &at
}

// A firing stays one, on until the monitor recovers, over runs that no
// longer read what began it: silent, or between its threshold and its
// recovery one, for days.
func TestDatadogHeldOverRuns(t *testing.T) {
	never := now.Add(1000 * time.Hour)
	over := now.Add(-6 * time.Hour)
	for what, c := range map[string]struct {
		st   *ddHeld
		ends time.Duration // after now, 0 for never
	}{
		"silent": {st: &ddHeld{until: now.Add(-5 * time.Hour), after: 9, options: map[string]any{"thresholds": map[string]any{"critical": 5}}}},
		"short of recovery": {st: &ddHeld{until: never, after: 4,
			options: map[string]any{"thresholds": map[string]any{"critical": 5, "critical_recovery": 2}}}},
		"recovered": {st: &ddHeld{until: never, after: 1, options: map[string]any{"thresholds": map[string]any{"critical": 5}}}, ends: -6*time.Hour + 15*time.Minute},
		"timed out": {st: &ddHeld{until: now.Add(-5 * time.Hour), after: 9,
			options: map[string]any{"timeout_h": 24, "thresholds": map[string]any{"critical": 5}}}, ends: 19 * time.Hour},
	} {
		t.Run(what, func(t *testing.T) {
			c.st.over = over
			s, at := ddRuns(t, c.st, 36000000, false)
			ctx, raw := context.Background(), ""
			if err := s.look(ctx, &raw); err != nil {
				t.Fatal(err)
			}
			o, err := s.options(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for range 60 {
				s.runs(ctx, o)
				*at = at.Add(time.Hour)
			}
			fs, err := s.l.FiringsOn(ctx, now.Add(-5*24*time.Hour), at.Add(time.Hour), 0, 100)
			if err != nil || len(fs) != 1 {
				t.Fatalf("%d firings, %v: %+v", len(fs), err, fs)
			}
			f := fs[0]
			if d := f.Start.Sub(over); d < 0 || d > 5*time.Minute {
				t.Errorf("began %s", f.Start)
			}
			if c.ends == 0 {
				if !f.End.IsZero() {
					t.Errorf("ended %s", f.End)
				}
			} else if d := f.End.Sub(now.Add(c.ends)); f.End.IsZero() || d < -5*time.Minute || d > 5*time.Minute {
				t.Errorf("ended %s, want about %s", f.End, now.Add(c.ends))
			}
		})
	}
}

// At a rate too low for the whole list within a try, the next tries go on
// from where it stopped, and the other rules are read in the end.
func TestDatadogListedOverTries(t *testing.T) {
	st := &ddHeld{until: now, over: now, many: 150, options: map[string]any{"thresholds": map[string]any{"critical": 5}}}
	s, _ := ddRuns(t, st, 36000000, true)
	st.over = now.Add(1000 * time.Hour)
	calls := 0
	cut := ddTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/v1/monitor" {
			if calls++; calls%2 == 0 { // every second page fails, as one past its time
				return nil, fmt.Errorf("cut: %w", context.DeadlineExceeded)
			}
		}
		return st.RoundTrip(r)
	})
	dd, err := datadog.New(datadog.Options{Base: ddSite, PerHour: 36000000, Transport: cut, Now: s.now,
		Keys: datadog.Keys{TokenFile: tokenFile(t, "test-token-0123456789")}})
	if err != nil {
		t.Fatal(err)
	}
	s.alarms[0].Datadog = dd
	ctx, raw := context.Background(), ""
	for range 3 {
		if err = s.look(ctx, &raw); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	v, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	all, names, err := s.named(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	monitors := 0
	for _, r := range all {
		if r.Monitor != nil {
			monitors++
		}
	}
	slices.Sort(names)
	if monitors != 150 || len(all) == 150 || len(slices.Compact(names)) != len(all) {
		t.Errorf("%d monitors of %d rules, %d names", monitors, len(all), len(names))
	}
}

// Monitors of one name and the same tags are two rules, told apart by their
// IDs, and a read later is no new version of them.
func TestDatadogSameName(t *testing.T) {
	st := &ddHeld{until: now, over: now, many: 2, options: map[string]any{"thresholds": map[string]any{"critical": 5}}}
	s, _ := ddRuns(t, st, 36000000, false)
	ctx := context.Background()
	for range 2 {
		raw := ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
	}
	v, _, err := s.l.Latest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	all, names, err := s.named(ctx, v.ID)
	if err != nil || len(all) != 2 || names[0] == names[1] || identity(all[0]) == identity(all[1]) {
		t.Errorf("%v %v", names, err)
	}
	if v.ID != 1 {
		t.Errorf("version %d", v.ID)
	}
}

// --datadog-step is how finely a run asks for the points.
func TestDatadogStep(t *testing.T) {
	st := &ddHeld{until: now, over: now.Add(-time.Hour), after: 1, options: map[string]any{"thresholds": map[string]any{"critical": 5}}}
	s, _ := ddRuns(t, st, 36000000, false)
	s.cfg.DatadogStep = 20 * time.Second
	ctx, raw := context.Background(), ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.runs(ctx, o)
	if !st.steps[20000] || st.steps[60000] {
		t.Errorf("asked at %v ms", st.steps)
	}
}

// Datadog too slow for a run to finish cuts it no shorter than spares it
// anything: the other rules, which finish, aren't replayed an hour at a time
// for its monitors, which are kept to replay later. With monitors alone,
// a run is cut to --every.
func TestDatadogSlowCutsRunsLittle(t *testing.T) {
	for _, prom := range []bool{true, false} {
		st := &ddHeld{until: now, over: now, options: map[string]any{"thresholds": map[string]any{"critical": 5}}}
		s, _ := ddRuns(t, st, 36000000, prom)
		ctx, raw := context.Background(), ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		o, err := s.options(ctx)
		if err != nil {
			t.Fatal(err)
		}
		f := ledger.Found{Run: ledger.Run{Failed: map[string]string{}}}
		v, _, err := s.l.Latest(ctx)
		if err != nil {
			t.Fatal(err)
		}
		all, names, err := s.named(ctx, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		other := ""
		for i, r := range all {
			if r.Monitor != nil {
				f.Run.Failed[names[i]] = replay.Unfinished
			} else if r.Unsupported == "" {
				other = names[i]
			}
		}
		want := monitorPiece
		if !prom {
			want = s.cfg.Every
		}
		if got := s.shortest(ctx, f, now.Add(-24*time.Hour), now); got != want {
			t.Errorf("prometheus %v: cut to %s, want %s", prom, got, want)
		}
		if !prom {
			continue
		}
		f.Run.Failed[other] = replay.Unfinished
		if got := s.shortest(ctx, f, now.Add(-24*time.Hour), now); got != s.cfg.Every {
			t.Errorf("another rule left too: cut to %s", got)
		}
		// Datadog that never answers: every query waits its time out.
		st.stall = true
		s.cfg.Timeout = 300 * time.Millisecond
		s.runs(ctx, o)
		rs, err := s.l.Runs(ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != 4 {
			t.Errorf("%d runs for a day, want 4 of 6 hours", len(rs))
		}
		missed, err := s.l.Missed(ctx)
		if err != nil || len(missed) != 1 {
			t.Errorf("missed %v, %v", missed, err)
		}
	}
}
