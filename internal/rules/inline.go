package rules

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// RecordingRead is an alert rule that reads a recording rule that differs
// between two sets of rules.
type RecordingRead struct {
	Rule    string   // the alert rule's Name
	Records []string // the record names that differ it reads, directly or through other recording rules (either side), sorted, each once; rules that read the same name share it, not to be changed
	// ByPattern says it reads recording rules by a pattern of their names
	// (or by none, a selector with no name), which may be any that differ:
	// Records holds only the names it reads outright.
	ByPattern bool
	Alike     bool   // it was in same (alike in both sets) and is now in before and after, written on each side
	Why       string // "" when written on both sides it is on; else why not: the rule is left exactly where and as it was
}

// Why an alert rule that reads a recording rule that differs is left as it
// was (RecordingRead.Why).
const (
	// maxChain is how many recording rules deep a read is written through:
	// each reads the one below it.
	maxChain = 32

	// maxWork is how many times a pattern of names is tried against a name,
	// and names walked, in all, to find which recording rules read one that
	// differs. A repository of hundreds of recording rules comes to a few
	// thousand; past it the rest isn't worked out, and every alert rule
	// that reads a recording rule is left as it was, with whyTooMany.
	maxWork = 2_000_000

	whyGrafanaRule   = "a Grafana rule"
	whyNamePattern   = "reads recording rules by a pattern of their names"
	whyNotPromQL     = "it reads a recording rule written in LogQL or kept in Grafana"
	whyReadsItself   = "a recording rule that reads itself"
	whyReadsNothing  = "a recording rule that reads no series"
	whyTooLong       = "it would come to more than 16 KiB"
	whyTooDeep       = "a chain of recording rules more than 32 deep"
	whyUnreadable    = "a recording rule or a read of one that doesn't read as PromQL here"
	whyClusterScope  = "a recording rule a cloud scopes by its cluster"
	whyScalar        = "a recording rule whose query may come to a scalar"
	whyLimit         = "a recording rule whose group has a limit"
	whyTooMany       = "too many recording rules read by a pattern to work out what they read"
	emptyVectorQuery = "(vector(1) unless vector(1))"
)

// Inlining says how recording rules are written into the alerts that read
// them.
type Inlining struct {
	Every  time.Duration     // the interval of a recording rule's group that gives none (Recording.Interval 0)
	Except map[string]string // alert rules by Name not to write, with why: listed with that Why, left untouched
}

