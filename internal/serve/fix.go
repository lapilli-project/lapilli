package serve

import (
	"context"
	"net/url"
	"slices"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// What to fix first (docs/design/fix-first.md): an item of What to look at
// as a card, on the overview and on a rule's page. The items, their order
// and their words are the list's; a card draws them.

// stonesMost is the most stones a card's heap draws: past it, a stone is
// several firings.
const stonesMost = 60

// heapStone is a stone of a card's heap: Gone would not have fired, New
// would fire anew.
type heapStone struct {
	Gone, New bool
}

// stoneHeap is a stone for each of before firings, all but after of them
// gone, those kept spread among them; Per is how many firings a stone is.
func stoneHeap(before, after int) (out []heapStone, per int) {
	if before <= 0 {
		return nil, 1
	}
	per = (before + stonesMost - 1) / stonesMost
	n := (before + per - 1) / per
	keep := min(n, (max(after, 0)+per-1)/per)
	out = make([]heapStone, n)
	for i := range out {
		out[i] = heapStone{Gone: (i+1)*keep/n == i*keep/n}
	}
	return out, per
}

// grownHeap is stoneHeap of a change that brings more firings: a stone for
// each of after, those past before marked new. With no more it is
// stoneHeap.
func grownHeap(before, after int) (out []heapStone, per int) {
	if after <= before {
		return stoneHeap(before, after)
	}
	per = (after + stonesMost - 1) / stonesMost
	n := (after + per - 1) / per
	was := (max(before, 0) + per - 1) / per
	out = make([]heapStone, n)
	for i := range out {
		out[i] = heapStone{New: i >= was}
	}
	return out, per
}

// fixBacktest is what a card says of a suggestion's backtest.
type fixBacktest struct {
	// Keep says it is of a keep_firing_for, else of a longer "for"; From
	// and To are what it was and would be, "" for none.
	Keep          bool
	From, To      string
	Before, After int
	Span          string
	Incidents     int
	// Later is the most any of them would be caught later, "" for no later.
	Later string
	// sugg is the suggestion it is of.
	sugg *verdict.Suggestion
}

// Line is the rule file's line with v, "" with none.
func (b fixBacktest) Line(v string) string {
	switch {
	case v == "":
		return ""
	case b.Keep:
		return "keep_firing_for: " + v
	}
	return "for: " + v
}

func fixTestOf(x *verdict.Suggestion, keep bool, span string) *fixBacktest {
	b := &fixBacktest{Keep: keep, From: durationOrNone(x.For), To: durationOrNone(x.NewFor),
		Before: x.Before.Firings, After: x.After.Firings, Span: span, Incidents: x.Incidents, sugg: x}
	if keep {
		b.From, b.To = durationOrNone(x.KeepFiringFor), durationOrNone(x.NewKeepFiringFor)
	}
	if later := x.Later.Round(time.Second); x.Incidents > 0 && later > 0 {
		b.Later = verdict.Duration(later)
	}
	return b
}

func durationOrNone(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return verdict.Duration(d)
}

// fixCard is one card.
type fixCard struct {
	// N is its place, from 0; Name and Href head it, on the overview.
	N          int
	Name, Href string
	// Rule is the rule it is of, "" for an item of none.
	Rule string
	// Lead is the line it speaks for; Others, the item's other lines.
	Lead   action
	Others []action
	Test   *fixBacktest
	// Stones is its heap, Per how many firings each is.
	// StonesHref is where those firings are, "" for nowhere to say.
	Stones     []heapStone
	Per        int
	StonesHref string
	// Form is the line whose task it makes, Off the one whose control is
	// disabled, Tasks those the item's lines have open.
	Form, Off *action
	Tasks     []action
	// ProposeFor is the longer "for" it proposes; Waiting, the rule's
	// proposal not yet finished with, which is the one at a time.
	ProposeFor string
	Waiting    int64
	// TeamPropose says the reader, an editor of its team alone, may propose
	// it (bounds.go).
	TeamPropose bool
	// Week is its row of the overview's sheet; nil on a rule's page.
	Week *sheetWeek
	// FirstPropose and FirstWaiting say it is the first card that may say
	// why its proposal is off: to a reader who may propose none, and for a
	// proposal waiting.
	FirstPropose, FirstWaiting bool
}

// fixDraw is a card drawn on a page: the overview's, or a rule's (OnRule).
type fixDraw struct {
	P      page
	C      fixCard
	OnRule bool
	// TaskOffAll says the page says once, under the list, why no task may
	// be made.
	TaskOffAll bool
}

// Filled says the card's main button is the filled one: the first card's,
// and, on a rule's page, a proposal to make.
func (d fixDraw) Filled() bool {
	if d.OnRule {
		return d.C.ProposeFor != "" && d.C.Waiting == 0 && !d.ReadOnly()
	}
	return d.C.N == 0
}

// ReadOnly says the reader may propose no change to its rule.
func (d fixDraw) ReadOnly() bool { return d.P.Status.ReadOnly && !d.C.TeamPropose }

// SaysPropose says this card says why its proposal is off; the rest point
// at it.
func (d fixDraw) SaysPropose() bool {
	if d.OnRule {
		return true
	}
	if d.ReadOnly() {
		return d.C.FirstPropose
	}
	return d.C.FirstWaiting
}

func drawFix(p page, c fixCard, taskOffAll bool) fixDraw {
	return fixDraw{P: p, C: c, TaskOffAll: taskOffAll}
}

// fixCardOf is an item as a card: it speaks for the line with a backtest,
// else, with keep, a keep_firing_for for the rule, the line that calls it
// noisy, which it is what to do about; else the first.
func fixCardOf(item lookItem, keep *verdict.Suggestion, span string) fixCard {
	k := slices.IndexFunc(item.Lines, func(a action) bool { return a.Longer != nil })
	if k < 0 && keep != nil {
		k = slices.IndexFunc(item.Lines, func(a action) bool { return a.Noisy })
	}
	k = max(k, 0)
	a := item.Lines[k]
	c := fixCard{Lead: a, Href: a.Href, Name: cmpOr(a.Name, cmpOr(a.Rule, a.Text)), Form: item.Form(), Off: item.Off()}
	if a.Goal == "" {
		c.Rule = a.Rule
	}
	if item.Rule != "" {
		c.Rule, c.Name, c.Href = item.Rule, item.Rule, "/rules/"+url.PathEscape(item.Rule)
	}
	seen := map[int64]bool{}
	for i, x := range item.Lines {
		if i != k {
			c.Others = append(c.Others, x)
		}
		if x.Task != 0 && !seen[x.Task] {
			seen[x.Task] = true
			c.Tasks = append(c.Tasks, x)
		}
	}
	switch {
	case a.Longer != nil:
		c.Test = fixTestOf(a.Longer, false, span)
		c.ProposeFor = c.Test.To
	case keep != nil && a.Noisy:
		c.Test = fixTestOf(keep, true, span)
	}
	if c.Test != nil {
		c.Stones, c.Per = stoneHeap(c.Test.Before, c.Test.After)
	} else {
		c.Stones, c.Per = stoneHeap(a.Count, a.Count)
	}
	return c
}

// linkStones links each card's stones to the firings they are: over the week
// of the digest's results of kind for a backtest's, else where the line that
// counts them says; a card with neither has no link.
func (s *Server) linkStones(ctx context.Context, cards []fixCard, kind string) error {
	rs, err := s.l.Results(ctx, kind, 1)
	if err != nil {
		return err
	}
	for i := range cards {
		c := &cards[i]
		switch {
		case c.Rule == "":
		case c.Test == nil:
			c.StonesHref = c.Lead.CountHref
		case len(rs) > 0:
			c.StonesHref = s.ruleFirings(c.Rule, rs[0].From, rs[0].To)
		}
	}
	return nil
}

// ruleFirings is the page of a rule's firings of [from, to).
func (s *Server) ruleFirings(rule string, from, to time.Time) string {
	q := url.Values{"rule": {rule}, "from": {askTime(from, s.cfg.Loc)}, "to": {askTime(to, s.cfg.Loc)}}
	return "/firings?" + q.Encode()
}

// fixCards are the items that lead, as cards. waits are the proposals not
// yet finished with, by rule.
func fixCards(l string, items []lookItem, lines []ruleLine, span string, waits map[string]int64) []fixCard {
	keeps := map[string]*verdict.Suggestion{}
	for _, x := range lines {
		if x.Held != nil {
			keeps[x.Name] = x.Held
		}
	}
	var out []fixCard
	proposes, waiting := false, false
	for i, it := range items {
		c := fixCardOf(it, keeps[it.Lines[0].Rule], span)
		c.N = i
		if c.ProposeFor != "" {
			c.Waiting = waits[c.Rule]
			if c.Waiting != 0 {
				// The sheet says no reason beside one waiting: the link
				// to it is its button.
				c.FirstWaiting, waiting = !waiting, true
			} else {
				c.FirstPropose, proposes = !proposes, true
			}
		}
		out = append(out, c)
	}
	return out
}

// resultsSpan is the week the digest's results of a kind were worked out
// over, as a card says it; "" with none.
func (s *Server) resultsSpan(ctx context.Context, l, kind string) (string, error) {
	rs, err := s.l.Results(ctx, kind, 1)
	if err != nil || len(rs) == 0 {
		return "", err
	}
	return tr(l, "backtest %s → %s", rs[0].From.In(s.cfg.Loc).Format("01-02"), rs[0].To.In(s.cfg.Loc).Format("01-02")), nil
}

// unfinished is each rule's proposal not yet finished with, kept until the
// ledger changes.
func (s *Server) unfinished(ctx context.Context) (map[string]int64, error) {
	gen := s.l.Gen()
	s.wait.Lock()
	if s.wait.byRule != nil && s.wait.byRuleGen == gen {
		m := s.wait.byRule
		s.wait.Unlock()
		return m, nil
	}
	s.wait.Unlock()
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{States: ledger.Unfinished(), Limit: 1000})
	if err != nil {
		return nil, err
	}
	m := map[string]int64{}
	for _, p := range ps {
		m[p.Rule] = p.ID
	}
	s.wait.Lock()
	s.wait.byRule, s.wait.byRuleGen = m, gen
	s.wait.Unlock()
	return m, nil
}

