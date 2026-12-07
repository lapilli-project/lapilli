package verdict

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"lapilli.dev/internal/rules"
)

// Unreplayed is a rule that couldn't be replayed, and why: in the JSON of
// a report, and of a comparison, so that a rule left out is seen without
// reading every rule.
type Unreplayed struct {
	Rule string `json:"rule"`
	// Side is, in a comparison, the set of rules it is in: before (those in
	// place) or after (those proposed); none for a rule alike in both,
	// replayed once for both.
	Side   string `json:"side,omitempty"`
	Reason string `json:"reason"`
	// Failed says its replay failed, for a reason of the run: the history
	// couldn't be read (rules.HistoryUnread: not reached, not let in,
	// turned away), or the time ran out. Another run may replay it; the
	// report is of the other rules. A rule not Failed can't be replayed by
	// any run as it is (a CloudWatch metric alarm, a rule paused, a query
	// the history refused as written).
	Failed bool `json:"failed"`
}

// UnreplayedRules are the rules of the report that couldn't be replayed,
// those whose replay failed first.
func (r *Report) UnreplayedRules() []Unreplayed {
	return failedFirst(unreplayed(r, ""))
}

// UnreplayedRules are the rules of the comparison that couldn't be
// replayed, those whose replay failed first: a rule changed, before and
// after; one alike in both, replayed once for both, once.
func (c *Comparison) UnreplayedRules() []Unreplayed {
	changed := map[string]bool{}
	for _, rc := range c.Rules {
		changed[rc.Rule] = true
	}
	var out []Unreplayed
	for _, u := range unreplayed(c.Before, "before") {
		if !changed[u.Rule] {
			u.Side = ""
		}
		out = append(out, u)
	}
	for _, u := range unreplayed(c.After, "after") {
		if changed[u.Rule] {
			out = append(out, u)
		}
	}
	return failedFirst(out)
}

func unreplayed(r *Report, side string) []Unreplayed {
	if r == nil {
		return nil
	}
	var out []Unreplayed
	for _, rr := range r.Rules {
		if rr.Unsupported != "" && !rr.Recorded() {
			out = append(out, Unreplayed{Rule: rr.Rule, Side: side, Reason: rr.Unsupported, Failed: rules.ReplayFailed(rr.Unsupported)})
		}
	}
	return out
}

// failedFirst puts those whose replay failed first, each by name, a rule
// before as it was before as it is after.
func failedFirst(us []Unreplayed) []Unreplayed {
	out := slices.Clone(us)
	side := map[string]int{"": 0, "before": 1, "after": 2}
	slices.SortStableFunc(out, func(a, b Unreplayed) int {
		switch {
		case a.Failed != b.Failed && a.Failed:
			return -1
		case a.Failed != b.Failed:
			return 1
		case a.Rule != b.Rule:
			return strings.Compare(a.Rule, b.Rule)
		}
		return side[a.Side] - side[b.Side]
	})
	return out
}

// shownFirst is how many rules whose replay failed are named at the top,
// and maxReason how many bytes of why each is said there.
const (
	shownFirst = 10
	maxReason  = 400
)

// partial writes, at the top, the rules whose replay failed, us as a run
// that replayed them gives them (Report.Unreplayed): what follows leaves
// them out, and a long report shouldn't hide that at its foot. Ten rules
// are named at most, a line a side in a comparison, and the rest counted.
// of is how many rules there are, 0 to leave it unsaid; below says the
// rest are listed at the foot too, as a report lists every rule it
// couldn't replay.
func partial(w io.Writer, us []Unreplayed, of int, below bool) {
	partialIn(w, english, us, of, below)
}

// partialIn is partial said by say.
func partialIn(w io.Writer, say Say, us []Unreplayed, of int, below bool) {
	var failed []Unreplayed
	var names []string
	for _, u := range us {
		if u.Failed {
			failed = append(failed, u)
			if !slices.Contains(names, u.Rule) {
				names = append(names, u.Rule)
			}
		}
	}
	if len(failed) == 0 {
		return
	}
	one := len(names) == 1
	switch {
	case of > 0 && one && of == 1:
		fmt.Fprintln(w, say("! %d of %d rule couldn't be replayed, and is left out of what follows:", len(names), of))
	case of > 0 && one:
		fmt.Fprintln(w, say("! %d of %d rules couldn't be replayed, and is left out of what follows:", len(names), of))
	case of > 0 && of == 1:
		fmt.Fprintln(w, say("! %d of %d rule couldn't be replayed, and are left out of what follows:", len(names), of))
	case of > 0:
		fmt.Fprintln(w, say("! %d of %d rules couldn't be replayed, and are left out of what follows:", len(names), of))
	case one:
		fmt.Fprintln(w, say("! %d rule couldn't be replayed, and is left out of what follows:", len(names)))
	default:
		fmt.Fprintln(w, say("! %d rules couldn't be replayed, and are left out of what follows:", len(names)))
	}
	shown := shownAtTop(us)
	// Rules whose reason reads alike share a line, in the order the first
	// of them came.
	type group struct {
		names  []string
		reason string
	}
	var groups []group
	for _, u := range failed {
		if !slices.Contains(shown, u.Rule) {
			continue
		}
		name := Clean(u.Rule)
		if u.Side != "" {
			name += " (" + u.Side + ")"
		}
		// Cut once what doesn't show is shown, as \u{...}: so is the line
		// as long as it is written.
		reason := cut(Clean(u.Reason), maxReason)
		i := slices.IndexFunc(groups, func(g group) bool { return g.reason == reason })
		if i < 0 {
			groups = append(groups, group{reason: reason})
			i = len(groups) - 1
		}
		groups[i].names = append(groups[i].names, name)
	}
	for _, g := range groups {
		fmt.Fprintf(w, "  %s: %s\n", strings.Join(g.names, ", "), g.reason)
	}
	if more := len(names) - len(shown); more > 0 && below {
		fmt.Fprintln(w, say("  and %d more, listed below", more))
	} else if more > 0 {
		fmt.Fprintln(w, say("  and %d more, all in --json", more))
	}
}

// shownAtTop are the names of the rules partial names at the top, of the
// unreplayed us: those whose replay failed, ten of them at most (shownFirst),
// in the order they come.
func shownAtTop(us []Unreplayed) []string {
	var names []string
	for _, u := range us {
		if u.Failed && !slices.Contains(names, u.Rule) {
			names = append(names, u.Rule)
		}
	}
	return names[:min(len(names), shownFirst)]
}

// plural is n and its noun, one when n is 1, as "1 rule" or "2 rules".
func plural(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, noun(n, one, many))
}

// noun is one when n is 1, and many else: the word of a count said before it.
func noun(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// cut is s cut to n bytes at most, "…" included, at the start of a rune,
// and said to be cut.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n = max(n-len("…"), 0)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
