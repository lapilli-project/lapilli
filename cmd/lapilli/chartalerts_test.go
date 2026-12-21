package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const alertsFile = "../../charts/lapilli/files/alerts.yaml"

var alertNames = []string{"LapilliDown", "LapilliBehind", "LapilliNoticesFail", "LapilliRecordQuiet", "LapilliSourceQuiet", "LapilliGoalMissed", "LapilliThrottled"}

// alertRules are the rules of the PrometheusRule a rendering holds, by alert:
// the expression and the labels.
func alertRules(t *testing.T, out string) (rules map[string]struct {
	Expr   string
	Labels map[string]string
	Annot  map[string]string
}, meta map[string]any) {
	t.Helper()
	docs := chartDocs(t, out)["PrometheusRule"]
	if len(docs) != 1 {
		t.Fatalf("%d PrometheusRules:\n%s", len(docs), out)
	}
	b, err := yaml.Marshal(docs[0]["spec"])
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Groups []struct {
			Name  string
			Rules []struct {
				Alert       string
				Expr        string
				Labels      map[string]string
				Annotations map[string]string
			}
		}
	}
	if err := yaml.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	rules = map[string]struct {
		Expr   string
		Labels map[string]string
		Annot  map[string]string
	}{}
	for _, g := range spec.Groups {
		for _, r := range g.Rules {
			rules[r.Alert] = struct {
				Expr   string
				Labels map[string]string
				Annot  map[string]string
			}{r.Expr, r.Labels, r.Annotations}
		}
	}
	return rules, docs[0]["metadata"].(map[string]any)
}

