package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"lapilli.dev/internal/nrql"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

// New Relic, through NerdGraph, its GraphQL API (docs/design/newrelic.md):
// the NRQL alert conditions of one account, and what each one's query was,
// window by window. Two documents, both queries, are all that is ever sent:
// what New Relic is asked for goes in their variables.

// AlarmsNewRelic is the kind of an --alarms URL of New Relic's.
const AlarmsNewRelic = "newrelic"

// NewRelicHosts are NerdGraph's, in the US, the EU and Japan: nowhere else
// is a key sent.
var NewRelicHosts = []string{"api.newrelic.com", "api.eu.newrelic.com", "api.jp.newrelic.com"}

var (
	newRelicAccount     = regexp.MustCompile(`^account=([1-9][0-9]{0,17})$`)
	newRelicKey         = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,512}$`)
	newRelicConditionID = regexp.MustCompile(`^[0-9]{1,20}$`)
)

// The documents NerdGraph is sent.
const (
	nerdGraphConditions = `query($account: Int!, $cursor: String) {
  actor { account(id: $account) { alerts {
    nrqlConditionsSearch(cursor: $cursor) {
      nextCursor
      nrqlConditions {
        id name type enabled policyId description runbookUrl
        nrql { query dataAccountId evaluationOffset }
        terms { operator priority threshold thresholdDuration thresholdOccurrences }
        signal { aggregationWindow aggregationMethod aggregationDelay aggregationTimer
                 fillOption fillValue slideBy evaluationDelay evaluationOffset }
        expiration { expirationDuration openViolationOnExpiration
                     closeViolationsOnExpiration ignoreOnExpectedTermination }
        violationTimeLimitSeconds
        ... on AlertsNrqlStaticCondition {
          terms { prediction { predictBy preferPredictionViolation } } }
        ... on AlertsNrqlBaselineCondition { baselineDirection signalSeasonality }
      }
    }
  } } }
}`
	nerdGraphHistory = `query($account: Int!, $nrql: Nrql!, $timeout: Seconds, $raw: Boolean!) {
  actor { account(id: $account) {
    nrql(query: $nrql, timeout: $timeout) { results rawResponse @include(if: $raw) }
  } }
}`
)

// NerdGraphDocuments are all the documents Lapilli sends NerdGraph.
var NerdGraphDocuments = []string{nerdGraphConditions, nerdGraphHistory}

// The bounds of what is asked and read.
const (
	nrAnswerLimit   = 16 << 20
	nrMaxPages      = 1000
	nrMaxConditions = 10_000
	nrMaxFacets     = 5000
	nrChunkWindows  = 360
	nrLeastWindows  = 30
	nrAtOnce        = 5
	// NRQL's own limit of a query, and what the request is given beside.
	nrQuerySeconds   = 60
	nrRequestTimeout = 90 * time.Second
	// The waits on 429, as recipes/firings/newrelic.sh has them.
	nrFirstWait = 5 * time.Second
	nrMostWait  = 120 * time.Second
	nrWaits     = 5
	nrRunWaits  = 10 * time.Minute
	// NewRelicPerMinute is how many requests are asked in a minute unless
	// --newrelic-requests says otherwise: a fifth of an account's 3,000.
	NewRelicPerMinute = 600
)

// What New Relic keeps of the data some types are asked of, past which a
// query reads another thing, or nothing (manage data retention).
var (
	nrSampleDays = 8
	nrMetricDays = 30
)

// NewRelicAccount is the account of a NerdGraph URL, https on one of
// NewRelicHosts, /graphql?account=ID and nothing else.
func NewRelicAccount(raw string) (int64, error) {
	bad := fmt.Errorf("want NerdGraph, https://%s/graphql?account=ID (or %s, %s)", NewRelicHosts[0], NewRelicHosts[1], NewRelicHosts[2])
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !slices.Contains(NewRelicHosts, u.Host) || u.User != nil || u.Path != "/graphql" || u.RawPath != "" ||
		strings.Contains(raw, "#") {
		return 0, bad
	}
	m := newRelicAccount.FindStringSubmatch(u.RawQuery)
	if m == nil {
		return 0, bad
	}
	a, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || a > math.MaxInt32 {
		return 0, bad
	}
	return a, nil
}

// NerdGraph asks one New Relic account.
type NerdGraph struct {
	URL     string
	Account int64
	Agent   string
	// Transport carries the requests; nil for the default.
	Transport http.RoundTripper
	// PerMinute is the most requests asked in a minute, 0 for
	// NewRelicPerMinute; MaxSamples, the most windows of one day of a
	// condition read, 0 for prom.DefaultMaxSamples.
	PerMinute, MaxSamples int
	// Now and Sleep are the clock's; nil for the real one's.
	Now   func() time.Time
	Sleep func(context.Context, time.Duration) error

	key  string
	once sync.Once
	sem  chan struct{}

	mu     sync.Mutex
	next   time.Time // the earliest the next request starts
	waited time.Duration
	kept   map[string]*keptAsk
}

// NewNerdGraph is a client of the account a NerdGraph URL names, with the
// user key keyFile holds: one line.
func NewNerdGraph(raw, keyFile, agent string) (*NerdGraph, error) {
	account, err := NewRelicAccount(raw)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(keyFile)
	if err != nil {
		return nil, fmt.Errorf("the New Relic key: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return nil, fmt.Errorf("the New Relic key: %w", err)
	}
	key := strings.TrimRight(string(b), " \t\r\n")
	// Neither the key nor what else the file holds is said.
	if !newRelicKey.MatchString(key) {
		return nil, fmt.Errorf("the New Relic key: %s doesn't hold a key: one line of letters, digits and - . _ ~ + / =", keyFile)
	}
	return &NerdGraph{URL: raw, Account: account, Agent: agent, key: key}, nil
}

func (n *NerdGraph) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

func (n *NerdGraph) sleep(ctx context.Context, d time.Duration) error {
	if at, ok := ctx.Deadline(); ok && time.Now().Add(d).After(at) {
		return prom.ErrPastDeadline
	}
	if n.Sleep != nil {
		return n.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// turn waits for the request's turn: no more than PerMinute a minute.
func (n *NerdGraph) turn(ctx context.Context) error {
	per := n.PerMinute
	if per <= 0 {
		per = NewRelicPerMinute
	}
	n.mu.Lock()
	now := n.now()
	at := n.next
	if at.Before(now) {
		at = now
	}
	n.next = at.Add(time.Minute / time.Duration(per))
	n.mu.Unlock()
	if d := at.Sub(now); d > 0 {
		prom.CountPaced(ctx, "newrelic", d)
		return n.sleep(ctx, d)
	}
	return ctx.Err()
}

// errTooLarge is an answer past nrAnswerLimit.
var errTooLarge = errors.New("New Relic's answer is over 16 MiB")

// ask sends one document with its variables, and decodes its data into out.
func (n *NerdGraph) ask(ctx context.Context, document string, variables map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": document, "variables": variables})
	if err != nil {
		return err
	}
	n.once.Do(func() { n.sem = make(chan struct{}, nrAtOnce) })
	select {
	case n.sem <- struct{}{}:
		defer func() { <-n.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	e := endpoint{base: n.URL, what: "New Relic", flag: "--newrelic", agent: n.Agent, transport: n.Transport, timeout: nrRequestTimeout}
	sign := Creds{Sign: func(r *http.Request) error {
		r.Header.Set("API-Key", n.key)
		return nil
	}}
	wait := nrFirstWait
	for waits := 0; ; {
		if err := n.turn(ctx); err != nil {
			return err
		}
		code, header, answer, err := e.call(ctx, http.MethodPost, n.URL, body,
			http.Header{"Accept": {"application/json"}, "Content-Type": {"application/json"}}, sign, nrAnswerLimit)
		prom.CountSent(ctx, "newrelic", code)
		var large *tooLarge
		if errors.As(err, &large) {
			return errTooLarge
		}
		if err != nil {
			return errors.New(strings.ReplaceAll(err.Error(), n.key, "REDACTED"))
		}
		if code == http.StatusTooManyRequests {
			d := wait
			if s, err := strconv.Atoi(header.Get("Retry-After")); err == nil && s >= 0 {
				d = min(time.Duration(min(s, 1000))*time.Second, nrMostWait)
			} else {
				d, wait = min(d, nrMostWait), wait*2
			}
			waits++
			n.mu.Lock()
			over := waits > nrWaits || n.waited+d > nrRunWaits
			if !over {
				n.waited += d
			}
			n.mu.Unlock()
			if over {
				return errors.New("New Relic still says too many requests (HTTP 429)")
			}
			prom.CountAgain(ctx, "newrelic", d)
			if err := n.sleep(ctx, d); err != nil {
				return err
			}
			continue
		}
		if code/100 != 2 {
			return fmt.Errorf("New Relic: HTTP %d: %s", code, answered([]byte(strings.ReplaceAll(string(answer), n.key, "REDACTED")), 300))
		}
		var a struct {
			Data   json.RawMessage `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(answer, &a); err != nil {
			return errors.New("New Relic answered something that isn't NerdGraph's JSON")
		}
		if len(a.Errors) > 0 {
			return fmt.Errorf("New Relic says: %s", answered([]byte(strings.ReplaceAll(a.Errors[0].Message, n.key, "REDACTED")), 300))
		}
		if len(a.Data) == 0 {
			return errors.New("New Relic answered no data")
		}
		if err := decode(a.Data, out); err != nil {
			return errors.New("New Relic answered data of a shape Lapilli doesn't read")
		}
		return nil
	}
}

