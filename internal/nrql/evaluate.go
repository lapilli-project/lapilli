package nrql

import (
	"slices"
	"time"
)

// Window is one aggregation window of a signal that had data: when it
// starts, in seconds since 1970, and its value.
type Window struct {
	Start int64
	Value float64
}

// Incident is one New Relic would have had open: from when it opened until
// it closed, End zero while it is open. Lost marks one opened on loss of
// signal.
type Incident struct {
	Start, End time.Time
	Lost       bool
}

// evaluation is where one signal stands.
type evaluation struct {
	c *Condition
	// breaching is how many windows in a row breached, while none is open;
	// clean how many didn't, while one is, the first of them at recovery.
	breaching, clean int
	recovery         time.Time
	open, lost       *Incident
	// openFrom is the first window a new signal may open on.
	openFrom time.Time
	out      []Incident
}

// Evaluate works out the incidents one signal (one facet's values) would
// have had under c, from its windows that had data, in order, up to to.
// asked is where the data read starts: a signal whose first window is well
// after it is a new one, which the evaluation delay holds off.
//
// A window is evaluated once it is over and its delay, or timer, has
// passed; an incident opens then. It closes backdated to the start of the
// first window of its recovery, and never before it opened. A window with
// no data isn't evaluated: under NONE it starts the threshold duration
// over, and doesn't count towards closing.
func Evaluate(c *Condition, windows []Window, asked, to time.Time) []Incident {
	e := &evaluation{c: c}
	keep := c.keep()
	w := c.Window
	var prev Window
	var prevEnd time.Time
	for i, x := range windows {
		start := time.Unix(x.Start, 0).UTC()
		known := start.Add(w + c.lag())
		if known.After(to) {
			break
		}
		switch {
		case i == 0:
			if c.EvaluationDelay > 0 && start.Sub(asked) > keep {
				e.openFrom = start.Add(c.EvaluationDelay)
			}
		case start.After(prevEnd):
			gap := start.Sub(prevEnd)
			switch {
			case c.Expiration > 0 && gap > c.Expiration:
				e.lose(prevEnd.Add(c.Expiration))
			case c.Fill != FillNone && gap <= keep:
				// A gap is filled only once a later point came: what it
				// opens, it opens then.
				v := c.FillValue
				if c.Fill == FillLast {
					v = prev.Value
				}
				for s := prevEnd; s.Before(start); s = s.Add(w) {
					e.window(s, v, known)
				}
			default:
				e.breaching, e.clean = 0, 0
			}
			if gap > keep {
				e.breaching, e.clean = 0, 0
				if c.EvaluationDelay > 0 {
					e.openFrom = start.Add(c.EvaluationDelay)
				}
			}
		}
		e.window(start, x.Value, known)
		prev, prevEnd = x, start.Add(w)
	}
	// Silence to the end of what was read, from the last data there is.
	if c.Expiration > 0 && len(windows) > 0 {
		last := time.Unix(windows[len(windows)-1].Start, 0).UTC().Add(w)
		if at := last.Add(c.Expiration); !at.After(to) {
			e.lose(at)
		}
	}
	e.limit(to)
	for _, open := range []*Incident{e.open, e.lost} {
		if open != nil {
			e.out = append(e.out, *open)
		}
	}
	slices.SortStableFunc(e.out, func(a, b Incident) int { return a.Start.Compare(b.Start) })
	return e.out
}

// limit closes what has been open as long as the time limit allows, as of
// at.
func (e *evaluation) limit(at time.Time) {
	l := e.c.TimeLimit
	if l <= 0 {
		return
	}
	if e.open != nil && !at.Before(e.open.Start.Add(l)) {
		e.close(e.open.Start.Add(l))
	}
	if e.lost != nil && !at.Before(e.lost.Start.Add(l)) {
		e.found(e.lost.Start.Add(l))
	}
}

// close ends the open incident at end, never before it opened, and starts
// the evaluation over.
func (e *evaluation) close(end time.Time) {
	if end.Before(e.open.Start) {
		end = e.open.Start
	}
	e.open.End = end
	e.out = append(e.out, *e.open)
	e.open, e.breaching, e.clean = nil, 0, 0
}

// lose is the signal lost at at: what it had open closes, then an incident
// opens, as the condition says.
func (e *evaluation) lose(at time.Time) {
	e.limit(at)
	if e.open != nil && e.c.CloseOnExpiration {
		e.close(at)
	}
	if e.lost == nil && e.c.OpenOnExpiration && e.c.Priority == Critical {
		e.lost = &Incident{Start: at, Lost: true}
	}
	e.breaching, e.clean = 0, 0
}

// found ends an incident for loss of signal at at.
func (e *evaluation) found(at time.Time) {
	if e.lost == nil {
		return
	}
	if at.Before(e.lost.Start) {
		at = e.lost.Start
	}
	e.lost.End = at
	e.out = append(e.out, *e.lost)
	e.lost = nil
}

// window evaluates one window, from start, of value v, known at known.
func (e *evaluation) window(start time.Time, v float64, known time.Time) {
	e.limit(known)
	if e.lost != nil {
		e.found(start.Add(e.c.Window))
	}
	t := e.c.Term
	if t == nil || e.open == nil && start.Before(e.openFrom) {
		return
	}
	// The windows a threshold duration holds.
	n := max(int(t.Duration/e.c.Window), 1)
	breach := t.Breaches(v)
	if e.open == nil {
		if !breach {
			e.breaching = 0
			return
		}
		e.breaching++
		if t.AtLeastOnce || e.breaching >= n {
			e.open = &Incident{Start: known}
			e.breaching, e.clean = 0, 0
		}
		return
	}
	if breach {
		e.clean = 0
		return
	}
	if e.clean == 0 {
		e.recovery = start
	}
	if e.clean++; e.clean >= n {
		e.close(e.recovery)
	}
}
