package ledger

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
)

// The alerts still on at the cursor that have been on long enough: the
// longest on first, one already on where the ledger begins said so, those
// ended or too young left out, a rule alone, every rule but some, or some
// rules alone, picked before the limit, and how many there are past it.
func TestStillFiring(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	to := t0.Add(4 * 24 * time.Hour)
	fs := []firing.Firing{
		{Rule: "BatchFailed", Labels: map[string]string{"job": "export"}, Start: t0},                       // on from where the ledger begins
		{Rule: "BatchFailed", Labels: map[string]string{"job": "import"}, Start: t0.Add(10 * time.Minute)}, // on since just after
		{Rule: "Lag", Labels: map[string]string{"pipeline": "a"}, Start: t0.Add(20 * time.Minute), End: t0.Add(40 * time.Minute)},
		{Rule: "Lag", Labels: map[string]string{"pipeline": "b"}, Start: t0.Add(3 * 24 * time.Hour)}, // on a day
		{Rule: "Watchdog", Labels: map[string]string{}, Start: t0},
	}
	f := Found{From: t0, To: to, Firings: fs, Run: Run{Kind: "hourly", Started: to, Finished: to, From: t0, To: to}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	at, err := l.Cursor(ctx)
	if err != nil || !at.Equal(to) {
		t.Fatalf("cursor %s, %v", at, err)
	}
	line := func(x StillOn) string {
		return fmt.Sprintf("%s %v %s %s %v", x.Rule, x.Labels, x.Start.Sub(t0), x.Age, x.AtStart)
	}
	for _, c := range []struct {
		name  string
		q     StillQuery
		want  []string
		total int
	}{
		{"on three days or more", StillQuery{At: at, Longer: 72 * time.Hour, Limit: 10}, []string{
			"BatchFailed map[job:export] 0s 96h0m0s true",
			"Watchdog map[] 0s 96h0m0s true",
			"BatchFailed map[job:import] 10m0s 95h50m0s false",
		}, 3},
		{"but a watchdog", StillQuery{At: at, Longer: 72 * time.Hour, Skip: []string{"Watchdog"}, Limit: 10}, []string{
			"BatchFailed map[job:export] 0s 96h0m0s true",
			"BatchFailed map[job:import] 10m0s 95h50m0s false",
		}, 2},
		{"any age, of one rule", StillQuery{Rule: "Lag", At: at, Limit: 10}, []string{
			"Lag map[pipeline:b] 72h0m0s 24h0m0s false",
		}, 1},
		{"a limit", StillQuery{At: at, Longer: 72 * time.Hour, Skip: []string{"Watchdog"}, Limit: 1}, []string{
			"BatchFailed map[job:export] 0s 96h0m0s true",
		}, 2},
		// A team's rules are picked before the limit, and in the count:
		// the younger alert of a rule not past the others' limit.
		{"some rules, before the limit", StillQuery{At: at, OnlyRules: true, Rules: []string{"Lag", "Watchdog"}, Skip: []string{"Watchdog"}, Limit: 1}, []string{
			"Lag map[pipeline:b] 72h0m0s 24h0m0s false",
		}, 1},
		{"some rules, counted", StillQuery{At: at, Longer: 72 * time.Hour, OnlyRules: true, Rules: []string{"BatchFailed"}, Limit: 1}, []string{
			"BatchFailed map[job:export] 0s 96h0m0s true",
		}, 2},
		{"no rule", StillQuery{At: at, OnlyRules: true, Limit: 10}, nil, 0},
		{"none asked", StillQuery{At: at, Longer: 72 * time.Hour}, nil, 0},
		{"no cursor", StillQuery{Longer: 72 * time.Hour, Limit: 10}, nil, 0},
	} {
		got, total, err := l.StillFiring(ctx, c.q)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, x := range got {
			lines = append(lines, line(x))
		}
		if !slices.Equal(lines, c.want) || total != c.total {
			t.Errorf("%s: %q of %d, want %q of %d", c.name, lines, total, c.want, c.total)
		}
	}
}

// --keep doesn't take a replayed alert still on, nor people's verdict of
// it: the next run continues it from its start, so its age doesn't start
// again, and the record begins where the prune left it all the same. One
// that ended goes, and so does a recorded one still on, which only its
// source ends.
func TestPruneKeepsAlertsOn(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	day := 24 * time.Hour
	to := t0.Add(10 * day)
	export := map[string]string{"job": "export"}
	record(t, l, t0, to, []firing.Firing{
		{Rule: "BatchFailed", Labels: export, Start: t0.Add(time.Hour)},
		{Rule: "Lag", Labels: map[string]string{"pipeline": "a"}, Start: t0.Add(time.Hour), End: t0.Add(2 * time.Hour)},
	})
	putFirings(t, l, "cw", t0, t0.Add(day), []firing.Firing{{Rule: "Alarm", Start: t0.Add(time.Hour)}})
	fs, err := l.Firings(ctx, FiringQuery{From: t0, To: to})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(fs, func(f Firing) bool { return f.Rule == "BatchFailed" })
	if i < 0 {
		t.Fatalf("no BatchFailed among %+v", fs)
	}
	if _, err := l.SetVerdict(ctx, keyOfFiring(fs[i]), VerdictChange{Action: text("yes")}, adminBy(), opts); err != nil {
		t.Fatal(err)
	}
	cut := t0.Add(5 * day)
	if err := l.Prune(ctx, cut); err != nil {
		t.Fatal(err)
	}
	// The next run finds it on from where it read, its margin.
	next := to.Add(time.Hour)
	if err := l.Record(ctx, Found{From: to, To: next, Since: map[string]time.Time{"BatchFailed": to.Add(-10 * time.Minute)},
		Firings: []firing.Firing{{Rule: "BatchFailed", Labels: export, Start: to.Add(-10 * time.Minute)}},
		Run:     Run{Kind: "hourly", Started: next, Finished: next, From: to, To: next}}, opts); err != nil {
		t.Fatal(err)
	}
	got, total, err := l.StillFiring(ctx, StillQuery{At: next, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || total != 1 || got[0].Rule != "BatchFailed" || !got[0].Start.Equal(t0.Add(time.Hour)) || got[0].Age != next.Sub(t0.Add(time.Hour)) {
		t.Errorf("still on after the prune: %+v of %d", got, total)
	}
	if vs, _ := l.VerdictsIn(ctx, t0, cut, nil); len(vs) != 1 || vs[0].Rule != "BatchFailed" {
		t.Errorf("people's verdicts kept: %+v", vs)
	}
	if fs, _ := l.Firings(ctx, FiringQuery{From: t0, To: cut}); len(fs) != 1 || fs[0].Rule != "BatchFailed" {
		t.Errorf("firings kept from before the prune: %+v", fs)
	}
	// The record begins where the prune left it, and a prune to an
	// earlier time doesn't move it back.
	for _, before := range []time.Time{cut, t0.Add(day)} {
		if err := l.Prune(ctx, before); err != nil {
			t.Fatal(err)
		}
		if lo, _, err := l.Bounds(ctx); err != nil || !lo.Equal(cut) {
			t.Errorf("pruned to %s: the earliest is %s, %v", before, lo, err)
		}
	}
}

// The alerts still on are read through the index on open firings, in
// either database, whichever rules are picked: not through a rule's
// firings, every one of which that ended would be read too.
func TestStillFiringIndexed(t *testing.T) {
	l := open(t, time.UTC)
	at := t0.Add(4 * 24 * time.Hour)
	for _, q := range []StillQuery{
		{At: at, Longer: 72 * time.Hour},
		{At: at, Longer: 72 * time.Hour, Skip: []string{"Watchdog"}},
		{At: at, Rule: "Lag"},
		{At: at, Longer: 72 * time.Hour, Skip: []string{"Watchdog"}, OnlyRules: true, Rules: []string{"BatchFailed", "Lag"}},
	} {
		where, args := stillWhere(l.d, q)
		for _, sq := range []string{
			"SELECT f.id FROM firings f JOIN series s ON s.id = f.series_id JOIN rules r ON r.id = f.rule_id WHERE " + where + " ORDER BY f.start_at, f.id LIMIT 500",
			"SELECT count(*) FROM firings f JOIN rules r ON r.id = f.rule_id WHERE " + where,
		} {
			p := plan(t, l, sq, args...)
			if !strings.Contains(p, "firings_open") || scansAll(l, p, "firings") || strings.Contains(p, "firings_rule") {
				t.Errorf("%+v: %s\nplan: %s", q, sq, p)
			}
		}
	}
}
