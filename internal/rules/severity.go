package rules

import "slices"

// SeverityLabel is the label a severity is read from by default, and the
// one a cloud's alarm is given its own severity in.
const SeverityLabel = "severity"

// SeverityOf is the severity labels say: the first of the labels names
// (--severity-labels) that has a value, and SeverityLabel's, read last
// when names doesn't place it. With no names it is SeverityLabel's alone.
//
// It is for what is shown and counted. What tells one recorded rule from
// another in the ledger, and an alarm's two priorities apart, is the
// severity label itself, whatever names are given: a history isn't split,
// nor joined, by a flag.
func SeverityOf(labels map[string]string, names []string) string {
	for _, n := range names {
		if v := labels[n]; v != "" {
			return v
		}
	}
	if slices.Contains(names, SeverityLabel) {
		return ""
	}
	return labels[SeverityLabel]
}
