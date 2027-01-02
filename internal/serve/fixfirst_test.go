package serve

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The overview says first whether all is well, then what to fix first
// (docs/design/fix-first.md).

func TestStatusStates(t *testing.T) {
	// Judged, all caught, nothing noisy.
	fine := weekView{Kept: true}
	with := func(f func(*weekView)) *weekView {
		w := fine
		w.Start = now
		f(&w)
		return &w
	}
	for _, c := range []struct {
		name  string
		w     *weekView
		board int
		want  string
	}{
		{"none missed", with(func(*weekView) {}), 0, stateOK},
		{"only noisy rules caught one", with(func(w *weekView) { w.NoisyOnly = 1 }), 0, stateWarn},
		{"one missed in the week", with(func(w *weekView) { w.Missed = 1 }), 0, stateBad},
		{"one missed in the board's days", with(func(*weekView) {}), 1, stateBad},
		{"missed, and no record", with(func(w *weekView) { w.Missed, w.NoRecord = 1, true }), 0, stateBad},
		{"no record", with(func(w *weekView) { w.NoRecord = true }), 0, stateUnknown},
		{"not backtested", with(func(w *weekView) { w.NotReplayed = true }), 0, stateUnknown},
		{"some not backtested", with(func(w *weekView) { w.Unreplayed = 1 }), 0, stateUnknown},
		{"no record kept", with(func(w *weekView) { w.Kept = false }), 0, stateUnknown},
	} {
		if got := missedState(c.w, c.board); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for n, want := range map[int]string{0: stateOK, 2: stateWarn} {
		if got := countState(n, true); got != want {
			t.Errorf("count %d: %q", n, got)
		}
		if got := countState(n, false); got != stateUnknown {
			t.Errorf("unknown count %d: %q", n, got)
		}
	}
	if got := precisionState(&weekView{}, 0.5); got != stateUnknown {
		t.Errorf("no precision: %q", got)
	}
	run := &ledger.Run{}
	for _, c := range []struct {
		name string
		h    backtestHealth
		want string
	}{
		{"no run", backtestHealth{}, stateUnknown},
		{"read every rule", backtestHealth{Run: run, Of: 4}, stateOK},
		{"some not", backtestHealth{Run: run, Failed: 1, Of: 4}, stateWarn},
		{"behind", backtestHealth{Run: run, Behind: true}, stateWarn},
		{"held", backtestHealth{Run: &ledger.Run{Kind: "held"}}, stateWarn},
		{"all failed", backtestHealth{Run: run, Failed: 4, Of: 4}, stateBad},
		{"failed run", backtestHealth{Run: &ledger.Run{Error: "boom"}}, stateBad},
		{"none backtested", backtestHealth{Run: run, None: true}, stateBad},
	} {
		if got := c.h.state(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	cards := func(states ...string) []statusCard {
		var out []statusCard
		for _, x := range states {
			out = append(out, statusCard{State: x})
		}
		return out
	}
	for _, c := range []struct {
		cards      []statusCard
		bad        []string
		say, state string
	}{
		{cards(stateOK, stateOK, stateOK, stateOK, stateOK), nil, "All is well", stateOK},
		// Time to catch has no state, and isn't counted.
		{cards(stateOK, stateWarn, stateOK, "", stateWarn), nil, "2 of 4 to look at", stateWarn},
		{cards(stateOK, stateUnknown, stateOK), nil, "Not all is known", stateUnknown},
		{cards(stateUnknown, stateWarn), nil, "1 of 2 to look at", stateWarn},
		{cards(stateBad, stateWarn), []string{"1 incident missed"}, "1 incident missed", stateBad},
	} {
		if say, state := statusSay("en", c.cards, c.bad); say != c.say || state != c.state {
			t.Errorf("%v: %q %q, want %q %q", c.cards, say, state, c.say, c.state)
		}
	}
}

// Whatever the week's tiles say, the sentence doesn't say all is well over
// what is missed, late, failed, or known only in part.
func TestNotAllIsWell(t *testing.T) {
	s := demoServer(t)
	good := weekView{Kept: true, Start: now.AddDate(0, 0, -7), Firings: 4, White: 4}
	tiles := []tile{{key: "Incidents missed"}, {key: "Precision"}, {key: "Noisy rules"}, {key: "Woken for nothing"}}
	ran := &ledger.Run{ID: 7, Kind: "hourly", Finished: now}
	say := func(w weekView, change func(*dashboard)) string {
		v := dashboard{TilesFirst: tiles, Run: ran, health: ran, Cursor: now}
		change(&v)
		return s.statusOf("en", &v, &w, nil, verdict.Options{}, false).Say
	}
	if got := say(good, func(*dashboard) {}); got != "All is well" {
		t.Fatalf("the good week: %q", got)
	}
	noRecord := good
	noRecord.NoRecord = true
	digest := &ledger.Run{ID: 8, Kind: "digest", Finished: now}
	for name, got := range map[string]string{
		"missed on the board":           say(good, func(v *dashboard) { v.Board = &boardView{MissedAt: []time.Time{now}} }),
		"failed run":                    say(good, func(v *dashboard) { v.health = &ledger.Run{ID: 7, Kind: "hourly", Finished: now, Error: "boom"} }),
		"behind":                        say(good, func(v *dashboard) { v.Backlog = true }),
		"no run":                        say(good, func(v *dashboard) { v.Run, v.health = nil, nil }),
		"no record":                     say(noRecord, func(*dashboard) {}),
		"part of the week backtested":   say(good, func(v *dashboard) { v.Replay = "part" }),
		"the week not read to its end":  say(good, func(v *dashboard) { v.Cursor = good.Start.AddDate(0, 0, 6) }),
		"a team with no rule":           say(good, func(v *dashboard) { v.TeamNoRules = true }),
		"missed, and no team's":         say(good, func(v *dashboard) { v.unownedLately = true }),
		"failed before a digest":        say(good, func(v *dashboard) { v.Run = digest; v.health = &ledger.Run{ID: 7, Kind: "hourly", Error: "boom"} }),
		"a digest failed after the run": say(good, func(v *dashboard) { v.Run = &ledger.Run{ID: 8, Kind: "digest", Error: "boom"} }),
	} {
		if got == "All is well" {
			t.Errorf("%s: said all is well", name)
		}
	}
	runs := []ledger.Run{{ID: 9, Kind: "digest"}, {ID: 8, Kind: "review"}, {ID: 7, Kind: "hourly", Error: "boom"}, {ID: 6, Kind: "hourly"}}
	if h := backtestRun(runs); h == nil || h.ID != 7 {
		t.Errorf("the run the card speaks of: %+v", h)
	}
	if h := backtestRun(runs[:2]); h != nil {
		t.Errorf("no run backtests, and the card speaks of %+v", h)
	}
}

// A keep_firing_for heads the line that calls its rule noisy, not an
// expectation broken; and a team's editor may propose for their team's rule.
func TestFixCardLeads(t *testing.T) {
	keep := &verdict.Suggestion{Rule: "CheckoutSlow", NewKeepFiringFor: 15 * time.Minute}
	keep.Before.Firings, keep.After.Firings = 10, 3
	broken := action{Rule: "CheckoutSlow", Kind: "tune", Expect: "firings", Reason: "fired 9 times, held to at most 2", Do: "tune the rule, or what it is held to"}
	if c := fixCardOf(lookItem{Lines: []action{broken}}, keep, ""); c.Test != nil || c.Lead.Do != broken.Do {
		t.Errorf("an expectation is headed by the keep_firing_for: %+v", c)
	}
	noisy := action{Rule: "CheckoutSlow", Kind: "tune", Count: 10, Noisy: true}
	if c := fixCardOf(lookItem{Lines: []action{broken, noisy}}, keep, ""); c.Test == nil || !c.Test.Keep || len(c.Others) != 1 || c.Others[0].Expect == "" {
		t.Errorf("the noisy line should lead, the expectation under it: %+v", c)
	}
	x := &verdict.Suggestion{Rule: "CheckoutSlow", For: time.Minute, NewFor: 10 * time.Minute, Incidents: 1}
	c := fixCardOf(lookItem{Lines: []action{{Rule: "CheckoutSlow", Kind: "tune", Longer: x}}}, nil, "")
	c.TeamPropose = true
	p := page{}
	p.Status.ReadOnly = true
	for _, h := range []string{card(t, fixDraw{P: p, C: c}), sheetRow(t, fixDraw{P: p, C: c})} {
		if !strings.Contains(h, `action="/proposals"`) || strings.Contains(h, "fix-propose-why") {
			t.Errorf("a team's editor:\n%s", h)
		}
	}
}

// card is the card drawn on its rule's page, the backtest's numbers said
// as ruleCard says them, with its week's dates.
func card(t *testing.T, d fixDraw) string {
	t.Helper()
	d.OnRule = true
	if d.P.View == nil {
		d.P.View = &ruleView{Sheet: &sheetView{}}
	}
	if d.C.Week == nil {
		d.C.Week = &sheetWeek{Numbers: d.C.Test != nil}
	}
	if d.C.Test != nil {
		d.C.Say, d.C.TestSpan, d.C.TestHref = changeSays("en", *d.C.Test), d.C.Test.Span, "/firings"
	}
	return drawn(t, "rulecard", d)
}

// sheetRow is the card as its row of the overview's sheet, the backtest's
// numbers said, as with no track of the change.
func sheetRow(t *testing.T, d fixDraw) string {
	t.Helper()
	d.C.Week = &sheetWeek{Numbers: d.C.Test != nil}
	if d.P.View == nil {
		d.P.View = dashboard{Sheet: &sheetView{}}
	}
	return drawn(t, "sheetrow", d)
}

func drawn(t *testing.T, name string, d fixDraw) string {
	t.Helper()
	var b bytes.Buffer
	if err := pagesIn["en"].ExecuteTemplate(&b, name, d); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestFixCardOfASuggestion(t *testing.T) {
	sugg := func(incidents int, later time.Duration, before, after int) *verdict.Suggestion {
		x := &verdict.Suggestion{Rule: "CheckoutSlow", For: time.Minute, NewFor: 10 * time.Minute, Incidents: incidents, Later: later}
		x.Before.Firings, x.After.Firings = before, after
		return x
	}
	of := func(x *verdict.Suggestion) fixCard {
		return fixCardOf(lookItem{Lines: []action{{Rule: "CheckoutSlow", Kind: "tune", Longer: x}}}, nil, "backtest 10-26 → 11-02")
	}
	// Caught and kept, later.
	h := card(t, fixDraw{C: of(sugg(2, 28*time.Minute, 41, 9))})
	if !strings.Contains(h, `<a href="/firings">backtest <span class="date">10-26</span> → <span class="date">11-02</span></a>`) {
		t.Errorf("the backtest's week:\n%s", h)
	}
	for _, h := range []string{h, sheetRow(t, fixDraw{C: of(sugg(2, 28*time.Minute, 41, 9))})} {
		for _, x := range []string{"Raise for: 1m → 10m", "still catches the 2 incidents it caught", "up to 28m later", `class="pick-all">for: 10m<`} {
			if !strings.Contains(h, x) {
				t.Errorf("lacks %q:\n%s", x, h)
			}
		}
	}
	// The card says both numbers in its sentence.
	for _, x := range []string{`<span class="was">41</span>`, `<span class="now">9</span>`, `A longer &#34;for&#34; cuts a week&#39;s firings from`} {
		if !strings.Contains(h, x) {
			t.Errorf("the sentence lacks %q:\n%s", x, h)
		}
	}
	// No incident caught: what it would miss isn't known, and it isn't
	// "still catching 0".
	for _, h := range []string{card(t, fixDraw{C: of(sugg(0, 0, 4, 1))}), sheetRow(t, fixDraw{C: of(sugg(0, 0, 4, 1))})} {
		if !strings.Contains(h, "it caught no incident then, so what this would miss isn&#39;t known") || strings.Contains(h, "still catches") || !strings.Contains(h, "k-unknown") {
			t.Errorf("no incident:\n%s", h)
		}
	}
	// Where a stone is several firings, the card says how many each size is.
	c := of(sugg(1, 0, 150, 40))
	week := &sheetWeek{Grouped: true}
	if h = card(t, fixDraw{C: fixCard{Rule: c.Rule, Test: c.Test, Week: week}}); !strings.Contains(h, "small is 1, middle 2 to 9, large 10 or more") || strings.Contains(h, "later</p>") {
		t.Errorf("grouped:\n%s", h)
	}
	// A reader who may propose none is told why on the first card; a
	// proposal already open turns the button off, with its link.
	c = of(sugg(1, 0, 4, 1))
	c.FirstPropose = true
	ro := page{}
	ro.Status.ReadOnly = true
	if h = sheetRow(t, fixDraw{P: ro, C: c}); !strings.Contains(h, `id="fix-propose-why"`) || strings.Contains(h, `action="/proposals"`) || !strings.Contains(h, "disabled") {
		t.Errorf("read-only:\n%s", h)
	}
	if h = card(t, fixDraw{P: ro, C: c}); !strings.Contains(h, `id="first-propose-why"`) || strings.Contains(h, `action="/proposals"`) || !strings.Contains(h, "disabled") {
		t.Errorf("read-only, on the rule's page:\n%s", h)
	}
	// With one waiting, the rule's page and the sheet lead with the way to
	// it, and offer no other.
	c.Waiting = 7
	if h = card(t, fixDraw{C: c}); !strings.Contains(h, "See proposal #7") || !strings.Contains(h, `/proposals/7`) || strings.Contains(h, `action="/proposals"`) || strings.Contains(h, "Propose it") {
		t.Errorf("waiting:\n%s", h)
	}
	if h = sheetRow(t, fixDraw{C: c}); !strings.Contains(h, "See proposal #7") || !strings.Contains(h, `/proposals/7`) || strings.Contains(h, `action="/proposals"`) || strings.Contains(h, "Propose it") {
		t.Errorf("waiting, on the sheet:\n%s", h)
	}
}

// The parts the overview's links land on are there, and the menu keeps
// three pages in view with the rest behind More, open when the page shown is
// among them.
func TestFixFirstPageAndMenu(t *testing.T) {
	s := demoServer(t)
	_, body, _ := get(t, s.Handler(), "/")
	for _, x := range []string{`id="week"`, `id="heat-h"`, `id="trend"`, `id="by-week"`, `id="look-h"`, `class="say k-`} {
		if !strings.Contains(body, x) {
			t.Errorf("lacks %s", x)
		}
	}
	main := regexp.MustCompile(`(?s)<ul class="nav-main">(.*?)</ul>`)
	for _, path := range []string{"/", "/rules", "/incidents", "/tasks"} {
		_, body, _ := get(t, s.Handler(), path)
		for _, m := range main.FindAllStringSubmatch(body, -1) {
			if got := regexp.MustCompile(`href="([^"?]*)`).FindAllStringSubmatch(m[1], -1); len(got) != 3 || got[0][1] != "/" || got[1][1] != "/rules" || got[2][1] != "/incidents" {
				t.Errorf("%s: in view %v", path, got)
			}
		}
		if open := strings.Contains(body, `<details class="nav-fold" open>`); open != (path == "/tasks") {
			t.Errorf("%s: More open %v", path, open)
		}
		if strings.Count(body, `<ul class="nav-main">`) != 2 || strings.Count(body, `<details class="nav-fold"`) != 1 {
			t.Errorf("%s: the menu and sidebar", path)
		}
	}
}

// After the change draws what the change is measured against, so that one
// that came out as predicted is drawn so; one not measured is left out, and
// with none the part is.
func TestAfterTheChange(t *testing.T) {
	parallel(t)
	week := 7 * 24 * time.Hour
	at := now.Add(-2 * week)
	// 50 firings the week before it, 100 a week over the four before: the
	// 10 the replay gave are 20.
	x := ruleOutcome{Rule: "HighCPU", State: "as-predicted", Kind: "changed", At: at, PredBefore: 50, PredAfter: 10,
		BeforeFrom: at.Add(-4 * week), Before: ledger.Span{Firings: 400}, AfterTo: now, After: ledger.Span{Firings: 40}}
	if off := offBy(x); off != "" {
		t.Fatalf("it came out %s", off)
	}
	s := demoServer(t)
	seedOutcomes(s, x, ruleOutcome{Rule: "PodCrashLooping", State: "measuring", Kind: "changed", At: at})
	_, body, _ := get(t, s.Handler(), "/")
	_, part, ok := strings.Cut(body, `<section class="after-change"`)
	part, _, _ = strings.Cut(part, "</section>")
	if !ok || strings.Count(part, `<li class="after">`) != 1 || !strings.Contains(part, "HighCPU") {
		t.Fatalf("the part:\n%s", part)
	}
	var ns []string
	for _, m := range regexp.MustCompile(`<dd class="n">([^<]*)<`).FindAllStringSubmatch(part, -1) {
		ns = append(ns, m[1])
	}
	if got := strings.Join(ns, " "); got != "100 20 20" {
		t.Errorf("before, predicted, real: %s", got)
	}
	s = demoServer(t)
	seedOutcomes(s, ruleOutcome{Rule: "HighCPU", State: "measuring", Kind: "changed", At: at})
	if _, body, _ = get(t, s.Handler(), "/"); strings.Contains(body, "after-change") {
		t.Error("nothing is measured, and the part is there")
	}
}
