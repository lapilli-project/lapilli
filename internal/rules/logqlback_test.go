package rules

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// A range moved back reads where the ruler's query at t-o does: every range
// of the expression gets the offset, and an offset it has gets o more, in
// whichever way LogQL writes a range (states.md, section 12).
func TestLogQLBack(t *testing.T) {
	o := 4321 * time.Millisecond
	for _, c := range []struct {
		name, in, want string
		offsets        []time.Duration // of the result, in order
	}{
		{"one range", `sum(rate({app="a"}[5m]))`, `sum(rate({app="a"}[5m] offset 4321ms))`, []time.Duration{o}},
		{"an offset it has", `count_over_time({app="a"}[1m] offset 1h)`, `count_over_time({app="a"}[1m] offset 3604321ms)`, []time.Duration{time.Hour + o}},
		{"an offset of milliseconds", `count_over_time({app="a"}[1m] offset 250ms)`, `count_over_time({app="a"}[1m] offset 4571ms)`, []time.Duration{250*time.Millisecond + o}},
		{"unwrap", `avg_over_time({app="a"} | logfmt | unwrap latency [5m])`, `avg_over_time({app="a"} | logfmt | unwrap latency [5m] offset 4321ms)`, []time.Duration{o}},
		{"unwrap with an offset and a filter", `sum_over_time({app="a"} | logfmt | unwrap bytes(size) | size > 1 [5m] offset 30s)`, `sum_over_time({app="a"} | logfmt | unwrap bytes(size) | size > 1 [5m] offset 34321ms)`, []time.Duration{30*time.Second + o}},
		{"a pipeline", `rate({app="a"} |= "error" | json [10m])`, `rate({app="a"} |= "error" | json [10m] offset 4321ms)`, []time.Duration{o}},
		{"a binary operation, each side's range", `sum(rate({app="a"}[5m])) / sum(rate({app="b"}[1h] offset 10m))`,
			`sum(rate({app="a"}[5m] offset 4321ms)) / sum(rate({app="b"}[1h] offset 604321ms))`, []time.Duration{o, 10*time.Minute + o}},
		{"a number beside a range", `sum(rate({app="a"}[5m])) > 0.5`, `sum(rate({app="a"}[5m] offset 4321ms)) > 0.5`, []time.Duration{o}},
		{"absent_over_time", `absent_over_time({app="a"}[5m])`, `absent_over_time({app="a"}[5m] offset 4321ms)`, []time.Duration{o}},
		{"vector, which no time moves", `vector(1)`, `vector(1)`, nil},
		{"a vector beside a range", `sum(count_over_time({app="a"}[1m])) or vector(0)`, `sum(count_over_time({app="a"}[1m] offset 4321ms)) or vector(0)`, []time.Duration{o}},
		{"label_replace", `label_replace(sum by (a) (rate({app="a"}[5m])), "x", "$1", "a", "(.*)")`, `label_replace(sum by (a) (rate({app="a"}[5m] offset 4321ms)), "x", "$1", "a", "(.*)")`, []time.Duration{o}},
		{"a string with a range in it", `count_over_time({app="a"} |= "[5m] offset 1h" [1m])`, `count_over_time({app="a"} |= "[5m] offset 1h" [1m] offset 4321ms)`, []time.Duration{o}},
		{"a selector with a bracket and a brace", `count_over_time({app="a", pod=~"x[0-9]{2}"}[1m])`, `count_over_time({app="a", pod=~"x[0-9]{2}"}[1m] offset 4321ms)`, []time.Duration{o}},
		{"a comment", "count_over_time({app=\"a\"}[1m]) # [5m]\n > 1", "count_over_time({app=\"a\"}[1m] offset 4321ms) # [5m]\n > 1", []time.Duration{o}},
		{"on", `sum by (a) (rate({app="a"}[1m])) / on (a) sum by (a) (rate({app="b"}[1m]))`, `sum by (a) (rate({app="a"}[1m] offset 4321ms)) / on (a) sum by (a) (rate({app="b"}[1m] offset 4321ms))`, []time.Duration{o, o}},
		{"ignoring and group_left", `sum by (a) (rate({app="a"}[1m])) / ignoring (b) group_left (c) sum by (a) (rate({app="b"}[1m] offset 1m))`, `sum by (a) (rate({app="a"}[1m] offset 4321ms)) / ignoring (b) group_left (c) sum by (a) (rate({app="b"}[1m] offset 64321ms))`, []time.Duration{o, time.Minute + o}},
		{"bool on group_right", `sum by (a) (rate({app="a"}[1m])) > bool on (a) group_right sum by (a) (rate({app="b"}[1m]))`, `sum by (a) (rate({app="a"}[1m] offset 4321ms)) > bool on (a) group_right sum by (a) (rate({app="b"}[1m] offset 4321ms))`, []time.Duration{o, o}},
		{"a parenthesised selector", `count_over_time(({app="a"} |= "x")[1m])`, `count_over_time(({app="a"} |= "x")[1m] offset 4321ms)`, []time.Duration{o}},
		{"a parenthesised selector with an offset and an unwrap", `sum_over_time(({app="a"} | logfmt | unwrap n)[1m] offset 1m)`, `sum_over_time(({app="a"} | logfmt | unwrap n)[1m] offset 64321ms)`, []time.Duration{time.Minute + o}},
		{"space before offset", `count_over_time({app="a"}[1m]   offset   1m)`, `count_over_time({app="a"}[1m] offset 64321ms)`, []time.Duration{time.Minute + o}},
	} {
		got, why := LogQLBack(c.in, o)
		if why != "" || got != c.want {
			t.Errorf("%s: %q, %q; want %q", c.name, got, why, c.want)
			continue
		}
		if offs := rangeOffsets(got); !slices.Equal(offs, c.offsets) && (len(offs) != 0 || len(c.offsets) != 0) {
			t.Errorf("%s: offsets %v, want %v", c.name, offs, c.offsets)
		}
		// A number of ranges not changed, and each moved by o.
		before := rangeOffsets(c.in)
		after := rangeOffsets(got)
		if len(before) != len(after) {
			t.Errorf("%s: %d ranges, then %d", c.name, len(before), len(after))
			continue
		}
		for i := range before {
			if after[i] != before[i]+o {
				t.Errorf("%s: range %d at %v, want %v", c.name, i, after[i], before[i]+o)
			}
		}
	}
}

