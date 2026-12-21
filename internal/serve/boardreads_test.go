package serve

import (
	"html"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// What the board says to do (docs/design/board.md): the patterns the firings
// make, found from units of a rule and a quarter of an hour.

var (
	rdFrom = bat("2026-10-28", 0, 0)
	rdTo   = rdFrom.Add(7 * 24 * time.Hour)
)

func rdDay(t time.Time) int64 { return t.Unix() / 86400 }

// rdUnit is a rule's n firings in the quarter that has the time, on the
// day number d of the seven.
func rdUnit(rule string, d, h, m, n, refired int) readUnit {
	return readUnit{Rule: rule, At: rdFrom.Add(time.Duration(d)*24*time.Hour + time.Duration(h)*time.Hour + time.Duration(m)*time.Minute), N: n, Refired: refired}
}

func rdFind(units []readUnit, notJudged func(string) bool) ([]readFound, int) {
	return findReads(units, rdFrom, rdTo, time.UTC, rdDay, notJudged)
}

// rdKinds are the kinds found, in order.
func rdKinds(fs []readFound) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Kind)
	}
	return out
}

// rdPath is a link as a request has it: a browser keeps the fragment.
func rdPath(href string) string { p, _, _ := strings.Cut(href, "#"); return p }

func rdOf(fs []readFound, kind string) []readFound {
	var out []readFound
	for _, f := range fs {
		if f.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

// rdSpaced is n units of one rule, each gap apart, from the day's hour.
func rdSpaced(rule string, d, h, n int, gap time.Duration) []readUnit {
	var out []readUnit
	for i := range n {
		u := rdUnit(rule, d, h, 0, 1, 0)
		u.At = u.At.Add(time.Duration(i) * gap)
		out = append(out, u)
	}
	return out
}

func TestReadsRun(t *testing.T) {
	parallel(t)
	// Each within 90 minutes of the one before: one run. At 105, none.
	fs, _ := rdFind(rdSpaced("A", 1, 8, 5, 90*time.Minute), nil)
	if got := rdOf(fs, readRun); len(got) != 1 || got[0].Firings != 5 || got[0].rule() != "A" {
		t.Fatalf("a run at 90 minutes: %+v", fs)
	}
	if r := fs[0]; !r.From.Equal(rdUnit("A", 1, 8, 0, 1, 0).At) || !r.To.Equal(rdUnit("A", 1, 14, 15, 1, 0).At) {
		t.Errorf("a run's span is its first quarter's start to its last quarter's end: %v to %v", r.From, r.To)
	}
	if fs, _ := rdFind(rdSpaced("A", 1, 8, 5, 105*time.Minute), nil); len(fs) != 0 {
		t.Errorf("a gap of 105 minutes splits the run: %+v", fs)
	}
	// Two stretches, split by a gap, each short of 5.
	u := append(rdSpaced("A", 1, 1, 3, 90*time.Minute), rdSpaced("A", 1, 8, 3, 90*time.Minute)...)
	if fs, _ := rdFind(u, nil); len(fs) != 0 {
		t.Errorf("two chains of 3 are no run: %+v", fs)
	}
	// It needs 5 firings, not 5 quarters.
	four := rdSpaced("A", 1, 8, 4, 15*time.Minute)
	if fs, _ := rdFind(four, nil); len(fs) != 0 {
		t.Errorf("4 firings are no run: %+v", fs)
	}
	four[2].N = 2
	if fs, _ := rdFind(four, nil); len(fs) != 1 || fs[0].Firings != 5 {
		t.Errorf("4 quarters of 5 firings are a run: %+v", fs)
	}
	// Where most fired again soon after the last resolved, it is one
	// alert on and off; half is not most.
	for _, c := range []struct {
		refired int
		most    bool
	}{{3, true}, {2, false}, {5, true}, {0, false}} {
		u := rdSpaced("A", 1, 8, 5, 30*time.Minute)
		for i := range c.refired {
			u[i].Refired = 1
		}
		fs, _ := rdFind(u, nil)
		if len(fs) != 1 || fs[0].RefiredMost != c.most {
			t.Errorf("%d of 5 fired again: %+v, want most %v", c.refired, fs, c.most)
		}
	}
	half := rdSpaced("A", 1, 8, 4, 30*time.Minute)
	half[0].N, half[0].Refired, half[1].Refired = 2, 1, 1
	if fs, _ := rdFind(half, nil); len(fs) != 1 || fs[0].Firings != 5 || fs[0].RefiredMost {
		t.Errorf("2 of 5 is not most: %+v", fs)
	}
	// Rows of the same rule and quarter are one unit, of 5 firings: a run.
	same := []readUnit{rdUnit("A", 1, 8, 0, 3, 1), rdUnit("A", 1, 8, 0, 2, 2)}
	if fs, _ := rdFind(same, nil); len(fs) != 1 || fs[0].Firings != 5 || !fs[0].RefiredMost {
		t.Errorf("one quarter's 5 firings, whatever its rows: %+v", fs)
	}
	if m := mergeUnits(same); len(m) != 1 || m[0].N != 5 || m[0].Refired != 3 {
		t.Errorf("merged: %+v", m)
	}
}

func TestReadsPile(t *testing.T) {
	parallel(t)
	// Three rules in 30 minutes, 5 firings between them.
	three := func(n1, n2, n3 int) []readUnit {
		return []readUnit{rdUnit("A", 2, 10, 0, n1, 0), rdUnit("B", 2, 10, 0, n2, 0), rdUnit("C", 2, 10, 15, n3, 0)}
	}
	fs, ex := rdFind(three(1, 1, 3), nil)
	if len(fs) != 1 || fs[0].Kind != readPile || fs[0].Firings != 5 || !slices.Equal(fs[0].Rules, []string{"A", "B", "C"}) || ex != 5 {
		t.Fatalf("a pile: %+v, %d", fs, ex)
	}
	// Only the window that begins at 10:00 has the three, and is 30 minutes.
	if !fs[0].From.Equal(rdUnit("A", 2, 10, 0, 1, 0).At) || !fs[0].To.Equal(rdUnit("A", 2, 10, 30, 1, 0).At) {
		t.Errorf("the pile's span: %v to %v", fs[0].From, fs[0].To)
	}
	if fs, _ := rdFind(three(1, 1, 2), nil); len(fs) != 0 {
		t.Errorf("4 firings are no pile: %+v", fs)
	}
	// Two rules are never a pile.
	if fs, _ := rdFind([]readUnit{rdUnit("A", 2, 10, 0, 4, 0), rdUnit("B", 2, 10, 0, 4, 0)}, nil); len(fs) != 0 {
		t.Errorf("2 rules are no pile: %+v", fs)
	}
	// Three rules a quarter of an hour apart are one window; an hour
	// apart, not.
	if fs, _ := rdFind([]readUnit{rdUnit("A", 2, 10, 0, 2, 0), rdUnit("B", 2, 10, 15, 2, 0), rdUnit("C", 2, 10, 30, 2, 0)}, nil); len(fs) != 0 {
		t.Errorf("3 rules over 45 minutes are no window of 30: %+v", fs)
	}
	// Seeds that touch are one pile, those a gap apart two.
	touching := append(three(2, 2, 2), rdUnit("D", 2, 10, 30, 2, 0), rdUnit("E", 2, 10, 30, 2, 0), rdUnit("F", 2, 10, 45, 2, 0))
	fs, _ = rdFind(touching, nil)
	if piles := rdOf(fs, readPile); len(piles) != 1 || piles[0].Firings != 12 || len(piles[0].Rules) != 6 {
		t.Errorf("windows that touch are one pile: %+v", fs)
	}
	apart := append(three(2, 2, 2), rdUnit("D", 2, 14, 0, 2, 0), rdUnit("E", 2, 14, 0, 2, 0), rdUnit("F", 2, 14, 15, 2, 0))
	fs, _ = rdFind(apart, nil)
	if piles := rdOf(fs, readPile); len(piles) != 2 || piles[0].Firings != 6 || piles[1].Firings != 6 {
		t.Errorf("windows hours apart are two: %+v", fs)
	}
}

// What is usual for 30 minutes is the week's mean: five rules every half
// hour make every half hour what it is, not a pile; a spike well over it is.
func TestReadsPileThresholdRisesWithABusyWeek(t *testing.T) {
	parallel(t)
	var busy []readUnit
	for d := range 7 {
		for h := range 24 {
			for _, m := range []int{0, 30} {
				for _, r := range []string{"R1", "R2", "R3", "R4", "R5"} {
					busy = append(busy, rdUnit(r, d, h, m, 1, 0))
				}
			}
		}
	}
	// Nothing is judged, so that no rule is a daily one, and a run is not
	// a pile.
	all := func(string) bool { return true }
	fs, _ := rdFind(busy, all)
	if piles := rdOf(fs, readPile); len(piles) != 0 {
		t.Fatalf("5 rules every half hour: %d piles, want none: %+v", len(piles), rdKinds(fs))
	}
	// Twenty rules at once, over a quarter, is.
	spiked := slices.Clone(busy)
	var names []string
	for i := range 20 {
		names = append(names, "S"+string(rune('a'+i)))
		spiked = append(spiked, rdUnit(names[i], 3, 12, 15, 1, 0))
	}
	fs, _ = rdFind(spiked, all)
	piles := rdOf(fs, readPile)
	if len(piles) != 1 || len(piles[0].Rules) < 20 {
		t.Fatalf("a spike over a busy week: %+v", rdKinds(fs))
	}
	// The same twenty over a quiet week are a pile as well, with fewer to
	// say it of.
	fs, _ = rdFind(spiked[len(busy):], all)
	if piles := rdOf(fs, readPile); len(piles) != 1 || len(piles[0].Rules) != 20 {
		t.Errorf("a spike over a quiet week: %+v", fs)
	}
	// 4 rules at once is a pile over a quiet week, and nothing over the
	// busy one.
	four := []readUnit{rdUnit("Sa", 3, 12, 15, 2, 0), rdUnit("Sb", 3, 12, 15, 2, 0), rdUnit("Sc", 3, 12, 15, 2, 0), rdUnit("Sd", 3, 12, 15, 2, 0)}
	if fs, _ := rdFind(four, all); len(rdOf(fs, readPile)) != 1 {
		t.Errorf("4 rules over a quiet week: %+v", fs)
	}
	if fs, _ := rdFind(append(slices.Clone(busy), four...), all); len(rdOf(fs, readPile)) != 0 {
		t.Errorf("4 rules over a busy week: %+v", fs)
	}
}

func TestReadsDaily(t *testing.T) {
	parallel(t)
	nightly := func(days ...int) []readUnit {
		var out []readUnit
		for _, d := range days {
			out = append(out, rdUnit("Job", d, 2, 5, 1, 0))
		}
		return out
	}
	if fs, _ := rdFind(nightly(0, 1, 2, 3), nil); len(fs) != 0 {
		t.Errorf("4 days are no daily: %+v", fs)
	}
	fs, ex := rdFind(nightly(0, 1, 3, 4, 6), nil)
	if len(fs) != 1 || fs[0].Kind != readDaily || fs[0].Days != 5 || fs[0].Hour != 2 || fs[0].Firings != 5 || ex != 5 {
		t.Fatalf("5 days: %+v", fs)
	}
	// A rule judged by nothing fires at its hour with nothing left to do.
	if fs, _ := rdFind(nightly(0, 1, 3, 4, 6), func(r string) bool { return r == "Job" }); len(fs) != 0 {
		t.Errorf("a rule not judged is not said: %+v", fs)
	}
	// Two firings in an hour of a day are one day; hours are told apart.
	u := nightly(0, 1, 2, 3)
	u = append(u, rdUnit("Job", 3, 2, 35, 1, 0), rdUnit("Job", 4, 3, 5, 1, 0))
	if fs, _ := rdFind(u, nil); len(fs) != 0 {
		t.Errorf("4 days at 02:00 and one at 03:00: %+v", fs)
	}
	// The hour is the clock's: in another zone the same quarters are
	// another hour.
	seoul := time.FixedZone("KST", 9*3600)
	fs, _ = findReads(nightly(0, 1, 3, 4, 6), rdFrom, rdTo, seoul, rdDay, nil)
	if len(fs) != 1 || fs[0].Hour != 11 {
		t.Errorf("02:05 UTC is 11 in Seoul: %+v", fs)
	}
}

func TestReadsChoosing(t *testing.T) {
	parallel(t)
	// A run of A, and 3 rules at 10:00 with A among them: the pile holds
	// 3 of its 5 firings of the run's, more than half, so it is left out.
	run := rdSpaced("A", 1, 9, 12, 15*time.Minute)
	pile := append(slices.Clone(run), rdUnit("B", 1, 10, 0, 1, 0), rdUnit("C", 1, 10, 0, 1, 0))
	fs, ex := rdFind(pile, nil)
	if len(fs) != 1 || fs[0].Kind != readRun || ex != 12 {
		t.Fatalf("a pile held by a run: %+v, %d", rdKinds(fs), ex)
	}
	// Exactly half is not more: both kept, and the firings counted once.
	both := append(slices.Clone(run), rdUnit("B", 1, 10, 0, 1, 0), rdUnit("C", 1, 10, 0, 1, 0), rdUnit("B", 1, 10, 15, 1, 0), rdUnit("C", 1, 10, 15, 1, 0))
	fs, ex = rdFind(both, nil)
	if len(fs) != 2 || fs[0].Kind != readRun || fs[1].Kind != readPile || fs[1].Firings != 8 || ex != 12+4 {
		t.Fatalf("a pile held by half: %v, %d: %+v", rdKinds(fs), ex, fs)
	}
	// Most firings first, whatever the rules' names or days; at most 6;
	// what is explained is those six.
	var units []readUnit
	for i := range 7 {
		units = append(units, rdSpaced("R"+string(rune('0'+i)), i, 10, 5+i, 15*time.Minute)...)
	}
	units = append(units, rdSpaced("R7", 0, 20, 12, 15*time.Minute)...)
	fs, ex = rdFind(units, nil)
	if len(fs) != 6 {
		t.Fatalf("at most 6: %d", len(fs))
	}
	var got []int
	for _, f := range fs {
		got = append(got, f.Firings)
	}
	if !slices.Equal(got, []int{12, 11, 10, 9, 8, 7}) || ex != 12+11+10+9+8+7 {
		t.Errorf("by firings: %v, explained %d", got, ex)
	}
	// Alike in size: the earlier first, then a run before a pile before a
	// daily, then the rule's name.
	tie := append(rdSpaced("Z", 1, 9, 5, 15*time.Minute), rdSpaced("Y", 1, 11, 5, 15*time.Minute)...)
	tie = append(tie, rdSpaced("X", 1, 11, 5, 15*time.Minute)...)
	fs, _ = rdFind(tie, nil)
	var order []string
	for _, f := range fs {
		order = append(order, f.rule())
	}
	if !slices.Equal(order, []string{"Z", "X", "Y"}) {
		t.Errorf("ties: %v", order)
	}
	// The same whatever order the units came in.
	rev := slices.Clone(tie)
	slices.Reverse(rev)
	if fs2, _ := rdFind(rev, nil); len(fs2) != len(fs) || fs2[0].rule() != fs[0].rule() || fs2[1].rule() != fs[1].rule() {
		t.Errorf("order of units: %+v", fs2)
	}
}

func TestReadsDemo(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	v := boardOf(t, s, "/")
	if v.Firings != 188 || v.Explained != 32 || len(v.Reads) != 3 || len(v.ReadsRest) != 0 {
		t.Fatalf("the demo's board: %d firings, %d explained, %d and %d patterns", v.Firings, v.Explained, len(v.Reads), len(v.ReadsRest))
	}
	run, pile, daily := v.Reads[0], v.Reads[1], v.Reads[2]
	if run.Kind != readRun || !slices.Equal(run.Rules, []string{"IndexerCrashLooping"}) || run.Firings != 17 ||
		pile.Kind != readPile || len(pile.Rules) != 8 || pile.Firings != 9 ||
		daily.Kind != readDaily || !slices.Equal(daily.Rules, []string{"JobFailed"}) || daily.Firings != 6 {
		t.Fatalf("the demo's patterns: %+v", v.Reads)
	}
	for _, c := range []struct {
		p    boardPattern
		text string
	}{
		{run, "IndexerCrashLooping fired 17 times, Fri 19:00 to Sat 07:15."},
		{pile, "During INC-111 Checkout latency, 8 rules fired 9 times, Sun 07:45 to 08:45."},
		{daily, "JobFailed fired at 02:00 on 6 of the 7 days."},
	} {
		if got := tagRE.ReplaceAllString(string(c.p.What), ""); got != c.text {
			t.Errorf("pattern %d says %q, want %q", c.p.N, got, c.text)
		}
	}
	if !strings.Contains(string(run.Why), "keep_firing_for") || !strings.Contains(string(pile.Why), "inhibit_rules") || !strings.Contains(string(daily.Why), "judged: false") {
		t.Errorf("what to do: %s | %s | %s", run.Why, pile.Why, daily.Why)
	}
	// Last week's backtest, of the rule that fired most in it.
	if got := html.UnescapeString(tagRE.ReplaceAllString(string(pile.Backtest), "")); got != "Last week's backtest: CheckoutLatencyP99 with for 2m → 30m fired 41 → 9, still catching 2." {
		t.Errorf("the pile's backtest: %q", got)
	}
	if run.Backtest != "" || daily.Backtest != "" {
		t.Errorf("a backtest for a rule that has none: %q %q", run.Backtest, daily.Backtest)
	}
	if v.ReadsLead != "Of 188 firings, 32 are in these patterns." {
		t.Errorf("the lead: %q", v.ReadsLead)
	}
	// The pins sit on each pattern's first hour, and the hours that have a
	// pattern's firings say so.
	pins := map[[2]int]int{}
	for i, d := range v.Days {
		for h, c := range d.Cells {
			if c.Pin != 0 {
				pins[[2]int{i, h}] = c.Pin
			}
		}
	}
	if want := map[[2]int]int{{2, 19}: 1, {4, 8}: 2, {0, 2}: 3}; len(pins) != 3 || pins[[2]int{2, 19}] != 1 || pins[[2]int{4, 8}] != 2 || pins[[2]int{0, 2}] != 3 {
		t.Errorf("pins at %v, want %v", pins, want)
	}
	for _, c := range []struct {
		i, h int
		in   string
		not  string
	}{{2, 19, "in-r1", "in-r3"}, {3, 6, "in-r1", "in-r2"}, {4, 8, "in-r2", "in-r1"}, {1, 2, "in-r3", "in-r1"}, {3, 2, "in-r1", "in-r3"}} {
		if cl := cellOf(v, c.i, c.h).Class(); !strings.Contains(cl, c.in) || strings.Contains(cl, c.not) {
			t.Errorf("day %d hour %d: %q, want %s and not %s", c.i, c.h, cl, c.in, c.not)
		}
	}
	// What the page has, in English and in Korean.
	h := s.Handler()
	en := between(httptestGet(s, "/", "en"), `<section class="reads"`, "</section>")
	ko := between(httptestGet(s, "/", "ko"), `<section class="reads"`, "</section>")
	for _, want := range []string{`id="reads-h"`, "Of 188 firings, 32 are in these patterns.", `class="pin-n" aria-hidden="true">1<`, "The same rule, again and again",
		"Many rules at once", "Every day at the same hour", "Its firings", "The incident", "Add a quiet window", `class="read read-3 daily"`} {
		if !strings.Contains(en, want) {
			t.Errorf("the English reads have no %q:\n%s", want, en)
		}
	}
	for _, want := range []string{"알림 188건 중 32건이 아래 패턴이에요.", "같은 규칙이 계속 울림", "여러 규칙이 한꺼번에 울림", "매일 같은 시각에 울림", "알림 보기", "인시던트 보기", "규칙 보기",
		"규칙 8개가 ", "7일 중 6일, <bdi>02:00</bdi>에 울렸어요", "지난주 백테스트: <bdi>CheckoutLatencyP99</bdi>의 for를 <bdi>2m</bdi> → <bdi>30m</bdi>로 늘리면 알림 41 → 9, 탐지하던 2건은 그대로예요.",
		"메인터넌스 윈도우 추가"} {
		if !strings.Contains(ko, want) && !strings.Contains(tagRE.ReplaceAllString(ko, ""), want) {
			t.Errorf("the Korean reads have no %q:\n%s", want, ko)
		}
	}
	// Each link answers.
	for _, p := range v.Reads {
		for _, l := range p.Links {
			if code, body, _ := get(t, h, rdPath(l.Href)); code != 200 {
				t.Errorf("%s: %d %s", l.Href, code, body)
			}
		}
	}
	// The firings link holds the rule and the span.
	if code, body, _ := get(t, h, rdPath(run.Links[0].Href)); code != 200 || !strings.Contains(body, "IndexerCrashLooping") {
		t.Errorf("the run's firings: %d", code)
	}
	// The quiet window's form comes with the rule.
	if code, body, _ := get(t, h, rdPath(daily.Links[1].Href)); code != 200 || !strings.Contains(body, `^JobFailed$`) {
		t.Errorf("the window form: %d, with the rule: %v", code, strings.Contains(body, `^JobFailed$`))
	}
	// A reader who may only look is offered what it says, not what to write.
	s.cfg.ReadOnly = true
	ro := between(httptestGet(s, "/?readonly=1", "en"), `<section class="reads"`, "</section>")
	if !strings.Contains(ro, "The rule") || strings.Contains(ro, "Add a quiet window") || strings.Contains(ro, "/windows?") || strings.Contains(ro, "add=1") {
		t.Errorf("a read-only reader's reads:\n%s", ro)
	}
}

// A pile no incident was written down for says so, and offers the form,
// filled in with its span.
func TestReadsPileWithoutAnIncident(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	f := readFound{Kind: readPile, Rules: []string{"A", "B", "C"}, Firings: 6, From: rdFrom.Add(34 * time.Hour), To: rdFrom.Add(35 * time.Hour)}
	p := s.sayRead("en", f, 1, nil, nil, s.cfg.Options)
	if got := tagRE.ReplaceAllString(string(p.What), ""); got != "3 rules fired 6 times, Thu 10:00 to 11:00." {
		t.Errorf("what it says: %q", got)
	}
	if !strings.Contains(string(p.Why), "no incident is written down") || len(p.Links) != 2 || !p.Links[1].Write || p.Links[0].Write {
		t.Fatalf("what to do: %s %+v", p.Why, p.Links)
	}
	u, err := url.Parse(p.Links[1].Href)
	if err != nil || u.Path != "/incidents" || u.Fragment != "add" || u.Query().Get("start") != "2026-10-29T10:00" || u.Query().Get("end") != "2026-10-29T11:00" || u.Query().Get("add") != "1" {
		t.Fatalf("the form's link: %s", p.Links[1].Href)
	}
	h := s.Handler()
	code, body, _ := get(t, h, "/incidents?add=1&start=2026-10-29T10:00&end=2026-10-29T11:00")
	if code != 200 || !strings.Contains(body, `id="f-start" name="start" type="datetime-local" required value="2026-10-29T10:00"`) ||
		!strings.Contains(body, `id="f-end" name="end" type="datetime-local" value="2026-10-29T11:00"`) {
		t.Errorf("the form isn't filled in: %d\n%s", code, between(body, `id="add"`, "</form>"))
	}
	// What can't be read as a time isn't put in; nor without add=1.
	for _, path := range []string{"/incidents?add=1&start=yesterday&end=2026-10-29T11:00%20UTC", "/incidents?start=2026-10-29T10:00&end=2026-10-29T11:00"} {
		_, body, _ := get(t, h, path)
		if strings.Contains(body, `value="yesterday"`) || strings.Contains(body, `value="2026-10-29T10:00"`) || strings.Contains(body, `value="2026-10-29T11:00`) {
			t.Errorf("%s: a time that doesn't count is in the form", path)
		}
	}
	// A form sent and not kept comes back as it was typed.
	code, body, _ = post(t, h, "/incidents", url.Values{"add": {"1"}, "title": {"Slow"}, "start": {"2026-10-30T01:00"}, "end": {"2026-10-29T01:00"}}, "same-origin")
	if code != 400 || !strings.Contains(body, `value="2026-10-30T01:00"`) || !strings.Contains(body, `value="2026-10-29T01:00"`) {
		t.Errorf("a form that came back: %d\n%s", code, body)
	}
}

func TestReadsInATeamsBoard(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	search := boardOf(t, s, "/?team=search")
	if len(search.Reads) != 1 || search.Reads[0].Kind != readRun || search.ReadsRest != nil {
		t.Errorf("search's board: %+v", search.Reads)
	}
	checkout := boardOf(t, s, "/?team=checkout")
	if len(checkout.Reads) != 1 || checkout.Reads[0].Kind != readPile {
		t.Fatalf("checkout's board: %+v", checkout.Reads)
	}
	for _, r := range checkout.Reads[0].Rules {
		if !strings.HasPrefix(r, "Checkout") && !strings.HasPrefix(r, "Cart") && !strings.HasPrefix(r, "Payments") && !strings.HasPrefix(r, "Promo") {
			t.Errorf("a rule of another team in checkout's pile: %s", r)
		}
	}
	if !slices.Contains(checkout.Reads[0].Rules, "CheckoutLatencyP99") || slices.Contains(checkout.Reads[0].Rules, "APIGatewayLatency") {
		t.Errorf("checkout's pile: %v", checkout.Reads[0].Rules)
	}
	if checkout.Explained >= checkout.Firings || checkout.Reads[0].N != 1 {
		t.Errorf("checkout's numbers: %d of %d, pattern %d", checkout.Explained, checkout.Firings, checkout.Reads[0].N)
	}
	// The platform has the nightly job, and the pile's one rule is not
	// one.
	if platform := boardOf(t, s, "/?team=platform"); len(platform.Reads) != 1 || platform.Reads[0].Kind != readDaily {
		t.Errorf("platform's board: %+v", platform.Reads)
	}
}

// No script and no style in the page, and every text is in every language.
func TestReadsTexts(t *testing.T) {
	parallel(t)
	s := demoServer(t)
	for _, l := range Langs() {
		page := httptestGet(s, "/", l)
		if !strings.Contains(page, `<section class="reads"`) {
			t.Fatalf("%s: no patterns", l)
		}
		if strings.Contains(page, "<script") || strings.Contains(page, "<style") || strings.Contains(page, " style=") {
			t.Errorf("%s: the page has a script or a style", l)
		}
	}
	for _, key := range []string{"Of %[1]d firings, %[2]d are in these patterns.", "The same rule, again and again", "Many rules at once", "Every day at the same hour",
		"%[1]s fired %[2]d times, %[3]s to %[4]s.", "Its firings", "The rule", "The incident", "Their firings", "Write it down as an incident", "Add a quiet window",
		"Most fired again soon after the last resolved: one problem, on and off. Fix what fires it; until then, %s holds it as one alert.",
		"One cause, firing on and on. Fix what fires it; until then, group its alerts into one notification (%s).",
		"During %[1]s, %[2]d rules fired %[3]d times, %[4]s to %[5]s.",
		"One incident, %[1]d alerts. Send it as one: group these rules' alerts (%[2]s), or let the rule nearest the cause inhibit the rest (%[3]s).",
		"%[1]d rules fired %[2]d times, %[3]s to %[4]s.",
		"Together, as one problem's alerts do, and no incident is written down then. If it was one, write it down; if not, group these rules' alerts into one notification (%s).",
		"%[1]s fired at %[2]s on %[3]d of the 7 days.",
		"At a set hour: a job, or a check that alerts get through, not a problem that comes and goes. A check, leave out of judging (%[1]s); a job, put a quiet window over that hour.",
		"Last week's backtest: %[1]s with for %[2]s → %[3]s fired %[4]d → %[5]d, still catching %[6]d.",
		"Last week's backtest: %[1]s with for %[2]s → %[3]s fired %[4]d → %[5]d.", "Show 1 more pattern", "Show %d more patterns"} {
		for _, l := range []string{"es", "ja", "ko"} {
			if catalogs[l][key] == "" {
				t.Errorf("%s has no translation of %q", l, key)
			}
		}
	}
}
