package serve

import (
	"context"
	"fmt"
	"html/template"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// What the board says to do (docs/design/board.md, "What the board says to
// do"): under the board, up to three lines, each a pattern the firings it
// draws make, what it is, and the fix. A pattern is found from the firings
// the board has already read, a rule and a quarter of an hour at a time.

// The kinds of pattern.
const (
	readRun   = "run"
	readPile  = "pile"
	readDaily = "daily"
)

const (
	// readsShown are the patterns shown, readsKept the most found.
	readsShown, readsKept = 3, 6
	// runGap is the longest time between the starts of two quarters of a
	// rule's, for them to be one run; runMin the firings a run needs.
	runGap = 90 * time.Minute
	runMin = 5
	// runSpan is the least a run lasts, its first quarter's start to its
	// last's end: five firings in a quarter of an hour are a burst, not a
	// rule firing again and again.
	runSpan = time.Hour
	// pileWindow is how long a window of the pile-up is; pileSeedGap the
	// most the starts of two windows that read as one differ by.
	pileWindow  = 30 * time.Minute
	pileSeedGap = 2 * ledger.Quarter
	// pileMinRules and pileMinFirings are what a pile-up has at least.
	pileMinRules, pileMinFirings = 3, 5
	// dailyDays is the days of the board a rule fires in the same hour of
	// the clock on, at least, for it to be scheduled.
	dailyDays = 5
)

// readUnit is the firings of one rule in one quarter of an hour, of the
// board's own, and how many of them fired again soon after the last
// resolved.
type readUnit struct {
	Rule       string
	At         time.Time
	N, Refired int
}

// readFound is a pattern.
type readFound struct {
	Kind string
	// Rules are the rules in it, by name; Units its firings, by time.
	Rules   []string
	Units   []readUnit
	Firings int
	// From and To are the span it is said over.
	From, To time.Time
	// RefiredMost says most of a run's firings fired again soon after the
	// last resolved: one alert, on and off.
	RefiredMost bool
	// Days is how many of the board's days a daily one fired on, the
	// fewest of its hours', and Hours the hours of the clock it fired at
	// (Hour the first).
	Days, Hour int
	Hours      []int
}

// rule is the rule a run or a daily pattern is of.
func (f readFound) rule() string {
	if len(f.Rules) == 0 {
		return ""
	}
	return f.Rules[0]
}

type unitKey struct {
	rule string
	at   int64
}

func (u readUnit) key() unitKey { return unitKey{u.Rule, u.At.Unix()} }

// kindOrder breaks the tie between two patterns of the same size.
var kindOrder = map[string]int{readRun: 0, readPile: 1, readDaily: 2}

// mergeUnits sums the units of one rule and quarter, sorted by time, then
// rule: the same whatever order they came in.
func mergeUnits(units []readUnit) []readUnit {
	by := map[unitKey]*readUnit{}
	var out []readUnit
	for _, u := range units {
		if u.N <= 0 {
			continue
		}
		if m := by[u.key()]; m != nil {
			m.N += u.N
			m.Refired += u.Refired
			continue
		}
		c := u
		by[u.key()] = &c
	}
	for _, m := range by {
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b readUnit) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	return out
}

func countUnits(units []readUnit) (n, refired int) {
	for _, u := range units {
		n += u.N
		refired += u.Refired
	}
	return
}

func readRules(units []readUnit) []string {
	rules := make([]string, 0, len(units))
	for _, u := range units {
		rules = append(rules, u.Rule)
	}
	slices.Sort(rules)
	return slices.Compact(rules)
}

// distinct is how many rules two sorted lists of distinct rules hold
// between them.
func distinct(a, b []string) int {
	n, i, j := 0, 0, 0
	for i < len(a) && j < len(b) {
		switch c := strings.Compare(a[i], b[j]); {
		case c < 0:
			i++
		case c > 0:
			j++
		default:
			i, j = i+1, j+1
		}
		n++
	}
	return n + len(a) - i + len(b) - j
}

// findReads finds the patterns the units make over [from, to) and keeps
// the most readsKept of them, the largest first, each a pattern of firings
// no pattern before it holds more than half of. explained is how many
// firings are in the patterns kept. day says which of the board's days a
// time is on, loc is the clock the hours are of, notJudged says a rule is
// judged by nothing (nil: none is).
func findReads(units []readUnit, from, to time.Time, loc *time.Location, day func(time.Time) int64, notJudged func(rule string) bool) (kept []readFound, explained int) {
	units = mergeUnits(units)
	var cands []readFound
	cands = append(cands, findRuns(units)...)
	cands = append(cands, findPiles(units, from, to)...)
	cands = append(cands, findDailies(units, loc, day, notJudged)...)
	first := func(f readFound) time.Time { return f.Units[0].At }
	slices.SortFunc(cands, func(a, b readFound) int {
		switch {
		case a.Firings != b.Firings:
			return b.Firings - a.Firings
		case !first(a).Equal(first(b)):
			return first(a).Compare(first(b))
		case a.Kind != b.Kind:
			return kindOrder[a.Kind] - kindOrder[b.Kind]
		case a.rule() != b.rule():
			return strings.Compare(a.rule(), b.rule())
		}
		return a.Hour - b.Hour
	})
	claimed := map[unitKey]bool{}
	for _, c := range cands {
		if len(kept) == readsKept {
			break
		}
		held := 0
		for _, u := range c.Units {
			if claimed[u.key()] {
				held += u.N
			}
		}
		if held*2 > c.Firings {
			continue
		}
		for _, u := range c.Units {
			if !claimed[u.key()] {
				claimed[u.key()] = true
				explained += u.N
			}
		}
		kept = append(kept, c)
	}
	return kept, explained
}

// findRuns: one rule's quarters, each within runGap of the one before, with
// runMin firings or more.
func findRuns(units []readUnit) []readFound {
	by := map[string][]readUnit{}
	for _, u := range units {
		by[u.Rule] = append(by[u.Rule], u)
	}
	var out []readFound
	for _, rule := range slices.Sorted(maps.Keys(by)) {
		var chain []readUnit
		flush := func() {
			n, refired := countUnits(chain)
			if n >= runMin && chain[len(chain)-1].At.Add(ledger.Quarter).Sub(chain[0].At) >= runSpan {
				out = append(out, readFound{Kind: readRun, Rules: []string{rule}, Units: slices.Clone(chain), Firings: n,
					From: chain[0].At, To: chain[len(chain)-1].At.Add(ledger.Quarter), RefiredMost: refired*2 > n})
			}
			chain = chain[:0]
		}
		for _, u := range by[rule] {
			if len(chain) > 0 && u.At.Sub(chain[len(chain)-1].At) > runGap {
				flush()
			}
			chain = append(chain, u)
		}
		if len(chain) > 0 {
			flush()
		}
	}
	return out
}

// findPiles: windows of pileWindow in which more rules fired than three
// times the usual for one; those that meet or touch are one.
func findPiles(units []readUnit, from, to time.Time) []readFound {
	// The rules of each quarter, sorted and each once, as the units, merged
	// and sorted by time then rule, come.
	at := map[int64][]string{}
	for _, u := range units {
		at[u.At.Unix()] = append(at[u.At.Unix()], u.Rule)
	}
	type window struct {
		start time.Time
		rules int
	}
	var ws []window
	sum := 0
	for q := from; !q.Add(2 * ledger.Quarter).After(to); q = q.Add(ledger.Quarter) {
		n := distinct(at[q.Unix()], at[q.Add(ledger.Quarter).Unix()])
		ws = append(ws, window{q, n})
		sum += n
	}
	// Three times the mean, rounded up, with integers: ceil(3*sum/count).
	threshold := pileMinRules
	if len(ws) > 0 {
		threshold = max(threshold, (3*sum+len(ws)-1)/len(ws))
	}
	var seeds []time.Time
	for _, w := range ws {
		if w.rules >= threshold {
			seeds = append(seeds, w.start)
		}
	}
	var out []readFound
	for i := 0; i < len(seeds); {
		j := i
		for j+1 < len(seeds) && seeds[j+1].Sub(seeds[j]) <= pileSeedGap {
			j++
		}
		start, end := seeds[i], seeds[j].Add(pileWindow)
		i = j + 1
		// The units are in time order: those of [start, end) are one slice.
		lo, _ := slices.BinarySearchFunc(units, start, func(u readUnit, t time.Time) int { return u.At.Compare(t) })
		hi, _ := slices.BinarySearchFunc(units, end, func(u readUnit, t time.Time) int { return u.At.Compare(t) })
		in := units[lo:hi]
		if n, _ := countUnits(in); n >= pileMinFirings && len(readRules(in)) >= threshold {
			// Said over its firings, the first quarter's start to the last's
			// end: a seed window may begin before anything fired in it.
			out = append(out, readFound{Kind: readPile, Rules: readRules(in), Units: slices.Clone(in), Firings: n, From: in[0].At, To: in[len(in)-1].At.Add(ledger.Quarter)})
		}
	}
	return out
}

// findDailies: a rule judged firing in the same hour of the clock on
// dailyDays of the board's days or more.
func findDailies(units []readUnit, loc *time.Location, day func(time.Time) int64, notJudged func(string) bool) []readFound {
	type key struct {
		rule string
		hour int
	}
	by := map[key][]readUnit{}
	for _, u := range units {
		if notJudged != nil && notJudged(u.Rule) {
			continue
		}
		k := key{u.Rule, u.At.In(loc).Hour()}
		by[k] = append(by[k], u)
	}
	keys := make([]key, 0, len(by))
	for k := range by {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		if c := strings.Compare(a.rule, b.rule); c != 0 {
			return c
		}
		return a.hour - b.hour
	})
	// A rule's hours are one pattern: one firing every few hours is one
	// thing to do, not a line for each hour.
	var out []readFound
	for i := 0; i < len(keys); {
		rule := keys[i].rule
		f := readFound{Kind: readDaily, Rules: []string{rule}}
		for ; i < len(keys) && keys[i].rule == rule; i++ {
			us := by[keys[i]]
			days := map[int64]bool{}
			for _, u := range us {
				days[day(u.At)] = true
			}
			if len(days) < dailyDays {
				continue
			}
			if len(f.Hours) == 0 || len(days) < f.Days {
				f.Days = len(days)
			}
			f.Hours = append(f.Hours, keys[i].hour)
			f.Units = append(f.Units, us...)
		}
		if len(f.Hours) == 0 {
			continue
		}
		f.Units = mergeUnits(f.Units)
		f.Firings, _ = countUnits(f.Units)
		f.Hour, f.From, f.To = f.Hours[0], f.Units[0].At, f.Units[len(f.Units)-1].At.Add(ledger.Quarter)
		out = append(out, f)
	}
	return out
}

