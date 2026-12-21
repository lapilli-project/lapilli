package serve

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"lapilli.dev/internal/verdict"
)

// whiteBlack is a white or a black stone, as Korean would say it.
var whiteBlack = regexp.MustCompile(`(?:흰|검은)\s*돌`)

// stoneEnds are what may follow a stone (돌) as a noun: its plural, a
// particle, a copula and its forms, an ending of politeness, taken longest
// first (byLength), so that 돌이면 is 이면 and not 이.
var stoneEnds = byLength([]string{"이라고", "이에요", "입니다", "이지만", "이라서", "이니까", "이어서", "이면", "이고", "이라", "이나", "이든",
	"이다", "인데", "이죠", "까지", "처럼", "만큼", "으로", "부터", "보다", "마다", "에서", "에게", "예요", "들", "이", "을", "은", "는",
	"도", "과", "와", "의", "로", "만", "에", "인", "요"})

// byLength are texts, the longest first.
func byLength(xs []string) []string {
	slices.SortStableFunc(xs, func(a, b string) int { return len(b) - len(a) })
	return xs
}

// verbAfter are the words after 돌 and a space that make it the verb 돌다
// (to run): 돌 수 있어요, 돌 때, 돌 거예요, 돌 줄.
var verbAfter = []string{"수", "때", "거", "줄", "지", "뿐"}

// stoneWord is the first stone a Korean text names, as a noun, alone or
// with what may follow it (stoneEnds), and then the text's end, a space or
// a sign; "" for none. 되돌리기, 돌아가기, 돌려, 돌린, 돌고, 돌면, and 돌
// before 수, 때 and the like, are the verbs that hold the syllable.
func stoneWord(s string) string {
	if m := whiteBlack.FindString(s); m != "" {
		return m
	}
	for i := 0; ; {
		j := strings.Index(s[i:], "돌")
		if j < 0 {
			return ""
		}
		at := i + j
		i = at + len("돌")
		if strings.HasSuffix(s[:at], "되") {
			continue
		}
		rest := s[i:]
		for range 4 { // 돌들이에요, 돌은요: a plural, a particle, a copula, an ending
			for _, e := range stoneEnds {
				if strings.HasPrefix(rest, e) {
					rest = rest[len(e):]
					break
				}
			}
		}
		r, _ := utf8.DecodeRuneInString(rest)
		switch {
		case rest == "", strings.ContainsRune(".,:;!?)(\"'·", r):
			return s[at : len(s)-len(rest)]
		case r == ' ':
			after := strings.TrimLeft(rest, " ")
			verb := false
			for _, v := range verbAfter {
				verb = verb || strings.HasPrefix(after, v) && rest == s[i:]
			}
			if !verb {
				return s[at : len(s)-len(rest)]
			}
		}
	}
}

// TestKoreanSaysNoStones: the Korean UI speaks as on-call engineers do
// (docs/design/ui.md): a firing that caught something is 정탐 (○), one
// that caught nothing 오탐 (●), one a quiet window excused 면제 (◌); never
// the stones the English names them by, which read as a game to them.
func TestKoreanSaysNoStones(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		text  string
		stone bool
	}{
		{"돌", true}, {"규칙별 돌이에요.", true}, {"발화마다 돌을 줘요.", true}, {"흰 돌도 검은 돌도 아니라서", true},
		{"그러면 돌이 바뀌어요.", true}, {"검은돌", true}, {"돌들이 쌓여요", true}, {"돌인 발화", true}, {"돌이면 알려요", true},
		{"돌이고 아니고", true}, {"돌까지 세요", true}, {"돌처럼 보여요", true}, {"돌(○)", true}, {"돌로 표시해요", true},
		{"돌이지만 괜찮아요", true}, {"돌이라서 세요", true}, {"그건 돌은요?", true}, {"돌만큼 많아요", true},
		{"이전으로 되돌려요", false}, {"되돌리기", false}, {"돌아가기", false}, {"백테스트를 돌린 결과", false}, {"되돌림", false},
		{"정탐(○)과 오탐(●)이에요.", false}, {"매시간 돌 수 있어요", false}, {"백테스트가 돌 때", false}, {"다시 돌 거예요", false},
		{"돌고 나서", false}, {"돌면 알려요", false},
	} {
		if got := stoneWord(c.text) != ""; got != c.stone {
			t.Errorf("%q: stone %v, want %v", c.text, got, c.stone)
		}
	}
	for en, ko := range catalogs["ko"] {
		if m := stoneWord(ko); m != "" {
			t.Errorf("ko: %q says %q for a stone: say 정탐 (○), 오탐 (●) or 면제 (◌)\n%s", en, m, ko)
		}
	}
}

