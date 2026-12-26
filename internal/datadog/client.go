package datadog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// What Datadog answers is outside input, held to what an answer of a
// Prometheus is (internal/prom/answer.go): its bytes once decompressed, its
// series, samples and labels. Replaced in tests.
var (
	maxBody    int64 = 256 << 20
	maxSeries        = 50000
	maxSamples       = 5000000
	maxLabels        = 128 << 20
)

const (
	// pointsAsk is how many intervals one request covers at most: a day at
	// the finest, and some more. Datadog's rollup documents 1,500 points a series, and an
	// account answered 43,200 (docs/design/datadog.md); one that answers
	// fewer answers coarser, and is asked again for half.
	pointsAsk = 10000
	// floor is the shortest range an answer too large or too coarse is
	// asked for again.
	floor = time.Hour
	// retention is how long Datadog keeps metrics ("Data Retention
	// Periods"): 15 months.
	retentionMonths = 15
	// maxHead is the most of one series' head (its tags, unit and index)
	// read.
	maxHead = 64 << 10
	// maxResetWait is the longest a rate limit's reset is waited for.
	maxResetWait = time.Hour
)

// Options make a Client.
type Options struct {
	// Base is what Site gives.
	Base      string
	UserAgent string
	Keys      Keys
	// PerHour is how many requests an hour at most (--datadog-max-rate).
	// Zero is half of what Datadog's rate limit headers say its limit is,
	// and unsaid an hour until one does.
	PerHour    float64
	MaxSamples int
	// Transport, in tests, stands in for Datadog. Nil is the network.
	Transport http.RoundTripper
	// Now is the clock the retention is judged by; nil for time.Now.
	Now func() time.Time
}

// Client asks Datadog for a monitor's history: a replay.Datadog.
type Client struct {
	api     *prom.Client
	keys    Keys
	max     int
	now     func() time.Time
	perHour float64

	mu sync.Mutex
	// notBefore is when the rate limit's headers say the next request may
	// go.
	notBefore time.Time
	// gaps is, with no PerHour, how far apart each rate limit (by its name)
	// lets requests go; sent is when the last one went, and regap is
	// closed, and made anew, when gaps changes.
	gaps  map[string]time.Duration
	sent  time.Time
	regap chan struct{}
	// types are the metrics' types Datadog has answered, asking those being
	// asked now.
	types  map[string]metricType
	asking map[string]*askedType
	// kept are, by query and step, the ranges Datadog showed it answers at
	// the step (gridded).
	kept map[string]kept
	// listing is a list of monitors being read (Monitors).
	listing listing
}

// kept is a range answered at the step asked, when it began age ago: any no
// older and no longer is too. One the client outlives is older by then.
type kept struct {
	age, span time.Duration
}

// metricType is a type Datadog answered, and when.
type metricType struct {
	typ  string
	sent time.Duration
	at   time.Time
}

// askedType is a metric's type being asked for, which others wanting it
// wait for. done is closed once typ and err are set; own says the request
// failed for the asker's own time or yield, which says nothing to anyone
// else.
type askedType struct {
	done chan struct{}
	typ  string
	sent time.Duration
	err  error
	own  bool
}

const (
	// typeFor is how long a metric's type is kept: it can be changed in
	// Datadog, and serve's client lives as long as serve does.
	typeFor = 24 * time.Hour
	// maxCached bounds the types and the ranges kept: past it, one is
	// forgotten and asked for again.
	maxCached = 10_000
)

// room makes room for one more in m, which holds maxCached at most.
func room[V any](m map[string]V, key string) {
	if _, ok := m[key]; ok || len(m) < maxCached {
		return
	}
	for k := range m {
		delete(m, k)
		return
	}
}

