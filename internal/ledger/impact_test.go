package ledger

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
)

// impactRun records a run of [from, from+1h] that read the impact signal
// with crit, finding windows.
func impactRun(t *testing.T, l *Ledger, from time.Time, crit string, windows ...incident.Incident) {
	t.Helper()
	f := Found{From: from, To: from.Add(time.Hour), ImpactOn: crit != "", ImpactSince: from.Add(-time.Hour), ImpactCriterion: crit, Impact: windows,
		Run: Run{Kind: "test", Started: from, Finished: from, From: from, To: from.Add(time.Hour)}}
	if crit == "" {
		f.ImpactSince = time.Time{}
	}
	if err := l.Record(context.Background(), f, opts); err != nil {
		t.Fatal(err)
	}
}

// impactRunOver records a run of [from, from+long] that read the impact
// signal with crit, finding windows.
func impactRunOver(t *testing.T, l *Ledger, from time.Time, long time.Duration, crit string, windows ...incident.Incident) {
	t.Helper()
	f := Found{From: from, To: from.Add(long), ImpactOn: true, ImpactSince: from, ImpactCriterion: crit, Impact: windows,
		Run: Run{Kind: "test", Started: from, Finished: from, From: from, To: from.Add(long)}}
	if err := l.Record(context.Background(), f, opts); err != nil {
		t.Fatal(err)
	}
}

func impactWindow(id string, start time.Time, d time.Duration) incident.Incident {
	return incident.Incident{ID: id, Title: "user impact (--impact)", Start: start, End: start.Add(d), Candidate: true}
}

// A run that reads another criterion than the one the record is kept by
// leaves the record's start, its criterion and its data as they were, and
// keeps a floor at its start, until the one in effect is read again; a
// window on at its start is its own, not the one before's going on.
// Turned off, the record ends, the floor with it; turned on again, the
// record is the new one's from the run's start, and the weeks before wait
// to be read again.
func TestImpactCriterionChanged(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	impactRun(t, l, t0, "5m a > 1", impactWindow("w", t0.Add(30*time.Minute), 30*time.Minute))
	impactRun(t, l, t0.Add(time.Hour), "5m a > 1")
	k, err := l.ImpactKept(ctx)
	if err != nil || !k.Since.Equal(t0.Add(-time.Hour)) || k.Criterion != "5m a > 1" || k.Again != "" {
		t.Fatalf("read with one: %+v %v", k, err)
	}
	// Read with another from 02:00, which finds a window on since 01:50.
	at := t0.Add(2 * time.Hour)
	impactRun(t, l, at, "5m b > 1", impactWindow("w", at.Add(-10*time.Minute), 20*time.Minute))
	k, err = l.ImpactKept(ctx)
	if err != nil || !k.Since.Equal(t0.Add(-time.Hour)) || k.Criterion != "5m a > 1" || k.Read != "5m b > 1" || !k.Floor.Equal(at) || !k.From().IsZero() {
		t.Errorf("read with another: %+v %v", k, err)
	}
	ws, err := l.ImpactWindows(ctx, t0, at.Add(time.Hour))
	if err != nil || len(ws) != 2 || !ws[0].End.Equal(t0.Add(time.Hour)) || !ws[1].Start.Equal(at.Add(-10*time.Minute)) {
		t.Errorf("the windows: %+v %v", ws, err)
	}
	// One not read ends it, the criterion forgotten.
	impactRun(t, l, at.Add(time.Hour), "")
	if k, err = l.ImpactKept(ctx); err != nil || !k.Since.IsZero() || k.Criterion != "" || k.Again != "" || k.Read != "" || !k.Floor.IsZero() {
		t.Errorf("not read: %+v %v", k, err)
	}
	// Read again, from its own start, the weeks before it wait.
	impactRun(t, l, at.Add(2*time.Hour), "5m b > 1")
	if k, err = l.ImpactKept(ctx); err != nil || !k.Since.Equal(at.Add(time.Hour)) || k.Criterion != "5m b > 1" || k.Again != againDue || !k.Floor.IsZero() {
		t.Errorf("turned on again: %+v %v", k, err)
	}
}

