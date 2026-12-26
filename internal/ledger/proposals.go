package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Proposals (docs/design/changes.md): a change to one rule, with the
// evidence for it, approved by a person before anything is applied.

// What a proposal changes, the way it goes, and where it is.
const (
	KindFor       = "for"
	KindThreshold = "threshold"
	KindDisable   = "disable"
	KindDelete    = "delete"
	// KindSays sets or takes out one annotation: what the rule says when
	// it fires, never when it fires.
	KindSays = "says"
	// KindUndo writes back the rule an applied proposal changed.
	KindUndo = "undo"
	// KindAdd adds a rule, in the place its proposal names, held to its
	// expectations before it is approved (docs/design/expectations.md,
	// step 5). Its rule is the name the rule is added under.
	KindAdd = "add"

	PathGit     = "git"
	PathGrafana = "grafana"
	// PathRuler is a managed Prometheus ruler's API: Mimir's, Cortex's,
	// Amazon's or Azure's (docs/design/rulers.md).
	PathRuler = "ruler"
	// PathLoki is a Loki ruler's configuration API, Cortex's under Loki's
	// path (docs/design/rulers.md): a path of its own, so that a Loki
	// rule's change is never sent to --ruler, whose namespaces may have the
	// same names.
	PathLoki = "loki"
	// PathAlarm is a cloud's own alarm's API: CloudWatch's, Azure
	// Monitor's, Google Cloud Monitoring's or OCI Monitoring's
	// (docs/design/alarms.md).
	PathAlarm = "alarm"
	PathNone  = "none"

	StateProposed = "proposed"
	StateApproved = "approved"
	StateReady    = "ready"
	// StateApplying is a change sent to Grafana or a ruler, kept with
	// what it replaces and counted against the limits before it is sent,
	// and not yet read back: read again each round, never sent again.
	StateApplying = "applying"
	StateOpened   = "opened"
	StateMerged   = "merged"
	StateApplied  = "applied"
	StateRefused  = "refused"
	StateFailed   = "failed"
	StateUndone   = "undone"
	StateDropped  = "dropped"
	// StateAmended is a pull request merged with the change made otherwise
	// in review: the rule reads as neither it was nor as proposed, so the
	// change approved isn't the one in effect.
	StateAmended = "amended"
	// StateExpired is a proposal that waited for approval longer than
	// lapilli serve's --proposals-expire: closed, and its rule free for
	// another.
	StateExpired = "expired"

	// Proposer is who the proposals Lapilli makes itself are made by, and
	// ChangesCopier who a recipe with the changes token acts as. Neither is
	// a person: neither approves, and outcomes don't count them as use.
	Proposer      = "lapilli"
	ChangesCopier = "changes-token"
)

// unfinished are the states of a proposal that isn't finished with: another
// for the same rule waits for it.
var unfinished = []string{StateProposed, StateApproved, StateReady, StateApplying, StateOpened, StateMerged}

// Unfinished are the states of a proposal that isn't finished with.
func Unfinished() []string { return slices.Clone(unfinished) }

// Proposal is a change to one rule.
type Proposal struct {
	ID     int64     `json:"id"`
	Rule   string    `json:"rule"`
	Kind   string    `json:"kind"`
	Path   string    `json:"path"`
	State  string    `json:"state"`
	Made   time.Time `json:"made"`
	MadeBy string    `json:"made_by"`
	// Agent says an agent made it, through MCP: what it says is data.
	Agent bool `json:"agent,omitempty"`
	// Via is, of a change a service account proposed, the person who made
	// the token it was proposed with, who can't approve it: they hold the
	// token. "" for any other.
	Via string `json:"-"`
	// Source is the document the rule was read from, DocHash its hash, and
	// Document the document as changed, for the git path.
	Source   string `json:"source,omitempty"`
	DocHash  string `json:"doc_hash,omitempty"`
	Document string `json:"document,omitempty"`
	// Before is the rule as it was read when the proposal was made, and
	// BeforeHash its hash; After the rule as proposed, and AfterHash what
	// it hashes to in the rules read once it is applied; Diff the change.
	Before     string          `json:"before"`
	BeforeHash string          `json:"before_hash"`
	After      string          `json:"after"`
	AfterHash  string          `json:"after_hash,omitempty"`
	Diff       string          `json:"diff"`
	Evidence   json.RawMessage `json:"evidence"`
	// Reason is why it was refused, or failed; Link its pull request.
	Reason string `json:"reason,omitempty"`
	Link   string `json:"link,omitempty"`
	// Backup is the rule as it was kept, read just before it was changed.
	Backup  string `json:"-"`
	Follows int64  `json:"follows,omitempty"`
	TaskID  int64  `json:"task_id,omitempty"`
	// Updated is when it last moved: for an applied one, when it took
	// effect. Applied is when Lapilli carried it out (sent it to Grafana,
	// or handed it to a recipe), which the limits count; never, for a
	// change a person made.
	Updated   time.Time  `json:"updated"`
	Applied   time.Time  `json:"applied,omitzero"`
	Approvals []Approval `json:"approvals"`
	// Expect is, of a rule added, what it is held to (AddedExpect, as
	// JSON): kept with it, read with it alone (ProposalExpect).
	Expect string `json:"-"`
}

