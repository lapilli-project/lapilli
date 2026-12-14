package rules

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/sse"
)

// A rule that counts events compares how many times something happened over
// a range with a number one event alone passes: increase(restarts[30m]) >
// 0.5, rate(restarts[10m]) * 60 * 5 > 0. After one event its condition holds
// for that range at most, so a "for" as long as the range, or longer, can
// never be waited out by one event: the rule fires only when events keep
// coming for the whole of its "for", which is another rule than the one
// written.

// eventFuncs are the functions of a range of a counter that count what
// happened in it. delta is a gauge's, which no event makes go up; idelta
// and irate hold for about a scrape after an event, not for the range.
var eventFuncs = map[string]bool{"increase": true, "changes": true, "resets": true, "rate": true}

// eventAggs are the aggregations that keep one event's count: the sum of
// the alerts it is over, and the most of them.
var eventAggs = map[string]bool{"sum": true, "max": true}

// logEventFuncs are LogQL's functions of a range of log lines that count
// what happened in it (docs/design/loki.md): each line is one event, and
// holds what it counts for that range at most, whatever the line. Of each,
// whether one line comes to one over the range's seconds: count_over_time
// counts lines, rate is them a second; bytes_over_time counts a line's
// bytes, one at least of a line that says anything, and bytes_rate is them
// a second.
var logEventFuncs = map[string]bool{"count_over_time": false, "rate": true, "bytes_over_time": false, "bytes_rate": true}

// continuous are the ends of the names of counters of an amount, not of
// events: an increase of them is time spent or bytes sent, not something
// that happened.
var continuous = []string{"_seconds_total", "_bytes_total", "_sum"}

// How much of an expression is read for whether it counts events: an alert
// rule that does is short, so a long or deep one isn't read, and costs the
// checks no more than this.
const (
	eventMaxExpr  = 4 << 10
	eventMaxDepth = 8
)

// A Hold is how long one event, or one line, can hold a rule's condition at
// most: Longest. Counted is the range it is counted over, which is Longest
// but for a Grafana rule reading it through a range query, of Queried, whose
// points one event holds for as long again (and a step, as Grafana starts
// its range on one).
type Hold struct {
	Longest, Counted, Queried time.Duration
}

// EventWindow is, for a rule whose condition counts events, the longest one
// event holds it: of a Prometheus rule, the range it counts them over: its
// value is increase, changes, resets or rate of a counter's range, or of a
// subquery of one, summed or maxed by some labels or not, times or over
// numbers or not, compared with a number that no event doesn't pass and one
// event does: increase(x[30m]) > 0.5, rate(x[10m]) * 300 > 0. A counter of
// seconds or bytes, or a histogram's sum, is no count of events. Of a
// condition of comparisons joined by and, each that counts events, the
// longest range. Of a Grafana rule, as Graph.eventHold reads it. ok is false
// for any other rule, and when what its condition is can't be told: nothing
// is said then. Every firing of such a rule is an event it counted.
//
// Of a Loki ruler's rule, written in LogQL, the same of count_over_time,
// rate, bytes_over_time or bytes_rate of a stream's lines over a range
// (logEventValue), its pipeline counting lines, not a label's values
// (unwrap): count_over_time({app="shop"} |= "error" [5m]) > 0.
func (r Rule) EventWindow() (time.Duration, bool) {
	h, ok := r.holding(false)
	return h.Longest, ok
}

// OneEventHolds is EventWindow, and of a rule in LogQL whose value adds up a
// label's values over a range (rate or sum_over_time of a pipeline with
// unwrap, amountValue) and is compared above a number that no line doesn't
// pass, that range: one line holds it no longer, whatever its value is. Its
// firings aren't events counted.
func (r Rule) OneEventHolds() (Hold, bool) { return r.holding(true) }

func (r Rule) holding(amounts bool) (Hold, bool) {
	if r.Unsupported != "" {
		return Hold{}, false
	}
	if r.Graph != nil {
		return r.Graph.eventHold(amounts)
	}
	if len(r.Expr) > eventMaxExpr || r.Logs != "" && !plainLogQL(r.Expr) {
		return Hold{}, false
	}
	parts, ok := andParts(r.Expr, 0)
	if !ok {
		return Hold{}, false
	}
	var out Hold
	for _, p := range parts {
		c, ok := compared(unwrap(p))
		if !ok {
			continue
		}
		if w, ok := counts(c.value, c.op, c.n, r.Logs != "", amounts); ok && w > out.Longest {
			out = Hold{Longest: w, Counted: w}
		}
	}
	return out, out.Longest > 0
}

