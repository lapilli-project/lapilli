package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
	"lapilli.dev/internal/verdict"
)

// GrafanaSearch asks Grafana's query API, /api/ds/query, the searches of
// rules on Elasticsearch and OpenSearch data sources, each at its
// evaluation's own window, with the body the alert path's queries have
// (docs/design/grafanadatasources.md). It is a POST that reads: what is sent
// is the rule's own query and the keys the alert path sets, nothing else.
type GrafanaSearch struct {
	// Base is --grafana, TokenFile --grafana-token-file, read for each
	// request.
	Base, TokenFile, Agent string
	// MaxSamples is the most points one answer may hold
	// (--max-samples; prom.DefaultMaxSamples when 0).
	MaxSamples int
	// Limit is each data source's Limiter, nil for the client's own.
	Limit func(uid string) *prom.Limiter
	// Warn is told, once a data source, that its evaluations are asked one a
	// request.
	Warn func(string)

	mu        sync.Mutex
	clients   map[string]*prom.Client
	unbatched map[string]bool
	labels    int // bytes of labels answered in the run
}

// The bounds on an answer of /api/ds/query, which is untrusted.
const (
	maxSearchAnswer = 64 << 20
	maxSearchFrames = 10_000
	maxSearchFields = 64
	maxSearchRows   = 100_000
	maxSeriesLabels = 64
	maxLabelBytes   = 4 << 10
	// maxSearchLabels is what a run's labels may take, as prom's answers'
	// (prom's maxAnswerLabels).
	maxSearchLabels = 128 << 20
)

var _ replay.Searcher = (*GrafanaSearch)(nil)

// SafeForSearches reports whether base may be searched: https, or a
// loopback address, so a token never crosses a network in the clear.
func SafeForSearches(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return u.Scheme == "http" && (host == "localhost" || ip != nil && ip.IsLoopback())
}

func (g *GrafanaSearch) client(uid string) *prom.Client {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c := g.clients[uid]; c != nil {
		return c
	}
	opts := []prom.Option{prom.CountedAs("grafana"), prom.WithHTTPClient(noRedirects), prom.WithMaxSamples(g.MaxSamples)}
	if g.Limit != nil {
		if l := g.Limit(uid); l != nil {
			opts = append(opts, prom.WithLimiter(l))
		}
	}
	if g.TokenFile != "" {
		opts = append(opts, prom.WithToken(tokenFrom(g.TokenFile)))
	}
	c := prom.New(strings.TrimRight(g.Base, "/"), g.Agent, opts...)
	if g.clients == nil {
		g.clients = map[string]*prom.Client{}
	}
	g.clients[uid] = c
	return c
}

// A SearchRequest is one request of /api/ds/query: what is sent, and the
// refIds of its evaluations in their order.
type SearchRequest struct {
	Body    []byte
	Headers [][2]string
	RefIDs  []string
}

// NewSearchRequest is the request for q at windows: its stored model, a copy
// for each window, with the keys Grafana's alert path sets (AlertQuery.
// GetModel): refId, the data source, intervalMs and maxDataPoints where
// missing or 0, and queryType; and the window. Several windows need batched
// (X-Query-V2: true), which hands each query its own.
func NewSearchRequest(q rules.Search, windows []replay.SearchWindow) (SearchRequest, error) {
	r := SearchRequest{Headers: [][2]string{{"X-Grafana-From-Expr", "true"}, {"X-Cache-Skip", "true"}}}
	if len(windows) == 0 {
		return r, errors.New("no evaluation to ask")
	}
	if len(windows) > 1 {
		if !q.Batched {
			return r, errors.New("several evaluations in one request of a data source that isn't batched")
		}
		r.Headers = append(r.Headers, [2]string{"X-Query-V2", "true"})
	}
	first, last := windows[0].From, windows[0].To
	queries := make([]map[string]any, len(windows))
	for i, w := range windows {
		if w.From.Before(first) {
			first = w.From
		}
		if w.To.After(last) {
			last = w.To
		}
		ref := q.Ref
		if len(windows) > 1 {
			ref = q.Ref + "~" + strconv.Itoa(i)
		}
		m := make(map[string]any, len(q.Model)+6)
		for k, v := range q.Model {
			m[k] = v
		}
		// The window is the request's alone: none the model holds goes.
		delete(m, "timeRange")
		m["refId"] = ref
		m["datasource"] = map[string]any{"uid": q.UID, "type": q.Type}
		if v, ok := m["intervalMs"].(float64); !ok || v == 0 {
			m["intervalMs"] = float64(1000)
		}
		if v, ok := m["maxDataPoints"].(float64); !ok || v == 0 {
			m["maxDataPoints"] = float64(43200)
		}
		if q.QueryType != "" {
			m["queryType"] = q.QueryType
		}
		if len(windows) > 1 {
			m["timeRange"] = map[string]any{"from": ms(w.From), "to": ms(w.To)}
		}
		queries[i] = m
		r.RefIDs = append(r.RefIDs, ref)
	}
	body, err := json.Marshal(map[string]any{"queries": queries, "from": ms(first), "to": ms(last)})
	r.Body = body
	return r, err
}

