package serve

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The sentences of an incident's card read right for an alert before, at and
// after its start: Korean says when something happened in other words than
// a cell's.
func TestCameAt(t *testing.T) {
	tags := regexp.MustCompile(`<[^>]*>`)
	for _, c := range []struct {
		lang string
		lead time.Duration // before the incident's start
		want string
		near string
	}{
		{"en", 2 * time.Minute, "Errors caught it first, 2m before it started.", "Backlog would have fired 2m before it started."},
		{"en", 0, "Errors caught it first, as it started.", "Backlog would have fired as it started."},
		{"en", -3 * time.Minute, "Errors caught it first, 3m after it started.", "Backlog would have fired 3m after it started."},
		{"ko", 2 * time.Minute, "Errors 규칙이 시작 2m 전에 처음 탐지했어요.", "Backlog 규칙이 시작 2m 전에 울렸을 거예요."},
		{"ko", 0, "Errors 규칙이 시작과 동시에 처음 탐지했어요.", "Backlog 규칙이 시작과 동시에 울렸을 거예요."},
		{"ko", -3 * time.Minute, "Errors 규칙이 시작하고 3m 뒤에 처음 탐지했어요.", "Backlog 규칙이 시작하고 3m 뒤에 울렸을 거예요."},
		{"ja", 2 * time.Minute, "Errors が最初に検知しました（開始の 2m 前）。", "Backlog は発火していました（開始の 2m 前）。"},
		{"ja", 0, "Errors が最初に検知しました（開始と同時）。", "Backlog は発火していました（開始と同時）。"},
		{"ja", -3 * time.Minute, "Errors が最初に検知しました（開始の 3m 後）。", "Backlog は発火していました（開始の 3m 後）。"},
		{"es", 2 * time.Minute, "Errors fue la primera en detectarlo, 2m antes de su inicio.", "Backlog se habría disparado 2m antes de su inicio."},
		{"es", 0, "Errors fue la primera en detectarlo, al empezar.", "Backlog se habría disparado al empezar."},
		{"es", -3 * time.Minute, "Errors fue la primera en detectarlo, 3m después de su inicio.", "Backlog se habría disparado 3m después de su inicio."},
	} {
		p := page{Lang: c.lang}
		say := func(v incidentView) string { return tags.ReplaceAllString(string(incidentSays(p, v)), "") }
		caught := incidentView{incidentLine: incidentLine{Status: "caught", FirstRule: "Errors", lead: c.lead}}
		if got := say(caught); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.lang, c.lead, got, c.want)
		}
		for _, v := range []incidentView{
			{incidentLine: incidentLine{Status: "caught", FirstRule: "Errors", lead: c.lead, Barely: true}},
			{incidentLine: incidentLine{Status: "noisy", FirstRule: "Errors", lead: c.lead}},
		} {
			if got := say(v); strings.Contains(got, "에에") || strings.Contains(got, "면서에") || strings.Contains(got, "뒤 ") {
				t.Errorf("%s %v: %q", c.lang, c.lead, got)
			}
		}
		n := nearCardOf(c.lang, verdict.NearMiss{Delay: -c.lead, For: 10 * time.Minute, NewFor: 8 * time.Minute})
		missed := incidentView{incidentLine: incidentLine{Status: "missed"}, Nearly: []nearLine{{nearCard: n, Rule: "Backlog"}}}
		if got := say(missed); !strings.HasSuffix(got, c.near) {
			t.Errorf("%s %v: %q, want it to end %q", c.lang, c.lead, got, c.near)
		}
	}
	if got := sinceStart("ko", 0); got != "시작하면서" {
		t.Errorf("a cell's words changed: %q", got)
	}
}

