package verdict

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// impactWindow is a window an impact signal found, of service api.
func impactWindow(id, signal string, start, end int) incident.Incident {
	return incident.Incident{ID: id, Signal: signal, Start: m(start), End: m(end), Candidate: true, Labels: incident.Labels{"service": {"api"}}}
}

func apiFiring(rule string, start, end int) firing.Firing {
	return firing.Firing{Rule: rule, Labels: map[string]string{"service": "api"}, Start: m(start), End: m(end)}
}

// shares is a Options.OwnMetric from the table of what each rule and signal
// share, counting the questions asked.
func shares(table map[[2]string][]string, asked *[][2]string) func(rule, signal string) []string {
	return func(rule, signal string) []string {
		if asked != nil {
			*asked = append(*asked, [2]string{rule, signal})
		}
		return table[[2]string{rule, signal}]
	}
}

func namedSignals(names ...string) *Signals {
	var list []Signal
	for i, n := range names {
		list = append(list, Signal{Name: n, Record: true, Bit: i})
	}
	return NewSignals(list, nil)
}

var errorsRule = []rules.Rule{{Name: "HighErrorRate", Expr: "x"}}

func TestOwnMetricOnly(t *testing.T) {
	o := opts()
	o.Signals = namedSignals("errors")
	var asked [][2]string
	o.OwnMetric = shares(map[[2]string][]string{{"HighErrorRate", "errors"}: {"http_requests_total"}}, &asked)
	fs := []firing.Firing{apiFiring("HighErrorRate", 100, 110), apiFiring("HighErrorRate", 130, 140), apiFiring("HighErrorRate", 160, 170)}
	incs := []incident.Incident{impactWindow("impact-errors-1", "errors", 95, 175)}
	r := Judge(errorsRule, fs, incs, o)
	for _, j := range r.Firings {
		if !j.White || !slices.Equal(j.OwnMetric, []string{"http_requests_total"}) {
			t.Errorf("firing at %v: white %v, shared metrics %v", j.Start, j.White, j.OwnMetric)
		}
	}
	if rr := ruleOf(r, "HighErrorRate"); rr.White != 3 || rr.WhiteOwnMetric != 3 || r.WhiteOwnMetric != 3 {
		t.Errorf("rule %+v, report %d", rr, r.WhiteOwnMetric)
	}
	// Worked out once for the rule and the signal, not for each firing.
	if len(asked) != 1 {
		t.Errorf("asked %v: want once", asked)
	}
}

func TestOwnMetricNotWhenAnotherSignalSawIt(t *testing.T) {
	o := opts()
	o.Signals = namedSignals("errors", "latency")
	o.OwnMetric = shares(map[[2]string][]string{{"HighErrorRate", "errors"}: {"http_requests_total"}}, nil)
	fs := []firing.Firing{apiFiring("HighErrorRate", 100, 110)}
	incs := []incident.Incident{impactWindow("impact-errors-1", "errors", 95, 120), impactWindow("impact-latency-1", "latency", 98, 120)}
	r := Judge(errorsRule, fs, incs, o)
	if j := r.Firings[0]; !j.White || j.OwnMetric != nil || r.WhiteOwnMetric != 0 || ruleOf(r, "HighErrorRate").WhiteOwnMetric != 0 {
		t.Errorf("caught the windows of two signals, one of another metric: %+v", j)
	}
	// With the other signal's window gone, it is.
	r = Judge(errorsRule, fs, incs[:1], o)
	if r.Firings[0].OwnMetric == nil {
		t.Error("the window of the one signal alone: not said")
	}
}

