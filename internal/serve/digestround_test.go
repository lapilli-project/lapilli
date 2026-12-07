package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// One round of the digest, told and posted, works out each digest's week
// before once, and everyone's first block once: not the week before twice for
// the summary and again for the noise, nor the block again to post it.
func TestDigestRoundWorksOnce(t *testing.T) {
	ctx := context.Background()
	var posted atomic.Int64
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { posted.Add(1) }))
	defer recv.Close()
	dir := t.TempDir()
	slack := filepath.Join(dir, "slack")
	hook := filepath.Join(dir, "hook")
	for f, u := range map[string]string{slack: recv.URL + "/slack", hook: "http://127.0.0.1:1/x"} {
		if err := os.WriteFile(f, []byte(u), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, from, to, _ := lookFixture(t, func(c *Config) { c.Slack, c.NotifyWebhook = slack, hook })
	s.l.TellTo(s.dests())
	o, err := s.options(ctx)
	if err != nil {
		t.Fatal(err)
	}
	early, err := s.l.Due(ctx, "webhook", time.Now(), 100)
	if err != nil {
		t.Fatal(err)
	}
	told, posts := len(early), posted.Load()
	s.slackTried = time.Time{} // the fixture's own round posted
	was, wasLook := weekBeforeBuilt.Load(), lookBuilt.Load()
	round := &digestRound{}
	in := digestIn{On: true, Dests: []string{"webhook", "slack"}}
	if err := s.tellDigest(ctx, in, "w", true, from, to, o, round); err != nil {
		t.Fatal(err)
	}
	if err := s.postDigest(ctx, in, "w", from, to, o, round); err != nil {
		t.Fatal(err)
	}
	due, err := s.l.Due(ctx, "webhook", time.Now(), 100)
	if err != nil {
		t.Fatal(err)
	}
	// Everyone's digest and shop's, each with its week before, once.
	// Everyone's digest and shop's, each with its week before, once; told
	// besides what the fixture's own round told.
	if len(due)-told != 2 {
		t.Fatalf("%d digests told, want everyone's and shop's", len(due)-told)
	}
	if posted.Load()-posts != 1 {
		t.Fatalf("posted %d times", posted.Load()-posts)
	}
	if n := weekBeforeBuilt.Load() - was; n != 2 {
		t.Errorf("the week before worked out %d times for two digests", n)
	}
	// Everyone's block once for telling and posting, and shop's once.
	if n := lookBuilt.Load() - wasLook; n != 2 {
		t.Errorf("the first block worked out %d times for two digests", n)
	}
}

// A team's digest says firings with no incident written down of its own
// rules, not of every team's.
func TestTeamReportUnjudgedIsTheTeams(t *testing.T) {
	parallel(t)
	rep := &verdict.Report{Unjudged: 30, Rules: []verdict.RuleResult{
		{Rule: "Errors", Firings: 10, Unjudged: 4},
		{Rule: "Other", Firings: 40, Unjudged: 26},
	}}
	o := &owners{rule: map[string]int64{"Errors": 1, "Other": 2}}
	got := teamReport(rep, o, ledger.Team{ID: 1, Name: "shop"}, nil)
	if got.Unjudged != 4 {
		t.Errorf("the team's firings not judged: %d, want 4", got.Unjudged)
	}
	if rep.Unjudged != 30 {
		t.Errorf("everyone's report changed: %d", rep.Unjudged)
	}
	var b strings.Builder
	if err := verdict.Text(&b, got, time.UTC); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "30 of") {
		t.Errorf("another team's firings in the team's text:\n%s", b.String())
	}
}

// The impact windows to decide are those of the incidents a team owns, for
// the overview and the digest alike; everyone's are all of them.
func TestUndecidedWindowsAreTheTeams(t *testing.T) {
	parallel(t)
	s, _ := server(t, nil)
	start := time.Now().UTC().Add(-48 * time.Hour)
	w := ledger.Week(s.l.Day(start))
	tl := &tallies{weeks: []int64{w - 21, w - 14, w - 7, w}, by: map[int64]map[int64]ledger.Tally{}}
	shop := ledger.Team{ID: 1, Name: "shop", Labels: map[string][]string{"service": {"checkout"}}}
	cart := ledger.Team{ID: 2, Name: "cart", Labels: map[string][]string{"service": {"cart"}}}
	o := &owners{teams: []ledger.Team{shop, cart}, byID: map[int64]ledger.Team{1: shop, 2: cart}, rule: map[string]int64{}}
	window := func(id, service, state string) ledger.Incident {
		return ledger.Incident{Incident: incident.Incident{ID: id, Start: start, End: start.Add(time.Hour), Labels: incident.Labels{"service": {service}}},
			Origin: "impact", State: state, Counts: true}
	}
	incs := []ledger.Incident{window("w1", "checkout", ""), window("w2", "cart", ""), window("w3", "cart", ""), window("w4", "checkout", "dismissed")}
	for _, c := range []struct {
		team *ledger.Team
		want int
	}{{nil, 3}, {&shop, 1}, {&cart, 2}} {
		if _, n := s.missedUndecided(tl, o, c.team, incs); n != c.want {
			t.Errorf("team %v: %d windows to decide, want %d", c.team, n, c.want)
		}
	}
}

