package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// ownHistory is a metric that fails from 08:30 to 08:40 on day 3, which a
// rule over it fires on, and the impact signals that read it, or the probe
// that fails over 08:20 to 10:00, which one on another metric does.
type ownHistory struct{}

var ownFrom = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

func (ownHistory) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	in := func(from, to time.Duration, t time.Time) bool {
		d := t.Sub(ownFrom)
		return d >= from && d < to
	}
	var s prom.Series
	for t := start; !t.After(end); t = t.Add(step) {
		switch {
		case strings.HasPrefix(expr, "count("):
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		case expr == "http_errors > 5" || expr == "job:errors:rate5m > 5" || expr == "http_errors{job=\"api\"} > 5":
			if in(56*time.Hour+30*time.Minute, 56*time.Hour+40*time.Minute, t) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 6})
			}
		case expr == "http_errors > 3", expr == "http_errors{job=\"api\"} > 3", expr == "http_errors{job=\"web\"} > 3", expr == "probe_success == 0":
			if in(56*time.Hour+20*time.Minute, 58*time.Hour, t) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
			}
		}
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	s.Labels = map[string]string{}
	return []prom.Series{s}, nil
}

func ownVerdict(t *testing.T, rulesDoc string, extra ...string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "r.yaml")
	if err := os.WriteFile(f, []byte(rulesDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	args := slices.Concat([]string{"--rules", f, "--prometheus", "x", "--from", ownFrom.Format(time.RFC3339), "--to", ownFrom.AddDate(0, 0, 7).Format(time.RFC3339),
		"--impact-for", "3m", "--tz", "UTC", "--progress=false"}, extra)
	if code := verdictOn(args, ownHistory{}, &out, &errb); code != 0 && code != 1 {
		t.Fatalf("exit %d\n%s\n%s", code, out.String(), errb.String())
	}
	return out.String()
}

const ownRules = "groups:\n- name: g\n  rules:\n  - alert: HighErrorRate\n    expr: http_errors > 5\n    for: 2m\n"

// lapilli verdict says a catch judged only by an impact signal that reads a
// metric the rule reads too: in the text, in --json and in --csv; not one judged
// by a signal on another metric, nor with no signal at all.
func TestVerdictOwnMetric(t *testing.T) {
	parallel(t)
	line := "1 of the 1 catch was judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be. Every catch of this rule was: HighErrorRate (1, http_errors).\n"
	text := ownVerdict(t, ownRules, "--impact", "http_errors > 3")
	if !strings.Contains(text, line) {
		t.Errorf("the signal reads the rule's metric:\n%s", text)
	}
	t.Log("\n" + text)
	// One line, right after the rules' table.
	lines := strings.Split(text, "\n")
	if i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "HighErrorRate") }); i < 0 || lines[i+1]+"\n" != line {
		t.Errorf("not after the table:\n%s", text)
	}
	written := filepath.Join(t.TempDir(), "incidents.yaml")
	os.WriteFile(written, []byte("incidents:\n  - {id: INC-1, title: Errors, start: "+ownFrom.Add(56*time.Hour+25*time.Minute).Format(time.RFC3339)+", end: "+ownFrom.Add(57*time.Hour).Format(time.RFC3339)+"}\n"), 0o600)
	apiRule := "groups:\n- name: g\n  rules:\n  - alert: HighErrorRate\n    expr: http_errors{job=\"api\"} > 5\n"
	for name, c := range map[string]struct {
		doc  string
		args []string
	}{
		"a signal on another metric":                 {ownRules, []string{"--impact", "probe_success == 0"}},
		"a signal on another job's series":           {apiRule, []string{"--impact", "http_errors{job=\"web\"} > 3"}},
		"an incident written down":                   {ownRules, []string{"--incidents", written}},
		"an incident written down beside the signal": {ownRules, []string{"--incidents", written, "--impact", "http_errors > 3"}},
	} {
		if got := ownVerdict(t, c.doc, c.args...); strings.Contains(got, "reads a metric the rule reads too") || !strings.Contains(got, "HighErrorRate") {
			t.Errorf("%s: said:\n%s", name, got)
		}
	}
	// One job's series, the same.
	if got := ownVerdict(t, apiRule, "--impact", "http_errors{job=\"api\"} > 3"); !strings.Contains(got, "HighErrorRate (1, http_errors).") {
		t.Errorf("the same job's series:\n%s", got)
	}

	// --json: the numbers it had, and the new fields.
	var rep verdict.Report
	js := ownVerdict(t, ownRules, "--impact", "http_errors > 3", "--json")
	if err := json.Unmarshal([]byte(js), &rep); err != nil {
		t.Fatal(err)
	}
	if rr := rep.Rules[0]; rr.White != 1 || rr.WhiteOwnMetric != 1 || rep.WhiteOwnMetric != 1 || len(rep.Firings) != 1 || !slices.Equal(rep.Firings[0].OwnMetric, []string{"http_errors"}) {
		t.Errorf("--json: %+v %+v", rep.Rules, rep.Firings)
	}
	plain := ownVerdict(t, ownRules, "--impact", "probe_success == 0", "--json")
	if strings.Contains(plain, "own_metric") || !strings.Contains(plain, `"white": 1`) {
		t.Errorf("--json of a signal on another metric:\n%s", plain)
	}

	// --csv: a last column.
	rows, err := csv.NewReader(strings.NewReader(ownVerdict(t, ownRules, "--impact", "http_errors > 3", "--csv"))).ReadAll()
	if err != nil || len(rows) != 2 || rows[0][len(rows[0])-1] != "own_metric" || rows[1][len(rows[1])-1] != `["http_errors"]` {
		t.Errorf("--csv: %v %v", rows, err)
	}
	rows, err = csv.NewReader(strings.NewReader(ownVerdict(t, ownRules, "--impact", "probe_success == 0", "--csv"))).ReadAll()
	if err != nil || len(rows) != 2 || !slices.Equal(rows[0], verdict.CSVColumns) {
		t.Errorf("--csv of a signal on another metric: %v %v", rows, err)
	}
}

