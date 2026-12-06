package replay

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/sse"
)

var t0 = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

// history serves canned series by expression, over the requested range.
type history map[string][]prom.Series

func (h history) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s, ok := h[expr]
	if inner, _, isProbe := probeOf(expr); !ok && isProbe {
		// When its query last had a sample in the day to end.
		var last time.Time
		for _, x := range h[inner] {
			for _, smp := range x.Samples {
				if smp.T.After(end.Add(-24*time.Hour)) && !smp.T.After(end) && smp.T.After(last) {
					last = smp.T
				}
			}
		}
		if last.IsZero() {
			return nil, nil
		}
		return []prom.Series{{Labels: map[string]string{}, Samples: []prom.Sample{{T: end, V: float64(last.Unix())}}}}, nil
	}
	if !ok {
		return nil, errors.New("unknown expression " + expr)
	}
	var out []prom.Series
	for _, x := range s {
		y := prom.Series{Labels: x.Labels}
		for _, smp := range x.Samples {
			if !smp.T.Before(start) && !smp.T.After(end) {
				y.Samples = append(y.Samples, smp)
			}
		}
		out = append(out, y)
	}
	return out, nil
}

// values makes one series with a value per minute from t0.
func values(labels map[string]string, vs ...float64) prom.Series {
	s := prom.Series{Labels: labels}
	for i, v := range vs {
		s.Samples = append(s.Samples, prom.Sample{T: t0.Add(time.Duration(i) * time.Minute), V: v})
	}
	return s
}

func TestGrafanaRule(t *testing.T) {
	// "errors when the volume gate is open": $A * ($B >= 20), threshold > 5.
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Gated errors
        condition: C
        for: 2m
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: errors, instant: true}}
          - {refId: B, datasourceUid: gmp, model: {expr: volume, instant: true}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '$A * ($B >= 20)'}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [5]}}]}
`))
	if err != nil || rs[0].Graph == nil {
		t.Fatalf("%+v %v", rs, err)
	}
	svc := map[string]string{"service": "checkout"}
	h := history{
		// errors are high from minute 2 to 7; volume is high only from 4
		"errors": {values(svc, 0, 0, 9, 9, 9, 9, 9, 9, 0, 0)},
		"volume": {values(svc, 5, 5, 5, 5, 30, 30, 30, 30, 30, 30)},
	}
	_, fs := Run(context.Background(), h, one(rs), t0, t0.Add(9*time.Minute), time.Minute, 4)
	if len(fs) != 1 {
		t.Fatalf("firings %+v", fs)
	}
	// The condition holds from minute 4 to 7; with for: 2m it fires at 6 and
	// resolves at 8.
	if !fs[0].Start.Equal(t0.Add(6*time.Minute)) || !fs[0].End.Equal(t0.Add(8*time.Minute)) || fs[0].Labels["service"] != "checkout" {
		t.Errorf("firing %+v", fs[0])
	}
}

// A math step that pairs a labelled series with an unlabelled one doubles
// with each term; past the bound the rule's replay ends with the error,
// and the rule is marked as it is for any query that fails.
func TestGrafanaMathTooManySeries(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Doubling
        condition: C
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: both, instant: true}}
          - {refId: M, datasourceUid: __expr__, model: {type: math, expression: '` + strings.Repeat("$A + ", 40) + `$A'}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [0]}}]}
`))
	if err != nil || rs[0].Graph == nil {
		t.Fatalf("%+v %v", rs, err)
	}
	h := history{"both": {
		values(map[string]string{"service": "web"}, 1, 1, 1),
		values(nil, 1, 1, 1),
	}}
	ran, fs := Run(context.Background(), h, one(rs), t0, t0.Add(2*time.Minute), time.Minute, 4)
	if len(fs) != 0 {
		t.Errorf("firings %+v, want none", fs)
	}
	if len(ran) != 1 || !strings.Contains(ran[0].Unsupported, sse.ErrTooMany.Error()) {
		t.Errorf("the rule should fail with %q: %+v", sse.ErrTooMany, ran)
	}
}

