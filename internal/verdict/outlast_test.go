package verdict

import (
	"testing"
	"time"
)

// A count read through a range query is held longer than it counts: the
// line says how long, and through what; any other, what it counts over.
func TestOutlastText(t *testing.T) {
	o := Outlast{For: 2 * time.Hour, Window: 61 * time.Minute, Query: 30 * time.Minute}
	if got, want := o.Text(), "Its for (2h) is as long as the 1h1m one event can hold its condition, read through a 30m range query, or longer: one event alone can never fire it; only events that keep coming for 2h will."; got != want {
		t.Errorf("%q", got)
	}
	if got, want := o.Proposed(), "As proposed, its for (2h) is as long as the 1h1m one event can hold its condition, read through a 30m range query, or longer: one event alone could never fire it; only events that keep coming for 2h would."; got != want {
		t.Errorf("%q", got)
	}
	o.Query = 0
	if got, want := o.Text(), "Its for (2h) is as long as the 1h1m its condition counts over, or longer: one event alone can never fire it; only events that keep coming for 2h will."; got != want {
		t.Errorf("%q", got)
	}
}
