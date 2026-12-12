package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
)

// An hourly series (a sample at :12) failing (1) from day 3 08:20 to 10:00,
// 0 else; a rule that fires at 08:30 for ten minutes, inside the failure.
// A signal that reads it at an instant sees five minutes an hour of it.
type hourlyHistory struct{ lookback time.Duration }

var hourlyFrom = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

func hourlyValue(t time.Time) float64 {
	d := t.Sub(hourlyFrom)
	if d >= 80*time.Hour+20*time.Minute && d < 82*time.Hour {
		return 1
	}
	return 0
}

func (h hourlyHistory) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s := prom.Series{Labels: map[string]string{}}
	for t := start; !t.After(end); t = t.Add(step) {
		last := t.Add(-12 * time.Minute).Truncate(time.Hour).Add(12 * time.Minute) // the newest sample
		seen := t.Sub(last) < h.lookback
		switch {
		case expr == "errors > 5":
			if d := t.Sub(hourlyFrom); d >= 80*time.Hour+30*time.Minute && d < 80*time.Hour+40*time.Minute {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 6})
			}
		case strings.HasPrefix(expr, "count(last_over_time(batch_failed[26h:1h]"):
			// A subquery at whole hours reads the metric as an instant does,
			// through the lookback: at no whole hour is it newer than that.
		case strings.HasPrefix(expr, "count(last_over_time(batch_failed["):
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		case expr == "count(batch_failed)":
			if seen {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
			}
		case expr == "batch_failed > 0":
			if seen && hourlyValue(last) > 0 {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
			}
		}
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{s}, nil
}

// A signal that reads a sparse metric at an instant, or through a subquery
// whose step puts its reads at times it has no sample, sees almost none of
// it, so it keeps no record: the firing is not judged, not a false alarm, and
// the precision is unknown.
func TestImpactBlindReadsOfSparseMetricKeepNoRecord(t *testing.T) {
	// With an incident the signal could write down, the firing is counted
	// and not judged; with no incident at all, nothing is judged.
	for name, c := range map[string]struct {
		impact string
		column bool
	}{
		"an instant":            {"batch_failed > 0", true},
		"a subquery at an hour": {"max_over_time(batch_failed[26h:1h]) > 0", false},
	} {
		t.Run(name, func(t *testing.T) { blindRead(t, c.impact, c.column) })
	}
}

func blindRead(t *testing.T, impact string, notJudgedColumn bool) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "r.yaml")
	os.WriteFile(f, []byte("groups:\n- name: g\n  rules:\n  - alert: Errors\n    expr: errors > 5\n    for: 2m\n"), 0o600)
	var out, errb bytes.Buffer
	code := verdictOn([]string{"--rules", f, "--prometheus", "x", "--from", hourlyFrom.Format(time.RFC3339), "--to", hourlyFrom.AddDate(0, 0, 7).Format(time.RFC3339),
		"--impact", impact, "--impact-for", "3m", "--tz", "UTC", "--progress=false"}, hourlyHistory{5 * time.Minute}, &out, &errb)
	text := out.String()
	if code != 0 && code != 1 {
		t.Fatalf("exit %d\n%s\n%s", code, text, errb.String())
	}
	if !strings.Contains(text, "--impact keeps no record: a selector it reads has no data") || strings.Contains(text, "0%") {
		t.Errorf("the record is kept, or the firing is called a false alarm:\n%s", text)
	}
	if notJudgedColumn {
		// The firing is counted, not judged: its row says so, with no precision.
		row := regexp.MustCompile(`(?m)^Errors\s+1\s+0\s+0\s+1\s+–\s`)
		if !strings.Contains(text, "? NOT JUDGED") || !row.MatchString(text) {
			t.Errorf("the firing is not left not judged, with no precision:\n%s", text)
		}
	} else if strings.Contains(text, "CAUGHT") || strings.Contains(text, "PRECISION") || !regexp.MustCompile(`(?m)^Errors\s+1\s+0\s*$`).MatchString(text) {
		// Nothing was judged: the report says none was, and has no columns of verdicts.
		t.Errorf("a verdict where none could be given:\n%s", text)
	}
}
