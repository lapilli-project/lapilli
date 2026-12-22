package main

import (
	"slices"
	"strings"
	"testing"
)

// The chart's New Relic (docs/design/newrelic.md): an --alarms source of
// NerdGraph, newrelic.url (the same URL) and its user key from a Secret,
// mounted as a file; no Prometheus needed for them alone. lapilli serve
// takes the flags the chart gives it.
func TestChartNewRelic(t *testing.T) {
	parallel(t)
	const acct = "https://api.newrelic.com/graphql?account=42"
	nr := []string{"--set", "mode=serve", "--set", "rules.alarms[0].source=newrelic-prod", "--set", "rules.alarms[0].url=" + acct,
		"--set", "newrelic.url=" + acct, "--set", "newrelic.tokenSecret.name=nr-key", "--set", "newrelic.requests=120"}
	m, _ := render(t, nr...)
	args := m.args(t)
	for _, want := range []string{"--alarms=newrelic-prod=" + acct, "--newrelic=" + acct, "--newrelic-key-file=/var/run/lapilli/newrelic/token", "--newrelic-requests=120"} {
		if !slices.Contains(args, want) {
			t.Errorf("no %s in %v", want, args)
		}
	}
	if mounts, vols := podFiles(m); mounts["newrelic-key"] != "/var/run/lapilli/newrelic" || vols["newrelic-key"] != "secret nr-key" {
		t.Errorf("the key: %v %v", mounts, vols)
	}
	// lapilli serve takes them (the key file is read when it starts).
	if st, err := readServe(args[1:], true); err != nil || len(st.cfg.Alarms) != 1 {
		t.Errorf("serve refuses the chart's flags: %v\n%v", err, args)
	}
	// Beside Prometheus's rules, and the cronjob's report too.
	out, err := helmTemplate(t, "--set", "prometheus.url=http://prometheus:9090", "--set", "impact=up",
		"--set", "rules.alarms[0].source=newrelic-prod", "--set", "rules.alarms[0].url="+acct,
		"--set", "newrelic.url="+acct, "--set", "newrelic.tokenSecret.name=nr-key")
	if err != nil || !strings.Contains(out, "kind: CronJob") || !strings.Contains(out, `- "--newrelic-key-file=/var/run/lapilli/newrelic/token"`) ||
		!strings.Contains(out, "mountPath: /var/run/lapilli/newrelic") || strings.Contains(out, "--newrelic-requests") {
		t.Errorf("the cronjob: %v\n%s", err, out)
	}
	// Nothing of New Relic's, nothing mounted.
	if m, _ := render(t, "--set", "mode=serve", "--set", "prometheus.url=http://prometheus:9090", "--set", "rules.loaded=true"); slices.ContainsFunc(m.args(t), func(a string) bool { return strings.Contains(a, "newrelic") }) {
		t.Errorf("without New Relic: %v", m.args(t))
	} else if mounts, _ := podFiles(m); mounts["newrelic-key"] != "" {
		t.Errorf("a key mounted: %v", mounts)
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no url":         {[]string{"--set", "mode=serve", "--set", "rules.alarms[0].source=nr", "--set", "rules.alarms[0].url=" + acct, "--set", "newrelic.tokenSecret.name=k"}, "go with newrelic.url"},
		"another URL":    {append(append([]string{}, nr...), "--set", "newrelic.url=https://api.newrelic.com/graphql?account=43"), "give the same URL"},
		"no key":         {[]string{"--set", "mode=serve", "--set", "rules.alarms[0].source=nr", "--set", "rules.alarms[0].url=" + acct, "--set", "newrelic.url=" + acct}, "newrelic.tokenSecret.name"},
		"no alarms":      {[]string{"--set", "mode=serve", "--set", "prometheus.url=http://p", "--set", "rules.loaded=true", "--set", "newrelic.url=" + acct}, "go with a rules.alarms source"},
		"requests":       {append(append([]string{}, nr...), "--set", "newrelic.requests=-5"), "1 to 3000"},
		"requests, many": {append(append([]string{}, nr...), "--set", "newrelic.requests=3001"), "1 to 3000"},
		"two accounts": {append(append([]string{}, nr...), "--set", "rules.alarms[1].source=other",
			"--set", "rules.alarms[1].url=https://api.eu.newrelic.com/graphql?account=7"), "give one source"},
		"with rules from a file": {[]string{"--set", "mode=serve", "--set", "rules.configMaps={r}", "--set", "rules.alarms[0].source=nr", "--set", "rules.alarms[0].url=" + acct,
			"--set", "newrelic.url=" + acct, "--set", "newrelic.tokenSecret.name=k"}, "give prometheus.url"},
	} {
		if out, err := helmTemplate(t, c.args...); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: %v, want %q\n%s", name, err, c.want, out)
		}
	}
}