func ms(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }

// Search asks q at each window (replay.Searcher): in batches where the data
// source is batched, a batch whose answer fails split in halves down to one
// evaluation, and one whose times aren't in their own windows asked again one
// a request, the data source unbatched for the rest of the run.
func (g *GrafanaSearch) Search(ctx context.Context, q rules.Search, windows []replay.SearchWindow, got func(i int, a replay.SearchAnswer) error) error {
	batch := q.Batch()
	seen := 0 // the most points an evaluation answered
	for from := 0; from < len(windows); {
		if g.isUnbatched(q.UID) {
			batch = 1
		}
		n := min(batch, len(windows)-from)
		points, err := g.ask(ctx, q, windows[from:from+n], func(i int, a replay.SearchAnswer) error { return got(from+i, a) })
		if err != nil {
			return err
		}
		from += n
		if seen = max(seen, points); q.Batched && seen > 0 {
			batch = rules.BatchFor(seen)
		}
	}
	return nil
}

func (g *GrafanaSearch) isUnbatched(uid string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.unbatched[uid]
}

// errOutOfWindow is an answer with a time outside its evaluation's window.
var errOutOfWindow = errors.New("Grafana answered a point outside the evaluation's window")

// errBatch is a batch that failed, which halves of it may not.
type errBatch struct{ why error }

func (e errBatch) Error() string { return e.why.Error() }
func (e errBatch) Unwrap() error { return e.why }

// ask asks q at windows in one request, or, when that fails, in halves; and
// gives the most points one evaluation answered.
func (g *GrafanaSearch) ask(ctx context.Context, q rules.Search, windows []replay.SearchWindow, got func(int, replay.SearchAnswer) error) (int, error) {
	if len(windows) > 1 && g.isUnbatched(q.UID) {
		return g.halves(ctx, q, windows, got)
	}
	answers, points, err := g.once(ctx, q, windows)
	var failed errBatch
	switch {
	case errors.Is(err, errOutOfWindow) && len(windows) > 1:
		g.mu.Lock()
		first := !g.unbatched[q.UID]
		if g.unbatched == nil {
			g.unbatched = map[string]bool{}
		}
		g.unbatched[q.UID] = true
		g.mu.Unlock()
		if first && g.Warn != nil {
			g.Warn(fmt.Sprintf("--grafana: the data source %s answered evaluations of a batch outside their own windows: its evaluations are asked one a request from now", verdict.Clean(q.UID)))
		}
		return g.halves(ctx, q, windows, got)
	case errors.As(err, &failed) && len(windows) > 1:
		return g.halves(ctx, q, windows, got)
	case err != nil:
		return 0, err
	}
	for i, a := range answers {
		if err := got(i, a); err != nil {
			return 0, err
		}
	}
	return points, nil
}

