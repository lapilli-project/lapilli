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
INC-8     EdgeCase  reached 5.1   > 5, none stricter
INC-8     EdgeCase  10m from +0s  for 5m → 9m at most
Of 2 caught incidents looked at for room, 1 was caught barely.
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
	for _, w := range []string{"caught by\n  EdgeCase", "Caught barely: every rule that caught it has little room.", "Room in the catch:", "for 5m → 9m at most (little room)", "> 5, none stricter (little room)"} {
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
		{[]string{"--sweep", "HeavyLoad"}, "--room: --sweep has no step"},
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

// --compare --room says which catches the change keeps with little room now
// that they didn't have before, as text and in the JSON.
func TestCompareRoom(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return roomHistory{}, nil }
	now = func() time.Time { return t0 }
	in := write(t, "in.yaml", `groups:
  - name: shop
    rules:
      - alert: HeavyLoad
        expr: load > 5
        for: 5m
      - alert: SameLoad
        expr: load > 5
        for: 5m
      - alert: EdgeCase
        expr: edge > 5
        for: 5m
`)
	proposed := write(t, "proposed.yaml", `groups:
  - name: shop
    rules:
      - alert: HeavyLoad
        expr: load > 5
        for: 55m
      - alert: SameLoad
        expr: load > 5
        for: 5m
      - alert: EdgeCase
        expr: edge > 5
        for: 6m
      - alert: AddedLate
        expr: load > 5
        for: 50m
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
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--compare", in, "--rules", proposed, "--incidents", incidents}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	// Without --room, no room is looked at.
	if code, out, errs := lapilli(); code != 0 || strings.Contains(out, "little room") {
		t.Errorf("without --room: exit %d\n%s\n%s", code, out, errs)
	}

	code, out, errs := lapilli("--room")
	i := strings.Index(out, "Still caught, with little room now")
	if code != 0 || i < 0 {
		t.Fatalf("--room: exit %d\n%s\n%s", code, out, errs)
	}
	want := `Still caught, with little room now
A rule the change touches still catches each of these, but a "for" one step longer (5m, 10m, 15m, 30m, 1h, 2h) or a number a fifth stricter would miss it now, which wasn't so before.
INCIDENT  RULE       BEFORE                NOW                    ALSO CAUGHT BY
INC-7     AddedLate  –                     for 50m → 59m at most  SameLoad, HeavyLoad
INC-7     HeavyLoad  for 5m → 59m at most  for 55m → 59m at most  SameLoad, AddedLate
Of 2 incidents the changed rules still catch, looked at for room: 2 have little room now, 1 had little room before too (not listed).
`
	if out[i:] != want {
		t.Errorf("--room text:\n%s\nwant\n%s", out[i:], want)
	}

	// JSON: the rows, the tally in the summary, and no cut.
	code, out, errs = lapilli("--room", "--json")
	var cmp struct {
		Rooms []struct {
			Incident string
			Rule     string
			Before   *struct{ Rule string }
			After    struct {
				Little bool
				ByFor  *struct {
					LongestNS int64 `json:"longest_ns"`
				} `json:"by_for"`
			}
			Others []string
		}
		RoomsCut bool `json:"rooms_cut"`
		Summary  struct {
			Rooms *struct {
				Looked       int `json:"looked"`
				LittleNow    int `json:"little_now"`
				LittleBefore int `json:"little_before"`
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &cmp); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s\n%s", code, err, out, errs)
	}
	if len(cmp.Rooms) != 2 || cmp.RoomsCut || cmp.Summary.Rooms == nil || cmp.Summary.Rooms.Looked != 2 || cmp.Summary.Rooms.LittleNow != 2 || cmp.Summary.Rooms.LittleBefore != 1 {
		t.Fatalf("rooms: %+v\n%s", cmp, out)
	}
	if a, h := cmp.Rooms[0], cmp.Rooms[1]; a.Rule != "AddedLate" || a.Before != nil || !a.After.Little || a.After.ByFor == nil || a.After.ByFor.LongestNS != int64(59*time.Minute) ||
		h.Rule != "HeavyLoad" || h.Before == nil || h.Before.Rule != "HeavyLoad" || strings.Join(h.Others, ",") != "SameLoad,AddedLate" {
		t.Errorf("rows: %+v", cmp.Rooms)
	}
	if _, off, _ := lapilli("--json"); strings.Contains(off, `"rooms"`) || strings.Contains(off, `"rooms_cut"`) {
		t.Errorf("without --room the JSON has rooms:\n%s", off)
	}

	// Redacted, the incidents and rules are hidden.
	if code, out, errs = lapilli("--room", "--redact"); code != 0 || strings.Contains(out, "AddedLate") || strings.Contains(out, "INC-7") || !strings.Contains(out, "Still caught, with little room now") {
		t.Errorf("--redact: exit %d\n%s\n%s", code, out, errs)
	}

	// Markdown: the section, and the tally in the summary line.
	code, out, errs = lapilli("--room", "--markdown")
	for _, w := range []string{"#### Still caught, with little room now", "| Incident | Rule | Before | Now | Also caught by |", "| `INC-7` | `AddedLate` | – | `for 50m → 59m at most` | `SameLoad`, `HeavyLoad` |",
		`"rooms":{"looked":2,"little_now":2,"little_before":1,"new":2}`, "Of 2 incidents the changed rules still catch"} {
		if code != 0 || !strings.Contains(out, w) {
			t.Errorf("--room --markdown: exit %d, no %q in\n%s\n%s", code, w, out, errs)
		}
	}

	// --fail-little-room fails the run on the rows, once it has said them,
	// and goes with --compare --room alone.
	code, out, errs = lapilli("--room", "--fail-little-room")
	if code != 1 || !strings.Contains(out, "Still caught, with little room now") ||
		!strings.Contains(errs, "lapilli verdict: the change leaves 2 catches with little room now that they didn't have before (--fail-little-room)") ||
		!strings.Contains(out, "This run fails (--fail-little-room): 2 rows above") {
		t.Errorf("--fail-little-room: exit %d\n%s\n%s", code, out, errs)
	}
	if code, _, errs = lapilli("--fail-little-room"); code != 2 || !strings.Contains(errs, "--fail-little-room") {
		t.Errorf("--fail-little-room without --room: exit %d\n%s", code, errs)
	}
	// --compare takes --room and --by-week together.
	if code, out, errs = lapilli("--room", "--by-week"); code != 0 || !strings.Contains(out, "Week by week") || !strings.Contains(out, "Still caught, with little room now") {
		t.Errorf("--room --by-week: exit %d\n%s\n%s", code, out, errs)
	}
	// And is held to --timeout, not --extras-timeout.
	if code, _, errs = lapilli("--room", "--extras-timeout", "5m"); code == 0 || !strings.Contains(errs, "--extras-timeout") {
		t.Errorf("--extras-timeout: exit %d\n%s", code, errs)
	}
}

// A Grafana range's numbers have values to read but no number to find by
// them: each is replayed a fifth stricter, and the room says only whether it
// still caught the incident, as a rule says it.
func TestVerdictRoomGrafanaRange(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return roomHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesFile := write(t, "grafana.yaml", `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: f
    interval: 1m
    rules:
      - uid: h1
        title: HeavyLoad
        condition: C
        for: 5m
        noDataState: OK
        labels: {service: checkout}
        data:
          - {refId: A, datasourceUid: prom, model: {expr: load, instant: true}}
          - {refId: C, datasourceUid: __expr__, model: {type: threshold, expression: A, conditions: [{evaluator: {type: within_range, params: [8, 20]}}]}}
`)
	at := func(d time.Duration) string { return t0.Add(d).Format(time.RFC3339) }
	incidents := write(t, "incidents.yaml", fmt.Sprintf(`incidents:
  - id: INC-7
    start: %s
    end: %s
    labels: {service: checkout}
`, at(-3*time.Hour), at(-2*time.Hour)))
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rulesFile, "--incidents", incidents, "--room"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}
	code, out, errs := lapilli()
	for _, w := range []string{"> 8: 9.6 misses", "< 20: 16 still catches", "Caught barely"} {
		if code != 0 || !strings.Contains(out, w) {
			t.Errorf("no %q: exit %d\n%s\n%s", w, code, out, errs)
		}
	}
	if strings.Contains(out, "at most") && strings.Contains(out, "> 8 →") {
		t.Errorf("a number was read that has no values:\n%s", out)
	}
	code, out, errs = lapilli("--json")
	var rep struct {
		Rooms []struct {
			ByNumber []map[string]any `json:"by_number"`
			Little   bool
		}
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil || code != 0 || len(rep.Rooms) != 1 || len(rep.Rooms[0].ByNumber) != 2 || !rep.Rooms[0].Little {
		t.Fatalf("exit %d: %v\n%s\n%s", code, err, out, errs)
	}
	n := rep.Rooms[0].ByNumber[0]
	if n["replayed"] != true || n["next"] != 9.6 || n["next_caught"] != false {
		t.Errorf("number: %+v", n)
	}
	if _, has := n["most"]; has {
		t.Errorf("most in %+v", n)
	}
	if _, has := n["reached"]; has {
		t.Errorf("reached in %+v", n)
	}
}
