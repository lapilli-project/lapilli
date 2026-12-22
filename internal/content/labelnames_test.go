package content

import (
	"fmt"
	"testing"

	"lapilli.dev/internal/rules"
)

// --text-annotations: an annotation it names is what an alert says.
func TestTextAnnotations(t *testing.T) {
	texts := Options{Texts: []string{"message"}}
	r := good("Down")
	r.Says.Summary, r.Says.Description = "", ""
	r.Says.Annotations = map[string]string{"runbook_url": "https://runbooks.example/down", "message": "the shop is down"}
	one(t, r, Options{}, NoText)
	one(t, r, texts)
	r.Says.Annotations["message"] = " "
	one(t, r, texts, NoText)
	// Past the annotations kept, one named may have been cut.
	r.Says.AnnotationsCut = true
	one(t, r, texts)
	one(t, r, Options{}, NoText)

	// Its templates are read as the summary's are.
	r = good("Down")
	r.Says.Annotations = map[string]string{"runbook_url": "https://runbooks.example/down", "message": "{{ $labels.instance"}
	one(t, r, Options{})
	if got := checks(Check([]rules.Rule{r}, texts), 0); len(got) != 1 || Class(TemplateError) != Fact || got[0][:len(TemplateError)] != TemplateError {
		t.Errorf("template: %q", got)
	}
	r.Says.Annotations["message"] = "{{ $labels.pod }}"
	o := texts
	o.Seen = func(string) (map[string]bool, bool) { return map[string]bool{"instance": true}, true }
	one(t, r, o, LabelNeverSeen+":pod")
}

func TestText(t *testing.T) {
	s := rules.Says{Annotations: map[string]string{"blank": "  ", "message": "down", "text": "also down"}}
	for _, c := range []struct {
		says  rules.Says
		names []string
		want  string
	}{
		{s, []string{"message", "text"}, "down"},
		{s, []string{"absent", "blank", "text"}, "also down"},
		{s, []string{"absent"}, ""},
		{s, nil, ""},
		{rules.Says{}, []string{"message"}, ""},
	} {
		if got := Text(c.says, c.names); got != c.want {
			t.Errorf("%v: %q, want %q", c.names, got, c.want)
		}
	}
}

// --severity-labels: the severity is read from the labels named, the first
// with a value, and severity last.
func TestSeverityLabels(t *testing.T) {
	named := Options{SeverityLabels: []string{"priority"}}
	r := good("Down")
	r.Labels = map[string]string{"priority": "P1"}
	one(t, r, Options{}, NoSeverity)
	one(t, r, named)
	named.Severities = []string{"P1", "page"}
	one(t, r, named)
	named.Severities = []string{"page"}
	one(t, r, named, UnknownSeverity+":P1")
	// A label is matched exactly, as severity is.
	named.Severities = []string{"p1", "page"}
	one(t, r, named, UnknownSeverity+":P1")

	// Rare among what the labels named say.
	var rs []rules.Rule
	for i := range rareAmong {
		g := good(fmt.Sprint("r", i))
		g.Labels = map[string]string{"priority": "P2", "severity": "page"}
		rs = append(rs, g)
	}
	rs[0].Labels = map[string]string{"priority": "P9", "severity": "page"}
	if got := checks(Check(rs, Options{}), 0); got != nil {
		t.Errorf("by severity: %q", got)
	}
	if got := checks(Check(rs, Options{SeverityLabels: []string{"priority"}}), 0); len(got) != 1 || got[0] != RareSeverity+":P9" {
		t.Errorf("by priority: %q", got)
	}
}
