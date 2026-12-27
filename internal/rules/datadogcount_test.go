package rules

import (
	"strings"
	"testing"
	"time"
)

func TestMonitorCountsOfValues(t *testing.T) {
	const of = ":a.b{*} by {node}"
	for q, want := range map[string]string{
		"count":                "count",
		"count(v: v<=10)":      "count(v: v<=10)",
		"count(v: v<10)":       "count(v: v<10)",
		"count(v: v>10)":       "count(v: v>10)",
		"count(v: v>=0.25)":    "count(v: v>=0.25)",
		"count(v: v==10)":      "count(v: v==10)",
		"count(v: v=10)":       "count(v: v=10)",
		"count(v: v<=-5)":      "count(v: v<=-5)",
		"count(v: v<=1e3)":     "count(v: v<=1e3)",
		"count( v : v <= 10 )": "count(v: v<=10)",
		"count(v:v<=10)":       "count(v: v<=10)",
		"count(v: 10>=v)":      "count(v: v<=10)",
		"count(v: 10<v)":       "count(v: v>10)",
	} {
		got, err := parseMonitorQuery("sum(last_5m):" + q + of + ".as_count() > 5")
		if err != nil {
			t.Errorf("%s: %v", q, err)
			continue
		}
		if got.SpaceAgg != want || !got.Adds("") || !got.Own {
			t.Errorf("%s is %+v, want %s", q, got, want)
		}
		if back, err := parseMonitorQuery("sum(last_5m):" + want + of + ".as_count() > 5"); err != nil || back.Inner(time.Minute) != got.Inner(time.Minute) {
			t.Errorf("%s asks %s, and %s %s, %v", q, got.Inner(time.Minute), want, back.Inner(time.Minute), err)
		}
	}
	// As an account refused them.
	for _, q := range []string{"count(v: v!=10)", "count(v: v<=.5)", "count(v: v>5 && v<=10)", "count(v: 5<v<=10)", "count(v: v<=10ms)",
		"count(v: x<=10)", "count(x: x<=10)", "count (v: v<=10)", "COUNT(v: v<=10)", "sum(v: v<=10)", "count(v: 10)", "count_nonzero", "count(v: 1<=2)"} {
		if got, err := parseMonitorQuery("sum(last_5m):" + q + of + ".as_count() > 5"); err == nil {
			t.Errorf("%s is read as %+v", q, got)
		}
	}
	for _, q := range []string{
		"sum(last_5m):100 * (1 - count(v: v<=0.3):a.b{*}.as_count() / count:a.b{*}.as_count()) > 1",
		"sum(last_5m):default_zero(count(v: v>1):a.b{*}.as_count()) > 1",
		"change(sum(last_5m),last_1h):count:a.b{*}.as_count() > 1",
		"avg(last_5m):week_before(count(v: v>1):a.b{*} by {node}) > 1",
		"sum(last_5m):top(count:a.b{*} by {node}.as_count(), 5, 'sum', 'desc') > 1",
	} {
		if got, err := parseMonitorQuery(q); err != nil || len(got.Math) == 0 {
			t.Errorf("%s: %+v, %v", q, got, err)
		}
	}
	if q, err := parseMonitorQuery("sum(last_5m):count(v: v>1):a.b{*}.rollup(max, 60) > 1"); err != nil || q.Of[0].Roll.How != "sum" {
		t.Errorf("a .rollup(max) of a count(v: …) is %+v, %v", q, err)
	}
}

