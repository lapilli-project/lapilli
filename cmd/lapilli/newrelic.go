package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/serve"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// New Relic's NRQL alert conditions (docs/design/newrelic.md): --newrelic
// is the account they are replayed against, as --loki is for LogQL.

// newRelicRequests reads --newrelic-requests: requests a minute, at most an
// account's 3,000.
func newRelicRequests(val string) (int, error) {
	n, err := strconv.Atoi(val)
	if err != nil || n < 1 || n > 3000 {
		return 0, fmt.Errorf("--newrelic-requests %s: want requests a minute, 1 to 3000", val)
	}
	return n, nil
}

// validNewRelic checks the flags of a New Relic.
func validNewRelic(f *verdictFlags, serve bool) error {
	theirs := slices.ContainsFunc(f.alarms, func(a alarmsFlag) bool { k, _ := source.AlarmsKind(a.url); return k == source.AlarmsNewRelic })
	if serve {
		switch {
		case f.newrelic == "" && (f.newrelicKey != "" || f.newrelicPerMinute != 0):
			return errors.New("--newrelic-key-file and --newrelic-requests go with --newrelic")
		case f.newrelic == "" && theirs:
			return errors.New("--alarms of New Relic's conditions goes with --newrelic, the same URL, and --newrelic-key-file")
		case f.newrelic == "":
			return nil
		case f.newrelicKey == "":
			return errors.New("--newrelic goes with --newrelic-key-file FILE, a user key of one line")
		case !theirs:
			return errors.New("lapilli serve replays New Relic's conditions it reads with --alarms SOURCE=URL, the same URL as --newrelic's: give it, or leave --newrelic out")
		}
		for _, a := range f.alarms {
			if k, _ := source.AlarmsKind(a.url); k == source.AlarmsNewRelic && a.url != f.newrelic {
				return fmt.Errorf("--alarms %s: New Relic's conditions are read from --newrelic's account: give the same URL", a.source)
			}
		}
		return nil
	}
	switch {
	case f.newrelic == "" && (f.newrelicKey != "" || f.newrelicPerMinute != 0):
		return errors.New("--newrelic-key-file and --newrelic-requests go with --newrelic")
	case f.newrelic == "" && theirs:
		return errors.New("--alarms of New Relic's conditions goes with --newrelic, the same URL, and --newrelic-key-file")
	case f.newrelic == "":
		return nil
	case f.newrelicKey == "":
		return errors.New("--newrelic goes with --newrelic-key-file FILE, a user key of one line")
	case f.alerts || f.checkContent:
		return errors.New("--newrelic replays New Relic's conditions: it doesn't go with --alerts or --check-content")
	case len(f.rules) == 0 && f.rulesHistory == "" && !theirs:
		return errors.New("--newrelic replays New Relic's conditions: give them with --rules (NerdGraph's answer, or a Terraform plan's JSON) or --alarms SOURCE=URL")
	case f.sweep != "" && len(f.rules) == 0:
		return errors.New("--sweep doesn't try a New Relic condition's numbers yet")
	}
	for _, a := range f.alarms {
		if k, _ := source.AlarmsKind(a.url); k == source.AlarmsNewRelic && a.url != f.newrelic {
			return fmt.Errorf("--alarms %s: New Relic's conditions are read from --newrelic's account: give the same URL", a.source)
		}
	}
	return nil
}

// newNerdGraph is the client of --newrelic; tests replace it.
var newNerdGraph = func(f *verdictFlags) (*source.NerdGraph, error) {
	n, err := source.NewNerdGraph(f.newrelic, f.newrelicKey, "lapilli/"+buildVersion())
	if err != nil {
		return nil, fmt.Errorf("--newrelic-key-file: %w", err)
	}
	return n, nil
}

// openNewRelic makes --newrelic's client, when it is given: what its
// conditions are read (--alarms) and replayed (withNewRelic) with.
func (f *verdictFlags) openNewRelic() error {
	if f.newrelic == "" {
		return nil
	}
	n, err := newNerdGraph(f)
	if err != nil {
		return err
	}
	n.PerMinute, n.MaxSamples = f.newrelicPerMinute, f.maxSamples
	f.nerdGraph = n
	return nil
}

// withNewRelic is h beside the New Relic its conditions are replayed
// against.
func (f *verdictFlags) withNewRelic(h history) history {
	if f.nerdGraph == nil {
		return h
	}
	return replay.WithNewRelic(h, f.nerdGraph)
}

// newRelicInto gives cfg the client of --newrelic, as lapilli verdict has it
// (withNewRelic): its key read now, so that a key file missing or not
// holding a key stops serve at its start.
func (f *verdictFlags) newRelicInto(cfg *serve.Config) error {
	if f.newrelic == "" {
		return nil
	}
	n, err := newNerdGraph(f)
	if err != nil {
		return err
	}
	n.PerMinute, n.MaxSamples = f.newrelicPerMinute, f.maxSamples
	f.nerdGraph, cfg.NewRelic = n, n
	return nil
}

// lateForNewRelic refuses a --late whose pattern matches New Relic
// conditions alone: New Relic's data can't be read as it stood.
func (f *verdictFlags) lateForNewRelic(sets ...[]rules.Rule) error {
	for _, l := range f.late {
		if l.Match == nil {
			continue
		}
		theirs, others := false, false
		for _, rs := range sets {
			for _, r := range rs {
				if (rules.Lateness{l}).Of(r) == 0 {
					continue
				}
				if r.NRQL != nil {
					theirs = true
				} else {
					others = true
				}
			}
		}
		if theirs && !others {
			return fmt.Errorf("--late %s=...: it matches New Relic conditions alone, which are replayed on their data as New Relic keeps it now: leave it out", l.Match)
		}
	}
	return nil
}

// promQL are versions without New Relic's conditions: what the steps after
// the replays, which ask the history of PromQL, look at.
func promQL(versions []replay.Version) []replay.Version {
	out := make([]replay.Version, len(versions))
	for i, v := range versions {
		out[i] = replay.Version{From: v.From, Rules: promQLRules(v.Rules)}
	}
	return out
}

func promQLRules(rs []rules.Rule) []rules.Rule {
	if !slices.ContainsFunc(rs, isNewRelic) {
		return rs
	}
	return slices.DeleteFunc(slices.Clone(rs), isNewRelic)
}

func isNewRelic(r rules.Rule) bool { return r.NRQL != nil }

// settleNewRelic settles the firings recorded of New Relic conditions, once
// they are replayed: one of a condition replayed is left out, the replay
// standing for it; one of a condition that isn't is judged as that
// condition's rule, under its name. judged are the names of the rules so
// judged, those no rule of the name was replayed for.
func settleNewRelic(known []rules.Rule, recorded []firing.Firing) (out []firing.Firing, judged []string) {
	replayed := map[string]bool{}
	for _, r := range known {
		if r.Unsupported == "" {
			replayed[r.Name] = true
		}
	}
	for _, x := range recorded {
		r, tied := verdict.TiedNewRelic(known, x)
		switch {
		case !tied:
			out = append(out, x)
		case r.Unsupported != "":
			out = append(out, verdict.AsRule(r, x))
			if !replayed[r.Name] {
				judged = append(judged, r.Name)
			}
		}
	}
	return out, judged
}
