package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// An undo approved in advance (docs/design/rollback.md, step 3): an
// approver ticks, on a change's approval, that it is taken back should it
// miss an incident the rule as it was would have caught. What is ticked is
// one value in meta for each proposal, so the schema is as it was.

// Ticked is who ticked that a change is taken back, and when.
type Ticked struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// takenBackKind reports whether a proposal's change is one that can be
// taken back: a for, a threshold or a rule turned off, carried out.
func takenBackKind(p Proposal) bool {
	return p.Path != PathNone && (p.Kind == KindFor || p.Kind == KindThreshold || p.Kind == KindDisable)
}

func tickedKey(id int64) string { return "x.take_back." + strconv.FormatInt(id, 10) }

func keepTicked(t *txn, id int64, x Ticked) error {
	b, err := json.Marshal(x)
	if err != nil {
		return err
	}
	return setMeta(t.ctx, t, tickedKey(id), string(b))
}

func dropTicked(t *txn, id int64) error {
	_, err := t.ExecContext(t.ctx, "DELETE FROM meta WHERE key = ?", tickedKey(id))
	return err
}

func (l *Ledger) ticked(ctx context.Context, q querier, id int64) (Ticked, bool, error) {
	var x Ticked
	raw, err := l.meta(ctx, q, tickedKey(id))
	// One that doesn't read ticks nothing.
	if err != nil || raw == "" || json.Unmarshal([]byte(raw), &x) != nil {
		return Ticked{}, false, err
	}
	return x, true, nil
}

// TakeBackOf is what is ticked of a proposal; false when nothing is.
func (l *Ledger) TakeBackOf(ctx context.Context, id int64) (Ticked, bool, error) {
	return l.ticked(ctx, l.r, id)
}

// madeBack is the undo Lapilli made of a change, the latest; false when it
// made none.
func madeBack(ctx context.Context, q querier, id int64) (int64, string, bool, error) {
	var undo int64
	var state string
	err := q.QueryRowContext(ctx, "SELECT id, state FROM proposals WHERE follows = ? AND kind = ? AND made_by = ? ORDER BY id DESC LIMIT 1",
		id, KindUndo, Proposer).Scan(&undo, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	return undo, state, err == nil, err
}

// TookBack is the undo Lapilli made of a change, and its state.
func (l *Ledger) TookBack(ctx context.Context, id int64) (undo int64, state string, ok bool, err error) {
	return madeBack(ctx, l.r, id)
}

// KeepChange is an approver withdrawing the box: the change won't be taken
// back. ErrMoved when nothing is ticked, or its undo was made already.
func (l *Ledger) KeepChange(ctx context.Context, id int64, by string) error {
	by = FoldName(by)
	return l.write(ctx, func(t *txn) error {
		if _, ok, err := l.ticked(t.ctx, t, id); err != nil {
			return err
		} else if !ok {
			return ErrMoved
		}
		if _, _, made, err := madeBack(t.ctx, t, id); err != nil {
			return err
		} else if made {
			return ErrMoved
		}
		if err := dropTicked(t, id); err != nil {
			return err
		}
		return change(t, by, fmt.Sprintf("proposal #%d won't be taken back", id), nil, nil)
	})
}

// TakeBack keeps the undo Lapilli (Proposer) makes of an applied change
// whose box is ticked, approved by those who approved the change, when
// they did. One is made of a change at most: ErrMoved once one was,
// whatever became of it, or when the box isn't ticked or the change isn't
// applied; ErrProposed while another proposal for the rule is unfinished.
func (l *Ledger) TakeBack(ctx context.Context, undo Proposal) (int64, error) {
	undo, err := undoing(undo)
	if err != nil {
		return 0, err
	}
	var kept struct {
		TakenBack struct {
			Incident string `json:"incident"`
		} `json:"taken_back"`
	}
	if err := json.Unmarshal(undo.Evidence, &kept); err != nil || kept.TakenBack.Incident == "" {
		return 0, invalid("an undo made in advance names the incident missed")
	}
	var id int64
	err = l.write(ctx, func(t *txn) error {
		if _, ok, err := l.ticked(t.ctx, t, undo.Follows); err != nil {
			return err
		} else if !ok {
			return ErrMoved
		}
		if _, _, made, err := madeBack(t.ctx, t, undo.Follows); err != nil {
			return err
		} else if made {
			return ErrMoved
		}
		if err := undoable(t, undo); err != nil {
			return err
		}
		as, err := l.approvals(t.ctx, t, undo.Follows)
		if err != nil {
			return err
		}
		if len(as) == 0 {
			return ErrMoved
		}
		undo.MadeBy = Proposer
		about := undo.about()
		about["proposal"].(map[string]any)["took_back"] = map[string]any{"change": undo.Follows, "incident": kept.TakenBack.Incident}
		id, err = l.keepUndo(t, undo, Proposer, as, about)
		return err
	})
	return id, err
}
