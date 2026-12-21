package serve

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/verdict"
)

// The line lapilli verdict says of catches judged only by a signal on a metric the rule reads too
// reads in each language with its counts in their places: the count of them
// first in English, and second in Korean, Japanese and Spanish.
func TestOwnMetricNoteTranslated(t *testing.T) {
	parallel(t)
	from := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	rep := &verdict.Report{
		From: from, To: from.Add(time.Hour), WhiteOwnMetric: 4,
		Rules:   []verdict.RuleResult{{Rule: "SiteDown", Firings: 4, White: 4, WhiteOwnMetric: 4, Replayed: true}, {Rule: "Other", Firings: 2, White: 2, Replayed: true}},
		Firings: []verdict.Judged{{Firing: firing.Firing{Rule: "SiteDown", Start: from}, White: true, OwnMetric: []string{"probe_success"}}},
	}
	for lang, want := range map[string]string{
		"ko": "정탐 6건 중 4건은 규칙이 읽는 지표를 함께 읽는 영향 지표만으로 판정했어요. 그 지표가 틀렸다면 규칙과 영향 지표가 함께 틀렸을 수 있어요. 이 규칙은 정탐 전부를 그렇게 판정했어요: SiteDown (4, probe_success).",
		"ja": "検知 6 件のうち 4 件は",
		"es": "4 de las 6 detecciones se juzgaron solo con",
	} {
		var b bytes.Buffer
		say := func(format string, args ...any) string { return tr(lang, format, args...) }
		if err := verdict.TextIn(&b, rep, time.UTC, say); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), want) {
			t.Errorf("%s:\n%s\nwant %q", lang, b.String(), want)
		}
	}
}
