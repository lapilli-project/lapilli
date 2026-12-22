package alarmtest

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NewRelic is NerdGraph as its documentation shows it (docs/design/
// newrelic.md): nrqlConditionsSearch, a cursor a page, and nrql, answered
// a bucket a facet. It reads no NRQL but the SINCE, UNTIL and TIMESERIES
// Lapilli writes, and which type a query is of. None of it has been checked
// against an account.
type NewRelic struct {
	Key     string
	Account int
	// Conditions are the account's, as NerdGraph writes each; PageSize,
	// how many a page holds, 0 for all.
	Conditions []map[string]any
	PageSize   int
	// Data are the signals of each event type.
	Data map[string][]NewRelicSignal
	// First is the first event New Relic keeps of a type.
	First map[string]time.Time
	// Raw answers results without their buckets' times, so that the raw
	// response is asked for.
	Raw bool
	// Refuse429 is how many requests are turned away first, each with
	// RetryAfter.
	Refuse429  int
	RetryAfter string
	// Error, when set, is what GraphQL's errors say of every nrql query.
	Error string
	// TooLarge answers a query of more buckets than this past 16 MiB.
	TooLarge int
	// Redirect sends every request elsewhere.
	Redirect string

	mu sync.Mutex
	// NRQL are the queries asked, and Documents the GraphQL sent.
	NRQL      []string
	Documents []string
}

// NewRelicSignal is one signal: its facet, as NerdGraph answers one (a
// string, or a list of them; nil without FACET), and at a window's start
// its value and how many events it was of, none when 0.
type NewRelicSignal struct {
	Facet any
	At    func(time.Time) (value any, points int)
}

var nrqlClauses = regexp.MustCompile(`SINCE (\d+) UNTIL (\d+) TIMESERIES (\d+) (second|minute)s? LIMIT MAX`)

func (n *NewRelic) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Redirect != "" {
		http.Redirect(w, r, n.Redirect, http.StatusTemporaryRedirect)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/graphql" || r.URL.Query().Get("account") != strconv.Itoa(n.Account) {
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "not found"})
		return
	}
	if r.Header.Get("API-Key") != n.Key {
		// A server may echo what it was sent.
		writeJSON(w, http.StatusUnauthorized, map[string]any{"message": "bad key " + r.Header.Get("API-Key")})
		return
	}
	var in struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	b, _ := io.ReadAll(r.Body)
	if json.Unmarshal(b, &in) != nil || in.Variables["account"] != float64(n.Account) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"message": "bad request"})
		return
	}
	n.Documents = append(n.Documents, in.Query)
	if n.Refuse429 > 0 {
		n.Refuse429--
		if n.RetryAfter != "" {
			w.Header().Set("Retry-After", n.RetryAfter)
		}
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"message": "too many requests"})
		return
	}
	account := func(v map[string]any) {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"actor": map[string]any{"account": v}}})
	}
	if strings.Contains(in.Query, "nrqlConditionsSearch") {
		from, _ := strconv.Atoi(str(in.Variables["cursor"]))
		to, next := len(n.Conditions), any(nil)
		if n.PageSize > 0 && from+n.PageSize < to {
			to = from + n.PageSize
			next = strconv.Itoa(to)
		}
		account(map[string]any{"alerts": map[string]any{"nrqlConditionsSearch": map[string]any{
			"nextCursor": next, "nrqlConditions": slices.Clone(n.Conditions[from:to])}}})
		return
	}
	q := str(in.Variables["nrql"])
	n.NRQL = append(n.NRQL, q)
	if n.Error != "" {
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"actor": map[string]any{"account": map[string]any{"nrql": nil}}},
			"errors": []any{map[string]any{"message": n.Error}}})
		return
	}
	typ := ""
	for _, t := range slices.Sorted(maps.Keys(n.Data)) {
		if strings.Contains(q, "FROM "+t+" ") {
			typ = t
		}
	}
	if strings.HasPrefix(q, "SELECT min(timestamp)") {
		var first any
		if at, ok := n.First[typ]; ok {
			first = at.UnixMilli()
		}
		account(map[string]any{"nrql": map[string]any{"results": []any{map[string]any{"lapilli_first": first}}}})
		return
	}
	m := nrqlClauses.FindStringSubmatch(q)
	if m == nil {
		writeJSON(w, http.StatusOK, map[string]any{"errors": []any{map[string]any{"message": "NRQL Syntax Error"}}})
		return
	}
	since, _ := strconv.ParseInt(m[1], 10, 64)
	until, _ := strconv.ParseInt(m[2], 10, 64)
	size, _ := strconv.ParseInt(m[3], 10, 64)
	if m[4] == "minute" {
		size *= 60
	}
	buckets := (until - since) / 1000 / size
	if buckets > 366 {
		writeJSON(w, http.StatusOK, map[string]any{"errors": []any{map[string]any{"message": "too many buckets"}}})
		return
	}
	if n.TooLarge > 0 && buckets > int64(n.TooLarge) {
		w.Write(make([]byte, 16<<20+2))
		return
	}
	faceted := strings.Contains(q, " FACET ")
	results, facets := []any{}, []any{}
	for _, sig := range n.Data[typ] {
		series := []any{}
		for i := range buckets {
			begin := since/1000 + i*size
			v, points := sig.At(time.Unix(begin, 0).UTC())
			if points == 0 {
				v = nil
			}
			e := map[string]any{"lapilli_value": v, "lapilli_points": points, "beginTimeSeconds": begin, "endTimeSeconds": begin + size}
			if faceted {
				e["facet"] = sig.Facet
			}
			if n.Raw {
				delete(e, "beginTimeSeconds")
				delete(e, "endTimeSeconds")
			}
			results = append(results, e)
			first := map[string]any{"average": v}
			if m, ok := v.(map[string]any); ok && m["score"] != nil {
				first = m // an apdex is its own object in NRDB's shape
			}
			series = append(series, map[string]any{"beginTimeSeconds": begin, "endTimeSeconds": begin + size,
				"results": []any{first, map[string]any{"count": points}}})
		}
		facets = append(facets, map[string]any{"name": sig.Facet, "timeSeries": series})
	}
	out := map[string]any{"results": results}
	if in.Variables["raw"] == true {
		switch {
		case faceted:
			out["rawResponse"] = map[string]any{"facets": facets}
		case len(facets) > 0:
			out["rawResponse"] = map[string]any{"timeSeries": facets[0].(map[string]any)["timeSeries"]}
		}
	}
	account(map[string]any{"nrql": out})
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// Asked are the queries asked, and the documents sent, so far.
func (n *NewRelic) Asked() (nrql, documents []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.NRQL), slices.Clone(n.Documents)
}
