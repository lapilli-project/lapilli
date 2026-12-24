package preflight

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// With --grafana-searches, what lapilli serve would do with Grafana's rules
// on Elasticsearch and OpenSearch when a backtest of one is asked for
// (docs/design/grafanadatasources.md): which it would search and over how
// many days, whether the token may query the data sources, and, with
// --queries, each rule's search asked once. Without the flag nothing here
// says or asks anything.

// backtestDays are the days a backtest of serve covers at most: its twelve
// weeks.
const backtestDays = 12 * 7

// searchStep is the replay's step the evaluations are counted at: verdict's
// default, a minute.
func (p *run) searchStep() time.Duration {
	if p.c.Serve.Step > 0 {
		return p.c.Serve.Step
	}
	return time.Minute
}

// searchPlans are the rules on Elasticsearch and OpenSearch: those whose
// backtest would be searched, with the days it covers within both caps, those
// no day of which fits, and those that can't be searched at all, each with
// why. A backtest is of one rule and has the caps to itself.
func (p *run) searchPlans(rs []rules.Rule, kinds map[string]string) (plans []searchPlan, refused []rules.Rule) {
	step := p.searchStep()
	to := p.now.Truncate(step)
	day := func(n int) time.Time { return to.Add(-time.Duration(n) * 24 * time.Hour) }
	for _, r := range rs {
		if r.Unsupported != "" && slices.ContainsFunc(r.GrafanaUIDs(), func(u string) bool { return rules.SearchKind(kinds[u]) }) {
			refused = append(refused, r)
			continue
		}
		for _, one := range replay.SearchPlans([]rules.Rule{r}, day(1), to, step, p.c.Searches, p.c.SearchesPerRule) {
			x := searchPlan{SearchPlan: one, Days: 1}
			// x.Days are seen to fit; past is the first known not to.
			for past := backtestDays + 1; x.LeftOut == "" && past-x.Days > 1; {
				mid := (x.Days + past) / 2
				if all, _ := replay.SearchCount([][]rules.Rule{{r}}, day(mid), to, step); all <= min(p.c.Searches, p.c.SearchesPerRule) {
					x.Days = mid
				} else {
					past = mid
				}
			}
			plans = append(plans, x)
		}
	}
	slices.SortStableFunc(plans, func(a, b searchPlan) int {
		if a.Days != b.Days {
			return b.Days - a.Days
		}
		return strings.Compare(a.Rule.Name, b.Rule.Name)
	})
	return plans, refused
}

// A searchPlan is a rule's search: a replay.SearchPlan of one day, and the
// days its backtest covers.
type searchPlan struct {
	replay.SearchPlan
	Days int
}

// searchKinds are the types Grafana states of every data source the rules
// name, as verdict asks them: those not among the twenty read for the rest of
// the report are asked here, one at a time. A rule is searched only on a data
// source Grafana stated the type of.
func (p *run) searchKinds(ctx context.Context, rd *read, rs []rules.Rule) map[string]string {
	kinds := maps.Clone(rd.kinds)
	if kinds == nil {
		kinds = map[string]string{}
	}
	host, path, ok := at(p.c.Serve.Grafana)
	if !ok || p.c.Offline {
		return kinds
	}
	seen := map[string]bool{}
	for u := range rd.dataSources {
		seen[u] = true
	}
	for _, r := range rs {
		for _, u := range r.GrafanaUIDs() {
			if seen[u] || !rules.ValidUID(u) || ctx.Err() != nil {
				continue
			}
			seen[u] = true
			p.al.add(allow{api: "grafana", method: http.MethodGet, host: host, path: path + "/api/datasources/uid/" + u})
			each, cancel := context.WithTimeout(ctx, eachTime)
			_, more, _, err := source.GrafanaDataSources(each, p.c.Serve.Grafana, p.c.Serve.GrafanaToken, p.agent(), []string{u})
			cancel()
			if err == nil {
				maps.Copy(kinds, more)
			}
		}
	}
	return kinds
}

// searchPlugins are the plugins' ids of the data sources g's searches ask, by
// uid, as Grafana's frontend settings say now; none when they can't be read,
// and then none of them is asked.
func (p *run) searchPlugins(ctx context.Context, g *queryGroup) map[string]string {
	var uids []string
	for _, k := range g.order {
		if a := g.asks[k]; a.search != nil && !slices.Contains(uids, a.uid) {
			uids = append(uids, a.uid)
		}
	}
	host, path, ok := at(p.c.Serve.Grafana)
	if !ok || len(uids) == 0 {
		return nil
	}
	p.al.add(allow{api: "grafana", method: http.MethodGet, host: host, path: path + "/api/frontend/settings"})
	each, cancel := context.WithTimeout(ctx, eachTime)
	defer cancel()
	info, err := source.ReadSearchInfo(each, p.c.Serve.Grafana, p.c.Serve.GrafanaToken, p.agent(), uids)
	if err != nil {
		return nil
	}
	return info.PluginOf
}

