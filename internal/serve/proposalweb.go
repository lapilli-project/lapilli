package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// The proposals' pages, as Argo CD shows a change (docs/design/ui.md): a
// proposal's diff, its backtest in a dry run's place, its approval, and
// what happened to it, in order; and the list of them, with facets.

// The proposals are shown for one team's rules, as the tasks are: the bar
// picks the team, and a team's editor sees their team's unless they pick
// all teams.
func init() { teamPages["proposals"] = true }

// stateGroups are where a proposal is, by its state, as its badge says:
// awaiting approval, approved, being applied (checked again and handed to
// a recipe, sent, its pull request open or merged, not yet read back),
// applied, undone, or closed (refused, failed, dropped, or changed in
// review).
var stateGroups = map[string]string{
	ledger.StateProposed: "proposed", ledger.StateApproved: "approved",
	ledger.StateReady: "doing", ledger.StateApplying: "doing", ledger.StateOpened: "doing", ledger.StateMerged: "doing",
	ledger.StateApplied: "applied", ledger.StateUndone: "undone",
	ledger.StateRefused: "closed", ledger.StateFailed: "closed", ledger.StateDropped: "closed", ledger.StateAmended: "closed",
	ledger.StateExpired: "closed",
}

// stateBadge is a proposal's state as its badge shows it: Class, its
// group's and its status colour (statusKinds: a closed one by why it
// closed); Sign, for the eye alone; Word, where it is; Detail, the state
// itself where the word doesn't say it all. Each a text to translate.
type stateBadge struct {
	Class, Sign, Word, Detail string
}

// stateDetails are what each state says beside its group's word.
var stateDetails = map[string]string{
	ledger.StateReady:    "checked again, waiting for a recipe",
	ledger.StateApplying: "sent, not yet read back",
	ledger.StateOpened:   "its pull request is open",
	ledger.StateMerged:   "merged, not yet read back",
	ledger.StateRefused:  "refused",
	ledger.StateFailed:   "failed",
	ledger.StateDropped:  "dropped",
	ledger.StateAmended:  "changed in review",
	ledger.StateExpired:  "expired",
}

// noRecipeDetail is what a change checked again says where no recipe is set
// up to take it, in place of waiting for one.
const noRecipeDetail = "checked again; no recipe is set up to take it"

// badgeWith is badgeOf, told whether no recipe is set up to take it.
func badgeWith(state string, noRecipe bool) stateBadge {
	b := badgeOf(state)
	if noRecipe && state == ledger.StateReady {
		b.Detail = noRecipeDetail
	}
	return b
}

// badgeOf is a state's badge.
func badgeOf(state string) stateBadge {
	b := stateBadge{Detail: stateDetails[state]}
	switch stateGroups[state] {
	case "proposed":
		b.Class, b.Sign, b.Word = "st-wait", "◷", "awaiting approval"
	case "approved":
		b.Class, b.Sign, b.Word = "st-ok", "✓", "approved"
	case "doing":
		b.Class, b.Sign, b.Word = "st-doing", "↻", "being applied"
	case "applied":
		b.Class, b.Sign, b.Word = "st-done", "●", "applied"
	case "undone":
		b.Class, b.Sign, b.Word = "st-undone", "↶", "undone"
	default:
		b.Class, b.Sign, b.Word = "st-closed", "⊘", "closed"
	}
	b.Class += " " + statusClass("proposal", state)
	return b
}

// Badge is a proposal's badge, for the lists.
func (l proposalLine) Badge() stateBadge { return badgeWith(l.State, l.NoRecipe) }

// ReasonClass is the status colour of what the move to its state said:
// its state's, a failure's bad, but info where its state is ok, as an
// approved change that waits while its rule fires.
func (l proposalLine) ReasonClass() string {
	if c := statusClass("proposal", l.State); c != "status-ok" {
		return c
	}
	return "status-info"
}

// proposalHead is what a proposal changes, in words, as its page's
// heading says it: a text to translate, and its values.
type proposalHead struct {
	Format string
	Args   []any
}

// Text is the heading in a language; HTML the same, each value set apart
// in <bdi>.
func (h proposalHead) Text(lang string) string        { return tr(lang, h.Format, h.Args...) }
func (h proposalHead) HTML(lang string) template.HTML { return trBDI(lang, h.Format, h.Args...) }

