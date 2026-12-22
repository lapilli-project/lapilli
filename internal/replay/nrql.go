package replay

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/nrql"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// New Relic's conditions (rules.Rule.NRQL) aren't asked as PromQL: they are
// replayed here, from the windows New Relic answers for each
// (docs/design/newrelic.md).

// NewRelic is the history New Relic's conditions are replayed against.
type NewRelic interface {
	// Windows gives each the windows of c's query, of c.Window, that held
	// data, from since (or the multiple of the window before it) up to
	// until, by signal, a stretch of the period at a time, in time order:
	// a day of them or less, so that a period's are never held at once. A
	// signal's Windows are each's only until it returns.
	Windows(ctx context.Context, c *nrql.Condition, since, until time.Time, each func(NRQLAnswer) error) error
	// Bound is the most signals and incidents one rule's replay holds
	// (--max-samples).
	Bound() int
}

// QueryRefused is a condition New Relic can't be asked whole, however often:
// its rule's query failed (rules.QueryFailed).
type QueryRefused struct{ Why string }

func (e *QueryRefused) Error() string { return e.Why }

// NRQLAnswer is what New Relic answered of one condition's query over one
// stretch.
type NRQLAnswer struct {
	Signals []NRQLSignal
	// FacetsCut marks an answer that held as many facets as one holds.
	FacetsCut bool
	// Kept, when not zero, is the first day New Relic still keeps the data
	// the query reads, after since; every stretch says it.
	Kept time.Time
}

// NRQLSignal is one signal of a condition: its facet values, as the labels
// of its firings, and its windows in order.
type NRQLSignal struct {
	// Key tells the signal from the others, the same in every stretch: a
	// hash of its facet values, so that they are held once, in Labels.
	Key     string
	Labels  map[string]string
	Windows []nrql.Window
}

// WithNewRelic is h, the history of the rules written in PromQL and LogQL,
// with New Relic beside it, for its conditions. Without it, a condition
// fails.
func WithNewRelic(h History, n NewRelic) History {
	if n == nil {
		return h
	}
	w := besides(h)
	w.nr = n
	return w
}

// newRelicOf is the New Relic WithNewRelic put beside h, nil for none.
func newRelicOf(h History) NewRelic {
	if w, ok := h.(*beside); ok {
		return w.nr
	}
	return nil
}

// errNRQL is a New Relic condition asked for as a PromQL rule is.
var errNRQL = errors.New("it is a New Relic condition, which isn't asked as PromQL")

// splitNRQL takes New Relic's conditions out of the sets of versions: the
// sets without them, as they were if there are none, and theirs, nil then.
func splitNRQL(sets [][]Version) (rest, theirs [][]Version) {
	has := false
	for _, versions := range sets {
		for _, v := range versions {
			for _, r := range v.Rules {
				has = has || r.NRQL != nil
			}
		}
	}
	if !has {
		return sets, nil
	}
	for _, versions := range sets {
		var a, b []Version
		for _, v := range versions {
			x, y := Version{From: v.From}, Version{From: v.From}
			for _, r := range v.Rules {
				if r.NRQL != nil {
					y.Rules = append(y.Rules, r)
				} else {
					x.Rules = append(x.Rules, r)
				}
			}
			a, b = append(a, x), append(b, y)
		}
		rest, theirs = append(rest, a), append(theirs, b)
	}
	return rest, theirs
}

// nrqlRead is what two rules share a read by: one query at one window, as a
// condition's critical and warning terms do.
type nrqlRead struct {
	query  string
	window time.Duration
}

func readOf(c *nrql.Condition) nrqlRead {
	return nrqlRead{c.Query.History(time.Unix(0, 0), time.Unix(0, 0), c.Window), c.Window}
}

// nrqlGroup is one stretch asked once for every stint that reads it.
type nrqlGroup struct {
	c            *nrql.Condition
	since, until time.Time
	members      []*nrqlStint
}

// nrqlStint is one stint of a rule's run, and what its replay came to.
type nrqlStint struct {
	run     int
	st      stint
	carries bool
	// signals is where each signal's evaluation stands; held counts them
	// and their incidents, what is kept until the period ends.
	signals map[string]*nrql.Evaluator
	held    int

	out      []firing.Firing
	failed   string // why it couldn't be replayed
	cut      bool
	keptFrom string
}

