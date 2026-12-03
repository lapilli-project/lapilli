package serve

import (
	"context"
	"encoding/json"
	"math"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// A precision has the range it could be in beside it in the API: the
// summary's weeks and the rules list, present with a precision and absent
// without one; and on a rule's page when fewer than ten of its firings could
// be judged, and not at ten.
func TestPrecisionRanges(t *testing.T) {
	parallel(t)
	s := nocServer(t)
	h := s.Handler()
	day := s.l.Midnight(ledger.Week(s.l.Day(nocBase))).In(s.cfg.Loc).Format("2006-01-02")

	var sum struct {
		Rows []struct {
			Precision         *float64
			PrecisionInterval *verdict.Interval `json:"precision_interval"`
			Firings, Caught   int
			Unjudged          int
		}
	}
	code, body, _ := get(t, h, "/api/v1/summary?from="+day+"&to="+day)
	if code != 200 || json.Unmarshal([]byte(body), &sum) != nil || len(sum.Rows) == 0 {
		t.Fatalf("summary: %d %s", code, body)
	}
	for _, r := range sum.Rows {
		if r.Precision == nil || r.PrecisionInterval == nil {
			t.Fatalf("a week's precision %v and its range %v", r.Precision, r.PrecisionInterval)
		}
		low, high, _ := verdict.PrecisionInterval(r.Caught, r.Firings-r.Unjudged)
		if r.PrecisionInterval.Low != low || r.PrecisionInterval.High != high || *r.Precision < low || *r.Precision > high {
			t.Errorf("the week's range %+v for %d of %d, precision %v", r.PrecisionInterval, r.Caught, r.Firings-r.Unjudged, *r.Precision)
		}
	}
	// Null where there is no precision: a week with no firing says no range.
	var rows struct{ Rows []map[string]any }
	_, body, _ = get(t, h, "/api/v1/summary?from=2026-01-05&to=2026-01-05")
	if json.Unmarshal([]byte(body), &rows) != nil {
		t.Fatalf("summary: %s", body)
	}
	for _, r := range rows.Rows {
		if r["precision"] == nil && r["precision_interval"] != nil {
			t.Errorf("a range with no precision: %v", r)
		}
	}

	var list struct {
		Lines []struct {
			Name                     string
			Firings, White, Unjudged int
			PrecisionRatio           *float64
			PrecisionInterval        *verdict.Interval
			NoRecord                 bool
		}
	}
	_, body, _ = get(t, h, "/api/v1/rules?weeks=4")
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list.Lines) == 0 {
		t.Fatalf("rules: %v %s", err, body)
	}
	few, many := 0, 0
	for _, l := range list.Lines {
		j := l.Firings - l.Unjudged
		if (l.PrecisionRatio == nil) != (l.PrecisionInterval == nil) {
			t.Errorf("%s: precision %v and range %v", l.Name, l.PrecisionRatio, l.PrecisionInterval)
		}
		if l.PrecisionInterval != nil {
			low, high, _ := verdict.PrecisionInterval(l.White, j)
			if math.Abs(l.PrecisionInterval.Low-low) > 1e-12 || math.Abs(l.PrecisionInterval.High-high) > 1e-12 {
				t.Errorf("%s: range %+v, want %v to %v", l.Name, l.PrecisionInterval, low, high)
			}
		}
		// The rule's page.
		code, page, _ := get(t, h, "/rules/"+url.PathEscape(l.Name))
		if code != 200 {
			t.Fatalf("%s: %d", l.Name, code)
		}
		shown := strings.Contains(page, "could be anywhere from")
		switch want := l.PrecisionRatio != nil && j > 0 && j < fewJudgedUnder; {
		case shown != want:
			t.Errorf("%s: %d judged, the range shown is %v", l.Name, j, shown)
		case want:
			few++
		case j >= fewJudgedUnder:
			many++
		}
	}
	if few == 0 || many == 0 {
		t.Fatalf("the fixture has %d rules under ten judged firings and %d from ten: it can't tell them apart", few, many)
	}
}

// MCP's overview, summary, rules and rule have the range beside the
// precision too, and none where there is no precision.
func TestMCPPrecisionRanges(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.UserHeader = "X-Forwarded-Email" })
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	cs := connect(t, ts.URL, "viewer@example.com")
	// Errors fired 21 times, 1 caught something.
	low, high, _ := verdict.PrecisionInterval(1, 21)
	want := func(what string, p *float64, got *verdict.Interval) {
		t.Helper()
		if (p == nil) != (got == nil) {
			t.Errorf("%s: precision %v and range %v", what, p, got)
		} else if got != nil && (math.Abs(got.Low-low) > 1e-12 || math.Abs(got.High-high) > 1e-12) {
			t.Errorf("%s: range %+v, want %v to %v", what, got, low, high)
		}
	}
	var rs rulesOut
	if failed, text := call(t, cs, "rules", nil, &rs); failed || len(rs.Rules) != 1 || rs.Rules[0].Precision == nil {
		t.Fatalf("rules: %s", text)
	}
	want("rules", rs.Rules[0].Precision, rs.Rules[0].PrecisionInterval)
	var r struct {
		Rule struct {
			Precision         *float64          `json:"precision"`
			PrecisionInterval *verdict.Interval `json:"precision_interval"`
		} `json:"rule"`
	}
	if failed, text := call(t, cs, "rule", map[string]any{"name": "Errors"}, &r); failed || r.Rule.Precision == nil {
		t.Fatalf("rule: %s", text)
	}
	want("rule", r.Rule.Precision, r.Rule.PrecisionInterval)
	var ov overviewOut
	if failed, text := call(t, cs, "overview", nil, &ov); failed || len(ov.Weeks) == 0 {
		t.Fatalf("overview: %s", text)
	}
	seen := false
	for _, w := range ov.Weeks {
		if w.Precision != nil {
			l, h, _ := verdict.PrecisionInterval(w.White, w.Firings-w.Unjudged)
			if w.PrecisionInterval == nil || w.PrecisionInterval.Low != l || w.PrecisionInterval.High != h {
				t.Errorf("the week of %v: range %+v for %d of %d", w.Week, w.PrecisionInterval, w.White, w.Firings-w.Unjudged)
			}
			seen = true
		}
		if w.Precision == nil && w.PrecisionInterval != nil {
			t.Errorf("a range with no precision in %v", w.Week)
		}
	}
	if !seen {
		t.Errorf("no week with a precision in the overview")
	}
	var sum summary
	if failed, text := call(t, cs, "summary", nil, &sum); failed || len(sum.Rows) == 0 {
		t.Fatalf("summary: %s", text)
	}
	for _, row := range sum.Rows {
		if (row.Precision == nil) != (row.PrecisionInterval == nil) {
			t.Errorf("summary: precision %v and range %v", row.Precision, row.PrecisionInterval)
		}
	}
}