// afterChange is a measured change to a rule: its firings a week before it,
// as predicted (scaled as its state is judged by), and as they came.
type afterChange struct {
	Rule, State, Class      string
	Before, Predicted, Real int
	// The bars' widths, of 100.
	BeforeW, PredictedW, RealW int
}

// afterShown is how many measured changes the overview says.
const afterShown = 3

// afterChanges are the latest measured changes, of the team's rules when
// one is picked.
func (s *Server) afterChanges(l string, o *owners, team *ledger.Team, out *outcomes) []afterChange {
	var as []afterChange
	for _, x := range out.Effect.Changes {
		if x.State != "as-predicted" && x.State != "otherwise" || x.PredAfter < 0 || team != nil && o.rule[x.Rule] != team.ID {
			continue
		}
		row := s.outcomeRow(l, x)
		a := afterChange{Rule: x.Rule, State: row.StateText, Class: row.Class, Predicted: int(x.want() + .5),
			Before: int(rate(x.Before.Firings, x.BeforeFrom, x.At) + .5), Real: int(rate(x.After.Firings, x.At, x.AfterTo) + .5)}
		most := max(a.Before, a.Predicted, a.Real, 1)
		width := func(n int) int {
			if n == 0 {
				return 0
			}
			return max(2, n*100/most)
		}
		a.BeforeW, a.PredictedW, a.RealW = width(a.Before), width(a.Predicted), width(a.Real)
		if as = append(as, a); len(as) == afterShown {
			break
		}
	}
	return as
}

