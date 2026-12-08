package prom

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// slowLoki is a Loki that can't answer a request of more than limit steps
// in time: with how, "504" it says so, "hang" it holds the request until
// the client gives up on it, "big" it refuses it as too large. A limit of 0
// answers every request. It counts the requests, and those over 1,440
// steps.
type slowLoki struct {
	limit int
	how   string
	reqs  atomic.Int64
	over  atomic.Int64
	most  atomic.Int64
	mu    sync.Mutex
	seen  []int64 // the steps of each request, in the order they came
}

func (l *slowLoki) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	start, _ := strconv.ParseFloat(q.Get("start"), 64)
	end, _ := strconv.ParseFloat(q.Get("end"), 64)
	step, _ := strconv.ParseFloat(q.Get("step"), 64)
	steps := int64((end-start)/step + 0.5)
	l.reqs.Add(1)
	if steps > maxPoints {
		l.over.Add(1)
	}
	if steps > l.most.Load() {
		l.most.Store(steps)
	}
	l.mu.Lock()
	l.seen = append(l.seen, steps)
	l.mu.Unlock()
	if l.limit > 0 && steps > int64(l.limit) {
		switch l.how {
		case "504":
			http.Error(w, "gateway timeout", http.StatusGatewayTimeout)
		case "hang":
			<-r.Context().Done()
		case "big":
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "maximum number of series (500) reached for a single query")
		}
		return
	}
	ms := int64(step * 1000)
	var vals []string
	for p := int64(start*1000) / ms * ms; p <= int64(end*1000); p += ms {
		vals = append(vals, fmt.Sprintf(`[%s,"%d"]`, strconv.FormatFloat(float64(p)/1000, 'f', -1, 64), p/ms%5))
	}
	fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"app":"shop"},"values":[%s]}]}}`, strings.Join(vals, ","))
}

var slowDay = time.Unix(1794441600, 0)

func slowWant(t *testing.T, from, to time.Time) []Series {
	t.Helper()
	whole := httptest.NewServer(&slowLoki{})
	defer whole.Close()
	want, err := New(whole.URL, "test", Loki()).QueryRange(context.Background(), "x", from, to, time.Second)
	if err != nil || len(want) != 1 || len(want[0].Samples) != int(to.Sub(from)/time.Second)+1 {
		t.Fatalf("the Loki that answers everything: %d series, %v", len(want), err)
	}
	return want
}

// A Loki that answers a request of more than 1,440 steps with 504 is asked
// the range again at 1,440, once: the first request over is the only one,
// and the ranges after it are cut at 1,440 from the start.
func TestLokiTimeoutAsksAgainAtTheOldSize(t *testing.T) {
	fakeTime(t)
	to := slowDay.Add(24 * time.Hour)
	want := slowWant(t, slowDay, to)
	l := &slowLoki{limit: 1440, how: "504"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	c := New(srv.URL, "test", Loki())
	got, err := c.QueryRange(context.Background(), "x", slowDay, to, time.Second)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the series differ from a Loki that answers everything: %v", err)
	}
	// 504 is asked again by retried before the fallback: errorRetries + 1
	// requests of the first piece, then 60 of 1,440 steps.
	if n := l.over.Load(); n != errorRetries+1 {
		t.Errorf("%d requests over 1,440 steps, the first asked %d times", n, errorRetries+1)
	}
	if !c.slowSaid.Load() {
		t.Error("the fallback isn't remembered")
	}
	before := l.reqs.Load()
	over := l.over.Load()
	if again, err := c.QueryRange(context.Background(), "x", slowDay, to, time.Second); err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("the second range: %v", err)
	}
	if l.over.Load() != over {
		t.Errorf("the second range sent %d requests over 1,440 steps", l.over.Load()-over)
	}
	if n := l.reqs.Load() - before; n != 60 {
		t.Errorf("the second range sent %d requests, want 60 of 1,440 steps", n)
	}
}

// The client's own limit on a request to a Loki, passed, is a timeout as
// 504 is. The limit is the lane's, waited out once on the request that
// hangs: 3,000 steps, so that the three requests after it are small, and
// each has the whole limit to be answered in on a busy machine.
func TestLokiOwnTimeoutAsksAgainAtTheOldSize(t *testing.T) {
	to := slowDay.Add(3000 * time.Second)
	want := slowWant(t, slowDay, to)
	l := &slowLoki{limit: 1440, how: "hang"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	c := New(srv.URL, "test", Loki()).Lane(NewLimiter(0), 2*time.Second)
	got, err := c.QueryRange(context.Background(), "x", slowDay, to, time.Second)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the series differ from a Loki that answers everything: %v", err)
	}
	if n := l.over.Load(); n != 1 {
		t.Errorf("%d requests over 1,440 steps, want the first alone: a timeout of the client's own isn't asked again", n)
	}
	if !c.slowSaid.Load() {
		t.Error("the fallback isn't remembered")
	}
}

// The caller's own end is no timeout of the API's: its ctx ending leaves
// the error as it was, and the flag unset.
func TestLokiCallerDeadlineIsNoFallback(t *testing.T) {
	l := &slowLoki{limit: 1440, how: "hang"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	c := New(srv.URL, "test", Loki()).Lane(NewLimiter(0), time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := c.QueryRange(ctx, "x", slowDay, slowDay.Add(24*time.Hour), time.Second); err == nil {
		t.Fatal("no error")
	}
	if c.slowSaid.Load() || l.reqs.Load() != 1 {
		t.Errorf("flag %v after %d requests", c.slowSaid.Load(), l.reqs.Load())
	}
}

// A Prometheus that answers 504 is asked again and fails, as it does; and
// so does a Loki's range of 1,440 steps or fewer.
func TestTimeoutWithoutFallback(t *testing.T) {
	fakeTime(t)
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gateway timeout", http.StatusGatewayTimeout)
	}))
	defer prom.Close()
	pc := New(prom.URL, "test")
	if _, err := pc.QueryRange(context.Background(), "x", slowDay, slowDay.Add(24*time.Hour), time.Minute); err == nil {
		t.Error("a Prometheus's 504 didn't fail")
	}
	if pc.slowSaid.Load() {
		t.Error("a Prometheus's 504 set the fallback")
	}
	for _, steps := range []int{1440, 1000} {
		l := &slowLoki{limit: 1, how: "504"}
		srv := httptest.NewServer(l)
		c := New(srv.URL, "test", Loki())
		_, err := c.QueryRange(context.Background(), "x", slowDay, slowDay.Add(time.Duration(steps)*time.Second), time.Second)
		srv.Close()
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusGatewayTimeout {
			t.Errorf("%d steps: %v, want the 504 as before", steps, err)
		}
		if c.slowSaid.Load() || l.reqs.Load() != errorRetries+1 || l.most.Load() != int64(steps) {
			t.Errorf("%d steps: flag %v, %d requests, the most %d steps", steps, c.slowSaid.Load(), l.reqs.Load(), l.most.Load())
		}
	}
}

// A request refused as too large at the new size is halved, and is no
// timeout.
func TestLokiTooLargeIsNoTimeout(t *testing.T) {
	to := slowDay.Add(24 * time.Hour)
	want := slowWant(t, slowDay, to)
	l := &slowLoki{limit: 3000, how: "big"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	c := New(srv.URL, "test", Loki())
	got, err := c.QueryRange(context.Background(), "x", slowDay, to, time.Second)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the series differ: %v", err)
	}
	if c.slowSaid.Load() || l.most.Load() != 10000 {
		t.Errorf("flag %v, the largest request %d steps", c.slowSaid.Load(), l.most.Load())
	}
}

// Several goroutines ask through one client while its first big request
// times out: each gets the series, and the answers are counted once (the
// tally's maxSamples is a day's samples at the least it holds).
func TestLokiTimeoutConcurrent(t *testing.T) {
	fakeTime(t)
	to := slowDay.Add(6 * time.Hour)
	want := slowWant(t, slowDay, to)
	l := &slowLoki{limit: 1440, how: "504"}
	srv := httptest.NewServer(l)
	defer srv.Close()
	c := New(srv.URL, "test", Loki(), WithMaxSamples(len(want[0].Samples)))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := c.QueryRange(context.Background(), "x", slowDay, to, time.Second)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("goroutine %d: the series differ: %v", i, err)
			}
		}()
	}
	wg.Wait()
	if !c.slowSaid.Load() {
		t.Error("the fallback isn't remembered")
	}
}
