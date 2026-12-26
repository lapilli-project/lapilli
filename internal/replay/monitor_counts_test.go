package replay

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// What a real account was sent on 2026-12-23, and when its monitors fired
// (docs/design/datadog.md, "Counts and rates"): minutes from the start. Each
// monitor is evaluated every minute at a second of its own, so a replay's
// evaluation is within one of it.

// sent are counts every ten seconds, by node: a stops after nine minutes, b
// has a burst from 4 to 8, d one from 12 until it stops at 16, and c is
// single events of 40.
func sent() map[string]map[int]float64 {
	out := map[string]map[int]float64{"a": {}, "b": {}, "c": {120: 40, 300: 40, 420: 40, 960: 40}, "d": {}}
	for o := 0; o <= 1440; o += 10 {
		m := float64(o) / 60
		if m < 9 {
			out["a"][o] = 1
		}
		out["b"][o] = 1
		if m >= 4 && m < 8 {
			out["b"][o] = 5
		}
		if m < 16 {
			out["d"][o] = 1
			if m >= 12 {
				out["d"][o] = 5
			}
		}
	}
	return out
}

type onOff struct{ on, off float64 } // off is 0 for one still on

// spansOf are a replay's firings over [2, 24] minutes, by the value of tag.
func spansOf(t *testing.T, r rules.Rule, d Datadog, tag string) map[string][]onOff {
	t.Helper()
	from, to := ddT0.Add(2*time.Minute), ddT0.Add(24*time.Minute)
	known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, from, to, time.Minute, 1)
	if known[0].Unsupported != "" {
		t.Fatal(known[0].Unsupported)
	}
	out := map[string][]onOff{}
	for _, f := range fs {
		s := onOff{on: f.Start.Sub(ddT0).Minutes()}
		if !f.End.IsZero() {
			s.off = f.End.Sub(ddT0).Minutes()
		}
		out[f.Labels[tag]] = append(out[f.Labels[tag]], s)
	}
	return out
}

func alike(t *testing.T, what string, got, want map[string][]onOff) {
	t.Helper()
	near := func(a, b float64) bool { return (a == 0) == (b == 0) && math.Abs(a-b) <= 1 }
	ok := len(got) == len(want)
	for k, w := range want {
		g := got[k]
		ok = ok && len(g) == len(w)
		for i := range min(len(g), len(w)) {
			ok = ok && near(g[i].on, w[i].on) && near(g[i].off, w[i].off)
		}
	}
	if !ok {
		t.Errorf("%s: replayed %v, the account %v", what, got, want)
	}
}

// acted is a monitor of the account's and what it did: the second of the
// minute it was evaluated at, and each group's firings, from the minute one
// began to the minute it ended, or to none.
type acted struct {
	data           func() map[string]map[int]float64
	query, options string
	second         int
	want           string
}

