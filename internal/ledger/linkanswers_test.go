package ledger

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/verdict"
)

// keptFor keeps an answer about a link to Errors' alert starting at.
func keptFor(t *testing.T, l *Ledger, at time.Time, answer string, labels ...string) error {
	t.Helper()
	q := LinkQuery{Alert: "Errors", Labels: linkLabelsOf(labels...), Start: at, Within: twoMinutes}
	_, err := l.KeepLinkAnswer(context.Background(), q, answer, "", VerdictBy{By: "ana", Now: at.Add(time.Minute)}, 2*time.Hour)
	return err
}

func answersWaiting(t *testing.T, l *Ledger) int {
	t.Helper()
	var n int
	if err := l.r.QueryRow("SELECT count(*) FROM link_answers").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func actionOn(t *testing.T, l *Ledger, at time.Time) []string {
	t.Helper()
	vs, err := l.VerdictsIn(context.Background(), at.Add(-time.Hour), at.Add(time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range vs {
		out = append(out, v.Labels["pod"]+" "+v.Action+" "+v.ActionBy)
	}
	return out
}

// Two firings at one distance that both tie the link exactly: the answer is
// attached to neither, and lapses.
func TestLinkAnswerTiedToNeither(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	if err := keptFor(t, l, at, verdict.ActionYes, "service", "checkout", "pod", "a", "node", "n1"); err != nil {
		t.Fatal(err)
	}
	record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), []firing.Firing{
		{Rule: "Errors", Labels: map[string]string{"service": "checkout"}, Start: at, End: at.Add(time.Minute)},
		{Rule: "Errors", Labels: map[string]string{"pod": "a"}, Start: at, End: at.Add(time.Minute)},
	})
	if got := actionOn(t, l, at); len(got) != 0 || answersWaiting(t, l) != 1 {
		t.Errorf("tied: %v, %d waiting", got, answersWaiting(t, l))
	}
	record(t, l, at, at.Add(6*time.Hour), nil)
	if n := answersWaiting(t, l); n != 0 {
		t.Errorf("%d waiting after it lapsed", n)
	}
	if c := l.LinkAnswerCounts(); c != (LinkAnswerCounts{Kept: 1, Lapsed: 1}) {
		t.Errorf("counts: %+v", c)
	}
}

// An answer that waits is attached to the one firing that ties it, and not
// to one that only agrees.
func TestLinkAnswerAttachedExactly(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	if err := keptFor(t, l, at, verdict.ActionNo, "service", "checkout", "pod", "a"); err != nil {
		t.Fatal(err)
	}
	// One that only agrees first: nothing is attached to it.
	record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), []firing.Firing{
		{Rule: "Errors", Labels: map[string]string{"service": "checkout", "pod": "a", "zone": "b"}, Start: at, End: at.Add(time.Minute)},
	})
	if got := actionOn(t, l, at); len(got) != 0 {
		t.Fatalf("attached to one that only agrees: %v", got)
	}
	record(t, l, at.Add(-time.Hour), at.Add(90*time.Minute), []firing.Firing{
		{Rule: "Errors", Labels: map[string]string{"service": "checkout", "pod": "a", "zone": "b"}, Start: at, End: at.Add(time.Minute)},
		{Rule: "Errors", Labels: map[string]string{"service": "checkout", "pod": "a"}, Start: at.Add(time.Minute), End: at.Add(2 * time.Minute)},
	})
	if got := actionOn(t, l, at); len(got) != 1 || got[0] != "a no ana" || answersWaiting(t, l) != 0 {
		t.Errorf("attached: %q, %d waiting", got, answersWaiting(t, l))
	}
}

