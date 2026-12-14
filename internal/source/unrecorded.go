package source

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// How much Unrecorded looks at: the rules, the most firings with no record
// first, each replayed once more over the period when its condition doesn't
// count events; and of each, the firings read to tell how many went well
// past its bound, past which that isn't told.
const (
	unrecordedMost  = 10
	unrecordedFired = 5000
)

// UnrecordedFrom is where Unrecorded reads a rule's firings with no record
// in the period.
type UnrecordedFrom interface {
	// Firings are a rule's firings with no record, most of them at most;
	// more says there were more.
	Firings(ctx context.Context, rule string, most int) (fs []firing.Firing, more bool, err error)
	// Alerts are its alerts with no record that fired most, most of them at
	// most, each with all its labels, how many times, and the team whose
	// labels it has, when that is known; all is how many there were.
	Alerts(ctx context.Context, rule string, most int) (top []verdict.AlertCount, all int, err error)
}

// Unrecorded works out, for each rule of rep that fired rep.NoisyAt.Firings
// times or more with no record (verdict.RuleResult.Unrecorded), and was
// replayed, what those firings were (verdict.Unrecorded): the most first,
// unrecordedMost at most.
//
// Of a rule whose condition counts events, in every version it is in
// (rules.Rule.EventWindow), each firing is an event the condition counted:
// all happened. A Grafana rule's firing on no data (noData) is none: with
// one among them, or more than are read to tell, that isn't said. Of
// another whose bounds decide it (deciding), it is replayed with each bound
// rules.NearBy further, and each of its firings one of those overlaps,
// alike in its labels, went well past them; one on no data didn't.
// A replay that fails, or runs out of time, leaves that unknown, and err
// says why; the rest is kept.
func Unrecorded(ctx context.Context, h replay.History, versions []replay.Version, rep *verdict.Report, from UnrecordedFrom,
	step time.Duration) ([]verdict.Unrecorded, error) {
	var rrs []verdict.RuleResult
	for _, rr := range rep.Rules {
		if rr.Replayed && rr.Unsupported == "" && rr.Unrecorded(rep.NoisyAt) {
			rrs = append(rrs, rr)
		}
	}
	slices.SortStableFunc(rrs, func(a, b verdict.RuleResult) int {
		if a.Unjudged != b.Unjudged {
			return b.Unjudged - a.Unjudged
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	var out []verdict.Unrecorded
	var failed error
	st := replay.Begin(ctx, "reading what the rules with no record fired", "rules", min(len(rrs), unrecordedMost), false)
	for _, rr := range rrs[:min(len(rrs), unrecordedMost)] {
		st.Did(1)
		if err := ctx.Err(); err != nil {
			return out, err
		}
		u := verdict.Unrecorded{Rule: rr.Rule, Firings: rr.Firings - rr.Judged(), Top: []verdict.AlertCount{}}
		top, all, err := from.Alerts(ctx, rr.Rule, verdict.TopRead)
		if err != nil {
			return out, err
		}
		u.Alerts, u.Top = all, verdict.TopAlerts(top)
		if m := monitorOf(versions, rr.Rule); m != nil {
			u.Monitor, u.Below = true, strings.HasPrefix(m.Query.Op, "<")
		}
		switch counts := countsEvents(versions, rr.Rule); {
		case counts:
			if firesOnNoData(versions, rr.Rule) {
				fs, more, err := from.Firings(ctx, rr.Rule, unrecordedFired)
				if err != nil {
					return out, err
				}
				if more || slices.ContainsFunc(fs, noData) {
					u.TooMany = more
					break // not all events, or not known to be
				}
			}
			all := u.Firings
			u.Events, u.Clear = true, &all
		case failed == nil:
			fs, more, err := from.Firings(ctx, rr.Rule, unrecordedFired)
			if err != nil {
				return out, err
			}
			if more {
				u.TooMany = true
				break // more than is read: how many went past isn't told
			}
			c, err := clearOf(ctx, h, versions, rr.Rule, fs, rep.From, rep.To, step)
			if err != nil {
				failed = err
			} else if c.bound != "" {
				u.Clear, u.Bound = &c.n, c.bound
				u.Beside, u.BesideOf = c.stood != "", c.stood
				if c.several > 1 {
					u.Bounds = c.several
				}
			}
		}
		out = append(out, u)
	}
	if failed == nil {
		failed = ctx.Err()
	}
	return out, failed
}

// countsEvents reports whether a rule counts events in every version it is
// in, and is in one.
func countsEvents(versions []replay.Version, rule string) bool {
	in := false
	for _, ver := range versions {
		for _, r := range ver.Rules {
			if r.Name != rule {
				continue
			}
			if _, ok := r.EventWindow(); !ok {
				return false
			}
			in = true
		}
	}
	return in
}

// firesOnNoData reports whether a rule fires when its query returns
// nothing, in a version it is in: a Grafana rule whose noDataState isn't
// OK. Its alerts then are NoData's (noData), not its condition's.
func firesOnNoData(versions []replay.Version, rule string) bool {
	for _, ver := range versions {
		for _, r := range ver.Rules {
			if r.Name == rule && r.Graph != nil && r.Graph.NoData != rules.StateOK {
				return true
			}
		}
	}
	return false
}

// noData reports whether a firing is a Grafana rule's on no data, as the
// replay labels it.
func noData(f firing.Firing) bool { return f.Labels[replay.StateLabel] == replay.NoDataState }

// Judged are, as an UnrecordedFrom, a report's firings with no record.
type Judged []verdict.Judged

func (js Judged) Firings(_ context.Context, rule string, most int) ([]firing.Firing, bool, error) {
	var out []firing.Firing
	for _, j := range js {
		if j.Rule == rule && j.NoRecord {
			if len(out) == most {
				return out, true, nil
			}
			out = append(out, j.Firing)
		}
	}
	return out, false, nil
}

func (js Judged) Alerts(_ context.Context, rule string, most int) ([]verdict.AlertCount, int, error) {
	by := map[string]*verdict.AlertCount{}
	for _, j := range js {
		if j.Rule != rule || !j.NoRecord {
			continue
		}
		k := labelKey(j.Labels)
		if by[k] == nil {
			by[k] = &verdict.AlertCount{Labels: j.Labels}
		}
		by[k].Firings++
	}
	all := make([]verdict.AlertCount, 0, len(by))
	for _, k := range slices.Sorted(maps.Keys(by)) {
		all = append(all, *by[k])
	}
	slices.SortStableFunc(all, func(a, b verdict.AlertCount) int { return b.Firings - a.Firings })
	return all[:min(len(all), most)], len(by), nil
}

// deciding are the bounds that decide a rule's condition, each set past
// itself (past) to tell which of its firings went well past them, and the
// rule as it holds by them alone (rules.Rule.ByBounds): every number its
// condition compares a value with that holds it: one bound alone, a range
// (x > 1 and x < 5, a Grafana range), comparisons joined by and, or and
// unless, in PromQL under arithmetic, a Grafana math expression of them
// joined by && and ||, under ! or scaled, or classic conditions. A value
// beside them under or, which holds the condition, or a part of it, without
// them, is taken out of the rule (stood are the bounds it can stand in for,
// as compared). None of the numbers nothing, which
// no share of is past; a range on one value, set past at both ends, holding
// somewhere still. ok is false for any other: no comparison holding it, a
// set operation's operand that is no comparison alone, a range narrower than
// two fifths of its ends. What its firings were is then left unsaid.
func deciding(r rules.Rule) (only rules.Rule, bs []rules.Bound, stood string, ok bool) {
	only, at, ok := r.ByBounds()
	if !ok {
		return r, nil, "", false
	}
	bs = only.Bounds()
	if len(bs) == 0 {
		return r, nil, "", false
	}
	for _, b := range bs {
		// A bound past which no number is a float, as 1.7e308 a fifth
		// further: set past, it would be no bound, and the rule another.
		if p := past(b); b.Value == 0 || b.Rest != nil && b.Rest.Value == 0 || math.IsInf(p, 0) || math.IsNaN(p) {
			return r, nil, "", false
		}
	}
	// Of a range on one value, its ends set past each other hold nowhere:
	// none could go well past both, which says nothing of a narrow one.
	// One value however it is written: (x) is x (rules.Rule.Compares).
	for _, lo := range bs {
		for _, hi := range bs {
			if lo.Unless == hi.Unless && lo.Above() && !hi.Above() && lo.Value < hi.Value && past(lo) >= past(hi) && only.Compares(lo) == only.Compares(hi) {
				return r, nil, "", false
			}
		}
	}
	var by []string
	for _, b := range r.Bounds() {
		if slices.Contains(at, b.At) {
			by = append(by, strings.TrimSpace(b.Of+" "+b.Op+" "+verdict.Number(b.Value)))
		}
	}
	return only, bs, strings.Join(by, ", "), true
}

// past is the number rules.NearBy past a bound, the way the condition holds
// less: above it, higher; on the right of unless, the way its own
// comparison holds more (rules.Bound.Lowers).
func past(b rules.Bound) float64 {
	if b.Lowers() {
		return b.Value + rules.NearBy*math.Abs(b.Value)
	}
	return b.Value - rules.NearBy*math.Abs(b.Value)
}

// boundsText are bounds as compared: "> 0.5" of one; of several, each with
// what it compares when it is part of the condition, and on the right of
// unless so: "errors > 5, unless requests < 10".
func boundsText(bs []rules.Bound) string {
	parts := make([]string, len(bs))
	for i, b := range bs {
		at := b.Op + " " + verdict.Number(b.Value)
		if len(bs) > 1 && b.Of != "" {
			at = b.Of + " " + at
		}
		if b.Unless {
			at = "unless " + at
		}
		parts[i] = at
	}
	return strings.Join(parts, ", ")
}

// monitorOf is the Datadog monitor rule is, as the last version with it has
// it; nil for a rule that is none.
func monitorOf(versions []replay.Version, rule string) *rules.Monitor {
	for _, ver := range slices.Backward(versions) {
		for _, r := range ver.Rules {
			if r.Name == rule {
				return r.Monitor
			}
		}
	}
	return nil
}

// cleared is what clearOf finds: n of the firings went well past bound, the
// bounds as compared, several how many they are; stood are those of them a
// value under or can stand in for. bound is "" when nothing can be said.
type cleared struct {
	n       int
	bound   string
	several int
	stood   string
}

// clearOf is how many of a rule's firings fs went well past the bounds
// that decide it over [from, to]: those a replay of it, as it holds by them
// alone, with each bound rules.NearBy further (past), fires within, alike in
// their labels, as the ledger keeps them. Nothing is said when the rule has
// none that decide it in every version it is in, the same in each.
func clearOf(ctx context.Context, h replay.History, versions []replay.Version, rule string, fs []firing.Firing, from, to time.Time,
	step time.Duration) (c cleared, err error) {
	vs := make([]replay.Version, len(versions))
	for i, ver := range versions {
		vs[i].From = ver.From
		var rs []rules.Rule
		for _, r := range ver.Rules {
			if r.Name == rule {
				rs = append(rs, r)
			}
		}
		if len(rs) == 0 {
			continue
		}
		if len(rs) > 1 {
			return cleared{}, nil
		}
		further, bs, stood, ok := deciding(rs[0])
		if !ok {
			return cleared{}, nil
		}
		at := boundsText(bs)
		if c.bound != "" && c.bound != at {
			return cleared{}, nil // its bounds changed: well past which?
		}
		c.bound, c.several, c.stood = at, len(bs), cmp.Or(c.stood, stood)
		for _, b := range bs {
			further = further.WithBound(b, past(b))
		}
		vs[i].Rules = []rules.Rule{further}
	}
	if c.bound == "" {
		return cleared{}, nil
	}
	ran, clear := replay.Run(ctx, h, vs, from, to, step, 1)
	if i := slices.IndexFunc(ran, func(r rules.Rule) bool { return r.Unsupported != "" }); i >= 0 {
		if u := ran[i].Unsupported; rules.Unanswered(u) {
			return cleared{}, errors.New(u)
		}
		return cleared{}, nil
	}
	byKey := map[string][]firing.Firing{}
	for _, c := range clear {
		k := labelKey(verdict.KeptLabels(c.Labels))
		byKey[k] = append(byKey[k], c)
	}
	for _, f := range fs {
		if noData(f) {
			continue // fired on no data, at no value
		}
		if slices.ContainsFunc(byKey[labelKey(verdict.KeptLabels(f.Labels))], func(c firing.Firing) bool { return overlap(f, c, to) }) {
			c.n++
		}
	}
	return c, nil
}

// overlap reports whether two firings were on at once, one still on at to
// taken as on until then.
func overlap(a, b firing.Firing, to time.Time) bool {
	end := func(f firing.Firing) time.Time {
		if f.End.IsZero() {
			return to
		}
		return f.End
	}
	return a.Start.Before(end(b)) && b.Start.Before(end(a)) || a.Start.Equal(b.Start)
}

// labelKey tells label sets apart.
func labelKey(l map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(l)) {
		b.WriteString(k)
		b.WriteByte(0)
		b.WriteString(l[k])
		b.WriteByte(0)
	}
	return b.String()
}
