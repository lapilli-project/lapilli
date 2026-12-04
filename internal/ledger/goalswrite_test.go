package ledger

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
)

// goalLedger is a ledger with two teams, payments and search, made in the
// UI, and their ids.
func goalLedger(t *testing.T) (l *Ledger, pay, search int64) {
	t.Helper()
	ctx := context.Background()
	l = open(t, time.UTC)
	var err error
	if pay, err = l.PutTeam(ctx, Team{Name: "payments", Labels: incident.Labels{"team": {"payments"}}}, "ana"); err != nil {
		t.Fatal(err)
	}
	if search, err = l.PutTeam(ctx, Team{Name: "search", Labels: incident.Labels{"team": {"search"}}}, "ana"); err != nil {
		t.Fatal(err)
	}
	return l, pay, search
}

// goalNamed is the goal of a name.
func goalNamed(t *testing.T, l *Ledger, name string) Goal {
	t.Helper()
	g, err := l.GoalByName(context.Background(), name)
	if err != nil {
		t.Fatalf("goal %s: %v", name, err)
	}
	return g
}

// A goal is made in the UI, changed (its name fixed), and deleted, each
// noted in the activity log by the person; it is kept apart from what the
// file declares (declared 0), and who changed it last is the log's.
func TestPutGoalMadeChangedDeleted(t *testing.T) {
	ctx := context.Background()
	l, pay, _ := goalLedger(t)
	g := Goal{Name: "critical-caught", Measure: "critical.share_caught", AtLeast: "0.8", TeamID: pay}
	if err := l.PutGoal(ctx, g, "ana", true); err != nil {
		t.Fatal(err)
	}
	got := goalNamed(t, l, "critical-caught")
	if got.Declared || got.TeamID != pay || got.Each != "week" || got.AtLeast != "0.8" || got.Updated.IsZero() {
		t.Errorf("made: %+v", got)
	}
	by, at, ok, err := l.GoalChangedBy(ctx, "critical-caught")
	if err != nil || !ok || by != "ana" || at.IsZero() {
		t.Errorf("changed by: %q %v %t %v", by, at, ok, err)
	}
	g.AtLeast, g.Critical = "0.9", []string{"critical", "page"}
	if err := l.PutGoal(ctx, g, "bo", false); err != nil {
		t.Fatal(err)
	}
	got = goalNamed(t, l, "critical-caught")
	if got.AtLeast != "0.9" || !slices.Equal(got.Critical, []string{"critical", "page"}) || got.Declared {
		t.Errorf("changed: %+v", got)
	}
	if by, _, _, _ := l.GoalChangedBy(ctx, "critical-caught"); by != "bo" {
		t.Errorf("changed by after a change: %q", by)
	}
	// A name that isn't there can't be changed; one that is can't be made again.
	if err := l.PutGoal(ctx, Goal{Name: "nope", Measure: "firings", AtMost: "1"}, "ana", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("changing what isn't there: %v", err)
	}
	if err := l.PutGoal(ctx, g, "ana", true); err == nil || !strings.Contains(err.Error(), "there is a goal called critical-caught already") {
		t.Errorf("made twice: %v", err)
	}
	// The same checks as the file's.
	for _, bad := range []Goal{
		{Name: "Bad Name", Measure: "firings", AtMost: "1"},
		{Name: "two", Measure: "firings", AtMost: "1", AtLeast: "1"},
		{Name: "share", Measure: "precision", AtLeast: "80"},
		{Name: "each-deploy", Measure: "firings", AtMost: "1", Each: "deploy"},
		{Name: "sev", Measure: "critical.firings", AtMost: "1", Critical: []string{"cri\ntical"}},
		{Name: "sev2", Measure: "critical.firings", AtMost: "1", Critical: []string{"cri‮tical"}},
		{Name: "none", Measure: "nothing", AtMost: "1"},
	} {
		if err := l.PutGoal(ctx, bad, "ana", true); !invalidErr(err) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	// A team that isn't there.
	if err := l.PutGoal(ctx, Goal{Name: "ghost", Measure: "firings", AtMost: "1", TeamID: 999}, "ana", true); !invalidErr(err) {
		t.Errorf("a team that isn't there: %v", err)
	}
	if err := l.DeleteGoal(ctx, "critical-caught", "bo"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.GoalByName(ctx, "critical-caught"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after deleting: %v", err)
	}
	if err := l.DeleteGoal(ctx, "critical-caught", "bo"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting again: %v", err)
	}
	if by, _, ok, _ := l.GoalChangedBy(ctx, "critical-caught"); !ok || by != "ana" && by != "bo" {
		t.Errorf("the log keeps who changed it last: %q %t", by, ok)
	}
	want := []string{"goal critical-caught deleted", "goal critical-caught kept", "goal critical-caught kept"}
	if got := changesBy(t, l, "bo"); !slices.Equal(got, []string{"goal critical-caught deleted", "goal critical-caught kept"}) {
		t.Errorf("bo's changes: %v (all %v)", got, want)
	}
}

// What the file declares is the file's: the UI changes and deletes none of
// it (ErrDeclared), and a name is unique across both.
func TestPutGoalDeclared(t *testing.T) {
	ctx := context.Background()
	l, _, _ := goalLedger(t)
	d := Declared{Goals: []DeclaredGoal{{Goal: Goal{Name: "none-missed", Measure: "incidents.missed", AtMost: "0"}, Line: 3}}}
	reconcile(t, l, d, Leave{})
	g := Goal{Name: "none-missed", Measure: "incidents.missed", AtMost: "1"}
	if err := l.PutGoal(ctx, g, "ana", false); !errors.Is(err, ErrDeclared) {
		t.Errorf("changing a declared goal: %v", err)
	}
	if err := l.DeleteGoal(ctx, "none-missed", "ana"); !errors.Is(err, ErrDeclared) {
		t.Errorf("deleting a declared goal: %v", err)
	}
	if err := l.PutGoal(ctx, g, "ana", true); err == nil || !strings.Contains(err.Error(), "there is a goal called none-missed already") {
		t.Errorf("a name the file has: %v", err)
	}
	if got := goalNamed(t, l, "none-missed"); got.AtMost != "0" || !got.Declared {
		t.Errorf("kept as it was: %+v", got)
	}
}

// A team's editors keep their team's goals, before and after: not
// everyone's, not each team's (`*`), not another team's, and none moved to
// any of them. An editor of every team keeps any team's, an admin any.
func TestPutGoalScope(t *testing.T) {
	ctx := context.Background()
	l, pay, search := goalLedger(t)
	mine := WithTeams(ctx, []int64{pay})
	for _, g := range []Goal{
		{Name: "everyone", Measure: "firings", AtMost: "100"},
		{Name: "each", Measure: "firings", AtMost: "100", EveryTeam: true},
		{Name: "theirs", Measure: "firings", AtMost: "100", TeamID: search},
	} {
		if err := l.PutGoal(mine, g, "ed", true); !errors.Is(err, ErrNotYourTeam) {
			t.Errorf("%s made by a team's editor: %v", g.Name, err)
		}
		if err := l.PutGoal(ctx, g, "ana", true); err != nil {
			t.Fatal(err)
		}
		if err := l.PutGoal(mine, g, "ed", false); !errors.Is(err, ErrNotYourTeam) {
			t.Errorf("%s changed by a team's editor: %v", g.Name, err)
		}
		if err := l.DeleteGoal(mine, g.Name, "ed"); !errors.Is(err, ErrNotYourTeam) {
			t.Errorf("%s deleted by a team's editor: %v", g.Name, err)
		}
	}
	own := Goal{Name: "own", Measure: "firings", AtMost: "100", TeamID: pay}
	if err := l.PutGoal(mine, own, "ed", true); err != nil {
		t.Fatal(err)
	}
	// Moved to everyone, to each team, or to another team: refused after.
	for _, move := range []Goal{{TeamID: 0}, {EveryTeam: true}, {TeamID: search}} {
		g := own
		g.TeamID, g.EveryTeam = move.TeamID, move.EveryTeam
		if err := l.PutGoal(mine, g, "ed", false); !errors.Is(err, ErrNotYourTeam) {
			t.Errorf("moved to %+v: %v", move, err)
		}
	}
	if got := goalNamed(t, l, "own"); got.TeamID != pay || got.EveryTeam {
		t.Errorf("kept as it was: %+v", got)
	}
	own.AtMost = "50"
	if err := l.PutGoal(mine, own, "ed", false); err != nil {
		t.Errorf("their own, changed: %v", err)
	}
	// An editor of another team can't.
	if err := l.PutGoal(WithTeams(ctx, []int64{search}), own, "other", false); !errors.Is(err, ErrNotYourTeam) {
		t.Errorf("another team's editor: %v", err)
	}
	// An editor of every team keeps any team's, but not everyone's.
	both := WithTeams(ctx, []int64{pay, search})
	moved := own
	moved.TeamID = search
	if err := l.PutGoal(both, moved, "ed", false); err != nil {
		t.Errorf("moved between their teams: %v", err)
	}
	if err := l.PutGoal(both, Goal{Name: "everyone", Measure: "firings", AtMost: "1"}, "ed", false); !errors.Is(err, ErrNotYourTeam) {
		t.Errorf("an editor of every team, everyone's: %v", err)
	}
	if err := l.DeleteGoal(mine, "own", "ed"); !errors.Is(err, ErrNotYourTeam) {
		t.Errorf("deleting one moved to another team: %v", err)
	}
	if err := l.DeleteGoal(both, "own", "ed"); err != nil {
		t.Errorf("deleting theirs: %v", err)
	}
}

// The UI keeps MaxGoals at most, the last AdminGoals an admin's; a team's
// editors MaxTeamGoals of a team's; the ledger MaxGoals of each kind and
// the file's declared goals count against neither.
func TestPutGoalBounds(t *testing.T) {
	ctx := context.Background()
	l, pay, search := goalLedger(t)
	mine := WithTeams(ctx, []int64{pay, search})
	for i := range MaxTeamGoals {
		if err := l.PutGoal(mine, Goal{Name: fmt.Sprint("pay-", i), Measure: "firings", AtMost: "100", TeamID: pay}, "ed", true); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	over := Goal{Name: "pay-over", Measure: "firings", AtMost: "100", TeamID: pay}
	if err := l.PutGoal(mine, over, "ed", true); err == nil || !strings.Contains(err.Error(), "a team's editors make 10 of its goals at most") {
		t.Errorf("an eleventh of a team's: %v", err)
	}
	// The other team's editors can go on, to the last AdminGoals.
	n := MaxTeamGoals
	for i := 0; ; i++ {
		err := l.PutGoal(mine, Goal{Name: fmt.Sprint("search-", i), Measure: "firings", AtMost: "100", TeamID: search}, "ed", true)
		if err != nil {
			if !strings.Contains(err.Error(), fmt.Sprintf("the last %d goals the UI keeps are for admins", AdminGoals)) && !strings.Contains(err.Error(), "a team's editors make") {
				t.Fatalf("%d: %v", i, err)
			}
			break
		}
		n++
		if n > MaxGoals {
			t.Fatal("no bound")
		}
	}
	// An admin makes more, to MaxGoals, and not one more.
	for i := 0; ; i++ {
		err := l.PutGoal(ctx, Goal{Name: fmt.Sprint("admin-", i), Measure: "firings", AtMost: "100"}, "ana", true)
		if err != nil {
			if !strings.Contains(err.Error(), fmt.Sprintf("the UI keeps %d goals at most", MaxGoals)) {
				t.Fatalf("%d: %v", i, err)
			}
			break
		}
		if i > MaxGoals {
			t.Fatal("no bound")
		}
	}
	gs, _ := l.Goals(ctx)
	if len(gs) != MaxGoals {
		t.Errorf("the UI holds %d goals", len(gs))
	}
	// The file's own MaxGoals count against neither bound, and the ledger
	// keeps the two together, 100.
	var d Declared
	for i := range MaxGoals {
		d.Goals = append(d.Goals, DeclaredGoal{Goal: Goal{Name: fmt.Sprint("file-", i), Measure: "firings", AtMost: "100"}, Line: i + 1})
	}
	r, skipped := reconcile(t, l, d, Leave{})
	if r.Made != MaxGoals || len(skipped) != 0 {
		t.Errorf("the file's: %+v %v", r, skipped)
	}
	gs, _ = l.Goals(ctx)
	if len(gs) != 2*MaxGoals {
		t.Errorf("both: %d", len(gs))
	}
	d.Goals = d.Goals[:0]
	d.Goals = append(d.Goals, DeclaredGoal{Goal: Goal{Name: "file-extra", Measure: "firings", AtMost: "1"}, Line: 1})
	for i := range MaxGoals - 1 {
		d.Goals = append(d.Goals, DeclaredGoal{Goal: Goal{Name: fmt.Sprint("file-", i), Measure: "firings", AtMost: "100"}, Line: i + 2})
	}
	// One taken out and one added: the same count, kept.
	if r, skipped := reconcile(t, l, d, Leave{}); r.Made != 1 || r.Deleted != 1 || len(skipped) != 0 {
		t.Errorf("replaced: %+v %v", r, skipped)
	}
}

// The lists of severities counted as critical stay four in all, the file's
// and the UI's together: a fifth is refused, naming the four in use, in the
// UI and, skipped, in the file; a list another goal still counts is no
// fifth, and one given up frees its place.
func TestPutGoalFifthList(t *testing.T) {
	ctx := context.Background()
	l, _, _ := goalLedger(t)
	crit := func(name string, list ...string) Goal {
		return Goal{Name: name, Measure: "critical.firings", AtMost: "10", Critical: list}
	}
	for i, list := range [][]string{{"a"}, {"b"}, {"c"}} {
		if err := l.PutGoal(ctx, crit(fmt.Sprint("ui-", i), list...), "ana", true); err != nil {
			t.Fatal(err)
		}
	}
	d := Declared{Goals: []DeclaredGoal{{Goal: crit("file-d", "d"), Line: 2}}}
	if r, skipped := reconcile(t, l, d, Leave{}); r.Made != 1 || len(skipped) != 0 {
		t.Fatalf("the fourth: %+v %v", r, skipped)
	}
	err := l.PutGoal(ctx, crit("ui-fifth", "e"), "ana", true)
	if !invalidErr(err) || !strings.Contains(err.Error(), "[a]") || !strings.Contains(err.Error(), "[d]") || !strings.Contains(err.Error(), "at most") {
		t.Errorf("a fifth in the UI: %v", err)
	}
	// The same list as another's, or the default, is no fifth: the default
	// is a list too, so it is the fifth here.
	if err := l.PutGoal(ctx, crit("ui-again", "a"), "ana", true); err != nil {
		t.Errorf("a list in use: %v", err)
	}
	if err := l.PutGoal(ctx, crit("ui-default"), "ana", true); err == nil {
		t.Errorf("the default list is a fifth")
	}
	// Not a critical measure: no list at all.
	if err := l.PutGoal(ctx, Goal{Name: "plain", Measure: "firings", AtMost: "10"}, "ana", true); err != nil {
		t.Errorf("a goal with no list: %v", err)
	}
	// The file's fifth is skipped and said.
	d.Goals = append(d.Goals, DeclaredGoal{Goal: crit("file-e", "e"), Line: 7})
	_, skipped := reconcile(t, l, d, Leave{})
	if len(skipped) != 1 || skipped[0].Line != 7 || !strings.Contains(skipped[0].Error(), "[a]") {
		t.Errorf("the file's fifth: %v", skipped)
	}
	if _, err := l.GoalByName(ctx, "file-e"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the file's fifth was kept: %v", err)
	}
	// Changing the only goal that counts a list gives its place up.
	if err := l.PutGoal(ctx, crit("ui-1", "b2"), "ana", false); err != nil {
		t.Errorf("a list changed for another, the one it counted alone: %v", err)
	}
	if err := l.PutGoal(ctx, crit("ui-1", "e"), "ana", false); err != nil {
		t.Errorf("a list changed again: %v", err)
	}
	// And the file's, whose list is now in use, is kept next time.
	if r, skipped := reconcile(t, l, d, Leave{}); r.Made != 1 || len(skipped) != 0 {
		t.Errorf("the file's, once it fits: %+v %v", r, skipped)
	}
}

// A goal the file declares, of the name of one the UI made for the same
// whom, takes it over (its tasks kept, noted "declared in config"); for
// another whom, it is skipped and said; one the UI made that the file
// doesn't name is left alone, with or without --config-prune, and without a
// file, which deletes only what it declared.
func TestReconcileTakesOverGoals(t *testing.T) {
	ctx := context.Background()
	l, pay, search := goalLedger(t)
	for _, g := range []Goal{
		{Name: "paged", Measure: "critical.firings", AtMost: "40", TeamID: pay},
		{Name: "each", Measure: "refired.firings", AtMost: "0", EveryTeam: true},
		{Name: "all", Measure: "incidents.missed", AtMost: "0"},
		{Name: "other", Measure: "firings", AtMost: "9", TeamID: search},
		{Name: "mine", Measure: "firings", AtMost: "9"},
	} {
		if err := l.PutGoal(ctx, g, "ana", true); err != nil {
			t.Fatal(err)
		}
	}
	// A task about one of them, which the take-over keeps.
	tk := Task{Title: "Goal paged missed", Goal: "paged", TeamID: pay, Kind: "decide"}
	if _, err := l.MakeGoalTask(ctx, tk, 100, "lapilli"); err != nil {
		t.Fatal(err)
	}
	d := Declared{Goals: []DeclaredGoal{
		{Goal: Goal{Name: "paged", Measure: "critical.firings", AtMost: "30"}, Team: "payments", Line: 3},
		{Goal: Goal{Name: "each", Measure: "refired.firings", AtMost: "0"}, Team: "*", Line: 8},
		{Goal: Goal{Name: "all", Measure: "incidents.missed", AtMost: "1"}, Line: 12},
		{Goal: Goal{Name: "other", Measure: "firings", AtMost: "9"}, Team: "payments", Line: 15},
	}}
	r, skipped := reconcile(t, l, d, Leave{Prune: true})
	if r.Adopted != 3 || r.Made != 0 || r.Changed != 0 || r.Deleted != 0 || len(skipped) != 1 || skipped[0].Line != 15 || skipped[0].Kind != KindGoal ||
		!strings.Contains(skipped[0].Error(), "the UI's, for another team") {
		t.Errorf("taken over: %+v %v", r, skipped)
	}
	for _, name := range []string{"paged", "each", "all"} {
		if g := goalNamed(t, l, name); !g.Declared {
			t.Errorf("%s: %+v", name, g)
		}
	}
	if g := goalNamed(t, l, "paged"); g.AtMost != "30" {
		t.Errorf("paged as the file says: %+v", g)
	}
	if g := goalNamed(t, l, "other"); g.Declared || g.TeamID != search || g.AtMost != "9" {
		t.Errorf("other kept as the UI's: %+v", g)
	}
	if g := goalNamed(t, l, "mine"); g.Declared {
		t.Errorf("the one the file doesn't name, pruned or not: %+v", g)
	}
	if !slices.Contains(changesBy(t, l, ConfigBy), "goal paged declared in config") {
		t.Errorf("activity: %v", changesBy(t, l, ConfigBy))
	}
	open, err := l.OpenGoalTasks(ctx)
	if err != nil || open[GoalKey("paged", pay)] == 0 {
		t.Errorf("the task kept: %v %v", open, err)
	}
	// The same file again writes nothing.
	if r, _ := reconcile(t, l, d, Leave{}); r.Any() {
		t.Errorf("again: %+v", r)
	}
	// Without a file, what it declared is deleted and the UI's stays.
	if r, _ := reconcile(t, l, Declared{}, Leave{NoFile: true}); r.Deleted != 3 {
		t.Errorf("no file: %+v", r)
	}
	var names []string
	gs, _ := l.Goals(ctx)
	for _, g := range gs {
		names = append(names, g.Name)
	}
	if !slices.Equal(names, []string{"mine", "other"}) {
		t.Errorf("left: %v", names)
	}
	// The file takes one out of what it declares: deleted, and the UI's stays.
	reconcile(t, l, Declared{Goals: []DeclaredGoal{{Goal: Goal{Name: "mine", Measure: "firings", AtMost: "9"}, Line: 1}}}, Leave{})
	if r, _ := reconcile(t, l, Declared{}, Leave{Prune: true}); r.Deleted != 1 {
		t.Errorf("pruned: %+v", r)
	}
	if gs, _ = l.Goals(ctx); len(gs) != 1 || gs[0].Name != "other" {
		t.Errorf("pruned left: %+v", gs)
	}
}

// A team deleted takes the goals made in the UI for it, each noted; a team
// a declared goal names can't be deleted, as before.
func TestDeleteTeamTakesGoals(t *testing.T) {
	ctx := context.Background()
	l, pay, search := goalLedger(t)
	for _, g := range []Goal{
		{Name: "pay-a", Measure: "firings", AtMost: "9", TeamID: pay},
		{Name: "pay-b", Measure: "firings", AtMost: "9", TeamID: pay},
		{Name: "search-a", Measure: "firings", AtMost: "9", TeamID: search},
		{Name: "each", Measure: "firings", AtMost: "9", EveryTeam: true},
		{Name: "all", Measure: "firings", AtMost: "9"},
	} {
		if err := l.PutGoal(ctx, g, "ana", true); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.DeleteTeam(ctx, pay, "ana"); err != nil {
		t.Fatal(err)
	}
	var names []string
	gs, _ := l.Goals(ctx)
	for _, g := range gs {
		names = append(names, g.Name)
	}
	if !slices.Equal(names, []string{"all", "each", "search-a"}) {
		t.Errorf("left: %v", names)
	}
	if got := changesBy(t, l, "ana"); !slices.Contains(got, "goal pay-a deleted, as team payments was deleted") {
		t.Errorf("activity: %v", got)
	}
	// A declared goal naming a team: refused to delete it, as before.
	reconcile(t, l, Declared{Goals: []DeclaredGoal{{Goal: Goal{Name: "s", Measure: "firings", AtMost: "1"}, Team: "search", Line: 1}}}, Leave{})
	if err := l.DeleteTeam(ctx, search, "ana"); !errors.Is(err, ErrNamedByDeclared) {
		t.Errorf("a team a declared goal names: %v", err)
	}
	// And a team only the UI's goals name is renamed and deleted freely.
	l2, p2, _ := goalLedger(t)
	if err := l2.PutGoal(ctx, Goal{Name: "g", Measure: "firings", AtMost: "1", TeamID: p2}, "ana", true); err != nil {
		t.Fatal(err)
	}
	if _, err := l2.PutTeam(ctx, Team{ID: p2, Name: "payments2", Labels: incident.Labels{"team": {"payments"}}}, "ana"); err != nil {
		t.Errorf("renamed a team the UI's goals name: %v", err)
	}
}

// A number the UI or the API gives is kept as a plain number, 40 bytes at
// most as written: not a megabyte copied into the activity log at each
// edit, and not a form (0x1p-2, +.5, 0.8e0, 00000.5) a YAML file would
// read as a string.
func TestPutGoalNumberKeptPlain(t *testing.T) {
	ctx := context.Background()
	l, pay, _ := goalLedger(t)
	long := "0." + strings.Repeat("0", 900_000) + "1"
	err := l.PutGoal(ctx, Goal{Name: "long", Measure: "precision", AtLeast: long, TeamID: pay}, "ana", true)
	if !errors.As(err, new(ErrInvalid)) {
		t.Errorf("a number of %d bytes: %v", len(long), err)
	}
	if err := l.PutGoal(ctx, Goal{Name: "edge", Measure: "precision", AtLeast: "0." + strings.Repeat("0", 38), TeamID: pay}, "ana", true); err != nil {
		t.Errorf("a number of 40 bytes: %v", err)
	}
	if err := l.PutGoal(ctx, Goal{Name: "toolong", Measure: "precision", AtLeast: "0." + strings.Repeat("0", 39), TeamID: pay}, "ana", true); !errors.As(err, new(ErrInvalid)) {
		t.Errorf("a number of 41 bytes: %v", err)
	}
	for in, want := range map[string]string{"0x1p-1": "0.5", "+.5": "0.5", "0.8e0": "0.8", "00000.5": "0.5", " 0.25 ": "0.25", "1": "1"} {
		name := "n" + strings.NewReplacer(".", "d", "+", "p", "-", "m", " ", "s").Replace(in)
		g := Goal{Name: name, Measure: "precision", AtLeast: in, TeamID: pay}
		if err := l.PutGoal(ctx, g, "ana", true); err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := goalNamed(t, l, name).AtLeast; got != want {
			t.Errorf("%q kept as %q, want %q", in, got, want)
		}
	}
	g := Goal{Name: "slack", Measure: "precision", NoWorseThan: "before", Each: "sale", By: "0x1p-4", TeamID: pay}
	if err := l.PutGoal(ctx, g, "ana", true); err != nil {
		t.Fatal(err)
	}
	if got := goalNamed(t, l, "slack").By; got != "0.0625" {
		t.Errorf("by kept as %q", got)
	}
}

// A severity holds no space but a plain one, none at either end: "critical"
// and "critical" with a no-break space are not two severities.
func TestPlainSeverityRefusesOddSpaces(t *testing.T) {
	for s, want := range map[string]bool{
		"critical": true, "page now": true, "critical ": false, " critical": false,
		"page now": false, "page　now": false, "page now": false, "page​now": false,
	} {
		if got := plainSeverity(s); got != want {
			t.Errorf("plainSeverity(%q) = %t, want %t", s, got, want)
		}
	}
	g := Goal{Name: "g", Measure: "critical.firings", AtMost: "1", Critical: []string{"page now"}}
	if err := CheckGoal(&g); !errors.As(err, new(ErrInvalid)) {
		t.Errorf("a severity with a no-break space: %v", err)
	}
}
