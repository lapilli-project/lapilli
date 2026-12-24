package replay

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

// Grafana's rules on Elasticsearch and OpenSearch are replayed by asking
// Grafana's query API each evaluation's own window, and reducing what it
// answers here (docs/design/grafanadatasources.md).

// A SearchWindow is the time range of one evaluation's search: both ends are
// in.
type SearchWindow struct{ From, To time.Time }

// A SearchSeries is one series of a search's answer: its points' values
// (sse.None for a null) over the evaluation's window, or, of a numeric table,
// one number that Grafana passes through a reduce.
type SearchSeries struct {
	Labels map[string]string
	Values []float64
	Number bool
}

// A SearchAnswer is what one search returned: no series is Grafana's NoData,
// and Documents says a document was behind a value.
type SearchAnswer struct {
	Series    []SearchSeries
	Documents bool
}

// A Searcher asks Grafana's query API a rule's search at each window, calling
// got with each window's answer, by its index, in any order and one at a
// time. An error of the
// search, of an answer past a bound, or one got returns, ends it.
type Searcher interface {
	Search(ctx context.Context, q rules.Search, windows []SearchWindow, got func(i int, a SearchAnswer) error) error
}

// Searches is a run's way to search: the caps (--grafana-searches, in
// evaluations in all, and --grafana-searches-per-rule), and the reduced
// numbers of what was asked, kept for the run, so that a copy of a rule with
// another number or "for" reads them back.
type Searches struct {
	s Searcher
	// run and perRule are the caps; maxKept is how many reduced numbers are
	// kept, --max-samples.
	run, perRule, maxKept int
	mu                    sync.Mutex
	left                  int
	cache                 map[searchKey]searchKept
	held                  int
	// prepaid are the evaluations admit has taken from the cap and none has
	// asked yet, and flights those being asked, each closed when its search
	// is done. Both by windowKey of what the answers are reduced by
	// (reducedBy).
	prepaid map[searchKey]bool
	flights map[searchKey]chan struct{}
}

// NewSearches is s under a run's caps: run evaluations in all, perRule for
// one rule, and maxKept reduced numbers kept.
func NewSearches(s Searcher, run, perRule, maxKept int) *Searches {
	if maxKept <= 0 {
		maxKept = prom.DefaultMaxSamples
	}
	return &Searches{s: s, run: run, perRule: perRule, maxKept: maxKept, left: run, cache: map[searchKey]searchKept{},
		prepaid: map[searchKey]bool{}, flights: map[searchKey]chan struct{}{}}
}

type searchesKey struct{}

// WithSearches is ctx with s, which replays asked through it search with: a
// rule searched without one is left out.
func WithSearches(ctx context.Context, s *Searches) context.Context {
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, searchesKey{}, s)
}

func searchesOf(ctx context.Context) *Searches {
	s, _ := ctx.Value(searchesKey{}).(*Searches)
	return s
}

// A searchKey is one evaluation's search and, but for spec "" (what it
// returned at all), one reducer of its answer.
type searchKey struct {
	query    [sha256.Size]byte
	from, to int64
	spec     string
}

type searchKept struct {
	set sse.Set
	// series and documents are, of spec "", whether the search returned
	// anything, and a document.
	series, documents bool
}

// queryHash tells one search's body, but for its refId and window, from
// another.
func queryHash(q rules.Search) [sha256.Size]byte {
	model := maps.Clone(q.Model)
	delete(model, "refId")
	b, err := json.Marshal([]any{q.UID, q.Type, q.QueryType, model})
	if err != nil { // a model is what JSON was read into
		b = []byte(fmt.Sprint(q.UID, q.Type, q.QueryType, model))
	}
	return sha256.Sum256(b)
}

func askSpec(a rules.Ask) string {
	return strings.Join([]string{strconv.FormatBool(a.Classic), a.Fn, a.Mode, strconv.FormatFloat(a.Replace, 'g', -1, 64)}, "\x00")
}

func windowKey(h [sha256.Size]byte, w SearchWindow, spec string) searchKey {
	return searchKey{h, w.From.UnixMilli(), w.To.UnixMilli(), spec}
}

// reducedBy is specs as one text, however they are ordered or repeated:
// what tells apart two askings of one window.
func reducedBy(specs []string) string {
	sorted := slices.Sorted(slices.Values(specs))
	return strings.Join(slices.Compact(sorted), "\x01")
}