// provenance are the keys whose English means where a thing came from,
// the one place Korean says 출처 (a data source is 데이터 소스, an incident
// source 인시던트 소스).
var provenance = map[string]bool{"From": true, "from %s": true, "a deploy's source is 200 bytes at most": true}

// TestKoreanTerms: Korean says what on-call engineers say (docs/design/ui.md,
// "Times, and Korean"): 알림 for a firing and 발송 for a notification, so
// never 발화 (nor 놓친, 놓침, 놓쳤: an incident missed is 미탐); 정탐 and
// 오탐, not 무언가를 잡음 and 아무것도 못 잡음; 백테스트, not 재생, for a
// replay; 규칙, not 룰, for a rule; and not 출처 for a data source
// (데이터 소스) or an incident source, which is for provenance alone
// (provenance). It doesn't say a person was woken (깨운), or woken in vain
// (괜히, 헛알림), where only the hours are known; nor 원장 for the ledger,
// a name for how Lapilli keeps it, nor 표시 구간 for a marked window, which
// the menu calls 이벤트 구간, nor 은퇴 for a rule retired, which triage calls
// 폐기; nor 에피소드 for an episode, 알림 묶음 to whoever is on call, nor
// 판정 안 함 for a rule entry's judged: false, 판정 제외, a letter from 판정
// 안 됨, a firing with no record; and its sentences end in 해요, not 합니다
// (docs/design/ui.md, and bundles 65 and the copy sweep). The sweep from 잡
// to 탐지 stops at words that only contain 잡: 바로잡, 자리잡, 붙잡, 따라잡.
// Nor words no one on call says of these things, which read as a
// translation: 온전한 주 (완료된 주), 몫 (대상), 견주다 and 맞춰 보다 (비교하다),
// 침묵 (사일런스), 안 부름 (발송 안 됨), 레이블 (라벨), 쓸모없는 (유용하지 않은).
func TestKoreanTerms(t *testing.T) {
	parallel(t)
	for en, ko := range catalogs["ko"] {
		for _, w := range []string{"무언가를 잡", "아무것도 못 잡", "재생", "괜히", "헛알림", "깨운", "깨움", "원장", "표시 구간", "은퇴", "에피소드", "판정 안 함",
			"발화", "놓친", "놓침", "놓쳤", "니다", "바로탐지", "자리탐지", "붙탐지", "따라탐지", "사로탐지", "손탐지",
			"온전한", "몫", "견주", "견줘", "맞춰 보", "맞춰 봤", "침묵", "안 부", "레이블", "쓸모"} {
			if strings.Contains(ko, w) && !strings.Contains(en, "returned anything") {
				t.Errorf("%q says %s: %q", en, w, ko)
			}
		}
		// 세요, of 세다, reads as a request (주세요) where it says what is
		// counted: 집계해요.
		if m := koCounted.FindString(ko); m != "" {
			t.Errorf("%q says %q for what is counted, say 집계해요: %q", en, m, ko)
		}
		if strings.Contains(ko, "출처") && !provenance[en] {
			t.Errorf("%q says 출처 for what isn't a provenance: say 데이터 소스 or 인시던트 소스: %q", en, ko)
		}
		// A rule is 규칙; 룰러 is the ruler, Prometheus's and Loki's.
		if strings.Contains(strings.ReplaceAll(ko, "룰러", ""), "룰") {
			t.Errorf("%q says 룰 for a rule: %q", en, ko)
		}
		// A particle follows a Latin word or code without a space:
		// Prometheus를, lapilli serve를.
		if m := latinParticle.FindString(ko); m != "" {
			t.Errorf("%q has a space before a particle, %q: %q", en, m, ko)
		}
	}
}

// koCounted is 세다 (to count) in the forms a page would say it in, not the
// 세요 that ends 하세요 and the like.
var koCounted = regexp.MustCompile(`(?:^|[^가-힣])(?:세요|세지|세는|세어|세고|세면|셌|셀 |센 )`)

