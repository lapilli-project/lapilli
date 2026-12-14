package verdict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// The firings still on at the end of a period that had been on long
// enough: judged or not, the longest on first; one on from the period's
// start said so; those ended by its end, too young, of a rule meant to be
// on, or with --long-firing 0 left out.
func TestStillFiringOf(t *testing.T) {
	from := t0
	to := t0.Add(7 * 24 * time.Hour)
	day := 24 * time.Hour
	fs := []firing.Firing{
		{Rule: "BatchFailed", Labels: map[string]string{"job": "export"}, Start: from.Add(-30 * time.Minute)}, // on before the period, as a replay's margin reads it
		{Rule: "BatchFailed", Labels: map[string]string{"job": "import"}, Start: from.Add(2 * day)},
		{Rule: "Lag", Labels: map[string]string{"pipeline": "a"}, Start: from.Add(day), End: to.Add(time.Hour)}, // recorded, ending after the period
		{Rule: "Lag", Labels: map[string]string{"pipeline": "b"}, Start: from.Add(day), End: from.Add(5 * day)}, // over
		{Rule: "Lag", Labels: map[string]string{"pipeline": "c"}, Start: to.Add(-day)},                          // on a day
		{Rule: "Watchdog", Start: from.Add(-30 * time.Minute)},
		// Recorded with no rule read: meant to be on by their label.
		{Rule: "InfoInhibitor", Labels: map[string]string{"namespace": "kube-system", "severity": "none"}, Start: from.Add(-30 * time.Minute)},
	}
	rep := Judge(nil, fs, []incident.Incident{{ID: "INC-1", Start: from.Add(3 * day), End: from.Add(3*day + time.Hour), Labels: incident.Labels{"service": {"none"}}}},
		Options{From: from, To: to, Lead: 15 * time.Minute, RefireWithin: time.Hour, Match: []string{"service"}})
	got := StillFiringOf(rep.Firings, from, to, 72*time.Hour, AlwaysOnOf([]rules.Rule{{Name: "Watchdog", Expr: "vector(1)"}}))
	var lines []string
	for _, l := range got {
		lines = append(lines, fmt.Sprintf("%s %v %s %v", l.Rule, l.Labels, Age(l.Age), l.AtStart))
	}
	want := []string{
		"BatchFailed map[job:export] 7d true",
		"Lag map[pipeline:a] 6d false",
		"BatchFailed map[job:import] 5d false",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("still firing:\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if got := StillFiringOf(rep.Firings, from, to, 72*time.Hour, nil); len(got) != 5 {
		t.Errorf("none skipped: %d", len(got))
	}
	if got := StillFiringOf(rep.Firings, from, to, 0, nil); got != nil {
		t.Errorf("--long-firing 0 lists %v", got)
	}
	if got := StillFiringOf(rep.Firings, from, to, 8*24*time.Hour, nil); len(got) != 0 {
		t.Errorf("past every firing's age, %v", got)
	}
}

func TestAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		22 * 24 * time.Hour:                           "22d",
		(22*24 + 5) * time.Hour:                       "22d",
		72 * time.Hour:                                "3d",
		(3*24+4)*time.Hour + 20*time.Minute:           "3d 4h",
		90 * time.Minute:                              "1h30m",
		45 * time.Second:                              "45s",
		(7*24-1)*time.Hour + 59*time.Minute:           "6d 23h",
		7*24*time.Hour + 30*time.Minute + time.Second: "7d",
	} {
		if got := Age(d); got != want {
			t.Errorf("Age(%s) = %q, want %q", d, got, want)
		}
	}
}

// A condition that reads no series fires all the time: a watchdog's.
func TestAlwaysOn(t *testing.T) {
	for expr, want := range map[string]bool{
		"vector(1)":                 true,
		"time() > 0":                true,
		"up == 0":                   false,
		"absent(up{job=\"batch\"})": false,
		"rate(errors[5m]) > 0.1":    false,
		"":                          false,
		"sum(":                      false, // doesn't read: not known to be
	} {
		if got := AlwaysOn(rules.Rule{Name: "R", Expr: expr}); got != want {
			t.Errorf("AlwaysOn(%q) = %v, want %v", expr, got, want)
		}
	}
	if AlwaysOn(rules.Rule{Name: "G", Graph: &rules.Graph{}}) || AlwaysOn(rules.Rule{Name: "C", Expr: "vector(1)", Cloud: "cloudwatch"}) {
		t.Error("a Grafana rule, or a cloud's alarm, called always on")
	}
	names := AlwaysOnNames([]rules.Rule{{Name: "Watchdog", Expr: "vector(1)"}, {Name: "Down", Expr: "up == 0"}})
	if len(names) != 1 || !names["Watchdog"] {
		t.Errorf("AlwaysOnNames = %v", names)
	}
}

