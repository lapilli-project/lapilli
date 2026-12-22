package verdict

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/width"

	"lapilli.dev/internal/graph"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// Say is a text in a language: the English format, as the code writes it,
// and its arguments, said as the language says it. lapilli serve gives its
// own, which looks the format up in the catalog of the language it speaks;
// nil is English (english).
type Say func(format string, args ...any) string

// SayContexts are the contexts a text given to a Say may be said in, as
// "context|text": where the same words want another translation by what they
// are for (a window's start, and when a rule was held from). Only these are
// cut off, so that a text that holds a "|" of its own is never cut. English
// has the text alone; another language looks "context|text" up first.
var SayContexts = []string{"inhibited", "signal", "held"}

// SplitContext is a text given to a Say in its context, and the text alone:
// "" and the text itself for one that has no context of SayContexts.
func SplitContext(format string) (ctx, text string) {
	if ctx, text, ok := strings.Cut(format, "|"); ok && slices.Contains(SayContexts, ctx) {
		return ctx, text
	}
	return "", format
}

// english is Say for English: the format as it is, less its context, with
// its arguments put in only when there are any, as lapilli serve's own texts
// are, so that a text with no argument may hold a % that a language's text
// holds too.
func english(format string, args ...any) string {
	_, format = SplitContext(format)
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}

// Text writes the verdict for a person, in English, times in loc.
func Text(w io.Writer, r *Report, loc *time.Location) error { return TextIn(w, r, loc, nil) }