// asRecorded replays each with its data moved so that its evaluations, on the
// replay's whole minutes, are at its own second: every firing is then to be
// the account's, to the minute.
func asRecorded(t *testing.T, minutes int, monitors []acted) {
	t.Helper()
	for _, c := range monitors {
		by := strings.Contains(c.query, " by {")
		groups := map[string]map[int]float64{}
		for n, pts := range c.data() {
			if !by {
				n = ""
			}
			if groups[n] == nil {
				groups[n] = map[int]float64{}
			}
			for o, v := range pts {
				if strings.Contains(c.query, "as_rate") {
					v /= 10 // a count's rate, each point ten seconds of it
				}
				groups[n][o-(c.second+9)/10*10] += v
			}
		}
		d := newFilled(groups)
		if strings.Contains(c.query, ":sum:") {
			d.kind = "count"
		}
		o := map[string]any{"thresholds": map[string]any{"critical": c.query[strings.LastIndex(c.query, " ")+1:]}}
		for _, x := range strings.Fields(c.options) {
			if x == "full" {
				o["require_full_window"] = true
			} else {
				o["on_missing_data"] = x
			}
		}
		known, fs := Run(context.Background(), WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{monitor(t, c.query, o)}}},
			ddT0, ddT0.Add(time.Duration(minutes)*time.Minute), time.Minute, 1)
		if known[0].Unsupported != "" {
			t.Fatal(known[0].Unsupported)
		}
		got := map[string][]string{}
		slices.SortFunc(fs, func(a, b firing.Firing) int { return a.Start.Compare(b.Start) })
		for _, f := range fs {
			x := fmt.Sprintf("%v-", f.Start.Sub(ddT0).Minutes())
			if !f.End.IsZero() {
				x += fmt.Sprint(f.End.Sub(ddT0).Minutes())
			}
			got[f.Labels["node"]] = append(got[f.Labels["node"]], x)
		}
		var all []string
		for _, n := range slices.Sorted(maps.Keys(got)) {
			all = append(all, n+" "+strings.Join(got[n], " "))
		}
		if g := strings.Join(all, "; "); g != c.want {
			t.Errorf("%s %s\n replayed    %s\n the account %s", c.query, c.options, g, c.want)
		}
	}
}

func TestMonitorCountsAsRecorded(t *testing.T) {
	asRecorded(t, 30, []acted{
		{sent, "sum(last_5m):sum:a.b{*} by {node}.as_count() > 60", "", 43, "b 5-11; c 5-10; d 13-19"},
		{sent, "sum(last_5m):sum:a.b{*} by {node} > 60", "", 46, "b 5-11; c 2-; d 13-24"},
		{sent, "sum(last_5m):sum:a.b{*} by {node}.as_count() < 10", "", 49, "a 0-1 12-; b 0-1 27-; d 0-1 20-"},
		{sent, "sum(last_5m):sum:a.b{*} by {node} < 10", "", 54, "a 0-1 17-; b 0-1 27-; d 0-1"},
		{sent, "min(last_5m):sum:a.b{*} by {node} < 0.5", "", 0, ""},
		{sent, "sum(last_5m):sum:a.b{*} by {node}.as_count() < 10", "resolve", 39, "a 0-1 12-14; b 0-1 27-29; d 0-1"},
		{sent, "sum(last_5m):sum:a.b{*} by {node}.as_count() < 10", "show_no_data", 40, "a 0-1 12-; b 0-1 27-; d 0-1"},
		{sent, "sum(last_5m):sum:a.b{*} by {node}.as_count() > 60", "full", 44, "b 5-11; c 5-10; d 13-19"},
		{sent, "sum(last_1m):sum:a.b{*} by {node}.as_count() > 25", "", 47, "b 4-8; c 2-; d 12-16"},
	})
}

// pods is a stand-in of groups by svc and pod: 90 in their spans of minutes,
// 10 in between.
type pods struct{ *filled }

var podsHigh = []struct {
	svc, pod string
	at       []onOff
}{{"x", "1", []onOff{{3, 6}, {14, 16}}}, {"x", "2", []onOff{{5, 9}}}, {"y", "3", []onOff{{7, 12}}}, {"y", "1", []onOff{{18, 20}}}}

