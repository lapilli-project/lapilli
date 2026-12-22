package serve

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/verdict"
)

// The table of keep_firing_fors in a sweep's text, and the line that says
// why there is none, are said in each language: the heading and the columns
// are catalogued, and the rest of the sweep is as it was.
func TestSweepKeepsTextInEachLanguage(t *testing.T) {
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	part := func(firings, black int) verdict.SweepPart {
		return verdict.SweepPart{Firings: firings, Black: black, About: 6, Caught: 4}
	}
	row := func(keep time.Duration, firings, black int, now bool) verdict.SweepRow {
		c := part(0, 0)
		return verdict.SweepRow{For: 5 * time.Minute, Keep: keep, Now: now, Chosen: part(firings, black), Checked: &c, CheckedVsNow: "same"}
	}
	rep := &verdict.SweepReport{Rule: "CrashLoop", From: at, To: at.Add(21 * 24 * time.Hour), CheckFrom: at.Add(14 * 24 * time.Hour),
		Rows: []verdict.SweepRow{{For: 5 * time.Minute, Now: true, OnFront: true, Chosen: part(24, 5), Checked: &verdict.SweepPart{}, CheckedVsNow: "same"},
			{For: 10 * time.Minute, OnFront: true, Chosen: part(12, 2), Checked: &verdict.SweepPart{}, CheckedVsNow: "same"}},
		Keeps: []verdict.SweepRow{row(0, 24, 5, true), row(30*time.Minute, 4, 1, false)}}
	why := *rep
	why.Keeps, why.KeepWhyNot = nil, verdict.SweepKeepNoSource
	part1 := *rep
	part1.KeepWhyNot = verdict.SweepKeepPart
	for lang, want := range map[string][]string{
		"en": {"With each keep_firing_for, its number and \"for\" as they are:", "KEEP_FIRING_FOR  firings  black  no record  caught", "last 7: black  caught  vs now", "← the rule as it is"},
		"ko": {"임계값과 \"for\"는 지금 그대로 두고 keep_firing_for만 바꿔 본 결과예요:", "keep_firing_for  알림  오탐  기록 없음  탐지", "마지막 7일: 오탐  탐지", "지금 규칙과 비교", "← 지금 규칙"},
		"ja": {"各 keep_firing_for での結果です。", "検知なし", "← 現在のルール"},
		"es": {"Con cada keep_firing_for, su umbral y su \"for\" como están:", "sin detectar nada", "← la regla como está"},
	} {
		var b bytes.Buffer
		if err := verdict.SweepTextIn(&b, rep, time.UTC, verdictSay(lang)); err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: no %q in:\n%s", lang, w, b.String())
			}
		}
		if lang != "en" && strings.Contains(b.String(), "With each keep_firing_for") {
			t.Errorf("%s: the heading is English", lang)
		}
		for name, r := range map[string]*verdict.SweepReport{"none": &why, "part": &part1} {
			b.Reset()
			if err := verdict.SweepTextIn(&b, r, time.UTC, verdictSay(lang)); err != nil {
				t.Fatal(err)
			}
			line := map[string]string{"none": "keep_firing_for not swept: ", "part": "keep_firing_for swept in part: "}[name]
			if lang == "en" && !strings.Contains(b.String(), line+map[string]string{"none": verdict.SweepKeepNoSource, "part": verdict.SweepKeepPart}[name]+".") {
				t.Errorf("en %s: no line in:\n%s", name, b.String())
			}
			if lang != "en" && strings.Contains(b.String(), line) {
				t.Errorf("%s %s: the line is English:\n%s", lang, name, b.String())
			}
		}
	}
}
