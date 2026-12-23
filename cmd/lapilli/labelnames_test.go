package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

const namedRules = `groups:
  - name: shop
    rules:
      - alert: CheckoutErrors
        expr: flappy
        for: 1m
        labels: {priority: P1}
        annotations: {message: "{{ $labels.service }} down", runbook_url: "https://runbooks.example/x"}
`

// --severity-labels and --text-annotations are verdict's, for the report and
// the content check.
func TestVerdictLabelNames(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesFile := write(t, "rules.yaml", namedRules)
	incidents := write(t, "incidents.yaml", "incidents: []\n")

	var stdout, stderr bytes.Buffer
	check := []string{"verdict", "--rules", rulesFile, "--check-content"}
	if code := run(check, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "2 problems in 1 rule") {
		t.Fatalf("by default: exit %d: %s%s", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := run(append(check, "--severity-labels", "severity, priority", "--text-annotations=message"), &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "0 problems") {
		t.Errorf("named: exit %d: %s%s", code, stdout.String(), stderr.String())
	}

	// Without --check-content.
	for _, c := range []struct {
		flags []string
		want  string
		names []string
	}{
		{nil, "", nil},
		{[]string{"--severity-labels=priority,priority", "--severity-labels", "level"}, "P1", []string{"priority", "level"}},
	} {
		stdout.Reset()
		code := run(append([]string{"verdict", "--rules", rulesFile, "--prometheus", "http://x", "--incidents", incidents, "--tz", "UTC", "--json"}, c.flags...), &stdout, &stderr)
		var rep struct {
			Rules    []struct{ Severity string } `json:"rules"`
			Settings struct {
				SeverityLabels []string `json:"severity_labels"`
			} `json:"settings"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("%v: exit %d: %v: %s", c.flags, code, err, stderr.String())
		}
		if len(rep.Rules) != 1 || rep.Rules[0].Severity != c.want || !slices.Equal(rep.Settings.SeverityLabels, c.names) {
			t.Errorf("%v: %+v", c.flags, rep)
		}
	}
}

func TestLabelNameFlags(t *testing.T) {
	parallel(t)
	rulesFile := write(t, "rules.yaml", namedRules)
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"verdict", "--rules", rulesFile, "--severity-labels", " , "}, "want the labels a severity is in"},
		{[]string{"verdict", "--rules", rulesFile, "--severity-labels", "priority,a-b"}, `"a-b" isn't a label's name`},
		{[]string{"verdict", "--rules", rulesFile, "--text-annotations="}, "want the annotations that say what an alert is"},
		{[]string{"verdict", "--rules", rulesFile, "--text-annotations", "a b"}, `"a b" isn't an annotation's name`},
		{[]string{"verdict", "--rules", rulesFile, "--critical-severities", "P1"}, "--critical-severities"},
		{[]string{"serve", "--rules", rulesFile, "--prometheus", "http://x", "--critical-severities", ","}, "want the severities counted as critical"},
		{[]string{"serve", "--rules", rulesFile, "--prometheus", "http://x", "--critical-severities", "P1\u202e"}, "a severity is plain text"},
		{[]string{"serve", "--rules", rulesFile, "--prometheus", "http://x", "--severity-labels", "1st"}, "isn't a label's name"},
	} {
		var errs strings.Builder
		if code := run(c.args, io.Discard, &errs); code != 2 || !strings.Contains(errs.String(), c.says) {
			t.Errorf("%v: exit %d, want 2 saying %q:\n%s", c.args, code, c.says, errs.String())
		}
	}

	base := []string{"--rules", rulesFile, "--prometheus", "http://127.0.0.1:1"}
	st, err := readServe(base, true)
	if err != nil {
		t.Fatal(err)
	}
	if c := st.cfg; c.Options.SeverityLabels != nil || c.TextAnnotations != nil || c.CriticalSeverities != nil {
		t.Errorf("by default: %v %v %v", c.Options.SeverityLabels, c.TextAnnotations, c.CriticalSeverities)
	}
	st, err = readServe(append(base, "--severity-labels", "severity,priority", "--text-annotations", "message,message",
		"--critical-severities", "critical, P1", "--critical-severities=P1"), true)
	if err != nil {
		t.Fatal(err)
	}
	if c := st.cfg; !slices.Equal(c.Options.SeverityLabels, []string{"severity", "priority"}) || !slices.Equal(c.TextAnnotations, []string{"message"}) ||
		!slices.Equal(c.CriticalSeverities, []string{"critical", "P1"}) {
		t.Errorf("given: %v %v %v", c.Options.SeverityLabels, c.TextAnnotations, c.CriticalSeverities)
	}
}

// severityLabels is --severity-labels in both modes, serve.criticalSeverities
// and serve.checkContent.textAnnotations serve's flags; each a list, passed
// only when set.
func TestChartLabelNames(t *testing.T) {
	cron := []string{"--set", "prometheus.url=http://prometheus:9090", "--set", "rules.configMaps={rules}", "--set", "impact=up == 0"}
	for _, mode := range [][]string{serveValues, cron} {
		out, err := helmTemplate(t, mode...)
		if err != nil || strings.Contains(out, "--severity-labels") || strings.Contains(out, "--critical-severities") || strings.Contains(out, "--text-annotations") {
			t.Errorf("by default: %v\n%s", err, out)
		}
		out, err = helmTemplate(t, append(slices.Clone(mode), "--set", "severityLabels={severity,priority}")...)
		if err != nil || !strings.Contains(out, `- "--severity-labels=severity,priority"`) {
			t.Errorf("severityLabels: %v\n%s", err, out)
		}
	}
	out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", "serve.criticalSeverities={critical,P1}", "--set", "serve.checkContent.textAnnotations={message}")...)
	if err != nil || !strings.Contains(out, `- "--critical-severities=critical,P1"`) || !strings.Contains(out, `- "--text-annotations=message"`) {
		t.Errorf("serve's: %v\n%s", err, out)
	}
	out, err = helmTemplate(t, append(slices.Clone(serveValues), "--set", "serve.checkContent.enabled=false", "--set", "serve.checkContent.textAnnotations={message}")...)
	if err != nil || strings.Contains(out, "--text-annotations") {
		t.Errorf("with the check off: %v\n%s", err, out)
	}
	for value, says := range map[string]string{
		"severityLabels=priority":                 "severityLabels is a list",
		"serve.criticalSeverities=P1":             "serve.criticalSeverities is a list",
		"serve.checkContent.textAnnotations=text": "serve.checkContent.textAnnotations is a list",
	} {
		out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", value)...)
		if err == nil || !strings.Contains(out, says) {
			t.Errorf("%s: want a refusal: %v\n%s", value, err, out)
		}
	}
}

// --severity-order: a rule another of a louder severity always beats is
// spare, and the report says the order it went by.
func TestVerdictSeverityOrder(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesFile := write(t, "rules.yaml", `groups:
  - name: shop
    rules:
      - {alert: Fast, expr: flappy, labels: {severity: P1}}
      - {alert: Slow, expr: flappy, for: 2m, labels: {severity: P2}}
`)
	incidents := write(t, "incidents.yaml", `incidents:
  - {id: INC-1, title: Checkout down, start: 2026-11-01T21:05:00Z, end: 2026-11-01T21:10:00Z, labels: {service: checkout}}
  - {id: INC-2, title: Checkout down, start: 2026-11-01T21:15:00Z, end: 2026-11-01T21:20:00Z, labels: {service: checkout}}
`)
	for _, c := range []struct {
		flags []string
		spare bool
		order []string
	}{
		{nil, false, nil},
		{[]string{"--severity-order", "p1, P2,P3"}, true, []string{"p1", "P2", "P3"}},
		{[]string{"--severity-order=P2,P1"}, false, []string{"P2", "P1"}},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"verdict", "--rules", rulesFile, "--prometheus", "http://x", "--incidents", incidents, "--tz", "UTC", "--json"}, c.flags...), &stdout, &stderr)
		var rep struct {
			Rules []struct {
				Rule      string
				Incidents int
				Spare     bool
			} `json:"rules"`
			Settings struct {
				SeverityOrder []string `json:"severity_order"`
			} `json:"settings"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("%v: exit %d: %v: %s", c.flags, code, err, stderr.String())
		}
		got := map[string]bool{}
		for _, r := range rep.Rules {
			got[r.Rule] = r.Spare
			if r.Incidents != 2 {
				t.Errorf("%v: %s caught %d", c.flags, r.Rule, r.Incidents)
			}
		}
		if got["Fast"] || got["Slow"] != c.spare || !slices.Equal(rep.Settings.SeverityOrder, c.order) {
			t.Errorf("%v: spare %v, order %v", c.flags, got, rep.Settings.SeverityOrder)
		}
		if c.order == nil && strings.Contains(stdout.String(), "severity_order") {
			t.Errorf("by default:\n%s", stdout.String())
		}
	}
}

func TestSeverityOrderFlag(t *testing.T) {
	parallel(t)
	rulesFile := write(t, "rules.yaml", namedRules)
	many := ""
	for i := range 33 {
		many += fmt.Sprintf("s%d,", i)
	}
	for _, c := range []struct {
		flags []string
		says  string
	}{
		{[]string{"--severity-order", ""}, "want the severities from the loudest"},
		{[]string{"--severity-order", "P1,,P2"}, "want the severities from the loudest"},
		{[]string{"--severity-order", "P1,P2,"}, "want the severities from the loudest"},
		{[]string{"--severity-order", "P1,p1"}, `"p1" is named twice`},
		{[]string{"--severity-order", "P1", "--severity-order=P1"}, "named twice"},
		{[]string{"--severity-order", "P1\u202e"}, "a severity is plain text"},
		{[]string{"--severity-order", strings.Repeat("x", 65)}, "32 severities at most"},
		{[]string{"--severity-order", strings.TrimSuffix(many, ",")}, "32 severities at most"},
	} {
		for _, cmd := range [][]string{{"verdict", "--rules", rulesFile}, {"serve", "--rules", rulesFile, "--prometheus", "http://x"}, {"preflight", "--rules", rulesFile, "--prometheus", "http://x", "--offline"}} {
			var errs strings.Builder
			if code := run(append(cmd, c.flags...), io.Discard, &errs); code != 2 || !strings.Contains(errs.String(), c.says) {
				t.Errorf("%s %v: exit %d, want 2 saying %q:\n%s", cmd[0], c.flags, code, c.says, errs.String())
			}
		}
	}
	base := []string{"--rules", rulesFile, "--prometheus", "http://127.0.0.1:1"}
	st, err := readServe(base, true)
	if err != nil || st.cfg.Options.SeverityOrder != nil {
		t.Fatalf("by default: %v %v", err, st.cfg.Options.SeverityOrder)
	}
	st, err = readServe(append(base, "--severity-order", "P1,P2", "--severity-order", "P3"), true)
	if err != nil || !slices.Equal(st.cfg.Options.SeverityOrder, []string{"P1", "P2", "P3"}) {
		t.Errorf("given: %v %v", err, st.cfg.Options.SeverityOrder)
	}
}

// severityOrder is --severity-order in both modes, passed only when set.
func TestChartSeverityOrder(t *testing.T) {
	cron := []string{"--set", "prometheus.url=http://prometheus:9090", "--set", "rules.configMaps={rules}", "--set", "impact=up == 0"}
	for _, mode := range [][]string{serveValues, cron} {
		out, err := helmTemplate(t, mode...)
		if err != nil || strings.Contains(out, "--severity-order") {
			t.Errorf("by default: %v\n%s", err, out)
		}
		out, err = helmTemplate(t, append(slices.Clone(mode), "--set", "severityOrder={P1,P2,P3}")...)
		if err != nil || !strings.Contains(out, `- "--severity-order=P1,P2,P3"`) {
			t.Errorf("severityOrder: %v\n%s", err, out)
		}
		out, err = helmTemplate(t, append(slices.Clone(mode), "--set", "severityOrder=P1")...)
		if err == nil || !strings.Contains(out, "severityOrder is a list") {
			t.Errorf("a string: want a refusal: %v\n%s", err, out)
		}
	}
}
