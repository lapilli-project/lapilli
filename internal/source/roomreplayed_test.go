package source

import (
	"context"
	"regexp"
	"strconv"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// gated answers "high", a value that is 2 from 10:00 to 10:30 on the Tuesday
// and 0.1 otherwise, as it is, and "high > a unless quiet > b" with the
// steps it holds on, where quiet is 4.5 through those half hours.
type gated struct{}

var gatedExpr = regexp.MustCompile(`^high( > ([0-9.]+))?( unless quiet > ([0-9.]+))?$`)

func (gated) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	m := gatedExpr.FindStringSubmatch(expr)
	if m == nil {
		return nil, nil
	}
	tue := t0.Add(24 * time.Hour)
	s := prom.Series{Labels: map[string]string{"__name__": "high", "service": "checkout"}}
	for t := start; !t.After(end); t = t.Add(step) {
		in := !t.Before(tue.Add(10*time.Hour)) && t.Before(tue.Add(10*time.Hour+30*time.Minute))
		v, quiet := 0.1, 0.0
		if in {
			v, quiet = 2, 4.5
		}
		if m[2] != "" {
			if n, _ := strconv.ParseFloat(m[2], 64); !(v > n) {
				continue
			}
		}
		if m[4] != "" {
			if n, _ := strconv.ParseFloat(m[4], 64); quiet > n {
				continue
			}
		}
		s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{s}, nil
}

func roomOf(t *testing.T, rs []rules.Rule) verdict.Room {
	t.Helper()
	o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
		RefireWithin: time.Hour, UnknownLen: time.Hour}
	tue := t0.Add(24 * time.Hour)
	incs := []incident.Incident{{ID: "INC-12", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute),
		Labels: incident.Labels{"service": {"checkout"}}}}
	versions := []replay.Version{{Rules: rs}}
	_, fs := replay.Run(context.Background(), gated{}, versions, o.From, o.To, time.Minute, 2)
	rep := verdict.Judge(rs, fs, incs, o)
	rooms, done, err := Rooms(context.Background(), gated{}, versions, rep, o, time.Minute, 2)
	if !done || err != nil || len(rooms) != 1 {
		t.Fatalf("%v %v: %+v (fired %d)", done, err, rooms, len(fs))
	}
	return rooms[0]
}

// A number whose values can't be read is replayed a fifth stricter: a
// Grafana range's, and one on the right of unless.
func TestRoomsReplayedNumbers(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: r1
        title: HighErrorRate
        condition: C
        for: 5m
        noDataState: OK
        labels: {service: checkout}
        data:
          - {refId: A, datasourceUid: prom, model: {expr: high, instant: true}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: A, conditions: [{evaluator: {type: within_range, params: [1.7, 3]}}]}}
`))
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%+v %v", rs, err)
	}
	rm := roomOf(t, rs)
	if rm.ByFor == nil || len(rm.ByNumber) != 2 {
		t.Fatalf("%+v %+v", rm, rm.ByNumber)
	}
	// "> 1.7" a fifth stricter is 2: the value of 2 isn't above it. "< 3" a
	// fifth stricter is 2.4: it still is below it.
	a, b := rm.ByNumber[0], rm.ByNumber[1]
	if !a.Replayed || a.Op != ">" || a.Bound != 1.7 || a.Next != 2 || a.NextCaught || a.Reached != 0 || a.Most != 0 || !a.Little() || a.None() || a.NextMissed() {
		t.Errorf("lower end: %+v", a)
	}
	if !b.Replayed || b.Op != "<" || b.Bound != 3 || b.Next != 2.4 || !b.NextCaught || b.Little() {
		t.Errorf("upper end: %+v", b)
	}
	if !rm.Little {
		t.Errorf("little room not judged: %+v", rm)
	}
}

func TestRoomsReplayedUnless(t *testing.T) {
	rm := roomOf(t, []rules.Rule{{Name: "Muted", Expr: "high > 0.9 unless quiet > 5", For: 5 * time.Minute}})
	if len(rm.ByNumber) != 2 {
		t.Fatalf("%+v", rm.ByNumber)
	}
	// The value's number is read, as it was; the one on the right of unless is
	// replayed: 4 mutes what 5 didn't.
	read, un := rm.ByNumber[0], rm.ByNumber[1]
	if read.Replayed || read.Unless || read.Most == 0 {
		t.Errorf("read: %+v", read)
	}
	if !un.Replayed || !un.Unless || un.Op != ">" || un.Bound != 5 || un.Next != 4 || un.NextCaught || un.Compared() != "unless quiet > 5" || !un.Little() {
		t.Errorf("unless: %+v", un)
	}
	if rm.Labels["service"] != "checkout" {
		t.Errorf("labels: %+v", rm.Labels)
	}
}
