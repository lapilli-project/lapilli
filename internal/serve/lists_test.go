package serve

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// Lists read at a glance, and an incident that says what to change
// (docs/design/lists.md).

// The rules list's heading, by what it finds: a rule that can't be judged is
// never said to be fine.
func TestRulesFinding(t *testing.T) {
	parallel(t)
	noisy := ruleRow{ruleLine: ruleLine{Noisy: true, Firings: 20}}
	fine := ruleRow{ruleLine: ruleLine{Firings: 3}}
	unjudged := ruleRow{ruleLine: ruleLine{Firings: 3, Unjudged: 3}}
	for _, c := range []struct {
		rows               []ruleRow
		noRecord, teamless bool
		kind, say          string
	}{
		{[]ruleRow{noisy, noisy, fine}, false, false, "warn", `<span class="mark">2</span> of 3 rules <span class="mark">are noisy</span>`},
		{[]ruleRow{noisy, fine}, false, false, "warn", `<span class="mark">1</span> of 2 rules <span class="mark">is noisy</span>`},
		{[]ruleRow{noisy}, false, false, "warn", `<span class="mark">The one rule is noisy</span>`},
		{[]ruleRow{fine, fine}, false, false, "ok", `<span class="mark">No rule is noisy</span>`},
		{[]ruleRow{fine, unjudged}, false, false, "unknown", `No rule is noisy, but <span class="mark">1 rule wasn&#39;t judged in full</span>`},
		{[]ruleRow{unjudged, unjudged}, false, false, "unknown", `No rule is noisy, but <span class="mark">2 rules weren&#39;t judged in full</span>`},
		{[]ruleRow{fine}, true, false, "unknown", `The precision of the rules <span class="mark">isn&#39;t known</span>`},
		{nil, false, true, "unknown", `The precision of the rules <span class="mark">isn&#39;t known</span>`},
	} {
		if got := rulesFinding("en", c.rows, c.noRecord, c.teamless); got.Kind != c.kind || string(got.Text) != c.say {
			t.Errorf("%d rows: %s %q, want %s %q", len(c.rows), got.Kind, got.Text, c.kind, c.say)
		}
	}
}

// The incidents list's heading: missed before noisy, and ok only with every
// incident judged and none missed.
func TestIncidentsFinding(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		j       summaryIncidents
		unowned int
		kind    string
		say     string
	}{
		{summaryIncidents{}, 0, "", ""},
		{summaryIncidents{Total: 4, Missed: 1, NoisyOnly: 2}, 0, "bad", "1"},
		{summaryIncidents{Total: 4, Missed: 2}, 0, "bad", "2"},
		{summaryIncidents{Total: 1, Missed: 1}, 0, "bad", "The one incident"},
		{summaryIncidents{Total: 4, NoisyOnly: 1}, 0, "warn", "noisy rules"},
		{summaryIncidents{Total: 4, Unreplayed: 1}, 0, "unknown", "judged"},
		{summaryIncidents{Total: 4}, 1, "unknown", "this team"},
		{summaryIncidents{Total: 4}, 0, "ok", "No incident was missed"},
	} {
		got := incidentsFinding("en", c.j, c.unowned)
		if got.Kind != c.kind || !strings.Contains(string(got.Text), c.say) {
			t.Errorf("%+v: %s %q, want %s with %q", c.j, got.Kind, got.Text, c.kind, c.say)
		}
	}
}

