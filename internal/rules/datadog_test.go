package rules

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The queries and documents here are the shapes Datadog's documentation
// gives ("Monitor API", "Metric Monitor"), with made-up names and numbers:
// no Datadog was read.

func TestMonitorQuery(t *testing.T) {
	m, h, d := time.Minute, time.Hour, 24*time.Hour
	for _, c := range []struct {
		query string
		want  MonitorQuery
		inner string
	}{
		{"avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 90",
			MonitorQuery{"avg", 5 * m, "m", "avg", "system.cpu.user", "env:prod", []string{"host"}, ">", 90, "", nil, nil, nil, nil, 0, nil, false, 0},
			"rollup(avg:system.cpu.user{env:prod} by {host}.rollup(avg, 10), 'avg', 60)"},
		{"max(last_1h):sum:checkout.errors{*} >= 1.5",
			MonitorQuery{"max", h, "h", "sum", "checkout.errors", "*", nil, ">=", 1.5, "", nil, nil, nil, nil, 0, nil, false, 0},
			"rollup(sum:checkout.errors{*}.rollup(avg, 10), 'max', 60)"},
		{"min(last_1d):min:disk.free{service:checkout AND env IN (prod,stage)} by {host,device} < -2e3",
			MonitorQuery{"min", d, "d", "min", "disk.free", "service:checkout AND env IN (prod,stage)", []string{"host", "device"}, "<", -2000, "", nil, nil, nil, nil, 0, nil, false, 0},
			"rollup(min:disk.free{service:checkout AND env IN (prod,stage)} by {host,device}.rollup(avg, 10), 'min', 60)"},
		{"sum(last_1w):max:queue.depth{team:a,!env:dev} != 0",
			MonitorQuery{"sum", 7 * d, "w", "max", "queue.depth", "team:a,!env:dev", nil, "!=", 0, "", nil, nil, nil, nil, 0, nil, false, 0},
			"rollup(max:queue.depth{team:a,!env:dev}.rollup(avg, 10), 'sum', 60)"},
		// A tag's value may look like a function: it is the scope's, sent as
		// it is.
		{"sum(last_5m):sum:checkout.errors{env:prod} by {service}.as_count() > 20",
			MonitorQuery{"sum", 5 * m, "m", "sum", "checkout.errors", "env:prod", []string{"service"}, ">", 20, "as_count", nil, nil, nil, nil, 0, nil, false, 0},
			"rollup(sum:checkout.errors{env:prod} by {service}.as_count().fill(null).rollup(sum, 10), 'sum', 60)"},
		{"avg(last_5m):sum:checkout.errors{*}.as_rate() > 0.5",
			MonitorQuery{"avg", 5 * m, "m", "sum", "checkout.errors", "*", nil, ">", 0.5, "as_rate", nil, nil, nil, nil, 0, nil, false, 0},
			"rollup(sum:checkout.errors{*}.as_rate().fill(null).rollup(avg, 10), 'avg', 60)"},
		{"avg(last_15m):avg:a.b{path:/x.rollup(1)} == 1",
			MonitorQuery{"avg", 15 * m, "m", "avg", "a.b", "path:/x.rollup(1)", nil, "==", 1, "", nil, nil, nil, nil, 0, nil, false, 0},
			"rollup(avg:a.b{path:/x.rollup(1)}.rollup(avg, 10), 'avg', 60)"},
	} {
		got, err := parseMonitorQuery(c.query)
		if err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		if !slices.Equal(got.By, c.want.By) || got.TimeAgg != c.want.TimeAgg || got.Window != c.want.Window || got.Unit != c.want.Unit ||
			got.SpaceAgg != c.want.SpaceAgg || got.Metric != c.want.Metric || got.Scope != c.want.Scope || got.Op != c.want.Op || got.Threshold != c.want.Threshold || got.Mod != c.want.Mod {
			t.Errorf("%s: %+v, want %+v", c.query, got, c.want)
		}
		if in := got.Inner(time.Minute); in != c.inner {
			t.Errorf("%s: inner %s, want %s", c.query, in, c.inner)
		}
		// The finest points Datadog keeps, whatever the step.
		if in := got.Inner(20 * time.Second); !strings.Contains(in, ", 10), ") || !strings.HasSuffix(in, ", 20)") {
			t.Errorf("%s: inner at 20s %s", c.query, in)
		}
	}
	for query, why := range map[string]string{
		"avg(last_4h):anomalies(avg:a.b{*}, 'basic', 2) >= 1":                                       "Datadog's own model",
		"avg(last_4h):outliers(avg:a.b{*} by {host}, 'DBSCAN', 3) > 0":                              "Datadog's own model",
		"max(next_1w):forecast(avg:a.b{*}, 'linear', 1) >= 90":                                      "Datadog's own model",
		"change(avg(last_5m),1mo_ago):avg:a.b{*} > 1":                                               "minutes, hours, days or weeks",
		"change(avg(last_5m),5m):avg:a.b{*} > 1":                                                    "minutes, hours, days or weeks",
		"change(avg(last_5m),last_0m):avg:a.b{*} > 1":                                               "past the month",
		"change(avg(last_5m),5w_ago):avg:a.b{*} > 1":                                                "past the month",
		"change(avg(last_5m)):avg:a.b{*} > 1":                                                       "plain form",
		"change(median(last_5m),last_5m):avg:a.b{*} > 1":                                            "time aggregation median",
		"change(percentile(last_5m),last_5m):avg:a.b{*} > 1":                                        "such as p95:, alone",
		"change(avg(last_5m),last_5m):abs(avg:a.b{*}) > 1":                                          "the function abs",
		"abs(change(avg(last_5m),last_5m)):avg:a.b{*} > 1":                                          "isn't replayed",
		"change(avg(last_5m),last_5m):sum:a.b{*}.as_count() > 1":                                    "as_count with the time aggregation sum",
		"percentile(last_5m):avg:a.b{*} > 1":                                                        "such as p95:, alone",
		"percentile(last_5m):p95:a.b{*} == 1":                                                       "percentile() with ==",
		"percentile(last_5m):p95:a.b{*} - p50:a.b{*} > 1":                                           "one metric against a number",
		"percentile(last_5m):p95:a.b{*} * 1000 > 1":                                                 "one metric against a number",
		"percentile(last_5m):week_before(p95:a.b{*}) > 1":                                           "one metric against a number",
		"change(percentile(last_5m),last_5m):p95:a.b{*} > 1":                                        "one metric against a number",
		"percentile(last_1d):p95:a.b{*} > 1":                                                        "a day or more",
		"percentile(last_5m):default_zero(p95:a.b{*}) > 1":                                          "default_zero() of a distribution",
		"avg(last_5m):default_zero(p95:a.b{*}) > 1":                                                 "default_zero() of a distribution",
		"avg(last_15m):p95:a.b{*} > 1":                                                              "the avg of a percentile over more than 10 minutes",
		"avg(last_5m):p95:a.b{*}.rollup(avg, 300) > 1":                                              "more than a minute",
		"avg(last_5m):p95:a.b{*}.as_rate() > 1":                                                     "a percentile with .as_count()",
		"avg(last_5m):p95:a.b{*}.fill(last, 60) > 1":                                                "a percentile with .as_count()",
		"avg(last_5m):p100:a.b{*} > 1":                                                              "plain form",
		"avg(last_5m):p0:a.b{*} > 1":                                                                "plain form",
		"avg(last_5m):count_nonzero(a.b{*}) > 1":                                                    "the function count_nonzero",
		"avg(last_5m):sum:a.b{*}.as_count() > 1":                                                    "as_count with the time aggregation sum",
		"sum(last_5m):sum:a.b{*}.as_count().as_rate() > 1":                                          "plain form",
		"avg(last_5m):moving_rollup(avg:a.b{*}, 60, 'sum') > 1":                                     "the function moving_rollup",
		"avg(last_5m):rollup(avg:a.b{*}, 'avg', 60) > 1":                                            "the function rollup",
		"avg(last_5m):avg:a.b{*}.rollup() > 1":                                                      "isn't of the form",
		"avg(last_5m):avg:a.b{*}.rollup(p95, 60) > 1":                                               "isn't of the form",
		"avg(last_5m):avg:a.b{*}.rollup('avg, 60) > 1":                                              "isn't of the form",
		"avg(last_5m):avg:a.b{*}.rollup(avg60) > 1":                                                 "isn't of the form",
		"avg(last_5m):avg:a.b{*}.rollup(, 60) > 1":                                                  "isn't of the form",
		"avg(last_1d):avg:a.b{*}.rollup(avg, daily, 12am) > 1":                                      "isn't of the form",
		"avg(last_5m):avg:a.b{*}.rollup(avg, 7) > 1":                                                "10 seconds",
		"avg(last_5m):avg:a.b{*}.rollup(avg, 0) > 1":                                                "10 seconds",
		"avg(last_5m):avg:a.b{*}.rollup(avg, 172800) > 1":                                           "up to a day",
		"avg(last_3h):avg:a.b{*}.rollup(avg) > 1":                                                   "names no interval",
		"avg(last_5m):avg:a.b{*}.rollup(max, 60).rollup(avg, 300) > 1":                              "plain form",
		"avg(last_5m):sum:a.b{*}.as_count().rollup(sum, 60) > 1":                                    "as_count with the time aggregation sum",
		"avg(last_5m):avg:a.b{*} / > 1":                                                             "plain form",
		"avg(last_5m):(avg:a.b{*} > 1":                                                              "plain form",
		"avg(last_5m):avg:a.b{*}) > 1":                                                              "plain form",
		"avg(last_5m):avg:a.b{*} % 2 > 1":                                                           "plain form",
		"avg(last_5m):avg:a.b{*} 2 > 1":                                                             "plain form",
		"avg(last_5m):2 * 3 > 1":                                                                    "numbers alone",
		"avg(last_5m):avg:a.b{*} * 1e999 > 1":                                                       "isn't one",
		"avg(last_5m):avg:a.b{*} by {x} / avg:a.b{*} by {y} > 1":                                    "grouped by keys",
		"avg(last_5m):" + strings.Repeat("(", 40) + "avg:a.b{*}" + strings.Repeat(")", 40) + " > 1": "nested too deep",
		"avg(last_5m):" + strings.Repeat("-", 40) + "avg:a.b{*} > 1":                                "nested too deep",
		"avg(last_5m):avg:a.b{*}" + manyMetrics(17) + " > 1":                                        "more than 16 metrics",
		`formula("a / b").rollup("avg").last("5m") > threshold`:                                     "a formula query",
		"avg(last_5m):abs(avg:a.b{*}) > 1":                                                          "the function abs",
		"median(last_5m):avg:a.b{*} > 1":                                                            "time aggregation median",
		"avg(last_0m):avg:a.b{*} > 1":                                                               "past what Datadog documents",
		"avg(last_2d):avg:a.b{*} > 1":                                                               "past what Datadog documents",
		"avg(current_1mo):avg:a.b{*} > 1":                                                           "window",
		"avg(last_5m):avg:a.b{} > 1":                                                                "plain form",
		"avg(last_5m):avg:a.b{env:{x}} > 1":                                                         "",
		"avg(last_5m):avg:a.b{env:a)} > 1":                                                          "parentheses",
		"avg(last_5m):avg:a.b{env:a\x01} > 1":                                                       "don't show",
		"avg(last_5m):avg:a.b{env:a‮} > 1":                                                          "don't show",
		"avg(last_5m):avg:a.b{*} by {host,host} > 1":                                                "plain form",
		"avg(last_5m):avg:a.b{*} > x":                                                               "isn't a number",
		"avg(last_5m):avg:a.b{*} > NaN":                                                             "isn't a number",
		"avg(last_5m):avg:a.b{*} > 1 or 2":                                                          "plain form",
		"avg(last_5m):avg:a.b{" + strings.Repeat("x", 2000) + "} > 1":                               "scope is over",
		"avg(last_5m):avg:a.b{*} > 1" + strings.Repeat(" ", 5000):                                   "over 4096 bytes",
		`"disk.space".over("env:prod").last(2).count_by_status()`:                                   "plain form",
	} {
		if _, err := parseMonitorQuery(query); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%.80q: %v, want %q", query, err, why)
		}
	}
}

