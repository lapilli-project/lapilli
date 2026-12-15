package serve

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// TestRecipeTotalBytes: each recipe whose pages jq reads whole stops once
// they are past MAX_BYTES together, writing nothing. MAX_PAGES bounds how
// many there are, not what they hold.
func TestRecipeTotalBytes(t *testing.T) {
	needTools(t)
	parallel(t)
	pad := strings.Repeat("x", 4000)
	item := func(n int64) string {
		return fmt.Sprintf(`{"id":"i%d","createdTime":"2026-11-02T00:00:00Z","pad":"%s"}`, n, pad)
	}
	// A page of each API's, the next one always there.
	list := func(format string) func(int64) string {
		return func(n int64) string { return fmt.Sprintf(format, item(n), n+1) }
	}
	offsets := list(`{"incidents":[%s],"more":true,"next":%d}`)
	values := list(`{"values":[%s],"links":{"next":"%d"}}`)
	numbered := list(`{"data":[%s],"pagination":{"next":%[2]d},"meta":{"next_page":%[2]d}}`)
	period := []string{"SINCE=2026-11-01T00:00:00Z", "UNTIL=2026-11-08T00:00:00Z"}
	atlassian := func(prefix string) []string {
		return []string{prefix + "_CLOUD_ID=c1", "JIRA_EMAIL=a@example.com", "COMPASS_EMAIL=a@example.com"}
	}
	for _, c := range []struct {
		script     string
		api, token string
		env        []string
		page       func(int64) string
	}{
		{"incidents/compass.sh", "COMPASS_API", "COMPASS_TOKEN_FILE", atlassian("COMPASS"), values},
		{"incidents/firehydrant.sh", "FIREHYDRANT_API", "FIREHYDRANT_TOKEN_FILE", nil, numbered},
		{"incidents/grafana-irm.sh", "GRAFANA_URL", "GRAFANA_IRM_TOKEN_FILE", nil, list(`{"incidentPreviews":[%s],"cursor":{"hasMore":true,"nextValue":"%d"}}`)},
		{"incidents/incident-io.sh", "INCIDENT_IO_API", "INCIDENT_IO_TOKEN_FILE", nil, list(`{"incidents":[%s],"pagination_meta":{"after":"%d"}}`)},
		{"incidents/jira.sh", "JIRA_URL", "JIRA_TOKEN_FILE", []string{"JIRA_EMAIL=a@example.com", "JIRA_JQL=project = OPS"}, list(`{"issues":[%s],"isLast":false,"nextPageToken":"%d"}`)},
		{"incidents/pagerduty.sh", "PAGERDUTY_API", "PAGERDUTY_TOKEN_FILE", nil, offsets},
		{"incidents/rootly.sh", "ROOTLY_API", "ROOTLY_TOKEN_FILE", nil, numbered},
		{"responses/compass.sh", "COMPASS_API", "COMPASS_TOKEN_FILE", append(atlassian("COMPASS"), period...), values},
		{"responses/grafana-irm.sh", "GRAFANA_ONCALL_API", "GRAFANA_IRM_TOKEN_FILE", append([]string{"GRAFANA_URL=https://example.grafana.net"}, period...), list(`{"results":[%s],"next":"%d"}`)},
		{"responses/jsm.sh", "JSM_API", "JIRA_TOKEN_FILE", append(atlassian("JSM"), period...), values},
		{"responses/pagerduty.sh", "PAGERDUTY_API", "PAGERDUTY_TOKEN_FILE", period, offsets},
		{"firings/datadog.sh", "DATADOG_API", "DATADOG_TOKEN_FILE", period, list(`{"data":[%s],"meta":{"page":{"after":"%d"}}}`)},
		{"firings/google-cloud.sh", "GOOGLE_MONITORING_API", "GOOGLE_TOKEN_FILE", append([]string{"GOOGLE_CLOUD_PROJECT=shop"}, period...), list(`{"alerts":[%s],"nextPageToken":"%d"}`)},
		{"firings/newrelic.sh", "NEW_RELIC_API", "NEW_RELIC_API_KEY_FILE", append([]string{"NEW_RELIC_ACCOUNT_ID=1"}, period...), func(int64) string {
			events := strings.Repeat(`{"timestamp":1793700000000},`, 999) + `{"timestamp":1793700000001}`
			return `{"data":{"actor":{"account":{"nrql":{"results":[` + events + `]}}}}}`
		}},
	} {
		t.Run(c.script, func(t *testing.T) {
			parallel(t)
			var asks atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, c.page(asks.Add(1)))
			}))
			defer srv.Close()
			env := append([]string{c.api + "=" + srv.URL, c.token + "=" + tokenFile(t, "tok"), "MAX_BYTES=10000", "MAX_PAGES=20"}, c.env...)
			var out, said strings.Builder
			cmd := exec.Command("sh", "../../recipes/"+c.script)
			cmd.Env = append(os.Environ(), env...)
			cmd.Stdout, cmd.Stderr = &out, &said
			if err := cmd.Run(); err == nil || out.String() != "" || !strings.Contains(said.String(), "more than 10000 bytes read in all") {
				t.Errorf("err=%v wrote %d bytes, said %q", err, out.Len(), said.String())
			}
			if n := asks.Load(); n > 3 {
				t.Errorf("asked %d times, though three pages are past MAX_BYTES", n)
			}
		})
	}

	// What is read for each of the incidents counts with them.
	t.Run("what is read of each incident", func(t *testing.T) {
		parallel(t)
		for _, script := range []string{"incidents/pagerduty.sh", "responses/pagerduty.sh"} {
			var asks atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/incidents" {
					fmt.Fprint(w, `{"incidents":[{"id":"P1","urgency":"high","created_at":"2026-11-02T00:00:00Z"}],"more":false}`)
					return
				}
				n := asks.Add(1)
				fmt.Fprintf(w, `{"alerts":[%s],"log_entries":[%s],"more":true}`, item(n), item(n))
			}))
			defer srv.Close()
			env := append([]string{"PAGERDUTY_API=" + srv.URL, "PAGERDUTY_TOKEN_FILE=" + tokenFile(t, "tok"), "MAX_BYTES=10000"}, period...)
			cmd := exec.Command("sh", "../../recipes/"+script)
			cmd.Env = append(os.Environ(), env...)
			said, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(said), "more than 10000 bytes read in all") || asks.Load() > 3 {
				t.Errorf("%s: err=%v after %d asks, said %q", script, err, asks.Load(), said)
			}
		}
	})

	// Those that read with a cloud's own CLI.
	t.Run("through a CLI", func(t *testing.T) {
		parallel(t)
		for _, c := range []struct{ script, cli, body string }{
			{"firings/cloudwatch.sh", "aws", `printf '{"AlarmHistoryItems":[{"pad":"` + pad + `"}],"NextToken":"%s"}' $$`},
			{"firings/azure-monitor.sh", "az", `printf '{"data":[{"pad":"` + pad + `"}],"skip_token":"%s"}' $$`},
			{"firings/oci.sh", "oci", `case "$*" in *"alarm list"*) echo '{"data":[{"id":"a"}]}' ;; *) printf '{"data":{"entries":[{"pad":"` + pad + `"}]},"opc-next-page":"%s"}' $$ ;; esac`},
		} {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, c.cli), []byte("#!/bin/sh\n"+c.body+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "../../recipes/"+c.script)
			cmd.Env = append(os.Environ(), append([]string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
				"COMPARTMENT_ID=x", "MAX_BYTES=10000", "MAX_PAGES=20"}, period...)...)
			var out, said strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &said
			if err := cmd.Run(); err == nil || out.String() != "" || !strings.Contains(said.String(), "more than 10000 bytes read in all") {
				t.Errorf("%s: err=%v wrote %d bytes, said %q", c.script, err, out.Len(), said.String())
			}
		}
	})
}