// counts is, of a value compared with n by op, in PromQL or LogQL (logs),
// the range one event holds the comparison for at most: ok is false when the
// value doesn't count events, or, with amounts, add up a label's values, or
// no event passes the comparison, or none needs to.
func counts(value, op string, n float64, logs, amounts bool) (time.Duration, bool) {
	of := eventValue
	if logs {
		of = logEventValue
	}
	if w, one, ok := of(value, 0); ok {
		return w, !passes(op, 0, n) && passes(op, one, n)
	}
	if !logs || !amounts || (op != ">" && op != ">=") || passes(op, 0, n) {
		return 0, false
	}
	return amountValue(value, 0)
}

// eventHold is holding of a Grafana rule: its condition a threshold of one
// number (gt or gte), a math expression that is one comparison of a ref with
// a number, or classic conditions joined by and, of the value of its one
// data query, PromQL or LogQL, as it is or through reduces that keep what
// one event does (keeps). Of an instant query, the query's value as a
// Prometheus or Loki rule's; of a range query, reduced by last, max, min,
// mean, sum or median, whose points hold an event for as long again as the
// range queried. ok is false for any other: a classic reducer that counts
// points or takes a difference, any other math, a reduce that puts a number
// in place of NaN, two data queries; and for a rule that fires on no data
// (noDataState Alerting, or KeepLast), whose firings needn't be events.
func (g *Graph) eventHold(amounts bool) (Hold, bool) {
	if len(g.Data) != 1 || len(g.Other) != 0 || g.NoData == StateAlerting || g.NoData == StateKeepLast {
		return Hold{}, false
	}
	var in, op string
	var n float64
	switch st := g.Steps[g.Cond]; {
	case st.Threshold != nil:
		if st.Threshold.Unload != nil {
			return Hold{}, false // a firing it holds past its number isn't one event
		}
		in, op, n = st.Threshold.Input, graphOps[st.Threshold.Type], st.Threshold.A
	case st.Math != nil:
		value, o, x, ok := sse.Compared(st.Math)
		ref, isRef := sse.Ref(value)
		if !ok || !isRef {
			return Hold{}, false
		}
		in, op, n = ref, o, x
	case st.Classic != nil:
		return g.classicHold(st.Classic, amounts)
	}
	q, ok := g.eventQuery(in, 0)
	if !ok || op == "" {
		return Hold{}, false
	}
	return g.queryHold(q, op, n, amounts)
}

// queryHold is how long one event holds a comparison with n of a data query
// read as q says.
func (g *Graph) queryHold(q read, op string, n float64, amounts bool) (Hold, bool) {
	expr := g.Queries[q.query]
	logs := g.LokiOf(q.query)
	if len(expr) > eventMaxExpr || logs && !plainLogQL(expr) {
		return Hold{}, false
	}
	w, ok := counts(expr, op, n, logs, amounts)
	if !ok {
		return Hold{}, false
	}
	h := Hold{Longest: w, Counted: w}
	if q.window > 0 {
		h.Longest, h.Queried = w+q.window+q.res, q.window
	}
	return h, true
}

// classicHold is eventHold of classic conditions, joined by and: of those
// that count events, the longest. A condition's reducer is passed over for
// an instant query; over a range query's points it keeps what one event does
// (keeps) for avg, min, max, sum, median and last. Nothing is taken from a
// condition whose reducer counts points or takes a difference, or whose
// query is instant and range at once, as what it reads then isn't known.
func (g *Graph) classicHold(c *Classic, amounts bool) (Hold, bool) {
	var out Hold
	for i, cd := range c.Conds {
		if i > 0 && cd.Op != "and" {
			return Hold{}, false
		}
		if len(cd.Params) == 0 {
			continue
		}
		rd, ok := g.reads[cd.Query]
		if !ok || rd.query != cd.Query {
			return Hold{}, false
		}
		fn := classicReduces[cd.Reducer]
		if rd.both || fn == "" || rd.window > 0 && !keeps(fn, rd.window) {
			continue
		}
		if h, ok := g.queryHold(rd, graphOps[cd.Type], cd.Params[0], amounts); ok && h.Longest > out.Longest {
			out = h
		}
	}
	return out, out.Longest > 0
}

