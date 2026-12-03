package verdict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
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

// A read that can't be written, by a pattern of names, matches no
// recording rule by name: it is listed under every recording rule that
// differs, and counted, not dropped. One that names a recording rule is
// listed under it alone.
func TestReadRecordingPattern(t *testing.T) {
	c := &Comparison{Rules: []RuleChange{}, Recording: []RecordingChange{
		{Record: "job:errors:ratio", Group: "slo", Change: "changed"},
		{Record: "job:latency:p99", Group: "slo", Change: "added"},
	}}
	c.ReadRecording([]rules.RecordingRead{
		{Rule: "AnyRatio", Why: "reads recording rules by a pattern of their names"},
		{Rule: "Named", Records: []string{"job:latency:p99"}, Why: "a Grafana rule"},
		{Rule: "Gone", Records: []string{"not:a:differing:one"}, Why: "a Grafana rule"},
	})
	c.Summarize(true)
	got := fmt.Sprint(c.Recording[0].NotReplayed, c.Recording[1].NotReplayed)
	want := "[{AnyRatio reads recording rules by a pattern of their names} {Gone a Grafana rule}] [{AnyRatio reads recording rules by a pattern of their names} {Gone a Grafana rule} {Named a Grafana rule}]"
	if got != want {
		t.Errorf("not replayed %s, want %s", got, want)
	}
	if c.Summary.RecordingNotReplayed != 3 {
		t.Errorf("recording_not_replayed %d, want 3", c.Summary.RecordingNotReplayed)
	}
}

// A rule alike in both sets, replayed for a recording rule that differs
// and firing as it did, is not among the changed rules that fire as they
// did: its own folded line says so.
func TestAlikeApartFromRecordingRead(t *testing.T) {
	r := &RuleResult{Rule: "ApiErrors", Firings: 2}
	same := &RuleResult{Rule: "Flat", Firings: 1}
	c := &Comparison{From: time.Unix(0, 0), To: time.Unix(86400, 0), Same: 5, Before: &Report{}, After: &Report{},
		Rules:     []RuleChange{{Rule: "ApiErrors", Before: r, After: r}, {Rule: "Flat", Before: same, After: same}},
		Recording: []RecordingChange{{Record: "r", Group: "g", Change: "changed"}}}
	c.ReadRecording([]rules.RecordingRead{{Rule: "ApiErrors", Records: []string{"r"}, Alike: true}})
	c.Summarize(false)
	if c.Summary.Alike != 1 || c.Summary.RecordingRead != 1 || c.Summary.Changed != 1 {
		t.Errorf("summary %+v", c.Summary)
	}
	var md, txt bytes.Buffer
	CompareMarkdown(&md, c, time.UTC)
	CompareText(&txt, c, time.UTC)
	for _, want := range []string{
		"<summary>1 changed rules fire as they did</summary>\n\n- `Flat`\n",
		"<summary>1 rules that read a recording rule that differs fire as they did</summary>\n\n- `ApiErrors` (through `r`)\n",
	} {
		if !strings.Contains(md.String(), want) {
			t.Errorf("Markdown lacks %q:\n%s", want, md.String())
		}
	}
	for _, want := range []string{"\n1 changed rules fire as they did:\n  Flat\n", "\n1 rules that read a recording rule that differs fire as they did:\n  ApiErrors\n"} {
		if !strings.Contains(txt.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, txt.String())
		}
	}
}

// A recording rule and its list of rules replayed against what was
// recorded are one row: a cut never leaves a rule without its list, and
// its note counts recording rules.
func TestRecordingCutCountsRecordingRules(t *testing.T) {
	c := comparison(t)
	for i := range 100 {
		rc := RecordingChange{Record: fmt.Sprintf("rec%03d", i), Group: "g", Change: "changed"}
		for j := range 12 {
			rc.NotReplayed = append(rc.NotReplayed, RecordingNotReplayed{Rule: fmt.Sprintf("Alert%03d_%02d_%s", i, j, strings.Repeat("x", 150)), Why: "a Grafana rule"})
		}
		c.Recording = append(c.Recording, rc)
	}
	c.Summarize(true)
	var b bytes.Buffer
	if err := CompareMarkdown(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	shown := strings.Count(out, "\n- `rec")
	m := regexp.MustCompile(`(\d+) recording rules that differ`).FindStringSubmatch(out[strings.Index(out, "**Cut short**"):])
	if shown == 0 || shown == 100 || m == nil || m[1] != fmt.Sprint(100-shown) {
		t.Errorf("shown %d of 100, note %v", shown, m)
	}
	// Each shown rule has its ten and the "and 2 more" line.
	if got := strings.Count(out, "  - and 2 more replayed against what was recorded\n"); got != shown {
		t.Errorf("%d recording rules shown, %d with their list whole", shown, got)
	}
}

// A recording rule lists the first ten rules replayed against what was
// recorded and counts the rest, however many read by a pattern: reading
// them costs what is allocated for each once, not under each change.
func TestReadRecordingManyByPatternAreBounded(t *testing.T) {
	const n = 4000
	c := &Comparison{Rules: []RuleChange{}}
	var reads []rules.RecordingRead
	for i := 0; i < n; i++ {
		c.Recording = append(c.Recording, RecordingChange{Record: fmt.Sprintf("r%d", i), Group: "g", Change: "added"})
		reads = append(reads, rules.RecordingRead{Rule: fmt.Sprintf("A%04d", i), Why: "reads recording rules by a pattern of their names", ByPattern: true})
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	c.ReadRecording(reads)
	c.Summarize(false)
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 100<<20 {
		t.Errorf("%d MiB allocated", got>>20)
	}
	for _, rc := range c.Recording {
		if len(rc.NotReplayed) != 10 || rc.NotReplayedMore != n-10 || rc.NotReplayed[0].Rule != "A0000" || rc.NotReplayed[9].Rule != "A0009" {
			t.Fatalf("%s: %d listed, %d more", rc.Record, len(rc.NotReplayed), rc.NotReplayedMore)
		}
	}
	if c.Summary.RecordingNotReplayed != n {
		t.Errorf("recording_not_replayed %d, want %d", c.Summary.RecordingNotReplayed, n)
	}
	if listed, total := c.notReplayedRules(); total != n || len(listed) < 10 {
		t.Errorf("%d listed of %d", len(listed), total)
	}
}

// A rule read by name is listed under the names it reads alone, and the
// ones past ten by rule are counted.
func TestReadRecordingCountsPastTen(t *testing.T) {
	c := &Comparison{Rules: []RuleChange{}, Recording: []RecordingChange{{Record: "r", Group: "g", Change: "added"}, {Record: "q", Group: "g", Change: "added"}}}
	var reads []rules.RecordingRead
	for i := 0; i < 13; i++ {
		reads = append(reads, rules.RecordingRead{Rule: fmt.Sprintf("A%02d", 12-i), Records: []string{"r"}, Why: "a Grafana rule"})
	}
	c.ReadRecording(reads)
	if rc := c.Recording[0]; len(rc.NotReplayed) != 10 || rc.NotReplayedMore != 3 || rc.NotReplayed[0].Rule != "A00" {
		t.Errorf("%+v", rc)
	}
	if rc := c.Recording[1]; len(rc.NotReplayed) != 0 || rc.NotReplayedMore != 0 {
		t.Errorf("%+v", rc)
	}
}