// A week where tasks were only finished says so, and an overdue task that
// is not among the most recently changed still comes first.
func TestDigestLookTasks(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	bare, _ := server(t, nil)
	from, to := time.Now().AddDate(-1, 0, 0), time.Now().AddDate(1, 0, 0)
	if _, err := bare.l.PutTask(ctx, ledger.Task{Title: "Finished", Kind: "other", Status: "done"}, "ana"); err != nil {
		t.Fatal(err)
	}
	b, err := bare.lookBlockOf(ctx, &verdict.Report{From: from, To: to}, from, to, nil, time.UTC, true)
	if err != nil || b.Text != "Tasks: 0 open, 0 overdue, 1 done in the week." {
		t.Errorf("a week of tasks only finished: %q %v", b.Text, err)
	}

	s, _ := server(t, nil)
	due := time.Now().AddDate(0, 0, -3)
	if _, err := s.l.PutTask(ctx, ledger.Task{Title: "Long overdue", Kind: "other", Due: due.Add(-48 * time.Hour)}, "ana"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.PutTask(ctx, ledger.Task{Title: "Overdue", Kind: "other", Due: due}, "ana"); err != nil {
		t.Fatal(err)
	}
	for i := range 210 {
		if _, err := s.l.PutTask(ctx, ledger.Task{Title: "Later " + string(rune('A'+i%26)), Kind: "other"}, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.tasksToLookAt(ctx, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != lookTasksShown || got[0].Title != "Long overdue" || got[1].Title != "Overdue" {
		t.Errorf("the tasks to look at: %d, first %q, %q", len(got), got[0].Title, got[1].Title)
	}
	for _, x := range got[2:] {
		if !strings.HasPrefix(x.Title, "Later") {
			t.Errorf("a task past the overdue: %q", x.Title)
		}
	}
}

// A page whose address is long (a rule's name in another script is
// percent-encoded, nine bytes to a character) is left out of the line, not
// the text cut to nothing; a line is never past its longest, and a cut is
// never in the middle of an escape.
func TestLookLineLongPage(t *testing.T) {
	parallel(t)
	name := strings.Repeat("規則", 30)
	text := "- Tune " + name + ": raise the threshold of the rule that fires all day"
	long := "https://lapilli.example/rules/" + url.PathEscape(name)
	if n := utf8.RuneCountInString(long); n <= lookLineMax {
		t.Fatalf("the page is %d characters, to be long", n)
	}
	got := lookLine(text, long)
	if n := utf8.RuneCountInString(got); n > lookLineMax || n < lookTextMin || strings.Contains(got, "https://") {
		t.Errorf("%d characters, a line with a long page: %q", n, got)
	}
	// A page that leaves room for the text stays.
	short := "https://lapilli.example/rules/HighErrorRate"
	got = lookLine(strings.Repeat("x", 400), short)
	if n := utf8.RuneCountInString(got); n > lookLineMax || !strings.HasSuffix(got, " "+short) || !strings.Contains(got, "…") {
		t.Errorf("%d characters: %q", n, got)
	}
	// What is shown as an escape isn't cut in two.
	bad := regexp.MustCompile(`\\u(\{[0-9a-f]*)?…`)
	for i := 270; i < 300; i++ {
		got = lookLine(strings.Repeat("a", i)+"\x1b[31m red "+strings.Repeat("‮", 10), "")
		if n := utf8.RuneCountInString(got); n > lookLineMax || bad.MatchString(got) {
			t.Fatalf("%d characters, cut in an escape: %q", n, got)
		}
	}
}

// The texts said in a context are what English has always said, and a
// language says them by their own translations, not by the plain words'.
func TestSayInContext(t *testing.T) {
	// Not parallel: it reads what the catalogs lacked.
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	en := verdictSay("en")
	for _, c := range []struct{ f, a, b, want string }{
		{"inhibited|%s by %s", "40%", "Watchdog", "40% by Watchdog"},
		{"signal|%s from %s", "errors", "2026-11-02 10:00", "errors from 2026-11-02 10:00"},
		{"held|%s from %s", "1m", "+30s", "1m from +30s"},
	} {
		if got := en(c.f, c.a, c.b); got != c.want {
			t.Errorf("English %q: %q, want %q", c.f, got, c.want)
		}
	}
	if got := en("held|100%"); got != "100%" {
		t.Errorf("a text with no argument: %q", got)
	}
	ko := verdictSay("ko")
	if got := ko("inhibited|%s by %s", "40%", "Watchdog"); got != "40%, 억제한 알림: Watchdog" {
		t.Errorf("inhibited, in Korean: %q", got)
	}
	if got := ko("held|%s from %s", "1m", "+30s"); got != "1m +30s부터" {
		t.Errorf("held, in Korean: %q", got)
	}
	missing.Lock()
	for k := range missing.m {
		t.Errorf("no translation: %q", k)
	}
	missing.Unlock()
	// The plain words aren't translated for one use: a text of serve's own
	// with them gets its own.
	for _, lang := range []string{"ko", "ja", "es"} {
		for _, k := range []string{"%s by %s", "%s from %s"} {
			if _, ok := catalogs[lang][k]; ok {
				t.Errorf("%s keeps %q, which serve doesn't say", lang, k)
			}
		}
	}
	// And a text with a "|" of its own isn't cut.
	if got := en("a|b %d", 1); got != "a|b 1" {
		t.Errorf("a text with a bar: %q", got)
	}
}
