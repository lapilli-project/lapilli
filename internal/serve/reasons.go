package serve

import (
	"regexp"
	"strings"
)

// reasonNotes are the reasons a step of a proposal keeps in English, as
// Lapilli worded them when it made the move: they are said in the reader's
// language when shown, through the catalog (stepReason).
var reasonNotes = []string{
	firesNote, firedNote, unreadNote, readNote, unreachedNote, reachedNote, thawedNote, twoAlikeNote,
	"the pull request was closed without merging",
	"merged, but the rule reads as neither it was nor as proposed: the pull request was changed in review",
	"the rule is gone from Grafana",
}

// reasonPrefixes are the reasons that start with words Lapilli wrote, then
// what a person said, which is shown as they wrote it.
var reasonPrefixes = []string{
	"dropped: ",
	"closed by an admin: ",
	"closed by an admin, who says the change didn't reach Grafana: ",
	"closed by an admin, who says the change didn't reach the ruler: ",
	"closed by an admin, who says the change didn't reach the cloud: ",
	"closed by an admin, who settled in the console the two policies alike a lost answer left: ",
}

// freezeReason is what freezeNote makes of a freeze's title and its end.
var freezeReason = regexp.MustCompile(`^a change freeze, (.*), holds it until (.*): it waits, approved, and is carried out once the freeze ends$`)

// stepReason is a reason a proposal's step stored, in lang: one of Lapilli's
// own notes translated, a person's words after a note of Lapilli's left as
// they were written, any other reason as it is.
func stepReason(lang, reason string) string {
	if lang == "en" || reason == "" {
		return reason
	}
	for _, n := range reasonNotes {
		if reason == n {
			return tr(lang, n)
		}
	}
	if m := freezeReason.FindStringSubmatch(reason); m != nil {
		return tr(lang, freezeNote, m[1], m[2])
	}
	for _, p := range reasonPrefixes {
		if rest, ok := strings.CutPrefix(reason, p); ok {
			return tr(lang, p+"%s", rest)
		}
	}
	return reason
}
