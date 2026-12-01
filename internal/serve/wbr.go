package serve

import (
	"html/template"
	"regexp"
	"strings"
	"unicode"
)

// wbr is a rule's name with a place to break it where its words begin
// (before a capital that follows a lower case letter or a digit, or that
// ends a run of capitals before a lower case letter, after a separator), so
// that a narrow column breaks "CheckoutLatency" and "P99", not "P9" and
// "9", and "API" and "Gateway", not "APIGat" and "eway".
func wbr(name string) template.HTML {
	var b strings.Builder
	rs := []rune(name)
	var prev rune
	for i, r := range rs {
		// Before a capital that follows a lower case letter or a digit, and
		// before the last capital of a run that a lower case letter follows
		// ("API|Gateway").
		next := rune(0)
		if i+1 < len(rs) {
			next = rs[i+1]
		}
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev) || unicode.IsUpper(prev) && unicode.IsLower(next)) {
			b.WriteString("<wbr>")
		}
		b.WriteString(template.HTMLEscapeString(string(r)))
		if strings.ContainsRune("_-.:/", r) {
			b.WriteString("<wbr>")
		}
		prev = r
	}
	return template.HTML(b.String())
}

// isoDate is a day as the pages write it, 2026-11-03.
var isoDate = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

// dated is a text with each day in it marked as one word, so that a heading
// that wraps doesn't break it at a hyphen ("2026-11-" and "03").
func dated(text string) template.HTML {
	var b strings.Builder
	last := 0
	for _, m := range isoDate.FindAllStringIndex(text, -1) {
		b.WriteString(template.HTMLEscapeString(text[last:m[0]]))
		b.WriteString(`<span class="date">` + text[m[0]:m[1]] + `</span>`)
		last = m[1]
	}
	b.WriteString(template.HTMLEscapeString(text[last:]))
	return template.HTML(b.String())
}
