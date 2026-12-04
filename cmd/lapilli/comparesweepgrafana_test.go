package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// grafanaBusy is a Grafana rule that fires on load over a number.
func grafanaBusy(number, forOf, extra string) string {
	return `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: checkout
    interval: 1m
    rules:
      - uid: busy
        title: CheckoutGrafanaBusy
        condition: C
        for: ` + forOf + `
        noDataState: OK
        execErrState: OK
` + extra + `        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: load, instant: true, refId: A}}
          - refId: B
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: last, refId: B}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [` + number + `]}}], refId: C}
`
}

// --compare --sweep-changed sweeps a Grafana rule's number too, as a cross
// with the rule's "for", the rule before as a row of its own.
func TestCompareSweepChangedGrafana(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return loadHistory{}, nil }
	now = func() time.Time { return t0 }
	incidents := sweepIncidentsFile(t)
	lapilli := func(before, after string, args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--compare", write(t, "before.yaml", before), "--rules", write(t, "after.yaml", after),
			"--incidents", incidents, "--step", "5m", "--since", "21d"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}
	code, out, errs := lapilli(grafanaBusy("0.9", "5m", ""), grafanaBusy("0.8", "10m", ""), "--sweep-changed", "--json")
	if code != 0 || errs != "" {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	var got struct {
		Sweeps []struct {
			Rule        string `json:"rule"`
			Grid        string `json:"grid"`
			NumberSwept bool   `json:"number_swept"`
			Rows        []struct {
				Number float64 `json:"number"`
				ForNS  int64   `json:"for_ns"`
				Now    bool    `json:"now"`
				Before bool    `json:"before"`
			} `json:"rows"`
		} `json:"sweeps"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Sweeps) != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
	sw := got.Sweeps[0]
	if sw.Rule != "CheckoutGrafanaBusy" || !sw.NumberSwept || sw.Grid != "cross" {
		t.Fatalf("sweep: %+v", sw)
	}
	nows, befores, ten, eight := 0, 0, int64(10*time.Minute), 0.8
	for _, r := range sw.Rows {
		// Its own for with each number, its own number with each for; and the
		// rule before, a row of its own.
		if r.Number != eight && r.ForNS != ten && !r.Before {
			t.Errorf("a pair off the cross: %+v", r)
		}
		if r.Now {
			nows++
			if r.Number != 0.8 || r.ForNS != ten {
				t.Errorf("the change row: %+v", r)
			}
		}
		if r.Before {
			befores++
			if r.Number != 0.9 || r.ForNS != int64(5*time.Minute) {
				t.Errorf("the before row: %+v", r)
			}
		}
	}
	if nows != 1 || befores != 1 {
		t.Errorf("%d rows are the change and %d before it: %+v", nows, befores, sw.Rows)
	}
	// In the text, with the rule before marked and the cross said.
	code, out, errs = lapilli(grafanaBusy("0.9", "5m", ""), grafanaBusy("0.8", "10m", ""), "--sweep-changed")
	i := strings.Index(out, "Around CheckoutGrafanaBusy's change")
	if code != 0 || errs != "" || i < 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errs)
	}
	for _, want := range []string{"← the change", "← before the change", "The grid is a cross, not every pair:"} {
		if !strings.Contains(out[i:], want) {
			t.Errorf("no %q in\n%s", want, out[i:])
		}
	}
	// A number alone is swept; a change of its labels, not.
	if code, out, _ = lapilli(grafanaBusy("0.9", "5m", ""), grafanaBusy("0.8", "5m", ""), "--sweep-changed"); code != 0 || !strings.Contains(out, "Around CheckoutGrafanaBusy's change") {
		t.Errorf("a number alone: exit %d\n%s", code, out)
	}
	if code, out, _ = lapilli(grafanaBusy("0.9", "5m", ""), grafanaBusy("0.8", "5m", "        labels: {team: shop}\n"), "--sweep-changed"); code != 0 || strings.Contains(out, "Around CheckoutGrafanaBusy") {
		t.Errorf("a number and labels: exit %d\n%s", code, out)
	}
}
