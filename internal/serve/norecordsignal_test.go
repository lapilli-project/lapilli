package serve

import (
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// Errors is tied by an entry to payments alone, which keeps no record: its
// firings with no incident or window of it before them are unjudged, and
// the report, the pages and the weekly digest say what judges them.
func TestUnjudgedNoRecordSignalSaidOfStandIn(t *testing.T) {
	parallel(t)
	dir, file := unnamedFirst(t)
	var logs logBuffer
	named := func(c *Config) {
		c.Signals = []ledger.SignalDef{{Name: "impact", Expr: "impact > 1", For: 5 * time.Minute, Record: true}, paymentsSignal}
		c.ImpactRules = paymentsOnly
	}
	s := restarted(t, dir, file, &sigHistory{}, &logs, named)
	rep, fs := errorsFirings(t, s)
	if rep.UnjudgedNoRecordSignal != len(fs) || rep.Unjudged < len(fs) {
		t.Errorf("the report: %d of %d unjudged by a signal that keeps no record, want the %d firings of Errors", rep.UnjudgedNoRecordSignal, rep.Unjudged, len(fs))
	}
	for _, r := range rep.Rules {
		if want := map[bool]int{true: len(fs)}[r.Rule == "Errors"]; r.UnjudgedNoRecordSignal != want {
			t.Errorf("%s: %d, want %d", r.Rule, r.UnjudgedNoRecordSignal, want)
		}
	}
	// The pages: the new sentence; none of the wrong reason.
	for _, path := range []string{"/rules/Errors", "/rules?weeks=12", "/"} {
		_, body, _ := get(t, s.Handler(), path)
		if !strings.Contains(body, "whose only signals keep no record") || !strings.Contains(body, "judged: false") || !strings.Contains(body, "Write incidents down") {
			t.Errorf("%s doesn't say what judges the firings of a stand-in signal, with the way to write incidents down", path)
		}
		if strings.Contains(body, "No incident written down for the weeks it fired") || strings.Contains(body, "nothing judges") {
			t.Errorf("%s gives the wrong reason for the firings of a stand-in signal", path)
		}
	}
}

// The weekly digest's line says, of firings no incident can judge, that no
// signal that keeps a record did either, not that no incident was written
// down.
func TestDigestSaysNoRecordSignal(t *testing.T) {
	parallel(t)
	rules := []verdict.RuleResult{{Unjudged: 3, UnjudgedNoRecordSignal: 3}}
	noRecord, byNothing := unjudgedWhy(rules)
	if noRecord || byNothing {
		t.Errorf("firings of a rule judged only by a signal that keeps no record are not told as waiting for an incident: %v %v", noRecord, byNothing)
	}
	line := (&sentLine{Notifications: 9, Rules: 1, ForNothing: 5, Unjudged: true, BySignal: true, Pages: &sentPages{Pages: 2, Rules: 1, ForNothing: 2}}).text("en")
	for _, not := range []string{"no incident written down", "judged by nothing"} {
		if strings.Contains(line, not) {
			t.Errorf("%q in %q", not, line)
		}
	}
	if !strings.Contains(line, "a signal that keeps a record") {
		t.Errorf("%q", line)
	}
	for _, l := range []string{"ko", "ja", "es"} {
		if got := (&sentLine{Notifications: 9, Rules: 1, ForNothing: 5, Unjudged: true, BySignal: true}).text(l); strings.Contains(got, "%!") || got == "" {
			t.Errorf("%s: %q", l, got)
		}
	}
}
