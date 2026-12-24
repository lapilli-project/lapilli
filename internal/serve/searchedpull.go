package serve

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// The pull request port and an incident's backtest with --grafana-searches
// (docs/design/grafanadatasources.md, "As built: the pull request port and an
// incident's backtest").

// inEffectSearches are the searches the rules in effect ask: the only ones
// the pull request port, whose rules anyone who opens a pull request writes,
// asks with serve's token.
type inEffectSearches struct {
	// uids are the data sources they search, asked each search (searchKey).
	uids  map[string]bool
	asked map[string]bool
	// unread are the data sources of rules in effect that Grafana couldn't
	// be read for.
	unread map[string]bool
}

// searchKey is all of a search that the data source is sent, made as it is
// sent, but for where the window is; and the window asked for, by how long
// before an evaluation it starts and ends.
func searchKey(q rules.Search) (string, error) {
	end := time.Unix(1_000_000_000, 0)
	req, err := source.NewSearchRequest(q, []replay.SearchWindow{{From: end.Add(-q.Window()), To: end}})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d %d %s", q.From, q.To, req.Body), nil
}

// searchesInEffect reads what the rules serve runs now search.
func (s *Server) searchesInEffect(ctx context.Context) (*inEffectSearches, error) {
	e := &inEffectSearches{uids: map[string]bool{}, asked: map[string]bool{}, unread: map[string]bool{}}
	v, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		return e, err
	}
	rs, err := s.parse(ctx, v)
	if err != nil {
		return e, err
	}
	for _, r := range rs {
		can, err := s.asBacktested(ctx, r)
		if errors.As(err, new(notRead)) {
			for _, u := range r.GrafanaUIDs() {
				e.unread[u] = true
			}
		}
		if err != nil || !searched(can) {
			continue
		}
		for _, q := range can.Graph.Searched {
			if k, err := searchKey(q); err == nil {
				e.uids[q.UID], e.asked[k] = true, true
			}
		}
	}
	return e, nil
}

// notAskedInEffect is why the port doesn't search a rule. It says nothing of
// what the rules in effect ask but that this query isn't among it.
const notAskedInEffect = rules.SearchLeftOut + "its query isn't one a rule in effect asks, and here only those are searched: run lapilli verdict --compare --grafana-searches in the pull request's own job, with a token of the job's own"

const unreadSearches = "lapilli serve couldn't read what Grafana says of its data sources, so it can't say what it may search: try again in a minute"

// readSearchedSides reads, with --grafana-searches, each rule of either side
// on data sources the rules in effect search to be searched, and leaves out
// those that ask a search none of them asks. It says why the request can't
// be answered now.
func (s *Server) readSearchedSides(ctx context.Context, p *prepared) string {
	if s.cfg.Searches == nil {
		return ""
	}
	read := func(u string) bool { return p.eff.promql[u] || p.eff.logql[u] }
	for _, side := range [][]rules.Rule{p.gone, p.came} {
		for i := range side {
			r := &side[i]
			uids := r.GrafanaUIDs()
			if r.Unsupported == "" || r.Unsupported == rules.Paused || !slices.ContainsFunc(uids, func(u string) bool { return !read(u) }) {
				continue
			}
			if p.eff.search == nil {
				e, err := s.searchesInEffect(ctx)
				if err != nil {
					s.log.Error("backtest port: reading what the rules in effect search", "err", err)
					return "lapilli serve's rules in effect couldn't be read: try again"
				}
				p.eff.search = e
			}
			e := p.eff.search
			if slices.ContainsFunc(uids, func(u string) bool { return !read(u) && !e.uids[u] && e.unread[u] }) {
				return unreadSearches
			}
			// Grafana is asked of no data source the rules in effect don't
			// read: taken refuses the rule.
			if !slices.ContainsFunc(uids, func(u string) bool { return e.uids[u] }) ||
				slices.ContainsFunc(uids, func(u string) bool {
					return !read(u) && !e.uids[u] || builtIn[u] || !dataSourceUID.MatchString(u)
				}) {
				continue
			}
			src, err := s.searchedSources(ctx, uids)
			if err != nil {
				return unreadSearches
			}
			can := s.readSearched(*r, src)
			if searched(can) {
				// The data source's kind alone: its plugin's version is
				// Grafana's to say, not the job's to read.
				var by []string
				for _, ref := range can.Graph.SearchedRefs() {
					q := can.Graph.Searched[ref]
					if k, err := searchKey(q); err != nil || !e.asked[k] {
						can.Unsupported = notAskedInEffect
					}
					if name := rules.SearchName(q.Type); !slices.Contains(by, name) {
						by = append(by, name)
					}
				}
				can.SearchedBy = strings.Join(by, ", ")
			}
			*r = can
		}
	}
	return ""
}

