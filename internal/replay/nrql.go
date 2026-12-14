package replay

import (
	"context"
	"errors"
	"maps"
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
	// Windows are the windows of c's query, of c.Window, that held data,
	// from since (or the multiple of the window before it) up to until,
	// by signal.
	Windows(ctx context.Context, c *nrql.Condition, since, until time.Time) (NRQLAnswer, error)
}

// QueryRefused is a condition New Relic can't be asked whole, however often:
// its rule's query failed (rules.QueryFailed).
type QueryRefused struct{ Why string }

func (e *QueryRefused) Error() string { return e.Why }

// NRQLAnswer is what New Relic answered of one condition's query.
type NRQLAnswer struct {
	Signals []NRQLSignal
	// FacetsCut marks an answer that held as many facets as one holds.
	FacetsCut bool
	// Kept, when not zero, is the first day New Relic still keeps the data
	// the query reads, after since.
	Kept time.Time
}

// NRQLSignal is one signal of a condition: its facet values, as the labels
// of its firings, and its windows in order.
type NRQLSignal struct {
	Labels  map[string]string
	Windows []nrql.Window
}

type newRelicKey struct{}

// WithNewRelic is ctx under which Run and RunEach replay New Relic's
// conditions against n.
func WithNewRelic(ctx context.Context, n NewRelic) context.Context {
	return context.WithValue(ctx, newRelicKey{}, n)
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

// asked is one read, asked once however many rules want it.
type nrqlAsked struct {
	once sync.Once
	a    NRQLAnswer
	err  error
}

// runNRQL replays each set of versions of New Relic's conditions over
// [from, to], a few at a time.
func runNRQL(ctx context.Context, sets [][]Version, from, to time.Time, step time.Duration, parallel int) ([][]rules.Rule, [][]firing.Firing) {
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
	var mu sync.Mutex
	reads := map[at]*nrqlAsked{}
	history, _ := ctx.Value(newRelicKey{}).(NewRelic)
	ask := func(c *nrql.Condition, since, until time.Time) (NRQLAnswer, error) {
		k := at{readOf(c), since.Unix(), until.Unix()}
		mu.Lock()
		r := reads[k]
		if r == nil {
			r = &nrqlAsked{}
			reads[k] = r
		}
		mu.Unlock()
		r.once.Do(func() { r.a, r.err = history.Windows(ctx, c, since, until) })
		return r.a, r.err
	}

	ran := make([]rules.Rule, len(runs))
	results := make([][]firing.Firing, len(runs))
	p := progressOf(ctx)
	p.add(len(runs))
	sem := make(chan struct{}, max(parallel, 1))
	var wg sync.WaitGroup
	for i, run := range runs {
		ran[i] = run[len(run)-1].Rule
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem; p.ran() }()
			for _, st := range run {
				if st.Unsupported != "" {
					ran[i].Unsupported = st.Unsupported
					return
				}
			}
			if history == nil {
				ran[i].Unsupported = "it is a New Relic condition, and there is no New Relic to ask (--newrelic)"
				return
			}
			var out []firing.Firing
			for j, st := range run {
				// Only what was in effect before the period carries into
				// it; a definition that changed starts counting afresh.
				since := st.lo
				carries := j == 0 && st.before
				if carries {
					since = st.lo.Add(-back[readOf(st.NRQL)])
				}
				until := st.hi
				if until.After(to) {
					until = to
				}
				a, err := ask(st.NRQL, since, until)
				var refused *QueryRefused
				switch {
				case err != nil && (ctx.Err() != nil || errors.Is(err, prom.ErrPastDeadline)):
					ran[i].Unsupported = Unfinished
					return
				case errors.As(err, &refused) || err != nil && prom.Refused(err):
					ran[i].Unsupported = rules.QueryFailed + err.Error()
					return
				case err != nil:
					ran[i].Unsupported = rules.HistoryUnread + err.Error()
					return
				}
				ran[i].FacetsCut = ran[i].FacetsCut || a.FacetsCut
				asks := since
				if a.Kept.After(since) {
					asks = a.Kept
					if a.Kept.After(from) {
						ran[i].KeptFrom = a.Kept.UTC().Format(time.DateOnly)
					}
				}
				for _, sig := range a.Signals {
					ws := sig.Windows
					for !carries && len(ws) > 0 && ws[0].Start < st.lo.Unix() {
						ws = ws[1:]
					}
					labels := maps.Clone(sig.Labels)
					if labels == nil {
						labels = map[string]string{}
					}
					maps.Copy(labels, st.AlertLabels())
					for _, in := range nrql.Evaluate(st.NRQL, ws, asks, until) {
						// Gone or changed at hi: what it had open closed
						// then (CONDITION_MODIFIED).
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
						out = append(out, firing.Firing{Rule: ran[i].Name, Labels: maps.Clone(labels), Start: in.Start, End: in.End})
					}
				}
			}
			results[i] = out
		})
	}
	wg.Wait()
	outRan := make([][]rules.Rule, len(sets))
	outFs := make([][]firing.Firing, len(sets))
	for i := range ran {
		outRan[setOf[i]] = append(outRan[setOf[i]], ran[i])
		outFs[setOf[i]] = append(outFs[setOf[i]], results[i]...)
	}
	return outRan, outFs
}
