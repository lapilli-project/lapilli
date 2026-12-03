package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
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
	if code != 0 || !strings.Contains(out, "✗ nothing fired") || !strings.Contains(out, "Rules that nearly caught it") ||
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
	pages := write(t, "pages.json", "[]\n")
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
		{[]string{"--compare", rules, "--room"}, "--incident doesn't go with --room with --compare: "},
		{[]string{"--compare", rules, "--changed-only"}, "--incident doesn't go with --changed-only: "},
		{[]string{"--alertmanager-config", rules}, "--incident doesn't go with --alertmanager-config and --alertmanager-config-before: they count a period's firings and pages"},
		{[]string{"--compare", rules, "--alertmanager-config", rules, "--alertmanager-config-before", rules}, "--incident doesn't go with --alertmanager-config and "},
		{[]string{"--work-hours", "mon-fri@09:00-17:00"}, "--incident doesn't go with --work-hours, --sleep-hours and --shifts: they count a period's firings and pages"},
		{[]string{"--sleep-hours", "23:00-07:00"}, "--incident doesn't go with --work-hours, "},
		{[]string{"--shifts", "every=1w from=2026-11-02T09:00; tz=Asia/Seoul; tz=Europe/Berlin"}, "--incident doesn't go with --work-hours, --sleep-hours and --shifts: "},
		{[]string{"--responses", pages}, "--incident doesn't go with --responses: they count a period's firings and pages"},
		{[]string{"--rollouts"}, "--incident doesn't go with --rollouts and --deploys: they count a period's firings and pages"},
		{[]string{"--deploys", pages}, "--incident doesn't go with --rollouts and --deploys: "},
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

// holdsHistory holds the condition of every rule from one time to another,
// on the minutes of the day, as the history a rule is replayed over.
type holdsHistory struct{ from, to time.Time }

func (h holdsHistory) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s := prom.Series{Labels: map[string]string{"service": "checkout"}}
	for t := h.from; !t.After(h.to); t = t.Add(step) {
		if !t.Before(start) && !t.After(end) {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
	}
	return []prom.Series{s}, nil
}

