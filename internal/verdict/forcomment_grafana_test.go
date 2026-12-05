package verdict

import (
	"strings"
	"testing"

	"lapilli.dev/internal/sse"
)

// A comment gives one wording to each kind of error a Grafana rule's
// evaluation ends in: no label of a series the rule read, and no limit the
// deployment was given.
func TestForCommentWordsGrafanaErrorsWithoutLabelsOrLimit(t *testing.T) {
	for name, c := range map[string]struct{ why, want string }{
		"repeated": {(&sse.RepeatedError{Labels: map[string]string{"customer": "acme-secret"}}).Error(), grafanaWhyRepeated},
		"limit":    {(&sse.LimitError{Step: "M", Limit: 987654321}).Error(), grafanaWhyLimit},
		"other":    {"something with acme-secret", grafanaWhyOther},
	} {
		rr := &RuleResult{Rule: "Q", GrafanaErrors: &GrafanaErrors{Count: 3, Why: c.why}}
		own := &RuleResult{Rule: "Q", GrafanaErrors: rr.GrafanaErrors}
		cmp := &Comparison{Rules: []RuleChange{{Rule: "Q", Before: rr}}, After: &Report{Rules: []RuleResult{*own}}}
		ForComment(cmp, "", func(s string) string { return s }, nil)
		for _, got := range []*GrafanaErrors{rr.GrafanaErrors, cmp.After.Rules[0].GrafanaErrors} {
			if got.Why != c.want || got.Count != 3 || strings.Contains(got.Why, "acme") || strings.Contains(got.Why, "987654321") {
				t.Errorf("%s: %+v, want %q", name, got, c.want)
			}
		}
		if own.GrafanaErrors.Why != c.why {
			t.Errorf("%s: the caller's own result was changed", name)
		}
	}
}
