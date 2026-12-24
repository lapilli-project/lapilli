package serve

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// The number and the "for" on a rule's page (docs/design/servequestions.md):
// what lapilli verdict --sweep says of one rule in effect, over the period a
// proposal's backtest takes, judged by what the ledger holds. Worked out
// when asked, shown in the answer to the request, never kept.

// sweepFew is how few incidents about a rule are too few to go by, as
// lapilli verdict --sweep says it.
const sweepFew = 5

// sweepReplaysMost is the most replays a Grafana rule's sweep asked for on a
// page or over MCP takes: as many rules as a backtest through the port
// replays.
const sweepReplaysMost = backtestRules

// sweepTimeout is what a sweep that ran past --timeout, or tryWithin, is
// refused with. A sweep holds the one comparison and the heavy turn, and the
// page that asked has two minutes to answer: it is given what a try is, not
// all of --timeout, which a proposal's backtest has.
const sweepTimeout = "the sweep didn't finish within --timeout (%s at most): nothing is shown of it"

// sweepRule sweeps the rule in effect the ledger calls name, as lapilli
// verdict --sweep does (replay.SweepRule), over the twelve weeks to now less
// --settle, or since the runs began, judged by the ledger's incidents, the
// record around them and people's verdicts. One comparison runs at a time:
// wait says to wait for one running, as a job does; a person, or an agent,
// asking is told to try again.
func (s *Server) sweepRule(ctx context.Context, name string, wait, grid bool) (*verdict.SweepReport, rules.Rule, error) {
	if !s.replaying() {
		return nil, rules.Rule{}, bad("this lapilli serve reads no rules of its own: there is nothing to sweep")
	}
	f, err := s.current(ctx, name, false)
	if err != nil {
		return nil, rules.Rule{}, err
	}
	r := f.rule
	if r.NRQL != nil {
		return nil, rules.Rule{}, bad(notYetSweep)
	}
	if r, err = s.asBacktested(ctx, r); err != nil {
		return nil, rules.Rule{}, err
	}
	if r.Unsupported != "" {
		return nil, rules.Rule{}, bad("it isn't backtested (%s): nothing could be swept", r.Unsupported)
	}
	from, to, err := s.backtestSpan(ctx)
	if err != nil {
		return nil, rules.Rule{}, err
	}
	if !from.Before(to) {
		return nil, rules.Rule{}, bad("no backtest has run yet to sweep it against: try again after the first run")
	}
	if wait {
		s.comparing.Lock()
	} else if !s.comparing.TryLock() {
		return nil, rules.Rule{}, bad("another comparison is running: try again in a minute")
	}
	defer s.comparing.Unlock()
	o, err := s.options(ctx)
	if err != nil {
		return nil, rules.Rule{}, err
	}
	// Replayed as the runs replay the rules in effect, under the name the
	// ledger judges it by.
	one := []rules.Rule{r}
	one[0].Name = f.name
	s.replayedAs().Apply(one)
	bySearch := searched(one[0])
	var longest [][]rules.Rule
	days, flag, h := 0, "", s.h
	if bySearch {
		longest = replay.SweepLongest(one[0], s.cfg.Step)
		if to, err = s.searchedEnd(ctx, f.name, from, to); err != nil {
			return nil, rules.Rule{}, err
		}
		if from, days, flag, err = s.fitSearched(longest, from, to); err != nil {
			return nil, rules.Rule{}, err
		}
		if ctx, err = s.searching(ctx, one[0]); err != nil {
			return nil, rules.Rule{}, err
		}
		if h == nil {
			h = noHistory{}
		}
	}
	incs, o, err := s.judgedAgainst(ctx, from, to, o)
	if err != nil {
		return nil, rules.Rule{}, err
	}
	o.SomeRules = true
	rctx, cancel := context.WithTimeout(s.askedFor(ctx), min(s.cfg.Timeout, tryWithin))
	defer cancel()
	in := verdict.SweepInput{Rule: one[0], Incidents: incs, Options: o, Grid: grid}
	// A Grafana rule's pairs are a replay each: held to as many as a
	// backtest through the port replays, and, out of time, shown as far as
	// they got.
	if one[0].Graph != nil {
		in.MaxPairs, in.Partial = sweepReplaysMost, true
	}
	if bySearch {
		replay.Reserve(rctx, longest, from, to, s.cfg.Step)
	}
	rep, err := replay.SweepRule(rctx, s.withOthers(h), in, s.cfg.Step)
	switch {
	case err == nil:
		if bySearch {
			found := 0
			for _, row := range rep.Rows {
				if row.Now {
					found = row.Chosen.Firings
					if row.Checked != nil {
						found += row.Checked.Firings
					}
				}
			}
			if rep.Searched, err = s.searchedNote(ctx, f.name, from, to, days, flag, found); err != nil {
				return nil, rules.Rule{}, err
			}
		}
		return rep, one[0], nil
	case ctx.Err() != nil:
		return nil, rules.Rule{}, err
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, prom.ErrPastDeadline):
		// Past --timeout or tryWithin, or a turn of --max-rate or a backoff
		// that would end past it.
		return nil, rules.Rule{}, bad(sweepTimeout, verdict.Duration(min(s.cfg.Timeout, tryWithin)))
	}
	// What the history refused, or a Grafana rule's "for" that couldn't
	// be replayed: said, as a rule that isn't replayed is.
	return nil, rules.Rule{}, bad("it couldn't be swept: %s", verdict.Clean(clip(err.Error(), 200)))
}

