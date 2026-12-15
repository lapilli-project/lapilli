package nrql

import (
	"slices"
	"testing"
)

// An attribute keeps its name however its parts are quoted: it is a label's
// name. Anything else is facet_N, by its place.
func TestFacetAttributeNames(t *testing.T) {
	for _, c := range []struct{ facet, want string }{
		{"host", "host"},
		{"tags.team", "tags.team"},
		{"`tags.team`", "tags.team"},
		{"tags.`team`", "tags.team"},
		{"tags.`my team`", "tags.my team"},
		{"`tags`.team", "tags.team"},
		{"`tags`.`team`", "tags.team"},
		{"tags . team", "facet_1"},
		{"tags. `team`", "facet_1"},
		{"host `team`", "facet_1"},
		{"tags.", "facet_1"},
		{"concat(tags.`team`, 'x')", "facet_1"},
	} {
		q, err := Parse("SELECT count(*) FROM Transaction FACET " + c.facet)
		if err != nil {
			t.Errorf("%s: %v", c.facet, err)
			continue
		}
		if !slices.Equal(q.Facets, []string{c.want}) {
			t.Errorf("%s is named %q, want %q", c.facet, q.Facets, c.want)
		}
	}
}
