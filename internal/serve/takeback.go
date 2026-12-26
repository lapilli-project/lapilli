package serve

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// An undo approved in advance (docs/design/rollback.md, step 3): an
// approver ticks a box on a change's approval, and should the change miss
// an incident the rule as it was would have caught (changescheck.go),
// Lapilli makes its undo, approved by those who approved the box. Whatever
// is in doubt makes nothing: a person can undo it from its page.

// takenBack is what an undo Lapilli made carries of why: the incident the
// change missed, and who ticked the box, when.
type takenBack struct {
	Incident string    `json:"incident"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

// errNotTickable is the box sent with an approval whose page didn't offer
// it.
var errNotTickable = bad("this change can't be taken back by itself: approve it without that box, as its page offers it")

// errBackupGone is a change by pull request no undo can be written of.
var errBackupGone = errors.New("the file as it was isn't kept")

// tickable reports whether a change is one that can be taken back: a for,
// a threshold or a rule turned off that Lapilli carries out, and checks
// by replaying it.
func (s *Server) tickable(ctx context.Context, p ledger.Proposal) (bool, error) {
	if !s.cfg.Changes || !s.replaying() || p.Path == ledger.PathNone ||
		p.Kind != ledger.KindFor && p.Kind != ledger.KindThreshold && p.Kind != ledger.KindDisable {
		return false, nil
	}
	if ev := proposalEvidence(p); ev.OffOnly || ev.Backtest != nil && ev.Backtest.Searched != nil {
		return false, nil
	}
	// A rule turned off keeps no backtest to say it is searched: asked of
	// the rule in effect.
	f, err := s.current(ctx, p.Rule, false)
	var no badRequest
	if errors.As(err, &no) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	r := s.pageRule(ctx, f.rule)
	return r.Unsupported == "" && !searched(r), nil
}

// approvedInFull reports whether a change in effect was approved, not only
// begun to be: Lapilli carried it out, or it has the approvals asked for.
// One merged by hand with fewer isn't taken back.
func (s *Server) approvedInFull(p ledger.Proposal) bool {
	return !p.Applied.IsZero() || len(p.Approvals) >= s.approvals()
}

// takeBackMissed makes the undo of each change in effect whose box is
// ticked and whose check says it missed an incident, as the ledger says
// who caught it now. It is carried out as any undo is. One change's error
// doesn't keep the others: the first is returned at the end.
func (s *Server) takeBackMissed(ctx context.Context, o verdict.Options) error {
	if !s.cfg.Changes || !s.replaying() {
		return nil
	}
	ps, err := s.checkHeads(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	ps = slices.DeleteFunc(ps, func(p ledger.Proposal) bool { return !now.Before(p.Updated.Add(checkFor + checkLate)) })
	slices.Reverse(ps) // the oldest first
	var e *inForce
	var first error
	noFile := false
	for _, p := range ps {
		if !s.still(ctx) {
			break
		}
		err := s.takeBackOne(ctx, p, &e, o)
		switch {
		case err == nil, errors.Is(err, ledger.ErrMoved), errors.Is(err, ledger.ErrProposed):
			// Made, withdrawn, or waiting for another to be finished with.
		case errors.Is(err, errBackupGone):
			if !noFile {
				s.log.Warn("a change that missed an incident isn't taken back", "proposal", p.ID, "err", err)
				noFile = true
			}
		case ctx.Err() != nil, errors.Is(err, context.Canceled), errors.Is(err, ledger.ErrNotLeading):
			return err
		case first == nil:
			first = fmt.Errorf("proposal %d: %w", p.ID, err)
		}
	}
	return first
}

// takeBackOne makes the undo of one change, when it is due. h is the
// change in brief; e, the rules in effect, read once a ticked one needs
// them.
func (s *Server) takeBackOne(ctx context.Context, h ledger.Proposal, e **inForce, o verdict.Options) error {
	box, ok, err := s.l.TakeBackOf(ctx, h.ID)
	if err != nil || !ok {
		return err
	}
	if _, _, made, err := s.l.TookBack(ctx, h.ID); err != nil || made {
		return err
	}
	c, _, err := s.appliedCheckKept(ctx, h.ID)
	if err != nil || c.Changed || c.Cant != "" {
		return err
	}
	if *e == nil {
		now, err := s.inEffect(ctx)
		if err != nil {
			return err
		}
		*e = &now
	}
	if (*e).fires[h.Rule] != h.AfterHash {
		return nil // changed since, though not yet checked so
	}
	ins, err := s.checkIncidents(ctx, h.Updated)
	if err != nil {
		return err
	}
	// The earliest it missed, as the incidents are now.
	i := slices.IndexFunc(ins, func(in ledger.Incident) bool {
		x, ok := checkedNow(c, in, h.Rule, o)
		return ok && x.Outcome == checkMissed
	})
	if i < 0 {
		return nil
	}
	p, err := s.l.ProposalByID(ctx, h.ID)
	if err != nil || !s.approvedInFull(p) {
		return err
	}
	if p.Path == ledger.PathGit && p.Backup == "" {
		return errBackupGone
	}
	ev := s.undoOf(p)
	// The teams it was approved for, not those of now: its rule moved to
	// another team since, the undo is refused (heldByBounds).
	ev.ownedBy = proposalEvidence(p).ownedBy
	ev.TakenBack = &takenBack{Incident: ins[i].ID, By: box.By, At: box.At}
	u, err := s.undoProposal(p, ev)
	if err != nil || !s.still(ctx) {
		return err
	}
	_, err = s.l.TakeBack(ctx, u)
	return err
}

// postKeep withdraws the box: the change won't be taken back. No freeze
// holds it, as it only has less happen.
func (s *Server) postKeep(w http.ResponseWriter, r *http.Request) {
	p, err := s.proposalForm(r, "keep")
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if !s.approverOf(r, p) {
		s.oops(w, r, errNotApprover)
		return
	}
	if err := s.l.KeepChange(r.Context(), p.ID, s.user(r)); err != nil {
		s.oops(w, r, err)
		return
	}
	back(w, r, fmt.Sprintf("/proposals/%d", p.ID))
}

// takeBackView is what a change's page says of the box.
type takeBackView struct {
	// Waiting for approval: Offer the box, NoIncidents beside it; to a
	// second approver, Told it was ticked, or NotTold.
	Offer, NoIncidents, Told, NotTold bool
	// Ticked: By whom, and At.
	By string
	At time.Time
	// The undo Lapilli made of it, for Incident.
	Undo     int64
	Badge    stateBadge
	Incident string
	// Why none will be, or waits: Waits, for another proposal of the rule.
	Over, Changed, Cant, NoFile, Unapproved bool
	Waits                                   int64
	// Keep is the key of the form that withdraws the box.
	Keep string
}

// tookBackView is what the page of an undo Lapilli made says of why.
type tookBackView struct {
	Change       int64
	Incident, By string
}

// takeBackShown fills v's Box and TookBack.
func (s *Server) takeBackShown(r *http.Request, p ledger.Proposal, v *proposalView) error {
	ctx := r.Context()
	if p.Kind == ledger.KindUndo {
		if x := proposalEvidence(p).TakenBack; x != nil {
			by := make([]string, len(p.Approvals))
			for i, a := range p.Approvals {
				by[i] = a.By
			}
			v.TookBack = &tookBackView{Change: p.Follows, Incident: x.Incident, By: cmpOr(strings.Join(by, ", "), x.By)}
		}
		return nil
	}
	if p.Path == ledger.PathNone || p.Kind != ledger.KindFor && p.Kind != ledger.KindThreshold && p.Kind != ledger.KindDisable {
		return nil
	}
	box, ticked, err := s.l.TakeBackOf(ctx, p.ID)
	if err != nil {
		return err
	}
	b := &v.Box
	switch p.State {
	case ledger.StateProposed:
		if !v.CanApprove {
			return nil
		}
		if ticked {
			b.Told = true
			return nil
		}
		ok, err := s.tickable(ctx, p)
		if err != nil || !ok {
			return err
		}
		if len(p.Approvals) > 0 {
			b.NotTold = true
			return nil
		}
		b.Offer = true
		now := s.now()
		ins, err := s.l.Incidents(ctx, now.Add(-12*weekLen), now, false)
		if err != nil {
			return err
		}
		b.NoIncidents = !slices.ContainsFunc(ins, func(in ledger.Incident) bool { return !in.Candidate })
		return nil
	case ledger.StateRefused, ledger.StateFailed, ledger.StateDropped, ledger.StateAmended, ledger.StateExpired:
		return nil // never in effect
	}
	if !ticked {
		return nil
	}
	b.By, b.At = box.By, box.At
	undo, state, made, err := s.l.TookBack(ctx, p.ID)
	if err != nil {
		return err
	}
	if made {
		u, err := s.l.ProposalByID(ctx, undo)
		if err != nil {
			return err
		}
		b.Undo, b.Badge = undo, badgeOf(state)
		if x := proposalEvidence(u).TakenBack; x != nil {
			b.Incident = x.Incident
		}
		return nil
	}
	if p.State == ledger.StateUndone {
		return nil
	}
	if c := v.Check; c != nil {
		b.Over, b.Changed, b.Cant = c.Over, c.Changed, c.Cant != ""
		if len(c.Missed()) > 0 {
			b.NoFile = p.Path == ledger.PathGit && p.Backup == ""
			b.Unapproved = !s.approvedInFull(p)
			open, err := s.l.Proposals(ctx, ledger.ProposalQuery{Rule: p.Rule, States: ledger.Unfinished(), Limit: 1})
			if err != nil {
				return err
			}
			if len(open) > 0 {
				b.Waits = open[0].ID
			}
		}
	}
	if !b.Over && s.cfg.Changes && !s.cfg.ReadOnly && !v.Bearer && s.approverOf(r, p) {
		b.Keep = s.formKey(p, s.user(r), "keep")
	}
	return nil
}

// takeBackJSON is, of a change, what was ticked and the undo Lapilli made,
// as the API gives it.
type takeBackJSON struct {
	By        string    `json:"by"`
	At        time.Time `json:"at"`
	Undo      int64     `json:"undo,omitempty"`
	UndoState string    `json:"undo_state,omitempty"`
}

func (s *Server) takeBackJSONOf(ctx context.Context, id int64) (*takeBackJSON, error) {
	box, ok, err := s.l.TakeBackOf(ctx, id)
	if err != nil || !ok {
		return nil, err
	}
	out := &takeBackJSON{By: box.By, At: box.At}
	out.Undo, out.UndoState, _, err = s.l.TookBack(ctx, id)
	return out, err
}