// headOf is what a proposal changes: a rule's for or threshold, from what
// to what; turning it off; deleting it; what it says; undoing another.
// Its values are from what the proposal keeps apart, never read out of a
// rule's text, whose lines a name or a group could once make look like
// another's: a for's new value from its edit, and was, its old one, as the
// rule it was proposed against had it, when that is known ("" when not);
// a threshold's from its edit. Each is one line, set apart.
func headOf(p ledger.Proposal, ev evidence, was time.Duration, known bool) proposalHead {
	v := func(x string) string { return rules.Shown(strings.Join(strings.Fields(x), " ")) }
	rule := v(p.Rule)
	switch p.Kind {
	case ledger.KindFor:
		to := ev.For
		if ev.Edit != nil && ev.Edit.For != nil {
			to = *ev.Edit.For
		}
		switch {
		case to <= 0:
			return proposalHead{"A new \"for\" for %s", []any{rule}}
		case !known:
			return proposalHead{"%s's \"for\", to %s", []any{rule, verdict.Duration(to)}}
		}
		return proposalHead{"%s's \"for\", %s → %s", []any{rule, verdict.Duration(was), verdict.Duration(to)}}
	case ledger.KindThreshold:
		if ev.Edit != nil && ev.Edit.From != "" {
			return proposalHead{"%s's threshold, %s → %s", []any{rule, v(ev.Edit.From), v(ev.Edit.To)}}
		}
		return proposalHead{"A new threshold for %s", []any{rule}}
	case ledger.KindDisable:
		return proposalHead{"Turning %s off", []any{rule}}
	case ledger.KindDelete:
		return proposalHead{"Deleting %s", []any{rule}}
	case ledger.KindSays:
		if ev.Edit != nil && ev.Edit.Unset {
			return proposalHead{"The alert text of %s: its %s, taken out", []any{rule, v(ev.Edit.Annotation)}}
		}
		if ev.Edit != nil {
			return proposalHead{"The alert text of %s: its %s, written anew", []any{rule, v(ev.Edit.Annotation)}}
		}
	case ledger.KindUndo:
		return proposalHead{"Undoing #%d, on %s", []any{p.Follows, rule}}
	case ledger.KindAdd:
		return proposalHead{"A new rule, %s", []any{rule}}
	}
	return proposalHead{"A change to %s", []any{rule}}
}

// forWas is the for of the rule a proposal was proposed against, as the
// rules in effect when it was made had it, or the latest: the rule of its
// name whose hash it kept. known is false when neither has it.
func (s *Server) forWas(ctx context.Context, p ledger.Proposal) (time.Duration, bool, error) {
	vs, err := s.l.Versions(ctx, p.Made, p.Made, false)
	if err != nil {
		return 0, false, err
	}
	var ids []int64
	if len(vs) > 0 {
		ids = append(ids, vs[len(vs)-1].ID)
	}
	if latest, ok, err := s.l.Latest(ctx); err != nil {
		return 0, false, err
	} else if ok && !slices.Contains(ids, latest.ID) {
		ids = append(ids, latest.ID)
	}
	for _, id := range ids {
		all, names, err := s.named(ctx, id)
		if err != nil {
			return 0, false, err
		}
		for i, x := range all {
			if names[i] == p.Rule && ruleHash(x) == p.BeforeHash {
				return x.For, true, nil
			}
		}
	}
	return 0, false, nil
}

// btRow is a line of a backtest's table: what is counted, as the rule is
// and as proposed, and the change, signed, better or worse said in words
// when it is either.
type btRow struct {
	Label         string
	Now, Proposed string
	By            moved
}

