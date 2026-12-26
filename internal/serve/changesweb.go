package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"lapilli.dev/internal/content"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// The proposals' pages, the forms that approve them, and what the change
// recipes read and say on the incidents port.

func (s *Server) changesRoutes(mux *http.ServeMux, page func(string, func(*http.Request) (any, error)) http.HandlerFunc) {
	mux.HandleFunc("GET /proposals", page("proposals", s.proposalsPage))
	mux.HandleFunc("GET /proposals/{id}", page("proposal", s.proposalPage))
	// A new rule's form: a proposal adding one (docs/design/expectations.md,
	// step 5), an editor's or a team's editor's, as proposing it is: what a
	// team's editor adds is held to their team's as it is posted
	// (mayProposeAdd).
	mux.HandleFunc("GET /proposals/new", s.teamWrite(page("newrule", s.newRulePage)))
	mux.HandleFunc("POST /proposals", s.teamWrite(s.postProposal)) // a team's editors, of its rules (bounds.go)
	mux.HandleFunc("POST /proposals/{id}/approve", s.person(s.postApprove))
	mux.HandleFunc("POST /proposals/{id}/undo", s.person(s.postUndo))
	mux.HandleFunc("POST /proposals/{id}/keep", s.person(s.postKeep))
	mux.HandleFunc("POST /proposals/{id}/drop", s.need(viewer, s.postDrop)) // an approver need not be an editor
	mux.HandleFunc("POST /proposals/{id}/task", s.teamWrite(s.postProposalTask))
	// An editor's, as proposing is: the same role, site and tries an hour.
	mux.HandleFunc("POST /proposals/{id}/backtest", s.teamWrite(s.postBacktestAgain))
	// A rule's number and "for" swept, shown in the answer: a team's editors,
	// of its rules, as they propose for them (sweep.go).
	mux.HandleFunc("POST /rules/{name...}", s.teamWrite(s.postSweep))
	mux.HandleFunc("POST /settings/changes", s.admin(s.postChangesPaused))
	// To read, as every page can be; none of the API approves or applies.
	mux.HandleFunc("GET /api/v1/proposals", s.cached(s.apiProposals))
	mux.HandleFunc("GET /api/v1/proposals/{id}", s.cached(s.apiProposal))
}

// errNotApprover is an approval, or an undo, by someone who may not.
var errNotApprover = errors.New("only an approver can approve or undo a change: one named in --approvers, or an admin when it isn't given")

// errNotRead is an approval without its box ticked: that the approver
// read the change and its backtest.
var errNotRead = bad("approve it once you have read the change and what it would do: tick the box on its page that says you have, then approve")

// errNotReadUndo is an undo asked for without its box ticked: asking is
// the undo's approval, and is made, as any is, once the change was read.
var errNotReadUndo = bad("ask for it to be undone once you have read the change and what it did: tick the box on its page that says you have, then ask")

// errNotAForm is an approval that didn't come from the proposal's page, in
// a browser, on this site.
var errNotAForm = errors.New("a change is approved on its page, in a browser: this request didn't come from the page's form")

// person is a handler for what only a person, in the UI, may do: approve a
// change, or undo one. The request must come from a browser on this site
// (Sec-Fetch-Site: same-origin, which a browser sets and a page can't),
// carry the form the proposal's page gave this person, and be an
// approver's; nothing else, no token, MCP or API, reaches it.
func (s *Server) person(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.ReadOnly {
			http.Error(w, "lapilli serve is read-only (--read-only)", http.StatusForbidden)
			return
		}
		if !s.cfg.Changes {
			s.oops(w, r, bad("changes are off: lapilli serve was started without --changes"))
			return
		}
		if r.Header.Get("Sec-Fetch-Site") != "same-origin" {
			s.oops(w, r, errNotAForm)
			return
		}
		// Signed in by lapilli, a browser has a session: a bearer token is
		// an API client's or an agent's, whatever headers it sends.
		if id, ok := whoOf(r); ok && id.by == byBearer {
			s.oops(w, r, errNotAForm)
			return
		}
		// A team's approver too: the handler asks whether of this
		// proposal's team (mayApproveNow).
		if !s.approver(r) && !s.anyTeamApprover(r) {
			s.oops(w, r, errNotApprover)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		h(w, r)
	}
}

type proposalLine struct {
	ledger.Proposal
	// Stale says the rule in effect isn't the one it was made against.
	Stale bool
	// Have is how many approved it, of Need.
	Have, Need int
	Loc        *time.Location
	// What its evidence says now, once proposalsNow has read it (read):
	// StaleWhy, waiting for approval, why it waits to be backtested again
	// before it is approved, nil when it doesn't;
	// Outlasts, of a new for one event can't outlast as proposed, the for
	// and the range; NoRecord, its backtest's period had no incident
	// written down to judge its firings by.
	StaleWhy *staleWhy
	Outlasts *verdict.Outlast
	NoRecord bool
	// CantTell says, of a change waiting for approval, that its backtest
	// can't tell what it does (cantTell): approving it is held, as it is
	// for one that waits to be backtested again.
	CantTell bool
	read     bool
	// Was is a for's old value, as the rule in effect has it, when it is
	// the rule it was proposed against.
	Was      time.Duration
	WasKnown bool
	// AddHeld is, of a rule added waiting for approval, why it isn't
	// approved as its evidence says now (addHeldWhy): an expectation it
	// breaks, a backtest that didn't replay it; "" when it may be.
	AddHeld string
	// NoRecipe says it goes by pull request, waits or will wait for a
	// recipe, and none is set up to take it (noRecipe).
	NoRecipe bool
}

type proposalsView struct {
	Lines    []proposalLine
	On       bool // --changes
	Paused   bool
	Limits   Limits
	Need     int
	Approver bool
	// NoRecipe says one of those listed waits, or will, for a recipe none
	// is set up to be.
	NoRecipe bool
	// CanAdd says the reader may propose a new rule: an editor, or a
	// team's editor.
	CanAdd bool
	// The facets, the chips and the form (docs/design/ui.md); Shown of
	// Total for the team, at most proposalsShown; Empty, why none is.
	Pick         pickView
	Shown, Total int
	More         bool
	Empty        *emptyView
	// PauseOff is the admin's switch, for one who isn't.
	PauseOff *pageAction
	// StaleLink is the list with the stale ones alone (stale=1), when some
	// of those shown are.
	StaleLink string
	// Drafts are the drafts of expectations waiting to be accepted or
	// dropped, of the team's rules with a team (docs/design/
	// expectations.md, step 3).
	Drafts []ledger.ExpectDraft
}

// inForce is what the rules in effect hash to, by the names the ledger
// judges them under: fires, of when they fire, from the latest version,
// and says, with what they say, from the rules read last, which a change
// to what a rule says doesn't make a version of; and byHash, the latest
// version's rules as read, by what they hash to, for what a proposal made
// against one of them proposes.
type inForce struct {
	fires, says map[string]string
	byHash      map[string]rules.Rule
}

// inEffect is what the rules in effect hash to (inForce).
func (s *Server) inEffect(ctx context.Context) (inForce, error) {
	e := inForce{fires: map[string]string{}, says: map[string]string{}, byHash: map[string]rules.Rule{}}
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		return e, err
	}
	all, names, err := s.named(ctx, latest.ID)
	if err != nil {
		return inForce{}, err
	}
	name := map[string]string{}
	for i, x := range all {
		if names[i] != "" {
			h := ruleHash(x)
			e.fires[names[i]], e.byHash[h] = h, x
			name[identity(x)] = names[i]
		}
	}
	s.saidRules.Lock()
	rs := s.saidRules.rules
	s.saidRules.Unlock()
	for _, x := range rs {
		if n, ok := name[identity(x)]; ok {
			e.says[n] = saysHash(x)
		}
	}
	return e, nil
}

// proposalLines are proposals' lines, each told whether the rule in effect
// is the one it was made against (Stale): what the rules list counts.
// linesNow also works out what their evidence says now.
func (s *Server) proposalLines(r *http.Request, ps []ledger.Proposal) ([]proposalLine, error) {
	ls, _, err := s.linesOf(r.Context(), ps)
	return ls, err
}

