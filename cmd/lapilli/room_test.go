package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// roomHistory answers a value's name with its value each step, and "name > n"
// with the steps it held: "load" is 9 from 3h to 2h before t0; "edge" 5.1
// from 9h to 8h50m before it; anything else 0.
type roomHistory struct{}

func (roomHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	f := strings.Fields(expr)
	value := func(t time.Time) float64 {
		ago := t0.Sub(t)
		switch {
		case f[0] == "load" && ago <= 3*time.Hour && ago > 2*time.Hour:
			return 9
		case f[0] == "edge" && ago <= 9*time.Hour && ago > 9*time.Hour-10*time.Minute:
			return 5.1
		}
		return 0
	}
	s := prom.Series{Labels: map[string]string{"__name__": f[0], "service": "checkout"}}
	for t := start; !t.After(end); t = t.Add(step) {
		v := value(t)
		if len(f) == 3 {
			n, _ := strconv.ParseFloat(f[2], 64)
			if !(rules.Bound{Op: f[1], Value: n}).Holds(v) {
				continue
			}
		}
		s.Samples = append(s.Samples, prom.Sample{T: t.UTC(), V: v})
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{s}, nil
}

// --room says how much room each catch had, after near misses: the
// incidents caught barely in a table, every room in the JSON.
func TestVerdictRoom(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return roomHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesFile := write(t, "rules.yaml", `groups:
  - name: shop
    rules:
      - alert: HeavyLoad
        expr: load > 5
        for: 5m
      - alert: EdgeCase
        expr: edge > 5
        for: 5m
`)
	at := func(d time.Duration) string { return t0.Add(d).Format(time.RFC3339) }
	incidents := write(t, "incidents.yaml", fmt.Sprintf(`incidents:
  - id: INC-7
    start: %s
    end: %s
    labels: {service: checkout}
  - id: INC-8
    start: %s
    end: %s
    labels: {service: checkout}
`, at(-3*time.Hour), at(-2*time.Hour), at(-9*time.Hour), at(-8*time.Hour)))
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rulesFile, "--incidents", incidents}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	// Without --room, no room is looked at.
	code, out, errs := lapilli()
	if code != 0 || strings.Contains(out, "room") || strings.Contains(out, "Room") {
		t.Errorf("without --room: exit %d\n%s\n%s", code, out, errs)
	}

	code, out, errs = lapilli("--room")
	want := `
Caught barely: each rule that caught these would have missed them with its "for" one step longer (5m, 10m, 15m, 30m, 1h, 2h) or a number a fifth stricter.
INCIDENT  RULE      HELD          ROOM
INC-8     EdgeCase  reached 5.1   > 5 → 5 at most
INC-8     EdgeCase  10m from +0s  for 5m → 9m at most
Looked at the room in the catches of 2 incidents: 1 caught barely, 1 with room, or also caught by a rule that wasn't looked at.
`
	if code != 0 || !strings.Contains(out, want) {
		t.Errorf("--room: exit %d, no\n%s\nin\n%s\n%s", code, want, out, errs)
	}

	// JSON: every room looked at, and no cut.
	code, out, errs = lapilli("--room", "--json")
	var rep struct {
		Rooms []struct {
			Incident string `json:"incident"`
			Rule     string
			ForNS    int64 `json:"for_ns"`
			ByFor    *struct {
				LongestNS int64 `json:"longest_ns"`
				HeldNS    int64 `json:"held_ns"`
			} `json:"by_for"`
			ByNumber []struct {
				Op      string
				Bound   float64
				Reached float64
				Most    float64
			} `json:"by_number"`
			Little bool
		}
		RoomsCut bool `json:"rooms_cut"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s\n%s", code, err, out, errs)
	}
	if len(rep.Rooms) != 2 || rep.RoomsCut {
		t.Fatalf("rooms: %+v\n%s", rep, out)
	}
	h, e := rep.Rooms[0], rep.Rooms[1]
	if h.Incident != "INC-7" || h.Rule != "HeavyLoad" || h.ForNS != int64(5*time.Minute) || h.ByFor == nil || h.ByFor.LongestNS != int64(59*time.Minute) ||
		len(h.ByNumber) != 1 || h.ByNumber[0].Most != 8.9 || h.ByNumber[0].Reached != 9 || h.Little {
		t.Errorf("HeavyLoad: %+v %+v", h, h.ByFor)
	}
	if e.Incident != "INC-8" || e.Rule != "EdgeCase" || e.ByFor == nil || e.ByFor.LongestNS != int64(9*time.Minute) || len(e.ByNumber) != 1 || e.ByNumber[0].Most != 5 || !e.Little {
		t.Errorf("EdgeCase: %+v %+v", e, e.ByFor)
	}

	// Redacted, the incidents, rules and labels are hidden.
	if code, out, errs = lapilli("--room", "--redact"); code != 0 || strings.Contains(out, "EdgeCase") || strings.Contains(out, "INC-8") || !strings.Contains(out, "Caught barely") {
		t.Errorf("--redact: exit %d\n%s\n%s", code, out, errs)
	}

	// One incident: the room of each rule that caught it, little room marked.
	code, out, errs = lapilli("--room", "--incident", "INC-8")
	for _, w := range []string{"caught by\n  EdgeCase", "Caught barely: every rule that caught it has little room.", "Room in the catch:", "for 5m → 9m at most (little room)", "> 5 → 5 at most (little room)"} {
		if code != 0 || !strings.Contains(out, w) {
			t.Errorf("--incident --room: exit %d, no %q in\n%s\n%s", code, w, out, errs)
		}
	}
	code, out, errs = lapilli("--room", "--incident", "INC-7", "--json")
	var view struct {
		Rooms  []struct{ Rule string } `json:"rooms"`
		Barely bool                    `json:"caught_barely"`
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil || code != 0 || len(view.Rooms) != 1 || view.Rooms[0].Rule != "HeavyLoad" || view.Barely {
		t.Errorf("--incident --room --json: exit %d, %+v, %v\n%s\n%s", code, view, err, out, errs)
	}
}

// --room is a step after the replays: it is refused where there is none.
func TestVerdictRoomRefused(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return roomHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesFile := write(t, "rules.yaml", "groups:\n  - name: shop\n    rules:\n      - alert: HeavyLoad\n        expr: load > 5\n        for: 5m\n")
	for _, c := range []struct {
		args []string
		in   string
	}{
		{[]string{"--compare", rulesFile}, "--room: --compare has no step"},
		{[]string{"--sweep", "HeavyLoad"}, "--room: --sweep has no step"},
		{[]string{"--by-week"}, "--room: --by-week has no step"},
		{[]string{"--metrics"}, "--room: --metrics has no step"},
		{[]string{"--csv"}, "--room: --csv has no step"},
		{[]string{"--extras-timeout", "0"}, "--room: --extras-timeout 0 has no step"},
	} {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rulesFile, "--room"}, c.args...), &out, &errs)
		if code == 0 || !strings.Contains(errs.String(), c.in) {
			t.Errorf("%v: exit %d, no %q in\n%s\n%s", c.args, code, c.in, out.String(), errs.String())
		}
	}
	// With a time to take, it goes on.
	incidents := write(t, "incidents.yaml", "incidents:\n  - id: INC-7\n    start: "+t0.Add(-3*time.Hour).Format(time.RFC3339)+"\n    end: "+t0.Add(-2*time.Hour).Format(time.RFC3339)+"\n")
	var out, errs strings.Builder
	if code := run([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rulesFile, "--incidents", incidents, "--room", "--extras-timeout", "5m"}, &out, &errs); code != 0 {
		t.Errorf("--extras-timeout 5m: exit %d\n%s", code, errs.String())
	}
}
