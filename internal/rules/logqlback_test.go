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
		{"on", `sum by (a) (rate({app="a"}[1m])) / on (a) sum by (a) (rate({app="b"}[1m]))`, "doesn't read"},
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