func TestPrometheusRuleAndFailure(t *testing.T) {
	rs := []rules.Rule{
		{Name: "Down", Expr: "up == 0"},
		{Name: "Typo", Expr: "up =="},
		{Name: "Skipped", Unsupported: "classic_conditions expressions"},
	}
	h := history{"up == 0": {values(map[string]string{"job": "api"}, 0, 0, 0)}}
	ran, fs := Run(context.Background(), h, one(rs), t0, t0.Add(10*time.Minute), time.Minute, 4)
	if len(fs) != 1 || fs[0].Rule != "Down" || !fs[0].Start.Equal(t0) {
		t.Errorf("firings %+v", fs)
	}
	if len(ran) != 3 || ran[0].Unsupported != "" || ran[1].Unsupported == "" || ran[2].Unsupported != "classic_conditions expressions" {
		t.Errorf("a failed query should mark its rule, and only its rule: %+v", ran)
	}
}

func TestReduceOverMath(t *testing.T) {
	doc := func(instant string) []byte {
		return []byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Replica gap
        condition: E
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: available, instant: ` + instant + `}}
          - {refId: B, datasourceUid: gmp, relativeTimeRange: {from: 180, to: 0}, model: {expr: wanted, instant: ` + instant + `}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$B - $A'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: C, reducer: mean}}
          - refId: E
            datasourceUid: __expr__
            model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0.5]}}]}
