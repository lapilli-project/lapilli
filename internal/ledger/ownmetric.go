package ledger

import (
	"context"
	"slices"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/verdict"
)

// A catch judged only by an impact signal that reads a metric the rule
// reads too (docs/design/ownmetric.md): lapilli verdict says it of a report's
// firings (verdict.Judged.OwnMetric); the ledger doesn't keep what caught a
// firing, only that it is white, so it is worked out as it is read, from
// the firings and incidents it keeps, as LateOf works out an alert too late.
// Nothing new is kept and no stone changes.

// OwnMetrics are, over a span, the white firings judged only by an impact
// signal that reads a metric the rule reads too.
type OwnMetrics struct {
	// Rules are, by rule, how many of its white firings that started in
	// the span were: verdict.RuleResult.WhiteOwnMetric; and the names of
	// the metrics they were judged on, sorted, each once.
	Rules map[string]OwnRule
	// Firings are, by firing id, the metrics each was judged on, sorted
	// (verdict.Judged.OwnMetric); only when asked for.
	Firings map[int64][]string
	// Cut says there was more to look at than one read looks at
	// (OwnChecks, OwnRows, OwnSpans): nothing is given for the span, not a
	// part of it, and the caller says so where it logs it.
	Cut bool
}

// OwnRule is what OwnMetrics says of one rule.
type OwnRule struct {
	White int
	Names []string
}

// How much one read of OwnMetricOf looks at, at most: a span read is a
// page's or a report's, a year's with no windows in it. OwnChecks are
// firings, each against an incident it may have caught; OwnRows, the
// firings read near the windows of impact signals; OwnSpans, the reads of
// them, one where the windows meet. Replaced in tests.
var (
	OwnChecks = 4_000_000
	OwnRows   = 1_000_000
	OwnSpans  = 10_000
)

// OwnRulesOf are the rules among names that share a metric with some signal
// of o (verdict.Options.OwnMetric), by the signals' names, "" for the one
// with no name: the rules whose firings are worth reading.
func OwnRulesOf(o verdict.Options, names []string) map[string]bool {
	if o.OwnMetric == nil {
		return nil
	}
	signals := []string{""}
	if o.Signals.Named() {
		signals = signals[:0]
		for _, s := range o.Signals.List {
			signals = append(signals, s.Name)
		}
	}
	out := map[string]bool{}
	for _, name := range names {
		for _, sg := range signals {
			if len(o.OwnMetric(name, sg)) > 0 {
				out[name] = true
				break
			}
		}
	}
	return out
}