func drawRuleFix(p page, c *fixCard) fixDraw { return fixDraw{P: p, C: *c, OnRule: true} }

// ruleFix is a rule page's first card: the overview's, of the rule's
// suggestions, the longer "for" first. Its proposal is what the page's
// forms propose.
func (s *Server) ruleFix(ctx context.Context, l string, v *ruleView) error {
	if v.Unrecord != nil || v.Longer == nil && v.Held == nil {
		return nil
	}
	a := action{Rule: v.Name, Kind: "tune", Longer: v.Longer, Noisy: v.Longer == nil}
	kind := "suggestions"
	if v.Longer == nil {
		kind = "keep_suggestions"
	}
	span, err := s.resultsSpan(ctx, l, kind)
	if err != nil {
		return err
	}
	cards := []fixCard{fixCardOf(lookItem{Lines: []action{a}}, v.Held, span)}
	if err := s.linkStones(ctx, cards, kind); err != nil {
		return err
	}
	c := cards[0]
	c.ProposeFor, c.TeamPropose = v.SuggestedFor, v.TeamPropose
	if c.ProposeFor != "" {
		c.Waiting = v.OpenProposal()
	}
	// A rule may have both: the keep_firing_for is said under the for.
	if v.Longer != nil && v.KeepSuggestion != "" {
		c.Others = []action{{Reason: v.KeepSuggestion}}
	}
	v.Fix = &c
	return nil
}

// FixProposes says the first card has a proposal the reader may make: the
// page's own actions then stand behind Other actions.
func (v ruleView) FixProposes(readOnly bool) bool {
	return (!readOnly || v.TeamPropose) && v.Fix != nil && v.Fix.ProposeFor != "" && v.Fix.Waiting == 0
}
