package serve

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/verdict"
)

// The table of keep_firing_for suggestions in a verdict's text is said in
// each language: its heading and columns are catalogued.
func TestKeepSuggestionsTextInEachLanguage(t *testing.T) {
	rr := func(firings int) verdict.RuleResult {
		return verdict.RuleResult{Rule: "CrashLoop", Firings: firings, White: firings, Replayed: true, Refired: firings - 1}
	}
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	rep := &verdict.Report{From: at, To: at.Add(24 * time.Hour), Rules: []verdict.RuleResult{rr(24)},
		Incidents: []verdict.IncidentResult{}, Firings: []verdict.Judged{},
		KeepSuggestions: []verdict.Suggestion{{Rule: "CrashLoop", NewKeepFiringFor: 30 * time.Minute, Before: rr(24), After: rr(4), Incidents: 2}}}
	english := "Rules that fired again soon after resolving, that a keep_firing_for would hold as one alert, still catching every incident they caught:"
	for lang, want := range map[string][]string{
		"en": {english, "RESOLVES LATER BY", "KEEP_FIRING_FOR"},
		"ko": {"해소된 직후 다시 울린 규칙이에요. keep_firing_for를 두면", "해소가 늦어지는 시간", "알림", "인시던트", "keep_firing_for  "},
		"ja": {"解消の直後にまた発火したルールです", "解消が遅れる時間", "インシデント"},
		"es": {"Reglas que volvieron a dispararse poco después de resolverse", "SE RESUELVE MÁS TARDE POR", "INCIDENTES"},
	} {
		var b bytes.Buffer
		if err := verdict.TextIn(&b, rep, time.UTC, verdictSay(lang)); err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: no %q in:\n%s", lang, w, b.String())
			}
		}
		if lang != "en" && strings.Contains(b.String(), english) {
			t.Errorf("%s: the heading is English", lang)
		}
	}
}
