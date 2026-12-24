package serve

import "slices"

// Texts that count something say it in the singular when the count is 1, so
// that nothing in the UI reads "1 firings". A call that says its own singular
// (trCount, plural, an {{if eq . 1}} in a template) needs nothing here; the
// texts below are the ones asked as one text with the count among their
// arguments: tr looks for the key in oneTexts, and when the argument at the
// rule's place is 1 it says the rule's text in place of it, without that
// argument (the singular has the 1 in its words). A text with two counts has a
// rule for each, and the singular of the first has the rule of the second.
//
// Each singular is a key of every catalog, as any text is.

// oneRule is a text said of one thing: when the argument at is 1, one is the
// text said instead, and the arguments are those but that one.
type oneRule struct {
	at  int
	one string
}

// oneTexts are the rules for each text that counts, in the order they are
// tried.
var oneTexts = map[string][]oneRule{}

// zeroTexts are the same for a count of 0, where the one thing is all there
// is to say it of: of 1 window, 0 of them would count is "it wouldn't".
var zeroTexts = map[string][]oneRule{}

func init() {
	for _, e := range []struct {
		from string
		at   int
		one  string
	}{
		{"Re-fired: %d of %d firings (%s), of %d rules.", 1, "Re-fired: %d of 1 firing (%s), of %d rules."},
		{"Re-fired: %d of 1 firing (%s), of %d rules.", 2, "Re-fired: %d of 1 firing (%s), of 1 rule."},
		{"Re-fired: %d of %d firings (%s), of %d rules.", 3, "Re-fired: %d of %d firings (%s), of 1 rule."},
		{"Re-fired: %d of %d firings (%s), of 1 rule.", 1, "Re-fired: %d of 1 firing (%s), of 1 rule."},
		{"%d rules written; they have caught %d incidents since.", 0, "1 rule written; it has caught %d incidents since."},
		{"%d rules written; they have caught %d incidents since.", 1, "%d rules written; they have caught 1 incident since."},
		{"1 rule written; it has caught %d incidents since.", 0, "1 rule written; it has caught 1 incident since."},
		{"Noisy by firings, not by episodes: %d firings in %d episodes.", 0, "Noisy by firings, not by episodes: 1 firing in %d episodes."},
		{"Noisy by firings, not by episodes: 1 firing in %d episodes.", 0, "Noisy by firings, not by episodes: 1 firing in 1 episode."},
		{"Noisy by firings, not by episodes: %d firings in %d episodes.", 1, "Noisy by firings, not by episodes: %d firings in 1 episode."},
		{"Noisy by firings, not by episodes: %d firings in 1 episode.", 0, "Noisy by firings, not by episodes: 1 firing in 1 episode."},
		{"Noisy by episodes, not by firings: %d firings in %d episodes.", 0, "Noisy by episodes, not by firings: 1 firing in %d episodes."},
		{"Noisy by episodes, not by firings: 1 firing in %d episodes.", 0, "Noisy by episodes, not by firings: 1 firing in 1 episode."},
		{"Noisy by episodes, not by firings: %d firings in %d episodes.", 1, "Noisy by episodes, not by firings: %d firings in 1 episode."},
		{"Noisy by episodes, not by firings: %d firings in 1 episode.", 0, "Noisy by episodes, not by firings: 1 firing in 1 episode."},
		{"%s, %d firings in %d episodes, %d caught", 1, "%s, 1 firing in %d episodes, %d caught"},
		{"%s, 1 firing in %d episodes, %d caught", 1, "%s, 1 firing in 1 episode, %d caught"},
		{"%s, %d firings in %d episodes, %d caught", 2, "%s, %d firings in 1 episode, %d caught"},
		{"%s, %d firings in 1 episode, %d caught", 1, "%s, 1 firing in 1 episode, %d caught"},
		{"%s, %d firings in %d episodes, %d caught: noisy by firings, not by episodes", 1, "%s, 1 firing in %d episodes, %d caught: noisy by firings, not by episodes"},
		{"%s, 1 firing in %d episodes, %d caught: noisy by firings, not by episodes", 1, "%s, 1 firing in 1 episode, %d caught: noisy by firings, not by episodes"},
		{"%s, %d firings in %d episodes, %d caught: noisy by firings, not by episodes", 2, "%s, %d firings in 1 episode, %d caught: noisy by firings, not by episodes"},
		{"%s, %d firings in 1 episode, %d caught: noisy by firings, not by episodes", 1, "%s, 1 firing in 1 episode, %d caught: noisy by firings, not by episodes"},
		{"%d of its %d catches were judged only by an impact signal that reads a metric this rule reads too (%s): were that metric wrong, both could be.", 1, "%d of its 1 catch was judged only by an impact signal that reads a metric this rule reads too (%s): were that metric wrong, both could be."},
		{"%d reads in a row failed", 0, "1 read failed"},
		{"lapilli: %s failed %d reads in a row: %s", 1, "lapilli: %s failed its last read: %s"},
		{"%s: down, its last %d reads failed", 1, "%s: down, its last read failed"},
		{"Tried %d times; tried again at %s.", 0, "Tried once; tried again at %s."},
		{"%d edges kept, read over %s → %s.", 0, "1 edge kept, read over %s → %s."},
		{"%d pairs of services call each other in it; %d catches by dependency would be added.", 0, "1 pair of services calls each other in it; %d catches by dependency would be added."},
		{"%d pairs of services call each other in it; %d catches by dependency would be added.", 1, "%d pairs of services call each other in it; 1 catch by dependency would be added."},
		{"1 pair of services calls each other in it; %d catches by dependency would be added.", 0, "1 pair of services calls each other in it; 1 catch by dependency would be added."},
		{"%d more stretches are not known.", 0, "1 more stretch is not known."},
		{"Agreement: %.0f%% of the notifications that were worked out or recorded, whichever is more, over %d receivers that have both.", 1, "Agreement: %.0f%% of the notifications that were worked out or recorded, whichever is more, over 1 receiver that has both."},
		{"%d receivers have notifications recorded and none worked out: they aren't compared, and don't count in the agreement.", 0, "1 receiver has notifications recorded and none worked out: it isn't compared, and doesn't count in the agreement."},
		{"The weekly digest: %s, to %d places, as the flags set it.", 1, "The weekly digest: %s, to 1 place, as the flags set it."},
		{"%d more labels", 0, "1 more label"},
		{"%d comments", 0, "1 comment"},
		{"%d of %d goals met", 1, "%d of 1 goal met"},
		{"%d of %d occurrences met", 1, "%d of 1 occurrence met"},
		{"Goal %s (%s, %s), each %s: met in %d of %d occurrences known that ended in the span, of %d.", 5, "Goal %s (%s, %s), each %s: met in %d of 1 occurrence known that ended in the span, of %d."},
		{"%d earlier occurrences left out", 0, "1 earlier occurrence left out"},
		{"And %d more teams' rows of goals of each team: pick a team to see its own.", 0, "And 1 more team's row of goals of each team: pick a team to see its own."},
		{"%d people's verdicts to look at again", 0, "1 person's verdict to look at again"},
		{"%d people's verdicts older than 14 days to look at again", 0, "1 person's verdict older than 14 days to look at again"},
		{"With %d people's verdicts since it was told.", 0, "With 1 person's verdict since it was told."},
		{"The backtest it replaced, from %s to %s: fired %d times as it was, %d as proposed.", 2, "The backtest it replaced, from %s to %s: fired once as it was, %d as proposed."},
		{"%d times", 0, "1 time"},
		{"The most, %s %s: %d times.", 2, "The most, %s %s: 1 time."},
		{"In the week of %s it fired %d times with no incident written down to judge them by.", 1, "In the week of %s it fired once with no incident written down to judge it by."},
		{"Its alert text has %d problems of fact.", 0, "Its alert text has 1 problem of fact."},
		{"Over the last week its backtest differed from how it really fired: %d of %d firings alike. Its verdicts rest on that backtest.", 1, "Over the last week its backtest differed from how it really fired: %d of 1 firing alike. Its verdicts rest on that backtest."},
		{"%d of the %d judged caught something", 1, "%d of the 1 judged caught something"},
		{"%s as Lapilli judged it: people said %d firings were unrelated, and This was real made %d caught something", 1, "%s as Lapilli judged it: people said 1 firing was unrelated, and This was real made %d caught something"},
		{"%s as Lapilli judged it: people said %d firings were unrelated", 1, "%s as Lapilli judged it: people said 1 firing was unrelated"},
		{"of its %d firings", 0, "of its 1 firing"},
		{"of %d firings", 0, "of 1 firing"},
		{"Backtest matches what fired: %d%% of %d firings", 1, "Backtest matches what fired: %d%% of 1 firing"},
		{"That week, the backtest beside what really fired: %d%% alike, of %d firings.", 1, "That week, the backtest beside what really fired: %d%% alike, of 1 firing."},
		{"Beside what really fired: %d%% alike, of %d firings; %d only in the backtest, %d only in what really fired; the alike ones started %s apart on average.", 1, "Beside what really fired: %d%% alike, of 1 firing; %d only in the backtest, %d only in what really fired; the alike ones started %s apart on average."},
		{"It caught %d incidents: %d before any other rule, %d that no other rule caught (a noisy rule's catch doesn't count beside another's).", 0, "It caught 1 incident: %d before any other rule, %d that no other rule caught (a noisy rule's catch doesn't count beside another's)."},
		{"It caught %d incidents: %d before any other rule, %d that no other rule caught.", 0, "It caught 1 incident: %d before any other rule, %d that no other rule caught."},
		{"%d of the %d weeks shown had no incident written down for them or the two weeks before: their firings are counted, not judged.", 1, "%d of the 1 week shown had no incident written down for it or the two weeks before: its firings are counted, not judged."},
		{"%d firings of the weeks shown came with no incident written down on their day or in the two weeks before it: they are counted, not judged.", 0, "1 firing of the weeks shown came with no incident written down on its day or in the two weeks before it: it is counted, not judged."},
		{"%d firings of the other weeks came with no incident written down on their day or in the two weeks before it: they are counted, not judged.", 0, "1 firing of the other weeks came with no incident written down on its day or in the two weeks before it: it is counted, not judged."},
		{"%d of the %d firings of the week of %s came with no incident written down on their day or in the two weeks before it: they are counted, not judged.", 1, "%d of the 1 firing of the week of %s came with no incident written down on its day or in the two weeks before it: it is counted, not judged."},
		{"%d pages", 0, "1 page"},
		{"%d pages, recorded: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, recorded: %d while people slept and %d more off hours; %d were for nothing."},
		{"%d pages, worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, worked out: %d while people slept and %d more off hours; %d were for nothing."},
		{"%d pages, %d of them recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, %d of them recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing."},
		{"%d notifications recorded; %d while people slept, %d off hours", 0, "1 notification recorded; %d while people slept, %d off hours"},
		{"Worked out from %s to %s: %d notifications, %d of them pages.", 2, "Worked out from %s to %s: 1 notification, pages among them: %d."},
		{"Worked out from %s to %s: %d notifications, %d of them pages.", 3, "Worked out from %s to %s: %d notifications, 1 of them a page."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing.", 2, "Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by.", 2, "Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, or had no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by.", 2, "Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing.", 2, "Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing.", 2, "Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, had no incident written down to judge them by, or were judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or were judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, or were judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or were judged by nothing.", 2, "Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, or were judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, or were judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, or were judged by nothing."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, or were judged by nothing.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, or were judged by nothing."},
		{"Pages, %s: %d, for %d rules; %d while people slept, %d for firings that caught nothing.", 2, "Pages, %s: %d, for 1 rule; %d while people slept, %d for firings that caught nothing."},
		{"Pages, %s: %d, for %d rules; %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing.", 2, "Pages, %s: %d, for 1 rule; %d while people slept, %d for firings with no incident written down to judge them by, or judged by nothing."},
		{"%d of the %d firings are of rules whose only signals keep no record (record: false), with no incident written down and no window of those signals in the two weeks before them: they are counted, not judged, and are in no rule's precision. Reading such a signal for longer doesn't judge them. To leave a rule out of judging, say judged: false in its entry in place of signals.", 1, "%d of the 1 firing is of a rule whose only signals keep no record (record: false), with no incident written down and no window of those signals in the two weeks before it: it is counted, not judged, and is in no rule's precision. Reading such a signal for longer doesn't judge it. To leave a rule out of judging, say judged: false in its entry in place of signals."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; %d repeats, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record.", 2, "Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record."},
		{"Notifications sent, as the alert managers sent them: %d, for 1 rule; %d repeats, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record."},
		{"Notifications sent, as the alert managers sent them: %d, for %d rules; 1 repeat, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record.", 1, "Notifications sent, as the alert managers sent them: %d, for 1 rule; 1 repeat, %d while people slept, %d for firings that caught nothing, or were not judged by an incident written down or a signal that keeps a record."},
		{"Pages, %s: %d, for %d rules; %d while people slept, %d for firings not judged by an incident written down or a signal that keeps a record.", 2, "Pages, %s: %d, for 1 rule; %d while people slept, %d for firings not judged by an incident written down or a signal that keeps a record."},
		{"%d firings, %d of them catching something, %d re-fired: precision %s inside, %s outside.", 0, "1 firing, %d of them catching something, %d re-fired: precision %s inside, %s outside."},
		{"During %s: %d firings, %d of them catching something; precision %s inside, %s outside.", 1, "During %s: 1 firing, %d of them catching something; precision %s inside, %s outside."},
		{"%s %s, %s → %s: %d firings, precision %s, the four weeks before %s; incidents %d, %d of them missed.", 4, "%s %s, %s → %s: 1 firing, precision %s, the four weeks before %s; incidents %d, %d of them missed."},
		{"During deploys: %d firings, %d of them catching something; precision %s with them, %s without.", 0, "During deploys: 1 firing, %d of them catching something; precision %s with them, %s without."},
		{"%d firings: %d caught something, %d caught nothing, %d excused; the same are in the table below", 0, "1 firing: %d caught something, %d caught nothing, %d excused; the same are in the table below"},
		{"The other %d firings it excused", 0, "The other firing it excused"},
		{"%d of %d pages last week nobody answered.", 1, "%d of 1 page last week nobody answered."},
		{"of %d pages", 0, "of 1 page"},
		{"Goal %s missed in the week of %s by %d teams: %s; the goal is %s.", 2, "Goal %s missed in the week of %s by 1 team: %s; the goal is %s."},
		{"Goal %s missed during %s by %d teams: %s; the goal is %s.", 2, "Goal %s missed during %s by 1 team: %s; the goal is %s."},
		{"%s %s, %d times, %s → %s", 2, "%s %s, once, %s → %s"},
		{"%d hours", 0, "1 hour"},
		{"%d firings answered", 0, "1 firing answered"},
		{"%d firings judged by nothing", 0, "1 firing judged by nothing"},
		{"People said %d firings were unrelated, and answered %d of %d firings: %d needed action.", 0, "People said 1 firing was unrelated, and answered %d of %d firings: %d needed action."},
		{"People said %d firings were unrelated, and answered %d of %d firings: %d needed action.", 2, "People said %d firings were unrelated, and answered %d of 1 firing: %d needed action."},
		{"People said 1 firing was unrelated, and answered %d of %d firings: %d needed action.", 1, "People said 1 firing was unrelated, and answered %d of 1 firing: %d needed action."},
		{"People said %d firings were unrelated, and answered %d of 1 firing: %d needed action.", 0, "People said 1 firing was unrelated, and answered %d of 1 firing: %d needed action."},
		{"%d windows found; %d of them would count, the rest covered by an incident written down or decided before.", 0, "1 window found; %d of 1 would count, and if not, an incident written down or decided before covers it."},
		{"%d waiting proposals would need a new backtest before they are approved: their backtest's weeks would have a record where they had none, or none where they had one.", 0, "1 waiting proposal would need a new backtest before it is approved: its backtest's weeks would have a record where it had none, or none where it had one."},
	} {
		oneTexts[e.from] = append(oneTexts[e.from], oneRule{e.at, e.one})
	}
	// A singular that still has a count inside it says it of the one thing:
	// the one, and the none, of what is counted in it.
	for _, e := range []struct {
		from string
		at   int
		one  string
	}{
		{"1 window found; %d of 1 would count, and if not, an incident written down or decided before covers it.", 0, "1 window found, and it would count."},
		{"Worked out from %s to %s: 1 notification, pages among them: %d.", 2, "Worked out from %s to %s: 1 notification, and it was a page."},
		{"1 page, %d of them recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing."},
		{"1 page, not recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, worked out but not recorded: %d while people slept and %d more off hours; %d were for nothing."},
		{"1 page, recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, recorded and worked out: %d while people slept and %d more off hours; %d were for nothing."},
		{"1 firing, %d of them catching something, %d re-fired: precision %s inside, %s outside.", 0, "1 firing, and it caught something, %d re-fired: precision %s inside, %s outside."},
		{"During %s: 1 firing, %d of them catching something; precision %s inside, %s outside.", 1, "During %s: 1 firing, and it caught something; precision %s inside, %s outside."},
		{"During deploys: 1 firing, %d of them catching something; precision %s with them, %s without.", 0, "During deploys: 1 firing, and it caught something; precision %s with them, %s without."},
	} {
		oneTexts[e.from] = append(oneTexts[e.from], oneRule{e.at, e.one})
	}
	for _, e := range []struct {
		from string
		at   int
		zero string
	}{
		{"1 window found; %d of 1 would count, and if not, an incident written down or decided before covers it.", 0, "1 window found, and it wouldn't count: an incident written down or decided before covers it."},
		{"Worked out from %s to %s: 1 notification, pages among them: %d.", 2, "Worked out from %s to %s: 1 notification, and it wasn't a page."},
		{"1 page, %d of them recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, not recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing."},
		{"1 page, not recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, neither recorded nor worked out: %d while people slept and %d more off hours; %d were for nothing."},
		{"1 page, recorded and %d worked out: %d while people slept and %d more off hours; %d were for nothing.", 0, "1 page, recorded but not worked out: %d while people slept and %d more off hours; %d were for nothing."},
		{"1 firing, %d of them catching something, %d re-fired: precision %s inside, %s outside.", 0, "1 firing, and it caught nothing, %d re-fired: precision %s inside, %s outside."},
		{"During %s: 1 firing, %d of them catching something; precision %s inside, %s outside.", 1, "During %s: 1 firing, and it caught nothing; precision %s inside, %s outside."},
		{"During deploys: 1 firing, %d of them catching something; precision %s with them, %s without.", 0, "During deploys: 1 firing, and it caught nothing; precision %s with them, %s without."},
	} {
		zeroTexts[e.from] = append(zeroTexts[e.from], oneRule{e.at, e.zero})
	}
}

// isNum is whether a text's argument is the number k.
func isNum(v any, k int) bool {
	switch n := v.(type) {
	case int:
		return n == k
	case int64:
		return n == int64(k)
	case int32:
		return n == int32(k)
	case uint:
		return n == uint(k)
	case uint64:
		return n == uint64(k)
	}
	return false
}

// isOne is whether a text's argument is the number 1.
func isOne(v any) bool { return isNum(v, 1) }

// oneOf is the text and its arguments said of one thing, when one of its
// counts is 1: a text that has none is as it was.
func oneOf(msg string, args []any) (string, []any) {
	for done := false; !done; {
		done = true
		for _, r := range oneTexts[msg] {
			if r.at < len(args) && isOne(args[r.at]) {
				msg, args, done = r.one, slices.Delete(slices.Clone(args), r.at, r.at+1), false
				break
			}
		}
		if !done {
			continue
		}
		for _, r := range zeroTexts[msg] {
			if r.at < len(args) && isNum(args[r.at], 0) {
				msg, args, done = r.one, slices.Delete(slices.Clone(args), r.at, r.at+1), false
				break
			}
		}
	}
	return msg, args
}
