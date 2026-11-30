package serve

import "html/template"

// One filter pattern for every list (docs/design/ui.md, "One filter
// pattern for every list"): under the title, a row of the filters in effect
// as chips that take each away, how many of how many are shown, and
// "Clear all"; the few values a list is read by at once as links; and the
// rest, free text, dates, labels, many boxes, in one details, "More
// filters", with one Apply.

// filterRow is that row: Chips, each the same page without its filter; Of,
// how many are shown, said (translated); Clear, the same page with none.
// Link says the chips' and Clear's addresses are the page's own to give
// its context (page.Link), as an older list's are.
type filterRow struct {
	P     page
	Chips []chip
	Of    string
	Clear string
	Link  bool
}

// sortCol is a column header that sorts: its link, the label to translate,
// its class.
type sortCol struct {
	Head         sortHead
	Label, Class string
}

// filterFuncs are the templates' ways to draw it.
var filterFuncs = template.FuncMap{
	"sortcol": func(heads map[string]sortHead, key, label, class string) sortCol {
		return sortCol{Head: heads[key], Label: label, Class: class}
	},
	"frow": func(p page, chips []chip, of, clear string, link bool) filterRow {
		return filterRow{P: p, Chips: chips, Of: of, Clear: clear, Link: link}
	},
}