// The period of --incident, and what is judged over it, as a normal run
// has it.
func TestVerdictIncidentPeriod(t *testing.T) {
	alone(t)
	now = func() time.Time { return t0 }
	at := func(d time.Duration) string { return t0.Add(d).Format(time.RFC3339) }
	rulesWith := func(forDur string) string {
		return "groups:\n  - name: shop\n    rules:\n      - alert: CheckoutErrors\n        expr: errors > 5\n        for: " + forDur + "\n"
	}
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	// A rule with a long "for": the condition holds from the start of a
	// 30m incident for 4h, and a rule that needs 2h fires an hour and a
	// half after the incident is over, past the hour a period used to have.
	newHistory = func(context.Context, *verdictFlags) (history, error) {
		return holdsHistory{from: t0.Add(-6 * time.Hour), to: t0.Add(-2 * time.Hour)}, nil
	}
	incidents := write(t, "incidents.yaml", fmt.Sprintf("incidents:\n  - id: INC-1\n    start: %s\n    end: %s\n", at(-6*time.Hour), at(-5*time.Hour-30*time.Minute)))
	long := write(t, "long.yaml", rulesWith("2h"))
	code, out, errs := lapilli("--rules", long, "--incidents", incidents, "--incident", "INC-1")
	if code != 0 || strings.Contains(out, "✗ nothing fired") || !strings.Contains(out, "✗ nothing in time\nfired once it was over, from its start\n  CheckoutErrors +2h") {
		t.Errorf("a long for: exit %d\n%s\n%s", code, out, errs)
	}
	// The same in the other side of a comparison, whose own "for" is long.
	short := write(t, "short.yaml", rulesWith("5m"))
	code, out, errs = lapilli("--rules", short, "--compare", long, "--incidents", incidents, "--incident", "INC-1")
	if code != 0 || strings.Contains(out, "nothing fired") || !strings.Contains(out, "CheckoutErrors") {
		t.Errorf("a long for, compared: exit %d\n%s\n%s", code, out, errs)
	}
	// Late metrics push it out further still: a firing 2h5m after the start.
	code, out, _ = lapilli("--rules", long, "--late", "10m", "--incidents", incidents, "--incident", "INC-1", "--json")
	if code != 0 || !strings.Contains(out, `"fired_after": [`) {
		t.Errorf("a long for, late: exit %d\n%s", code, out)
	}

	// An incident that starts after the period would end (now, at a step)
	// is refused at once, not judged as not among them.
	now = func() time.Time { return t0.Add(30 * time.Second) }
	soon := write(t, "soon.yaml", fmt.Sprintf("incidents:\n  - id: INC-2\n    start: %s\n", t0.Add(10*time.Second).Format(time.RFC3339)))
	code, _, errs = lapilli("--rules", short, "--incidents", soon, "--incident", "INC-2")
	if code != 1 || !strings.Contains(errs, "--incident INC-2 starts at 2026-11-02T00:00:10Z, which is after 2026-11-02T00:00:00Z") || strings.Contains(errs, "not among") {
		t.Errorf("starts after the period's end: exit %d\n%s", code, errs)
	}

	// Times with seconds: the period is on the steps, as a normal one is.
	now = func() time.Time { return t0 }
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	secs := write(t, "secs.yaml", fmt.Sprintf("incidents:\n  - id: INC-3\n    start: %s\n    end: %s\n", t0.Add(-3*time.Hour+33*time.Second).Format(time.RFC3339), t0.Add(-2*time.Hour+41*time.Second).Format(time.RFC3339)))
	code, out, errs = lapilli("--rules", short, "--incidents", secs, "--incident", "INC-3", "--json")
	var got struct {
		From, To time.Time
		CaughtBy []struct {
			Delay int64 `json:"delay_ns"`
		} `json:"caught_by"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 || len(got.CaughtBy) != 1 {
		t.Fatalf("seconds: exit %d, %v\n%s\n%s", code, err, out, errs)
	}
	if !got.From.Equal(got.From.Truncate(time.Minute)) || !got.To.Equal(got.To.Truncate(time.Minute)) || !got.To.After(t0.Add(-time.Hour-59*time.Minute)) {
		t.Errorf("the period isn't on the steps: %v → %v", got.From, got.To)
	}
	// What a normal run over that period says of the same incident.
	code, out2, errs := lapilli("--rules", short, "--incidents", secs, "--from", got.From.Format(time.RFC3339), "--to", got.To.Format(time.RFC3339), "--json")
	var normal struct {
		Incidents []struct {
			CaughtBy []struct {
				Delay int64 `json:"delay_ns"`
			} `json:"caught_by"`
		}
	}
	if err := json.Unmarshal([]byte(out2), &normal); err != nil || code != 0 || len(normal.Incidents) != 1 || len(normal.Incidents[0].CaughtBy) != 1 ||
		normal.Incidents[0].CaughtBy[0].Delay != got.CaughtBy[0].Delay {
		t.Errorf("a normal run: exit %d, %v\n%s\n%s", code, err, out2, errs)
	}
}

// With --compare, --fail-missed fails the run for the incident shown, not
// for another in the same hours; --changed-only is refused.
func TestVerdictIncidentFailMissed(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	at := func(d time.Duration) string { return t0.Add(d).Format(time.RFC3339) }
	rulesWith := func(forDur string) string {
		return "groups:\n  - name: shop\n    rules:\n      - alert: CheckoutErrors\n        expr: errors > 5\n        for: " + forDur + "\n"
	}
	inPlace := write(t, "base.yaml", rulesWith("5m"))
	slower := write(t, "slower.yaml", rulesWith("30m"))
	// The condition holds from three hours before now to two; with a "for"
	// of 30m the rule fires at 2h30m before, after INC-B was over.
	incidents := write(t, "incidents.yaml", fmt.Sprintf(`incidents:
  - id: INC-A
    start: %s
    end: %s
  - id: INC-B
    start: %s
    end: %s
`, at(-3*time.Hour), at(-2*time.Hour), at(-3*time.Hour+6*time.Minute), at(-2*time.Hour-35*time.Minute)))
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", slower, "--compare", inPlace, "--incidents", incidents, "--fail-missed"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}
	// INC-A is caught both ways, though INC-B, in the same hours, is lost.
	code, out, errs := lapilli("--incident", "INC-A")
	if code != 0 || !strings.Contains(out, "Caught both ways") || strings.Contains(errs, "fail-missed") {
		t.Errorf("INC-A: exit %d\n%s\n%s", code, out, errs)
	}
	code, out, errs = lapilli("--incident", "INC-B")
	if code != 1 || !strings.Contains(out, "Lost: CheckoutErrors") || !strings.Contains(errs, "incident INC-B") || !strings.Contains(errs, "(--fail-missed)") {
		t.Errorf("INC-B: exit %d\n%s\n%s", code, out, errs)
	}
}

// With --compare, when nothing that decides when a rule fires differs,
// --incident still shows the incident, not the comparison: nothing is
// replayed, so no catches are made up for it.
func TestVerdictIncidentCompareNothingChanged(t *testing.T) {
	alone(t)
	now = func() time.Time { return t0 }
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	rs := write(t, "base.yaml", "groups:\n  - name: shop\n    rules:\n      - alert: CheckoutErrors\n        expr: errors > 5\n")
	incs := write(t, "incidents.yaml", fmt.Sprintf("incidents:\n  - id: INC-1\n    start: %s\n", t0.Add(-3*time.Hour).Format(time.RFC3339)))
	args := []string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rs, "--compare", rs, "--incidents", incs, "--incident", "INC-1"}
	var out, errs strings.Builder
	if code := run(append(slices.Clone(args), "--json"), &out, &errs); code != 0 {
		t.Fatalf("exit %d\n%s", code, errs.String())
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatal(err, out.String())
	}
	if got["change"] != "unchanged" || got["replayed"] != false || got["incident"] == nil || got["rules"] != nil || got["caught_by"] != nil {
		t.Errorf("not the incident's view of an unchanged run:\n%s", out.String())
	}
	out.Reset()
	if code := run(args, &out, &errs); code != 0 {
		t.Fatalf("exit %d\n%s", code, errs.String())
	}
	for _, want := range []string{"Incident INC-1", "Nothing that decides when a rule fires differs: it is caught as before, and nothing was replayed."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "nothing fired") {
		t.Errorf("invents a catch:\n%s", out.String())
	}
}