// hoursWords are the hours of the clock a daily pattern fired at: "02:00",
// "00:00, 03:00, 06:00", the first six and an ellipsis past them.
func hoursWords(hours []int) string {
	var ws []string
	for i, h := range hours {
		if i == 6 {
			ws = append(ws, "…")
			break
		}
		ws = append(ws, fmt.Sprintf("%02d:00", h))
	}
	return strings.Join(ws, ", ")
}

// readLink is what a pattern's line links to; Write says it is for a
// reader who may change things.
type readLink struct {
	Text, Href string
	Write      bool
}

// boardPattern is a pattern as the page says it.
type boardPattern struct {
	N           int
	Kind, Label string
	// Rules are the rules in it, Firings how many firings.
	Rules     []string
	Firings   int
	What, Why template.HTML
	Backtest  template.HTML
	Links     []readLink
}

// Class is the pattern's classes.
func (r boardPattern) Class() string { return "read read-" + strconv.Itoa(r.N) + " " + r.Kind }

// boardReads is what the board says of the patterns, and the cells' marks.
func (s *Server) boardReads(ctx context.Context, l string, v *boardView, rows []ledger.QuarterFirings, in func(string) bool, near []ledger.Incident,
	t *tallies) error {
	table, err := s.l.RuleTable(ctx)
	if err != nil {
		return err
	}
	var units []readUnit
	for _, r := range rows {
		if r.Excused || r.At.Before(v.From) || !r.At.Before(v.To) {
			continue
		}
		name := table[r.Rule].Name
		if in != nil && !in(name) {
			continue
		}
		units = append(units, readUnit{Rule: name, At: r.At, N: r.N, Refired: r.Refired})
	}
	loc := s.cfg.Loc
	found, explained := findReads(units, v.From, v.To, loc, s.l.Day, t.o.NotJudged)
	if len(found) == 0 {
		return nil
	}
	sugg, err := s.lastWeeksSuggestions(ctx, t)
	if err != nil {
		return err
	}
	keep, err := s.lastWeeksKeeps(ctx, t)
	if err != nil {
		return err
	}
	d0 := s.l.Day(v.From)
	markCells(found, func(at time.Time) *boardCell {
		di := int(s.l.Day(at) - d0)
		if di < 0 || di >= boardDays {
			return nil
		}
		return &v.Days[di].Cells[at.In(loc).Hour()]
	})
	for i, f := range found {
		k := i + 1
		r := s.sayRead(l, f, k, near, sugg, keep, t.o)
		if k <= readsShown {
			v.Reads = append(v.Reads, r)
		} else {
			v.ReadsRest = append(v.ReadsRest, r)
		}
	}
	v.Explained = explained
	v.ReadsLead = tr(l, "Of %[1]d firings, %[2]d are in these patterns.", v.Firings, explained)
	if n := len(v.ReadsRest); n > 0 {
		v.ReadsMore = trCount(l, n, 0, "Show 1 more pattern", "Show %d more patterns", n)
	}
	return nil
}