// TextIn is Text with each text it writes said by say: its sentences, its
// notes, its headings and its tables' heads. Rule names, incident titles,
// durations, times, flags and queries are never said, and the signs ○ ● ?
// ✗ ! → are in the texts. nil say is English.
func TextIn(w io.Writer, r *Report, loc *time.Location, say Say) error {
	if say == nil {
		say = english
	}
	const stamp = "2006-01-02 15:04"
	written, found, missed, notKnown, noisy, firings := 0, 0, 0, 0, 0, 0
	for _, rr := range r.Rules {
		firings += rr.Firings
	}
	for _, in := range r.Incidents {
		if in.Candidate {
			found++
		} else {
			written++
		}
		switch {
		case in.Missed() && in.NotKnown:
			notKnown++
		case in.Missed():
			missed++
		}
		if in.OnlyNoisy() {
			noisy++
		}
	}
	fmt.Fprintf(w, "Lapilli  %s → %s %s\n", r.From.In(loc).Format(stamp), r.To.In(loc).Format(stamp), Zone(loc, r.From, r.To))
	by := ""
	if found > 0 {
		by = bySignal(r)
	}
	switch one := written == 1; {
	case found == 0 && !one:
		fmt.Fprintln(w, say("%d firings, %d incidents written down", firings, written))
	case found == 0:
		fmt.Fprintln(w, say("%d firings, %d incident written down", firings, written))
	case by == "" && !one:
		fmt.Fprintln(w, say("%d firings, %d incidents written down, %d more found by --impact", firings, written, found))
	case by == "":
		fmt.Fprintln(w, say("%d firings, %d incident written down, %d more found by --impact", firings, written, found))
	case !one:
		fmt.Fprintln(w, say("%d firings, %d incidents written down, %d more found by --impact (%s)", firings, written, found, by))
	default:
		fmt.Fprintln(w, say("%d firings, %d incident written down, %d more found by --impact (%s)", firings, written, found, by))
	}
	signalsKept(w, say, r, loc)
	signalLeads(w, say, r)
	recordedBy(w, say, r)
	if len(r.RulesChanged) > 0 {
		var at []string
		for _, t := range r.RulesChanged {
			at = append(at, t.In(loc).Format(stamp))
		}
		fmt.Fprintln(w, say("Rules replayed as they stood: replaced at %s", strings.Join(at, ", ")))
	}
	// The rules there were to replay: those recorded with --firings aren't.
	toReplay := 0
	for _, rr := range r.Rules {
		if !rr.Recorded() {
			toReplay++
		}
	}
	partialIn(w, say, r.Unreplayed, toReplay, true)
	switch {
	case r.OnlyNoRecordSignal() && firings > 0:
		// Said below, by what is true of them: reading their signals judges none.
	case r.NoRecord && firings > 0 && r.Settings != nil && r.Settings.ImpactNoData:
		fmt.Fprintln(w, say(NoRecordNoDataText))
	case r.NoRecord && firings > 0:
		fmt.Fprintln(w, say(NoRecordText))
	case r.UnjudgedElse() > 0 && len(signals(r)) > 0:
		fmt.Fprintln(w, say(SomeUnjudgedSignalsText, r.UnjudgedElse(), firings))
	case r.UnjudgedElse() > 0:
		fmt.Fprintln(w, say(SomeUnjudgedText, r.UnjudgedElse(), firings))
	}
	if r.UnjudgedNoRecordSignal > 0 {
		fmt.Fprintln(w, say(NoRecordSignalText, r.UnjudgedNoRecordSignal, firings))
	}
	if r.Unjudged > 0 {
		if s := responsesAlone(say, r); s != "" {
			fmt.Fprintln(w, s)
		}
	}

	var fired, silent, unsupported, byHistory, recorded []RuleResult
	for _, rr := range r.Rules {
		switch {
		case rr.Recorded():
			recorded = append(recorded, rr)
		case rr.ByHistory():
			byHistory = append(byHistory, rr)
		}
		switch {
		case rr.Unsupported != "" && !rr.ByHistory():
			unsupported = append(unsupported, rr)
		case rr.Firings+rr.Excused+rr.Incidents == 0:
			silent = append(silent, rr)
		default:
			fired = append(fired, rr)
		}
	}
	if len(fired) > 0 {
		fmt.Fprintln(w)
		sev := slices.ContainsFunc(fired, func(rr RuleResult) bool { return rr.Severity != "" })
		// ● NOTHING counts the firings judged that caught nothing: those
		// not judged (Unjudged, of Black) are ? NOT JUDGED beside it, when
		// a rule has any. With nothing judged, neither says anything.
		unj := !r.NoRecord && slices.ContainsFunc(fired, func(rr RuleResult) bool { return rr.Unjudged > 0 })
		head := []string{say("FIRED")}
		if !r.NoRecord {
			head = append(head, say("○ CAUGHT"), say("● NOTHING"))
			if unj {
				head = append(head, say("? NOT JUDGED"))
			}
			head = append(head, say("PRECISION"))
		}
		rows := [][]string{withSeverity(sev, say("RULE"), say("SEVERITY"), append(head, say("REFIRED"))...)}
		for _, rr := range fired {
			cells := []string{fmt.Sprint(rr.Firings)}
			if !r.NoRecord {
				cells = append(cells, fmt.Sprint(rr.White), fmt.Sprint(judgedNothing(rr)))
				if unj {
					cells = append(cells, fmt.Sprint(rr.Unjudged))
				}
				cells = append(cells, PrecisionText(rr))
			}
			rows = append(rows, withSeverity(sev, Clean(rr.Rule), orDash(Clean(rr.Severity)), append(cells, fmt.Sprint(rr.Refired))...))
		}
		if err := table(w, rows); err != nil {
			return err
		}
		if n := ownMetricNoteIn(say, r); n != "" {
			fmt.Fprintln(w, n)
		}
		lateIn(w, say, r.Rules)
		if r.LateCut {
			fmt.Fprintln(w, say("! More firings came near the ends of incidents than one read looks at: past them, a firing that came after\n"+
				"  an incident isn't named, so an incident may read as nothing fired."))
		}
	}
	if err := responsesText(w, say, r); err != nil {
		return err
	}
	if err := notificationsText(w, say, r); err != nil {
		return err
	}
	if len(r.Unrecorded) > 0 {
		fmt.Fprintf(w, "\n%s\n", say("Rules that fired as often as a noisy rule, with no record to judge them by:"))
		for _, u := range r.Unrecorded {
			fmt.Fprintf(w, "  %s: %s\n", Clean(u.Rule), u.textIn(say, true))
		}
	}
	outlasting(w, say, r.Rules)
	grafanaErrs(w, say, r.Rules)
	onSteps(w, say, r.Rules)
	if len(r.Suggestions) > 0 {
		fmt.Fprintf(w, "\n%s\n", say("Noisy rules that a longer \"for\" would quiet, still catching every incident they caught:"))
		rows := [][]string{{say("RULE"), say("FOR"), say("FIRED"), say("INCIDENTS"), say("CAUGHT LATER BY")}}
		for _, s := range r.Suggestions {
			later := "–"
			if s.Incidents > 0 {
				later = say("up to %s", Duration(s.Later))
			}
			rows = append(rows, []string{Clean(s.Rule), Duration(s.For) + " → " + Duration(s.NewFor),
				fmt.Sprintf("%d → %d", s.Before.Firings, s.After.Firings), fmt.Sprint(s.Incidents), later})
		}
		if err := table(w, rows); err != nil {
			return err
		}
		caughtNone(w, say, r.Suggestions)
	}
	if len(r.KeepSuggestions) > 0 {
		fmt.Fprintf(w, "\n%s\n", say("Rules that fired again soon after resolving, that a keep_firing_for would hold as one alert, still catching every incident they caught:"))
		rows := [][]string{{say("RULE"), say("KEEP_FIRING_FOR"), say("FIRED"), say("INCIDENTS"), say("RESOLVES LATER BY")}}
		for _, s := range r.KeepSuggestions {
			rows = append(rows, []string{Clean(s.Rule), Duration(s.KeepFiringFor) + " → " + Duration(s.NewKeepFiringFor),
				fmt.Sprintf("%d → %d", s.Before.Firings, s.After.Firings), fmt.Sprint(s.Incidents), Duration(s.NewKeepFiringFor - s.KeepFiringFor)})
		}
		if err := table(w, rows); err != nil {
			return err
		}
		caughtNone(w, say, r.KeepSuggestions)
	}
	if slices.ContainsFunc(r.Rules, func(rr RuleResult) bool { return rr.Noisy && slices.Contains(rr.Unseen, rules.UnseenPoints) }) {
		fmt.Fprintf(w, "\n%s\n", say("A noisy Datadog monitor has no \"for\" to lengthen: its window is the closest setting, and no window is suggested."))
	}
	if err := outOfHours(w, say, r); err != nil {
		return err
	}
	if !r.SomeRules {
		if err := adds(w, say, r.Rules, len(unsupported)); err != nil {
			return err
		}
	}
	if len(silent) > 0 {
		fmt.Fprintf(w, "\n%s\n", neverFiredIn(say, silent))
		if s := noDataIn(say, silent); s != "" {
			fmt.Fprintln(w, s)
		}
	}
	stillFiring(w, say, r, loc)
	// What the top of the report named isn't listed again.
	top := shownAtTop(r.Unreplayed)
	var rest []RuleResult
	for _, rr := range unsupported {
		if !slices.Contains(top, rr.Rule) {
			rest = append(rest, rr)
		}
	}
	if len(rest) > 0 {
		more := len(rest) < len(unsupported)
		var head string
		switch {
		case more && len(rest) == 1:
			head = say("Could not replay %d more rule:", len(rest))
		case more:
			head = say("Could not replay %d more rules:", len(rest))
		case len(rest) == 1:
			head = say("Could not replay %d rule:", len(rest))
		default:
			head = say("Could not replay %d rules:", len(rest))
		}
		fmt.Fprintf(w, "\n%s\n", head)
		for _, rr := range rest {
			fmt.Fprintf(w, "  %s: %s\n", Clean(rr.Rule), Clean(rr.Unsupported))
		}
	}
	if len(byHistory) > 0 {
		if len(byHistory) == 1 {
			fmt.Fprintf(w, "\n%s\n", say("Judged from what their history says they fired, not replayed, %d rule: no longer \"for\", near misses or backtests for them.", len(byHistory)))
		} else {
			fmt.Fprintf(w, "\n%s\n", say("Judged from what their history says they fired, not replayed, %d rules: no longer \"for\", near misses or backtests for them.", len(byHistory)))
		}
		for _, rr := range byHistory {
			fmt.Fprintf(w, "  %s\n", say("%s, from %s: %s", Clean(rr.Rule), historyOf(say, rr.Source), Clean(rr.Unsupported)))
		}
	}
	if len(recorded) > 0 {
		if len(recorded) == 1 {
			fmt.Fprintf(w, "\n%s\n", say("Judged from what was recorded, not replayed, %d rule: no longer \"for\", near misses or backtests for them.", len(recorded)))
		} else {
			fmt.Fprintf(w, "\n%s\n", say("Judged from what was recorded, not replayed, %d rules: no longer \"for\", near misses or backtests for them.", len(recorded)))
		}
		for _, rr := range recorded {
			fmt.Fprintf(w, "  %s\n", Clean(rr.Rule))
		}
	}
	unseen(w, say, r.Rules)

	if len(r.Incidents) > 0 {
		fmt.Fprintln(w)
		rows := [][]string{{say("INCIDENT"), say("START"), say("LASTED"), say("CAUGHT BY")}}
		var unknownLen time.Duration
		if r.Settings != nil {
			unknownLen = r.Settings.UnknownLength
		}
		for _, in := range r.Incidents {
			rows = append(rows, []string{incidentName(in.Incident), in.Start.In(loc).Format(stamp), lasted(in.Incident), caughtByIn(say, in, unknownLen, matchOf(r.Settings))})
		}
		if err := table(w, rows); err != nil {
			return err
		}
		short := r.ImpactShort != nil && found > 0
		looseNote := looseNoteIn(say, r)
		dependsNote := dependsNoteIn(say, r)
		if missed > 0 || notKnown > 0 || noisy > 0 || short || looseNote != "" || dependsNote != "" {
			fmt.Fprintln(w)
		}
		if missed > 0 || notKnown > 0 {
			one := len(r.Incidents) == 1
			if missed > 0 {
				if one {
					fmt.Fprintln(w, say("✗ %d of %d incident had no alert.", missed, len(r.Incidents)))
				} else {
					fmt.Fprintln(w, say("✗ %d of %d incidents had no alert.", missed, len(r.Incidents)))
				}
				if n := lateFor(r.Incidents); n > 0 {
					fmt.Fprintln(w, say("  %d of them had one only once they were over (\"after its end\" above).", n))
				}
			}
			unsure := 0
			for _, rr := range unsupported {
				if !rules.CantFire(rr.Unsupported) {
					unsure++
				}
			}
			switch replayed := toReplay - len(unsupported); {
			case notKnown == 0:
			case replayed == 0 && one:
				fmt.Fprintln(w, say("? %d of %d incident can't be judged: no rule was replayed.", notKnown, len(r.Incidents)))
			case replayed == 0:
				fmt.Fprintln(w, say("? %d of %d incidents can't be judged: no rule was replayed.", notKnown, len(r.Incidents)))
			default:
				// Of the incidents, one (then one is not known: "it") or
				// many; of the rules replayed, one or many.
				var line string
				switch {
				case one && replayed == 1:
					line = say("? %d of %d incident had no alert from the %d rule replayed: the %d that couldn't be replayed may have caught it.", notKnown, len(r.Incidents), replayed, unsure)
				case one:
					line = say("? %d of %d incident had no alert from the %d rules replayed: the %d that couldn't be replayed may have caught it.", notKnown, len(r.Incidents), replayed, unsure)
				case replayed == 1 && notKnown == 1:
					line = say("? %d of %d incidents had no alert from the %d rule replayed: the %d that couldn't be replayed may have caught it.", notKnown, len(r.Incidents), replayed, unsure)
				case replayed == 1:
					line = say("? %d of %d incidents had no alert from the %d rule replayed: the %d that couldn't be replayed may have caught them.", notKnown, len(r.Incidents), replayed, unsure)
				case notKnown == 1:
					line = say("? %d of %d incidents had no alert from the %d rules replayed: the %d that couldn't be replayed may have caught it.", notKnown, len(r.Incidents), replayed, unsure)
				default:
					line = say("? %d of %d incidents had no alert from the %d rules replayed: the %d that couldn't be replayed may have caught them.", notKnown, len(r.Incidents), replayed, unsure)
				}
				fmt.Fprintln(w, line)
			}
			spans(w, say, r.Incidents, loc)
		}
		if s := r.ImpactShort; short {
			// With named signals, the one with the shortest "for", by name:
			// --impact-for alone sets none of theirs.
			flag := "--impact-for "
			if s.Signal != "" {
				flag += Clean(s.Signal) + "="
			}
			fmt.Fprintln(w, say("! %s%s counts impact that lasted %s as an incident, but %d of the %d rules judged fire only once\n"+
				"  their condition held longer: their \"for\" and one evaluation, with no \"for\" an evaluation (%s for %d\n"+
				"  of them). Impact shorter than that they can't be sure to catch. %s%s counts only what they can.",
				flag, Duration(s.For), Duration(s.For), s.Rules, s.Judged, Duration(s.Need), s.Most, flag, Duration(s.Need)))
			if s.Lagged > 0 {
				fmt.Fprintln(w, say("  Of them, %d read metrics that arrive late (--late, query_offset, a Grafana query's time range): what they\n"+
					"  need counts it.", s.Lagged))
			}
		}
		if noisy > 0 {
			fmt.Fprintln(w, say("! %d of %d incidents were caught only by noisy rules, which fire whatever happens\n"+
				"  (%d or more firings, under %.0f%% of them catching anything).",
				noisy, len(r.Incidents), r.NoisyAt.Firings, 100*r.NoisyAt.Precision))
		}
		if dependsNote != "" {
			fmt.Fprint(w, dependsNote)
		}
		if looseNote != "" {
			fmt.Fprint(w, looseNote)
		}
		if err := nearMissesWith(w, say, r.NearMisses, true); err != nil {
			return err
		}
		if r.NearMissesCut {
			fmt.Fprintln(w, say("Not every incident was looked at for rules that nearly caught it: the time or the bounds ran out, or a question of the history failed."))
		}
		if r.Rooms != nil {
			if err := roomTableIn(w, say, r); err != nil {
				return err
			}
			if r.RoomsCut {
				fmt.Fprintln(w, say("Not every caught incident was looked at for room: the time or the bounds ran out, or a question of the history failed."))
			}
		}
	}
	switch {
	case r.Extras == "skipped":
		fmt.Fprintln(w, "\n"+say("A longer \"for\" for the noisy rules, near misses, what fired with no record and whether the rules that never fired read anything weren't looked for (--extras-timeout 0)."))
	case r.Extras == "cut" && r.Rooms != nil:
		fmt.Fprintln(w, "\n"+say("A longer \"for\" for the noisy rules, near misses, room in a catch, what fired with no record and whether the rules that never fired read anything are in part: the steps after the replays ran out of time (--extras-timeout, or --timeout)."))
	case r.Extras == "cut":
		fmt.Fprintln(w, "\n"+say("A longer \"for\" for the noisy rules, near misses, what fired with no record and whether the rules that never fired read anything are in part: the steps after the replays ran out of time (--extras-timeout, or --timeout)."))
	}
	return nil
}