// AddedExpect is what a proposal adding a rule holds it to: the
// expectations as Lapilli wrote them, and their scenarios' test files by
// path, bounded as a draft's are.
type AddedExpect struct {
	Text  string            `json:"text"`
	Tests map[string]string `json:"tests,omitempty"`
	// Kept is the draft they were kept as once the rule was added
	// (KeepAddedDraft), 0 before, -1 when they never will be (the rule
	// added with no one's approval, or refused as it was kept): kept once,
	// though drafts are let go. The proposal's expect_kept, not its JSON.
	Kept int64 `json:"-"`
}

// check holds what a rule added is held to to a draft's bounds.
func (x AddedExpect) check() error {
	n := 0
	for p, t := range x.Tests {
		n += len(p) + len(t)
	}
	switch {
	case x.Text == "" || len(x.Text) > MaxDraftText || !utf8.ValidString(x.Text):
		return invalid("a rule added is held to expectations of %d bytes at most", MaxDraftText)
	case len(x.Tests) > MaxDraftTestsN || n > MaxDraftTests:
		return invalid("a rule added holds %d test files, %d bytes in all, at most", MaxDraftTestsN, MaxDraftTests)
	}
	return nil
}

// Approval is a person's approval of a proposal.
type Approval struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// Open reports whether the proposal isn't finished with.
func (p Proposal) Open() bool { return slices.Contains(unfinished, p.State) }

// about is what a notice says of a proposal.
func (p Proposal) about() map[string]any {
	return map[string]any{"proposal": map[string]any{"id": p.ID, "rule": p.Rule, "kind": p.Kind, "path": p.Path, "state": p.State,
		"link": p.Link, "reason": p.Reason, "made_by": p.MadeBy, "agent": p.Agent}}
}

// ErrProposed is a proposal for a rule that has one unfinished, of any
// kind: two changes to one rule, both merged, would leave neither as
// either expected, so neither would be seen applied.
var ErrProposed = errors.New("this rule has a proposal not yet finished with: one at a time")

// ProposalsAnHour is how many proposals one person, with the agents acting
// for them, makes in an hour at most, the drafts of expectations they make
// among them (KeepDraft). Lapilli's own are bounded apart.
const ProposalsAnHour = 20

// ErrTooManyProposals is a proposal past ProposalsAnHour.
var ErrTooManyProposals = errors.New("you have made as many proposals in the last hour as anyone may: try again later")

// FoldName is a person's name as proposals keep and compare it: in one
// letter case, however the sign-in proxy spells it. Every rune is taken to
// the lower case of the first of the runes Unicode folds together with it,
// so names strings.EqualFold says are one are one here too.
func FoldName(s string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return unicode.ToLower(least)
	}, s)
}

// MayPropose says whether Propose would refuse a proposal for a rule by a
// person now, for the rule having one unfinished or the person having
// made ProposalsAnHour: asked before the work a proposal takes (the rules
// read again, a backtest over twelve weeks), so a proposal refused costs
// nothing. Propose asks again as it keeps one.
func (l *Ledger) MayPropose(ctx context.Context, rule, by string) error {
	return proposable(ctx, l.r, rule, FoldName(by), time.Now())
}

// proposable is MayPropose, asked of the ledger or within a write.
func proposable(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, rule, by string, now time.Time) error {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM proposals WHERE rule = ? AND state IN (`+marks(len(unfinished))+`)`,
		append([]any{rule}, anys(unfinished)...)...).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrProposed
	}
	if by == Proposer {
		return nil
	}
	// Drafts of expectations count with them: one limit.
	n, err := madeInHour(ctx, q, by, now)
	if err != nil {
		return err
	}
	if n >= ProposalsAnHour {
		return ErrTooManyProposals
	}
	return nil
}

// Propose keeps a proposal, as proposed: one unfinished for a rule at a
// time, and ProposalsAnHour for a person at most.
func (l *Ledger) Propose(ctx context.Context, p Proposal) (int64, error) {
	switch {
	case p.Rule == "" || !plain(p.Rule):
		return 0, invalid("a proposal is for a rule")
	case !slices.Contains([]string{KindFor, KindThreshold, KindDisable, KindDelete, KindSays, KindAdd}, p.Kind):
		return 0, invalid("a proposal's kind is for, threshold, disable, delete, says or add")
	case !slices.Contains([]string{PathGit, PathGrafana, PathRuler, PathLoki, PathAlarm, PathNone}, p.Path):
		return 0, invalid("a proposal's path is git, grafana, ruler, loki, alarm or none")
	case len(p.Evidence) == 0:
		p.Evidence = json.RawMessage("{}")
	}
	// A rule added is held to what it carries, and only it carries any.
	switch {
	case p.Kind == KindAdd && p.Expect == "":
		return 0, invalid("a rule added is held to expectations")
	case p.Kind != KindAdd && p.Expect != "":
		return 0, invalid("only a rule added carries expectations")
	case p.Kind == KindAdd:
		var x AddedExpect
		if err := json.Unmarshal([]byte(p.Expect), &x); err != nil {
			return 0, invalid("what a rule added is held to isn't read")
		}
		if err := x.check(); err != nil {
			return 0, err
		}
	}
	now := time.Now()
	p.State, p.Made, p.Updated, p.MadeBy, p.Via = StateProposed, now.Truncate(time.Second), now.Truncate(time.Second), FoldName(p.MadeBy), FoldName(p.Via)
	var id int64
	err := l.write(ctx, func(t *txn) error {
		if err := proposable(t.ctx, t, p.Rule, p.MadeBy, now); err != nil {
			return err
		}
		if err := t.QueryRowContext(t.ctx, `INSERT INTO proposals (rule, kind, path, state, made, made_by, agent, source, doc_hash, before, before_hash,
			after, after_hash, document, diff, evidence, follows, task_id, updated, expect, via) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			p.Rule, p.Kind, p.Path, p.State, p.Made.Unix(), p.MadeBy, p.Agent, p.Source, p.DocHash, p.Before, p.BeforeHash,
			p.After, p.AfterHash, p.Document, p.Diff, string(p.Evidence), nullID(p.Follows), nullID(p.TaskID), p.Updated.Unix(), p.Expect, p.Via).Scan(&id); err != nil {
			return err
		}
		p.ID = id
		if err := change(t, p.MadeBy, fmt.Sprintf("proposal #%d made", id), nil, p.summary()); err != nil {
			return err
		}
		return l.tell(t, "proposal.made", p.MadeBy, p.about())
	})
	return id, err
}