// A signal named, a rule that reads what a recording rule records of the
// metric the signal reads, and a rule whose versions differ.
func TestVerdictOwnMetricNamedAndRecorded(t *testing.T) {
	parallel(t)
	recorded := "groups:\n- name: g\n  rules:\n  - record: job:errors:rate5m\n    expr: sum(rate(http_errors[5m]))\n  - alert: HighErrorRate\n    expr: job:errors:rate5m > 5\n    for: 2m\n"
	got := ownVerdict(t, recorded, "--impact", "errors=http_errors > 3")
	if !strings.Contains(got, "Every catch of this rule was: HighErrorRate (1, http_errors).") {
		t.Errorf("a recorded series is what its recording reads:\n%s", got)
	}
	// Without the recording known, the series is its own name.
	bare := "groups:\n- name: g\n  rules:\n  - alert: HighErrorRate\n    expr: job:errors:rate5m > 5\n    for: 2m\n"
	if got := ownVerdict(t, bare, "--impact", "errors=http_errors > 3"); strings.Contains(got, "reads a metric the rule reads too") {
		t.Errorf("a recording not known:\n%s", got)
	}
}

// A rule replayed as several versions shares a metric with the signal only
// where every version of it does: which version stood at a firing's start
// isn't known to the judgement.
func TestOwnMetricVersions(t *testing.T) {
	parallel(t)
	f := &verdictFlags{impact: "http_errors > 3"}
	v := func(exprs ...string) []replay.Version {
		var out []replay.Version
		for i, e := range exprs {
			var rs []rules.Rule
			if e != "" {
				rs = []rules.Rule{{Name: "R", Expr: e}}
			}
			out = append(out, replay.Version{From: ownFrom.Add(time.Duration(i) * time.Hour), Rules: rs})
		}
		return out
	}
	for name, c := range map[string]struct {
		versions []replay.Version
		want     []string
	}{
		"one version":                      {v("http_errors > 5"), []string{"http_errors"}},
		"two that read it":                 {v("http_errors > 5", "rate(http_errors[5m]) > 1"), []string{"http_errors"}},
		"one that reads another metric":    {v("http_errors > 5", "other > 1"), nil},
		"one that reads both":              {v("http_errors > 5", "http_errors + other > 1"), []string{"http_errors"}},
		"a version without the rule":       {v("http_errors > 5", ""), []string{"http_errors"}},
		"a rule the versions don't have":   {v("", ""), nil},
		"one on another job than the next": {v(`http_errors{job="a"} > 5`, `http_errors{job="b"} > 5`), []string{"http_errors"}},
	} {
		got := f.ownMetric(c.versions)("R", "")
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	// No signal, no question.
	if (&verdictFlags{}).ownMetric(v("x")) != nil {
		t.Error("no signal: asked")
	}
	// A signal that isn't one of those read.
	if got := f.ownMetric(v("http_errors > 5"))("R", "other"); got != nil {
		t.Errorf("another signal: %v", got)
	}
}

// A remark never stops a run: a file that reads without collecting its
// recording rules, and is refused with them (each is charged its group's
// labels), reads as it did, and a file that is broken says what it said.
func TestVerdictOwnMetricNeverRefusesAFile(t *testing.T) {
	parallel(t)
	var b strings.Builder
	b.WriteString("groups:\n- name: recorded\n  labels:\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, "    label_%04d: value_%04d\n", i, i)
	}
	b.WriteString("  rules:\n")
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, "  - record: job:r%04d:rate5m\n    expr: rate(r%04d[5m])\n", i, i)
	}
	b.WriteString("- name: alerts\n  rules:\n  - alert: HighErrorRate\n    expr: http_errors > 5\n    for: 2m\n")
	big := b.String()

	// The file is one the collecting refuses; else this proves nothing.
	f := filepath.Join(t.TempDir(), "big.yaml")
	os.WriteFile(f, []byte(big), 0o600)
	var recs []rules.Recording
	if _, _, _, err := rules.ReadPicked(f, rules.Picking{Recordings: &recs}); err == nil {
		t.Skip("the file is read with its recording rules: no longer a file that shows it")
	}
	if rs, _, _, err := rules.ReadPicked(f, rules.Picking{}); err != nil || len(rs) != 1 {
		t.Fatalf("without them: %d rules, %v", len(rs), err)
	}
	// Through the command, with a signal (collecting) and without (not).
	plain := ownVerdict(t, big, "--impact", "probe_success == 0")
	if !strings.Contains(plain, "HighErrorRate") {
		t.Errorf("a signal on another metric:\n%s", plain)
	}
	same := ownVerdict(t, big, "--impact", "http_errors > 3")
	if !strings.Contains(same, "Every catch of this rule was: HighErrorRate (1, http_errors).") {
		t.Errorf("the rule is read, and judged on the metric:\n%s", same)
	}

	// A file broken either way says the same with a signal as without.
	broken := filepath.Join(t.TempDir(), "broken.yaml")
	os.WriteFile(broken, []byte("groups:\n- name: g\n  rules:\n  - alert: A\n    expr: 'sum('\n    for: [x\n"), 0o600)
	written := filepath.Join(t.TempDir(), "incidents.yaml")
	os.WriteFile(written, []byte("incidents:\n  - {id: INC-1, start: "+ownFrom.Format(time.RFC3339)+", end: "+ownFrom.Add(time.Hour).Format(time.RFC3339)+"}\n"), 0o600)
	run := func(extra ...string) (int, string) {
		var out, errb bytes.Buffer
		args := slices.Concat([]string{"--rules", broken, "--prometheus", "x", "--from", ownFrom.Format(time.RFC3339), "--to", ownFrom.AddDate(0, 0, 7).Format(time.RFC3339), "--tz", "UTC", "--progress=false"}, extra)
		return verdictOn(args, ownHistory{}, &out, &errb), errb.String()
	}
	c1, e1 := run("--incidents", written)
	c2, e2 := run("--impact", "http_errors > 3")
	if c1 == 0 || c1 != c2 || e1 != e2 || !strings.Contains(e1, "broken.yaml") {
		t.Errorf("a broken file: exit %d %q, with a signal %d %q", c1, e1, c2, e2)
	}
}