// btTable is a proposal's backtest as its page shows it: now beside as
// proposed, over its span, from the evidence kept when it was made.
// Worse says, above it, that as proposed it misses incidents it catches
// now. NoRecord says its period had no incident written down to judge its
// firings by: they are counted, not judged, so their difference is said
// as a number alone, never better or worse, and what was caught or missed
// is "–".
type btTable struct {
	From, To            time.Time
	Rows                []btRow
	Lost, Gained, Later []string
	Unfinished          bool
	Worse               bool
	NoRecord            bool
	// Cant says the backtest can't tell what the change does: cantNone,
	// neither version fired in the span. "" when it can.
	Cant string
	// Recorded is, when Cant, how many firings of the rule the ledger has
	// in the span: the replay found none, the history it read had nothing.
	Recorded int
	// Searched is given of a rule replayed by searching.
	Searched *verdict.Searched
	// Short says the span is under a week: told, as a pattern by the day
	// or the hour may not show in it, and the change may still be approved.
	Short bool
	// Few says the version proposed had under fewJudgedUnder firings
	// judged, so little that its share catching something could be
	// anywhere in a range: told, as Short is, not held. Of the firings
	// judged (FewJudged), FewCaught caught something, and the share is in
	// FewLow to FewHigh percent.
	Few                  bool
	FewJudged, FewCaught int
	FewLow, FewHigh      int
	// Undoes is, for an undo, the change it undoes, whose backtest this is,
	// read the other way: with the change beside after undoing it. Sooner
	// are the incidents caught sooner once it is undone, those the change
	// caught later.
	Undoes int64
	Sooner []string
	// Weeks is the backtest cut by week, folded under it: nil for one made
	// before they were kept, one that can't tell or didn't finish, and an
	// undo's, which is the other way round.
	Weeks *btWeeksView
	// Rooms is how much room the incidents still caught as proposed have,
	// under the backtest: nil for one made before they were kept, one that
	// looked at none, and an undo's.
	Rooms *btRoomsView
}

// btRoomsView is a backtest's rooms as the page shows them: the rows
// "Still caught, with little room now" has, with every value (the page is
// for the editors and viewers of the team, who see the history already),
// and what was looked at.
type btRoomsView struct {
	Rows []verdict.RoomRow
	// More is how many rows weren't kept; Steps the "for"s a step is of.
	More  int
	Steps string
	// Looked, Little and LittleBefore are the incidents the changed rule
	// still catches that were looked at, those with little room as
	// proposed, and those whose little room was little before too, which
	// the rows leave out. Cut says the time ran out before every one was
	// looked at.
	Looked, Little, LittleBefore int
	Cut                          bool
}

// roomsViewOf is a backtest's rooms for its page.
func roomsViewOf(r *btRooms) *btRoomsView {
	if r == nil {
		return nil
	}
	var steps []string
	for _, d := range verdict.ForSteps {
		steps = append(steps, verdict.Duration(d))
	}
	return &btRoomsView{Rows: r.Rows, More: r.More, Steps: strings.Join(steps, ", "), Looked: r.Tally.Looked, Little: r.Tally.LittleNow,
		LittleBefore: r.Tally.LittleBefore, Cut: r.Tally.Cut}
}

// btWeeksView is a backtest's weeks as the page shows them.
type btWeeksView struct {
	Rows []btWeekRow
	// Counted says nothing was judged: the weeks are set side by side by
	// how many fired, and there is no column of firings that caught nothing.
	Counted bool
	Tally   verdict.WeekTally
	// Enough says there are two whole weeks at least to set side by side.
	Enough bool
}

// btWeekRow is a week: before → after, as a pair of numbers does.
type btWeekRow struct {
	From, To     time.Time
	Short        bool
	Fired, Black string
	Lost, Gained int
}

// weeksOf is a backtest's weeks for its page.
func weeksOf(bt *backtest) *btWeeksView {
	w := bt.Weeks
	if w == nil || len(w.Rows) == 0 {
		return nil
	}
	pair := func(b, a int) string { return fmt.Sprintf("%d → %d", b, a) }
	v := &btWeeksView{Counted: w.Counted, Tally: w.Tally, Enough: w.Tally.Weeks >= 2}
	for _, r := range w.Rows {
		v.Rows = append(v.Rows, btWeekRow{From: r.From, To: r.To, Short: r.Short, Fired: pair(r.Before.Firings, r.After.Firings),
			Black: pair(r.Before.Black, r.After.Black), Lost: r.IncidentsLost, Gained: r.IncidentsGained})
	}
	return v
}