// Conditions are the account's NRQL conditions, every page, each as
// NerdGraph writes it.
func (n *NerdGraph) Conditions(ctx context.Context) ([]map[string]any, error) {
	var out []map[string]any
	var cursor any
	seen := map[string]bool{}
	for range nrMaxPages {
		var a struct {
			Actor struct {
				Account struct {
					Alerts struct {
						Search *struct {
							Next       string           `json:"nextCursor"`
							Conditions []map[string]any `json:"nrqlConditions"`
						} `json:"nrqlConditionsSearch"`
					} `json:"alerts"`
				} `json:"account"`
			} `json:"actor"`
		}
		if err := n.ask(ctx, nerdGraphConditions, map[string]any{"account": n.Account, "cursor": cursor}, &a); err != nil {
			return nil, err
		}
		s := a.Actor.Account.Alerts.Search
		if s == nil {
			return nil, errors.New("New Relic answered no list of NRQL conditions")
		}
		out = append(out, s.Conditions...)
		if len(out) > nrMaxConditions {
			return nil, fmt.Errorf("more than %d NRQL conditions", nrMaxConditions)
		}
		if s.Next == "" {
			return out, nil
		}
		if seen[s.Next] {
			return nil, errors.New("New Relic answered the same page cursor twice")
		}
		seen[s.Next] = true
		cursor = s.Next
	}
	return nil, fmt.Errorf("more than %d pages of NRQL conditions", nrMaxPages)
}