// change() and pct_change() have their metrics read twice, and compared.
func TestMonitorChange(t *testing.T) {
	for query, want := range map[string]struct {
		ago time.Duration
		v   float64
	}{
		"change(avg(last_5m),last_5m):avg:a.b{*} > 1":                {5 * time.Minute, 2},
		"change(sum(last_1h), 1d_ago):sum:a.b{*}.as_count() > 1":     {24 * time.Hour, 2},
		"pct_change(avg(last_5m),1w_ago):avg:a.b{*} > 1":             {7 * 24 * time.Hour, 50},
		"pct_change(max(last_5m),last_1h):avg:a.b{*} * 2 + 2 > 1":    {time.Hour, 40},
		"change(avg(last_5m),1m_ago):avg:a.b{*}.rollup(max, 60) > 1": {time.Minute, 2},
	} {
		q, err := parseMonitorQuery(query)
		if err != nil {
			t.Errorf("%s: %v", query, err)
			continue
		}
		ms := q.Metrics()
		if len(ms) != 2 || ms[0].Ago != 0 || ms[1].Ago != want.ago || ms[0].Inner(Finest) != ms[1].Inner(Finest) {
			t.Errorf("%s: metrics %+v", query, ms)
		}
		if v := q.Value([]float64{6, 4}); v != want.v {
			t.Errorf("%s: from 4 to 6 is %v, want %v", query, v, want.v)
		}
	}
}

