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
			map[int]string{1: "1번 시도했고, 10:00에 다시 시도해요.", 2: "2번 시도했고, 10:00에 다시 시도해요."}},
		{"%d edges kept, read over %s → %s.", []any{0, "a", "b"},
			map[int]string{1: "1 edge kept, read over a → b.", 2: "2 edges kept, read over a → b."},
			map[int]string{1: "호출 관계 1건을 보관 중이에요. 읽은 기간은 a → b예요.", 2: "호출 관계 2건을 보관 중이에요. 읽은 기간은 a → b예요."}},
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
	for from, rules := range oneTexts {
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