// New is a client of the site in o. Its key files are read once, to fail
// before anything is asked.
func New(o Options) (*Client, error) {
	if err := o.Keys.check(); err != nil {
		return nil, err
	}
	c := &Client{keys: o.Keys, max: o.MaxSamples, now: o.Now, perHour: o.PerHour,
		gaps: map[string]time.Duration{}, regap: make(chan struct{}), types: map[string]metricType{}, asking: map[string]*askedType{}, kept: map[string]kept{}}
	if c.max <= 0 {
		c.max = prom.DefaultMaxSamples
	}
	if c.now == nil {
		c.now = time.Now
	}
	h := &http.Client{
		// Wrapped outermost, so that a guard set for the process sees each
		// request first.
		Transport: egress.Wrap(&limits{c, o.Transport}),
		Timeout:   5 * time.Minute,
		// Keys go to the host given and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	limiter := prom.NewLimiterPaced(nil) // turn paces
	if o.PerHour > 0 {
		limiter = prom.NewLimiter(o.PerHour / 3600)
	}
	c.api = prom.New(o.Base, o.UserAgent, prom.CountedAs("datadog"), prom.WithHTTPClient(h), prom.WithSigner(o.Keys.sign), prom.WithLimiter(limiter))
	return c, nil
}

// MaxSamples is the most samples one rule's read may hold.
func (c *Client) MaxSamples() int { return c.max }

// limits reads Datadog's rate limit headers off each answer.
type limits struct {
	c    *Client
	base http.RoundTripper
}

func (l *limits) RoundTrip(req *http.Request) (*http.Response, error) {
	base := l.base
	if base == nil {
		base = http.DefaultTransport
	}
	// A request asked again after an error is one of the pace's too.
	l.c.mu.Lock()
	l.c.sent = l.c.now()
	l.c.mu.Unlock()
	resp, err := base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	l.c.heard(resp.Header)
	reset, ok := seconds(resp.Header.Get("X-RateLimit-Reset"))
	if !ok {
		return resp, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests && resp.Header.Get("Retry-After") == "" {
		resp.Header.Set("Retry-After", strconv.Itoa(int(reset/time.Second)))
	}
	if left, err := strconv.Atoi(resp.Header.Get("X-RateLimit-Remaining")); err == nil && left >= 0 {
		wait := reset // none left
		if left > 0 {
			wait = reset / time.Duration(left)
		}
		// Only slower than the rate asked already.
		if wait > l.c.gap() {
			l.c.mu.Lock()
			if t := l.c.now().Add(wait); t.After(l.c.notBefore) {
				l.c.notBefore = t
			}
			l.c.mu.Unlock()
		}
	}
	return resp, nil
}

// unsaid is how many requests an hour go, with no rate given, while no
// answer has said Datadog's limit: under half of the only hourly figure it
// documents.
const unsaid = 600

// share is how much of Datadog's limit a run takes with no rate given. The
// limit is the organisation's: the rest is its dashboards' and other tools'.
const share = 0.5

// heard notes the limit an answer says: X-RateLimit-Limit requests each
// X-RateLimit-Period seconds, of the name X-RateLimit-Name. Each of
// Datadog's endpoints has its own.
func (c *Client) heard(h http.Header) {
	if c.perHour > 0 {
		return
	}
	limit, err := strconv.ParseUint(h.Get("X-RateLimit-Limit"), 10, 32)
	period, perr := strconv.ParseUint(h.Get("X-RateLimit-Period"), 10, 32)
	if err != nil || perr != nil || limit == 0 || period == 0 {
		return
	}
	gap := time.Duration(float64(period) * float64(time.Second) / (float64(limit) * share))
	name := h.Get("X-RateLimit-Name")
	c.mu.Lock()
	defer c.mu.Unlock()
	if was, known := c.gaps[name]; known && was == gap || !known && len(c.gaps) >= 16 {
		return
	}
	c.gaps[name] = gap
	close(c.regap)
	c.regap = make(chan struct{})
}

// gap is how far apart requests go: the slowest of the limits heard.
func (c *Client) gap() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gapLocked()
}

func (c *Client) gapLocked() time.Duration {
	if c.perHour > 0 {
		return time.Duration(float64(time.Hour) / max(c.perHour, 1))
	}
	if len(c.gaps) == 0 {
		return time.Hour / unsaid
	}
	var most time.Duration
	for _, g := range c.gaps {
		most = max(most, g)
	}
	return most
}

// turn waits for a request's turn with no rate given (the Limiter's Pace
// has it otherwise): a gap after the last one, looked at again when an
// answer says another limit.
func (c *Client) turn(ctx context.Context) error {
	if c.perHour > 0 {
		return nil
	}
	for {
		c.mu.Lock()
		now := c.now()
		d := c.sent.Add(c.gapLocked()).Sub(now)
		if d <= 0 {
			c.sent = now
			c.mu.Unlock()
			return nil
		}
		again := c.regap
		c.mu.Unlock()
		if most := prom.MaxWaited(); d > most {
			return fmt.Errorf("at half Datadog's rate limit the next request goes in %s, more than the %s a request waits: gave up (give a rate with --datadog-max-rate)",
				short(d.Round(time.Second)), short(most))
		}
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
			return fmt.Errorf("the next request's turn comes after the deadline: %w", prom.ErrPastDeadline)
		}
		t := time.NewTimer(d)
		select {
		case <-t.C:
		case <-again:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
		t.Stop()
	}
}

// seconds is a header of whole seconds, capped.
func seconds(v string) (time.Duration, bool) {
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil {
		return 0, false
	}
	return min(time.Duration(n)*time.Second, maxResetWait), true
}

// wait holds a request until the rate limit's headers let it go, for no
// longer than a request pushed back waits (prom.MaxWaited): past it, the
// request is given up, saying so.
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	d := c.notBefore.Sub(c.now())
	c.mu.Unlock()
	if d <= 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		return c.turn(ctx)
	}
	if most := prom.MaxWaited(); d > most {
		return fmt.Errorf("Datadog's rate limit lets the next request go in %s, more than the %s a request waits: gave up (run later, a shorter period with --since, or a lower --datadog-max-rate)",
			short(d.Round(time.Second)), short(most))
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
		return fmt.Errorf("Datadog's rate limit resets after the deadline: %w", prom.ErrPastDeadline)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return c.turn(ctx)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// MetricType is the type Datadog's metadata gives a metric (gauge, rate,
// count, ...). An answer is kept a day; an error isn't, so that the metric
// is asked for again. Sent is how often it is sent, where the metadata says: a
// count's or rate's interval.
func (c *Client) MetricType(ctx context.Context, metric string) (typ string, sent time.Duration, err error) {
	// A metric's name is part of the path: none that would leave it.
	if metric == "" || metric == "." || metric == ".." {
		return "", 0, fmt.Errorf("no metric is named %q", metric)
	}
	for {
		c.mu.Lock()
		if t, ok := c.types[metric]; ok && c.now().Sub(t.at) < typeFor {
			c.mu.Unlock()
			return t.typ, t.sent, nil
		}
		a, waits := c.asking[metric]
		if !waits {
			a = &askedType{done: make(chan struct{})}
			c.asking[metric] = a
		}
		c.mu.Unlock()
		if !waits {
			a.typ, a.sent, a.err = c.askType(ctx, metric)
			a.own = a.err != nil && (ctx.Err() != nil || errors.Is(a.err, prom.ErrPastDeadline) || prom.IsYielded(a.err))
			c.mu.Lock()
			delete(c.asking, metric)
			if a.err == nil {
				room(c.types, metric)
				c.types[metric] = metricType{a.typ, a.sent, c.now()}
			}
			c.mu.Unlock()
			close(a.done)
			return a.typ, a.sent, a.err
		}
		select {
		case <-a.done:
		case <-ctx.Done():
			return "", 0, ctx.Err()
		}
		if !a.own {
			return a.typ, a.sent, a.err
		}
	}
}

func (c *Client) askType(ctx context.Context, metric string) (string, time.Duration, error) {
	if err := c.wait(ctx); err != nil {
		return "", 0, err
	}
	b, err := c.api.Get(ctx, "/api/v1/metrics/"+url.PathEscape(metric), 64<<10)
	if err != nil {
		return "", 0, fmt.Errorf("the type of metric %s: %w", metric, err)
	}
	var meta struct {
		Type     *string  `json:"type"`
		Interval *float64 `json:"statsd_interval"`
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return "", 0, fmt.Errorf("the type of metric %s: an answer that isn't its metadata", metric)
	}
	var sent time.Duration
	if n := meta.Interval; n != nil && *n >= 1 && *n <= 86400 {
		sent = time.Duration(*n) * time.Second
	}
	if meta.Type == nil {
		return "", sent, nil
	}
	return *meta.Type, sent, nil
}

// QueryRange is the points of expr, a monitor's inner query, at every step
// from start up to, not including, end, each at its interval's start: a
// series a group, labelled by its tags.
func (c *Client) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if step < time.Second || step%time.Second != 0 {
		return nil, fmt.Errorf("an interval of %s isn't whole seconds", step)
	}
	if start.Before(c.now().AddDate(0, -retentionMonths, 0)) {
		return nil, fmt.Errorf("Datadog keeps metrics for %d months, and the period's first window, with the day read before it, starts earlier (%s): replay a later period (--since)",
			retentionMonths, start.UTC().Format(time.RFC3339))
	}
	// Nothing is to be had past now, not even by gridded.
	if t := c.now().Add(step - 1).Truncate(step); end.After(t) {
		end = t
	}
	tally := prom.NewTally(c.max)
	out := map[string]*prom.Series{}
	for a := start; a.Before(end); a = a.Add(pointsAsk * step) {
		b := a.Add(pointsAsk * step)
		if b.After(end) {
			b = end
		}
		if err := c.ask(ctx, expr, a, b, step, tally, out); err != nil {
			return nil, err
		}
	}
	series := make([]prom.Series, 0, len(out))
	for _, k := range slices.Sorted(maps.Keys(out)) {
		series = append(series, *out[k])
	}
	return series, nil
}