// Recorded writes the recording rules that differ between was (in place) and is
// (proposed) into the alert rules that read them: before's with was's, after's with
// is's; a rule of same that reads one is moved into both before and after, written
// with each side's. reads lists every alert rule that reads one, written or not,
// sorted by Rule.
//
// A recording rule is written as what it records: its query with its name
// and labels set by label_replace, several of one name joined with or, the
// selector's other matchers kept by marking the series that match; a range
// as a subquery over it, an offset or an @ as last_over_time of one. A name
// no recording rule records on a side is left as it was written on the
// before side, and is the empty vector on the after side. Neither slice
// nor rule given is changed: a rule written is a copy with another Expr.
// A rule that can't be written on every side it is on is written on none.
func (in Inlining) Recorded(same, before, after []Rule, was, is []Recording) (s, b, a []Rule, reads []RecordingRead) {
	d := in.differing(was, is)
	if len(d.differ) == 0 {
		return same, before, after, nil
	}
	type occurrence struct {
		kind int // 0 same, 1 before, 2 after
		idx  int
		out  [2]string // what it is written as, before's and after's
		do   [2]bool
	}
	var occs []*occurrence
	for i := range same {
		occs = append(occs, &occurrence{kind: 0, idx: i})
	}
	for i := range before {
		occs = append(occs, &occurrence{kind: 1, idx: i})
	}
	for i := range after {
		occs = append(occs, &occurrence{kind: 2, idx: i})
	}
	type state struct {
		seeds   map[string]bool // the names it reads directly
		why     string
		alike   bool
		pattern bool
	}
	states := map[string]*state{}
	var order []string
	for _, o := range occs {
		var r Rule
		switch o.kind {
		case 0:
			r = same[o.idx]
		case 1:
			r = before[o.idx]
		default:
			r = after[o.idx]
		}
		names, why, pattern, listed := d.read(r)
		if !listed {
			continue
		}
		st := states[r.Name]
		if st == nil {
			st = &state{seeds: map[string]bool{}}
			states[r.Name] = st
			order = append(order, r.Name)
		}
		for _, n := range names {
			st.seeds[n] = true
		}
		if o.kind == 0 {
			st.alike = true
		}
		st.pattern = st.pattern || pattern
		if why2, ok := in.Except[r.Name]; ok {
			why = why2
		}
		if why != "" {
			if st.why == "" {
				st.why = why
			}
			continue
		}
		for side := 0; side < 2; side++ {
			if o.kind != 0 && o.kind != side+1 {
				continue
			}
			out, _, why := d.sides[side].rewrite(r.Expr, 0)
			if why == "" && len(out) > maxExpr {
				why = whyTooLong
			}
			if why != "" {
				if st.why == "" {
					st.why = why
				}
				continue
			}
			o.out[side], o.do[side] = out, true
		}
	}
	written := func(r Rule) bool { st := states[r.Name]; return st != nil && st.why == "" }
	with := func(r Rule, expr string) Rule { r.Expr = expr; return r }
	var movedB, movedA []Rule
	for _, o := range occs {
		switch o.kind {
		case 0:
			r := same[o.idx]
			if written(r) && (o.do[0] || o.do[1]) {
				movedB = append(movedB, with(r, chooseOut(o.do[0], o.out[0], r.Expr)))
				movedA = append(movedA, with(r, chooseOut(o.do[1], o.out[1], r.Expr)))
			} else {
				s = append(s, r)
			}
		case 1:
			r := before[o.idx]
			if written(r) && o.do[0] {
				r = with(r, o.out[0])
			}
			b = append(b, r)
		default:
			r := after[o.idx]
			if written(r) && o.do[1] {
				r = with(r, o.out[1])
			}
			a = append(a, r)
		}
	}
	b, a = append(b, movedB...), append(a, movedA...)
	for _, name := range order {
		st := states[name]
		rd := RecordingRead{Rule: name, Records: d.reach(slices.Sorted(keysOf(st.seeds))), Why: st.why, ByPattern: st.pattern}
		rd.Alike = st.alike && st.why == ""
		reads = append(reads, rd)
	}
	sort.SliceStable(reads, func(i, j int) bool { return reads[i].Rule < reads[j].Rule })
	return s, b, a, reads
}

func chooseOut(ok bool, a, b string) string {
	if ok {
		return a
	}
	return b
}

func keysOf(m map[string]bool) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// differing is the recording rules of two sets of rules, and which names
// of them differ.
type differing struct {
	in     Inlining
	differ map[string]bool
	sides  [2]*writer
	all    [2]map[string][]Recording // by name, those on, sorted by Key, each side
	// deps is what each name's recording rules read, on either side.
	deps map[string]*depends
	// reached is reach's answer for a name, shared by whoever asks it.
	reached map[string][]string
	// scans and visits count the work: the recording rules whose reads were
	// found, and the names reach walked through.
	scans, visits int
	// work counts every try of a pattern against a name and every visit,
	// against maxWork; over is set once it is spent.
	work     int
	over     bool
	universe map[string]bool // every name recorded, either side
}

// spend counts n more tries or visits, and says whether the budget holds.
func (d *differing) spend(n int) bool {
	if d.over {
		return false
	}
	if d.work += n; d.work > maxWork {
		d.over = true
	}
	return !d.over
}

// depends is the names a name's recording rules read: by name, and by a
// pattern that may match a name.
type depends struct {
	names []string
	could []func(string) bool
}

// differing finds the names whose recording rules differ between was and
// is, and the names whose recording rules read one of those, in one pass
// over what each reads.
func (in Inlining) differing(was, is []Recording) *differing {
	d := &differing{in: in, differ: map[string]bool{}, deps: map[string]*depends{}, reached: map[string][]string{}}
	for side, rs := range [2][]Recording{was, is} {
		m := map[string][]Recording{}
		for _, r := range rs {
			if !r.Off {
				m[r.Record] = append(m[r.Record], r)
			}
		}
		for _, l := range m {
			sort.SliceStable(l, func(i, j int) bool { return l[i].Exactly() < l[j].Exactly() })
		}
		d.all[side] = m
	}
	keys := func(rs []Recording) []string {
		var k []string
		for _, r := range rs {
			k = append(k, r.Exactly())
		}
		return k
	}
	var queue []string
	for _, m := range d.all {
		for name := range m {
			if !d.differ[name] && !slices.Equal(keys(d.all[0][name]), keys(d.all[1][name])) {
				d.differ[name] = true
				queue = append(queue, name)
			}
		}
	}
	if len(queue) > 0 {
		d.spread(queue)
	}
	for side := range d.sides {
		d.sides[side] = &writer{d: d, side: side, memo: map[string]*inlined{}, busy: map[string]bool{}}
	}
	return d
}