// classicReduces names a classic condition's reducer as a reduce
// expression's is; "" for one that counts points or takes a difference.
var classicReduces = map[string]string{"avg": "mean", "min": "min", "max": "max", "sum": "sum", "median": "median", "last": "last"}

// graphOps are the thresholds of one number above which events are.
var graphOps = map[string]string{"gt": ">", "gte": ">="}

// eventQuery is the data query a ref of a Grafana rule reads, as it is or
// through reduces that keep what one event does (keeps). ok is false for any
// other ref.
func (g *Graph) eventQuery(ref string, depth int) (read, bool) {
	if depth > eventMaxDepth {
		return read{}, false
	}
	rd, isRead := g.reads[ref]
	if st, isStep := g.Steps[ref]; isStep && !(isRead && rd.window > 0) {
		if r := st.Reduce; r == nil || r.Mode == "replaceNN" || !keeps(r.Fn, r.Window) {
			return read{}, false
		}
		return g.eventQuery(st.Reduce.Input, depth+1)
	}
	if _, isData := g.Data[rd.query]; !isRead || !isData || !keeps(rd.fn, rd.window) {
		return read{}, false
	}
	if data, ok := g.reads[rd.query]; ok {
		rd.res = data.res
	}
	return rd, true
}

// keeps reports whether a reduce keeps what one event does in the value it
// reduces: of an instant query's one value, last, max, min, mean or median,
// or the value as it is (fn ""); of a range query's points, those and sum,
// each of which passes a comparison only when a point shows an event.
func keeps(fn string, window time.Duration) bool {
	switch fn {
	case "last", "max", "min", "mean", "median":
		return true
	case "sum":
		return window > 0
	}
	return fn == "" && window == 0
}

// passes reports whether v meets a comparison with n.
func passes(op string, v, n float64) bool {
	switch op {
	case ">":
		return v > n
	case ">=":
		return v >= n
	}
	return false
}

// ForOutlasts is, for a rule one event alone holds no longer than a while
// (OneEventHolds), that while, when its "for" is as long or longer: one event
// alone can never fire it. ok is false otherwise.
func (r Rule) ForOutlasts() (Hold, bool) {
	h, ok := r.OneEventHolds()
	return h, ok && r.For >= h.Longest
}

// andParts are the parts of a condition each of which must hold for it to:
// the whole, or, of operands joined by and alone, each. ok is false for
// one with or or unless, which hold apart from a part.
func andParts(expr string, depth int) ([]string, bool) {
	expr = unwrap(expr)
	if depth > eventMaxDepth {
		return nil, false
	}
	ops, ok := setOps(expr)
	if !ok {
		return nil, false
	}
	if len(ops) == 0 {
		return []string{expr}, true
	}
	var out []string
	start := 0
	for _, o := range ops {
		if o.word != "and" {
			return nil, false
		}
		out = append(out, expr[start:o.at])
		start = o.end
	}
	return append(out, expr[start:]), true
}

// unwrap is an expression without comments and spaces around it, and
// without brackets around the whole of it.
func unwrap(expr string) string {
	for range eventMaxDepth {
		lo, hi, ok := trimmed(expr)
		if !ok || lo >= hi {
			return ""
		}
		expr = expr[lo:hi]
		if expr[0] != '(' || closing(expr, 0) != len(expr)-1 {
			return expr
		}
		expr = expr[1 : len(expr)-1]
	}
	return ""
}

