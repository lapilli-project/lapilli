package nrql

import "time"

// The priorities of a condition's terms.
const (
	Critical = "critical"
	Warning  = "warning"
)

// The aggregation methods.
const (
	EventFlow  = "EVENT_FLOW"
	EventTimer = "EVENT_TIMER"
	Cadence    = "CADENCE"
)

// The ways an empty window is filled.
const (
	FillNone   = "NONE"
	FillStatic = "STATIC"
	FillLast   = "LAST_VALUE"
)

// The operators, as NerdGraph names them.
var Operators = []string{"ABOVE", "ABOVE_OR_EQUALS", "BELOW", "BELOW_OR_EQUALS", "EQUALS", "NOT_EQUALS"}

// Condition is one priority of a NRQL condition: what decides when its
// incidents open and close. A condition with both a critical and a warning
// term is two of them.
type Condition struct {
	// ID is the condition's, "" for one a plan hasn't created yet.
	ID       string
	Priority string // Critical or Warning
	Query    *Query
	// Window is the aggregation window; Method how it is aggregated; Delay,
	// the wait past a window's end (event flow, cadence), and Timer, past
	// its last point (event timer).
	Window       time.Duration
	Method       string
	Delay, Timer time.Duration
	Fill         string
	FillValue    float64
	// EvaluationDelay keeps a new signal from opening for that long.
	EvaluationDelay time.Duration
	// Expiration is the loss-of-signal duration, 0 for none.
	Expiration                          time.Duration
	OpenOnExpiration, CloseOnExpiration bool
	// TimeLimit closes an incident still open that long after it opened.
	TimeLimit time.Duration
	// Term is the threshold of this priority, nil for a critical condition
	// that opens on loss of signal alone.
	Term *Term
}

// Term is one threshold.
type Term struct {
	Operator  string
	Threshold float64
	// Duration is the threshold duration: with AtLeastOnce, a single
	// breaching window opens and Duration is only how long it takes to
	// close.
	Duration    time.Duration
	AtLeastOnce bool
}

// Breaches reports whether a window's value is past the threshold.
func (t Term) Breaches(v float64) bool {
	switch t.Operator {
	case "ABOVE":
		return v > t.Threshold
	case "ABOVE_OR_EQUALS":
		return v >= t.Threshold
	case "BELOW":
		return v < t.Threshold
	case "BELOW_OR_EQUALS":
		return v <= t.Threshold
	case "EQUALS":
		return v == t.Threshold
	case "NOT_EQUALS":
		return v != t.Threshold
	}
	return false
}

// lag is how long past a window's end it is evaluated.
func (c *Condition) lag() time.Duration {
	if c.Method == EventTimer {
		return c.Timer
	}
	return c.Delay
}

// keep is how long a signal is remembered without data: two hours, or the
// threshold duration if longer.
func (c *Condition) keep() time.Duration {
	if c.Term != nil {
		return max(2*time.Hour, c.Term.Duration)
	}
	return 2 * time.Hour
}

// Lookback is how far back before a period a replay reads: as far as the
// condition can look, and one window more.
func (c *Condition) Lookback() time.Duration {
	return max(c.keep(), c.Expiration) + c.Window
}