// spread makes differ of every name that reads one, through others, from
// the names in queue, which already differ. Each recording rule's reads are
// found once, and each name is looked at once.
func (d *differing) spread(queue []string) {
	universe := map[string]bool{}
	for _, m := range d.all {
		for name := range m {
			universe[name] = true
		}
	}
	d.universe = universe
	readers := map[string][]string{} // by a name read, the names that read it
	type pattern struct {
		who   string
		could func(string) bool
	}
	var patterns []pattern
	for name := range universe {
		dep := &depends{}
		d.deps[name] = dep
		for _, m := range d.all {
			for _, r := range m[name] {
				if r.From != RecordedPromQL {
					continue
				}
				d.scans++
				_, reads, err := readsOf(r.Expr, universe, d)
				if err != nil {
					continue
				}
				for _, x := range reads {
					switch {
					case x.name != "":
						dep.names = append(dep.names, x.name)
						readers[x.name] = append(readers[x.name], name)
					case x.pattern:
						dep.could = append(dep.could, x.could)
						patterns = append(patterns, pattern{name, x.could})
					}
				}
			}
		}
	}
	for len(queue) > 0 {
		n := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, who := range readers[n] {
			if !d.differ[who] {
				d.differ[who] = true
				queue = append(queue, who)
			}
		}
		for _, p := range patterns {
			if d.differ[p.who] {
				continue
			}
			if !d.spend(1) {
				return
			}
			if p.could(n) {
				d.differ[p.who] = true
				queue = append(queue, p.who)
			}
		}
	}
}

// reach is names and the names that differ they read through recording
// rules, on either side, sorted, each once. What it answers for one name is
// shared, not copied: it is not to be changed.
func (d *differing) reach(names []string) []string {
	if len(names) == 1 {
		return d.reachOne(names[0])
	}
	seen := map[string]bool{}
	for _, n := range names {
		for _, m := range d.reachOne(n) {
			seen[m] = true
		}
	}
	return slices.Sorted(keysOf(seen))
}

// reachOne is reach of one name, worked out once, without recursion: a
// chain of recording rules is as long as it is.
func (d *differing) reachOne(name string) []string {
	if got, ok := d.reached[name]; ok {
		return got
	}
	seen := map[string]bool{name: true}
	stack := []string{name}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		d.visits++
		if !d.spend(1) {
			break
		}
		dep := d.deps[n]
		if dep == nil {
			continue
		}
		for _, m := range dep.names {
			if d.differ[m] && !seen[m] {
				seen[m] = true
				stack = append(stack, m)
			}
		}
		if len(dep.could) > 0 {
			if !d.spend(len(d.differ)) {
				break
			}
			for m := range d.differ {
				if seen[m] {
					continue
				}
				for _, could := range dep.could {
					if !d.spend(1) {
						break
					}
					if could(m) {
						seen[m] = true
						stack = append(stack, m)
						break
					}
				}
			}
		}
	}
	out := slices.Sorted(keysOf(seen))
	d.reached[name] = out
	return out
}

