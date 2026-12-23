package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// One test for each example Datadog's documentation gives of how a metric
// monitor evaluates (docs/design/datadog.md). No Datadog was read.

// ddPoints stands in for Datadog: points at their interval's start, a group
// each, answered over [start, end).
type ddPoints struct {
	mu     sync.Mutex
	groups map[string]map[time.Time]float64 // by host; "" for no tags
	kind   string
	max    int
	asked  []string
}

func (d *ddPoints) MetricType(context.Context, string) (string, error) {
	if d.kind == "" {
		return "gauge", nil
	}
	return d.kind, nil
}

func (d *ddPoints) MaxSamples() int { return d.max }

func (d *ddPoints) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, expr+" "+start.Format(time.RFC3339)+" "+end.Format(time.RFC3339))
	if strings.Contains(expr, "'count'") {
		return nil, nil // how often each group reports: not said
	}
	var out []prom.Series
	for host, pts := range d.groups {
		s := prom.Series{Labels: map[string]string{}}
		if host != "" {
			s.Labels["host"] = host
		}
		for t := start; t.Before(end); t = t.Add(step) {
			if v, ok := pts[t.UTC()]; ok {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

type noHistory struct{}

func (noHistory) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]prom.Series, error) {
	panic("a monitor's history is Datadog's")
}

func monitor(t *testing.T, query string, options map[string]any) rules.Rule {
	t.Helper()
	doc, _ := json.Marshal(map[string]any{"id": 7, "name": "m", "type": "query alert", "query": query, "options": options})
	path := filepath.Join(t.TempDir(), "m.json")
	if err := os.WriteFile(path, doc, 0o600); err != nil {
		t.Fatal(err)
	}
	rs, _, _, err := rules.ReadPicked(path, rules.Picking{Monitors: true})
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%v %+v", err, rs)
	}
	return rs[0]
}

func th(critical float64, more ...any) map[string]any {
	m := map[string]any{"critical": critical}
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i].(string)] = more[i+1]
	}
	return m
}

// ddT0 is where these tests' points start.
var ddT0 = time.Date(2026, 1, 5, 3, 0, 0, 0, time.UTC)

// minutes are values a minute apart from start; a NaN-like -1 is none.
func byMinute(start time.Time, vs ...float64) map[time.Time]float64 {
	m := map[time.Time]float64{}
	for i, v := range vs {
		if v != -1 {
			m[start.Add(time.Duration(i)*time.Minute)] = v
		}
	}
	return m
}

// firing is, of each group, the minutes after ddT0 of the evaluations in
// [from, to] at which it fired.
func firingAt(t *testing.T, r rules.Rule, d *ddPoints, from, to time.Time) map[string][]int {
	t.Helper()
	got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, from, to, false, true)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]int{}
	for _, s := range got {
		for _, p := range s.Samples {
			out[s.Labels["host"]] = append(out[s.Labels["host"]], int(p.T.Sub(ddT0)/time.Minute))
		}
	}
	return out
}

func mins(a, b int) []int {
	var out []int
	for i := a; i <= b; i++ {
		out = append(out, i)
	}
	return out
}

// The aggregators guide's ten minutes, at 3:10. The guide adds both 3:00 and
// 3:10, eleven points; a window here holds the ten intervals before the
// evaluation, and the states it gives come out the same.
func TestMonitorAggregators(t *testing.T) {
	values := []float64{10, 15, 12, 8, 11, 14, 13, 25, 37, 45, 50}
	at := ddT0.Add(10 * time.Minute)
	for _, c := range []struct {
		query     string
		threshold float64
		alert     bool
	}{
		{"avg(last_10m):avg:a.b{*} > 30", 30, false},
		{"max(last_10m):avg:a.b{*} > 40", 40, true},
		{"max(last_10m):avg:a.b{*} > 50", 50, false},
		{"min(last_10m):avg:a.b{*} > 10", 10, false},
		{"sum(last_10m):avg:a.b{*} > 250", 250, false},
		{"sum(last_10m):avg:a.b{*} > 189", 189, true},
	} {
		d := &ddPoints{groups: map[string]map[time.Time]float64{"": byMinute(ddT0, values...)}}
		got := firingAt(t, monitor(t, c.query, map[string]any{"thresholds": th(c.threshold)}), d, at, at)
		if (len(got[""]) == 1) != c.alert {
			t.Errorf("%s: %v, want alert %v", c.query, got, c.alert)
		}
	}
}

