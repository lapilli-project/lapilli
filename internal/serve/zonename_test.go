package serve

import (
	"strings"
	"testing"
	"time"
)

// The foot of a page names its times' zone, never as Go does.
func TestZoneName(t *testing.T) {
	seoul, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		t.Skip("no zone database here")
	}
	for loc, want := range map[*time.Location]string{time.UTC: "UTC", seoul: "Asia/Seoul"} {
		if got := zoneName(loc, now); got != want {
			t.Errorf("%s: %q, want %q", loc, got, want)
		}
	}
	if got := zoneName(time.Local, now); got == "" || strings.Contains(got, "Local") {
		t.Errorf("the machine's own: %q", got)
	}
}