// With no order chosen the list is grouped by state, the groups made before
// the list is cut into pages; a column's order makes one panel of it.
func TestRuleGroups(t *testing.T) {
	parallel(t)
	s := stressServer(t)
	last := -1
	for _, q := range []string{"", "page=2", "page=12"} {
		v := rulesFor(t, s, q)
		var n int
		for _, g := range v.Groups {
			if stateRank(g.Perf) < last {
				t.Errorf("?%s: %s after a later state", q, g.Perf)
			}
			last = stateRank(g.Perf)
			n += len(g.Rows)
			if g.Count < len(g.Rows) || g.Name == "" || g.Sign == "" {
				t.Errorf("?%s: group %+v of %d rows", q, g.Perf, len(g.Rows))
			}
		}
		if n != len(v.Rows) {
			t.Errorf("?%s: %d rows in groups, %d shown", q, n, len(v.Rows))
		}
	}
	v := rulesFor(t, s, "sort=name")
	if len(v.Groups) != 1 || v.Groups[0].Perf != "" || v.Rows[0].NoPerf {
		t.Errorf("by name: %d groups", len(v.Groups))
	}
	_, body, _ := get(t, s.Handler(), "/rules?sort=name")
	// The rules that didn't fire are still the last group, under their own.
	if strings.Count(body, `class="group-head`) != strings.Count(body, `id="g-quiet"`) || !strings.Contains(body, `class="badge perf-`) {
		t.Error("in a column's order: a group's heading, or no state under a name")
	}
}

// A list picked by a link over it says so there alone: no chip, no count and
// no "Clear all" of it. Noisy's, whose heading is of the noisy rules, has
// what noisy means under that heading, and its group's name for a screen
// reader alone; another's keeps its group's heading, as the page's is still
// of the noisy ones. Two picked, which no link says, are chips.
func TestRulesPickedByALink(t *testing.T) {
	parallel(t)
	s := facetServer(t)
	page := func(q string) string {
		t.Helper()
		code, body, _ := get(t, s.Handler(), "/rules?"+q)
		if code != 200 {
			t.Fatalf("?%s: %d", q, code)
		}
		return body
	}
	const means, chipOf, heading = "They fire, and hardly any of it is an incident", "</span>Performance: ", `class="group-head`
	for _, c := range []struct {
		q                    string
		lede, head, row, own bool // under the heading; a group's; the filter row; a chip of the link's
		clear                bool // "Clear all"
	}{
		{"perf=noisy", true, false, false, false, false},
		{"perf=noisy&weeks=12", true, false, false, false, false},
		{"perf=noisy&sort=name", true, false, true, false, false},
		{"perf=noisy&severity=critical", true, false, true, false, true},
		{"perf=nothing", false, true, false, false, false},
		{"perf=nothing&team=payments", false, true, true, false, false},
		{"perf=noisy&perf=nothing", false, true, true, true, true},
		{"", false, true, true, false, false},
	} {
		body := page(c.q)
		if got := strings.Contains(body, `<p class="lede">`+means); got != c.lede {
			t.Errorf("?%s: what noisy means under the heading %v, want %v", c.q, got, c.lede)
		}
		if got := strings.Contains(body, heading); got != c.head {
			t.Errorf("?%s: a group's heading %v, want %v", c.q, got, c.head)
		}
		if got := strings.Contains(body, `class="filter-row"`); got != c.row {
			t.Errorf("?%s: the filter row %v, want %v", c.q, got, c.row)
		}
		if got := strings.Contains(body, ">Clear all<"); got != c.clear {
			t.Errorf("?%s: Clear all %v, want %v", c.q, got, c.clear)
		}
		if got := strings.Contains(body, chipOf); got != c.own {
			t.Errorf("?%s: a chip of the link's %v, want %v", c.q, got, c.own)
		}
	}
	// "all" says how many there are, which the count beside the chips did.
	v := rulesFor(t, s, "perf=nothing")
	if want := fmt.Sprintf(`<a href="/rules">all <span class="quiet">%d</span></a>`, v.Total); !strings.Contains(page("perf=nothing"), want) {
		t.Errorf("no %s", want)
	}
	if body := page("perf=noisy"); !strings.Contains(body, `<h2 id="g-noisy" class="vh">Noisy</h2>`) || !strings.Contains(body, `aria-labelledby="g-noisy"`) {
		t.Error("the noisy group has no name for a screen reader")
	}
}

