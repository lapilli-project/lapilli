package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/source"
)

// The chart tells a --ruler's and an --alarms URL's kind by its host, as
// lapilli does (source.RulerKind, source.AlarmsKind), in every partition of
// AWS's.
func TestChartKinds(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("no helm")
	}
	var urls []string
	for _, x := range []struct{ region, suffix string }{
		{"eu-west-1", "amazonaws.com"},
		{"eu-west-1", "api.aws"},
		{"us-gov-west-1", "amazonaws.com"},
		{"cn-north-1", "amazonaws.com.cn"},
		{"cn-north-1", "api.amazonwebservices.com.cn"},
		{"eusc-de-east-1", "amazonaws.eu"},
		{"eusc-de-east-1", "api.amazonwebservices.eu"},
	} {
		at := x.region + "." + x.suffix
		urls = append(urls, "https://monitoring."+at, "https://monitoring-fips."+at,
			"https://vpce-1-2.monitoring."+x.region+".vpce."+x.suffix,
			"https://aps."+at+"/workspaces/ws-1", "https://vpce-1-2.aps."+x.region+".vpce."+x.suffix+"/workspaces/ws-1")
	}
	urls = append(urls, "https://monitoring.eu-west-1.amazonaws.eu.example.com", "https://monitoring.x.amazonaws.com.eu",
		"https://aps.eu-west-1.evilamazonaws.eu/workspaces/ws-1", "https://management.azure.com/subscriptions/sub-1",
		"http://mimir:8080/prometheus/config/v1/rules")

	chart := filepath.Join(t.TempDir(), "lapilli")
	if err := os.CopyFS(chart, os.DirFS(filepath.Join("..", "..", "charts", "lapilli"))); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: kinds\ndata:\n")
	for i, u := range urls {
		n, q := strconv.Itoa(i), strconv.Quote(u)
		b.WriteString("  ruler" + n + `: {{ include "lapilli.rulerKind" (dict "Values" (dict "rules" (dict "ruler" (dict "url" ` + q + `)))) | quote }}` + "\n")
		b.WriteString("  alarms" + n + `: {{ include "lapilli.alarmsKind" ` + q + ` | quote }}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(chart, "templates", "zz-kinds.yaml"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := renderChart(t, chart, append(serveValues, "--show-only", "templates/zz-kinds.yaml")...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for i, u := range urls {
		// RulerKind refuses what the chart has no kind to tell apart.
		ruler, _ := source.RulerKind(u)
		alarms, _ := source.AlarmsKind(u)
		for name, want := range map[string]string{"ruler": ruler, "alarms": alarms} {
			line := "  " + name + strconv.Itoa(i) + ": " + strconv.Quote(want) + "\n"
			if name == "ruler" && want == "" {
				continue
			}
			if !strings.Contains(out, line) {
				t.Errorf("%s of %s: want %q\n%s", name, u, want, out)
			}
		}
	}
}