func TestOwnMetricNotWhenWrittenOrReal(t *testing.T) {
	o := opts()
	o.Signals = namedSignals("errors")
	o.OwnMetric = shares(map[[2]string][]string{{"HighErrorRate", "errors"}: {"http_requests_total"}}, nil)
	fs := []firing.Firing{apiFiring("HighErrorRate", 100, 110)}
	written := incident.Incident{ID: "INC-1", Start: m(90), End: m(130), Labels: incident.Labels{"service": {"api"}}}
	real := impactWindow("impact-errors-2", "errors", 95, 120)
	real.Real = true
	for name, incs := range map[string][]incident.Incident{
		"a written incident beside the window":  {impactWindow("impact-errors-1", "errors", 95, 120), written},
		"a written incident alone":              {written},
		"a window a person said was real":       {real},
		"a real window beside one nobody saw":   {real, impactWindow("impact-errors-1", "errors", 96, 119)},
		"a window of a signal that isn't known": {impactWindow("impact-other-1", "other", 95, 120)},
	} {
		r := Judge(errorsRule, fs, incs, o)
		if j := r.Firings[0]; !j.White || j.OwnMetric != nil || r.WhiteOwnMetric != 0 {
			t.Errorf("%s: %+v", name, j)
		}
	}
}

func TestOwnMetricNotByDependency(t *testing.T) {
	o := withGraph(opts(), graphAt(t, []int{0}, "checkout>payments-db"), 1, "")
	o.OwnMetric = func(rule, signal string) []string { return []string{"connections"} }
	in := checkoutIncident()
	in.Candidate = true
	in.Signal = ""
	fs := []firing.Firing{svcFiring("PaymentsDBConnections", "payments-db", 95, 130)}
	r := Judge(nil, fs, []incident.Incident{in}, o)
	if j := r.Firings[0]; !j.White || !j.ByDependency || j.OwnMetric != nil || r.WhiteOwnMetric != 0 {
		t.Errorf("by dependency: %+v", j)
	}
	// And one that caught by its labels as well as by the graph is judged
	// by more than the rule's metric: not said either.
	own := incident.Incident{ID: "impact-1", Start: m(100), End: m(140), Candidate: true, Labels: incident.Labels{"service": {"payments-db"}}}
	r = Judge(nil, fs, []incident.Incident{in, own}, o)
	if j := r.Firings[0]; !j.White || j.ByDependency || j.OwnMetric != nil {
		t.Errorf("by labels and by the graph: %+v", j)
	}
	r = Judge(nil, fs, []incident.Incident{own}, o)
	if r.Firings[0].OwnMetric == nil {
		t.Error("by labels alone: not said")
	}
}

func TestOwnMetricUnnamedImpact(t *testing.T) {
	o := opts()
	var asked [][2]string
	o.OwnMetric = shares(map[[2]string][]string{{"SiteDown", ""}: {"probe_success"}}, &asked)
	in := impactWindow("impact-1", "", 95, 120)
	fs := []firing.Firing{apiFiring("SiteDown", 100, 110), apiFiring("Other", 100, 110)}
	r := Judge([]rules.Rule{{Name: "SiteDown", Expr: "x"}, {Name: "Other", Expr: "y"}}, fs, []incident.Incident{in}, o)
	for _, j := range r.Firings {
		want := j.Rule == "SiteDown"
		if j.White != true || (j.OwnMetric != nil) != want {
			t.Errorf("%s: %+v", j.Rule, j)
		}
	}
	if !slices.Contains(asked, [2]string{"SiteDown", ""}) {
		t.Errorf("asked %v", asked)
	}
}

func TestOwnMetricSeveralSignals(t *testing.T) {
	// Each of the windows' signals reads a metric the rule does: the names
	// are those of both, sorted.
	o := opts()
	o.Signals = namedSignals("a", "b")
	o.OwnMetric = shares(map[[2]string][]string{{"R", "a"}: {"y_total"}, {"R", "b"}: {"x_total", "y_total"}}, nil)
	r := Judge([]rules.Rule{{Name: "R", Expr: "x"}}, []firing.Firing{apiFiring("R", 100, 110)},
		[]incident.Incident{impactWindow("impact-a-1", "a", 95, 120), impactWindow("impact-b-1", "b", 95, 120)}, o)
	if got := r.Firings[0].OwnMetric; !slices.Equal(got, []string{"x_total", "y_total"}) {
		t.Errorf("shared metrics %v", got)
	}
}