// btTableOf is a backtest's table: the firings, those that caught
// something, the incidents one misses that the other catches, and whether
// it catches them as soon. The evidence holds no time to catch, only which
// incidents are caught later: that is what the last row says. With no
// record (noRecord), the firings alone, their difference a number.
func btTableOf(bt *backtest, noRecord bool) *btTable {
	if bt == nil {
		return nil
	}
	n := strconv.Itoa
	x := &btTable{From: bt.From, To: bt.To, Lost: bt.Lost, Gained: bt.Gained, Later: bt.Later, Unfinished: bt.Unfinished, Worse: len(bt.Lost) > 0, Searched: bt.Searched}
	x.Rows = []btRow{
		// More firings are told, not called worse: a change may mean to
		// fire more, to catch what it missed (docs/design/ui.md).
		{"Fired", n(bt.Before.Firings), n(bt.After.Firings), moved{On: true, By: bt.After.Firings - bt.Before.Firings, Plain: true}},
		{"Caught something", n(bt.Before.White), n(bt.After.White), moved{On: true, By: bt.After.White - bt.Before.White, Up: true}},
		{"Incidents missed that the other catches", n(len(bt.Gained)), n(len(bt.Lost)), moved{On: true, By: len(bt.Lost) - len(bt.Gained)}},
		{"Incidents caught later", "–", n(len(bt.Later)), moved{On: true, By: len(bt.Later)}},
	}
	if noRecord {
		x.counted()
	}
	x.Cant, x.Short = cantTell(bt), shortSpan(bt)
	x.fewJudged(bt)
	if x.Cant == "" && !bt.Unfinished {
		x.Weeks = weeksOf(bt)
		x.Rooms = roomsViewOf(bt.Rooms)
	}
	return x
}

// fewJudgedUnder is the firings judged under which a precision is said to
// rest on too few: a rule that catches 5 of 10 could catch anywhere from
// 24% to 76% (verdict.PrecisionInterval), about where the range narrows to
// half, and a rule with fewer has a range wider than that
// (docs/design/howsure.md).
const fewJudgedUnder = 10

// fewJudged sets Few for a backtest with a record, that can tell, and
// whose version proposed had from one to under fewJudgedUnder firings
// judged: those at a time with a record, which the backtest keeps (Judged)
// apart from the firings, a span partly recorded having both. A backtest
// kept before it did has no count, and no notice.
func (x *btTable) fewJudged(bt *backtest) {
	if bt.After.Judged == nil {
		return
	}
	n := *bt.After.Judged
	if x.NoRecord || x.Cant != "" || x.Unfinished || n < 1 || n >= fewJudgedUnder {
		return
	}
	low, high, ok := verdict.PrecisionInterval(bt.After.White, n)
	if !ok {
		return
	}
	x.Few, x.FewJudged, x.FewCaught = true, n, bt.After.White
	x.FewLow, x.FewHigh = int(math.Round(100*low)), int(math.Round(100*high))
}

// What a backtest can't tell (cantTell).
const cantNone = "none"

// shortSpanUnder is the span a backtest is said to be short under: a week
// holds each hour and day once.
const shortSpanUnder = 7 * 24 * time.Hour

// cantTell says why a backtest can't tell what a change does: neither
// version fired over its span, so it shows no difference that isn't just
// nothing. "" when it can, or its numbers are partial anyway (Unfinished).
// A short span is said (shortSpan), not held: a deployment's first week has
// no longer one, and its changes are approved on what it has.
func cantTell(bt *backtest) string {
	if bt == nil || bt.Unfinished || bt.Before.Firings != 0 || bt.After.Firings != 0 {
		return ""
	}
	return cantNone
}

// shortSpan says a backtest that tells something spans under a week.
func shortSpan(bt *backtest) bool {
	return bt != nil && !bt.Unfinished && cantTell(bt) == "" && bt.To.Sub(bt.From) < shortSpanUnder
}

// counted makes a table of a period with no record say what was counted
// and nothing judged: the firings' difference a number, neither better nor
// worse, and what was caught or missed "–", with no incident to name.
func (x *btTable) counted() {
	x.NoRecord, x.Worse = true, false
	x.Lost, x.Gained, x.Later, x.Sooner = nil, nil, nil, nil
	x.Rows[0].By.Plain = true
	for i := range x.Rows[1:] {
		x.Rows[i+1] = btRow{Label: x.Rows[i+1].Label, Now: "–", Proposed: "–"}
	}
}

// btUndoOf is, for an undo of #n, #n's backtest read the other way: with
// #n beside after undoing it. Undone, it misses what #n gained and catches
// what #n lost; the incidents #n caught later are caught sooner, and
// whether undoing it catches any later the backtest didn't say. With no
// record (noRecord), as btTableOf has it.
func btUndoOf(bt *backtest, n int64, noRecord bool) *btTable {
	if bt == nil {
		return nil
	}
	x := &btTable{From: bt.From, To: bt.To, Lost: bt.Gained, Gained: bt.Lost, Sooner: bt.Later, Unfinished: bt.Unfinished,
		Worse: len(bt.Gained) > 0, Undoes: n}
	c := strconv.Itoa
	x.Rows = []btRow{
		{"Fired", c(bt.After.Firings), c(bt.Before.Firings), moved{On: true, By: bt.Before.Firings - bt.After.Firings, Plain: true}},
		{"Caught something", c(bt.After.White), c(bt.Before.White), moved{On: true, By: bt.Before.White - bt.After.White, Up: true}},
		{"Incidents missed that the other catches", c(len(bt.Lost)), c(len(bt.Gained)), moved{On: true, By: len(bt.Gained) - len(bt.Lost)}},
		{"Incidents caught later", c(len(bt.Later)), "–", moved{}},
	}
	if noRecord {
		x.counted()
	}
	return x
}