func (g *GrafanaSearch) halves(ctx context.Context, q rules.Search, windows []replay.SearchWindow, got func(int, replay.SearchAnswer) error) (int, error) {
	mid := len(windows) / 2
	a, err := g.ask(ctx, q, windows[:mid], got)
	if err != nil {
		return 0, err
	}
	b, err := g.ask(ctx, q, windows[mid:], func(i int, x replay.SearchAnswer) error { return got(mid+i, x) })
	return max(a, b), err
}

// The answer of /api/ds/query, Grafana's data frames' JSON encoding
// (grafana-plugin-sdk-go, data/frame_json.go).
type queryAnswer struct {
	Message string `json:"message"`
	Results map[string]struct {
		Error  string      `json:"error"`
		Status int         `json:"status"`
		Frames []dataFrame `json:"frames"`
	} `json:"results"`
}

type dataFrame struct {
	Schema struct {
		Fields []struct {
			Name   string            `json:"name"`
			Type   string            `json:"type"`
			Labels map[string]string `json:"labels"`
		} `json:"fields"`
	} `json:"schema"`
	Data struct {
		Values   []json.RawMessage `json:"values"`
		Entities []*struct {
			NaN    []int `json:"NaN"`
			Inf    []int `json:"Inf"`
			NegInf []int `json:"NegInf"`
		} `json:"entities"`
	} `json:"data"`
}

// once sends one request and reads its answer.
func (g *GrafanaSearch) once(ctx context.Context, q rules.Search, windows []replay.SearchWindow) ([]replay.SearchAnswer, int, error) {
	if !SafeForSearches(g.Base) {
		return nil, 0, errors.New("--grafana must be https, or a loopback address, to be searched")
	}
	req, err := NewSearchRequest(q, windows)
	if err != nil {
		return nil, 0, err
	}
	status, body, err := g.client(q.UID).PostJSON(ctx, "/api/ds/query", req.Body, req.Headers, maxSearchAnswer)
	if err != nil {
		var ae *prom.APIError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
			return nil, 0, errBatch{err}
		}
		if ctx.Err() != nil || errors.Is(err, prom.ErrPastDeadline) {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("searching the data source: %w", err)
	}
	var a queryAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return nil, 0, fmt.Errorf("Grafana's answer (HTTP %d) isn't what its query API answers", status)
	}
	// An error of any refId: Elasticsearch gives an _msearch error to the
	// first alone.
	for _, ref := range req.RefIDs {
		if r, ok := a.Results[ref]; ok && r.Error != "" {
			return nil, 0, errBatch{fmt.Errorf("the search failed (HTTP %d): %s", status, said(r.Error))}
		}
	}
	if status != http.StatusOK {
		return nil, 0, errBatch{fmt.Errorf("the search failed (HTTP %d): %s", status, said(a.Message))}
	}
	out := make([]replay.SearchAnswer, len(windows))
	most, total := 0, 0
	max := g.MaxSamples
	if max <= 0 {
		max = prom.DefaultMaxSamples
	}
	for i, ref := range req.RefIDs {
		r, ok := a.Results[ref]
		if !ok {
			return nil, 0, errBatch{fmt.Errorf("Grafana answered nothing for %s", verdict.Clean(ref))}
		}
		ans, points, err := g.read(q, windows[i], r.Frames)
		if err != nil {
			return nil, 0, err
		}
		if total += points; total > max {
			return nil, 0, fmt.Errorf("an answer of more than --max-samples %d points", max)
		}
		out[i] = ans
		if points > most {
			most = points
		}
	}
	return out, most, nil
}

// said is Grafana's text of an error as it is shown: cleaned, and short.
func said(s string) string {
	s = verdict.Clean(prom.ServerText(s, nil))
	if len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "") + "…"
	}
	return s
}