// The chart's PrometheusRule is off by default and in the other mode; on, it
// holds the file's rules with the matchers put in place of job="lapilli":
// the ServiceMonitor's job and namespace, what is given, or none; the labels
// given over each alert's own; and without the alerts left out.
func TestChartPrometheusRule(t *testing.T) {
	parallel(t)
	on := append(slices.Clone(serveValues), "--set", "serve.prometheusRule.enabled=true")
	out, err := helmTemplate(t, serveValues...)
	if err != nil || strings.Contains(out, "PrometheusRule") {
		t.Errorf("by default: %v\n%s", err, out)
	}
	out, err = helmTemplate(t, "--set", "mode=cronjob", "--set", "prometheus.url=http://prometheus:9090", "--set", "rules.configMaps={rules}", "--set", "impact=up", "--set", "serve.prometheusRule.enabled=true")
	if err != nil || strings.Contains(out, "PrometheusRule") {
		t.Errorf("in the other mode: %v\n%s", err, out)
	}

	// Without a ServiceMonitor: no matcher on the job at all, and the same
	// PromQL as the file otherwise.
	out, err = helmTemplate(t, on...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rules, meta := alertRules(t, out)
	if len(rules) != len(alertNames) {
		t.Errorf("rules %d, want %d", len(rules), len(alertNames))
	}
	for _, name := range alertNames {
		r, ok := rules[name]
		if !ok {
			t.Errorf("no %s", name)
			continue
		}
		if strings.Contains(r.Expr, "job=") || strings.Contains(r.Expr, "{,") || strings.Contains(r.Expr, ",}") {
			t.Errorf("%s with no job: %s", name, r.Expr)
		}
		if r.Annot["description"] == "" || r.Annot["runbook_url"] != "https://lapilli.dev/docs/metrics/#alerts-on-lapilli-itself" {
			t.Errorf("%s annotations: %v", name, r.Annot)
		}
	}
	if e := rules["LapilliDown"].Expr; e != "absent(lapilli_serve_run_duration_seconds{})" {
		t.Errorf("LapilliDown: %s", e)
	}
	if e := rules["LapilliNoticesFail"].Expr; !strings.Contains(e, `lapilli_serve_notices_total{result="failed"}`) {
		t.Errorf("LapilliNoticesFail: %s", e)
	}
	// The templates of the annotations stay as they are for Prometheus.
	if !strings.Contains(out, "{{ $labels.to }}") || !strings.Contains(out, "{{ $labels.source }}") {
		t.Error("the annotations' {{ $labels }} are not literal")
	}
	if meta["name"] != "ops-lapilli" {
		t.Errorf("name %v", meta["name"])
	}

	// With the ServiceMonitor: the job it gives its targets, the Service's
	// name, and the release's namespace.
	sm := append(slices.Clone(on), "--set", "serve.serviceMonitor.enabled=true", "--namespace", "ops-ns")
	out, err = helmTemplate(t, sm...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rules, _ = alertRules(t, out)
	if e := rules["LapilliDown"].Expr; e != `absent(lapilli_serve_run_duration_seconds{job="ops-lapilli",namespace="ops-ns"})` {
		t.Errorf("with the ServiceMonitor: %s", e)
	}
	if e := rules["LapilliBehind"].Expr; !strings.Contains(e, `lapilli_serve_runs_held{job="ops-lapilli",namespace="ops-ns",reason="catch_up_hours"}`) {
		t.Errorf("LapilliBehind: %s", e)
	}
	if svc := chartDocs(t, out)["Service"]; len(svc) == 0 || svc[0]["metadata"].(map[string]any)["name"] != "ops-lapilli" {
		t.Errorf("serve's Service isn't named as the job is: %v", svc)
	}

	// What is given may hold what YAML reads as its own; with braces, it fails.
	out, err = helmTemplate(t, append(slices.Clone(on), "--set", `serve.prometheusRule.matchers=job=~"a: b #c"`)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rules, _ = alertRules(t, out)
	if e := rules["LapilliDown"].Expr; e != `absent(lapilli_serve_run_duration_seconds{job=~"a: b #c"})` || len(rules) != len(alertNames) {
		t.Errorf("matchers with YAML's own: %d rules, %s", len(rules), e)
	}
	if out, err = helmTemplate(t, append(slices.Clone(on), "--set-json", `serve.prometheusRule.matchers="{job=\"a\"}"`)...); err == nil || !strings.Contains(out, "without their braces") {
		t.Errorf("matchers in braces: %v\n%s", err, out)
	}

	// Matchers given are used as written, with or without the ServiceMonitor.
	for _, base := range [][]string{on, sm} {
		out, err = helmTemplate(t, append(slices.Clone(base), "--set", `serve.prometheusRule.matchers=job="lapilli"\,cluster="a"`)...)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		rules, _ = alertRules(t, out)
		if e := rules["LapilliThrottled"].Expr; e != `sum by (api) (rate(lapilli_serve_history_throttled_total{job="lapilli",cluster="a"}[1h])) > 0` {
			t.Errorf("matchers: %s", e)
		}
		if e := rules["LapilliNoticesFail"].Expr; !strings.Contains(e, `{job="lapilli",cluster="a",result="failed"}`) {
			t.Errorf("matchers: %s", e)
		}
	}

	// Labels on each alert over its own, and on the resource.
	out, err = helmTemplate(t, append(slices.Clone(on), "--set", "serve.prometheusRule.alertLabels.severity=critical", "--set", "serve.prometheusRule.alertLabels.team=infra",
		"--set", "serve.prometheusRule.alertLabels.page=1", "--set", "serve.prometheusRule.labels.release=prom")...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rules, meta = alertRules(t, out)
	for _, name := range alertNames {
		if l := rules[name].Labels; l["severity"] != "critical" || l["team"] != "infra" || l["page"] != "1" || len(l) != 3 {
			t.Errorf("%s labels %v", name, l)
		}
	}
	if meta["labels"].(map[string]any)["release"] != "prom" {
		t.Errorf("resource labels %v", meta["labels"])
	}

	// Alerts left out, by name.
	out, err = helmTemplate(t, append(slices.Clone(on), "--set", "serve.prometheusRule.without={LapilliDown,LapilliGoalMissed}")...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rules, _ = alertRules(t, out)
	if _, ok := rules["LapilliDown"]; ok || len(rules) != len(alertNames)-2 {
		t.Errorf("without: %d rules, %v", len(rules), rules["LapilliDown"])
	}
	// All of them left out is no resource, not an empty one.
	out, err = helmTemplate(t, append(slices.Clone(on), "--set", "serve.prometheusRule.without={"+strings.Join(alertNames, ",")+"}")...)
	if err != nil || strings.Contains(out, "PrometheusRule") {
		t.Errorf("all left out: %v\n%s", err, out)
	}

	// A name that isn't one of the file's, and values of the wrong type, fail
	// saying so.
	for _, c := range []struct {
		set, says string
	}{
		{"serve.prometheusRule.without={LapilliNope}", "LapilliNope isn't one of the alerts, which are LapilliDown, LapilliBehind, LapilliNoticesFail"},
		{"serve.prometheusRule.without=LapilliDown", "serve.prometheusRule.without: a list of alert names"},
		{"serve.prometheusRule.alertLabels=critical", "serve.prometheusRule.alertLabels: a map"},
		{"serve.prometheusRule.labels=prom", "serve.prometheusRule.labels: a map"},
		{"serve.prometheusRule.matchers=3", "serve.prometheusRule.matchers: text"},
	} {
		out, err := helmTemplate(t, append(slices.Clone(on), "--set", c.set)...)
		if err == nil || !strings.Contains(out, c.says) {
			t.Errorf("%s: %v, want refused saying %q\n%s", c.set, err, c.says, out)
		}
	}
	// Null is the default, as it is beside it.
	for _, set := range []string{"serve.prometheusRule.matchers=null", "serve.prometheusRule.without=null", "serve.prometheusRule.alertLabels=null", "serve.prometheusRule.labels=null"} {
		if out, err := helmTemplate(t, append(slices.Clone(on), "--set", set)...); err != nil || !strings.Contains(out, "kind: PrometheusRule") {
			t.Errorf("%s: %v\n%s", set, err, out)
		}
	}
	if out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", "serve.prometheusRule=null")...); err != nil || strings.Contains(out, "PrometheusRule") {
		t.Errorf("serve.prometheusRule=null: %v\n%s", err, out)
	}
}

// Values with no prometheusRule at all, as a release before it kept them
// with --reuse-values, or as a values file of the chart's own marker that
// lacks it, still render, and turn on with the one key.
func TestChartPrometheusRuleAbsentKeys(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("no helm")
	}
	if _, err := os.Stat(alertsFile); err != nil {
		t.Fatal(err)
	}
	chart := renamedChart(t, "")
	path := filepath.Join(chart, "values.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)  # A Prometheus Operator PrometheusRule.*?    matchers: ""\n`)
	if !block.Match(b) {
		t.Fatal("values.yaml: no serve.prometheusRule block to take out")
	}
	if err := os.WriteFile(path, block.ReplaceAll(b, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	base := []string{"--set", "mode=serve", "--set", "rules.configMaps={r}", "--set", "prometheus.url=http://prometheus:9090"}
	out, err := renderChart(t, chart, base...)
	if err != nil || strings.Contains(out, "kind: PrometheusRule") || !strings.Contains(out, "kind: Deployment") {
		t.Fatalf("without the key: %v\n%s", err, out)
	}
	out, err = renderChart(t, chart, append(base, "--set", "serve.prometheusRule.enabled=true", "--set", "serve.serviceMonitor.enabled=true")...)
	if err != nil || strings.Count(out, "kind: PrometheusRule") != 1 || !strings.Contains(out, `job="ops-lapilli",namespace="default"`) {
		t.Errorf("turned on with one key: %v\n%s", err, out)
	}
}

// Every selector of a lapilli metric in the file has the job's matcher
// first in its braces, which the chart puts matchers in place of; every
// metric a rule names is one the code has; and the page of metrics holds
// the file's text.
func TestAlertsFile(t *testing.T) {
	parallel(t)
	file := readDoc(t, alertsFile)
	var spec struct {
		Groups []struct {
			Name  string
			Rules []struct {
				Alert       string
				Expr        string
				For         string
				Labels      map[string]string
				Annotations map[string]string
			}
		}
	}
	if err := yaml.Unmarshal([]byte(file), &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Groups) != 1 || spec.Groups[0].Name != "lapilli" {
		t.Fatalf("groups: %+v", spec.Groups)
	}
	var got []string
	code := codeMatches(t, regexp.MustCompile(`\b(lapilli_[a-z_]+)`), "internal", "cmd")
	metric := regexp.MustCompile(`\b(lapilli_[a-z_]+)\b(\{[^}]*\})?`)
	for _, r := range spec.Groups[0].Rules {
		got = append(got, r.Alert)
		if r.Labels["severity"] == "" || r.Annotations["summary"] == "" || r.Annotations["description"] == "" ||
			r.Annotations["runbook_url"] != "https://lapilli.dev/docs/metrics/#alerts-on-lapilli-itself" {
			t.Errorf("%s: labels %v, annotations %v", r.Alert, r.Labels, r.Annotations)
		}
		ms := metric.FindAllStringSubmatch(r.Expr, -1)
		if len(ms) == 0 {
			t.Errorf("%s names no metric", r.Alert)
		}
		for _, m := range ms {
			if !slices.Contains(code, m[1]) {
				t.Errorf("%s names %s, which the code doesn't have", r.Alert, m[1])
			}
			if !strings.HasPrefix(m[2], `{job="lapilli"}`) && !strings.HasPrefix(m[2], `{job="lapilli",`) {
				t.Errorf("%s: %s%s has no job matcher first", r.Alert, m[1], m[2])
			}
		}
		// The alert's template of a label is one the expression keeps.
		for _, a := range []string{"summary", "description"} {
			for _, l := range regexp.MustCompile(`\$labels\.([a-z_]+)`).FindAllStringSubmatch(r.Annotations[a], -1) {
				if !regexp.MustCompile(`\b` + l[1] + `\b`).MatchString(r.Expr) {
					t.Errorf("%s's %s uses $labels.%s, which its expression doesn't keep", r.Alert, a, l[1])
				}
			}
		}
	}
	if !slices.Equal(got, alertNames) {
		t.Errorf("alerts %v, want %v", got, alertNames)
	}

	// docs/metrics.md shows the file as it is.
	page := readDoc(t, filepath.Join("..", "..", "docs", "metrics.md"))
	_, after, ok := strings.Cut(page, "## Alerts on Lapilli itself")
	if !ok {
		t.Fatal("docs/metrics.md has no section on alerts")
	}
	_, block, ok := strings.Cut(after, "```yaml\n")
	if !ok {
		t.Fatal("no YAML block in the section")
	}
	block, _, _ = strings.Cut(block, "```\n")
	if block != file {
		t.Error("docs/metrics.md's rules are not charts/lapilli/files/alerts.yaml: copy the file into the block")
	}
}
