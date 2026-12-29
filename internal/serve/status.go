package serve

import (
	"slices"
	"strings"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The overview's first block (docs/design/fix-first.md, "Status cards"): a
// sentence, and a card for each of the last whole week's main tiles and one
// for the backtest's own health. What Lapilli can't judge is never green.

// The states a card is in; "" has none, and isn't counted.
const (
	stateOK      = "ok"
	stateWarn    = "warn"
	stateBad     = "bad"
	stateUnknown = "unknown"
)

// statusCard is a tile with its state, said in a word with its sign.
type statusCard struct {
	Tile        tile
	State, Sign string
	Word        string
	// Line is what the card adds under the tile's own.
	Line string
	// Said says the word is shown, not read out alone: it says more than
	// the sign does.
	Said bool
	// OfRead says the tile's line under its number is read out alone: the
	// band has no room for what the label already says.
	OfRead bool
	// Missed are, of the card of incidents missed, those it names, and More
	// how many more there are.
	Missed []missedLine
	More   int
}

type weekStatus struct {
	State, Sign, Say string
	Cards            []statusCard
	// Missed are the incidents the sentence counts, the latest first, and
	// MissedMore how many more there are.
	Missed     []missedLine
	MissedMore int
	// Precision is the tile whose basis is said over the cards.
	Precision *tile
}

// missedLine is an incident no alert caught, under the sentence.
type missedLine struct{ ID, Title, At string }

// missedNamed is how many the overview names.
const missedNamed = 3

// missedLines are the incidents the sentence counts: those of missed that
// began in the week, and the board's, whenever they began.
func (s *Server) missedLines(l string, missed []ledger.Incident, week int64, board []ledger.Incident) ([]missedLine, int) {
	in := slices.Clone(board)
	for _, x := range missed {
		if ledger.Week(s.l.Day(x.Start)) == week && !slices.ContainsFunc(in, func(y ledger.Incident) bool { return y.ID == x.ID }) {
			in = append(in, x)
		}
	}
	slices.SortStableFunc(in, func(a, b ledger.Incident) int { return b.Start.Compare(a.Start) })
	var out []missedLine
	for _, x := range in[:min(len(in), missedNamed)] {
		x = shown(l, x)
		out = append(out, missedLine{ID: x.ID, Title: x.Title, At: x.Start.In(s.cfg.Loc).Format("01-02 15:04")})
	}
	return out, len(in) - len(out)
}

// missedState is of the incidents missed: bad with one in the week or in
// the board's seven days; with no record, or a week not all backtested,
// not known; warn when only noisy rules caught one.
func missedState(w *weekView, board int) string {
	switch {
	case w.Missed > 0 || board > 0:
		return stateBad
	case w.NoRecord || !w.Kept || w.NotReplayed || w.Unreplayed > 0:
		return stateUnknown
	case w.NoisyOnly > 0:
		return stateWarn
	}
	return stateOK
}

// precisionState is of the week's precision against the noisy line.
func precisionState(w *weekView, noisy float64) string {
	p, ok := w.precision()
	switch {
	case !ok:
		return stateUnknown
	case p < noisy:
		return stateWarn
	}
	return stateOK
}

// countState is of a count that is fine at none; known says it is one.
func countState(n int, known bool) string {
	switch {
	case !known:
		return stateUnknown
	case n > 0:
		return stateWarn
	}
	return stateOK
}

// backtestHealth is what the runs that backtest the rules say of themselves.
type backtestHealth struct {
	Run        *ledger.Run
	Failed, Of int
	Behind     bool
	// None says backtesting was tried and no rule has been.
	None bool
	// Other says the latest run of all, a digest or a review, failed.
	Other bool
}

func (h backtestHealth) state() string {
	switch {
	case h.Run == nil:
		return stateUnknown
	case h.Run.Kind == "held":
		return stateWarn
	case h.Of > 0 && h.Failed >= h.Of || h.Run.Error != "" || h.None:
		return stateBad
	case h.Failed > 0 || h.Behind || h.Other:
		return stateWarn
	}
	return stateOK
}

var stateSigns = map[string]string{stateOK: "✓", stateWarn: "⚠\uFE0E", stateBad: "✕", stateUnknown: "?"}

// stateWord is a state in a word; bad says what is, by the card.
func stateWord(l, state, bad string) string {
	switch state {
	case stateOK:
		return tr(l, "Fine")
	case stateWarn:
		return tr(l, "To look at")
	case stateBad:
		return tr(l, bad)
	case stateUnknown:
		return tr(l, "Not known")
	}
	return ""
}

// statusSay is the sentence over the cards: what is bad; else how many to
// look at; else that not all is known; else that all is well.
func statusSay(l string, cards []statusCard, bad []string) (string, string) {
	warn, unknown, of := 0, 0, 0
	for _, c := range cards {
		switch c.State {
		case "":
			continue
		case stateWarn:
			warn++
		case stateUnknown:
			unknown++
		}
		of++
	}
	switch {
	case len(bad) > 0:
		return strings.Join(bad, " · "), stateBad
	case warn > 0:
		return tr(l, "%d of %d to look at", warn, of), stateWarn
	case unknown > 0:
		return tr(l, "Not all is known"), stateUnknown
	}
	return tr(l, "All is well"), stateOK
}

// statusOf is the first block, from the dashboard so far and the last whole
// week. none says backtesting was tried and no rule has been.
//
// A week known only in part (backtesting began in it, or its last hours
// aren't read yet), or a team with no rule, has nothing that is fine: what
// would be is not known.
func (s *Server) statusOf(l string, v *dashboard, last *weekView, missed []ledger.Incident, o verdict.Options, none bool) weekStatus {
	// The board's incidents missed, and those of them not of the week.
	board, other := 0, 0
	if v.Board != nil {
		week := ledger.Week(s.l.Day(last.Start))
		for _, at := range v.Board.MissedAt {
			board++
			if ledger.Week(s.l.Day(at)) != week {
				other++
			}
		}
	}
	part := v.Replay != "" || v.TeamNoRules || v.Cursor.Before(last.Start.AddDate(0, 0, 7))
	var out weekStatus
	var bad []string
	for _, t := range v.TilesFirst {
		c := statusCard{Tile: t}
		switch t.key {
		case "Incidents missed":
			c.State = missedState(last, board)
			switch {
			case last.Missed > 0:
				// With those since on the board, which are named too.
				n := last.Missed + other
				bad = append(bad, trCount(l, n, 0, "1 incident missed", "%d incidents missed", n))
			case board > 0:
				bad = append(bad, trCount(l, board, 0, "1 incident missed in the last 7 days", "%d incidents missed in the last 7 days", board))
			}
			if board > 0 {
				// The same incidents, not more: one of the week may have
				// been over before the board's seven days.
				v.Board.Said = last.Missed == 0 || last.Missed+other == board
			}
			if other > 0 {
				c.Line = trCount(l, other, 0, "1 in the last 7 days", "%d in the last 7 days", other)
			}
		case "Precision":
			c.State = precisionState(last, noisyAt(o).Precision)
		case "Noisy rules":
			c.State = countState(last.Noisy, !last.NotReplayed && !last.NoRecord)
		case "Woken for nothing":
			c.State = countState(last.Asleep, !last.NotReplayed && !last.Uncounted && (last.Kept || last.Asleep == 0))
		}
		if c.State == stateOK && (part || t.key == "Incidents missed" && v.unownedLately) {
			c.State = stateUnknown
		}
		out.Cards = append(out.Cards, c)
	}
	h := backtestHealth{Run: v.health, Failed: v.ReplayFailed, Of: v.ReplayOf, Behind: v.Backlog, None: none,
		Other: v.Run != nil && v.Run.Error != "" && v.Run.Kind != "held" && (v.health == nil || v.Run.ID != v.health.ID)}
	c := statusCard{State: h.state(), Tile: tile{Label: tr(l, "Backtest"), Value: "–", Of: tr(l, "no run yet"), Href: "/runs", More: "Run history", key: "Backtest"}}
	if r := v.health; r != nil {
		// The hour of a run of today's, and the day of one before, large.
		at := r.Finished.In(s.cfg.Loc)
		c.Tile.Value = at.Format("15:04")
		if s.l.Day(at) != s.l.Day(s.now()) {
			c.Tile.Value, c.Tile.Delta = at.Format("01-02"), at.Format("15:04")
		}
		switch {
		case h.Run.Kind == "held":
			c.Tile.Of = tr(l, "the last run waits")
		case h.Of > 0 && h.Failed >= h.Of || h.None:
			c.Tile.Of = tr(l, "no rule backtested")
		case r.Error != "":
			c.Tile.Of = tr(l, "the last run failed")
		case h.Failed > 0:
			c.Tile.Of = tr(l, "%d of %d rules couldn't be backtested", h.Failed, h.Of)
		case h.Behind:
			c.Tile.Of = tr(l, "firings are read up to %s", v.Cursor.In(s.cfg.Loc).Format("01-02 15:04"))
		case h.Other:
			c.Tile.Of = tr(l, "the last run failed")
		default:
			c.Tile.Of = tr(l, "the last run read every rule")
		}
	}
	if c.State == stateBad {
		bad = append(bad, tr(l, "The backtest failed"))
	}
	out.Cards = append(out.Cards, c)
	for i := range out.Cards {
		c := &out.Cards[i]
		if c.State == "" {
			continue
		}
		word := "Failed"
		if c.Tile.key == "Incidents missed" {
			word = "Missed"
		}
		c.Sign, c.Word = stateSigns[c.State], stateWord(l, c.State, word)
		if c.Tile.key == "Incidents missed" && last.Missed == 0 && c.Line != "" {
			// None that week: it is bad for those since, so "0, Missed"
			// would say what isn't so.
			c.Word, c.Line, c.Said = c.Line, "", true
		}
		if c.Tile.key == "Precision" {
			out.Precision = &c.Tile
			c.OfRead = c.Tile.Of == tr(l, "of firings caught something")
			if c.State == stateWarn {
				c.Word, c.Said = tr(l, "Under %s", percentOf(noisyAt(o).Precision)), true
			}
		}
	}
	out.Say, out.State = statusSay(l, out.Cards, bad)
	out.Sign = stateSigns[out.State]
	var on []ledger.Incident
	if v.Board != nil {
		on = v.Board.missed
	}
	out.Missed, out.MissedMore = s.missedLines(l, missed, ledger.Week(s.l.Day(last.Start)), on)
	for i := range out.Cards {
		if c := &out.Cards[i]; c.Tile.key == "Incidents missed" && c.State == stateBad {
			c.Missed, c.More = out.Missed, out.MissedMore
			// The incidents named say more than that nothing changed.
			if len(c.Missed) > 0 && c.Tile.Delta == tr(l, "as the week before") {
				c.Tile.Delta = ""
			}
		}
	}
	return out
}