// readNewRelic is the account's NRQL conditions, a document each, as
// NerdGraph's answer with that one condition.
func (a *Alarms) readNewRelic(ctx context.Context) ([]rules.Doc, []string, error) {
	n := a.NerdGraph
	if n == nil || n.URL != a.URL {
		return nil, nil, errors.New("New Relic's conditions are read with --newrelic, the same URL, and --newrelic-key-file")
	}
	conditions, err := n.Conditions(ctx)
	if err != nil {
		return nil, nil, err
	}
	var docs []rules.Doc
	var passed []string
	seen := map[string]bool{}
	for _, c := range conditions {
		id, _ := c["id"].(string)
		if !newRelicConditionID.MatchString(id) || seen[id] {
			passed = append(passed, fmt.Sprintf("--alarms %s: a condition without an id of its own is passed over", a.Source))
			continue
		}
		seen[id] = true
		c = ownData(c, n.Account)
		d, err := a.doc(id, map[string]any{"data": map[string]any{"actor": map[string]any{"account": map[string]any{"alerts": map[string]any{
			"nrqlConditionsSearch": map[string]any{"nrqlConditions": []any{c}}}}}}})
		if err != nil {
			return nil, nil, err
		}
		docs = append(docs, d)
	}
	return docs, passed, nil
}

