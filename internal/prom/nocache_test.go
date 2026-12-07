package prom

import (
	"context"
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