// read is one evaluation's frames, as Grafana's converter reads them for
// these data sources (pkg/expr/converter.go): no frames, or a frame with no
// fields or rows, is no data; a frame of a time field and one number field,
// the labels on the number field, a series; a numeric table, one number
// field and strings, a number set with the strings as labels. Any other
// shape isn't guessed at.
func (g *GrafanaSearch) read(q rules.Search, w replay.SearchWindow, frames []dataFrame) (replay.SearchAnswer, int, error) {
	var out replay.SearchAnswer
	points := 0
	if len(frames) > maxSearchFrames {
		return out, 0, fmt.Errorf("an answer of more than %d series", maxSearchFrames)
	}
	least, slack := q.Bucket()
	rows := int(min(float64(maxSearchRows), float64(q.Window()/least)+2))
	for _, f := range frames {
		fields := f.Schema.Fields
		switch {
		case len(fields) == 0:
			continue
		case len(fields) > maxSearchFields || len(f.Data.Values) != len(fields):
			return out, 0, errors.New("a frame of more fields than is read, or of values that don't match them")
		}
		var times, numbers, texts []int
		for i, fl := range fields {
			switch fl.Type {
			case "time":
				times = append(times, i)
			case "number":
				numbers = append(numbers, i)
			case "string":
				texts = append(texts, i)
			}
		}
		if len(numbers) != 1 || len(times)+len(numbers)+len(texts) != len(fields) || len(times) > 1 || len(times) == 1 && len(texts) > 0 {
			return out, 0, unknownShape(fields)
		}
		n := numbers[0]
		values, err := numberColumn(f, n)
		if err != nil {
			return out, 0, err
		}
		limit := rows
		if len(times) == 0 {
			limit = maxSearchFrames
		}
		if len(values) > limit {
			return out, 0, fmt.Errorf("an answer of more than %d points a series", limit)
		}
		if len(values) == 0 {
			continue
		}
		points += len(values)
		if len(times) == 1 {
			if len(values) > 0 {
				var ts []*float64
				if err := json.Unmarshal(f.Data.Values[times[0]], &ts); err != nil || len(ts) != len(values) {
					return out, 0, errors.New("a frame whose times don't match its values")
				}
				low, high := float64(w.From.Add(-slack).UnixMilli()), float64(w.To.UnixMilli())
				for _, t := range ts {
					if t == nil || *t < low || *t > high {
						return out, 0, errOutOfWindow
					}
				}
			}
			labels, err := g.checkLabels(fields[n].Labels)
			if err != nil {
				return out, 0, err
			}
			out.Series = append(out.Series, replay.SearchSeries{Labels: labels, Values: values})
		} else {
			columns := map[string][]*string{}
			for _, i := range texts {
				var col []*string
				if err := json.Unmarshal(f.Data.Values[i], &col); err != nil || len(col) != len(values) {
					return out, 0, errors.New("a table whose columns don't match")
				}
				columns[fields[i].Name] = col
			}
			if len(out.Series)+len(values) > maxSearchFrames {
				return out, 0, fmt.Errorf("an answer of more than %d series", maxSearchFrames)
			}
			for row := range values {
				l := map[string]string{}
				for name, col := range columns {
					if col[row] != nil {
						l[name] = *col[row]
					} else {
						l[name] = ""
					}
				}
				labels, err := g.checkLabels(l)
				if err != nil {
					return out, 0, err
				}
				out.Series = append(out.Series, replay.SearchSeries{Labels: labels, Values: values[row : row+1], Number: true})
			}
		}
		for _, v := range values {
			if !sse.IsNone(v) && !(q.CountsNothingAsZero() && v == 0) {
				out.Documents = true
				break
			}
		}
	}
	return out, points, nil
}

func unknownShape(fields []struct {
	Name   string            `json:"name"`
	Type   string            `json:"type"`
	Labels map[string]string `json:"labels"`
}) error {
	types := make([]string, 0, len(fields))
	for _, f := range fields {
		types = append(types, said(f.Type))
	}
	return fmt.Errorf("a frame of fields %s isn't a shape Lapilli reads: a time and a number, or a table of one number and strings", strings.Join(types[:min(len(types), 8)], ", "))
}

