package verdict

import (
	"testing"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
)

// A rule searched on one side and not replayed on the other is left out of
// both; one paused, or not searched, is compared as it was. The reports
// given aren't changed.
func TestCompareSearchedOnOneSide(t *testing.T) {
	left := rules.SearchLeftOut + "its search failed"
	for _, tc := range []struct {
		name, searchedBy, other string
		out                     bool
	}{
		{"left out", "Elasticsearch plugin 1", left, true},
		{"not replayable as written", "Elasticsearch plugin 1", "no PromQL expr", true},
		{"paused", "Elasticsearch plugin 1", rules.Paused, false},
		{"not searched", "", left, false},
	} {
		for _, searchedFirst := range []bool{true, false} {
			on := &Report{Unjudged: 1,
				Rules:     []RuleResult{{Rule: "R", Firings: 2, Unjudged: 1, Replayed: true, SearchedBy: tc.searchedBy}},
				Firings:   []Judged{{Firing: firing.Firing{Rule: "R"}}, {Firing: firing.Firing{Rule: "R"}}},
				Incidents: []IncidentResult{{CaughtBy: []Catch{{Rule: "R"}}}}}
			off := &Report{Rules: []RuleResult{{Rule: "R", Unsupported: tc.other}}, Incidents: []IncidentResult{{}}}
			before, after := on, off
			if !searchedFirst {
				before, after = off, on
			}
			c := Compare(before, after, []string{"R"}, 0)
			rc := c.Rules[0]
			got, kept := rc.Before, c.Before
			if !searchedFirst {
				got, kept = rc.After, c.After
			}
			stripped := got.Unsupported != "" && got.Firings == 0 && len(kept.Firings) == 0 && kept.Unjudged == 0 &&
				len(kept.Incidents[0].CaughtBy) == 0 && kept.Incidents[0].NotKnown && len(c.Incidents) == 0
			if stripped != tc.out {
				t.Errorf("%s, searched first %v: %+v %+v", tc.name, searchedFirst, got, kept)
			}
			if on.Rules[0].Unsupported != "" || len(on.Firings) != 2 || len(on.Incidents[0].CaughtBy) != 1 {
				t.Errorf("%s: the report given changed", tc.name)
			}
		}
	}
}