// linesOf are proposalLines, and what they read of the rules in effect.
func (s *Server) linesOf(ctx context.Context, ps []ledger.Proposal) ([]proposalLine, *reading, error) {
	e, err := s.inEffect(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []proposalLine
	for _, p := range ps {
		l := proposalLine{Proposal: p, Have: len(p.Approvals), Need: s.approvals(), Loc: s.cfg.Loc}
		l.NoRecipe = s.noRecipe() && forRecipe(p)
		// One being applied changed the rule itself.
		if p.Open() && p.BeforeHash != "" && p.State != ledger.StateApplying {
			now := e.fires
			if saysChange(p) {
				now = e.says
			}
			l.Stale = now[p.Rule] != p.BeforeHash
		}
		if x, ok := e.byHash[p.BeforeHash]; ok && p.Kind == ledger.KindFor && p.BeforeHash != "" {
			l.Was, l.WasKnown = x.For, true
		} else if p.Kind == ledger.KindFor {
			// A change applied or closed is no longer against a rule in
			// effect: its diff keeps the old value.
			l.Was, l.WasKnown = diffFor(p.Diff)
		}
		out = append(out, l)
	}
	return out, &reading{inForce: e}, nil
}

// proposalFacets are the proposals list's facets: where each is (the open
// ones unless asked; open, and an older link's single state, too), what
// it changes, the way it goes, who made it.
var proposalFacets = []pickFacet{
	{param: "state", name: "State", values: []string{"proposed", "approved", "doing", "applied", "undone", "closed"},
		labels: []string{"awaiting approval", "approved", "being applied", "applied", "undone", "closed"},
		def:    []string{"proposed", "approved", "doing"}, aliases: map[string][]string{"open": {"proposed", "approved", "doing"}, "": {"proposed", "approved", "doing"}},
		raw: []string{ledger.StateReady, ledger.StateApplying, ledger.StateOpened, ledger.StateMerged, ledger.StateRefused, ledger.StateFailed,
			ledger.StateDropped, ledger.StateAmended, ledger.StateExpired},
		// A state there is no such of, as an older link may name, is none.
		none: true, instant: true, defLabel: "open"},
	{param: "kind", name: "Kind", values: []string{ledger.KindFor, ledger.KindThreshold, ledger.KindDisable, ledger.KindDelete, ledger.KindSays, ledger.KindAdd, ledger.KindUndo},
		labels: []string{"a new \"for\"", "a new threshold", "turning it off", "deleting it", "a fix to its alert text", "a new rule", "undoing a change"}},
	{param: "path", name: "Way", values: []string{ledger.PathGit, ledger.PathGrafana, ledger.PathRuler, ledger.PathLoki, ledger.PathAlarm, ledger.PathNone},
		labels: []string{"a pull request", "Grafana's API", "the ruler's API", "Loki's ruler's API", "the cloud's API", "for a person to make"}},
	{param: "by", name: "Made by", values: []string{ledger.MakerPerson, ledger.MakerAgent, ledger.MakerLapilli}, labels: []string{"a person", "an agent", "Lapilli itself"}},
	// The proposals made together, as a bulk proposal's result links to
	// them: these alone, maxValues of them.
	{param: "id", name: "Proposals", scope: true},
	// Those waiting for approval that are stale (stale=1), as their pages
	// say: worked out as they are read, never by the database.
	{param: "stale", name: "Proposals", labels: []string{"stale"}, flag: true},
}

// staleMost is how many proposals waiting for approval the list reads, the
// latest moved first, for those that are stale: more than a ledger keeps
// waiting at once, one a rule.
const staleMost = 10000

// staleLines are the proposals waiting for approval that are stale, for
// either reason (staleNow), of the rules named (every rule's for nil) and
// the proposals ids names when it names some, the latest moved first, each
// with what its evidence says now.
func (s *Server) staleLines(ctx context.Context, rules []string, ids []int64) ([]proposalLine, error) {
	heads, err := s.l.ProposalList(ctx, ledger.ProposalPick{Rules: rules, IDs: ids, States: []string{ledger.StateProposed}}, staleMost)
	if err != nil {
		return nil, err
	}
	ps := make([]ledger.Proposal, len(heads))
	for i, h := range heads {
		ps[i] = h.Proposal
	}
	ls, err := s.linesNow(ctx, ps)
	if err != nil {
		return nil, err
	}
	for i := range ls {
		ls[i].Have = heads[i].Approved
	}
	return slices.DeleteFunc(ls, func(l proposalLine) bool { return !l.staleNow() }), nil
}

// makerOf is who made a proposal, as the list's facet tells them apart and
// the database does (ledger.ProposalCounts).
func makerOf(p ledger.Proposal) string {
	switch {
	case p.Agent:
		return ledger.MakerAgent
	case p.MadeBy == ledger.FoldName(ledger.Proposer):
		return ledger.MakerLapilli
	}
	return ledger.MakerPerson
}

// countLines are proposals counted as the database counts them for the
// facets (ledger.ProposalCounts), by kind, way, state and maker.
func countLines(ls []proposalLine) []ledger.ProposalCount {
	n := map[ledger.ProposalCount]int{}
	for _, l := range ls {
		n[ledger.ProposalCount{Kind: l.Kind, Path: l.Path, State: l.State, Maker: makerOf(l.Proposal)}]++
	}
	out := make([]ledger.ProposalCount, 0, len(n))
	for c, k := range n {
		c.N = k
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b ledger.ProposalCount) int {
		return strings.Compare(a.Kind+"\x00"+a.Path+"\x00"+a.State+"\x00"+a.Maker, b.Kind+"\x00"+b.Path+"\x00"+b.State+"\x00"+b.Maker)
	})
	return out
}

// pickedLine reports whether a proposal is among what a pick picks of states,
// kinds, ways and makers, as the database picks them (ledger.ProposalList).
func pickedLine(q ledger.ProposalPick, l proposalLine) bool {
	in := func(vs []string, v string) bool { return len(vs) == 0 || slices.Contains(vs, v) }
	return in(q.States, l.State) && in(q.Kinds, l.Kind) && in(q.Paths, l.Path) && in(q.Makers, makerOf(l.Proposal))
}

// proposalsShown is how many proposals the list shows at most, saying so
// past them.
const proposalsShown = 200

// countValues are a count of proposals' values in a facet.
func countValues(c ledger.ProposalCount, param string) []string {
	switch param {
	case "state":
		return []string{stateGroups[c.State], c.State}
	case "kind":
		return []string{c.Kind}
	case "path":
		return []string{c.Path}
	case "by":
		return []string{c.Maker}
	}
	return nil
}

// proposalPick is what the list's facets pick, as the database reads it:
// a state's group as its states.
func proposalPick(p picks, rules []string) ledger.ProposalPick {
	q := ledger.ProposalPick{Rules: rules, IDs: pickedIDs(p), Kinds: p["kind"], Paths: p["path"], Makers: p["by"]}
	for _, v := range p["state"] {
		for _, st := range append(ledger.Unfinished(), ledger.StateApplied, ledger.StateUndone, ledger.StateRefused, ledger.StateFailed, ledger.StateDropped, ledger.StateAmended,
			ledger.StateExpired) {
			if (st == v || stateGroups[st] == v) && !slices.Contains(q.States, st) {
				q.States = append(q.States, st)
			}
		}
	}
	return q
}

