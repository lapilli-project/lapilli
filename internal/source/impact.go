package source

import (
	"context"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

// FirstSamples are, of each selector expr reads and each stand-in
// (ledger.SelectorsOf), when it first had data in [lo, hi]: the earliest
// sample of any of its series, so that a series added late moves nothing
// (count over all of them, at a step of an hour, or coarser over a long
// span: one request a selector, two for one the expression reads through a
// range, see FirstSample). atStart says lo is where the look begins: a
// selector with data there may have had it before (AtStart). Where an
// impact signal's data begins, for lapilli serve's record by it and
// lapilli verdict's alike.
func FirstSamples(ctx context.Context, h replay.History, expr string, lo, hi time.Time, atStart bool) ([]ledger.SelectorData, error) {
	sels, err := ledger.SelectorsOf(expr)
	if err != nil {
		return nil, err
	}
	windows, err := rules.ReadRanges(expr)
	if err != nil {
		return nil, err
	}
	out := make([]ledger.SelectorData, 0, len(sels))
	for _, sel := range sels {
		x, err := FirstSample(ctx, h, sel.Sel, WindowOf(windows, sel), lo, hi, atStart)
		if err != nil {
			return nil, err
		}
		x.For, x.Of, x.To = sel.For, sel.Of, hi
		out = append(out, x)
	}
	return out, nil
}

// WindowOf is the window a selector of an expression is read through, "" for
// none (rules.ReadRanges): a stand-in's is that of the selector it stands
// in for.
func WindowOf(windows map[string]string, sel ledger.SelectorData) string {
	if sel.For != "" {
		return windows[sel.For]
	}
	return windows[sel.Sel]
}

// FirstSample is when one selector first had data in [lo, hi], as
// FirstSamples looks.
//
// A series scraped or pushed less often than the history's lookback (five
// minutes, at Prometheus's default) is gone from `count` at most of the
// times it is asked, and may be at all of them. So a selector the
// expression reads through a range or a subquery, window ("26h" of
// `max_over_time(x[26h])`, "26h:1h" of a subquery with its step; "" of one
// read at an instant, which the signal sees through the lookback and no
// more), is asked again, when the count
// found nothing or found it after lo, as count(last_over_time(sel[window]))
// over [lo, first], at the count's step (no more than 1,000 points of one
// series: --max-samples holds whatever the selector holds), and the earlier
// time is taken. A window shorter than the step leaves gaps between the
// times it is asked at, and isn't asked. The second asking reads the
// window's samples of every series on the server: one it refuses as too
// much (prom.Refused: 422, too many samples) leaves the first's answer, and
// every other failure is the look's, as the first asking's is.
func FirstSample(ctx context.Context, h replay.History, sel, window string, lo, hi time.Time, atStart bool) (ledger.SelectorData, error) {
	x := ledger.SelectorData{Sel: sel, Windowed: true}
	if !hi.After(lo) {
		return x, nil
	}
	step := countStep(lo, hi)
	series, err := h.QueryRange(ctx, "count("+sel+")", lo, hi, step)
	if err != nil {
		return x, err
	}
	x.First = earliest(series)
	dense := false
	if !x.First.IsZero() {
		points := 0
		for _, se := range series {
			points += len(se.Samples)
		}
		dense = points > int(hi.Sub(x.First)/step)
	}
	if w, ok := rules.WindowLength(window); ok && w > 0 {
		first := x.First
		to := hi
		if !first.IsZero() {
			to = first
		}
		// A dense series found at lo has nothing earlier to find.
		if st := countStep(lo, to); to.After(lo) && w >= st {
			series, err := h.QueryRange(ctx, "count("+lastOver(sel, window)+")", lo, to, st)
			switch {
			case err == nil:
				if f := earliest(series); !f.IsZero() && (first.IsZero() || f.Before(first)) {
					x.First = f
				}
			case !prom.Refused(err) && (!dense || ctx.Err() != nil):
				// The look fails, as the first asking's would, to be made
				// again. A start the count found is kept only when the count
				// saw the series at every step from it on, dense: what the
				// second asking could add is an earlier one. One it saw by
				// chance, a series sampled every 61 minutes, may be late by
				// days.
				return x, err
			}
		}
	}
	x.AtStart = atStart && !x.First.IsZero() && !x.First.After(lo)
	return x, nil
}

// SeriesCount is the most series one selector had at once in [lo, hi],
// counted as FirstSample counts them: one request, of a thousand points at
// most, whatever the selector holds. 0 for none. A series that came and
// went between two counts isn't seen; one scraped all along is.
func SeriesCount(ctx context.Context, h replay.History, sel string, lo, hi time.Time) (int, error) {
	if !hi.After(lo) {
		return 0, nil
	}
	series, err := h.QueryRange(ctx, "count("+sel+")", lo, hi, countStep(lo, hi))
	if err != nil {
		return 0, err
	}
	most := 0
	for _, se := range series {
		for _, smp := range se.Samples {
			// What a server says is read as a count: NaN, infinite or
			// past any count, nothing.
			if smp.V > float64(most) && smp.V < 1e15 {
				most = int(smp.V)
			}
		}
	}
	return most, nil
}

// countStep is the step a selector's series are counted at over [lo, hi]:
// an hour, or coarser over a long span.
func countStep(lo, hi time.Time) time.Duration {
	return max(time.Hour, (hi.Sub(lo)/1000).Truncate(time.Minute)+time.Minute)
}

// earliest is the time of the earliest sample of any of series, zero for
// none.
func earliest(series []prom.Series) time.Time {
	var first time.Time
	for _, se := range series {
		for _, smp := range se.Samples {
			if first.IsZero() || smp.T.Before(first) {
				first = smp.T
			}
		}
	}
	return first
}

// lastOver is the newest sample of each series of a selector in the window
// before each time: last_over_time(sel[window]), the selector's offset and
// @ moved after the range as PromQL has them.
func lastOver(sel, window string) string {
	base, mods := splitModifiers(sel)
	return "last_over_time(" + base + "[" + window + "]" + mods + ")"
}

// splitModifiers cuts a selector from the offset and the @ written after
// it ("x{a=\"b\"} offset 1w @ 1700000000"): the selector, and the
// modifiers with their space. A word in a matcher's string, or inside its
// braces, is none.
func splitModifiers(sel string) (string, string) {
	var quote byte
	depth := 0
	for i := 0; i < len(sel); i++ {
		c := sel[i]
		switch {
		case quote != 0:
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '{':
			depth++
		case c == '}':
			depth--
		case depth == 0 && (c == ' ' || c == '\t' || c == '\n'):
			rest := strings.TrimLeft(sel[i:], " \t\n")
			if strings.HasPrefix(rest, "offset") || strings.HasPrefix(rest, "@") {
				return sel[:i], sel[i:]
			}
		}
	}
	return sel, ""
}