// has reports whether every one of the specs is kept for the window. s.mu is
// held.
func (s *Searches) has(h [sha256.Size]byte, w SearchWindow, specs []string) bool {
	for _, spec := range append([]string{""}, specs...) {
		if _, ok := s.cache[windowKey(h, w, spec)]; !ok {
			return false
		}
	}
	return true
}

// A searchRule is the numbers one run of a rule has had reduced, and what
// is left of its own cap.
type searchRule struct {
	kept int
	// spare is what --grafana-searches-per-rule leaves the rule beyond its
	// evaluations, for asking whether a query returned anything the day
	// before.
	spare int
}

type searchRuleKey struct{}

// searchLeft is why a searched rule is left out: rules.SearchLeftOut with it.
type searchLeft struct{ why string }

func (e *searchLeft) Error() string { return e.why }

// charge takes from the run's cap those of the evaluations keys that admit
// didn't take from it already; false when there aren't that many left.
func (s *Searches) charge(keys []searchKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, k := range keys {
		if !s.prepaid[k] {
			n++
		}
	}
	if n > s.left {
		return false
	}
	s.left -= n
	for _, k := range keys {
		delete(s.prepaid, k)
	}
	return true
}

// ChargeAgain takes n more evaluations from the run's cap, beyond those of
// the rules' own: what a Searcher asks to check a batch, or asks again after
// one failed. False when there aren't that many left. A ctx of no Searches
// has no cap.
func ChargeAgain(ctx context.Context, n int) bool {
	s := searchesOf(ctx)
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if n > s.left {
		return false
	}
	s.left -= n
	return true
}

// A searched is what one evaluation's search came to for each of the asks
// that read it.
type searched struct {
	series, documents bool
	sets              []sse.Set
}