// pickedIDs are the proposals the list's URL names by id (picksOf has read
// them, each a positive number).
func pickedIDs(p picks) []int64 {
	var out []int64
	for _, v := range p["id"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) proposalsPage(r *http.Request) (any, error) {
	ctx := r.Context()
	c := s.pageContext(r)
	// A proposal's team is its rule's: with a team, its rules alone, as
	// the ledger knows them.
	var rules []string
	if c.Team != "" {
		o, err := s.owners(ctx)
		if err != nil {
			return nil, err
		}
		rules = o.rulesOf(c.Team)
	}
	// The links made from what was asked: with the reader's own team taken
	// for them (c.Mine), none carries it, and the next page takes it again.
	p := picksOf(r.URL.Query(), proposalFacets)
	// Counted by the database, every proposal, however many (of those the
	// URL names, when it names some): the facets, and how many the list has.
	// The stale ones are worked out as they are read, and counted so.
	var stale []proposalLine
	var counts []ledger.ProposalCount
	var err error
	staleOnly := len(p["stale"]) > 0
	if staleOnly {
		if stale, err = s.staleLines(ctx, rules, pickedIDs(p)); err != nil {
			return nil, err
		}
		counts = countLines(stale)
	} else if counts, err = s.l.ProposalCountsOf(ctx, rules, pickedIDs(p)); err != nil {
		return nil, err
	}
	idx, pick := pickItems("/proposals", c, proposalFacets, p, len(counts), func(i int, param string) []string { return countValues(counts[i], param) },
		func(i int) int { return counts[i].N })
	v := proposalsView{On: s.cfg.Changes, Paused: s.changesPaused(), Limits: s.limits(), Need: s.approvals(), Approver: s.approver(r), Pick: pick,
		CanAdd: !s.cfg.ReadOnly && (s.role(r) >= editor || len(s.editsTeams(r)) > 0) && s.replaying()}
	for _, x := range counts {
		v.Total += x.N
	}
	for _, i := range idx {
		v.Shown += counts[i].N
	}
	// Picked by the database, in its order: those waiting for approval
	// first, then those under way, then the rest, each the latest moved
	// first, proposalsShown of them, said so past them.
	var heads []ledger.ProposalHead
	switch {
	case v.Shown > 0 && staleOnly:
		q := proposalPick(p, rules)
		for _, l := range stale {
			if pickedLine(q, l) {
				v.Lines = append(v.Lines, l)
			}
		}
		if len(v.Lines) > proposalsShown {
			v.Lines, v.More = v.Lines[:proposalsShown], true
		}
	case v.Shown > 0:
		if heads, err = s.l.ProposalList(ctx, proposalPick(p, rules), proposalsShown+1); err != nil {
			return nil, err
		}
		if len(heads) > proposalsShown {
			heads, v.More = heads[:proposalsShown], true
		}
		ps := make([]ledger.Proposal, 0, len(heads))
		for _, h := range heads {
			ps = append(ps, h.Proposal)
		}
		if v.Lines, err = s.linesNow(ctx, ps); err != nil {
			return nil, err
		}
		for k, h := range heads {
			v.Lines[k].Have = h.Approved
		}
	}
	v.NoRecipe = slices.ContainsFunc(v.Lines, func(l proposalLine) bool { return l.NoRecipe })
	if !staleOnly && slices.ContainsFunc(v.Lines, proposalLine.staleNow) {
		q := maps.Clone(p)
		q["stale"] = []string{"1"}
		v.StaleLink = pickURL("/proposals", c, proposalFacets, q)
	}
	switch {
	case v.Total == 0 && staleOnly:
		v.Empty = &emptyView{Icon: "proposals", Kind: "done", Title: "No proposal waiting for approval is stale.", Links: []emptyLink{{"Clear filters", pick.Clear}}}
	case v.Total == 0 && len(pickedIDs(p)) > 0:
		// Those the URL names aren't there, or not the team's.
		v.Empty = &emptyView{Icon: "proposals", Kind: "notfound", Title: "None of the proposals picked is here.", Links: []emptyLink{{"Clear filters", pick.Clear}}}
	case v.Total == 0 && c.Team != "":
		// The filters, and the team's chip with them, aren't offered:
		// the way to every team's is here.
		all := c
		all.Team, all.TeamSet = "", true
		v.Empty = &emptyView{Icon: "proposals", Kind: "done", Title: "No proposals of this team yet.",
			Text:  "A rule's page proposes a change to it, with its backtest; Lapilli proposes of itself with --changes, after the weekly digest.",
			Links: []emptyLink{{"Every team's", pickURL("/proposals", all, proposalFacets, p)}}}
	case v.Total == 0:
		v.Empty = &emptyView{Icon: "proposals", Kind: "done", Title: "No proposals yet.",
			Text: "A rule's page proposes a change to it, with its backtest; Lapilli proposes of itself with --changes, after the weekly digest."}
	case len(v.Lines) == 0 && !pick.Active && !staleOnly && !p.none("state"):
		// None open, as the list is unless asked: nothing to clear, the
		// closed ones a link away.
		q := maps.Clone(p)
		q["state"] = []string{"all"}
		v.Empty = &emptyView{Icon: "proposals", Kind: "done", Title: "No proposal is waiting for approval or under way.", Links: []emptyLink{{"Show the closed ones too", pickURL("/proposals", c, proposalFacets, q)}}}
	case len(v.Lines) == 0:
		v.Empty = &emptyView{Icon: "proposals", Kind: "notfound", Title: "No proposal matches these filters.", Links: []emptyLink{{"Clear filters", pick.Clear}}}
	}
	if v.Drafts, err = s.openDrafts(ctx, rules, c.Team != ""); err != nil {
		return nil, err
	}
	if s.cfg.Changes && s.role(r) < admin {
		label := "Pause changes"
		if v.Paused {
			label = "Resume changes"
		}
		v.PauseOff = &pageAction{Label: label, ID: "pause-why", Why: cmpOr(s.why(r), "Admins only")}
	}
	return v, nil
}

type proposalView struct {
	proposalLine
	Evidence evidence
	On       bool
	Paused   bool
	// What the reader may do with it, and the forms' keys for it. Closing
	// is an admin's drop of one past Lapilli's hands, with a reason;
	// Unwritten asks them to say a change sent to Grafana didn't reach it;
	// TwoAlike, that they settled in the console the two Google policies a
	// lost answer left (twoAlikeNote).
	CanApprove, CanUndo, CanDrop bool
	// Bearer says the reader is signed in by a bearer token, as an API
	// client is, which no approval or undo is taken from.
	Bearer                       bool
	Closing, Unwritten, TwoAlike bool
	Approve, Undo                string
	// Danger is where it is dropped, or closed, which asks why; Comments,
	// what was said of it.
	Danger   dangerView
	Comments commentsView
	// Why the reader can't approve it, when they are an approver; Next
	// which approval theirs would be.
	Own, Done bool
	Next      int
	// Policy says Lapilli approved it itself, with fewer approvals kept
	// than it needs (fewer are needed now than when it was made), at
	// PolicyAt: the Approval card counts it with the people's.
	Policy   bool
	PolicyAt time.Time
	// Body is the change as a pull request's description: for a person to
	// make, when it has no path.
	Body string
	Task *ledger.Task

	// The page (docs/design/ui.md): Head, what it changes, in words; Diff,
	// the rule as it is and as proposed, in the options asked, and
	// DiffLinks the others; File, the file's diff a pull request carries,
	// with the file's name; Backtest, as a table; Steps, what happened to
	// it, StepsCut that the oldest may be gone.
	Head      proposalHead
	Diff      diffShown
	DiffLinks [2][]diffLink
	File      string
	FileRows  []diffRow
	Backtest  *btTable
	// Track is how the changes measured came out against their backtests,
	// and TrackRule the rule's own: nil when none, under a backtest.
	Track, TrackRule *verdict.TrackRecord
	Steps            []proposalStep
	StepsCut         bool
	// StepsOlder says older steps than those shown are kept, past the
	// latest stepsMost.
	StepsOlder bool
	StepsMost  int
	// Expires is when it closes unless someone approves it first
	// (--proposals-expire); zero for never.
	Expires time.Time
	// What the reader may not do, each shown disabled with why: approve
	// it, ask for it to be undone, drop or close it, make it a task.
	ApproveOff, UndoOff, DropOff, TaskOff *pageAction
	// CanAgain is the form to backtest it again: an editor's, of one
	// waiting for approval that waits for it (StaleWhy); AgainOff, the
	// button disabled with why, to anyone else.
	CanAgain bool
	AgainOff *pageAction
	// CanTask is the form to make it a task: an editor's, or its team's
	// editors', by the check the write makes.
	CanTask bool
	// Read is what the reader says they read before approving: the
	// backtest, or, with none, the change and its evidence.
	Read string
	// Undoes is, for an undo, the change it undoes.
	Undoes *undoneOf
	// MayApprove is, waiting for approval, who may approve it.
	MayApprove *mayApprove
	// Add is, of a rule added, where it goes and what it is held to.
	Add *addView
	// Check is, of a change in effect, what the incidents since say of it
	// (changescheck.go).
	Check *checkView
	// Box is what the page says of the box that has a change taken back,
	// and TookBack, of an undo Lapilli made, what it made it for
	// (takeback.go).
	Box      takeBackView
	TookBack *tookBackView
	// What its team's boundaries say of it now (bounds.go).
	proposalBounds
}

// undoneOf is the change an undo undoes, as the undo's page names it: its
// id, and whether an agent proposed it, for whom.
type undoneOf struct {
	ID    int64
	Agent bool
	For   string
}

func (s *Server) proposalPage(r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := s.l.ProposalByID(ctx, pathID(r))
	if err != nil {
		return nil, err
	}
	lines, err := s.linesNow(ctx, []ledger.Proposal{p})
	if err != nil {
		return nil, err
	}
	v := proposalView{proposalLine: lines[0], Evidence: proposalEvidence(p), On: s.cfg.Changes, Paused: s.changesPaused(), Next: len(p.Approvals) + 1}
	// When it closes, waiting with no approval, with --proposals-expire:
	// counted from when it began to wait (ledger.WaitingSince).
	if p.State == ledger.StateProposed && s.cfg.ProposalsExpire > 0 && len(p.Approvals) == 0 {
		v.Expires = p.Updated.Add(s.cfg.ProposalsExpire)
	}
	if p.Kind == ledger.KindUndo {
		v.Need = 1 // approved by whoever asked for it
		// Lapilli's own, by those who approved the box.
		if v.Evidence.TakenBack != nil {
			v.Need = len(p.Approvals)
		}
	}
	user := s.user(r)
	if id, ok := whoOf(r); ok && id.by == byBearer {
		v.Bearer = true
	}
	if s.approverOf(r, p) {
		me := ledger.FoldName(user)
		v.Own = ledger.FoldName(p.MadeBy) == me || p.Via != "" && ledger.FoldName(p.Via) == me
		v.Done = slices.ContainsFunc(p.Approvals, func(a ledger.Approval) bool { return ledger.FoldName(a.By) == me })
		// A stale one is held until it is backtested again (postApprove),
		// and a rule added that breaks what it is held to.
		if p.State == ledger.StateProposed && p.Path != ledger.PathNone && !v.Own && !v.Done && !v.Bearer && v.StaleWhy == nil && v.AddHeld == "" && !v.CantTell {
			v.CanApprove, v.Approve = true, s.formKey(p, user, "approve")
		}
		if undoable(p) && !v.Bearer {
			v.CanUndo, v.Undo = true, s.formKey(p, user, "undo")
		}
	}
	v.CanDrop = slices.Contains(s.droppable(r), p.State) || slices.Contains(s.ownDroppable(r, p), p.State)
	v.Closing = v.CanDrop && slices.Contains(closing, p.State)
	v.Unwritten = v.Closing && p.State == ledger.StateApplying
	v.TwoAlike = v.Unwritten && p.Path == ledger.PathAlarm && strings.HasPrefix(p.Reason, twoAlikeNote)
	v.Danger = s.dropDanger(r, v)
	if v.Comments, err = s.commentsView(r, "proposal", fmt.Sprint(p.ID)); err != nil {
		return nil, err
	}
	// Backtested again when stale, or when its backtest can't tell: the way
	// out of the hold once the rule has fired.
	v.CanAgain = (v.StaleWhy != nil || v.CantTell) && (s.role(r) >= editor || s.teamEditsProposal(r, p))
	v.CanTask = p.TaskID == 0 && (s.role(r) >= editor || s.teamEditsProposal(r, p))
	v.Body = s.prBody(v.proposalLine)
	if p.TaskID != 0 {
		if t, err := s.l.TaskByID(ctx, p.TaskID); err == nil {
			v.Task = &t
		}
	}
	var was time.Duration
	known := false
	if p.Kind == ledger.KindFor && p.BeforeHash != "" {
		if was, known, err = s.forWas(ctx, p); err != nil {
			return nil, err
		}
	}
	v.Head = headOf(p, v.Evidence, was, known)
	o := diffOptsOf(r.URL.Query())
	ds, whole := lineDiff(shownLines(p.Before), shownLines(p.After))
	v.Diff = diffShown{D: shapeDiff(ds, whole, o), Old: "Now", New: "As proposed"}
	if p.Kind == ledger.KindUndo {
		v.Diff.Old, v.Diff.New = "As the change left it", "As it was before"
	}
	c := s.pageContext(r)
	path := fmt.Sprintf("/proposals/%d", p.ID)
	v.DiffLinks = diffLinks(o, func(diff, context string) string { return c.Link(path+"#change", "diff", diff, "context", context) })
	if p.Path == ledger.PathGit && p.Diff != "" {
		v.File, v.FileRows = s.docName(p.Source), fileRows(p.Diff)
	}
	v.Backtest = btTableOf(v.Evidence.Backtest, v.NoRecord)
	if v.Backtest != nil && v.Backtest.Cant != "" {
		// Neither version fired in the replay: but the ledger may say
		// the rule did, over the span (the history read had nothing).
		if v.Backtest.Recorded, err = s.l.CountRuleFirings(ctx, p.Rule, v.Backtest.From, v.Backtest.To); err != nil {
			return nil, err
		}
	}
	if v.Add, err = s.addViewOf(ctx, v.proposalLine, v.Evidence); err != nil {
		return nil, err
	}
	if p.Kind == ledger.KindUndo {
		// What it undoes is the change's: its backtest read the other way,
		// who made it; nothing of why it was made is the asker's.
		v.Undoes = &undoneOf{ID: p.Follows}
		v.Evidence, v.Backtest = undoEvidence(v.Evidence), nil
		if was, err := s.l.ProposalByID(ctx, p.Follows); err == nil {
			wev := proposalEvidence(was)
			v.Undoes.Agent, v.Undoes.For = was.Agent, was.MadeBy
			v.Evidence.Cloud = wev.Cloud // how the page names where it is
			no, err := s.spanNoRecord(ctx, wev.Backtest)
			if err != nil {
				return nil, err
			}
			v.Backtest = btUndoOf(wev.Backtest, p.Follows, no)
		} else if !errors.Is(err, ledger.ErrNotFound) {
			return nil, err
		}
	}
	if v.Backtest != nil {
		if v.Track = s.trackRecordShown(ctx); v.Track != nil {
			if t, err := s.trackRecord(ctx, p.Rule); err == nil && t.Measured > 0 {
				v.TrackRule = t
			}
		}
	}
	v.Read = "I have read the backtest"
	if v.Backtest == nil {
		v.Read = "I have read the change and its evidence"
	}
	v.StepsMost = stepsMost
	if v.Steps, v.StepsCut, v.StepsOlder, err = s.stepsOf(r, p); err != nil {
		return nil, err
	}
	for i := range v.Steps {
		v.Steps[i].NoRecipe = v.NoRecipe
	}
	v.Policy, v.PolicyAt = policyApproval(v.Steps, len(p.Approvals), v.Need)
	if err := s.boundsOf(r, p, &v); err != nil {
		return nil, err
	}
	s.offs(r, p, &v)
	v.MayApprove = s.mayApproveOf(r, p, v.Need)
	if v.Check, err = s.checkOf(ctx, p); err != nil {
		return nil, err
	}
	if err := s.takeBackShown(r, p, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// policyApproval says whether Lapilli approved a proposal itself, and when:
// a step of its own moved it to approved, or approved it as fewer approvals
// are needed, with fewer approvals kept than are needed. The people's
// approvals are all that are kept, so without this the card would say none
// had approved a change its history says was approved.
func policyApproval(steps []proposalStep, kept, need int) (bool, time.Time) {
	if kept >= need {
		return false, time.Time{}
	}
	// Steps are oldest first; waiting again for approval takes it back.
	var at time.Time
	for _, st := range steps {
		switch {
		case st.Kind == "demoted":
			at = time.Time{}
		case st.By == ledger.Proposer && (st.Kind == "promoted" || st.Kind == "state" && st.State == ledger.StateApproved):
			at = st.At
		}
	}
	return !at.IsZero(), at
}

// Counted is how many approvals it has toward the number asked for: the
// people's. Lapilli's by policy is told on a line of its own, not counted:
// --approvals may have been raised since, and then "2 of 3" would count
// Lapilli as one more person.
func (v proposalView) Counted() int { return v.Have }

// ByLapilli says Lapilli itself made it, which a page names as it is.
func (l proposalLine) ByLapilli() bool { return l.MadeBy == ledger.Proposer }

// undoable reports whether a proposal's change can be undone from its
// page: applied, by a path Lapilli carries out, and not an undo itself.
func undoable(p ledger.Proposal) bool {
	return p.State == ledger.StateApplied && p.Kind != ledger.KindUndo && p.Path != ledger.PathNone
}

// shownLines are a rule's text, as a proposal shows it, in lines: a first
// line that names the rule and its group, which never has the group's
// parentheses empty, as one kept before a rule with no group said it.
func shownLines(text string) []string {
	ls := textLines(text)
	if len(ls) > 0 {
		ls[0] = strings.TrimSuffix(ls[0], " ()")
	}
	return ls
}

// textLines are a text's lines, a last empty one left out: none for none.
func textLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// prBody is a proposal as a pull request's description, in English, as
// what is written in a repository is: with what its evidence says now
// (linesNow), its for_outlasts and its backtest's record.
func (s *Server) prBody(l proposalLine) string {
	p := l.Proposal
	ev := proposalEvidence(p)
	var b strings.Builder
	// The rule's name, as every name and text from a rule's source here, as
	// code: one chosen by whoever writes that source mentions no one, and
	// shows no image or link, in the pull request or the task made of it.
	// Lapilli's own numbers are said without #, which the host reads as
	// its own issue of that number.
	fmt.Fprintf(&b, "Lapilli proposal %d: %s, for the rule %s.\n\n", p.ID, kindText(p.Kind), mdCode(p.Rule))
	if p.Kind == ledger.KindUndo {
		// Nothing of why the change was made, nor its backtest, which says
		// what it did: an undo made before kept them.
		ev = undoEvidence(ev)
		fmt.Fprintf(&b, "It puts back the rule as it was before Lapilli proposal %d changed it.\n\n", p.Follows)
		if x := ev.TakenBack; x != nil {
			by := make([]string, 0, len(p.Approvals))
			for _, a := range p.Approvals {
				by = append(by, fmt.Sprintf("%s on %s", mdCode(a.By), a.At.UTC().Format("2006-01-02 15:04 MST")))
			}
			fmt.Fprintf(&b, "Lapilli takes the change back: proposal %d missed the incident %s, which the rule as it was would have caught. Approved in advance, with that change, by %s.\n\n",
				p.Follows, mdIDs([]string{x.Incident}), strings.Join(by, " and "))
		}
	}
	if p.Agent {
		b.WriteString("Proposed by an agent, for a person to check.\n\n")
	}
	if bt := ev.Backtest; bt != nil && l.NoRecord {
		// Counted, not judged, as --compare says of such a period.
		fmt.Fprintf(&b, "Backtest from %s to %s: fired %d times as it is, %d as proposed. %s %s\n\n",
			bt.From.Format("2006-01-02"), bt.To.Format("2006-01-02"), bt.Before.Firings, bt.After.Firings, verdict.NoRecordCompared, noRecordFewer)
	} else if bt != nil && l.CantTell {
		fmt.Fprintf(&b, "Backtest from %s to %s: it can't tell what the change does (neither version fired).\n\n",
			bt.From.Format("2006-01-02"), bt.To.Format("2006-01-02"))
	} else if bt != nil {
		fmt.Fprintf(&b, "Backtest from %s to %s: fired %d times, %d catching an incident, as it is; %d and %d as proposed.",
			bt.From.Format("2006-01-02"), bt.To.Format("2006-01-02"), bt.Before.Firings, bt.Before.White, bt.After.Firings, bt.After.White)
		if len(bt.Lost) > 0 {
			fmt.Fprintf(&b, " Missed as proposed: %s.", mdIDs(bt.Lost))
		}
		if len(bt.Later) > 0 {
			fmt.Fprintf(&b, " Caught later: %s.", mdIDs(bt.Later))
		}
		b.WriteString("\n\n")
	}
	if ids := ev.EarlierMissed(); len(ids) > 0 {
		fmt.Fprintf(&b, "An earlier backtest said that as proposed it misses: %s.\n\n", mdIDs(ids))
	}
	if rec := ev.Record; rec != nil {
		fmt.Fprintf(&b, "Over %d weeks it fired %d times, %d catching an incident; it caught %d incidents, %d first, %d that no other rule caught.\n\n",
			rec.Weeks, rec.Firings, rec.White, rec.Incidents, rec.First, rec.Alone)
		b.WriteString("A rule may wait for a rare incident, and incidents nobody wrote down count against it.\n\n")
	}
	if ev.Incident != "" {
		// An ID the ledger has, as code: nothing in it is read as markdown.
		fmt.Fprintf(&b, "Made for the incident %s, which nothing caught.\n\n", mdIDs([]string{ev.Incident}))
	}
	if f := ev.Finding; f != nil {
		fmt.Fprintf(&b, "It answers the content check's %s: %s", f.Kind, f.Key)
		if f.Detail != "" {
			fmt.Fprintf(&b, " (%s)", mdCode(clip(f.Detail, 300)))
		}
		b.WriteString(".\n\n")
	}
	if p.Kind == ledger.KindSays {
		b.WriteString("It changes what the alert says, not when it fires.\n\n")
	}
	if x := ev.Add; p.Kind == ledger.KindAdd && x != nil {
		// What it is held to, each a line: Lapilli's words and numbers,
		// what holds it as code.
		b.WriteString("It adds the rule, held to its expectations before it was approved: replayed with nothing beside it,\n\n")
		for _, it := range x.Items {
			fmt.Fprintf(&b, "- %s %s: %s, %s\n", mdCode(it.What), mdCode(it.Held), mdCode(it.Value), it.State)
		}
		b.WriteString("\nOnce it is added, its expectations go where an accepted draft of them goes.\n\n")
	}
	o := ev.Outlasts
	if l.read {
		o = l.Outlasts // as it is read now, whichever lapilli made it
	}
	if o != nil {
		b.WriteString(o.Proposed() + "\n\n")
	}
	fmt.Fprintf(&b, "```diff\n%s```\n", strings.ReplaceAll(p.Diff, "```", "'''"))
	if s.cfg.ExternalURL != "" {
		fmt.Fprintf(&b, "\n%s/proposals/%d\n", strings.TrimRight(s.cfg.ExternalURL, "/"), p.ID)
	}
	return b.String()
}

// mdID makes an incident's ID one code span of a pull request's
// description, as its own line: no backtick in it to end the span, and no
// line break to end the line, so nothing in it (a mention, a link, a
// heading) is read as Markdown.
var mdID = strings.NewReplacer("`", "'", "\r", " ", "\n", " ")

// mdIDs are incidents' IDs, each a code span (mdID), joined; one with
// nothing in it is "(none)", as an empty code span is two backticks.
func mdIDs(ids []string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = mdCode(id)
	}
	return strings.Join(out, ", ")
}

// mdCode is a name or a text from outside as one code span (mdID), so
// that nothing in it (a mention, a link, an image, HTML) is read as
// Markdown; one with nothing in it is "(none)". It is cut to mdMost bytes
// first, so that the span is a line's part, never a line cut in two. A
// recipe makes the description the commit's message too, which isn't
// Markdown: it links nothing there either (linkFree).
func mdCode(s string) string {
	if len(s) > mdMost {
		s = clip(s, mdMost) + "…"
	}
	if x := mdID.Replace(s); strings.TrimSpace(x) != "" {
		return "`" + linkFree(x) + "`"
	}
	return "(none)"
}

// mdMost is how much of a name or a text from outside a pull request's
// description, or a task's, holds: more than a rule's name is.
const mdMost = 512

// mdCut is a description in Markdown cut to n bytes at most at a line's
// end, never within one, so that no code span is cut open and what it
// holds read as Markdown after it; a fenced block cut open is closed.
func mdCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n-len("```\n")]
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[:i+1]
	} else {
		s = ""
	}
	open := false
	for line := range strings.Lines(s) {
		if strings.HasPrefix(line, "```") {
			open = !open
		}
	}
	if open {
		s += "```\n"
	}
	return s
}