// A timeshift() and such has the metrics in it read as they were, and one in
// another adds up; a number is what it was.
func TestMonitorTimeshift(t *testing.T) {
	const h, d = time.Hour, 24 * time.Hour
	for _, c := range []struct {
		query string
		ago   []time.Duration
		v     float64 // of 6, 4, 2 and 1
	}{
		{"avg(last_5m):avg:a.b{*} / week_before(avg:a.b{*}) > 1", []time.Duration{0, 7 * d}, 1.5},
		{"avg(last_5m):timeshift(avg:a.b{*}, -600) > 1", []time.Duration{10 * time.Minute}, 6},
		{"avg(last_5m):hour_before( avg:a.b{*} by {host}.rollup(max, 60) ) > 1", []time.Duration{h}, 6},
		{"avg(last_5m):day_before(avg:a.b{*}) - month_before(avg:a.b{*}) > 1", []time.Duration{d, 28 * d}, 2},
		{"avg(last_5m):timeshift(hour_before(avg:a.b{*} - avg:c.d{*}),-60) * avg:c.d{*} > 1", []time.Duration{h + time.Minute, h + time.Minute, 0}, 4},
		{"avg(last_5m):timeshift(avg:a.b{*}, 0) + avg:a.b{*} > 1", []time.Duration{0}, 12},
		{"avg(last_5m):hour_before(10 - avg:a.b{*}) > 1", []time.Duration{h}, 4},
		{`avg(last_5m):calendar_shift(avg:a.b{*}, "-7d", "America/New_York") > 1`, []time.Duration{7 * d}, 6},
		{"avg(last_5m):calendar_shift(avg:a.b{*}, '-2w', 'UTC') > 1", []time.Duration{14 * d}, 6},
		{"avg(last_5m):default_zero(hour_before(avg:a.b{*})) > 1", []time.Duration{h}, 6},
		{"avg(last_5m):timeshift(\n\tavg:a.b{*},\n\t-60\n) > 1", []time.Duration{time.Minute}, 6},
		{"avg(last_5m):calendar_shift(avg:a.b{*},\n'-1d',\n'UTC'\n) > 1", []time.Duration{d}, 6},
		{"avg(last_5m):default_zero(timeshift(avg:a.b{*}.rollup(avg, 60), -120)) > 1", []time.Duration{2 * time.Minute}, 6},
		{"change(avg(last_5m),10m_ago):hour_before(avg:a.b{*}) > 1", []time.Duration{h, h + 10*time.Minute}, 2},
		{"sum(last_5m):sum:a.b{*}.as_count() / week_before(sum:a.b{*}.as_count()) > 1", []time.Duration{0, 7 * d}, 1.5},
	} {
		q, err := parseMonitorQuery(c.query)
		if err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		var ago []time.Duration
		for _, m := range q.Metrics() {
			ago = append(ago, m.Ago)
			if strings.Contains(m.Inner(Finest), "shift") || strings.Contains(m.Inner(Finest), "before") {
				t.Errorf("%s: asked %s", c.query, m.Inner(Finest))
			}
		}
		if !slices.Equal(ago, c.ago) {
			t.Errorf("%s: read %v before, want %v", c.query, ago, c.ago)
			continue
		}
		if v := q.Value([]float64{6, 4, 2, 1}[:len(ago)]); v != c.v {
			t.Errorf("%s: comes to %v, want %v", c.query, v, c.v)
		}
	}
	if _, err := parseMonitorQuery("change(avg(last_5m),1w_ago):month_before(avg:a.b{*}) > 1"); err == nil || !strings.Contains(err.Error(), "31 days") {
		t.Errorf("a change() of what is 28 days before with a week more: %v", err)
	}
	for in, why := range map[string]string{
		"timeshift(X, 3600)":     "what comes after",
		"timeshift(X, -15)":      "10 seconds",
		"timeshift(X, -1.5)":     "of the form timeshift(",
		"timeshift(X)":           "of the form timeshift(",
		"timeshift(X, -2678401)": "10 seconds",
		"timeshift(X, -2678410)": "31 days",
		"default_zero(timeshift(X.rollup(avg, 300), -60))": "whole number of its intervals before",
		"week_before(month_before(X))":                     "31 days",
		"week_before(X, 2)":                                "plain form",
		"week_before(X":                                    "plain form",
		"week_before(X).rollup(avg, 60)":                   "plain form",
		"week_before(abs(X))":                              "the function abs",
		"calendar_shift(X, '-1mo', 'UTC')":                 "months",
		"calendar_shift(X, '-7d')":                         "of the form calendar_shift(",
		"calendar_shift(X, '7d', 'UTC')":                   "of the form calendar_shift(",
		"week_before(5)":                                   "numbers alone",
		strings.Repeat("hour_before(", 40) + "X" + strings.Repeat(")", 40): "nested too deep",
	} {
		query := "avg(last_5m):" + strings.ReplaceAll(in, "X", "avg:a.b{*}") + " > 1"
		if _, err := parseMonitorQuery(query); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%.80s: %v, want %q", query, err, why)
		}
	}
}

