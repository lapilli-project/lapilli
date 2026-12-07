package prom

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A range that starts off the step's grid, as a placed group's does, is asked
// with nocache=1: VictoriaMetrics rounds a range's start down to a multiple
// of the step, from 50 points, unless it is set (AdjustStartEnd, v1.156.0,
// app/vmselect/promql/eval.go:78, prometheus.go:999-1011), and every point
// would then be where the place isn't. One on the grid, or a Loki's, isn't.
func TestQueryRangeOffGridIsNotCached(t *testing.T) {
	var nocache []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		nocache = append(nocache, r.Form.Get("nocache"))
		w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "test")
	ask := func(start time.Time, step time.Duration) string {
		nocache = nil
		if _, err := c.QueryRange(context.Background(), "up", start, start.Add(10*step), step); err != nil {
			t.Fatal(err)
		}
		if len(nocache) != 1 {
			t.Fatalf("%d requests", len(nocache))
		}
		return nocache[0]
	}
	grid := time.Unix(1794424440, 0)
	for _, c := range []struct {
		name  string
		start time.Time
		step  time.Duration
		want  string
	}{
		{"on the grid", grid, time.Minute, ""},
		{"a second past", grid.Add(time.Second), time.Minute, "1"},
		{"a millisecond past", grid.Add(time.Millisecond), time.Minute, "1"},
		{"a place of 23.417s", grid.Add(23417 * time.Millisecond), time.Minute, "1"},
		{"on a 1.5s grid", time.UnixMilli(1794424474500), 1500 * time.Millisecond, ""},
		{"off a 1.5s grid", time.UnixMilli(1794424474501), 1500 * time.Millisecond, "1"},
	} {
		if got := ask(c.start, c.step); got != c.want {
			t.Errorf("%s: nocache=%q, want %q", c.name, got, c.want)
		}
	}
}