// kindText is what a kind of proposal does, in English.
func kindText(kind string) string {
	switch kind {
	case ledger.KindFor:
		return "a new \"for\""
	case ledger.KindThreshold:
		return "a new threshold"
	case ledger.KindDisable:
		return "turning it off"
	case ledger.KindDelete:
		return "deleting it"
	case ledger.KindSays:
		return "a fix to its alert text"
	case ledger.KindUndo:
		return "undoing a change"
	case ledger.KindAdd:
		return "a new rule"
	}
	return kind
}

// postProposal makes a proposal from a rule's page.
func (s *Server) postProposal(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if r.PostFormValue("kind") == ledger.KindAdd {
		s.postAddProposal(w, r)
		return
	}
	q := ask{Rule: r.PostFormValue("rule"), Kind: r.PostFormValue("kind"), From: "person"}
	if q.Kind == kindRetire {
		// The bulk proposal's and MCP's: a rule's page's form names the
		// kind it proposes.
		s.oops(w, r, bad("a proposal's kind is for, threshold, disable, delete or says"))
		return
	}
	if v := r.PostFormValue("for"); v != "" {
		d, err := ParseDuration(v)
		if err != nil {
			s.oops(w, r, bad("for %q: want a duration like 15m", v))
			return
		}
		q.For = d
	}
	if v := r.PostFormValue("value"); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			s.oops(w, r, bad("threshold %q: want a number", v))
			return
		}
		// Where the number is in the expression: an offset, never past
		// what an int holds on any platform.
		b := formInt(r, "bound")
		if b < 0 || b > math.MaxInt32 {
			s.oops(w, r, bad("its condition has no such number to change"))
			return
		}
		q.Bound, q.Value = int(b), n
	}
	if from := r.PostFormValue("from"); slices.Contains([]string{"suggestion", "near miss", "spare", "silent"}, from) {
		q.From = from
	}
	q.Incident = strings.TrimSpace(r.PostFormValue("incident"))
	if q.Kind == ledger.KindSays {
		// A browser sends a text area's lines ending in CR LF.
		q.Annotation, q.Text = r.PostFormValue("annotation"), strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n")
		q.Unset, q.Check = r.PostFormValue("unset") == "1", r.PostFormValue("check")
		if q.Check != "" {
			q.From = "content check"
		}
	}
	id, err := s.proposeOne(r.Context(), q, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	back(w, r, fmt.Sprintf("/proposals/%d", id))
}

