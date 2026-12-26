package datadog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
)

// No Datadog runs locally: the stand-in here answers as Datadog's API
// documentation shows the two endpoints answering, and no account was read.

const (
	apiKey = "0123456789abcdef0123456789abcdef"
	appKey = "fedcba9876543210fedcba9876543210fedcba98"
)

func TestSite(t *testing.T) {
	for _, s := range sites {
		for _, raw := range []string{"https://api." + s, "https://api." + s + "/"} {
			if got, err := Site(raw); err != nil || got != "https://api."+s {
				t.Errorf("%s: %q, %v", raw, got, err)
			}
		}
	}
	for _, raw := range []string{
		"", "api.datadoghq.com", "http://api.datadoghq.com", "https://datadoghq.com", "https://app.datadoghq.com",
		"https://api.datadoghq.com:443", "https://api.datadoghq.com:8080", "https://api.datadoghq.com/api", "https://api.datadoghq.com/%2F",
		"https://user@api.datadoghq.com", "https://user:secret@api.datadoghq.com", "https://api.datadoghq.com?x=1", "https://api.datadoghq.com?",
		"https://api.datadoghq.com#x", "https://api.datadoghq.com#", "https://api.datadoghq.com.example.com", "https://api.example.com",
		"https://API.DATADOGHQ.COM", "https://api.datadoghq.com.", "https:api.datadoghq.com", "https://api.us2.datadoghq.com",
	} {
		got, err := Site(raw)
		if err == nil {
			t.Errorf("%q: accepted as %q", raw, got)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: the error holds the password: %v", raw, err)
		}
	}
}

