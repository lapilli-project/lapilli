package datadog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func clientOf(t *testing.T, at func() time.Time, f roundTrip) *Client {
	t.Helper()
	c, err := New(Options{Base: "https://api.datadoghq.com", UserAgent: "lapilli/test", Keys: keys(t), PerHour: 36000000, Transport: f, Now: at})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func fixed() time.Time { return now }

// page is monitors of the IDs from a to b, b excluded.
func page(a, b int) string {
	var out []map[string]any
	for i := a; i < b; i++ {
		out = append(out, map[string]any{"id": i, "name": "m" + strconv.Itoa(i), "type": "metric alert", "query": "q",
			"creator": map[string]any{"email": "maker@example.com"}, "modified": "2026-01-01", "options": map[string]any{"silenced": map[string]any{}}})
	}
	b2, _ := json.Marshal(out)
	if out == nil {
		return "[]"
	}
	return string(b2)
}

// site answers the list as Datadog does, by id_offset, of the IDs ids holds
// at the time.
func site(ids *[]int) roundTrip {
	return func(r *http.Request) (*http.Response, error) {
		after, err := strconv.Atoi(r.URL.Query().Get("id_offset"))
		if err != nil || r.URL.Query().Get("page_size") != "100" || r.URL.Path != "/api/v1/monitor" {
			return nil, fmt.Errorf("asked %s", r.URL)
		}
		out := []json.RawMessage{}
		for _, id := range *ids {
			if id > after && len(out) < 100 {
				p := page(id, id+1)
				out = append(out, json.RawMessage(p[1:len(p)-1]))
			}
		}
		b, err := json.Marshal(out)
		return answerWith(200, string(b)), err
	}
}

func from(a, b int) (out []int) {
	for i := a; i < b; i++ {
		out = append(out, i)
	}
	return out
}

// The list is read 100 at a time until a page holds fewer, each after the
// last ID before it, so that one deleted or made meanwhile hides no other;
// none holds who made it.
func TestMonitorsPaged(t *testing.T) {
	ids, n := from(1, 205), 0
	c := clientOf(t, fixed, func(r *http.Request) (*http.Response, error) {
		n++
		a, err := site(&ids)(r)
		if n == 1 {
			ids = append(ids[50:], 900) // the first fifty deleted, one made
		}
		return a, err
	})
	got, err := c.Monitors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 || len(got) != 205 {
		t.Errorf("%d requests, %d monitors", n, len(got))
	}
	b, _ := json.Marshal(got)
	for _, no := range []string{"maker@example.com", "creator", "modified", "silenced"} {
		if strings.Contains(string(b), no) {
			t.Errorf("a monitor holds %s", no)
		}
	}
}

// A read cut short goes on where it stopped, for an hour; a whole one
// starts over.
func TestMonitorsGoOn(t *testing.T) {
	ids, at := from(1, 251), now
	var asked []string
	failing := true
	c := clientOf(t, func() time.Time { return at }, func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Query().Get("id_offset"))
		if failing && len(asked) == 2 {
			return answerWith(400, `{}`), nil
		}
		return site(&ids)(r)
	})
	read := func(want int, offsets ...string) {
		t.Helper()
		got, err := c.Monitors(context.Background())
		if (err != nil) != (want == 0) || len(got) != want || !slices.Equal(asked, offsets) {
			t.Errorf("%d monitors, %v, asked %v", len(got), err, asked)
		}
	}
	read(0, "0", "100")
	asked, failing = nil, false
	read(250, "100", "200")
	asked = nil
	read(250, "0", "100", "200")
	asked, failing = nil, true
	read(0, "0", "100")
	asked, failing, at = nil, false, at.Add(2*time.Hour)
	read(250, "0", "100", "200")
}

// What was answered at the step asked isn't taken to be once it is older.
func TestKeptAges(t *testing.T) {
	at, aged, zeros := now, false, 0
	c := clientOf(t, func() time.Time { return at }, func(r *http.Request) (*http.Response, error) {
		q := readQuery(t, r)
		every := q.step
		if strings.HasPrefix(q.expr, "default_zero(") {
			zeros++
			if aged {
				every *= 5
			}
		} else {
			every *= 5 // the metric reports every five minutes
		}
		var times, values []string
		for x := q.from; x.Before(q.to); x = x.Add(every) {
			times, values = append(times, strconv.FormatInt(x.UnixMilli(), 10)), append(values, "1")
		}
		return answerWith(200, `{"data":{"attributes":{"series":[{"group_tags":[],"query_index":0}],"times":[`+strings.Join(times, ",")+`],"values":[[`+strings.Join(values, ",")+`]]}}}`), nil
	})
	a := now.Add(-6 * time.Hour)
	ask := func(a time.Time) error {
		_, err := c.QueryRange(context.Background(), "avg:a.b{*}", a, a.Add(time.Hour), time.Minute)
		return err
	}
	if err := ask(a); err != nil || zeros != 1 {
		t.Fatalf("%v, checked %d times", err, zeros)
	}
	if err := ask(a.Add(2 * time.Hour)); err != nil || zeros != 1 {
		t.Errorf("a later range: %v, checked %d times", err, zeros)
	}
	at, aged = at.Add(30*24*time.Hour), true
	if err := ask(a); err == nil {
		t.Error("points five minutes apart were taken for a minute's")
	}
}

type asked struct {
	expr     string
	from, to time.Time
	step     time.Duration
}