// read says what of the differing recording rules an alert rule reads: the
// names it reads, why it can't be written already (a Grafana rule, a read
// by a pattern), and whether it reads any. A LogQL rule, and one that
// doesn't read as PromQL, read none.
func (d *differing) read(r Rule) (names []string, why string, byPattern, listed bool) {
	if r.Logs != "" {
		return nil, "", false, false
	}
	seen := map[string]bool{}
	pattern, unreadable := false, false
	// Spent, what differs isn't known in full: a rule that reads any name
	// recorded is taken to read one that does.
	universe := d.differ
	if d.over {
		universe = d.universe
	}
	scan := func(expr string) bool {
		_, reads, err := readsOf(expr, universe, d)
		if err != nil {
			// What can't be read is not what reads nothing: where it names
			// a recording rule that differs, it may read one, so it is
			// listed, as unreadable.
			if namesOneOf(expr, universe) {
				unreadable = true
				return true
			}
			return false
		}
		for _, x := range reads {
			if x.name != "" && !seen[x.name] {
				seen[x.name] = true
				names = append(names, x.name)
			}
			// A read by a pattern is any name that differs it may match,
			// not listed: the rule isn't replayed (whyNamePattern), and
			// listing them would cost as many as there are.
			pattern = pattern || x.pattern
			unreadable = unreadable || x.unreadable
		}
		return len(reads) > 0
	}
	if r.Graph != nil {
		any := false
		for _, ref := range slices.Sorted(keysOfQueries(r.Graph.Queries)) {
			if scan(r.Graph.Queries[ref]) {
				any = true
			}
		}
		if !any {
			return nil, "", false, false
		}
		slices.Sort(names)
		return names, whyGrafanaRule, pattern, true
	}
	if r.Expr == "" || !scan(r.Expr) {
		return nil, "", false, false
	}
	slices.Sort(names)
	switch {
	case d.over:
		return names, whyTooMany, pattern, true
	case pattern:
		return names, whyNamePattern, true, true
	case unreadable:
		return names, whyUnreadable, pattern, true
	}
	return names, "", false, true
}

// namesOneOf says a word of expr, as a name is written (letters of any
// script, digits, _, : and .), is one of names.
func namesOneOf(expr string, names map[string]bool) bool {
	words := strings.FieldsFunc(expr, func(r rune) bool {
		return !(r == '_' || r == ':' || r == '.' || unicode.IsLetter(r) || r >= '0' && r <= '9')
	})
	return slices.ContainsFunc(words, func(w string) bool { return names[w] })
}

