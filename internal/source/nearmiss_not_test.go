package source

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// scaledValued answers a comparison under arithmetic, (x > n) * 100, as
// valued answers x > n, its values a hundred times.
type scaledValued struct{ valued }

func (h *scaledValued) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	in, ok := strings.CutSuffix(expr, ") * 100")
	if !ok {
		return h.valued.QueryRange(ctx, expr, start, end, step)
	}
	out, err := h.valued.QueryRange(ctx, strings.TrimPrefix(in, "("), start, end, step)
	for i := range out {
		for j := range out[i].Samples {
			out[i].Samples[j].V *= 100
		}
	}
	return out, err
}

// Near misses by value of a comparison under ! or inside arithmetic, read
// as a whole before: latency is 0.88 through INC-1, short of 0.9.
func TestNearMissesUnderNotAndArithmetic(t *testing.T) {
	grafana := func(math string) rules.Rule {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: m1
        title: Latency
        condition: C
        for: 5m
        noDataState: OK
        labels: {service: checkout}
        data:
          - {refId: A, datasourceUid: prom, model: {expr: latency, instant: true}}
          - {refId: B, datasourceUid: prom, model: {expr: gate, instant: true}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '` + math + `'}}
`))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%s: %+v %v", math, rs, err)
		}
		return rs[0]
	}
	promql := rules.Rule{Name: "Latency", Expr: "(latency > 0.9) * 100", For: 5 * time.Minute, Labels: map[string]string{"service": "checkout"}}
	for _, c := range []struct {
		name string
		rule rules.Rule
		op   string
		of   string
		new  float64
	}{
		// !($A <= 0.9) is $A > 0.9.
		{"under !", grafana("!($A <= 0.9)"), ">", "", 0.87},
		{"with an and", grafana("$A > 0.9 && !($B < 0.05)"), ">", "$A", 0.87},
		{"scaled", grafana("($A > 0.9) * 100"), ">", "", 0.87},
		{"PromQL", promql, ">", "latency", 0.87},
	} {
		o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"},
			RefireWithin: time.Hour, UnknownLen: time.Hour}
		tue := t0.Add(24 * time.Hour)
		incs := []incident.Incident{{ID: "INC-1", Start: tue.Add(10 * time.Hour), End: tue.Add(10*time.Hour + 30*time.Minute),
			Labels: incident.Labels{"service": {"checkout"}}}}
		h := &scaledValued{}
		versions := []replay.Version{{Rules: []rules.Rule{c.rule}}}
		known, fs := replay.Run(context.Background(), h, versions, o.From, o.To, time.Minute, 4)
		rep := verdict.Judge(known, fs, incs, o)
		if len(fs) != 0 || !rep.Incidents[0].Missed() {
			t.Fatalf("%s: fired %+v %+v", c.name, fs, known)
		}
		nms, done, err := NearMisses(context.Background(), h, versions, rep, incs, o, time.Minute, 4, nil)
		if !done || err != nil || len(nms) != 1 || nms[0].Value == nil {
			t.Errorf("%s: %v %v %+v", c.name, done, err, nms)
			continue
		}
		v := nms[0].Value
		if v.Op != c.op || v.Of != c.of || v.Bound != 0.9 || v.New != c.new {
			t.Errorf("%s: %+v", c.name, v)
		}
		if nms[0].After == nil || nms[0].After.White != 1 {
			t.Errorf("%s's cost: %+v", c.name, nms[0].After)
		}
	}
}

// ratios answers a Grafana rule's two instant queries: A is 3 for thirty
// minutes every two hours over the first three days, B 1 all along; and, in
// pod n, A is NaN, as a ratio of nothing is.
type ratios struct{}

func (ratios) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	var out []prom.Series
	for _, pod := range []string{"a", "n"} {
		s := prom.Series{Labels: map[string]string{"pod": pod}}
		for t := start; !t.After(end); t = t.Add(step) {
			on := t.Sub(t0) < 72*time.Hour && t.Sub(t0)%(2*time.Hour) < 30*time.Minute && !t.Before(t0)
			v := 0.0
			switch {
			case expr == "gate":
				v = 1
			case on && pod == "a":
				v = 3
			case on:
				v = math.NaN()
			}
			s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
		}
		out = append(out, s)
	}
	return out, nil
}

// With no record, what a Grafana math rule's firings were: under !, scaled,
// or beside a value under ||, those whose values went well past; a firing on
// NaN, which Grafana fires on, went past no bound.
func TestUnrecordedGrafanaMath(t *testing.T) {
	for _, c := range []struct {
		math   string
		bound  string
		beside bool
	}{
		{"$A > 1", "> 1", false},
		{"!($A <= 1)", "> 1", false},
		{"($A > 1) * 100", "> 1", false},
		{"$A > 1 && !($B < 0.5)", "$A > 1, $B >= 0.5", false},
		{"$A > 1 || $B > 5", "$A > 1, $B > 5", false},
		{"$A > 1 || $B == 0", "> 1", true},
	} {
		rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - orgId: 1
    name: g
    folder: f
    interval: 1m
    rules:
      - uid: m1
        title: Ratio
        condition: C
        for: 1m
        noDataState: OK
        data:
          - {refId: A, datasourceUid: prom, model: {expr: ratio, instant: true}}
          - {refId: B, datasourceUid: prom, model: {expr: gate, instant: true}}
          - {refId: C, datasourceUid: __expr__, model: {type: math, expression: '` + c.math + `'}}
`))
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			t.Fatalf("%s: %+v %v", c.math, rs, err)
		}
		o := verdict.Options{From: t0, To: t0.Add(7 * 24 * time.Hour), Lead: 15 * time.Minute, Match: []string{"service"}, RefireWithin: time.Hour, UnknownLen: time.Hour}
		versions := []replay.Version{{Rules: rs}}
		known, fs := replay.Run(context.Background(), ratios{}, versions, o.From, o.To, time.Minute, 2)
		rep := verdict.Judge(known, fs, nil, o)
		us, err := Unrecorded(context.Background(), ratios{}, versions, rep, Judged(rep.Firings), time.Minute)
		if err != nil || len(us) != 1 {
			t.Fatalf("%s: %+v %v (%d fired)", c.math, us, err, len(fs))
		}
		u := us[0]
		if u.Clear == nil || u.Bound != c.bound || u.Beside != c.beside {
			t.Errorf("%s: %+v", c.math, u)
			continue
		}
		// Pod n's firings are on NaN: none of them went past.
		n := 0
		for _, f := range rep.Firings {
			if f.Labels["pod"] == "a" {
				n++
			}
		}
		if n == 0 || n == u.Firings {
			t.Fatalf("%s: %d of %d are pod a's", c.math, n, u.Firings)
		}
		if *u.Clear != n {
			t.Errorf("%s: %d went past, want pod a's %d of %d", c.math, *u.Clear, n, u.Firings)
		}
	}
}
