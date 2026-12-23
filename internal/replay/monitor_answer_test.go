package replay

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
)

// A History that gives a group's points back in time is refused, not
// evaluated.
func TestMonitorPointsOutOfOrder(t *testing.T) {
	for _, agg := range []string{"min", "max", "sum", "avg"} {
		r := monitor(t, agg+"(last_5m):max:m{*} by {host} > 100", map[string]any{"thresholds": th(100)})
		_, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, &outOfOrder{}), r, ddT0.Add(2*time.Hour), ddT0.Add(3*time.Hour), false, true)
		var not *notReplayed
		if !errors.As(err, &not) || !strings.Contains(not.why, "time order") {
			t.Errorf("%s: %v", agg, err)
		}
	}
}

// outOfOrder answers one series of host a, a point every step and then its
// first three again.
type outOfOrder struct{ ddPoints }

func (d *outOfOrder) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	var a, b []prom.Sample
	for t := start; t.Before(end); t = t.Add(step) {
		a = append(a, prom.Sample{T: t, V: 1})
		if len(b) < 3 {
			b = append(b, prom.Sample{T: t, V: 1000})
		}
	}
	return []prom.Series{{Labels: map[string]string{"host": "a"}, Samples: append(a, b...)}}, nil
}

// A window with a point and no minimum or maximum held has no value.
func TestMonitorWindowNoValue(t *testing.T) {
	w := window{agg: "max", vals: []prom.Sample{{T: ddT0, V: 1}}}
	if v, ok := w.value(0, 0); ok {
		t.Errorf("value %v", v)
	}
}