func TestLinkAnswerRefusedAndBounded(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	// A firing recorded, or one that should have been.
	if err := keptFor(t, l, vAt(14, 12), verdict.ActionYes, "service", "checkout", "pod", "a"); !errors.Is(err, ErrLinkRecorded) {
		t.Errorf("recorded: %v", err)
	}
	if err := keptFor(t, l, vAt(20, 0), verdict.ActionYes, "service", "checkout"); !errors.Is(err, ErrLinkRecorded) {
		t.Errorf("should have been: %v", err)
	}
	q := LinkQuery{Alert: "Nothing", Start: at}
	if _, err := l.KeepLinkAnswer(context.Background(), q, verdict.ActionYes, "", VerdictBy{By: "ana", Now: at}, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such rule: %v", err)
	}
	q = LinkQuery{Alert: "Errors", Source: "cloudwatch-prod", Start: at}
	if _, err := l.KeepLinkAnswer(context.Background(), q, verdict.ActionYes, "", VerdictBy{By: "ana", Now: at}, time.Hour); err == nil {
		t.Error("a cloud alarm's answer kept")
	}
	if _, err := l.w.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO link_answers (rule, labels, time_at, within_s, answer, by, said_at, lapse_at)
		SELECT 'Errors', '{}', ?, 120, 'yes', 'bo', ?, ? FROM n`, MaxLinkAnswers, at.Unix(), at.Unix(), at.Unix()+3600); err != nil {
		t.Skip("a recursive insert, SQLite's alone here: " + err.Error())
	}
	if err := keptFor(t, l, at, verdict.ActionYes, "service", "checkout"); !errors.Is(err, ErrTooManyLinkAnswers) {
		t.Errorf("past the bound: %v", err)
	}
	// Pruned with the firings.
	if err := l.Prune(context.Background(), at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if n := answersWaiting(t, l); n != 0 {
		t.Errorf("%d left after pruning", n)
	}
}

// An answer that waits goes with the ledger it is copied into.
func TestLinkAnswerCopied(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	if err := keptFor(t, l, at, verdict.ActionYes, "service", "checkout", "pod", "a"); err != nil {
		t.Fatal(err)
	}
	to := open(t, time.UTC)
	if _, err := Copy(context.Background(), l, to, nil); err != nil {
		t.Fatal(err)
	}
	if n := answersWaiting(t, to); n != 1 {
		t.Fatalf("%d copied", n)
	}
	record(t, to, at.Add(-time.Hour), at.Add(time.Hour), []firing.Firing{
		{Rule: "Errors", Labels: map[string]string{"service": "checkout", "pod": "a"}, Start: at, End: at.Add(time.Minute)},
	})
	if got := actionOn(t, to, at); len(got) != 1 || got[0] != "a yes ana" {
		t.Errorf("attached in the copy: %q", got)
	}
}

// keepAs keeps w's answer about a link to Errors' checkout alert starting
// at, said when w says.
func keepAs(l *Ledger, ctx context.Context, at time.Time, answer string, w VerdictBy) error {
	q := LinkQuery{Alert: "Errors", Labels: linkLabelsOf("service", "checkout", "pod", "a"), Start: at, Within: twoMinutes}
	_, err := l.KeepLinkAnswer(ctx, q, answer, "", w, 2*time.Hour)
	return err
}

func said(t *testing.T, l *Ledger) string {
	t.Helper()
	cs, err := l.ChangesSince(context.Background(), t0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, c.What)
	}
	return strings.Join(out, "\n")
}

func firingAt(at time.Time, labels ...string) firing.Firing {
	return firing.Firing{Rule: "Errors", Labels: linkLabelsOf(labels...), Start: at, End: at.Add(time.Minute)}
}

// Only a link that can tie one firing keeps an answer: one by its start,
// and not a time it was on (a group's link), nor a cloud alarm's.
func TestLinkAnswerKeptOfAStartAlone(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	labels := linkLabelsOf("service", "checkout")
	for _, q := range []LinkQuery{
		{Alert: "Errors", Labels: labels, At: at},
		{Alert: "disk-full", Source: "cloudwatch-prod", Start: at},
		{Alert: "Errors", Labels: labels},
	} {
		if _, err := l.KeepLinkAnswer(context.Background(), q, verdict.ActionYes, "", VerdictBy{By: "ana", Now: at}, time.Hour); !errors.Is(err, ErrLinkNotExact) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if n := answersWaiting(t, l); n != 0 {
		t.Errorf("%d kept", n)
	}
}

// What lapses says which it was: no firing recorded, or one recorded that
// the link didn't tie alone.
func TestLinkAnswerLapseReasons(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	later := at.Add(10 * time.Minute)
	for _, x := range []time.Time{at, later} {
		if err := keepAs(l, context.Background(), x, verdict.ActionYes, VerdictBy{By: "ana", Now: x}); err != nil {
			t.Fatal(err)
		}
	}
	// At the first, a firing with a label the link left out.
	record(t, l, t0.Add(29*time.Hour), at.Add(6*time.Hour), []firing.Firing{firingAt(at, "service", "checkout", "pod", "a", "zone", "b")})
	log := said(t, l)
	for _, want := range []string{
		" at " + at.UTC().Format(time.RFC3339) + ": recorded, but the link tied none or several of its firings",
		" at " + later.UTC().Format(time.RFC3339) + ": no firing of it was recorded",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the log has no %q:\n%s", want, log)
		}
	}
}

// Sent twice, an answer is kept, and counted, once; changed, it is the
// later one.
func TestLinkAnswerSentTwice(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	ctx := context.Background()
	for i, answer := range []string{verdict.ActionYes, verdict.ActionYes, verdict.ActionNo} {
		if err := keepAs(l, ctx, at, answer, VerdictBy{By: "ana", Now: at.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	if n, c := answersWaiting(t, l), l.LinkAnswerCounts(); n != 1 || c != (LinkAnswerCounts{Kept: 1}) {
		t.Fatalf("%d waiting, %+v", n, c)
	}
	if n := strings.Count(said(t, l), "verdict kept from a link"); n != 2 {
		t.Errorf("%d rows of what was kept, not one a change", n)
	}
	record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), []firing.Firing{firingAt(at, "service", "checkout", "pod", "a")})
	if got := actionOn(t, l, at); len(got) != 1 || got[0] != "a no ana" {
		t.Errorf("attached: %q", got)
	}
	if c := l.LinkAnswerCounts(); c != (LinkAnswerCounts{Kept: 1, Attached: 1}) {
		t.Errorf("counts: %+v", c)
	}
}

// An answer dropped for a later one isn't counted as attached.
func TestLinkAnswerAnsweredSinceNotAttached(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	ctx := context.Background()
	f := firingAt(at, "service", "checkout", "pod", "a")
	found := []firing.Firing{f}
	record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), found)
	if _, err := l.SetVerdict(ctx, FiringKey{Rule: "Errors", Labels: f.Labels, Start: f.Start},
		VerdictChange{Action: new(verdict.ActionNo)}, VerdictBy{By: "bo", Admin: true, Now: at.Add(time.Hour)}, verdict.Options{}); err != nil {
		t.Fatal(err)
	}
	// Kept before bo answered, and still waiting.
	if err := l.write(ctx, func(t *txn) error {
		_, err := t.ExecContext(t.ctx, `INSERT INTO link_answers (rule, labels, time_at, within_s, answer, by, said_at, lapse_at)
			VALUES ('Errors', ?, ?, 120, 'yes', 'ana', ?, ?)`, `{"pod":"a","service":"checkout"}`, at.Unix(), at.Unix(), at.Add(6*time.Hour).Unix())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	record(t, l, t0.Add(29*time.Hour), at.Add(2*time.Hour), found)
	if got := actionOn(t, l, at); len(got) != 1 || got[0] != "a no bo" || answersWaiting(t, l) != 0 {
		t.Errorf("%q, %d waiting", got, answersWaiting(t, l))
	}
	if c := l.LinkAnswerCounts(); c.Attached != 0 {
		t.Errorf("counted as attached: %+v", c)
	}
}

// An answer is kept for an alert a few minutes past serve's clock at most.
func TestLinkAnswerNotKeptAhead(t *testing.T) {
	l := linkLedger(t)
	now := t0.Add(30 * time.Hour)
	ctx := context.Background()
	if err := keepAs(l, ctx, now.Add(6*time.Minute), verdict.ActionYes, VerdictBy{By: "ana", Now: now}); !errors.Is(err, ErrLinkAhead) {
		t.Errorf("six minutes ahead: %v", err)
	}
	if err := keepAs(l, ctx, now.Add(4*time.Minute), verdict.ActionYes, VerdictBy{By: "ana", Now: now}); err != nil {
		t.Errorf("four minutes ahead: %v", err)
	}
}

// Who isn't an admin keeps, and has attached, nothing of an alert that
// started more than VerdictAge before they said it.
func TestLinkAnswerOfAnOldAlert(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	ctx := context.Background()
	old := VerdictBy{By: "ana", Now: at.Add(VerdictAge + time.Hour)}
	if err := keepAs(l, ctx, at, verdict.ActionYes, old); !errors.Is(err, ErrTooOld) {
		t.Errorf("an editor: %v", err)
	}
	old.Admin = true
	if err := keepAs(l, ctx, at, verdict.ActionYes, old); err != nil {
		t.Fatalf("an admin: %v", err)
	}
	// Kept in time by one, and the firing that ties it older than they may
	// answer: it started a minute before the alert said.
	edge := at.Add(VerdictAge - 30*time.Second)
	if err := keepAs(l, ctx, at.Add(time.Hour), verdict.ActionNo, VerdictBy{By: "bo", Now: edge.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	record(t, l, t0.Add(29*time.Hour), at.Add(2*time.Hour), []firing.Firing{
		firingAt(at, "service", "checkout", "pod", "a"),
		firingAt(at.Add(time.Hour-time.Minute), "service", "checkout", "pod", "a"),
	})
	if got := actionOn(t, l, at); len(got) != 1 || got[0] != "a yes ana" {
		t.Errorf("attached: %q", got)
	}
	if !strings.Contains(said(t, l), "not taken, the firing is older than its writer may answer") {
		t.Errorf("no reason:\n%s", said(t, l))
	}
}

// An answer whose writer's role the ledger saw taken away since, with none
// left, isn't attached.
func TestLinkAnswerOfARoleTakenAway(t *testing.T) {
	ctx := context.Background()
	at := t0.Add(30 * time.Hour)
	for _, c := range []struct {
		name   string
		left   []Grant
		admin  bool
		attach bool
	}{
		{name: "taken away"},
		{name: "another left", left: []Grant{{Who: "user:ana"}}, attach: true},
		{name: "an admin", admin: true, attach: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := linkLedger(t)
			id, err := l.PutGrant(ctx, Grant{Who: "user:ana"}, "root")
			if err != nil {
				t.Fatal(err)
			}
			if err := keepAs(l, ctx, at, verdict.ActionYes, VerdictBy{By: "ana", Admin: c.admin, Now: at}); err != nil {
				t.Fatal(err)
			}
			if err := l.DeleteGrant(ctx, id, "root"); err != nil {
				t.Fatal(err)
			}
			for _, g := range c.left {
				if _, err := l.PutGrant(ctx, g, "root"); err != nil {
					t.Fatal(err)
				}
			}
			record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), []firing.Firing{firingAt(at, "service", "checkout", "pod", "a")})
			if got := actionOn(t, l, at); (len(got) == 1) != c.attach {
				t.Errorf("attached: %q", got)
			}
			if !c.attach && !strings.Contains(said(t, l), "not taken, its writer's role was taken away or ended since") {
				t.Errorf("no reason:\n%s", said(t, l))
			}
		})
	}
}

// A role that ended since an answer was said is one taken away: the answer
// isn't attached, unless another role still covers the firing.
func TestLinkAnswerOfARoleThatEnded(t *testing.T) {
	ctx := context.Background()
	at := t0.Add(30 * time.Hour)
	for _, c := range []struct {
		name   string
		team   bool // another role, of the firing's team alone, still held
		ended  time.Time
		attach bool
	}{
		{name: "ended since", ended: at.Add(time.Minute)},
		{name: "ended since, a role of the firing's team left", team: true, ended: at.Add(time.Minute), attach: true},
		// Ended before it was said: what let them say it wasn't this role.
		{name: "ended before", ended: at.Add(-time.Minute), attach: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := linkLedger(t)
			id, err := l.PutGrant(ctx, Grant{Who: "user:ana"}, "root")
			if err != nil {
				t.Fatal(err)
			}
			if c.team {
				team, err := l.PutTeam(ctx, Team{Name: "checkout", Rules: "Errors"}, "root")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := l.PutGrant(ctx, Grant{Who: "user:ana", TeamID: team}, "root"); err != nil {
					t.Fatal(err)
				}
			}
			if err := keepAs(l, ctx, at, verdict.ActionYes, VerdictBy{By: "ana", Now: at}); err != nil {
				t.Fatal(err)
			}
			// A role can't be given an end already past: it passes.
			if err := l.write(ctx, func(t *txn) error {
				_, err := t.ExecContext(t.ctx, "UPDATE grants SET expires = ? WHERE id = ?", c.ended.Unix(), id)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), []firing.Firing{firingAt(at, "service", "checkout", "pod", "a")})
			if got := actionOn(t, l, at); (len(got) == 1) != c.attach {
				t.Errorf("attached: %q", got)
			}
			if !c.attach && !strings.Contains(said(t, l), "not taken, its writer's role was taken away or ended since") {
				t.Errorf("no reason:\n%s", said(t, l))
			}
		})
	}
}

// A service account's answer is attached while the account still edits the
// firing: not once it is removed, has ended, or another was made under its
// name.
func TestLinkAnswerOfAServiceAccount(t *testing.T) {
	ctx := context.Background()
	at := t0.Add(30 * time.Hour)
	account := ServiceAccount{Name: "ci-bot", Role: ServiceEditor}
	exec := func(l *Ledger, q string, args ...any) error {
		return l.write(ctx, func(t *txn) error {
			_, err := t.ExecContext(t.ctx, q, args...)
			return err
		})
	}
	for _, c := range []struct {
		name   string
		then   func(l *Ledger, id int64) error
		attach bool
	}{
		{name: "as it was", then: func(*Ledger, int64) error { return nil }, attach: true},
		{name: "removed", then: func(l *Ledger, id int64) error { return l.DeleteServiceAccount(ctx, id, "root") }},
		{name: "ended", then: func(l *Ledger, id int64) error {
			return exec(l, "UPDATE service_accounts SET expires = ? WHERE id = ?", at.Add(time.Minute).Unix(), id)
		}},
		{name: "made again", then: func(l *Ledger, id int64) error {
			if err := l.DeleteServiceAccount(ctx, id, "root"); err != nil {
				return err
			}
			_, err := l.PutServiceAccount(ctx, account, "root")
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := linkLedger(t)
			id, err := l.PutServiceAccount(ctx, account, "root")
			if err != nil {
				t.Fatal(err)
			}
			if err := keepAs(l, ctx, at, verdict.ActionYes, VerdictBy{By: "sa:ci-bot", Now: at}); err != nil {
				t.Fatal(err)
			}
			if err := c.then(l, id); err != nil {
				t.Fatal(err)
			}
			record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), []firing.Firing{firingAt(at, "service", "checkout", "pod", "a")})
			if got := actionOn(t, l, at); (len(got) == 1) != c.attach {
				t.Errorf("attached: %q", got)
			}
			if !c.attach && !strings.Contains(said(t, l), "not taken, its writer's role was taken away or ended since") {
				t.Errorf("no reason:\n%s", said(t, l))
			}
		})
	}
}
