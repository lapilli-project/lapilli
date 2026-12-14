package nrql

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxFacets is how many attributes a condition's query may be faceted by.
const MaxFacets = 5

// Query is a condition's query, taken apart: only what the query of its
// history is written from.
type Query struct {
	value   []token   // the SELECT expression, without an alias of its own
	from    []token   // the types after FROM
	where   [][]token // each WHERE
	facet   []token   // what follows FACET
	extrap  bool
	zone    []token // WITH TIMEZONE's string
	Types   []string
	Facets  []string // the labels the facets give, in order
	metric  bool     // FROM Metric
	samples bool     // FROM an infrastructure sample type
}

// The infrastructure agent's sample types, downsampled by a query's range.
var sampleTypes = []string{"SystemSample", "StorageSample", "NetworkSample", "ProcessSample"}

// Metric reports whether the query reads FROM Metric.
func (q *Query) Metric() bool { return q.metric }

// Samples reports whether the query reads one of the infrastructure agent's
// sample types.
func (q *Query) Samples() bool { return q.samples }

// The names that are timeslice metrics, rollups a condition reads otherwise
// than a chart does.
var timeslicePrefixes = []string{"apm.service.", "apm.browser.", "apm.mobile.", "apm.key.transaction."}

// The clauses a condition's query can't have, as New Relic documents them.
var notInConditions = []string{"since", "until", "timeseries", "compare", "slide", "limit", "predict", "order", "offset"}

// The words that start a clause, at the top of a query.
var clauseWords = append([]string{"select", "from", "where", "facet", "with", "extrapolate", "join", "inner", "left", "show", "raw"}, notInConditions...)

// aggregators are the functions that take an attribute and return one value
// for many events: one inside another is a nested aggregation. filter,
// percentage and rate take one of these as they are meant to.
var aggregators = []string{"count", "sum", "average", "min", "max", "median", "percentile", "uniquecount", "uniques", "latest", "earliest",
	"stddev", "stdvar", "apdex", "histogram", "cardinality", "bytecountestimate", "rate", "percentage", "filter"}

func isAggregator(t token) bool {
	return t.kind == word && slices.Contains(aggregators, strings.ToLower(t.s))
}

// Parse reads a condition's query. A query that New Relic wouldn't take as
// a condition's, or that Lapilli can't ask over the past as the condition
// does, is an error that says why.
func Parse(s string) (*Query, error) {
	ts, err := lex(s)
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		if t.kind == word || t.kind == quoted {
			n := t.name()
			if n == "newrelic.timeslice.value" || n == "metricTimesliceName" || slices.ContainsFunc(timeslicePrefixes, func(p string) bool { return strings.HasPrefix(n, p) }) {
				return nil, fmt.Errorf("it reads a timeslice metric (%.80s), whose values a chart doesn't give as the condition reads them", n)
			}
		}
	}
	// The top of the query: where each clause starts.
	depth := 0
	var starts []int
	for i, t := range ts {
		switch {
		case t.kind == punct && (t.s == "(" || t.s == "["):
			depth++
		case t.kind == punct && (t.s == ")" || t.s == "]"):
			if depth--; depth < 0 {
				return nil, errors.New("its query's parentheses don't match")
			}
		case t.is("select") || t.is("from"):
			// "extract(month from timestamp)" and a subquery alike: inside
			// parentheses, Lapilli reads neither.
			if depth > 0 {
				return nil, errors.New("its query has a subquery, which needs New Relic's two-step evaluation")
			}
			starts = append(starts, i)
		case depth == 0 && t.kind == word && slices.Contains(clauseWords, strings.ToLower(t.s)):
			starts = append(starts, i)
		}
	}
	if depth != 0 {
		return nil, errors.New("its query's parentheses don't match")
	}
	if len(starts) == 0 || starts[0] != 0 || !ts[0].is("select") && !ts[0].is("from") {
		if len(ts) > 0 && ts[0].kind == word && slices.Contains(clauseWords, strings.ToLower(ts[0].s)) {
			return nil, fmt.Errorf("its query starts with a %s clause, not SELECT or FROM", strings.ToUpper(ts[0].s))
		}
		return nil, errors.New("its query doesn't start with SELECT or FROM")
	}
	q := &Query{}
	seen := map[string]bool{}
	for n, at := range starts {
		end := len(ts)
		if n+1 < len(starts) {
			end = starts[n+1]
		}
		kw, body := strings.ToLower(ts[at].s), ts[at+1:end]
		if kw != "where" && seen[kw] {
			return nil, fmt.Errorf("its query has %s twice", strings.ToUpper(kw))
		}
		seen[kw] = true
		switch {
		case slices.Contains(notInConditions, kw):
			return nil, fmt.Errorf("its query has a %s clause, which changes what is asked over time", strings.ToUpper(kw))
		case kw == "join" || kw == "inner" || kw == "left":
			return nil, errors.New("its query joins data, which needs New Relic's two-step evaluation")
		case kw == "extrapolate":
			if len(body) > 0 {
				return nil, errors.New("its query has something after EXTRAPOLATE")
			}
			q.extrap = true
			continue
		case kw == "with":
			switch {
			case len(body) == 2 && body[0].is("timezone") && body[1].kind == text:
				q.zone = body[1:]
			case len(body) > 0 && body[0].is("metric_format"):
				return nil, errors.New("it reads timeslice metrics (WITH METRIC_FORMAT)")
			default:
				return nil, errors.New("its query has a WITH clause other than WITH TIMEZONE")
			}
			continue
		case kw != "select" && kw != "from" && kw != "where" && kw != "facet":
			return nil, fmt.Errorf("its query has a %s clause, which Lapilli doesn't ask over the past", strings.ToUpper(kw))
		}
		if len(body) == 0 {
			return nil, fmt.Errorf("its query has nothing after %s", strings.ToUpper(kw))
		}
		var err error
		switch kw {
		case "select":
			q.value, err = oneValue(body)
		case "from":
			err = q.readTypes(body)
		case "where":
			q.where = append(q.where, body)
		case "facet":
			err = q.readFacets(body)
		}
		if err != nil {
			return nil, err
		}
	}
	switch {
	case q.value == nil:
		return nil, errors.New("its query selects nothing")
	case q.from == nil:
		return nil, errors.New("its query has no FROM")
	}
	if len(q.History(time.UnixMilli(1e13), time.UnixMilli(1e13), 24*time.Hour)) > MaxQuery {
		return nil, fmt.Errorf("the query of its history would be longer than %d bytes", MaxQuery)
	}
	return q, nil
}

