package parsediff

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/promql/promqltest"
	"lapilli.dev/internal/rules"
)

// A median is Grafana's over its own points, 1s apart, each sample held until
// the next: a sample counts once for each second it was the newest. Asked at
// the scrape interval it counts once, and the middle of a series scraped
// every minute differs (a ramp over five minutes: 3.5 against 4; a spike of
// three minutes: 5 against 10). Each ask the replay writes for a median,
// with the scrape interval known, is run on Prometheus's engine against the
// oracle's Median over the engine's own 1s range query of the same series
// (docs/design/states.md, 2 and 10). A mean is the same, and asked so too
// (section 11): over a ramp or a spike of a series scraped each minute, the
// mean of the samples held for a minute each differs from the mean of the
// samples alone.

// medianRule is a rule over `m`, a window of five minutes, Grafana's 1s
// points, evaluated every interval, its reduce (or classic condition's
// reducer) fn (median or mean; a classic one's is avg), in mode, read from
// its YAML with the scrape interval known.
func medianRule(t *testing.T, fn string, classic bool, mode string, interval, scrape time.Duration) (rules.Rule, string) {
	t.Helper()
	second := `{refId: B, datasourceUid: __expr__, model: {type: reduce, expression: A, reducer: ` + fn + `, settings: {mode: "` + mode + `"}}}`
	if classic {
		ct := map[string]string{"mean": "avg"}[fn]
		if ct == "" {
			ct = fn
		}
		second = `{refId: B, datasourceUid: __expr__, model: {type: classic_conditions, conditions: [{evaluator: {type: gt, params: [7]}, operator: {type: and}, query: {params: [A]}, reducer: {type: ` + ct + `}}]}}`
	}
	rs, err := rules.Parse([]byte(fmt.Sprintf(`apiVersion: 1
groups:
  - name: g
    interval: %s
    rules:
      - title: R
        condition: B
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 300, to: 0}, model: {expr: m, instant: false, range: true, intervalMs: 1000, maxDataPoints: 43200}}
          - %s
`, interval, second)))
	if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
		t.Fatalf("%v %+v", err, rs)
	}
	r := rs[0]
	r.Scrape = scrape
	ref := "B"
	if classic {
		ref = r.Graph.Steps["B"].Classic.Conds[0].Value
	}
	return r, ref
}

func TestMedianAskedAtGrafanasStepOnPrometheusEngine(t *testing.T) { askedAtGrafanasStep(t, "median") }

// A mean, straight over the query in each mode and as a classic condition's
// avg, is asked at Grafana's 1s as a median is: Grafana's mean weighs each
// sample by the seconds it was the newest.
func TestMeanAskedAtGrafanasStepOnPrometheusEngine(t *testing.T) { askedAtGrafanasStep(t, "mean") }

func askedAtGrafanasStep(t *testing.T, fn string) {
	flat := func(n int, v string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = v
		}
		return out
	}
	spike := append(append(flat(7, "0"), flat(3, "10")...), flat(8, "0")...)
	step := append(flat(8, "0"), flat(10, "10")...)
	ramp := make([]string, 18)
	for i := range ramp {
		ramp[i] = fmt.Sprint(i + 1)
	}
	for _, sc := range []struct {
		name string
		vals []string
	}{{"ramp", ramp}, {"spike of three minutes", spike}, {"step", step}} {
		// A sample every minute, 10s past it: at 10s, 70s, 130s, …
		var b strings.Builder
		b.WriteString("load 10s\n  m{id=\"a\"} _")
		for _, v := range sc.vals {
			b.WriteString(" " + v + " _ _ _ _ _")
		}
		b.WriteString("\n")
		st := promqltest.LoadedStorage(t, b.String())
		t.Cleanup(func() { st.Close() })
		eng := promqltest.NewTestEngine(t, false, 0, 1_000_000)
		for _, c := range []struct {
			name    string
			classic bool
			mode    string
		}{{"strict", false, ""}, {"dropNN", false, "dropNN"}, {"replaceNN", false, "replaceNN"}, {"classic", true, ""}} {
			for _, interval := range []time.Duration{time.Minute, 10 * time.Second} {
				name := sc.name + "/" + c.name + "/every " + interval.String()
				t.Run(name, func(t *testing.T) {
					r, ref := medianRule(t, fn, c.classic, c.mode, interval, time.Minute)
					expr, _ := r.Graph.Expr(ref, r.AskStep(ref))
					if !strings.Contains(expr, ":1s]") {
						t.Errorf("a %s isn't asked at Grafana's 1s: %s", fn, expr)
					}
					n := 0
					for ts := int64(360); ts <= int64(60*len(sc.vals))-60; ts += int64(interval / time.Second) {
						at := time.Unix(ts, 0)
						q, err := eng.NewInstantQuery(context.Background(), st, nil, expr, at)
						if err != nil {
							t.Fatal(err)
						}
						vec, err := q.Exec(context.Background()).Vector()
						q.Close()
						if err != nil || len(vec) != 1 {
							t.Fatalf("%s: %v %v", expr, err, vec)
						}
						rq, err := eng.NewRangeQuery(context.Background(), st, nil, "m", at.Add(-5*time.Minute), at, time.Second)
						if err != nil {
							t.Fatal(err)
						}
						mat, err := rq.Exec(context.Background()).Matrix()
						rq.Close()
						if err != nil || len(mat) != 1 {
							t.Fatalf("range: %v", err)
						}
						var pts []float64
						for _, p := range mat[0].Floats {
							pts = append(pts, p.F)
						}
						want, _ := grafanaReduce(fn, c.mode, 7, pts)
						// A mean over 301 points differs in the last bits by
						// the order it is added in; a median is exact.
						tol := 0.0
						if fn == "mean" {
							tol = 1e-9 * math.Max(1, math.Abs(want))
						}
						if got := vec[0].F; !same(got, want) && math.Abs(got-want) > tol {
							t.Errorf("at %ds: the replay's ask gives %v, Grafana's %s of %d points %v\n%s", ts, got, fn, len(pts), want, expr)
						}
						n++
					}
					if n == 0 {
						t.Fatal("no evaluations")
					}
				})
			}
		}
	}
}
