package serve

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// What answers the pointer (docs/design/pointer.md): the stylesheet's block
// and the markup it needs.

// cssRule is a style rule of the stylesheet with the at-rules it is in.
type cssRule struct {
	In        []string // each enclosing @media or @supports prelude, outermost first
	Sel, Body string
}

// cssRules reads a stylesheet's style rules, descending into @media,
// @supports and @container and skipping every other at-rule's block.
func cssRules(css string) []cssRule {
	css = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	var walk func(s string, in []string) []cssRule
	walk = func(s string, in []string) []cssRule {
		var out []cssRule
		for {
			open := strings.Index(s, "{")
			if open < 0 {
				return out
			}
			prelude := strings.TrimSpace(s[strings.LastIndex(s[:open], ";")+1 : open])
			depth, k := 1, open+1
			for ; k < len(s) && depth > 0; k++ {
				switch s[k] {
				case '{':
					depth++
				case '}':
					depth--
				}
			}
			body := s[open+1 : k-1]
			switch {
			case strings.HasPrefix(prelude, "@media"), strings.HasPrefix(prelude, "@supports"), strings.HasPrefix(prelude, "@container"):
				out = append(out, walk(body, append(append([]string{}, in...), prelude))...)
			case strings.HasPrefix(prelude, "@"):
			default:
				out = append(out, cssRule{In: in, Sel: prelude, Body: strings.TrimSpace(body)})
			}
			s = s[k:]
		}
	}
	return walk(css, nil)
}

// pointerBlock is the part of the stylesheet that is the pointer's: from
// its comment to the narrow and touch block, which comes after it.
func pointerBlock(t *testing.T) string {
	t.Helper()
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	i, j := strings.Index(css, "/* What answers the pointer"), strings.Index(css, "/* Narrow screens and touch")
	if i < 0 || j < i {
		t.Fatalf("the pointer's block is at %d, the narrow and touch block at %d", i, j)
	}
	if strings.Count(css, "/* What answers the pointer") != 1 {
		t.Error("the pointer's block is in more than one place")
	}
	return css[i:j]
}

