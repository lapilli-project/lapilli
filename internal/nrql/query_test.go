package nrql

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "write the golden files")

// madeQueries are queries as New Relic's documentation writes them, of
// made-up data.
var madeQueries = []string{
	"SELECT percentile(duration, 95) FROM Transaction WHERE appName = 'checkout' FACET host",
	"FROM Transaction SELECT count(*) WHERE error IS TRUE",
	"SELECT average(cpuPercent) AS 'cpu' FROM SystemSample FACET hostname, `tags.team` AS 'team'",
	"SELECT percentage(count(*), WHERE httpResponseCode LIKE '5%') FROM Transaction WHERE appName = 'checkout' -- the 5xx share",
	"SELECT filter(count(*), WHERE name = 'it\\'s') FROM PageView /* and */ WHERE a = 1 WHERE b = 2 OR c = 3",
	"SELECT rate(count(*), 1 minute) FROM Log WHERE message RLIKE r'time.?out' EXTRAPOLATE",
	"SELECT average(queue.depth) FROM Metric FACET queue WITH TIMEZONE 'Asia/Seoul'",
	"SELECT uniqueCount(session) FROM PageView FACET cases(WHERE duration > 1 AS 'slow', WHERE duration <= 1 AS 'fast')",
	"select latest(value) from Custom_Event, OtherEvent where value>=0.5 facet tags.team",
}

func TestHistoryGolden(t *testing.T) {
	var b strings.Builder
	since := time.Date(2025, 12, 14, 0, 0, 0, 0, time.UTC)
	for i, s := range madeQueries {
		q, err := Parse(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		w := []time.Duration{time.Minute, 30 * time.Second, 5 * time.Minute, 90 * time.Second}[i%4]
		b.WriteString(s + "\n  " + q.History(since, since.Add(6*time.Hour), w) + "\n  facets: " + strings.Join(q.Facets, "|") + "\n")
	}
	golden := "testdata/history.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if b.String() != string(want) {
		t.Errorf("got\n%s", b.String())
	}
}

func TestQueryKinds(t *testing.T) {
	q, err := Parse("SELECT max(x) FROM Metric, SystemSample")
	if err != nil || !q.Metric() || !q.Samples() || !slices.Equal(q.Types, []string{"Metric", "SystemSample"}) {
		t.Fatalf("%v %+v", err, q)
	}
	// Type names are with regard to case.
	if q, _ := Parse("SELECT max(x) FROM metric"); q.Metric() {
		t.Error("metric taken as Metric")
	}
}

func TestParseRefused(t *testing.T) {
	for _, c := range []struct{ query, says string }{
		{"SELECT count(*) FROM T SINCE 1 day ago", "SINCE clause"},
		{"SELECT count(*) FROM T UNTIL now", "UNTIL clause"},
		{"SELECT count(*) FROM T TIMESERIES", "TIMESERIES clause"},
		{"SELECT count(*) FROM T COMPARE WITH 1 day ago", "COMPARE clause"},
		{"SELECT count(*) FROM T SLIDE BY 1 minute", "SLIDE clause"},
		{"SELECT count(*) FROM T LIMIT 1", "LIMIT clause"},
		{"SELECT count(*) FROM T PREDICT", "PREDICT clause"},
		{"SELECT count(*) FROM T FACET a ORDER BY count(*)", "ORDER clause"},
		{"SELECT count(*) FROM T JOIN (SELECT a FROM U) ON k", "subquery"},
		{"SELECT max(c) FROM (SELECT count(*) AS c FROM T FACET a)", "subquery"},
		{"SELECT count(*) FROM T WHERE a IN (FROM U SELECT a)", "subquery"},
		{"SELECT sum(count(*)) FROM T", "nested aggregation"},
		{"SELECT max(average(x)) FROM T", "nested aggregation"},
		{"SELECT count(*), average(x) FROM T", "more than one value"},
		{"SELECT * FROM T", "no value"},
		{"SELECT count(*)", "no FROM"},
		{"FROM T", "selects nothing"},
		{"SHOW EVENT TYPES", "starts with a SHOW clause"},
		{"WHERE a = 1 SELECT count(*) FROM T", "not SELECT or FROM"},
		{"SELECT count(*) FROM T WITH aparse(m, '*') AS x", "WITH clause other"},
		{"SELECT average(newrelic.timeslice.value) FROM Metric WHERE metricTimesliceName = 'x'", "timeslice"},
		{"SELECT average(apm.service.transaction.duration) FROM Metric", "timeslice"},
		{"SELECT average(`apm.browser.x`) FROM Metric", "timeslice"},
		{"SELECT average(x) FROM Metric WITH METRIC_FORMAT 'a'", "METRIC_FORMAT"},
		{"SELECT count(*) FROM T WHERE a = \"b\"", "double quotes"},
		{"SELECT count(*) FROM T WHERE a = 'b", "string that doesn't end"},
		{"SELECT count(*) FROM T WHERE a = 'b\\'", "string that doesn't end"},
		{"SELECT count(*) FROM T /* x", "comment that doesn't end"},
		{"SELECT count(*) FROM `T", "backticks that doesn't end"},
		{"SELECT count(*) FROM T; SELECT 1 FROM U", "doesn't read"},
		{"SELECT count(* FROM T", "subquery"},
		{"SELECT count(*)) FROM T", "parentheses"},
		{"SELECT count(*) FROM T WHERE a = 1 FACET a, b, c, d, e, f", "more than 5"},
		{"SELECT count(*) FROM T SELECT count(*)", "SELECT twice"},
		{"SELECT count(*) FROM T WHERE a = '" + strings.Repeat("x", MaxQuery) + "'", "longer than"},
		{"SELECT count(*) FROM T WHERE a = '" + strings.Repeat("x", MaxQuery-60) + "'", "history would be longer"},
	} {
		if _, err := Parse(c.query); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%.80s: %v, want %q", c.query, err, c.says)
		}
	}
}

