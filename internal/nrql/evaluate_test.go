package nrql

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// t0 is the start of the first window of a test's signal.
var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// signal writes one window a character, a minute each: "h" breaching (value
// 3), "l" not (1), "." no data.
func signal(s string) []Window {
	var out []Window
	for i, c := range s {
		if c == '.' {
			continue
		}
		v := 1.0
		if c == 'h' {
			v = 3
		}
		out = append(out, Window{t0.Add(time.Duration(i) * time.Minute).Unix(), v})
	}
	return out
}

// minutes shows incidents as minutes from t0: start-end, "-" while open,
// "!" for loss of signal.
func minutes(is []Incident) string {
	at := func(t time.Time) string { return fmt.Sprintf("%g", t.Sub(t0).Minutes()) }
	var out []string
	for _, i := range is {
		s := at(i.Start) + "-"
		if !i.End.IsZero() {
			s += at(i.End)
		}
		if i.Lost {
			s += "!"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// cond is a critical condition above 2 for 5 minutes, at a 1-minute window
// of event flow with a 3-minute delay, as the documentation's example of
// aggregation has it.
func cond(change func(*Condition)) *Condition {
	c := &Condition{Priority: Critical, Window: time.Minute, Method: EventFlow, Delay: 3 * time.Minute, Fill: FillNone,
		Term: &Term{Operator: "ABOVE", Threshold: 2, Duration: 5 * time.Minute}}
	if change != nil {
		change(c)
	}
	return c
}

func TestEvaluate(t *testing.T) {
	once := func(c *Condition) { c.Term.AtLeastOnce = true; c.Delay = 0 }
	noDelay := func(c *Condition) { c.Delay = 0 }
	for _, c := range []struct {
		name   string
		change func(*Condition)
		signal string
		to     int
		want   string
	}{
		// The fifth breaching window ends at minute 5, and is evaluated
		// three minutes later.
		{"event flow", nil, "hhhhhhhhhh", 60, "8-"},
		{"not long enough", nil, "hhhhlhhhhl", 60, ""},
		// "For at least" resets on a window that doesn't breach.
		{"five in a row", noDelay, "llhhhhhlllll", 60, "7-7"},
		// "At least once in 5 minutes" closes after five minutes without a
		// breach, backdated to the first of them.
		{"at least once", once, "llhllhlllllll", 60, "3-6"},
		// Opened at minute 8 (delay 3), recovery from minute 5: backdated
		// before the open, so clamped to it.
		{"close clamped", nil, "hhhhhlllll", 60, "8-8"},
		// The same with the recovery starting after the open: not clamped.
		{"close unclamped", nil, "hhhhhhhhhhlllll", 60, "8-10"},
		// Not closed before the whole recovery was evaluated.
		{"close not yet known", nil, "hhhhhhhhhhllll", 60, "8-"},
		{"recovery broken by a breach", noDelay, "hhhhhllllhlllll", 60, "5-10"},
		// Under NONE an empty window resets the duration, and doesn't count
		// towards closing.
		{"gap resets", noDelay, "hhhh.hhhhh", 60, "10-"},
		{"gap doesn't close", noDelay, "hhhhhll.lll", 60, "5-"},
		{"gap then closes", noDelay, "hhhhhll.lllll", 60, "5-8"},
		// STATIC fills only a gap a later point closed, with a value past
		// the threshold here; the incident opens when that point came.
		{"static fill", func(c *Condition) { c.Delay = 0; c.Fill, c.FillValue = FillStatic, 3 }, "hh...h", 60, "6-"},
		{"static fill trailing", func(c *Condition) { c.Delay = 0; c.Fill, c.FillValue = FillStatic, 3 }, "hh", 60, ""},
		{"static fill closes", func(c *Condition) { c.Delay = 0; c.Fill, c.FillValue = FillStatic, 1 }, "hhhhh.....l", 60, "5-5"},
		{"last value fill", func(c *Condition) { c.Delay = 0; c.Fill = FillLast }, "hh...l", 60, "6-"},
		{"not filled past keep", func(c *Condition) { c.Delay = 0; c.Fill = FillLast }, "hh" + strings.Repeat(".", 121) + "h", 300, ""},
		// Loss of signal, ten minutes: closes what is open, opens its own,
		// which the data coming back ends.
		{"loss closes and opens", func(c *Condition) {
			c.Delay, c.Expiration, c.OpenOnExpiration, c.CloseOnExpiration = 0, 10*time.Minute, true, true
		}, "hhhhh" + strings.Repeat(".", 20) + "l", 60, "5-15 15-26! 36-!"},
		{"loss to the end", func(c *Condition) { c.Delay, c.Expiration, c.OpenOnExpiration = 0, 10*time.Minute, true }, "hhhhh", 60, "5- 15-!"},
		{"loss not yet due", func(c *Condition) { c.Delay, c.Expiration, c.OpenOnExpiration = 0, 10*time.Minute, true }, "ll", 10, ""},
		{"loss on a warning", func(c *Condition) {
			c.Delay, c.Priority, c.Expiration, c.OpenOnExpiration, c.CloseOnExpiration = 0, Warning, 10*time.Minute, true, true
		}, "hhhhh", 60, "5-15"},
		{"loss alone", func(c *Condition) { c.Delay, c.Term, c.Expiration, c.OpenOnExpiration = 0, nil, 10*time.Minute, true }, "hhh", 60, "13-!"},
		// The time limit closes an incident, and the evaluation starts
		// over: still breaching, another opens after a whole duration,
		// counted from the window evaluated as the limit passed.
		{"time limit", func(c *Condition) { c.Delay, c.TimeLimit = 0, 20*time.Minute }, strings.Repeat("h", 40), 40, "5-25 29-"},
		// A signal that appears well after the data begins is new, and is
		// held off for the evaluation delay.
		{"new signal delay", func(c *Condition) { c.Delay, c.EvaluationDelay = 0, 10*time.Minute }, strings.Repeat(".", 200) + strings.Repeat("h", 20), 300, "215-"},
		{"not new", func(c *Condition) { c.Delay, c.EvaluationDelay = 0, 10*time.Minute }, strings.Repeat("h", 20), 300, "5-"},
		// Event timer: the timer past the window, not the delay.
		{"event timer", func(c *Condition) { c.Method, c.Delay, c.Timer = EventTimer, 3*time.Minute, time.Minute }, "hhhhh", 60, "6-"},
		{"beyond the end", nil, "hhhhhhh", 7, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Evaluate(cond(c.change), signal(c.signal), t0, t0.Add(time.Duration(c.to)*time.Minute))
			if minutes(got) != c.want {
				t.Errorf("%s: %q, want %q", c.signal, minutes(got), c.want)
			}
		})
	}
}

// Critical and warning are each their own incidents, both open at once when
// both are breached.
func TestEvaluateTwoTerms(t *testing.T) {
	ws := signal("hhhhhh")
	warn := cond(func(c *Condition) {
		c.Delay, c.Priority = 0, Warning
		c.Term = &Term{Operator: "ABOVE", Threshold: 1.5, Duration: 5 * time.Minute, AtLeastOnce: true}
	})
	crit := cond(func(c *Condition) { c.Delay = 0 })
	to := t0.Add(time.Hour)
	if a, b := minutes(Evaluate(crit, ws, t0, to)), minutes(Evaluate(warn, ws, t0, to)); a != "5-" || b != "1-" {
		t.Errorf("critical %q warning %q", a, b)
	}
}

func TestOperators(t *testing.T) {
	for _, c := range []struct {
		op   string
		want [3]bool // for 1, 2, 3 against 2
	}{
		{"ABOVE", [3]bool{false, false, true}},
		{"ABOVE_OR_EQUALS", [3]bool{false, true, true}},
		{"BELOW", [3]bool{true, false, false}},
		{"BELOW_OR_EQUALS", [3]bool{true, true, false}},
		{"EQUALS", [3]bool{false, true, false}},
		{"NOT_EQUALS", [3]bool{true, false, true}},
	} {
		term := Term{Operator: c.op, Threshold: 2}
		for i, v := range []float64{1, 2, 3} {
			if term.Breaches(v) != c.want[i] {
				t.Errorf("%s %g: %t", c.op, v, term.Breaches(v))
			}
		}
	}
}

// A signal whose loss falls before the period's end is lost though its data
// came back in a window not yet evaluated then: the loss was timed from the
// data before it.
func TestEvaluateLossNearTheEnd(t *testing.T) {
	c := cond(func(c *Condition) {
		c.Delay, c.Expiration, c.OpenOnExpiration = 2*time.Minute, 10*time.Minute, true
	})
	// Data at 00:00, and at 00:58, known at 01:01, past a period ending at
	// 01:00.
	for signalled, want := range map[string]string{
		"l" + strings.Repeat(".", 57) + "l": "11-!",
		"l":                                 "11-!",
		// Back before it was lost: not lost.
		strings.Repeat(".", 50) + "l" + strings.Repeat(".", 7) + "l": "",
	} {
		if got := minutes(Evaluate(c, signal(signalled), t0, t0.Add(time.Hour))); got != want {
			t.Errorf("%s: %q, want %q", signalled, got, want)
		}
	}
}