// A rule whose only suggestion is a keep_firing_for says the proposal that
// waits on it.
func TestKeepSuggestionSaysItsProposal(t *testing.T) {
	ctx := context.Background()
	s := keepDigest(t, nil)
	if err := s.l.AddResult(ctx, "suggestions", now.Add(time.Minute), time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		[]verdict.Suggestion{}); err != nil {
		t.Fatal(err)
	}
	id, err := s.l.Propose(ctx, ledger.Proposal{Rule: "Errors", Kind: ledger.KindFor, Path: ledger.PathGrafana, MadeBy: "bo",
		Before: "Errors ()\nfor: 2m\n", After: "Errors ()\nfor: 5m\n"})
	if err != nil {
		t.Fatal(err)
	}
	if p := httptestGet(s, "/rules/Errors", "en"); !strings.Contains(p, "keep_firing_for") ||
		!strings.Contains(p, "See proposal #"+itoa(id)) {
		t.Errorf("no proposal said on a rule with only a keep:\n%s", p)
	}
}

// Where the card says to mark a rule's firings, the button to them is there,
// a pattern found in them or not.
func TestRuleCardFiringsButtonWithPattern(t *testing.T) {
	parallel(t)
	for _, judged := range []bool{false, true} {
		ctx := context.Background()
		s, _ := server(t, nil)
		raw := ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		if judged {
			keepRecordIn(t, s)
		}
		var fs []firing.Firing
		for d := range 7 {
			for k := range 2 {
				at := time.Date(2026, 10, 26+d, 1, 10+10*k, 0, 0, time.UTC)
				fs = append(fs, firing.Firing{Rule: "Errors", Start: at, End: at.Add(time.Minute)})
			}
		}
		from := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
		if err := s.l.Record(ctx, ledger.Found{From: from, To: now, Firings: fs, Run: ledger.Run{Kind: "backfill", From: from, To: now, Started: now, Finished: now}}, s.cfg.Options); err != nil {
			t.Fatal(err)
		}
		body := httptestGet(s, "/rules/Errors", "en")
		_, foot, ok := strings.Cut(body, `class="pattern"`)
		button := regexp.MustCompile(`<a class="button[^"]*" href="[^"]*firings\?rule=Errors">Its firings`)
		if !ok || foot == "" || !button.MatchString(body) {
			t.Errorf("judged %v: pattern %v, no button to the firings:\n%s", judged, ok, body)
		}
	}
}

// A week none of whose begun days was read is not known, not "0 firings,
// part not known".
func TestRuleDaysWeekNotReadSinceMonday(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, nil)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 27, 1, 0, 0, 0, time.UTC)
	from, to := at.Add(-24*time.Hour), time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	fs := []firing.Firing{{Rule: "Errors", Start: at, End: at.Add(time.Minute)}}
	if err := s.l.Record(ctx, ledger.Found{From: from, To: to, Firings: fs, Run: ledger.Run{Kind: "backfill", From: from, To: to, Started: to, Finished: to}}, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	// A rule listed for this week though nothing of it was read: now is the
	// Tuesday after.
	rows := []ruleRow{{}}
	rows[0].Name = "Quiet"
	weeks := [2]int64{s.l.Day(time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)), s.l.Day(time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC))}
	if _, err := s.twoWeeks(ctx, "en", &tallies{}, weeks, rows); err != nil {
		t.Fatal(err)
	}
	if name := rows[0].Days.Name; !strings.HasSuffix(name, "week of 11-02: not known") {
		t.Errorf("this week, none of it read: %q", name)
	}
}