// A .rollup() is asked as it is written, with the interval an account gave one
// that names none.
func TestMonitorRollup(t *testing.T) {
	for _, c := range []struct{ query, inner, own, within, level string }{
		{"avg(last_5m):avg:a.b{x:1} by {host}.rollup(max, 300) > 1", "avg:a.b{x:1} by {host}.rollup(max, 300)",
			"avg:a.b{x:1} by {host}.fill(null).rollup(max, 300)", "avg:a.b{x:1} by {host}.fill(null).rollup(max, 10)", "avg:a.b{x:1} by {host}.rollup(max, 10)"},
		{"avg(last_5m):avg:a.b{*}.rollup('sum',60) > 1", "avg:a.b{*}.rollup(sum, 60)", "avg:a.b{*}.fill(null).rollup(sum, 60)", "avg:a.b{*}.fill(null).rollup(sum, 10)", ""},
		{"avg(last_5m):avg:a.b{*}.rollup(60) > 1", "avg:a.b{*}.rollup(avg, 60)", "avg:a.b{*}.fill(null).rollup(avg, 60)", "avg:a.b{*}.fill(null).rollup(avg, 10)", ""},
		{"avg(last_1h):avg:a.b{*}.rollup(count) > 1", "avg:a.b{*}.rollup(count, 20)", "avg:a.b{*}.fill(null).rollup(count, 20)", "avg:a.b{*}.fill(null).rollup(count, 10)", ""},
		{"avg(last_15m):avg:a.b{*}.rollup(avg) > 1", "avg:a.b{*}.rollup(avg, 10)", "avg:a.b{*}.fill(null).rollup(avg, 10)", "avg:a.b{*}.fill(null).rollup(avg, 10)", ""},
		// The same either way round, and with nothing to fill in.
		{"sum(last_5m):sum:a.b{*}.as_count().rollup(sum, 120) > 1", "sum:a.b{*}.as_count().fill(null).rollup(sum, 120)", "", "sum:a.b{*}.as_count().fill(null).rollup(sum, 10)", ""},
		{"sum(last_5m):sum:a.b{*}.rollup(sum, 120).as_count() > 1", "sum:a.b{*}.as_count().fill(null).rollup(sum, 120)", "", "sum:a.b{*}.as_count().fill(null).rollup(sum, 10)", ""},
		// One metric, however its interval is written.
		{"avg(last_5m):avg:a.b{*}.rollup(avg) + avg:a.b{*}.rollup(avg, 10) - avg:a.b{*}.rollup(10) > 1", "avg:a.b{*}.rollup(avg, 10)", "avg:a.b{*}.fill(null).rollup(avg, 10)", "avg:a.b{*}.fill(null).rollup(avg, 10)", ""},
	} {
		got, err := parseMonitorQuery(c.query)
		if err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		if len(got.Metrics()) != 1 {
			t.Fatalf("%s: %d metrics", c.query, len(got.Metrics()))
		}
		q := got.Metrics()[0]
		inner := q.Inner(time.Minute)
		within, level := q.Within()
		if inner != c.inner || within != c.within || level != c.level || c.own != "" && OwnPoints(inner) != c.own {
			t.Errorf("%s: asked %s, own %s, within %s, level %s", c.query, inner, OwnPoints(inner), within, level)
		}
		if v := got.Value([]float64{7}); v != 7 {
			t.Errorf("%s: of 7 comes to %v", c.query, v)
		}
	}
}