// proposalStep is a step of what happened to a proposal, as its page's
// history lists it: made, approved (Of of Need), approved or waiting again
// as --approvals changed, moved to a state (with its pull request's Link,
// or why), waiting, approved, while its rule fires, an undo asked for
// (#Undo). Reason is said only when the step set it: a proposal keeps its
// reason from one step to the next.
type proposalStep struct {
	At          time.Time
	By          string
	Kind, State string
	Of, Need    int
	Link        string
	Reason      string
	Undo        int64
	// Of a backtest run again: Was, the backtest it replaced; Version, the
	// lapilli that ran it; Agent, that an agent asked for it, for By;
	// Withdrawn, whose approvals were withdrawn.
	Was       *backtest
	Version   string
	Agent     bool
	Withdrawn []string
	// Tries is, of Lapilli's tries in a row that kept nothing, how many:
	// one step, at the last.
	Tries int
	// NoRecipe is the proposal's (proposalLine.NoRecipe).
	NoRecipe bool
	// TakeBack is, of an approval, that it ticked the box.
	TakeBack bool
}

// stepsMost is how many of a proposal's steps its page reads, the latest.
const stepsMost = 100

// stepFields are the fields of a proposal's step, as the ledger keeps its
// before and after: an approval's (approvals, need), or the proposal's
// summary when it moved (state, reason, link). Which are there says what
// the step was, never the step's text.
type stepFields struct {
	Approvals *int    `json:"approvals"`
	Need      *int    `json:"need"`
	State     *string `json:"state"`
	Reason    string  `json:"reason"`
	Link      string  `json:"link"`
	// A backtest run again's (ledger.BacktestAgain): the backtest, before
	// and after, the version that ran each, whether an agent asked for it,
	// and whose approvals were withdrawn.
	Backtest  *backtest `json:"backtest"`
	Version   string    `json:"version"`
	Agent     bool      `json:"agent"`
	Withdrawn []string  `json:"approvals_withdrawn"`
	// An approval's, ticked to have the change taken back.
	TakeBack bool `json:"take_back"`
}