// The data window's four cases of a 2h window: twelve buckets of 10 minutes,
// full with a point in the first and no more than three empty.
func TestMonitorFullWindow(t *testing.T) {
	r := monitor(t, "max(last_2h):avg:a.b{*} > 0", map[string]any{"thresholds": th(0), "require_full_window": true})
	at := ddT0.Add(2 * time.Hour)
	for buckets, full := range map[string]bool{
		"111111111111": true,
		"x11111111111": false,
		"11xxx1111111": true,
		"1xxx1111xx11": false,
	} {
		pts := map[time.Time]float64{}
		for i, c := range buckets {
			if c == '1' {
				pts[ddT0.Add(time.Duration(i)*10*time.Minute+3*time.Minute)] = 1
			}
		}
		got := firingAt(t, r, &ddPoints{groups: map[string]map[time.Time]float64{"": pts}}, at, at)
		if (len(got[""]) == 1) != full {
			t.Errorf("%s: evaluated %v, want %v", buckets, got, full)
		}
	}
}

// A delay of 900 seconds: at 7:00, a last_5m monitor reads 6:40 to 6:45.
func TestMonitorEvaluationDelay(t *testing.T) {
	r := monitor(t, "max(last_5m):avg:a.b{*} > 0", map[string]any{"thresholds": th(0), "evaluation_delay": 900})
	at := time.Date(2026, 1, 5, 7, 0, 0, 0, time.UTC)
	for clock, read := range map[string]bool{"06:39": false, "06:40": true, "06:44": true, "06:45": false} {
		p, _ := time.Parse("2006-01-02 15:04", "2026-01-05 "+clock)
		// The window's value, which only a point read in it gives: a state
		// from an earlier evaluation would be carried on.
		d := &ddPoints{groups: map[string]map[time.Time]float64{"": {p: 1}}}
		got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), r, at, at, true, true)
		if err != nil || (len(got) == 1) != read {
			t.Errorf("a point at %s: %v %v, want read %v", clock, got, err, read)
		}
	}
}

// The recovery thresholds guide's table: each operator's recovery condition.
func TestMonitorRecovery(t *testing.T) {
	for _, c := range []struct {
		op       string
		recovery float64
		values   []float64
		firing   []int
	}{
		{">", 8, []float64{11, 9, 8.1, 8, 9}, []int{1, 2, 3}},
		{">=", 8, []float64{10, 9, 8, 7.9, 9}, []int{1, 2, 3}},
		{"<", 12, []float64{9, 11, 11.9, 12, 11}, []int{1, 2, 3}},
		{"<=", 12, []float64{10, 11, 12, 12.1, 11}, []int{1, 2, 3}},
	} {
		r := monitor(t, "max(last_1m):avg:a.b{*} "+c.op+" 10", map[string]any{"thresholds": th(10, "critical_recovery", c.recovery)})
		got := firingAt(t, r, &ddPoints{groups: map[string]map[time.Time]float64{"": byMinute(ddT0, c.values...)}}, ddT0, ddT0.Add(6*time.Minute))
		if !slices.Equal(got[""], c.firing) {
			t.Errorf("%s: firing at %v, want %v", c.op, got[""], c.firing)
		}
	}
}

// Warn and Alert are one firing, until OK.
func TestMonitorWarnAndAlert(t *testing.T) {
	r := monitor(t, "max(last_1m):avg:a.b{*} > 10", map[string]any{"thresholds": th(10, "warning", 5.0)})
	got := firingAt(t, r, &ddPoints{groups: map[string]map[time.Time]float64{"": byMinute(ddT0, 6, 11, 6, 2, 6)}}, ddT0, ddT0.Add(5*time.Minute))
	if want := []int{1, 2, 3, 5}; !slices.Equal(got[""], want) {
		t.Errorf("firing at %v, want %v", got[""], want)
	}
}

