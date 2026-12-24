package rules

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompositeQuery(t *testing.T) {
	of := func(i int) StateStep { return StateStep{"of", i} }
	not, and, or := StateStep{Op: "not"}, StateStep{Op: "and"}, StateStep{Op: "or"}
	for q, want := range map[string]Composite{
		"12 && 34":           {Steps: []StateStep{of(0), of(1), and}, IDs: []int64{12, 34}},
		"12||34&&!12":        {Steps: []StateStep{of(0), of(1), of(0), not, and, or}, IDs: []int64{12, 34}},
		" ( 12 || 34 ) && 5": {Steps: []StateStep{of(0), of(1), or, of(2), and}, IDs: []int64{12, 34, 5}},
		"!!7":                {Steps: []StateStep{of(0), not, not}, IDs: []int64{7}},
		"!7 && 8":            {Steps: []StateStep{of(0), not, of(1), and}, IDs: []int64{7, 8}},
		"1 && 2 && 3":        {Steps: []StateStep{of(0), of(1), and, of(2), and}, IDs: []int64{1, 2, 3}},
	} {
		if got, err := parseComposite(q); err != nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("%s: %+v %v, want %+v", q, got, err, want)
		}
	}
	var many []string
	for i := range maxComposed + 1 {
		many = append(many, fmt.Sprint(i+1))
	}
	for q, why := range map[string]string{
		"": "isn't of monitors' IDs", "a && b": "isn't of monitors' IDs", "1 and 2": "isn't of monitors' IDs", "1 &&": "isn't of monitors' IDs",
		"(1 && 2": "isn't of monitors' IDs", "1 2": "isn't of monitors' IDs", "0": "isn't of monitors' IDs", "1 & 2": "isn't of monitors' IDs",
		"99999999999999999999":           "isn't of monitors' IDs",
		strings.Join(many, "||"):         "more than 32 monitors",
		strings.Repeat("1||", 200) + "1": "too long",
		strings.Repeat("(", 5000) + "1":  "bytes",
		strings.Repeat("!", 150) + "1":   "nested too deep",
	} {
		if _, err := parseComposite(q); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%.40s: %v, want %q", q, err, why)
		}
	}
}

func FuzzCompositeQuery(f *testing.F) {
	for _, s := range []string{"1 && 2", "!(1||2)&&3", "((1))", "!!1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := parseComposite(s)
		if err != nil {
			return
		}
		n := 0
		for _, x := range c.Steps {
			switch x.Op {
			case "of":
				if x.Of < 0 || x.Of >= len(c.IDs) {
					t.Fatalf("%q: %+v", s, c)
				}
				n++
			case "and", "or":
				n--
			}
			if n < 1 {
				t.Fatalf("%q: %+v", s, c)
			}
		}
		if n != 1 {
			t.Fatalf("%q: %d states are left", s, n)
		}
	})
}

func plainMonitor(id int, by string, more string) string {
	return fmt.Sprintf(`{"id": %d, "name": "m%d", "type": "query alert", "query": "avg(last_5m):avg:a.b%d{*}%s > 1", "options": {"thresholds": {"critical": 1}%s}}`, id, id, id, by, more)
}

