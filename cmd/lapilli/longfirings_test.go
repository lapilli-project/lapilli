package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// lapilli verdict says the alerts still on at --to that have been on for
// --long-firing or longer (3d by default), judged or not, after the rules
// that never fired, but those labelled severity="none"; --json has them;
// --long-firing 0 says none, and a value that isn't a duration is refused.
func TestVerdictLongFirings(t *testing.T) {
	alone(t)
	now = func() time.Time { return time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC) }
	incidents := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Checkout errors, start: 2026-10-28T10:00:00Z, end: 2026-10-28T10:30:00Z, labels: {service: checkout}}\n")
	firings := write(t, "firings.jsonl", strings.Join([]string{
		// A batch job's failure, on from before the period: judged by
		// nothing written down, and on for three weeks.
		`{"rule":"BatchFailed","labels":{"job":"export","severity":"ticket"},"start":"2026-10-11T02:00:00Z"}`,
		// On two days: not yet.
		`{"rule":"BatchFailed","labels":{"job":"import","severity":"ticket"},"start":"2026-10-30T00:00:00Z"}`,
		// On four days, and over before the end.
		`{"rule":"Lag","labels":{"pipeline":"orders","severity":"ticket"},"start":"2026-10-26T00:00:00Z","end":"2026-10-30T00:00:00Z"}`,
		`{"rule":"CheckoutErrors","labels":{"service":"checkout","severity":"page"},"start":"2026-10-28T10:02:00Z","end":"2026-10-28T10:20:00Z"}`,
		// Meant to be on all the time, as their severity says: with no
		// rule read, by it alone.
		`{"rule":"Watchdog","labels":{"severity":"none"},"start":"2026-09-01T00:00:00Z"}`,
		`{"rule":"InfoInhibitor","labels":{"namespace":"monitoring","severity":"none"},"start":"2026-10-01T00:00:00Z"}`,
	}, "\n")+"\n")
	verdictOf := func(extra ...string) (string, string, int) {
		args := append([]string{"verdict", "--firings", firings, "--incidents", incidents, "--from", "2026-10-25T00:00:00Z", "--to", "2026-11-01T00:00:00Z",
			"--match", "service", "--tz", "UTC"}, extra...)
		var stdout, stderr bytes.Buffer
		code := run(args, &stdout, &stderr)
		return stdout.String(), stderr.String(), code
	}

	out, errs, code := verdictOf()
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	want := "\nStill firing after 3d, whether judged or not:\n  BatchFailed {job=\"export\"} since 2026-10-11 02:00 or before, 20d or more\n"
	if _, still, _ := strings.Cut(out, "Still firing after"); !strings.Contains(out, want) || strings.Contains(still, "import") || strings.Contains(still, "orders") ||
		strings.Contains(still, "Watchdog") || strings.Contains(still, "InfoInhibitor") {
		t.Errorf("text lacks\n%s\nor says more:\n%s", want, out)
	}

	out, errs, code = verdictOf("--long-firing", "36h", "--json")
	if code != 0 {
		t.Fatalf("--json: exit %d: %s", code, errs)
	}
	var rep struct {
		LongFor     time.Duration `json:"long_firing_ns"`
		LongFirings []struct {
			Rule    string            `json:"rule"`
			Labels  map[string]string `json:"labels"`
			Start   time.Time         `json:"start"`
			Age     time.Duration     `json:"age_ns"`
			AtStart bool              `json:"at_start"`
		} `json:"long_firings"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.LongFor != 36*time.Hour || len(rep.LongFirings) != 2 {
		t.Fatalf("--long-firing 36h: %+v", rep)
	}
	if l := rep.LongFirings[0]; l.Rule != "BatchFailed" || l.Labels["job"] != "export" || l.Age != 20*24*time.Hour+22*time.Hour || !l.AtStart {
		t.Errorf("the longest on: %+v", l)
	}
	if l := rep.LongFirings[1]; l.Labels["job"] != "import" || l.Age != 48*time.Hour || l.AtStart {
		t.Errorf("the next: %+v", l)
	}

	out, _, code = verdictOf("--long-firing", "0")
	if code != 0 || strings.Contains(out, "Still firing") {
		t.Errorf("--long-firing 0: exit %d\n%s", code, out)
	}
	if _, errs, code = verdictOf("--long-firing", "soon"); code == 0 || !strings.Contains(errs, "--long-firing soon: want a duration") {
		t.Errorf("--long-firing soon: exit %d, %s", code, errs)
	}
}
