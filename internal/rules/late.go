package rules

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Lateness is how late rules' metrics are taken to arrive, as --late gives
// it: for the rules a pattern matches, or for every rule.
type Lateness []Late

// Late is one --late: rules whose name, or the file or cloud they were
// read from, matches Match (every rule when nil) are replayed as if their
// metrics arrived D after their time.
type Late struct {
	Match *regexp.Regexp
	D     time.Duration
}

// maxLate is the longest a metric is taken to be late: a day, past which a
// replay would read a day that isn't the one it judges.
const maxLate = 24 * time.Hour

// ParseLate reads one --late: DUR, or PATTERN=DUR.
func ParseLate(v string) (Late, error) {
	pat, d := "", v
	if i := strings.LastIndexByte(v, '='); i >= 0 {
		pat, d = v[:i], v[i+1:]
	}
	dur, err := duration(d)
	if err != nil || dur <= 0 || dur > maxLate {
		return Late{}, fmt.Errorf("--late %s: want a duration up to 24h, or PATTERN=DURATION", v)
	}
	l := Late{D: dur}
	if pat != "" {
		if l.Match, err = regexp.Compile(pat); err != nil {
			return Late{}, fmt.Errorf("--late %s: %v", v, err)
		}
	}
	return l, nil
}

// Of is how late r's metrics are taken to arrive: the first --late whose
// pattern matches it, or else one with no pattern; 0 when none does.
func (ls Lateness) Of(r Rule) time.Duration {
	var all time.Duration
	for _, l := range ls {
		switch {
		case l.Match == nil:
			if all == 0 {
				all = l.D
			}
		case l.Match.MatchString(r.AlertName()) || l.Match.MatchString(r.Name) || r.Source != "" && l.Match.MatchString(r.Source) ||
			r.Cloud != "" && l.Match.MatchString(r.Cloud):
			return l.D
		}
	}
	return all
}

// Replaying is how rules are replayed, which isn't part of them: how late
// their metrics arrive (--late), how often the history was scraped
// (--scrape-interval), and the scrape interval each Grafana data source
// says it has, as read from Grafana.
type Replaying struct {
	Late   Lateness
	Scrape time.Duration
	// DataSources, when known, are what Grafana's $__rate_interval is put
	// in with; for a data source not among them, Scrape, or Grafana's 15s.
	DataSources DataSources
	// ScrapeOf, without Scrape, is how often the series an expression
	// reads were scraped, as Prometheus's configuration says; 0 when not
	// known. Nil when the configuration isn't known.
	ScrapeOf func(expr string) time.Duration
	// Points is --datadog-step: the interval a Datadog monitor's metric is
	// asked at, when finer than the replay's own.
	Points time.Duration
	// Kinds are the types Grafana says its data sources are, by uid: a
	// Grafana rule whose condition reads a Loki one is LogQL
	// (docs/design/loki.md).
	Kinds map[string]string
	// PromQLTypes are --grafana-promql-types: data sources' types, beside
	// those lapilli knows, whose queries are PromQL.
	PromQLTypes []string
	// Places are where a Loki ruler runs each of its groups within its
	// interval, as its rules API says, by Place.
	Places map[Place]time.Duration
	// Listing and LokiListing are the groups the history's rules API lists,
	// and the Loki's: a group read from a rule file is placed where the one
	// of its name runs (Listing.Place), and what couldn't be is collected
	// in Unplaced, when it is not nil. Nil Listing: not read.
	Listing, LokiListing *Listing
	Unplaced             *Unplaced
	// NoLoki says there is no Loki to ask a Loki ruler's rules of (no
	// --loki): they are listed, not replayed.
	NoLoki bool
	// NoGrafanaLoki says there is no way to a Grafana rule's Loki: neither
	// --grafana's data source proxy nor --loki.
	NoGrafanaLoki bool
	// OneLoki says --loki is the only way to a Loki, with no --grafana: it
	// is one Loki, whatever data source a rule names, so a condition that
	// reads two Loki data sources can't have each asked of its own.
	OneLoki bool
	// NoGrafanaPoints is --grafana-points=false: a Grafana reduce over one
	// kind's range queries is worked out on the replay's steps, as before
	// 0.76, not on Grafana's points (Graph.OnSteps), and a mean asked of the
	// server (a classic condition's avg, a reduce's mean straight over a
	// Prometheus range query) is asked at the scrape interval, as before
	// 0.76 (Graph.AtTheScrape). One over Prometheus and Loki together has
	// no steps to be worked out on, and stays.
	NoGrafanaPoints bool
	// Searches is --grafana-searches above 0: a Grafana rule on an
	// Elasticsearch or OpenSearch data source is read to be replayed by
	// searching it through Grafana's query API
	// (docs/design/grafanadatasources.md).
	Searches bool
	// SearchBatches says Grafana answers several evaluations of an
	// Elasticsearch query in one request (12.2 and later).
	SearchBatches bool
}

