package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// --intervals gives each precision its range: in the text, in Markdown and
// in --json's precision_interval; not at all without it.
func TestIntervals(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesWith := func(forDur string) string {
		return `groups:
  - name: shop
    rules:
      - alert: CheckoutErrors
        expr: errors > 5
        for: ` + forDur + `
`
	}
	inPlace := write(t, "base.yaml", rulesWith("5m"))
	slower := write(t, "slower.yaml", rulesWith("2h"))
	incidents := write(t, "incidents.yaml", fmt.Sprintf("incidents:\n  - id: INC-7\n    title: Checkout down\n    start: %s\n    end: %s\n",
		t0.Add(-3*time.Hour).Format(time.RFC3339), t0.Add(-2*time.Hour).Format(time.RFC3339)))
	verdict := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--since", "14d", "--incidents", incidents}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	// One firing, one judged and caught: 1 of 1 is 100%, from 21%.
	code, plain, errs := verdict("--rules", inPlace)
	if code != 0 || !strings.Contains(plain, "100%") || strings.Contains(plain, "100% (") {
		t.Fatalf("without the flag: exit %d\n%s\n%s", code, plain, errs)
	}
	code, out, errs := verdict("--rules", inPlace, "--intervals")
	if code != 0 || !strings.Contains(out, "100% (21–100%)") {
		t.Fatalf("text: exit %d\n%s\n%s", code, out, errs)
	}
	code, plainJSON, _ := verdict("--rules", inPlace, "--json")
	if code != 0 || strings.Contains(plainJSON, "precision_interval") {
		t.Fatalf("json without the flag: exit %d\n%s", code, plainJSON)
	}
	code, out, errs = verdict("--rules", inPlace, "--intervals", "--json")
	if code != 0 {
		t.Fatalf("json: exit %d\n%s", code, errs)
	}
	var rep struct {
		Rules []struct {
			Rule string `json:"rule"`
			PI   *struct {
				Low  float64 `json:"low"`
				High float64 `json:"high"`
			} `json:"precision_interval"`
		} `json:"rules"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil || len(rep.Rules) != 1 || rep.Rules[0].PI == nil ||
		rep.Rules[0].PI.High != 1 || rep.Rules[0].PI.Low < 0.206 || rep.Rules[0].PI.Low > 0.208 {
		t.Errorf("json: %v %+v\n%s", err, rep, out)
	}

	// A comparison: both sides, as text and Markdown and JSON.
	code, out, errs = verdict("--rules", slower, "--compare", inPlace, "--intervals")
	if code != 0 || !strings.Contains(out, "100% (21–100%) → –") {
		t.Errorf("compare text: exit %d\n%s\n%s", code, out, errs)
	}
	code, out, errs = verdict("--rules", slower, "--compare", inPlace, "--intervals", "--markdown")
	if code != 0 || !strings.Contains(out, "| 100% (21–100%) → – |") {
		t.Errorf("compare markdown: exit %d\n%s\n%s", code, out, errs)
	}
	code, out, errs = verdict("--rules", slower, "--compare", inPlace, "--intervals", "--json")
	if code != 0 || strings.Count(out, `"precision_interval"`) < 2 {
		t.Errorf("compare json: exit %d\n%s\n%s", code, out, errs)
	}
	code, out, _ = verdict("--rules", slower, "--compare", inPlace, "--json")
	if code != 0 || strings.Contains(out, "precision_interval") {
		t.Errorf("compare json without the flag: exit %d\n%s", code, out)
	}
}

func TestIntervalsRefusals(t *testing.T) {
	alone(t)
	rules := write(t, "rules.yaml", "groups:\n  - name: g\n    rules:\n      - alert: A\n        expr: up == 0\n")
	incidents := write(t, "incidents.yaml", "incidents:\n  - id: INC-7\n    title: Down\n    start: 2026-10-30T10:00:00Z\n    end: 2026-10-30T11:00:00Z\n")
	for _, c := range []struct {
		args []string
		flag string
	}{
		{[]string{"--sweep", "A", "--incidents", incidents}, "--sweep"},
		{[]string{"--incident", "INC-7", "--incidents", incidents}, "--incident"},
		{[]string{"--csv"}, "--csv"},
		{[]string{"--metrics"}, "--metrics"},
		{[]string{"--check-replay"}, "--check-replay"},
		{[]string{"--check-content"}, "--check-content"},
	} {
		var out, errs strings.Builder
		args := append([]string{"verdict", "--prometheus", "http://p", "--rules", rules, "--intervals"}, c.args...)
		code := run(args, &out, &errs)
		want := "--intervals gives the precision in a report its range: it doesn't go with " + c.flag + ", which shows no precision"
		if code != 2 || !strings.Contains(errs.String(), want) {
			t.Errorf("%v: exit %d\n%s", c.args, code, errs.String())
		}
	}
	var out, errs strings.Builder
	if code := run([]string{"serve", "--intervals", "--prometheus", "http://p"}, &out, &errs); code != 2 || !strings.Contains(errs.String(), "lapilli serve doesn't take --intervals") {
		t.Errorf("serve: exit %d\n%s", code, errs.String())
	}
}

// --intervals goes with --slack-webhook-file and --push: the text report is
// sent to Slack with its ranges, and the same report goes to stdout.
func TestIntervalsSlack(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	var slack, push string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(r.URL.Path, "/services/") {
			slack = string(b)
		} else {
			push = string(b)
		}
	}))
	defer srv.Close()
	rules := write(t, "rules.yaml", "groups:\n  - name: shop\n    rules:\n      - alert: CheckoutErrors\n        expr: errors > 5\n        for: 5m\n")
	incidents := write(t, "incidents.yaml", fmt.Sprintf("incidents:\n  - id: INC-7\n    title: Checkout down\n    start: %s\n    end: %s\n",
		t0.Add(-3*time.Hour).Format(time.RFC3339), t0.Add(-2*time.Hour).Format(time.RFC3339)))
	hook := write(t, "hook", srv.URL+"/services/T0/B0/SECRET\n")
	var out, errs strings.Builder
	code := run([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--since", "14d", "--incidents", incidents, "--rules", rules,
		"--intervals", "--slack-webhook-file", hook, "--push", srv.URL}, &out, &errs)
	if code != 0 || !strings.Contains(out.String(), "100% (21–100%)") {
		t.Fatalf("stdout: exit %d\n%s\n%s", code, out.String(), errs.String())
	}
	if !strings.Contains(slack, "100% (21–100%)") {
		t.Errorf("slack text:\n%s", slack)
	}
	if !strings.Contains(push, "lapilli_rule_caught{") {
		t.Errorf("push:\n%s", push)
	}
}
