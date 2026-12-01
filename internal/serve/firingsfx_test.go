package serve

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
)

// The hour strip of a stretch of time is as wide as its hours, counts them
// by the hours that have passed (two 01:00 hours of a night the clocks go
// back are two cells), and says that the hours before the ledger began
// aren't known.

func TestRangeStripIsAsWideAsItsHours(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	s.cfg.Loc = time.UTC
	from := time.Date(2026, 11, 2, 22, 0, 0, 0, time.UTC)
	for _, n := range []int{1, 2, 3, 10, 24, 48, 14 * 24} {
		to := from.Add(time.Duration(n) * time.Hour)
		starts := []startCount{{StartCount: ledger.StartCount{Start: to.Add(-7 * time.Minute), Firings: 1}}}
		st := s.rangeStrip(from, to, starts, false, time.Time{})
		if len(st.Hours) != n || st.Width != n*hourStep {
			t.Errorf("%d hours: %d cells, %d wide", n, len(st.Hours), st.Width)
		}
		if st.Hours[n-1].Firings != 1 {
			t.Errorf("%d hours: a start in the last hour is in %+v", n, st.Hours)
		}
		if st.StartLabel != st.Hours[0].Hour || (n > 1 && st.EndLabel != st.Hours[n-1].Hour) || (n > 2 && st.MidLabel != st.Hours[n/2].Hour) || (n < 3 && st.MidLabel != "") {
			t.Errorf("%d hours: labels %q %q %q", n, st.StartLabel, st.MidLabel, st.EndLabel)
		}
	}
}

func TestRangeStripWhenTheClocksGoBack(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	s.cfg.Loc = ny
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, ny)
	to := time.Date(2026, 11, 1, 4, 0, 0, 0, ny)
	// 01:30 the second time, 06:30 UTC.
	starts := []startCount{{StartCount: ledger.StartCount{Start: time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC), Firings: 1}}, {StartCount: ledger.StartCount{Start: time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC), Firings: 2}}}
	st := s.rangeStrip(from, to, starts, false, time.Time{})
	if len(st.Hours) != 5 {
		t.Fatalf("%d cells, want 5 (00, 01, 01, 02, 03)", len(st.Hours))
	}
	if st.Hours[1].Firings != 2 || st.Hours[2].Firings != 1 {
		t.Errorf("the two 01:00 hours: %d and %d firings, want 2 and 1", st.Hours[1].Firings, st.Hours[2].Firings)
	}
	if st.Hours[1].Hour == st.Hours[2].Hour || !strings.HasSuffix(st.Hours[1].Hour, "EDT") || !strings.HasSuffix(st.Hours[2].Hour, "EST") {
		t.Errorf("the two 01:00 hours are %q and %q", st.Hours[1].Hour, st.Hours[2].Hour)
	}
}

func TestRangeStripBeforeTheLedgerBegan(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	s.cfg.Loc = time.UTC
	from := time.Date(2026, 11, 2, 22, 0, 0, 0, time.UTC)
	to := from.Add(6 * time.Hour)
	st := s.rangeStrip(from, to, nil, false, from.Add(2*time.Hour))
	for i, c := range st.Hours {
		if c.Before != (i < 2) {
			t.Errorf("hour %d: before %v", i, c.Before)
		}
	}
	if !st.Before {
		t.Error("the strip doesn't say some hours are before the ledger")
	}
	h := s.Handler()
	began, _ := s.l.ReplayedFrom(context.Background())
	if began.IsZero() {
		t.Skip("the ledger has no start")
	}
	q := "from=" + began.Add(-48*time.Hour).Format(localTime) + "&to=" + began.Add(-24*time.Hour).Format(localTime)
	if _, body, _ := get(t, h, "/firings?"+q); !strings.Contains(body, "Not known: this stretch is before the ledger began") {
		t.Error("a range wholly before the ledger doesn't say it isn't known")
	}
}

// What a write about a firing's row says is the ledger's, never the query's.
func TestRowNoticeIsTheLedgers(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	h := s.Handler()
	fs, err := s.l.Firings(context.Background(), ledger.FiringQuery{From: now.AddDate(-1, 0, 0), To: now.AddDate(0, 0, 1), Black: true, Limit: 50})
	if err != nil || len(fs) == 0 {
		t.Skip("no firing")
	}
	f := fs[0]
	day := f.Start.In(s.cfg.Loc).Format("2006-01-02")
	_, body, _ := get(t, h, "/firings?day="+day+"&saved=verdict&sref=EVIL-TEXT")
	if strings.Contains(body, "EVIL-TEXT") {
		t.Error("the query's text is in the page")
	}
	q := url.Values{"day": {day}, "saved": {"verdict"}, "sfiring": {itoa(f.ID)}, "sref": {"EVIL-TEXT"}}
	code, body, _ := get(t, h, "/firings?"+q.Encode())
	if code != http.StatusOK || strings.Contains(body, "EVIL-TEXT") {
		t.Fatalf("%d, or the query's text in the page", code)
	}
	i := strings.Index(body, `id="firing-`+itoa(f.ID)+`"`)
	j := strings.Index(body[i:], "</tr>")
	row := body[i : i+j]
	if !strings.Contains(row, `class="notice status-ok row-saved" role="status"`) || !strings.Contains(row, f.Rule) {
		t.Error("the row doesn't say what was saved")
	}
	if strings.Count(body, `role="status"`) != 1 || strings.Contains(body, `id="notice"`) {
		t.Error("it is said at the top of the page too")
	}
	if !strings.Contains(body, "<title>Saved for "+f.Rule) {
		t.Error("the title doesn't say it")
	}
	// A firing that isn't there says nothing.
	q.Set("sfiring", "999999999")
	if _, body, _ := get(t, h, "/firings?"+q.Encode()); strings.Contains(body, "Saved for") || strings.Contains(body, `role="status"`) {
		t.Error("a firing that isn't in the ledger is spoken of")
	}
}
