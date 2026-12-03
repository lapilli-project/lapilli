package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/verdict"
)

// --record-by judges a firing that caught nothing by the record of its day
// or week in --tz, as lapilli serve does: a firing at 09:00 with an
// incident written down at 12:00 the same day is judged then, and not
// without the flag, which keeps each firing's own time (the report is as it
// was).
func TestRecordByJudgesAsServeDoes(t *testing.T) {
	h := signalHistory{series: map[string][]on{}}
	rulesFile := write(t, "rules.yaml", "groups: []\n")
	incidents := write(t, "incidents.yaml", `incidents:
  - {id: INC-1, title: Checkout down, start: `+ts(at(1, 12, 0))+`, end: `+ts(at(1, 13, 0))+`}
`)
	firings := firingsFile(t, [][4]string{{"StorageFull", `{"severity":"warning"}`, ts(at(1, 9, 0)), ts(at(1, 9, 10))}})
	base := []string{"verdict", "--rules", rulesFile, "--firings", firings, "--incidents", incidents, "--prometheus", "http://p",
		"--from", ts(sigBase), "--to", ts(sigBase.Add(7 * 24 * time.Hour)), "--tz", "UTC"}
	judged := func(extra ...string) (verdict.RuleResult, string) {
		t.Helper()
		code, out, errs := runRecorded(t, h, append(append([]string{}, base...), append(extra, "--json")...)...)
		if code != 0 {
			t.Fatalf("exit %d\n%s", code, errs)
		}
		var rep verdict.Report
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatal(err)
		}
		if len(rep.Rules) != 1 {
			t.Fatalf("rules: %+v", rep.Rules)
		}
		by := ""
		if rep.Settings != nil {
			by = rep.Settings.RecordBy
		}
		return rep.Rules[0], by
	}
	// Without it: at its own time, no record; and settings.record_by isn't
	// in the JSON.
	r, by := judged()
	if r.Firings != 1 || r.Unjudged != 1 || by != "" {
		t.Errorf("without --record-by: %+v record_by %q", r, by)
	}
	if _, out, _ := runRecorded(t, h, append(append([]string{}, base...), "--json")...); strings.Contains(out, `"record_by"`) {
		t.Errorf("the JSON says record_by without the flag:\n%s", out)
	}
	for _, unit := range []string{"day", "week"} {
		r, by := judged("--record-by", unit)
		if r.Firings != 1 || r.Unjudged != 0 || r.Black != 1 || by != unit {
			t.Errorf("--record-by %s: %+v record_by %q", unit, r, by)
		}
		_, text, _ := runRecorded(t, h, append(append([]string{}, base...), "--record-by="+unit)...)
		if want := "Record: each firing is judged by the record of its " + unit + ", in UTC"; !strings.Contains(text, want) {
			t.Errorf("--record-by %s: the report doesn't say %q:\n%s", unit, want, text)
		}
	}
	if _, text, _ := runRecorded(t, h, base...); strings.Contains(text, "Record: each firing") {
		t.Errorf("the report says how the record is kept without the flag:\n%s", text)
	}
}

// --record-by is for what is judged, and takes day or week.
func TestRecordByRefused(t *testing.T) {
	rulesFile := write(t, "rules.yaml", "groups: []\n")
	incidents := write(t, "incidents.yaml", "incidents: []\n")
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"nothing to judge": {[]string{"--rules", rulesFile, "--prometheus", "http://p", "--record-by", "day"}, "goes with --incidents or --impact"},
		"another unit":     {[]string{"--rules", rulesFile, "--prometheus", "http://p", "--incidents", incidents, "--record-by", "month"}, "want day or week"},
	} {
		if _, err := parseVerdictFlags(c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	f, err := parseVerdictFlags([]string{"--rules", rulesFile, "--prometheus", "http://p", "--incidents", incidents, "--record-by", "week"})
	if err != nil || f.opts.RecordUnit == nil || f.opts.RecordDay || f.opts.Settings().RecordBy != "week" {
		t.Errorf("--record-by week: %v %+v", err, f.opts.Settings())
	}
}