// neverNamed is how many of the rules that never fired are named in the
// text; --json has all.
const neverNamed = 10

// neverFired is the line that names the rules that never fired, ten at
// most.
func neverFired(silent []RuleResult) string { return neverFiredIn(english, silent) }

// neverFiredIn is neverFired said by say.
func neverFiredIn(say Say, silent []RuleResult) string {
	names := make([]string, 0, min(len(silent), neverNamed))
	for _, rr := range silent[:min(len(silent), neverNamed)] {
		names = append(names, Clean(rr.Rule))
	}
	if len(silent) == 1 {
		return say("1 rule never fired: %s.", names[0])
	}
	if more := len(silent) - len(names); more > 0 {
		return say("%d rules never fired: %s and %d more, all in --json", len(silent), strings.Join(names, ", "), more)
	}
	return say("%d rules never fired: %s.", len(silent), strings.Join(names, ", "))
}

// noDataNamed is how many rules the warning of noData names.
const noDataNamed = 5

// noData is the warning for the rules that never fired whose condition
// compared values with no series at all in the period (RuleResult.NoData),
// "" when there are none.
func noData(silent []RuleResult) string { return noDataIn(english, silent) }

// noDataIn is noData said by say.
func noDataIn(say Say, silent []RuleResult) string {
	var parts []string
	n := 0
	for _, rr := range silent {
		if len(rr.NoData) == 0 {
			continue
		}
		n++
		if n > noDataNamed {
			continue
		}
		exprs := make([]string, len(rr.NoData))
		for i, e := range rr.NoData {
			exprs[i] = cut(Clean(e), 80)
		}
		parts = append(parts, Clean(rr.Rule)+" ("+strings.Join(exprs, ", ")+")")
	}
	if n == 0 {
		return ""
	}
	s := strings.Join(parts, ", ")
	if n > noDataNamed {
		s = say("%s and %d more", s, n-noDataNamed)
	}
	if n == 1 {
		return say("! 1 of them read what had no series at all in the period, so it couldn't have fired: %s.", s)
	}
	return say("! %d of them read what had no series at all in the period, so they couldn't have fired: %s.", n, s)
}

// signals are the named impact signals a report was judged by, none for an
// impact signal with no name.
func signals(r *Report) []Signal {
	if r.Settings == nil {
		return nil
	}
	return r.Settings.ImpactSignals
}

// bySignal is how many windows each named signal found, of those that
// found any: "errors 2, probe 1".
func bySignal(r *Report) string {
	n := map[string]int{}
	for _, in := range r.Incidents {
		if in.Candidate && in.Signal != "" {
			n[in.Signal]++
		}
	}
	var parts []string
	for _, s := range signals(r) {
		if n[s.Name] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", s.Name, n[s.Name]))
		}
	}
	return strings.Join(parts, ", ")
}

// signalsKept writes, of named impact signals, from when each keeps the
// record: where it was first read with data, a firing it could have seen
// judged from then on.
func signalsKept(w io.Writer, say Say, r *Report, loc *time.Location) {
	ss := signals(r)
	if len(ss) == 0 {
		impactKeptIn(w, say, r, loc)
		return
	}
	var parts []string
	for _, s := range ss {
		switch {
		case !s.Record:
			parts = append(parts, say("%s doesn't (record: no)", s.Name))
		case s.Start.IsZero():
			parts = append(parts, say("%s never: a selector it reads has no data", s.Name))
		default:
			parts = append(parts, say("signal|%s from %s", s.Name, s.Start.In(loc).Format("2006-01-02 15:04")))
		}
	}
	fmt.Fprintln(w, say("Impact signals keep the record of the firings they could have seen: %s", strings.Join(parts, ", ")))
}

// recordedBy says, when the report was judged by the unit a firing's record
// is kept by (lapilli verdict --record-by), which: nothing for a firing
// judged at its own time, nor of lapilli serve's ledger, whose pages say it.
func recordedBy(w io.Writer, say Say, r *Report) {
	if s := r.Settings; s != nil && s.RecordBy != "" && !s.Ledger {
		fmt.Fprintln(w, say("Record: each firing is judged by the record of its %s, in %s", recordUnit(say, s.RecordBy), hoursZone(s.Zone, r)))
	}
}

// recordUnit is the unit a record is kept by (--record-by), day or week, as
// say says it; any other is as it is.
func recordUnit(say Say, unit string) string {
	switch unit {
	case "day":
		return say("day")
	case "week":
		return say("week")
	}
	return unit
}

// signalLeads writes, of named impact signals when one of them or a rule
// entry gives a lead of its own (docs/design/judging.md, item 1), each
// signal's lead beside its "for", each entry's that gives one, and the
// lead incidents written down are caught by: nothing when none gives one.
func signalLeads(w io.Writer, say Say, r *Report) {
	s := r.Settings
	if s == nil || !slices.ContainsFunc(s.ImpactSignals, func(x Signal) bool { return x.Lead != nil }) &&
		!slices.ContainsFunc(s.ImpactRules, func(e RuleEntry) bool { return e.Lead != nil }) {
		return
	}
	var parts []string
	for _, x := range s.ImpactSignals {
		lead := s.Lead
		if x.Lead != nil {
			lead = *x.Lead
		}
		parts = append(parts, say("%s %s (for %s)", x.Name, Duration(lead), Duration(x.For)))
	}
	for i, e := range s.ImpactRules {
		if e.Lead != nil {
			parts = append(parts, say("rule entry %d %s", i+1, Duration(*e.Lead)))
		}
	}
	fmt.Fprintln(w, say("Leads: %s; incidents written down %s", strings.Join(parts, ", "), Duration(s.Lead)))
}

// impactKept writes, of an impact signal with no name, from when it keeps
// the record, when that is within the period: where the data of every
// selector it reads begins; or that it keeps none, a selector it reads
// having no data, unless the period's no record says so below, as it does
// when anything fired; with --record-by, from the first whole day (or
// week) after that. Nothing when it keeps the record of all of the period,
// nor in lapilli serve's digest (Ledger), whose record by it starts where
// its ledger says.
func impactKept(w io.Writer, r *Report, loc *time.Location) { impactKeptIn(w, english, r, loc) }

// impactKeptIn is impactKept said by say.
func impactKeptIn(w io.Writer, say Say, r *Report, loc *time.Location) {
	switch s := r.Settings; {
	case s == nil, s.Ledger:
	case s.ImpactNoData:
		if !r.NoRecord || !slices.ContainsFunc(r.Rules, func(rr RuleResult) bool { return rr.Firings > 0 }) {
			fmt.Fprintln(w, say("--impact keeps no record: a selector it reads has no data"))
		}
	case s.ImpactFrom.After(r.From) && s.RecordBy != "":
		fmt.Fprintln(w, say("--impact keeps the record from %s, the first whole %s after the data of every selector it reads begins", s.ImpactFrom.In(loc).Format("2006-01-02 15:04"), recordUnit(say, s.RecordBy)))
	case s.ImpactFrom.After(r.From):
		fmt.Fprintln(w, say("--impact keeps the record from %s, where the data of every selector it reads begins", s.ImpactFrom.In(loc).Format("2006-01-02 15:04")))
	}
}

// outlasting writes the rules replayed whose "for" one event can't
// outlast, those that never fired among them: what it means for each.
func outlasting(w io.Writer, say Say, rs []RuleResult) {
	said := false
	for _, rr := range rs {
		if rr.Outlasts == nil || rr.Unsupported != "" {
			continue
		}
		if !said {
			fmt.Fprintf(w, "\n%s\n", say("A \"for\" one event can't outlast:"))
			said = true
		}
		fmt.Fprintf(w, "  %s: %s\n", Clean(rr.Rule), rr.Outlasts.textIn(say))
	}
}

// hoursZone is the zone of hours as the report says it: Go's name for the
// machine's own zone, Local, named as the header names it (Zone).
func hoursZone(zone string, r *Report) string {
	if zone == "Local" || zone == "" {
		return Zone(time.Local, r.From, r.To)
	}
	return zone
}