// sweepView is what a rule's sweep tab shows of a sweep: the front of its
// rows, the rule as it is first.
type sweepView struct {
	From, To  time.Time
	CheckFrom time.Time // when the last 7 days begin, kept apart; zero when none are
	Searched  *verdict.Searched
	// Op is the comparison of the number swept; Own the number the rule has,
	// Lowest and Highest the numbers tried, Others how many besides its own.
	NumberSwept          bool
	Op, Own, Lowest, Max string
	Others               int
	WhyNot               string
	// Cross says the grid is a cross, not every pair.
	Cross bool
	// Numbers are a condition's several numbers, each moved alone; Held what
	// of the condition no sweep moves.
	Numbers []sweepNumberView
	Held    []verdict.SweepHeld
	// Replays is how many replays a Grafana rule's pairs took, GridReplays
	// how many every pair would.
	Replays, GridReplays int
	// LeftOut is how many pairs weren't tried, HeldMore and NumbersMore how
	// many parts and numbers aren't named.
	LeftOut, HeldMore, NumbersMore int
	// About is how many incidents are about the rule on the days chosen on;
	// Few says it is too few to go by.
	About int
	Few   bool
	Rows  []sweepRowView
	// More is how many rows on the front aren't shown.
	More int
	// Keeps are the rule with its own number and "for" and each
	// keep_firing_for tried, shortest first; KeepWhyNot why they weren't, or
	// weren't all, and KeepSaid says it is worth saying (the sweep tried
	// something else too).
	Keeps      []sweepKeepView
	KeepWhyNot string
	KeepSaid   bool
}

// sweepKeepView is a row of the keep_firing_fors: how the rule does with it,
// as a row of the front does.
type sweepKeepView struct {
	Keep         string
	Now          bool
	Firings      int
	Black        int
	NoRecord     int
	About        int
	Caught       int
	Delay        string
	Checked      *verdict.SweepPart
	CheckedDelay string
	Vs           string
}

// sweepNumberView is one of a condition's several numbers: how it reads, and
// what was tried for it.
type sweepNumberView struct {
	Label, Lowest, Max string
	Others             int
	WhyNot             string
}

// sweepRowView is a row of the front.
type sweepRowView struct {
	Number, For  string
	Now          bool
	Firings      int
	Black        int
	NoRecord     int
	About        int
	Caught       int
	Delay        string
	Checked      *verdict.SweepPart
	CheckedDelay string
	Vs           string
	// A row that differs from the rule as it is in its number, its "for",
	// or both, has a button for each: the number and the "for" a person's
	// form would post. NoFor says its "for" is none, which no proposal
	// sets.
	ProposeNumber, ProposeFor, NoFor bool
	// DiffFor says its "for" isn't the rule's, whether or not it can be
	// proposed: the number's button is then "the number" alone.
	DiffFor         bool
	Bound           int
	Value, ForValue string
}

