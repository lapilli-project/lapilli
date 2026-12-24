package serve

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var (
	bulkNamesIn = regexp.MustCompile(`: (<bdi>.*?</bdi>(, )?)+( and \d+ more)?`)
	bulkTags    = regexp.MustCompile(`<[^>]*>`)
)

// bulkSaid is what a page says a bulk write did, as one line: the notice's
// first line, then one line a kind, joined by "; ", the rules each names
// and the markup left out; and whether the page says it at all.
func bulkSaid(body string) (string, bool) {
	const mark = `role="status">`
	i := strings.Index(body, mark)
	if i < 0 {
		return "", false
	}
	seg := body[i+len(mark):]
	seg = seg[:strings.Index(seg, "</div>")]
	seg = regexp.MustCompile(`<span class="sign"[^>]*>.*?</span> ?`).ReplaceAllString(seg, "")
	seg = bulkNamesIn.ReplaceAllString(seg, "")
	seg = strings.NewReplacer("</p>", "; ", "</li>", "; ").Replace(seg)
	seg = strings.TrimSpace(bulkTags.ReplaceAllString(seg, ""))
	seg = strings.ReplaceAll(seg, "\n", "")
	return strings.TrimSuffix(strings.TrimSpace(seg), ";"), true
}

// The rules list's column headers sort: each link keeps the filters, the
// one in force says so (aria-sort) and reverses; the named orders keep
// their URLs.
func TestRulesColumnSorts(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	body := getPage(t, s, "/rules?weeks=12&sort=precision")
	for _, want := range []string{`aria-sort="ascending"`, `href="/rules?sort=-precision&amp;weeks=12"`, `sort=fired`, `sort=name`} {
		if !strings.Contains(body, want) {
			t.Errorf("sorted by precision: no %q", want)
		}
	}
	body = getPage(t, s, "/rules?weeks=12&sort=-fired")
	if !strings.Contains(body, `aria-sort="ascending"`) || !strings.Contains(body, "Sorted by, reversed: Fired") && !strings.Contains(body, "Sorted by, reversed") {
		t.Errorf("reversed: %s", body[:min(len(body), 400)])
	}
	for _, by := range []string{"", "refired", "bogus", "-bogus", "--fired"} {
		v := viewOf(t, s, "rules", "/rules?weeks=12&sort="+by, s.rulesList).(rulesList)
		if (by == "" || by == "refired") != (v.Sort == by) {
			t.Errorf("sort=%q is read as %q", by, v.Sort)
		}
	}
}

func TestSortRulesColumns(t *testing.T) {
	parallel(t)
	mk := func(name string, fired, white, unjudged int) ruleLine {
		return ruleLine{Name: name, Firings: fired, White: white, Black: fired - white, Unjudged: unjudged}
	}
	lines := func() []ruleLine {
		return []ruleLine{mk("b", 10, 5, 0), mk("a", 30, 3, 0), mk("c", 2, 0, 2), mk("d", 20, 20, 0)}
	}
	names := func(ls []ruleLine) string {
		var out []string
		for _, l := range ls {
			out = append(out, l.Name)
		}
		return strings.Join(out, "")
	}
	for by, want := range map[string]string{
		"fired":      "adbc",
		"-fired":     "cbda",
		"name":       "abcd",
		"-name":      "dcba",
		"precision":  "abdc", // the least precise first; no judged firing last
		"-precision": "dbac",
		"caught":     "dbac",
		"nothing":    "abcd",
	} {
		ls := lines()
		sortRules(ls, by)
		if got := names(ls); got != want {
			t.Errorf("by %s: %s, want %s", by, got, want)
		}
	}
}

// Each rule's 12-week bars have a scale of their own, the most of 10 and
// its busiest week: a rule that fired twice isn't drawn as tall as ten, and
// one that fired ninety fills the cell.
func TestTrendOwnScale(t *testing.T) {
	parallel(t)
	small := trendOf([]spark{{}, {white: 1, black: 1}}, 1)
	big := trendOf([]spark{{white: 30, black: 60}, {unjudged: 9}}, 1)
	if h := small[1].Yes + small[1].No; h > 10 || small[1].Yes == 0 || small[1].No == 0 {
		t.Errorf("two of ten: %+v", small[1])
	}
	if h := big[0].Yes + big[0].No; h < 35 || big[0].Yes+1+big[0].No > trendHigh+1 || big[1].Unjudged == 0 || big[1].No != 0 {
		t.Errorf("ninety: %+v, and the week after %+v", big[0], big[1])
	}
	if small[0].Now || !small[1].Now || small[1].YesY+small[1].Yes != trendHigh {
		t.Errorf("the period's week, and what caught something at the foot: %+v", small)
	}
}