// OwnMetricOf are the white firings of [from, to) of the rules in read that
// were judged only by an impact signal that reads a metric the rule reads
// too, as verdict.Judge says it of the same firings and incidents
// (o.OwnMetric, verdict.OwnMetricOf): every incident it caught that a person
// didn't say it is unrelated to a direct catch of a window an impact signal
// found, that nobody confirmed. With flag, each firing's metrics too. With
// no rule in read, or o.OwnMetric nil, nothing is read at all.
func (l *Ledger) OwnMetricOf(ctx context.Context, from, to time.Time, o verdict.Options, read map[string]bool, flag bool) (OwnMetrics, error) {
	out := OwnMetrics{Rules: map[string]OwnRule{}}
	if flag {
		out.Firings = map[int64][]string{}
	}
	if o.OwnMetric == nil || len(read) == 0 || !to.After(from) {
		return out, nil
	}
	cs, err := l.counting(ctx, l.r, from.Unix(), to.Unix(), o)
	if err != nil {
		return out, err
	}
	// Windows of impact signals, none confirmed: a confirmed one is a
	// person's incident, and the ledger judges against the incident it was
	// written as.
	confirmed, err := l.confirmedWindows(ctx, from.Unix(), to.Unix(), o)
	if err != nil {
		return out, err
	}
	near := make([]incident.Incident, len(cs))
	cands := 0
	for i, c := range cs {
		near[i] = c.Incident
		if confirmed[c.id] {
			near[i].Candidate = false
		}
		if near[i].Candidate && !near[i].Real {
			cands++
		}
	}
	if cands == 0 {
		return out, nil
	}
	if o, err = l.withGraph(ctx, l.r, o, near); err != nil {
		return out, err
	}
	// The spans a firing can have caught a window in, those of the windows
	// that meet as one, in the span asked.
	type span struct{ lo, hi int64 }
	var spans []span
	for _, in := range near {
		if !in.Candidate || in.Real {
			continue
		}
		a, b := window(in, o)
		a, b = max(a, from.Unix()), min(b, to.Unix()-1)
		if b < a {
			continue
		}
		spans = append(spans, span{a, b})
	}
	slices.SortFunc(spans, func(x, y span) int { return int(x.lo - y.lo) })
	var merged []span
	for _, s := range spans {
		if n := len(merged); n > 0 && s.lo <= merged[n-1].hi {
			merged[n-1].hi = max(merged[n-1].hi, s.hi)
		} else {
			merged = append(merged, s)
		}
	}
	cut := func() (OwnMetrics, error) {
		return OwnMetrics{Rules: map[string]OwnRule{}, Cut: true}, nil
	}
	if len(merged) > OwnSpans {
		return cut()
	}
	// The incidents in order of their start, the ones a firing can have
	// caught kept as the firings go by in order of theirs.
	lead := o.MaxLead()
	next, active := 0, []int{}
	ownOf := map[[2]string][]string{}
	own := func(rule, signal string) []string {
		k := [2]string{rule, signal}
		ms, ok := ownOf[k]
		if !ok {
			ms = o.OwnMetric(rule, signal)
			ownOf[k] = ms
		}
		return ms
	}
	notJudged := map[string]bool{}
	names := map[string][]string{}
	checks, rows := 0, 0
	for _, sp := range merged {
		rs, err := l.r.QueryContext(ctx, `SELECT f.id, r.name, f.series_id, s.labels, f.start_at, f.unrelated FROM firings f
			JOIN series s ON s.id = f.series_id JOIN rules r ON r.id = f.rule_id
			WHERE f.start_at >= ? AND f.start_at <= ? AND f.white = 1 AND f.excused = 0 ORDER BY f.start_at, f.id`, sp.lo, sp.hi)
		if err != nil {
			return out, err
		}
		for rs.Next() {
			var id, sid, start int64
			var name, text, unrelated string
			if err := rs.Scan(&id, &name, &sid, &text, &start, &unrelated); err != nil {
				rs.Close()
				return out, err
			}
			if rows++; rows > OwnRows {
				rs.Close()
				return cut()
			}
			if !read[name] {
				continue
			}
			nj, ok := notJudged[name]
			if !ok {
				nj = o.NotJudged(name)
				notJudged[name] = nj
			}
			if nj {
				continue
			}
			f := firing.Firing{Rule: name, Start: unix(start)}
			// The windows it can have caught: begun by its start, less the
			// longest lead, and not over before it.
			for next < len(near) && !near[next].Start.Add(-lead).After(f.Start) {
				active = append(active, next)
				next++
			}
			active = slices.DeleteFunc(active, func(i int) bool { return near[i].EndOr(o.UnknownLen).Before(f.Start) })
			if len(active) == 0 {
				continue
			}
			if f.Labels, err = l.labels(sid, text); err != nil {
				rs.Close()
				return out, err
			}
			said := unrelatedKeys(unrelated)
			var direct []incident.Incident
			via := false
			for _, i := range active {
				if checks++; checks > OwnChecks {
					rs.Close()
					return cut()
				}
				by := verdict.CatchesBy(f, near[i], o)
				if !by.Caught || slices.Contains(said, near[i].ID) {
					continue
				}
				if by.Dependency != nil {
					via = true
				} else {
					direct = append(direct, near[i])
				}
			}
			ms := verdict.OwnMetricOf(name, direct, via, own)
			if ms == nil {
				continue
			}
			r := out.Rules[name]
			r.White++
			names[name] = append(names[name], ms...)
			out.Rules[name] = r
			if flag {
				out.Firings[id] = ms
			}
		}
		rs.Close()
		if err := rs.Err(); err != nil {
			return out, err
		}
	}
	for name, r := range out.Rules {
		slices.Sort(names[name])
		r.Names = slices.Compact(names[name])
		out.Rules[name] = r
	}
	return out, nil
}

// confirmedWindows are, by row, the windows of impact signals that were
// confirmed as incidents, among those counting incidents meeting [lo, hi]
// (counting reads them): none is, while the ledger judges by the incident
// the window was written as, but what it reads is stated in the schema's
// state, not left to that.
func (l *Ledger) confirmedWindows(ctx context.Context, lo, hi int64, o verdict.Options) (map[int64]bool, error) {
	lead, unknown := int64(o.MaxLead()/time.Second), int64(o.UnknownLen/time.Second)
	rows, err := l.r.QueryContext(ctx, `SELECT id FROM incidents
		WHERE counts = 1 AND origin = 'impact' AND state = 'confirmed' AND start_at <= ? AND coalesce(end_at, start_at + ?) >= ?`,
		hi+lead, unknown, lo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
