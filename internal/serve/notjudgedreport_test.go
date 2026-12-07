package serve

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/verdict"
)

// notJudgedReport is a week of three rules: one that fired as it pleases
// with some firings not judged, one with all judged, a quiet one.
func notJudgedReport(from, to time.Time, unjudged int) *verdict.Report {
	return &verdict.Report{From: from, To: to, Rules: []verdict.RuleResult{
		{Rule: "HighErrorRate", Firings: 10, White: 2, Black: 8, Unjudged: unjudged, Noisy: true},
		{Rule: "DiskFillingUp", Firings: 6, White: 1, Black: 5, Noisy: true},
		{Rule: "Watchdog"},
	}}
}

// A report's summary says caught something, caught nothing (judged) and not
// judged, beside the span before; JSON's nothing counts them still, with
// unjudged beside it. With none not judged in either span the line reads as
// it did.
func TestReportSummaryNotJudged(t *testing.T) {
	parallel(t)
	to := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	from := to.AddDate(0, 0, -7)
	s := &Server{cfg: Config{Lang: "en"}, log: slog.New(slog.DiscardHandler), now: time.Now}
	run := func(now, was int) (string, map[string]any) {
		t.Helper()
		line, nums, err := s.summarySection(notJudgedReport(from, to, now), func() (*verdict.Report, error) {
			return notJudgedReport(from.AddDate(0, 0, -7), from, was), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(nums)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return line, m
	}
	line, nums := run(3, 1)
	// 16 firings, 3 caught, 13 not caught: 3 of them not judged, 10 judged.
	if want := "Firings: 16; 3 caught something, 10 caught nothing, 3 not judged; precision 23%. The span before: 16; 3, 12, 1; 20%."; line != want {
		t.Errorf("summary %q, want %q", line, want)
	}
	now := nums["now"].(map[string]any)
	if now["firings"] != 16.0 || now["caught"] != 3.0 || now["nothing"] != 13.0 || now["unjudged"] != 3.0 || now["firings"].(float64) != now["caught"].(float64)+now["nothing"].(float64) {
		t.Errorf("now: %v", now)
	}
	if was := nums["before"].(map[string]any); was["nothing"] != 13.0 || was["unjudged"] != 1.0 {
		t.Errorf("before: %v", was)
	}
	// Only the span before has some: the new text still.
	if line, _ := run(0, 2); !strings.Contains(line, "0 not judged") || !strings.Contains(line, "The span before: 16; 3, 11, 2;") {
		t.Errorf("summary %q", line)
	}
	// None in either: as it was.
	line, nums = run(0, 0)
	if want := "Firings: 16; 3 caught something, 13 caught nothing; precision 19%. The span before: 16; 3, 13; 19%."; line != want {
		t.Errorf("summary %q, want %q", line, want)
	}
	if nums["now"].(map[string]any)["unjudged"] != 0.0 {
		t.Errorf("unjudged is always there: %v", nums["now"])
	}
	if ko, _, _ := (&Server{cfg: Config{Lang: "ko"}}).summarySection(notJudgedReport(from, to, 3), func() (*verdict.Report, error) {
		return notJudgedReport(from, to, 1), nil
	}); !strings.Contains(ko, "판정 안 됨 3건") || !strings.Contains(ko, "오탐 10건") {
		t.Errorf("ko: %q", ko)
	}
}

// The noise line says each noisy rule's firings judged that caught nothing
// and, when there are any, those not judged; the numbers' nothing is as it
// was, with unjudged beside it, and the most judged nothing comes first.
func TestReportNoiseNotJudged(t *testing.T) {
	parallel(t)
	to := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	from := to.AddDate(0, 0, -7)
	s := &Server{cfg: Config{Lang: "en"}, log: slog.New(slog.DiscardHandler), now: time.Now}
	rep := notJudgedReport(from, to, 6)
	// HighErrorRate: 8 caught nothing, 6 of them not judged: 2 judged.
	// DiskFillingUp: 5 judged. It comes first.
	var prev = func() (*verdict.Report, error) { return notJudgedReport(from.AddDate(0, 0, -7), from, 0), nil }
	line, nums, err := s.noiseSection(rep, from, to, time.UTC, nil, prev)
	if err != nil {
		t.Fatal(err)
	}
	want := "Noisy rules, from 2026-10-26: DiskFillingUp (6 firings, 5 caught nothing); HighErrorRate (10 firings, 2 caught nothing, 6 not judged)."
	if line != want {
		t.Errorf("noise %q, want %q", line, want)
	}
	b, _ := json.Marshal(nums)
	var m struct {
		Noisy []map[string]any `json:"noisy"`
	}
	if err := json.Unmarshal(b, &m); err != nil || len(m.Noisy) != 2 {
		t.Fatalf("%s %v", b, err)
	}
	if m.Noisy[0]["rule"] != "DiskFillingUp" || m.Noisy[0]["nothing"] != 5.0 || m.Noisy[0]["unjudged"] != 0.0 ||
		m.Noisy[1]["nothing"] != 8.0 || m.Noisy[1]["unjudged"] != 6.0 {
		t.Errorf("noisy: %v", m.Noisy)
	}
	// One firing, none not judged: as it read.
	one := &verdict.Report{From: from, To: to, Rules: []verdict.RuleResult{{Rule: "Watchdog", Firings: 1, Black: 1, Noisy: true}}}
	if line, _, _ := s.noiseSection(one, from, to, time.UTC, nil, prev); !strings.Contains(line, "Watchdog (1 firing, 1 caught nothing).") {
		t.Errorf("noise %q", line)
	}
	one.Rules[0].Unjudged = 1
	if line, _, _ := s.noiseSection(one, from, to, time.UTC, nil, prev); !strings.Contains(line, "Watchdog (1 firing, 0 caught nothing, 1 not judged).") {
		t.Errorf("noise %q", line)
	}
}

// digest.ready keeps its fields' meaning: firings = caught + nothing, with
// the firings not judged in nothing, and unjudged beside it.
func TestDigestAboutUnjudged(t *testing.T) {
	parallel(t)
	to := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	about := digestAbout(notJudgedReport(to.AddDate(0, 0, -7), to, 3), "text", "", nil)
	if about["firings"] != 16 || about["caught"] != 3 || about["nothing"] != 13 || about["unjudged"] != 3 {
		t.Errorf("about: firings %v caught %v nothing %v unjudged %v", about["firings"], about["caught"], about["nothing"], about["unjudged"])
	}
	if about["firings"].(int) != about["caught"].(int)+about["nothing"].(int) {
		t.Error("firings = caught + nothing")
	}
}