// A report made with no option is what it was, in JSON and in text, and one
// whose option finds nothing is the same.
func TestOwnMetricAbsent(t *testing.T) {
	fs := []firing.Firing{apiFiring("HighErrorRate", 100, 110), apiFiring("HighErrorRate", 300, 310)}
	incs := []incident.Incident{impactWindow("impact-errors-1", "errors", 95, 175)}
	render := func(o Options) (string, string) {
		o.Signals = namedSignals("errors")
		r := Judge(errorsRule, fs, incs, o)
		var j, txt bytes.Buffer
		if err := JSON(&j, r); err != nil {
			t.Fatal(err)
		}
		if err := Text(&txt, r, time.UTC); err != nil {
			t.Fatal(err)
		}
		return j.String(), txt.String()
	}
	j0, t0_ := render(opts())
	if strings.Contains(j0, "own_metric") || strings.Contains(t0_, "reads a metric the rule reads too") {
		t.Errorf("without the option:\n%s\n%s", j0, t0_)
	}
	o := opts()
	o.OwnMetric = func(string, string) []string { return nil }
	j1, t1 := render(o)
	if j0 != j1 || t0_ != t1 {
		t.Errorf("an option that finds nothing changes the report:\n%s\n%s", j0, j1)
	}
	// With it finding something, the numbers are the same but for its own.
	o.OwnMetric = func(string, string) []string { return []string{"http_requests_total"} }
	j2, t2 := render(o)
	if !strings.Contains(j2, `"white_own_metric": 1`) && !strings.Contains(j2, `"white_own_metric":1`) {
		t.Errorf("--json lacks white_own_metric:\n%s", j2)
	}
	strip := func(s string) string {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		var drop func(any)
		drop = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				delete(x, "white_own_metric")
				delete(x, "own_metric")
				for _, e := range x {
					drop(e)
				}
			case []any:
				for _, e := range x {
					drop(e)
				}
			}
		}
		drop(v)
		b, _ := json.Marshal(v)
		return string(b)
	}
	if strip(j0) != strip(j2) {
		t.Errorf("a number changed:\n%s\n%s", strip(j0), strip(j2))
	}
	if !strings.HasPrefix(t2, t1[:strings.Index(t1, "\n")]) || !strings.Contains(t2, "1 of the 1 catch was judged only by an impact signal that reads a metric the rule reads too") {
		t.Errorf("text:\n%s", t2)
	}
}

func ownReport(rs ...RuleResult) *Report {
	r := &Report{From: t0, To: t0.Add(time.Hour), Rules: rs}
	for _, rr := range rs {
		r.WhiteOwnMetric += rr.WhiteOwnMetric
		for i := 0; i < rr.WhiteOwnMetric; i++ {
			r.Firings = append(r.Firings, Judged{Firing: firing.Firing{Rule: rr.Rule, Start: m(i)}, White: true, OwnMetric: []string{"m_" + rr.Rule}})
		}
	}
	return r
}