// summary is what changes keeps of a proposal.
func (p Proposal) summary() map[string]any {
	return map[string]any{"id": p.ID, "rule": p.Rule, "kind": p.Kind, "path": p.Path, "state": p.State, "agent": p.Agent,
		"reason": p.Reason, "link": p.Link}
}

const proposalColumns = `id, rule, kind, path, state, made, made_by, agent, source, doc_hash, before, before_hash, after, after_hash, document,
	diff, evidence, reason, link, backup, follows, task_id, updated, applied, via`

func scanProposal(row interface{ Scan(...any) error }) (Proposal, error) {
	var p Proposal
	var made, updated int64
	var follows, task, applied sql.NullInt64
	var evidence string
	if err := row.Scan(&p.ID, &p.Rule, &p.Kind, &p.Path, &p.State, &made, &p.MadeBy, &p.Agent, &p.Source, &p.DocHash, &p.Before,
		&p.BeforeHash, &p.After, &p.AfterHash, &p.Document, &p.Diff, &evidence, &p.Reason, &p.Link, &p.Backup, &follows, &task, &updated, &applied, &p.Via); err != nil {
		return p, err
	}
	p.Made, p.Updated, p.Applied = unix(made), unix(updated), fromNull(applied)
	p.Follows, p.TaskID, p.Evidence = follows.Int64, task.Int64, json.RawMessage(evidence)
	return p, nil
}