// eventValue is, of the value a condition compares, the range it counts
// events over, and what one event in it comes to: increase(x[30m]) one,
// rate(x[10m]) * 600 one, sum by (ns) (changes(x[1h:1m])) one.
func eventValue(value string, depth int) (w time.Duration, one float64, ok bool) {
	value = unwrap(value)
	if depth > eventMaxDepth || value == "" {
		return 0, 0, false
	}
	term, k, ok := scaled(value)
	if !ok {
		return 0, 0, false
	}
	if term != value {
		w, one, ok = eventValue(term, depth+1)
		return w, k * one, ok
	}
	name, rest := leadingWord(value)
	switch {
	case eventAggs[strings.ToLower(name)]:
		// sum by (ns) (x), sum (x) by (ns), sum without (pod) (x)
		rest = skipGrouping(rest)
		inner, after, ok := call(rest)
		if !ok || !blank(skipGrouping(after)) {
			return 0, 0, false
		}
		return eventValue(inner, depth+1)
	case eventFuncs[name]:
		arg, after, ok := call(rest)
		if !ok || !blank(after) {
			return 0, 0, false
		}
		w, ok := rangeOf(arg)
		if !ok {
			return 0, 0, false
		}
		if name == "rate" {
			return w, 1 / w.Seconds(), true
		}
		return w, 1, true
	}
	return 0, 0, false
}

// logEventValue is eventValue of LogQL: of the value a condition compares,
// the range it counts a stream's lines over, and what one line comes to:
// count_over_time({app="shop"} |= "error" [5m]) one, rate({app="shop"}
// [5m]) one over 300, bytes_over_time(...) one byte at least, sum by (app)
// (count_over_time(...)) one; times or over numbers, as eventValue reads
// them.
func logEventValue(value string, depth int) (w time.Duration, one float64, ok bool) {
	value = unwrap(value)
	if depth > eventMaxDepth || value == "" {
		return 0, 0, false
	}
	term, k, ok := scaled(value)
	if !ok {
		return 0, 0, false
	}
	if term != value {
		w, one, ok = logEventValue(term, depth+1)
		return w, k * one, ok
	}
	name, rest := leadingWord(value)
	perSecond, counts := logEventFuncs[name]
	switch {
	case eventAggs[strings.ToLower(name)]:
		rest = skipGrouping(rest)
		inner, after, ok := call(rest)
		if !ok || !blank(skipGrouping(after)) {
			return 0, 0, false
		}
		return logEventValue(inner, depth+1)
	case counts:
		arg, after, ok := call(rest)
		if !ok || !blank(after) {
			return 0, 0, false
		}
		w, ok := logRangeOf(arg)
		if !ok {
			return 0, 0, false
		}
		if perSecond {
			return w, 1 / w.Seconds(), true
		}
		return w, 1, true
	}
	return 0, 0, false
}

// amountValue is, of a LogQL value that adds up a label's values over a
// range, that range: rate or sum_over_time of a pipeline with unwrap, summed
// or maxed or not, times or over numbers or not. One line adds to it for
// that range at most. Every other function of unwrapped values (avg, min,
// max, quantile, first, last) reads a level, as PromQL's max_over_time of a
// gauge does, which isn't said either.
func amountValue(value string, depth int) (time.Duration, bool) {
	value = unwrap(value)
	if depth > eventMaxDepth || value == "" {
		return 0, false
	}
	term, _, ok := scaled(value)
	if !ok {
		return 0, false
	}
	if term != value {
		return amountValue(term, depth+1)
	}
	name, rest := leadingWord(value)
	switch {
	case eventAggs[strings.ToLower(name)]:
		inner, after, ok := call(skipGrouping(rest))
		if !ok || !blank(skipGrouping(after)) {
			return 0, false
		}
		return amountValue(inner, depth+1)
	case name == "rate" || name == "sum_over_time":
		arg, after, ok := call(rest)
		if !ok || !blank(after) {
			return 0, false
		}
		return logRange(arg, true)
	}
	return 0, false
}

// logRangeOf is the range a LogQL range function counts lines over: a
// stream selector, its pipeline or none, then the range, with an offset
// after it or not: {app="shop"} |= "error" | json [5m], {app="shop"} !=
// "debug" [5m]. ok is false for
// any other: a range before the pipeline, a pipeline that unwraps a label,
// whose values, not lines, are then taken, or no stream selector.
func logRangeOf(arg string) (time.Duration, bool) { return logRange(arg, false) }