// errAllPast stops a read whose every stint is past the bound.
var errAllPast = errors.New("past the bound")

// hold counts n more of what a stint keeps, and past bound fails it, as a
// PromQL query past --max-samples does, letting go what it kept.
func (m *nrqlStint) hold(n, bound int) {
	if m.held += n; m.held > bound && m.failed == "" {
		m.failed, m.signals, m.out = pastSamples(bound), nil, nil
	}
}

func pastSamples(bound int) string {
	return fmt.Sprintf("%sits signals and incidents are more than %d (--max-samples)", rules.QueryFailed, bound)
}

// replayNRQL replays a group's stints over the history, a stretch at a time.
func replayNRQL(ctx context.Context, history NewRelic, g *nrqlGroup, from, to time.Time) {
	bound := history.Bound()
	labels := map[string]map[string]string{}
	var kept time.Time
	cut := false
	err := history.Windows(ctx, g.c, g.since, g.until, func(a NRQLAnswer) error {
		kept, cut = a.Kept, cut || a.FacetsCut
		asks := g.since
		if kept.After(asks) {
			asks = kept
		}
		for _, sig := range a.Signals {
			for _, m := range g.members {
				if m.failed != "" {
					continue
				}
				e := m.signals[sig.Key]
				for _, w := range sig.Windows {
					if !m.carries && w.Start < m.st.lo.Unix() {
						continue
					}
					if e == nil {
						if _, ok := labels[sig.Key]; !ok {
							labels[sig.Key] = sig.Labels
						}
						e = nrql.NewEvaluator(m.st.NRQL, asks, g.until)
						m.signals[sig.Key] = e
						m.hold(1, bound)
					}
					closed := e.Closed()
					e.Add(w)
					if m.hold(e.Closed()-closed, bound); m.failed != "" {
						break
					}
				}
			}
		}
		if !slices.ContainsFunc(g.members, func(m *nrqlStint) bool { return m.failed == "" }) {
			return errAllPast
		}
		return nil
	})
	for _, m := range g.members {
		var refused *QueryRefused
		switch {
		case m.failed != "":
		case err != nil && (ctx.Err() != nil || errors.Is(err, prom.ErrPastDeadline)):
			m.failed = Unfinished
		case errors.As(err, &refused) || err != nil && prom.Refused(err):
			m.failed = rules.QueryFailed + err.Error()
		case err != nil:
			m.failed = rules.HistoryUnread + err.Error()
		}
		if m.failed != "" {
			m.signals = nil
			continue
		}
		m.cut = cut
		if kept.After(g.since) && kept.After(from) {
			m.keptFrom = kept.UTC().Format(time.DateOnly)
		}
		st := m.st
		// In the order of their labels, which the keys' hashes aren't.
		order := map[string]string{}
		for k := range m.signals {
			order[k] = key(labels[k])
		}
		keys := slices.SortedFunc(maps.Keys(m.signals), func(a, b string) int {
			return cmp.Or(strings.Compare(order[a], order[b]), strings.Compare(a, b))
		})
		for _, k := range keys {
			e := m.signals[k]
			if e == nil {
				break // past the bound, and let go
			}
			closed := e.Closed()
			incidents := e.Done()
			delete(m.signals, k)
			if m.hold(len(incidents)-closed, bound); m.failed != "" {
				break
			}
			// One set of labels for all of a signal's firings, as
			// firing.FromSeries gives a series'.
			ls := maps.Clone(labels[k])
			if ls == nil {
				ls = map[string]string{}
			}
			maps.Copy(ls, st.AlertLabels())
			for _, in := range incidents {
				// Gone or changed at hi: what it had open closed then
				// (CONDITION_MODIFIED).
				if !st.hi.After(to) {
					if !in.Start.Before(st.hi) {
						continue
					}
					if in.End.IsZero() || in.End.After(st.hi) {
						in.End = st.hi
					}
				}
				if !in.End.IsZero() && !in.End.After(st.lo) {
					continue
				}
				if in.Start.Before(st.lo) {
					in.Start = st.lo
				}
				m.out = append(m.out, firing.Firing{Labels: ls, Start: in.Start, End: in.End})
			}
		}
		m.signals = nil
	}
}

