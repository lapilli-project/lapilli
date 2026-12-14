package verdict

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/rules"
)

// Firings still on after a long time (docs/design/longfirings.md): an
// alert that has stayed firing for days is shown whether or not it is
// judged. It is right and nobody acts, or it is wrong and should change.

// LongFiring is an alert still firing at the end of a report's period (in
// lapilli serve, at its ledger's last run) that had been on for the
// report's LongFor or longer by then.
type LongFiring struct {
	Rule   string            `json:"rule"`
	Labels map[string]string `json:"labels,omitempty"`
	// Start is when it fired, as far as the history read shows.
	Start time.Time `json:"start"`
	// Age is how long it had been on at the end of the period: from Start
	// to the period's end, or to the ledger's last run.
	Age time.Duration `json:"age_ns"`
	// AtStart says it was already on where the history read began (the
	// period's start, or the ledger's first replayed time): it may have
	// fired before Start, and Age is the least it had been on.
	AtStart bool `json:"at_start,omitempty"`
}

// DefaultLongFiring is --long-firing unless given: longer than a weekend,
// and than the day a daily job's alert waits for its next run, three
// times over.
const DefaultLongFiring = 72 * time.Hour

// LongFiringsNamed is how many of them the text names; --json, and the
// pages, have every one.
const LongFiringsNamed = 10

// AlwaysOn reports whether a rule is meant to fire all the time, as a
// watchdog is, so that its alert being on for days says nothing: it is
// labelled severity="none" (AlwaysOnLabels), or its condition reads no
// series, as vector(1). A Grafana rule, a cloud's alarm, a New Relic
// condition and an expression that doesn't read as PromQL read something,
// as far as this can tell, and are always on by their label alone.
func AlwaysOn(r rules.Rule) bool {
	if AlwaysOnLabels(r.AlertLabels()) {
		return true
	}
	if r.Graph != nil || r.NRQL != nil || r.Cloud != "" || strings.TrimSpace(r.Expr) == "" {
		return false
	}
	sels, err := rules.Selectors(r.Expr)
	return err == nil && len(sels) == 0
}

// AlwaysOnLabels reports whether an alert's labels say it is meant to be
// on all the time: severity="none", as kube-prometheus labels its Watchdog
// and its InfoInhibitor, the second of which reads ALERTS and so a series.
func AlwaysOnLabels(labels map[string]string) bool { return labels["severity"] == "none" }

// AlwaysOnNames are the names of the rules of rs that are AlwaysOn.
func AlwaysOnNames(rs []rules.Rule) map[string]bool {
	out := map[string]bool{}
	for _, r := range rs {
		if AlwaysOn(r) {
			out[r.Name] = true
		}
	}
	return out
}

// AlwaysOnOf tells, by the rules read, whether an alert is meant to be on
// all the time: of a rule among rs, when the rule is AlwaysOn; of one that
// isn't, as firings recorded elsewhere with no rules read, when its own
// labels are AlwaysOnLabels.
func AlwaysOnOf(rs []rules.Rule) func(rule string, labels map[string]string) bool {
	read := map[string]bool{}
	for _, r := range rs {
		read[r.Name] = true
	}
	always := AlwaysOnNames(rs)
	return func(rule string, labels map[string]string) bool {
		if read[rule] {
			return always[rule]
		}
		return AlwaysOnLabels(labels)
	}
}

// StillFiringOf are, of fs, those still on at to (no end, or one after
// it) that had been on for longer or more by then, but those skip says
// are meant to be on (AlwaysOnOf; nil skips none): the longest on first. A
// firing that started at or before from was already on where the history
// read began (AtStart). longer 0 is none.
func StillFiringOf(fs []Judged, from, to time.Time, longer time.Duration, skip func(rule string, labels map[string]string) bool) []LongFiring {
	if longer <= 0 {
		return nil
	}
	var out []LongFiring
	for _, f := range fs {
		if f.Start.After(to) || !f.End.IsZero() && !f.End.After(to) || skip != nil && skip(f.Rule, f.Labels) {
			continue
		}
		if age := to.Sub(f.Start); age >= longer {
			out = append(out, LongFiring{Rule: f.Rule, Labels: f.Labels, Start: f.Start, Age: age, AtStart: !f.Start.After(from)})
		}
	}
	SortLongFirings(out)
	return out
}

// SortLongFirings puts them in the order they are shown: the longest on
// first, then by rule and labels.
func SortLongFirings(ls []LongFiring) {
	slices.SortStableFunc(ls, func(a, b LongFiring) int {
		return cmp.Or(cmp.Compare(b.Age, a.Age), strings.Compare(a.Rule, b.Rule), strings.Compare(labelsText(a.Labels), labelsText(b.Labels)))
	})
}

// Age is how long a firing has been on, as a person reads it: whole days
// past a week, days and hours past a day, else hours and minutes. Never
// translated, as durations aren't.
func Age(d time.Duration) string {
	const day = 24 * time.Hour
	switch {
	case d >= 7*day:
		return fmt.Sprintf("%dd", d/day)
	case d >= day && d%day/time.Hour == 0:
		return fmt.Sprintf("%dd", d/day)
	case d >= day:
		return fmt.Sprintf("%dd %dh", d/day, d%day/time.Hour)
	case d >= time.Minute:
		return Duration(d.Truncate(time.Minute))
	}
	return Duration(d.Truncate(time.Second))
}

// ShownLabels are the labels an alert is told apart by, as the text
// shows them: its own but alertname and severity, which its rule says,
// as {k="v", ...}, cut with an ellipsis past a line's worth.
func ShownLabels(l map[string]string) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(l)) {
		if k == "alertname" || k == "severity" {
			continue
		}
		parts = append(parts, Clean(k)+"="+fmt.Sprintf("%q", l[k]))
	}
	if len(parts) == 0 {
		return ""
	}
	s := "{" + strings.Join(parts, ", ") + "}"
	if r := []rune(s); len(r) > 120 {
		s = string(r[:118]) + "…}"
	}
	return s
}

// LongFiringText is a firing still on, in a line, as the text says it:
// its rule and labels, since when, and for how long.
func LongFiringText(say Say, l LongFiring, loc *time.Location) string {
	if say == nil {
		say = english
	}
	name := Clean(l.Rule)
	if s := ShownLabels(l.Labels); s != "" {
		name += " " + s
	}
	at := l.Start.In(loc).Format("2006-01-02 15:04")
	if l.AtStart {
		return say("%s since %s or before, %s or more", name, at, Age(l.Age))
	}
	return say("%s since %s, %s", name, at, Age(l.Age))
}

// stillFiring writes the firings still on after LongFor, whether judged or
// not: LongFiringsNamed of them, and how many more.
func stillFiring(w io.Writer, say Say, r *Report, loc *time.Location) {
	if r.LongFor <= 0 || len(r.LongFirings) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", say("Still firing after %s, whether judged or not:", Age(r.LongFor)))
	for _, l := range r.LongFirings[:min(len(r.LongFirings), LongFiringsNamed)] {
		fmt.Fprintf(w, "  %s\n", LongFiringText(say, l, loc))
	}
	if more := len(r.LongFirings) - LongFiringsNamed; more > 0 {
		fmt.Fprintf(w, "  %s\n", say("and %d more", more))
	}
}
