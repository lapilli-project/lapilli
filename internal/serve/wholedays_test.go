package serve

import (
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var dayMark = regexp.MustCompile(`<span class="date">([^<]*)</span>`)

// TestDatedKeepsTheText: dated marks each day of a sentence, or of one
// marked up already, never inside a tag, and says the same text.
func TestDatedKeepsTheText(t *testing.T) {
	parallel(t)
	const d = `<span class="date">`
	for _, c := range []struct {
		in   any
		want string
	}{
		{"from 2026-10-26부터 & 11-03 02:00, mon-fri 08:00-18:00", "from " + d + "2026-10-26</span>부터 &amp; " + d + "11-03</span> 02:00, mon-fri 08:00-18:00"},
		{"<2026-10-26>", "&lt;" + d + "2026-10-26</span>&gt;"},
		{template.HTML(`on <a href="?w=2026-10-26">2026-10-26</a> &amp; <code>--x</code>`), `on <a href="?w=2026-10-26">` + d + `2026-10-26</span></a> &amp; <code>--x</code>`},
	} {
		if got := string(dated(c.in)); got != c.want {
			t.Errorf("dated(%q)\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

// TestDaysKeptWhole: the sentences that broke a day at its hyphen on a phone
// keep each day of theirs whole, and read as they did.
func TestDaysKeptWhole(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	h := s.Handler()
	day := `[0-9]{4}-[0-9]{2}-[0-9]{2}`
	whole := `<span class="date">` + day + `</span>`
	for path, says := range map[string][]string{
		"/rules":           {`<p class="period quiet">[^<]*` + whole},
		"/rules/Errors":    {`<p class="period">[^<]*` + whole},
		"/incidents":       {`<p class="period quiet">[^<]*` + whole},
		"/incidents/INC-1": {`after it ended, ` + whole + ` [0-9:]+ to ` + whole},
		"/outcomes":        {`lapilli serve began on ` + whole, `<div class="tile-value[^"]*">` + whole},
	} {
		code, body, _ := get(t, h, path)
		if code != http.StatusOK {
			t.Errorf("%s: %d", path, code)
			continue
		}
		for _, want := range says {
			if !regexp.MustCompile(want).MatchString(body) {
				t.Errorf("%s: no %s", path, want)
			}
		}
		for _, m := range dayMark.FindAllStringSubmatch(body, -1) {
			if strings.TrimSpace(m[1]) != m[1] || !aDate.MatchString(m[1]) {
				t.Errorf("%s: marks %q", path, m[1])
			}
		}
	}
}