func keysOfQueries(m map[string]string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// writer writes the reads of recording rules on one side.
type writer struct {
	d    *differing
	side int // 0 the rules in place, 1 the rules proposed
	memo map[string]*inlined
	busy map[string]bool // the names being written
}

// inlined is a name's recording rules as one query, on a side.
type inlined struct {
	expr     string
	height   int // how many recording rules deep it reads, itself counted
	interval time.Duration
	leave    bool   // a read of it is left as it was written
	why      string // it can't be
}

// x is name written as one query, on a side, read at depth recording rules
// from the rule that reads it (1 for a read in an alert rule). A chain
// deeper than maxChain is refused before it is followed, so that how deep
// it goes is bounded, not what recursion it costs; what is refused for its
// depth is not remembered, as it depends on where it is read from.
func (w *writer) x(name string, depth int) *inlined {
	if depth > maxChain {
		return &inlined{why: whyTooDeep}
	}
	if m := w.memo[name]; m != nil {
		if m.why == "" && depth+m.height-1 > maxChain {
			return &inlined{why: whyTooDeep}
		}
		return m
	}
	if w.busy[name] {
		return &inlined{why: whyReadsItself}
	}
	w.busy[name] = true
	defer delete(w.busy, name)
	res := w.build(name, depth)
	if res.why != whyTooDeep {
		w.memo[name] = res
	}
	return res
}

func (w *writer) build(name string, depth int) *inlined {
	recs := w.d.all[w.side][name]
	every := w.d.in.Every
	if every <= 0 {
		every = time.Minute
	}
	if len(recs) == 0 {
		if w.side == 1 && len(w.d.all[0][name]) > 0 {
			return &inlined{expr: emptyVectorQuery, interval: every, height: 1}
		}
		return &inlined{leave: true, height: 1}
	}
	var parts []string
	var interval time.Duration
	deep := 0 // the deepest of what they read
	for _, r := range recs {
		if r.From != RecordedPromQL {
			return &inlined{why: whyNotPromQL}
		}
		if r.Unwritable != "" {
			return &inlined{why: r.Unwritable}
		}
		if r.Limit > 0 {
			return &inlined{why: whyLimit}
		}
		e := strings.TrimSpace(blankComments(r.Expr))
		var x scanned
		if _, err := scopeScan(e, "", nil, &x); err != nil {
			return &inlined{why: whyUnreadable}
		}
		if len(x.sels) == 0 {
			return &inlined{why: whyReadsNothing}
		}
		if !wholeCall(e, "scalar") && callsFunc(e, "scalar") {
			return &inlined{why: whyScalar}
		}
		inner, height, why := w.rewrite(e, depth)
		if why != "" {
			return &inlined{why: why}
		}
		deep = max(deep, height)
		p := "(" + inner + ")"
		if wholeCall(e, "scalar") {
			p = "vector(" + inner + ")"
		}
		p = `label_replace(` + p + `, "__name__", ` + replacement(name) + `, "", "")`
		for _, k := range slices.Sorted(keysOfLabels(r.Labels)) {
			p = `label_replace(` + p + `, ` + strconv.Quote(k) + `, ` + replacement(r.Labels[k]) + `, "", "")`
			if len(p) > maxExpr {
				return &inlined{why: whyTooLong}
			}
		}
		parts = append(parts, p)
		iv := r.Interval
		if iv <= 0 {
			iv = every
		}
		if interval == 0 || iv < interval {
			interval = iv
		}
	}
	expr := parts[0]
	if len(parts) > 1 {
		expr = "(" + strings.Join(parts, ") or (") + ")"
	}
	if len(expr) > maxExpr {
		return &inlined{why: whyTooLong}
	}
	return &inlined{expr: expr, interval: interval, height: 1 + deep}
}

// replacement is v as label_replace's replacement, quoted: its $ is $$, as
// the replacement is expanded (a label "$USD" is not the group USD).
func replacement(v string) string {
	return strconv.Quote(strings.ReplaceAll(v, "$", "$$"))
}

// callsFunc reports whether e calls the function fn anywhere outside a
// quoted string.
func callsFunc(e, fn string) bool {
	var quote byte
	for i := 0; i < len(e); i++ {
		c := e[i]
		switch {
		case quote != 0 && c == '\\' && quote != '`':
			i++
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case strings.HasPrefix(e[i:], fn) && (i == 0 || !isWordByte(e[i-1]) && e[i-1] != ':' && e[i-1] != '.'):
			j := i + len(fn)
			for j < len(e) && (e[j] == ' ' || e[j] == '\t' || e[j] == '\n' || e[j] == '\r') {
				j++
			}
			if j < len(e) && e[j] == '(' {
				return true
			}
		}
	}
	return false
}

func keysOfLabels(m map[string]string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// rewrite is expr with each read of a recording rule that differs written,
// "" why when it could be, in the rule at depth, and how deep it reads.
func (w *writer) rewrite(expr string, depth int) (string, int, string) {
	text, reads, err := readsOf(expr, w.d.differ, w.d)
	if err != nil {
		return "", 0, whyUnreadable
	}
	for _, r := range reads {
		if r.pattern {
			return "", 0, whyNamePattern
		}
	}
	for _, r := range reads {
		if r.unreadable {
			return "", 0, whyUnreadable
		}
	}
	out := expr
	height := 0
	for i := len(reads) - 1; i >= 0; i-- {
		r := reads[i]
		x := w.x(r.name, depth+1)
		switch {
		case x.why != "":
			return "", 0, x.why
		case x.leave:
			continue
		}
		height = max(height, x.height)
		f, ok := wrapMatchers(x.expr, r.matchers)
		if !ok {
			return "", 0, whyTooLong
		}
		form := r.form(f, x.interval)
		if afterGroup(text, r.start) {
			// Not a parenthesis: group_left (...) is its list of labels.
			form = `label_replace(` + form + `, ` + strconv.Quote(markLabel) + `, "", "", "")`
		}
		from, to := r.start, r.end
		if from2, closeAt, ok := absentArg(text, r); ok {
			// absent labels its result by the selector's matchers: so a
			// read that isn't one any more is given them.
			set, valid := absentLabels(r.matchers)
			if !valid {
				return "", 0, whyUnreadable
			}
			if len(set) > 0 {
				form = expr[from2:r.start] + form + expr[r.end:closeAt+1]
				for _, k := range slices.Sorted(keysOfLabels(set)) {
					form = `label_replace(` + form + `, ` + strconv.Quote(k) + `, ` + replacement(set[k]) + `, "", "")`
				}
				from, to = from2, closeAt+1
			}
		}
		out = out[:from] + form + out[to:]
		if len(out) > maxExpr {
			return "", 0, whyTooLong
		}
	}
	return out, height, ""
}

// afterGroup reports whether the read that starts at i in text comes right
// after group_left or group_right with no list of labels.
func afterGroup(text string, i int) bool {
	word := wordBefore(text, i)
	return strings.EqualFold(word, "group_left") || strings.EqualFold(word, "group_right")
}

// wordBefore is the word that ends just before i in text, past spaces; ""
// when something else does.
func wordBefore(text string, i int) string {
	for i > 0 && strings.IndexByte(" \t\n\r", text[i-1]) >= 0 {
		i--
	}
	j := i
	for j > 0 && isWordByte(text[j-1]) {
		j--
	}
	return text[j:i]
}

// absentArg reports whether the read r in text is the whole argument of
// absent( or absent_over_time(, as Prometheus 3.5.0 takes it, in
// parentheses or not: where that call starts, and where its closing
// parenthesis is.
func absentArg(text string, r recRead) (from, closeAt int, ok bool) {
	skipBack := func(i int) int {
		for i > 0 && strings.IndexByte(" \t\n\r", text[i-1]) >= 0 {
			i--
		}
		return i
	}
	i, depth := skipBack(r.start), 0
	for {
		if i == 0 || text[i-1] != '(' {
			return 0, 0, false
		}
		i--
		depth++
		word := wordBefore(text, i)
		if word == "absent" || word == "absent_over_time" {
			from = skipBack(i) - len(word)
			break
		}
		if word != "" {
			return 0, 0, false
		}
		i = skipBack(i)
	}
	k := r.end
	for ; depth > 0; depth-- {
		for k < len(text) && strings.IndexByte(" \t\n\r", text[k]) >= 0 {
			k++
		}
		if k >= len(text) || text[k] != ')' {
			return 0, 0, false
		}
		k++
	}
	return from, k - 1, true
}

// absentLabels are the labels Prometheus 3.5.0 gives the result of absent
// of a selector with matchers ms: a label named by one matcher alone, an =
// one, and not by two or more of any kind; false when one of them can't be
// set by label_replace. A label whose value is empty is none.
func absentLabels(ms []nameMatcher) (map[string]string, bool) {
	count := map[string]int{}
	for _, m := range ms {
		count[m.label]++
	}
	set := map[string]string{}
	for _, m := range ms {
		if m.op == "=" && count[m.label] == 1 && m.value != "" {
			if !legacyLabel.MatchString(m.label) {
				return nil, false
			}
			set[m.label] = m.value
		}
	}
	return set, true
}

var legacyLabel = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// markLabel is the label of Lapilli's own that marks the series a matcher
// matches while it is written. Written in two parts so that it isn't taken
// for a metric's name.
const markLabel = "lapilli" + "_match"

// wrapMatchers keeps the series of p that match each of matchers, in order,
// by marking the series that match with a label of Lapilli's own, keeping
// those that have it (= and =~) or dropping them (!= and !~), and taking
// the mark off; false when it would come to more than maxExpr.
func wrapMatchers(p string, ms []nameMatcher) (string, bool) {
	for _, m := range ms {
		re := m.value
		if m.op == "=" || m.op == "!=" {
			re = regexp.QuoteMeta(m.value)
		}
		join := "and"
		if m.op[0] == '!' {
			join = "unless"
		}
		mark := strconv.Quote(markLabel)
		p = `label_replace(label_replace(` + p + `, ` + mark + `, "1", ` + strconv.Quote(m.label) + `, ` + strconv.Quote(re) + `) ` + join +
			` on(` + markLabel + `) label_replace(vector(1), ` + mark + `, "1", "", ""), ` + mark + `, "", "", "")`
		if len(p) > maxExpr {
			return "", false
		}
	}
	return p, true
}

// lookback is how far back Prometheus reads a series for an instant read.
const lookback = 5 * time.Minute

// form is the read, f what it reads, written as one: a range as a subquery
// of step i, an offset or an @ as last_over_time of one, an instant read as
// f in parentheses. A recording rule whose interval i is over the lookback
// leaves gaps, as Prometheus reads back no further than that: an instant
// read, and an offset or an @, then look back only that far.
func (r recRead) form(f string, i time.Duration) string {
	step := stepOf(i)
	window := step
	if i > lookback {
		window = "5m"
	}
	switch {
	case r.hasRange:
		out := "(" + f + ")[" + r.rng + ":" + step + "]"
		if r.mods != "" {
			out += " " + r.mods
		}
		return out
	case r.mods != "":
		return "last_over_time((" + f + ")[" + window + ":" + step + "] " + r.mods + ")"
	case i > lookback:
		return "last_over_time((" + f + ")[" + window + ":" + step + "])"
	}
	return "(" + f + ")"
}

// stepOf is d as PromQL reads it: whole seconds, else milliseconds.
func stepOf(d time.Duration) string {
	if d%time.Second == 0 {
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
}

// nameMatcher is a matcher of a selector other than on its metric's name,
// its label and value as they are, unquoted.
type nameMatcher struct{ label, op, value string }

// recRead is a read of a name that differs, or of names by a pattern, in an
// expression: where its selector starts, and where the read ends, past its
// range, its offset and its @.
type recRead struct {
	start, end int
	name       string                 // the metric it names; "" for a pattern
	pattern    bool                   // it reads names by a pattern that may match one that differs
	could      func(name string) bool // for a pattern: whether it may match name
	unreadable bool                   // it names one, but isn't read with certainty
	matchers   []nameMatcher
	rng        string // the range, as written
	hasRange   bool
	mods       string // the offset and @, as written, "offset 10m @ 100"
}

// readsOf are the reads in expr of the names in differ, and of names by a
// pattern that may match one, in the order they come; an expression that
// doesn't read is an error.
func readsOf(expr string, differ map[string]bool, d *differing) (string, []recRead, error) {
	var x scanned
	if _, err := scopeScan(expr, "", nil, &x); err != nil {
		return "", nil, err
	}
	if len(differ) == 0 {
		return x.text, nil, nil
	}
	var out []recRead
	for i, sel := range x.sels {
		r, ok := readOf(sel, differ, d)
		if !ok {
			continue
		}
		r.start, r.end = x.starts[i], x.ends[i]
		if r.name != "" && !r.pattern && !r.unreadable {
			end, ok := readEnd(x.text, x.ends[i], &r)
			if !ok {
				r.unreadable = true
			} else {
				r.end = end
			}
		}
		out = append(out, r)
	}
	return x.text, out, nil
}

// readOf reads a selector, as scopeScan found it, for a read of a name in
// differ; false for one that reads none.
func readOf(sel string, differ map[string]bool, d *differing) (recRead, bool) {
	var r recRead
	name, inner, braces := sel, "", false
	if i := strings.IndexByte(sel, '{'); i >= 0 {
		name, inner, braces = strings.TrimSpace(sel[:i]), sel[i+1:len(sel)-1], true
	}
	if name != "" && !differ[name] {
		return r, false
	}
	var names []nameMatcher // on __name__
	if braces {
		for _, m := range splitMatchers(inner) {
			norm, ok := matcher(m)
			if !ok {
				r.unreadable = true
				continue
			}
			if norm == "" {
				continue
			}
			label, op, value, ok := splitMatcher(norm)
			if !ok {
				r.unreadable = true
				continue
			}
			l, bad := unquoteLabel(label)
			v, vok := unquote(value)
			if bad || !vok {
				r.unreadable = true
				continue
			}
			if l == "__name__" {
				names = append(names, nameMatcher{l, op, v})
				continue
			}
			r.matchers = append(r.matchers, nameMatcher{l, op, v})
		}
	}
	switch {
	case name != "":
		r.name = name
		r.unreadable = r.unreadable || len(names) > 0
		return r, true
	case len(names) == 1 && names[0].op == "=":
		r.name = names[0].value
		if !differ[r.name] {
			return r, false
		}
		return r, true
	}
	// No name, or one by a pattern: it reads a name that differs when one
	// matches, any when it can't be told.
	undecided := len(names) == 0 || r.unreadable
	res := make([]*regexp.Regexp, len(names))
	for i, n := range names {
		switch n.op {
		case "=":
		case "=~":
			re, err := regexp.Compile("^(?:" + n.value + ")$")
			if err != nil {
				undecided = true
			}
			res[i] = re
		default:
			undecided = true
		}
	}
	if undecided {
		r.pattern, r.could = true, func(string) bool { return true }
		return r, true
	}
	r.could = func(d string) bool {
		for i, n := range names {
			if n.op == "=" && n.value == d || n.op == "=~" && res[i].MatchString(d) {
				return true
			}
		}
		return false
	}
	for name := range differ {
		if d != nil && !d.spend(1) {
			// Out of budget: it is taken to read one.
			r.pattern, r.could = true, func(string) bool { return true }
			return r, true
		}
		if r.could(name) {
			r.pattern = true
			return r, true
		}
	}
	return r, false
}

// readEnd is where the read of a selector that ends at i in text ends, past
// its range and its modifiers, setting r's range and modifiers; false for a
// read it can't tell the end of. A subquery's bracket right after is not
// part of the read, nor an offset past it.
func readEnd(text string, i int, r *recRead) (int, bool) {
	skip := func(j int) int {
		for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\n' || text[j] == '\r') {
			j++
		}
		return j
	}
	// mods reads the offsets and @s from j: where they end, as written.
	mods := func(j int) (int, string, bool) {
		first, last := -1, j
		for {
			k := skip(last)
			switch {
			case len(text)-k >= 6 && strings.EqualFold(text[k:k+6], "offset") && (len(text) == k+6 || !isWordByte(text[k+6])):
				if first < 0 {
					first = k
				}
				k = skip(k + 6)
				if k < len(text) && (text[k] == '-' || text[k] == '+') {
					k = skip(k + 1) // offset - 5m is offset -5m
				}
				t := k
				for k < len(text) && isDurationByte(text[k]) {
					k++
				}
				if k == t {
					return 0, "", false
				}
				last = k
			case k < len(text) && text[k] == '@':
				if first < 0 {
					first = k
				}
				k = skip(k + 1)
				if k < len(text) && (text[k] == '-' || text[k] == '+') {
					k = skip(k + 1) // @ - 5 is @ -5
				}
				t := k
				// A number: a sign comes first (above), or right after an
				// exponent's e, and nowhere else (r @ 1800-up is a
				// subtraction).
				for k < len(text) && (isDurationByte(text[k]) || (text[k] == '-' || text[k] == '+') && k > t && (text[k-1] == 'e' || text[k-1] == 'E')) {
					k++
				}
				if k == t {
					return 0, "", false
				}
				if w := text[t:k]; (w == "start" || w == "end") && k < len(text) && text[k] == '(' {
					k = skip(k + 1)
					if k >= len(text) || text[k] != ')' {
						return 0, "", false
					}
					k++
				}
				last = k
			default:
				if first < 0 {
					return last, "", true
				}
				return last, strings.Join(strings.Fields(text[first:last]), " "), true
			}
		}
	}
	j := skip(i)
	if j < len(text) && text[j] == '[' {
		k := strings.IndexByte(text[j:], ']')
		if k < 0 {
			return 0, false
		}
		inner := text[j+1 : j+k]
		if strings.Contains(inner, ":") {
			return i, true // a subquery over the read
		}
		rng := strings.TrimSpace(inner)
		if rng == "" || strings.IndexFunc(rng, func(c rune) bool { return c > 127 || !isDurationByte(byte(c)) }) >= 0 {
			return 0, false
		}
		end, m, ok := mods(j + k + 1)
		if !ok {
			return 0, false
		}
		r.rng, r.hasRange, r.mods = rng, true, m
		return end, true
	}
	end, m, ok := mods(i)
	if !ok {
		return 0, false
	}
	if m == "" {
		return i, true
	}
	r.mods = m
	return end, true
}

func isDurationByte(c byte) bool {
	return c == '.' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// wholeCall reports whether e, in parentheses or not, is one call of the
// function fn and nothing else.
func wholeCall(e, fn string) bool {
	for {
		e = strings.TrimSpace(e)
		if strings.HasPrefix(e, "(") && matchParen(e, 0) == len(e)-1 {
			e = e[1 : len(e)-1]
			continue
		}
		break
	}
	rest, ok := strings.CutPrefix(e, fn)
	if !ok {
		return false
	}
	rest = strings.TrimLeft(rest, " \t\n\r")
	return strings.HasPrefix(rest, "(") && matchParen(rest, 0) == len(rest)-1
}

// matchParen is where the parenthesis that opens at i closes, outside
// quoted strings; -1 for nowhere.
func matchParen(s string, i int) int {
	depth := 0
	var quote byte
	for j := i; j < len(s); j++ {
		c := s[j]
		switch {
		case quote != 0 && c == '\\' && quote != '`':
			j++
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}
