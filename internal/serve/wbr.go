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

// aDate is a day as the pages write it, with its year or without:
// 2026-11-03, 11-03.
var aDate = regexp.MustCompile(`\b(?:[0-9]{4}-)?(?:0[1-9]|1[0-2])-(?:0[1-9]|[12][0-9]|3[01])\b`)

// aTag is a tag of the markup the pages' own helpers make (tbdi), whose text
// holds no "<".
var aTag = regexp.MustCompile(`<[^>]*>`)

// dated is a text with each day in it marked as one word, so that a line that
// wraps doesn't break it at a hyphen ("2026-11-" and "03"): a day and its
// time break at the space. It takes a sentence as it is said, which it
// escapes, or one already marked up (tbdi), whose tags it leaves alone. The
// text is as it was, so what is copied is too.
func dated(text any) template.HTML {
	var b strings.Builder
	mark := func(s string) { b.WriteString(aDate.ReplaceAllString(s, `<span class="date">$0</span>`)) }
	switch text := text.(type) {
	case template.HTML:
		s, last := string(text), 0
		for _, m := range aTag.FindAllStringIndex(s, -1) {
			mark(s[last:m[0]])
			b.WriteString(s[m[0]:m[1]])
			last = m[1]
		}
		mark(s[last:])
	case string:
		mark(template.HTMLEscapeString(text))
	}
	return template.HTML(b.String())
}
