package replaydiff

import (
	"os"
	"os/exec"
	"testing"

	"lapilli.dev/internal/scenario"
)

// The chart's alerts on lapilli itself are a rule file promtool accepts, and
// do what testdata/alerts_test.yaml says over made-up series: LapilliDown,
// LapilliBehind (the cursor stopped, hourly runs, a backfill, the waits
// --catch-up-hours and --guard), LapilliNoticesFail, and the four older ones.
func TestAlertsOnLapilli(t *testing.T) {
	name := os.Getenv("PROMTOOL")
	if name == "" {
		t.Skip("PROMTOOL=/path/to/promtool checks the chart's alerts on lapilli itself")
	}
	promtool, err := scenario.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"check", "rules", "../../charts/lapilli/files/alerts.yaml"},
		{"test", "rules", "testdata/alerts_test.yaml"},
	} {
		if out, err := exec.Command(promtool, args...).CombinedOutput(); err != nil {
			t.Errorf("promtool %v: %v\n%s", args, err, out)
		}
	}
}
