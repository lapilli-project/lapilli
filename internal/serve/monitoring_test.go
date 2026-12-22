package serve

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The monitoring pages after the design review (docs/design/ui.md, "The
// monitoring pages after the design review").

func TestSparklineStartsAtZero(t *testing.T) {
	// 5 then 7 isn't a doubling: 5 sits at five sevenths of the way up.
	path, _, _, ok := sparkline([]float64{5, 7}, []bool{true, true})
	if !ok || !strings.HasPrefix(path, "M2.0 7.7 ") {
		t.Errorf("%q", path)
	}
	// All zero: drawn along the foot, not in the middle.
	path, _, y, _ := sparkline([]float64{0, 0}, []bool{true, true})
	if y != sparkH-2 {
		t.Errorf("zero is drawn at %v: %q", y, path)
	}
}

func TestPrecisionChartReachesTheNoisyLine(t *testing.T) {
	loc := time.UTC
	ws := []*weekView{{Start: now.AddDate(0, 0, -14), Firings: 100, White: 3, Days: 7}, {Start: now.AddDate(0, 0, -7), Firings: 100, White: 2, Days: 7},
		{Start: now, Firings: 10, White: 1, Current: true, Days: 3}}
	c := precisionChart("en", ws, loc, 0.2)
	if !c.HasNoisy || c.NoisyLabel != "noisy line, 20%" {
		t.Fatalf("%+v", c)
	}
	if last := c.Ticks[len(c.Ticks)-1]; last.Label != "20%" || last.Y > c.NoisyY+0.01 {
		t.Errorf("the axis stops short of the line: %+v, line at %v", c.Ticks, c.NoisyY)
	}
	// The label is on the last whole week, the week going on is apart.
	if c.EndLabel != "2%" || c.PartialPoint == nil || c.Partial == "" || len(c.Points) != 2 || c.Days != 3 {
		t.Errorf("%+v", c)
	}
}

func TestStackedChartDrawsTheWeekGoingOnApart(t *testing.T) {
	ws := []*weekView{{Start: now.AddDate(0, 0, -7), Firings: 4, White: 1, Black: 3, Days: 7}, {Start: now, Firings: 2, White: 1, Black: 1, Current: true, Days: 2}}
	c := incidentsChart("en", []*weekView{{Start: ws[0].Start, Caught: 1, Days: 7}, {Start: ws[1].Start, Missed: 1, Current: true, Days: 2}}, time.UTC)
	if c.Days != 2 || strings.Contains(c.Columns[0].Segments[0].Class, "partial") || c.Columns[1].Segments[0].Class != "bad partial" {
		t.Errorf("%+v", c)
	}
	// Caught is the one blue of every chart.
	if c.Columns[0].Segments[0].Class != "caught" {
		t.Errorf("caught is %q", c.Columns[0].Segments[0].Class)
	}
	st := stonesChart("en", ws, time.UTC, false)
	if st.Columns[1].Segments[0].Class != "caught partial" {
		t.Errorf("%+v", st.Columns[1])
	}
}

func TestWbrBreaksBetweenWords(t *testing.T) {
	for in, want := range map[string]string{"CheckoutLatencyP99": "Checkout<wbr>Latency<wbr>P99", "a_b": "a_<wbr>b", "APIGateway5xx": "API<wbr>Gateway5xx", "S05Rule019LatencyHigh": "S05<wbr>Rule019<wbr>Latency<wbr>High", "<b>X": "&lt;b&gt;X"} {
		if got := string(wbr(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestOverviewOrderAndTable(t *testing.T) {
	s := demoServer(t)
	_, body, _ := get(t, s.Handler(), "/")
	at := -1
	// The status leads under its sentence, then what to fix first, the
	// board, and the rest behind disclosures (docs/design/fix-first.md).
	for _, x := range []string{`<h1 class="say k-`, `<h2 class="part" id="week">Week of `, `class="tier tier-first"`, `id="look-h"`, `class="board-card"`,
		`class="headline"`, `class="tier tier-rest"`, `class="health quiet"`, `>Where the noise is</h2>`,
		`id="trend"`, `id="by-week"`, "<h2>Open tasks</h2>", "<h2>Outcomes</h2>"} {
		i := strings.Index(body, x)
		if i < at || i < 0 {
			t.Fatalf("%q is out of its place (%d after %d)", x, i, at)
		}
		at = i
	}
	// The weeks' table is folded, closed, under its heading, said how many weeks it has.
	if !regexp.MustCompile(`<h2 id="by-week">By week</h2>\s*<details class="weeks-fold"><summary>Show the \d+ weeks as a table</summary>\s*<div class="scroll" tabindex="0" role="region" aria-labelledby="by-week"><table class="weeks">`).MatchString(body) || strings.Contains(body, `<details class="weeks-fold" open`) {
		t.Error("the weeks' table isn't a closed fold under its heading")
	}
	for _, x := range []string{"quiet-button\">Make it a task"} {
		if strings.Contains(cutOf(body, `<table class="look-table"`, "</table>"), x) {
			t.Errorf("Make it a task is still a boxed button: %s", x)
		}
	}
	for _, x := range []string{">What</th>", ">Why</th>", ">Suggested action</th>", ">Task</th>", "backtest ", "4 weeks"} {
		if !strings.Contains(body, x) {
			t.Errorf("What to look at lacks %q", x)
		}
	}
	if strings.Contains(body, "✗") || strings.Contains(body, `class="key good"`) {
		t.Error("missed isn't ✕ everywhere, or caught isn't one colour")
	}
	if !strings.Contains(body, `class="key partial"`) || !strings.Contains(body, `class="noisy-label"`) || !strings.Contains(body, `class="hc h0 partial hp-col"`) && !strings.Contains(body, "partial hp-col") {
		t.Error("the week going on, or the noisy line, isn't drawn")
	}
}

func TestSetUpCard(t *testing.T) {
	s, _ := firstUseServer(t)
	_, body, _ := get(t, s.Handler(), "/")
	// Its incidents are there, so that step is done and not said.
	if !strings.Contains(body, `id="setup-h"`) || !strings.Contains(body, "Make them") || !strings.Contains(body, "The weekly digest goes nowhere.") || strings.Contains(body, "Incidents: connect a source") {
		t.Error("a new deployment's set-up card is wrong")
	}
	d := demoServer(t)
	_, body, _ = get(t, d.Handler(), "/")
	if strings.Contains(body, "Incidents: connect a source") || strings.Contains(body, "Make them") {
		t.Error("a step that is done is still said")
	}
}

func TestRuleTabsHoldTheNumbersOnce(t *testing.T) {
	s := demoServer(t)
	h := s.Handler()
	_, sum, _ := get(t, h, "/rules/CheckoutLatencyP99")
	// Four weeks: the notifications, kept since a day in them, are counted
	// (over twelve, they cover under half, and are a dash).
	_, fir, _ := get(t, h, "/rules/CheckoutLatencyP99?tab=firings&weeks=4")
	if !strings.Contains(sum, `<dl class="panel">`) || !strings.Contains(sum, `class="strip"`) || !strings.Contains(sum, "What it is") || strings.Contains(sum, `class="statbar"`) {
		t.Error("the summary lacks its panel, strip or expression, or has the stat bar")
	}
	if strings.Contains(fir, `<dl class="panel">`) || strings.Contains(fir, `class="strip"`) || !strings.Contains(fir, `class="statbar"`) {
		t.Error("the firings tab has the summary's panel, or no stat bar")
	}
	if strings.Index(sum, `<nav class="ruletabs"`) > strings.Index(sum, `<dl class="panel">`) {
		t.Error("the tabs aren't over the panel")
	}
	for _, x := range []string{"Expectation broken", "under the noisy line", "by its name&#39;s pattern", "Notifications while asleep", "Firings while asleep"} {
		if !strings.Contains(sum+fir, x) {
			t.Errorf("no %q", x)
		}
	}
	// A noisy rule's precision isn't "better" for rising.
	if strings.Contains(sum, `class="delta better`) && strings.Contains(sum, "under the noisy line") {
		t.Error("a rise to a level under the noisy line is called better")
	}
	// The one filled action is the first card's; "Propose a change" is
	// outlined behind it.
	if n, p := strings.Count(sum, `class="button"`), strings.Count(sum, `<button>Propose it</button>`); n != 0 || p != 1 {
		t.Errorf("%d filled links and %d filled proposals in the summary", n, p)
	}
}

func TestIncidentPageVerdictAndAxis(t *testing.T) {
	s := demoServer(t)
	h := s.Handler()
	_, body, _ := get(t, h, "/incidents/INC-109")
	for _, x := range []string{`class="badge `, "caught</span>", `class="tl-axis"`, "starts 04:20", "ends 05:00", "04:30"} {
		if !strings.Contains(body, x) {
			t.Errorf("INC-109 lacks %q", x)
		}
	}
	_, list, _ := get(t, h, "/incidents")
	if strings.Contains(list, ">Lead</th>") || strings.Contains(list, "Of the ") && strings.Contains(list, " judged against:") {
		t.Error("the list repeats the lead, or the counts")
	}
	if !strings.Contains(list, `</b><div class="sub"><a href="/rules/`) {
		t.Error("the rule that caught it isn't a link")
	}
}

// With no marked window, the form is open under the empty state: one
// "Add a marked window", not a link and a fold.
func TestMarkedEmptyIsFoldedBehindItsAction(t *testing.T) {
	s := demoServer(t)
	h := s.Handler()
	code, body, _ := get(t, h, "/marked")
	if code != http.StatusOK || !strings.Contains(body, "empty-first") || strings.Contains(body, "/marked?add=1#add") || !strings.Contains(body, `<details id="add" class="add" open>`) || strings.Count(body, ">Add a marked window<") != 1 {
		t.Errorf("%d: the empty state, or its one open form, is wrong", code)
	}
	if _, body, _ = get(t, h, "/marked?add=1"); !strings.Contains(body, `<details id="add" class="add" open>`) {
		t.Error("add=1 doesn't open the form")
	}
}

func TestFiringsHoursHaveAScale(t *testing.T) {
	s := demoServer(t)
	_, body, _ := get(t, s.Handler(), "/firings?day=2026-11-03")
	for _, x := range []string{`class="scale"`, "How it works", "<wbr>"} {
		if !strings.Contains(body, x) {
			t.Errorf("no %q", x)
		}
	}
}