// searchedNames are the rules of the sides that are searched.
func searchedNames(sides ...[]rules.Rule) map[string]bool {
	out := map[string]bool{}
	for _, side := range sides {
		for _, r := range side {
			if searched(r) {
				out[r.Name] = true
			}
		}
	}
	return out
}

// withoutSearched are rs without the searched ones: rs itself when none is.
func withoutSearched(rs []rules.Rule) []rules.Rule {
	if !slices.ContainsFunc(rs, searched) {
		return rs
	}
	return slices.DeleteFunc(slices.Clone(rs), searched)
}

// capSearched leaves out, before anything is searched, the searched rules a
// request can't have: one whose other side is left out, and one past a cap
// over the request's period, which the request's other rules share and so
// isn't shortened. Both sides of a rule or neither; the rules are taken with
// the fewest evaluations first, then by name, as a replay takes them.
func (s *Server) capSearched(ctx context.Context, p *prepared) string {
	sides := []*[]rules.Rule{&p.gone, &p.came}
	// A rule with a Graph of searches is one of these, left out or not.
	names := map[string]bool{}
	for _, side := range sides {
		for _, r := range *side {
			if len(r.Graph.SearchedRefs()) > 0 {
				names[r.Name] = true
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	leave := func(name, why string) {
		p.reasons[why] = true
		for _, side := range sides {
			for i := range *side {
				if r := &(*side)[i]; r.Name == name && (r.Unsupported == "" || len(r.Graph.SearchedRefs()) > 0) {
					r.Unsupported = why
				}
			}
		}
	}
	for name := range names {
		for _, side := range sides {
			for _, r := range *side {
				// The side that isn't replayed says why: the other isn't
				// searched to be set beside nothing.
				if r.Name == name && r.Unsupported != "" && r.Unsupported != rules.Paused {
					leave(name, r.Unsupported)
				}
			}
		}
	}
	o := s.cfg.Options
	if p.incident != nil {
		var err error
		if o, err = s.options(ctx); err != nil {
			return "lapilli serve's settings couldn't be read: try again"
		}
	}
	from, to := s.periodOf(p, o)
	of := func(name string) (out [2][]rules.Rule) {
		for i, side := range sides {
			for _, r := range *side {
				if r.Name == name && searched(r) {
					out[i] = append(out[i], r)
				}
			}
		}
		return out
	}
	c := s.cfg.Searches
	// Every count stops once past a cap (replay.SearchCounter): the caller
	// says how many rules, how often each is evaluated and over how long.
	type one struct {
		name  string
		rules [2][]rules.Rule
		n     int
	}
	var all []one
	for name := range names {
		if x := of(name); len(x[0])+len(x[1]) > 0 {
			// One past a rule's cap is left out wherever it is taken.
			n, own := math.MaxInt, replay.NewSearchCounter(from, to, s.cfg.Step, math.MaxInt, c.PerRule)
			if over, _ := own.Count(true, x[0], x[1]); !over {
				n = own.Len()
			}
			all = append(all, one{name, x, n})
		}
	}
	slices.SortFunc(all, func(a, b one) int {
		if a.n != b.n {
			return cmp.Compare(a.n, b.n)
		}
		return strings.Compare(a.name, b.name)
	})
	whole := replay.NewSearchCounter(from, to, s.cfg.Step, c.Most, c.PerRule)
	var taken []one
	// shorter counts, over the last days alone, the rules taken, each once.
	type counted struct {
		*replay.SearchCounter
		taken int
	}
	shorter := map[int]*counted{}
	fits := func(days int, x one) bool {
		n := shorter[days]
		if n == nil {
			n = &counted{SearchCounter: replay.NewSearchCounter(to.Add(-time.Duration(days)*24*time.Hour), to, s.cfg.Step, c.Most, c.PerRule)}
			shorter[days] = n
		}
		for ; n.taken < len(taken); n.taken++ {
			n.Count(true, taken[n.taken].rules[0], taken[n.taken].rules[1])
		}
		rule, total := n.Count(false, x.rules[0], x.rules[1])
		return !rule && !total
	}
	for _, x := range all {
		overRule, overAll := whole.Count(true, x.rules[0], x.rules[1])
		if !overRule && !overAll {
			taken = append(taken, x)
			continue
		}
		flag := searchesFlag
		if overRule {
			flag = perRuleFlag
		}
		fit := 0
		if p.incident == nil {
			// The most whole days short of the request's that fit, by halving.
			for past := p.days; past-fit > 1; {
				if mid := (fit + past) / 2; fits(mid, x) {
					fit = mid
				} else {
					past = mid
				}
			}
		}
		most := "not even one day would fit"
		switch {
		case p.incident != nil:
			most = "the incident's hours don't fit"
		case fit == 1:
			most = "1 whole day at most would fit"
		case fit > 1:
			most = fmt.Sprintf("%d whole days at most would fit", fit)
		}
		leave(x.name, fmt.Sprintf("%sit would search past %s over the period: %s", rules.SearchLeftOut, flag, most))
	}
	return ""
}

// laneSearching is ctx with the searches of one backtest, both sides under
// one --grafana-searches, asked through the lane; ctx as it is when no rule
// of it is searched. The paces it asks are added to asking. When Grafana
// can't be read now, the searched rules are left out.
func (s *Server) laneSearching(ctx context.Context, p *prepared, asking map[*prom.Pace]bool) context.Context {
	out, err := s.searchingThrough(ctx, func(a replay.Searcher, uids []string) {
		g, ok := a.(*source.GrafanaSearch)
		if !ok {
			return
		}
		runs := g.Limit
		through := func(uid string) (*prom.Limiter, *prom.Pace) {
			var l *prom.Limiter
			if runs != nil {
				l = runs(uid)
			}
			return s.btPort.searchLane(l)
		}
		for _, uid := range uids {
			if _, pace := through(uid); pace != nil {
				asking[pace] = true
			}
		}
		g.Limit = func(uid string) *prom.Limiter {
			l, _ := through(uid)
			return l
		}
	}, slices.Concat(p.gone, p.came)...)
	if err != nil {
		why := rules.SearchLeftOut + "Grafana couldn't be read"
		p.reasons[why] = true
		for _, side := range [][]rules.Rule{p.gone, p.came} {
			for i := range side {
				if searched(side[i]) {
					side[i].Unsupported = why
				}
			}
		}
		return ctx
	}
	return out
}

// incidentSearched is what an incident's backtest says of the rules on
// Elasticsearch and OpenSearch.
type incidentSearched struct {
	Rules int `json:"rules" jsonschema:"rules searched"`
	// PastCap are those left as without the flag, not replayed, for a cap,
	// by its flag.
	PastCap map[string]int `json:"past_cap,omitempty" jsonschema:"rules not searched, and so not replayed, for a cap, by its flag"`
	// OutOfTime are those not replayed as the time to search ran out.
	OutOfTime int `json:"out_of_time,omitempty" jsonschema:"rules not replayed because the time to search ran out (--grafana-searches-time sets it)"`
}

// incidentSearch is what searching found of an incident's hours.
type incidentSearch struct {
	said *incidentSearched
	// ran are the rules searched, as replayed, and fired their firings.
	ran      []rules.Rule
	fired    []firing.Firing
	searches *replay.Searches
	// failed is why a rule whose search failed, or didn't finish in time,
	// isn't replayed, by its uid.
	failed map[string]string
}

// into puts the rules searched, and their firings, in place of the same
// rules in ran, replayed without searching, and says of one whose search
// failed that it did: it isn't left out for what its condition reads.
func (f incidentSearch) into(ran []rules.Rule, fired *[]firing.Firing) {
	for _, r := range f.ran {
		if i := slices.IndexFunc(ran, func(x rules.Rule) bool { return x.UID == r.UID }); i >= 0 {
			ran[i] = r
		}
	}
	for i, r := range ran {
		if why := f.failed[r.UID]; why != "" && r.Unsupported != "" {
			ran[i].Unsupported = why
		}
	}
	if len(f.fired) > 0 {
		*fired = append(*fired, f.fired...)
		firing.Sort(*fired)
	}
}

// searchOrder is the rules in effect in the order an incident's backtest
// takes them to search, so that the caps and the time run out last for those
// that matter to in: those Grafana's history has a firing of that agrees with
// it, on from the longest lead before it to its end; then those whose own
// labels agree with its on a label matched on; then those whose labels say
// nothing; then those whose labels contradict its. Each in the rules' order.
// current itself without --grafana-searches.
func (s *Server) searchOrder(ctx context.Context, current []rules.Rule, in incident.Incident, o verdict.Options) []rules.Rule {
	if s.cfg.Searches == nil {
		return current
	}
	fired := map[string]bool{}
	fs, err := s.l.RecordedFiringsOn(ctx, ledger.GrafanaSource, in.Start.Add(-o.MaxLead()), in.EndOr(o.UnknownLen))
	if err != nil {
		s.log.Warn("an incident's backtest searches without Grafana's history of firings to go by", "err", err)
	}
	for _, f := range fs {
		if !fired[f.Rule] && o.Agrees(f.Rule, f.Labels, in) {
			fired[f.Rule] = true
		}
	}
	match := o.Match
	if in.Match != nil {
		match = in.Match
	}
	rank := func(r rules.Rule) int {
		if fired[r.Name] {
			return 0
		}
		// A templated value is known only once it fires: it says nothing.
		labels := maps.Clone(r.AlertLabels())
		maps.DeleteFunc(labels, func(_, v string) bool { return strings.Contains(v, "{{") })
		switch {
		case !in.Labels.Agree(labels, match):
			return 3
		case slices.ContainsFunc(match, func(n string) bool {
			_, its := labels[n]
			return its && len(in.Labels[n]) > 0
		}):
			return 1
		}
		return 2
	}
	out := slices.Clone(current)
	slices.SortStableFunc(out, func(a, b rules.Rule) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

// searchIncident searches, with --grafana-searches, the rules in effect that
// can be, over [from, to]: all of them share it, taken in current's order
// while they fit both caps, counted before anything is asked. A rule past a
// cap, and every rule when Grafana can't be read, is left as it is without
// the flag; one whose search fails or doesn't finish within isn't replayed
// either, and says that is why.
func (s *Server) searchIncident(ctx context.Context, current []rules.Rule, from, to time.Time, within time.Duration) (found incidentSearch) {
	c := s.cfg.Searches
	if c == nil {
		return found
	}
	sctx, cancel := context.WithTimeout(s.askedFor(ctx), within)
	defer cancel()
	// Reading what the data sources are waits little, as a rule's page does.
	rctx, done := context.WithTimeout(sctx, min(within, 10*time.Second))
	defer done()
	var take []rules.Rule
	outOfTime := 0
	capped := map[string]int{}
	// Firings are told apart by their rule's name alone, and the report
	// counts rules of one name together: a rule that shares its name (alike
	// in group and labels, source.TellApart) is left as it is, as of two one
	// that failed couldn't be told from the other.
	named := map[string]int{}
	for _, r := range current {
		named[r.Name]++
	}
	count := replay.NewSearchCounter(from, to, s.cfg.Step, c.Most, c.PerRule)
	for _, r := range current {
		if named[r.Name] > 1 {
			continue
		}
		can, err := s.asBacktested(rctx, r)
		if err != nil || !searched(can) || r.UID == "" {
			continue
		}
		switch rule, all := count.Count(true, []rules.Rule{can}); {
		case rule:
			capped[perRuleFlag]++
		case all:
			capped[searchesFlag]++
		default:
			take = append(take, can)
		}
	}
	if len(take) > 0 {
		with, err := s.searching(sctx, take...)
		if err != nil {
			s.log.Warn("an incident's backtest searched nothing", "err", err)
		} else {
			inOrder := replay.InOrder(with)
			ran, fired := replay.RunEach(inOrder, s.withOthers(s.h), [][]replay.Version{{{Rules: take}}}, from, to, s.cfg.Step, s.cfg.Parallel)
			ok := map[string]bool{}
			for _, r := range ran[0] {
				if r.Unsupported == "" {
					found.ran, ok[r.Name] = append(found.ran, r), true
					continue
				}
				if r.Unsupported == replay.Unfinished {
					outOfTime++
				}
				if found.failed == nil {
					found.failed = map[string]string{}
				}
				found.failed[r.UID] = r.Unsupported
			}
			for _, f := range fired[0] {
				if ok[f.Rule] {
					found.fired = append(found.fired, f)
				}
			}
			// The reduced numbers kept are read back by the near misses,
			// which have their own time.
			found.searches = replay.SearchesOf(with)
		}
	}
	if len(found.ran)+len(capped)+outOfTime > 0 {
		found.said = &incidentSearched{Rules: len(found.ran), PastCap: capped, OutOfTime: outOfTime}
	}
	return found
}

// incidentNearMisses are the near misses of an incident's backtest, those of
// the rules searched among them. When looking at those fails, a cap spent
// among the reasons, the others are looked at as they are without them.
func (s *Server) incidentNearMisses(ctx context.Context, current []rules.Rule, found incidentSearch, rep *verdict.Report,
	incs []incident.Incident, o verdict.Options, excuse func(firing.Firing) bool) []verdict.NearMiss {
	look := func(ctx context.Context, rs []rules.Rule) ([]verdict.NearMiss, error) {
		out, _, err := source.NearMisses(ctx, s.withOthers(s.h), []replay.Version{{Rules: withoutNewRelic(rs)}}, rep, incs, o, s.cfg.Step, s.cfg.Parallel, excuse)
		return out, err
	}
	if len(found.ran) > 0 {
		now := slices.Clone(current)
		for _, r := range found.ran {
			if i := slices.IndexFunc(now, func(x rules.Rule) bool { return x.UID == r.UID }); i >= 0 {
				now[i] = r
			}
		}
		with := replay.WithSearches(ctx, found.searches)
		if out, err := look(with, now); err == nil {
			return out
		}
	}
	out, _ := look(ctx, current)
	return out
}
