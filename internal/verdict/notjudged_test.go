package verdict

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// textRow is the cells of the first row of a text table that starts with
// name, split at runs of spaces.
func textRow(out, name string) []string {
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == name {
			return f
		}
	}
	return nil
}

// ● NOTHING counts the firings judged that caught nothing, ? NOT JUDGED
// those not judged, and the two add up to the black ones; a table with no
// firing not judged has no such column.
func TestTextNotJudgedColumn(t *testing.T) {
	c := comparison(t)
	var b strings.Builder
	if err := Text(&b, c.Before, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, "● NOTHING  ? NOT JUDGED  PRECISION") {
		t.Errorf("no ? NOT JUDGED beside ● NOTHING:\n%s", out)
	}
	// FIRED, ○ CAUGHT, ● NOTHING, ? NOT JUDGED, PRECISION, REFIRED
	row := textRow(out, "Flappy")
	var flappy RuleResult
	for _, rr := range c.Before.Rules {
		if rr.Rule == "Flappy" {
			flappy = rr
		}
	}
	if flappy.Unjudged == 0 || flappy.Black <= flappy.Unjudged {
		t.Fatalf("the fixture should mix judged and not judged black firings: %+v", flappy)
	}
	want := []string{"Flappy", "ticket", fmt.Sprint(flappy.Firings), fmt.Sprint(flappy.White),
		fmt.Sprint(flappy.Black - flappy.Unjudged), fmt.Sprint(flappy.Unjudged)}
	if len(row) != 8 || fmt.Sprint(row[:6]) != fmt.Sprint(want) {
		t.Errorf("Flappy's row %q, want it to start %q", row, want)
	}
	if flappy.White+(flappy.Black-flappy.Unjudged)+flappy.Unjudged != flappy.Firings {
		t.Errorf("caught + nothing + not judged != firings: %+v", flappy)
	}
	// The JSON's black still counts them.
	if flappy.Black != flappy.Firings-flappy.White {
		t.Errorf("black %d no longer firings less caught: %+v", flappy.Black, flappy)
	}

	// None not judged: no column.
	b.Reset()
	if err := Text(&b, c.After, time.UTC); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "NOT JUDGED") {
		t.Errorf("a report with every firing judged has no ? NOT JUDGED:\n%s", b.String())
	}
	if !strings.Contains(b.String(), "● NOTHING") {
		t.Errorf("no ● NOTHING:\n%s", b.String())
	}
}

