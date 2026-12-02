package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// lapilli verdict --compare has no ledger: no track record, in text,
// Markdown or JSON.
func TestCompareNoTrackRecord(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesWith := func(forDur string) string {
		return "groups:\n  - name: shop\n    rules:\n      - alert: CheckoutErrors\n        expr: errors > 5\n        for: " + forDur + "\n"
	}
	inPlace := write(t, "base.yaml", rulesWith("5m"))
	slower := write(t, "slower.yaml", rulesWith("2h"))
	for _, extra := range [][]string{nil, {"--markdown"}, {"--json"}} {
		var out, errs strings.Builder
		args := append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--since", "14d", "--rules", slower, "--compare", inPlace}, extra...)
		if code := run(args, &out, &errs); code != 0 {
			t.Fatalf("%v: exit %d\n%s", extra, code, errs.String())
		}
		if s := strings.ToLower(out.String()); out.Len() == 0 || strings.Contains(s, "track record") || strings.Contains(s, "track_record") {
			t.Errorf("%v: a track record, or no output:\n%s", extra, out.String())
		}
	}
}
