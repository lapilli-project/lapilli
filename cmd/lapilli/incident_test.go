package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// --incident shows one incident of --incidents: the period is around it
// unless one is given, every incident is judged, and the report is its
// catches, what fired after it and its near misses, as text or JSON; with
// --compare, each side's catches and the change.
func TestVerdictIncident(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesWith := func(forDur string) string {
		return `groups:
  - name: shop
    rules:
      - alert: CheckoutErrors
        expr: errors > 5
        for: ` + forDur + `
      - alert: Quiet
        expr: never
`
	}
	inPlace := write(t, "base.yaml", rulesWith("5m"))
	sooner := write(t, "sooner.yaml", rulesWith("1m"))
	slower := write(t, "slower.yaml", rulesWith("2h"))
	at := func(d time.Duration) string { return t0.Add(d).Format(time.RFC3339) }
	// INC-7 is the hour CheckoutErrors holds; INC-8 is another, hours
	// before, which the period around INC-7 leaves out; INC-9 another
	// still, no rule catches.
	incidents := write(t, "incidents.yaml", fmt.Sprintf(`incidents:
  - id: INC-7
    title: Checkout down
    start: %s
    end: %s
    labels: {service: checkout}
  - id: INC-8
    title: Cart slow
    start: %s
    end: %s
  - id: INC-9
    start: %s
`, at(-3*time.Hour), at(-2*time.Hour), at(-9*time.Hour), at(-8*time.Hour), at(-3*time.Hour+10*time.Minute)))
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	// The period is the incident, its lead (15m) and an hour before it,
	// and an hour after it.
	code, out, errs := lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-7")
	for _, want := range []string{
		"Lapilli  2026-11-01 19:45 → 2026-11-01 23:00 UTC\n",
		"Incident INC-7 Checkout down\n",
		"  from 2026-11-01 21:00 to 2026-11-01 22:00 (1h)\n",
		"  labels service=checkout\n",
		"caught by\n  CheckoutErrors +5m\n",
	} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, no %q in\n%s\n%s", code, want, out, errs)
		}
	}
	// Only the one incident is shown, and no stones.
	for _, not := range []string{"INC-8", "INC-9", "Cart slow", "RULE", "NOTHING", "FIRINGS"} {
		if strings.Contains(out, not) {
			t.Errorf("%q shown in\n%s", not, out)
		}
	}

	// The rule's "for" longer than the hour it held: a near miss, of this
	// incident alone; INC-9, which nothing caught either, has none shown.
	code, out, errs = lapilli("--rules", slower, "--incidents", incidents, "--incident", "INC-7")
	if code != 0 || !strings.Contains(out, "✗ nothing fired") || !strings.Contains(out, "Rules that nearly caught them") ||
		!strings.Contains(out, "INC-7") || strings.Contains(out, "INC-9") || strings.Contains(out, "NOTHING") {
		t.Errorf("near miss: exit %d\n%s\n%s", code, out, errs)
	}
	// The steps that look at the rules over the period are skipped: no
	// longer "for", no rules that read nothing.
	for _, not := range []string{"Quiet", "longer", "read nothing", "no series"} {
		if strings.Contains(out, not) {
			t.Errorf("%q in\n%s", not, out)
		}
	}

	// JSON: the incident, the period and the lists.
	code, out, errs = lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-7", "--json")
	var got struct {
		Incident struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"incident"`
		From, To   time.Time
		CaughtBy   []struct{ Rule string } `json:"caught_by"`
		FiredAfter json.RawMessage         `json:"fired_after"`
		NearMisses json.RawMessage         `json:"near_misses"`
		NotKnown   bool                    `json:"not_known"`
		Before     json.RawMessage         `json:"before"`
	}
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(out), &raw); err != nil || json.Unmarshal([]byte(out), &got) != nil {
		t.Fatalf("exit %d: not JSON: %v\n%s\n%s", code, err, out, errs)
	}
	for _, k := range []string{"incident", "from", "to", "caught_by", "fired_after", "near_misses", "not_known"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("no %s in\n%s", k, out)
		}
	}
	if code != 0 || got.Incident.ID != "INC-7" || len(got.CaughtBy) != 1 || got.CaughtBy[0].Rule != "CheckoutErrors" ||
		!got.From.Equal(t0.Add(-3*time.Hour-75*time.Minute)) || !got.To.Equal(t0.Add(-time.Hour)) || got.Before != nil {
		t.Errorf("JSON: exit %d, %+v\n%s", code, got, out)
	}

	// An incident with no end lasts as long as --unknown-length says, and
	// the period ends an hour after.
	if code, out, _ = lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-9"); code != 0 ||
		!strings.Contains(out, "no end written down") || !strings.Contains(out, "→ 2026-11-01 23:10 UTC") {
		t.Errorf("INC-9: exit %d\n%s", code, out)
	}

	// An id the file doesn't have fails the run, naming the file.
	code, _, errs = lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-1")
	if code != 1 || !strings.Contains(errs, "--incident INC-1: no incident with that id in "+incidents) {
		t.Errorf("unknown id: exit %d\n%s", code, errs)
	}

	// With a period given, the incident must start in it.
	code, _, errs = lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-7", "--from", at(-12*time.Hour), "--to", at(-6*time.Hour))
	if code != 1 || !strings.Contains(errs, "--incident INC-7 starts at 2026-11-01T21:00:00Z, outside the period") {
		t.Errorf("outside the period: exit %d\n%s", code, errs)
	}
	code, out, errs = lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-7", "--from", at(-4*time.Hour), "--to", at(-1*time.Hour))
	if code != 0 || !strings.Contains(out, "Lapilli  2026-11-01 20:00 → 2026-11-01 23:00 UTC\n") || !strings.Contains(out, "CheckoutErrors +5m") {
		t.Errorf("inside the period: exit %d\n%s\n%s", code, out, errs)
	}
	// --since is a period too.
	if code, _, errs = lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-8", "--since", "1d"); code != 0 {
		t.Errorf("--since: exit %d\n%s", code, errs)
	}
	if code, _, errs = lapilli("--rules", inPlace, "--incidents", incidents, "--incident", "INC-8", "--since", "1h"); code != 1 || !strings.Contains(errs, "outside the period") {
		t.Errorf("--since 1h: exit %d\n%s", code, errs)
	}

	// With --compare: each side, and the change.
	for _, c := range []struct {
		rules, compare, line string
	}{
		{sooner, inPlace, "Caught both ways: the first catch comes 4m sooner after the change."},
		{inPlace, sooner, "Caught both ways: the first catch comes 4m later after the change."},
		{slower, inPlace, "Lost: CheckoutErrors caught it before the change, and no rule catches it after."},
		{inPlace, slower, "Gained: CheckoutErrors catches it after the change, and no rule did before."},
	} {
		code, out, errs = lapilli("--rules", c.rules, "--compare", c.compare, "--incidents", incidents, "--incident", "INC-7")
		if code != 0 || !strings.Contains(out, "before\n") || !strings.Contains(out, "after\n") || !strings.Contains(out, c.line+"\n") ||
			strings.Contains(out, "INC-9") || strings.Contains(out, "Rules compared") {
			t.Errorf("%s: exit %d\n%s\n%s", c.line, code, out, errs)
		}
	}
	code, out, _ = lapilli("--rules", sooner, "--compare", inPlace, "--incidents", incidents, "--incident", "INC-7", "--json")
	var cmpGot struct {
		Change   string `json:"change"`
		SoonerNS int64  `json:"sooner_ns"`
		Before   struct {
			CaughtBy []struct{ Rule string } `json:"caught_by"`
		}
		After struct {
			CaughtBy []struct{ Rule string } `json:"caught_by"`
		}
		CaughtBy json.RawMessage `json:"caught_by"`
	}
	if err := json.Unmarshal([]byte(out), &cmpGot); err != nil || code != 0 || cmpGot.Change != "caught_both" || cmpGot.SoonerNS != int64(4*time.Minute) ||
		len(cmpGot.Before.CaughtBy) != 1 || len(cmpGot.After.CaughtBy) != 1 || cmpGot.CaughtBy != nil {
		t.Errorf("--compare --json: exit %d, %v\n%s", code, err, out)
	}
	// Nothing caught either way, and --fail-missed as ever.
	if code, out, _ = lapilli("--rules", inPlace, "--compare", inPlace, "--incidents", incidents, "--incident", "INC-9"); code != 0 {
		t.Errorf("unchanged: exit %d\n%s", code, out)
	}
	code, out, errs = lapilli("--rules", slower, "--compare", inPlace, "--incidents", incidents, "--incident", "INC-7", "--fail-missed")
	if code != 1 || !strings.Contains(out, "Lost: CheckoutErrors") || !strings.Contains(errs, "(--fail-missed)") {
		t.Errorf("--fail-missed: exit %d\n%s\n%s", code, out, errs)
	}
	if code, _, errs = lapilli("--rules", sooner, "--compare", inPlace, "--incidents", incidents, "--incident", "INC-7", "--fail-missed"); code != 0 {
		t.Errorf("--fail-missed, nothing lost: exit %d\n%s", code, errs)
	}
}

// --incident is refused with what shows a period's rules or goes somewhere
// else, and with no --incidents; lapilli serve doesn't take it.
func TestVerdictIncidentRefused(t *testing.T) {
	alone(t)
	rules := write(t, "base.yaml", "groups:\n  - name: shop\n    rules:\n      - alert: CheckoutErrors\n        expr: errors > 5\n")
	incidents := write(t, "incidents.yaml", "incidents:\n  - id: INC-7\n    start: 2026-11-01T21:00:00Z\n")
	hook := write(t, "hook", "https://hooks.example.test/x\n")
	base := []string{"verdict", "--prometheus", "http://p", "--rules", rules, "--incidents", incidents, "--incident", "INC-7"}
	for _, c := range []struct {
		args []string
		said string
	}{
		{[]string{"--markdown"}, "--incident doesn't go with --markdown: "},
		{[]string{"--csv"}, "--incident doesn't go with --csv: "},
		{[]string{"--metrics"}, "--incident doesn't go with --metrics: "},
		{[]string{"--push", "http://gateway"}, "--incident doesn't go with --push: "},
		{[]string{"--slack-webhook-file", hook}, "--incident doesn't go with --slack-webhook-file: "},
		{[]string{"--draft-expectations", "draft.yaml"}, "--incident doesn't go with --draft-expectations: "},
		{[]string{"--expect", "expect.yaml"}, "--incident doesn't go with --expect, --expect-before, --fail-expectations and --fail-no-expectation: "},
		{[]string{"--fail-expectations"}, "--incident doesn't go with --expect, "},
		{[]string{"--redact"}, "--incident doesn't go with --redact: "},
		{[]string{"--check-replay"}, "--incident doesn't go with --check-replay and --check-content: "},
		{[]string{"--sweep", "CheckoutErrors"}, "--incident doesn't go with --sweep: "},
		{[]string{"--compare", rules, "--by-week"}, "--incident doesn't go with --by-week: "},
	} {
		var out, errs strings.Builder
		if code := run(append(slicesClone(base), c.args...), &out, &errs); code != 2 || !strings.Contains(errs.String(), c.said) {
			t.Errorf("%v: exit %d\n%s", c.args, code, errs.String())
		}
	}
	// No file of incidents to pick it from.
	var out, errs strings.Builder
	if code := run([]string{"verdict", "--prometheus", "http://p", "--rules", rules, "--impact", "impact", "--incident", "INC-7"}, &out, &errs); code != 2 ||
		!strings.Contains(errs.String(), "--incident needs --incidents") {
		t.Errorf("no --incidents: exit %d\n%s", code, errs.String())
	}
	errs.Reset()
	if code := run([]string{"serve", "--rules", rules, "--prometheus", "http://p", "--incident", "INC-7"}, &out, &errs); code != 2 ||
		!strings.Contains(errs.String(), "lapilli serve doesn't take --incident") {
		t.Errorf("serve: exit %d\n%s", code, errs.String())
	}
}
