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
		{"avg(last_5m):sum:a.b{*}.as_rate() > 1", []string{"count"}, 1, "", ""},
		{"avg(last_5m):sum:a.b{*}.as_rate().rollup(sum, 60) > 1", []string{Distribution}, 1, ".rollup(sum, 60)", ""},
		{"avg(last_1h):sum:a.b{*}.as_rate() > 1", []string{Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_5m):max:a.b{*}.as_rate() > 1", []string{Distribution}, 1, "", ""},
		{"avg(last_1h):count:a.b{*} > 1", []string{Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_2h):count(v: v>1):a.b{*} > 1", []string{Distribution}, 1, ".rollup(sum, 30)", ""},
		{"max(last_4h):max:a.b{*} > 1", []string{Distribution}, 1, ".rollup(max, 60)", ""},
		{"avg(last_1d):avg:a.b{*} > 1", []string{Distribution}, 1, ".rollup(avg, 300)", ""},
		{"avg(last_1h):avg:a.b{*} > 1", []string{"gauge"}, 1, "", ""},
		{"sum(last_1h):count:a.b{*}.as_count() > 1", []string{Distribution}, 1, "", ""},
		{"sum(last_1w):count:a.b{*}.as_count() > 1", []string{Distribution}, 1, "", ""},
		{"avg(last_49m):count:a.b{*} > 1", []string{Distribution}, 1, "", "isn't known"},
		{"avg(last_1w):avg:a.b{*} > 1", []string{Distribution}, 1, "", "isn't known"},
		{"avg(last_1w):avg:a.b{*} > 1", []string{"gauge"}, 1, "", ""},
		{"avg(last_1w):avg:a.b{*}.rollup(avg, 3600) > 1", []string{Distribution}, 1, ".rollup(avg, 3600)", ""},
		{"avg(last_5m):count:a.b{*} > 1", []string{"gauge"}, 1, "", "isn't a distribution"},
		{"avg(last_1h):sum:a.b{*}.as_rate() / sum:a.c{*}.as_rate() > 1", []string{Distribution, "count"}, 1, "", "beside a metric"},
		{"avg(last_1h):count(v: v>1):a.b{*} / sum:a.c{*} > 1", []string{Distribution, "count"}, 1, "", "beside a metric"},
		{"avg(last_1h):avg:a.b{*} - avg:a.c{*} > 1", []string{Distribution, "gauge"}, 1, "", "beside a metric"},
		{"avg(last_1h):sum:a.b{*} / sum:a.b{*}.rollup(sum, 60) > 1", []string{Distribution, Distribution}, 1, "", "beside a metric"},
		{"avg(last_1h):count(v: v>1):a.b{*} / count:a.b{*} > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_30m):sum:a.b{*} / sum:a.c{*} > 1", []string{Distribution, "count"}, 1, "", ""},
		{"sum(last_1h):count:a.b{*}.as_count() / sum:a.c{*}.as_count() > 1", []string{Distribution, "count"}, 1, "", ""},
		{"pct_change(avg(last_5h),5m_ago):sum:a.b{*} > 1", []string{Distribution, Distribution}, 1, "", "whole number of its points"},
		{"pct_change(avg(last_5h),1h_ago):sum:a.b{*} > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 120)", ""},
		{"avg(last_1h):sum:a.b{*} / timeshift(sum:a.b{*}, -30) > 1", []string{Distribution, Distribution}, 1, "", "whole number of its points"},
		{"avg(last_1h):sum:a.b{*} / week_before(sum:a.b{*}) > 1", []string{Distribution, Distribution}, 1, ".rollup(sum, 20)", ""},
		{"avg(last_5m):100 * top5(sum:a.b{*} by {node}) > 1", []string{Distribution}, 1, "", "top"},
		{"sum(last_5m):count(v: v>1):a.b{*}.as_count() / sum:a.c{*}.as_count() > 1", []string{Distribution, "count"}, 1, "", ""},
	} {
		q, err := parseMonitorQuery(c.query)
		if err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		if err := q.ByKinds(c.kinds); (err == nil) != (c.why == "") || err != nil && !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s of %v: %v, want %q", c.query, c.kinds, err, c.why)
		}
		if c.why != "" {
			continue
		}
		m := q.OfKinds(c.kinds).Metrics()[0]
		if got := m.Per(); got != c.per {
			t.Errorf("%s of %v is to be %v times, want %v", c.query, c.kinds, got, c.per)
		}
		if asks := m.Inner(time.Minute); (m.Roll != nil) != (c.asks != "") || !strings.HasSuffix(asks, c.asks) {
			t.Errorf("%s of %v asks %s, want %q", c.query, c.kinds, asks, c.asks)
		}
	}
}
