package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// serve takes --grafana-searches-time from 1s to 60s, with --grafana-searches
// alone; preflight takes serve's flags, it among them.
func TestServeGrafanaSearchesTimeFlag(t *testing.T) {
	parallel(t)
	const base = "--grafana https://g.example.com --prometheus http://p "
	for _, c := range []struct {
		args string
		want time.Duration
		says string
	}{
		{"--grafana-searches 10", 0, ""},
		{"--grafana-searches 10 --grafana-searches-time 1s", time.Second, ""},
		{"--grafana-searches-time=60s --grafana-searches=10", time.Minute, ""},
		{"--grafana-searches 10 --grafana-searches-time 999ms", 0, "want a duration from 1s to 60s"},
		{"--grafana-searches 10 --grafana-searches-time 61s", 0, "want a duration from 1s to 60s"},
		{"--grafana-searches 10 --grafana-searches-time 0", 0, "want a duration from 1s to 60s"},
		{"--grafana-searches 10 --grafana-searches-time soon", 0, "want a duration from 1s to 60s"},
		{"--grafana-searches-time 30s", 0, "it goes with --grafana-searches"},
		{"--grafana-searches 0 --grafana-searches-time 30s", 0, "it goes with --grafana-searches"},
	} {
		st, err := readServe(strings.Fields(base+c.args), true)
		switch {
		case c.says != "":
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("serve %s: %v, want it to say %q", c.args, err, c.says)
			}
		case err != nil || st.cfg.Searches == nil || st.cfg.Searches.Time != c.want:
			t.Errorf("serve %s: %v, want %v", c.args, err, c.want)
		}
	}
	rn := newFlagNames("preflight", renamedFlags, &strings.Builder{})
	if _, err := readServeWith(rn, strings.Fields(base+"--grafana-searches 10 --grafana-searches-time 40s"), true, true); err != nil {
		t.Errorf("preflight: %v", err)
	}
}

// serve.grafanaSearchesTime is --grafana-searches-time in mode serve, left
// out when empty; what isn't a string fails the chart.
func TestChartGrafanaSearchesTime(t *testing.T) {
	parallel(t)
	for _, set := range [][]string{nil, {"--set", "serve.grafanaSearchesTime="}, {"--set", "serve.grafanaSearchesTime=null"}} {
		out, err := helmTemplate(t, append(slices.Clone(serveValues), set...)...)
		if err != nil || strings.Contains(out, "--grafana-searches-time") {
			t.Errorf("%v: %v", set, err)
		}
	}
	out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", "grafanaSearches=10", "--set", "serve.grafanaSearchesTime=40s")...)
	if err != nil || !strings.Contains(out, `- "--grafana-searches-time=40s"`) {
		t.Errorf("40s: %v\n%s", err, out)
	}
	for _, bad := range []string{"serve.grafanaSearchesTime=40", "serve.grafanaSearchesTime=true", "serve.grafanaSearchesTime[0]=40s"} {
		if out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", bad)...); err == nil || !strings.Contains(out, "a duration from 1s to 60s") {
			t.Errorf("%s: %v\n%s", bad, err, out)
		}
	}
}
