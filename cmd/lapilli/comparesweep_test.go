package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const sweepBefore = `groups:
  - name: shop
    rules:
      - alert: CheckoutBusy
        expr: load > 0.9
        for: 5m
        labels: {severity: page}
      - alert: CheckoutLabelled
        expr: load > 0.9
        for: 5m
      - alert: CheckoutExpr
        expr: load > 0.9 and load < 5
        for: 5m
`

const sweepAfter = `groups:
  - name: shop
    rules:
      - alert: CheckoutBusy
        expr: load > 0.8
        for: 10m
        labels: {severity: page}
      - alert: CheckoutLabelled
        expr: load > 0.9
        for: 5m
        labels: {team: shop}
      - alert: CheckoutExpr
        expr: load > 0.9 and load < 6
        for: 5m
`

// --compare --sweep-changed sweeps the numbers around the rules a change
// tunes, in the text, the Markdown and the JSON, and says what it won't.
func TestCompareSweepChanged(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return loadHistory{}, nil }
	now = func() time.Time { return t0 }
	before := write(t, "before.yaml", sweepBefore)
	after := write(t, "after.yaml", sweepAfter)
	incidents := sweepIncidentsFile(t)
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--compare", before, "--rules", after, "--incidents", incidents, "--step", "5m", "--since", "21d"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	t.Run("text", func(t *testing.T) {
		if _, off, _ := lapilli(); strings.Contains(off, "Around") {
			t.Errorf("without --sweep-changed there is a sweep:\n%s", off)
		}
		code, out, errs := lapilli("--sweep-changed")
		i := strings.Index(out, "Around CheckoutBusy's change")
		if code != 0 || errs != "" || i < 0 {
			t.Fatalf("exit %d\n%s\n%s", code, out, errs)
		}
		for _, want := range []string{"← the change", "← before the change", "vs the change", "1 rule swept around its change"} {
			if !strings.Contains(out[i:], want) {
				t.Errorf("no %q in\n%s", want, out[i:])
			}
		}
		// Only the rule that tunes: not a label alone, not another expression.
		if strings.Contains(out[i:], "Around CheckoutLabelled") || strings.Contains(out[i:], "Around CheckoutExpr") {
			t.Errorf("a rule that doesn't tune was swept:\n%s", out[i:])
		}
	})

	t.Run("json", func(t *testing.T) {
		code, out, errs := lapilli("--sweep-changed", "--json")
		if code != 0 || errs != "" {
			t.Fatalf("exit %d\n%s\n%s", code, out, errs)
		}
		var got struct {
			Sweeps []struct {
				Rule string `json:"rule"`
				Rows []struct {
					Number float64 `json:"number"`
					ForNS  int64   `json:"for_ns"`
					Now    bool    `json:"now"`
					Before bool    `json:"before"`
				} `json:"rows"`
			} `json:"sweeps"`
			More    int  `json:"sweeps_more"`
			Cut     bool `json:"sweeps_cut"`
			Summary struct {
				Sweeps *struct {
					Swept  int `json:"swept"`
					Better int `json:"better"`
					More   int `json:"more"`
				} `json:"sweeps"`
			} `json:"summary"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if len(got.Sweeps) != 1 || got.Sweeps[0].Rule != "CheckoutBusy" || got.More != 0 || got.Cut || got.Summary.Sweeps == nil || got.Summary.Sweeps.Swept != 1 {
			t.Fatalf("sweeps: %+v\n%s", got, out)
		}
		nows, befores := 0, 0
		for _, r := range got.Sweeps[0].Rows {
			if r.Now {
				nows++
				if r.Number != 0.8 || r.ForNS != int64(10*time.Minute) {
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
			t.Errorf("%d rows are the change and %d before it: %+v", nows, befores, got.Sweeps[0].Rows)
		}
		if _, off, _ := lapilli("--json"); strings.Contains(off, `"sweeps"`) {
			t.Errorf("without --sweep-changed the JSON has sweeps:\n%s", off)
		}
	})

	t.Run("markdown and redaction", func(t *testing.T) {
		code, out, errs := lapilli("--sweep-changed", "--markdown")
		for _, w := range []string{"#### Around the changed rules", "\n\nAround `CheckoutBusy`'s change\n\n", "← before the change", "`sweeps`"} {
			if w == "`sweeps`" {
				w = `"sweeps":{"swept":1,`
			}
			if code != 0 || !strings.Contains(out, w) {
				t.Errorf("--markdown: exit %d, no %q in\n%s\n%s", code, w, out, errs)
			}
		}
		if code, out, errs = lapilli("--sweep-changed", "--redact"); code != 0 || strings.Contains(out, "CheckoutBusy") || !strings.Contains(out, "Around ") {
			t.Errorf("--redact: exit %d\n%s\n%s", code, out, errs)
		}
	})

	t.Run("refused", func(t *testing.T) {
		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{"--sweep", "CheckoutBusy"}, "--sweep tries"},
			{[]string{"--metrics"}, "doesn't go with --metrics"},
			{[]string{"--csv"}, "--csv writes"},
			{[]string{"--incident", "INC-4"}, "--sweep-changed"},
		} {
			code, _, errs := lapilli(append([]string{"--sweep-changed"}, c.args...)...)
			if code == 0 || !strings.Contains(errs, c.want) {
				t.Errorf("%v: exit %d\n%s", c.args, code, errs)
			}
		}
		var out, errs strings.Builder
		if code := run([]string{"verdict", "--prometheus", "http://p", "--rules", after, "--incidents", incidents, "--sweep-changed"}, &out, &errs); code == 0 || !strings.Contains(errs.String(), "goes with --compare") {
			t.Errorf("without --compare: exit %d\n%s", code, errs.String())
		}
		if code := run([]string{"verdict", "--prometheus", "http://p", "--compare", before, "--rules", after, "--sweep-changed"}, &out, &errs); code == 0 || !strings.Contains(errs.String(), "give the incidents") {
			t.Errorf("without incidents: exit %d\n%s", code, errs.String())
		}
	})
}
