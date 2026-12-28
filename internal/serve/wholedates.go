package serve

import (
	"bytes"
	"net/http"
	"regexp"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A browser ends a line after a date's hyphen ("11-" and "03" on the next),
// and no rule of CSS stops it but keeping the date whole in an element of
// its own: wholeDates puts each date of a page's text in a <time>, so
// that a date and a time break, if they must, at the space between them
// (docs/design/one-scale.md, "Narrow"). The text is as it was, so what is
// copied is too. A <time>, not a <span>, so that no rule of the stylesheet
// for a span within something takes it. (dated, in wbr.go, marks the days of
// a heading in its template; this is every other sentence.)
//
// It is done where the server listens (listenedHandler), to the page as
// rendered, as compression would be: what a page says is what its templates
// say.

// listenedHandler is Handler as the server listens with it: its pages' dates
// kept whole.
func (s *Server) listenedHandler() http.Handler {
	s.keepDates.Store(true)
	return s.Handler()
}

// aDate is a date as the pages write one, with its year or without.
var aDate = regexp.MustCompile(`\b(?:[0-9]{4}-)?(?:0[1-9]|1[0-2])-(?:0[1-9]|[12][0-9]|3[01])\b`)

// noElements are the elements whose text is not the page's to mark up: one
// that holds no elements, or keeps its lines whole by itself.
var noElements = map[atom.Atom]bool{atom.Title: true, atom.Option: true, atom.Textarea: true,
	atom.Script: true, atom.Style: true, atom.Svg: true, atom.Code: true, atom.Pre: true, atom.Time: true}

func wholeDates(page []byte) []byte {
	if !aDate.Match(page) {
		return page
	}
	var out bytes.Buffer
	out.Grow(len(page) + len(page)/16)
	z := html.NewTokenizer(bytes.NewReader(page))
	kept := 0 // open elements of noElements
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return out.Bytes()
		}
		raw := z.Raw()
		switch tt {
		case html.TextToken:
			if kept == 0 {
				out.Write(aDate.ReplaceAll(raw, []byte(`<time>$0</time>`)))
				continue
			}
			out.Write(raw)
			continue
		}
		out.Write(raw)
		if tt == html.StartTagToken || tt == html.EndTagToken {
			name, _ := z.TagName()
			if noElements[atom.Lookup(name)] {
				if tt == html.StartTagToken {
					kept++
				} else if kept > 0 {
					kept--
				}
			}
		}
	}
}