`)
	}
	deploy := map[string]string{"deployment": "api"}
	h := history{
		"available": {values(deploy, 3, 3, 2, 3, 3, 3)}, // one replica short at minute 2 only
		"wanted":    {values(deploy, 3, 3, 3, 3, 3, 3)},
	}
	at := func(fs []firing.Firing) []int {
		var out []int
		for _, f := range fs {
			out = append(out, int(f.Start.Sub(t0)/time.Minute), int(f.End.Sub(t0)/time.Minute))
		}
		return out
	}
	// Instant inputs: the mean of one value is the value, so the gap shows
	// at minute 2 alone.
	rs, err := rules.Parse(doc("true"))
	if err != nil || rs[0].Graph.Steps["D"].Reduce == nil || rs[0].Graph.Steps["D"].Reduce.Window != 0 {
		t.Fatalf("%+v %v", rs, err)
	}
	if _, fs := Run(context.Background(), h, one(rs), t0, t0.Add(5*time.Minute), time.Minute, 4); !slices.Equal(at(fs), []int{2, 3}) {
		t.Errorf("instant: firing minutes %v, want [2 3]", at(fs))
	}
	// Range inputs over 3m: the mean over the window is 1/3 at minutes 2, 3
	// and 4, under the 0.5 threshold, so nothing fires.
	rs, _ = rules.Parse(doc("false"))
	if w := rs[0].Graph.Steps["D"].Reduce.Window; w != 3*time.Minute {
		t.Fatalf("window %s", w)
	}
	if _, fs := Run(context.Background(), h, one(rs), t0, t0.Add(5*time.Minute), time.Minute, 4); len(fs) != 0 {
		t.Errorf("range: %+v, want no firing", fs)
	}
	// A replay that starts at minute 2 still sees minutes 0 and 1 in the
	// window: the mean at 2 is 1/3 as before, not the 1 of a window cut off
	// where the replay starts.
	if _, fs := Run(context.Background(), h, one(rs), t0.Add(2*time.Minute), t0.Add(5*time.Minute), time.Minute, 4); len(fs) != 0 {
		t.Errorf("range from minute 2: %+v, want no firing", fs)
	}
}

func one(rs []rules.Rule) []Version { return []Version{{Rules: rs}} }

// minutes gives each firing as its start and end, in minutes from t0; -1
// for an end it hasn't got.
func minutes(fs []firing.Firing) [][2]int {
	var out [][2]int
	for _, f := range fs {
		end := -1
		if !f.End.IsZero() {
			end = int(f.End.Sub(t0) / time.Minute)
		}
		out = append(out, [2]int{int(f.Start.Sub(t0) / time.Minute), end})
	}
	return out
}

func TestVersions(t *testing.T) {
	svc := map[string]string{"service": "checkout"}
	ones := func(from, to int) prom.Series {
		vs := make([]float64, to+1)
		for i := from; i <= to; i++ {
			vs[i] = 1
		}
		s := values(svc, vs...)
		s.Samples = slices.DeleteFunc(s.Samples, func(x prom.Sample) bool { return x.V == 0 })
		return s
	}
	h := history{
		"errors > 5": {ones(10, 49)},
		"errors > 1": {ones(10, 49)},
		"late":       {ones(28, 49)},
		"none":       nil,
	}
	rule := func(name, expr string, forDur time.Duration) rules.Rule {
		return rules.Rule{Name: name, Group: "shop", Expr: expr, For: forDur}
	}
	// The rules change at minute 30 (at 29:20, taking effect at the next
	// step), and the period is minutes 0 to 59.
	change := t0.Add(29*time.Minute + 20*time.Second)
	for _, c := range []struct {
		name         string
		before, from []rules.Rule
		want         [][2]int
	}{
		{"unchanged: one firing, not two",
			[]rules.Rule{rule("Errors", "errors > 5", 5*time.Minute)},
			[]rules.Rule{rule("Errors", "errors > 5", 5*time.Minute)},
			[][2]int{{15, 50}}},
		{"added: pending from when it took effect",
			[]rules.Rule{rule("Other", "none", 0)},
			[]rules.Rule{rule("Other", "none", 0), rule("Errors", "errors > 5", 5*time.Minute)},
			[][2]int{{35, 50}}},
		{"taken away: resolved then",
			[]rules.Rule{rule("Errors", "errors > 5", 5*time.Minute)},
			[]rules.Rule{rule("Other", "none", 0)},
			[][2]int{{15, 30}}},
		{"Prometheus rule changed: the alert carries over",
			[]rules.Rule{rule("Errors", "errors > 5", 5*time.Minute)},
			[]rules.Rule{rule("Errors", "errors > 1", 5*time.Minute)},
			[][2]int{{15, 50}}},
		{"Prometheus rule changed while pending: pending carries over, for the new for",
			[]rules.Rule{rule("Late", "late", 10*time.Minute)},
			[]rules.Rule{rule("Late", "late", 3*time.Minute)},
			[][2]int{{31, 50}}},
		{"labels changed: a different alert",
			[]rules.Rule{rule("Errors", "errors > 5", 5*time.Minute)},
			[]rules.Rule{func() rules.Rule {
				r := rule("Errors", "errors > 5", 5*time.Minute)
				r.Labels = map[string]string{"severity": "page"}
				return r
			}()},
			[][2]int{{15, 30}, {35, 50}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, fs := Run(context.Background(), h, []Version{{Rules: c.before}, {From: change, Rules: c.from}}, t0, t0.Add(59*time.Minute), time.Minute, 4)
			if got := minutes(fs); !slices.Equal(got, c.want) {
				t.Errorf("firings %v, want %v", got, c.want)
			}
		})
	}
}

func TestAcrossDays(t *testing.T) {
	// A mean over 10m (11 points) that is above 0.5 only when the window covers both
	// sides of midnight, where one day's request ends and the next begins.
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - title: Night
        condition: E
        data:
          - {refId: A, datasourceUid: gmp, relativeTimeRange: {from: 600, to: 0}, model: {expr: x, instant: false}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '$A'}}
          - {refId: D, datasourceUid: __expr__, model: {type: reduce, expression: C, reducer: mean}}
          - refId: E
            datasourceUid: __expr__
            model: {type: threshold, expression: D, conditions: [{evaluator: {type: gt, params: [0.5]}}]}
`))
	if err != nil {
		t.Fatal(err)
	}
	midnight := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	s := prom.Series{Labels: map[string]string{"job": "batch"}}
	for m := -60; m < 60; m++ {
		v := 0.0
		if m >= -6 && m < 0 { // six minutes before midnight
			v = 1
		}
		s.Samples = append(s.Samples, prom.Sample{T: midnight.Add(time.Duration(m) * time.Minute), V: v})
	}
	h := history{"x": {s}}
	_, fs := Run(context.Background(), h, one(rs), midnight.Add(-time.Hour), midnight.Add(59*time.Minute), time.Minute, 4)
	// Grafana's range holds both its ends: 11 points. The mean is 6 of 11
	// from 23:59 to 00:04, which needs the minutes before midnight after
	// midnight; at 00:05 it is 5 of 11.
	if len(fs) != 1 || !fs[0].Start.Equal(midnight.Add(-time.Minute)) || !fs[0].End.Equal(midnight.Add(5*time.Minute)) {
		t.Errorf("firings %+v, want one from 23:59 to 00:05", fs)
	}
}