// wellFormed reads a query Lapilli writes back: no comment, every string
// and name closed, and Lapilli's clauses last.
func wellFormed(t *testing.T, q string) {
	ts, err := lex(q)
	if err != nil {
		if len(q) > MaxQuery {
			return
		}
		t.Fatalf("%q doesn't read: %v", q, err)
	}
	if got := join(ts); got != q {
		t.Fatalf("%q reads as %q: a comment or a space was in it", q, got)
	}
	// Token by token: a string may hold spaces and any word.
	at := -1
	for i, x := range ts {
		if x.kind == word && x.s == "SINCE" {
			at = i
		}
	}
	if at < 0 {
		t.Fatalf("%q: no SINCE", q)
	}
	tail := ts[at:]
	if len(tail) < 9 || tail[2].s != "UNTIL" || tail[4].s != "TIMESERIES" || tail[7].s != "LIMIT" || tail[8].s != "MAX" {
		t.Fatalf("%q: Lapilli's clauses aren't last", q)
	}
	for _, x := range tail[9:] {
		if x.kind != text && x.s != "EXTRAPOLATE" && x.s != "WITH" && x.s != "TIMEZONE" && x.s != "RAW" {
			t.Fatalf("%q: %s after Lapilli's clauses", q, x.s)
		}
	}
}

func FuzzNRQL(f *testing.F) {
	for _, s := range madeQueries {
		f.Add(s)
	}
	f.Add("SELECT count(*) FROM T WHERE a = 'x' --'\nSINCE 1 day ago")
	f.Add("SELECT a-/**/-1 FROM T")
	f.Add("SELECT count(*) FROM T WHERE `a--b` = '/*' // '")
	f.Add("SELECT()FROM 0 WITH TIMEZONE' 0'")
	f.Fuzz(func(t *testing.T, s string) {
		q, err := Parse(s)
		if err != nil {
			return
		}
		since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		wellFormed(t, q.History(since, since.Add(time.Hour), time.Minute))
	})
}

// A word with a letter or digit outside ASCII isn't read: lower-cased, "ſINCE"
// and "SıNCE" aren't the clauses New Relic may take them for, and would be
// sent ahead of Lapilli's.
func TestParseNonASCIIWords(t *testing.T) {
	for _, q := range []string{
		"SELECT count(*) FROM T WHERE x = 1 \u017fINCE 1 day ago",
		"SELECT count(*) FROM T WHERE x = 1 S\u0131NCE 1 day ago",
		"SELECT count(*) FROM T L\u0131M\u0131T 1",
		"SELECT count(*) FROM T WHERE x\u0661 = 1",
	} {
		if _, err := Parse(q); err == nil || !strings.Contains(err.Error(), "which Lapilli doesn't read") {
			t.Errorf("%q: %v", q, err)
		}
	}
	// In a string and in backticks, any letter is.
	if _, err := Parse("SELECT count(*) FROM T WHERE `\uc774\ub984` = '\u017f' FACET `\u0131`"); err != nil {
		t.Error(err)
	}
}
