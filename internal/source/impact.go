package source

import (
	"context"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
)

// FirstSamples are, of each selector expr reads and each stand-in
// (ledger.SelectorsOf), when it first had data in [lo, hi]: the earliest
// sample of any of its series, so that a series added late moves nothing
// (count over all of them, at a step of an hour, or coarser over a long
// span: one request a selector). atStart says lo is where the look begins:
// a selector with data there may have had it before (AtStart). Where an
// impact signal's data begins, for lapilli serve's record by it and
// lapilli verdict's alike.
//
// A series scraped or pushed less often than the history's lookback (five
// minutes, at Prometheus's default) is gone from `count` at most of the
// times it is asked, and may be at all of them. A selector with no data so
// found is asked again over a window of the count's step ending at each
// time (FirstSample), which no sample falls between, whatever the series'
// interval. That asks the server to read the window's samples of every
// series once, which a selector too wide for the server's own
// query.max-samples refuses: the refusal is the selector having no data
// found, as before the second asking, and not an error. What comes back is
// one series, of 1,000 points at most, so the answers stay within
// --max-samples whatever the selector holds.
func FirstSamples(ctx context.Context, h replay.History, expr string, lo, hi time.Time, atStart bool) ([]ledger.SelectorData, error) {
	sels, err := ledger.SelectorsOf(expr)
	if err != nil {
		return nil, err
	}
	out := make([]ledger.SelectorData, 0, len(sels))
	for _, sel := range sels {
		x, err := FirstSample(ctx, h, sel.Sel, lo, hi, atStart)
		if err != nil {
			return nil, err
		}
		x.For, x.Of, x.To = sel.For, sel.Of, hi
		out = append(out, x)
	}
	return out, nil
}

// FirstSample is when one selector first had data in [lo, hi], as
// FirstSamples looks.
func FirstSample(ctx context.Context, h replay.History, sel string, lo, hi time.Time, atStart bool) (ledger.SelectorData, error) {
	x := ledger.SelectorData{Sel: sel}
	if !hi.After(lo) {
		return x, nil
	}
	step := countStep(lo, hi)
	series, err := h.QueryRange(ctx, "count("+sel+")", lo, hi, step)
	if err != nil {
		return x, err
	}
	x.First = earliest(series)
	if x.First.IsZero() {
		// None at any of the times: a series sampled less often than the
		// lookback is gone at each, so ask for the last sample in a window.
		if series, err = h.QueryRange(ctx, "count("+lastOver(sel, step)+")", lo, hi, step); err != nil {
			if ctx.Err() != nil {
				return x, err
			}
		} else {
			x.First = earliest(series)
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
func lastOver(sel string, window time.Duration) string {
	base, mods := splitModifiers(sel)
	return "last_over_time(" + base + "[" + promDuration(window) + "]" + mods + ")"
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

// promDuration is d as PromQL writes one, in whole seconds.
func promDuration(d time.Duration) string {
	return strconv.FormatInt(int64(d/time.Second), 10) + "s"
}
