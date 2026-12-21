package deploys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A deploy written down says its times' zone, or the file is refused, and
// the deploy named, on one line however many are wrong.
func TestTimesSayTheirZone(t *testing.T) {
	load := func(times string) ([]Deploy, error) {
		p := filepath.Join(t.TempDir(), "deploys.yaml")
		os.WriteFile(p, []byte("deploys:\n  - labels: {service: checkout}\n    "+times+"\n"), 0o600)
		ds, _, err := Load(p)
		return ds, err
	}
	ds, err := load("start: 2026-11-10T19:00:00+09:00\n    end: 2026-11-10T10:06:00Z")
	from := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	if err != nil || len(ds) != 1 || !ds[0].Start.Equal(from) || !ds[0].End.Equal(from.Add(6*time.Minute)) {
		t.Errorf("%+v %v", ds, err)
	}
	for times, want := range map[string]string{
		"start: 2026-11-10 19:00:00":                                      "deploy 1: start: 2026-11-10 19:00:00 has no time zone",
		"start: 2026-11-10T10:00:00Z\n    end: 2026-11-10":                "deploy 1: end: 2026-11-10 has no time zone",
		"start: 2026-11-10T10:00:00Z\n    end: this morning":              "deploy 1: end: want a time such as",
		"start: 2026-11-10T10:00:00Z\n    end: [2026-11-10Z]":             "deploy 1: end: want a time such as",
		"start: 2026-11-10\n  - start: 2026-11-11\n  - start: 2026-11-12": "deploy 1: start: 2026-11-10 has no time zone",
	} {
		if ds, err := load(times); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %+v %v, want %q", times, ds, err, want)
		}
	}
	// What is no list is said to be that, not a time of what is in it.
	p := filepath.Join(t.TempDir(), "deploys.yaml")
	os.WriteFile(p, []byte("deploys:\n  checkout: {start: 2026-11-10}\n"), 0o600)
	if _, _, err := Load(p); err == nil || strings.Contains(err.Error(), "time zone") || !strings.Contains(err.Error(), "cannot unmarshal !!map") {
		t.Errorf("no list: %v", err)
	}
}