func readQuery(t *testing.T, r *http.Request) asked {
	t.Helper()
	var b struct {
		Data struct {
			Attributes struct {
				From, To, Interval int64
				Queries            []struct{ Query string }
			}
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		t.Fatal(err)
	}
	a := b.Data.Attributes
	return asked{a.Queries[0].Query, time.UnixMilli(a.From), time.UnixMilli(a.To), time.Duration(a.Interval) * time.Millisecond}
}

func TestMonitorsRefused(t *testing.T) {
	for what, x := range map[string]struct {
		status int
		body   string
		says   string
	}{
		"forbidden":   {403, `{"errors":["Forbidden"]}`, "monitors_read"},
		"an object":   {200, `{"errors":["no"]}`, "isn't a list"},
		"null":        {200, `null`, "isn't a list"},
		"a null":      {200, `[null]`, "isn't a list"},
		"numbers":     {200, `[1]`, "isn't a list"},
		"two answers": {200, `[] []`, "isn't a list"},
		"no ID":       {200, `[{"errors":"x"}]`, "isn't a list"},
		"no order":    {200, `[{"id":2},{"id":1}]`, "isn't a list"},
		"cut short":   {200, `[{"id":1}`, "isn't a list"},
	} {
		c := clientOf(t, fixed, func(*http.Request) (*http.Response, error) { return answerWith(x.status, x.body), nil })
		got, err := c.Monitors(context.Background())
		if err == nil || !strings.Contains(err.Error(), x.says) || got != nil {
			t.Errorf("%s: %v %v", what, got, err)
		}
	}
}

// A list whose pages never end is given up past the most monitors read.
func TestMonitorsEndless(t *testing.T) {
	n := 0
	c := clientOf(t, fixed, func(r *http.Request) (*http.Response, error) {
		n++
		after, _ := strconv.Atoi(r.URL.Query().Get("id_offset"))
		return answerWith(200, page(after+1, after+101)), nil
	})
	if _, err := c.Monitors(context.Background()); err == nil || !strings.Contains(err.Error(), "more than 100000") {
		t.Errorf("%v", err)
	}
	if n != 1001 {
		t.Errorf("%d pages asked", n)
	}
}

// An error isn't kept, so the metric is asked for again; an answer is kept
// a day.
func TestMetricTypeKept(t *testing.T) {
	at, n := now, 0
	c := clientOf(t, func() time.Time { return at }, func(*http.Request) (*http.Response, error) {
		n++
		if n == 1 {
			return answerWith(404, `{}`), nil
		}
		return answerWith(200, fmt.Sprintf(`{"type":"t%d"}`, n)), nil
	})
	ctx := context.Background()
	if _, _, err := c.MetricType(ctx, "a.b"); err == nil {
		t.Fatal("no error")
	}
	for _, x := range []struct {
		after time.Duration
		want  string
	}{{0, "t2"}, {23 * time.Hour, "t2"}, {24 * time.Hour, "t3"}} {
		at = now.Add(x.after)
		if typ, _, err := c.MetricType(ctx, "a.b"); err != nil || typ != x.want {
			t.Errorf("after %s: %q %v", x.after, typ, err)
		}
	}
}

// waiting is a context that says when something began to wait on it.
type waiting struct {
	context.Context
	once *sync.Once
	on   chan struct{}
}

func (w waiting) Done() <-chan struct{} {
	w.once.Do(func() { close(w.on) })
	return w.Context.Done()
}

func watched(ctx context.Context) waiting {
	return waiting{ctx, &sync.Once{}, make(chan struct{})}
}

// A caller whose context ends doesn't fail another waiting for the same
// type, which asks for itself; one waiting that gives up doesn't wait on.
func TestMetricTypeCallerGone(t *testing.T) {
	var mu sync.Mutex
	n, began := 0, make(chan struct{})
	c := clientOf(t, fixed, func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		n++
		first := n == 1
		mu.Unlock()
		if first {
			close(began)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return answerWith(200, `{"type":"gauge"}`), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error)
	go func() {
		_, _, err := c.MetricType(ctx, "a.b")
		first <- err
	}()
	<-began

	gone, leave := context.WithCancel(context.Background())
	leave()
	if _, _, err := c.MetricType(gone, "a.b"); err == nil {
		t.Error("one gone waited for an answer")
	}

	other := watched(context.Background())
	second := make(chan string)
	go func() {
		typ, _, err := c.MetricType(other, "a.b")
		if err != nil {
			typ = err.Error()
		}
		second <- typ
	}()
	<-other.on
	cancel()
	if err := <-first; err == nil {
		t.Error("the caller gone got an answer")
	}
	if got := <-second; got != "gauge" {
		t.Errorf("the one waiting got %q", got)
	}
}

// What is kept is bounded.
func TestCacheBounded(t *testing.T) {
	c := clientOf(t, fixed, func(*http.Request) (*http.Response, error) { return answerWith(200, `{"type":"gauge"}`), nil })
	for i := range maxCached {
		c.types["m"+strconv.Itoa(i)] = metricType{typ: "gauge", at: now}
	}
	if _, _, err := c.MetricType(context.Background(), "one.more"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.types["one.more"]; !ok || len(c.types) != maxCached {
		t.Errorf("%d types kept, the new one %v", len(c.types), ok)
	}
	m := map[string]int{}
	for i := range maxCached {
		m[strconv.Itoa(i)] = i
	}
	room(m, "1") // there already: none is forgotten
	if len(m) != maxCached {
		t.Errorf("%d kept", len(m))
	}
	room(m, "new")
	if len(m) != maxCached-1 {
		t.Errorf("%d kept", len(m))
	}
}