// "More columns" keeps the filters and the order, and every link from the
// page keeps the columns.
func TestRulesColumns(t *testing.T) {
	parallel(t)
	s := facetServer(t)
	lean := rulesFor(t, s, "weeks=4&perf=nothing")
	if lean.AllCols || lean.ColsHref != "/rules?cols=all&perf=nothing&weeks=4" {
		t.Errorf("lean: %v %q", lean.AllCols, lean.ColsHref)
	}
	all := rulesFor(t, s, "cols=all&weeks=4&perf=nothing")
	if !all.AllCols || all.ColsHref != "/rules?perf=nothing&weeks=4" || all.Shown != lean.Shown {
		t.Errorf("all: %v %q, %d of %d", all.AllCols, all.ColsHref, all.Shown, lean.Shown)
	}
	if !strings.Contains(all.Heads["fired"].Href, "cols=all") || !slices.Contains(all.Hidden, field{"cols", "all"}) || !strings.Contains(all.Clear, "cols=all") {
		t.Errorf("the columns are lost: %q %+v %q", all.Heads["fired"].Href, all.Hidden, all.Clear)
	}
	// An order by a column the lean list lacks shows it, and giving the
	// columns up gives the order up.
	by := rulesFor(t, s, "weeks=4&sort=refired")
	if !by.AllCols || strings.Contains(by.ColsHref, "sort=") {
		t.Errorf("sort=refired: %v %q", by.AllCols, by.ColsHref)
	}
	_, body, _ := get(t, s.Handler(), "/rules?weeks=4")
	if strings.Contains(body, "sort=refired") || strings.Contains(body, `class="name team"`) {
		t.Error("the lean list has the other columns")
	}
}

// The incidents list has them under the week each started in, the latest
// first, each week saying how many it has and how many of them were missed.
func TestIncidentsByWeek(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	v := viewOf(t, s, "incidents", "/incidents?weeks=12", s.incidentsList).(incidentsView)
	if len(v.Rows) != len(v.Lines) || v.Finding.Kind != "bad" {
		t.Fatalf("%d rows of %d, %s", len(v.Rows), len(v.Lines), v.Finding.Kind)
	}
	if !slices.IsSortedFunc(v.Rows, func(a, b incidentRow) int { return b.Start.Compare(a.Start) }) {
		t.Error("the rows aren't the latest first")
	}
	n := 0
	for _, w := range v.ByWeek {
		missed := 0
		for _, r := range w.Rows {
			// A row's place is its own, for the copy a phone draws.
			if r.I != n {
				t.Errorf("%s: place %d, want %d", r.ID, r.I, n)
			}
			n++
			if monday := s.l.Midnight(ledger.Week(s.l.Day(r.Start))).In(s.cfg.Loc).Format("2006-01-02"); monday != w.Date {
				t.Errorf("%s under the week of %s, it started in that of %s", r.ID, w.Date, monday)
			}
			if r.Status == "missed" {
				missed++
			}
		}
		if w.N != len(w.Rows) || w.Missed != missed {
			t.Errorf("the week of %s says %d, %d missed; it has %d, %d", w.Date, w.N, w.Missed, len(w.Rows), missed)
		}
	}
	if n != len(v.Rows) || len(v.ByWeek) < 2 {
		t.Errorf("%d rows in %d weeks, of %d", n, len(v.ByWeek), len(v.Rows))
	}
	_, body, _ := get(t, s.Handler(), "/incidents?weeks=12")
	if strings.Count(body, `class="week-row"`) != len(v.ByWeek) || !strings.Contains(body, " missed</span>") {
		t.Error("the page lacks its weeks' rows")
	}
	// A missed one's line says the change that would have caught it first,
	// before its id.
	i := slices.IndexFunc(v.Rows, func(r incidentRow) bool { return r.Change != "" })
	if i < 0 || !regexp.MustCompile(`<p class="would"><a [^>]*><bdi>[^<]+</bdi></a>: [^<]+</p><div class="sub">`+v.Rows[i].ID+", ").MatchString(body) {
		t.Error("a missed one's change isn't first on its line")
	}
	// The legend has what the timelines draw, and no more.
	drawn := []incidentRow{{incidentLine: incidentLine{Status: "caught"}, Alert: &cellBar{}}}
	if got := incidentKey("en", drawn); !slices.Equal(got, []boardKey{{"span", "the incident"}, {"run caught", "the first alert"}}) {
		t.Errorf("legend of one catch: %+v", got)
	}
	if got := incidentKey("en", nil); got != nil {
		t.Errorf("legend of no rows: %+v", got)
	}
	// The list the API and MCP read is as it was: the latest first.
	api := viewOf(t, s, "incidents", "/incidents?weeks=12", s.incidentsPage).(incidentsView)
	if api.Rows != nil || !slices.IsSortedFunc(api.Lines, func(a, b incidentLine) int { return b.Start.Compare(a.Start) }) {
		t.Error("incidentsPage is reordered")
	}
}