// What the rewrite doesn't know is refused, with its reason, and left as it
// was: it is then asked as before.
func TestLogQLBackRefuses(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"a log query", `{app="a"} |= "x"`, "doesn't read"},
		{"a range of a Go duration", `rate({app="a"}[1m1.5s])`, "doesn't read"},
		{"an offset of a Go duration", `rate({app="a"}[1m] offset 1.5s)`, "written other than as a duration"},
		{"on with a label it doesn't read", `sum by (a) (rate({app="a"}[1m])) / on (by) sum by (a) (rate({app="b"}[1m]))`, "doesn't read"},
		{"a parenthesised range with a pipeline after it", `rate(({app="a"})[1m] | json)`, "doesn't read"},
		{"a // comment", `rate({app="a"}[1m]) // x`, "doesn't read"},
		{"an offset past what is kept", `rate({app="a"}[1m] offset 876000h)`, "past"},
		{"not whole milliseconds", `rate({app="a"}[1m] offset 1ns)`, "written other than as a duration"},
	} {
		got, why := LogQLBack(c.in, 5*time.Second)
		if why == "" || !strings.Contains(why, c.want) || got != c.in {
			t.Errorf("%s: %q, %q; want a refusal saying %q", c.name, got, why, c.want)
		}
	}
	for _, o := range []time.Duration{0, -time.Second, 1500 * time.Microsecond, maxBack + time.Millisecond} {
		if got, why := LogQLBack(`rate({app="a"}[1m])`, o); why == "" || got != `rate({app="a"}[1m])` {
			t.Errorf("offset %v: %q, %q", o, got, why)
		}
	}
	if why := LogQLBackable(`rate({app="a"}[1m])`); why != "" {
		t.Errorf("backable: %q", why)
	}
	if why := LogQLBackable(`{app="a"}`); why == "" {
		t.Error("a log query is backable")
	}
}

// Where Loki's offset can't say the move (a step or a lag that isn't whole
// milliseconds), the group is asked at its place to the second, as one whose
// expression can't be moved; and every version of a rule with it.
func TestAskedPhaseWhereTheMoveCantBeSaid(t *testing.T) {
	place := 20*time.Second + 123*time.Millisecond
	r := Rule{Name: "L", Expr: `count_over_time({app="a"}[30s]) > 0`, Logs: LokiRuler, Group: "g", Interval: time.Minute, Phase: place}
	if got := r.AskedPhase(time.Minute); got != place {
		t.Errorf("a step of a minute: %v, want the place", got)
	}
	if got := r.AskedPhase(1500 * time.Microsecond); got != 20*time.Second {
		t.Errorf("a step of 1.5ms: %v, want the second", got)
	}
	lagged := r
	lagged.QueryOffset = 1500 * time.Microsecond
	if why := lagged.CannotBack(); why == "" {
		t.Error("a lag of 1.5ms can be moved back")
	}
	if got := lagged.AskedPhase(time.Minute); got != 20*time.Second {
		t.Errorf("a lag of 1.5ms: %v, want the second", got)
	}
	at := r
	at.AtSecond = true
	if got := at.AskedPhase(time.Minute); got != 20*time.Second {
		t.Errorf("a version beside one that can't be moved: %v, want the second", got)
	}
	// A rule placed to the second, or not a Loki's, is as placed.
	whole := r
	whole.Phase = 20 * time.Second
	if got := whole.AskedPhase(1500 * time.Microsecond); got != 20*time.Second {
		t.Errorf("placed to the second: %v", got)
	}
	prom := r
	prom.Logs = ""
	if got := prom.AskedPhase(1500 * time.Microsecond); got != place {
		t.Errorf("a Prometheus rule: %v, want the place", got)
	}
}