// Coming down from Alert past the critical recovery, a value between the
// warning threshold and its recovery is Warn, as a real account's monitor
// was at 21.667 (2026-12-22): one firing, until the warning recovery.
func TestMonitorDownBetweenRecoveries(t *testing.T) {
	r := monitor(t, "max(last_1m):avg:a.b{*} > 70", map[string]any{
		"thresholds": th(70, "critical_recovery", 40.0, "warning", 50.0, "warning_recovery", 20.0)})
	state := stateOK
	for i, c := range []struct {
		v    float64
		want monitorState
	}{{68.333, stateWarn}, {80, stateAlert}, {60, stateAlert}, {39.167, stateWarn}, {21.667, stateWarn}, {14.167, stateOK}, {21.667, stateOK}} {
		if state = nextState(r.Monitor, state, c.v); state != c.want {
			t.Errorf("%d: at %v, state %v, want %v", i, c.v, state, c.want)
		}
	}
}

// Auto resolve: after timeout_h without data a firing group resolves, and it
// triggers again at its next point.
func TestMonitorAutoResolve(t *testing.T) {
	r := monitor(t, "max(last_5m):avg:a.b{*} > 10", map[string]any{"thresholds": th(10), "timeout_h": 1})
	pts := map[time.Time]float64{ddT0: 11, ddT0.Add(2 * time.Hour): 11}
	got := firingAt(t, r, &ddPoints{groups: map[string]map[time.Time]float64{"": pts}}, ddT0, ddT0.Add(122*time.Minute))
	// The data stopped at 3:01; an hour later, at 4:01, it resolves.
	if want := append(mins(1, 60), 121, 122); !slices.Equal(got[""], want) {
		t.Errorf("firing at %v, want %v", got[""], want)
	}
}

// Without timeout_h a group with no data keeps its state, No Data or not, and
// ends at OK.
func TestMonitorNoData(t *testing.T) {
	for _, notify := range []bool{false, true} {
		r := monitor(t, "max(last_5m):avg:a.b{*} > 10", map[string]any{"thresholds": th(10), "notify_no_data": notify, "no_data_timeframe": 10})
		pts := map[time.Time]float64{ddT0: 11, ddT0.Add(30 * time.Minute): 1}
		got := firingAt(t, r, &ddPoints{groups: map[string]map[time.Time]float64{"": pts}}, ddT0, ddT0.Add(40*time.Minute))
		if want := mins(1, 30); !slices.Equal(got[""], want) {
			t.Errorf("notify_no_data %v: firing at %v, want %v", notify, got[""], want)
		}
	}
}

// new_group_delay: a group unseen for 24 hours waits, one seen 23 hours
// before doesn't; new_host_delay's default does the same to hosts.
func TestMonitorNewGroup(t *testing.T) {
	now := func(extra ...time.Time) map[time.Time]float64 {
		m := byMinute(ddT0, slices.Repeat([]float64{11}, 15)...)
		for _, t := range extra {
			m[t] = 1
		}
		return m
	}
	groups := map[string]map[time.Time]float64{"new": now(), "seen": now(ddT0.Add(-23 * time.Hour))}
	r := monitor(t, "max(last_1m):avg:a.b{*} by {pod} > 10", map[string]any{"thresholds": th(10), "new_group_delay": 600})
	r.Monitor.Query.By = []string{"host"}
	got := firingAt(t, r, &ddPoints{groups: groups}, ddT0, ddT0.Add(12*time.Minute))
	if !slices.Equal(got["new"], mins(10, 12)) || !slices.Equal(got["seen"], mins(1, 12)) {
		t.Errorf("new %v, seen %v", got["new"], got["seen"])
	}
	// A group without a value for a key of by isn't one of the monitor's.
	groups[""] = now()
	got = firingAt(t, r, &ddPoints{groups: groups}, ddT0, ddT0.Add(12*time.Minute))
	if len(got[""]) != 0 {
		t.Errorf("a group with no host fired: %v", got[""])
	}
	// Datadog answers such a group as host:N/A.
	groups["N/A"] = now()
	got = firingAt(t, r, &ddPoints{groups: groups}, ddT0, ddT0.Add(12*time.Minute))
	if len(got["N/A"]) != 0 {
		t.Errorf("a group with no host fired as N/A: %v", got["N/A"])
	}
	// With no delay given, a new group fires at once.
	r = monitor(t, "max(last_1m):avg:a.b{*} by {pod} > 10", map[string]any{"thresholds": th(10)})
	r.Monitor.Query.By = []string{"host"}
	if got = firingAt(t, r, &ddPoints{groups: groups}, ddT0, ddT0.Add(12*time.Minute)); !slices.Equal(got["new"], mins(1, 12)) {
		t.Errorf("a new group, no delay given: %v", got["new"])
	}
}