// With nothing judged, no ○ CAUGHT, ● NOTHING or PRECISION: the first
// lines say why.
func TestTextNoRecordColumns(t *testing.T) {
	var fs []firing.Firing
	for i := range 5 {
		fs = append(fs, firing.Firing{Rule: "Restarts", Start: m(60 * i), End: m(60*i + 10)})
	}
	rep := Judge([]rules.Rule{{Name: "Restarts", Expr: "x"}}, fs, nil, opts())
	if !rep.NoRecord {
		t.Fatal("no incident: no record")
	}
	var b strings.Builder
	if err := Text(&b, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, not := range []string{"CAUGHT", "NOTHING", "PRECISION", "NOT JUDGED"} {
		if strings.Contains(out, not) {
			t.Errorf("a report with nothing judged has %q:\n%s", not, out)
		}
	}
	if row := textRow(out, "Restarts"); len(row) != 3 || row[1] != "5" {
		t.Errorf("row %q, want rule, fired, refired", row)
	}
	if !strings.Contains(out, "FIRED") {
		t.Errorf("no FIRED:\n%s", out)
	}
}

// The near misses table says the firings judged that caught nothing, and
// those not judged beside them when a side has some, before → after.
func TestNearMissesNotJudged(t *testing.T) {
	nm := NearMiss{Incident: "INC-1", Rule: "HighErrorRate", For: 10 * time.Minute, NewFor: 5 * time.Minute,
		Before: RuleResult{Firings: 6, White: 1, Black: 5, Unjudged: 2},
		After:  &RuleResult{Firings: 8, White: 2, Black: 6, Unjudged: 3}}
	var b bytes.Buffer
	if err := nearMisses(&b, []NearMiss{nm}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, "● NOTHING  ? NOT JUDGED") || !strings.Contains(out, "6 → 8  3 → 3      2 → 3") {
		t.Errorf("near misses:\n%s", out)
	}
	nm.Before.Unjudged, nm.After.Unjudged = 0, 0
	b.Reset()
	if err := nearMisses(&b, []NearMiss{nm}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "NOT JUDGED") || !strings.Contains(b.String(), "5 → 6") {
		t.Errorf("near misses with none not judged:\n%s", b.String())
	}
}

// --compare says caught nothing and not judged in text and Markdown, and
// with nothing judged leaves out every column of stones.
func TestCompareNotJudgedColumns(t *testing.T) {
	c := comparison(t)
	c.Summarize(true)
	var b strings.Builder
	if err := CompareText(&b, c, time.UTC); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "● NOTHING  ? NOT JUDGED  PRECISION") {
		t.Errorf("compare text:\n%s", b.String())
	}
	if row := textRow(b.String(), "Flappy"); len(row) < 15 || row[10] != "1" || row[13] != "2" {
		t.Errorf("Flappy's text row %q", row)
	}

	// Neither side has one not judged: no column.
	incs := []incident.Incident{{ID: "INC-1", Start: m(100), End: m(140)}}
	one := Judge([]rules.Rule{{Name: "A", Expr: "x"}}, []firing.Firing{{Rule: "A", Start: m(102), End: m(130)}}, incs, opts())
	two := Judge([]rules.Rule{{Name: "A", Expr: "x > 1"}}, []firing.Firing{{Rule: "A", Start: m(500), End: m(530)}}, incs, opts())
	if one.Unjudged+two.Unjudged != 0 {
		t.Fatalf("the fixture has firings not judged: %d %d", one.Unjudged, two.Unjudged)
	}
	plain := Compare(one, two, []string{"A"}, 0)
	plain.Summarize(true)
	b.Reset()
	if err := CompareText(&b, plain, time.UTC); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "NOT JUDGED") || !strings.Contains(b.String(), "● NOTHING") {
		t.Errorf("compare text without any not judged:\n%s", b.String())
	}
	b.Reset()
	if err := CompareMarkdown(&b, plain, time.UTC); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "Not judged") || !strings.Contains(b.String(), "| ● Nothing | Precision |") {
		t.Errorf("compare markdown without any not judged:\n%s", b.String())
	}

	// Nothing judged: judgedColumns drops the caught, nothing, not judged
	// and precision cells, with the column or without.
	for _, unj := range []bool{false, true} {
		row := stoneHead(unj, "F", "C", "N", "U", "P", "R")
		got := judgedColumns(false, unj, withSeverity(true, "RULE", "SEV", row...))
		if fmt.Sprint(got) != "[RULE SEV F R]" {
			t.Errorf("unj %v: %q", unj, got)
		}
		if got := judgedColumns(true, unj, row); len(got) != len(row) {
			t.Errorf("judged: %q", got)
		}
	}
}

// lapilli_rule_unjudged is written beside lapilli_rule_nothing, which keeps
// counting the firings not judged.
func TestPrometheusUnjudged(t *testing.T) {
	c := comparison(t)
	var b strings.Builder
	if err := Prometheus(&b, c.Before, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# TYPE lapilli_rule_unjudged gauge\n",
		`lapilli_rule_unjudged{rule="Flappy",severity="ticket"} 2` + "\n",
		`lapilli_rule_nothing{rule="Flappy",severity="ticket"} 3` + "\n",
		`lapilli_rule_unjudged{rule="CheckoutErrors",severity="page"} 0` + "\n",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("metrics lack %q:\n%s", want, b.String())
		}
	}
}

// A text given to a Say in a context is English without it, and only a
// context verdict names is cut off.
func TestSayContextEnglish(t *testing.T) {
	for _, c := range []struct{ f, want string }{
		{"inhibited|%s by %s", "x by y"},
		{"signal|%s from %s", "x from y"},
		{"held|%s from %s", "x from y"},
		{"other|%s by %s", "other|x by y"},
	} {
		if got := english(c.f, "x", "y"); got != c.want {
			t.Errorf("%q: %q, want %q", c.f, got, c.want)
		}
	}
	if got := english("a|b"); got != "a|b" {
		t.Errorf("a bar: %q", got)
	}
}