// FromFile reports whether a rule was read from a rule file, whose group's
// place within its interval a rules API that runs the group may say, and
// whether the rule is a Loki ruler's: a Prometheus rule file's, a
// PrometheusRule's or a ConfigMap's, or a Loki ruler's rule file's. Not a
// rule read from an API, a Grafana rule, a cloud's alarm, nor a ruler's
// namespace's, which place themselves.
func (r Rule) FromFile() (ok, loki bool) {
	switch {
	case r.Graph != nil || r.Cloud != "" || r.Namespace != "" || r.Vmalert:
		return false, false
	case r.Logs == "" && r.Prometheus && r.Source != "api":
		return true, false
	case r.Logs == LokiRuler && r.LokiFile:
		return true, true
	}
	return false, false
}

// PlaceFiles sets the Phase of each of rs read from a rule file (FromFile)
// from the listing of the rules API that runs its group, as Listing and
// LokiListing have them, when it can be; one whose group's interval the file
// doesn't give is placed at the one the API says (Placed). Without a listing, nothing is
// said of the rule.
func (p Replaying) PlaceFiles(rs []Rule) {
	for i := range rs {
		if ok, loki := rs[i].FromFile(); ok {
			if loki {
				p.place(&rs[i], p.LokiListing)
			} else {
				p.place(&rs[i], p.Listing)
			}
		}
	}
}

func (p Replaying) place(r *Rule, l *Listing) {
	if l == nil || r.Phase != 0 || r.Unsupported != "" {
		return
	}
	d, every, why := l.Place(r.Group, r.Interval)
	if why != "" {
		p.Unplaced.add(r.Group, why)
		return
	}
	r.Phase = d
	p.noteSecond(r)
	if r.Interval <= 0 {
		// The file gives no interval: the server's own, for placing and
		// for replaying the group as often as it runs, and no more.
		r.Placed = every
	}
	p.Unplaced.add(r.Group, "")
}

// noteSecond says of a Loki rule placed to a fraction of a second whose
// expression can't be moved back by an offset (LogQLBack) that it is asked
// at the second (Rule.AskedPhase).
func (p Replaying) noteSecond(r *Rule) {
	if why := r.CannotBack(); why != "" {
		p.Unplaced.addSecond(r.Group, why)
	}
}

// Place is a Loki ruler's group: its namespace and its name.
type Place struct{ Namespace, Group string }

