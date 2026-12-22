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
		// three minutes later: the incident is dated by its data, as New
		// Relic dates one, at minute 5.
		{"event flow", nil, "hhhhhhhhhh", 60, "5-"},
		// Under event flow a window is evaluated once a point at or past its
		// end plus the delay came: the fifth window waits for one that never
		// comes.
		{"no later point", nil, "hhhhh", 60, ""},
		{"not long enough", nil, "hhhhlhhhhl", 60, ""},
		// "For at least" resets on a window that doesn't breach.
		{"five in a row", noDelay, "llhhhhhllllll", 60, "7-7"},
		// "At least once in 5 minutes" opens at the start of the window that
		// breached, and closes after five minutes without a breach,
		// backdated to the first of them.
		{"at least once", once, "llhllhlllllll", 60, "2-6"},
		{"at least once, delayed", func(c *Condition) { c.Term.AtLeastOnce = true }, "llhllhlllllllll", 60, "2-6"},
		// Opened at minute 5, its recovery from minute 5 on: an incident
		// closed where it opened.
		{"opens and closes at once", nil, "hhhhhlllllllll", 60, "5-5"},
		{"closes later", nil, "hhhhhhhhhhlllllllll", 60, "5-10"},
		// Not closed before the whole recovery was evaluated: its last
		// windows have no later point, or none by the period's end.
		{"recovery with no later point", nil, "hhhhhhhhhhlllll", 60, "5-"},
		{"close not yet known", nil, "hhhhhhhhhhlllllllll", 16, "5-"},
		{"recovery broken by a breach", noDelay, "hhhhhllllhllllll", 60, "5-10"},
		// Under NONE an empty window resets the duration, and doesn't count
		// towards closing.
		{"gap resets", noDelay, "hhhh.hhhhhh", 60, "10-"},
		{"gap doesn't close", noDelay, "hhhhhll.lll", 60, "5-"},
		{"gap then closes", noDelay, "hhhhhll.llllll", 60, "5-8"},
		// STATIC fills only a gap a later point closed, with a value past
		// the threshold here, as the window after the gap is evaluated; the
		// windows filled are dated as any.
		{"static fill", func(c *Condition) { c.Delay = 0; c.Fill, c.FillValue = FillStatic, 3 }, "hh...hh", 60, "5-"},
		{"static fill, the window after not evaluated", func(c *Condition) { c.Delay = 0; c.Fill, c.FillValue = FillStatic, 3 }, "hh...h", 60, ""},
		{"static fill trailing", func(c *Condition) { c.Delay = 0; c.Fill, c.FillValue = FillStatic, 3 }, "hh", 60, ""},
		{"static fill closes", func(c *Condition) { c.Delay = 0; c.Fill, c.FillValue = FillStatic, 1 }, "hhhhh.....ll", 60, "5-5"},
		{"last value fill", func(c *Condition) { c.Delay = 0; c.Fill = FillLast }, "hh...ll", 60, "5-"},
		{"not filled past keep", func(c *Condition) { c.Delay = 0; c.Fill = FillLast }, "hh" + strings.Repeat(".", 121) + "h", 300, ""},
		// Loss of signal, ten minutes: closes what is open, opens its own,
		// which the data coming back ends.
		{"loss closes and opens", func(c *Condition) {
			c.Delay, c.Expiration, c.OpenOnExpiration, c.CloseOnExpiration = 0, 10*time.Minute, true, true
		}, "hhhhh" + strings.Repeat(".", 20) + "l", 60, "5-15 15-26! 36-!"},
		{"loss to the end", func(c *Condition) { c.Delay, c.Expiration, c.OpenOnExpiration = 0, 10*time.Minute, true }, "hhhhhh", 60, "5- 16-!"},
		{"loss not yet due", func(c *Condition) { c.Delay, c.Expiration, c.OpenOnExpiration = 0, 10*time.Minute, true }, "ll", 10, ""},
		{"loss on a warning", func(c *Condition) {
			c.Delay, c.Priority, c.Expiration, c.OpenOnExpiration, c.CloseOnExpiration = 0, Warning, 10*time.Minute, true, true
		}, "hhhhhh", 60, "5-16"},
		// A delay longer than the gap holds the windows before it: they are
		// evaluated before the loss, not after, where they would open an
		// incident again.
		{"loss after windows held", func(c *Condition) {
			c.Delay, c.Expiration, c.OpenOnExpiration, c.CloseOnExpiration = 5*time.Minute, time.Minute, true, true
			c.Term.Duration = 2 * time.Minute
		}, "hhh..." + strings.Repeat("l", 10), 60, "2-4 4-7! 17-!"},
		{"loss alone", func(c *Condition) { c.Delay, c.Term, c.Expiration, c.OpenOnExpiration = 0, nil, 10*time.Minute, true }, "hhh", 60, "13-!"},
		// The time limit closes an incident, and the evaluation starts
		// over: still breaching, another opens after a whole duration,
		// counted from the first window at or after the limit.
		{"time limit", func(c *Condition) { c.Delay, c.TimeLimit = 0, 20*time.Minute }, strings.Repeat("h", 40), 40, "5-25 30-"},
		{"time limit, delayed", func(c *Condition) { c.TimeLimit = 20 * time.Minute }, strings.Repeat("h", 40), 40, "5-25 30-"},
		// A signal that appears well after the data begins is new, and is
		// held off for the evaluation delay.
		{"new signal delay", func(c *Condition) { c.Delay, c.EvaluationDelay = 0, 10*time.Minute }, strings.Repeat(".", 200) + strings.Repeat("h", 20), 300, "215-"},
		{"not new", func(c *Condition) { c.Delay, c.EvaluationDelay = 0, 10*time.Minute }, strings.Repeat("h", 20), 300, "5-"},
		// Event timer: the window is evaluated the timer past it, not the
		// delay, and dated by its data all the same.
		{"event timer", func(c *Condition) { c.Method, c.Delay, c.Timer = EventTimer, 3*time.Minute, time.Minute }, "hhhhh", 60, "5-"},
		{"event timer, not yet", func(c *Condition) { c.Method, c.Delay, c.Timer = EventTimer, 3*time.Minute, time.Minute }, "hhhhh", 5, ""},
		// Evaluated past the period's end: not opened in it.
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
	if a, b := minutes(Evaluate(crit, ws, t0, to)), minutes(Evaluate(warn, ws, t0, to)); a != "5-" || b != "0-" {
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

// What a free account's New Relic opened and closed on 2026-12-22, for
// conditions of event flow with a 2-minute delay, on the data they read:
// the replay opens and closes each as New Relic did, to the minute, and
// leaves open what New Relic left open when the data stopped.
func TestEvaluateAsAnAccount(t *testing.T) {
	// windows are a signal's windows of w, from t0, up to minute n, of the
	// value at gives each window's first minute, where it has data.
	windows := func(n int, w time.Duration, at func(m int) (float64, bool)) []Window {
		var out []Window
		for m := 0; m < n; m += int(w / time.Minute) {
			if v, ok := at(m); ok {
				out = append(out, Window{t0.Add(time.Duration(m) * time.Minute).Unix(), v})
			}
		}
		return out
	}
	spikes := func(m int) (float64, bool) {
		if m == 3 || m >= 10 && m < 14 {
			return 80, true
		}
		return 10, true
	}
	twoMinutes := map[int]float64{2: 45, 10: 80, 12: 80}
	above := func(th float64, d time.Duration, once bool) *Term {
		return &Term{Operator: "ABOVE", Threshold: th, Duration: d, AtLeastOnce: once}
	}
	for _, c := range []struct {
		name string
		c    Condition
		ws   []Window
		want string
	}{
		{"at least once in 3 minutes", Condition{Window: time.Minute, Term: above(50, 3*time.Minute, true)}, windows(20, time.Minute, spikes), "3-4 10-14"},
		{"for at least 4 minutes of 2-minute windows", Condition{Window: 2 * time.Minute, Term: above(50, 4*time.Minute, false)},
			windows(20, 2*time.Minute, func(m int) (float64, bool) { return max(twoMinutes[m], 10), true }), "14-"},
		{"at least once in 4 minutes of 2-minute windows", Condition{Window: 2 * time.Minute, Term: above(50, 4*time.Minute, true)},
			windows(20, 2*time.Minute, func(m int) (float64, bool) { return max(twoMinutes[m], 10), true }), "10-"},
		{"STATIC fill", Condition{Window: time.Minute, Fill: FillStatic, FillValue: 10, Term: above(5, 3*time.Minute, false)},
			windows(20, time.Minute, func(m int) (float64, bool) { v, _ := spikes(m); return 6, v == 80 }), "6-"},
		{"LAST_VALUE fill", Condition{Window: time.Minute, Fill: FillLast, Term: above(50, 3*time.Minute, false)},
			windows(20, time.Minute, func(m int) (float64, bool) { v, _ := spikes(m); return v, v == 80 }), "6-"},
		{"the time limit", Condition{Window: time.Minute, TimeLimit: 10 * time.Minute, Term: above(50, 2*time.Minute, false)},
			windows(70, time.Minute, func(m int) (float64, bool) {
				if m >= 15 && m < 41 {
					return 90, true
				}
				return 10, true
			}), "17-27 29-39 41-41"},
	} {
		c.c.Priority, c.c.Method, c.c.Delay = Critical, EventFlow, 2*time.Minute
		if got := minutes(Evaluate(&c.c, c.ws, t0, t0.Add(2*time.Hour))); got != c.want {
			t.Errorf("%s: %q, as New Relic %q", c.name, got, c.want)
		}
	}
}