// tooLarge is an answer past the bounds on one; coarse one at a longer
// interval than was asked: each asked again for half the range.
type tooLarge struct{ why string }

func (e *tooLarge) Error() string { return "Datadog's answer is too large: " + e.why }

type coarse struct{ got, asked time.Duration }

func (e *coarse) Error() string {
	return fmt.Sprintf("Datadog answered at %s where %s was asked (it keeps no finer points there)", short(e.got), short(e.asked))
}

func short(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

// ask asks for [a, b), adding its series to out; an answer too large, or
// coarser than asked, is asked again for half the range, down to an hour.
func (c *Client) ask(ctx context.Context, expr string, a, b time.Time, step time.Duration, tally *prom.Tally, out map[string]*prom.Series) error {
	got, err := c.askOnce(ctx, expr, a, b, step)
	var big *tooLarge
	var long *coarse
	if errors.As(err, &big) || errors.As(err, &long) || errors.Is(err, prom.ErrTooLarge) {
		if half := b.Sub(a) / 2 / step * step; b.Sub(a) > floor && half > 0 {
			if err := c.ask(ctx, expr, a, a.Add(half), step, tally, out); err != nil {
				return err
			}
			return c.ask(ctx, expr, a.Add(half), b, step, tally, out)
		}
	}
	if err != nil {
		return err
	}
	if err := tally.Add(got); err != nil {
		return err
	}
	for _, s := range got {
		k := sse.PairKey(s.Labels)
		if out[k] == nil {
			out[k] = &prom.Series{Labels: s.Labels}
		}
		out[k].Samples = append(out[k].Samples, s.Samples...)
	}
	return nil
}

// askOnce asks for [a, b) once. An answer whose times are whole steps apart,
// but more than one, is either coarser than asked or a metric's that reports
// less often, as Datadog leaves out an interval in which no group has a
// point: gridded tells which.
func (c *Client) askOnce(ctx context.Context, expr string, a, b time.Time, step time.Duration) ([]prom.Series, error) {
	ans, err := c.post(ctx, expr, a, b, step)
	if err != nil {
		return nil, err
	}
	err = ans.spaced(step)
	if err == nil && len(ans.times) == 1 && b.Sub(a) > step {
		err = &coarse{b.Sub(a), step} // one time says nothing of the interval
	}
	if err != nil {
		var far *coarse
		if !errors.As(err, &far) || far.got%step != 0 {
			return nil, err
		}
		ok, gerr := c.gridded(ctx, expr, a, b, step)
		if gerr != nil {
			return nil, gerr
		}
		if !ok {
			return nil, err
		}
	}
	return ans.over(a, b)
}

// gridded reports whether Datadog answers expr over [a, b) at step, whatever
// points it has there: with default_zero an answer has every interval, and so
// shows its own. What it keeps gets coarser with age if at all, so a range
// that was answered at the step answers for later ones no longer than it.
func (c *Client) gridded(ctx context.Context, expr string, a, b time.Time, step time.Duration) (bool, error) {
	key := step.String() + " " + expr
	c.mu.Lock()
	k, ok := c.kept[key]
	c.mu.Unlock()
	age := c.now().Sub(a)
	if ok && age <= k.age && b.Sub(a) <= k.span {
		return true, nil
	}
	ans, err := c.post(ctx, "default_zero("+rules.Ungrouped(expr)+")", a, b, step)
	if err != nil {
		return false, err
	}
	for i := 1; i < len(ans.times); i++ {
		if ans.times[i]-ans.times[i-1] != step.Milliseconds() {
			return false, nil
		}
	}
	// Every interval of the range, but for one cut at either end, or the
	// newest minute's.
	if len(ans.times) < int(b.Sub(a)/step)-max(1, int(time.Minute/step)) {
		return false, nil
	}
	c.mu.Lock()
	room(c.kept, key)
	c.kept[key] = kept{age, b.Sub(a)}
	c.mu.Unlock()
	return true, nil
}

// post asks for [a, b) and reads the answer.
func (c *Client) post(ctx context.Context, expr string, a, b time.Time, step time.Duration) (*answer, error) {
	body, err := json.Marshal(map[string]any{"data": map[string]any{
		"type": "timeseries_request",
		"attributes": map[string]any{
			"from":     a.UnixMilli(),
			"to":       b.UnixMilli(),
			"interval": step.Milliseconds(),
			"queries":  []any{map[string]any{"data_source": "metrics", "name": "a", "query": expr}},
		},
	}})
	if err != nil {
		return nil, err
	}
	if err := c.wait(ctx); err != nil {
		return nil, err
	}
	var ans *answer
	intervals := int(b.Sub(a)/step) + 1
	var sent *http.Request
	if err := c.api.PostRead(ctx, "/api/v2/query/timeseries", body, maxBody, func(req *http.Request, r io.Reader) error {
		sent = req
		var err error
		ans, err = readAnswer(r, intervals)
		return err
	}); err != nil {
		return nil, err
	}
	if ans.errors != "" {
		return nil, fmt.Errorf("Datadog answered an error: %s", said(ans.errors, sent))
	}
	return ans, nil
}

// said is Datadog's text as an error says it: without the keys the request
// sent carried, should it echo them (its key files may have changed since),
// and cut short.
func said(text string, sent *http.Request) string {
	return clip(prom.ServerText(text, sent), 300)
}

// answer is what is read of a timeseries response.
type answer struct {
	series []map[string]string // each series' labels, from its group's tags
	times  []int64
	values [][]float64
	errors string
}

type seriesHead struct {
	GroupTags  []string `json:"group_tags"`
	QueryIndex int      `json:"query_index"`
}

// held reads from r, and, while left is 0 or more, no more than left bytes:
// one value's, so that one past its bound isn't read whole.
type held struct {
	r    io.Reader
	left int
}

var errHeld = errors.New("Datadog's answer has a series whose head is too long")

func (h *held) Read(p []byte) (int, error) {
	switch {
	case h.left < 0:
		return h.r.Read(p)
	case h.left == 0:
		return 0, errHeld
	}
	n, err := h.r.Read(p[:min(len(p), h.left)])
	h.left -= n
	return n, err
}

var errForm = errors.New("Datadog's answer isn't a timeseries response")

// errOneGroup is two series of one answer that come to the same labels:
// their tags differ only in what is no label (a bare tag, a key given two
// values). Which group's points are the monitor's can't be told, and both
// together are neither's.
var errOneGroup = errors.New("Datadog answered two series whose tags come to the same labels, which can't be told apart: not replayed")

// readAnswer reads a timeseries response as it streams in, holding its
// series, times and values to the bounds. A null value is NaN: an interval
// with no point.
func readAnswer(r io.Reader, intervals int) (*answer, error) {
	in := &held{r: r, left: -1}
	dec := json.NewDecoder(in)
	dec.UseNumber()
	a := &answer{}
	samples, labels := 0, 0
	// object reads an object, giving each key to read.
	object := func(read func(key string) error) error {
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			return orForm(err)
		}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return err
			}
			key, _ := k.(string)
			if err := read(key); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	}
	// array reads an array, or a null, each element read by one.
	array := func(one func() error) error {
		t, err := dec.Token()
		switch {
		case err != nil:
			return err
		case t == nil:
			return nil
		case t != json.Delim('['):
			return errForm
		}
		for dec.More() {
			if err := one(); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	}
	skip := func() error {
		var v json.RawMessage
		return dec.Decode(&v)
	}
	err := object(func(key string) error {
		switch key {
		case "errors":
			var v json.RawMessage
			if err := dec.Decode(&v); err != nil {
				return err
			}
			if s := strings.TrimSpace(string(v)); s != "null" && s != `""` && s != "[]" {
				a.errors = s
			}
			return nil
		case "data":
			return object(func(key string) error {
				if key != "attributes" {
					return skip()
				}
				return object(func(key string) error {
					switch key {
					case "series":
						return array(func() error {
							if len(a.series) >= maxSeries {
								return &tooLarge{fmt.Sprintf("more than %d series", maxSeries)}
							}
							// One series' head is held whole as it is decoded:
							// no more of it than maxHead is read, past what the
							// decoder has read ahead.
							var raw json.RawMessage
							in.left = maxHead
							err := dec.Decode(&raw)
							in.left = -1
							if err != nil {
								return err
							}
							if len(raw) > maxHead {
								return errHeld
							}
							var h seriesHead
							if err := json.Unmarshal(raw, &h); err != nil || h.QueryIndex != 0 {
								return errForm
							}
							// Its tags are held as its labels alone.
							l, err := groupLabels(h.GroupTags)
							if err != nil {
								return err
							}
							for k, v := range l {
								labels += len(k) + len(v) + 96
							}
							if labels += 64; labels > maxLabels {
								return &tooLarge{fmt.Sprintf("more than %d MiB of labels", maxLabels>>20)}
							}
							a.series = append(a.series, l)
							return nil
						})
					case "times":
						return array(func() error {
							if len(a.times) > intervals {
								return errForm
							}
							t, err := dec.Token()
							n, ok := t.(json.Number)
							if err != nil || !ok {
								return orForm(err)
							}
							ms, err := strconv.ParseInt(n.String(), 10, 64)
							if err != nil {
								return errForm
							}
							a.times = append(a.times, ms)
							return nil
						})
					case "values":
						return array(func() error {
							if len(a.values) >= maxSeries {
								return &tooLarge{fmt.Sprintf("more than %d series", maxSeries)}
							}
							var vs []float64
							err := array(func() error {
								if len(vs) > intervals {
									return errForm
								}
								if samples++; samples > maxSamples {
									return &tooLarge{fmt.Sprintf("more than %d values", maxSamples)}
								}
								t, err := dec.Token()
								if err != nil {
									return err
								}
								switch n := t.(type) {
								case nil:
									vs = append(vs, math.NaN())
								case json.Number:
									f, err := n.Float64()
									if err != nil {
										return errForm
									}
									vs = append(vs, f)
								default:
									return errForm // a value that isn't a number or null
								}
								return nil
							})
							a.values = append(a.values, vs)
							return err
						})
					}
					return skip()
				})
			})
		}
		return skip()
	})
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errForm
	}
	return a, nil
}