func TestMonitorRefusedAtReplay(t *testing.T) {
	r := monitor(t, "max(last_5m):avg:a.b{*} > 10", map[string]any{"thresholds": th(10)})
	from, to := ddT0, ddT0.Add(time.Hour)
	for why, d := range map[string]*ddPoints{
		"is a count":    {kind: "count"},
		"--max-samples": {max: 3, groups: map[string]map[time.Time]float64{"": byMinute(ddT0, slices.Repeat([]float64{11}, 30)...)}},
	} {
		known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, from, to, time.Minute, 1)
		if len(fs) != 0 || len(known) != 1 || !strings.Contains(known[0].Unsupported, why) {
			t.Errorf("%+v %v, want %q", known, fs, why)
		}
	}
	known, _ := Run(context.Background(), noHistory{}, []Version{{Rules: []rules.Rule{r}}}, from, to, time.Minute, 1)
	if !strings.Contains(known[0].Unsupported, "--datadog") {
		t.Errorf("%q", known[0].Unsupported)
	}
}

// A run's firings carry the labels datadog.jq gives its history's, and
// monitors of one query ask Datadog once; what is counted before is what is
// asked.
func TestMonitorRun(t *testing.T) {
	from, to := ddT0, ddT0.Add(28*24*time.Hour)
	var rs []rules.Rule
	for i := range 50 {
		r := monitor(t, "avg(last_5m):avg:a.b{*} by {host} > 10", map[string]any{"thresholds": th(10)})
		r.Name = "m" + string(rune('A'+i%26)) + string(rune('a'+i/26))
		r.Labels = map[string]string{"team": "a", "host": "from-the-monitor"}
		rs = append(rs, r)
	}
	d := &ddPoints{groups: map[string]map[time.Time]float64{"h1": byMinute(ddT0.Add(time.Hour), slices.Repeat([]float64{11}, 30)...)}}
	h := WithDatadog(noHistory{}, d)
	planned := Plan(h, []Version{{Rules: rs}}, from, to, time.Minute)
	known, fs := Run(context.Background(), h, []Version{{Rules: rs}}, from, to, time.Minute, 4)
	// 28 days at a minute and the day before them, 1,440 intervals a request:
	// 29 requests, and two of how often the groups report, for all
	// 50.
	if planned.By["datadog"] != 31 || len(d.asked) != 31 {
		t.Errorf("planned %v, asked %d", planned.By, len(d.asked))
	}
	if len(known) != 50 || len(fs) != 50 {
		t.Fatalf("%d rules, %d firings", len(known), len(fs))
	}
	f := fs[0]
	if f.Labels["host"] != "h1" || f.Labels["team"] != "a" || !f.Start.Equal(ddT0.Add(time.Hour+5*time.Minute)) && !f.Start.Equal(ddT0.Add(time.Hour+time.Minute)) {
		t.Errorf("%+v", f)
	}
}

// Beside Datadog, a rule's Loki query beside its condition has its Loki
// still.
func TestAsideLokiBesideDatadog(t *testing.T) {
	r := asideRules(t, mixed)
	promH := history{"x": {warm(at(nil, 1, 1, 1, 1, 1, 1, 1, 1), 1)}}
	lokiH := &points{name: "loki", v: func(time.Time) (float64, bool) { return 3, true }}
	h := WithDatadog(logsAt(t, promH, lokiH), &ddPoints{})
	versions := one([]rules.Rule{r})
	planned := Plan(h, versions, t0, t0.Add(8*time.Minute), time.Minute)
	ran, _ := Run(context.Background(), h, versions, t0, t0.Add(8*time.Minute), time.Minute, 1)
	if ran[0].Unsupported != "" || len(lokiH.asked) == 0 || planned.Requests == 0 {
		t.Errorf("%q, Loki asked %v, planned %+v", ran[0].Unsupported, lokiH.asked, planned)
	}
}