// A distribution goes by the interval Datadog reads it at over the window.
func TestDistributionPace(t *testing.T) {
	for _, c := range []struct {
		query string
		kinds []string
		per   float64
		asks  string // the metric's own .rollup(), if it is given one
		why   string
	}{
		{"avg(last_1m):sum:a.b{*}.as_rate() > 1", []string{Distribution}, 10, "", ""},
		{"avg(last_4m):count:a.b{*}.as_rate() > 1", []string{Distribution}, 10, "", ""},
		{"avg(last_5m):sum:a.b{*}.as_rate() > 1", []string{Distribution}, 5, "", ""},
		{"avg(last_24m):sum:a.b{*}.as_rate() > 1", []string{Distribution}, 2, "", ""},
		{"avg(last_30m):sum:a.b{*}.as_rate() > 1", []string{Distribution}, 1, "", ""},
		{"avg(last_5m):sum:a.b{*}.as_rate() > 1", []string{"count"}, 5, "", ""},
		{"avg(last_5m):sum:a.b{*}.as_rate().rollup(sum, 60) > 1", []string{Distribution}, 1, ".rollup(sum, 60)", ""},
		{"avg(last_1h):sum:a.b{*}.as_rate() > 1", []string{Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_5m):max:a.b{*}.as_rate() > 1", []string{Distribution}, 1, "", ""},
		{"avg(last_1h):count:a.b{*} > 1", []string{Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_2h):count(v: v>1):a.b{*} > 1", []string{Distribution}, 1, ".rollup(sum, 30)", ""},
		{"max(last_4h):max:a.b{*} > 1", []string{Distribution}, 1, ".rollup(max, 60)", ""},
		{"avg(last_1d):avg:a.b{*} > 1", []string{Distribution}, 1, ".rollup(avg, 300)", ""},
		{"avg(last_1h):avg:a.b{*} > 1", []string{"gauge"}, 1, ".rollup(avg, 20)", ""},
		{"sum(last_1d):sum:a.b{*} > 1", []string{"count"}, 1, ".rollup(sum, 300)", ""},
		{"max(last_1h):avg:a.b{*} > 1", []string{"gauge"}, 1, "", ""},
		{"avg(last_30m):avg:a.b{*} > 1", []string{"gauge"}, 1, "", ""},
		{"sum(last_1h):count:a.b{*}.as_count() > 1", []string{Distribution}, 1, "", ""},
		{"sum(last_1w):count:a.b{*}.as_count() > 1", []string{Distribution}, 1, "", ""},
		{"avg(last_735m):count:a.b{*} > 1", []string{Distribution}, 1, ".rollup(sum, 120)", ""},
		{"avg(last_1w):avg:a.b{*} > 1", []string{Distribution}, 1, ".rollup(avg, 3600)", ""},
		{"avg(last_1w):avg:a.b{*} > 1", []string{"gauge"}, 1, ".rollup(avg, 3600)", ""},
		{"avg(last_1w):avg:a.b{*}.rollup(avg, 3600) > 1", []string{Distribution}, 1, ".rollup(avg, 3600)", ""},
		{"avg(last_5m):count:a.b{*} > 1", []string{"gauge"}, 1, "", "isn't a distribution"},
		{"avg(last_1h):sum:a.b{*}.as_rate() / sum:a.c{*}.as_rate() > 1", []string{Distribution, "count"}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_1h):count(v: v>1):a.b{*} / sum:a.c{*} > 1", []string{Distribution, "count"}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_1h):avg:a.b{*} - avg:a.c{*} > 1", []string{Distribution, "gauge"}, 1, ".rollup(avg, 20)", ""},
		{"max(last_1h):avg:a.c{*} - avg:a.b{*} > 1", []string{"gauge", Distribution}, 1, ".rollup(max, 20)", ""},
		{"sum(last_1h):avg:a.b{*} * 2 > 1", []string{"gauge"}, 1, ".rollup(sum, 20)", ""},
		{"sum(last_1h):avg:a.b{*} * 2 > 1", []string{Distribution}, 1, ".rollup(avg, 20)", ""},
		{"sum(last_1w):avg:a.b{*} * 2 > 1", []string{"gauge"}, 1, ".rollup(sum, 3600)", ""},
		{"sum(last_1h):avg:a.b{*} / avg:a.b{*}.rollup(avg, 60) > 1", []string{"gauge", "gauge"}, 1, "", ""},
		{"sum(last_1h):sum:a.b{*}.as_count() * 2 > 1", []string{"count"}, 1, "", ""},
		{"avg(last_1h):sum:a.b{*} / sum:a.b{*}.rollup(sum, 60) > 1", []string{Distribution, Distribution}, 1, "", "different intervals"},
		{"avg(last_1h):count(v: v>1):a.b{*} / count:a.b{*} > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_30m):sum:a.b{*} / sum:a.c{*} > 1", []string{Distribution, "count"}, 1, "", ""},
		{"sum(last_1h):count:a.b{*}.as_count() / sum:a.c{*}.as_count() > 1", []string{Distribution, "count"}, 1, "", ""},
		{"pct_change(avg(last_5h),5m_ago):sum:a.b{*} > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 120)", ""},
		{"change(avg(last_5h),5m_ago):default_zero(avg:a.b{*}) > 1", []string{"gauge", "gauge"}, 1, "", "whole number of its intervals"},
		{"pct_change(avg(last_5h),1h_ago):sum:a.b{*} > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 120)", ""},
		{"avg(last_1h):sum:a.b{*} / timeshift(sum:a.b{*}, -30) > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_1h):sum:a.b{*} / week_before(sum:a.b{*}) > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_5m):100 * top5(sum:a.b{*} by {node}) > 1", []string{Distribution}, 1, "", "top"},
		{"sum(last_5m):count(v: v>1):a.b{*}.as_count() / sum:a.c{*}.as_count() > 1", []string{Distribution, "count"}, 1, "", ""},
	} {
		q, err := parseMonitorQuery(c.query)
		if err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		if err := q.ByKinds(c.kinds, make([]time.Duration, len(c.kinds))); (err == nil) != (c.why == "") || err != nil && !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s of %v: %v, want %q", c.query, c.kinds, err, c.why)
		}
		if c.why != "" {
			continue
		}
		m := q.OfKinds(c.kinds, make([]time.Duration, len(c.kinds))).Metrics()[0]
		if got := m.Per(); got != c.per {
			t.Errorf("%s of %v is to be %v times, want %v", c.query, c.kinds, got, c.per)
		}
		if asks := m.Inner(time.Minute); (m.Roll != nil) != (c.asks != "") || !strings.HasSuffix(asks, c.asks) {
			t.Errorf("%s of %v asks %s, want %q", c.query, c.kinds, asks, c.asks)
		}
	}
}