// A .fill() is asked as it is written, its own points with the .fill(null)
// after it, which is the one Datadog goes by; and a default_zero() is worked out
// here, of the metric as it is.
func TestMonitorFill(t *testing.T) {
	for _, c := range []struct {
		query, inner, own string
		how               string // "" where nothing is filled in
		after             time.Duration
	}{
		{"avg(last_5m):avg:a.b{x:1} by {host}.fill(last, 60) > 1", "avg:a.b{x:1} by {host}.fill(last, 60).rollup(avg, 10)", "avg:a.b{x:1} by {host}.fill(last, 60).fill(null).rollup(avg, 10)", "last", time.Minute},
		{"avg(last_5m):avg:a.b{*}.fill(linear) > 1", "avg:a.b{*}.fill(linear, 300).rollup(avg, 10)", "avg:a.b{*}.fill(linear, 300).fill(null).rollup(avg, 10)", "linear", 5 * time.Minute},
		{"avg(last_5m):sum:a.b{*}.fill(zero) > 1", "sum:a.b{*}.fill(zero, 300).rollup(avg, 10)", "sum:a.b{*}.fill(zero, 300).fill(null).rollup(avg, 10)", "zero", 5 * time.Minute},
		{"avg(last_5m):avg:a.b{*}.fill(zero) > 1", "avg:a.b{*}.fill(zero, 300).fill(null).rollup(avg, 10)", "", "", 0},
		{"avg(last_5m):avg:a.b{*}.fill(last).fill(null) > 1", "avg:a.b{*}.fill(null, 300).fill(null).rollup(avg, 10)", "", "", 0},
		{"avg(last_5m):sum:a.b{*}.fill(last,600).as_rate() > 1", "sum:a.b{*}.as_rate().fill(last, 600).rollup(avg, 10)", "sum:a.b{*}.as_rate().fill(last, 600).fill(null).rollup(avg, 10)", "last", 10 * time.Minute},
		{"avg(last_5m):avg:a.b{*}.rollup(max, 60).fill(last) > 1", "avg:a.b{*}.fill(last, 300).rollup(max, 60)", "avg:a.b{*}.fill(last, 300).fill(null).rollup(max, 60)", "last", 5 * time.Minute},
		{"avg(last_5m):default_zero(avg:a.b{*}) > 1", "avg:a.b{*}.rollup(avg, 10)", "avg:a.b{*}.fill(null).rollup(avg, 10)", "linear", 5 * time.Minute},
	} {
		got, err := parseMonitorQuery(c.query)
		if err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		q := got.Metrics()[0]
		inner := q.Inner(Finest)
		how, after := q.Filled()
		alone := func(s string) string {
			return strings.TrimSuffix(strings.TrimPrefix(s, "rollup("), ", 'avg', 10)")
		}
		if alone(inner) != c.inner || c.own != "" && alone(OwnPoints(inner)) != c.own || q.Unfilled() != (c.how == "") || c.how != "" && (how != c.how || after != c.after) {
			t.Errorf("%s: asked %s, own %s, filled in %v %s for %s", c.query, inner, OwnPoints(inner), !q.Unfilled(), how, after)
		}
		if v := got.Value([]float64{7}); v != 7 || got.Zeroed() != strings.Contains(c.query, "zero(avg") {
			t.Errorf("%s: of 7 comes to %v", c.query, v)
		}
	}
	const a, b = "avg:a.b{*}", "sum:c.d{*}"
	for query, want := range map[string]time.Duration{ // 0 where it is refused
		"avg(last_4m):default_zero(" + a + ")":                                              time.Second,
		"sum(last_5m):default_zero(" + a + ")":                                              2 * time.Second,
		"sum(last_20m):default_zero(" + a + ")":                                             5 * time.Second,
		"sum(last_4h):default_zero(" + a + ".fill(null))":                                   time.Minute,
		"avg(last_1d):default_zero(" + a + ")":                                              5 * time.Minute,
		"sum(last_1d):default_zero(" + a + ")":                                              5 * time.Minute,
		"avg(last_735m):default_zero(" + a + ")":                                            10 * time.Second,
		"sum(last_735m):default_zero(" + a + ")":                                            0,
		"avg(last_13m):default_zero(" + a + ".fill(null))":                                  5 * time.Second,
		"avg(last_1d):default_zero(" + a + " / " + b + ")":                                  5 * time.Minute,
		"avg(last_735m):default_zero(" + a + " / " + b + ")":                                0,
		"sum(last_1d):default_zero(" + b + ".as_rate())":                                    10 * time.Second,
		"sum(last_1d):default_zero(" + a + ".rollup(avg, 300))":                             5 * time.Minute,
		"avg(last_5m):default_zero(" + a + ".rollup(avg, 60)) + " + b:                       2 * time.Second,
		"avg(last_5m):default_zero(" + a + ".rollup(avg, 60)) + " + b + ".as_rate()":        0,
		"avg(last_5m):default_zero(" + a + ".rollup(avg, 60)) + " + b + ".rollup(avg, 300)": 0,
		"sum(last_5m):default_zero(" + b + ".as_count()) + " + a:                            0,
		"sum(last_1d):default_zero(" + b + ".as_count() / sum:e{*}.as_count())":             5 * time.Minute,
		"change(avg(last_5m),10m_ago):default_zero(" + a + ".rollup(avg, 300))":             5 * time.Minute,
		"change(avg(last_5m),1m_ago):default_zero(" + a + ".rollup(avg, 300))":              0,
		"avg(last_5m):default_zero(" + a + ", 5)":                                           0,
		"avg(last_5m):default_zero(5)":                                                      0,
		"avg(last_5m):" + a + ".fill(none)":                                                 0,
		"avg(last_5m):" + a + ".fill(last, 5m)":                                             0,
		"avg(last_5m):" + a + ".fill(last, 601)":                                            0,
		"avg(last_5m):fill(" + a + ", last)":                                                0,
		"avg(last_5m):" + a + ".default_zero()":                                             0,
	} {
		q, err := parseMonitorQuery(query + " > 1")
		if err != nil || want == 0 {
			if err == nil || want != 0 {
				t.Errorf("%s: %v; want %s", query, err, want)
			}
		} else if q.Grid() != want {
			t.Errorf("%s: every %s, want %s", query, q.Grid(), want)
		}
	}
}

func manyMetrics(n int) string {
	var b strings.Builder
	for i := range n - 1 {
		fmt.Fprintf(&b, " + avg:a.c%d{*}", i)
	}
	return b.String()
}