// outOfHours writes when the firings that caught nothing came: those that
// woke people first.
func outOfHours(w io.Writer, say Say, r *Report) error {
	if r.Hours == nil {
		return nil
	}
	// With the notifications worked out, what is counted is the pages that
	// went for nothing, not the firings that caught nothing.
	pages := r.hasNotifications() && r.notificationsStopped() == ""
	asleepOf := func(rr RuleResult) int {
		if pages {
			return rr.Notifications.forNothingAsleep()
		}
		return rr.AsleepBlack
	}
	offOf := func(rr RuleResult) int {
		if pages {
			return rr.Notifications.forNothingOff()
		}
		return rr.OffHoursBlack
	}
	atWorkOf := func(rr RuleResult) int {
		if pages {
			return max(0, rr.Notifications.forNothing()-asleepOf(rr)-offOf(rr))
		}
		return atWork(rr)
	}
	var rows []RuleResult
	asleep, off := 0, 0
	for _, rr := range r.Rules {
		asleep += asleepOf(rr)
		off += offOf(rr)
		if asleepOf(rr)+offOf(rr) > 0 {
			rows = append(rows, rr)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	slices.SortStableFunc(rows, func(a, b RuleResult) int {
		if asleepOf(a) != asleepOf(b) {
			return asleepOf(b) - asleepOf(a)
		}
		if offOf(a) != offOf(b) {
			return offOf(b) - offOf(a)
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	switch {
	case r.Hours.Shifts != "":
		fmt.Fprintln(w, "\n"+say("Out of hours, in shifts (%s; where a turn doesn't say, at work %s, asleep %s, in %s):",
			Clean(r.Hours.Shifts), HoursText(r.Hours.Work), HoursText(r.Hours.Sleep), hoursZone(r.Hours.Zone, r)))
	case r.Hours.Zone != "":
		fmt.Fprintln(w, "\n"+say("Out of hours, in %s (at work %s, asleep %s):", hoursZone(r.Hours.Zone, r), HoursText(r.Hours.Work), HoursText(r.Hours.Sleep)))
	default: // only teams' own
		fmt.Fprintln(w, "\n"+say("Out of hours:"))
	}
	for _, t := range r.Hours.Teams {
		if t.Shifts != "" {
			fmt.Fprintln(w, say("%s's rules by its own shifts (%s; where a turn doesn't say, at work %s, asleep %s, in %s);",
				Clean(t.Team), Clean(t.Shifts), HoursText(t.Work), HoursText(t.Sleep), hoursZone(t.Zone, r)))
			continue
		}
		fmt.Fprintln(w, say("%s's rules by its own hours, in %s (at work %s, asleep %s);", Clean(t.Team), hoursZone(t.Zone, r), HoursText(t.Work), HoursText(t.Sleep)))
	}
	// With no record, what caught nothing may have caught something nobody
	// wrote down.
	switch {
	case pages && r.Responses != nil:
		fmt.Fprintln(w, say("of the pages of firings that weren't useful (worked out, not recorded), %d went while people slept, and %d more off hours.", asleep, off))
	case pages && r.NoRecord && !r.OnlyNoRecordSignal():
		fmt.Fprintln(w, say("of the pages of firings, with no incident written down to judge them by (worked out, not recorded), %d went while people slept, and %d more off hours.", asleep, off))
	case pages && r.UnjudgedElse() > 0:
		fmt.Fprintln(w, say("of the pages of firings that caught nothing, or had no incident written down to judge them by (worked out, not recorded), %d went while people slept, and %d more off hours.", asleep, off))
	case pages:
		fmt.Fprintln(w, say("of the pages of firings that caught nothing (worked out, not recorded), %d went while people slept, and %d more off hours.", asleep, off))
	case r.NoRecord && !r.OnlyNoRecordSignal():
		fmt.Fprintln(w, say("of the firings, with no incident written down to judge them by, %d came while people slept, and %d more off hours.", asleep, off))
	case r.UnjudgedElse() > 0:
		fmt.Fprintln(w, say("of the firings that caught nothing, or had no incident written down to judge them by, %d came while people slept, and %d more off hours.", asleep, off))
	default:
		fmt.Fprintln(w, say("of the firings that caught nothing, %d came while people slept, and %d more off hours.", asleep, off))
	}
	sev := slices.ContainsFunc(rows, func(rr RuleResult) bool { return rr.Severity != "" })
	head := []string{say("● ASLEEP"), say("● OFF HOURS"), say("● AT WORK")}
	if pages {
		head = []string{say("PAGES ASLEEP"), say("PAGES OFF HOURS"), say("PAGES AT WORK")}
	}
	table := [][]string{withSeverity(sev, say("RULE"), say("SEVERITY"), head...)}
	const most = 10
	for i, rr := range rows {
		if i == most {
			break
		}
		table = append(table, withSeverity(sev, Clean(rr.Rule), orDash(Clean(rr.Severity)), fmt.Sprint(asleepOf(rr)),
			fmt.Sprint(offOf(rr)), fmt.Sprint(atWorkOf(rr))))
	}
	if err := writeTable(w, table); err != nil {
		return err
	}
	if len(rows) > most {
		fmt.Fprintln(w, say("and %d more rules.", len(rows)-most))
	}
	return nil
}

// atWork is how many of a rule's firings that caught nothing came at work:
// those that came neither asleep nor off hours. The two are read apart in
// lapilli serve, so a write between them is no reason to go below nothing.
func atWork(rr RuleResult) int { return max(0, rr.Black-rr.AsleepBlack-rr.OffHoursBlack) }

// HoursText is hours as --work-hours and --sleep-hours take them, as a
// person reads them.
func HoursText(s string) string { return strings.ReplaceAll(s, "@", " ") }

// Number writes a rule's value short: in up to four figures.
func Number(v float64) string { return strconv.FormatFloat(v, 'g', 4, 64) }

// nearMisses writes the rules that nearly caught the incidents nothing
// caught, or only noisy rules did.
func nearMisses(w io.Writer, nms []NearMiss) error { return nearMissesWith(w, english, nms, true) }

// nearMissesWith is nearMisses, with the rules' firings and stones over the
// period when stones says so: of one incident, over hours, they say nothing.
func nearMissesWith(w io.Writer, say Say, nms []NearMiss, stones bool) error {
	if len(nms) == 0 {
		return nil
	}
	// Of one incident (no stones), the table is of it alone: no column
	// names it.
	if stones {
		fmt.Fprintln(w, "\n"+say("Rules that nearly caught them: their condition held, but not for their \"for\", or fired too late; or their value came within a fifth of their threshold."))
	} else {
		fmt.Fprintln(w, "\n"+say("Rules that nearly caught it: their condition held, but not for their \"for\", or fired too late; or their value came within a fifth of their threshold."))
	}
	// ● NOTHING is the firings judged that caught nothing; ? NOT JUDGED,
	// when any side has some, those counted and not judged.
	unj := stones && slices.ContainsFunc(nms, func(nm NearMiss) bool {
		return nm.Before.Unjudged > 0 || nm.After != nil && nm.After.Unjudged > 0
	})
	header := []string{say("INCIDENT"), say("RULE"), say("HELD"), say("CHANGE"), say("WOULD FIRE"), say("FIRED"), say("● NOTHING")}
	if unj {
		header = append(header, say("? NOT JUDGED"))
	}
	if !stones {
		header = header[1:5]
	}
	rows := [][]string{header}
	for _, nm := range nms {
		fired, black, unjudged := "–", "–", "–"
		if nm.After != nil {
			fired = fmt.Sprintf("%d → %d", nm.Before.Firings, nm.After.Firings)
			black = fmt.Sprintf("%d → %d", judgedNothing(nm.Before), judgedNothing(*nm.After))
			unjudged = fmt.Sprintf("%d → %d", nm.Before.Unjudged, nm.After.Unjudged)
		}
		held := say("held|%s from %s", Duration(nm.Held), Delay(nm.From))
		change := "for " + Duration(nm.For) + " → " + Duration(nm.NewFor)
		switch {
		case nm.Value != nil:
			held = "–"
			if nm.Value.Reached != nil {
				held = say("reached %s", Number(*nm.Value.Reached))
			}
			change = nm.Value.Compared() + " → " + Number(nm.Value.New)
		case nm.Late:
			held = say("from %s, fired %s", Delay(nm.From), Delay(nm.Fired))
		}
		rule := Clean(nm.Rule)
		if len(nm.Dependency) > 0 {
			rule += " (" + dependencyMarkIn(say, nm.Dependency) + ")"
		}
		row := []string{Clean(nm.Incident), rule, held, Clean(change), Delay(nm.Delay), fired, black}
		if unj {
			row = append(row, unjudged)
		}
		if !stones {
			row = row[1:5]
		}
		rows = append(rows, row)
	}
	return writeTable(w, rows)
}

// adds writes what each rule that caught something adds to the others.
func adds(w io.Writer, say Say, rs []RuleResult, unreplayed int) error {
	var caught []RuleResult
	var spare []string
	noisy := false
	for _, rr := range rs {
		if rr.Incidents > 0 {
			caught = append(caught, rr)
			noisy = noisy || rr.Noisy
		}
		if rr.Spare {
			spare = append(spare, Clean(rr.Rule))
		}
	}
	if len(caught) == 0 {
		return nil
	}
	slices.SortStableFunc(caught, func(a, b RuleResult) int {
		if a.Incidents != b.Incidents {
			return b.Incidents - a.Incidents
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	fmt.Fprintln(w, "\n"+say("What each rule adds: the incidents it caught, those it caught before any other rule, those no other rule caught:"))
	rows := [][]string{{say("RULE"), say("INCIDENTS"), say("FIRST"), say("ALONE")}}
	for _, rr := range caught {
		rows = append(rows, []string{Clean(rr.Rule), fmt.Sprint(rr.Incidents), fmt.Sprint(rr.First), fmt.Sprint(rr.Alone)})
	}
	if err := table(w, rows); err != nil {
		return err
	}
	if noisy {
		fmt.Fprintln(w, say("A noisy rule's catch doesn't count beside one by a rule that isn't noisy."))
	}
	if len(spare) > 0 {
		slices.Sort(spare)
		fmt.Fprintln(w, say("Another rule caught every incident these caught, as soon, at the same severity or above: %s.", strings.Join(spare, ", ")))
	}
	switch {
	case unreplayed == 1:
		fmt.Fprintln(w, say("%d rule couldn't be replayed, so what it would have caught isn't counted here.", unreplayed))
	case unreplayed > 1:
		fmt.Fprintln(w, say("%d rules couldn't be replayed, so what they would have caught isn't counted here.", unreplayed))
	}
	return nil
}

// historyOf says where the firings of a rule judged from its history come
// from: Grafana's own alert state history, or a source copied in.
func historyOf(say Say, source string) string {
	if source == GrafanaSource {
		return say("Grafana's alert state history")
	}
	return say("the history copied in under %s", Clean(source))
}

// judgedNothing is a rule's firings judged that caught nothing: its black
// ones but those not judged, which Black counts too.
func judgedNothing(rr RuleResult) int { return max(0, rr.Black-rr.Unjudged) }

// withSeverity is a row, without its severity cell when no rule has one.
func withSeverity(sev bool, rule, severity string, rest ...string) []string {
	if sev {
		return append([]string{rule, severity}, rest...)
	}
	return append([]string{rule}, rest...)
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

// Duration is a duration as a rule file writes it: 5m, 1h30m, 0s.
func Duration(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Hour && d%time.Minute == 0:
		return fmt.Sprintf("%dh%dm", d/time.Hour, d%time.Hour/time.Minute)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

// table writes rows in columns two spaces apart. Columns are as wide as
// their text shows in a terminal, where Chinese, Japanese and Korean
// characters take two cells.
func table(w io.Writer, rows [][]string) error { return writeTable(w, rows) }

func writeTable(w io.Writer, rows [][]string) error {
	var widths []int
	for _, row := range rows {
		for i, cell := range row[:len(row)-1] {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], textWidth(cell))
		}
	}
	var b strings.Builder
	for _, row := range rows {
		for i, cell := range row {
			b.WriteString(cell)
			if i < len(row)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-textWidth(cell)+2))
			}
		}
		b.WriteByte('\n')
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// textWidth is how many cells s takes in a terminal.
func textWidth(s string) int {
	n := 0
	for _, r := range s {
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			n += 2
		default:
			n++
		}
	}
	return n
}

// incidentName is an incident's id and title.
// lasted is how long an incident lasted, "–" when its end wasn't written
// down; of one found by --impact over several series, from the first one's
// start to the last one's end.
func lasted(in incident.Incident) string {
	if in.End.IsZero() {
		return "–"
	}
	return Duration(in.End.Sub(in.Start).Round(time.Second))
}

// spansMost and spansEach bound what spans writes: the incidents, and the
// series of each; spanLabel each label of a series, in runes.
const spansMost, spansEach, spanLabel = 20, 5, 80

// clip is s cut to n runes, an ellipsis ending it when it was longer.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// spans writes, of the incidents nothing caught that --impact found over
// several series, each series' own window: none may have lasted as long as
// the incident.
func spans(w io.Writer, say Say, ins []IncidentResult, loc *time.Location) {
	var lines []string
	for _, in := range ins {
		if !in.Missed() || len(in.Spans) < 2 {
			continue
		}
		// The labels the series differ by name each.
		common := maps.Clone(in.Spans[0].Labels)
		for _, sp := range in.Spans[1:] {
			for k, v := range common {
				if sp.Labels[k] != v {
					delete(common, k)
				}
			}
		}
		var each []string
		for i, sp := range in.Spans {
			if i == spansEach {
				each = append(each, say("%d more", len(in.Spans)-spansEach))
				break
			}
			var by []string
			for k, v := range sp.Labels {
				if _, same := common[k]; !same {
					by = append(by, clip(Clean(k)+"="+Clean(v), spanLabel))
				}
			}
			slices.Sort(by)
			name := strings.Join(by, ",")
			if name == "" {
				name = say("series %d", i+1) // they differ by nothing kept
			}
			each = append(each, fmt.Sprintf("%s %s–%s (%s)", name, sp.Start.In(loc).Format("15:04"),
				sp.End.In(loc).Format("15:04"), Duration(sp.End.Sub(sp.Start).Round(time.Second))))
		}
		lines = append(lines, fmt.Sprintf("  %s: %s", Clean(in.ID), strings.Join(each, "; ")))
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(w, say("  Of those --impact found over several series, each series' own window:"))
	for i, l := range lines {
		if i == spansMost {
			fmt.Fprintln(w, say("  and %d more", len(lines)-spansMost))
			break
		}
		fmt.Fprintln(w, l)
	}
}

func incidentName(in incident.Incident) string {
	name := Clean(in.ID)
	if in.Title != "" {
		name += " " + Clean(in.Title)
	}
	return name
}

// caughtBy lists the rules that caught an incident, with how long each took.
// caughtBy is what caught an incident, or, when nothing did, what fired
// once it was over, by how long after its end: with none written, after
// unknownLen, as it was judged.
func caughtBy(in IncidentResult, unknownLen time.Duration, match []string) string {
	return caughtByIn(english, in, unknownLen, match)
}

// caughtByIn is caughtBy said by say.
func caughtByIn(say Say, in IncidentResult, unknownLen time.Duration, match []string) string {
	if len(in.CaughtBy) == 0 && len(in.FiredAfter) > 0 {
		// Missed, but not for want of an alert: one came once it was over.
		end := in.EndOr(unknownLen).Sub(in.Start)
		var parts []string
		for i, c := range in.FiredAfter {
			if i == lateEach {
				parts = append(parts, say("%d more", len(in.FiredAfter)-lateEach))
				break
			}
			parts = append(parts, fmt.Sprintf("%s %s", Clean(c.Rule), Delay(c.Delay-end)))
		}
		return say("✗ nothing in time; after its end: %s", strings.Join(parts, ", "))
	}
	if len(in.CaughtBy) == 0 && in.NotKnown {
		return say("? not known")
	}
	if len(in.CaughtBy) == 0 {
		return say("✗ nothing fired")
	}
	var parts []string
	for _, c := range in.CaughtBy {
		parts = append(parts, fmt.Sprintf("%s %s", Clean(c.Rule), Delay(c.Delay))+c.marksWith(match, func(p []string) string { return dependencyMarkIn(say, p) }, say))
	}
	return strings.Join(parts, ", ")
}

// marks are what a catch is said with: by an alert the incident lists
// (linked), by a noisy rule (noisy), by a rule with no label of match
// (no service, Loose; the labels it lacked, or match for one that kept
// none), through the service graph (via checkout → payments-db), or more.
func (c Catch) marks(match []string) string {
	return c.marksWith(match, DependencyMark, english)
}

// marksWith is marks with the way a path is said: DependencyMark for text,
// and for Markdown the one that writes each service as a code span.
func (c Catch) marksWith(match []string, path func([]string) string, say Say) string {
	var m []string
	if c.Linked {
		m = append(m, say("linked"))
	}
	if c.Noisy {
		m = append(m, say("noisy"))
	}
	if c.Loose {
		m = append(m, noLabelMarkIn(say, c.LackedOr(match)))
	}
	if len(c.Dependency) > 0 {
		m = append(m, path(c.Dependency))
	}
	if len(m) == 0 {
		return ""
	}
	return " (" + strings.Join(m, ", ") + ")"
}

// lateEach is how many of the rules that fired after an incident was over
// the text names, of the incident and of the rules' black firings.
const lateEach = 3

// lateFor is how many of the incidents nothing caught, and known missed,
// had an alert once they were over.
func lateFor(ins []IncidentResult) int {
	n := 0
	for _, in := range ins {
		if in.Missed() && !in.NotKnown && len(in.FiredAfter) > 0 {
			n++
		}
	}
	return n
}

// late says how many of the rules' black firings came after an incident
// was over, their condition having held in it: an alert too late, not
// one for nothing, though black all the same.
func lateIn(w io.Writer, say Say, rs []RuleResult) {
	var by []RuleResult
	n := 0
	for _, rr := range rs {
		if rr.Late > 0 {
			by = append(by, rr)
			n += rr.Late
		}
	}
	if n == 0 {
		return
	}
	slices.SortStableFunc(by, func(a, b RuleResult) int { return cmp.Or(b.Late-a.Late, strings.Compare(a.Rule, b.Rule)) })
	var names []string
	for i, rr := range by {
		if i == lateEach {
			names = append(names, say("%d more rules", len(by)-lateEach))
			break
		}
		names = append(names, fmt.Sprintf("%s %d", Clean(rr.Rule), rr.Late))
	}
	fmt.Fprintln(w, say("! %d of the black firings came after an incident they agree with was over (%s): their condition\n"+
		"  held in it, but their \"for\" and how late their metrics arrive ran past its end. Black all the same.", n, strings.Join(names, ", ")))
}

// Clean makes text from rule files, incident files and the API safe for a
// terminal: control characters and Unicode format characters (escape
// sequences, bidi overrides) are shown as \u{...} instead of acted on.
func Clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			fmt.Fprintf(&b, "\\u{%x}", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Delay is a detection delay as a person reads it: +2m, -30s.
func Delay(d time.Duration) string {
	sign := "+"
	if d < 0 {
		sign, d = "-", -d
	}
	d = d.Round(time.Second)
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%s%dh%dm", sign, d/time.Hour, d%time.Hour/time.Minute)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%s%dm", sign, d/time.Minute)
	case d >= time.Minute:
		return fmt.Sprintf("%s%dm%ds", sign, d/time.Minute, d%time.Minute/time.Second)
	default:
		return fmt.Sprintf("%s%ds", sign, d/time.Second)
	}
}

// JSON writes the whole of a report or a comparison.
func JSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Prometheus writes the verdict as metrics, for node_exporter's textfile
// collector or Pushgateway, so the stones can be graphed week to week.
func Prometheus(w io.Writer, r *Report, now time.Time) error {
	var b strings.Builder
	family := func(name, help string, lines []string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
	}
	var fired, caught, nothing, unjudged, refired, incidents, first, alone, hours, episodes, episodesCaught, action, responses, actionable, notified, paged []string
	for _, rr := range r.Rules {
		if rr.Unsupported != "" && !rr.ByHistory() {
			continue
		}
		l := fmt.Sprintf(`{rule="%s"`, escape(rr.Rule))
		if rr.Severity != "" {
			l += fmt.Sprintf(`,severity="%s"`, escape(rr.Severity))
		}
		if rr.Team != "" {
			l += fmt.Sprintf(`,team="%s"`, escape(rr.Team))
		}
		l += "}"
		fired = append(fired, fmt.Sprintf("lapilli_rule_firings%s %d", l, rr.Firings))
		caught = append(caught, fmt.Sprintf("lapilli_rule_caught%s %d", l, rr.White))
		nothing = append(nothing, fmt.Sprintf("lapilli_rule_nothing%s %d", l, rr.Black))
		unjudged = append(unjudged, fmt.Sprintf("lapilli_rule_unjudged%s %d", l, rr.Unjudged))
		refired = append(refired, fmt.Sprintf("lapilli_rule_refired%s %d", l, rr.Refired))
		incidents = append(incidents, fmt.Sprintf("lapilli_rule_incidents%s %d", l, rr.Incidents))
		first = append(first, fmt.Sprintf("lapilli_rule_incidents_first%s %d", l, rr.First))
		alone = append(alone, fmt.Sprintf("lapilli_rule_incidents_alone%s %d", l, rr.Alone))
		if !r.EpisodesNotCounted {
			episodes = append(episodes, fmt.Sprintf("lapilli_rule_episodes%s %d", l, rr.Episodes.Total))
			episodesCaught = append(episodesCaught, fmt.Sprintf("lapilli_rule_episodes_caught%s %d", l, rr.Episodes.White))
		}
		if r.People {
			for _, x := range []struct {
				answer string
				n      int
			}{{ActionYes, rr.ActionYes}, {ActionNo, rr.ActionNo}} {
				action = append(action, fmt.Sprintf(`lapilli_rule_action%s,answer="%s"} %d`, strings.TrimSuffix(l, "}"), x.answer, x.n))
			}
		}
		if r.hasResponses() {
			rs, a := responseMetrics(l, rr)
			responses = append(responses, rs...)
			if a != "" {
				actionable = append(actionable, a)
			}
		}
		if r.hasNotifications() && r.notificationsStopped() == "" {
			n, p := notificationMetrics(l, rr)
			notified, paged = append(notified, n), append(paged, p)
		}
		if r.Hours != nil {
			for _, x := range []struct {
				name string
				n    int
			}{{Asleep, rr.AsleepBlack}, {OffHours, rr.OffHoursBlack}, {AtWork, atWork(rr)}} {
				hours = append(hours, fmt.Sprintf(`lapilli_rule_nothing_by_hours%s,hours="%s"} %d`, strings.TrimSuffix(l, "}"), x.name, x.n))
			}
		}
	}
	family("lapilli_rule_firings", "Times the rule fired in the period.", fired)
	family("lapilli_rule_caught", "Firings that caught an incident (white stones).", caught)
	family("lapilli_rule_nothing", "Firings with no incident (black stones).", nothing)
	family("lapilli_rule_unjudged", "Firings of lapilli_rule_nothing that were not judged: no incident was recorded at their time.", unjudged)
	family("lapilli_rule_refired", "Firings that came soon after the same alert resolved.", refired)
	family("lapilli_rule_incidents", "Incidents the rule caught.", incidents)
	family("lapilli_rule_episodes", "Episodes of the rule's firings: one problem, its alerts of the same match labels overlapping or re-firing within a day.", episodes)
	family("lapilli_rule_episodes_caught", "Episodes of which a firing caught an incident.", episodesCaught)
	if r.People {
		family("lapilli_rule_action", "Firings people said needed someone to act (yes), or didn't (no).", action)
	}
	if r.hasResponses() {
		family("lapilli_rule_responses", "Firings by what was done about them: changed (a change on the alert's target), routine, acknowledged, unanswered, or none.", responses)
		family("lapilli_rule_actionable", "Share of the firings known to be useful or not that were useful: a change followed them, or they caught an incident.", actionable)
	}
	if r.hasNotifications() && r.notificationsStopped() == "" {
		family("lapilli_rule_notifications_worked_out", "Notifications the alert manager is worked out to have sent for the rule's firings, from its configuration: not recorded.", notified)
		family("lapilli_rule_pages_worked_out", "Of those notifications, the pages (an integration of a paging kind, or a receiver --paging-receivers matched), worked out: not recorded.", paged)
	}
	if r.Hours != nil {
		family("lapilli_rule_nothing_by_hours", "Firings with no incident, by when they came: asleep, off hours or at work.", hours)
	}
	if !r.SomeRules {
		family("lapilli_rule_incidents_first", "Incidents the rule caught before any other rule; a noisy rule's catch doesn't count beside another's.", first)
		family("lapilli_rule_incidents_alone", "Incidents no other rule caught; a noisy rule's catch doesn't count beside another's.", alone)
	}

	counts := map[[2]string]int{}
	var delays []string
	for _, in := range r.Incidents {
		src := "written"
		if in.Candidate {
			src = "impact"
		}
		state := "caught"
		switch first, ok := in.First(); {
		case in.Unreplayed:
			state = "unreplayed" // before what was replayed: none of caught, noisy or missed
		case in.Missed():
			state = "missed"
		case !ok:
			state = "noisy_only"
		default:
			delays = append(delays, fmt.Sprintf(`lapilli_incident_detection_delay_seconds{incident="%s"} %g`,
				escape(in.ID), first.Delay.Seconds()))
		}
		counts[[2]string{state, src}]++
		if in.Signal != "" {
			counts[[2]string{state, "signal " + in.Signal}]++
		}
	}
	var incs []string
	states := []string{"caught", "noisy_only", "missed"}
	if r.UnreplayedMetric {
		states = append(states, "unreplayed")
	}
	for _, state := range states {
		for _, src := range []string{"written", "impact"} {
			incs = append(incs, fmt.Sprintf(`lapilli_incidents{state="%s",source="%s"} %d`, state, src, counts[[2]string{state, src}]))
		}
	}
	family("lapilli_incidents", "Incidents in the period: caught, caught only by noisy rules, or missed.", incs)
	if r.NotKnownMetric {
		var notKnownLines []string
		for _, src := range []string{"written", "impact"} {
			n := 0
			for _, in := range r.Incidents {
				if in.Missed() && in.NotKnown && (in.Candidate) == (src == "impact") {
					n++
				}
			}
			notKnownLines = append(notKnownLines, fmt.Sprintf(`lapilli_incidents_not_known{source="%s"} %d`, src, n))
		}
		family("lapilli_incidents_not_known", "Of the missed incidents, those no rule replayed caught while a rule couldn't be replayed, which may have: missed isn't known.", notKnownLines)
	}
	family("lapilli_incident_detection_delay_seconds", "From an incident's start to the first alert from a rule that isn't noisy; negative when the alert came first.", delays)
	// Named impact signals: each one's windows, by state, and from when it
	// keeps the record.
	if ss := signals(r); len(ss) > 0 {
		var windows, starts []string
		for _, sg := range ss {
			for _, state := range states {
				windows = append(windows, fmt.Sprintf(`lapilli_impact_windows{signal="%s",state="%s"} %d`, escape(sg.Name), state, counts[[2]string{state, "signal " + sg.Name}]))
			}
			if !sg.Start.IsZero() && sg.Record {
				starts = append(starts, fmt.Sprintf(`lapilli_impact_signal_start_timestamp_seconds{signal="%s"} %d`, escape(sg.Name), sg.Start.Unix()))
			}
		}
		family("lapilli_impact_windows", "Impact windows in the period, by the named signal that found them: caught, caught only by noisy rules, or missed.", windows)
		family("lapilli_impact_signal_start_timestamp_seconds", "From when each named impact signal keeps the record of the firings it could have seen, in Unix seconds.", starts)
	}
	// Not run yet, it has no time to give: a dashboard shows none, not
	// the year 1.
	if !now.IsZero() {
		family("lapilli_last_run_timestamp_seconds", "When lapilli last ran, in Unix seconds.", []string{fmt.Sprintf("lapilli_last_run_timestamp_seconds %d", now.Unix())})
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// escape is a label's value as Prometheus's text format writes it, a
// control character (an escape sequence) and a direction mark, embedding,
// override or isolate (what rules.Shown takes out) said as Clean says it:
// a name comes from whoever writes rules, or from an API. Any other format
// character is as it is: the joiners names in Persian, Indic scripts or
// emoji are written with, which ALERTS has as they are.
func escape(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || rules.Turns(r) }) < 0 {
		return labelEscaper.Replace(s)
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || rules.Turns(r) {
			fmt.Fprintf(&b, "\\u{%x}", r)
			continue
		}
		b.WriteRune(r)
	}
	return labelEscaper.Replace(b.String())
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// LabelValue is a label's value as Prometheus's text format writes it, for
// /metrics and --metrics alike (escape).
func LabelValue(s string) string { return escape(s) }

// UnseenText says, for a person, what Unseen's code means a replay can't
// see.
func UnseenText(code string) string {
	if day, ok := strings.CutPrefix(code, rules.UnseenRetention+":"); ok {
		return "New Relic no longer keeps the data it reads from before " + day + ": it is replayed from then"
	}
	switch code {
	case rules.UnseenArrival:
		return "it is a New Relic condition, replayed on its data as New Relic keeps it now, by each point's own time: points that came too late for it then, or too early, are counted now; it is dated by its data, as New Relic dates an incident, though New Relic told of it only once the window and its delay had passed"
	case rules.UnseenSignalLoss:
		return "it opens or closes on loss of signal, which New Relic times by when data arrives, and the replay by the data's own time"
	case rules.UnseenFacets:
		return "it has more facets than one answer of New Relic's holds (5,000): those past it aren't replayed"
	case rules.UnseenLate:
		return "it reads a cloud's own metrics, which often arrive minutes after their time: without --late, the replay reads them as filled in since"
	case rules.UnseenOther:
		return "it has a query on another data source than its condition's, which isn't replayed: whenever that returns nothing, Grafana takes the rule as having no data"
	case rules.UnseenFailed:
		return "a query outside its condition failed when it was replayed: whether that returned anything, which Grafana's no data hangs on, isn't known"
	case rules.UnseenLimit:
		return "its group has a limit, which the replay doesn't hold it to: past as many alerts at once, Prometheus drops them all"
	case rules.UnseenPoints:
		return "a Datadog monitor, replayed on its metric at the interval the replay asks, with the window's aggregate over those intervals; Datadog doesn't document the points its own evaluation reads"
	case rules.UnseenHostDelay:
		return "its new host delay is replayed as its new group delay: which hosts were new to Datadog isn't in a metric's history"
	case rules.UnseenRecoveries:
		return "it has both a critical and a warning recovery threshold: what a value between the warning threshold and its recovery does, coming down from Alert, isn't documented, and the replay holds it in Warn"
	case rules.UnseenVanished:
		return "a group stopped reporting while firing, and is held firing to the period's end, or until it reports again: Datadog drops a group without data after 24 hours, or sooner for monitors with many groups, and whether that sends a recovery needs a real account to see"
	case rules.UnseenDelay:
		return "its evaluation delay doesn't fall on the steps asked: it is replayed rounded down to 10 seconds"
	case rules.UnseenSearch:
		return "it searches Elasticsearch or OpenSearch through Grafana: the replay reads what the index holds now, not what it held when Grafana asked"
	case rules.UnseenSearchBare:
		return "it fired on a window with no documents before its query was seen to hold any: no data or no history"
	}
	return code
}

// unseen writes, of the rules replayed, how many can't be seen whole by a
// replay, and why: the names, for a few.
func unseen(w io.Writer, say Say, rs []RuleResult) {
	by := map[string][]string{}
	for _, rr := range rs {
		if rr.Unsupported != "" {
			continue
		}
		for _, u := range rr.Unseen {
			by[u] = append(by[u], Clean(rr.Rule))
		}
	}
	for _, code := range slices.Sorted(maps.Keys(by)) {
		names := by[code]
		list := strings.Join(names[:min(len(names), 5)], ", ")
		if len(names) > 5 {
			list = say("%s and %d more", list, len(names)-5)
		}
		var line string
		switch code {
		case rules.UnseenLate:
			line = say("%d rules read a cloud's own metrics, which often arrive minutes late: without --late, they are replayed as filled in since (%s).", len(names), list)
		case rules.UnseenOther:
			line = say("%d Grafana rules have a query on another data source than their condition's, which isn't replayed: whenever it returns nothing, Grafana takes the rule as having no data (%s).", len(names), list)
		case rules.UnseenFailed:
			line = say("%d Grafana rules had a query outside their condition fail when replayed: whether it returned anything, which Grafana's no data hangs on, isn't known (%s).", len(names), list)
		case rules.UnseenLimit:
			line = say("%d rules are in a group with a limit, which the replay doesn't hold them to: past as many alerts at once, Prometheus drops them all (%s).", len(names), list)
		case rules.UnseenPoints:
			line = say("%d Datadog monitors are replayed on their metrics at the interval the replay asks, with the window's aggregate over those intervals: Datadog doesn't document the points its own evaluation reads (%s).", len(names), list)
		case rules.UnseenHostDelay:
			line = say("%d Datadog monitors have a new host delay, replayed as a new group delay: which hosts were new to Datadog isn't in a metric's history (%s).", len(names), list)
		case rules.UnseenRecoveries:
			line = say("%d Datadog monitors have both recovery thresholds: a value between the warning threshold and its recovery, coming down from Alert, is held in Warn, which Datadog doesn't document (%s).", len(names), list)
		case rules.UnseenVanished:
			line = say("%d Datadog monitors have a group that stopped reporting while firing, held firing until it reports again or the period ends: Datadog drops a group without data after 24 hours, or sooner for monitors with many groups, and whether that sends a recovery needs a real account to see (%s).", len(names), list)
		case rules.UnseenDelay:
			line = say("%d Datadog monitors have an evaluation delay that doesn't fall on the steps asked, replayed rounded down to 10 seconds (%s).", len(names), list)
		case rules.UnseenSearch:
			line = say("%d Grafana rules search Elasticsearch or OpenSearch: the replay reads what the index holds now, not what it held when Grafana asked (%s).", len(names), list)
		case rules.UnseenSearchBare:
			line = say("%d Grafana rules fired on a window with no documents before their query was seen to hold any, which may be no data or no history (%s).", len(names), list)
		case rules.UnseenArrival:
			line = say("%d rules are New Relic conditions, replayed on their data as New Relic keeps it now, by each point's own time: points that came too late for them then, or too early, are counted now; they are dated by their data, as New Relic dates an incident, though New Relic told of one only once its window and delay had passed (%s).", len(names), list)
		case rules.UnseenSignalLoss:
			line = say("%d rules open or close on loss of signal, which New Relic times by when data arrives, and the replay by the data's own time (%s).", len(names), list)
		case rules.UnseenFacets:
			line = say("%d rules have more facets than one answer of New Relic's holds (5,000): those past it aren't replayed (%s).", len(names), list)
		default:
			if day, ok := strings.CutPrefix(code, rules.UnseenRetention+":"); ok {
				line = say("%d rules read data New Relic no longer keeps from before %s: they are replayed from then (%s).", len(names), Clean(day), list)
				break
			}
			line = say("%d rules replayed in part, %s (%s).", len(names), Clean(code), list)
		}
		fmt.Fprintln(w, "\n"+line)
	}
	var searched []string
	for _, rr := range rs {
		if rr.SearchedBy != "" && rr.Unsupported == "" {
			searched = append(searched, fmt.Sprintf("%s (%s)", Clean(rr.Rule), Clean(rr.SearchedBy)))
		}
	}
	if len(searched) > 0 {
		list := strings.Join(searched[:min(len(searched), 5)], ", ")
		if len(searched) > 5 {
			list = say("%s and %d more", list, len(searched)-5)
		}
		fmt.Fprintln(w, "\n"+say("Searched through Grafana's query API: %s.", list))
	}
}

// NoLabelMark is what a loose catch (Catch.Loose) is marked with: no
// service, for a firing that lacks service; with several, their names
// after the one no: no service, team.
func NoLabelMark(lacked []string) string { return noLabelMarkIn(english, lacked) }

// noLabelMarkIn is NoLabelMark said by say.
func noLabelMarkIn(say Say, lacked []string) string {
	if len(lacked) == 0 {
		return say("no label")
	}
	return say("no %s", strings.Join(lacked, ", "))
}

// LackedOr is the labels the catch lacked, or, for a catch kept with none
// named (a report written before Lacked), those of the match.
func (c Catch) LackedOr(match []string) []string {
	if len(c.Lacked) > 0 {
		return c.Lacked
	}
	return match
}

// matchOf is the labels a report was matched on.
func matchOf(s *Settings) []string {
	if s == nil {
		return nil
	}
	return s.Match
}

// looseNamed is how many rules LooseNote names.
const looseNamed = 5

// LooseNote says, without --match-strict, how many catches were loose
// (Catch.Loose) and by which rules, as the line that follows the incidents
// table, naming the labels they lacked; "" when none were, or when
// --match-strict is given, or there is no --match.
func LooseNote(r *Report) string { return looseNoteIn(english, r) }

// looseNoteIn is LooseNote said by say.
func looseNoteIn(say Say, r *Report) string {
	if r.Settings == nil || r.Settings.MatchStrict || len(r.Settings.Match) == 0 {
		return ""
	}
	n := 0
	seen := map[string]bool{}
	var names, lacked []string
	for _, in := range r.Incidents {
		for _, c := range in.CaughtBy {
			if !c.Loose {
				continue
			}
			lacked = MergeLacked(lacked, c.LackedOr(r.Settings.Match))
			n++
			if !seen[c.Rule] {
				seen[c.Rule] = true
				names = append(names, Clean(c.Rule))
			}
		}
	}
	if n == 0 {
		return ""
	}
	slices.Sort(names)
	label := strings.Join(lacked, ", ")
	list := strings.Join(names, ", ")
	if more := len(names) - looseNamed; more > 0 {
		list = say("%s and %d more", strings.Join(names[:looseNamed], ", "), more)
	}
	if n == 1 {
		return say("! 1 catch was by a rule with no %s label, which agrees with any incident's: %s (--match-strict counts it as not caught).", label, list) + "\n"
	}
	if len(seen) == 1 {
		return say("! %d catches were by a rule with no %s label, which agrees with any incident's: %s (--match-strict counts them as not caught).", n, label, list) + "\n"
	}
	return say("! %d catches were by rules with no %s label, which agree with any incident's: %s (--match-strict counts them as not caught).", n, label, list) + "\n"
}

// DependencyMark is what a catch by dependency is marked with: via, then
// its path in call order, checkout → payments-db.
func DependencyMark(path []string) string { return dependencyMarkIn(english, path) }

// dependencyMarkIn is DependencyMark said by say.
func dependencyMarkIn(say Say, path []string) string {
	// A name the graph keeps holds no arrow, space or "," (graph.ValidName);
	// one from older records is written escaped, so no hop forges another.
	clean := make([]string, len(path))
	for i, v := range path {
		var b strings.Builder
		for _, r := range Clean(v) {
			if r == ' ' || graph.ValidName(string(r)) {
				b.WriteRune(r)
			} else {
				fmt.Fprintf(&b, `\u{%x}`, r)
			}
		}
		clean[i] = b.String()
	}
	return say("via %s", strings.Join(clean, " → "))
}

// The most rules, and metrics of a rule, OwnMetricNote names.
const (
	ownMetricRules = 5
	ownMetricNames = 3
)

// OwnMetricNote says how many catches were judged only by an impact signal
// that reads a metric the rule reads too (docs/design/ownmetric.md), and
// which rules had every catch judged so, as a line to follow the rules'
// table; "" when none was.
func OwnMetricNote(r *Report) string { return ownMetricNoteIn(english, r) }

// OwnMetricNoteIn is OwnMetricNote said by say: in the language of lapilli
// serve's digest.
func OwnMetricNoteIn(say Say, r *Report) string { return ownMetricNoteIn(say, r) }

// ownMetricNoteIn is OwnMetricNote said by say.
func ownMetricNoteIn(say Say, r *Report) string {
	if r.WhiteOwnMetric == 0 {
		return ""
	}
	caught := 0
	for _, rr := range r.Rules {
		caught += rr.White
	}
	var s string
	if caught == 1 {
		s = say("%d of the %d catch was judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be.", r.WhiteOwnMetric, caught)
	} else {
		s = say("%d of the %d catches were judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be.", r.WhiteOwnMetric, caught)
	}
	// The rules every catch of which was, most first, with the metrics.
	type entry struct {
		rule  string
		n     int
		names []string
	}
	var all []entry
	for _, rr := range r.Rules {
		if rr.White > 0 && rr.WhiteOwnMetric == rr.White {
			all = append(all, entry{rule: rr.Rule, n: rr.White})
		}
	}
	if len(all) == 0 {
		return s
	}
	for i := range all {
		for _, j := range r.Firings {
			if j.Rule == all[i].rule {
				all[i].names = append(all[i].names, j.OwnMetric...)
			}
		}
		slices.Sort(all[i].names)
		all[i].names = slices.Compact(all[i].names)
	}
	slices.SortStableFunc(all, func(a, b entry) int { return cmp.Or(b.n-a.n, strings.Compare(a.rule, b.rule)) })
	var list []string
	for i, e := range all {
		if i == ownMetricRules {
			break
		}
		parts := []string{fmt.Sprint(e.n)}
		if len(e.names) > 0 {
			ms := make([]string, len(e.names))
			for k, m := range e.names {
				ms[k] = Clean(m)
			}
			if more := len(ms) - ownMetricNames; more > 0 {
				parts = append(parts, say("%s and %d more", strings.Join(ms[:ownMetricNames], ", "), more))
			} else {
				parts = append(parts, strings.Join(ms, ", "))
			}
		}
		list = append(list, fmt.Sprintf("%s (%s)", Clean(e.rule), strings.Join(parts, ", ")))
	}
	names := strings.Join(list, ", ")
	if more := len(all) - ownMetricRules; more > 0 {
		names = say("%s and %d more", names, more)
	}
	if len(all) == 1 {
		return s + " " + say("Every catch of this rule was: %s.", names)
	}
	return s + " " + say("Every catch of these rules was: %s.", names)
}

// DependsNote says, of a report judged with a service graph (--depends),
// how many edges the graph had, and how many catches were by dependency
// and by which rules, as the line that follows the incidents table; ""
// with no graph. A graph that says everything calls everything makes every
// alert catch every incident, as dropping --match does: this is where it
// shows.
func DependsNote(r *Report) string { return dependsNoteIn(english, r) }

// dependsNoteIn is DependsNote said by say.
func dependsNoteIn(say Say, r *Report) string {
	if r.Settings == nil || r.Settings.Depends == nil {
		return ""
	}
	d := r.Settings.Depends
	if d.TooMany {
		return say("! --depends: the service graph had more than %d edges in an hour: it kept none, and no catch was by dependency. (It keeps at most %d edges and %d services an hour.)", DependsMaxEdges, DependsMaxEdges, DependsMaxNodes) + "\n"
	}
	if d.Over {
		return say("! --depends: some of the period was judged with no service graph, or with none for some of its hours: its incidents' windows held more edges than a judgement loads, or an hour more edges or services than are kept, and no catch there was by dependency.") + "\n"
	}
	n := 0
	seen := map[string]bool{}
	var names []string
	for _, in := range r.Incidents {
		for _, c := range in.CaughtBy {
			if len(c.Dependency) == 0 {
				continue
			}
			n++
			if !seen[c.Rule] {
				seen[c.Rule] = true
				names = append(names, Clean(c.Rule))
			}
		}
	}
	var g string
	if d.Edges == 1 {
		g = say("the service graph had %d edge", d.Edges)
	} else {
		g = say("the service graph had %d edges", d.Edges)
	}
	// How much it widened the rules' precision: firings white by it alone.
	wide := 0
	for _, ru := range r.Rules {
		wide += ru.WhiteByDependency
	}
	widened := ""
	switch {
	case wide == 1:
		widened = " " + say("It made %d firing white that no labels or link caught.", wide)
	case wide > 1:
		widened = " " + say("It made %d firings white that no labels or link caught.", wide)
	}
	if n == 0 && wide == 0 {
		return say("  --depends: %s; no catch was by dependency.", g) + "\n"
	}
	if n == 0 {
		return say("  --depends: %s; no catch was by dependency, where its rules had one by labels.", g) + widened + "\n"
	}
	slices.Sort(names)
	list := strings.Join(names, ", ")
	if more := len(names) - looseNamed; more > 0 {
		list = say("%s and %d more", strings.Join(names[:looseNamed], ", "), more)
	}
	if n == 1 {
		return say("! 1 catch was by dependency, a rule on a service the incident's depends on (%s): %s.", g, list) + widened + "\n"
	}
	return say("! %d catches were by dependency, rules on a service an incident's depends on (%s): %s.", n, g, list) + widened + "\n"
}

// caughtNone names the rules of a table of suggestions that caught no
// incident in the period: "still catching" says nothing of them.
func caughtNone(w io.Writer, say func(string, ...any) string, ss []Suggestion) {
	var names []string
	for _, s := range ss {
		if s.Incidents == 0 {
			names = append(names, Clean(s.Rule))
		}
	}
	if len(names) > 0 {
		fmt.Fprintln(w, say("Caught no incident then, so what this would miss isn't known: %s.", strings.Join(names, ", ")))
	}
}