// run is a monitor's evaluations, a minute apart, of r, over series.
func runOver(t *testing.T, r rules.Rule, max int, series []prom.Series) *monitorRun {
	t.Helper()
	mr := &monitorRun{m: r.Monitor, every: time.Minute, groups: map[string]*monitorGroup{}, maxHeld: max}
	if err := mr.add(series); err != nil {
		t.Fatal(err)
	}
	return mr
}

func evaluateMinutes(t *testing.T, mr *monitorRun, from, to int) {
	t.Helper()
	for i := from; i <= to; i++ {
		if err := mr.evaluate(ddT0.Add(time.Duration(i)*time.Minute), true); err != nil {
			t.Fatal(err)
		}
	}
}

func hostSeries(host string, at int, vs ...float64) prom.Series {
	s := prom.Series{Labels: map[string]string{"host": host}}
	for i, v := range vs {
		s.Samples = append(s.Samples, prom.Sample{T: ddT0.Add(time.Duration(at+i) * time.Minute), V: v})
	}
	return s
}

// A group gone quiet holds no points once its window is empty, and one that
// isn't firing is let go of after 24 hours, what it gave kept: it comes back
// as the same series.
func TestMonitorGroupsLetGo(t *testing.T) {
	r := monitor(t, "avg(last_5m):avg:a.b{*} by {host} > 10", map[string]any{"thresholds": th(10)})
	quiet := hostSeries("h", 0, 11, 11, 11, 11, 11, 11, 11, 11, 1, 1, 1, 1, 1, 1, 1, 1)
	mr := runOver(t, r, 1000, []prom.Series{quiet})
	evaluateMinutes(t, mr, 1, 30)
	if len(mr.groups) != 1 {
		t.Fatalf("%d groups", len(mr.groups))
	}
	for _, g := range mr.groups {
		if g.firing || g.points != nil || g.win.vals != nil || g.win.best != nil {
			t.Errorf("a group gone quiet holds %d points and a window of %d", len(g.points), cap(g.win.vals))
		}
	}
	fired := mr.held
	evaluateMinutes(t, mr, 31, 20+24*60)
	if len(mr.groups) != 0 || fired == 0 {
		t.Errorf("%d groups held after 24 hours without a point, %d evaluations firing", len(mr.groups), fired)
	}
	if err := mr.add([]prom.Series{hostSeries("h", 30*60, 12, 12, 12, 12, 12, 12, 12, 12)}); err != nil {
		t.Fatal(err)
	}
	evaluateMinutes(t, mr, 30*60+1, 30*60+8)
	got := mr.series()
	if len(got) != 1 || len(got[0].Samples) != mr.held || mr.held <= fired {
		t.Errorf("%+v", got)
	}

	// A firing one is held: only OK ends a firing.
	mr = runOver(t, r, 100000, []prom.Series{hostSeries("h", 0, 11, 11, 11, 11, 11, 11, 11, 11)})
	evaluateMinutes(t, mr, 1, 25*60)
	if len(mr.parked) != 1 || len(mr.groups) != 0 || len(mr.series()) != 1 {
		t.Errorf("%d evaluated, %d parked: the firing one is let go of", len(mr.groups), len(mr.parked))
	}
}

// --max-samples counts the groups held, beside their points.
func TestMonitorGroupsCounted(t *testing.T) {
	r := monitor(t, "avg(last_5m):avg:a.b{*} by {host} > 10", map[string]any{"thresholds": th(10)})
	var series []prom.Series
	for i := range 200 {
		series = append(series, hostSeries(fmt.Sprint("h", i), 0))
	}
	if err := runOver(t, r, 199, series).within(); err == nil {
		t.Error("200 groups within 199 samples")
	}
	if err := runOver(t, r, 100000, series).within(); err != nil {
		t.Error(err)
	}
}