// searched says, in rules.replayable, what lapilli serve would search.
func (p *run) searched(it *Item, rd *read) {
	if len(rd.searchPlans) == 0 && len(rd.searchRefused) == 0 {
		return
	}
	var in, out []string
	left := map[string][]string{}
	for _, s := range rd.searchPlans {
		if s.LeftOut != "" {
			left[s.LeftOut] = append(left[s.LeftOut], s.Rule.Name)
			continue
		}
		days := fmt.Sprintf("%d days", s.Days)
		if s.Days == 1 {
			days = "1 day"
		}
		in = append(in, fmt.Sprintf("%s (%s)", verdict.Clean(s.Rule.Name), days))
	}
	for _, r := range rd.searchRefused {
		left[r.Unsupported] = append(left[r.Unsupported], r.Name)
	}
	for _, why := range slices.Sorted(maps.Keys(left)) {
		out = append(out, fmt.Sprintf("%s (%s)", clip(why, 200), names(left[why], 3)))
	}
	said := fmt.Sprintf("with --grafana-searches %d, lapilli serve searches %s on Elasticsearch and OpenSearch, only when a backtest is asked for, over as much of its %d days as fits the caps",
		p.c.Searches, plural(len(in), "rule"), backtestDays)
	if len(in) > 0 {
		said += ": " + listed(in, 5)
	}
	if len(out) > 0 {
		said += "; it can't backtest " + strings.Join(out, "; ")
	}
	if it.Why != "" {
		said = it.Why + "; " + said
	}
	it.Why = said
}

// searchPermissions says whether --grafana-token-file's token may query
// each data source searched, by Grafana's list of its own actions.
func (p *run) searchPermissions(ctx context.Context, rd *read) (bad []string, unknown string) {
	var uids []string
	for _, u := range slices.Sorted(maps.Keys(rd.searchKinds)) {
		if rules.SearchKind(rd.searchKinds[u]) {
			uids = append(uids, u)
		}
	}
	s := p.c.Serve
	if p.c.Searches <= 0 || len(uids) == 0 {
		return nil, ""
	}
	host, path, ok := at(s.Grafana)
	if !ok {
		return nil, ""
	}
	p.al.add(allow{api: "grafana", method: http.MethodGet, host: host, path: path + grafanaPermissions})
	each, cancel := context.WithTimeout(ctx, eachTime)
	defer cancel()
	req, err := http.NewRequestWithContext(each, http.MethodGet, strings.TrimRight(s.Grafana, "/")+grafanaPermissions, nil)
	if err != nil {
		return nil, said(err)
	}
	if s.GrafanaToken != "" {
		b, err := os.ReadFile(s.GrafanaToken)
		if err != nil {
			return nil, "--grafana-token-file can't be read: " + said(err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(b)))
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", p.agent())
	_, body, err := ask(req)
	if err != nil {
		return nil, said(err)
	}
	var perms map[string][]string
	if err := json.Unmarshal(body, &perms); err != nil {
		return nil, "Grafana didn't answer a list of actions"
	}
	scopes := perms["datasources:query"]
	for _, u := range uids {
		if !slices.ContainsFunc(scopes, func(sc string) bool {
			return sc == "*" || sc == "datasources:*" || sc == "datasources:uid:*" || sc == "datasources:uid:"+u
		}) {
			bad = append(bad, verdict.Clean(u))
		}
	}
	return bad, ""
}

// searchAsks adds each searched rule's queries to g, a search a rule's
// query, those the caps leave out not asked.
func (p *run) searchAsks(rd *read, g *queryGroup) {
	for _, s := range rd.searchPlans {
		if s.LeftOut != "" || s.Rule.Graph == nil {
			continue
		}
		for _, ref := range s.Rule.Graph.SearchedRefs() {
			q := s.Rule.Graph.Searched[ref]
			// One evaluation a request.
			q.Batched = false
			g.addSearch(s.Rule.Name, q, replay.SearchWindowAt(q, s.Rule.Late, p.now.Truncate(time.Second)))
		}
	}
}

// allowSearch lets the one search of a go: the POST with the headers the
// replay sends and no others, and the body built for it, byte for byte.
func (p *run) allowSearch(a *queryAsk) error {
	s := p.c.Serve
	host, path, ok := at(s.Grafana)
	if !ok {
		return nil
	}
	req, err := source.NewSearchRequest(*a.search, []replay.SearchWindow{a.window})
	if err != nil {
		return err
	}
	allowed := map[string]bool{"Content-Type": true, "Accept": true, "User-Agent": true, "Authorization": true}
	for _, h := range req.Headers {
		allowed[http.CanonicalHeaderKey(h[0])] = true
	}
	p.al.add(allow{api: "grafana", method: http.MethodPost, host: host, path: path + "/api/ds/query",
		body: func(b []byte) bool { return bytes.Equal(b, req.Body) },
		header: func(h http.Header) bool {
			for k, v := range h {
				if !allowed[k] || len(v) != 1 {
					return false
				}
			}
			if h.Get("Content-Type") != "application/json" {
				return false
			}
			for _, x := range req.Headers {
				if h.Get(x[0]) != x[1] {
					return false
				}
			}
			return true
		}})
	return nil
}
