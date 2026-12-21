package incident

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A time says its zone, or is refused: YAML reads one that doesn't in UTC,
// hours from when the clock on the wall said it.
func TestLoadTimesSayTheirZone(t *testing.T) {
	at := time.Date(2026, 10, 28, 3, 1, 0, 0, time.UTC)
	none := "has no time zone"
	for _, c := range []struct{ start, want string }{
		{"2026-10-28T12:01:00+09:00", ""},
		{`"2026-10-28T12:01:00+09:00"`, ""},
		{"2026-10-28T03:01:00Z", ""},
		{"2026-10-28T03:01:00.000Z", ""},
		{"2026-10-27t22:01:00-05:00", ""},
		{"&at 2026-10-28T12:01:00+09:00", ""},
		{"2026-10-28 12:01:00", "2026-10-28 12:01:00 " + none},
		{"2026-10-28 12:01:00.5", none},
		{"2026-10-28", "2026-10-28 " + none},
		{`!!timestamp "2026-10-28 12:01:00"`, none},
		{"2026-10-28T12:01:00", "want a time such as"},
		{`"2026-10-28 12:01:00"`, "want a time such as"},
		{"2026-10-28 12:01", "want a time such as"},
		{"2026-10-28 12:01:00 +09:00", "want a time such as"},
		{"1793156460", "want a time such as"},
		{"[2026-10-28T12:01:00Z]", "want a time such as"},
		{"", "has no start"},
		{"~", "has no start"},
	} {
		file := filepath.Join(t.TempDir(), "incidents.yaml")
		os.WriteFile(file, []byte("incidents:\n  - id: INC-1\n    start: "+c.start+"\n"), 0o600)
		incs, err := Load(file)
		switch {
		case c.want == "" && (err != nil || len(incs) != 1 || !incs[0].Start.Equal(at)):
			t.Errorf("start: %s: %+v %v, want %s", c.start, incs, err, at)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "INC-1")):
			t.Errorf("start: %s: %+v %v, want %q", c.start, incs, err, c.want)
		}
	}
}

// The end as the start, by an alias and by a merge too; an end left empty is
// none written down.
func TestLoadEndSaysItsZone(t *testing.T) {
	for body, want := range map[string]string{
		"  - {id: A, start: 2026-10-28T12:01:00Z, end: 2026-10-28 12:40:00}\n":                                                       "incident A: end: 2026-10-28 12:40:00 has no time zone",
		"  - {id: A, start: 2026-10-28T12:01:00Z, end: &d 2026-10-29}\n  - {id: B, start: *d}\n":                                     "incident A: end: 2026-10-29 has no time zone",
		"  - &a {id: A, start: 2026-10-28T12:01:00Z, labels: {on: &d 2026-10-29}}\n  - {id: B, start: *d}\n":                         "incident B: start: 2026-10-29 has no time zone",
		"  - {id: A, <<: {start: 2026-10-28 12:01:00}}\n":                                                                            "line 2: 2026-10-28 12:01:00 has no time zone",
		"  - {id: A, start: 2026-10-28T12:01:00Z, end: }\n  - {id: B, <<: {start: 2026-10-28T12:01:00Z}, end: 2026-10-28T13:00:00Z}": "",
	} {
		file := filepath.Join(t.TempDir(), "incidents.yaml")
		os.WriteFile(file, []byte("incidents:\n"+body), 0o600)
		incs, err := Load(file)
		if want == "" {
			if err != nil || len(incs) != 2 || !incs[0].End.IsZero() || incs[1].Start.IsZero() || incs[1].End.IsZero() {
				t.Errorf("%s: %+v %v", body, incs, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %+v %v, want %q", body, incs, err, want)
		}
	}
}
