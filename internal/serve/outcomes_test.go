package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// keepOutcomes keeps eight weeks of six rules, five of them changed two
// weeks ago, one paused five days ago and one changed three days ago (its
// review kept twice), with an incident a week, a suggestion acted on, and
// two people's edits. The ledger notes edits as they happen, so today is
// today.
func keepOutcomes(t *testing.T, s *Server, today time.Time) {
	t.Helper()
	ctx := context.Background()
	o := s.cfg.Options
	const day = 24 * time.Hour
	start, changed, paused, recent := today.Add(-56*day), today.Add(-14*day), today.Add(-5*day), today.Add(-3*day)

	// An incident on checkout at ten, once a week: eight of them.
	var incs []incident.Incident
	for d := start; d.Before(today); d = d.Add(7 * day) {
		at := d.Add(10 * time.Hour)
		incs = append(incs, incident.Incident{ID: "INC-" + at.Format("0102"), Start: at, End: at.Add(45 * time.Minute),
			Labels: incident.Labels{"service": {"checkout"}}})
	}
	if _, err := s.l.SyncFile(ctx, incs, o); err != nil {
		t.Fatal(err)
	}
	// Noisy fires 20 times a day, one of them on checkout at ten, then 4;
	// Old 5 until it is taken away; New on checkout at ten once written;
	// Flappy 10 throughout, whatever its change said; Late 2; Cpu 20, then
	// 10, then none once paused.
	for d := start; d.Before(today); d = d.Add(day) {
		var fs []firing.Firing
		fire := func(rule, service string, h int) {
			at := d.Add(time.Duration(h) * time.Hour)
			fs = append(fs, firing.Firing{Rule: rule, Labels: map[string]string{"service": service}, Start: at, End: at.Add(5 * time.Minute)})
		}
		noisy := 20
		if !d.Before(changed) {
			noisy = 4
			fire("New", "checkout", 10)
		} else {
			for h := range 5 {
				fire("Old", "search", 11+h)
			}
		}
		fire("Noisy", "checkout", 10)
		for h := 1; h < noisy; h++ {
			fire("Noisy", "search", h)
		}
		for h := range 10 {
			fire("Flappy", "cart", 13+h)
		}
		fire("Late", "cart", 1)
		fire("Late", "cart", 2)
		cpu := 20
		if !d.Before(paused) {
			cpu = 0
		} else if !d.Before(changed) {
			cpu = 10
		}
		for h := range cpu {
			fire("Cpu", "db", h)
		}
		if err := s.l.Record(ctx, ledger.Found{From: d, To: d.Add(day - time.Second), Firings: fs,
			Run: ledger.Run{Kind: "backfill", Started: d, Finished: d}}, o); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.l.SetMeta(ctx, "began", fmt.Sprint(today.Add(-21*day).Unix())); err != nil {
		t.Fatal(err)
	}
	rr := func(n int) *verdict.RuleResult { return &verdict.RuleResult{Firings: n} }
	review := func(at time.Time, rcs ...verdict.RuleChange) {
		if err := s.l.AddResult(ctx, "review", at, at.Add(-7*day), at, verdict.Comparison{Rules: rcs}); err != nil {
			t.Fatal(err)
		}
	}
	review(changed,
		verdict.RuleChange{Rule: "Noisy", Before: rr(140), After: rr(28)},
		verdict.RuleChange{Rule: "Old", Before: rr(35)},
		verdict.RuleChange{Rule: "New", After: rr(7)},
		verdict.RuleChange{Rule: "Flappy", Before: rr(70), After: rr(7)},
		verdict.RuleChange{Rule: "Cpu", Before: rr(140), After: rr(70)},
		verdict.RuleChange{Rule: "Same", Before: rr(3), After: rr(3)}) // fires alike: no prediction
	review(paused, verdict.RuleChange{Rule: "Cpu", Before: rr(70), After: &verdict.RuleResult{Unsupported: "paused"}})
	review(recent, verdict.RuleChange{Rule: "Late", Before: rr(14), After: rr(0)})
	review(recent, verdict.RuleChange{Rule: "Late", Before: rr(14), After: rr(0)})
	// Someone acts on a suggestion; someone else comments.
	if err := s.l.AddResult(ctx, "suggestions", today.Add(-6*day), today.Add(-13*day), today.Add(-6*day),
		[]verdict.Suggestion{{Rule: "Noisy"}, {Rule: "Flappy"}}); err != nil {
		t.Fatal(err)
	}
	id, err := s.l.PutTask(ctx, ledger.Task{Title: "quiet Noisy", Kind: "tune", Rule: "Noisy", Status: "done"}, "ana@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.PutComment(ctx, ledger.Comment{On: "task", Key: fmt.Sprint(id), Body: "done"}, "bo@example.com"); err != nil {
		t.Fatal(err)
	}
	// Due today: open, not yet overdue.
	if _, err := s.l.PutTask(ctx, ledger.Task{Title: "look at Cpu", Rule: "Cpu", Due: today}, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
}

// TestOutcomes checks what the outcomes make of keepOutcomes' ledger
// against sums done by hand.
func TestOutcomes(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	today := time.Now().UTC().Truncate(24 * time.Hour)
	s.now = func() time.Time { return today.Add(12 * time.Hour) }
	const day = 24 * time.Hour
	paused := today.Add(-5 * day)
	keepOutcomes(t, s, today)
	out, err := s.outcomes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ruleOutcome{}
	for _, c := range out.Effect.Changes {
		by[c.Rule] = c
	}
	// Noisy: 560 in the four weeks before, 56 in the two since; 280 at the
	// rate before, so 224 fewer, all of them ●.
	if x := by["Noisy"]; x.State != "as-predicted" || x.Before.Firings != 560 || x.After.Firings != 56 ||
		x.Before.Caught != 4 || x.After.Caught != 2 || x.Fewer != 224 || x.FewerBlack != 224 {
		t.Errorf("Noisy: %+v", x)
	}
	if x := by["Old"]; x.State != "removed" || x.Fewer != 70 {
		t.Errorf("Old: %+v", x)
	}
	// New: written, 14 firings since, as many more; 2 of them caught.
	if x := by["New"]; x.State != "added" || x.Since.Caught != 2 || x.Fewer != -14 || x.FewerBlack != -12 {
		t.Errorf("New: %+v", x)
	}
	if x := by["Flappy"]; x.State != "otherwise" || x.Off != "more" || x.Fewer != 0 {
		t.Errorf("Flappy: %+v", x)
	}
	if x := by["Late"]; x.State != "measuring" {
		t.Errorf("Late: %+v", x)
	}
	// Cpu: measured until it was paused, nine days at 70 a week, as
	// predicted: 180 at the rate before, so 90 fewer; the pause itself has
	// nothing to measure.
	var cpu []ruleOutcome
	for _, c := range out.Effect.Changes {
		if c.Rule == "Cpu" {
			cpu = append(cpu, c)
		}
	}
	if len(cpu) != 2 || cpu[0].State != "unreplayed" || cpu[0].Fewer != 0 ||
		cpu[1].State != "as-predicted" || !cpu[1].Until.Equal(paused) || cpu[1].After.Firings != 90 || cpu[1].Fewer != 90 {
		t.Errorf("Cpu: %+v", cpu)
	}
	if _, ok := by["Same"]; ok || len(out.Effect.Changes) != 7 {
		t.Errorf("a rule that fires alike has nothing to measure, and a review kept twice counts once: %d changes", len(out.Effect.Changes))
	}
	if e := out.Effect; e.Fewer != 370 || e.FewerBlack != 372 || e.Measured != 3 || e.AsPredicted != 2 || e.Measuring != 1 ||
		e.Added != 1 || e.AddedCaught != 2 {
		t.Errorf("effect: %+v", e)
	}
	// Then is the four weeks before lapilli serve began, 57 firings a day;
	// now the three since: 7 days of 57, 9 of 27 and 5 of 17.
	if th, nw := out.Effect.Then, out.Effect.Now; th == nil || nw == nil || out.Effect.ThenFirst ||
		th.Firings != 28*57 || th.White != 4 || nw.Firings != 7*57+9*27+5*17 || nw.White != 5 || nw.Incidents != 3 || nw.Missed != 0 {
		t.Errorf("then and now: %+v %+v", th, nw)
	}
	rec := out.Record
	files := 0
	for _, w := range rec.Weeks {
		files += w.File
	}
	if files != 8 || rec.Quiet || !rec.LastIncident.Equal(today.Add(-7*day+10*time.Hour)) || len(rec.Weeks) != weeks {
		t.Errorf("record: %d incidents from the file, %+v", files, rec)
	}
	if u := out.Use; u.Edits != 3 || u.People != 2 || u.ByKind["tasks"] != 2 || u.ByKind["comments"] != 1 ||
		u.TasksMade != 2 || u.TasksDone != 1 || u.Open != 1 || u.Overdue != 0 || u.Suggested != 2 || u.ActedOn != 1 {
		t.Errorf("use: %+v", u)
	}

	h := s.Handler()
	for _, l := range []string{"en", "ko"} {
		r := httptest.NewRequest(http.MethodGet, "/outcomes", nil)
		r.Header.Set("Accept-Language", l)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, "Noisy") || !strings.Contains(body, ">224<") {
			t.Errorf("/outcomes in %s: %d\n%s", l, w.Code, body)
		}
	}
	_, body, _ := get(t, h, "/outcomes")
	for _, want := range []string{"370 fewer firings", "2 of 3 changes measured came out as predicted", "Of the firings that caught nothing, 372 fewer.", "as predicted", "fired more than predicted", "rule written", "rule taken away", "no longer backtested", "measuring"} {
		if !strings.Contains(body, want) {
			t.Errorf("/outcomes should say %q", want)
		}
	}
	_, body, _ = get(t, h, "/")
	if !strings.Contains(body, "370 fewer firings since the rule changes") || !strings.Contains(body, `href="/outcomes"`) {
		t.Errorf("the overview should sum the outcomes up:\n%s", body)
	}
	_, body, _ = get(t, h, "/metrics")
	for _, want := range []string{"lapilli_serve_firings_avoided 370\n", "lapilli_serve_nothing_avoided 372\n", `lapilli_serve_rule_changes{outcome="as_predicted"} 2`, `lapilli_serve_rule_changes{outcome="otherwise"} 1`,
		`lapilli_serve_rule_changes{outcome="measuring"} 1`, fmt.Sprintf("lapilli_serve_incident_last_timestamp_seconds %d\n", today.Add(-7*day+10*time.Hour).Unix()),
		"lapilli_serve_edits 3\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics should have %q:\n%s", want, body)
		}
	}
	_, body, _ = get(t, h, "/api/v1/outcomes")
	var got outcomes
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.Effect.Fewer != 370 || len(got.Effect.Changes) != 7 {
		t.Errorf("/api/v1/outcomes: %v\n%s", err, body)
	}
	line, err := s.outcomesLine(ctx)
	if err != nil || !strings.Contains(line, "370 fewer firings") || !strings.Contains(line, "2 of 3 changes") {
		t.Errorf("the digest's line: %q %v", line, err)
	}
	// Shown for a team, the card says it is everyone's.
	if _, err := s.l.PutTeam(ctx, ledger.Team{Name: "db", Rules: "^Cpu$"}, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, body, _ := get(t, h, "/?team=db"); !strings.Contains(body, "For all teams.") {
		t.Error("the outcomes card, for a team, should say they are for all teams")
	}
}

