package replay

import (
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// searchPlan counts the requests of a run's searches, by grafana/UID: the
// evaluations not counted already (seen), over the batch size.
func searchPlan(run []stint, step time.Duration, seen map[searchKey]bool) map[string]int {
	evals := map[string]int{}
	batch := map[string]int{}
	for j, st := range run {
		if st.Unsupported != "" {
			break
		}
		g := st.Graph
		if g == nil || len(g.Searched) == 0 {
			continue
		}
		lo, hi := st.span(step)
		times := searchTimes(st.Rule, lo, hi, step, st.warm(j))
		for ref := range searchAsks(g, false) {
			q := g.Searched[ref]
			h := queryHash(q)
			by := "grafana/" + q.UID
			batch[by] = q.Batch()
			for _, at := range times {
				k := windowKey(h, searchWindow(q, st.Late, at), "")
				if !seen[k] {
					seen[k] = true
					evals[by]++
				}
			}
		}
	}
	out := map[string]int{}
	for by, n := range evals {
		out[by] = (n + batch[by] - 1) / batch[by]
	}
	return out
}

// Planned is what Run would ask the histories for a period, counted
// without asking: each request of the reads rules alike share, once, as
// Run asks it (TestPlanIsRun holds the two to each other).
type Planned struct {
	// By are the requests by the history asked: "" the one Run is given
	// (--prometheus), "loki" a Loki ruler's rules' Loki, and grafana/UID
	// the Loki data source a Grafana rule reads, or has a query beside its
	// condition on, or the Elasticsearch or OpenSearch one it searches, by
	// its uid.
	By map[string]int
	// Requests are By's, in all.
	Requests int
	// Unsure are the Grafana rules replayed, which may ask more than these
	// as what is answered needs: whether a query that returned nothing
	// returned anything in the day before (once a query a replay), and the
	// first numbers of a classic condition's window. A LogQL query a
	// reduce reads is counted, a batch of evaluations at a time as
	// logReduce asks it, and so is each range a reduce over Prometheus
	// and Loki points together reads, a batch at a time (pairedBatches).
	Unsure int
}

// Plan counts what Run would ask h for to replay versions over [from,
// to] at step, asking it nothing: h says only which rules have a history
// to be asked (a rule in LogQL needs a Loki, WithLogs). A rule whose
// replay Run would fail before asking, as Unsupported, asks nothing.
func Plan(h History, versions []Version, from, to time.Time, step time.Duration) Planned {
	return PlanEach(h, [][]Version{versions}, from, to, step)
}

// PlanEach counts what RunEach would ask h for to replay each set of
// versions over [from, to] at step, the sets sharing their requests as
// RunEach shares them: a pull request's backtest counted before it is
// queued, its rules before and after it set side by side.
func PlanEach(h History, sets [][]Version, from, to time.Time, step time.Duration) Planned {
	p := Planned{By: map[string]int{}}
	seen := map[request]bool{}
	names := map[string]int{"": 0}
	// New Relic's conditions are asked of New Relic, not counted here.
	sets, _ = splitNRQL(sets)
	var runs [][]stint
	searchedSeen := map[searchKey]bool{}
	one := onePlace(sets)
	for _, versions := range sets {
		runs = append(runs, lineUp(versions, one, from, to, step)...)
	}
	for _, run := range runs {
		last := run[len(run)-1].Rule
		if _, err := historyFor(h, last); err != nil {
			continue
		}
		unasked := false
		for _, uid := range last.Graph.AsideUIDs() {
			// A rule's Loki queries beside its condition need their Loki.
			if _, err := asideFor(h, last, uid); err != nil {
				unasked = true
			}
		}
		if unasked {
			continue
		}
		name := ""
		if last.Monitor != nil {
			name = "datadog"
		}
		if last.Logs != "" {
			name = rules.LokiRuler
			if last.Graph != nil {
				name = "grafana/" + last.Logs
			}
		}
		src, ok := names[name]
		if !ok {
			src = len(names)
			names[name] = src
		}
		asks := false
		// The history is a Loki's, or Grafana's data source proxy to one,
		// where a rule in LogQL is replayed from.
		loki := last.Logs != ""
		for j, st := range run {
			if st.Unsupported != "" {
				break
			}
			lo, hi := st.span(step)
			for _, a := range ranges(st.Rule, lo, hi, step, st.warm(j)) {
				asks = true
				// A Loki's range is asked in the pieces its client makes
				// of it: more than one when it is asked at a finer step.
				n := 1
				if loki || a.side != "" {
					n = len(prom.Pieces(a.start, a.end, a.step, true))
				} else if a.paired {
					// A paired source's batch is one range, which the
					// Prometheus client sends in pieces of its own.
					n = len(prom.Pieces(a.start, a.end, a.step, false))
				}
				by, from := name, src
				if a.side != "" {
					// The rule's history in two places: a query beside its
					// condition is asked of a Loki through Grafana.
					by = "grafana/" + a.side
					if from, ok = names[by]; !ok {
						from = len(names)
						names[by] = from
					}
				}
				if !a.reduce {
					r := request{src: from, expr: a.expr, start: a.start.UnixMilli(), end: a.end.UnixMilli(), step: int64(a.step)}
					if seen[r] {
						continue
					}
					seen[r] = true
				}
				p.By[by] += n
				p.Requests += n
			}
		}
		for by, n := range searchPlan(run, step, searchedSeen) {
			asks = true
			p.By[by] += n
			p.Requests += n
		}
		if asks && last.Graph != nil {
			p.Unsure++
		}
	}
	return p
}