func (pods) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if strings.Contains(expr, "'count'") {
		return nil, nil
	}
	var out []prom.Series
	for _, p := range podsHigh {
		s := prom.Series{Labels: map[string]string{"svc": p.svc, "pod": p.pod}}
		for t := start; t.Before(end); t = t.Add(step) {
			m, v := t.Sub(ddT0).Minutes(), 10.0
			if m < 0 || m > 24 {
				continue
			}
			for _, h := range p.at {
				if m >= h.on && m < h.off {
					v = 90
				}
			}
			s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// notify_by: groups alike in its keys fire as one, from the first to fire to
// the last to recover, as the account's events had it.
func TestMonitorNotifyByAsRecorded(t *testing.T) {
	d := pods{newFilled(nil)}
	ask := func(by ...any) rules.Rule {
		o := map[string]any{"thresholds": th(50)}
		if len(by) > 0 {
			o["notify_by"] = by
		}
		return monitor(t, "avg(last_1m):avg:a.b{*} by {svc,pod} > 50", o)
	}
	alike(t, "none", spansOf(t, ask(), d, "pod"), map[string][]onOff{
		"1": {{4.32, 7.32}, {15.32, 17.32}, {19.32, 21.32}}, "2": {{6.32, 10.32}}, "3": {{8.32, 13.32}}})
	alike(t, "svc", spansOf(t, ask("svc"), d, "svc"), map[string][]onOff{"x": {{4.40, 9.40}, {15.40, 16.40}}, "y": {{8.40, 12.40}, {19.40, 20.40}}})
	alike(t, "pod", spansOf(t, ask("pod"), d, "pod"), map[string][]onOff{"1": {{4.47, 6.47}, {15.47, 16.47}, {19.47, 20.47}}, "2": {{6.47, 9.47}}, "3": {{8.47, 12.47}}})
	alike(t, "*", spansOf(t, ask("*"), d, "svc"), map[string][]onOff{"": {{4.50, 12.50}, {15.50, 16.50}, {19.50, 20.50}}})

	// The value of several groups is the nearest to firing.
	at := ddT0.Add(8 * time.Minute)
	got, err := monitorCondition(context.Background(), WithDatadog(noHistory{}, d), ask("svc"), at, at, true, true)
	if err != nil || len(got) != 2 || got[0].Labels["svc"] != "x" || len(got[0].Labels) != 1 || len(got[0].Samples) != 1 || got[0].Samples[0].V != 90 {
		t.Errorf("%+v %v", got, err)
	}
}

// Firings the replays before found on are gone on with under notify_by too,
// by whichever of their groups hasn't recovered.
func TestMonitorNotifyByHeld(t *testing.T) {
	const day = 24 * time.Hour
	at := func(svc, pod string, v float64) prom.Series {
		s := prom.Series{Labels: map[string]string{"svc": svc, "pod": pod}}
		for x := ddT0.Add(-3 * day); x.Before(ddT0.Add(time.Hour)); x = x.Add(time.Minute) {
			s.Samples = append(s.Samples, prom.Sample{T: x, V: v})
		}
		return s
	}
	// x's second pod is short of its recovery threshold; both of y's are past it.
	d := steady{newFilled(nil), []prom.Series{at("x", "1", 10), at("x", "2", 40), at("y", "3", 10), at("y", "4", 10), at("z", "5", 40)}}
	r := monitor(t, "avg(last_1m):avg:a.b{*} by {svc,pod} > 50", map[string]any{"thresholds": th(50, "critical_recovery", 20), "notify_by": []any{"svc"}})
	on := func(svc string) firing.Firing {
		return firing.Firing{Rule: r.Name, Labels: map[string]string{"svc": svc}, Start: ddT0.Add(-5 * day)}
	}
	ctx := WithFiring(context.Background(), map[string][]firing.Firing{r.Name: {on("x"), on("y")}})
	_, fs := Run(ctx, WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1)
	if len(fs) != 1 || fs[0].Labels["svc"] != "x" || !fs[0].Start.Equal(ddT0) || !fs[0].End.IsZero() {
		t.Errorf("%+v", fs)
	}
}

type steady struct {
	*filled
	series []prom.Series
}

func (d steady) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if strings.Contains(expr, "'count'") {
		return nil, nil
	}
	var out []prom.Series
	for _, s := range d.series {
		c := prom.Series{Labels: s.Labels}
		for _, x := range s.Samples {
			if !x.T.Before(start) && x.T.Before(end) {
				c.Samples = append(c.Samples, x)
			}
		}
		if len(c.Samples) > 0 {
			out = append(out, c)
		}
	}
	return out, nil
}

// lone are a gauge, or a count, every ten seconds with no point from 5 minutes
// to 9: p and q are high from 2 to 5, and then p is low and q high to 11; r is
// never high; s has two points alone.
func lone(high, low float64) func() map[string]map[int]float64 {
	return func() map[string]map[int]float64 {
		out := map[string]map[int]float64{"p": {}, "q": {}, "r": {}, "s": {90: 20, 250: 20}}
		for o := 0; o <= 780; o += 10 {
			m := float64(o) / 60
			if m >= 5 && m < 9 {
				continue
			}
			for _, n := range []string{"p", "q", "r"} {
				out[n][o] = low
				if n != "r" && m >= 2 && m < 5 || n == "q" && m >= 9 && m < 11 {
					out[n][o] = high
				}
			}
		}
		return out
	}
}

// What on_missing_data does when a group's data stops, as the account did.
func TestMonitorMissingAsRecorded(t *testing.T) {
	asRecorded(t, 15, []acted{
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} > 50", "", 18, "p 3-9; q 3-12"},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() > 25", "", 20, "p 3-9; q 3-9 10-12"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} < 5", "", 0, ""},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() < 5", "", 24, "p 0-1 9-10 13-; q 0-1 13-; r 0-1 5-10 13-"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} > 50", "default", 29, "p 3-9; q 3-11"},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() > 25", "default", 30, "p 2-6; q 2-6 9-12"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} < 5", "default", 0, ""},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() < 5", "default", 9, "p 0-1 6-10 14-; q 0-1 6-9 14-; r 0-1 6-10 14-; s 3-5 6-"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} > 50", "resolve", 10, "p 3-6; q 3-6 9-12"},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() > 25", "resolve", 11, "p 3-6; q 3-6 10-12"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} < 5", "resolve", 0, ""},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() < 5", "resolve", 13, "p 0-1 9-10; q 0-1; r 0-1 5-6 9-10"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} > 50", "show_no_data", 17, "p 3-9; q 3-12"},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() > 25", "show_no_data", 18, "p 3-9; q 3-9 10-12"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} < 5", "show_no_data", 0, ""},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() < 5", "show_no_data", 22, "p 0-1 9-10 13-; q 0-1 13-; r 0-1 5-10 13-"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} > 50", "show_and_notify_no_data", 23, "p 3-9; q 3-11"},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() > 25", "show_and_notify_no_data", 27, "p 2-9; q 2-12"},
		{lone(90, 10), "avg(last_1m):avg:a.b{*} by {node} < 5", "show_and_notify_no_data", 28, ""},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} by {node}.as_count() < 5", "show_and_notify_no_data", 31, "p 0-1 9-10 13-; q 0-1 13-; r 0-1 5-10 13-"},
		{lone(9, 1), "sum(last_1m):sum:a.b{*}.as_count() < 5", "default", 32, " 6-9 14-"},
		{lone(9, 1), "avg(last_1m):sum:a.b{*}.as_rate() < 0.05", "default", 35, " 6-9 14-"},
		{lone(9, 1), "sum(last_1m):sum:a.b{*} < 5", "default", 38, " 6-9 14-"},
	})
	// Two points alone in five minutes, a rate's and a gauge's, are a full
	// window too.
	alone := func(v float64) func() map[string]map[int]float64 {
		return func() map[string]map[int]float64 { return map[string]map[int]float64{"s": {90: v, 250: v}} }
	}
	asRecorded(t, 15, []acted{
		{alone(20), "sum(last_5m):sum:a.b{*} by {node}.as_rate() > 3", "full", 39, "s 5-"},
		{alone(20), "sum(last_5m):avg:a.b{*} by {node} > 30", "full", 40, "s 5-"},
	})
}