// With no incident written down for two weeks, the record is said to have
// gone quiet, on the page, in the overview and in the digest, whatever
// impact windows --impact finds.
func TestOutcomesQuiet(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.Incidents = "" })
	o := s.cfg.Options
	for d := now.Add(-20 * 24 * time.Hour).Truncate(24 * time.Hour); d.Before(now); d = d.Add(24 * time.Hour) {
		fs := []firing.Firing{{Rule: "Errors", Labels: map[string]string{"service": "search"}, Start: d.Add(time.Hour), End: d.Add(2 * time.Hour)}}
		f := ledger.Found{From: d, To: d.Add(24*time.Hour - time.Second), Firings: fs, Run: ledger.Run{Kind: "backfill", Started: d, Finished: d}}
		// --impact finds a window each day, and nobody decides on them.
		f.ImpactOn, f.ImpactSince = true, d
		f.Impact = []incident.Incident{{Start: d.Add(time.Hour), End: d.Add(90 * time.Minute), Labels: incident.Labels{"service": {"search"}}}}
		if err := s.l.Record(ctx, f, o); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.outcomes(ctx)
	if err != nil || !out.Record.Quiet || !out.Record.LastIncident.IsZero() || out.Record.Undecided == 0 {
		t.Fatalf("no incident written down in twenty days should be quiet, impact windows or not: %v %+v", err, out.Record)
	}
	h := s.Handler()
	_, body, _ := get(t, h, "/outcomes")
	if !strings.Contains(body, "No incident written down has started in") {
		t.Errorf("/outcomes should ask about the incidents:\n%s", body)
	}
	// The latest incident written down: none, which is known, so said in
	// words in the warning's colour; "–" is for what isn't known.
	if _, tile, _ := strings.Cut(body, "Latest incident written down"); !strings.Contains(tile[:min(len(tile), 300)], `status-warn">none yet<`) ||
		strings.Contains(tile[:min(len(tile), 300)], ">–<") {
		t.Errorf("/outcomes: the latest incident's tile: %s", tile[:min(len(tile), 300)])
	}
	if _, body, _ := get(t, h, "/"); !strings.Contains(body, "check they are still being written down.") {
		t.Errorf("the overview should say to check the incidents")
	}
	if line, err := s.outcomesLine(ctx); err != nil || !strings.Contains(line, "check they are still being written down.") {
		t.Errorf("the digest's line: %q %v", line, err)
	}
}