// nrResult is what one query answers.
type nrResult struct {
	Results []map[string]any `json:"results"`
	Raw     map[string]any   `json:"rawResponse"`
}

func (n *NerdGraph) query(ctx context.Context, q string, raw bool) (nrResult, error) {
	var a struct {
		Actor struct {
			Account struct {
				NRQL *nrResult `json:"nrql"`
			} `json:"account"`
		} `json:"actor"`
	}
	err := n.ask(ctx, nerdGraphHistory, map[string]any{"account": n.Account, "nrql": q, "timeout": nrQuerySeconds, "raw": raw}, &a)
	if err != nil {
		return nrResult{}, err
	}
	if a.Actor.Account.NRQL == nil {
		return nrResult{}, errors.New("New Relic answered no NRQL results")
	}
	return *a.Actor.Account.NRQL, nil
}

// The event types New Relic documents a retention of, other than the 30 days
// it keeps custom events, logs and network flows (120 with Data Plus).
var (
	// APM, browser, distributed tracing, Lambda and process data.
	nrShortTypes = []string{"Transaction", "TransactionError", "TransactionTrace", "ErrorTrace", "SqlTrace", "PageView", "PageViewTiming",
		"PageAction", "BrowserInteraction", "AjaxRequest", "JavaScriptError", "Span", "AwsLambdaInvocation", "AwsLambdaInvocationError", "ProcessSample"}
)

// retained are the days New Relic documents it keeps a type's data, without
// Data Plus and with it.
func retained(typ string) []int {
	switch {
	case slices.Contains(nrShortTypes, typ):
		return []int{8, 98}
	case strings.HasPrefix(typ, "Synthetic"):
		return []int{395}
	case strings.HasSuffix(typ, "Sample"):
		// Infrastructure integrations.
		return []int{395, 485}
	}
	return []int{30, 120}
}

// keptAsk is one question of where a type's data begins, asked once.
type keptAsk struct {
	once sync.Once
	at   time.Time
	err  error
}

// firstKept is the start of the first day, between since and until, that
// New Relic still keeps the i-th type's data from; zero when it keeps it
// from since's day. A first event is that edge only on the day a documented
// retention predicts: a type first written later has lost nothing.
func (n *NerdGraph) firstKept(ctx context.Context, q *nrql.Query, i int, since, until time.Time) (time.Time, error) {
	key := fmt.Sprintf("%s %d %d", q.Types[i], since.Unix()/3600, until.Unix()/3600)
	n.mu.Lock()
	if n.kept == nil {
		n.kept = map[string]*keptAsk{}
	}
	k := n.kept[key]
	if k == nil {
		k = &keptAsk{}
		n.kept[key] = k
	}
	n.mu.Unlock()
	k.once.Do(func() {
		r, err := n.query(ctx, q.Kept(i, since, until), false)
		if err != nil {
			k.err = err
			return
		}
		if len(r.Results) != 1 {
			return
		}
		ms, ok := number(r.Results[0]["lapilli_first"])
		if !ok || ms < float64(since.UnixMilli()) || ms >= float64(until.UnixMilli()) {
			return
		}
		day := time.UnixMilli(int64(ms)).UTC().Truncate(24 * time.Hour)
		// The oldest day kept may be a part of a day, or the first whole
		// one.
		age := int(n.now().UTC().Truncate(24*time.Hour).Sub(day) / (24 * time.Hour))
		if day.After(since) && slices.ContainsFunc(retained(q.Types[i]), func(d int) bool { return age == d || age == d-1 }) {
			k.at = day
		}
	})
	return k.at, k.err
}