// split cuts tokens at the commas at their top.
func split(ts []token) [][]token {
	var out [][]token
	depth, last := 0, 0
	for i, t := range ts {
		if t.kind != punct {
			continue
		}
		switch t.s {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
		case ",":
			if depth == 0 {
				out = append(out, ts[last:i])
				last = i + 1
			}
		}
	}
	return append(out, ts[last:])
}

// alias cuts an AS at the top of an expression off it: the expression and
// the name AS gives it, "" for none.
func alias(ts []token) ([]token, string, error) {
	depth := 0
	for i, t := range ts {
		switch {
		case t.kind == punct && (t.s == "(" || t.s == "["):
			depth++
		case t.kind == punct && (t.s == ")" || t.s == "]"):
			depth--
		case depth == 0 && t.is("as"):
			if i == 0 || i != len(ts)-2 {
				return nil, "", errors.New("its query has an AS that doesn't name the expression before it")
			}
			n := ts[i+1].name()
			if ts[i+1].kind == text {
				n = strings.ReplaceAll(n[1:len(n)-1], `\'`, `'`)
			}
			return ts[:i], n, nil
		}
	}
	return ts, "", nil
}

// oneValue is the one expression a condition selects, without its alias,
// with no aggregation inside another.
func oneValue(ts []token) ([]token, error) {
	items := split(ts)
	if len(items) != 1 {
		return nil, errors.New("its query selects more than one value")
	}
	v, _, err := alias(items[0])
	if err != nil {
		return nil, err
	}
	if len(v) == 0 || len(v) == 1 && v[0].s == "*" {
		return nil, errors.New("its query selects no value to hold to a threshold")
	}
	// The functions open at each parenthesis: an aggregator inside an
	// attribute's aggregator is nested; filter's, percentage's and rate's
	// first argument is one by design.
	var open []string
	for i, t := range v {
		switch {
		case t.kind == punct && t.s == "(":
			name := ""
			if i > 0 && v[i-1].kind == word {
				name = strings.ToLower(v[i-1].s)
			}
			open = append(open, name)
		case t.kind == punct && t.s == ")":
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		case isAggregator(t) && i+1 < len(v) && v[i+1].s == "(":
			for _, f := range open {
				if f != "" && f != "filter" && f != "percentage" && f != "rate" && slices.Contains(aggregators, f) {
					return nil, errors.New("its query has a nested aggregation, which needs New Relic's two-step evaluation")
				}
			}
		}
	}
	return v, nil
}

