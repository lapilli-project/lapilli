package rules

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDatadogTop(t *testing.T) {
	const x = "avg:a{*} by {n}"
	for q, want := range map[string]MathStep{
		"top(" + x + ", 5, 'mean', 'desc')":            {Op: "top", N: 5, How: "mean"},
		"top(" + x + ", 12,\"max\" , \"asc\" )":        {Op: "top", N: 12, How: "max", Asc: true},
		"top(" + x + ".fill(null), 1, 'last', 'desc')": {Op: "top", N: 1, How: "last"},
		"top5(" + x + ")":                              {Op: "top", N: 5, How: "mean"},
		"top10_norm(" + x + ")":                        {Op: "top", N: 10, How: "l2norm"},
		"bottom20_area(" + x + " )":                    {Op: "top", N: 20, How: "area", Asc: true},
	} {
		got, err := parseMonitorQuery("avg(last_5m):" + q + " > 5")
		if err != nil || !got.Tops() || len(got.Math) != 2 || got.Math[1] != want {
			t.Errorf("%s: %+v, %v", q, got.Math, err)
		}
	}
	for _, q := range []string{"avg(last_1h):top5(" + x + ") > 5", "avg(last_1h):top5_max(" + x + ".rollup(max, 300)) > 5", "avg(last_30m):top5_max(" + x + ") > 5", "sum(last_1h):top5_max(sum:a{*} by {n}.as_count()) > 5"} {
		if _, err := parseMonitorQuery(q); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	for q, want := range map[string][2]time.Duration{
		"week_before(top5(" + x + "))":                                {7 * 24 * time.Hour, 7 * 24 * time.Hour},
		"timeshift(hour_before(top5(" + x + ")), -60)":                {61 * time.Minute, 61 * time.Minute},
		"top5(timeshift(" + x + ", -60))":                             {time.Minute, 0},
		"top5(day_before(" + x + ".rollup(avg, 20)))":                 {24 * time.Hour, 0},
		"top5(" + x + ") / week_before(" + x + ")":                    {0, 0},
		"hour_before(top5(" + x + ") / week_before(avg:b{*} by {n}))": {time.Hour, time.Hour},
	} {
		got, err := parseMonitorQuery("avg(last_5m):" + q + " > 5")
		if err != nil {
			t.Errorf("%s: %v", q, err)
			continue
		}
		i := slices.IndexFunc(got.Math, func(s MathStep) bool { return s.Op == "top" })
		if ago := [2]time.Duration{got.Of[got.Math[i-1].Of].Ago, got.Math[i].Ago}; ago != want {
			t.Errorf("%s: %v, want %v", q, ago, want)
		}
	}
	got, err := parseMonitorQuery("avg(last_5m):100 * top5(" + x + ") / avg:b{*} by {n} > 5")
	if ops := func() (out []string) {
		for _, s := range got.Math {
			out = append(out, s.Op)
		}
		return
	}(); err != nil || !slices.Equal(ops, []string{"n", "of", "top", "*", "of", "/"}) {
		t.Errorf("%v, %v", ops, err)
	}
	for q, want := range map[string]string{
		"avg(last_5m):top(" + x + ", 5) > 5":                                      "isn't of the form top(",
		"avg(last_5m):top(" + x + ", 5, 'avg', 'desc') > 5":                       "isn't of the form top(",
		"avg(last_5m):top(" + x + ", 0, 'mean', 'desc') > 5":                      "of no groups",
		"avg(last_5m):top7(" + x + ") > 5":                                        "the function top7 isn't replayed",
		"avg(last_5m):top5(" + x + ", 5) > 5":                                     "plain form",
		"avg(last_5m):top5(top10(" + x + ")) > 5":                                 "more than one metric alone",
		"avg(last_5m):top5(" + x + " * 2) > 5":                                    "more than one metric alone",
		"avg(last_5m):hour_before(top5(week_before(" + x + "))) > 5":              "and another around it",
		"avg(last_5m):timeshift(top5(" + x + "), -50) > 5":                        "less than a minute before",
		"avg(last_5m):top5(timeshift(" + x + ".rollup(avg, 300), -600)) > 5":      "doesn't divide a minute",
		"avg(last_5m):top5(timeshift(" + x + ".rollup(avg, 60), -90)) > 5":        "doesn't divide a minute",
		"avg(last_1h):top5(week_before(" + x + ")) > 5":                           "over 30 minutes at most",
		"avg(last_5m):default_zero(top5(" + x + ")) > 5":                          "default_zero()",
		"change(avg(last_5m),last_5m):top5(" + x + ") > 5":                        "a change of a top",
		"avg(last_5m):top5(p95:a{*} by {n}) > 5":                                  "a top of percentiles",
		"sum(last_5m):top5(sum:a{*} by {n}.as_count()) / sum:b{*}.as_count() > 5": "arithmetic of counts or rates",
		"avg(last_5m):top5(sum:a{*} by {n}.as_count()) > 5":                       "sum alone",
		"avg(last_1h):top5_max(" + x + ") > 5":                                    "a top by max over this window",
		"sum(last_2h):top5(sum:a{*} by {n}.as_count()) > 5":                       "a top by mean over this window",
		"avg(last_13m):top5(" + x + ") > 5":                                       "over 1 to 12, 15 to 20 and 25 to 30 minutes",
		"avg(last_2h):top5(" + x + ") > 5":                                        "a top by mean over this window",
		"avg(last_2h):top5(" + x + ".rollup(avg, 60)) > 5":                        "a top by mean over this window",
	} {
		if _, err := parseMonitorQuery(q); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", q, err, want)
		}
	}
	for w, want := range map[time.Duration]time.Duration{time.Minute: time.Second, 5 * time.Minute: 2 * time.Second, 15 * time.Minute: 5 * time.Second, 30 * time.Minute: 10 * time.Second, time.Hour: 10 * time.Second} {
		if got := (MonitorQuery{Window: w}).TopGrid(); got != want {
			t.Errorf("%s: %s, want %s", w, got, want)
		}
	}
}

func TestDatadogTopByKinds(t *testing.T) {
	for _, c := range []struct {
		query string
		kinds []string
		want  string
	}{
		{"top5(avg:a{*} by {n})", []string{"gauge"}, ""},
		{"top5(avg:a{*} by {n})", []string{"distribution"}, "the average of a distribution"},
		{"top5(max:a{*} by {n})", []string{"distribution"}, ""},
		{"top5(sum:a{*} by {n})", []string{"count"}, ""},
		{"top5(avg:a{*} by {n}) / avg:b{*} by {n}", []string{"gauge", "count"}, "counts or rates"},
		{"100 * top5(sum:a{*} by {n})", []string{"count"}, "counts or rates"},
		{"top5(sum:a{*} by {n}) / sum:a{*} by {n}", []string{"count"}, "counts or rates"},
		{"100 * top5(sum:a{*} by {n})", []string{"gauge"}, ""},
	} {
		q, err := parseMonitorQuery("avg(last_5m):" + c.query + " > 5")
		if err != nil {
			t.Fatal(c.query, err)
		}
		if err := q.ByKinds(c.kinds, make([]time.Duration, len(c.kinds))); (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s of %v: %v, want %q", c.query, c.kinds, err, c.want)
		}
	}
}