// proposalForm is the proposal a form names, as the form expects it.
func (s *Server) proposalForm(r *http.Request, what string) (ledger.Proposal, error) {
	if err := form(r); err != nil {
		return ledger.Proposal{}, err
	}
	p, err := s.l.ProposalByID(r.Context(), pathID(r))
	if err != nil {
		return p, err
	}
	if !s.formKeyOK(p, s.user(r), what, r.PostFormValue("key")) {
		return p, errNotAForm
	}
	return p, nil
}

func (s *Server) postApprove(w http.ResponseWriter, r *http.Request) {
	p, err := s.proposalForm(r, "approve")
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if p.Path == ledger.PathNone {
		s.oops(w, r, bad("this change is for a person to make where the rule is written: its diff is on its page"))
		return
	}
	// Approving says the approver read what it would do: the box on the
	// page, ticked, is checked here too.
	if r.PostFormValue("read") != "1" {
		s.oops(w, r, errNotRead)
		return
	}
	// Its team's boundaries, now: whose it is, a freeze, who approves it.
	if err := s.mayApproveNow(r, p); err != nil {
		s.oops(w, r, err)
		return
	}
	// One that waits to be backtested again is held until it is: its page
	// offers no form, and one shown before it was found stale is refused
	// here. One whose rule changed since is refused when it is checked
	// again, read where it is kept, as before.
	ls, err := s.linesNow(r.Context(), []ledger.Proposal{p})
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if ls[0].StaleWhy != nil {
		s.oops(w, r, errHeld)
		return
	}
	// A rule added is approved only held to what it is to do, none of it
	// broken, its backtest replayed to the end.
	if ls[0].AddHeld != "" {
		s.oops(w, r, errAddHeld)
		return
	}
	// One whose backtest can't tell what it does is approved on no
	// evidence: its page offers no form, and one shown before it was
	// backtested is refused here.
	if ls[0].CantTell {
		s.oops(w, r, errCantTell)
		return
	}
	// Ticked to be taken back: only where its page offers the box.
	approve := s.l.Approve
	if r.PostFormValue("take_back") == "1" {
		ok, err := s.tickable(r.Context(), p)
		if err != nil {
			s.oops(w, r, err)
			return
		}
		if !ok || len(p.Approvals) > 0 {
			s.oops(w, r, errNotTickable)
			return
		}
		approve = s.l.ApproveTakingBack
	}
	// As it was shown, and read here: backtested again meanwhile, it
	// moved, and the ledger refuses it.
	if _, err := approve(r.Context(), p.ID, s.user(r), s.approvals(), p.Updated); err != nil {
		s.oops(w, r, err)
		return
	}
	s.poke() // to carry it out
	back(w, r, fmt.Sprintf("/proposals/%d", p.ID))
}