// A rate goes by how often its metadata says it is sent too, and a gauge's is as
// the gauge.
func TestDatadogRatePace(t *testing.T) {
	const sec = time.Second
	for _, c := range []struct {
		query string
		kinds []string
		sent  []time.Duration
		per   float64
		asks  string // what the first metric is asked
		why   string
	}{
		{"avg(last_5m):sum:a.b{*}.as_rate() > 1", []string{"count"}, []time.Duration{10 * sec}, 1, "rollup(sum:a.b{*}.as_rate().fill(null).rollup(avg, 10), 'avg', 60)", ""},
		{"avg(last_5m):sum:a.b{*}.as_rate() > 1", []string{"count"}, []time.Duration{0}, 5, "rollup(sum:a.b{*}.as_rate().fill(null).rollup(avg, 10), 'avg', 60)", ""},
		{"avg(last_5m):sum:a.b{*}.as_rate() > 1", []string{"count"}, []time.Duration{60 * sec}, 1, "sum:a.b{*}.as_rate().fill(null).rollup(sum, 60)", ""},
		{"avg(last_1h):sum:a.b{*}.as_rate() > 1", []string{"count"}, []time.Duration{0}, 1, "sum:a.b{*}.as_rate().fill(null).rollup(sum, 20)", ""},
		{"avg(last_1h):avg:a.b{*}.as_rate() > 1", []string{"rate"}, []time.Duration{10 * sec}, 1, "avg:a.b{*}.as_rate().fill(null).rollup(sum, 20)", ""},
		{"avg(last_1h):avg:a.b{*}.as_rate() > 1", []string{"rate"}, []time.Duration{0}, 1, "avg:a.b{*}.rollup(avg, 20)", ""},
		{"avg(last_5m):avg:a.b{*}.as_rate() > 1", []string{"rate"}, []time.Duration{0}, 1, "rollup(avg:a.b{*}.rollup(avg, 10), 'avg', 60)", ""},
		{"avg(last_1h):avg:a.b{*}.as_rate() > 1", []string{"gauge"}, []time.Duration{0}, 1, "avg:a.b{*}.rollup(avg, 20)", ""},
		{"avg(last_1h):sum:a.b{*}.as_rate().rollup(sum, 60) > 1", []string{"count"}, []time.Duration{0}, 1, "sum:a.b{*}.as_rate().fill(null).rollup(sum, 60)", ""},
		{"avg(last_1h):sum:a.b{*}.as_rate() / sum:a.c{*}.as_rate() > 1", []string{"count", "count"}, []time.Duration{10 * sec, 0}, 1, "sum:a.b{*}.as_rate().fill(null).rollup(sum, 20)", ""},
		{"avg(last_1h):sum:a.b{*}.as_rate() / sum:a.c{*}.as_rate() > 1", []string{"count", "count"}, []time.Duration{10 * sec, 60 * sec}, 1, "", "different intervals"},
		{"avg(last_1h):sum:a.b{*}.as_rate() / avg:a.c{*} > 1", []string{"count", "gauge"}, []time.Duration{10 * sec, 0}, 1, "sum:a.b{*}.as_rate().fill(null).rollup(sum, 20)", ""},
		{"avg(last_1h):sum:a.b{*}.as_rate() / avg:a.c{*} > 1", []string{"count", "gauge"}, []time.Duration{60 * sec, 0}, 1, "", "different intervals"},
		{"avg(last_5m):sum:a.b{*}.as_rate() > 1", []string{"count"}, []time.Duration{600 * sec}, 1, "", "less often than its window"},
		{"avg(last_1w):sum:a.b{*}.as_rate() > 1", []string{"count"}, []time.Duration{10 * sec}, 1, "sum:a.b{*}.as_rate().fill(null).rollup(sum, 3600)", ""},
		{"avg(last_1w):avg:a.b{*}.as_rate() > 1", []string{"gauge"}, []time.Duration{0}, 1, "avg:a.b{*}.rollup(avg, 3600)", ""},
		{"change(avg(last_5h),5m_ago):sum:a.b{*}.as_rate() > 1", []string{"count", "count"}, []time.Duration{0, 0}, 1, "sum:a.b{*}.as_rate().fill(null).rollup(sum, 120)", ""},
	} {
		q, err := parseMonitorQuery(c.query)
		if err != nil {
			t.Fatal(c.query, err)
		}
		if err := q.ByKinds(c.kinds, c.sent); (err == nil) != (c.why == "") || err != nil && !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s of %v each %v: %v, want %q", c.query, c.kinds, c.sent, err, c.why)
		}
		if c.why != "" {
			continue
		}
		if m := q.OfKinds(c.kinds, c.sent).Metrics()[0]; m.Per() != c.per || m.Inner(time.Minute) != c.asks {
			t.Errorf("%s of %v each %v asks %s, %v times, want %s, %v", c.query, c.kinds, c.sent, m.Inner(time.Minute), m.Per(), c.asks, c.per)
		}
	}
}

// The interval of a window is the longest there are 150 of in it, as an account had
// it on both sides of each.
func TestDatadogPace(t *testing.T) {
	for _, c := range []struct {
		from, to int // minutes
		every    time.Duration
	}{
		{1, 4, time.Second},
		{5, 12, 2 * time.Second},
		{13, 24, 5 * time.Second},
		{25, 49, 10 * time.Second},
		{50, 74, 20 * time.Second},
		{75, 149, 30 * time.Second},
		{150, 299, time.Minute},
		{300, 749, 2 * time.Minute},
		{750, 1499, 5 * time.Minute},
		{1500, 2999, 10 * time.Minute},
		{3000, 4499, 20 * time.Minute},
		{4500, 8999, 30 * time.Minute},
		{9000, 17999, time.Hour},
		{18000, 35999, 2 * time.Hour},
		{36000, 43200, 4 * time.Hour},
	} {
		for m := c.from; m <= c.to; m++ {
			if got := pace(time.Duration(m) * time.Minute); got != c.every {
				t.Fatalf("over %d minutes: every %v, want %v", m, got, c.every)
			}
		}
	}
}