func TestGrafanaVersions(t *testing.T) {
	doc := func(threshold string, paused bool) []rules.Rule {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: g
    rules:
      - uid: errors-1
        title: Errors
        isPaused: ` + strconv.FormatBool(paused) + `
        condition: C
        for: 5m
        data:
          - {refId: A, datasourceUid: gmp, model: {expr: errors, instant: true}}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [` + threshold + `]}}]}
`))
		if err != nil {
			t.Fatal(err)
		}
		return rs
	}
	vs := make([]float64, 60)
	for i := 10; i < 50; i++ {
		vs[i] = 9
	}
	h := history{"errors": {values(map[string]string{"service": "checkout"}, vs...)}}
	change := t0.Add(30 * time.Minute)
	for _, c := range []struct {
		name      string
		threshold string
		paused    bool
		want      [][2]int
	}{
		{"unchanged: carries on", "5", false, [][2]int{{15, 50}}},
		// Grafana resets a rule's state when the rule is edited.
		{"edited: resolved, then pending afresh", "6", false, [][2]int{{15, 30}, {35, 50}}},
		{"paused: resolved, and replayed until then", "5", true, [][2]int{{15, 30}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ran, fs := Run(context.Background(), h, []Version{{Rules: doc("5", false)}, {From: change, Rules: doc(c.threshold, c.paused)}}, t0, t0.Add(59*time.Minute), time.Minute, 4)
			if got := minutes(fs); !slices.Equal(got, c.want) {
				t.Errorf("firings %v, want %v", got, c.want)
			}
			for _, r := range ran {
				if r.Unsupported != "" {
					t.Errorf("%s: %s, want it replayed", r.Name, r.Unsupported)
				}
			}
		})
	}
}

func TestInterval(t *testing.T) {
	// The condition holds from minute 2 to 8. Every minute it fires at 2
	// and resolves at 9; in a 5m group it is seen only at 5, so it fires
	// then and resolves at the next evaluation, 10.
	s := prom.Series{Labels: map[string]string{"job": "api"}}
	for m := 2; m <= 8; m++ {
		s.Samples = append(s.Samples, prom.Sample{T: t0.Add(time.Duration(m) * time.Minute), V: 1})
	}
	h := history{"up == 0": {s}}
	for _, c := range []struct {
		interval   time.Duration
		start, end int
	}{{0, 2, 9}, {5 * time.Minute, 5, 10}} {
		r := rules.Rule{Name: "Down", Expr: "up == 0", Interval: c.interval}
		_, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(time.Hour), time.Minute, 1)
		if len(fs) != 1 || !fs[0].Start.Equal(t0.Add(time.Duration(c.start)*time.Minute)) || !fs[0].End.Equal(t0.Add(time.Duration(c.end)*time.Minute)) {
			t.Errorf("interval %s: %+v, want %d to %d", c.interval, fs, c.start, c.end)
		}
	}
	// A "for" that ends between evaluations fires at the next one.
	r := rules.Rule{Name: "Down", Expr: "up == 0", Interval: 5 * time.Minute, For: 2 * time.Minute}
	if _, fs := Run(context.Background(), h, one([]rules.Rule{r}), t0, t0.Add(time.Hour), time.Minute, 1); len(fs) != 0 {
		t.Errorf("pending at 5, seen again only at 10, when it's gone: %+v", fs)
	}
}

func TestKeepAndIntervalWhenTakenAway(t *testing.T) {
	// Holds all hour; the rule is taken away at 20. Whatever its keep or
	// interval, its alert resolves then.
	s := prom.Series{Labels: map[string]string{"job": "api"}}
	for m := -10; m <= 60; m++ {
		s.Samples = append(s.Samples, prom.Sample{T: t0.Add(time.Duration(m) * time.Minute), V: 1})
	}
	h := history{"up == 0": {s}}
	for _, r := range []rules.Rule{
		{Name: "Down", Expr: "up == 0", KeepFiringFor: 10 * time.Minute},
		{Name: "Down", Expr: "up == 0", Interval: 5 * time.Minute},
	} {
		vs := []Version{{Rules: []rules.Rule{r}}, {From: t0.Add(20 * time.Minute)}}
		_, fs := Run(context.Background(), h, vs, t0, t0.Add(time.Hour), time.Minute, 1)
		if len(fs) != 1 || fs[0].End.IsZero() || fs[0].End.After(t0.Add(21*time.Minute)) {
			t.Errorf("%+v: %+v, want it resolved when taken away", r, fs)
		}
	}
}

func TestIntervalOddSeconds(t *testing.T) {
	// A period from 30 seconds past: the steps are on that grid, and a 5m
	// group's evaluations with them.
	from := t0.Add(30 * time.Second)
	s := prom.Series{Labels: map[string]string{"job": "api"}}
	for m := 0; m <= 30; m++ {
		s.Samples = append(s.Samples, prom.Sample{T: from.Add(time.Duration(m) * time.Minute), V: 1})
	}
	h := history{"up == 0": {s}}
	r := rules.Rule{Name: "Down", Expr: "up == 0", Interval: 5 * time.Minute, For: 2 * time.Minute}
	if _, fs := Run(context.Background(), h, one([]rules.Rule{r}), from, from.Add(30*time.Minute), time.Minute, 1); len(fs) != 1 {
		t.Errorf("%+v, want it to fire", fs)
	}
}

func TestLongerFromThePeriod(t *testing.T) {
	// Holding since well before the period: every "for" fires at its start,
	// as a replay would.
	s := prom.Series{Labels: map[string]string{"job": "api"}}
	for m := -180; m <= 60; m++ {
		s.Samples = append(s.Samples, prom.Sample{T: t0.Add(time.Duration(m) * time.Minute), V: 1})
	}
	alts, err := WithFor(context.Background(), history{"up == 0": {s}}, rules.Rule{Name: "Down", Expr: "up == 0"},
		[]time.Duration{5 * time.Minute, time.Hour}, t0, t0.Add(time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for d, fs := range alts {
		if len(fs) != 1 || !fs[0].Start.Equal(t0) {
			t.Errorf("for %s: %+v, want one firing from the period's start", d, fs)
		}
	}
}

// Chunks past 2262, where a Duration from the Unix epoch overflows, go on
// a day at a time to the end, and end.
func TestChunksPast2262(t *testing.T) {
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2263, 1, 1, 0, 0, 0, 0, time.UTC)
	cs := chunks(from, to, time.Minute)
	if want := int(to.Sub(from)/(24*time.Hour)) + 1; len(cs) < want-1 || len(cs) > want+1 {
		t.Fatalf("%d chunks, want about %d", len(cs), want)
	}
	for i, c := range cs {
		if c[1].Before(c[0]) || i > 0 && !c[0].After(cs[i-1][1]) {
			t.Fatalf("chunk %d: %v after %v", i, c, cs[max(0, i-1)])
		}
	}
	if !cs[len(cs)-1][1].Equal(to) {
		t.Errorf("ends at %s", cs[len(cs)-1][1])
	}
}

// A range's end: the values past the furthest round number within a fifth,
// with the other end as it is.
func TestValuesOfARange(t *testing.T) {
	svc := map[string]string{"service": "checkout"}
	h := history{"latency": {values(svc, 5, 9, 15, 25, 9)}}
	for _, c := range []struct {
		typ  string
		want []float64
	}{
		{"within_range", []float64{9, 15, 9}},     // 8 < v < 20
		{"outside_range", []float64{5, 9, 25, 9}}, // v < 12 or v > 20
	} {
		r := rules.Rule{Name: "R", Graph: &rules.Graph{Queries: map[string]string{"A": "latency"}, Cond: "C",
			Steps: map[string]rules.Step{"C": {Threshold: &rules.Threshold{Input: "A", Type: c.typ, A: 10, B: 20}}}}}
		bs := r.Bounds()
		if len(bs) != 2 {
			t.Fatalf("%s: %+v", c.typ, bs)
		}
		got, err := Values(context.Background(), h, r, bs[0], t0, t0.Add(4*time.Minute), time.Minute)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v %+v", c.typ, err, got)
		}
		var vs []float64
		for _, s := range got[0].Samples {
			vs = append(vs, s.V)
		}
		if !slices.Equal(vs, c.want) {
			t.Errorf("%s: %v, want %v", c.typ, vs, c.want)
		}
	}
}

// Fired fires a rule as a replay of it alone does.
func TestFired(t *testing.T) {
	svc := map[string]string{"service": "checkout"}
	r := rules.Rule{Name: "R", Expr: "x > 1", For: 2 * time.Minute, KeepFiringFor: time.Minute}
	// checkout holds from the start, so when it fired isn't known; search
	// from minute 3.
	search := values(map[string]string{"service": "search"}, 0, 0, 0, 5, 5, 5, 5)
	search.Samples = search.Samples[3:]
	h := history{"x > 1": {values(svc, 5, 5, 5, 5, 5), search}}
	h["x > 1"][0].Samples = slices.Delete(h["x > 1"][0].Samples, 4, 5)
	got, known, err := Fired(context.Background(), h, r, t0, t0.Add(9*time.Minute), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, want := Run(context.Background(), h, []Version{{Rules: []rules.Rule{r}}}, t0, t0.Add(9*time.Minute), time.Minute, 1)
	if len(got) != 2 || len(want) != 2 {
		t.Fatalf("%+v, as the replay: %+v", got, want)
	}
	for i := range got {
		if !got[i].Start.Equal(want[i].Start) || !got[i].End.Equal(want[i].End) {
			t.Errorf("%+v, as the replay: %+v", got[i], want[i])
		}
	}
	if len(known) != 1 || known[0].Labels["service"] != "search" {
		t.Errorf("known: %+v", known)
	}
}

// probeOf reads a probe as before asks it: its query and step.
func probeOf(expr string) (string, time.Duration, bool) {
	const pre, mid, suf = "max(max_over_time(timestamp((", "))[1d:", "]))"
	if !strings.HasPrefix(expr, pre) || !strings.HasSuffix(expr, suf) {
		return "", 0, false
	}
	body := expr[len(pre) : len(expr)-len(suf)]
	i := strings.LastIndex(body, mid)
	if i < 0 {
		return "", 0, false
	}
	step, err := time.ParseDuration(body[i+len(mid):])
	if err != nil || step <= 0 {
		return "", 0, false
	}
	return body[:i], step, true
}