// A rule labelled severity="none", by its own labels or its group's, is
// meant to be on whatever it reads, as kube-prometheus's InfoInhibitor
// reads ALERTS; and, of no rule read, an alert labelled so.
func TestAlwaysOnBySeverity(t *testing.T) {
	none := map[string]string{"severity": "none"}
	inhibitor := `ALERTS{severity="info"} == 1 unless on (namespace) ALERTS{alertname!="InfoInhibitor", severity=~"warning|critical", alertstate="firing"} == 1`
	for _, r := range []rules.Rule{
		{Name: "InfoInhibitor", Expr: inhibitor, Labels: none},
		{Name: "Grouped", Expr: "up == 0", GroupLabels: none},
		{Name: "G", Graph: &rules.Graph{}, Labels: none},
	} {
		if !AlwaysOn(r) {
			t.Errorf("%s isn't always on", r.Name)
		}
	}
	for _, r := range []rules.Rule{
		{Name: "Info", Expr: "up == 0", Labels: map[string]string{"severity": "info"}},
		{Name: "Own", Expr: "up == 0", GroupLabels: none, Labels: map[string]string{"severity": "page"}}, // its own over its group's
	} {
		if AlwaysOn(r) {
			t.Errorf("%s is always on", r.Name)
		}
	}
	always := AlwaysOnOf([]rules.Rule{{Name: "Down", Expr: "up == 0", Labels: map[string]string{"severity": "page"}}})
	for _, c := range []struct {
		rule   string
		labels map[string]string
		want   bool
	}{
		{"Watchdog", none, true},                                   // recorded, no rule read
		{"Watchdog", map[string]string{"severity": "page"}, false}, // nor labelled so
		{"Down", none, false},                                      // its rule read says otherwise
		{"Other", map[string]string{"severity": "None"}, false},    // the label as written
	} {
		if got := always(c.rule, c.labels); got != c.want {
			t.Errorf("%s %v: always on %v, want %v", c.rule, c.labels, got, c.want)
		}
	}
}

// The text says them after the rules that never fired, ten at most, each
// with its labels, since when and how long, and how many more; the JSON
// has every one, and nothing when there is none.
func TestTextStillFiring(t *testing.T) {
	r := scenario()
	r.LongFor = 72 * time.Hour
	start := t0.Add(-22 * 24 * time.Hour)
	r.LongFirings = []LongFiring{
		{Rule: "BatchFailed", Labels: map[string]string{"job": "export", "severity": "ticket", "alertname": "BatchFailed"}, Start: start, Age: 22 * 24 * time.Hour, AtStart: true},
	}
	for i := range 11 {
		r.LongFirings = append(r.LongFirings, LongFiring{Rule: "Lag", Labels: map[string]string{"pipeline": fmt.Sprint("p", i)},
			Start: t0.Add(-4 * 24 * time.Hour), Age: 4*24*time.Hour + 3*time.Hour})
	}
	var b bytes.Buffer
	if err := Text(&b, r, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	section := "\nStill firing after 3d, whether judged or not:\n" +
		"  BatchFailed {job=\"export\"} since 2026-10-04 00:00 or before, 22d or more\n" +
		"  Lag {pipeline=\"p0\"} since 2026-10-22 00:00, 4d 3h\n"
	if !strings.Contains(out, section) {
		t.Errorf("text lacks\n%s\nin\n%s", section, out)
	}
	if !strings.Contains(out, "  and 2 more\n") || strings.Contains(out, "p9\"}") {
		t.Errorf("ten named, and how many more:\n%s", out)
	}
	if never, still := strings.Index(out, "1 rule never fired: Silent."), strings.Index(out, "Still firing after"); never < 0 || still < never {
		t.Errorf("the section isn't after the rules that never fired:\n%s", out)
	}
	b.Reset()
	if err := JSON(&b, r); err != nil {
		t.Fatal(err)
	}
	var back struct {
		LongFor     time.Duration `json:"long_firing_ns"`
		LongFirings []LongFiring  `json:"long_firings"`
	}
	if err := json.Unmarshal(b.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if back.LongFor != 72*time.Hour || len(back.LongFirings) != 12 || !back.LongFirings[0].AtStart || back.LongFirings[0].Age != 22*24*time.Hour {
		t.Errorf("JSON: %s", b.String())
	}

	r.LongFirings = nil
	b.Reset()
	if err := Text(&b, r, time.UTC); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "Still firing") {
		t.Errorf("none still firing, said:\n%s", b.String())
	}
	b.Reset()
	if err := JSON(&b, r); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "long_firings") {
		t.Errorf("none still firing, in the JSON:\n%s", b.String())
	}
}
