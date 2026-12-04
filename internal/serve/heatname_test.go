package serve

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The heatmap shows a rule's whole name, in the cell's own text, wrapping
// within the cell and the row growing to fit: a name differing from another
// only at its end isn't cut there. A title would show it a second time, so
// the link has none.
func TestHeatmapNameWhole(t *testing.T) {
	parallel(t)
	s, _ := a11yServer(t)
	_, body, _ := get(t, s.Handler(), "/")
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, n := range allNodes(doc) {
		if n.DataAtom != atom.Th || nodeAttr(n, "class") != "hn" {
			continue
		}
		rows++
		var link *html.Node
		for _, c := range allNodes(n) {
			if c.DataAtom == atom.A {
				link = c
			}
		}
		if link == nil {
			t.Fatalf("a row header with no link: %s", nodeText(n))
		}
		if nodeText(link) == "" || nodeText(n) != nodeText(link) {
			t.Errorf("the cell says %q, its link %q", nodeText(n), nodeText(link))
		}
		if hasNodeAttr(link, "title") {
			t.Error("a title on the link shows the name a second time")
		}
		if hasNodeAttr(link, "data-name") {
			t.Error("a data-name is a copy of the name that nothing shows now")
		}
	}
	if rows == 0 {
		t.Fatal("no heatmap rows")
	}
	b, err := files.ReadFile("static/lapilli.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	i := strings.Index(css, "table.heat th.hn {")
	if i < 0 {
		t.Fatal("no rule for the heatmap's names")
	}
	rule := css[i : i+strings.Index(css[i:], "}")]
	for _, want := range []string{"white-space: normal", "overflow-wrap: anywhere"} {
		if !strings.Contains(rule, want) {
			t.Errorf("the name's cell has no %q:\n%s", want, rule)
		}
	}
	if strings.Contains(rule, "text-overflow") || strings.Contains(css, "table.heat th.hn a { display: block; overflow") {
		t.Error("the name is cut with an ellipsis")
	}
	for _, cut := range []string{"table.heat th.hn a:is(:hover", "table.heat th.hn a:focus-visible::after"} {
		if strings.Contains(css, cut) {
			t.Errorf("a laid-over name is left in the CSS: %s", cut)
		}
	}
}