// A week partly unread is not said as if it were whole.
func TestWeekSaysPartUnknown(t *testing.T) {
	part := &sheetGround{Unread: []sheetSpan{{}}}
	for n, want := range map[int]string{
		1: "One firing is known in the week of <bdi>2026-11-09</bdi>: part of it isn&#39;t known",
		7: "7 firings are known in the week of <bdi>2026-11-09</bdi>: part of it isn&#39;t known",
	} {
		if got := string(weekSays("en", sheetTrack{N: itoa(int64(n)), Firings: n, Ground: part}, "2026-11-09")); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

// What a source's copies cover is every span of them, not the latest alone:
// only the gap between two is unread.
func TestRuleHeldOverAGap(t *testing.T) {
	ctx := context.Background()
	s, _ := server(t, nil)
	day := func(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }
	for _, from := range []time.Time{day(26), day(30)} {
		at := from.Add(time.Hour)
		if _, err := s.l.PutFirings(ctx, "pager", from, from.Add(48*time.Hour),
			[]firing.Firing{{Rule: "Paged", Start: at, End: at.Add(time.Minute)}}, ledger.FiringsCopier, s.cfg.Options); err != nil {
			t.Fatal(err)
		}
	}
	h, err := s.heldOf(ctx, &ruleView{ruleLine: ruleLine{Name: "Paged", Source: "pager"}})
	if err != nil || h == nil {
		t.Fatal(h, err)
	}
	week := weekScale{day(26), day(33)}
	want := []sheetSpan{week.span(day(28), day(30)), week.span(day(32), day(33))}
	if got := h.unread(week); !slices.Equal(got, want) {
		t.Errorf("unread %v, want %v", got, want)
	}
}

// A week of one incident, missed, says so once.
func TestIncidentsWeekOfOneMissed(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, nil)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	at := now.Add(-48 * time.Hour)
	if _, err := s.l.Put(ctx, incident.Incident{ID: "INC-1", Title: "Down", Start: at, End: at.Add(time.Hour)}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	from := now.Add(-10 * 24 * time.Hour)
	if err := s.l.Record(ctx, ledger.Found{From: from, To: now, Run: ledger.Run{Kind: "backfill", From: from, To: now, Started: now, Finished: now}}, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	tags := regexp.MustCompile(`<[^>]*>`)
	for lang, want := range map[string]string{"en": "1 incident, missed", "ko": "인시던트 1건, 미탐", "ja": "インシデント 1 件, 見逃し", "es": "1 incidente, sin detectar"} {
		_, after, ok := strings.Cut(httptestGet(s, "/incidents", lang), `<span class="week-n">: `)
		head, _, _ := strings.Cut(after, "</h2>")
		if got := tags.ReplaceAllString(head, ""); !ok || got != want {
			t.Errorf("%s: %q, want %q", lang, got, want)
		}
	}
}

// The lists' texts call a firing what the pages call it, and nothing is kept
// that nothing uses.
func TestListsWordsAndLeftovers(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	texts := []string{"Firings by day", "Didn't fire in the week of %s", "Didn't fire in the last week", "Didn't fire in the last %d weeks",
		"Never fired since %s", "Never fired in the last twelve weeks",
		"A rule with more than three firings in a day is drawn by kind, each stone one kind in a day: small is 1, middle 2 to 9, large 10 or more.",
		"The two weeks of days draw a stone for each firing that started that day, what caught something lowest; a dashed floor is a day Lapilli holds no firings of."}
	for lang, not := range map[string]string{"ja": "発報", "es": "alerta"} {
		var m map[string]string
		if err := json.Unmarshal([]byte(read("i18n/"+lang+".json")), &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range texts {
			if v := m[k]; v == "" || strings.Contains(strings.ToLower(v), not) {
				t.Errorf("%s: %q says %q", lang, k, v)
			}
		}
	}
	for _, lang := range []string{"ko", "ja", "es"} {
		c := read("i18n/" + lang + ".json")
		for _, gone := range []string{`rules didn't fire in the week of`, `rule didn't fire in the`, `rules didn't fire in the last`, `never fired in the last twelve weeks"`} {
			// The list's own "Never fired in the last twelve weeks" has a
			// capital and stays.
			if strings.Contains(c, gone) {
				t.Errorf("%s: still has %q", lang, gone)
			}
		}
	}
	if m := regexp.MustCompile(`\{\s*\}`).FindString(read("static/lapilli.css")); m != "" {
		t.Errorf("an empty rule in the style sheet")
	}
}