func TestOwnMetricNote(t *testing.T) {
	r := ownReport(
		RuleResult{Rule: "SiteDown", Firings: 4, White: 4, WhiteOwnMetric: 4},
		RuleResult{Rule: "HighErrorRate", Firings: 8, White: 8, WhiteOwnMetric: 8},
		RuleResult{Rule: "Mixed", Firings: 10, White: 6, WhiteOwnMetric: 2},
		RuleResult{Rule: "Quiet", Firings: 2, White: 2},
	)
	want := "14 of the 20 catches were judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be. " +
		"Every catch of these rules was: HighErrorRate (8, m_HighErrorRate), SiteDown (4, m_SiteDown)."
	if got := OwnMetricNote(r); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	// None of the rules judged so throughout: the first sentence alone.
	r = ownReport(RuleResult{Rule: "Mixed", Firings: 10, White: 6, WhiteOwnMetric: 2})
	if got := OwnMetricNote(r); got != "2 of the 6 catches were judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be." {
		t.Errorf("a rule with others: %q", got)
	}
	// One catch, one rule.
	r = ownReport(RuleResult{Rule: "SiteDown", Firings: 1, White: 1, WhiteOwnMetric: 1})
	if got := OwnMetricNote(r); got != "1 of the 1 catch was judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be. Every catch of this rule was: SiteDown (1, m_SiteDown)." {
		t.Errorf("one: %q", got)
	}
	// Five rules at most, then how many more; names cleaned; none at 0.
	var many []RuleResult
	for i := 1; i <= 7; i++ {
		many = append(many, RuleResult{Rule: fmt.Sprintf("Rule%d", i), Firings: i, White: i, WhiteOwnMetric: i})
	}
	many[0].Rule = "Esc\x1b[31m"
	got := OwnMetricNote(ownReport(many...))
	if !strings.Contains(got, "Rule7 (7, m_Rule7), Rule6 (6, m_Rule6), Rule5 (5, m_Rule5), Rule4 (4, m_Rule4), Rule3 (3, m_Rule3) and 2 more.") || strings.Contains(got, "\x1b") {
		t.Errorf("many: %q", got)
	}
	if got := OwnMetricNote(ownReport(RuleResult{Rule: "A", Firings: 3, White: 3})); got != "" {
		t.Errorf("none: %q", got)
	}
	// And in the text report, one line after the rules' table.
	rep := ownReport(RuleResult{Rule: "SiteDown", Firings: 4, White: 4, WhiteOwnMetric: 4, Replayed: true})
	var buf bytes.Buffer
	if err := Text(&buf, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(buf.String(), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "SiteDown") })
	if i < 0 || i+1 >= len(lines) || lines[i+1] != "4 of the 4 catches were judged only by an impact signal that reads a metric the rule reads too: were that metric wrong, both could be. Every catch of this rule was: SiteDown (4, m_SiteDown)." {
		t.Errorf("text report:\n%s", buf.String())
	}
}

func TestOwnMetricCSV(t *testing.T) {
	r := ownReport(RuleResult{Rule: "SiteDown", Firings: 2, White: 2, WhiteOwnMetric: 1})
	r.Firings = append(r.Firings, Judged{Firing: firing.Firing{Rule: "SiteDown", Start: m(9)}, White: true})
	var buf bytes.Buffer
	if err := CSV(&buf, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	last := len(CSVColumns)
	if len(rows) != 3 || len(rows[0]) != last+1 || rows[0][last] != "own_metric" || !slices.Equal(rows[0][:last], CSVColumns) {
		t.Fatalf("header %v", rows[0])
	}
	if rows[1][last] != `["m_SiteDown"]` || rows[2][last] != `[]` {
		t.Errorf("cells %q %q", rows[1][last], rows[2][last])
	}
	// With none, the columns are what they were.
	r = ownReport(RuleResult{Rule: "SiteDown", Firings: 1, White: 1})
	r.Firings = append(r.Firings, Judged{Firing: firing.Firing{Rule: "SiteDown", Start: m(9)}, White: true})
	buf.Reset()
	if err := CSV(&buf, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	if head, _, _ := strings.Cut(buf.String(), "\n"); head != strings.Join(CSVColumns, ",") {
		t.Errorf("header %q", head)
	}
}

// --redact gives each metric an alias, in the firings and in the line.
func TestOwnMetricRedacted(t *testing.T) {
	r := ownReport(RuleResult{Rule: "SiteDown", Firings: 2, White: 2, WhiteOwnMetric: 2, Replayed: true})
	r.Firings[1].OwnMetric = []string{"probe_success", "payments_up"}
	red := NewRedactor(nil).Report(r)
	var out bytes.Buffer
	Text(&out, red, time.UTC)
	JSON(&out, red)
	CSV(&out, red, nil, nil)
	for _, name := range []string{"probe_success", "payments_up", "m_SiteDown", "SiteDown"} {
		if strings.Contains(out.String(), name) {
			t.Errorf("%q isn't redacted:\n%s", name, out.String())
		}
	}
	if !strings.Contains(out.String(), "metric-") || len(red.Firings[0].OwnMetric)+len(red.Firings[1].OwnMetric) != 3 {
		t.Errorf("no alias:\n%s", out.String())
	}
}