// An API that answers HTTP 400 to nocache=1 is asked the same range without
// it, once, and not with it again: it may round a range off the grid to the
// step, as a VictoriaMetrics does without it, so the run says so once
// (Counts.NoCacheRefused). A 400 of the query's own isn't taken for it.
func TestQueryRangeNoCacheRefused(t *testing.T) {
	var with, without int
	badQuery := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		switch {
		case badQuery:
			http.Error(w, `{"status":"error","errorType":"bad_data","error":"parse error"}`, http.StatusBadRequest)
		case r.Form.Get("nocache") != "":
			with++
			http.Error(w, `{"status":"error","errorType":"bad_data","error":"unknown parameter nocache"}`, http.StatusBadRequest)
		default:
			without++
			w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "test")
	var counts Counts
	ctx := Counting(context.Background(), &counts)
	start := time.Unix(1794424440, 0).Add(23417 * time.Millisecond)
	for range 3 {
		if _, err := c.QueryRange(ctx, "up", start, start.Add(10*time.Minute), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	// One refused, then three answered: the first asked again without it,
	// the others without it at once.
	if with != 1 || without != 3 || counts.NoCacheRefused.Load() != 1 {
		t.Errorf("%d requests with nocache, %d without, said %d times", with, without, counts.NoCacheRefused.Load())
	}
	// A client that refused it keeps to it.
	if !c.noCacheRefused.Load() {
		t.Error("not remembered")
	}
	// A range's own 400 is its error, and nothing is remembered.
	badQuery = true
	d := New(srv.URL, "test")
	if _, err := d.QueryRange(context.Background(), "up", start, start.Add(10*time.Minute), time.Minute); err == nil || d.noCacheRefused.Load() {
		t.Errorf("a bad query: %v, remembered %v", err, d.noCacheRefused.Load())
	}
}

// A range that starts off the step's grid and is answered with points on it,
// as a Thanos query-frontend's --query-range.align-range-with-step does, is
// counted once for a client; one answered at start and every step after, or
// a range on the grid, is not.
func TestQueryRangeAlignedAnswerIsCounted(t *testing.T) {
	grid := time.Unix(1794424440, 0)
	start := grid.Add(23417 * time.Millisecond)
	aligned := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := start
		if aligned {
			at = grid
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[%d,"1"],[%d,"1"]]}]}}`,
			at.Add(time.Minute).Unix(), at.Add(2*time.Minute).Unix())
	}))
	defer srv.Close()
	ask := func(from time.Time) int64 {
		var counts Counts
		c := New(srv.URL, "test")
		for range 2 {
			if _, err := c.QueryRange(Counting(context.Background(), &counts), "up", from, from.Add(10*time.Minute), time.Minute); err != nil {
				t.Fatal(err)
			}
		}
		return counts.Aligned.Load()
	}
	if n := ask(start); n != 1 {
		t.Errorf("a range off the grid, answered on it: counted %d times, want once", n)
	}
	if n := ask(grid); n != 0 {
		t.Errorf("a range on the grid: counted %d times", n)
	}
	aligned = false
	if n := ask(start); n != 0 {
		t.Errorf("a range answered where it was asked: counted %d times", n)
	}
}

// A proxy that turns nocache=1 away with a 400 of its own, whatever it
// writes (plain text, other JSON, a page), is taken for refusing the
// argument as an API is: the range is asked again without it.
func TestQueryRangeNoCacheRefusedByAProxy(t *testing.T) {
	for name, body := range map[string]string{
		"plain text": "bad request: unknown argument",
		"other json": `{"message":"bad request"}`,
		"html":       "<html><head><title>400 Bad Request</title></head><body>nginx</body></html>",
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.ParseForm()
				if r.Form.Get("nocache") != "" {
					http.Error(w, body, http.StatusBadRequest)
					return
				}
				w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
			}))
			defer srv.Close()
			c := New(srv.URL, "test")
			var counts Counts
			start := time.Unix(1794424440, 0).Add(23417 * time.Millisecond)
			if _, err := c.QueryRange(Counting(context.Background(), &counts), "up", start, start.Add(10*time.Minute), time.Minute); err != nil {
				t.Fatal(err)
			}
			if counts.NoCacheRefused.Load() != 1 || !c.noCacheRefused.Load() {
				t.Errorf("refusal said %d times, remembered %v", counts.NoCacheRefused.Load(), c.noCacheRefused.Load())
			}
		})
	}
}

// When the ask without nocache fails for another reason, that is the error,
// not the 400 the argument got; a 400 of the query's own is still the first.
func TestQueryRangeNoCacheRetryKeepsTheRealError(t *testing.T) {
	var second int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("nocache") != "" {
			http.Error(w, `{"status":"error","errorType":"bad_data","error":"unknown parameter nocache"}`, http.StatusBadRequest)
			return
		}
		second++
		http.Error(w, "no", http.StatusForbidden)
	}))
	defer srv.Close()
	c := New(srv.URL, "test")
	start := time.Unix(1794424440, 0).Add(23417 * time.Millisecond)
	_, err := c.QueryRange(context.Background(), "up", start, start.Add(10*time.Minute), time.Minute)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Fatalf("error %v, want the 403", err)
	}
	if c.noCacheRefused.Load() {
		t.Error("a refusal remembered on a failed retry")
	}
}

// An answer with series but no sample in range isn't an aligned one.
func TestQueryRangeAlignedNeedsASample(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"a":"b"},"values":[]}]}}`))
	}))
	defer srv.Close()
	var counts Counts
	c := New(srv.URL, "test")
	start := time.Unix(1794424440, 0).Add(23417 * time.Millisecond)
	if _, err := c.QueryRange(Counting(context.Background(), &counts), "up", start, start.Add(10*time.Minute), time.Minute); err != nil {
		t.Fatal(err)
	}
	if counts.Aligned.Load() != 0 {
		t.Errorf("counted %d times on a series with no sample", counts.Aligned.Load())
	}
}
