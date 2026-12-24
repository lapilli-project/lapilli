package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// judgeFromHistory gives the rules --grafana holds that can't be replayed
// (rules.Rule.FromHistory) their firings over the period from Grafana's
// own alert state history, read with --grafana-token-file from a day
// before it, as --check-replay reads it (docs/design/grafanajudged.md),
// and the names of the rules judged so. Where the history can't be read,
// or holds no change from before the period, they are listed, with why,
// as before, and it says so on stderr; so is a rule the history doesn't
// tell apart.
func (f *verdictFlags) judgeFromHistory(ctx context.Context, known []rules.Rule, stderr io.Writer) ([]firing.Firing, map[string]bool) {
	if !f.readsGrafanaRules() || f.noGrafanaHistory {
		return nil, nil
	}
	var rs []rules.Rule
	for _, r := range known {
		if r.FromHistory() && r.Source == f.grafana {
			rs = append(rs, r)
		}
	}
	if len(rs) == 0 {
		return nil, nil
	}
	not := func(why string) ([]firing.Firing, map[string]bool) {
		fmt.Fprintf(stderr, "lapilli verdict: the %d Grafana rules Lapilli can't replay aren't judged from Grafana's alert state history, and are listed: %s\n",
			len(rs), verdict.Clean(why))
		return nil, nil
	}
	gh := f.grafanaHistory()
	gh.URL = f.grafana // --check-series or not
	hw, err := gh.Where(ctx)
	switch {
	case err != nil:
		return not(err.Error())
	case hw.Serves == "":
		return not("this Grafana keeps it where Lapilli can't read it (in Prometheus alone, none, or annotations before Grafana 12.4)")
	}
	reaches, err := gh.Reaches(ctx, hw.Serves, f.opts.From)
	switch {
	case err != nil:
		return not(err.Error())
	case !reaches:
		return not("it holds no change of state from before the period, as one keeping none that far back holds none: shorten it (--since)")
	}
	all := f.grafanaRules
	if len(all) == 0 {
		all = known
	}
	j, err := gh.Judge(ctx, hw.Serves, rs, all, nil, f.opts.From.Add(-source.JudgedLead), f.opts.To)
	if err != nil {
		return not(err.Error())
	}
	if len(j.Failed) > 0 {
		fmt.Fprintf(stderr, "lapilli verdict: Grafana's history read for %d rules alone failed: %s\n", len(j.Failed), verdict.Clean(j.FailedWhy))
	}
	if j.Passed > 0 {
		fmt.Fprintf(stderr, "lapilli verdict: %d changes of state in Grafana's history passed over, past what lapilli reads of one (docs/design/grafanahistory.md).\n", j.Passed)
	}
	// Those Grafana's list gives no id said apart from those whose changes
	// were passed over.
	unlisted := make(map[string]bool, len(j.Unlisted))
	for _, n := range j.Unlisted {
		unlisted[n] = true
	}
	passed := slices.DeleteFunc(slices.Clone(j.Unsure), func(n string) bool { return unlisted[n] })
	for _, c := range []struct {
		names []string
		why   string
	}{{passed, "which passed over changes of them, or doesn't tell their alerts apart"},
		{j.Unlisted, "as Grafana's list of its rules gives them no id it names them by: it lists them no more, under another title (renamed since they were read), twice, or with an id another rule has too"},
		{j.Shared, "which gives their name to another of Grafana's rules too, and doesn't say which fired"},
		{j.Over, "whose own changes in it are past what lapilli reads of the history alone, or whose read alone failed (docs/design/grafanajudged.md)"}} {
		if len(c.names) == 0 {
			continue
		}
		names := c.names[:min(len(c.names), 10)]
		more := ""
		if n := len(c.names) - len(names); n > 0 {
			more = fmt.Sprintf(" and %d more", n)
		}
		fmt.Fprintf(stderr, "lapilli verdict: %d Grafana rules aren't judged from its alert state history, %s: %s%s\n",
			len(c.names), c.why, verdict.Clean(strings.Join(names, ", ")), more)
	}
	judged := map[string]bool{}
	for _, r := range rs {
		if !slices.Contains(j.Unsure, r.Name) && !slices.Contains(j.Shared, r.Name) && !slices.Contains(j.Over, r.Name) {
			judged[r.Name] = true
		}
	}
	// What was over by the period's start isn't in it.
	fs := slices.DeleteFunc(j.Firings, func(x firing.Firing) bool { return !x.End.IsZero() && !x.End.After(f.opts.From) })
	return fs, judged
}

// replaysRules reports whether the run replays rules, from files or an API:
// --firings then adds firings recorded elsewhere to theirs, and without
// them is where the firings come from.
func (f *verdictFlags) replaysRules() bool {
	return len(f.rules) > 0 || f.loadedRules || f.readsGrafanaRules() || f.ruler != "" || len(f.alarms) > 0 || len(f.lokiRules) > 0 || f.lokiLoaded
}

// recordedFirings reads --firings FILE, to be judged beside the rules
// versions replay, as one set of rules: the names --firings-prefix puts
// before, those --rule picks. It returns the firings, the names of their
// rules, and those of them a rule replayed has too, whose firings would come
// from two places.
func (f *verdictFlags) recordedFirings(versions []replay.Version) ([]firing.Firing, map[string]bool, []string, error) {
	file, err := os.Open(f.firings)
	if err != nil {
		return nil, nil, nil, err
	}
	fs, err := firing.ReadJSONL(file)
	file.Close()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", f.firings, err)
	}
	replayed := map[string]bool{}
	var all []rules.Rule
	for _, v := range versions {
		for _, r := range v.Rules {
			replayed[r.Name] = true
		}
		all = append(all, v.Rules...)
	}
	names := map[string]bool{}
	var clash []string
	kept := fs[:0]
	for _, x := range fs {
		// A New Relic condition's firing is tied to its rule by ID, and
		// settled once the rule is replayed (settleNewRelic).
		if _, tied := verdict.TiedNewRelic(all, x); tied {
			kept = append(kept, x)
			continue
		}
		x.Rule = f.firingsPrefix + x.Rule
		if f.ruleRE != nil && !f.ruleRE.MatchString(x.Rule) {
			continue
		}
		kept = append(kept, x)
		if !names[x.Rule] && replayed[x.Rule] {
			clash = append(clash, x.Rule)
		}
		names[x.Rule] = true
	}
	slices.Sort(clash)
	return kept, names, clash, nil
}

// clashSaid is the refusal of firings recorded for rules a replay has too:
// the first five by name, then how many more.
func clashSaid(clash []string) string {
	shown := clash[:min(len(clash), 5)]
	list := strings.Join(shown, ", ")
	if n := len(clash) - len(shown); n > 0 {
		list += fmt.Sprintf(" and %d more", n)
	}
	is := "is also a rule"
	if len(clash) > 1 {
		is = "are also rules"
	}
	return fmt.Sprintf("--firings: %s %s replayed: a rule's firings come from one place (--firings-prefix STR puts STR before the names it records, to keep them apart)", list, is)
}