// A row's bars are on its own scale: the incident from a quarter to nine
// tenths, a dashed bar only as long as the condition held, and none with no
// stretch to draw; with no end written down, no right edge.
func TestIncidentRowBars(t *testing.T) {
	parallel(t)
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	line := func(nm *verdict.NearMiss, end time.Time) incidentRow {
		l := incidentLine{Incident: ledger.Incident{Incident: incident.Incident{ID: "I", Start: at, End: end}}, Status: "missed", near: nm}
		return incidentRows("en", []incidentLine{l}, nil, time.Hour)[0]
	}
	held := line(&verdict.NearMiss{From: 6 * time.Minute, Held: 12 * time.Minute, NewFor: 10 * time.Minute, Delay: 16 * time.Minute}, at.Add(time.Hour))
	if held.Span != (cellBar{25, 65}) || held.Held == nil || *held.Held != (cellBar{31.5, 13}) || held.Alert != nil || held.Change != `with "for" 10m it would have fired 16m after` {
		t.Errorf("held: %+v %+v, %q", held.Span, held.Held, held.Change)
	}
	if late := line(&verdict.NearMiss{Late: true, NewFor: time.Minute}, at.Add(time.Hour)); late.Held != nil {
		t.Errorf("no stretch held: %+v", late.Held)
	}
	if open := line(nil, time.Time{}); open.Span.X+open.Span.W != 100 || open.Long != "" {
		t.Errorf("no end: %+v %q", open.Span, open.Long)
	}
}