// postUndo asks for an applied change to be undone: the rule written back
// as it was kept, checked as any change is, by the same path.
func (s *Server) postUndo(w http.ResponseWriter, r *http.Request) {
	p, err := s.proposalForm(r, "undo")
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if p.State != ledger.StateApplied || p.Kind == ledger.KindUndo || p.Path == ledger.PathNone {
		s.oops(w, r, ledger.ErrMoved)
		return
	}
	// Asking is the undo's approval, one approver's: it takes the box
	// ticked, checked here too, as approving does.
	if r.PostFormValue("read") != "1" {
		s.oops(w, r, errNotReadUndo)
		return
	}
	// Asked for as approving is: not while a freeze holds it, by an
	// approver of every team or of its team now, which it keeps.
	if err := s.mayApproveNow(r, p); err != nil {
		s.oops(w, r, err)
		return
	}
	uev := s.undoOf(p)
	if uev.ownedBy, err = s.ownedNow(r.Context(), p); err != nil {
		s.oops(w, r, err)
		return
	}
	u, err := s.undoProposal(p, uev)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	id, err := s.l.Undo(r.Context(), u, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	s.poke()
	back(w, r, fmt.Sprintf("/proposals/%d", id))
}

// errNoFileKept is a change by pull request whose file as it was isn't
// kept, so no undo of it can be written.
var errNoFileKept = bad("the file as it was isn't kept, so the change can't be undone here: revert it in the repository")

// undoProposal is the undo of p, an applied change, with its evidence uev:
// a person's, and Lapilli's own (takeback.go).
func (s *Server) undoProposal(p ledger.Proposal, uev evidence) (ledger.Proposal, error) {
	ev, err := json.Marshal(uev)
	if err != nil {
		return ledger.Proposal{}, err
	}
	u := ledger.Proposal{Rule: p.Rule, Kind: ledger.KindUndo, Path: p.Path, Follows: p.ID, Source: p.Source,
		Before: p.After, BeforeHash: p.AfterHash, After: p.Before, Backup: p.Backup, Evidence: ev}
	// Undone, the rule is as it was; a deletion undone, it is back.
	u.AfterHash = p.BeforeHash
	if p.Kind == ledger.KindDelete {
		u.BeforeHash = ""
	}
	if p.Kind == ledger.KindAdd && p.Path == ledger.PathAlarm {
		// A Google policy added is named as the create answered: its
		// document keeps the name.
		if m, err := decodeTree([]byte(p.Document)); err == nil && str(m["name"]) != "" {
			u.Source = str(m["name"])
		}
	}
	switch p.Path {
	case ledger.PathGit:
		// The file as the change left it, back as it was.
		u.DocHash, u.Document, u.Diff = rules.Hash([]byte(p.Document)), p.Backup, rules.Diff(s.docName(p.Source), []byte(p.Document), []byte(p.Backup))
		if p.Backup == "" {
			return u, errNoFileKept
		}
	default:
		u.Diff = rules.Diff(p.Rule, []byte(p.After), []byte(p.Before))
	}
	return u, nil
}

// droppable are the states of a proposal the reader may drop: an editor's,
// one waiting for approval or to be carried out; an approver's or an
// admin's, also one checked and waiting for a recipe, which would otherwise
// wait as long as no recipe runs, and hold up its rule; an admin's, also
// one whose pull request is open or merged, or sent to Grafana or a ruler
// and not read back, closed with a reason (closing).
func (s *Server) droppable(r *http.Request) []string {
	if s.cfg.ReadOnly {
		return nil
	}
	var out []string
	if s.role(r) >= editor || s.approver(r) {
		out = append(out, ledger.StateProposed, ledger.StateApproved)
	}
	if s.approver(r) || s.role(r) == admin {
		out = append(out, ledger.StateReady)
	}
	if s.role(r) == admin {
		out = append(out, closing...)
	}
	return out
}

// closing are the states an admin closes a proposal from, saying why: past
// Lapilli's hands, a pull request open or merged and never read back, or a
// change Grafana can't be read back for, would hold up its rule for ever.
var closing = []string{ledger.StateOpened, ledger.StateMerged, ledger.StateApplying}

// postDrop drops a proposal. One handed to a recipe that opened a pull
// request meanwhile is left: the recipe is told it moved on, and the pull
// request is for a person to close. An admin closes one past Lapilli's
// hands with a reason: its pull request, open or merged, is left as it is;
// one sent to Grafana is read back first, and closed, failed, only if it
// still can't be and the admin says the change didn't reach Grafana.
func (s *Server) postDrop(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	from := s.droppable(r)
	ctx := r.Context()
	id := pathID(r)
	p, err := s.l.ProposalByID(ctx, id)
	if len(from) == 0 && err == nil {
		from = s.ownDroppable(r, p) // a team's editor's own (bounds.go)
	}
	if len(from) == 0 {
		s.oops(w, r, s.forbiddenTo(r, editor))
		return
	}
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// Dropping, like closing, asks first and asks why: the proposal's page
	// comes back with what was typed.
	fp := formPage{name: "proposal", view: s.proposalPage, path: fmt.Sprintf("/proposals/%d", id), pathID: fmt.Sprint(id), form: "delete", anchor: "#danger",
		labels: map[string]string{"reason": "Why", "ack": "Confirm", "settled": "Confirm", "unwritten": "Confirm"}}
	why := strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return ' '
		}
		return c
	}, r.PostFormValue("reason")))
	if !slices.Contains(closing, p.State) {
		// Moved past Lapilli's hands meanwhile, it is closed only with a reason.
		var errs []fieldErr
		if !acked(r) {
			errs = append(errs, errNotAcked)
		}
		if why == "" || utf8.RuneCountInString(why) > 400 {
			errs = append(errs, fieldBad("reason", "say why it is dropped, in 400 characters at most"))
		}
		if len(errs) > 0 {
			s.formFail(w, r, fp, errs...)
			return
		}
		open := slices.DeleteFunc(slices.Clone(from), func(st string) bool { return slices.Contains(closing, st) })
		if _, err := s.l.Move(ctx, id, open, ledger.StateDropped, s.user(r), ledger.Step{Reason: "dropped: " + why}); err != nil {
			s.oops(w, r, err)
			return
		}
		back(w, r, fmt.Sprintf("/proposals/%d", id))
		return
	}
	if !slices.Contains(from, p.State) {
		s.oops(w, r, s.forbidden(admin))
		return
	}
	var errs []fieldErr
	if !acked(r) {
		errs = append(errs, errNotAcked)
	}
	if why == "" || utf8.RuneCountInString(why) > 400 {
		errs = append(errs, fieldBad("reason", "say why it is closed, in 400 characters at most"))
	}
	if len(errs) > 0 {
		s.formFail(w, r, fp, errs...)
		return
	}
	step := ledger.Step{Reason: "closed by an admin: " + why}
	to := ledger.StateDropped
	if p.State == ledger.StateApplying {
		// What Grafana reads back wins over what anyone says of it.
		if err := s.settleOne(ctx, p); err != nil {
			s.oops(w, r, err)
			return
		}
		if p, err = s.l.ProposalByID(ctx, id); err != nil {
			s.oops(w, r, err)
			return
		}
		if p.State != ledger.StateApplying {
			back(w, r, fmt.Sprintf("/proposals/%d", id)) // read back: its page says what became of it
			return
		}
		if p.Path == ledger.PathAlarm && strings.HasPrefix(p.Reason, twoAlikeNote) {
			// It reached the cloud, twice alike: what a person did there
			// settles it, not that it didn't reach it.
			if r.PostFormValue("settled") != "1" {
				s.formFail(w, r, fp, fieldBad("settled", "two policies alike are in the project, and which is Lapilli's isn't known: close it only once you settled them in the console, and say so"))
				return
			}
			step.Reason = "closed by an admin, who settled in the console the two policies alike a lost answer left: " + why
			if _, err := s.l.Move(ctx, id, []string{p.State}, ledger.StateFailed, s.user(r), step); err != nil {
				s.oops(w, r, err)
				return
			}
			back(w, r, fmt.Sprintf("/proposals/%d", id))
			return
		}
		if r.PostFormValue("unwritten") != "1" {
			switch p.Path {
			case ledger.PathRuler, ledger.PathLoki:
				s.formFail(w, r, fp, fieldBad("unwritten", "the ruler can't be read back, so whether the change was written isn't known: close it only if you know it didn't reach the ruler, and say so"))
			case ledger.PathAlarm:
				s.formFail(w, r, fp, fieldBad("unwritten", "the cloud can't be read back, so whether the change was written isn't known: close it only if you know it didn't reach the cloud, and say so"))
			default:
				s.formFail(w, r, fp, fieldBad("unwritten", "Grafana can't be read back, so whether the change was written isn't known: close it only if you know it didn't reach Grafana, and say so"))
			}
			return
		}
		to, step.Reason = ledger.StateFailed, "closed by an admin, who says the change didn't reach Grafana: "+why
		switch p.Path {
		case ledger.PathRuler, ledger.PathLoki:
			step.Reason = "closed by an admin, who says the change didn't reach the ruler: " + why
		case ledger.PathAlarm:
			step.Reason = "closed by an admin, who says the change didn't reach the cloud: " + why
		}
	}
	if _, err := s.l.Move(ctx, id, []string{p.State}, to, s.user(r), step); err != nil {
		s.oops(w, r, err)
		return
	}
	back(w, r, fmt.Sprintf("/proposals/%d", id))
}