// markCells marks the hours of each pattern found, numbered from 1, in the
// cells cell gives (nil for none): each hour with its numbers, and the
// first hour of each shown pattern with its pin, or, where another's pin is
// there, the first after it that has none.
func markCells(found []readFound, cell func(time.Time) *boardCell) {
	for i, f := range found {
		k := i + 1
		pinned := k > readsShown
		for _, u := range f.Units {
			c := cell(u.At)
			if c == nil {
				continue
			}
			if !slices.Contains(c.Reads, k) {
				c.Reads = append(c.Reads, k)
			}
			if !pinned && c.Pin == 0 {
				c.Pin, pinned = k, true
			}
		}
	}
}

// lastWeeksSuggestions are the longer fors the digest worked out for the
// week before this one, as suggestionsIn keeps them; none if what it keeps
// is of another week, as when the digest hasn't run since: a pattern says
// "last week's backtest" of last week's alone.
func (s *Server) lastWeeksSuggestions(ctx context.Context, t *tallies) ([]verdict.Suggestion, error) {
	return s.lastWeeksOf(ctx, "suggestions", t)
}

// lastWeeksKeeps are lastWeeksSuggestions of the keep_firing_fors.
func (s *Server) lastWeeksKeeps(ctx context.Context, t *tallies) ([]verdict.Suggestion, error) {
	return s.lastWeeksOf(ctx, "keep_suggestions", t)
}