// A composite is replayed when each monitor it names is read and replayed, and
// their groups can be brought together; otherwise it says which isn't.
func TestCompositeLinked(t *testing.T) {
	parts := strings.Join([]string{plainMonitor(1, " by {host}", ""), plainMonitor(2, "", ""), plainMonitor(3, " by {host,disk}", ""),
		`{"id": 4, "name": "logs", "type": "log alert", "query": "x", "options": {}}`,
		`{"id": 5, "name": "nested", "type": "composite", "query": "1 && 1"}`}, ",")
	read := func(query, parts string) Rule {
		t.Helper()
		rs, err := readMonitors(t, "monitors.json", `[{"id": 9, "name": "c", "type": "composite", "priority": 3, "query": "`+query+`", "tags": ["team:a"], "options": {"notify_no_data": true}},`+parts+`]`, true)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(rs, func(r Rule) bool { return r.Name == "c" })
		return rs[i]
	}
	for query, why := range map[string]string{
		"1 && !1":     "",
		"2 && 1":      "",
		"3 || 1":      "",
		"3 && 2":      "",
		"2 && 1 && 3": "monitor 3 is grouped by more keys than monitor 1",
		"1 && 2":      "monitor 2, which has no groups, has to come before monitor 1",
		"3 || 1 && 2": "monitor 2, which has no groups, has to come before monitor 1",
		"1 && 7":      "monitor 7, which isn't among those read",
		"1 && 4":      "monitor 4, which isn't replayed",
		"1 && 5":      "monitor 5, a composite too",
		"1 && x":      "isn't of monitors' IDs",
	} {
		r := read(query, parts)
		if why == "" && r.Unsupported != "" || !strings.Contains(r.Unsupported, why) {
			t.Errorf("%s: %q, want %q", query, r.Unsupported, why)
		}
		if r.Bounds() != nil || r.GroupEvery() != time.Minute {
			t.Errorf("%s: %v, every %v", query, r.Bounds(), r.GroupEvery())
		}
	}
	timed := func(h string) string {
		rs, err := readMonitors(t, "monitors.json", `[{"id": 9, "name": "c", "type": "composite", "query": "1", "options": {"timeout_h": `+h+`}},`+parts+`]`, true)
		if err != nil {
			t.Fatal(err)
		}
		return rs[0].Unsupported
	}
	if a, b, c := timed("0"), timed("null"), timed("2"); a != "" || b != "" || !strings.Contains(c, "timeout_h") {
		t.Errorf("timeout_h: %q, %q, %q", a, b, c)
	}
	r := read("3 || 1", parts)
	if got := r.FiringLabels(map[string]string{"host": "h"}); got["severity"] != "P3" || got["team"] != "a" || got["host"] != "h" {
		t.Errorf("labels %v", got)
	}
	if got := r.Metrics(); !slices.Equal(got, []string{"a.b3", "a.b1"}) {
		t.Errorf("metrics %v", got)
	}
	// It is another composite when one of its monitors changes, and the same
	// one when a monitor it isn't built of does.
	if a := read("3 || 1", strings.Replace(parts, "a.b1{*}", "a.c{*}", 1)); a.Digest == r.Digest {
		t.Error("the same after one of its monitors changed")
	}
	if a := read("3 || 1", strings.Replace(parts, "a.b2{*}", "a.c{*}", 1)); a.Digest != r.Digest {
		t.Error("another after a monitor it isn't built of changed")
	}
	// Read twice: alike is one, not alike neither.
	if a := read("3 || 1", parts+","+plainMonitor(1, " by {host}", "")); a.Unsupported != "" {
		t.Error(a.Unsupported)
	}
	if a := read("3 || 1", parts+","+plainMonitor(1, " by {pod}", "")); !strings.Contains(a.Unsupported, "read twice") {
		t.Errorf("%q", a.Unsupported)
	}
}

// One read from documents kept a monitor each, and what a run says of late
// samples, reach the monitors a composite is built of.
func TestCompositeFromDocs(t *testing.T) {
	docs := []Doc{{Source: "monitor.json", Data: []byte(`{"id": 9, "name": "c", "type": "composite", "query": "1 && 2"}`)}}
	for i := range 2 {
		docs = append(docs, Doc{Source: "monitor.json", Data: []byte(plainMonitor(i+1, "", `, "evaluation_delay": 60`))})
	}
	rs, err := FromDocsContext(WithMonitors(context.Background()), docs)
	if err != nil || len(rs) != 3 || rs[0].Unsupported != "" {
		t.Fatalf("%v %+v", err, rs)
	}
	before := rs[0].Digest
	Replaying{Points: 20 * time.Second}.Apply(rs)
	for _, p := range rs[0].Parts() {
		if p.Points != 20*time.Second {
			t.Errorf("%s: points %v", p.Name, p.Points)
		}
	}
	if d, _ := rs[0].Monitor.Delay(0); d != time.Minute {
		t.Errorf("delay %v", d)
	}
	LinkMonitors(rs)
	if rs[0].Digest != before {
		t.Error("another digest when linked again")
	}
}

// The monitors of a composite are called as in the set, and may be of rules a
// selection leaves out.
func TestCompositeParts(t *testing.T) {
	rs, err := readMonitors(t, "monitors.json", `[{"id": 9, "name": "c", "type": "composite", "query": "1 && 2"},`+plainMonitor(1, "", "")+","+plainMonitor(2, "", "")+`]`, true)
	if err != nil {
		t.Fatal(err)
	}
	c := []Rule{rs[0]}
	if LinkMonitors(c); c[0].Unsupported == "" {
		t.Error("linked by itself")
	}
	if LinkMonitorsTo(c, rs); c[0].Unsupported != "" || c[0].Digest != rs[0].Digest {
		t.Errorf("%q", c[0].Unsupported)
	}
	before := rs[0]
	rs[1].Name, rs[1].Alert = "m [monitor 1]", "m"
	NameParts(rs)
	if p := rs[0].Parts(); p[0].Name != "m [monitor 1]" || p[0].Alert != "m" || p[1].Name != "m2" || before.Parts()[0].Name != "m1" {
		t.Errorf("%q %q, before %q", p[0].Name, p[1].Name, before.Parts()[0].Name)
	}
}