// number is a finite JSON number.
func number(v any) (float64, bool) {
	var f float64
	switch x := v.(type) {
	case json.Number:
		var err error
		if f, err = x.Float64(); err != nil {
			return 0, false
		}
	case float64:
		f = x
	default:
		return 0, false
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}

// signals gathers an account's answer, a chunk at a time: by holds the
// windows of the chunk being read, given to each and let go before the next
// is asked. seen are the signals of every chunk, and days how many windows
// of each day there were.
type signals struct {
	by   map[string]*replay.NRQLSignal
	seen map[string]bool
	days map[int64]int
	max  int
	cut  bool
	kept time.Time
	each func(replay.NRQLAnswer) error
}

// give gives the chunk read to each, and lets its windows go.
func (s *signals) give() error {
	a := replay.NRQLAnswer{Kept: s.kept, FacetsCut: s.cut}
	for _, k := range slices.Sorted(maps.Keys(s.by)) {
		sig := s.by[k]
		slices.SortFunc(sig.Windows, func(a, b nrql.Window) int { return int(a.Start - b.Start) })
		for i := 1; i < len(sig.Windows); i++ {
			if sig.Windows[i].Start == sig.Windows[i-1].Start {
				return errors.New("New Relic answered a window of a signal twice")
			}
		}
		a.Signals = append(a.Signals, *sig)
	}
	clear(s.by)
	s.cut = false
	return s.each(a)
}

// Bound is the most signals and incidents a rule's replay holds
// (replay.NewRelic): --max-samples.
func (n *NerdGraph) Bound() int {
	if n.MaxSamples > 0 {
		return n.MaxSamples
	}
	return prom.DefaultMaxSamples
}

// Windows gives each the windows of c's query that held data, from since, or
// the window's multiple before it, to until, by signal, a chunk at a time
// (replay.NewRelic).
func (n *NerdGraph) Windows(ctx context.Context, c *nrql.Condition, since, until time.Time, each func(replay.NRQLAnswer) error) error {
	q := c.Query
	w := int64(c.Window / time.Second)
	if w <= 0 {
		return errors.New("a condition without a window")
	}
	from := since.Unix() / w * w
	to := until.Unix() / w * w
	s := &signals{by: map[string]*replay.NRQLSignal{}, seen: map[string]bool{}, days: map[int64]int{}, max: n.Bound(), each: each}
	// Days New Relic no longer keeps as the query needs them aren't asked.
	keep := 0
	if q.Metric() {
		keep = nrMetricDays
	}
	if q.Samples() {
		keep = nrSampleDays
	}
	if keep > 0 {
		if first := n.now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-keep); first.Unix() > from {
			from = (first.Unix() + w - 1) / w * w
			s.kept = first
		}
	}
	if from >= to {
		return s.give()
	}
	for i := range q.Types {
		at, err := n.firstKept(ctx, q, i, time.Unix(from, 0).UTC(), time.Unix(to, 0).UTC())
		if err != nil {
			return err
		}
		if at.After(s.kept) {
			s.kept = at
		}
	}
	size := min(int64(nrChunkWindows), max(86400/w, 1))
	if q.Samples() {
		// Raw samples answer a range under an hour.
		size = min(size, max((59*60)/w, 1))
	}
	for a := from; a < to; a += size * w {
		if err := n.chunk(ctx, c, s, a, min(a+size*w, to)); err != nil {
			return err
		}
	}
	return nil
}

// chunk asks [from, to), in halves when the answer is too large.
func (n *NerdGraph) chunk(ctx context.Context, c *nrql.Condition, s *signals, from, to int64) error {
	w := int64(c.Window / time.Second)
	q := c.Query.History(time.Unix(from, 0), time.Unix(to, 0), c.Window)
	r, err := n.query(ctx, q, false)
	raw := err == nil && len(r.Results) > 0 && r.Results[0]["beginTimeSeconds"] == nil
	if raw {
		r, err = n.query(ctx, q, true)
	}
	switch {
	case errors.Is(err, errTooLarge):
		windows := (to - from) / w
		if windows <= nrLeastWindows {
			return &replay.QueryRefused{Why: errTooLarge.Error()}
		}
		mid := from + windows/2*w
		if err := n.chunk(ctx, c, s, from, mid); err != nil {
			return err
		}
		return n.chunk(ctx, c, s, mid, to)
	case err != nil:
		return err
	}
	if raw {
		if err := s.raw(c, r.Raw, from, to); err != nil {
			return err
		}
		return s.give()
	}
	facets := map[string]bool{}
	for _, e := range r.Results {
		k, err := s.window(c, e["facet"], e, e["lapilli_value"], e["lapilli_points"], from, to)
		if err != nil {
			return err
		}
		facets[k] = true
	}
	s.cut = s.cut || len(c.Query.Facets) > 0 && len(facets) >= nrMaxFacets
	return s.give()
}

