package verdict

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func TestPrecisionInterval(t *testing.T) {
	for _, c := range []struct {
		white, judged int
		low, high     float64
	}{
		{3, 5, 0.231, 0.882},
		{5, 10, 0.237, 0.763},
		{0, 5, 0, 0.434},
		{5, 5, 0.566, 1},
		{0, 1, 0, 0.793},
		{1, 1, 0.207, 1},
		{50, 100, 0.404, 0.596},
	} {
		lo, hi, ok := PrecisionInterval(c.white, c.judged)
		if !ok || math.Abs(lo-c.low) > 0.001 || math.Abs(hi-c.high) > 0.001 {
			t.Errorf("%d of %d: %.4f to %.4f, %v; want %.3f to %.3f", c.white, c.judged, lo, hi, ok, c.low, c.high)
		}
		if lo < 0 || hi > 1 || lo > hi {
			t.Errorf("%d of %d: %v to %v is out of bounds", c.white, c.judged, lo, hi)
		}
	}
	for _, judged := range []int{0, -1} {
		if _, _, ok := PrecisionInterval(0, judged); ok {
			t.Errorf("%d judged: no interval", judged)
		}
	}
}

func TestPrecisionText(t *testing.T) {
	r := RuleResult{Firings: 5, White: 3}
	if got := PrecisionText(r); got != "60%" {
		t.Errorf("without: %q", got)
	}
	r.SetInterval()
	if got := PrecisionText(r); got != "60% (23–88%)" {
		t.Errorf("with: %q", got)
	}
	// No firing judged: no precision, so no interval.
	r = RuleResult{Firings: 4, Unjudged: 4, NoRecord: true}
	r.SetInterval()
	if r.PrecisionInterval != nil || PrecisionText(r) != "–" {
		t.Errorf("no record: %+v %q", r.PrecisionInterval, PrecisionText(r))
	}
	r = RuleResult{}
	r.SetInterval()
	if r.PrecisionInterval != nil {
		t.Error("never fired: no interval")
	}
}

// The report's text and JSON gain the range only when asked for.
func TestReportIntervals(t *testing.T) {
	c := comparison(t)
	rep := c.Before
	var plain, with bytes.Buffer
	if err := Text(&plain, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	pj, _ := json.Marshal(rep)
	if strings.Contains(plain.String(), "(0–79%)") {
		t.Error("an interval without the flag")
	}
	if strings.Contains(string(pj), "precision_interval") {
		t.Errorf("json without the flag: %s", pj)
	}
	rep.WithIntervals()
	if err := Text(&with, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	// Flappy fired 3 times, one of them judged, caught nothing; CheckoutErrors 1 of 1.
	for _, want := range []string{"0% (0–79%)", "100% (21–100%)"} {
		if !strings.Contains(with.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, with.String())
		}
	}
	wj, _ := json.Marshal(rep)
	var back struct {
		Rules []struct {
			Rule string `json:"rule"`
			PI   *struct {
				Low  float64 `json:"low"`
				High float64 `json:"high"`
			} `json:"precision_interval"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(wj, &back); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, r := range back.Rules {
		if r.Rule == "Flappy" {
			seen++
			if r.PI == nil || r.PI.Low != 0 || math.Abs(r.PI.High-0.7935) > 0.001 {
				t.Errorf("Flappy: %+v", r.PI)
			}
		}
		if r.Rule == "Typo" && r.PI != nil {
			t.Errorf("a rule not replayed has an interval: %+v", r.PI)
		}
	}
	if seen != 1 {
		t.Errorf("Flappy seen %d times in %s", seen, wj)
	}
	rep.Rules[0].PrecisionInterval = nil
	// Setting again is by what was judged, not what was there.
	rep.WithIntervals()
	if rep.Rules[0].Judged() > 0 && rep.Rules[0].PrecisionInterval == nil {
		t.Error("not set again")
	}
}

// A comparison's text, Markdown and JSON gain the range on each side.
func TestCompareIntervals(t *testing.T) {
	c := comparison(t)
	c.Summarize(true)
	var plain, text, md bytes.Buffer
	if err := CompareText(&plain, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	pj, _ := json.Marshal(c)
	if strings.Contains(string(pj), "precision_interval") {
		t.Errorf("json without the flag: %s", pj)
	}
	c.WithIntervals()
	if err := CompareText(&text, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if err := CompareMarkdown(&md, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"text": text.String(), "markdown": md.String()} {
		for _, want := range []string{"0% (0–79%) → –", "– → 100% (21–100%)"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, out)
			}
		}
	}
	if strings.Contains(plain.String(), "(0–79%)") {
		t.Error("text without the flag has a range")
	}
	// Each side's report, and each changed rule's sides, carry it.
	wj, _ := json.Marshal(c)
	if n := strings.Count(string(wj), `"precision_interval"`); n < 4 {
		t.Errorf("%d intervals in %s", n, wj)
	}
}