// What the account wasn't asked: a group back from No Data between the
// threshold and the recovery one has recovered, as with notify_no_data, and a
// count's empty window is a full one of 0.
func TestMonitorMissingAssumed(t *testing.T) {
	back := map[int]float64{}
	for o := 0; o < 1200; o += 10 {
		switch {
		case o < 300:
			back[o] = 90
		case o >= 600:
			back[o] = 40
		}
	}
	for missing, end := range map[string]float64{"default": 0, "show_no_data": 10} {
		r := monitor(t, "avg(last_1m):avg:a.b{*} by {node} > 50", map[string]any{
			"thresholds": th(50, "critical_recovery", 20), "on_missing_data": missing})
		_, fs := Run(context.Background(), WithDatadog(noHistory{}, newFilled(map[string]map[int]float64{"a": back})),
			[]Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(19*time.Minute), time.Minute, 1)
		if len(fs) != 1 || end == 0 != fs[0].End.IsZero() || end > 0 && math.Abs(fs[0].End.Sub(ddT0).Minutes()-end) > 1 {
			t.Errorf("%s: %+v", missing, fs)
		}
	}
	asRecorded(t, 15, []acted{{func() map[string]map[int]float64 { return map[string]map[int]float64{"a": {0: 9, 60: 9}} },
		"sum(last_1m):sum:a.b{*} by {node}.as_count() < 5", "default full", 0, "a 3-"}})
	asRecorded(t, 15, []acted{{func() map[string]map[int]float64 { return map[string]map[int]float64{"a": {0: 90, 60: 90}} },
		"sum(last_1m):sum:a.b{*} by {node}.as_rate() < 5", "default full", 0, "a 3-"}})
}