// With firings not judged in either period, the tile of firings that caught
// nothing says no change, as it can't tell one: no delta, not better nor
// worse, and a line under the value says how many a week were not judged.
func TestCaughtNothingTileSaysNothingOfUnjudged(t *testing.T) {
	parallel(t)
	week := 7 * 24 * time.Hour
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	mk := func(i int, firings, white, unjudged int) period {
		f := from.Add(time.Duration(i) * 4 * week)
		return period{From: f, To: f.Add(4 * week), Firings: firings, White: white, Unjudged: unjudged}
	}
	find := func(lang string, then, now period) tile {
		for _, x := range thenNow(lang, then, now) {
			if x.Label == tr(lang, "Firings that caught nothing, a week") {
				return x
			}
		}
		t.Fatal("no tile")
		return tile{}
	}
	// 176 caught nothing a week then, fewer judged now: the unjudged are no good news.
	x := find("en", mk(0, 800, 96, 0), mk(1, 800, 96, 352))
	if x.Delta != "" || x.Better || x.Worse || x.Note != "Not judged: none then, 88 a week now" {
		t.Errorf("then all judged, now 352 not: %+v", x)
	}
	x = find("en", mk(0, 800, 0, 176), mk(1, 40, 10, 0))
	if x.Delta != "" || x.Better || x.Worse || x.Note != "Not judged: 44 a week then, none now" {
		t.Errorf("then 176 not judged, now all: %+v", x)
	}
	// With all judged, it says its change as before, and no line.
	if x = find("en", mk(0, 800, 400, 0), mk(1, 800, 600, 0)); x.Delta == "" || x.Note != "" {
		t.Errorf("all judged: %+v", x)
	}
	if x = find("ko", mk(0, 800, 0, 176), mk(1, 40, 10, 0)); x.Note != "판정 안 된 알림: 그때 주당 44건, 지금 없음" {
		t.Errorf("in Korean: %q", x.Note)
	}
}