func (q *Query) readTypes(body []token) error {
	for _, item := range split(body) {
		if len(item) != 1 || item[0].kind != word && item[0].kind != quoted {
			return errors.New("its query's FROM isn't a list of data types")
		}
		n := item[0].name()
		q.Types = append(q.Types, n)
		q.metric = q.metric || n == "Metric"
		q.samples = q.samples || slices.Contains(sampleTypes, n)
	}
	q.from = body
	return nil
}

func (q *Query) readFacets(body []token) error {
	items := split(body)
	if len(items) > MaxFacets {
		return fmt.Errorf("its query is faceted by more than %d attributes", MaxFacets)
	}
	seen := map[string]bool{}
	for n, item := range items {
		expr, name, err := alias(item)
		if err != nil {
			return err
		}
		if len(expr) == 0 {
			return errors.New("its query has an empty facet")
		}
		if name == "" {
			// The name is a label's name in what is reported, which
			// --redact keeps: an attribute's is one, an expression's
			// isn't (it may hold a WHERE's literals).
			name = attribute(expr)
			if name == "" {
				name = fmt.Sprintf("facet_%d", n+1)
			}
		}
		name = cut(name, 128)
		for i := 2; seen[name]; i++ {
			name = fmt.Sprintf("%s_%d", strings.TrimSuffix(name, fmt.Sprintf("_%d", i-1)), i)
		}
		seen[name] = true
		q.Facets = append(q.Facets, name)
	}
	q.facet = body
	return nil
}

// attribute is the name of a facet that is an attribute as written, "host",
// or a tag's key in any quoting (tags.team, tags.`team`, `tags`.`team`); ""
// for anything else, a function or a string.
func attribute(expr []token) string {
	var b strings.Builder
	name := true // whether a name comes next
	for i, t := range expr {
		if i > 0 && t.space {
			return ""
		}
		switch {
		case name && (t.kind == word || t.kind == quoted):
			// The lexer reads the dot with the word before it, so of
			// tags.`team` the key comes straight after "tags.".
			name = t.kind == word && strings.HasSuffix(t.s, ".")
		case !name && t.kind == punct && (t.s == "." || t.s == ":"):
			name = true
		default:
			return ""
		}
		b.WriteString(t.name())
	}
	if name {
		return ""
	}
	return b.String()
}

// History is the query of a condition's history over [since, until), a
// value and the number of events it was of for each window: the SELECT
// expression, FROM, WHERE and FACET of the condition's query, written from
// its tokens, then only clauses of numbers Lapilli worked out. An
// expression and clauses were read whole, so every string is closed, and no
// comment is left to swallow what follows.
func (q *Query) History(since, until time.Time, window time.Duration) string {
	var b strings.Builder
	b.WriteString("SELECT ")
	b.WriteString(join(q.value))
	b.WriteString(" AS 'lapilli_value', count(*) AS 'lapilli_points' FROM ")
	b.WriteString(join(q.from))
	for i, w := range q.where {
		switch {
		case len(q.where) == 1:
			fmt.Fprintf(&b, " WHERE %s", join(w))
		case i == 0:
			fmt.Fprintf(&b, " WHERE (%s)", join(w))
		default:
			fmt.Fprintf(&b, " AND (%s)", join(w))
		}
	}
	if q.facet != nil {
		fmt.Fprintf(&b, " FACET %s", join(q.facet))
	}
	every := fmt.Sprintf("%d seconds", window/time.Second)
	if window == time.Minute {
		every = "1 minute"
	} else if window%time.Minute == 0 {
		every = fmt.Sprintf("%d minutes", window/time.Minute)
	}
	fmt.Fprintf(&b, " SINCE %d UNTIL %d TIMESERIES %s LIMIT MAX", since.UnixMilli(), until.UnixMilli(), every)
	if q.extrap {
		b.WriteString(" EXTRAPOLATE")
	}
	if q.zone != nil {
		fmt.Fprintf(&b, " WITH TIMEZONE %s", join(q.zone))
	}
	if q.metric {
		// A condition evaluates the raw points of a metric, not the rollup
		// a query of this range would otherwise read.
		b.WriteString(" RAW")
	}
	return b.String()
}

// Kept is the query of the first data kept of a type the condition reads,
// within [since, until).
func (q *Query) Kept(i int, since, until time.Time) string {
	t := split(q.from)[i]
	return fmt.Sprintf("SELECT min(timestamp) AS 'lapilli_first' FROM %s SINCE %d UNTIL %d", join(t), since.UnixMilli(), until.UnixMilli())
}

// cut keeps the first n bytes of a string, as valid UTF-8.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