func declared(body string) map[string]string {
	out := map[string]string{}
	for _, d := range strings.Split(body, ";") {
		if k, v, ok := strings.Cut(d, ":"); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

var (
	moves     = regexp.MustCompile(`^(translate|scale|rotate|transform)$`)
	onState   = regexp.MustCompile(`:(hover|focus|focus-visible|focus-within)\b`)
	onlyHover = "(hover: hover) and (pointer: fine)"
	calmQuery = "(prefers-reduced-motion: no-preference)"
)

func inQuery(r cssRule, q string) bool {
	for _, x := range r.In {
		if strings.Contains(x, q) {
			return true
		}
	}
	return false
}

// TestPointerHoverMovesNothingOutsideHover: no rule whose selector has a
// :hover moves anything unless it is under a pointer that hovers, so that a
// tap leaves nothing lifted; and what moves moves only where the reader
// hasn't asked for less.
func TestPointerHoverMovesNothingOutsideHover(t *testing.T) {
	parallel(t)
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, r := range cssRules(string(b)) {
		for p := range declared(r.Body) {
			if !moves.MatchString(p) {
				continue
			}
			if strings.Contains(r.Sel, ":hover") && !inQuery(r, onlyHover) {
				t.Errorf("a hover moves something outside %s: %s { %s }", onlyHover, r.Sel, r.Body)
			}
			if strings.Contains(r.Sel, ":hover") {
				seen++
			}
			// What moves is what a state changes; the rest is where a thing
			// is. :active's press is the one older move, and its own query.
			if onState.MatchString(r.Sel) && !inQuery(r, calmQuery) && !strings.Contains(r.Sel, ":active") {
				t.Errorf("something moves outside prefers-reduced-motion: no-preference: %s { %s }", r.Sel, r.Body)
			}
		}
	}
	if seen < 10 {
		t.Errorf("only %d hover rules move anything: the block is missing", seen)
	}
}

// TestPointerBlockSetsNoLayout: nothing the block sets changes a size, a
// margin, a padding, a border's width or where a box is in the flow, so that
// nothing beside what answers the pointer shifts and no row changes height.
func TestPointerBlockSetsNoLayout(t *testing.T) {
	parallel(t)
	layout := regexp.MustCompile(`^(display|position|top|right|bottom|left|inset(-.*)?|float|clear|width|height|(min|max)-(width|height)|margin(-.*)?|padding(-.*)?|border(-width|-top-width|-right-width|-bottom-width|-left-width|-.*-width)?|flex(-.*)?|grid(-.*)?|gap|row-gap|column-gap|font(-size|-weight|-family)?|line-height|letter-spacing|white-space|content|z-index)$`)
	rules := cssRules(pointerBlock(t))
	if len(rules) < 20 {
		t.Fatalf("only %d rules in the pointer's block", len(rules))
	}
	for _, r := range rules {
		for p, v := range declared(r.Body) {
			if layout.MatchString(p) {
				t.Errorf("the pointer's block sets %s: %s in %s", p, v, r.Sel)
			}
			if p == "opacity" {
				f, err := strconv.ParseFloat(v, 64)
				if err != nil || f < .28 || f > 1 {
					t.Errorf("a fade of %q in %s: it is .28 at the least", v, r.Sel)
				}
			}
		}
	}
}

// TestPointerOnlyLinksRise: what rises is a tile or a card that holds the
// link that covers it, and nothing else (docs/design/pointer.md, rule 1):
// a rule's five numbers lead nowhere and never move.
func TestPointerOnlyLinksRise(t *testing.T) {
	parallel(t)
	var lifts int
	for _, r := range cssRules(pointerBlock(t)) {
		d := declared(r.Body)
		if v, ok := d["translate"]; ok && strings.Contains(v, "-") {
			lifts++
			for _, s := range strings.Split(r.Sel, ",") {
				s = strings.TrimSpace(s)
				if !strings.HasPrefix(s, ".tile:has(a.tile-more") && !strings.HasPrefix(s, ".linkcards > .card:has(a.more") {
					t.Errorf("%q rises, and is not a tile or a card that is a link", s)
				}
			}
		}
		if strings.Contains(r.Sel, "dl.panel") || strings.Contains(r.Sel, "dl.statbar") {
			t.Errorf("the pointer's block names the rule's numbers: %s", r.Sel)
		}
		// Buttons go down when pressed, as they did, and not up.
		if strings.Contains(r.Sel, "button") && moves.MatchString(strings.Join(keys(d), " ")) {
			t.Errorf("a button moves: %s", r.Sel)
		}
	}
	if lifts < 2 {
		t.Errorf("%d rules lift a tile or a card", lifts)
	}
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range cssRules(string(b)) {
		if strings.Contains(r.Sel, "dl.panel") {
			for p := range declared(r.Body) {
				if moves.MatchString(p) || p == "box-shadow" || strings.HasPrefix(p, "transition") {
					t.Errorf("a rule's number card has %s: %s", p, r.Sel)
				}
			}
		}
	}
	// And on the page: the five cards are not tiles, not cards, and hold no
	// link that would cover them.
	d := demoServer(t)
	_, body, _ := get(t, d.Handler(), "/rules/CheckoutLatencyP99")
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var cards int
	for _, n := range allNodes(doc) {
		if n.DataAtom != atom.Div || n.Parent == nil || n.Parent.DataAtom != atom.Dl || nodeAttr(n.Parent, "class") != "panel" {
			continue
		}
		cards++
		// Its state's colour is the one class it may have.
		if c := nodeAttr(n, "class"); c != "" && c != "k-ok" && c != "k-warn" && c != "k-unknown" {
			t.Errorf("a number card has a class: %q", c)
		}
		for _, k := range allNodes(n) {
			if k.DataAtom == atom.A && strings.Contains(nodeAttr(k, "class"), "more") {
				t.Errorf("a number card holds a card link: %q", nodeAttr(k, "href"))
			}
		}
	}
	if cards != 5 {
		t.Errorf("%d number cards, want 5", cards)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestPointerLegendsPickOutKinds: every entry of a legend that can pick out
// a kind has a class that a mark of the same drawing carries, or hovering it
// would fade everything. The drawings are the rule's 84 days, the alert
// history's hours, an incident's timeline and the outcomes' weekly charts.
func TestPointerLegendsPickOutKinds(t *testing.T) {
	parallel(t)
	// The kinds that code, not the template, gives a mark: a day's (dayKind),
	// a firing's stone, the segments of the outcomes' charts.
	dynamic := map[string][]string{
		"rule.html":      {"caught", "nothing", "unjudged", "excused", "none"},
		"incidents.html": {"caught", "nothing", "excused", "near"},
		"firings.html":   nil,
		"outcomes.html":  {"src-file", "src-ui", "src-impact", "edits"}, // outcomesweb.go's classes
	}
	for _, c := range []struct{ file, from, to string }{
		{"rule.html", `<figure class="strip">`, `<details class="days">`},
		{"firings.html", `<figure class="strip hours">`, `<details class="days">`},
		{"incidents.html", `<section class="card timeline"`, `<details class="days">`},
		{"outcomes.html", `<figure class="card">`, `</figure>`},
	} {
		b, err := os.ReadFile("templates/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		// Each drawing of the file on its own: from where it starts to
		// where its legend ends.
		for rest := src; ; {
			i := strings.Index(rest, c.from)
			if i < 0 {
				break
			}
			rest = rest[i:]
			e := strings.Index(rest, c.to)
			if e < 0 {
				e = len(rest)
			}
			fig := rest[:e]
			rest = rest[len(c.from):]
			li := strings.Index(fig, `<ul class="legend">`)
			if li < 0 {
				continue
			}
			lend := strings.Index(fig[li:], "</ul>")
			legend, marks := fig[li:li+lend], fig[:li]+fig[li+lend:]
			have := map[string]bool{}
			for _, k := range dynamic[c.file] {
				have[k] = true
			}
			for _, m := range regexp.MustCompile(`class="([^"{}]+)"`).FindAllStringSubmatch(marks, -1) {
				for _, k := range strings.Fields(m[1]) {
					have[k] = true
				}
			}
			var entries int
			for _, item := range strings.Split(legend, "<li>")[1:] {
				// An entry names its kind by the class of its sample.
				m := regexp.MustCompile(`<(?:span|rect|circle|path|line) class="(?:key )?([a-z-]+)"`).FindStringSubmatch(item)
				if m == nil {
					continue
				}
				entries++
				if !have[m[1]] {
					t.Errorf("%s: a legend entry of kind %q, and no mark of it in its drawing", c.file, m[1])
				}
			}
			if entries == 0 {
				t.Errorf("%s: a legend with no entry that names a kind", c.file)
			}
		}
	}
	// The same on a page, where the legends are drawn: a sample's class is a
	// class the stylesheet can pick out by, in the block.
	block := pointerBlock(t)
	for _, k := range []string{"caught", "nothing", "unjudged", "excused", "none", "future", "hollow", "changed", "deploy", "quiet", "near", "span", "src-file", "src-ui", "src-impact", "warn", "bad"} {
		if !strings.Contains(block, "li:hover ."+k+")") {
			t.Errorf("no legend entry of kind %q is picked out by the stylesheet", k)
		}
	}
}

// TestPointerHitAreas: each day, hour and week of a drawing is hit across
// its whole width, the room between its marks too, and by a shape that is
// drawn in nothing, so that the others of the drawing don't flicker as the
// pointer crosses it; the title of a mark is still its first child.
func TestPointerHitAreas(t *testing.T) {
	parallel(t)
	d := demoServer(t)
	h := d.Handler()
	for _, c := range []struct {
		path, svg string
		min       int
	}{
		{"/rules/CheckoutLatencyP99", "strip", 84},
		{"/firings?day=2026-11-01", "strip", 24},
		{"/outcomes", "chart", 12},
		{"/rules?weeks=12", "spark", 12},
	} {
		_, body, _ := get(t, h, c.path)
		doc, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var hits, titled int
		for _, n := range allNodes(doc) {
			if n.DataAtom != atom.Svg || !slices.Contains(strings.Fields(nodeAttr(n, "class")), c.svg) {
				continue
			}
			// A drawing's marks, or those of the group a phone's copy of
			// it draws again.
			for _, g := range allNodes(n) {
				if g.Data != "g" {
					continue
				}
				for k := g.FirstChild; k != nil; k = k.NextSibling {
					if k.Data == "rect" && nodeAttr(k, "class") == "hit" {
						hits++
						if nodeAttr(k, "x") == "" || nodeAttr(k, "width") == "" || nodeAttr(k, "height") == "" {
							t.Errorf("%s: a hit area without a place: %v", c.path, k.Attr)
						}
					}
				}
				if g.FirstChild != nil && g.FirstChild.Data == "title" {
					titled++
				}
			}
		}
		if hits < c.min {
			t.Errorf("%s: %d hit areas in its %s drawings, want at least %d", c.path, hits, c.svg, c.min)
		}
		if c.svg != "chart" && titled < hits {
			t.Errorf("%s: %d hit areas and %d marks with their title first", c.path, hits, titled)
		}
	}
}

// TestPointerRowBar: a row's bar is a background of its first cell, never
// a box-shadow that the sticky first cell's own line on a phone would lose
// to, a column or a border; with the colours the reader's, it is Highlight.
func TestPointerRowBar(t *testing.T) {
	parallel(t)
	var bars, forced int
	for _, r := range cssRules(pointerBlock(t)) {
		if !strings.Contains(r.Sel, ":first-child") {
			continue
		}
		d := declared(r.Body)
		if _, ok := d["box-shadow"]; ok {
			t.Errorf("a row's bar is a box-shadow in %s", r.Sel)
		}
		if strings.HasPrefix(d["background-image"], "linear-gradient") {
			bars++
			if inQuery(r, "forced-colors: active") {
				forced++
				if !strings.Contains(d["background-image"], "Highlight") {
					t.Errorf("a row's bar isn't Highlight where the colours are the reader's: %s", d["background-image"])
				}
			}
		}
		if strings.Contains(r.Sel, ":hover") && !strings.Contains(r.Sel, ".heat") && !strings.Contains(r.Sel, ".look-table") {
			if strings.Contains(r.Sel, "table tbody tr") || strings.HasPrefix(r.Sel, "table:not(") {
				if !strings.Contains(r.Sel, ":not(.heat, .timeline, .look-table)") {
					t.Errorf("the bar isn't kept off the heat map, the timeline and the look table: %s", r.Sel)
				}
			}
		}
	}
	if bars < 3 || forced < 2 {
		t.Errorf("%d bars, %d of them for forced colours", bars, forced)
	}
	// The fades are dropped where the colours are the reader's.
	if !regexp.MustCompile(`(?s)@media not \(forced-colors: active\) \{.*opacity: \.35`).MatchString(pointerBlock(t)) {
		t.Error("the fades aren't kept out of forced colours")
	}
}
