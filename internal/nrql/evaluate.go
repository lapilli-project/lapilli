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

// Evaluator works out the incidents one signal (one facet's values) would
// have had under a condition, from its windows that had data, given one at a
// time in order: a window is kept no longer than the next one is taken.
type Evaluator struct {
	c *Condition
	// asked is where the data read starts, to where the period ends.
	asked, to time.Time
	// prev is the last window evaluated, seen how many were; unknown is the
	// start of the first one not yet known at to, zero while all are.
	prev    Window
	seen    int
	unknown time.Time
	// breaching is how many windows in a row breached, while none is open;
	// clean how many didn't, while one is, the first of them at recovery.
	breaching, clean int
	recovery         time.Time
	open, lost       *Incident
	// openFrom is the first window a new signal may open on.
	openFrom time.Time
	out      []Incident
}

// NewEvaluator evaluates a signal under c up to to. asked is where the data
// read starts: a signal whose first window is well after it is a new one,
// which the evaluation delay holds off.
func NewEvaluator(c *Condition, asked, to time.Time) *Evaluator {
	return &Evaluator{c: c, asked: asked, to: to}
}

// Evaluate is an Evaluator given all of a signal's windows at once.
func Evaluate(c *Condition, windows []Window, asked, to time.Time) []Incident {
	e := NewEvaluator(c, asked, to)
	for _, x := range windows {
		e.Add(x)
	}
	return e.Done()
}

// Add takes the signal's next window.
//
// A window is evaluated once it is over and its delay, or timer, has
// passed; an incident opens then. It closes backdated to the start of the
// first window of its recovery, and never before it opened. A window with
// no data isn't evaluated: under NONE it starts the threshold duration
// over, and doesn't count towards closing.
func (e *Evaluator) Add(x Window) {
	if !e.unknown.IsZero() {
		return
	}
	c, w := e.c, e.c.Window
	keep := c.keep()
	start := time.Unix(x.Start, 0).UTC()
	known := start.Add(w + c.lag())
	if known.After(e.to) {
		e.unknown = start
		return
	}
	prevEnd := time.Unix(e.prev.Start, 0).UTC().Add(w)
	switch {
	case e.seen == 0:
		if c.EvaluationDelay > 0 && start.Sub(e.asked) > keep {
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
				v = e.prev.Value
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
	e.prev = x
	e.seen++
}

// Closed is how many incidents have closed so far.
func (e *Evaluator) Closed() int { return len(e.out) }

// Done are the signal's incidents, those open at to with no End.
func (e *Evaluator) Done() []Incident {
	c := e.c
	// Silence after the last window evaluated, until to, or until data came
	// back in one not yet known then.
	if c.Expiration > 0 && e.seen > 0 {
		last := time.Unix(e.prev.Start, 0).UTC().Add(c.Window)
		at := last.Add(c.Expiration)
		if !at.After(e.to) && (e.unknown.IsZero() || e.unknown.Sub(last) > c.Expiration) {
			e.lose(at)
		}
	}
	e.limit(e.to)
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
func (e *Evaluator) limit(at time.Time) {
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
func (e *Evaluator) close(end time.Time) {
	if end.Before(e.open.Start) {
		end = e.open.Start
	}
	e.open.End = end
	e.out = append(e.out, *e.open)
	e.open, e.breaching, e.clean = nil, 0, 0
}

// lose is the signal lost at at: what it had open closes, then an incident
// opens, as the condition says.
func (e *Evaluator) lose(at time.Time) {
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
func (e *Evaluator) found(at time.Time) {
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
func (e *Evaluator) window(start time.Time, v float64, known time.Time) {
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