// postProposalTask makes a proposal into a task, which carries it.
func (s *Server) postProposalTask(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	ctx := r.Context()
	p, err := s.l.ProposalByID(ctx, pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// A team's editor makes one of their team's proposals a task, as they
	// may add a task about its rule.
	if err := s.proposalInScope(r, p); err != nil {
		s.oops(w, r, err)
		return
	}
	if p.TaskID != 0 {
		back(w, r, fmt.Sprintf("/tasks/%d", p.TaskID))
		return
	}
	kind := "tune"
	if p.Kind == ledger.KindDisable || p.Kind == ledger.KindDelete {
		kind = "retire"
	}
	ls, err := s.linesNow(ctx, []ledger.Proposal{p})
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// None of its links: a task's link is its tracker's issue, which the
	// tracker job opens for a task without one. Its page shows the
	// proposal's pull request, through the proposal. The proposal's number
	// is said without #, as prBody says it: the tracker job makes the title
	// its issue's, where #12 is the host's issue or pull request 12,
	// mentioned. The task is the proposal's by its id (TaskID), and its
	// issue the task's by the marker in its text, neither by the title: a
	// task titled "Proposal #12: ..." before stays the proposal's.
	t := ledger.Task{Title: clip(tr(lang(r), "Proposal %d: %s, %s", p.ID, tr(lang(r), kindText(p.Kind)), p.Rule), 200), Kind: kind, Rule: p.Rule,
		Body: mdCut(s.prBody(ls[0]), 10000)}
	// Its rule's team's, as a task about the rule is when its page makes it.
	if o, err := s.owners(ctx); err == nil {
		t.TeamID = o.rule[p.Rule]
	}
	id, err := s.l.PutTask(ctx, t, s.user(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if err := s.l.SetProposalTask(ctx, p.ID, id); err != nil {
		s.oops(w, r, err)
		return
	}
	back(w, r, fmt.Sprintf("/tasks/%d", id))
}

// postChangesPaused is the admin's switch: on, nothing is carried out or
// handed to a recipe, at once.
func (s *Server) postChangesPaused(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	on := r.PostFormValue("paused") == "1"
	what := "changes to the rules resumed"
	if on {
		what = "changes to the rules paused"
	}
	// Who turned it is in the changes, not the log.
	if err := s.l.SetSwitch(r.Context(), pausedKey, on, s.user(r), what); err != nil {
		s.oops(w, r, err)
		return
	}
	s.changes.paused.Store(on)
	s.log.Info("changes to the rules", "paused", on)
	// Back to the page it was asked on, saying so: Settings' tab, or the
	// proposals.
	if to := r.PostFormValue("back"); to != "" {
		to, frag, _ := strings.Cut(to, "#")
		to = safeBack(to, "/proposals")
		if frag != "" {
			to += "#" + frag
		}
		s.wrote(w, r, to, "settings", 0)
		return
	}
	back(w, r, "/proposals")
}

func (s *Server) apiProposals(w http.ResponseWriter, r *http.Request) {
	q := ledger.ProposalQuery{Rule: r.URL.Query().Get("rule"), Limit: 200}
	if st := r.URL.Query().Get("state"); st != "" {
		q.States = strings.Split(st, ",")
	}
	ps, err := s.l.Proposals(r.Context(), q)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	for i := range ps {
		ps[i].Document = "" // on its own page
	}
	// With what each one's evidence says now (proposalJSON).
	ls, err := s.linesNow(r.Context(), ps)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	out := make([]proposalJSON, 0, len(ls))
	for _, l := range ls {
		out = append(out, proposalJSONOf(l))
	}
	writeJSON(w, map[string]any{"proposals": out, "changes": s.cfg.Changes, "paused": s.changesPaused()})
}

func (s *Server) apiProposal(w http.ResponseWriter, r *http.Request) {
	p, err := s.l.ProposalByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	ls, err := s.linesNow(r.Context(), []ledger.Proposal{p})
	if err != nil {
		s.oops(w, r, err)
		return
	}
	out := proposalJSONOf(ls[0])
	if p.Kind == ledger.KindAdd {
		// What it is held to, as Lapilli wrote it, with its proposal alone.
		x, err := s.l.ProposalExpect(r.Context(), p.ID)
		if err != nil {
			s.oops(w, r, err)
			return
		}
		out.Expectations, out.Tests = x.Text, x.Tests
	}
	if out.AppliedCheck, err = s.checkOf(r.Context(), p); err != nil {
		s.oops(w, r, err)
		return
	}
	if out.TakeBack, err = s.takeBackJSONOf(r.Context(), p.ID); err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, out)
}

// The change recipes' token, on the incidents port: it reads the changes
// approved and checked for a pull request, and says what became of them,
// and nothing else. It can't approve, or apply.

func (s *Server) changesTokenRoutes(mux *http.ServeMux) {
	if s.cfg.ChangesToken == "" {
		return
	}
	tk := token{s.cfg.ChangesToken, ledger.ChangesCopier, "--changes-recipe-token-file",
		append([]string{s.cfg.IncidentsToken, s.cfg.FiringsToken, s.cfg.NotifyToken, s.cfg.TasksToken}, s.cfg.ResponsesFiles()...), &s.changes.warned, 64 << 10, s.changes.rate, s.changes.busy}
	mux.HandleFunc("GET /api/v1/changes", s.withToken(tk, s.apiChanges))
	mux.HandleFunc("PATCH /api/v1/changes/{id}", s.withToken(tk, s.apiPatchChange))
	// Drafts of expectations accepted by the git path, as changes to the
	// expectations file (docs/design/expectations.md, step 3).
	mux.HandleFunc("PATCH /api/v1/changes/expectations/{id}", s.withToken(tk, s.apiPatchDraft))
}

// handedOut is a change as a recipe reads it. Ledger names the ledger in
// its branch, lapilli/LEDGER/proposal-ID, so two ledgers' proposals to one
// repository never share a branch.
type handedOut struct {
	ID       int64  `json:"id"`
	Ledger   string `json:"ledger"`
	Rule     string `json:"rule"`
	Kind     string `json:"kind"`
	State    string `json:"state"`
	Source   string `json:"source"`
	DocHash  string `json:"doc_hash"`
	Document string `json:"document,omitempty"`
	Branch   string `json:"branch"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Link     string `json:"link,omitempty"`
	// Rendered is what a for or a threshold is written from when no file of
	// the repository is the rule's document (changesrendered.go).
	Rendered *renderedChange `json:"rendered,omitempty"`
}

// apiChanges are the changes ready for a pull request, and those with one
// open, to see what became of it. Without --changes, or while changes are
// paused, none is ready.
func (s *Server) apiChanges(w http.ResponseWriter, r *http.Request) {
	states := []string{ledger.StateOpened}
	if s.cfg.Changes && !s.changesPaused() {
		states = append(states, ledger.StateReady)
	}
	ps, err := s.l.Proposals(r.Context(), ledger.ProposalQuery{States: states, Limit: 50})
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// Each description says what its evidence says now (linesNow).
	ls, err := s.linesNow(r.Context(), ps)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	out := []handedOut{}
	for i, p := range ps {
		if p.Path != ledger.PathGit {
			continue
		}
		// Approved by fewer than --approvals asks for now, raised since: it
		// waits to be approved again (carryOut).
		if p.State == ledger.StateReady && p.Kind != ledger.KindUndo && len(p.Approvals) < s.approvals() {
			continue
		}
		// Held, ready, while a change freeze holds it (bounds.go).
		if p.State == ledger.StateReady && s.frozenReady(r.Context(), p) {
			continue
		}
		h := handedOut{ID: p.ID, Ledger: s.ledgerID, Rule: p.Rule, Kind: p.Kind, State: p.State, Source: p.Source, DocHash: p.DocHash,
			Link: p.Link, Branch: fmt.Sprintf("lapilli/%s/proposal-%d", s.ledgerID, p.ID), Title: prTitle(p), Body: s.prBody(ls[i])}
		if p.State == ledger.StateReady {
			h.Document, h.Rendered = p.Document, renderedOf(p)
		}
		out = append(out, h)
	}
	// Drafts of expectations accepted, as changes to the expectations file:
	// a recipe from before them reads changes alone.
	drafts, err := s.handedDrafts(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"changes": out, "expectations": drafts})
}

// prTitle is a proposal's pull request's title: one line, of printable
// text, as a rule's name may not be, linking nothing (linkFree).
func prTitle(p ledger.Proposal) string {
	t := fmt.Sprintf("Lapilli: %s, %s", kindText(p.Kind), p.Rule)
	t = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return ' '
		}
		return c
	}, t)
	return clip(linkFree(t), 200)
}

// Of a title a recipe makes a pull request's and its commit's first line,
// and of what its description quotes, what a host or a tracker it is tied
// to reads as a reference, or a command: a number after #, ! or GH-, an
// issue's or a pull request's URL, a smart commit's command (#close,
// #resolve, #time, after a Jira key); and a closing keyword before one, or
// before a Jira key (ABC-12), which closes it once merged (GitHub's and
// GitLab's, Fixes ABC-12 through GitLab's Jira integration). A Jira key
// alone, an incident's id as often (INC-1), links and closes nothing,
// and is said as it is.
var (
	issueRef     = regexp.MustCompile(`(?i)(#|!|\bGH-|/(?:issues|pull|pulls|merge_requests)/)([0-9])`)
	smartCommand = regexp.MustCompile(`(#)([A-Za-z])`)
	closingRef   = regexp.MustCompile(`(?i)\b(?:clos(?:e[sd]?|ing)|fix(?:e[sd]|ing)?|resolv(?:e[sd]?|ing)|implement(?:s|ed|ing)?)[\s:]+` +
		`(?:\S*(?:#|!|GH-)[0-9]|[A-Z][A-Z0-9_]+-[0-9]|https?://\S*/(?:issues|pull|pulls|merge_requests|browse)/)`)
)

// linkFree is a title as a host reads it referring to nothing: a word
// joiner (U+2060), which shows as nothing, after the first letter of a
// closing keyword before a reference or a Jira key, between each
// reference's # ! GH- or URL path and its number, and between a smart
// commit's # and its command, so that a rule named "Fixes #12" neither
// closes issue 12 once merged nor mentions it. A keyword with no reference
// after it closes nothing, and is left as it is, as Lapilli's own words
// are.
func linkFree(t string) string {
	t = closingRef.ReplaceAllStringFunc(t, func(m string) string { return m[:1] + "\u2060" + m[1:] })
	t = issueRef.ReplaceAllString(t, "${1}\u2060${2}")
	return smartCommand.ReplaceAllString(t, "${1}\u2060${2}")
}

// apiPatchChange is a recipe saying what became of a change: a pull request
// opened, merged or closed, or the change failed.
func (s *Server) apiPatchChange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		State  string `json:"state"`
		Link   string `json:"link"`
		Reason string `json:"reason"`
		// Written is where a rendered rule's value was written, said with
		// opened.
		Written *writtenInto `json:"written"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		s.oops(w, r, bad("want JSON: %v", err))
		return
	}
	ctx := r.Context()
	id := pathID(r)
	p, err := s.l.ProposalByID(ctx, id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if p.Path != ledger.PathGit {
		s.oops(w, r, ledger.ErrNotFound)
		return
	}
	reason := strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return ' '
		}
		return c
	}, in.Reason))
	var from []string
	var to string
	step := ledger.Step{}
	switch in.State {
	case "opened":
		u, err := url.Parse(in.Link)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(in.Link) > 2048 {
			s.oops(w, r, bad("an opened change says its pull request's link: an http or https URL of 2,048 characters at most"))
			return
		}
		from, to, step.Link = []string{ledger.StateReady}, ledger.StateOpened, in.Link
		if x := in.Written; x != nil {
			if renderedOf(p) == nil {
				s.oops(w, r, bad("written is said of a for or a threshold of a rule rendered from a template"))
				return
			}
			if err := x.check(); err != nil {
				s.oops(w, r, err)
				return
			}
			if step.Evidence, err = withWritten(p, *x); err != nil {
				s.oops(w, r, err)
				return
			}
		}
	case "merged":
		from, to = []string{ledger.StateOpened}, ledger.StateMerged
	case "closed":
		from, to, step.Reason = []string{ledger.StateOpened}, ledger.StateDropped, "the pull request was closed without merging"
	case "failed":
		if reason == "" || len(reason) > 500 {
			s.oops(w, r, bad("a failed change says why, in 500 characters at most"))
			return
		}
		from, to, step.Reason = []string{ledger.StateReady, ledger.StateOpened}, ledger.StateFailed, reason
	default:
		s.oops(w, r, bad("a change's state is opened, merged, closed or failed"))
		return
	}
	if in.Written != nil && in.State != "opened" {
		s.oops(w, r, bad("written is said with opened"))
		return
	}
	got, err := s.l.Move(ctx, id, from, to, ledger.ChangesCopier, step)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// Lapilli may have read the merged file already, while the pull request
	// was open: a deletion is seen applied only once merged, so it is looked
	// for in the rules read last, which no new version will come for.
	if to == ledger.StateMerged {
		s.saidRules.Lock()
		said := s.saidRules.rules
		s.saidRules.Unlock()
		if err := s.seenLatest(ctx); err != nil {
			s.log.Warn("a merged change wasn't looked for in the rules read last", "proposal", id, "err", err)
		} else if err := s.seenSays(ctx, said); err != nil {
			s.log.Warn("a merged change wasn't looked for in the rules read last", "proposal", id, "err", err)
		} else if now, err := s.l.ProposalByID(ctx, id); err == nil {
			got = now
		}
	}
	// The proposal keeps the pull request's link; a task it was made into
	// shows it through the proposal, its own link left for its tracker.
	got.Document, got.Backup = "", ""
	writeJSON(w, got)
}

// ruleChanges are a rule page's proposals, and what its forms propose.
type ruleChanges struct {
	Proposals []proposalLine
	// SuggestedFor is the digest's suggested for, when there is one.
	SuggestedFor string
	// EventWindow is, of a rule one event alone holds no longer than a
	// while, that while: a "for" that long or longer one event alone can't
	// fire it (rules.Rule.OneEventHolds). EventQuery is, of a Grafana rule
	// that reads its count through a range query, the range queried.
	EventWindow, EventQuery string
	// Thresholds are the numbers its condition compares with, and a near
	// miss's when one was found.
	Thresholds []thresholdForm
	// RetireKind is how it is retired: turned off, where it can be, or
	// deleted.
	RetireKind string
	// SaysForms propose a fix for what the content check found that the
	// text can fix: a summary, a runbook link. Lapilli doesn't write the
	// text; a person, or an agent, does.
	SaysForms []saysForm
	// SaysKeys are the annotations a fix to what it says may change.
	SaysKeys []string
	// Diffs are how the versions tab shows each version beside the one
	// before (?diff=, ?context=), and DiffLinks the links to the others.
	Diffs     diffOpts
	DiffLinks [2][]diffLink
	// TeamPropose says the reader, an editor of its team alone, may
	// propose a change to it, OwnerTeam its team's name (bounds.go).
	TeamPropose bool
	OwnerTeam   string
	// ForPrefill is a "for" the form to propose one begins with, and
	// ForIncident the incident it would have caught: where a missed
	// incident's page sends the reader (?for=, ?incident=).
	ForPrefill, ForIncident string
}

// OpenProposal is the rule's proposal not finished with, its id; 0 with
// none. The ledger takes one a rule at a time (ledger.ErrProposed), so a
// form that would make another is drawn disabled, with why and a link to
// it, rather than refused once sent.
func (c ruleChanges) OpenProposal() int64 {
	for _, p := range c.Proposals {
		if p.Open() {
			return p.ID
		}
	}
	return 0
}

// Shaped is a version beside the one before it, as the versions tab shows
// it.
func (c ruleChanges) Shaped(v change) diffShown {
	return diffShown{D: shapeDiff(v.Diff, v.Whole, c.Diffs), Old: "The version before", New: "This version"}
}

type saysForm struct {
	Annotation, Check, Label string
	Long                     bool // a text area
}

// saysFix is the annotation that fixes a finding, and the form's label.
var saysFix = map[string]saysForm{
	content.NoText:        {Annotation: "summary", Label: "Propose a summary"},
	content.NoRunbook:     {Annotation: "runbook_url", Label: "Propose a runbook link"},
	content.RunbookNotURL: {Annotation: "runbook_url", Label: "Propose a runbook link"},
}

type thresholdForm struct {
	At                           int
	Op, Now, Suggested, Incident string
}

func (s *Server) ruleChangesOf(r *http.Request, v *ruleView) error {
	ctx := r.Context()
	v.Diffs = diffOptsOf(r.URL.Query())
	c := s.pageContext(r)
	v.DiffLinks = diffLinks(v.Diffs, func(diff, context string) string {
		return c.Link(v.Path+"#versions", "tab", "versions", "diff", diff, "context", context)
	})
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{Rule: v.Name, Limit: 20})
	if err != nil {
		return err
	}
	if v.Proposals, err = s.linesNow(ctx, ps); err != nil {
		return err
	}
	v.TeamPropose, v.OwnerTeam = s.teamProposes(r, v.Name)
	if f := r.URL.Query().Get("for"); f != "" {
		if d, err := ParseDuration(f); err == nil && d > 0 {
			v.ForPrefill = verdict.Duration(d)
			if id := r.URL.Query().Get("incident"); id != "" {
				if _, err := s.l.IncidentByID(ctx, id); err == nil {
					v.ForIncident = id
				}
			}
		}
	}
	if !s.replaying() {
		return nil
	}
	f, err := s.current(ctx, v.Name, false)
	if err != nil {
		var b badRequest
		if errors.As(err, &b) {
			return nil // not in effect: nothing to propose
		}
		return err
	}
	if f.rule.Monitor != nil {
		return nil // nothing to propose: its page says where it is changed
	}
	if h, ok := f.rule.OneEventHolds(); ok {
		v.EventWindow = verdict.Duration(h.Longest)
		if h.Queried > 0 {
			v.EventQuery = verdict.Duration(h.Queried)
		}
	}
	v.RetireKind = ledger.KindDelete
	if s.offable(f) && !isOff(f.rule) {
		v.RetireKind = ledger.KindDisable // off first; deleted once off four weeks
	}
	v.SaysKeys = saysKeys
	fs, err := s.contentFindings(ctx)
	if err != nil {
		return err
	}
	for _, x := range fs[v.Name] {
		if fix, ok := saysFix[x.Kind]; ok && x.Class == content.Fact {
			fix.Check = x.Kind
			v.SaysForms = append(v.SaysForms, fix)
		}
	}
	// None once the week it was worked out for has no record.
	ss, _, err := s.suggestionsNow(ctx, nil)
	if err != nil {
		return err
	}
	for _, x := range ss {
		if x.Rule == v.Name {
			v.SuggestedFor = verdict.Duration(x.NewFor)
		}
	}
	// A rule searched when it is backtested takes numbers as it can be
	// backtested; unread, its page offers none and a proposal says why.
	rule := f.rule
	if can := s.pageRule(ctx, rule); searched(can) {
		rule, v.Grafana = can, true
	}
	if !searched(rule) && (rule.Graph != nil || rule.Unsupported != "") {
		return nil
	}
	near, err := s.nearMisses(ctx)
	if err != nil {
		return err
	}
	for _, b := range rule.Bounds() {
		t := thresholdForm{At: b.At, Op: b.Op, Now: strconv.FormatFloat(b.Value, 'g', -1, 64)}
		for _, id := range slices.Sorted(maps.Keys(near)) {
			for _, nm := range near[id] {
				if nm.Rule == v.Name && nm.Value != nil && nm.Value.Op == b.Op && nm.Value.Bound == b.Value && nm.Value.Of == b.Of {
					t.Suggested, t.Incident = strconv.FormatFloat(nm.Value.New, 'g', -1, 64), nm.Incident
				}
			}
		}
		v.Thresholds = append(v.Thresholds, t)
	}
	return nil
}

// proposedRules are the rules with a proposal not yet finished with.
func (s *Server) proposedRules(ctx context.Context) (map[string]bool, error) {
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{States: ledger.Unfinished(), Limit: 1000})
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, p := range ps {
		out[p.Rule] = true
	}
	return out, nil
}

// dropDanger is where a proposal is dropped, or, past Lapilli's hands,
// closed: both ask why, and a box ticked.
func (s *Server) dropDanger(r *http.Request, v proposalView) dangerView {
	lg := lang(r)
	d := dangerView{Title: "Drop this proposal", Action: fmt.Sprintf("/proposals/%d/drop", v.ID), Button: "Drop it", Reason: true, ReasonMax: 400,
		Ack: "I want to drop this proposal", Back: s.backFor(r, "delete"),
		Facts: []string{tr(lg, "Nothing is applied. The proposal, its backtest and its history stay, and the rule can be proposed again.")}}
	if !v.Closing {
		return d
	}
	d.Title, d.Button, d.Ack = "Close this proposal", "Close it", "I want to close this proposal"
	switch {
	case v.TwoAlike:
		d.Hint, d.BoxName, d.BoxLabel = "It was made again, twice alike after the cloud's answer was lost: it is read back once more first, and closed, failed, only if two are still there.", "settled", "I settled the two policies alike in the console"
	case v.Unwritten && (v.Path == "ruler" || v.Path == "loki"):
		d.Hint, d.BoxName, d.BoxLabel = "It was sent to the ruler and can't be read back yet: it is read back once more first, and closed, failed, only if it still can't be.", "unwritten", "I know the change didn't reach the ruler"
	case v.Unwritten && v.Path == "alarm":
		d.Hint, d.BoxName, d.BoxLabel = "It was sent to the cloud and can't be read back yet: it is read back once more first, and closed, failed, only if it still can't be.", "unwritten", "I know the change didn't reach the cloud"
	case v.Unwritten:
		d.Hint, d.BoxName, d.BoxLabel = "It was sent to Grafana and can't be read back yet: it is read back once more first, and closed, failed, only if it still can't be.", "unwritten", "I know the change didn't reach Grafana"
	default:
		d.Hint = "Lapilli no longer follows its pull request, which is left as it is on the host: close or revert it there."
	}
	return d
}

var (
	diffForLine = regexp.MustCompile(`(?m)^-\s*"?for"?\s*:\s*"?([0-9a-z]+)"?,?\s*$`)
	forPart     = regexp.MustCompile(`^(\d+)(ms|s|m|h|d|w|y)`)
)

// diffFor is the "for" a change's diff takes away, as the document had it:
// "5m" of "-for: 5m". It is not known (false) when the diff takes none
// away, or says it in a way that isn't a duration.
func diffFor(diff string) (time.Duration, bool) {
	m := diffForLine.FindStringSubmatch(diff)
	if m == nil {
		return 0, false
	}
	units := map[string]time.Duration{"ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour, "y": 365 * 24 * time.Hour}
	var d time.Duration
	for rest := m[1]; rest != ""; {
		x := forPart.FindStringSubmatch(rest)
		if x == nil {
			return 0, false
		}
		n, err := strconv.Atoi(x[1])
		if err != nil {
			return 0, false
		}
		d += time.Duration(n) * units[x[2]]
		rest = rest[len(x[0]):]
	}
	return d, d > 0
}