// logRange is logRangeOf, or, with unwrapped, the range of a pipeline that
// unwraps a label.
func logRange(arg string, unwrapped bool) (time.Duration, bool) {
	open, shut := -1, -1
	ok := walk(arg, func(i, depth int) {
		if depth != 0 {
			return
		}
		switch arg[i] {
		case '[':
			open, shut = i, -1
		case ']':
			if open >= 0 && shut < 0 {
				shut = i
			}
		}
	})
	if !ok || open <= 0 || shut < 0 || !modifiers(arg[shut+1:]) {
		return 0, false
	}
	lo, hi, ok := trimmed(arg[:open])
	if !ok || lo >= hi || arg[lo] != '{' {
		return 0, false
	}
	stream := arg[lo:hi]
	end := closing(stream, 0)
	if end < 0 {
		return 0, false
	}
	pipe := stream[end+1:]
	if !blank(pipe) && !pipeStart(pipe[skipSpace(pipe, 0):]) || hasLogWord(pipe, "unwrap") != unwrapped {
		return 0, false
	}
	d, ok := readRange(strings.Join(strings.Fields(arg[open+1:shut]), ""))
	return d, ok && d > 0
}

// pipeStart reports whether a LogQL pipeline starts as one does: a stage
// (|), or a line filter that keeps the lines without what it names (!=,
// !~, !>).
func pipeStart(pipe string) bool {
	return strings.HasPrefix(pipe, "|") || strings.HasPrefix(pipe, "!=") || strings.HasPrefix(pipe, "!~") || strings.HasPrefix(pipe, "!>")
}

// hasLogWord reports whether a LogQL pipeline has word outside its strings
// and comments: a stage's keyword, such as unwrap.
func hasLogWord(expr, word string) bool {
	found := false
	walk(expr, func(i, _ int) {
		if found || !isWordByte(expr[i]) || i > 0 && isWordByte(expr[i-1]) {
			return
		}
		j := i
		for j < len(expr) && isWordByte(expr[j]) {
			j++
		}
		found = strings.EqualFold(expr[i:j], word)
	})
	return found
}

// plainLogQL reports whether a LogQL expression has no comment of the kinds
// Loki reads beside PromQL's (// and /* */) outside its strings: what the
// rest of this file reads it by, # and strings, says all there is.
func plainLogQL(expr string) bool {
	plain := true
	walk(expr, func(i, _ int) {
		if expr[i] == '/' && i+1 < len(expr) && (expr[i+1] == '/' || expr[i+1] == '*') {
			plain = false
		}
	})
	return plain
}

// scaled is a value as a term times or over numbers, and what they come to:
// rate(x[10m]) * 60 * 5 is rate(x[10m]) and 300; a value with no number
// beside it is itself, and 1. ok is false for any other arithmetic, a
// number not over nothing, or a term divided by.
func scaled(value string) (term string, k float64, ok bool) {
	var cuts []int
	if !walk(value, func(i, depth int) {
		if depth == 0 && (value[i] == '*' || value[i] == '/') {
			cuts = append(cuts, i)
		}
	}) {
		return "", 0, false
	}
	if len(cuts) == 0 {
		return value, 1, true
	}
	k, start := 1.0, 0
	for i := 0; i <= len(cuts); i++ {
		end := len(value)
		if i < len(cuts) {
			end = cuts[i]
		}
		part := value[start:end]
		div := i > 0 && value[cuts[i-1]] == '/'
		if n, isNum := number(part); isNum {
			switch {
			case n <= 0 || math.IsInf(n, 0):
				return "", 0, false
			case div:
				k /= n
			default:
				k *= n
			}
		} else if term != "" || div {
			return "", 0, false
		} else {
			term = part
		}
		start = end + 1
	}
	if term == "" || k <= 0 || math.IsInf(k, 0) {
		return "", 0, false
	}
	return unwrap(term), k, true
}

// leadingWord is the word an expression starts with, and what follows it.
func leadingWord(expr string) (string, string) {
	j := 0
	for j < len(expr) && isWordByte(expr[j]) {
		j++
	}
	return expr[:j], expr[j:]
}

// skipGrouping is what follows by (...) or without (...) at the start of
// expr; expr itself when it starts with neither.
func skipGrouping(expr string) string {
	at := skipSpace(expr, 0)
	w, rest := leadingWord(expr[at:])
	if w := strings.ToLower(w); w != "by" && w != "without" {
		return expr
	}
	at = skipSpace(rest, 0)
	if at >= len(rest) || rest[at] != '(' {
		return expr
	}
	end := closing(rest[at:], 0)
	if end < 0 {
		return expr
	}
	return rest[at+end+1:]
}