// Read with another criterion, a window found before that is on past the
// run's start ends there; one the new criterion finds starting in the same
// minute as one kept is kept too, by a key of its own.
func TestImpactChangeEndsTheOneBefore(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	from := t0.Add(time.Hour)
	f := Found{From: from, To: from.Add(2 * time.Hour), ImpactOn: true, ImpactSince: from.Add(-time.Hour), ImpactCriterion: "a",
		Impact: []incident.Incident{impactWindow("w", from.Add(50*time.Minute), 40*time.Minute)},
		Run:    Run{Kind: "test", Started: from, Finished: from, From: from, To: from.Add(2 * time.Hour)}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	// Replayed again from 02:00, with another criterion, which finds a
	// window from 01:50 too.
	again := from.Add(time.Hour)
	f = Found{From: again, To: again.Add(time.Hour), ImpactOn: true, ImpactSince: again.Add(-time.Hour), ImpactCriterion: "b",
		Impact: []incident.Incident{impactWindow("v", from.Add(50*time.Minute), 20*time.Minute)},
		Run:    Run{Kind: "test", Started: again, Finished: again, From: again, To: again.Add(time.Hour)}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	ws, err := l.ImpactWindows(ctx, t0, again.Add(time.Hour))
	if err != nil || len(ws) != 2 {
		t.Fatalf("%+v %v", ws, err)
	}
	if !ws[0].End.Equal(again) || ws[0].ID == ws[1].ID || !ws[1].End.Equal(from.Add(70*time.Minute)) {
		t.Errorf("the one before ends at %s; keys %s %s; the new one ends at %s", ws[0].End, ws[0].ID, ws[1].ID, ws[1].End)
	}
}

// Read again over [From, To] with a criterion, the windows found before
// from From on give way to those it found, keeping what was decided about
// them; one on at From ends there; the stones are given again; and the
// record is kept by it from From. Read past by the runs, it is refused.
func TestReadAgain(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	week := 7 * 24 * time.Hour
	start := t0.Add(-4 * week)
	// The runs read "old" from four weeks before: a window before the
	// read again, one on at its start, one after it, dismissed.
	f := Found{From: start, To: t0, ImpactOn: true, ImpactSince: start, ImpactCriterion: "old",
		Impact: []incident.Incident{impactWindow("a", start.Add(time.Hour), time.Hour), impactWindow("b", start.Add(2*week-time.Hour), 3*time.Hour),
			impactWindow("c", start.Add(3*week), time.Hour)},
		Firings: []firing.Firing{{Rule: "R", Start: start.Add(3*week + 130*time.Minute), End: start.Add(3*week + 140*time.Minute)}},
		Run:     Run{Kind: "test", Started: t0, Finished: t0, From: start, To: t0}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Decide(ctx, "impact-20261026T0000Z", "dismissed", "", "ana", opts); err != nil {
		t.Fatal(err)
	}
	from := start.Add(2 * week)
	r := ImpactRead{From: from, To: t0, Criterion: "new", Windows: []incident.Incident{
		impactWindow("x", start.Add(3*week+5*time.Minute), time.Hour), // over c: dismissed too
		impactWindow("y", start.Add(3*week+2*time.Hour), time.Hour),
	}}
	if err := l.ReadAgain(ctx, ImpactRead{From: from, To: t0.Add(-time.Hour), Criterion: "new"}, opts); !errors.Is(err, ErrRunsMoved) {
		t.Errorf("read to before the cursor: %v", err)
	}
	if err := l.ReadAgain(ctx, r, opts); err != nil {
		t.Fatal(err)
	}
	ws, err := l.ImpactWindows(ctx, start, t0)
	if err != nil {
		t.Fatal(err)
	}
	type got struct {
		start, end time.Time
		state      string
	}
	want := []got{{start.Add(time.Hour), start.Add(2 * time.Hour), ""}, {start.Add(2*week - time.Hour), from, ""},
		{start.Add(3*week + 5*time.Minute), start.Add(3*week + 65*time.Minute), "dismissed"}, {start.Add(3*week + 2*time.Hour), start.Add(3*week + 3*time.Hour), ""}}
	if len(ws) != len(want) {
		t.Fatalf("%d windows, not %d: %+v", len(ws), len(want), ws)
	}
	for i, w := range ws {
		if g := (got{w.Start, w.End, w.State}); g != want[i] {
			t.Errorf("window %d: %+v, not %+v", i, g, want[i])
		}
	}
	k, err := l.ImpactKept(ctx)
	if err != nil || !k.Since.Equal(from) || k.Criterion != "new" || !k.AgainDone("new") {
		t.Errorf("kept %+v %v", k, err)
	}
	// The firing in y caught nothing before, and catches y now: judged
	// again, as the span was pended.
	if err := l.JudgePending(ctx, opts); err != nil {
		t.Fatal(err)
	}
	fs, err := l.Firings(ctx, FiringQuery{From: start, To: t0})
	if err != nil || len(fs) != 1 || !fs[0].White {
		t.Errorf("the firing: %+v %v", fs, err)
	}
}

// When each source last wrote through the incidents port is kept, the
// latest of each, MaxReceived sources at most: past them, a source it
// doesn't know is kept among the others, so a flood of ids of no source
// doesn't push out those it knows.
func TestNoteReceived(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	for i := range MaxReceived + 2 {
		if err := l.NoteReceived(ctx, fmt.Sprintf("S%02d", i), t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.NoteReceived(ctx, "S10", t0.Add(-time.Hour)); err != nil { // older than it has: kept as it was
		t.Fatal(err)
	}
	if err := l.NoteReceived(ctx, "S00", t0.Add(2*time.Hour)); err != nil { // known: kept apart
		t.Fatal(err)
	}
	got, err := l.Received(ctx)
	if err != nil || len(got) != MaxReceived {
		t.Fatalf("%d kept: %v", len(got), err)
	}
	if !got["S00"].Equal(t0.Add(2*time.Hour)) || !got["S10"].Equal(t0.Add(10*time.Minute)) {
		t.Errorf("S00 %s, S10 %s", got["S00"], got["S10"])
	}
	if _, ok := got[fmt.Sprintf("S%02d", MaxReceived)]; ok || !got[OtherSources].Equal(t0.Add(time.Duration(MaxReceived+1)*time.Minute)) {
		t.Errorf("past the most: %v", got)
	}
}

// What was decided about a window found before holds for one found now
// that it covers half of or more, a window on from before the span among
// them; not for one it covers less of; of two, the one that covers most of
// it, confirmed before dismissed on a tie.
func TestImpactDecisions(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		old   []incident.Incident
		state map[string]string // of the old, by id
		from  time.Duration     // from t0, where the run reads again
		found incident.Incident
		want  string
	}{
		{"on from before the span", []incident.Incident{impactWindow("a", t0.Add(30*time.Minute), 2*time.Hour)}, map[string]string{"a": "dismissed"},
			time.Hour, impactWindow("x", t0.Add(70*time.Minute), 40*time.Minute), "dismissed"},
		{"a short one under a long one", []incident.Incident{impactWindow("a", t0.Add(80*time.Minute), 5*time.Minute)}, map[string]string{"a": "dismissed"},
			time.Hour, impactWindow("x", t0.Add(70*time.Minute), 3*time.Hour), ""},
		{"the one that covers most", []incident.Incident{impactWindow("a", t0.Add(70*time.Minute), 30*time.Minute), impactWindow("b", t0.Add(100*time.Minute), 60*time.Minute)},
			map[string]string{"a": "confirmed", "b": "dismissed"}, time.Hour, impactWindow("x", t0.Add(70*time.Minute), 80*time.Minute), "dismissed"},
		{"confirmed on a tie", []incident.Incident{impactWindow("a", t0.Add(70*time.Minute), 30*time.Minute), impactWindow("b", t0.Add(100*time.Minute), 30*time.Minute)},
			map[string]string{"a": "dismissed", "b": "confirmed"}, time.Hour, impactWindow("x", t0.Add(70*time.Minute), 60*time.Minute), "confirmed"},
	} {
		l := open(t, time.UTC)
		f := Found{From: t0, To: t0.Add(4 * time.Hour), ImpactOn: true, ImpactSince: t0, ImpactCriterion: "a", Impact: c.old,
			Run: Run{Kind: "test", Started: t0, Finished: t0, From: t0, To: t0.Add(4 * time.Hour)}}
		if err := l.Record(ctx, f, opts); err != nil {
			t.Fatal(err)
		}
		for _, in := range c.old {
			if st := c.state[in.ID]; st != "" {
				if _, err := l.Decide(ctx, "impact-"+in.Start.Format("20060102T1504Z"), st, "", "ana", opts); err != nil {
					t.Fatal(err)
				}
			}
		}
		from := t0.Add(c.from)
		if err := l.write(ctx, func(tx *txn) error {
			_, err := impactFound(l, tx, Found{From: from, ImpactSince: from, Impact: []incident.Incident{c.found}}, true)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		ws, err := l.ImpactWindows(ctx, from, from.Add(4*time.Hour))
		var got Incident
		for _, w := range ws {
			if w.Start.Equal(c.found.Start) {
				got = w
			}
		}
		if err != nil || got.ID == "" || got.State != c.want {
			t.Errorf("%s: %q, not %q (%v)", c.name, got.State, c.want, err)
		}
	}
}

// The tasks and comments on a window found before move to the window found
// now that covers most of it; those on one nothing covers now stay on its
// key, which the Cleanup page lists.
func TestImpactTasksMove(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	key := func(at time.Time) string { return "impact-" + at.Format("20060102T1504Z") }
	a, b := t0.Add(70*time.Minute), t0.Add(3*time.Hour)
	f := Found{From: t0, To: t0.Add(4 * time.Hour), ImpactOn: true, ImpactSince: t0, ImpactCriterion: "a",
		Impact: []incident.Incident{impactWindow("a", a, 30*time.Minute), impactWindow("b", b, 10*time.Minute)},
		Run:    Run{Kind: "test", Started: t0, Finished: t0, From: t0, To: t0.Add(4 * time.Hour)}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	var tasks []int64
	for _, k := range []string{key(a), key(b)} {
		id, err := l.PutTask(ctx, Task{Title: "look", Kind: "decide", Incident: k}, "ana")
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, id)
		if _, err := l.PutComment(ctx, Comment{On: "incident", Key: k, Body: "seen"}, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	// Read again: a window from five minutes earlier over a, none over b.
	moved := a.Add(-5 * time.Minute)
	if err := l.write(ctx, func(tx *txn) error {
		_, err := impactFound(l, tx, Found{From: t0.Add(time.Hour), ImpactSince: t0.Add(time.Hour), Impact: []incident.Incident{impactWindow("x", moved, 30*time.Minute)}}, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	task, err := l.TaskByID(ctx, tasks[0])
	if err != nil || task.Incident != key(moved) {
		t.Errorf("a's task: %+v %v", task, err)
	}
	if cs, err := l.Comments(ctx, "incident", key(moved)); err != nil || len(cs) != 1 {
		t.Errorf("a's comments: %+v %v", cs, err)
	}
	orphans, err := l.OrphanedImpact(ctx)
	if err != nil || len(orphans) != 1 || orphans[0].Key != key(b) || len(orphans[0].Tasks) != 1 || orphans[0].Tasks[0] != tasks[1] || orphans[0].Comments != 1 {
		t.Errorf("orphans: %+v %v", orphans, err)
	}
}

// Read again, the stones of the span are given again a week at a time,
// each in a write of its own, not all of it in one.
func TestReadAgainJudgedByWeek(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	start := t0.Add(-5 * 7 * 24 * time.Hour)
	record(t, l, start, t0, []firing.Firing{{Rule: "R", Start: start.Add(time.Hour), End: start.Add(2 * time.Hour)}})
	var spans [][2]int64
	judging = func(lo, hi int64) { spans = append(spans, [2]int64{lo, hi}) }
	defer func() { judging = nil }()
	if err := l.ReadAgain(ctx, ImpactRead{From: start, To: t0, Criterion: "c"}, opts); err != nil {
		t.Fatal(err)
	}
	if err := l.JudgePending(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if len(spans) < 5 {
		t.Fatalf("judged in %d spans: %v", len(spans), spans)
	}
	for _, s := range spans {
		if s[1]-s[0] >= 7*86400 {
			t.Errorf("a span of %s judged at once", time.Duration(s[1]-s[0])*time.Second)
		}
	}
}

// Where the data of the criterion's selectors begins moves the record's
// start forward to the first whole day after it (the first whole week,
// with --record-by-week), never back; with a
// selector that has none at all, the signal keeps no record.
func TestImpactData(t *testing.T) {
	for _, week := range []bool{false, true} {
		t.Run(map[bool]string{false: "day", true: "week"}[week], func(t *testing.T) { testImpactData(t, week) })
	}
}

func testImpactData(t *testing.T, week bool) {
	ctx := context.Background()
	l := open(t, time.UTC)
	l.SetFloorByWeek(week)
	start := t0.Add(-3 * 7 * 24 * time.Hour) // a Monday, three weeks before
	impactRun(t, l, start, "c")
	first := start.Add(7*24*time.Hour + 30*time.Hour) // the Tuesday of the week after
	d := ImpactData{Criterion: "c", From: start, CheckedTo: t0, Selectors: []SelectorData{{Sel: "a", First: start, AtStart: true}, {Sel: "b", First: first}}}
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	k, err := l.ImpactKept(ctx)
	// By the day, the Wednesday's midnight; by the week, the next Monday's.
	want := start.Add(9 * 24 * time.Hour)
	if week {
		want = start.Add(14 * 24 * time.Hour)
	}
	if err != nil || !k.Since.Equal(want) || !k.From().Equal(want) || k.Data.Late() != "b" {
		t.Fatalf("moved to %s, from %s, late %q, not %s (%v)", k.Since, k.From(), k.Data.Late(), want, err)
	}
	// Found earlier after all: kept where it is.
	d.Selectors[1].First = start.Add(time.Hour)
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	if k2, _ := l.ImpactKept(ctx); !k2.Since.Equal(k.Since) {
		t.Errorf("moved back to %s", k2.Since)
	}
	// A selector with no data: no record.
	d.Selectors[1].First = time.Time{}
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	if k, _ := l.ImpactKept(ctx); !k.From().IsZero() || !k.Data.NoData {
		t.Errorf("no data: from %s", k.From())
	}
	// Of another criterion than the one read: nothing kept.
	if err := l.SetImpactData(ctx, ImpactData{Criterion: "other", Selectors: []SelectorData{{Sel: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if k, _ := l.ImpactKept(ctx); k.Data.Criterion != "c" {
		t.Errorf("kept another's: %+v", k.Data)
	}
}

// The incidents since a time, by where they came from: the latest written
// in Lapilli, whenever it started; those copied in that started or changed
// since.
func TestIncidentSources(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	since := t0.Add(-28 * 24 * time.Hour)
	in := func(id string, at time.Time) incident.Incident {
		return incident.Incident{ID: id, Start: at, End: at.Add(time.Hour)}
	}
	for _, x := range []struct {
		in incident.Incident
		by string
	}{
		{in("L-1", since.Add(-time.Hour)), "ana"}, {in("L-2", t0), "ana"},
		{in("PD-1", t0), Copier}, {in("PD-2", since.Add(-24*time.Hour)), Copier},
	} {
		if _, err := l.Put(ctx, x.in, x.by, opts); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.SyncFile(ctx, []incident.Incident{in("F-1", t0), in("F-2", since.Add(-time.Hour))}, opts); err != nil {
		t.Fatal(err)
	}
	impactRun(t, l, t0, "c", impactWindow("w", t0.Add(10*time.Minute), 10*time.Minute))
	got, err := l.IncidentSources(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	// PD-2 started before, and was written now: changed since.
	if got.Written != 1 || got.LastWritten == nil || got.LastWritten.ID != "L-2" || got.File != 1 || got.Impact != 1 || len(got.Copied) != 2 {
		t.Errorf("%+v", got)
	}
}

// A task on service=a's window, read again with a criterion that finds, in
// the same minute, only service=b's: b's window gets a key of its own, so
// the task doesn't land on it, and is listed for the Cleanup page. Of two
// windows in a minute, the one found again keeps its key; another found
// there gets none of theirs.
func TestImpactKeyOfAnother(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	key := func(at time.Time) string { return "impact-" + at.Format("20060102T1504Z") }
	labelled := func(id, svc string, at time.Time) incident.Incident {
		w := impactWindow(id, at, 30*time.Minute)
		w.Labels = incident.Labels{"service": {svc}}
		return w
	}
	a := t0.Add(70 * time.Minute)
	f := Found{From: t0, To: t0.Add(4 * time.Hour), ImpactOn: true, ImpactSince: t0, ImpactCriterion: "a",
		Impact: []incident.Incident{labelled("a", "a", a), labelled("c", "c", a.Add(10*time.Second))},
		Run:    Run{Kind: "test", Started: t0, Finished: t0, From: t0, To: t0.Add(4 * time.Hour)}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	ws, err := l.ImpactWindows(ctx, t0, t0.Add(4*time.Hour))
	if err != nil || len(ws) != 2 {
		t.Fatalf("%+v %v", ws, err)
	}
	keyOf := map[string]string{}
	for _, w := range ws {
		keyOf[w.Labels["service"][0]] = w.ID
	}
	id, err := l.PutTask(ctx, Task{Title: "checkout is down", Kind: "decide", Incident: keyOf["a"]}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Decide(ctx, keyOf["a"], "confirmed", "", "ana", opts); err != nil {
		t.Fatal(err)
	}
	if err := l.write(ctx, func(tx *txn) error {
		_, err := impactFound(l, tx, Found{From: t0.Add(time.Hour), ImpactSince: t0.Add(time.Hour),
			Impact: []incident.Incident{labelled("b", "b", a), labelled("c", "c", a.Add(10*time.Second))}}, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ws, err = l.ImpactWindows(ctx, t0, t0.Add(4*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ws {
		switch svc := w.Labels["service"][0]; svc {
		case "b":
			if w.ID == keyOf["a"] || w.ID == keyOf["c"] || w.State != "" {
				t.Errorf("b's window: %s %q", w.ID, w.State)
			}
		case "c":
			if w.ID != keyOf["c"] {
				t.Errorf("c's window: %s, not %s", w.ID, keyOf["c"])
			}
		}
	}
	if task, _ := l.TaskByID(ctx, id); task.Incident != key(a) && task.Incident != keyOf["a"] {
		t.Errorf("the task moved to %s", task.Incident)
	}
	orphans, err := l.OrphanedImpact(ctx)
	if err != nil || len(orphans) != 1 || orphans[0].Key != keyOf["a"] {
		t.Errorf("orphans: %+v %v", orphans, err)
	}
}

// The record by the signal, by the one rule: from Since, or where the
// data of the criterion kept begins, when later; none before that data is
// looked for, while a selector has none, of data of another criterion, and
// while a floor stands.
func TestImpactFrom(t *testing.T) {
	since, floor := t0.Add(-14*24*time.Hour), t0.Add(30*time.Hour)
	data := func(crit string, at time.Time, none bool) *ImpactData {
		return &ImpactData{Criterion: crit, Floor: at, NoData: none}
	}
	for _, c := range []struct {
		name string
		k    ImpactKept
		want time.Time
	}{
		{"data all along", ImpactKept{Since: since, Criterion: "a", Data: data("a", time.Time{}, false)}, since},
		{"data later", ImpactKept{Since: since, Criterion: "a", Data: data("a", t0, false)}, t0},
		{"not looked for", ImpactKept{Since: since, Criterion: "a"}, time.Time{}},
		{"another's data", ImpactKept{Since: since, Criterion: "a", Data: data("b", time.Time{}, false)}, time.Time{}},
		{"no data", ImpactKept{Since: since, Criterion: "a", Data: data("a", time.Time{}, true)}, time.Time{}},
		{"a floor", ImpactKept{Since: since, Criterion: "a", Data: data("a", time.Time{}, false), Read: "b", Floor: floor}, time.Time{}},
		{"a floor, the one kept read again", ImpactKept{Since: since, Criterion: "a", Data: data("a", time.Time{}, false), Read: "a", Floor: floor}, time.Time{}},
		{"not read", ImpactKept{Criterion: "a", Data: data("a", time.Time{}, false)}, time.Time{}},
	} {
		if got := c.k.From(); !got.Equal(c.want) {
			t.Errorf("%s: %s, not %s", c.name, got, c.want)
		}
	}
}

// The floor is the start of the earliest run since the last read again
// that read another criterion than the one kept: more such runs, of it or
// of a third, or of the one kept again, leave it there; one that replays
// from before it moves it there; a read again lifts it, and its criterion
// is the one read from then on, though no run read it yet.
func TestImpactFloor(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	impactRun(t, l, t0, "a")
	at := t0.Add(3 * time.Hour)
	floorOf := func(name string, want time.Time, read string) {
		t.Helper()
		k, err := l.ImpactKept(ctx)
		if err != nil || !k.Floor.Equal(want) || k.Read != read || k.Criterion != "a" {
			t.Errorf("%s: floor %s read %q kept %q, not %s %q (%v)", name, k.Floor, k.Read, k.Criterion, want, read, err)
		}
	}
	impactRun(t, l, at, "b")
	floorOf("b read", at, "b")
	impactRun(t, l, at.Add(time.Hour), "c")
	floorOf("c read", at, "c")
	impactRun(t, l, at.Add(2*time.Hour), "a")
	floorOf("a read again", at, "a")
	impactRun(t, l, t0.Add(time.Hour), "c") // replays from before it
	floorOf("c from before", t0.Add(time.Hour), "c")
	cur, err := l.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.ReadAgain(ctx, ImpactRead{From: t0, To: cur, Criterion: "d"}, opts); err != nil {
		t.Fatal(err)
	}
	k, err := l.ImpactKept(ctx)
	if err != nil || !k.Floor.IsZero() || k.Criterion != "d" || k.Read != "d" || !k.From().Equal(t0) {
		t.Errorf("read again: %+v %v", k, err)
	}
	// A run of d after it: d's window on at its start goes on.
	changed := true
	if err := l.write(ctx, func(tx *txn) (err error) {
		changed, err = l.criterionChanged(tx, Found{ImpactOn: true, ImpactCriterion: "d"}.unnamed())
		return err
	}); err != nil || changed {
		t.Errorf("d read after its read again is taken for a change (%v)", err)
	}
}

// A run that replays from before where a read again began, of the same
// criterion, claims no week whose data wasn't looked at: the data is
// looked for again from the run's start, and no record is kept until it
// is.
func TestImpactSinceBeforeData(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	week := 7 * 24 * time.Hour
	impactRun(t, l, t0, "c")
	cur, err := l.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	from := t0.Add(-4 * week)
	if err := l.ReadAgain(ctx, ImpactRead{From: from, To: cur, Criterion: "c",
		Data: ImpactData{From: from, CheckedTo: cur, Selectors: []SelectorData{{Sel: "x", First: from, AtStart: true, To: cur}}}}, opts); err != nil {
		t.Fatal(err)
	}
	if k, _ := l.ImpactKept(ctx); !k.From().Equal(from) {
		t.Fatalf("read again: from %s", k.From())
	}
	earlier := from.Add(-2 * week)
	impactRun(t, l, earlier, "c")
	k, err := l.ImpactKept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := k.From(); !got.IsZero() && got.Before(from) {
		t.Errorf("from %s, before the data looked for from %s", got, from)
	}
	// Looked for again from the new start, with data all along: kept from
	// there.
	if err := l.SetImpactData(ctx, ImpactData{Criterion: "c", From: k.Since, CheckedTo: cur, Selectors: []SelectorData{{Sel: "x", First: k.Since, AtStart: true, To: cur}}}); err != nil {
		t.Fatal(err)
	}
	if k, _ := l.ImpactKept(ctx); !k.From().Equal(earlier.Add(-time.Hour)) {
		t.Errorf("looked for again: from %s, not %s", k.From(), earlier.Add(-time.Hour))
	}
}

// While a floor stands, a window of the criterion the runs read goes on
// from one run to the next, as one of the criterion kept does.
func TestImpactFloorWindowGoesOn(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	impactRun(t, l, t0, "a")
	at := t0.Add(2 * time.Hour)
	impactRun(t, l, at, "b", impactWindow("w", at.Add(30*time.Minute), 30*time.Minute))
	impactRun(t, l, at.Add(time.Hour), "b", impactWindow("w", at.Add(30*time.Minute), 70*time.Minute))
	ws, err := l.ImpactWindows(ctx, t0, at.Add(2*time.Hour))
	if err != nil || len(ws) != 1 || !ws[0].End.Equal(at.Add(100*time.Minute)) {
		t.Errorf("b's window: %+v %v", ws, err)
	}
}

// A key, and the tasks and comments on it, pass from a window found before
// to one found now only when the two share half of each; a decision at
// half of the new one: a short window found under a long one takes the
// long one's decision, and neither its key nor its task.
func TestImpactKeyHalfOfBoth(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	at := t0.Add(70 * time.Minute)
	key := "impact-" + at.Format("20060102T1504Z")
	impactRunOver(t, l, t0, 6*time.Hour, "a", impactWindow("long", at, 4*time.Hour))
	id, err := l.PutTask(ctx, Task{Title: "look", Kind: "decide", Incident: key}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Decide(ctx, key, "confirmed", "", "ana", opts); err != nil {
		t.Fatal(err)
	}
	if err := l.write(ctx, func(tx *txn) error {
		_, err := impactFound(l, tx, Found{From: t0, ImpactSince: t0, Impact: []incident.Incident{impactWindow("short", at, 30*time.Minute)}}, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ws, err := l.ImpactWindows(ctx, t0, t0.Add(6*time.Hour))
	if err != nil || len(ws) != 1 || ws[0].ID == key || ws[0].State != "confirmed" {
		t.Fatalf("the short one: %+v %v", ws, err)
	}
	if task, _ := l.TaskByID(ctx, id); task.Incident != key {
		t.Errorf("the task moved to %s", task.Incident)
	}
	if orphans, err := l.OrphanedImpact(ctx); err != nil || len(orphans) != 1 || orphans[0].Key != key {
		t.Errorf("orphans: %+v %v", orphans, err)
	}
}

// What was decided about the windows a read from a time on would replace or
// end there, as ReadAgain reads them: one on from before it, however long
// before it started, among them.
func TestDecidedImpact(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	start := t0.Add(-3 * 24 * time.Hour)
	f := Found{From: start, To: t0.Add(time.Hour), ImpactOn: true, ImpactSince: start, ImpactCriterion: "a",
		Impact: []incident.Incident{impactWindow("long", start.Add(time.Hour), 4*24*time.Hour)},
		Run:    Run{Kind: "test", Started: start, Finished: start, From: start, To: t0.Add(time.Hour)}}
	if err := l.Record(ctx, f, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Decide(ctx, "impact-"+start.Add(time.Hour).Format("20060102T1504Z"), "dismissed", "", "ana", opts); err != nil {
		t.Fatal(err)
	}
	got, err := l.DecidedImpact(ctx, t0)
	if err != nil || len(got) != 1 || got[0].State != "dismissed" {
		t.Errorf("%+v %v", got, err)
	}
}

// A selector whose stand-ins all had data begins where the latest of them
// does, when that is before its own data or it has none: nothing it
// matches had happened, though what it would read was there; one with a
// stand-in with no data, or with none, by its own.
func TestFloorByStandIn(t *testing.T) {
	lo := t0.Add(-14 * 24 * time.Hour)
	all := SelectorData{Sel: `http_requests_total`, First: lo, AtStart: true}
	five := SelectorData{Sel: `http_requests_total{code=~"5.."}`}
	coded := SelectorData{Sel: `http_requests_total{code!=""}`, For: five.Sel, First: lo, AtStart: true}
	probe := SelectorData{Sel: `probe_success{job="x"}`, First: t0.Add(-3 * 24 * time.Hour)}
	at := func(x SelectorData, first time.Time, atStart bool) SelectorData {
		x.First, x.AtStart = first, atStart
		return x
	}
	for _, c := range []struct {
		name    string
		sels    []SelectorData
		floor   time.Time
		noData  bool
		late    string
		standIn string
	}{
		{"none matched", []SelectorData{five, all, coded}, time.Time{}, false, "", coded.Sel},
		// Its own data later, a first 5xx: from its stand-in's.
		{"matched later", []SelectorData{at(five, t0.Add(-time.Hour), false), all, coded}, time.Time{}, false, "", coded.Sel},
		// Its own data later, its stand-in not looked for yet: its own, for
		// now (Pending).
		{"matched later, a stand-in not looked for yet", []SelectorData{at(five, t0.Add(-time.Hour), false), all, {Sel: coded.Sel, For: five.Sel, Of: all.Sel}}, t0.Add(-time.Hour), false, five.Sel, ""},
		{"with a later selector", []SelectorData{five, all, probe, coded}, probe.First, false, probe.Sel, coded.Sel},
		{"the code label later", []SelectorData{five, all, at(coded, t0.Add(-2*24*time.Hour), false)}, t0.Add(-2 * 24 * time.Hour), false, five.Sel, coded.Sel},
		{"the metric later", []SelectorData{five, at(all, t0.Add(-2*24*time.Hour), false), at(coded, t0.Add(-2*24*time.Hour), false)}, t0.Add(-2 * 24 * time.Hour), false, "", coded.Sel},
		{"a stand-in with no data", []SelectorData{five, all, at(coded, time.Time{}, false)}, time.Time{}, true, "", ""},
		// Of two stand-ins, the narrower with no data: the service had no
		// series with a code at all.
		{"one of two stand-ins with no data", []SelectorData{five, all, coded, {Sel: `http_requests_total{service!="",code!=""}`, For: five.Sel}}, time.Time{}, true, "", ""},
		{"no stand-in", []SelectorData{five, all}, time.Time{}, true, "", ""},
		{"alone", []SelectorData{five}, time.Time{}, true, "", ""},
		// Not looked for yet (an upgrade, a look that failed): no record
		// this round, not the later start of its own.
		{"a stand-in not looked for yet", []SelectorData{five, all, {Sel: coded.Sel, For: five.Sel, Of: all.Sel}}, time.Time{}, true, "", ""},
	} {
		d := ImpactData{From: lo, CheckedTo: t0, Selectors: c.sels}
		FloorBy(&d, func(t time.Time) time.Time { return t })
		if !d.Floor.Equal(c.floor) || d.NoData != c.noData || d.Late() != c.late {
			t.Errorf("%s: floor %s, no data %v, late %q", c.name, d.Floor, d.NoData, d.Late())
		}
		if got, _ := d.StandInOf(five.Sel); got != c.standIn {
			t.Errorf("%s: stood in by %q, not %q", c.name, got, c.standIn)
		}
	}
}

// A route's 5xx and everyone's, with no 5xx at all: the stand-in made of
// everyone's 5xx, which has no data of its own, says nothing; the others
// keep the record.
func TestFloorByStandInOf(t *testing.T) {
	lo := t0.Add(-14 * 24 * time.Hour)
	on := func(sel, for_, of string) SelectorData {
		return SelectorData{Sel: sel, For: for_, Of: of, First: lo, AtStart: true, To: t0}
	}
	none := func(sel, for_, of string) SelectorData { return SelectorData{Sel: sel, For: for_, Of: of, To: t0} }
	payFive, pay, five, all := `x{code=~"5..",route="/pay"}`, `x{route="/pay"}`, `x{code=~"5.."}`, `x`
	d := ImpactData{From: lo, CheckedTo: t0, Selectors: []SelectorData{
		none(payFive, "", ""), on(pay, "", ""), none(five, "", ""), on(all, "", ""),
		on(`x{route="/pay",code!=""}`, payFive, pay), none(`x{code=~"5..",route!=""}`, payFive, five),
		on(`x{code!="",route!=""}`, payFive, all), on(`x{route!=""}`, pay, all), on(`x{code!=""}`, five, all),
	}}
	FloorBy(&d, func(t time.Time) time.Time { return t })
	if d.NoData || !d.Floor.IsZero() {
		t.Errorf("no data %v, floor %s", d.NoData, d.Floor)
	}
}

// While a stand-in that may begin a selector with data earlier isn't looked
// for yet, its later start moves impact_since nowhere: once looked for,
// the record is kept from where it was.
func TestImpactDataPending(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	start := t0.Add(-3 * 7 * 24 * time.Hour)
	impactRun(t, l, start, "c")
	was, err := l.ImpactKept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	five, all := `x{code=~"5.."}`, `x`
	d := ImpactData{Criterion: "c", From: start, CheckedTo: t0, Selectors: []SelectorData{
		{Sel: five, First: start.Add(10 * 24 * time.Hour), To: t0}, {Sel: all, First: start, AtStart: true, To: t0},
		{Sel: `x{code!=""}`, For: five, Of: all},
	}}
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	k, err := l.ImpactKept(ctx)
	if err != nil || !k.Since.Equal(was.Since) || !k.Data.Pending() {
		t.Fatalf("pending: since %s, pending %v (%v)", k.Since, k.Data.Pending(), err)
	}
	d.Selectors[2].First, d.Selectors[2].AtStart, d.Selectors[2].To = start, true, t0
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	if k, err = l.ImpactKept(ctx); err != nil || !k.Since.Equal(was.Since) || !k.From().Equal(was.Since) {
		t.Errorf("looked for: since %s, from %s (%v)", k.Since, k.From(), err)
	}
	// Looked for, with nothing found, only as far as before the selector's
	// own first sample (a look that failed after): pending still.
	d.Selectors[2].First, d.Selectors[2].AtStart, d.Selectors[2].To = time.Time{}, false, start.Add(5*24*time.Hour)
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	if k, err = l.ImpactKept(ctx); err != nil || !k.Since.Equal(was.Since) || !k.Data.Pending() {
		t.Errorf("looked for part of the way: since %s, pending %v (%v)", k.Since, k.Data.Pending(), err)
	}
	// Looked for past it, with nothing found: the code label came with the
	// 5xx; its own start.
	d.Selectors[2].To = t0
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	if k, err = l.ImpactKept(ctx); err != nil || k.Data.Pending() || !k.Since.After(was.Since) {
		t.Errorf("looked for past it: since %s, pending %v (%v)", k.Since, k.Data.Pending(), err)
	}
}

// impactFound puts the unnamed signal's windows f found in place, as a run
// does (Record).
func impactFound(l *Ledger, tx *txn, f Found, fresh bool) (int64, error) {
	return l.impact(tx, f.unnamed(), f.Impact, fresh)
}

// A signal whose data starts mid-week keeps the record from the next day,
// not the next Monday; with --record-by-week, from the Monday. A floor
// the ledger kept by the week is moved to the day when serve starts
// (ReworkFloors), once, and back to the week the same way: the signal's
// since goes with it, and nothing else changes.
func TestReworkFloors(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	l.SetFloorByWeek(true)
	start := t0.Add(-3 * 7 * 24 * time.Hour) // a Monday, three weeks before
	impactRun(t, l, start, "c")
	first := start.Add(7*24*time.Hour + 2*24*time.Hour + 5*time.Hour) // the Wednesday of the week after, 05:00
	d := ImpactData{Criterion: "c", From: start, CheckedTo: t0, Selectors: []SelectorData{{Sel: "a", First: start, AtStart: true}, {Sel: "b", First: first}}}
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	monday, thursday := start.Add(14*24*time.Hour), start.Add(10*24*time.Hour)
	k, err := l.ImpactKept(ctx)
	if err != nil || !k.Since.Equal(monday) || !k.From().Equal(monday) || !k.Data.Floor.Equal(monday) {
		t.Fatalf("by the week: since %s from %s floor %s, not %s (%v)", k.Since, k.From(), k.Data.Floor, monday, err)
	}
	// Still the week's: nothing to move, nothing written.
	gen := l.gen.Load()
	if n, err := l.ReworkFloors(ctx); err != nil || n != 0 || l.gen.Load() != gen {
		t.Fatalf("by the same unit: moved %d, written %v (%v)", n, l.gen.Load() != gen, err)
	}
	// Started by days: the floor and since go to the Thursday's midnight.
	l.SetFloorByWeek(false)
	if n, err := l.ReworkFloors(ctx); err != nil || n != 1 {
		t.Fatalf("to the day: moved %d (%v)", n, err)
	}
	k, err = l.ImpactKept(ctx)
	if err != nil || !k.Since.Equal(thursday) || !k.From().Equal(thursday) || !k.Data.Floor.Equal(thursday) {
		t.Fatalf("by the day: since %s from %s floor %s, not %s (%v)", k.Since, k.From(), k.Data.Floor, thursday, err)
	}
	// Once: a replica that starts after finds it done.
	gen = l.gen.Load()
	if n, err := l.ReworkFloors(ctx); err != nil || n != 0 || l.gen.Load() != gen {
		t.Fatalf("again: moved %d, written %v (%v)", n, l.gen.Load() != gen, err)
	}
	// A new read of the data keeps the day.
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	if k, _ := l.ImpactKept(ctx); !k.From().Equal(thursday) {
		t.Errorf("read again: from %s", k.From())
	}
	// And back, with --record-by-week.
	l.SetFloorByWeek(true)
	if n, err := l.ReworkFloors(ctx); err != nil || n != 1 {
		t.Fatalf("back to the week: moved %d (%v)", n, err)
	}
	if k, _ := l.ImpactKept(ctx); !k.Since.Equal(monday) || !k.From().Equal(monday) {
		t.Errorf("back by the week: since %s from %s", k.Since, k.From())
	}
}

// Two replicas that start together move a floor once between them: the
// second reads it already moved in its own write.
func TestReworkFloorsTogether(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	l.SetFloorByWeek(true)
	start := t0.Add(-3 * 7 * 24 * time.Hour)
	impactRun(t, l, start, "c")
	d := ImpactData{Criterion: "c", From: start, CheckedTo: t0, Selectors: []SelectorData{{Sel: "a", First: start, AtStart: true}, {Sel: "b", First: start.Add(9*24*time.Hour + time.Hour)}}}
	if err := l.SetImpactData(ctx, d); err != nil {
		t.Fatal(err)
	}
	l.SetFloorByWeek(false)
	var wg sync.WaitGroup
	moved := make([]int, 4)
	for i := range moved {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := l.ReworkFloors(ctx)
			if err != nil {
				t.Error(err)
			}
			moved[i] = n
		}()
	}
	wg.Wait()
	total := 0
	for _, n := range moved {
		total += n
	}
	if total != 1 {
		t.Errorf("moved %v: not once between them", moved)
	}
}