// Apply sets Late and Scrape on each of rs, reads a Grafana rule's queries
// again with its data sources' scrape intervals, and, without Scrape, sets
// how often each of its reduces' history was scraped.
func (p Replaying) Apply(rs []Rule) {
	for i := range rs {
		rs[i].Late, rs[i].Scrape = p.Late.Of(rs[i]), p.Scrape
		if m := rs[i].Monitor; m != nil {
			rs[i].Points = p.Points
			if m.Composite != nil {
				m2, c := *m, *m.Composite
				c.Of = slices.Clone(c.Of)
				p.Apply(c.Of)
				m2.Composite, rs[i].Monitor = &c, &m2
			}
		}
		if rs[i].unread != nil && (len(p.Kinds) > 0 || len(p.PromQLTypes) > 0) {
			// Read again, with what Grafana says its data sources are, and
			// the types taken as PromQL.
			if g, err := buildGraph(rs[i].unread, p.DataSources, p.Kinds, p.search(), p.PromQLTypes); err != nil {
				rs[i].Unsupported = err.Error()
			} else {
				rs[i].Graph, rs[i].Unsupported, rs[i].unread = g, "", nil
			}
		}
		if rs[i].Graph != nil && rs[i].Unsupported == "" {
			g, err := rs[i].Graph.withSources(p.DataSources, p.Scrape, p.Kinds, p.PromQLTypes)
			if err != nil {
				rs[i].Unsupported = err.Error()
			} else {
				rs[i].Graph, rs[i].Logs = g, g.Logs
			}
		}
		if r := &rs[i]; r.Graph != nil && r.Unsupported == "" && p.OneLoki && len(r.Graph.Lokis) > 1 {
			r.Unsupported = fmt.Sprintf("its condition reads %d Loki data sources (%s), which one --loki can't tell apart: read the rules with --grafana to ask each through Grafana", len(r.Graph.Lokis), strings.Join(r.Graph.Lokis, ", "))
		} else if r.Graph != nil && r.Unsupported == "" && p.NoGrafanaLoki && r.Graph.Together {
			// The condition reads a Loki it has no way to: it can't be left
			// as a query on another data source.
			r.Unsupported = "its condition reads Prometheus and Loki together: read the rules with --grafana, or give --loki URL, to replay it"
			if len(r.Graph.Lokis) > 1 {
				// A single --loki can't tell the data sources apart.
				r.Unsupported = fmt.Sprintf("its condition reads Prometheus and %d Loki data sources (%s) together: read the rules with --grafana to replay it", len(r.Graph.Lokis), strings.Join(r.Graph.Lokis, ", "))
			}
		} else if r.Graph != nil && r.Unsupported == "" && p.NoGrafanaLoki && len(r.Graph.Aside) > 0 {
			// No way to the Loki its query beside the condition is on: it
			// is a query on another data source, which isn't asked.
			r.Graph = r.Graph.AsOther()
		}
		switch r := &rs[i]; {
		case r.Unsupported != "" || r.Logs == "":
		case r.Graph == nil && p.NoLoki:
			r.Unsupported = "it is LogQL, from a Loki ruler: give --loki URL to replay it"
		case r.Graph != nil && p.NoGrafanaLoki:
			r.Unsupported = "its condition reads Loki: read the rules with --grafana, or give --loki URL, to replay it"
			if len(r.Graph.Lokis) > 1 {
				r.Unsupported = fmt.Sprintf("its condition reads %d Loki data sources (%s), which one --loki can't tell apart: read the rules with --grafana to replay it", len(r.Graph.Lokis), strings.Join(r.Graph.Lokis, ", "))
			}
		case r.Graph == nil:
			if d, ok := p.Places[Place{r.Namespace, r.Group}]; ok {
				r.Phase = d
				p.noteSecond(r)
			}
		}
		if r := &rs[i]; p.NoGrafanaPoints && r.Graph != nil && r.Unsupported == "" {
			r.Graph = r.Graph.OnSteps().AtTheScrape()
		}
		p.PlaceFiles(rs[i : i+1])
		rs[i].Scrapes = nil
		if p.Scrape > 0 || p.ScrapeOf == nil || rs[i].Graph == nil {
			continue
		}
		// The asks the rule falls back to on the replay's steps (a direct
		// reduce over an odd offset becomes one there) are given a scrape
		// interval as the option's are, so the fallback is the option.
		for _, g := range []*Graph{rs[i].Graph, rs[i].Graph.OnSteps()} {
			for ref, a := range g.Asks {
				if d := p.ScrapeOf(a.Expr); d > 0 {
					if rs[i].Scrapes == nil {
						rs[i].Scrapes = map[string]time.Duration{}
					}
					rs[i].Scrapes[ref] = d
				}
			}
		}
	}
}

// TakePromQL reads again, with PromQLTypes, each Grafana rule of rs that
// was left out when read without them, and changes nothing else of rs. It
// is for rules that are compared and not replayed, so that each is the one
// Apply makes of it (Rule.Key holds why a rule is left out).
func (p Replaying) TakePromQL(rs []Rule) {
	for i := range rs {
		if rs[i].unread == nil || len(p.PromQLTypes) == 0 {
			continue
		}
		if g, err := buildGraph(rs[i].unread, p.DataSources, p.Kinds, nil, p.PromQLTypes); err == nil {
			rs[i].Graph, rs[i].Unsupported, rs[i].unread, rs[i].Logs = g, "", nil, g.Logs
		}
	}
}

// search is how searched queries are read; nil with --grafana-searches 0.
func (p Replaying) search() *searchOptions {
	if !p.Searches {
		return nil
	}
	return &searchOptions{batched: p.SearchBatches}
}
