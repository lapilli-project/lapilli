package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lapilli.dev/internal/datadog"
)

// The chart's Datadog (docs/design/datadog.md): an --alarms source of a
// site's API, datadog.url (the same URL) and its keys from a Secret, mounted
// as files; no Prometheus needed for its monitors alone.
func TestChartDatadog(t *testing.T) {
	parallel(t)
	const site = "https://api.datadoghq.eu"
	source := []string{"--set", "mode=serve", "--set", "rules.alarms[0].source=dd", "--set", "rules.alarms[0].url=" + site}
	with := func(more ...string) []string { return append(append([]string{}, source...), more...) }
	keys := with("--set", "datadog.url="+site, "--set", "datadog.keysSecret.name=dd-keys")
	// and is keys and more, in a slice of its own.
	and := func(more ...string) []string { return append(slices.Clone(keys), more...) }
	m, _ := render(t, and("--set", "datadog.maxRate=600")...)
	args := m.args(t)
	for _, want := range []string{"--alarms=dd=" + site, "--datadog=" + site, "--datadog-api-key-file=/var/run/lapilli/datadog/api-key",
		"--datadog-app-key-file=/var/run/lapilli/datadog/app-key", "--datadog-max-rate=600"} {
		if !slices.Contains(args, want) {
			t.Errorf("no %s in %v", want, args)
		}
	}
	if mounts, vols := podFiles(m); mounts["datadog-keys"] != "/var/run/lapilli/datadog" || vols["datadog-keys"] != "secret dd-keys" {
		t.Errorf("the keys: %v %v", mounts, vols)
	}
	// lapilli serve takes them: its key files are read when it starts, so
	// files that are there stand in for the mounted ones.
	served := slices.Clone(args[1:])
	for i, a := range served {
		if flag, path, ok := strings.Cut(a, "=/var/run/lapilli/datadog/"); ok {
			file := filepath.Join(t.TempDir(), path)
			if err := os.WriteFile(file, []byte("made-up-key\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			served[i] = flag + "=" + file
		}
	}
	if st, err := readServe(served, true); err != nil || len(st.cfg.Alarms) != 1 {
		t.Errorf("serve refuses the chart's flags: %v\n%v", err, served)
	}
	// The keys' names in the Secret, given.
	m, _ = render(t, and("--set", "datadog.keysSecret.apiKey=a", "--set", "datadog.keysSecret.appKey=b")...)
	if args := m.args(t); !slices.Contains(args, "--datadog-api-key-file=/var/run/lapilli/datadog/a") ||
		!slices.Contains(args, "--datadog-app-key-file=/var/run/lapilli/datadog/b") {
		t.Errorf("the keys' names: %v", args)
	}
	// An access token instead.
	m, _ = render(t, with("--set", "datadog.url="+site+"/", "--set", "datadog.tokenSecret.name=dd-token")...)
	args = m.args(t)
	if !slices.Contains(args, "--datadog-token-file=/var/run/lapilli/datadog/token") ||
		slices.ContainsFunc(args, func(a string) bool {
			return strings.HasPrefix(a, "--datadog-api-key") || strings.HasPrefix(a, "--datadog-max-rate")
		}) {
		t.Errorf("a token: %v", args)
	}
	if _, vols := podFiles(m); vols["datadog-keys"] != "secret dd-token" {
		t.Errorf("the token: %v", vols)
	}
	// The cronjob's report too.
	out, err := helmTemplate(t, "--set", "prometheus.url=http://prometheus:9090", "--set", "impact=up",
		"--set", "rules.alarms[0].source=dd", "--set", "rules.alarms[0].url="+site,
		"--set", "datadog.url="+site, "--set", "datadog.keysSecret.name=dd-keys")
	if err != nil || !strings.Contains(out, "kind: CronJob") || !strings.Contains(out, `- "--datadog=`+site+`"`) ||
		!strings.Contains(out, "mountPath: /var/run/lapilli/datadog") {
		t.Errorf("the cronjob: %v\n%s", err, out)
	}
	// Nothing of Datadog's, nothing mounted.
	m, _ = render(t, "--set", "mode=serve", "--set", "prometheus.url=http://prometheus:9090", "--set", "rules.loaded=true")
	if slices.ContainsFunc(m.args(t), func(a string) bool { return strings.Contains(a, "datadog") }) {
		t.Errorf("without Datadog: %v", m.args(t))
	}
	if mounts, _ := podFiles(m); mounts["datadog-keys"] != "" {
		t.Errorf("keys mounted: %v", mounts)
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no url":           {with("--set", "datadog.keysSecret.name=k"), "go with datadog.url"},
		"another site":     {and("--set", "datadog.url=https://api.datadoghq.com"), "give the same URL"},
		"no keys":          {with("--set", "datadog.url="+site), "give one of keysSecret.name"},
		"keys and a token": {and("--set", "datadog.tokenSecret.name=t"), "give one of keysSecret.name"},
		"no alarms": {[]string{"--set", "mode=serve", "--set", "prometheus.url=http://p", "--set", "rules.loaded=true",
			"--set", "datadog.url=" + site}, "go with a rules.alarms source"},
		"a rate alone": {[]string{"--set", "mode=serve", "--set", "prometheus.url=http://p", "--set", "rules.loaded=true",
			"--set", "datadog.maxRate=600"}, "go with a rules.alarms source"},
		"a rate of none": {and("--set", "datadog.maxRate=0"), "from 3.6"},
		"a rate, a word": {and("--set", "datadog.maxRate=fast"), "from 3.6"},
		"two sites": {and("--set", "rules.alarms[1].source=other", "--set", "rules.alarms[1].url=https://api.datadoghq.com"),
			"give one source"},
		"with rules from a file": {and("--set", "rules.configMaps={r}"), "give prometheus.url"},
		"another host": {with("--set", "rules.alarms[0].url=https://api.datadoghq.com.example.org",
			"--set", "prometheus.url=http://p"), "want CloudWatch's"},
	} {
		if out, err := helmTemplate(t, c.args...); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: %v, want %q\n%s", name, err, c.want, out)
		}
	}
}

// The chart knows each of Datadog's sites that lapilli does.
func TestChartDatadogSites(t *testing.T) {
	parallel(t)
	for _, site := range []string{"datadoghq.com", "us3.datadoghq.com", "us5.datadoghq.com", "datadoghq.eu", "ap1.datadoghq.com",
		"ap2.datadoghq.com", "uk1.datadoghq.com", "ddog-gov.com", "us2.ddog-gov.com"} {
		url := "https://api." + site
		if _, err := datadog.Site(url); err != nil {
			t.Fatal(err)
		}
		if out, err := helmTemplate(t, "--set", "mode=serve", "--set", "rules.alarms[0].source=dd", "--set", "rules.alarms[0].url="+url,
			"--set", "datadog.url="+url, "--set", "datadog.tokenSecret.name=t"); err != nil {
			t.Errorf("%s: %v\n%s", site, err, out)
		}
	}
}
