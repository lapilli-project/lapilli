package serve

import (
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"text/template"
	"time"
)

// pairs, labelSet and the types below are the shape of the data
// Alertmanager and Grafana render a notification template with.
type pair struct{ Name, Value string }

type labelSet map[string]string

// SortedPairs is the labels by name, alertname first.
func (l labelSet) SortedPairs() []pair {
	names := slices.Sorted(maps.Keys(l))
	if i := slices.Index(names, "alertname"); i > 0 {
		names = append([]string{"alertname"}, slices.Delete(names, i, i+1)...)
	}
	out := make([]pair, len(names))
	for i, n := range names {
		out[i] = pair{n, l[n]}
	}
	return out
}

func (l labelSet) Remove(names []string) labelSet {
	out := maps.Clone(l)
	for _, n := range names {
		delete(out, n)
	}
	return out
}

type renderedAlert struct {
	Status   string
	Labels   labelSet
	StartsAt time.Time
}

type renderedData struct {
	Alerts       []renderedAlert
	CommonLabels labelSet
}

// The templates recipes/links ships, rendered, give links serve reads back
// with every label, name and value, and the start.
func TestFiringLinkRecipes(t *testing.T) {
	start := now.Add(-time.Hour)
	labels := labelSet{"alertname": "Checkout errors", "service": "checkout & cart", "k=v": "a|b>c", "팀": "결제 팀", "q": "x=1&y=2#z%20+"}
	data := renderedData{CommonLabels: labelSet{"alertname": "Checkout errors", "팀": "결제 팀"},
		Alerts: []renderedAlert{
			{Status: "firing", Labels: labels, StartsAt: start},
			{Status: "resolved", Labels: labelSet{"alertname": "Gone"}, StartsAt: start},
		}}
	link := regexp.MustCompile(`https://lapilli\.example\.com/firing\?[^|<>\s]+`)
	for _, file := range []string{"alertmanager.tmpl", "grafana.tmpl"} {
		text, err := os.ReadFile("../../recipes/links/" + file)
		if err != nil {
			t.Fatal(err)
		}
		// No function but Go's own: urlquery and index.
		tmpl, err := template.New(file).Parse(string(text))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for name, c := range map[string]struct {
			labels     labelSet
			start, at  time.Time
			slackShape bool
		}{
			"lapilli.link":  {labels: labels, start: start},
			"lapilli.slack": {labels: labels, start: start, slackShape: true},
			"lapilli.text":  {labels: labels, start: start},
			"lapilli.group": {labels: data.CommonLabels, at: start},
		} {
			var of any = data
			if name == "lapilli.link" {
				of = data.Alerts[0]
			}
			var b strings.Builder
			if err := tmpl.ExecuteTemplate(&b, name, of); err != nil {
				t.Fatalf("%s %s: %v", file, name, err)
			}
			links := link.FindAllString(b.String(), -1)
			// One link: the resolved alert has none.
			if len(links) != 1 {
				t.Fatalf("%s %s: links %q in %q", file, name, links, b.String())
			}
			if c.slackShape && !strings.Contains(b.String(), "<"+links[0]+"|Needed action? Checkout errors>") {
				t.Errorf("%s %s: not Slack's <URL|text>: %q", file, name, b.String())
			}
			u, err := url.Parse(links[0])
			if err != nil {
				t.Fatalf("%s %s: %v", file, name, err)
			}
			k, err := linkOfQuery(u.RawQuery, now)
			if err != nil {
				t.Fatalf("%s %s: %v: %s", file, name, err, links[0])
			}
			if !maps.Equal(k.Labels, c.labels) || !k.Start.Equal(c.start) || !k.At.Equal(c.at) || k.alert() != "Checkout errors" {
				t.Errorf("%s %s: read back %+v", file, name, k)
			}
		}
	}
}