// stepsOf are what happened to a proposal, in order: its making and its
// approvals from what the ledger keeps of it, and every step it took
// since, from the changes the ledger keeps, in the order they were made,
// the latest stepsMost of them. gone says its making's change is gone
// (older than --keep); older, that there were older steps than those read.
func (s *Server) stepsOf(r *http.Request, p ledger.Proposal) (steps []proposalStep, gone, older bool, err error) {
	cs, older, err := s.l.ProposalSteps(r.Context(), p.ID, stepsMost)
	if err != nil {
		return nil, false, false, err
	}
	steps = append(steps, proposalStep{At: p.Made, By: p.MadeBy, Kind: "made"})
	prefix := fmt.Sprintf("proposal #%d ", p.ID)
	approved, made := false, false
	for k, c := range cs {
		what := strings.TrimPrefix(c.What, prefix)
		st := proposalStep{At: c.At, By: c.By}
		var before, after stepFields
		json.Unmarshal([]byte(c.Before), &before)
		json.Unmarshal([]byte(c.After), &after)
		// A proposal moved to a state keeps its summary as the step's
		// after, its state in it; an approval keeps how many approved of
		// how many are needed. "approved" is both an approval's text and
		// that of a proposal moved to approved, from approved too, as one
		// waits while its rule fires.
		moved := after.State != nil && after.Approvals == nil
		switch {
		case what == "made":
			made = true
			continue // from the proposal itself
		case what == "backtest tried again":
			// Lapilli began to backtest it again: kept, the step after it
			// says so; else tries in a row are one step, how many, and
			// the last.
			if k+1 < len(cs) && cs[k+1].What == prefix+"backtested again" && cs[k+1].By == c.By {
				continue
			}
			if n := len(steps); n > 0 && steps[n-1].Kind == "tried" && steps[n-1].By == c.By {
				steps[n-1].At = c.At
				steps[n-1].Tries++
				continue
			}
			st.Kind, st.Tries = "tried", 1
		case what == "backtested again":
			st.Kind, st.Was, st.Version, st.Agent, st.Withdrawn = "backtest", before.Backtest, after.Version, after.Agent, after.Withdrawn
		case what == "approved" && !moved:
			if after.Approvals == nil {
				continue // nothing kept says how many
			}
			approved = true
			st.Kind, st.Of, st.TakeBack = "approved", *after.Approvals, after.TakeBack
			if after.Need != nil {
				st.Need = *after.Need
			}
		case strings.HasPrefix(what, "approved, as fewer"):
			st.Kind = "promoted"
		case strings.HasPrefix(what, "waits for approval again"):
			st.Kind = "demoted"
		case what == "won't be taken back":
			st.Kind = "kept"
		case strings.HasPrefix(what, "asked to be undone, as #"):
			st.Kind = "undo"
			st.Undo, _ = strconv.ParseInt(strings.TrimPrefix(what, "asked to be undone, as #"), 10, 64)
		case moved && stateGroups[*after.State] != "" && what == *after.State:
			st.Kind, st.State = "state", *after.State
			if before.State != nil && *before.State == ledger.StateApproved && *after.State == ledger.StateApproved {
				// An approved change moved to where it was: waiting, as
				// its rule fires, a freeze holds it or Grafana can't be
				// read. Being applied, moved to being applied, is a step of
				// its own (sent, not read back yet).
				st.Kind = "waits"
				switch {
				case frozeNote(after.Reason):
					st.Kind = "frozen" // a change freeze holds it (bounds.go)
				case after.Reason == unreadNote:
					st.Kind = "unread" // Grafana couldn't be read (searched.go)
				case after.Reason == unreachedNote:
					st.Kind = "unreached" // nor where it is written
				}
			}
			if after.Reason != before.Reason {
				st.Reason = after.Reason
			}
			if st.State == ledger.StateOpened {
				st.Link = after.Link
			}
		default:
			continue
		}
		steps = append(steps, st)
	}
	// An undo is approved as it is asked for: by whoever asked, then. Its
	// approval is kept with the step of the change it undoes, before any of
	// its own. Lapilli's own was approved before it was made, with the
	// change, and is said so.
	switch {
	case p.Kind != ledger.KindUndo || approved:
	case proposalEvidence(p).TakenBack != nil:
		var before []proposalStep
		for _, a := range p.Approvals {
			before = append(before, proposalStep{At: a.At, By: a.By, Kind: "advance"})
		}
		steps = slices.Insert(steps, 0, before...)
	case len(p.Approvals) > 0:
		steps = slices.Insert(steps, 1, proposalStep{At: p.Approvals[0].At, By: p.Approvals[0].By, Kind: "approved", Of: 1, Need: 1})
	}
	// An undo is made by its asking, kept as a step of the change it
	// undoes: its own steps start with its approval.
	return steps, !made && !older && p.Kind != ledger.KindUndo, older, nil
}

// Who is who took a step, as a page names them: Lapilli itself and a
// change recipe by what they are.
func (st proposalStep) Who() string {
	switch st.By {
	case ledger.Proposer:
		return "Lapilli"
	case ledger.ChangesCopier:
		return "a change recipe"
	}
	return ""
}

// Name is who took a step, as a page names them in a language.
func (st proposalStep) Name(lang string) string {
	if w := st.Who(); w != "" {
		return tr(lang, w)
	}
	if st.By == "" || st.By == "anonymous" {
		return tr(lang, "anonymous")
	}
	return st.By
}

// Badge is the badge of the state a step moved a proposal to.
func (st proposalStep) Badge() stateBadge { return badgeWith(st.State, st.NoRecipe) }

// fileRows are a file's diff, as a pull request carries it, a line a row:
// its heads (the file's names, where a run starts) as they are, the rest
// by their sign.
func fileRows(diff string) []diffRow {
	var out []diffRow
	for _, l := range textLines(diff) {
		switch {
		case strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "+++ "), strings.HasPrefix(l, "@@"), l == "":
			out = append(out, diffRow{Text: l})
		default:
			out = append(out, diffRow{Op: l[:1], Text: l[1:]})
		}
	}
	return out
}