// Groups that vanish while firing are held as one open firing each, not a
// sample an evaluation: a monitor of many such groups is replayed within
// --max-samples, its firings as they were.
func TestMonitorVanishedFiringGroups(t *testing.T) {
	r := monitor(t, "avg(last_5m):avg:a.b{*} by {host} > 10", map[string]any{"thresholds": th(10), "new_host_delay": 0, "new_group_delay": 0})
	high := slices.Repeat([]float64{11}, 10)
	d := &ddPoints{max: 400000, groups: map[string]map[time.Time]float64{}}
	for i := range 200 {
		d.groups[fmt.Sprint("h", i)] = byMinute(ddT0, high...)
	}
	h := WithDatadog(noHistory{}, d)
	ran, fs := Run(context.Background(), h, []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(5*24*time.Hour), time.Minute, 1)
	if ran[0].Unsupported != "" || len(fs) != 200 {
		t.Fatalf("%q, %d firings", ran[0].Unsupported, len(fs))
	}
	for _, f := range fs {
		if !f.Start.Equal(ddT0.Add(time.Minute)) || !f.End.IsZero() {
			t.Fatalf("%+v", f)
		}
	}
	if !ran[0].Vanished || !slices.Contains(ran[0].Unseen(), rules.UnseenVanished) {
		t.Error("not marked")
	}

	// Held: what each gave is where it began and how far it is held.
	var series []prom.Series
	for i := range 200 {
		series = append(series, hostSeries(fmt.Sprint("h", i), 0, high...))
	}
	mr := runOver(t, r, 1000000, series)
	evaluateMinutes(t, mr, 1, 3*24*60)
	if len(mr.groups) != 0 || len(mr.parked) != 200 || mr.held != 400 {
		t.Errorf("%d evaluated, %d parked, %d samples held", len(mr.groups), len(mr.parked), mr.held)
	}
}

// A vanished group that reports again is the same firing until a value ends
// it.
func TestMonitorVanishedGroupBack(t *testing.T) {
	r := monitor(t, "avg(last_5m):avg:a.b{*} by {host} > 10", map[string]any{"thresholds": th(10), "new_host_delay": 0, "new_group_delay": 0})
	first := slices.Repeat([]float64{11}, 10)
	const back = 40 * 60
	for _, c := range []struct {
		what string
		then []float64
		end  int // the minute it resolves at; 0 for still firing
	}{
		{"back under", []float64{1, 1, 1}, back + 1},
		{"back over", slices.Repeat([]float64{11}, 30), 0},
		{"back over, then under", append(slices.Repeat([]float64{11}, 10), slices.Repeat([]float64{1}, 10)...), back + 11},
	} {
		mr := runOver(t, r, 100000, []prom.Series{hostSeries("h", 0, first...)})
		evaluateMinutes(t, mr, 1, back-30)
		if err := mr.add([]prom.Series{hostSeries("h", back, c.then...)}); err != nil {
			t.Fatal(err)
		}
		evaluateMinutes(t, mr, back-29, back+30)
		fs := monitorFirings(r, mr.series(), ddT0.Add((back+30)*time.Minute))
		var end time.Time
		if c.end != 0 {
			end = ddT0.Add(time.Duration(c.end) * time.Minute)
		}
		if len(fs) != 1 || !fs[0].Start.Equal(ddT0.Add(time.Minute)) || !fs[0].End.Equal(end) {
			t.Errorf("%s: %+v, want its end %v", c.what, fs, end)
		}
	}
}