// A result is the worst kind present, failures first, naming the rules; a
// link can't make it say more than it counts.
func TestBulkResultNotice(t *testing.T) {
	parallel(t)
	b := bulkResult{Kind: "task", Done: 2, Failed: 1, Refused: 2}
	b.name("failed", "Errors")
	b.name("refused", "A")
	b.name("refused", "B")
	if b.Class() != "status-bad" {
		t.Errorf("class %s", b.Class())
	}
	ls := b.Lines("en")
	if len(ls) != 2 || !strings.Contains(ls[0].Text, "failed") || ls[0].Names[0] != "Errors" || len(ls[1].Names) != 2 {
		t.Errorf("lines %+v", ls)
	}
	if (bulkResult{Kind: "task", Done: 3}).Class() != "status-ok" || (bulkResult{Kind: "task", Done: 3, Theirs: 1}).Class() != "status-warn" {
		t.Error("ok and warn")
	}
	u, _ := url.Parse(bulkBack("/rules", "/rules", "task", b))
	got := bulkOf(u.Query())
	if got == nil || got.Failed != 1 || len(got.Names["failed"]) != 1 || len(got.Names["refused"]) != 2 {
		t.Fatalf("round trip %+v from %s", got, u)
	}
	for _, q := range []string{"bulk=task&failed=1&failed_rules=a&failed_rules=b", "bulk=task&done=1&failed_rules=a", "bulk=task&failed=1&failed_rules=%00"} {
		v, _ := url.ParseQuery(q)
		if bulkOf(v) != nil {
			t.Errorf("%s is read", q)
		}
	}
	body := getPage(t, pagesServer(t), "/rules?"+u.RawQuery)
	for _, want := range []string{`notice bulk-done status-bad`, `<bdi>Errors</bdi>`} {
		if !strings.Contains(body, want) {
			t.Errorf("page has no %q", want)
		}
	}
}

// The one filter pattern: chips, "n of m", and Clear all on each list;
// the values a list is read by at once are links.
func TestFilterPatternEveryList(t *testing.T) {
	parallel(t)
	s := pagesServer(t)
	for _, c := range []struct {
		path string
		want []string
	}{
		{"/rules?perf=noisy&severity=warning", []string{`class="filter-row"`, "Clear all", `class="seg facet-seg"`, "More filters", `Remove filter:`}},
		{"/incidents?source=written&state=missed", []string{`class="filter-row"`, "Clear all", `class="seg facet-seg"`}},
		{"/tasks?status=all", []string{`class="seg facet-seg"`, `aria-current="true"`}},
		{"/firings?day=2026-11-02&black=1", []string{`class="filter-row"`, "Clear all", `class="seg facet-seg"`, "More filters"}},
		{"/activity?who=ana&kind=task", []string{`class="filter-row"`, "Clear all", "More filters"}},
	} {
		body := getPage(t, s, c.path)
		for _, w := range c.want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: no %q", c.path, w)
			}
		}
	}
	// The activity log has no Team select: the team is the bar's.
	if body := getPage(t, s, "/activity?team=payments"); strings.Contains(body, `<select name="team"`) {
		t.Error("the activity log has a Team select")
	}
}

// The marked windows are one choice of the form: window=during:sale is
// during=sale.
func TestRulesWindowParameter(t *testing.T) {
	parallel(t)
	for in, want := range map[string]string{"during:sale": "during=sale", "outside:sale": "outside=sale", "": "", "during:": "", "nope:x": ""} {
		out, changed := canonical(url.Values{"window": {in}}, nil)
		if !changed || out.Encode() != want {
			t.Errorf("window=%q: %q, changed %v", in, out.Encode(), changed)
		}
	}
}

// An instant facet is links: all, then each value alone with the other
// facets kept; its picks go on in the form as hidden fields.
func TestInstantFacetLinks(t *testing.T) {
	parallel(t)
	p := picksOf(url.Values{"kind": {"for"}}, proposalFacets)
	_, v := pickItems("/proposals", pageCtx{}, proposalFacets, p, 0, func(int, string) []string { return nil }, func(int) int { return 1 })
	var state *facet
	for i := range v.Facets {
		if v.Facets[i].Param == "state" {
			state = &v.Facets[i]
		}
	}
	if state == nil || !state.Instant || len(state.Links) < 3 {
		t.Fatalf("state facet %+v", state)
	}
	if l := state.Links[0]; l.Label != "all" || l.Current || l.Href != "/proposals?kind=for&state=all" {
		t.Errorf("all: %+v", l)
	}
	if l := state.Links[1]; l.Label != "open" || !l.Current || l.Href != "/proposals?kind=for" {
		t.Errorf("open: %+v", l)
	}
	if l := state.Links[2]; l.Href != "/proposals?kind=for&state=proposed" {
		t.Errorf("one state: %+v", l)
	}
	for _, f := range v.Hidden {
		if f.Name == "kind" {
			t.Errorf("kind is a box of the form, not hidden: %+v", v.Hidden)
		}
	}
}
