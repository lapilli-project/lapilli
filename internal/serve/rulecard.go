package serve

import (
	"context"
	"html/template"
	"strconv"
	"time"
)

// A rule page's card, What to do first (docs/design/one-scale.md, "A rule"):
// the rule's week drawn as its row of the overview's sheet is, with the
// change suggested, or with what there is to do without one.

// ruleCard sets v.Fix, the card, and v.Sheet, its days and legend. t are the
// tallies the page is judged by.
func (s *Server) ruleCard(ctx context.Context, l string, v *ruleView, t *tallies, o *owners, teamName string) error {
	a := action{Rule: v.Name, Kind: "tune"}
	held := v.Held
	// Firings nobody wrote an incident for are seen to first: no change to
	// the rule is suggested over them.
	if v.Unrecord == nil {
		a.Longer, a.Noisy = v.Longer, v.Longer == nil
	} else {
		held = nil
	}
	kind := "suggestions"
	if v.Longer == nil {
		kind = "keep_suggestions"
	}
	span, err := s.resultsSpan(ctx, l, kind)
	if err != nil {
		return err
	}
	c := fixCardOf(lookItem{Lines: []action{a}}, held, span)
	if c.Test != nil {
		c.ProposeFor, c.TeamPropose = v.SuggestedFor, v.TeamPropose
	}
	// One waiting is said whichever way the week was tested: only a longer
	// "for" is proposed here, but a keep_firing_for's rule may have one too.
	c.Waiting = v.OpenProposal()
	// A rule may have both: the keep_firing_for is said under the for.
	if v.Unrecord == nil && v.Longer != nil && v.KeepSuggestion != "" {
		c.Others = []action{{Reason: v.KeepSuggestion}}
	}

	// The sheet's week: the last whole one, as the overview draws it, seen
	// from the same team where the rule is that team's.
	replayedFrom, err := s.l.ReplayedFrom(ctx)
	if err != nil {
		return err
	}
	tried, err := s.l.ReplayTried(ctx)
	if err != nil {
		return err
	}
	_, ws := s.weekViews(t, replayedFrom, tried)
	last := ws[len(ws)-2]
	in := sheetIn{from: last.Start, to: ws[len(ws)-1].Start, notReplayed: last.NotReplayed, t: t, o: o, byNothing: v.NotJudged, replayedFrom: replayedFrom, tried: tried}
	if in.cursor, err = s.l.Cursor(ctx); err != nil {
		return err
	}
	if team, ok := o.team(teamName); ok && o.rule[v.Name] == team.ID {
		in.team = &team
	}
	if in.incs, err = s.l.Incidents(ctx, s.l.Midnight(t.weeks[0]), s.now().Add(24*time.Hour), true); err != nil {
		return err
	}
	if in.held, err = s.heldOf(ctx, v); err != nil {
		return err
	}
	cards := []fixCard{c}
	if v.Sheet, err = s.sheet(ctx, l, cards, in); err != nil {
		return err
	}
	c = cards[0]
	// The backtest's firings of another week than the one drawn are a link
	// from its dates.
	if c.Test != nil && c.Week.Numbers {
		rs, err := s.l.Results(ctx, kind, 1)
		if err != nil {
			return err
		}
		if len(rs) > 0 {
			c.TestSpan, c.TestHref = span, s.ruleFirings(v.Name, rs[0].From, rs[0].To)
		}
	}
	now := c.Week.Tracks[0]
	switch {
	case v.Unrecord != nil:
	case c.Test != nil:
		c.Say = changeSays(l, *c.Test)
	default:
		c.Say = weekSays(l, now, in.from.In(s.cfg.Loc).Format("2006-01-02"))
		c.Then = thenOf(l, v, in.held)
	}
	v.Fix = &c
	return nil
}

// heldOf is what the ledger holds of a rule's firings where that isn't what
// the runs replay: of one copied in or a cloud's alarm, what its source's
// copies cover, and nothing of one with no history or not backtested at all.
func (s *Server) heldOf(ctx context.Context, v *ruleView) (*ruleHeld, error) {
	src, since := v.Source, time.Time{}
	if v.Tie != nil {
		src, since = v.Tie.Source, v.Tie.Since
	}
	switch {
	case src != "":
		spans, err := s.l.SpansOf(ctx, src, v.Name)
		if err != nil {
			return nil, err
		}
		h := &ruleHeld{why: "not known"}
		for _, sp := range spans {
			if since.After(sp[0]) {
				sp[0] = since
			}
			if sp[0].Before(sp[1]) {
				h.spans = append(h.spans, sp)
			}
		}
		return h, nil
	case v.Tie != nil:
		return &ruleHeld{why: "not known"}, nil
	case v.Unsupported != "":
		return &ruleHeld{why: "not backtested"}, nil
	}
	return nil, nil
}

// changeSays is a suggestion's change as a sentence, with what a week's
// firings were and would be.
func changeSays(l string, b fixBacktest) template.HTML {
	msg := `A longer "for" cuts a week's firings from %[1]s to %[2]s`
	switch {
	case b.Keep && b.From == "":
		msg = "Setting keep_firing_for cuts a week's firings from %[1]s to %[2]s"
	case b.Keep:
		msg = "A longer keep_firing_for cuts a week's firings from %[1]s to %[2]s"
	case b.From == "":
		msg = `Adding a "for" cuts a week's firings from %[1]s to %[2]s`
	}
	return trBDI(l, msg, template.HTML(`<span class="was">`+strconv.Itoa(b.Before)+`</span>`),
		template.HTML(`<span class="now">`+strconv.Itoa(b.After)+`</span>`))
}

// weekSays says what the rule's week drawn holds, with no change suggested.
func weekSays(l string, t sheetTrack, week string) template.HTML {
	unknown := len(t.Ground.Unread) > 0
	switch {
	case t.N == "–":
		return trBDI(l, "What it fired in the week of %s isn't known", week)
	case t.Firings == 0 && unknown:
		return trBDI(l, "No firing is known in the week of %s: part of it isn't known", week)
	case t.Firings == 0:
		return trBDI(l, "It didn't fire in the week of %s", week)
	case t.Firings == 1 && unknown:
		return trBDI(l, "One firing is known in the week of %s: part of it isn't known", week)
	case unknown:
		return trBDI(l, "%[1]d firings are known in the week of %[2]s: part of it isn't known", t.Firings, week)
	case t.Firings == 1:
		return trBDI(l, "It fired once in the week of %s", week)
	}
	return trBDI(l, "It fired %[1]d times in the week of %[2]s", t.Firings, week)
}

// thenOf is what there is to do about a rule with no change suggested, ""
// where nothing more is to be said than the page says.
func thenOf(l string, v *ruleView, held *ruleHeld) string {
	switch {
	case v.Status == "retire":
		return tr(l, "It is marked to be retired.")
	case v.NotJudged:
		return ""
	case v.Noisy:
		return tr(l, "Look at what fires it, and tune it.")
	case v.Expect != nil && v.Expect.Broken > 0:
		return tr(l, "Tune the rule, or what it is held to.")
	case v.NoRecord:
		return tr(l, "Write incidents down, or mark the firings that were real.")
	case held != nil && held.why == "not backtested":
		return tr(l, "Not backtested: %s", unsupportedText(l, v.Unsupported))
	case v.Firings > v.Unjudged:
		return tr(l, "It isn't called noisy: no change is suggested.")
	}
	return ""
}