func orForm(err error) error {
	if err != nil {
		return err
	}
	return errForm
}

// spaced refuses times that aren't on the interval asked: each a whole
// number of it after the one before (one with no point in any group is left
// out), and two at least one apart. A coarser answer is none of these.
func (a *answer) spaced(step time.Duration) error {
	ms := step.Milliseconds()
	least := int64(0)
	for i := 1; i < len(a.times); i++ {
		d := a.times[i] - a.times[i-1]
		if d <= 0 {
			return errForm
		}
		if d%ms != 0 {
			return &coarse{time.Duration(d) * time.Millisecond, step}
		}
		if least == 0 || d < least {
			least = d
		}
	}
	if least > ms {
		return &coarse{time.Duration(least) * time.Millisecond, step}
	}
	return nil
}

// over are the answer's series over [from, to).
func (a *answer) over(from, to time.Time) ([]prom.Series, error) {
	if len(a.values) != len(a.series) {
		return nil, errForm
	}
	var out []prom.Series
	seen := map[string]bool{}
	for i, l := range a.series {
		k := sse.PairKey(l)
		vs := a.values[i]
		if len(vs) != len(a.times) {
			return nil, errForm
		}
		var samples []prom.Sample
		for j, v := range vs {
			t := time.UnixMilli(a.times[j]).UTC()
			if math.IsNaN(v) || t.Before(from) || !t.Before(to) {
				continue
			}
			samples = append(samples, prom.Sample{T: t, V: v})
		}
		if len(samples) > 0 {
			if seen[k] {
				return nil, errOneGroup
			}
			seen[k] = true
			out = append(out, prom.Series{Labels: l, Samples: samples})
		}
	}
	return out, nil
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") + "..."
	}
	return s
}

// groupLabels are a series' labels from its group's tags, key:value each,
// held as serve holds a firing's: 32 at most, a name of 128 bytes, a value
// of 256, 4 KB in all, none with a character that doesn't show; past them,
// the read fails. A tag with no value is no label, and a name of two values
// none's; key:N/A is kept, for the replay to leave the group out.
func groupLabels(tags []string) (map[string]string, error) {
	l := map[string]string{}
	twice := map[string]bool{}
	size := 0
	for _, t := range tags {
		k, v, ok := strings.Cut(t, ":")
		if !ok || k == "" || v == "" {
			continue
		}
		if was, ok := l[k]; ok {
			if was != v {
				twice[k] = true
			}
			continue
		}
		if !utf8.ValidString(t) || strings.IndexFunc(t, func(r rune) bool {
			return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) || rules.Turns(r)
		}) >= 0 || !rules.MonitorLabel(l, &size, k, v) {
			return nil, errors.New("Datadog's answer has a group whose tags are more than a firing's labels may be (32, a name of 128 bytes, a value of 256, 4 KB in all, each showing)")
		}
		l[k] = v
	}
	for k := range twice {
		delete(l, k)
	}
	return l, nil
}