// Of a monitor, what fired from the period's first evaluation isn't known to
// have started there; what fired later is.
func TestMonitorFiredKnown(t *testing.T) {
	r := monitor(t, "avg(last_5m):avg:a.b{*} by {host} > 10", map[string]any{"thresholds": th(10), "new_host_delay": 0, "new_group_delay": 0})
	high := slices.Repeat([]float64{11}, 90)
	d := &ddPoints{groups: map[string]map[time.Time]float64{"early": byMinute(ddT0, high...), "late": byMinute(ddT0.Add(2*time.Hour), high[:10]...)}}
	all, known, err := Fired(context.Background(), WithDatadog(noHistory{}, d), r, ddT0.Add(time.Hour), ddT0.Add(3*time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || len(known) != 1 || known[0].Labels["host"] != "late" {
		t.Errorf("all %+v\nknown %+v", all, known)
	}
}

// scanFull is the window's full as it was, reading every point at each
// evaluation.
func scanFull(w *window, from, to time.Time, every time.Duration) bool {
	if w.len() == int(to.Sub(from)/every) {
		return true
	}
	n := int(to.Sub(from) / w.bucket)
	filled, last := 0, -1
	first := false
	for _, p := range w.vals[w.head:] {
		i := int(p.T.Sub(from) / w.bucket)
		if i == 0 {
			first = true
		}
		if i != last && i < n {
			filled, last = filled+1, i
		}
	}
	return first && n-filled <= 3
}

// The buckets counted as points come and go say of a sparse window what
// reading every point says, at every evaluation, and read each point only as
// many times as a window can start at places in a bucket.
func TestMonitorFullWindowCounted(t *testing.T) {
	for _, c := range []struct {
		size, bucket, step, every, gap time.Duration
	}{
		{23 * time.Hour, 10 * time.Minute, time.Minute, time.Minute, 7 * time.Minute},
		{2 * time.Hour, 10 * time.Minute, time.Minute, time.Minute, 9 * time.Minute},
		{24 * time.Hour, time.Hour, 10 * time.Minute, 10 * time.Minute, 50 * time.Minute},
		{48 * time.Hour, time.Hour, 30 * time.Minute, 10 * time.Minute, time.Hour},
		{time.Hour, time.Minute, time.Minute, 10 * time.Second, time.Minute},
	} {
		rnd := rand.New(rand.NewPCG(1, uint64(c.size)))
		var points []prom.Sample
		for at := ddT0; at.Before(ddT0.Add(4 * c.size)); at = at.Add(c.every) {
			// About one point a gap, with stretches of none and of many.
			odds := float64(c.every) / float64(c.gap)
			if at.Sub(ddT0)/c.size == 2 {
				odds = 0.9
			}
			if rnd.Float64() < odds {
				points = append(points, prom.Sample{T: at, V: 1})
			}
		}
		w := &window{agg: "max", bucket: c.bucket}
		next, full := 0, 0
		// A delay that is no whole step, as a monitor's may be.
		for end := ddT0.Add(c.size - 20*time.Second); end.Before(ddT0.Add(5 * c.size)); end = end.Add(c.step) {
			from := end.Add(-c.size)
			for next < len(points) && points[next].T.Before(end) {
				w.add(points[next])
				next++
			}
			w.drop(from)
			want := scanFull(w, from, end, c.every)
			if got := w.full(from, end, c.every, nil); got != want {
				t.Fatalf("%v: at %v full %v, want %v", c, end, got, want)
			}
			if want {
				full++
			}
		}
		most := int(c.bucket/min(c.step, c.bucket)) * len(points)
		if w.scanned > most || len(w.counts) > 10 || full == 0 {
			t.Errorf("%v: %d points read, over %d, %d counts, %d full", c, w.scanned, most, len(w.counts), full)
		}
	}
}

// Held to fewer pairs than it has numbers, a monitor's sweep keeps the rule
// as it is and the threshold before the change, however far that one is, and
// says how many it left out.
func TestMonitorSweepKeepsTheChange(t *testing.T) {
	r := monitor(t, "max(last_1m):avg:a.b{*} > 5", map[string]any{"thresholds": th(5)})
	before := verdict.SweepPair{Number: 50}
	to := ddT0.Add(time.Hour)
	d := &ddPoints{groups: map[string]map[time.Time]float64{"": byMinute(ddT0, 9, 9, 1, 1)}}
	rep, err := SweepRule(context.Background(), WithDatadog(noHistory{}, d), verdict.SweepInput{Rule: r, Before: &before, MaxPairs: 3, Grid: true,
		Options: verdict.Options{From: ddT0, To: to}}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var got []float64
	for _, row := range rep.Rows {
		got = append(got, row.Number)
	}
	if len(got) != 3 || !slices.Contains(got, 5) || !slices.Contains(got, 50) || rep.LeftOut == 0 || rep.Grid != "" {
		t.Errorf("rows %v, left out %d, grid %q", got, rep.LeftOut, rep.Grid)
	}
}
