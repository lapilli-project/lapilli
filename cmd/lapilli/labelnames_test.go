package main

import (
	"bytes"
	"context"
	"encoding/json"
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
