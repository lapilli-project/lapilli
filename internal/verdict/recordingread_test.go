package verdict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// readComparison is comparison with two recording rules that differ and
// reads of them: CheckoutErrors (which differs) replayed through both,
// Burn (alike in both sets) through one, and two rules replayed against
// what was recorded.
func readComparison(t *testing.T) *Comparison {
	t.Helper()
	c := comparison(t)
	burn := &RuleResult{Rule: "Burn", Firings: 2}
	c.Rules = append(c.Rules, RuleChange{Rule: "Burn", Before: burn, After: burn})
	c.Recording = []RecordingChange{
		{Record: "job:errors:ratio", Group: "slo", Change: "changed"},
		{Record: "job:latency:p99", Group: "slo", Change: "added"},
	}
	c.ReadRecording([]rules.RecordingRead{
		{Rule: "Burn", Records: []string{"job:latency:p99"}, Alike: true},
		{Rule: "CheckoutErrors", Records: []string{"job:errors:ratio", "job:latency:p99"}},
		{Rule: "GrafanaOne", Records: []string{"job:errors:ratio"}, Why: "a Grafana rule"},
		{Rule: "LokiTwo", Records: []string{"job:errors:ratio", "job:latency:p99"}, Why: "an alert in LogQL"},
	})
	return c
}

func TestReadRecording(t *testing.T) {
	c := readComparison(t)
	by := map[string]RuleChange{}
	for _, rc := range c.Rules {
		by[rc.Rule] = rc
	}
	if rc := by["CheckoutErrors"]; strings.Join(rc.Recording, ",") != "job:errors:ratio,job:latency:p99" || rc.ByRecording {
		t.Errorf("CheckoutErrors %+v", rc)
	}
	if rc := by["Burn"]; strings.Join(rc.Recording, ",") != "job:latency:p99" || !rc.ByRecording {
		t.Errorf("Burn %+v", rc)
	}
	if rc := by["Flappy"]; rc.Recording != nil || rc.ByRecording {
		t.Errorf("Flappy %+v", rc)
	}
	got := fmt.Sprint(c.Recording[0].NotReplayed, c.Recording[1].NotReplayed)
	if want := "[{GrafanaOne a Grafana rule} {LokiTwo an alert in LogQL}] [{LokiTwo an alert in LogQL}]"; got != want {
		t.Errorf("not replayed %s, want %s", got, want)
	}
}

func TestSummarizeRecordingRead(t *testing.T) {
	c := readComparison(t)
	c.Summarize(true)
	// Burn, alike in both sets, is counted apart: not among those changed.
	if s := c.Summary; s.RecordingRead != 1 || s.Changed != 2 || s.Added != 1 || s.Removed != 1 || s.RecordingNotReplayed != 2 || s.RecordingChanged != 2 || s.NothingChanged {
		t.Errorf("summary %+v", s)
	}
	// Nothing but a recording rule that differs: still something changed.
	n := &Comparison{Recording: []RecordingChange{{Record: "r", Group: "g", Change: "changed"}}, Rules: []RuleChange{}}
	n.Summarize(false)
	if n.Summary.NothingChanged {
		t.Error("a recording rule that differs is a change")
	}
}

func TestRecordingReadJSON(t *testing.T) {
	c := readComparison(t)
	c.Summarize(true)
	var b bytes.Buffer
	if err := JSON(&b, c); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	sum := m["summary"].(map[string]any)
	if sum["recording_read"] != float64(1) || sum["recording_not_replayed"] != float64(2) {
		t.Errorf("summary %v", sum)
	}
	for _, want := range []string{`"recording": [`, `"by_recording": true`, `"not_replayed": [`, `"why": "a Grafana rule"`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("JSON lacks %s:\n%s", want, b.String())
		}
	}
	// Always there, even at 0.
	plain := comparison(t)
	plain.Summarize(true)
	b.Reset()
	JSON(&b, plain)
	for _, want := range []string{`"recording_read": 0`, `"recording_not_replayed": 0`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("JSON lacks %s", want)
		}
	}
	if strings.Contains(b.String(), "by_recording") {
		t.Error("omitempty fields are there")
	}
}

func TestRecordingReadText(t *testing.T) {
	c := readComparison(t)
	c.Summarize(true)
	var b bytes.Buffer
	if err := CompareText(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Rules compared: 2 changed, 1 added, 1 taken away, 1 read a recording rule that differs, 40 the same\n",
		"Recording rules that differ: job:errors:ratio (changed), job:latency:p99 (added).\n" + RecordingNote + "\n",
		"Replayed against what was recorded: GrafanaOne (a Grafana rule), LokiTwo (an alert in LogQL).\n",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, b.String())
		}
	}
	// Left out when there are none.
	plain := comparison(t)
	plain.Summarize(true)
	b.Reset()
	CompareText(&b, plain, time.UTC)
	if strings.Contains(b.String(), "read a recording rule") || strings.Contains(b.String(), "Replayed against what was recorded") {
		t.Errorf("text says it:\n%s", b.String())
	}
	// Bounded to ten.
	many := comparison(t)
	many.Recording = []RecordingChange{{Record: "r", Group: "g", Change: "changed"}}
	for i := range 13 {
		many.Recording[0].NotReplayed = append(many.Recording[0].NotReplayed, RecordingNotReplayed{Rule: fmt.Sprintf("A%02d", i), Why: "why"})
	}
	many.Summarize(true)
	b.Reset()
	CompareText(&b, many, time.UTC)
	if !strings.Contains(b.String(), "A09 (why), and 3 more.\n") || strings.Contains(b.String(), "A10") {
		t.Errorf("not bounded:\n%s", b.String())
	}
}

func TestRecordingReadMarkdown(t *testing.T) {
	c := readComparison(t)
	c.Rules = append(c.Rules, RuleChange{Rule: "Many", Before: &RuleResult{Rule: "Many", Firings: 3}, After: &RuleResult{Rule: "Many", Firings: 1}, Recording: []string{"a", "b", "c", "d", "e"}})
	c.Summarize(true)
	var b bytes.Buffer
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Rules compared: **3 changed, 1 added, 1 taken away**, 1 read a recording rule that differs, 40 the same.",
		"- `CheckoutErrors` (through `job:errors:ratio`, `job:latency:p99`)\n",
		"- `Burn` (through `job:latency:p99`)\n",
		"| `Many` (through `a`, `b`, `c`, and 2 more) |",
		"- `job:errors:ratio` in `slo`: changed\n  - `GrafanaOne`: replayed against what was recorded, `a Grafana rule`\n  - `LokiTwo`: replayed against what was recorded, `an alert in LogQL`\n",
		"- `job:latency:p99` in `slo`: added\n  - `LokiTwo`: replayed against what was recorded, `an alert in LogQL`\n",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("Markdown lacks %q:\n%s", want, b.String())
		}
	}
}
