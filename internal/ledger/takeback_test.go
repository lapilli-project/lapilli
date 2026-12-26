package ledger

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

// appliedTaken proposes a change, approves it (ticked when takeBack says)
// and moves it to applied.
func appliedTaken(t *testing.T, l *Ledger, rule string, takeBack bool) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := l.Propose(ctx, proposal(rule, KindFor))
	if err != nil {
		t.Fatal(err)
	}
	approve := l.Approve
	if takeBack {
		approve = l.ApproveTakingBack
	}
	if _, err := approve(ctx, id, "ana", 1, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Move(ctx, id, []string{StateApproved}, StateApplied, Proposer, Step{}); err != nil {
		t.Fatal(err)
	}
	return id
}

func takingBack(id int64) Proposal {
	p := proposal("HighErrors", KindUndo)
	p.Follows, p.Evidence = id, []byte(`{"taken_back":{"incident":"INC-41","by":"ana"}}`)
	return p
}

// What is ticked is kept with the approval, by the first alone, for the
// kinds Lapilli carries out; a change backtested again forgets it.
func TestApproveTakingBack(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	id, err := l.Propose(ctx, proposal("HighErrors", KindFor))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := l.TakeBackOf(ctx, id); ok || err != nil {
		t.Fatalf("before: %v %v", ok, err)
	}
	if _, err := l.ApproveTakingBack(ctx, id, "ana", 2, time.Time{}); err != nil {
		t.Fatal(err)
	}
	x, ok, err := l.TakeBackOf(ctx, id)
	p, _ := l.ProposalByID(ctx, id)
	if err != nil || !ok || x.By != "ana" || !x.At.Equal(p.Approvals[0].At) {
		t.Fatalf("ticked: %+v %v %v", x, ok, err)
	}
	if _, err := l.ApproveTakingBack(ctx, id, "bo", 2, time.Time{}); err == nil {
		t.Error("the second approver ticked it")
	}
	if p, _ := l.ProposalByID(ctx, id); len(p.Approvals) != 1 {
		t.Errorf("approved all the same: %+v", p.Approvals)
	}
	if _, _, err := l.BacktestAgain(ctx, id, "bo", false, p.Evidence, []byte(`{}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := l.TakeBackOf(ctx, id); ok {
		t.Error("kept past a backtest again")
	}
	for _, x := range []struct {
		rule, kind, path string
	}{{"a", KindSays, PathGit}, {"b", KindFor, PathNone}} {
		p := proposal(x.rule, x.kind)
		p.Path = x.path
		id, err := l.Propose(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.ApproveTakingBack(ctx, id, "ana", 1, time.Time{}); err == nil {
			t.Errorf("%s by %s ticked", x.kind, x.path)
		}
		if p, _ := l.ProposalByID(ctx, id); len(p.Approvals) != 0 || p.State != StateProposed {
			t.Errorf("%s by %s: %+v", x.kind, x.path, p)
		}
	}
}

func TestKeepChange(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	plain := appliedTaken(t, l, "a", false)
	if err := l.KeepChange(ctx, plain, "ana"); !errors.Is(err, ErrMoved) {
		t.Errorf("nothing ticked: %v", err)
	}
	id := appliedTaken(t, l, "HighErrors", true)
	if err := l.KeepChange(ctx, id, "bo"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := l.TakeBackOf(ctx, id); ok {
		t.Error("still ticked")
	}
	if _, err := l.TakeBack(ctx, takingBack(id)); !errors.Is(err, ErrMoved) {
		t.Errorf("taken back once withdrawn: %v", err)
	}
	steps, _, err := l.ProposalSteps(ctx, id, 20)
	if err != nil {
		t.Fatal(err)
	}
	var said bool
	for _, c := range steps {
		said = said || c.By == "bo" && c.What == "proposal #"+strconv.FormatInt(id, 10)+" won't be taken back"
	}
	if !said {
		t.Errorf("history: %+v", steps)
	}
}

// Lapilli's undo: of an applied, ticked change, once, with its approvals.
func TestTakeBack(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	plain := appliedTaken(t, l, "a", false)
	p := takingBack(plain)
	p.Rule = "a"
	if _, err := l.TakeBack(ctx, p); !errors.Is(err, ErrMoved) {
		t.Errorf("not ticked: %v", err)
	}
	waiting, err := l.Propose(ctx, proposal("b", KindFor))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.ApproveTakingBack(ctx, waiting, "ana", 1, time.Time{}); err != nil {
		t.Fatal(err)
	}
	p = takingBack(waiting)
	p.Rule = "b"
	if _, err := l.TakeBack(ctx, p); !errors.Is(err, ErrMoved) {
		t.Errorf("not applied: %v", err)
	}
	id := appliedTaken(t, l, "HighErrors", true)
	p = takingBack(id)
	p.Evidence = []byte(`{}`)
	if _, err := l.TakeBack(ctx, p); err == nil {
		t.Error("with no incident")
	}
	other, err := l.Propose(ctx, proposal("HighErrors", KindThreshold))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.TakeBack(ctx, takingBack(id)); !errors.Is(err, ErrProposed) {
		t.Errorf("another unfinished: %v", err)
	}
	if _, _, ok, _ := l.TookBack(ctx, id); ok {
		t.Error("said made")
	}
	if _, err := l.Move(ctx, other, []string{StateProposed}, StateDropped, "ana", Step{Reason: "no"}); err != nil {
		t.Fatal(err)
	}
	l.TellTo([]string{"webhook"})
	undo, err := l.TakeBack(ctx, takingBack(id))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := l.ProposalByID(ctx, undo)
	of, _ := l.ProposalByID(ctx, id)
	if u.State != StateApproved || u.MadeBy != Proposer || u.Follows != id || len(u.Approvals) != 1 ||
		u.Approvals[0].By != "ana" || !u.Approvals[0].At.Equal(of.Approvals[0].At) {
		t.Errorf("the undo: %+v", u)
	}
	if ev := toldEvents(t, l); len(ev) != 1 || ev[0] != "proposal.approved" {
		t.Errorf("told: %v", ev)
	}
	got, state, ok, err := l.TookBack(ctx, id)
	if err != nil || !ok || got != undo || state != StateApproved {
		t.Errorf("made: %d %s %v %v", got, state, ok, err)
	}
	if err := l.KeepChange(ctx, id, "bo"); !errors.Is(err, ErrMoved) {
		t.Errorf("withdrawn once made: %v", err)
	}
	// Refused, it isn't made again.
	if _, err := l.Move(ctx, undo, []string{StateApproved}, StateRefused, Proposer, Step{Reason: "no"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.TakeBack(ctx, takingBack(id)); !errors.Is(err, ErrMoved) {
		t.Errorf("made again: %v", err)
	}
}
