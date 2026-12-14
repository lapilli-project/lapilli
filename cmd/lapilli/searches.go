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
	pace, most := f.grafanaLimits()
	return &source.GrafanaSearch{Base: f.grafana, TokenFile: f.grafanaTk, Agent: "lapilli/" + buildVersion(),
		MaxSamples: f.maxSamples, Warn: warn,
		// Read with the rules, after this is made.
		PluginOf: func(uid string) string { return f.searchInfo.PluginOf[uid] },
		Limit:    func(string) *prom.Limiter { return prom.NewLimiterPaced(pace).Within(most) }}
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

// noteSearchedBy says, of each rule replayed by searching, what it is
// searched with: the data source's plugin and its version.
func (f *verdictFlags) noteSearchedBy(rs []rules.Rule, stderr io.Writer) {
	said := map[string]bool{}
	var by []string
	for i := range rs {
		g := rs[i].Graph
		if g == nil || rs[i].Unsupported != "" {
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
		rs[i].SearchedBy = strings.Join(of, ", ")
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