// Arithmetic is worked out as Datadog reads it, * and / first and from the
// left, of its metrics, each asked by itself and once.
func TestMonitorArithmetic(t *testing.T) {
	of := map[string]float64{"a": 12, "b": 4, "c": 2}
	for _, c := range []struct {
		math, by, asked string
		want            float64
	}{
		{"avg:a{*} / avg:b{*}", "", "avg:a{*} avg:b{*}", 3},
		{"avg:a{*} by {x} - avg:b{*} * avg:c{*} by {y,x}", "y,x", "avg:a{*} by {x} avg:b{*} avg:c{*} by {y,x}", 4},
		{"avg:a{*}/avg:b{*}/avg:c{*}", "", "avg:a{*} avg:b{*} avg:c{*}", 1.5},
		{"( avg:a{*} - avg:b{*} ) / avg:a{*} * 100", "", "avg:a{*} avg:b{*}", 100 * 8. / 12},
		{"100 - avg:a{*} -1", "", "avg:a{*}", 87},
		{"-avg:a{*} * -2.5e0", "", "avg:a{*}", 30},
		{"sum:a{*}.as_rate() / sum:b{*}.as_rate()", "", "sum:a{*}.as_rate().fill(null) sum:b{*}.as_rate().fill(null)", 3},
		{"(avg:a{*}) * 1", "", "avg:a{*}", 12},
	} {
		q, err := parseMonitorQuery("avg(last_5m):" + c.math + " > 1")
		if err != nil {
			t.Errorf("%s: %v", c.math, err)
			continue
		}
		if got := strings.Join(q.By, ","); got != c.by {
			t.Errorf("%s: grouped by %s", c.math, got)
		}
		var vs []float64
		var asked []string
		for _, m := range q.Metrics() {
			vs = append(vs, of[m.Metric])
			asked = append(asked, strings.TrimSuffix(strings.TrimPrefix(m.Inner(time.Minute), "rollup("), ".rollup(avg, 10), 'avg', 60)"))
		}
		if got := strings.Join(asked, " "); got != c.asked {
			t.Errorf("%s: asked %s, want %s", c.math, got, c.asked)
		}
		if got := q.Value(vs); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: %v, want %v", c.math, got, c.want)
		}
	}
	// One metric alone, whatever is around it, is the plain query it was.
	plain, _ := parseMonitorQuery("avg(last_5m):avg:a{*} > 1")
	if q, err := parseMonitorQuery("avg(last_5m):((avg:a{*})) > 1"); err != nil || !reflect.DeepEqual(q, plain) {
		t.Errorf("%+v %v", q, err)
	}
	b, _ := json.Marshal(plain)
	if strings.Contains(string(b), "math") || strings.Contains(string(b), `"of"`) {
		t.Errorf("a plain query's digest is another: %s", b)
	}
}

// FuzzMonitorQuery holds what is accepted to what is sent back: an inner
// query with no brace or character of its scope that would end it early.
func FuzzMonitorQuery(f *testing.F) {
	f.Add("avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 90")
	f.Add("max(last_1d):sum:a.b{x IN (1,2)} <= -1.5e3")
	f.Add(`avg(last_5m):timeshift(avg:a.b{*} / hour_before(avg:c{*}), -60) - calendar_shift(avg:a.b{*}, "-7d", "UTC") > 1`)
	f.Add("sum(last_5m):sum:a.b{*} by {host}.as_count() > 1")
	f.Add("change(sum(last_5m),last_5m):sum:a.b{*} > 1")
	f.Add("pct_change(avg(last_1h), 1w_ago):avg:a.b{*}.rollup(avg, 60) / avg:c{*} > 1")
	f.Add("sum(last_5m):sum:a.b{*} by {host}.rollup('sum', 60).as_count() > 1")
	f.Add("avg(last_5m):default_zero(avg:a.b{*} by {host}.fill(last, 60).rollup(avg, 60)) / default_zero(-avg:c.d{*}.fill(null)) > 1")
	f.Add("avg(last_5m):100 - (avg:a.b{*} by {host} / -avg:c.d{*}) * 1e2 > 1")
	f.Fuzz(func(t *testing.T, s string) {
		q, err := parseMonitorQuery(s)
		if err != nil {
			return
		}
		for _, q := range q.Metrics() {
			in := q.Inner(time.Minute)
			want := 1 + min(len(q.By), 1)
			if strings.Count(in, "{") != want || strings.Count(in, "}") != want || len(q.Scope) > maxScope || len(q.Metric) > maxMetricName || len(q.By) > maxByKeys || q.Window <= 0 {
				t.Errorf("%q: accepted as %+v", s, q)
			}
			for _, r := range in {
				if turns(r) || r < ' ' && r != '\t' && r != '\n' {
					t.Errorf("%q: sends %q", s, in)
				}
			}
		}
		if len(q.Math) > 0 {
			q.Value(make([]float64, len(q.Metrics())))
		}
	})
}

func readMonitors(t *testing.T, name, body string, on bool) ([]Rule, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	rs, _, _, err := ReadPicked(path, Picking{Monitors: on})
	return rs, err
}

