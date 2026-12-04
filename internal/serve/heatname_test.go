package serve

import (
	stdhtml "html"
	"html/template"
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
	for _, want := range []string{"white-space: normal", "overflow-wrap: anywhere", "min-width: 8.5rem"} {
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

// A name breaks between its words, where a <wbr> is, and nowhere else is
// markup added: every segment is escaped, the text is the plain name, and a
// bidi control stays inside the <bdi> the page puts around it.
func TestBreakableName(t *testing.T) {
	cases := map[string]string{
		"HighMemory":               "High<wbr>Memory",
		"KubeNodeNotReady2Minutes": "Kube<wbr>Node<wbr>Not<wbr>Ready2<wbr>Minutes",
		"node_cpu-high.v2:a/b":     "node_<wbr>cpu-<wbr>high.<wbr>v2:<wbr>a/<wbr>b",
		"HTTPServer":               "HTTPServer",
		"trailing_":                "trailing_",
		"<script>a&b\"c'dE\u202eF": "&lt;script&gt;a&amp;b&#34;c&#39;d<wbr>E\u202eF",
	}
	for in, want := range cases {
		got := string(breakable(in))
		if got != want {
			t.Errorf("breakable(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(got, "<script") || strings.Contains(got, "<wbr><wbr>") {
			t.Errorf("breakable(%q) let markup through: %q", in, got)
		}
		if plain := stdhtml.UnescapeString(strings.ReplaceAll(got, "<wbr>", "")); plain != in {
			t.Errorf("breakable(%q) reads %q", in, plain)
		}
	}
}

// The page's <bdi> stays around the broken name, and what is in the name is
// escaped, a bidi override included.
func TestHeatmapNameIsolated(t *testing.T) {
	tpl := template.Must(template.New("x").Funcs(funcs).Parse(`<bdi>{{breakable .}}</bdi>`))
	var b strings.Builder
	if err := tpl.Execute(&b, "Evil<b>Name\u202e"); err != nil {
		t.Fatal(err)
	}
	if want := "<bdi>Evil&lt;b&gt;Name\u202e</bdi>"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}