// call is, of an expression that starts with brackets, comments and spaces
// aside, what is in them and what follows them.
func call(expr string) (inner, after string, ok bool) {
	at := skipSpace(expr, 0)
	if at >= len(expr) || expr[at] != '(' {
		return "", "", false
	}
	end := closing(expr[at:], 0)
	if end < 0 {
		return "", "", false
	}
	return expr[at+1 : at+end], expr[at+end+1:], true
}

// blank reports whether expr holds nothing but comments and spaces.
func blank(expr string) bool {
	_, hi, ok := trimmed(expr)
	return ok && hi == 0
}

// rangeOf is the range a function's argument is taken over: a selector's
// range, x[30m], or a subquery's, (x)[30m:1m], with an offset or an @
// after it or not.
func rangeOf(arg string) (time.Duration, bool) {
	open, shut := -1, -1
	ok := walk(arg, func(i, depth int) {
		if depth != 0 {
			return
		}
		switch arg[i] {
		case '[':
			open, shut = i, -1
		case ']':
			if open >= 0 && shut < 0 {
				shut = i
			}
		}
	})
	if !ok || open <= 0 || shut < 0 || !modifiers(arg[shut+1:]) {
		return 0, false
	}
	// Of a counter's selector, or a subquery of one, whose name isn't an
	// amount's.
	name, ok := selectorName(unwrap(arg[:open]))
	if !ok || slices.ContainsFunc(continuous, func(end string) bool { return strings.HasSuffix(name, end) }) {
		return 0, false
	}
	text := strings.Join(strings.Fields(arg[open+1:shut]), "")
	text, _, _ = strings.Cut(text, ":")
	d, ok := readRange(text)
	return d, ok && d > 0
}

// selectorName is the metric name of a selector, x or x{a="b"}, "" for
// {a="b"} alone; ok is false for anything else.
func selectorName(expr string) (string, bool) {
	name, rest := leadingWord(expr)
	if name != "" && (name[0] >= '0' && name[0] <= '9') {
		return "", false
	}
	if blank(rest) {
		return name, name != ""
	}
	at := skipSpace(rest, 0)
	if rest[at] != '{' {
		return "", false
	}
	end := closing(rest[at:], 0)
	if end < 0 || !blank(rest[at+end+1:]) {
		return "", false
	}
	return name, true
}

// modifiers reports whether what follows a range is nothing but an offset
// and an @, as PromQL writes them after a selector or a subquery.
func modifiers(after string) bool {
	fs := strings.Fields(stripComments(after))
	for i := 0; i < len(fs); i++ {
		switch f := strings.ToLower(fs[i]); {
		case f == "offset" && i+1 < len(fs):
			d := fs[i+1]
			if d == "-" || d == "+" { // offset - 5m is offset -5m
				if i+2 >= len(fs) {
					return false
				}
				d = fs[i+2]
				i++
			}
			if _, ok := readRange(strings.TrimLeft(d, "+-")); !ok {
				return false
			}
			i++
		case f == "@" && i+1 < len(fs):
			i++
		case strings.HasPrefix(f, "@") && len(f) > 1:
		default:
			return false
		}
	}
	return true
}

// stripComments is expr without its comments.
func stripComments(expr string) string {
	var b strings.Builder
	for _, line := range strings.Split(expr, "\n") {
		c, _, _ := strings.Cut(line, "#")
		b.WriteString(c + "\n")
	}
	return b.String()
}

var rangeUnits = regexp.MustCompile(`^(?:(\d+)y)?(?:(\d+)w)?(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?(?:(\d+)ms)?$`)

// readRange reads a duration as PromQL writes a range: 30m, 1h30m, 2d.
func readRange(s string) (time.Duration, bool) {
	m := rangeUnits.FindStringSubmatch(s)
	if s == "" || m == nil {
		return 0, false
	}
	units := []time.Duration{365 * 24 * time.Hour, 7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second, time.Millisecond}
	const most = 200 * 365 * 24 * time.Hour
	var d time.Duration
	for i, u := range units {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.ParseInt(m[i+1], 10, 64)
		if err != nil || n > int64(most/u) {
			return 0, false
		}
		if add := time.Duration(n) * u; add > most-d {
			return 0, false // past two hundred years, all told: no range
		}
		d += time.Duration(n) * u
	}
	return d, true
}
