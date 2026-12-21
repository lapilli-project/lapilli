package verdict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
)

func noRecordSignalFalse() *bool { f := false; return &f }

// A rule an entry ties only to a signal that keeps no record (payments) is
// is never judged by reading it: its firings that catch nothing, with no
// incident written down and no window of it in the two weeks before, are
// unjudged, and the report counts them apart, as a part of unjudged. Those of a rule
// tied to a signal that keeps the record, of one that says judged: false,
// and one an incident written down judges, are not in it.
func TestUnjudgedNoRecordSignalCounted(t *testing.T) {
	o := signalOpts(
		RuleEntry{Rules: "^Stand", Signals: []string{"payments"}},
		RuleEntry{Rules: "^Real", Signals: []string{"errors"}},
		RuleEntry{Rules: "^Skip", Judged: noRecordSignalFalse()},
	)
	fs := []firing.Firing{
		fire("StandIn", 10), fire("StandIn", 30), fire("StandIn", 50), // the third is in an incident
		fire("Real", 12),
		fire("Skip", 14),
	}
	written := incident.Incident{ID: "INC-1", Start: sigAt(49.9), End: sigAt(51)}
	rep := Judge(nil, fs, []incident.Incident{written}, o)
	if rep.UnjudgedNoRecordSignal != 2 {
		t.Fatalf("report: %d unjudged for want of a signal that keeps a record, want 2 (unjudged %d)", rep.UnjudgedNoRecordSignal, rep.Unjudged)
	}
	for rule, want := range map[string]int{"StandIn": 2, "Real": 0, "Skip": 0} {
		if got := ruleOf(rep, rule).UnjudgedNoRecordSignal; got != want {
			t.Errorf("%s: %d, want %d", rule, got, want)
		}
	}
	// A part of unjudged, which keeps its meaning: the two of StandIn, and
	// Skip's one (judged by nothing), which the INC-1 doesn't judge either.
	if got := ruleOf(rep, "StandIn").Unjudged; got != 2 {
		t.Errorf("StandIn unjudged %d, want 2", got)
	}
	if rep.Unjudged < rep.UnjudgedNoRecordSignal {
		t.Errorf("unjudged %d is less than its part %d", rep.Unjudged, rep.UnjudgedNoRecordSignal)
	}
	var b bytes.Buffer
	if err := json.NewEncoder(&b).Encode(rep); err != nil || !strings.Contains(b.String(), `"unjudged_no_record_signal":2`) {
		t.Errorf("json: %v %s", err, b.String()[:min(b.Len(), 200)])
	}
}

// The text says why: the firings of rules judged only by a signal that
// keeps no record say so, and the others the sentence they had; with every
// firing of the first kind, no incident is said to be missing.
func TestUnjudgedNoRecordSignalText(t *testing.T) {
	entries := []RuleEntry{{Rules: "^Stand", Signals: []string{"payments"}}, {Rules: "^Other", Signals: []string{"errors", "probe"}}}
	say := func(fs ...firing.Firing) string {
		var b bytes.Buffer
		rep := Judge(nil, fs, nil, signalOpts(entries...))
		if err := Text(&b, rep, time.UTC); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	// Only such firings: the new sentence, none of the wrong reasons.
	only := say(fire("StandIn", 10), fire("StandIn", 20))
	for _, want := range []string{fmt.Sprintf(NoRecordSignalText, 2, 2), "judged: false"} {
		if !strings.Contains(only, want) {
			t.Errorf("only such firings, no %q in:\n%s", want, only)
		}
	}
	for _, not := range []string{"No incident was written down", "came with no incident written down", "no window of a signal"} {
		if strings.Contains(only, not) {
			t.Errorf("only such firings, %q in:\n%s", not, only)
		}
	}
	// Some of both: each says its own count, of all the firings.
	// OtherRule's signals aren't all read by hour 10: unjudged, but waiting.
	mixed := say(fire("StandIn", 10), fire("OtherRule", 10, "service", "search", "team", "find"), fire("OtherRule", 20, "service", "search", "team", "find"),
		fire("OtherRule", 80, "service", "search", "team", "find")) // both read by then: judged
	if !strings.Contains(mixed, fmt.Sprintf(NoRecordSignalText, 1, 4)) {
		t.Errorf("mixed, no sentence of the stand-in's one of four:\n%s", mixed)
	}
	if !strings.Contains(mixed, fmt.Sprintf(SomeUnjudgedSignalsText, 2, 4)) || strings.Contains(mixed, fmt.Sprintf(SomeUnjudgedSignalsText, 3, 4)) {
		t.Errorf("mixed, the other sentence should count the two that wait, not the stand-in's:\n%s", mixed)
	}
}

// Reading a signal that keeps no record never judges a firing, but an
// incident written down, or a window of that signal, in the two weeks
// before it does: such a firing of the stand-in's rule that caught nothing
// is black and judged, and isn't counted as one judged by nothing.
func TestStandInJudgedByIncidentOrWindowBefore(t *testing.T) {
	entries := []RuleEntry{{Rules: "^Stand", Signals: []string{"payments"}}}
	cart := func(h float64) firing.Firing { return fire("StandIn", h, "service", "cart", "team", "shop") }
	written := incident.Incident{ID: "INC-1", Start: sigAt(10), End: sigAt(11), Labels: incident.Labels{"service": {"checkout"}, "team": {"shop"}}}
	win := window("payments", []string{}, 20, 20.5, nil)
	for _, c := range []struct {
		name   string
		incs   []incident.Incident
		at     float64
		judged bool
	}{
		{"an incident written down, a week before", []incident.Incident{written}, 10 + 7*24, true},
		{"an incident written down, three weeks before", []incident.Incident{written}, 10 + 21*24, false},
		{"a window of the signal, a week before", []incident.Incident{win}, 20 + 7*24, true},
		{"a window of the signal, three weeks before", []incident.Incident{win}, 20 + 21*24, false},
		{"nothing before", nil, 10 + 7*24, false},
	} {
		o := signalOpts(entries...)
		o.To = sigT0.Add(30 * 24 * time.Hour)
		rep := Judge(nil, []firing.Firing{cart(c.at)}, c.incs, o)
		r := ruleOf(rep, "StandIn")
		if got := !rep.Firings[0].NoRecord; got != c.judged || rep.Firings[0].White || r.Black != 1 {
			t.Errorf("%s: judged %v white %v black %d, want judged %v and black", c.name, got, rep.Firings[0].White, r.Black, c.judged)
		}
		wantNo := 0
		if !c.judged {
			wantNo = 1
		}
		if r.UnjudgedNoRecordSignal != wantNo || rep.UnjudgedNoRecordSignal != wantNo || r.Unjudged != wantNo {
			t.Errorf("%s: unjudged %d, of them by a signal that keeps no record %d (report %d), want %d", c.name, r.Unjudged, r.UnjudgedNoRecordSignal, rep.UnjudgedNoRecordSignal, wantNo)
		}
	}
}

// The sentence says what is true of such firings: no claim that nothing
// judges them, and the ways to be judged, or left out of judging.
func TestNoRecordSignalTextIsTrue(t *testing.T) {
	if strings.Contains(NoRecordSignalText, "nothing judges") || strings.Contains(NoRecordSignalText, "for good") {
		t.Errorf("claims nothing judges them: %s", NoRecordSignalText)
	}
	for _, want := range []string{"no incident written down", "no window of those signals in the two weeks before", "Reading such a signal for longer doesn't judge them", "judged: false"} {
		if !strings.Contains(NoRecordSignalText, want) {
			t.Errorf("no %q in %s", want, NoRecordSignalText)
		}
	}
}