// ProposalByID is one proposal, with who approved it.
func (l *Ledger) ProposalByID(ctx context.Context, id int64) (Proposal, error) {
	p, err := scanProposal(l.r.QueryRowContext(ctx, "SELECT "+proposalColumns+" FROM proposals WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.Approvals, err = l.approvals(ctx, l.r, id)
	return p, err
}

func (l *Ledger) approvals(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, id int64) ([]Approval, error) {
	rows, err := q.QueryContext(ctx, "SELECT by, at FROM approvals WHERE proposal_id = ? ORDER BY at, by", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Approval{}
	for rows.Next() {
		var a Approval
		var at int64
		if err := rows.Scan(&a.By, &at); err != nil {
			return nil, err
		}
		a.At = unix(at)
		out = append(out, a)
	}
	return out, rows.Err()
}

// ProposalExpect is what a proposal adding a rule holds it to, as kept;
// the zero value for any other.
func (l *Ledger) ProposalExpect(ctx context.Context, id int64) (AddedExpect, error) {
	var raw string
	var kept int64
	if err := l.r.QueryRowContext(ctx, "SELECT expect, expect_kept FROM proposals WHERE id = ?", id).Scan(&raw, &kept); errors.Is(err, sql.ErrNoRows) {
		return AddedExpect{}, ErrNotFound
	} else if err != nil {
		return AddedExpect{}, err
	}
	var x AddedExpect
	if raw == "" {
		return x, nil
	}
	err := json.Unmarshal([]byte(raw), &x)
	x.Kept = kept
	return x, err
}

// AddsUnkept are the proposals adding a rule that are applied and whose
// expectations wait to be kept (KeepAddedDraft), the oldest first, most at
// most: those someone approved, as one applied with no one's approval is
// marked never to be kept as it is applied (Move). Read along
// proposals_unkept, by their kind, state and expect_kept, so that those
// kept, or never to be, are passed over without being read.
func (l *Ledger) AddsUnkept(ctx context.Context, most int) ([]int64, error) {
	rows, err := l.r.QueryContext(ctx, `SELECT id FROM proposals WHERE kind = ? AND state = ? AND expect_kept = 0 ORDER BY updated, id LIMIT ?`,
		KindAdd, StateApplied, most)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SkipAddedExpect marks what a proposal adding a rule was held to as never
// to be kept: refused as it was kept, it leaves AddsUnkept, so that it
// holds up no other. Nothing for one kept, or of another kind.
func (l *Ledger) SkipAddedExpect(ctx context.Context, id int64) error {
	return l.write(ctx, func(t *txn) error {
		_, err := t.ExecContext(t.ctx, "UPDATE proposals SET expect_kept = -1 WHERE id = ? AND kind = ? AND expect_kept = 0", id, KindAdd)
		return err
	})
}

// ProposalQuery picks proposals: of a rule, in some states, the latest
// first, Limit at most.
type ProposalQuery struct {
	Rule   string
	States []string
	Limit  int
}

// Proposals are the proposals a query picks, with who approved each.
func (l *Ledger) Proposals(ctx context.Context, q ProposalQuery) ([]Proposal, error) {
	sq := "SELECT " + proposalColumns + " FROM proposals WHERE 1 = 1"
	var args []any
	if q.Rule != "" {
		sq += " AND rule = ?"
		args = append(args, q.Rule)
	}
	if len(q.States) > 0 {
		sq += " AND state IN (" + marks(len(q.States)) + ")"
		args = append(args, anys(q.States)...)
	}
	sq += " ORDER BY updated DESC, id DESC"
	if q.Limit > 0 {
		sq += fmt.Sprintf(" LIMIT %d", q.Limit)
	}
	rows, err := l.r.QueryContext(ctx, sq, args...)
	if err != nil {
		return nil, err
	}
	var out []Proposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Approvals, err = l.approvals(ctx, l.r, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ErrOwnProposal is an approval by whoever made the proposal.
var ErrOwnProposal = errors.New("a proposal isn't approved by whoever made it")

// ErrApproved is a second approval by the same person.
var ErrApproved = errors.New("you have approved this proposal already")

// ErrMoved is a proposal not in the state a step needs: another step, or
// another person, moved it first.
var ErrMoved = errors.New("this proposal has moved on since: read it again")

// Approve notes a person's approval of a proposal, and approves it once it
// has need of them. No one approves their own proposal, or one twice, in
// any letter case: names are kept as FoldName gives them. shown is when
// the proposal had last moved as the approver was shown it (its Updated):
// one that moved since, its evidence backtested again among what moves
// it, is refused with ErrMoved, in the write itself. Zero takes it as it
// is, as an approval given outside a form is.
func (l *Ledger) Approve(ctx context.Context, id int64, by string, need int, shown time.Time) (Proposal, error) {
	return l.approve(ctx, id, by, need, shown, false)
}

// ApproveTakingBack is Approve with the box ticked that has the change
// taken back should it miss an incident (docs/design/rollback.md, step 3):
// only with the first approval, and only of a change that can be. What is
// ticked is kept in the same write.
func (l *Ledger) ApproveTakingBack(ctx context.Context, id int64, by string, need int, shown time.Time) (Proposal, error) {
	return l.approve(ctx, id, by, need, shown, true)
}

func (l *Ledger) approve(ctx context.Context, id int64, by string, need int, shown time.Time, takeBack bool) (Proposal, error) {
	var p Proposal
	by = FoldName(by)
	err := l.write(ctx, func(t *txn) error {
		var err error
		if p, err = scanProposal(t.QueryRowContext(t.ctx, "SELECT "+proposalColumns+" FROM proposals WHERE id = ?", id)); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		switch {
		case p.State != StateProposed, !shown.IsZero() && !p.Updated.Equal(shown):
			return ErrMoved
		case FoldName(p.MadeBy) == by, p.Via != "" && FoldName(p.Via) == by:
			return ErrOwnProposal
		}
		var had, others int
		// One person, however the proxy spells them: folded in Go, as SQLite's
		// lower() folds only ASCII.
		rows, err := t.QueryContext(t.ctx, "SELECT by FROM approvals WHERE proposal_id = ?", id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var was string
			if err := rows.Scan(&was); err != nil {
				rows.Close()
				return err
			}
			others++
			if FoldName(was) == by {
				had++
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if had > 0 {
			return ErrApproved
		}
		switch {
		case !takeBack:
		case others > 0:
			return invalid("only the first approval of a change says whether it is taken back")
		case !takenBackKind(p):
			return invalid("only a for, a threshold or a rule turned off that Lapilli carries out is taken back")
		}
		now := time.Now().Unix()
		if _, err := t.ExecContext(t.ctx, "INSERT INTO approvals (proposal_id, by, at) VALUES (?, ?, ?)", id, by, now); err != nil {
			return err
		}
		if p.Approvals, err = l.approvals(t.ctx, t, id); err != nil {
			return err
		}
		kept := map[string]any{"approvals": len(p.Approvals), "need": need}
		if takeBack {
			if err := keepTicked(t, id, Ticked{By: by, At: unix(now)}); err != nil {
				return err
			}
			kept["take_back"] = true
		}
		if err := change(t, by, fmt.Sprintf("proposal #%d approved", id), nil, kept); err != nil {
			return err
		}
		if len(p.Approvals) < need {
			return nil
		}
		p.State, p.Updated = StateApproved, unix(now)
		if _, err := t.ExecContext(t.ctx, "UPDATE proposals SET state = ?, updated = ? WHERE id = ?", p.State, now, id); err != nil {
			return err
		}
		return l.tell(t, "proposal.approved", by, p.about())
	})
	return p, err
}

// promotable are the proposals waiting for approval that have the
// approvals need asks for, of those q reads: those approved before
// --approvals was lowered. A change for a person to make is never
// approved.
const promotable = `SELECT ` + proposalColumns + ` FROM proposals WHERE state = ? AND path != ? AND
	(SELECT count(*) FROM approvals a WHERE a.proposal_id = proposals.id) >= ?`

// Promotable are the proposals Promote would approve, need asking for so
// many: read for those of them held (lapilli serve's stale ones, which
// it passes to Promote to skip).
func (l *Ledger) Promotable(ctx context.Context, need int) ([]Proposal, error) {
	rows, err := l.r.QueryContext(ctx, promotable, StateProposed, PathNone, max(1, need))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Proposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Promote approves the proposals waiting for approval that have need of
// the approvals they have: those approved before --approvals was lowered,
// but those held names (stale, waiting to be backtested again).
// A change for a person to make is never approved.
func (l *Ledger) Promote(ctx context.Context, need int, held []int64) (int, error) {
	n := 0
	err := l.write(ctx, func(t *txn) error {
		rows, err := t.QueryContext(t.ctx, promotable, StateProposed, PathNone, max(1, need))
		if err != nil {
			return err
		}
		var ps []Proposal
		for rows.Next() {
			p, err := scanProposal(rows)
			if err != nil {
				rows.Close()
				return err
			}
			ps = append(ps, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		now := time.Now().Unix()
		for _, p := range ps {
			if slices.Contains(held, p.ID) {
				continue
			}
			if _, err := t.ExecContext(t.ctx, "UPDATE proposals SET state = ?, updated = ? WHERE id = ?", StateApproved, now, p.ID); err != nil {
				return err
			}
			p.State, p.Updated = StateApproved, unix(now)
			if err := change(t, Proposer, fmt.Sprintf("proposal #%d approved, as fewer approvals are needed", p.ID), nil, map[string]any{"need": need}); err != nil {
				return err
			}
			if err := l.tell(t, "proposal.approved", Proposer, p.about()); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// Demote takes back to waiting for approval the proposals approved, or
// checked and ready, that have fewer approvals than need: those approved
// before --approvals was raised, which are then approved again by as many
// as it asks for. An undo, approved by the approver who asks for it, is
// left as it is.
func (l *Ledger) Demote(ctx context.Context, need int) (int, error) {
	n := 0
	err := l.write(ctx, func(t *txn) error {
		rows, err := t.QueryContext(t.ctx, `SELECT id FROM proposals WHERE state IN (?, ?) AND kind != ? AND
			(SELECT count(*) FROM approvals a WHERE a.proposal_id = proposals.id) < ?`, StateApproved, StateReady, KindUndo, need)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		now := time.Now().Unix()
		for _, id := range ids {
			if _, err := t.ExecContext(t.ctx, "UPDATE proposals SET state = ?, updated = ? WHERE id = ?", StateProposed, now, id); err != nil {
				return err
			}
			if err := change(t, Proposer, fmt.Sprintf("proposal #%d waits for approval again, as more approvals are needed", id), nil, map[string]any{"need": need}); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// Step is what a step sets on a proposal besides its state.
type Step struct {
	Reason, Link, Backup string
	// Applied notes it was carried out now, which the limits count: sent to
	// Grafana, or handed to a recipe. A step it took effect by, read back
	// applied, leaves it as it was.
	Applied bool
	// Document, when set, is the change made afresh in the document as it
	// now reads, with its hash and diff: the rule is as it was, and only
	// the rest of its file changed.
	Document, DocHash, Diff string
	// AfterHash, when set, is what the rule hashes to as it was applied,
	// read back from where it is kept.
	AfterHash string
	// Evidence, when set, is the proposal's evidence with what the step
	// learned added: where a rendered rule's value was written.
	Evidence json.RawMessage
}

// events are what a proposal moving into a state is told as.
var events = map[string]string{StateOpened: "change.opened", StateApplied: "change.applied", StateRefused: "change.refused",
	StateFailed: "change.failed", StateUndone: "change.undone", StateAmended: "change.amended"}

// Move moves a proposal from one of the states from to to, with what the
// step sets, and keeps and tells of it; ErrMoved when it isn't in one of
// them.
func (l *Ledger) Move(ctx context.Context, id int64, from []string, to, by string, s Step) (Proposal, error) {
	var p Proposal
	err := l.write(ctx, func(t *txn) error {
		var err error
		if p, err = scanProposal(t.QueryRowContext(t.ctx, "SELECT "+proposalColumns+" FROM proposals WHERE id = ?", id)); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if !slices.Contains(from, p.State) {
			return ErrMoved
		}
		was := p.summary()
		now := time.Now().Truncate(time.Second)
		p.State, p.Updated = to, now
		if s.Reason != "" {
			p.Reason = s.Reason
		}
		if s.Link != "" {
			p.Link = s.Link
		}
		if s.Backup != "" {
			p.Backup = s.Backup
		}
		if s.Applied {
			p.Applied = now
		}
		if s.Document != "" {
			p.Document, p.DocHash, p.Diff = s.Document, s.DocHash, s.Diff
		}
		if s.AfterHash != "" {
			p.AfterHash = s.AfterHash
		}
		if s.Evidence != nil {
			p.Evidence = s.Evidence
		}
		if _, err := t.ExecContext(t.ctx, `UPDATE proposals SET state = ?, updated = ?, reason = ?, link = ?, backup = ?, applied = ?,
			document = ?, doc_hash = ?, diff = ?, after_hash = ?, evidence = ? WHERE id = ?`,
			p.State, now.Unix(), p.Reason, p.Link, p.Backup, nullable(p.Applied), p.Document, p.DocHash, p.Diff, p.AfterHash, string(p.Evidence), id); err != nil {
			return err
		}
		if p.Kind == KindAdd && to == StateApplied {
			// A rule added with no one's approval (its diff merged by hand)
			// has no approver to accept what it was held to: never kept, it
			// leaves AddsUnkept at once.
			if _, err := t.ExecContext(t.ctx, `UPDATE proposals SET expect_kept = -1 WHERE id = ? AND expect_kept = 0
				AND NOT EXISTS (SELECT 1 FROM approvals a WHERE a.proposal_id = ?)`, id, id); err != nil {
				return err
			}
		}
		if err := change(t, by, fmt.Sprintf("proposal #%d %s", id, to), was, p.summary()); err != nil {
			return err
		}
		if e := events[to]; e != "" {
			return l.tell(t, e, by, p.about())
		}
		return nil
	})
	return p, err
}

// WaitingSince are the proposals that began to wait for approval at
// cutoff or before, that no one approved yet, those waiting longest first,
// most at most: those --proposals-expire closes. One began to wait when it
// was made, and again when it was backtested again (its approvals
// withdrawn) or sent back to wait for more (Demote): its updated, which
// nothing else moves while it waits. One approved by some (one of two, or
// before --approvals was lowered, which Promote approves) waits on.
func (l *Ledger) WaitingSince(ctx context.Context, cutoff time.Time, most int) ([]int64, error) {
	rows, err := l.r.QueryContext(ctx, `SELECT id FROM proposals WHERE state = ? AND updated <= ?
		AND NOT EXISTS (SELECT 1 FROM approvals a WHERE a.proposal_id = proposals.id) ORDER BY updated, id LIMIT ?`, StateProposed, cutoff.Unix(), most)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// BacktestsAnHour is how many proposals one person backtests again in an
// hour at most, and the agents acting for them as many again, apart:
// counted by the changes the ledger keeps, on every replica alike.
const BacktestsAnHour = 20

// LapilliBacktestsAnHour is how many proposals Lapilli backtests again
// itself in an hour at most, all its replicas together, counted as a
// person's are: whatever pokes its work, it backtests no more.
const LapilliBacktestsAnHour = 12

// BacktestCooldown is how long a proposal backtested again isn't again,
// by anyone: an incident written down and taken away in its period makes
// it stale and fresh by turns, and each backtest is twelve weeks replayed.
const BacktestCooldown = 10 * time.Minute

// ErrTooManyBacktests is a backtest run again past BacktestsAnHour.
var ErrTooManyBacktests = errors.New("you have backtested as many proposals again in the last hour as anyone may: try again later")

// ErrBacktestedJustNow is a proposal backtested again within
// BacktestCooldown of the last time.
var ErrBacktestedJustNow = errors.New("it was backtested again less than ten minutes ago: try again in a few minutes")

// MayBacktestAgain says whether BacktestAgain would refuse a proposal
// backtested again by a person, or an agent acting for them, now: asked
// before the work (the rules read again, twelve weeks replayed), so that
// one refused costs nothing. BacktestAgain asks again as it keeps it. Of
// Lapilli's own, it says whether BacktestTried would.
func (l *Ledger) MayBacktestAgain(ctx context.Context, id int64, by string, agent bool) error {
	return backtestable(ctx, l.r, id, FoldName(by), agent, time.Now(), true)
}

// backtestable is MayBacktestAgain, asked of the ledger or within a write:
// the proposal's cooldown, and, with hour, the hour's. A person's, and
// their agents', are counted by the backtests they kept; Lapilli's by the
// tries it began (BacktestTried), each one whether it kept it or not, so
// that a try counts once.
func backtestable(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64, by string, agent bool, now time.Time, hour bool) error {
	var last sql.NullInt64
	if err := q.QueryRowContext(ctx, "SELECT max(at) FROM changes WHERE what = ?", fmt.Sprintf("proposal #%d backtested again", id)).Scan(&last); err != nil {
		return err
	}
	if last.Valid && now.Unix()-last.Int64 < int64(BacktestCooldown/time.Second) {
		return ErrBacktestedJustNow
	}
	if !hour {
		return nil
	}
	most, counted := BacktestsAnHour, " backtested again"
	if by == Proposer {
		most, counted = LapilliBacktestsAnHour, " "+tried
	}
	rows, err := q.QueryContext(ctx, "SELECT what, after FROM changes WHERE at > ? AND by = ? AND what LIKE 'proposal #%'",
		now.Add(-time.Hour).Unix(), by)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var what, after string
		if err := rows.Scan(&what, &after); err != nil {
			return err
		}
		var kept struct {
			Agent bool `json:"agent"`
		}
		if strings.HasSuffix(what, counted) && json.Unmarshal([]byte(after), &kept) == nil && kept.Agent == agent {
			n++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n >= most {
		return ErrTooManyBacktests
	}
	return nil
}

// tried is what changes keeps of a backtest Lapilli begins to run again
// itself: "proposal #N backtest tried again".
const tried = "backtest tried again"

// BacktestTried keeps that Lapilli (ledger.Proposer) begins to run a
// proposal's backtest again, before it replays it: so that a try cut short
// (the process gone, the lease lost) is counted all the same, toward
// LapilliBacktestsAnHour, which it checks in the same write, refusing one
// past it (ErrTooManyBacktests). One kept is kept by BacktestAgain beside
// it, and counted by this row alone. It changes nothing of the proposal.
func (l *Ledger) BacktestTried(ctx context.Context, id int64) error {
	return l.write(ctx, func(t *txn) error {
		if err := backtestable(t.ctx, t, id, Proposer, false, time.Now(), true); err != nil {
			return err
		}
		return change(t, Proposer, fmt.Sprintf("proposal #%d %s", id, tried), nil, map[string]any{"agent": false})
	})
}

// LastTried are, by proposal, when Lapilli last began to run its backtest
// again (BacktestTried), of those it began since: so that the next it tries
// isn't the same, whichever replica tries it.
func (l *Ledger) LastTried(ctx context.Context, since time.Time) (map[int64]time.Time, error) {
	rows, err := l.r.QueryContext(ctx, "SELECT what, max(at) FROM changes WHERE at > ? AND by = ? AND what LIKE ? GROUP BY what",
		since.Unix(), Proposer, "proposal #% "+tried)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var what string
		var at int64
		if err := rows.Scan(&what, &at); err != nil {
			return nil, err
		}
		var id int64
		if _, err := fmt.Sscanf(what, "proposal #%d", &id); err == nil {
			out[id] = unix(at)
		}
	}
	return out, rows.Err()
}

// LastBacktestedAgain is the last time a proposal's backtest run again was
// kept: its change, and false for never. Read by the changes' index on
// what, whatever else its history holds.
func (l *Ledger) LastBacktestedAgain(ctx context.Context, id int64) (Change, bool, error) {
	var c Change
	var at int64
	err := l.r.QueryRowContext(ctx, "SELECT at, by, what, before, after FROM changes WHERE what = ? ORDER BY id DESC LIMIT 1",
		fmt.Sprintf("proposal #%d backtested again", id)).Scan(&at, &c.By, &c.What, &c.Before, &c.After)
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	c.At = unix(at)
	return c, err == nil, err
}

// BacktestAgain keeps the evidence of a proposal waiting for approval
// worked out again, now in place of was: its backtest run again, by who
// asked for it, or by an agent acting for them (agent). The approvals it
// had were given to the evidence it replaces, so they are withdrawn, and
// it waits for them again; who gave them is given back. What it replaced
// is kept in changes, as before, and what it is now, as after, with
// whether an agent asked and whose approvals were withdrawn: its page's
// history says so. It is told as proposal.backtested, naming them, when it
// withdrew any or an agent asked.
// ErrMoved when it isn't waiting for approval, or its evidence isn't was
// any more (backtested again meanwhile); ErrBacktestedJustNow and
// ErrTooManyBacktests as MayBacktestAgain says. A proposal's own columns
// are as they were, but for when it moved: no schema of its own.
func (l *Ledger) BacktestAgain(ctx context.Context, id int64, by string, agent bool, was, now json.RawMessage, before, after map[string]any) (Proposal, []string, error) {
	var p Proposal
	var withdrawn []string
	by = FoldName(by)
	err := l.write(ctx, func(t *txn) error {
		var err error
		if p, err = scanProposal(t.QueryRowContext(t.ctx, "SELECT "+proposalColumns+" FROM proposals WHERE id = ?", id)); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if p.State != StateProposed || string(p.Evidence) != string(was) {
			return ErrMoved
		}
		// Lapilli's own was counted as it began (BacktestTried).
		if err := backtestable(t.ctx, t, id, by, agent, time.Now(), by != Proposer); err != nil {
			return err
		}
		as, err := l.approvals(t.ctx, t, id)
		if err != nil {
			return err
		}
		withdrawn = nil
		for _, a := range as {
			withdrawn = append(withdrawn, a.By)
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM approvals WHERE proposal_id = ?", id); err != nil {
			return err
		}
		// What was ticked was part of those approvals.
		if err := dropTicked(t, id); err != nil {
			return err
		}
		// Later than it was, so that an approval form shown before, which is
		// good for the proposal as it stood then, isn't any more.
		updated := time.Now().Truncate(time.Second)
		if !updated.After(p.Updated) {
			updated = p.Updated.Add(time.Second)
		}
		if _, err := t.ExecContext(t.ctx, "UPDATE proposals SET evidence = ?, updated = ? WHERE id = ?", string(now), updated.Unix(), id); err != nil {
			return err
		}
		p.Evidence, p.Updated, p.Approvals = now, updated, nil
		kept := map[string]any{"approvals_taken_back": len(withdrawn), "approvals_withdrawn": orNone(withdrawn), "agent": agent}
		for k, v := range after {
			kept[k] = v
		}
		if err := change(t, by, fmt.Sprintf("proposal #%d backtested again", id), before, kept); err != nil {
			return err
		}
		// Told when it withdrew an approval, or an agent asked for it:
		// those are what someone should hear of. Evidence kept anew and
		// nothing else is on its page.
		if len(withdrawn) == 0 && !agent {
			return nil
		}
		about := p.about()
		told := about["proposal"].(map[string]any)
		told["approvals_withdrawn"], told["by_agent"] = orNone(withdrawn), agent
		return l.tell(t, "proposal.backtested", by, about)
	})
	return p, withdrawn, err
}

// orNone is a list as JSON keeps it: [] for none, never null.
func orNone(ss []string) []string {
	if ss == nil {
		return []string{}
	}
	return ss
}

// Firing reports whether a rule has an alert the ledger has as still on:
// it fires now, as far as what was replayed or copied in says.
func (l *Ledger) Firing(ctx context.Context, rule string) (bool, error) {
	var on bool
	err := l.r.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM firings f JOIN rules r ON r.id = f.rule_id
		WHERE r.name = ? AND f.end_at IS NULL)`, rule).Scan(&on)
	return on, err
}

// FiringAlarm reports whether a cloud's alarm, by its own ID, has an alert
// still on in the history copied in under source: one whose series is
// labelled alarm_id with the ID, under whatever rule it is named (a PromQL
// alarm's history is named apart from its replay). Azure's ids are
// compared in any letter case (fold); a Google policy's, by AlarmKey.
func (l *Ledger) FiringAlarm(ctx context.Context, source, id string, fold bool) (bool, error) {
	if source == "" || id == "" {
		return false, nil
	}
	v := l.d.text("s.labels", AlarmID)
	is := alarmIs(l.d, v, "?2", "?3")
	args := []any{source, id, AlarmKey(id)}
	if fold {
		// ASCII letters folded alike on both sides, as SQLite's lower()
		// folds them and Postgres's of a "C" text: the id is folded here,
		// not by the database's collation, which would fold an É too.
		is = "lower(" + v + ") = ?2"
		args = []any{source, ASCIILower(id)}
	}
	var on bool
	err := l.r.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM firings f JOIN series s ON s.id = f.series_id JOIN rules r ON r.id = f.rule_id
		WHERE r.source = ?1 AND f.end_at IS NULL AND `+is+`)`, args...).Scan(&on)
	return on, err
}

// Undo keeps the proposal that undoes an applied one, approved by whoever
// asked for it: an undo writes back what was, and is an approver's to ask
// for, as the change it undoes was. The applied proposal stays applied
// until its undo is.
func (l *Ledger) Undo(ctx context.Context, undo Proposal, by string) (int64, error) {
	undo, err := undoing(undo)
	if err != nil {
		return 0, err
	}
	by = FoldName(by)
	var id int64
	err = l.write(ctx, func(t *txn) error {
		if err := undoable(t, undo); err != nil {
			return err
		}
		id, err = l.keepUndo(t, undo, by, []Approval{{By: by, At: undo.Made}}, undo.about())
		return err
	})
	return id, err
}

// undoing is an undo as it is about to be kept.
func undoing(undo Proposal) (Proposal, error) {
	if undo.Follows == 0 {
		return undo, invalid("an undo follows the change it undoes")
	}
	if len(undo.Evidence) == 0 {
		undo.Evidence = json.RawMessage("{}")
	}
	now := time.Now().Truncate(time.Second)
	undo.State, undo.Made, undo.Updated = StateApproved, now, now
	return undo, nil
}

// undoable checks, within the write, that the change an undo follows is
// applied still, and that its rule has no proposal unfinished: one for a
// rule at a time, an undo as any other.
func undoable(t *txn, undo Proposal) error {
	var state string
	if err := t.QueryRowContext(t.ctx, "SELECT state FROM proposals WHERE id = ?", undo.Follows).Scan(&state); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if state != StateApplied {
		return ErrMoved
	}
	var n int
	if err := t.QueryRowContext(t.ctx, `SELECT count(*) FROM proposals WHERE rule = ? AND state IN (`+marks(len(unfinished))+`)`,
		append([]any{undo.Rule}, anys(unfinished)...)...).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrProposed
	}
	return nil
}

// keepUndo writes an undo, made by by, with its approvals, notes it on the
// change it undoes, and tells it as approved.
func (l *Ledger) keepUndo(t *txn, undo Proposal, by string, approvals []Approval, about map[string]any) (int64, error) {
	undo.MadeBy = by
	var id int64
	if err := t.QueryRowContext(t.ctx, `INSERT INTO proposals (rule, kind, path, state, made, made_by, agent, source, doc_hash, before, before_hash,
		after, after_hash, document, diff, evidence, backup, follows, updated) VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		undo.Rule, undo.Kind, undo.Path, undo.State, undo.Made.Unix(), by, undo.Source, undo.DocHash, undo.Before, undo.BeforeHash,
		undo.After, undo.AfterHash, undo.Document, undo.Diff, string(undo.Evidence), undo.Backup, undo.Follows, undo.Made.Unix()).Scan(&id); err != nil {
		return 0, err
	}
	for _, a := range approvals {
		if _, err := t.ExecContext(t.ctx, "INSERT INTO approvals (proposal_id, by, at) VALUES (?, ?, ?)", id, a.By, a.At.Unix()); err != nil {
			return 0, err
		}
	}
	undo.ID = id
	if err := change(t, by, fmt.Sprintf("proposal #%d asked to be undone, as #%d", undo.Follows, id), nil, undo.summary()); err != nil {
		return 0, err
	}
	told := about["proposal"].(map[string]any)
	told["id"], told["made_by"] = id, by
	return id, l.tell(t, "proposal.approved", by, about)
}

// ProposalOfTask is the proposal a task was made from, the latest when
// more than one names it; ErrNotFound when none does.
func (l *Ledger) ProposalOfTask(ctx context.Context, task int64) (Proposal, error) {
	p, err := scanProposal(l.r.QueryRowContext(ctx, "SELECT "+proposalColumns+" FROM proposals WHERE task_id = ? ORDER BY id DESC LIMIT 1", task))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// SetProposalTask notes the task a proposal was made into.
func (l *Ledger) SetProposalTask(ctx context.Context, id, task int64) error {
	return l.writeAside(ctx, func(t *txn) error {
		_, err := t.ExecContext(t.ctx, "UPDATE proposals SET task_id = ? WHERE id = ?", task, id)
		return err
	})
}

// Carried are how many proposals Lapilli carried out (sent to Grafana, or
// handed to a recipe) since a time; of the kind given, when one is. Each is
// counted once, when it was carried out: a change a person made, its path
// none, never.
func (l *Ledger) Carried(ctx context.Context, since time.Time, kind string) (int, error) {
	q := "SELECT count(*) FROM proposals WHERE applied >= ? AND path != 'none'"
	args := []any{since.Unix()}
	if kind != "" {
		q += " AND kind = ?"
		args = append(args, kind)
	}
	var n int
	err := l.r.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