// An average of points is of each alike, however many a minute holds.
func TestMonitorRateAverage(t *testing.T) {
	uneven := func() map[string]map[int]float64 {
		return map[string]map[int]float64{"a": {0: 10, 10: 10, 20: 10, 30: 10, 40: 10, 50: 10, 60: 1000}}
	}
	for _, window := range []string{"5m", "30m"} {
		asRecorded(t, 5, []acted{ // 106/7 is 15.1
			{uneven, "avg(last_" + window + "):sum:a.b{*} by {node}.as_rate() > 16", "", 0, ""},
		})
	}
	asRecorded(t, 5, []acted{{uneven, "avg(last_5m):sum:a.b{*} by {node}.as_rate() > 15", "", 0, "a 2-"}})
}

// A group that went before it was evaluated doesn't hold on a firing that
// others of its notified tags have recovered from.
func TestMonitorNotifyByGone(t *testing.T) {
	const day = 24 * time.Hour
	at := func(pod string, from, to time.Time) prom.Series {
		s := prom.Series{Labels: map[string]string{"svc": "x", "pod": pod}}
		for x := from; x.Before(to); x = x.Add(time.Minute) {
			s.Samples = append(s.Samples, prom.Sample{T: x, V: 10})
		}
		return s
	}
	r := monitor(t, "avg(last_15m):avg:a.b{*} by {svc,pod} > 50", map[string]any{"thresholds": th(50), "require_full_window": true, "notify_by": []any{"svc"}})
	ctx := WithFiring(context.Background(), map[string][]firing.Firing{r.Name: {{Rule: r.Name, Labels: map[string]string{"svc": "x"}, Start: ddT0.Add(-5 * day)}}})
	for gone := time.Duration(0); gone < 2*time.Hour; gone += 5 * time.Minute {
		d := steady{newFilled(nil), []prom.Series{at("1", ddT0.Add(-3*day), ddT0.Add(time.Hour)), at("2", ddT0.Add(-3*day), ddT0.Add(-day-time.Hour+gone))}}
		if _, fs := Run(ctx, WithDatadog(noHistory{}, d), []Version{{Rules: []rules.Rule{r}}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1); len(fs) != 0 {
			t.Errorf("gone at %v: %+v", gone, fs)
		}
	}
}
