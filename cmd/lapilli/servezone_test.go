package main

import (
	"testing"
	"time"

	"lapilli.dev/internal/verdict"
)

// serve names the machine's own zone, its days', pages' and ledger's, by
// its name; the zone --tz says stays.
func TestServeNamesItsZone(t *testing.T) {
	own := verdict.Named(time.Local)
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, own.String()},
		{[]string{"--tz", "Local"}, own.String()},
		{[]string{"--tz", "Asia/Seoul"}, "Asia/Seoul"},
	} {
		f, err := parseFlags(append([]string{"--rules", "r.yaml", "--prometheus", "http://p"}, c.args...), func(string, string) (bool, error) { return false, nil })
		if err != nil {
			t.Fatalf("%q: %v", c.args, err)
		}
		if f.loc.String() != c.want || f.opts.Zone != f.loc || f.opts.Hours.Loc != f.loc {
			t.Errorf("%q: %s, days in %s, hours in %s, want %s", c.args, f.loc, f.opts.Zone, f.opts.Hours.Loc, c.want)
		}
	}
}