// numberColumn is a frame's number field: null is none (sse.None), and NaN
// and the infinities, which frame JSON writes as null, are read back from
// data.entities.
func numberColumn(f dataFrame, i int) ([]float64, error) {
	var col []*float64
	if err := json.Unmarshal(f.Data.Values[i], &col); err != nil {
		return nil, errors.New("a number field whose values aren't numbers")
	}
	if len(col) > maxSearchRows {
		return nil, fmt.Errorf("an answer of more than %d points a series", maxSearchRows)
	}
	out := make([]float64, len(col))
	for j, v := range col {
		if v == nil {
			out[j] = sse.None
		} else {
			out[j] = *v
		}
	}
	if i < len(f.Data.Entities) && f.Data.Entities[i] != nil {
		e := f.Data.Entities[i]
		for _, x := range []struct {
			at []int
			v  float64
		}{{e.NaN, math.NaN()}, {e.Inf, math.Inf(1)}, {e.NegInf, math.Inf(-1)}} {
			for _, j := range x.at {
				if j < 0 || j >= len(out) {
					return nil, errors.New("a frame that names a row it doesn't have")
				}
				out[j] = x.v
			}
		}
	}
	return out, nil
}

// checkLabels holds a series' labels to the bounds, and counts them against
// the run's.
func (g *GrafanaSearch) checkLabels(l map[string]string) (map[string]string, error) {
	if len(l) > maxSeriesLabels {
		return nil, fmt.Errorf("a series of more than %d labels", maxSeriesLabels)
	}
	size := 0
	for k, v := range l {
		if len(k)+len(v) > maxLabelBytes {
			return nil, fmt.Errorf("a label of more than %d KiB", maxLabelBytes>>10)
		}
		size += len(k) + len(v) + 32
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.labels += size; g.labels > maxSearchLabels {
		return nil, fmt.Errorf("the run's answers hold more than %d MiB of labels", maxSearchLabels>>20)
	}
	if l == nil {
		return map[string]string{}, nil
	}
	return l, nil
}

// SearchInfo is what Grafana says of the data sources searched: whether it
// batches evaluations (12.2 and later), and each plugin's version, by the
// data source's uid.
type SearchInfo struct {
	Version  string
	Batches  bool
	Plugins  map[string]string
	PluginOf map[string]string // the plugin's id, by uid
}

// ReadSearchInfo reads Grafana's frontend settings for SearchInfo. It only
// reads.
func ReadSearchInfo(ctx context.Context, base, tokenFile, agent string, uids []string) (SearchInfo, error) {
	info := SearchInfo{Plugins: map[string]string{}, PluginOf: map[string]string{}}
	body, err := (GrafanaHistory{URL: base, TokenFile: tokenFile, Agent: agent}).client().Get(ctx, "/api/frontend/settings", maxSettingsBody)
	if err != nil {
		return info, fmt.Errorf("--grafana: reading its frontend settings: %w", err)
	}
	var s struct {
		BuildInfo struct {
			Version string `json:"version"`
		} `json:"buildInfo"`
		Datasources map[string]struct {
			UID  string `json:"uid"`
			Type string `json:"type"`
			Meta struct {
				Info struct {
					Version string `json:"version"`
				} `json:"info"`
			} `json:"meta"`
		} `json:"datasources"`
	}
	if err := json.Unmarshal(body, &s); err != nil {
		return info, fmt.Errorf("--grafana: its frontend settings aren't what was expected: %v", err)
	}
	info.Version = said(s.BuildInfo.Version)
	info.Batches = batchesFrom(s.BuildInfo.Version)
	for _, d := range s.Datasources {
		if slices.Contains(uids, d.UID) && rules.SearchKind(d.Type) {
			info.Plugins[d.UID] = said(d.Meta.Info.Version)
			info.PluginOf[d.UID] = d.Type
		}
	}
	return info, nil
}

// batchesFrom reports whether a Grafana of this version hands each query of
// a request its own time range with X-Query-V2 (12.2 and later, as its
// source says).
func batchesFrom(version string) bool {
	major, rest, ok := strings.Cut(version, ".")
	if !ok {
		return false
	}
	minor, _, _ := strings.Cut(rest, ".")
	a, err1 := strconv.Atoi(major)
	b, err2 := strconv.Atoi(minor)
	return err1 == nil && err2 == nil && (a > 12 || a == 12 && b >= 2)
}