// The incident page's one card, by the incident's state.
func TestIncidentCard(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := demoServer(t)
	h := s.Handler()
	v := viewOf(t, s, "incidents", "/incidents?weeks=12", s.incidentsList).(incidentsView)
	seen := map[string]bool{}
	for _, row := range v.Rows {
		_, body, _ := get(t, h, "/incidents/"+row.ID)
		card := regexp.MustCompile(`(?s)<section class="card verdict k-(\w+)".*?</h2>`).FindString(body)
		var want []string
		switch {
		case row.Status == "missed" && row.Nearly != "":
			want = []string{"k-bad", "Why it was missed, and what to change"}
		case row.Status == "missed":
			want = []string{"k-bad", "Why it was missed<"}
		case row.Status == "caught" && row.Barely:
			want = []string{"k-warn", "Caught barely"}
		case row.Status == "caught":
			want = []string{"k-ok", ">Caught<"}
		case row.Status == "noisy":
			want = []string{"k-warn", "Caught only by noisy rules"}
		default:
			want = []string{"k-unknown", "Not judged"}
		}
		for _, w := range want {
			if !strings.Contains(card+"<", w) {
				t.Errorf("%s (%s): the card lacks %q: %s", row.ID, row.Status, w, card)
			}
		}
		for _, id := range []string{`id="timeline"`, `class="panel folds"`} {
			if !strings.Contains(body, id) {
				t.Errorf("%s: no %s", row.ID, id)
			}
		}
		seen[row.Status] = true
	}
	for _, st := range []string{"missed", "caught", "noisy"} {
		if !seen[st] {
			t.Errorf("the demo has no %s incident", st)
		}
	}

	// The near miss, in full: two firings that week, five with the change,
	// four of them for nothing.
	_, body, _ := get(t, h, "/incidents/INC-110")
	for _, want := range []string{"with the change: </span>5<", "4 of those 5 would catch nothing", "<button>Propose it", `id="backtest"`} {
		if !strings.Contains(body, want) {
			t.Errorf("INC-110: no %q", want)
		}
	}
	if keep, fresh := strings.Count(body, `<i class="keep"`), strings.Count(body, `<i class="new"`); keep != 2 || fresh != 3 {
		t.Errorf("INC-110: %d stones kept, %d new", keep, fresh)
	}
	// A comment just saved is shown, its fold open.
	_, body, _ = get(t, h, "/incidents/INC-110?saved=comment")
	if !regexp.MustCompile(`<details class="fold" open><summary>\d+ comments?</summary>`).MatchString(body) {
		t.Error("a saved comment's fold is closed")
	}

	// The week's firings with the change not worked out: said, not guessed.
	in, err := s.l.IncidentByID(ctx, "INC-110")
	if err != nil {
		t.Fatal(err)
	}
	week := s.l.Midnight(ledger.Week(s.l.Day(in.Start)))
	if err := s.l.ReplaceResult(ctx, "near_misses", now, week, week.Add(7*24*time.Hour), []verdict.NearMiss{{Incident: in.ID, Rule: "SearchErrors",
		Labels: map[string]string{"service": "search"}, From: 2 * time.Minute, Held: 4 * time.Minute, For: 5 * time.Minute, NewFor: 3 * time.Minute, Delay: 5 * time.Minute}}); err != nil {
		t.Fatal(err)
	}
	_, body, _ = get(t, h, "/incidents/INC-110")
	if !strings.Contains(body, "how many more firings it would bring isn&#39;t known") || strings.Contains(body, `class="heap"`) || strings.Contains(body, "Firings that week") {
		t.Error("with nothing worked out about the week, the card says numbers")
	}
}

// A span of one hour draws no chart; more hours do.
func TestOneHourNoChart(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	s.cfg.Loc = time.UTC
	h := s.Handler()
	_, one, _ := get(t, h, "/firings?from=2026-11-01T06:00&to=2026-11-01T07:00")
	_, two, _ := get(t, h, "/firings?from=2026-11-01T06:00&to=2026-11-01T08:00")
	if strings.Contains(one, `class="strip by-hour"`) || !strings.Contains(two, `class="strip by-hour"`) {
		t.Errorf("one hour %v, two %v", strings.Contains(one, "by-hour"), strings.Contains(two, "by-hour"))
	}
}

// The look of a table is off its markup (docs/design/lists.md, "Every
// table"): each one is the child of a .scroll or a .panel, so that none is
// left bare on the page.
func TestTablesInTheirBox(t *testing.T) {
	parallel(t)
	list, err := files.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	boxed := regexp.MustCompile(`<div class="(?:[^"]* )?(?:scroll|panel)(?:[ {][^>]*)?"[^>]*>\s*$`)
	var n int
	for _, f := range list {
		b, err := files.ReadFile("templates/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, at := range regexp.MustCompile(`<table\b`).FindAllStringIndex(src, -1) {
			n++
			if before := src[:at[0]]; !boxed.MatchString(before) {
				t.Errorf("%s:%d: a table in no .scroll or .panel", f.Name(), 1+strings.Count(before, "\n"))
			}
		}
	}
	if n < 60 {
		t.Errorf("%d tables found", n)
	}
}
