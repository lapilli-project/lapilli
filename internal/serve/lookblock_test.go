package serve

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// lookFixture is a server with a team, the digest's week (from, to), an
// incident in it no alert caught with a rule that nearly caught it, an
// overdue task and a team's.
func lookFixture(t *testing.T, change func(*Config)) (s *Server, from, to time.Time, shop ledger.Team) {
	t.Helper()
	ctx := context.Background()
	s, _ = server(t, func(c *Config) {
		c.Backfill = 10 * 24 * time.Hour
		if change != nil {
			change(c)
		}
	})
	shopID, err := s.l.PutTeam(ctx, ledger.Team{Name: "shop", Rules: "^Errors$"}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	_, from, to = s.digestWeek(s.cfg.Digest)
	// An incident nothing caught: no rule fired for it, one nearly did.
	if _, err := s.l.Put(ctx, incident.Incident{ID: "INC-12", Title: "Checkout errors", Start: from.Add(2*24*time.Hour + 14*time.Hour + 10*time.Minute),
		End: from.Add(2*24*time.Hour + 15*time.Hour), Labels: incident.Labels{"service": {"nowhere"}}}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if err := s.l.ReplaceResult(ctx, "near_misses", now, from, from.Add(7*24*time.Hour),
		[]verdict.NearMiss{{Incident: "INC-12", Rule: "HighErrorRate", For: time.Minute, NewFor: 0, Held: 30 * time.Second}}); err != nil {
		t.Fatal(err)
	}
	for _, tk := range []ledger.Task{
		{Title: "Tune HighErrorRate", Kind: "tune", Rule: "Errors", Due: from.Add(-24 * time.Hour)},
		{Title: "A shop task", Kind: "other", TeamID: shopID, Due: to.Add(48 * time.Hour)},
	} {
		if _, err := s.l.PutTask(ctx, tk, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	shop = teamOf(t, s, "shop")
	return s, from, to, shop
}

// lookBlockLines are the lines of a digest's first block: its paragraph
// after the report's first lines.
func lookBlockLines(t *testing.T, text string) []string {
	t.Helper()
	parts := strings.SplitN(text, "\n\n", 3)
	if len(parts) < 3 {
		t.Fatalf("a digest's text has no block: %q", text)
	}
	return strings.Split(parts[1], "\n")
}

func lookDigest(t *testing.T, s *Server, from, to time.Time, team *ledger.Team) (string, *verdict.Report) {
	t.Helper()
	ctx := context.Background()
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := s.digestReportFor(ctx, from, to, o, team)
	if err != nil {
		t.Fatal(err)
	}
	if team != nil {
		own, err := s.owners(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rep = teamReport(rep, own, *team, o.Hours)
	}
	text, err := s.digestText(ctx, rep, nil, from, to, team)
	if err != nil {
		t.Fatal(err)
	}
	return text, rep
}

// TestDigestLooksFirst: the digest starts, after its first lines, with the
// overview's What to look at (but the incidents no alert caught and the
// impact windows), the week's incidents no alert caught with the rules that
// nearly caught them, and the tasks, overdue first; the pages only under
// --external-url; no line is past 300 characters; and the tasks aren't said
// twice.
func TestDigestLooksFirst(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, from, to, _ := lookFixture(t, nil)
	text, _ := lookDigest(t, s, from, to, nil)
	block := lookBlockLines(t, text)
	all := strings.Join(block, "\n")
	for _, want := range []string{
		"Missed: INC-12 Checkout errors (2026-10-28 14:10), nearly caught by HighErrorRate (for 1m → 0s).",
		"Tasks: 2 open, 1 overdue, 0 done in the week.",
		"#1 Tune HighErrorRate (due 10-25, overdue)",
		"#2 A shop task (due 11-04)",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in the block:\n%s", want, all)
		}
	}
	if strings.Contains(all, "http") {
		t.Errorf("a page without --external-url:\n%s", all)
	}
	if strings.Count(text, "Tasks: ") != 1 {
		t.Errorf("the tasks are said %d times:\n%s", strings.Count(text, "Tasks: "), text)
	}
	if i, j := strings.Index(text, "Missed: "), strings.Index(text, "RULE"); i < 0 || j >= 0 && i > j {
		t.Errorf("the block isn't before the report's tables: %d, %d", i, j)
	}
	// The overdue task comes before the other.
	if strings.Index(all, "#1 ") > strings.Index(all, "#2 ") {
		t.Errorf("the overdue task isn't first:\n%s", all)
	}
	// The overview's items, each in the block, and the page lists them.
	items, undecided, err := s.lookItems(ctx, "en", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	_, page, _ := get(t, s.Handler(), "/")
	shown := 0
	for _, it := range items {
		for _, a := range it.Lines {
			if name := cmp.Or(a.Name, a.Rule, a.Text); !strings.Contains(page, html.EscapeString(name)) {
				t.Errorf("the overview doesn't say %q", name)
			}
			if a.About != "" {
				if strings.Contains(all, "- "+a.Text+":") {
					t.Errorf("the block says %q, which its next lines say", a.Text)
				}
				continue
			}
			shown++
			if !strings.Contains(all, "- "+a.Text+": "+cmp.Or(a.Detail, a.Do)) {
				t.Errorf("the block has no %q:\n%s", a.Text, all)
			}
		}
	}
	if shown == 0 {
		t.Error("no item to compare")
	}
	if got := strings.Contains(all, "Impact windows to decide: "); got != (undecided > 0) {
		t.Errorf("impact windows to decide %d, said: %v", undecided, got)
	}
	// With --external-url, each line has its page.
	s.cfg.ExternalURL = "https://lapilli.example/"
	text, _ = lookDigest(t, s, from, to, nil)
	all = strings.Join(lookBlockLines(t, text), "\n")
	for _, want := range []string{"https://lapilli.example/incidents/INC-12", "https://lapilli.example/tasks/1", "https://lapilli.example/tasks/2"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %s in the block:\n%s", want, all)
		}
	}
}

// A rule's name, an incident's title and a task's title are text others
// wrote: a line is cut at 300 characters, with an ellipsis, and what would
// act on a terminal is shown as what it is.
func TestDigestLookLinesCut(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, from, to, _ := lookFixture(t, func(c *Config) { c.ExternalURL = "https://lapilli.example" })
	long := strings.Repeat("é", 190)
	for _, tk := range []ledger.Task{{Title: long, Kind: "other", Due: from}, {Title: "bell \x1b[31m red", Kind: "other"}} {
		if _, err := s.l.PutTask(ctx, tk, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	text, _ := lookDigest(t, s, from, to, nil)
	cut := false
	for _, line := range lookBlockLines(t, text) {
		if n := utf8.RuneCountInString(line); n > lookLineMax {
			t.Errorf("a line of %d characters: %q", n, line)
		}
		cut = cut || strings.Contains(line, "…")
		if strings.Contains(line, "\x1b") {
			t.Errorf("a control character in %q", line)
		}
	}
	if !cut || !strings.Contains(text, `\u{1b}[31m red`) {
		t.Errorf("nothing cut, or the control character not shown:\n%s", text)
	}
}

// A team's digest starts with its own: its tasks, its incidents.
func TestDigestLookForATeam(t *testing.T) {
	parallel(t)
	s, from, to, shop := lookFixture(t, func(c *Config) { c.ExternalURL = "https://lapilli.example" })
	text, _ := lookDigest(t, s, from, to, &shop)
	all := strings.Join(lookBlockLines(t, text), "\n")
	if !strings.Contains(all, "#2 A shop task") || strings.Contains(all, "Tune HighErrorRate") || !strings.Contains(all, "Tasks: 1 open, 0 overdue, 0 done in the week.") {
		t.Errorf("shop's block:\n%s", all)
	}
	if strings.Contains(all, "INC-12") {
		t.Errorf("an incident of no team in shop's:\n%s", all)
	}
	// What lists carries the team.
	items, undecided, err := s.lookItems(context.Background(), "en", &shop, true)
	if err != nil {
		t.Fatal(err)
	}
	if undecided > 0 && !strings.Contains(all, "https://lapilli.example/incidents?team=shop") {
		t.Errorf("a team's windows to decide, %d, link to its page:\n%s", undecided, all)
	}
	if len(items) > actionsShown {
		t.Errorf("%d items", len(items))
	}
}

// With nothing to look at, nothing missed, no window to decide and no task
// open, the block is one line.
func TestDigestLookNothing(t *testing.T) {
	parallel(t)
	s, _ := server(t, func(c *Config) { c.Backfill = 10 * 24 * time.Hour })
	ctx := context.Background()
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	_, from, to := s.digestWeek(s.cfg.Digest)
	text, _ := lookDigest(t, s, from, to, nil)
	all := strings.Join(lookBlockLines(t, text), "\n")
	if all != "Nothing to look at this week." && !strings.HasPrefix(all, "What to look at:") {
		t.Errorf("the block: %q", all)
	}
	// A bare ledger: nothing at all.
	bare, _ := server(t, nil)
	b, err := bare.lookBlockOf(ctx, &verdict.Report{From: from, To: to}, from, to, nil, time.UTC, true)
	if err != nil || b.Text != "Nothing to look at this week." {
		t.Errorf("a bare ledger: %q %v", b.Text, err)
	}
	if b, err = bare.lookBlockOf(ctx, &verdict.Report{From: from, To: to}, from, to, nil, time.UTC, false); err != nil || b.Text != "Nothing to look at in the span." {
		t.Errorf("a report of a bare ledger: %q %v", b.Text, err)
	}
}

// The section look of a scheduled report is the digest's block, with its
// numbers; and the near misses of the missed section.
func TestReportLookSection(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, from, to, _ := lookFixture(t, nil)
	r := ledger.Scheduled{Name: "weekly", Schedule: "weekly mon@09:00", Sections: []string{"look", "missed"}}
	sch, err := r.When()
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	built, err := s.buildReport(ctx, r, nil, sch, time.UTC, to, from, to, o, to, to)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(built.Text, "Missed: INC-12 Checkout errors (2026-10-28 14:10), nearly caught by HighErrorRate (for 1m → 0s).") ||
		!strings.Contains(built.Text, "done in the span.") {
		t.Errorf("the report:\n%s", built.Text)
	}
	b, _ := json.Marshal(built.Numbers)
	for _, want := range []string{`"look":{"items":`, `"impact_windows_to_decide":`, `"tasks":{"open":2,"overdue":1,"done":0,"items":[{"id":1,"title":"Tune HighErrorRate","due":"2026-10-25","overdue":true,"url":""}`,
		`"near_misses":[{"rule":"HighErrorRate","change":"for 1m → 0s"}]`, `"near_misses":1`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	if !slices.Contains(ledger.ReportSections, "look") || !slices.Contains(digestSections, "look") || slices.Contains(ledger.DefaultSections, "look") {
		t.Error("look is a section of reports and the digest, and not a default one")
	}
}

// digest.ready keeps its fields and gains numbers: look, summary, noise and
// missed, as a report's sections have them, for everyone and for a team.
func TestDigestReadyNumbers(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, from, to, shop := lookFixture(t, func(c *Config) { c.ExternalURL = "https://lapilli.example" })
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	own, err := s.owners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, team := range []*ledger.Team{nil, &shop} {
		text, rep := lookDigest(t, s, from, to, team)
		look, err := s.lookBlockOf(ctx, rep, from, to, team, s.cfg.Loc, true)
		if err != nil {
			t.Fatal(err)
		}
		name := ""
		if team != nil {
			name = team.Name
		}
		before := digestAbout(rep, text, name, nil)
		old := map[string]any{}
		for k, v := range before {
			old[k] = v
		}
		about := digestAbout(rep, text, name, nil)
		if err := s.aboutNumbers(ctx, about, rep, from, to, team, look, o, own); err != nil {
			t.Fatal(err)
		}
		for k, v := range old {
			if a, b := mustJSON(v), mustJSON(about[k]); a != b {
				t.Errorf("%s changed: %s, %s", k, a, b)
			}
		}
		if f, c, n := about["firings"].(int), about["caught"].(int), about["nothing"].(int); f != c+n {
			t.Errorf("firings %d = caught %d + nothing %d", f, c, n)
		}
		nums, ok := about["numbers"].(map[string]any)
		if !ok {
			t.Fatalf("no numbers in %v", about)
		}
		for _, k := range []string{"look", "summary", "noise", "missed"} {
			if nums[k] == nil {
				t.Errorf("no numbers.%s", k)
			}
		}
		var got struct {
			Look struct {
				Items []map[string]any `json:"items"`
				Tasks struct {
					Open, Overdue int
					Items         []map[string]any
				}
			}
			Missed struct {
				Missed []struct {
					ID         string
					NearMisses []map[string]string `json:"near_misses"`
				}
				NearMisses int `json:"near_misses"`
			}
			Summary map[string]any
		}
		if err := json.Unmarshal([]byte(mustJSON(nums)), &got); err != nil {
			t.Fatal(err)
		}
		if team == nil {
			if len(got.Missed.Missed) != 1 || got.Missed.Missed[0].ID != "INC-12" || got.Missed.NearMisses != 1 ||
				len(got.Missed.Missed[0].NearMisses) != 1 || got.Missed.Missed[0].NearMisses[0]["change"] != "for 1m → 0s" {
				t.Errorf("missed: %+v", got.Missed)
			}
			if got.Look.Tasks.Open != 2 || got.Look.Tasks.Overdue != 1 || len(got.Look.Tasks.Items) != 2 || got.Look.Tasks.Items[0]["url"] != "https://lapilli.example/tasks/1" {
				t.Errorf("tasks: %+v", got.Look.Tasks)
			}
		} else if got.Look.Tasks.Open != 1 || len(got.Look.Tasks.Items) != 1 || len(got.Missed.Missed) != 0 {
			t.Errorf("shop's: %+v", got)
		}
		if got.Summary["before_from"] == nil || !strings.Contains(mustJSON(got.Summary["before_to"]), from.UTC().Format("2006-01-02")) {
			t.Errorf("summary's week before: %v", got.Summary)
		}
		for _, it := range got.Look.Items {
			for _, k := range []string{"kind", "rule", "incident", "text", "do", "window", "url"} {
				if _, ok := it[k]; !ok {
					t.Errorf("an item without %s: %v", k, it)
				}
			}
		}
	}
}

// A Korean digest's block has no English left and no stone.
func TestDigestLookKorean(t *testing.T) {
	// Not parallel: it reads the texts missing a translation.
	s, from, to, _ := lookFixture(t, func(c *Config) { c.Lang = "ko"; c.ExternalURL = "https://lapilli.example" })
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	ctx := context.Background()
	b, err := s.lookBlockOf(ctx, &verdict.Report{From: from, To: to}, from, to, nil, time.UTC, true)
	if err != nil {
		t.Fatal(err)
	}
	if b2, err := s.lookBlockOf(ctx, &verdict.Report{From: from, To: to}, from, to, nil, time.UTC, false); err != nil {
		t.Fatal(err)
	} else {
		b.Text += "\n" + b2.Text
	}
	for _, in := range []string{"Missed:", "Tasks:", "What to look at"} {
		if strings.Contains(b.Text, in) {
			t.Errorf("English left in %q:\n%s", in, b.Text)
		}
	}
	for _, stone := range []string{"흰 돌", "검은 돌", "돌"} {
		if strings.Contains(b.Text, stone) {
			t.Errorf("a stone in the block:\n%s", b.Text)
		}
	}
	if !strings.Contains(b.Text, "기한 지남") && !strings.Contains(b.Text, "작업:") {
		t.Errorf("no Korean tasks line:\n%s", b.Text)
	}
	missing.Lock()
	for k := range missing.m {
		t.Errorf("no translation: %q", strings.ReplaceAll(k, "\x00", " "))
	}
	missing.Unlock()
}

// The digest's list leaves out what its own lines say before it is cut to
// what the overview shows, not after: the rules still firing, which come
// before the rest, take no place of a rule to tune. The overview's cut is
// as it was, the rules still firing first.
func TestDigestLookCutKeepsItsLines(t *testing.T) {
	parallel(t)
	var as []action
	for i := range stillShownInActions + 1 {
		as = append(as, action{Text: fmt.Sprintf("Still firing: Stuck%d", i), Rule: fmt.Sprintf("Stuck%d", i), About: "still", Still: true})
	}
	as = append(as, action{Text: "Incidents no alert caught", About: "missed"})
	for i := range actionsShown + 2 {
		as = append(as, action{Text: fmt.Sprintf("Tune Noisy%02d", i), Rule: fmt.Sprintf("Noisy%02d", i), Kind: "tune"})
	}
	var said []string
	for _, it := range lookCut(as, true) {
		for _, a := range it.Lines {
			said = append(said, a.Rule)
		}
	}
	if want := []string{"Noisy00", "Noisy01", "Noisy02", "Noisy03", "Noisy04", "Noisy05", "Noisy06", "Noisy07"}; !slices.Equal(said, want) {
		t.Errorf("the digest's list: %v, want %v", said, want)
	}
	page := lookCut(as, false)
	if len(page) != actionsShown || page[0].Lines[0].Rule != "Stuck0" || page[len(page)-1].Lines[0].Rule != "Noisy02" {
		t.Errorf("the overview's: %+v", page)
	}
}