// sweepViewOf is a sweep as the rule's page shows it; r is the rule as it
// is, which gives the number's place in its condition.
func sweepViewOf(rep *verdict.SweepReport, r rules.Rule) *sweepView {
	v := &sweepView{Searched: rep.Searched, From: rep.From, To: rep.To, CheckFrom: rep.CheckFrom, NumberSwept: rep.NumberSwept, Op: rep.Op, WhyNot: rep.WhyNot, Cross: rep.Grid == "cross"}
	b, _, swept := verdict.SweepBound(r)
	if len(rep.Rows) > 0 {
		v.About = rep.Rows[0].Chosen.About
	}
	v.Few = v.About < sweepFew
	v.Held, v.Replays, v.GridReplays = rep.Held, rep.Replays, rep.GridReplays
	v.LeftOut, v.HeldMore, v.NumbersMore = rep.LeftOut, rep.HeldMore, rep.NumbersMore
	for i, n := range rep.Numbers {
		x := sweepNumberView{Label: rep.Label(i, n.Value), WhyNot: n.WhyNot}
		var ns []float64
		for _, row := range rep.Rows {
			if row.Moves == i+1 && !slices.Contains(ns, row.Number) {
				ns = append(ns, row.Number)
			}
		}
		if len(ns) > 0 {
			x.Others, x.Lowest, x.Max = len(ns), verdict.Number(slices.Min(ns)), verdict.Number(slices.Max(ns))
		}
		v.Numbers = append(v.Numbers, x)
	}
	if rep.NumberSwept && len(rep.Numbers) == 0 {
		var ns []float64
		for _, row := range rep.Rows {
			if row.Now {
				v.Own = verdict.Number(row.Number)
			}
			if !slices.Contains(ns, row.Number) {
				ns = append(ns, row.Number)
			}
		}
		if len(ns) > 0 {
			v.Others, v.Lowest, v.Max = len(ns)-1, verdict.Number(slices.Min(ns)), verdict.Number(slices.Max(ns))
		}
	}
	v.KeepWhyNot = rep.KeepWhyNot
	v.KeepSaid = rep.NumberSwept || len(rep.Rows) > 1
	for _, row := range rep.Keeps {
		x := sweepKeepView{Keep: verdict.Duration(row.Keep), Now: row.Now, Firings: row.Chosen.Firings, Black: row.Chosen.Black, NoRecord: row.Chosen.NoRecord,
			About: row.Chosen.About, Caught: row.Chosen.Caught, Delay: "–", Checked: row.Checked, Vs: row.CheckedVsNow}
		if row.Chosen.Delay != nil {
			x.Delay = verdict.Delay(*row.Chosen.Delay)
		}
		if row.Checked != nil && row.Checked.Delay != nil {
			x.CheckedDelay = verdict.Delay(*row.Checked.Delay)
		}
		v.Keeps = append(v.Keeps, x)
	}
	front := rep.Front()
	v.More = 0
	for _, row := range rep.Rows {
		if row.OnFront {
			v.More++
		}
	}
	v.More -= len(front)
	// The rule as it is first, the others as the text has them.
	slices.SortStableFunc(front, func(a, b verdict.SweepRow) int {
		switch {
		case a.Now && !b.Now:
			return -1
		case b.Now && !a.Now:
			return 1
		}
		return 0
	})
	for _, row := range front {
		x := sweepRowView{Number: "–", For: verdict.Duration(row.For), Now: row.Now, Firings: row.Chosen.Firings, Black: row.Chosen.Black,
			NoRecord: row.Chosen.NoRecord, About: row.Chosen.About, Caught: row.Chosen.Caught, Delay: "–", Checked: row.Checked, Vs: row.CheckedVsNow}
		if row.For == 0 {
			x.For = ""
		}
		if row.Chosen.Delay != nil {
			x.Delay = verdict.Delay(*row.Chosen.Delay)
		}
		if row.Checked != nil && row.Checked.Delay != nil {
			x.CheckedDelay = verdict.Delay(*row.Checked.Delay)
		}
		switch {
		case len(rep.Numbers) > 0:
			x.Number = "–"
			if m := rep.Moved(row); m != "" {
				x.Number = m
			}
		case rep.NumberSwept:
			x.Number = verdict.Number(row.Number)
		}
		// A Datadog monitor's change is made in Datadog: no row proposes one.
		if !row.Now && r.Monitor == nil {
			// A "for" of none is no proposal's: the row's number alone is.
			differs := row.For != r.For
			x.ProposeFor, x.NoFor = differs && row.For > 0, differs && row.For <= 0
			x.DiffFor = differs
			switch {
			case row.Moves > 0:
				x.ProposeNumber, x.Bound = true, rep.Numbers[row.Moves-1].Bound
				x.Value = strconv.FormatFloat(row.Number, 'g', -1, 64)
			case swept && rep.NumberSwept && len(rep.Numbers) == 0 && row.Number != b.Value:
				x.ProposeNumber, x.Bound = true, b.At
				x.Value = strconv.FormatFloat(row.Number, 'g', -1, 64)
			}
			if x.ProposeFor {
				x.ForValue = verdict.Duration(row.For)
			}
		}
		v.Rows = append(v.Rows, x)
	}
	return v
}

// postSweep is "Sweep it" on a rule's page: the sweep, shown in the answer,
// on the rule's page as asked for with a GET, the sweep tab.
func (s *Server) postSweep(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	name, ok := strings.CutSuffix(r.PathValue("name"), "/sweep")
	if !ok || name == "" {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	// A team's editor sweeps their team's rules, as they propose for them.
	if err := s.mayProposeHere(ctx, name); err != nil {
		s.oops(w, r, err)
		return
	}
	done, err := s.mayReplay(ctx, s.user(r), false)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	rep, rule, err := s.sweepRule(ctx, name, false, r.PostFormValue("grid") != "")
	done()
	s.refundBusy(s.user(r), false, err)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// The rule's page, the sweep tab, as a GET asks for it, with the sweep
	// shown in it.
	gr := r.Clone(ctx)
	gr.Method, gr.Form, gr.PostForm, gr.Body = http.MethodGet, nil, nil, http.NoBody
	u := *r.URL
	u.Path = "/rules/" + name
	u.RawPath = ""
	q := u.Query()
	q.Set("tab", "sweep")
	u.RawQuery = q.Encode()
	gr.URL, gr.RequestURI = &u, u.RequestURI()
	gr.SetPathValue("name", name)
	tn, err := s.renderTurn(ctx)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	defer tn.give()
	gr = gr.WithContext(context.WithValue(gr.Context(), turnKey{}, tn))
	gr, vr := s.withContext(gr, "rule")
	v, err := s.rule(vr, true)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	v.Sweep = sweepViewOf(rep, rule)
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, gr, "rule", v)
}