func write(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func keys(t *testing.T) Keys {
	return Keys{APIKeyFile: write(t, apiKey+"\n"), AppKeyFile: write(t, appKey+"\r\n")}
}

func TestKeys(t *testing.T) {
	good := write(t, apiKey)
	for what, content := range map[string]string{
		"two lines": "aaaa\nbbbb\n", "a space": "aaaa bbbb", "513 bytes": strings.Repeat("a", 513), "empty": "",
		"a blank line after": "aaaa\n\n", "a header": "aaaa\r\nX-Other: 1", "a control character": "aa\x00aa",
	} {
		bad := write(t, content)
		for _, k := range []Keys{{APIKeyFile: bad, AppKeyFile: good}, {APIKeyFile: good, AppKeyFile: bad}, {TokenFile: bad}} {
			_, err := New(Options{Base: "https://api.datadoghq.com", Keys: k})
			if err == nil {
				t.Errorf("%s: accepted", what)
			} else if content != "" && strings.Contains(err.Error(), "aaaa") {
				t.Errorf("%s: the error holds the key: %v", what, err)
			}
		}
	}
	for what, k := range map[string]Keys{
		"none": {}, "one key": {APIKeyFile: good}, "a token and a key": {TokenFile: good, APIKeyFile: good},
		"no such file": {TokenFile: filepath.Join(t.TempDir(), "none")},
	} {
		if _, err := New(Options{Base: "https://api.datadoghq.com", Keys: k}); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
}

func answerWith(status int, body string, header ...string) *http.Response {
	h := http.Header{"Content-Type": {"application/json"}}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

type query struct {
	from, to, interval int64
	query              string
}

// stand records what is asked, and answers each query as answer says.
type stand struct {
	mu      sync.Mutex
	t       *testing.T
	asked   []query
	paths   []string
	answer  func(q query) *http.Response
	headers http.Header
}

func (s *stand) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append(s.paths, r.Method+" "+r.URL.String())
	s.headers = r.Header.Clone()
	var q query
	if r.Method == http.MethodPost {
		var body struct {
			Data struct {
				Type       string
				Attributes struct {
					From, To, Interval int64
					Formulas           []any
					Queries            []struct {
						DataSource string `json:"data_source"`
						Name       string
						Query      string
					}
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.t.Error(err)
		}
		a := body.Data.Attributes
		if body.Data.Type != "timeseries_request" || len(a.Queries) != 1 || a.Queries[0].DataSource != "metrics" || a.Formulas != nil {
			s.t.Errorf("asked %+v", body)
		}
		q = query{a.From, a.To, a.Interval, a.Queries[0].Query}
		s.asked = append(s.asked, q)
	}
	return s.answer(q), nil
}

// points answers a series of each group with a point at every step of q's
// range, its value the group's number.
func points(q query, step int64, groups ...[]string) string {
	var times []int64
	for t := q.from; t < q.to; t += step {
		times = append(times, t)
	}
	var series []map[string]any
	var values [][]any
	for i, tags := range groups {
		series = append(series, map[string]any{"group_tags": tags, "query_index": 0, "unit": nil})
		vs := make([]any, len(times))
		for j := range vs {
			vs[j] = i + 1
		}
		if len(vs) > 1 {
			vs[1] = nil
		}
		values = append(values, vs)
	}
	b, _ := json.Marshal(map[string]any{"data": map[string]any{"type": "timeseries_response",
		"attributes": map[string]any{"series": series, "times": times, "values": values}}})
	return string(b)
}

var now = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func client(t *testing.T, s *stand) *Client {
	t.Helper()
	s.t = t
	c, err := New(Options{Base: "https://api.datadoghq.eu", UserAgent: "lapilli/test", Keys: keys(t), PerHour: 36000000,
		Transport: s, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestQueryRange(t *testing.T) {
	s := &stand{}
	s.answer = func(q query) *http.Response {
		return answerWith(200, points(q, q.interval, []string{"host:a", "env:prod", "novalue", "k:x", "k:y"}, []string{"host:b"}))
	}
	c := client(t, s)
	from := now.Add(-10 * 24 * time.Hour)
	to := from.Add(7 * 24 * time.Hour)
	got, err := c.QueryRange(context.Background(), "avg:a.b{*} by {host}.rollup(avg, 60)", from, to, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Seven days at a minute: two requests, at 10,000 intervals a request, each
	// from where the last ended.
	if len(s.asked) != 2 || s.asked[0].from != from.UnixMilli() || s.asked[0].to != s.asked[1].from || s.asked[1].to != to.UnixMilli() ||
		s.asked[0].interval != 60000 || s.asked[0].query != "avg:a.b{*} by {host}.rollup(avg, 60)" {
		t.Errorf("asked %+v", s.asked)
	}
	if s.paths[0] != "POST https://api.datadoghq.eu/api/v2/query/timeseries" {
		t.Errorf("paths %v", s.paths)
	}
	if s.headers.Get("DD-API-KEY") != apiKey || s.headers.Get("DD-APPLICATION-KEY") != appKey || s.headers.Get("Authorization") != "" {
		t.Errorf("headers %v", s.headers)
	}
	if len(got) != 2 {
		t.Fatalf("%d series", len(got))
	}
	for _, sr := range got {
		if sr.Labels["host"] == "a" && (sr.Labels["env"] != "prod" || len(sr.Labels) != 2) {
			t.Errorf("labels %v", sr.Labels)
		}
		// A null is no point: one of each request's.
		if n := len(sr.Samples); n != 7*24*60-2 {
			t.Errorf("%v: %d samples", sr.Labels, n)
		}
	}
}

func TestToken(t *testing.T) {
	s := &stand{t: t}
	s.answer = func(q query) *http.Response { return answerWith(200, points(q, q.interval)) }
	c, err := New(Options{Base: "https://api.datadoghq.com", Keys: Keys{TokenFile: write(t, "abc.def-123")}, PerHour: 36000000,
		Transport: s, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute); err != nil {
		t.Fatal(err)
	}
	if s.headers.Get("Authorization") != "Bearer abc.def-123" || s.headers.Get("DD-API-KEY") != "" {
		t.Errorf("headers %v", s.headers)
	}
}

func TestCoarser(t *testing.T) {
	// Coarser over more than two hours, as told: asked for half until it
	// answers as asked.
	s := &stand{}
	s.answer = func(q query) *http.Response {
		step := q.interval
		if q.to-q.from > (2 * time.Hour).Milliseconds() {
			step *= 5
		}
		return answerWith(200, points(q, step, []string{"host:a"}))
	}
	got, err := client(t, s).QueryRange(context.Background(), "q", now.Add(-8*time.Hour), now, time.Minute)
	if err != nil || len(got) != 1 || len(got[0].Samples) != 8*60-4 {
		t.Fatalf("%v %v", err, got)
	}
	// Coarser however short the range: said, down to an hour.
	s = &stand{}
	s.answer = func(q query) *http.Response { return answerWith(200, points(q, 5*q.interval, []string{"host:a"})) }
	_, err = client(t, s).QueryRange(context.Background(), "q", now.Add(-4*time.Hour), now, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "Datadog answered at 5m where 1m was asked") {
		t.Fatal(err)
	}
	if last := s.asked[len(s.asked)-1]; last.to-last.from != time.Hour.Milliseconds() {
		t.Errorf("asked %+v", s.asked)
	}
}

// A metric that reports every four minutes answers as an answer at four
// minutes would: Datadog leaves out the intervals with no point. Asked with
// default_zero it shows its interval, once for a range and the later ones.
func TestSlowMetric(t *testing.T) {
	const expr = "rollup(avg:a.b{env:prod} by {host}.rollup(avg, 10), 'max', 60)"
	s := &stand{}
	s.answer = func(q query) *http.Response {
		switch q.query {
		case expr:
			return answerWith(200, points(q, 4*q.interval, []string{"host:a"}))
		case "default_zero(rollup(avg:a.b{env:prod}.rollup(avg, 10), 'max', 60))":
			return answerWith(200, points(q, q.interval, []string{}))
		}
		t.Errorf("asked %s", q.query)
		return answerWith(400, "")
	}
	c := client(t, s)
	ask := func(from, to time.Time, requests int) {
		t.Helper()
		s.asked = nil
		got, err := c.QueryRange(context.Background(), expr, from, to, time.Minute)
		if err != nil || len(got) != 1 || len(got[0].Samples) != int(to.Sub(from)/(4*time.Minute))-1 {
			t.Fatalf("%v %v", err, got)
		}
		if len(s.asked) != requests {
			t.Errorf("%d requests, want %d: %+v", len(s.asked), requests, s.asked)
		}
	}
	day := now.Add(-72 * time.Hour)
	ask(day, day.Add(24*time.Hour), 2)
	ask(day.Add(24*time.Hour), now.Add(-24*time.Hour), 1)
	ask(day.Add(24*time.Hour), now, 2)  // longer than it was seen to answer
	ask(day.Add(-24*time.Hour), day, 2) // older
	ask(day.Add(-12*time.Hour), day, 1)
}

// An answer of one time shows no interval, so it is asked for.
func TestOneTime(t *testing.T) {
	for zeroStep, fine := range map[int64]bool{1: true, 60: false} {
		s := &stand{}
		s.answer = func(q query) *http.Response {
			if strings.HasPrefix(q.query, "default_zero(") {
				return answerWith(200, points(q, zeroStep*q.interval, []string{}))
			}
			return answerWith(200, points(q, q.to-q.from, []string{"host:a"}))
		}
		got, err := client(t, s).QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute)
		if (err == nil) != fine || fine && len(got) != 1 {
			t.Errorf("default_zero every %d: %v %v", zeroStep, got, err)
		}
	}
}

// An answer that leaves out some of default_zero's intervals doesn't show
// the metric is a slow one: refused, as a coarse answer is.
func TestSlowMetricUnshown(t *testing.T) {
	for what, zero := range map[string]func(q query) *http.Response{
		"no times": func(q query) *http.Response { return answerWith(200, points(query{}, 1)) },
		"half": func(q query) *http.Response {
			q.to -= (q.to - q.from) / 2
			return answerWith(200, points(q, q.interval, []string{}))
		},
		"finer": func(q query) *http.Response { return answerWith(200, points(q, q.interval/2, []string{})) },
	} {
		s := &stand{}
		s.answer = func(q query) *http.Response {
			if strings.HasPrefix(q.query, "default_zero(") {
				return zero(q)
			}
			return answerWith(200, points(q, 4*q.interval, []string{"host:a"}))
		}
		if got, err := client(t, s).QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute); err == nil {
			t.Errorf("%s: read as %v", what, got)
		}
	}
}

func TestHostileAnswers(t *testing.T) {
	old := [...]any{maxBody, maxSeries, maxSamples, maxLabels}
	defer func() {
		maxBody, maxSeries, maxSamples, maxLabels = old[0].(int64), old[1].(int), old[2].(int), old[3].(int)
	}()
	maxBody, maxSeries, maxSamples, maxLabels = 4<<10, 3, 200, 2<<10
	wrap := func(series, times, values string) string {
		return `{"data":{"type":"timeseries_response","attributes":{"series":` + series + `,"times":` + times + `,"values":` + values + `}}}`
	}
	one := `[{"group_tags":[],"query_index":0}]`
	at := fmt.Sprint(now.Add(-time.Hour).UnixMilli())
	later := fmt.Sprint(now.Add(-time.Hour + time.Minute).UnixMilli())
	var tags []string
	for i := range 33 {
		tags = append(tags, fmt.Sprintf("k%d:v", i))
	}
	many, _ := json.Marshal(tags)
	for what, body := range map[string]string{
		"not JSON":             "<html>",
		"cut":                  `{"data":{`,
		"more after":           wrap(`[]`, `[]`, `[]`) + `{}`,
		"a string for a value": wrap(one, "["+at+"]", `[["1"]]`),
		"an object for values": wrap(one, "["+at+"]", `[{}]`),
		"a string for a time":  wrap(one, `["`+at+`"]`, `[[1]]`),
		"times out of order":   wrap(one, "["+later+","+at+"]", `[[1,2]]`),
		"fewer values":         wrap(one, "["+at+","+later+"]", `[[1]]`),
		"no values":            wrap(one, "["+at+"]", `[]`),
		"another query":        wrap(`[{"group_tags":[],"query_index":1}]`, "["+at+"]", `[[1]]`),
		"33 tags":              wrap(`[{"group_tags":`+string(many)+`,"query_index":0}]`, "["+at+"]", `[[1]]`),
		"a long value":         wrap(`[{"group_tags":["k:`+strings.Repeat("v", 257)+`"],"query_index":0}]`, "["+at+"]", `[[1]]`),
		"a hidden character":   wrap(`[{"group_tags":["k:a‮b"],"query_index":0}]`, "["+at+"]", `[[1]]`),
		"errors":               `{"errors":"the query is wrong"}`,
		"too many series":      wrap("["+strings.Repeat(`{"query_index":0},`, 3)+`{"query_index":0}]`, "[]", "[[],[],[],[]]"),
		"too many values":      wrap(one, "[]", "[["+strings.Repeat("1,", 300)+"1]]"),
		"too long":             wrap(one, "["+at+"]", "[[1]]") + strings.Repeat(" ", 8<<10),
	} {
		s := &stand{}
		s.answer = func(query) *http.Response { return answerWith(200, body) }
		got, err := client(t, s).QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute)
		if err == nil {
			t.Errorf("%s: read as %v", what, got)
		}
	}
}

func TestRefusals(t *testing.T) {
	// A redirect isn't followed, and an answer echoing the keys isn't
	// repeated with them.
	for what, resp := range map[string]*http.Response{
		"a redirect":  answerWith(302, "", "Location", "https://example.com/"),
		"keys echoed": answerWith(403, `{"errors":["Forbidden: `+apiKey+` `+appKey+`"]}`),
		"a page":      answerWith(400, "<html><title>"+apiKey+"</title></html>", "Content-Type", "text/html"),
		"bad request": answerWith(400, `{"errors":["bad query"]}`),
	} {
		s := &stand{}
		s.answer = func(query) *http.Response { return resp }
		_, err := client(t, s).QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute)
		var ae *prom.APIError
		if !errors.As(err, &ae) || strings.Contains(err.Error(), apiKey) || strings.Contains(err.Error(), appKey) {
			t.Errorf("%s: %v", what, err)
		}
		if len(s.paths) != 1 {
			t.Errorf("%s: asked %v", what, s.paths)
		}
	}
}

// A 200 answer whose errors echo the keys isn't repeated with them.
func TestErrorsEchoed(t *testing.T) {
	s := &stand{}
	s.answer = func(query) *http.Response { return answerWith(200, `{"errors":"no such key `+apiKey+` `+appKey+`"}`) }
	_, err := client(t, s).QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "no such key") || strings.Contains(err.Error(), apiKey) || strings.Contains(err.Error(), appKey) {
		t.Error(err)
	}
}

// One series' head is read to 64 KiB, whatever the answer may hold.
func TestHugeHead(t *testing.T) {
	s := &stand{}
	s.answer = func(q query) *http.Response {
		return answerWith(200, points(q, q.interval, []string{"k:v", strings.Repeat("x", 70<<10)}))
	}
	if got, err := client(t, s).QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute); err == nil {
		t.Errorf("read as %v", got)
	}
}

func TestRetention(t *testing.T) {
	s := &stand{}
	_, err := client(t, s).QueryRange(context.Background(), "q", now.AddDate(0, -15, -1), now.AddDate(0, -14, 0), time.Minute)
	if err == nil || !strings.Contains(err.Error(), "15 months") || len(s.paths) != 0 {
		t.Errorf("%v, asked %v", err, s.paths)
	}
}

func TestMetricType(t *testing.T) {
	s := &stand{}
	s.answer = func(query) *http.Response {
		return answerWith(200, `{"type":"count","unit":null,"statsd_interval":60}`)
	}
	c := client(t, s)
	for range 2 {
		if typ, sent, err := c.MetricType(context.Background(), "checkout.errors"); err != nil || typ != "count" || sent != time.Minute {
			t.Fatal(typ, sent, err)
		}
	}
	if len(s.paths) != 1 || s.paths[0] != "GET https://api.datadoghq.eu/api/v1/metrics/checkout.errors" {
		t.Errorf("paths %v", s.paths)
	}
	for _, name := range []string{"", ".", ".."} {
		if _, _, err := c.MetricType(context.Background(), name); err == nil {
			t.Errorf("%q: asked", name)
		}
	}
}

// An answer echoing the keys a request was sent with isn't repeated with
// them, though the key files have changed since.
func TestRotatedKeyEchoed(t *testing.T) {
	s := &stand{}
	c := client(t, s)
	s.answer = func(query) *http.Response {
		for _, p := range []string{c.keys.APIKeyFile, c.keys.AppKeyFile} {
			if err := os.WriteFile(p, []byte("11111111111111111111111111111111"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return answerWith(200, `{"errors":"no such key `+apiKey+` `+appKey+`"}`)
	}
	_, err := c.QueryRange(context.Background(), "q", now.Add(-time.Hour), now, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "no such key") || strings.Contains(err.Error(), apiKey) || strings.Contains(err.Error(), appKey) {
		t.Error(err)
	}
}

type counted struct {
	r io.Reader
	n int
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// A series' head past its bound isn't read whole, and tags past a firing's
// labels end the read at their series.
func TestHeadBoundedAsRead(t *testing.T) {
	for what, head := range map[string]string{
		"a long head":   `{"group_tags":["k:` + strings.Repeat("x", 10<<20) + `"]}`,
		"a long unit":   `{"unit":[` + strings.Repeat(`1,`, 5<<20) + `1]}`,
		"too many tags": `{"group_tags":[` + tags(33) + `]},{"group_tags":[],"unit":"` + strings.Repeat("x", 10<<10) + `"}`,
	} {
		r := &counted{r: strings.NewReader(`{"data":{"attributes":{"series":[` + head + `],"times":[],"values":[]}}}`)}
		_, err := readAnswer(r, 10)
		if err == nil || r.n > 1<<20 {
			t.Errorf("%s: read %d bytes, %v", what, r.n, err)
		}
	}
}

func tags(n int) string {
	var t []string
	for i := range n {
		t = append(t, fmt.Sprintf(`"k%d:v"`, i))
	}
	return strings.Join(t, ",")
}

// Datadog's requests are counted as Datadog's.
func TestCounted(t *testing.T) {
	s := &stand{}
	s.answer = func(q query) *http.Response { return answerWith(200, points(q, q.interval, []string{"host:a"})) }
	var n prom.Counts
	if _, err := client(t, s).QueryRange(prom.Counting(context.Background(), &n), "q", now.Add(-time.Hour), now, time.Minute); err != nil {
		t.Fatal(err)
	}
	if n.Of("datadog").Answers["2xx"] != 1 || n.Of("prometheus").Answers["2xx"] != 0 {
		t.Errorf("datadog %v, prometheus %v", n.Of("datadog").Answers, n.Of("prometheus").Answers)
	}
}

// A rate limit that resets past the time a request waits gives the request
// up, saying so, rather than waiting an hour for it.
func TestRateLimitTooLong(t *testing.T) {
	s := &stand{}
	s.answer = func(q query) *http.Response {
		return answerWith(200, points(q, q.interval, []string{"host:a"}), "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "3600")
	}
	c := client(t, s)
	// A deadline before the reset, past the wait: without the bound, the
	// request is given up for the deadline rather than after it.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if _, err := c.QueryRange(ctx, "q", now.Add(-time.Hour), now, time.Minute); err != nil {
		t.Fatal(err)
	}
	_, err := c.QueryRange(ctx, "q", now.Add(-time.Hour), now, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "gave up") || len(s.paths) != 1 {
		t.Errorf("%v, asked %v", err, s.paths)
	}
}

// Two series whose tags come to the same labels are refused: merged, their
// points would go back in time.
func TestOneGroupTwice(t *testing.T) {
	for _, second := range [][]string{{"host:a", "novalue"}, {"host:a", "k:x", "k:y"}, {"host:a"}} {
		s := &stand{}
		s.answer = func(q query) *http.Response {
			return answerWith(200, points(q, q.interval, []string{"host:a"}, second))
		}
		got, err := client(t, s).QueryRange(context.Background(), "max:m{*} by {host}.rollup(max, 60)", now.Add(-2*time.Hour), now.Add(-time.Hour), time.Minute)
		if !errors.Is(err, errOneGroup) {
			t.Errorf("%v: %v %v", second, got, err)
		}
	}
}

// With no rate given, requests go at half the limit the answers say, the
// slowest of those named, and 600 an hour while none has said one; a rate
// given is kept to whatever the answers say.
func TestRateFromHeaders(t *testing.T) {
	head := func(name, limit, period string) http.Header {
		h := http.Header{}
		h.Set("X-RateLimit-Name", name)
		h.Set("X-RateLimit-Limit", limit)
		h.Set("X-RateLimit-Period", period)
		return h
	}
	auto, err := New(Options{Base: "https://api.datadoghq.com", Keys: keys(t)})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		h    http.Header
		want time.Duration
	}{
		{http.Header{}, 6 * time.Second},
		{head("q", "0", "10"), 6 * time.Second},
		{head("q", "300", "x"), 6 * time.Second},
		{head("q", "200", "10"), 100 * time.Millisecond},
		{head("metadata", "6000", "60"), 100 * time.Millisecond},
		{head("old", "1600", "3600"), 4500 * time.Millisecond},
		{head("old", "200", "10"), 100 * time.Millisecond},
		{head("day", "1000", "86400"), 172800 * time.Millisecond},
	} {
		auto.heard(s.h)
		if got := auto.gap(); got != s.want {
			t.Errorf("after %v: a request each %s, want %s", s.h, got, s.want)
		}
	}
	given, err := New(Options{Base: "https://api.datadoghq.com", Keys: keys(t), PerHour: 3600})
	if err != nil {
		t.Fatal(err)
	}
	given.heard(head("q", "300", "10"))
	if got := given.gap(); got != time.Second {
		t.Errorf("a rate given: a request each %s, want 1s", got)
	}
}

// A request waiting for its turn before any answer goes as soon as one
// says a faster limit, and one whose turn is past its deadline is given up.
func TestTurnHears(t *testing.T) {
	c, err := New(Options{Base: "https://api.datadoghq.com", Keys: keys(t), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.turn(context.Background()); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.turn(short); !errors.Is(err, prom.ErrPastDeadline) {
		t.Errorf("past its deadline: %v", err)
	}
	c.mu.Lock()
	c.sent = now.Add(-5 * time.Second) // its turn is a second off
	c.now = func() time.Time { return now }
	c.gaps["q"] = time.Hour
	c.mu.Unlock()
	if err := c.turn(context.Background()); err == nil || !strings.Contains(err.Error(), "--datadog-max-rate") {
		t.Errorf("a turn an hour off: %v", err)
	}
	c.mu.Lock()
	c.gaps["q"] = prom.MaxWaited()
	c.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- c.turn(context.Background()) }()
	h := http.Header{}
	h.Set("X-RateLimit-Name", "q")
	h.Set("X-RateLimit-Limit", "300")
	h.Set("X-RateLimit-Period", "10")
	c.heard(h)
	if err := <-done; err != nil {
		t.Error(err)
	}
}
