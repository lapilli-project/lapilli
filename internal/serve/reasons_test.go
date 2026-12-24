package serve

import "testing"

// TestStepReasonsInTheReadersLanguage: a reason Lapilli stored in English
// for a step of a proposal is said in the language of the page, a person's
// words after it as they wrote them, and any other reason as it is.
func TestStepReasonsInTheReadersLanguage(t *testing.T) {
	parallel(t)
	for _, n := range names {
		if n.Code == "en" {
			continue
		}
		for _, r := range append([]string{firesNote, firedNote, unreadNote, readNote, unreachedNote, reachedNote, thawedNote, twoAlikeNote, "the pull request was closed without merging"},
			"dropped: a duplicate", "closed by an admin: gone", "a change freeze, Black Friday, holds it until 2026-11-30 09:00: it waits, approved, and is carried out once the freeze ends") {
			if got := stepReason(n.Code, r); got == r {
				t.Errorf("%s: %q isn't translated", n.Code, r)
			}
		}
		if got := stepReason(n.Code, "dropped: a duplicate"); len(got) < len("a duplicate") || got[len(got)-len("a duplicate"):] != "a duplicate" {
			t.Errorf("%s: what a person wrote, %q, was changed", n.Code, got)
		}
		if got := stepReason(n.Code, "the cloud said no"); got != "the cloud said no" {
			t.Errorf("%s: another reason is %q", n.Code, got)
		}
	}
	if got := stepReason("en", firedNote); got != firedNote {
		t.Errorf("en: %q", got)
	}
}