func TestMonitorDocuments(t *testing.T) {
	list := `[
 {"id": 11, "name": "Checkout latency {{host.name}}", "type": "query alert", "priority": 2,
  "query": "avg(last_5m):avg:checkout.latency{env:prod} by {host} > 2", "multi": true,
  "message": "slow", "tags": ["service:checkout", "alarm_id:999", "team:a", "team:b"],
  "options": {"thresholds": {"critical": 2, "warning": 1.5, "critical_recovery": 1.8}, "require_full_window": true,
   "evaluation_delay": 60, "notify_no_data": true, "timeout_h": 1}},
 {"id": 12, "name": "Anomaly", "type": "query alert", "query": "avg(last_4h):anomalies(avg:a.b{*}, 'basic', 2) >= 1", "options": {"thresholds": {"critical": 1}}},
 {"id": 13, "name": "Draft", "type": "metric alert", "draft_status": "draft", "query": "avg(last_5m):avg:a.b{*} > 1", "options": {"thresholds": {"critical": 1}}},
 {"id": 14, "name": "Disagrees", "type": "metric alert", "query": "avg(last_5m):avg:a.b{*} > 1", "options": {"thresholds": {"critical": 3}}},
 {"id": 15, "name": "Multi", "type": "metric alert", "multi": true, "query": "avg(last_5m):avg:a.b{*} > 1", "options": {"thresholds": {"critical": 1}}},
 {"id": 16, "name": "Logs", "type": "log alert", "query": "logs(\"status:error\").index(\"*\").rollup(\"count\").last(\"5m\") > 1", "options": {}}
]`
	rs, err := readMonitors(t, "monitors.json", list, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 6 {
		t.Fatalf("%d rules", len(rs))
	}
	by := map[string]Rule{}
	for _, r := range rs {
		by[r.Name] = r
	}
	r := by["Checkout latency {{host.name}}"]
	m := r.Monitor
	if r.Unsupported != "" || r.Cloud != "datadog" || m.ID != 11 || *m.Warning != 1.5 || *m.CriticalRecovery != 1.8 || m.EvaluationDelay != time.Minute ||
		m.NewGroupDelay != 0 || m.HostDelay != 5*time.Minute || m.NoData != 10*time.Minute || m.Timeout != time.Hour || !m.RequireFullWindow {
		t.Fatalf("%+v %+v", r, m)
	}
	if got := r.Labels; got["severity"] != "P2" || got["service"] != "checkout" || got["team"] != "a" || got["alarm_id"] != "" {
		t.Errorf("labels %v", got)
	}
	if got := r.FiringLabels(map[string]string{"host": "h1", "team": "c"}); got["host"] != "h1" || got["team"] != "c" || got["severity"] != "P2" {
		t.Errorf("firing labels %v", got)
	}
	if want := []string{UnseenPoints, UnseenHostDelay}; !slices.Equal(slices.DeleteFunc(r.Unseen(), func(c string) bool { return c == UnseenLate }), want) {
		t.Errorf("unseen %v", r.Unseen())
	}
	for name, why := range map[string]string{
		"Anomaly": "Datadog's own model", "Draft": "draft", "Disagrees": "doesn't document which wins",
		"Multi": "multi field", "Logs": "another of Datadog's products",
	} {
		if got := by[name].Unsupported; !strings.Contains(got, why) {
			t.Errorf("%s: %q, want %q", name, got, why)
		}
	}
	// One monitor alone, and nothing without Monitors: as before.
	one := `{"id": 11, "name": "One", "type": "metric alert", "query": "avg(last_5m):avg:a.b{*} > 1", "options": {"thresholds": {"critical": "1"}}}`
	if rs, err := readMonitors(t, "one.json", one, true); err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%v %+v", err, rs)
	}
	for _, body := range []string{one, list} {
		if rs, err := readMonitors(t, "monitors.json", body, false); err == nil && len(rs) != 0 {
			t.Errorf("monitors read without Monitors: %+v", rs)
		}
	}
}

func TestMonitorTerraform(t *testing.T) {
	plan := `{"format_version": "1.2", "terraform_version": "1.9.0",
 "planned_values": {"root_module": {"child_modules": [{"address": "module.alerts", "resources": [
  {"address": "module.alerts.datadog_monitor.cpu", "mode": "managed", "type": "datadog_monitor", "name": "cpu",
   "values": {"name": "CPU", "type": "query alert", "query": "avg(last_5m):avg:system.cpu.user{*} by {host} > 90", "message": "m",
    "monitor_thresholds": [{"critical": "90", "warning": "80"}], "require_full_window": false, "new_group_delay": 0, "tags": ["team:a"]}},
  {"address": "module.alerts.datadog_monitor.planned", "mode": "managed", "type": "datadog_monitor", "name": "planned",
   "values": {"name": "Unknown", "type": "query alert", "require_full_window": false}},
  {"address": "module.alerts.datadog_monitor.absent", "mode": "managed", "type": "datadog_monitor", "name": "absent",
   "values": {"name": "Absent", "type": "query alert", "query": "avg(last_5m):avg:a.b{*} > 1", "monitor_thresholds": [{"critical": "1"}]}}
 ]}]}},
 "resource_changes": [{"address": "module.alerts.datadog_monitor.planned", "type": "datadog_monitor", "change": {"actions": ["create"], "after_unknown": {"query": true, "id": true}}}]}`
	rs, err := readMonitors(t, "plan.tfplan.json", plan, true)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Rule{}
	for _, r := range rs {
		by[r.Name] = r
	}
	cpu := by["CPU"]
	if cpu.Unsupported != "" || cpu.Address != "module.alerts.datadog_monitor.cpu" || *cpu.Monitor.Warning != 80 || cpu.Monitor.Critical != 90 ||
		cpu.Identity() != "datadog\x00module.alerts.datadog_monitor.cpu" {
		t.Errorf("%+v %+v", cpu, cpu.Monitor)
	}
	if got := by["Unknown"].Unsupported; !strings.Contains(got, "doesn't know its query") {
		t.Errorf("unknown query: %q", got)
	}
	if got := by["Absent"].Unsupported; !strings.Contains(got, "require_full_window") {
		t.Errorf("absent require_full_window: %q", got)
	}
	if rs, err := readMonitors(t, "plan.tfplan.json", plan, false); err == nil && len(rs) != 0 {
		t.Errorf("monitors read without Monitors: %+v", rs)
	}
}

