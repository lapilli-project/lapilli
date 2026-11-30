package serve

import (
	"html/template"
	"strings"
	"unicode"
)

// wbr is a rule's name with a place to break it where its words begin
// (before a capital that follows a lower case letter or a digit, after a
// separator), so that a narrow column breaks "CheckoutLatency" and "P99",
// not "P9" and "9".
func wbr(name string) template.HTML {
	var b strings.Builder
	var prev rune
	for i, r := range name {
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)) {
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