// latinParticle is a Latin word, a number or a closing sign, a space, and
// a particle that should follow it directly.
var latinParticle = regexp.MustCompile(`[A-Za-z0-9_)\]}%]\s(?:까지의|부터의|를|을|는|은|가|이|로|으로|와|과|의|도|만|에|에서|부터|까지|에게)(?:[\s,.:;)!?]|$)`)

// TestJudgedApart: in each language, a firing with no record to judge it
// by ("not judged") and a rule entry that judges its rules by nothing
// ("Judged by nothing") are said apart, neither in the other's words,
// whatever the case (bundle 65: Spanish said both "sin juzgar", Korean 판정
// 안 됨 and 판정 안 함, Japanese 判定なし and 判定しない; bundle 66: English
// "? Not judged" and "Not judged").
func TestJudgedApart(t *testing.T) {
	parallel(t)
	for lang, want := range map[string]string{"en": "judged by nothing", "ko": "판정 제외", "ja": "判定対象外", "es": "fuera del juicio"} {
		none := strings.ToLower(tr(lang, "not judged"))
		for _, off := range []string{"Judged by nothing", "judged by nothing"} {
			x := strings.ToLower(tr(lang, off))
			if x != strings.ToLower(want) || strings.Contains(x, none) || strings.Contains(none, x) {
				t.Errorf("%s: %q is %q, want %q, apart from %q for no record", lang, off, x, want, none)
			}
		}
	}
}

// TestMovedSaysWhatMoved: the Goals page's line of what people moved says
// the parts that aren't zero alone, and nothing when none is (bundle 65).
func TestMovedSaysWhatMoved(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		p    goalPeople
		lang string
		want string
	}{
		{goalPeople{Unrelated: 2}, "en", "Moved by people: 2 said unrelated"},
		{goalPeople{Real: 1, Answered: 3}, "en", "Moved by people: 1 This was real, 3 firings answered"},
		{goalPeople{Unrelated: 1, Real: 2, NotJudged: 3, Answered: 4}, "ko", "사람이 바꿈: 무관 1건, “실제 문제였음” 2건, 판정 제외 알림 3건, 답한 알림 4건"},
		{goalPeople{Unrelated: 1, Real: 2, NotJudged: 3, Answered: 4}, "ja", "人による変化: 無関係 1 件、「実際の問題だった」 2 件、判定対象外の発火 3 件、回答した発火 4 件"},
		{goalPeople{Unrelated: 1, Real: 2, NotJudged: 3, Answered: 4}, "es", "Movida por personas: 1 dichos no relacionados, 2 Esto fue real, 3 disparos fuera del juicio, 4 disparos respondidos"},
		{goalPeople{}, "en", ""},
	} {
		if got := peopleMovedText(c.lang, &c.p); got != c.want {
			t.Errorf("%+v in %s: %q, want %q", c.p, c.lang, got, c.want)
		}
	}
}

// TestDigestSaysWhyUnjudged: the digest's line of notifications sent says
// why the firings it counts weren't judged, by what its rules' numbers
// say: no incident, or an entry that judges them by nothing; a rule judged
// by nothing alone says nothing of incidents (bundle 67).
func TestDigestSaysWhyUnjudged(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		rules               []verdict.RuleResult
		noRecord, byNothing bool
		says, not           string
	}{
		{[]verdict.RuleResult{{Unjudged: 3, NotJudged: 3}}, false, true, "caught nothing, or were judged by nothing.", "no incident"},
		{[]verdict.RuleResult{{Unjudged: 2}}, true, false, "caught nothing, or had no incident written down to judge them by.", "judged by nothing"},
		{[]verdict.RuleResult{{Unjudged: 2}, {Unjudged: 4, NotJudged: 4}}, true, true, "had no incident written down to judge them by, or were judged by nothing.", "\\x00"},
		{[]verdict.RuleResult{{Firings: 5}}, false, false, "5 for firings that caught nothing.", "judged"},
	} {
		noRecord, byNothing := unjudgedWhy(c.rules)
		if noRecord != c.noRecord || byNothing != c.byNothing {
			t.Errorf("%+v: no record %v, by nothing %v", c.rules, noRecord, byNothing)
		}
		line := (&sentLine{Notifications: 9, Rules: 1, ForNothing: 5, Unjudged: noRecord || byNothing, noIncident: noRecord, ByNothing: byNothing}).text("en")
		if !strings.Contains(line, c.says) || strings.Contains(line, c.not) {
			t.Errorf("%+v: %q", c.rules, line)
		}
	}
}
