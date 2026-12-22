package verdict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func keepReport() *Report {
	rr := func(n string, firings int) RuleResult {
		return RuleResult{Rule: n, Firings: firings, White: firings, Replayed: true, Refired: firings - 1}
	}
	return &Report{From: t0, To: t0.Add(24 * time.Hour), Rules: []RuleResult{rr("CrashLoop", 24)}, Incidents: []IncidentResult{}, Firings: []Judged{},
		KeepSuggestions: []Suggestion{{Rule: "CrashLoop", KeepFiringFor: 0, NewKeepFiringFor: 30 * time.Minute, Before: rr("CrashLoop", 24), After: rr("CrashLoop", 4), Incidents: 2}}}
}

func TestKeepSuggestionsText(t *testing.T) {
	var b bytes.Buffer
	if err := Text(&b, keepReport(), time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	heading := "Rules that fired again soon after resolving, that a keep_firing_for would hold as one alert, still catching every incident they caught:"
	i := strings.Index(out, heading)
	if i < 0 {
		t.Fatalf("no heading in:\n%s", out)
	}
	rows := strings.Split(strings.TrimSpace(out[i+len(heading):]), "\n")
	got := []string{}
	for _, r := range rows[:2] {
		got = append(got, strings.Join(strings.Fields(r), " "))
	}
	want := []string{"RULE KEEP_FIRING_FOR FIRED INCIDENTS RESOLVES LATER BY", "CrashLoop 0s → 30m 24 → 4 2 30m"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("table %q, want %q", got, want)
	}
	// With none, no table.
	r := keepReport()
	r.KeepSuggestions = nil
	b.Reset()
	if err := Text(&b, r, time.UTC); err != nil || strings.Contains(b.String(), "keep_firing_for") {
		t.Errorf("a report with no keep suggestion says %q (%v)", b.String(), err)
	}
}

// The longer "for"s keep their own list and field names: a keep is not in
// suggestions.
func TestKeepSuggestionsJSON(t *testing.T) {
	r := keepReport()
	r.Suggestions = []Suggestion{{Rule: "CrashLoop", NewFor: 10 * time.Minute}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var keeps, fors []map[string]any
	json.Unmarshal(m["keep_firing_for_suggestions"], &keeps)
	json.Unmarshal(m["suggestions"], &fors)
	if len(keeps) != 1 || keeps[0]["new_keep_firing_for_ns"] != float64(30*time.Minute) || keeps[0]["rule"] != "CrashLoop" ||
		keeps[0]["incidents"] != float64(2) || keeps[0]["later_ns"] != float64(0) || keeps[0]["before"] == nil || keeps[0]["after"] == nil {
		t.Errorf("keep suggestions %v", keeps)
	}
	if _, ok := keeps[0]["keep_firing_for_ns"]; ok {
		t.Errorf("a keep of 0 is left out: %v", keeps[0])
	}
	if len(fors) != 1 || fors[0]["new_for_ns"] != float64(10*time.Minute) || fors[0]["new_keep_firing_for_ns"] != nil {
		t.Errorf("suggestions %v", fors)
	}
	var none map[string]json.RawMessage
	r.KeepSuggestions = nil
	b, _ = json.Marshal(r)
	json.Unmarshal(b, &none)
	if _, ok := none["keep_firing_for_suggestions"]; ok {
		t.Errorf("empty, it is left out: %s", b)
	}
}

func TestKeepSuggestionsRedacted(t *testing.T) {
	r := keepReport()
	x := NewRedactor([]byte("a key to try"))
	red := x.Report(r)
	if len(red.KeepSuggestions) != 1 {
		t.Fatalf("%+v", red.KeepSuggestions)
	}
	alias := x.aliases["rule"]["CrashLoop"]
	s := red.KeepSuggestions[0]
	if s.Rule == "CrashLoop" || s.Rule != alias || s.Before.Rule != alias || s.After.Rule != alias || s.Rule != red.Rules[0].Rule {
		t.Errorf("%+v, want the rule aliased as the rules are (%s)", s, alias)
	}
	var b bytes.Buffer
	if err := Text(&b, red, time.UTC); err != nil || strings.Contains(b.String(), "CrashLoop") || !strings.Contains(b.String(), alias) {
		t.Errorf("redacted text: %q %v", b.String(), err)
	}
}

// Sorted as the rules they are of: the most firings first, then by alias.
func TestKeepSuggestionsRedactedOrder(t *testing.T) {
	r := keepReport()
	small := RuleResult{Rule: "ZetaSmall", Firings: 12, Replayed: true}
	big := RuleResult{Rule: "AlphaBig", Firings: 40, Replayed: true}
	r.Rules = append(r.Rules, small, big)
	r.KeepSuggestions = []Suggestion{{Rule: "ZetaSmall", NewKeepFiringFor: 5 * time.Minute, Before: small}, {Rule: "AlphaBig", NewKeepFiringFor: 5 * time.Minute, Before: big}}
	red := NewRedactor([]byte("a key to try")).Report(r)
	if red.KeepSuggestions[0].Before.Firings != 40 {
		t.Errorf("%+v, want the rule with 40 firings first", red.KeepSuggestions)
	}
}
