package serve

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// TestWholeDates: each date of a page's text is kept whole, and nothing else
// is marked: no attribute, no title, option or code.
func TestWholeDates(t *testing.T) {
	parallel(t)
	const in = `<title>Week of 2026-11-02</title><p title="2026-11-02">from 11-03 02:00 to 2026-11-04, port 8080-90</p>` +
		`<option>2026-11-02</option><code>2026-11-02</code><svg><title>11-03</title></svg><p>11-05</p>`
	const want = `<title>Week of 2026-11-02</title><p title="2026-11-02">from <time>11-03</time> 02:00 to <time>2026-11-04</time>, port 8080-90</p>` +
		`<option>2026-11-02</option><code>2026-11-02</code><svg><title>11-03</title></svg><p><time>11-05</time></p>`
	if got := string(wholeDates([]byte(in))); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestListenedPagesKeepDates: the pages of a server that listens keep their
// dates whole, and say the same text.
func TestListenedPagesKeepDates(t *testing.T) {
	parallel(t)
	// Two servers: a page worked out is kept, as it was written.
	_, plain, _ := get(t, pagesServer(t).Handler(), "/incidents")
	code, kept, _ := get(t, pagesServer(t).listenedHandler(), "/incidents")
	if code != http.StatusOK || !strings.Contains(kept, `<time>`) {
		t.Fatalf("%d: no date kept whole", code)
	}
	mark := regexp.MustCompile(`<time>([^<]*)</time>`)
	if mark.ReplaceAllString(kept, "$1") != plain {
		t.Error("keeping the dates whole changes what the page says")
	}
}
