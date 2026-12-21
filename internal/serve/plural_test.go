package serve

import (
	"regexp"
	"slices"
	"testing"
)

// A text that counts says it of one thing when the count is 1, in every
// language: "1 window found", never "1 windows found".
func TestOneSaysSingular(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		msg  string
		args []any
		en   map[int]string
		ko   map[int]string
	}{
		{"Tried %d times; tried again at %s.", []any{0, "10:00"},
			map[int]string{1: "Tried once; tried again at 10:00.", 2: "Tried 2 times; tried again at 10:00."},
			map[int]string{1: "1번 시도했고 10:00에 다시 시도해요.", 2: "2번 시도했고 10:00에 다시 시도해요."}},
		{"%d edges kept, read over %s → %s.", []any{0, "a", "b"},
			map[int]string{1: "1 edge kept, read over a → b.", 2: "2 edges kept, read over a → b."},
			map[int]string{1: "호출 관계 1건을 보관하고 있어요. 읽은 기간은 a → b예요.", 2: "호출 관계 2건을 보관하고 있어요. 읽은 기간은 a → b예요."}},
		{"%d more labels", []any{0},
			map[int]string{1: "1 more label", 2: "2 more labels"},
			map[int]string{1: "라벨 1개 더", 2: "라벨 2개 더"}},
		{"%d more stretches are not known.", []any{0},
			map[int]string{1: "1 more stretch is not known.", 2: "2 more stretches are not known."},
			map[int]string{1: "알 수 없는 구간이 1개 더 있어요.", 2: "알 수 없는 구간이 2개 더 있어요."}},
		{"Its alert text has %d problems of fact.", []any{0},
			map[int]string{1: "Its alert text has 1 problem of fact.", 2: "Its alert text has 2 problems of fact."},
			map[int]string{1: "알림 내용에 사실 문제가 1건 있어요.", 2: "알림 내용에 사실 문제가 2건 있어요."}},
		{"%d of %d goals met", []any{1, 0},
			map[int]string{1: "1 of 1 goal met", 2: "1 of 2 goals met"},
			map[int]string{1: "목표 1개 중 1개 달성", 2: "목표 2개 중 1개 달성"}},
	} {
		for n := 1; n <= 2; n++ {
			args := slices.Clone(c.args)
			at := 0
			if c.msg == "%d of %d goals met" {
				at = 1
			}
			args[at] = n
			if got := tr("en", c.msg, args...); got != c.en[n] {
				t.Errorf("en %q with %d: %q, want %q", c.msg, n, got, c.en[n])
			}
			if got := tr("ko", c.msg, args...); got != c.ko[n] {
				t.Errorf("ko %q with %d: %q, want %q", c.msg, n, got, c.ko[n])
			}
		}
	}
	// A text with two counts has a singular for each, and for both.
	for _, c := range []struct {
		a, b int
		want string
	}{
		{5, 3, "Noisy by firings, not by episodes: 5 firings in 3 episodes."},
		{5, 1, "Noisy by firings, not by episodes: 5 firings in 1 episode."},
		{1, 1, "Noisy by firings, not by episodes: 1 firing in 1 episode."},
	} {
		if got := tr("en", "Noisy by firings, not by episodes: %d firings in %d episodes.", c.a, c.b); got != c.want {
			t.Errorf("%d, %d: %q, want %q", c.a, c.b, got, c.want)
		}
	}
	// A singular with a count inside it says it of the one thing, whatever
	// the count is, in every language.
	for _, c := range []struct {
		msg  string
		args []any
		en   string
		ko   string
	}{
		{"%d windows found; %d of them would count, the rest covered by an incident written down or decided before.", []any{1, 1},
			"1 window found, and it would count.", "구간 1개를 찾았어요. 저장하면 인시던트로 집계해요."},
		{"%d windows found; %d of them would count, the rest covered by an incident written down or decided before.", []any{1, 0},
			"1 window found, and it wouldn't count: an incident written down or decided before covers it.", "구간 1개를 찾았지만 집계하지 않아요. 기록된 인시던트와 겹치거나 이미 판단했어요."},
		{"%d windows found; %d of them would count, the rest covered by an incident written down or decided before.", []any{3, 1},
			"3 windows found; 1 of them would count, the rest covered by an incident written down or decided before.", ""},
		{"Worked out from %s to %s: %d notifications, %d of them pages.", []any{"a", "b", 1, 1},
			"Worked out from a to b: 1 notification, and it was a page.", "a부터 b까지 계산: 발송 1건이고 호출이었어요."},
		{"Worked out from %s to %s: %d notifications, %d of them pages.", []any{"a", "b", 1, 0},
			"Worked out from a to b: 1 notification, and it wasn't a page.", ""},
		{"%d pages, %d of them recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", []any{1, 1, 0, 0, 0, 0},
			"1 page, recorded but not worked out: 0 while people slept and 0 more off hours; 0 were for nothing.", ""},
		{"%d pages, %d of them recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", []any{1, 0, 1, 0, 0, 0},
			"1 page, worked out but not recorded: 0 while people slept and 0 more off hours; 0 were for nothing.", ""},
		{"%d pages, %d of them recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", []any{1, 1, 1, 0, 0, 0},
			"1 page, recorded and worked out: 0 while people slept and 0 more off hours; 0 were for nothing.", ""},
		{"%d firings, %d of them catching something, %d re-fired: precision %s inside, %s outside.", []any{1, 1, 0, "1", "2"},
			"1 firing, and it caught something, 0 re-fired: precision 1 inside, 2 outside.", ""},
		{"%d firings, %d of them catching something, %d re-fired: precision %s inside, %s outside.", []any{1, 0, 0, "1", "2"},
			"1 firing, and it caught nothing, 0 re-fired: precision 1 inside, 2 outside.", ""},
		{"During %s: %d firings, %d of them catching something; precision %s inside, %s outside.", []any{"x", 1, 0, "1", "2"},
			"During x: 1 firing, and it caught nothing; precision 1 inside, 2 outside.", ""},
		{"During deploys: %d firings, %d of them catching something; precision %s with them, %s without.", []any{1, 1, "1", "2"},
			"During deploys: 1 firing, and it caught something; precision 1 with them, 2 without.", ""},
	} {
		if got := tr("en", c.msg, c.args...); got != c.en {
			t.Errorf("en %q: %q, want %q", c.msg, got, c.en)
		}
		if c.ko != "" {
			if got := tr("ko", c.msg, c.args...); got != c.ko {
				t.Errorf("ko %q: %q, want %q", c.msg, got, c.ko)
			}
		}
	}
	if got := tr("ko", "Re-fired: %d of %d firings (%s), of %d rules.", 1, 1, "100%", 1); got != "반복 알림: 알림 1번 중 1번(100%), 규칙 1개." {
		t.Errorf("ko re-fired: %q", got)
	}
}

// Every singular is a text of every catalog, takes the arguments of its
// plural but the count, and has no plural noun left with a 1 before it.
func TestOneTextsComplete(t *testing.T) {
	parallel(t)
	leftover := regexp.MustCompile(`\b1 (?:more |earlier |other )?[a-z]+s\b`)
	okWord := regexp.MustCompile(`\b1 (?:is|has|was|its|this|as|less|us)\b`)
	all := map[string][]oneRule{}
	for _, m := range []map[string][]oneRule{oneTexts, zeroTexts} {
		for from, rules := range m {
			all[from] = append(all[from], rules...)
		}
	}
	for from, rules := range all {
		for _, r := range rules {
			if a, b := verbs(from), verbs(r.one); len(a) != len(b)+1 {
				t.Errorf("%q has %v, its singular %q has %v", from, a, r.one, b)
			}
			if m := leftover.FindString(r.one); m != "" && !okWord.MatchString(m) {
				t.Errorf("%q still has %q", r.one, m)
			}
			for lang := range catalogs {
				if catalogs[lang][r.one] == "" && catalogs[lang][from] != "" {
					t.Errorf("%s: %q has no translation", lang, r.one)
				}
			}
		}
	}
}
