package ledger

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
)

// race says the race detector is on (race_test.go), which slows SQLite
// many times over: the tests of big runs skip under it, and only under it.
// Their budgets are counts, not times, so that a slow runner fails none.
var race bool

// TestScale fills a ledger with twelve weeks of a busy set of rules, as
// backfill and hourly runs would, and holds what a person waits on to a
// budget of what the ledger does: an hourly run, writing an incident,
// reading twelve weeks, a week's incidents and report, a page of firings,
// judging everything again. LAPILLI_SCALE multiplies the firings (default
// 1: about 200,000). The budgets are counts, not times (work), so that a
// slow runner fails none: the statements sent, the rows written, the
// tables read and a query's plan.
func TestScale(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	k := 1.0
	if v := os.Getenv("LAPILLI_SCALE"); v != "" {
		k, _ = strconv.ParseFloat(v, 64)
	}
	ctx := context.Background()
	l, where := openWatched(t)
	r := rand.New(rand.NewPCG(1, 2))
	const rules, weeks = 400, 12
	perHour := int(100 * k)
	start := t0.Add(-weeks * 7 * 24 * time.Hour)
	services := []string{"checkout", "search", "cart", "auth", "billing", "media"}
	hour := func(at time.Time) []firing.Firing {
		var fs []firing.Firing
		for i := 0; i < perHour; i++ {
			s := at.Add(time.Duration(r.IntN(3600)) * time.Second).Truncate(time.Minute)
			fs = append(fs, firing.Firing{
				Rule:   fmt.Sprintf("Rule%03d", r.IntN(rules)),
				Labels: map[string]string{"service": services[r.IntN(len(services))], "pod": fmt.Sprintf("p%d", r.IntN(50)), "severity": "page"},
				Start:  s, End: s.Add(time.Duration(1+r.IntN(60)) * time.Minute),
			})
		}
		return fs
	}
	var incs []incident.Incident
	for i := 0; i < weeks*40; i++ {
		s := start.Add(time.Duration(r.IntN(weeks*7*24*60)) * time.Minute)
		incs = append(incs, incident.Incident{ID: fmt.Sprintf("INC-%d", i), Start: s, End: s.Add(45 * time.Minute),
			Labels: incident.Labels{"service": {services[r.IntN(len(services))]}}})
	}
	if _, err := l.SyncFile(ctx, incs, opts); err != nil {
		t.Fatal(err)
	}

	// Backfill, a day at a time.
	began := time.Now()
	total := 0
	for d := start; d.Before(t0); d = d.Add(24 * time.Hour) {
		var fs []firing.Firing
		for h := 0; h < 24; h++ {
			fs = append(fs, hour(d.Add(time.Duration(h)*time.Hour))...)
		}
		total += len(fs)
		f := Found{From: d, To: d.Add(24*time.Hour - time.Second), Firings: fs, Run: Run{Kind: "backfill", Started: d, Finished: d}}
		if err := l.Record(ctx, f, opts); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("backfill: %d firings in %s", total, time.Since(began).Round(time.Millisecond))

	// Each held to what it makes the ledger do (work), not to how long it
	// takes, so that a slow runner fails none; the time is logged. A day
	// holds some 2,400 firings, the twelve weeks some 200,000.
	day := 24 * perHour
	measure := func(what string, f func()) work {
		t.Helper()
		began := time.Now()
		w := doing(t, l, where, f)
		t.Logf("%s: %s, %d statements, %d rows written, read %v", what, time.Since(began).Round(time.Microsecond), w.statements, w.rows, w.tables())
		return w
	}
	// A write judges again the days it meets, and their lead and re-fires:
	// a run's or an incident's, two days. It writes no more rows than they
	// hold, and sends fewer statements than half a day's firings: one for
	// each firing judged again, or each firing of the twelve weeks written
	// again, is past both.
	wrote := func(what string, w work, days int) {
		t.Helper()
		if most := int64(day / 2); w.statements > most {
			t.Errorf("%s: %d statements, over %d", what, w.statements, most)
		}
		if most := int64(days * day); w.rows > most {
			t.Errorf("%s: %d rows written, over the %d firings of the %d days it judges again", what, w.rows, most, days)
		}
	}
	// A read of what is kept by the day or week sends a few statements and
	// reads the tallies, never the firings (on SQLite, the tables read).
	readTallies := func(what string, w work, most int64) {
		t.Helper()
		if w.statements > most || w.read["firings"] {
			t.Errorf("%s: %d statements, over %d, read %v: the firings read, not their tallies?", what, w.statements, most, w.tables())
		}
	}
	wrote("an hourly run", measure("an hourly run", func() {
		fs := append(hour(t0.Add(-2*time.Hour)), hour(t0.Add(-time.Hour))...)
		f := Found{From: t0.Add(-2 * time.Hour), To: t0, Firings: fs, Run: Run{Kind: "hourly", Started: t0, Finished: t0}}
		if err := l.Record(ctx, f, opts); err != nil {
			t.Fatal(err)
		}
	}), 2)
	wrote("writing an incident", measure("writing an incident", func() {
		if _, err := l.Put(ctx, incident.Incident{Start: t0.Add(-30 * time.Hour), End: t0.Add(-28 * time.Hour),
			Labels: incident.Labels{"service": {"checkout"}}}, "ana", opts); err != nil {
			t.Fatal(err)
		}
	}), 2)
	readTallies("twelve weeks by rule", measure("twelve weeks by rule", func() {
		w := Week(l.Day(t0))
		ws, err := l.Weeks(ctx, w-7*weeks, w)
		if err != nil || len(ws) == 0 {
			t.Fatal(ws, err)
		}
	}), 5)
	readTallies("a week's incidents", measure("a week's incidents", func() {
		if _, err := l.Incidents(ctx, t0.Add(-7*24*time.Hour), t0, true); err != nil {
			t.Fatal(err)
		}
	}), 10)
	readTallies("a week's report, without firings", measure("a week's report, without firings", func() {
		if _, err := l.Report(ctx, t0.Add(-7*24*time.Hour), t0, opts, false); err != nil {
			t.Fatal(err)
		}
	}), 50)
	// A page of a rule's firings, and the next: a few statements each, the
	// firings found by the rule's index, not every firing of the twelve
	// weeks scanned.
	var page []Firing
	w := measure("a page of firings", func() {
		fs, err := l.Firings(ctx, FiringQuery{From: start, To: t0, Rule: "Rule007", Limit: 100})
		if err != nil || len(fs) == 0 {
			t.Fatal(err)
		}
		page = fs
		if _, err := l.Firings(ctx, FiringQuery{From: start, To: t0, Rule: "Rule007", Limit: 100, Before: fs[len(fs)-1].ID}); err != nil {
			t.Fatal(err)
		}
	})
	if w.statements > 20 {
		t.Errorf("a page of firings: %d statements, over 20", w.statements)
	}
	for _, q := range []FiringQuery{{From: start, To: t0, Rule: "Rule007", Limit: 100}, {From: start, To: t0, Rule: "Rule007", Limit: 100, Before: page[len(page)-1].ID}} {
		sq, args := firingsQuery(l.d, q)
		if p := plan(t, l, sq, args...); !strings.Contains(p, "firings_rule") {
			t.Errorf("a page of firings, not by the rule's index: %s", p)
		}
	}
	// Marked windows of hours: a sale each Friday evening, a launch each
	// morning, a campaign of three days. Each firing is set beside the
	// few occurrences that started within the longest before it
	// (docs/design/marked.md), counted, not timed.
	fri := time.Date(2026, 8, 7, 18, 0, 0, 0, time.UTC)
	if _, err := l.SyncMarked(ctx, []Marked{
		{Kind: "sale", Title: "Friday sale", Start: fri, End: fri.Add(4 * time.Hour), Every: "week"},
		{Kind: "launch", Title: "Morning launch", Start: fri.Add(-9 * time.Hour), End: fri.Add(-7 * time.Hour), Every: "day"},
		{Kind: "campaign", Title: "Campaign", Start: t0.Add(-20 * 24 * time.Hour), End: t0.Add(-17 * 24 * time.Hour), Labels: map[string]string{"service": "search"}},
	}, opts, MarkedRead{}); err != nil {
		t.Fatal(err)
	}
	most, looked := 0, 0
	markLooked = func(n int) { most, looked = max(most, n), looked+1 }
	defer func() { markLooked = nil }()
	// Judged again, all twelve weeks: a few dozen statements a day, and no
	// more rows than the firings kept, each written once at most.
	w = measure("judging everything again", func() {
		o := opts
		o.Lead = 10 * time.Minute
		if err := l.JudgeAll(ctx, o, nil); err != nil {
			t.Fatal(err)
		}
	})
	if most := int64(50 * weeks * 7); w.statements > most || w.rows > int64(total) {
		t.Errorf("judging everything again: %d statements, over %d, and %d rows written, over the %d firings kept", w.statements, most, w.rows, total)
	}
	t.Logf("marked windows: %d firings set beside %d occurrences at most", looked, most)
	if looked < total || most > 5 {
		t.Errorf("marked windows: %d firings set beside occurrences, %d at most; want every firing, beside 5 at most: the three days of the campaign hold three mornings and a Friday", looked, most)
	}
	if n, err := l.Firings(ctx, FiringQuery{From: start, To: t0, Kind: "sale", Limit: 10}); err != nil || len(n) == 0 {
		t.Errorf("no firing marked with the sale: %v", err)
	}
	var size int64
	l.r.QueryRow("SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()").Scan(&size)
	t.Logf("ledger: %.1f MB, %d bytes a firing", float64(size)/1e6, size/int64(total))
}

// TestRecordedScale holds copying in a week of a busy source, 100,000
// firings, to what the design asks of it (docs/design/recorded.md), by
// what the write does rather than how long it takes on the machine it
// runs on: written, each firing its row, its alert's and its stones once,
// judged over the period once; sent again unchanged, nothing written but
// the source's own rows, and nothing judged. Postgres counts the
// statements too: a thousand rows at a time, none for each firing, and,
// sent again, none for each rule either.
// How long each took is logged.
func TestRecordedScale(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	if race {
		// Some thirty times slower here, and counted the same: the
		// recorded tests run under it all the same.
		t.Skip("the race detector")
	}
	ctx := context.Background()
	l := open(t, time.UTC)
	r := rand.New(rand.NewPCG(3, 4))
	services := []string{"checkout", "search", "cart", "auth", "billing", "media"}
	week := 7 * 24 * time.Hour
	var fs []firing.Firing
	for len(fs) < MaxRecorded {
		s := t0.Add(time.Duration(r.Int64N(int64(week))) / time.Second * time.Second)
		f := firing.Firing{
			Rule:   fmt.Sprintf("alarm-%03d", r.IntN(300)),
			Labels: map[string]string{"service": services[r.IntN(len(services))], "instance": fmt.Sprintf("i-%04d", r.IntN(2000))},
			Start:  s,
		}
		if r.IntN(50) > 0 {
			f.End = s.Add(time.Duration(1+r.IntN(90)) * time.Minute)
		}
		fs = append(fs, f)
	}
	var incs []incident.Incident
	for i := 0; i < 40; i++ {
		s := t0.Add(time.Duration(r.IntN(7*24*60)) * time.Minute)
		incs = append(incs, incident.Incident{ID: fmt.Sprintf("INC-%d", i), Start: s, End: s.Add(45 * time.Minute),
			Labels: incident.Labels{"service": {services[r.IntN(len(services))]}}})
	}
	if _, err := l.SyncFile(ctx, incs, opts); err != nil {
		t.Fatal(err)
	}
	var spans [][2]int64
	judging = func(lo, hi int64) { spans = append(spans, [2]int64{lo, hi}) }
	defer func() { judging = nil }()
	// What a write did: the rows it wrote, as SQLite counts them on its one
	// writer's connection, and the statements sent to Postgres.
	type did struct{ rows, statements int64 }
	doing := func() did {
		if l.d == postgres {
			return did{statements: sent.Load()}
		}
		var n int64
		if err := l.w.QueryRowContext(ctx, "SELECT total_changes()").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return did{rows: n}
	}
	put := func(what string) (Recorded, did) {
		t.Helper()
		spans = nil
		was, began := doing(), time.Now()
		got, err := l.PutFirings(ctx, "busy", t0, t0.Add(week), fs, FiringsCopier, opts)
		took, is := time.Since(began), doing()
		if err != nil {
			t.Fatal(err)
		}
		d := did{is.rows - was.rows, is.statements - was.statements}
		t.Logf("%s: %d added, %d rows written, %d statements, judged %d times, in %s", what, got.Added, d.rows, d.statements, len(spans), took.Round(time.Millisecond))
		return got, d
	}

	got, d := put("a week of 100,000 firings")
	if got.Added == 0 || got.Removed != 0 {
		t.Fatalf("written: %+v, want the firings added", got)
	}
	// Judged once, over the period: from a lead before it to as far as a
	// firing reached, and no further than a period past it.
	if lo, hi := t0.Add(-opts.Lead), t0.Add(week+MaxRecordedPeriod+opts.RefireWithin); len(spans) != 1 || spans[0][0] < lo.Unix() || spans[0][1] > hi.Unix() {
		t.Errorf("judged %v, want once, within [%d, %d]", spans, lo.Unix(), hi.Unix())
	}
	// Each firing its row, its alert's when it is new (nearly every one
	// here: 300 rules on 2,000 instances), its stones once and its episode
	// once (docs/design/judging.md, item 2); each rule its row, and its
	// days and weeks counted again, deleted and written (16 at most).
	// Writing the firings twice, or judging them twice, is past it.
	rules := map[string]bool{}
	for _, f := range fs {
		rules[f.Rule] = true
	}
	if most := 4*int64(got.Added) + 16*int64(len(rules)); l.d != postgres && d.rows > most {
		t.Errorf("written: %d rows, want %d at most", d.rows, most)
	}
	// In Postgres, a few statements for each rule made (its name checked,
	// made: 3), and the firings, their alerts, stones and episodes a
	// thousand rows a statement. One more for each rule, as looking each up
	// would be, or one for each firing, is past it.
	if most := 3*int64(len(rules)) + 5*int64(got.Added)/1000 + 50; l.d == postgres && d.statements > most {
		t.Errorf("written: %d statements, want %d at most: a few for each rule, a thousand rows each", d.statements, most)
	}

	got, d = put("the same again")
	if got.Changed() {
		t.Fatalf("sent again: %+v, want nothing changed", got)
	}
	if len(spans) != 0 {
		t.Errorf("sent again: judged %v, want nothing judged", spans)
	}
	// The source's row, and its spans of copies (copied); nothing of its
	// firings. In Postgres, a few statements, the same for any number of
	// rules: they are read at once.
	if l.d != postgres && d.rows > 4 {
		t.Errorf("sent again: %d rows written, want the source's own at most (4)", d.rows)
	}
	if most := int64(20); l.d == postgres && d.statements > most {
		t.Errorf("sent again: %d statements, want %d at most: none for each rule or firing", d.statements, most)
	}
}

// At the bounds, each firing is set beside the occurrences of its week at
// most: 256, however long the longest is (a window of 31 days beside 255
// of an hour, over five weeks).
func TestMarkedScale(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	start := Week(l.Day(t0)) // a Monday
	from := l.Midnight(start - 28)
	var ms []Marked
	ms = append(ms, Marked{Kind: "sale", Title: "Month of sales", Start: from, End: from.Add(31*24*time.Hour - time.Second)})
	for w := range 5 {
		for i := range MarkedWeek - 1 {
			s := l.Midnight(start - 28 + int64(7*w)).Add(time.Duration(i) * 39 * time.Minute)
			ms = append(ms, Marked{Kind: fmt.Sprint("k", i%4), Title: fmt.Sprint("w", w, " ", i), Start: s, End: s.Add(time.Hour)})
		}
	}
	if _, err := l.SyncMarked(ctx, ms, opts, MarkedRead{}); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(3, 4))
	var fs []firing.Firing
	for range 5000 {
		s := from.Add(time.Duration(r.IntN(35*24*60)) * time.Minute)
		fs = append(fs, firing.Firing{Rule: fmt.Sprint("Rule", r.IntN(20)), Labels: map[string]string{"service": "checkout"}, Start: s, End: s.Add(time.Minute)})
	}
	most, looked := 0, 0
	markLooked = func(n int) { most, looked = max(most, n), looked+1 }
	defer func() { markLooked = nil }()
	record(t, l, from, from.Add(35*24*time.Hour), fs)
	if looked < len(fs) || most > MarkedWeek {
		t.Errorf("%d firings set beside occurrences, %d at most; want every firing, beside %d at most", looked, most, MarkedWeek)
	}
	t.Logf("%d firings, beside %d occurrences at most", looked, most)
}
