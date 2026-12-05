package prom

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A Prometheus range off whole seconds (a paired source's step of 1.5s, a
// start on its grid) is asked in milliseconds, and every point of it is
// kept: asked in whole seconds the start would be cut to the second before
// it, and the step read apart from the points it was asked at.
func TestQueryRangeOffWholeSeconds(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = append(got, r.Form.Get("start")+" "+r.Form.Get("end")+" "+r.Form.Get("step"))
		start, _ := strconv.ParseFloat(r.Form.Get("start"), 64)
		step, _ := strconv.ParseFloat(r.Form.Get("step"), 64)
		end, _ := strconv.ParseFloat(r.Form.Get("end"), 64)
		var vals []string
		for i := 0; start+float64(i)*step <= end+1e-9; i++ {
			vals = append(vals, fmt.Sprintf(`[%.3f,"%d"]`, start+float64(i)*step, i))
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[%s]}]}}`, strings.Join(vals, ","))
	}))
	defer srv.Close()
	c := New(srv.URL, "test")
	// On a 1.5s grid: 1794424474.5 is 1196282983 steps.
	start := time.UnixMilli(1794424474500)
	series, err := c.QueryRange(context.Background(), "up", start, start.Add(6*time.Second), 1500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if want := "1794424474.500 1794424480.500 1.5"; len(got) != 1 || got[0] != want {
		t.Errorf("asked %q, want %q", got, want)
	}
	if len(series) != 1 || len(series[0].Samples) != 5 || !series[0].Samples[1].T.Equal(start.Add(1500*time.Millisecond)) {
		t.Errorf("the points of the 1.5s grid: %+v", series)
	}
	// Whole seconds are asked as they were.
	got = nil
	whole := time.Unix(1794424470, 0)
	if _, err := c.QueryRange(context.Background(), "up", whole, whole.Add(time.Minute), 15*time.Second); err != nil {
		t.Fatal(err)
	}
	if want := "1794424470 1794424530 15"; len(got) != 1 || got[0] != want {
		t.Errorf("whole seconds asked %q, want %q", got, want)
	}
	// A step that isn't whole alone, on whole seconds, is asked in
	// milliseconds too.
	got = nil
	if _, err := c.QueryRange(context.Background(), "up", whole, whole.Add(time.Minute), 1500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if want := "1794424470.000 1794424530.000 1.5"; len(got) != 1 || got[0] != want {
		t.Errorf("a 1.5s step asked %q, want %q", got, want)
	}
}