// fetch is, at each window, what q's answer comes to under each of asks,
// asking the searches not kept from before. A window another is asking the
// same of right now is waited for and read from what it kept, so that rules
// asking one query at once search it once; what that one didn't keep, its
// search having failed, is asked here, within the cap. Nothing is waited for
// while windows of this call's own are being asked.
func (s *Searches) fetch(ctx context.Context, q rules.Search, asks []rules.Ask, windows []SearchWindow) ([]searched, error) {
	h := queryHash(q)
	specs := make([]string, len(asks))
	for i, a := range asks {
		specs[i] = askSpec(a)
	}
	by := reducedBy(specs)
	out := make([]searched, len(windows))
	todo := make([]int, len(windows))
	for i := range todo {
		todo[i] = i
	}
	for len(todo) > 0 {
		var miss []SearchWindow
		var keys []searchKey
		var again []int
		var others []chan struct{}
		at := map[SearchWindow][]int{}
		mine := make(chan struct{})
		s.mu.Lock()
		for _, i := range todo {
			w := windows[i]
			if at[w] != nil {
				at[w] = append(at[w], i)
				continue
			}
			if s.has(h, w, specs) {
				meta := s.cache[windowKey(h, w, "")]
				out[i] = searched{series: meta.series, documents: meta.documents, sets: make([]sse.Set, len(specs))}
				for n, spec := range specs {
					out[i].sets[n] = s.cache[windowKey(h, w, spec)].set
				}
				continue
			}
			k := windowKey(h, w, by)
			if other := s.flights[k]; other != nil {
				again = append(again, i)
				if !slices.Contains(others, other) {
					others = append(others, other)
				}
				continue
			}
			s.flights[k] = mine
			keys = append(keys, k)
			miss = append(miss, w)
			at[w] = []int{i}
		}
		s.mu.Unlock()
		if len(miss) > 0 {
			err := func() error {
				defer func() {
					s.mu.Lock()
					for _, k := range keys {
						delete(s.flights, k)
					}
					s.mu.Unlock()
					close(mine)
				}()
				if !s.charge(keys) {
					return &searchLeft{fmt.Sprintf("the run's --grafana-searches %s was spent", count(s.run))}
				}
				return s.search(ctx, q, h, asks, specs, miss, at, out)
			}()
			if err != nil {
				return nil, err
			}
		}
		for _, other := range others {
			select {
			case <-other:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		todo = again
	}
	return out, nil
}

// search asks q at each of miss, puts what each of asks reduces the answer
// to in out, at each index at has for the window, and keeps it for the run.
func (s *Searches) search(ctx context.Context, q rules.Search, h [sha256.Size]byte, asks []rules.Ask, specs []string,
	miss []SearchWindow, at map[SearchWindow][]int, out []searched) error {
	rule, _ := ctx.Value(searchRuleKey{}).(*searchRule)
	// The labels of a series are the same map at every evaluation.
	labels := map[string]map[string]string{}
	err := s.s.Search(ctx, q, miss, func(i int, ans SearchAnswer) error {
		if i < 0 || i >= len(miss) {
			return errors.New("an answer for a window that wasn't asked")
		}
		w := miss[i]
		res := searched{series: len(ans.Series) > 0, documents: ans.Documents, sets: make([]sse.Set, len(asks))}
		items := 0
		for n, a := range asks {
			var set sse.Set
			for _, sr := range ans.Series {
				k := key(sr.Labels)
				l, ok := labels[k]
				if !ok {
					l = sr.Labels
					if l == nil {
						l = map[string]string{}
					}
					labels[k] = l
				}
				v, ok := searchReduced(a, sr)
				if !ok {
					continue
				}
				set = append(set, sse.Item{Labels: l, Key: k, V: v})
			}
			res.sets[n] = set
			items += len(set)
		}
		for _, j := range at[w] {
			out[j] = res
		}
		if rule != nil {
			if rule.kept += items; rule.kept > s.maxKept {
				return &searchLeft{fmt.Sprintf("its reduced numbers pass --max-samples %s", count(s.maxKept))}
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.held+items <= s.maxKept {
			s.held += items
			s.cache[windowKey(h, w, "")] = searchKept{series: res.series, documents: res.documents}
			for n, spec := range specs {
				s.cache[windowKey(h, w, spec)] = searchKept{set: res.sets[n]}
			}
		}
		return nil
	})
	var left *searchLeft
	switch {
	case err == nil:
	case ctx.Err() != nil || errors.Is(err, prom.ErrPastDeadline) || errors.As(err, &left):
		return err
	default:
		return &searchLeft{err.Error()}
	}
	for _, w := range miss {
		if out[at[w][0]].sets == nil {
			return &searchLeft{"Grafana answered fewer evaluations than were asked"}
		}
	}
	return nil
}

// searchReduced is a series as an ask reduces it: a number set's number is
// passed through a reduce as Grafana passes it, and a classic condition
// reduces it as a series of one point.
func searchReduced(a rules.Ask, s SearchSeries) (float64, bool) {
	if a.Classic {
		return rules.ClassicReduce(a.Fn, s.Values)
	}
	if s.Number && len(s.Values) == 1 {
		v, ok := passNumber(a.Mode, a.Replace, s.Values[0])
		return v, ok
	}
	return reduced(a.Fn, a.Mode, a.Replace, s.Values), true
}

// searchWindow is the window of q's search at the evaluation at at of a rule
// whose data arrives late.
func searchWindow(q rules.Search, late time.Duration, at time.Time) SearchWindow {
	end := at.Add(-max(q.To, late))
	return SearchWindow{end.Add(-q.Window()), end}
}

// searchAsks are the asks of a searched rule's condition and of what says
// its queries returned something, by the refId of the query each reads.
func searchAsks(g *rules.Graph, values bool) map[string][]string {
	out := map[string][]string{}
	for _, ref := range asked(g, values) {
		if a := g.Asks[ref]; a.Searched {
			out[a.Of] = append(out[a.Of], ref)
		}
	}
	return out
}

// searchTimes are the evaluations of a Grafana rule over [from, to] that
// evaluate works out states for: the windows a searched rule asks.
func searchTimes(r rules.Rule, from, to time.Time, step time.Duration, warm bool) []time.Time {
	return slices.Collect(searchTimesOf(r, from, to, step, warm))
}

// searchTimesOf are searchTimes one by one, so that a count can stop early.
func searchTimesOf(r rules.Rule, from, to time.Time, step time.Duration, warm bool) iter.Seq[time.Time] {
	start := grafanaStart(r, from, step, warm).Add(warmup(r.Graph, step))
	every := Every(r, step)
	phase := from.UnixNano() % int64(step)
	return func(yield func(time.Time) bool) {
		for _, c := range chunks(start.Add(-warmup(r.Graph, step)), to, step) {
			for at := c[0]; !at.After(c[1]); at = at.Add(step) {
				if !at.Before(start) && (at.UnixNano()-phase)%int64(every) == 0 && !yield(at) {
					return
				}
			}
		}
	}
}

// A searchNeed is the evaluations one run of a searched rule asks: in all,
// and, as ask, those of them not kept from before.
type searchNeed struct {
	i, total   int
	ask        []searchKey
	name, kind string
}

// need counts what a run asks, or ok false for a run of no searched rule.
// on, when given, sees each evaluation to be asked with how many the run has
// so far, and false stops the count there.
func (s *Searches) need(run []stint, step time.Duration, on func(total int, k searchKey) bool) (searchNeed, bool) {
	var n searchNeed
	type one struct {
		h [sha256.Size]byte
		w SearchWindow
	}
	seen := map[one]bool{}
	for j, st := range run {
		if st.Unsupported != "" {
			break
		}
		g := st.Graph
		if g == nil || len(g.Searched) == 0 {
			continue
		}
		lo, hi := st.span(step)
		byQuery := searchAsks(g, false)
		for _, ref := range slices.Sorted(maps.Keys(byQuery)) {
			q := g.Searched[ref]
			n.kind = rules.SearchName(q.Type)
			h := queryHash(q)
			var specs []string
			for _, a := range byQuery[ref] {
				specs = append(specs, askSpec(g.Asks[a]))
			}
			spec := reducedBy(specs)
			for at := range searchTimesOf(st.Rule, lo, hi, step, st.warm(j)) {
				k := one{h, searchWindow(q, st.Late, at)}
				if seen[k] {
					continue
				}
				seen[k] = true
				n.total++
				s.mu.Lock()
				kept := len(s.cache) > 0 && s.has(h, k.w, specs)
				s.mu.Unlock()
				if !kept {
					n.ask = append(n.ask, windowKey(h, k.w, spec))
					if on != nil && !on(n.total, n.ask[len(n.ask)-1]) {
						return n, true
					}
				}
			}
		}
	}
	return n, n.total > 0
}

// admit leaves out, before anything is searched, the searched rules that
// would go past a cap, the rest taken in order of fewest evaluations, then
// name; and returns what is kept of each run it takes. An evaluation two
// runs ask alike, as a rule before and after a change of its number or
// "for", is taken from the run's cap once; each counts it toward its own
// --grafana-searches-per-rule.
func admit(ctx context.Context, runs [][]stint, ran []rules.Rule, step time.Duration) map[int]*searchRule {
	s := searchesOf(ctx)
	var needs []searchNeed
	out := map[int]*searchRule{}
	for i, run := range runs {
		if ran[i].Unsupported != "" || len(ran[i].Graph.SearchedRefs()) == 0 && !slices.ContainsFunc(run, func(st stint) bool { return len(st.Graph.SearchedRefs()) > 0 }) {
			continue
		}
		if s == nil {
			leaveOut(run, &ran[i], "there is no Grafana to search")
			continue
		}
		if n, ok := s.need(run, step, nil); ok {
			n.i, n.name = i, ran[i].Name
			needs = append(needs, n)
		}
	}
	slices.SortStableFunc(needs, func(a, b searchNeed) int {
		if a.total != b.total {
			return a.total - b.total
		}
		return strings.Compare(a.name, b.name)
	})
	for _, n := range needs {
		if n.total > s.perRule {
			leaveOut(runs[n.i], &ran[n.i], fmt.Sprintf("would search %s %s times over the period, past --grafana-searches-per-rule %s", n.kind, count(n.total), count(s.perRule)))
			continue
		}
		s.mu.Lock()
		miss := slices.DeleteFunc(n.ask, func(k searchKey) bool { return s.prepaid[k] })
		ok := len(miss) <= s.left
		if ok {
			s.left -= len(miss)
			for _, k := range miss {
				s.prepaid[k] = true
			}
		}
		s.mu.Unlock()
		if !ok {
			leaveOut(runs[n.i], &ran[n.i], fmt.Sprintf("would search %s %s times over the period, and the run's --grafana-searches %s was spent", n.kind, count(len(miss)), count(s.run)))
			continue
		}
		out[n.i] = &searchRule{spare: s.perRule - n.total}
	}
	return out
}

func leaveOut(run []stint, r *rules.Rule, why string) {
	r.Unsupported = rules.SearchLeftOut + why
	for j := range run {
		if run[j].Unsupported == "" {
			run[j].Unsupported = r.Unsupported
		}
	}
}

// count writes a number with its thousands apart: 10,080.
func count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// searchInto asks, of the searched queries of a rule's condition, the
// evaluations of times, and puts what each ask reduces them to in data, at
// its evaluation, and in docs whether each query's answer held a document.
func searchInto(ctx context.Context, r rules.Rule, byQuery map[string][]string, times []time.Time, data map[string]map[int64]sse.Set, docs map[string]map[int64]bool) error {
	s := searchesOf(ctx)
	if s == nil {
		return &searchLeft{"there is no Grafana to search"}
	}
	g := r.Graph
	for _, ref := range slices.Sorted(maps.Keys(byQuery)) {
		q := g.Searched[ref]
		names := byQuery[ref]
		asks := make([]rules.Ask, len(names))
		for i, n := range names {
			asks[i] = g.Asks[n]
		}
		windows := make([]SearchWindow, len(times))
		for i, at := range times {
			windows[i] = searchWindow(q, r.Late, at)
		}
		got, err := s.fetch(ctx, q, asks, windows)
		if err != nil {
			return err
		}
		docs[ref] = map[int64]bool{}
		for i, at := range times {
			docs[ref][at.Unix()] = got[i].documents
			for n, name := range names {
				data[name][at.Unix()] = got[i].sets[n]
			}
		}
	}
	return nil
}

// searchProbe reports whether q's search answered a document in the day
// before at, in windows of its own length, the newest first: as many of them
// as the rule's --grafana-searches-per-rule and the run's cap have left.
// False when they ran out before one did, and the rule is marked as of no
// data or no history.
func (s *Searches) searchProbe(ctx context.Context, q rules.Search, late time.Duration, at time.Time) (bool, error) {
	first := searchWindow(q, late, at)
	w := q.Window()
	if w < time.Second {
		return false, &searchLeft{"its search window is under 1 s"}
	}
	n := int((24*time.Hour + w - 1) / w)
	rule, _ := ctx.Value(searchRuleKey{}).(*searchRule)
	for k := 1; k <= n; {
		s.mu.Lock()
		size := min(60, n-k+1, s.left)
		if rule != nil {
			// What is reserved for the rule's evaluations isn't the
			// probe's to take.
			size = min(size, rule.spare)
			rule.spare -= max(size, 0)
		}
		s.mu.Unlock()
		if size <= 0 {
			return false, nil
		}
		var windows []SearchWindow
		for j := k; j < k+size; j++ {
			by := time.Duration(j) * w
			windows = append(windows, SearchWindow{first.From.Add(-by), first.To.Add(-by)})
		}
		k += size
		// With no rule in ctx, what it charges is the run's, not what is
		// reserved for the rule's evaluations.
		got, err := s.fetch(context.WithValue(ctx, searchRuleKey{}, (*searchRule)(nil)), q, nil, windows)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(got, func(x searched) bool { return x.documents }) {
			return true, nil
		}
	}
	return false, nil
}

// A SearchPlan is what a run would ask of one rule replayed by searching:
// its evaluations, and why the caps leave it out, "" when they don't.
type SearchPlan struct {
	Rule        rules.Rule
	Evaluations int
	LeftOut     string
}

// SearchPlans counts, asking nothing, the evaluations each rule of rs that
// searches asks over [from, to] at step, taken against run and perRule as a
// replay takes them: by fewest evaluations, then name.
func SearchPlans(rs []rules.Rule, from, to time.Time, step time.Duration, run, perRule int) []SearchPlan {
	s := NewSearches(nil, run, perRule, 0)
	var runs [][]stint
	var ran []rules.Rule
	sets := [][]Version{{{Rules: rs}}}
	for _, r := range lineUp(sets[0], onePlace(sets), from, to, step) {
		if last := r[len(r)-1].Rule; last.Unsupported == "" && len(last.Graph.SearchedRefs()) > 0 {
			runs, ran = append(runs, r), append(ran, last)
		}
	}
	totals := make([]int, len(runs))
	for i := range runs {
		if n, ok := s.need(runs[i], step, nil); ok {
			totals[i] = n.total
		}
	}
	admit(WithSearches(context.Background(), s), runs, ran, step)
	out := make([]SearchPlan, len(ran))
	for i, r := range ran {
		out[i] = SearchPlan{Rule: r, Evaluations: totals[i], LeftOut: strings.TrimPrefix(r.Unsupported, rules.SearchLeftOut)}
	}
	slices.SortStableFunc(out, func(a, b SearchPlan) int {
		if a.Evaluations != b.Evaluations {
			return a.Evaluations - b.Evaluations
		}
		return strings.Compare(a.Rule.Name, b.Rule.Name)
	})
	return out
}

// SearchWindowAt is the window a rule whose data arrives late has q searched
// over at the evaluation at at: what lapilli preflight asks once, ending now.
func SearchWindowAt(q rules.Search, late time.Duration, at time.Time) SearchWindow {
	return searchWindow(q, late, at)
}

// SearchesOf is the Searches ctx asks through (WithSearches), nil for none:
// for what is replayed later under another context to read what was kept.
func SearchesOf(ctx context.Context) *Searches {
	return searchesOf(ctx)
}