func TestMonitorBound(t *testing.T) {
	rs, err := readMonitors(t, "m.json", `{"id": 1, "name": "m", "type": "metric alert", "query": "avg(last_5m):avg:a.b{*} > 10",
 "options": {"thresholds": {"critical": 10, "warning": 8, "warning_recovery": 6}}}`, true)
	if err != nil {
		t.Fatal(err)
	}
	r := rs[0]
	bs := r.Bounds()
	if len(bs) != 1 || bs[0].Value != 8 || bs[0].Op != ">" || r.Compares(bs[0]) != "warning" || !r.BoundsDecide() {
		t.Fatalf("%+v", bs)
	}
	got := r.WithBound(bs[0], 9)
	if *got.Monitor.Warning != 9 || *got.Monitor.WarningRecovery != 7 || got.Monitor.Critical != 10 || got.Digest == r.Digest || *r.Monitor.Warning != 8 {
		t.Errorf("%+v", got.Monitor)
	}
	if r.Exactly() == got.Exactly() {
		t.Error("a new number is the same rule")
	}
}

// A plan that names one address over and over gives each of its monitors
// each unknown attribute once, and what reading it allocates grows with its
// size, not with its monitors times its changes.
func TestMonitorUnknownRepeated(t *testing.T) {
	plan := func(n int) string {
		var keys []string
		for _, k := range replayKeys {
			keys = append(keys, strconv.Quote(k)+":true")
		}
		one := `{"mode":"managed","type":"datadog_monitor","address":"a"}`
		change := `{"type":"datadog_monitor","address":"a","change":{"after_unknown":{` + strings.Join(keys, ",") + `}}}`
		return `{"format_version":"1.2","planned_values":{"root_module":{"resources":[` + strings.Repeat(one+",", n-1) + one +
			`]}},"resource_changes":[` + strings.Repeat(change+",", n-1) + change + `]}`
	}
	read := func(n int) (rs []Rule, allocated uint64) {
		body := plan(n)
		path := filepath.Join(t.TempDir(), "plan.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		rs, _, _, err := ReadPicked(path, Picking{Monitors: true})
		runtime.ReadMemStats(&after)
		if err != nil || len(rs) != n {
			t.Fatalf("%d monitors: %d rules, %v", n, len(rs), err)
		}
		return rs, after.TotalAlloc - before.TotalAlloc
	}
	_, small := read(200)
	rs, large := read(800)
	for _, k := range replayKeys {
		if got := strings.Count(rs[0].Unsupported, "doesn't know its "+k+" until"); got != 1 {
			t.Errorf("%s said %d times", k, got)
		}
	}
	// Four times the input: about four times the memory, not sixteen.
	if large > 8*small {
		t.Errorf("allocated %d bytes for 200 monitors, %d for 800", small, large)
	}
}

// Every interval asked is a whole number of the 10 seconds Datadog keeps
// points at, whatever the delay: a sum at a finer one doubles.
func TestMonitorPointsWhole(t *testing.T) {
	for delay, want := range map[time.Duration]time.Duration{
		0: time.Minute, 15 * time.Second: 10 * time.Second, 45 * time.Second: 20 * time.Second,
		48 * time.Second: 20 * time.Second, time.Minute: time.Minute, 90 * time.Second: 30 * time.Second, 4 * time.Second: time.Minute,
	} {
		m := &Monitor{Query: MonitorQuery{Window: 5 * time.Minute, Unit: "m"}, EvaluationDelay: delay}
		if got := m.Points(0, 0); got != want {
			t.Errorf("delay %s: points every %s, want %s", delay, got, want)
		}
		if _, rounded := m.Delay(0); rounded != (delay%(10*time.Second) != 0) {
			t.Errorf("delay %s: rounded %v", delay, rounded)
		}
	}
}

func TestInnerVariants(t *testing.T) {
	for in, want := range map[string][2]string{
		"rollup(avg:m{a:b,c:d} by {host,k}.rollup(avg, 10), 'max', 60)": {
			"rollup(avg:m{a:b,c:d} by {host,k}.fill(null).rollup(avg, 10), 'max', 60)", "rollup(avg:m{a:b,c:d}.rollup(avg, 10), 'max', 60)"},
		"rollup(avg:m{*}.rollup(avg, 10), 'max', 60)": {"rollup(avg:m{*}.fill(null).rollup(avg, 10), 'max', 60)", "rollup(avg:m{*}.rollup(avg, 10), 'max', 60)"},
	} {
		if own, one := OwnPoints(in), Ungrouped(in); own != want[0] || one != want[1] {
			t.Errorf("%s: %q, %q", in, own, one)
		}
	}
}

func TestMonitorNotifyBy(t *testing.T) {
	for _, c := range []struct {
		op, by, notify, want, why string
	}{
		{">", "by {svc,pod}", `["svc"]`, "svc", ""},
		{">", "by {svc,pod}", `["*"]`, "*", ""},
		{">", "by {svc,pod}", `["svc","pod"]`, "", ""}, // as without it
		{">", "", `["*"]`, "", ""},
		{">", "by {svc,pod}", `["host"]`, "", "a key that isn't one"},
		{">", "by {svc,pod}", `["*","svc"]`, "", "a key that isn't one"},
		{"==", "by {svc,pod}", `["svc"]`, "", "notify_by with =="},
	} {
		rs, err := readMonitors(t, "m.json", `{"id":1,"name":"m","type":"query alert","query":"avg(last_5m):avg:a.b{*} `+c.by+" "+c.op+` 5",
			"options":{"thresholds":{"critical":5},"notify_by":`+c.notify+`}}`, true)
		if err != nil || len(rs) != 1 {
			t.Fatal(rs, err)
		}
		if got := strings.Join(rs[0].Monitor.NotifyBy, ","); got != c.want || (c.why == "") != (rs[0].Unsupported == "") || !strings.Contains(rs[0].Unsupported, c.why) {
			t.Errorf("%+v: %q, %q", c, got, rs[0].Unsupported)
		}
	}
}