func (s *Server) lastWeeksOf(ctx context.Context, kind string, t *tallies) ([]verdict.Suggestion, error) {
	rs, err := s.l.Results(ctx, kind, 1)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	if !rs[0].From.Equal(s.l.Midnight(ledger.Week(s.l.Day(s.now())) - 7)) {
		return nil, nil
	}
	return s.suggestionsKindIn(ctx, kind, t)
}

// clockWords is a span in words: the weekday and the time it begins, to the
// time it ends, with its weekday only where that is another day.
func clockWords(l string, loc *time.Location, a, b time.Time) (string, string) {
	a, b = a.In(loc), b.In(loc)
	from := weekdayShort(l, a.Weekday()) + " " + a.Format("15:04")
	to := b.Format("15:04")
	y1, m1, d1 := a.Date()
	y2, m2, d2 := b.Date()
	if y1 != y2 || m1 != m2 || d1 != d2 {
		to = weekdayShort(l, b.Weekday()) + " " + to
	}
	return from, to
}

// sayRead is a pattern as its line says it, and what it links to.
func (s *Server) sayRead(l string, f readFound, k int, near []ledger.Incident, sugg, keep []verdict.Suggestion, opt verdict.Options) boardPattern {
	loc := s.cfg.Loc
	r := boardPattern{N: k, Kind: f.Kind, Rules: f.Rules, Firings: f.Firings}
	from, to := clockWords(l, loc, f.From, f.To)
	firings := func(q url.Values) string {
		q.Set("from", askTime(f.From, loc))
		q.Set("to", askTime(f.To, loc))
		return "/firings?" + q.Encode()
	}
	rule := f.rule()
	ruleLink := readLink{Text: tr(l, "The rule"), Href: "/rules/" + url.PathEscape(rule)}
	switch f.Kind {
	case readRun:
		r.Label = tr(l, "The same rule, again and again")
		r.What = trBDI(l, "%[1]s fired %[2]d times, %[3]s to %[4]s.", rule, f.Firings, from, to)
		if f.RefiredMost {
			r.Why = trBDI(l, "Most fired again soon after the last resolved: one problem, on and off. Fix what fires it; until then, %s holds it as one alert.", asCode("keep_firing_for"))
		} else {
			r.Why = trBDI(l, "One cause, firing on and on. Fix what fires it; until then, group its alerts into one notification (%s).", asCode("group_by"))
		}
		r.Links = []readLink{{Text: tr(l, "Its firings"), Href: firings(url.Values{"rule": {rule}})}, ruleLink}
	case readPile:
		r.Label = tr(l, "Many rules at once")
		// The incident it was during: of those on the board, any team's,
		// so that it never says none was written down when one was, the
		// one it overlaps most, the first of two alike.
		var inc *ledger.Incident
		var most time.Duration
		for i, x := range near {
			a, b := maxTime(x.Start, f.From), minTime(boardEnd(x, opt), f.To)
			if over := b.Sub(a); over > 0 && (inc == nil || over > most || over == most && x.Start.Before(inc.Start)) {
				inc, most = &near[i], over
			}
		}
		if inc != nil {
			x := shown(l, *inc)
			name := x.ID
			if x.Title != "" {
				name += " " + x.Title
			}
			r.What = trBDI(l, "During %[1]s, %[2]d rules fired %[3]d times, %[4]s to %[5]s.", name, len(f.Rules), f.Firings, from, to)
			r.Why = trBDI(l, "One incident, %[1]d alerts. Send it as one: group these rules' alerts (%[2]s), or let the rule nearest the cause inhibit the rest (%[3]s).",
				f.Firings, asCode("group_by"), asCode("inhibit_rules"))
			r.Links = []readLink{{Text: tr(l, "The incident"), Href: "/incidents/" + url.PathEscape(inc.ID)}, {Text: tr(l, "Their firings"), Href: firings(url.Values{})}}
		} else {
			r.What = trBDI(l, "%[1]d rules fired %[2]d times, %[3]s to %[4]s.", len(f.Rules), f.Firings, from, to)
			r.Why = trBDI(l, "Together, as one problem's alerts do, and no incident is written down then. If it was one, write it down; if not, group these rules' alerts into one notification (%s).",
				asCode("group_by"))
			q := url.Values{"add": {"1"}, "start": {f.From.In(loc).Format(localTime)}, "end": {f.To.In(loc).Format(localTime)}}
			r.Links = []readLink{{Text: tr(l, "Their firings"), Href: firings(url.Values{})},
				{Text: tr(l, "Write it down as an incident"), Href: "/incidents?" + q.Encode() + "#add", Write: true}}
		}
	case readDaily:
		r.Label = tr(l, "Every day at the same hour")
		r.What = trBDI(l, "%[1]s fired at %[2]s on %[3]d of the 7 days.", rule, hoursWords(f.Hours), f.Days)
		r.Why = trBDI(l, "At a set hour, as a scheduled job or a check that alerts get through fires. If it is a check, leave it out of judging (%[1]s); if a job, put a quiet window over that hour.",
			asCode("judged: false"))
		r.Links = []readLink{ruleLink, {Text: tr(l, "Add a quiet window"), Href: "/windows?" + url.Values{"for_rule": {rule}, "add": {"1"}}.Encode() + "#add", Write: true}}
	}
	// What last week's backtest says of the rule of it that fired most, if
	// it has one: for a run mostly refired, a keep_firing_for, and else a
	// longer for.
	mostOf := func(ss []verdict.Suggestion) *verdict.Suggestion {
		var best *verdict.Suggestion
		most := 0
		for i := range ss {
			sg := &ss[i]
			n := 0
			for _, u := range f.Units {
				if u.Rule == sg.Rule {
					n += u.N
				}
			}
			if n > 0 && (best == nil || n > most || n == most && sg.Rule < best.Rule) {
				best, most = sg, n
			}
		}
		return best
	}
	if f.Kind == readRun && f.RefiredMost {
		if best := mostOf(keep); best != nil {
			if best.Incidents > 0 {
				r.Backtest = trBDI(l, "Last week's backtest: %[1]s with keep_firing_for %[2]s → %[3]s fired %[4]d → %[5]d, still catching %[6]d.",
					best.Rule, verdict.Duration(best.KeepFiringFor), verdict.Duration(best.NewKeepFiringFor), best.Before.Firings, best.After.Firings, best.Incidents)
			} else {
				r.Backtest = trBDI(l, "Last week's backtest: %[1]s with keep_firing_for %[2]s → %[3]s fired %[4]d → %[5]d; it caught no incident then, so what this would miss isn't known.",
					best.Rule, verdict.Duration(best.KeepFiringFor), verdict.Duration(best.NewKeepFiringFor), best.Before.Firings, best.After.Firings)
			}
			return r
		}
	}
	if best := mostOf(sugg); best != nil {
		if best.Incidents > 0 {
			r.Backtest = trBDI(l, "Last week's backtest: %[1]s with for %[2]s → %[3]s fired %[4]d → %[5]d, still catching %[6]d.",
				best.Rule, verdict.Duration(best.For), verdict.Duration(best.NewFor), best.Before.Firings, best.After.Firings, best.Incidents)
		} else {
			r.Backtest = trBDI(l, "Last week's backtest: %[1]s with for %[2]s → %[3]s fired %[4]d → %[5]d; it caught no incident then, so what this would miss isn't known.",
				best.Rule, verdict.Duration(best.For), verdict.Duration(best.NewFor), best.Before.Firings, best.After.Firings)
		}
	}
	return r
}
