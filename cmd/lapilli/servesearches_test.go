package main

import (
	"slices"
	"strings"
	"testing"
)

// serve takes --grafana-searches: what it says reaches the server, and 0, or
// none, is none.
func TestServeGrafanaSearchesFlags(t *testing.T) {
	parallel(t)
	const base = "--grafana https://g.example.com --prometheus http://p "
	for args, want := range map[string][2]int{
		"": {}, "--grafana-searches 0": {},
		"--grafana-searches 10":                               {10, defaultSearchesPerRule},
		"--grafana-searches=10 --grafana-searches-per-rule 5": {10, 5},
	} {
		st, err := readServe(strings.Fields(base+args), true)
		if err != nil {
			t.Fatalf("serve %s: %v", args, err)
		}
		var got [2]int
		if s := st.cfg.Searches; s != nil && s.New != nil {
			got = [2]int{s.Most, s.PerRule}
		}
		if got != want {
			t.Errorf("serve %s: %v, want %v", args, got, want)
		}
	}
}

// grafanaSearches and grafanaSearchesPerRule are passed in both modes, only
// when above 0; a wrong shape fails the chart.
func TestChartGrafanaSearches(t *testing.T) {
	parallel(t)
	for _, mode := range [][]string{serveValues, {"--set", "prometheus.url=http://prometheus:9090", "--set", "rules.configMaps={rules}", "--set", "impact=up == 0"}} {
		for _, set := range [][]string{nil, {"--set", "grafanaSearches=0"}, {"--set", "grafanaSearches=null"}} {
			out, err := helmTemplate(t, append(slices.Clone(mode), set...)...)
			if err != nil || strings.Contains(out, "--grafana-searches") {
				t.Errorf("%v %v: %v", mode, set, err)
			}
		}
		out, err := helmTemplate(t, append(slices.Clone(mode), "--set", "grafanaSearches=100000000", "--set", "grafanaSearchesPerRule=500")...)
		if err != nil || !strings.Contains(out, "--grafana-searches=100000000") || !strings.Contains(out, "--grafana-searches-per-rule=500") {
			t.Errorf("%v: %v\n%s", mode, err, out)
		}
		for _, bad := range []string{"grafanaSearches=-1", "grafanaSearches=1.5", "grafanaSearches=many", "grafanaSearches=true", "grafanaSearchesPerRule=100000001"} {
			if out, err := helmTemplate(t, append(slices.Clone(mode), "--set", bad)...); err == nil || !strings.Contains(out, "whole number of evaluations") {
				t.Errorf("%v %s: %v\n%s", mode, bad, err, out)
			}
		}
	}
}