// raw reads NRDB's own shape of a chunk: a time series, or one a facet.
func (s *signals) raw(c *nrql.Condition, r map[string]any, from, to int64) error {
	shape := errors.New("New Relic answered a raw response of a shape Lapilli doesn't read")
	read := func(facet, series any) error {
		l, ok := series.([]any)
		if !ok {
			return shape
		}
		for _, x := range l {
			e, ok := x.(map[string]any)
			if !ok {
				return shape
			}
			res, ok := e["results"].([]any)
			if !ok || len(res) != 2 {
				return shape
			}
			var v [2]any
			for i := range v {
				m, ok := res[i].(map[string]any)
				if _, apdex := apdexScore(m); ok && i == 0 && apdex {
					// An apdex is its own object, not under its function's
					// name as the others are: window reads its score.
					v[i] = m
					continue
				}
				if !ok || len(m) != 1 {
					return shape
				}
				for _, x := range m {
					v[i] = x
				}
			}
			if _, err := s.window(c, facet, e, v[0], v[1], from, to); err != nil {
				return err
			}
		}
		return nil
	}
	if len(c.Query.Facets) == 0 {
		return read(nil, r["timeSeries"])
	}
	l, ok := r["facets"].([]any)
	if !ok {
		return shape
	}
	for _, x := range l {
		f, ok := x.(map[string]any)
		if !ok {
			return shape
		}
		if err := read(f["name"], f["timeSeries"]); err != nil {
			return err
		}
	}
	s.cut = s.cut || len(l) >= nrMaxFacets
	return nil
}

// apdexScore is the score of an apdex as New Relic answers it, an object of
// the score and of how many events were satisfied, tolerated and frustrated
// (s, t, f) of how many (count); false for any other object.
func apdexScore(m map[string]any) (any, bool) {
	score, ok := m["score"]
	if !ok {
		return nil, false
	}
	for k := range m {
		switch k {
		case "score", "s", "t", "f", "count":
		default:
			return nil, false
		}
	}
	return score, true
}