// The versions of a rule are one place's: where one can't be moved back, a
// version that could is asked at the second too, and the other rules of the
// group, and a rule of the same name in another group, are not.
func TestOnePlace(t *testing.T) {
	place := 20*time.Second + 123*time.Millisecond
	mk := func(group, name, expr string) Rule {
		return Rule{Name: name, Expr: expr, Logs: LokiRuler, Group: group, Namespace: "ns", Interval: time.Minute, Phase: place}
	}
	ok := mk("g", "A", `count_over_time({app="a"}[30s]) > 0`)
	stuck := mk("g", "A", `rate({app="a"}[1m] offset 1.5s) > 0`)
	other := mk("g", "B", `count_over_time({app="a"}[30s]) > 1`)
	elsewhere := mk("h", "A", `count_over_time({app="a"}[30s]) > 0`)
	one := NewOnePlace([]Rule{ok, other, elsewhere}, []Rule{stuck, other})
	if got, why := one.Of(ok); !got.AtSecond || why == "" {
		t.Errorf("a version beside one that can't be moved: %v, %q", got.AtSecond, why)
	}
	if got, _ := one.Of(other); got.AtSecond {
		t.Error("another rule of the group is moved with it")
	}
	if got, _ := one.Of(elsewhere); got.AtSecond {
		t.Error("a rule of another group is moved with it")
	}
	if one := NewOnePlace([]Rule{ok}, []Rule{other}); len(one) != 0 {
		t.Errorf("rules that can all be moved: %v", one)
	}
}

// Versions of a rule are the same rule when an edit changes its labels: the
// comparisons pair them by name, so one that can't be moved back puts the
// others at the second too.
func TestOnePlaceAcrossAnEditOfLabels(t *testing.T) {
	place := 20*time.Second + 123*time.Millisecond
	mk := func(expr string, labels map[string]string) Rule {
		return Rule{Name: "A", Expr: expr, Logs: LokiRuler, Group: "g", Namespace: "ns", Interval: time.Minute, Phase: place, Labels: labels}
	}
	before := []Rule{mk(`count_over_time({app="a"}[30s]) > 0`, map[string]string{"severity": "page"})}
	after := []Rule{mk(`rate({app="a"}[1m] offset 1.5s) > 0`, map[string]string{"severity": "warn"})}
	Replaying{Unplaced: &Unplaced{}}.AskInOnePlace(before, after)
	for i, rs := range [][]Rule{before, after} {
		if got := rs[0].AskedPhase(time.Minute); got != 20*time.Second {
			t.Errorf("version %d is asked at %v, want the second", i, got)
		}
	}
}

// A rule whose own expression can't be moved back, placed by Apply from a
// ruler, is said to be asked at the second, as a rule file's is.
func TestAskInOnePlaceSaysAnOwnExpression(t *testing.T) {
	r := Rule{Name: "A", Expr: `rate({app="a"}[1m] offset 1.5s) > 0`, Logs: LokiRuler, Group: "g", Namespace: "ns", Interval: time.Minute, Phase: 20*time.Second + 123*time.Millisecond}
	u := &Unplaced{}
	Replaying{Unplaced: u}.AskInOnePlace([]Rule{r})
	said := strings.Join(u.Said("Loki"), "\n")
	if !strings.Contains(said, `"g"`) || !strings.Contains(said, "placed to the second only") {
		t.Errorf("said %q", said)
	}
}

// An expression past what is read isn't kept in the caches, whose keys stay
// small.
func TestLogQLBackKeepsNoLongExpression(t *testing.T) {
	long := `count_over_time({app="a"}[1m]) > 0` + strings.Repeat(" ", maxExpr)
	count := func() (n int) {
		backable.Range(func(any, any) bool { n++; return true })
		moves.Range(func(any, any) bool { n++; return true })
		return n
	}
	before := count()
	if _, why := LogQLBack(long, time.Second); why == "" {
		t.Error("an expression past what is read is moved")
	}
	if why := LogQLBackable(long); why == "" {
		t.Error("an expression past what is read is backable")
	}
	if got := count(); got != before {
		t.Errorf("%d entries kept for a long expression", got-before)
	}
}
