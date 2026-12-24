package serve

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// Grafana's rules on Elasticsearch and OpenSearch, backtested by searching
// their data sources (--grafana-searches; docs/design/grafanadatasources.md,
// "As built: lapilli serve"). The runs judge them from Grafana's history as
// before: only a backtest a person or their agent asks for searches. The
// pull request port and an incident's backtest are in searchedpull.go.

// Searches is --grafana-searches above 0 and what searches Grafana for it.
type Searches struct {
	// Most is --grafana-searches, the evaluations one backtest may search,
	// PerRule --grafana-searches-per-rule and MaxSamples --max-samples.
	Most, PerRule, MaxSamples int
	// Time is --grafana-searches-time, how long an incident's backtest
	// searches for; 0 for half of its own time.
	Time time.Duration
	// New asks Grafana's query API, a data source's plugin as pluginOf
	// says it.
	New func(pluginOf func(uid string) string, warn func(string)) replay.Searcher
}

// searchRead is how long what Grafana says of a rule's data sources is kept:
// a page's and the backtest asked from it read them once.
const searchRead = time.Minute

// searchFailed is how long a rule's page doesn't ask again after a read that
// failed; a backtest a person asks for asks every time.
const searchFailed = 30 * time.Second

// cantSearch is a searched backtest's refusal that asking again won't change:
// no day of it fits the caps, it searched and left the rule out, or Grafana
// refuses to say what a data source is. An approved change is refused by it;
// any other error is met again at the next round (checkEvidence).
type cantSearch struct{ err error }

func (e cantSearch) Error() string { return e.err.Error() }
func (e cantSearch) Unwrap() error { return e.err }

// notRead is a searched backtest that Grafana couldn't be read for: nothing
// was searched, and an approved change waits for the next round.
type notRead struct{ err error }

func (e notRead) Error() string { return e.err.Error() }
func (e notRead) Unwrap() error { return e.err }

// searchSources are what Grafana says of data sources some of which are
// searched.
type searchSources struct {
	at    time.Time
	kinds map[string]string
	info  source.SearchInfo
}

type searchReads struct {
	sync.Mutex
	m map[string]searchSources
	// failed is when a page's read of a rule, by uid, last failed.
	failed map[string]time.Time
}