// window adds one bucket of an answer, and gives its signal's key.
func (s *signals) window(c *nrql.Condition, facet any, e map[string]any, value, points any, from, to int64) (string, error) {
	w := int64(c.Window / time.Second)
	begin, ok1 := number(e["beginTimeSeconds"])
	end, ok2 := number(e["endTimeSeconds"])
	if !ok1 || !ok2 || begin != math.Trunc(begin) || int64(begin) < from || int64(end) > to || int64(end-begin) != w || (int64(begin)-from)%w != 0 {
		return "", errors.New("New Relic answered a bucket that isn't a window of what was asked")
	}
	var values []string
	// A signal is told by its facet's values as JSON has them: 1 isn't "1",
	// nor null "". kinds are the types of those that aren't strings, which
	// its labels say.
	var typed []any
	var kinds []string
	if len(c.Query.Facets) > 0 {
		list, many := facet.([]any)
		if !many {
			list = []any{facet}
		}
		if len(list) != len(c.Query.Facets) {
			return "", errors.New("New Relic answered a facet of another shape than the query's")
		}
		typed = list
		for _, v := range list {
			value, kind := "", ""
			switch x := v.(type) {
			case string:
				value = x
			case json.Number:
				value, kind = x.String(), "number"
			case bool:
				value, kind = strconv.FormatBool(x), "boolean"
			case nil:
				kind = "null"
			default:
				return "", errors.New("New Relic answered a facet that isn't a value")
			}
			values, kinds = append(values, value), append(kinds, kind)
		}
	}
	kb, err := json.Marshal(typed)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(kb)
	k := string(sum[:])
	p, _ := number(points)
	if points != nil {
		if _, ok := number(points); !ok {
			return "", errors.New("New Relic answered a count that isn't a number")
		}
	}
	// No event reached the window: it had no value at all.
	if p <= 0 || value == nil {
		return k, nil
	}
	if m, ok := value.(map[string]any); ok {
		// percentile: {"95": 1.8}; apdex: its score, with the counts it is
		// of, which a condition holds to its threshold.
		if score, ok := apdexScore(m); ok {
			value = score
		} else if len(m) != 1 {
			return "", errors.New("New Relic answered a value that is more than one number")
		} else {
			for _, x := range m {
				value = x
			}
		}
		if value == nil {
			return k, nil
		}
	}
	v, ok := number(value)
	if !ok {
		return "", errors.New("New Relic answered a value that isn't a finite number")
	}
	sig := s.by[k]
	if sig == nil {
		if !s.seen[k] && len(s.seen) >= nrMaxConditions*10 {
			return "", &replay.QueryRefused{Why: "it has more signals than a replay holds"}
		}
		s.seen[k] = true
		sig = &replay.NRQLSignal{Key: k, Labels: facetLabels(c.Query.Facets, values, kinds)}
		s.by[k] = sig
	}
	day := int64(begin) / 86400
	if s.days[day]++; s.days[day] > s.max {
		return "", &replay.QueryRefused{Why: fmt.Sprintf("its windows of a day are more than %d (--max-samples)", s.max)}
	}
	sig.Windows = append(sig.Windows, nrql.Window{Start: int64(begin), Value: v})
	return k, nil
}

// facetLabels are a signal's facet values as labels, bounded as serve takes
// them: 32 of them, 128 bytes a name, 256 a value, 4 KB in all. A value cut,
// or with what doesn't show taken out, ends in a hash of the whole, so two
// signals don't show as one. A value that isn't a string (a number, a
// boolean, null) says its type in a second label, NAME.nrql_type, so that it
// and the string written alike don't either, and the value itself is left to
// match an incident's labels by.
func facetLabels(names, values, kinds []string) map[string]string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
				return -1
			}
			return r
		}, strings.ToValidUTF8(s, "�"))
	}
	out := map[string]string{}
	all := 0
	for i, name := range names {
		if i >= len(values) || len(out) >= 32 {
			break
		}
		name, v := clean(name), clean(values[i])
		if name == "" || len(name) > 128 || strings.HasPrefix(name, "__") {
			continue
		}
		if i < len(kinds) && kinds[i] != "" {
			typed := strings.ToValidUTF8(name[:min(len(name), 118)], "") + ".nrql_type"
			out[typed] = kinds[i]
			all += len(typed) + len(kinds[i]) + 6
		}
		if values[i] == "" {
			continue
		}
		if v != values[i] || len(v) > 256 {
			sum := sha256.Sum256([]byte(values[i]))
			if len(v) > 240 {
				v = strings.ToValidUTF8(v[:240], "")
			}
			v += "…" + hex.EncodeToString(sum[:4])
		}
		if all += len(name) + len(v) + 6; all > 4096 {
			break
		}
		out[name] = v
	}
	return out
}

// ownData is a condition without the dataAccountId that names the account it
// is read from: a document read again later, with no account in hand
// (rules.NewRelicDocs), then reads it as the account's own. One that names
// another account's keeps it, and isn't replayed.
func ownData(c map[string]any, account int64) map[string]any {
	q, _ := c["nrql"].(map[string]any)
	v, has := q["dataAccountId"]
	if f, ok := number(v); !has || !ok || int64(f) != account {
		return c
	}
	nq := make(map[string]any, len(q))
	for k, x := range q {
		if k != "dataAccountId" {
			nq[k] = x
		}
	}
	out := make(map[string]any, len(c))
	for k, x := range c {
		out[k] = x
	}
	out["nrql"] = nq
	return out
}