// Which way a change is off is what asPredicted compared: a week's firings
// beyond the margin, of a quarter or two, either way.
func TestOffBy(t *testing.T) {
	const week = 7 * 24 * time.Hour
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	x := func(predBefore, predAfter, before, after int) ruleOutcome {
		o := ruleOutcome{At: at, BeforeFrom: at.Add(-week), AfterTo: at.Add(week), PredBefore: predBefore, PredAfter: predAfter}
		o.Before.Firings, o.After.Firings = before, after
		return o
	}
	for _, c := range []struct {
		x    ruleOutcome
		want string
	}{
		{x(70, 28, 70, 28), ""}, // as said
		{x(70, 28, 70, 30), ""}, // within two
		{x(70, 28, 70, 35), ""}, // within a quarter of 28
		{x(70, 28, 70, 40), "more"},
		{x(70, 28, 70, 20), "fewer"},
		{x(70, 28, 140, 56), ""}, // a week twice as busy, scaled
		{x(70, 28, 140, 90), "more"},
		{x(70, 0, 70, 0), ""},
		{x(70, 0, 70, 5), "more"},
		{x(70, 100, 70, 60), "fewer"},
	} {
		if got := offBy(c.x); got != c.want {
			t.Errorf("%+v: off by %q, want %q", c.x, got, c.want)
		}
	}
}

// The track record is the outcomes page's count: all of them, and a rule's
// own, with More and Fewer making up the rest.
func TestTrackRecord(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	if got := s.trackRecordShown(ctx); got != nil {
		t.Errorf("nothing kept, a track record %+v", got)
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	s.now = func() time.Time { return today.Add(12 * time.Hour) }
	keepOutcomes(t, s, today)
	out, err := s.outcomes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.trackRecord(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	e := out.Effect
	if all.Measured != e.Measured || all.AsPredicted != e.AsPredicted || all.More+all.Fewer != e.Measured-e.AsPredicted {
		t.Errorf("track record %+v, the page's measured %d, as predicted %d", all, e.Measured, e.AsPredicted)
	}
	if *all != (verdict.TrackRecord{Measured: 3, AsPredicted: 2, More: 1}) {
		t.Errorf("track record %+v", all)
	}
	for rule, want := range map[string]verdict.TrackRecord{
		"Noisy":  {Measured: 1, AsPredicted: 1},
		"Flappy": {Measured: 1, More: 1},
		"Cpu":    {Measured: 1, AsPredicted: 1}, // its pause has nothing to measure
		"Late":   {},                            // still measuring
		"New":    {},                            // a rule written
		"Nope":   {},
	} {
		if got, err := s.trackRecord(ctx, rule); err != nil || *got != want {
			t.Errorf("%s: %+v %v, want %+v", rule, got, err, want)
		}
	}
	if sum := (verdict.TrackRecord{}); true {
		for _, r := range []string{"Noisy", "Flappy", "Cpu", "Late", "New", "Old"} {
			x, _ := s.trackRecord(ctx, r)
			sum.Measured += x.Measured
			sum.AsPredicted += x.AsPredicted
		}
		if sum.Measured != all.Measured || sum.AsPredicted != all.AsPredicted {
			t.Errorf("the rules' own add up to %+v, not %+v", sum, all)
		}
	}
}