// pageRule is asBacktested for a rule's page: it waits little for Grafana,
// and doesn't ask again soon after a failed read. r when it can't say.
func (s *Server) pageRule(ctx context.Context, r rules.Rule) rules.Rule {
	s.searchRead.Lock()
	at, failed := s.searchRead.failed[r.UID]
	s.searchRead.Unlock()
	if failed && s.now().Sub(at) < searchFailed {
		return r
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	can, err := s.asBacktested(ctx, r)
	if err == nil {
		return can
	}
	s.searchRead.Lock()
	defer s.searchRead.Unlock()
	if s.searchRead.failed == nil || len(s.searchRead.failed) >= 1024 {
		s.searchRead.failed = map[string]time.Time{}
	}
	s.searchRead.failed[r.UID] = s.now()
	return r
}

// searched reports whether a rule, as asBacktested gives it, is backtested
// by searching.
func searched(r rules.Rule) bool { return r.Unsupported == "" && len(r.Graph.SearchedRefs()) > 0 }

// searchedSources asks Grafana what the data sources uids are and, when one of
// them is searched, its frontend settings. Refused when either can't be
// read: a data source is searched only when Grafana says what it is.
func (s *Server) searchedSources(ctx context.Context, uids []string) (searchSources, error) {
	uids = slices.Sorted(slices.Values(uids))
	key := strings.Join(uids, "\x00")
	s.searchRead.Lock()
	kept, ok := s.searchRead.m[key]
	s.searchRead.Unlock()
	if ok && s.now().Sub(kept.at) < searchRead {
		return kept, nil
	}
	ctx, cancel := context.WithTimeout(s.askedFor(ctx), rulesReadTime)
	defer cancel()
	agent := "lapilli/" + s.cfg.Version
	unread := func(why string) error {
		return notRead{bad("it isn't backtested: Grafana's data sources couldn't be read: %s", verdict.Clean(clip(why, 200)))}
	}
	_, kinds, missed, err := source.GrafanaDataSources(ctx, s.cfg.Grafana, s.cfg.GrafanaToken, agent, uids)
	if err != nil {
		return searchSources{}, unread(err.Error())
	}
	if len(missed) > 0 {
		// Refused, or gone, it is so the next time too.
		for _, m := range missed {
			if strings.HasSuffix(m, "(HTTP 401)") || strings.HasSuffix(m, "(HTTP 403)") || strings.HasSuffix(m, "(HTTP 404)") {
				return searchSources{}, cantSearch{errors.Unwrap(unread(m))}
			}
		}
		return searchSources{}, unread(missed[0])
	}
	out := searchSources{at: s.now(), kinds: kinds}
	var search []string
	for _, u := range uids {
		if rules.SearchKind(kinds[u]) {
			search = append(search, u)
		}
	}
	if len(search) > 0 {
		if out.info, err = source.ReadSearchInfo(ctx, s.cfg.Grafana, s.cfg.GrafanaToken, agent, search); err != nil {
			return searchSources{}, notRead{bad("it isn't backtested: Grafana's settings couldn't be read, so nothing is searched: %s", verdict.Clean(clip(err.Error(), 200)))}
		}
	}
	s.searchRead.Lock()
	defer s.searchRead.Unlock()
	if s.searchRead.m == nil || len(s.searchRead.m) >= 128 {
		s.searchRead.m = map[string]searchSources{}
	}
	s.searchRead.m[key] = out
	return out, nil
}

// asBacktested is r, a rule in effect, as it can be backtested. With
// --grafana-searches, a Grafana rule on Elasticsearch or OpenSearch that is
// judged from Grafana's history is read to be searched (or left out, with
// why that is so); every other rule is r. What r is to the runs, the ledger
// and the hash a proposal is checked by stays r's.
func (s *Server) asBacktested(ctx context.Context, r rules.Rule) (rules.Rule, error) {
	if s.cfg.Searches == nil || r.UID == "" || r.Unsupported == "" || r.Unsupported == rules.Paused {
		return r, nil
	}
	uids := r.GrafanaUIDs()
	if len(uids) == 0 {
		return r, nil
	}
	src, err := s.searchedSources(ctx, uids)
	if err != nil || !slices.ContainsFunc(uids, func(u string) bool { return rules.SearchKind(src.kinds[u]) }) {
		return r, err
	}
	return s.readSearched(r, src), nil
}

// readSearched is r read again to be searched, with what Grafana says of its
// data sources (src).
func (s *Server) readSearched(r rules.Rule, src searchSources) rules.Rule {
	p := s.replayedAs()
	p.Searches, p.SearchBatches, p.Unplaced = true, src.info.Batches, nil
	kinds := maps.Clone(p.Kinds)
	if kinds == nil {
		kinds = map[string]string{}
	}
	maps.Copy(kinds, src.kinds)
	p.Kinds = kinds
	one := []rules.Rule{r}
	p.Apply(one)
	if searched(one[0]) {
		var by []string
		for _, ref := range one[0].Graph.SearchedRefs() {
			q := one[0].Graph.Searched[ref]
			name := rules.SearchName(q.Type) + " plugin " + src.info.Plugins[q.UID]
			if src.info.Plugins[q.UID] == "" {
				name = rules.SearchName(q.Type) + " plugin, version unknown"
			}
			if !slices.Contains(by, name) {
				by = append(by, name)
			}
		}
		one[0].SearchedBy = strings.Join(by, ", ")
	}
	return one[0]
}

// searching is ctx with the searches of one backtest or sweep of rs, rules
// asBacktested read; ctx as it is when none of them is searched.
func (s *Server) searching(ctx context.Context, rs ...rules.Rule) (context.Context, error) {
	return s.searchingThrough(ctx, nil, rs...)
}

// searchingThrough is searching, what asks Grafana passed through wrap, with
// the data sources it will ask.
func (s *Server) searchingThrough(ctx context.Context, wrap func(replay.Searcher, []string), rs ...rules.Rule) (context.Context, error) {
	var uids []string
	for _, r := range rs {
		if !searched(r) {
			continue
		}
		for _, u := range r.GrafanaUIDs() {
			if !slices.Contains(uids, u) {
				uids = append(uids, u)
			}
		}
	}
	if len(uids) == 0 || s.cfg.Searches == nil {
		return ctx, nil
	}
	src, err := s.searchedSources(ctx, uids)
	if err != nil {
		return ctx, err
	}
	c := s.cfg.Searches
	asker := c.New(func(uid string) string { return src.info.PluginOf[uid] }, func(m string) { s.log.Warn(m) })
	if wrap != nil {
		wrap(asker, uids)
	}
	return replay.WithSearches(ctx, replay.NewSearches(asker, c.Most, c.PerRule, c.MaxSamples)), nil
}

// The flags a shortened period is said to be shortened by.
const (
	searchesFlag = "--grafana-searches"
	perRuleFlag  = "--grafana-searches-per-rule"
)

// fitSearched is where a backtest of sets, ending at to, begins: at from
// when all of the period fits both caps, else the last whole number of days
// that does, with how many and the flags that shortened it. Refused when no
// day fits. It asks nothing.
func (s *Server) fitSearched(sets [][]rules.Rule, from, to time.Time) (time.Time, int, string, error) {
	c := s.cfg.Searches
	// Each cap is counted to on its own, so that both flags are said.
	over := func(from time.Time) string {
		var by []string
		if _, all := replay.NewSearchCounter(from, to, s.cfg.Step, c.Most, math.MaxInt).Count(false, sets...); all {
			by = append(by, searchesFlag)
		}
		if rule, _ := replay.NewSearchCounter(from, to, s.cfg.Step, math.MaxInt, c.PerRule).Count(false, sets...); rule {
			by = append(by, perRuleFlag)
		}
		return strings.Join(by, ", ")
	}
	flag := over(from)
	if flag == "" {
		return from, 0, "", nil
	}
	day := func(n int) time.Time { return to.Add(-time.Duration(n) * 24 * time.Hour) }
	// The whole days shorter than the period: fit have been seen to fit,
	// past is the first that is known not to.
	fit, past := 0, int((to.Sub(from)-1)/(24*time.Hour))+1
	for past-fit > 1 {
		mid := (fit + past) / 2
		if why := over(day(mid)); why == "" {
			fit = mid
		} else {
			past, flag = mid, why
		}
	}
	if fit == 0 {
		// A day at most is short enough to count in full.
		first := day(1)
		if first.Before(from) {
			first = from
		}
		all, most := replay.SearchCount(sets, first, to, s.cfg.Step)
		return from, 0, "", cantSearch{bad("it isn't backtested: not even a day of it can be searched within the caps: it takes %d searches in all and %d for the rule that asks most, --grafana-searches is %d and --grafana-searches-per-rule %d",
			all, most, c.Most, c.PerRule)}
	}
	return day(fit), fit, flag, nil
}

// searchedEnd is where a searched backtest of the rule the ledger calls name
// ends: the last evaluation the copies of Grafana's history of it hold, which
// its firings are counted beside, when that is a day before to at most; else
// to. The copies hold what is before their end, and a replay evaluates the
// end of its period too.
func (s *Server) searchedEnd(ctx context.Context, name string, from, to time.Time) (time.Time, error) {
	_, b, err := s.l.CoverageOf(ctx, ledger.GrafanaSource, name)
	if err != nil {
		return to, err
	}
	if end := b.Add(-time.Second).Truncate(s.cfg.Step).UTC(); !b.IsZero() && end.Before(to) && to.Sub(end) <= 24*time.Hour && end.After(from) {
		return end, nil
	}
	return to, nil
}

// searchedNote is what is said beside a backtest of the rule the ledger
// calls name, over [from, to], that searched: how it was shortened, and the
// firings the replay of the rule as it is found beside those Grafana's
// history recorded (on at any time in the period, one begun before it too, as
// the replay counts), only when the history was copied in over all of the
// period.
func (s *Server) searchedNote(ctx context.Context, name string, from, to time.Time, days int, flag string, found int) (*verdict.Searched, error) {
	out := &verdict.Searched{Days: days, Flag: flag}
	a, b, err := s.l.CoverageOf(ctx, ledger.GrafanaSource, name)
	if err != nil {
		return nil, err
	}
	if !a.IsZero() && !a.After(from) && b.After(to) {
		n, err := s.l.RuleFiringsOn(ctx, ledger.GrafanaSource, name, from, to)
		if err != nil {
			return nil, err
		}
		out.Found, out.Real, out.Note = &found, &n, verdict.SearchedNow
	}
	return out, nil
}