// runNRQL replays each set of versions of New Relic's conditions against
// history, nil for none, over [from, to], a few stretches of them at a time.
func runNRQL(ctx context.Context, history NewRelic, sets [][]Version, from, to time.Time, step time.Duration, parallel int) ([][]rules.Rule, [][]firing.Firing) {
	var runs [][]stint
	var setOf []int
	one := onePlace(sets)
	for i, versions := range sets {
		for _, run := range lineUp(versions, one, from, to, step) {
			runs = append(runs, run)
			setOf = append(setOf, i)
		}
	}
	// A read looks back as far as the longest of the rules that share it.
	back := map[nrqlRead]time.Duration{}
	for _, run := range runs {
		for _, st := range run {
			if st.Unsupported == "" {
				k := readOf(st.NRQL)
				back[k] = max(back[k], st.NRQL.Lookback())
			}
		}
	}
	type at struct {
		nrqlRead
		since, until int64
	}
	ran := make([]rules.Rule, len(runs))
	stints := make([][]*nrqlStint, len(runs))
	var groups []*nrqlGroup
	group := map[at]*nrqlGroup{}
	// left is how many groups each run still waits for.
	left := make([]int, len(runs))
	p := progressOf(ctx)
	p.add(len(runs))
	for i, run := range runs {
		ran[i] = run[len(run)-1].Rule
		why := ""
		for _, st := range run {
			if st.Unsupported != "" {
				why = st.Unsupported
				break
			}
		}
		if why == "" && history == nil {
			why = "it is a New Relic condition, and there is no New Relic to ask (--newrelic)"
		}
		if why != "" {
			ran[i].Unsupported = why
			p.ran()
			continue
		}
		for j, st := range run {
			// Only what was in effect before the period carries into it; a
			// definition that changed starts counting afresh.
			since := st.lo
			carries := j == 0 && st.before
			if carries {
				since = st.lo.Add(-back[readOf(st.NRQL)])
			}
			until := st.hi
			if until.After(to) {
				until = to
			}
			k := at{readOf(st.NRQL), since.Unix(), until.Unix()}
			g := group[k]
			if g == nil {
				g = &nrqlGroup{c: st.NRQL, since: since, until: until}
				group[k] = g
				groups = append(groups, g)
			}
			m := &nrqlStint{run: i, st: st, carries: carries, signals: map[string]*nrql.Evaluator{}}
			g.members = append(g.members, m)
			stints[i] = append(stints[i], m)
			left[i]++
		}
	}

	var mu sync.Mutex
	sem := make(chan struct{}, max(parallel, 1))
	var wg sync.WaitGroup
	for _, g := range groups {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			replayNRQL(ctx, history, g, from, to)
			mu.Lock()
			defer mu.Unlock()
			for _, m := range g.members {
				if left[m.run]--; left[m.run] == 0 {
					p.ran()
				}
			}
		})
	}
	wg.Wait()
	outRan := make([][]rules.Rule, len(sets))
	outFs := make([][]firing.Firing, len(sets))
	for i := range ran {
		var fs []firing.Firing
		held := 0
		for _, m := range stints[i] {
			if m.failed != "" {
				ran[i].Unsupported, fs = m.failed, nil
				break
			}
			// A rule's versions are one rule's replay, and share its bound.
			if held += m.held; held > history.Bound() {
				ran[i].Unsupported, fs = pastSamples(history.Bound()), nil
				break
			}
			ran[i].FacetsCut = ran[i].FacetsCut || m.cut
			if m.keptFrom != "" {
				ran[i].KeptFrom = m.keptFrom
			}
			for _, f := range m.out {
				f.Rule = ran[i].Name
				fs = append(fs, f)
			}
		}
		outRan[setOf[i]] = append(outRan[setOf[i]], ran[i])
		outFs[setOf[i]] = append(outFs[setOf[i]], fs...)
	}
	return outRan, outFs
}
