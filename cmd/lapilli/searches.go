package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// Grafana's rules on Elasticsearch and OpenSearch, replayed with
// --grafana-searches (docs/design/grafanadatasources.md).

// defaultSearchesPerRule is --grafana-searches-per-rule's default: eight days
// of a rule evaluated every minute, the default week and a day of look-back.
const defaultSearchesPerRule = 11_520

// newGrafanaSearch asks --grafana's query API, each data source by a Limiter
// of its own, within the Grafana's pace and cap; replaced in tests.
var newGrafanaSearch = func(f *verdictFlags, warn func(string)) replay.Searcher {
	// Read with the rules, after this is made.
	return grafanaSearcher(f, func(uid string) string { return f.searchInfo.PluginOf[uid] }, warn)
}

// grafanaSearcher is newGrafanaSearch with what each data source's plugin is
// given, as lapilli serve reads it for each backtest.
func grafanaSearcher(f *verdictFlags, pluginOf func(uid string) string, warn func(string)) replay.Searcher {
	pace, most := f.grafanaLimits()
	return &source.GrafanaSearch{Base: f.grafana, TokenFile: f.grafanaTk, Agent: "lapilli/" + buildVersion(),
		MaxSamples: f.maxSamples, Warn: warn, PluginOf: pluginOf,
		Limit: func(string) *prom.Limiter { return prom.NewLimiterPaced(pace).Within(most) }}
}

// withSearches is ctx with the run's searches, when --grafana-searches gives
// any.
func (f *verdictFlags) withSearches(ctx context.Context, stderr io.Writer) context.Context {
	if f.grafanaSearches <= 0 || f.grafana == "" {
		return ctx
	}
	return replay.WithSearches(ctx, replay.NewSearches(newGrafanaSearch(f, warnLine(stderr)),
		f.grafanaSearches, f.grafanaSearchesPerRule, f.maxSamples))
}

// readSearchInfo asks Grafana's frontend settings for its version, which
// says whether it batches evaluations, and each searched data source's plugin
// and its version. Settings that can't be read are said, and nothing is
// searched: a data source is asked only while Grafana says what it is.
func (f *verdictFlags) readSearchInfo(ctx context.Context, stderr io.Writer) {
	var uids []string
	for uid, kind := range f.kinds {
		if rules.SearchKind(kind) {
			uids = append(uids, uid)
		}
	}
	if len(uids) == 0 {
		return
	}
	slices.Sort(uids)
	info, err := source.ReadSearchInfo(ctx, f.grafana, f.grafanaTk, "lapilli/"+buildVersion(), uids)
	if err != nil {
		fmt.Fprintf(stderr, "lapilli verdict: %s: no Elasticsearch or OpenSearch data source is searched\n", verdict.Clean(err.Error()))
	}
	f.searchInfo = info
}

// searchesCompare reports whether --grafana names only the Grafana whose
// data sources are read and searched for --compare: the rules are the two
// sets of files, and nothing is read of that Grafana's rules, their state
// history or its notification policies.
func (f *verdictFlags) searchesCompare() bool {
	return len(f.compare) > 0 && f.grafanaSearches > 0 && f.grafana != ""
}

// readsGrafanaRules reports whether the rules are read from --grafana.
func (f *verdictFlags) readsGrafanaRules() bool {
	return f.grafana != "" && !f.searchesCompare()
}

// readComparedSources asks, for searchesCompare, the Grafana what the data
// sources of the rules of both sides are, once, and only then reads each
// side as replayable (loadVersions and --compare's loading leave that to
// here), as readRules does for the rules it reads.
func (f *verdictFlags) readComparedSources(ctx context.Context, stderr io.Writer, sides ...[]rules.Rule) {
	f.dataSources, f.kinds = grafanaDataSources(ctx, f, slices.Concat(sides...), stderr)
	f.readSearchInfo(ctx, stderr)
	for _, rs := range sides {
		f.replaying().Apply(rs)
	}
	f.noteSearchedBy(stderr, sides...)
}

// applyRead reads rules just read from files as replayable, unless the
// data sources of both sides are to be read first (readComparedSources).
func (f *verdictFlags) applyRead(rs []rules.Rule) {
	if !f.searchesCompare() {
		f.replaying().Apply(rs)
	}
}

// noteSearchedBy says, of each rule replayed by searching, what it is
// searched with: the data source's plugin and its version.
func (f *verdictFlags) noteSearchedBy(stderr io.Writer, sets ...[]rules.Rule) {
	said := map[string]bool{}
	var by []string
	var every []*rules.Rule
	for _, rs := range sets {
		for i := range rs {
			every = append(every, &rs[i])
		}
	}
	for _, r := range every {
		g := r.Graph
		if g == nil || r.Unsupported != "" {
			continue
		}
		var of []string
		for _, ref := range g.SearchedRefs() {
			q := g.Searched[ref]
			name := rules.SearchName(q.Type) + " plugin " + f.searchInfo.Plugins[q.UID]
			if f.searchInfo.Plugins[q.UID] == "" {
				name = rules.SearchName(q.Type) + " plugin, version unknown"
			}
			if !slices.Contains(of, name) {
				of = append(of, name)
			}
			if line := q.UID + ": " + name; !said[line] {
				said[line] = true
				by = append(by, line)
			}
		}
		r.SearchedBy = strings.Join(of, ", ")
	}
	if len(by) > 0 {
		slices.Sort(by)
		version := f.searchInfo.Version
		if version == "" {
			version = "unknown"
		}
		fmt.Fprintf(stderr, "lapilli verdict: Elasticsearch and OpenSearch rules are searched through Grafana %s: %s\n", verdict.Clean(version), verdict.Clean(strings.Join(by, "; ")))
	}
}

// comparedBothWays is before and after without the searched rules the
// comparison c couldn't replay, which aren't swept: a sweep would search
// what was left out.
func (f *verdictFlags) comparedBothWays(c *verdict.Comparison, before, after []rules.Rule) (gone, came []rules.Rule) {
	if !f.searchesCompare() {
		return before, after
	}
	left := map[string]bool{}
	for _, rc := range c.Rules {
		left[rc.Rule] = rc.Before != nil && rc.Before.Unsupported != "" || rc.After != nil && rc.After.Unsupported != ""
	}
	searched := map[string]bool{}
	for _, r := range slices.Concat(before, after) {
		if len(r.Graph.SearchedRefs()) > 0 {
			searched[r.Name] = true
		}
	}
	out := func(r rules.Rule) bool { return left[r.Name] && searched[r.Name] }
	return slices.DeleteFunc(slices.Clone(before), out), slices.DeleteFunc(slices.Clone(after), out)
}
