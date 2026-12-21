package main

import (
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

// ownMetric is verdict.Options.OwnMetric for the rules replayed and the
// impact signals read (docs/design/ownmetric.md): which metrics a rule's
// condition and a signal's expression both read, with the recording rules
// the rules' files held, so that a recorded series is what its recording
// reads. Both are read through the one history lapilli verdict is given, so
// they are of one data source; a rule that isn't PromQL reads none.
//
// The rules replayed as several versions (--rules with a history) are all
// held to it: the names are those every version of the rule shares, as the
// version in effect at a firing's start isn't known to the judgement (a
// firing carried across a change of the rules is the new version's, and
// Options.Versions don't say when each took effect): a catch judged so by
// one version alone is missed. Nil when no signal is read or no rule is.
func (f *verdictFlags) ownMetric(versions []replay.Version) func(rule, signal string) []string {
	exprs := map[string]string{}
	if f.opts.Signals.Named() {
		for _, s := range f.signals {
			exprs[s.name] = s.expr
		}
	} else if f.impact != "" {
		exprs[""] = f.impact
	}
	if len(exprs) == 0 || len(versions) == 0 {
		return nil
	}
	reads := rules.NewReads(f.recordings)
	sets := make([]rules.OwnSet, len(versions))
	for i, v := range versions {
		sets[i] = rules.OwnSet{Reads: reads, Rules: v.Rules}
	}
	return rules.OwnMetricFunc(sets, exprs)
}
