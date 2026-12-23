package serve

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/content"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// What each rule says when it fires, checked (docs/design/content.md): of
// the rules as serve read them last. A change to a summary decides nothing
// about when a rule fires, so it makes no new version: the versions don't
// have what the rules say now.

// contentFinding is a problem with what a rule says, or how it is written.
type contentFinding struct {
	// Kind is the check: one of content.Checks, such as no_runbook.
	Kind string `json:"check"`
	// Class is content.Fact, content.Measured or content.Heuristic.
	Class string `json:"class"`
	// Key is what it says, in English: a key into the catalogs.
	Key string `json:"message"`
	// Detail is what in particular: a label, a severity, another rule, a
	// range, a template's error. From the rules: data, bounded.
	Detail string `json:"detail,omitempty"`
	// Outlasts is, of a for one event can't outlast (content.ForOutlasts),
	// the for and the range its condition counts events over.
	Outlasts *verdict.Outlast `json:"for_outlasts,omitempty"`
}

// same reports whether two findings say the same.
func (f contentFinding) same(g contentFinding) bool {
	return f.Kind == g.Kind && f.Class == g.Class && f.Key == g.Key && f.Detail == g.Detail
}

// Why is why a heuristic is only a guess, in English, a key into the
// catalogs too; "" for a fact or a measured check.
func (f contentFinding) Why() string { return content.Why(f.Kind) }

// saidRules are the rules as serve read them last, and what was found in
// them.
type saidRules struct {
	sync.Mutex
	rules []rules.Rule // --rule kept
	gen   int64        // counts the reads that found them changed
	// always are the names of those meant to fire all the time, whose
	// condition reads no series or that are labelled severity="none"
	// (alwaysOn), and named the names of them all, worked out at gen
	// alwaysAt.
	always   []string
	named    map[string]bool
	alwaysAt int64
	// scrape is the scrape intervals Prometheus gave, the global and each
	// job's, asked once a day; a zero global when it gave none.
	scrape   content.Scrapes
	scrapeAt time.Time
	// evaluation is the evaluation_interval Prometheus's configuration
	// gave, asked with the scrape intervals, with --loaded-rules: what a
	// rule group of its with no interval of its own runs at; 0 when not
	// known.
	evaluation time.Duration
	// jobsOf are the jobs each selector that names none comes from, as
	// asked (askJobs), and jobsAt when each was asked: kept a day, or an
	// hour when its query failed.
	jobsOf map[string][]string
	jobsAt map[string]time.Time
	// notify is what Grafana's notification templates show, read once an
	// hour with --grafana; notifyAt when, notifySum what it was read from.
	notify    *content.Notifications
	notifyAt  time.Time
	notifySum string
	// notifyWarned is set once Grafana refused them, which is logged once.
	notifyWarned bool
	// am is what Alertmanager's notification templates show, read once
	// an hour with --alertmanager-config; amAt when, amSum what it was
	// read from, amWarned what was logged of it last, so each is once.
	am       *content.Notifications
	amAt     time.Time
	amSum    string
	amWarned string
	// sends is where Grafana sends its alerts, asked with --grafana and
	// --alertmanager-config once an hour (askSends); sendsAt when,
	// sendsSum what it was, sendsWarned what was logged, so each is once.
	sends       source.GrafanaSends
	sendsAt     time.Time
	sendsSum    string
	sendsWarned string
	// What was found, and what it was found from.
	at    contentKey
	found *contentState
	// work is held while the check runs, so it runs once at a time: one
	// that waited takes what the one before it found.
	work sync.Mutex
	// checked counts the times the check ran.
	checked int
	// failed are the rules whose check failed, logged once each.
	failed map[string]bool
}

// contentKey is what the content check reads, so that what it found stands
// until one of them changes, and not on every write to the ledger (each
// notification kept is one): the rules as read last and the scrape
// interval; the names the latest version gives them; the firings, and how
// many make a rule noisy; and the hour, as its twelve weeks move on.
type contentKey struct {
	said, version, firings int64
	scrape                 string // content.Scrapes, as a line
	notify                 string // what Grafana's notifications were read from
	am                     string // what Alertmanager's configuration was read from
	sends                  string // where Grafana sends its alerts
	noisyN                 int
	noisyP                 float64
	noisyBy                string
	hour                   int64
}

type contentState struct {
	findings map[string][]contentFinding // by the rule's name in the ledger
	says     map[string]rules.Says
	// unchecked are the rules whose notification templates weren't
	// checked, and why (content.WhyWays and the rest), in English.
	unchecked map[string]string
}

// said keeps the rules as read now, for what they say.
func (s *Server) said(rs []rules.Rule) {
	s.saidRules.Lock()
	s.saidRules.rules = rs
	s.saidRules.gen++
	s.saidRules.Unlock()
}

// saidGen changes when what the rules say does: pages show it.
func (s *Server) saidGen() int64 {
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	return s.saidRules.gen
}

// statusConfig is a history that serves Prometheus's configuration.
type statusConfig interface {
	StatusConfig(ctx context.Context) (string, error)
}

// targetsAPI is a history that serves Prometheus's scrape targets.
type targetsAPI interface {
	Targets(ctx context.Context) ([]byte, error)
}

// askScrape asks Prometheus for its scrape intervals once a day, the
// global and each job's, unless --scrape-interval gives one: for the range
// check, and for the reduces a Grafana rule's replay asks the server to
// work out, at the interval of the series they read. Where that isn't
// served, the range check is off, and those reduces are asked at
// Grafana's resolution. Its targets, where they are served, say the job
// label each job's ends up with. With --loaded-rules, its configuration
// is read for its evaluation_interval too, --scrape-interval or not: what
// a group of its rules with no interval of its own runs at, which a
// backtest held to the incidents takes a pull request's rule file at
// (evaluationInterval).
func (s *Server) askScrape(ctx context.Context) {
	sc, ok := replay.Base(s.h).(statusConfig)
	scrapes := s.cfg.ScrapeInterval == 0
	if !ok || !scrapes && !s.cfg.Loaded {
		return
	}
	s.saidRules.Lock()
	fresh := !s.saidRules.scrapeAt.IsZero() && s.now().Sub(s.saidRules.scrapeAt) < 24*time.Hour
	s.saidRules.Unlock()
	if fresh {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var got content.Scrapes
	switch cfg, err := sc.StatusConfig(ctx); {
	case err == nil:
		got, _ = content.ScrapeConfig(cfg)
	case errors.Is(err, prom.ErrTooLarge) && scrapes:
		// Not a store that doesn't serve it: one whose configuration is
		// too large to read, which whoever runs lapilli can mend.
		s.log.Warn("Prometheus's configuration is larger than is read of it: the range check is off; give --scrape-interval", "err", err)
	case scrapes:
		s.log.Debug("no scrape interval from Prometheus: the range check is off", "err", err)
	default:
		s.log.Debug("no evaluation interval from Prometheus: a rule file's group with no interval is another rule than one of its rules API's", "err", err)
	}
	s.saidRules.Lock()
	s.saidRules.evaluation = got.Evaluation
	s.saidRules.Unlock()
	if !scrapes {
		s.saidRules.Lock()
		s.saidRules.scrapeAt = s.now()
		s.saidRules.Unlock()
		return
	}
	if ta, ok := replay.Base(s.h).(targetsAPI); ok && got.Global > 0 {
		if b, err := ta.Targets(ctx); err == nil {
			got.Targets(b)
		} else if errors.Is(err, prom.ErrTooLarge) {
			s.log.Warn("Prometheus's active targets are more than is read of them: a job is known by its name", "err", err)
		} else {
			s.log.Debug("no targets from Prometheus: a job is known by its name", "err", err)
		}
	}
	s.saidRules.Lock()
	if got.String() != s.saidRules.scrape.String() {
		s.saidRules.gen++ // what the pages show changes
	}
	s.saidRules.scrape, s.saidRules.scrapeAt = got, s.now()
	s.saidRules.Unlock()
}

// How long what askJobs asked is kept: a day, or an hour when its query
// failed.
const (
	jobsEvery = 24 * time.Hour
	jobsRetry = time.Hour
)

// askJobs asks the history which jobs the series of each selector that
// names no job come from (docs/design/content.md, "A range over a
// selector that names no job"), for the range check, of the rules as read:
// those not asked within a day, source.MaxAsk at most a look, one bounded
// query each, for source.JobsBudget in all: the rest at the next look. One whose
// query fails, or gives no job, is asked again an hour later; its range is
// counted as before meanwhile, and the log says how many failed.
func (s *Server) askJobs(ctx context.Context, rs []rules.Rule) {
	if !s.cfg.CheckContent || s.cfg.ScrapeInterval > 0 {
		return
	}
	scrape := s.scrapes()
	now := s.now()
	var ask []string
	s.saidRules.Lock()
	for _, sel := range content.ToAsk(rs, scrape) {
		at, ok := s.saidRules.jobsAt[sel]
		keep := jobsEvery
		if _, had := s.saidRules.jobsOf[sel]; ok && !had {
			keep = jobsRetry
		}
		if !ok || now.Sub(at) >= keep {
			ask = append(ask, sel)
		}
	}
	s.saidRules.Unlock()
	if len(ask) == 0 {
		return
	}
	jobs, failed, notAsked := source.JobsOf(ctx, replay.Base(s.h), ask, now)
	asked := ask[:len(ask)-notAsked]
	s.saidRules.Lock()
	if s.saidRules.jobsOf == nil {
		s.saidRules.jobsOf, s.saidRules.jobsAt = map[string][]string{}, map[string]time.Time{}
	}
	for _, sel := range asked {
		if js, ok := jobs[sel]; ok {
			if !slices.Equal(js, s.saidRules.jobsOf[sel]) {
				s.saidRules.gen++ // what the pages show changes
			}
			s.saidRules.jobsOf[sel] = js
		} else if _, had := s.saidRules.jobsOf[sel]; had {
			delete(s.saidRules.jobsOf, sel)
			s.saidRules.gen++
		}
		s.saidRules.jobsAt[sel] = now
	}
	// What the rules no longer read is let go.
	if len(s.saidRules.jobsAt) > 4*source.MaxAsk {
		for sel, at := range s.saidRules.jobsAt {
			if now.Sub(at) >= jobsEvery {
				delete(s.saidRules.jobsAt, sel)
				delete(s.saidRules.jobsOf, sel)
			}
		}
	}
	s.saidRules.Unlock()
	// Those not asked for the time are asked at the next look.
	if failed > 0 {
		s.log.Warn("the jobs some selectors' series come from couldn't be asked: their ranges are counted as before until they are, in an hour",
			"failed", failed)
	}
	if notAsked > 0 {
		s.log.Debug("the jobs some selectors' series come from are asked at the next look", "not_asked", notAsked)
	}
}

// jobsOf are the jobs each selector that names none comes from, as asked.
func (s *Server) jobsOf() map[string][]string {
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	return maps.Clone(s.saidRules.jobsOf)
}

// notifyEvery is how often Grafana's notification templates are read;
// notifyTime, how long the content check may route rules to them.
const (
	notifyEvery = time.Hour
	notifyTime  = 5 * time.Second
)

// askNotify reads, with --grafana, once an hour, Grafana's notification
// templates, contact points and policies (docs/design/serveops.md), which
// say what a Grafana rule's notifications show. Refused, the check goes on
// without them, and the log says why once.
func (s *Server) askNotify(ctx context.Context) {
	if !s.cfg.CheckContent || s.cfg.Grafana == "" {
		return
	}
	s.saidRules.Lock()
	fresh := !s.saidRules.notifyAt.IsZero() && s.now().Sub(s.saidRules.notifyAt) < notifyEvery
	s.saidRules.Unlock()
	if fresh {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ts, cps, ps, err := grafanaNotifications(ctx, s.cfg.Grafana, s.cfg.GrafanaToken, "lapilli/"+s.cfg.Version)
	var n *content.Notifications
	var skipped []string
	if err == nil {
		n, skipped, err = content.ReadNotifications(ts, cps, ps)
	}
	sum := ""
	if err == nil {
		h := sha256.Sum256(bytes.Join([][]byte{ts, cps, ps}, []byte{0}))
		sum = hex.EncodeToString(h[:])
	}
	s.saidRules.Lock()
	warn := err != nil && !s.saidRules.notifyWarned
	s.saidRules.notifyWarned = s.saidRules.notifyWarned || err != nil
	if sum != s.saidRules.notifySum {
		s.saidRules.gen++ // what the pages show changes
	}
	s.saidRules.notify, s.saidRules.notifyAt, s.saidRules.notifySum = n, s.now(), sum
	s.saidRules.Unlock()
	if warn {
		s.log.Warn("Grafana's notification templates can't be read: the content check goes on without them (a token reads them as a Viewer)", "err", err)
	}
	for _, x := range skipped {
		s.log.Debug("a notification template doesn't parse; passed over", "template", x)
	}
}

// askAlertmanager reads, with --alertmanager-config, once an hour,
// Alertmanager's configuration and the template files it names, or Mimir's
// or Cortex's (docs/design/content.md), which say what a rule's
// notifications show. Not read, the check goes on without them, and the
// log says why, once for each why; what is passed over in them, likewise.
func (s *Server) askAlertmanager(ctx context.Context) {
	if !s.cfg.CheckContent || s.cfg.AlertmanagerConfig == "" {
		return
	}
	s.saidRules.Lock()
	fresh := !s.saidRules.amAt.IsZero() && s.now().Sub(s.saidRules.amAt) < notifyEvery
	s.saidRules.Unlock()
	if fresh {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cfg []byte
	var files []source.TemplateFile
	var passed []string
	var err error
	if source.AlertmanagerURL(s.cfg.AlertmanagerConfig) {
		var found bool
		cfg, files, found, err = source.AlertmanagerAPI(ctx, s.cfg.AlertmanagerConfig, s.cfg.RulerTenant, source.Creds{TokenFile: s.cfg.RulerToken, User: s.cfg.RulerUser},
			"lapilli/"+s.cfg.Version, s.cfg.RulerTransport)
		if err == nil && !found {
			err = errors.New("the tenant has no Alertmanager configuration (HTTP 404)")
		}
	} else {
		cfg, files, passed, err = source.AlertmanagerFiles(s.cfg.AlertmanagerConfig)
	}
	var n *content.Notifications
	var skipped []string
	if err == nil {
		n, skipped, err = content.ReadAlertmanager(cfg, templateFiles(files))
	}
	sum := ""
	if err == nil {
		h := sha256.New()
		h.Write(cfg)
		for _, f := range files {
			fmt.Fprintf(h, "\x00%d:%s\x00", len(f.Name), f.Name)
			h.Write(f.Text)
		}
		sum = hex.EncodeToString(h.Sum(nil))
	}
	told := ""
	if err != nil {
		told = err.Error()
	}
	told += strings.Join(append(passed, skipped...), "\n")
	s.saidRules.Lock()
	warn := told != s.saidRules.amWarned
	s.saidRules.amWarned = told
	if sum != s.saidRules.amSum {
		s.saidRules.gen++ // what the pages show changes
	}
	s.saidRules.am, s.saidRules.amAt, s.saidRules.amSum = n, s.now(), sum
	s.saidRules.Unlock()
	if !warn {
		return
	}
	if err != nil {
		s.log.Warn("Alertmanager's notification templates can't be read: the content check goes on without them", "err", err)
	}
	for _, x := range append(passed, skipped...) {
		s.log.Warn("Alertmanager's configuration: passed over", "what", x)
	}
}

// grafanaAlertmanagers asks where Grafana sends its alerts; tests replace it.
var grafanaAlertmanagers = source.GrafanaAlertmanagers

// askSends asks, with --grafana and --alertmanager-config, once an hour,
// where Grafana sends its alerts (docs/design/content.md): to an external
// Alertmanager, its rules are checked against the configuration given. A
// Grafana that answers otherwise leaves the check as it was, and the log
// says why, once for each why.
func (s *Server) askSends(ctx context.Context) {
	if !s.cfg.CheckContent || s.cfg.Grafana == "" || s.cfg.AlertmanagerConfig == "" {
		return
	}
	s.saidRules.Lock()
	fresh := !s.saidRules.sendsAt.IsZero() && s.now().Sub(s.saidRules.sendsAt) < notifyEvery
	s.saidRules.Unlock()
	if fresh {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	g, err := grafanaAlertmanagers(ctx, s.cfg.Grafana, s.cfg.GrafanaToken, "lapilli/"+s.cfg.Version)
	sum, told := "", ""
	if err != nil {
		g, told = source.GrafanaSends{}, err.Error()
	} else if g.External() {
		sum = fmt.Sprintf("%s/%d", g.Choice, g.Active)
		told = g.Several()
	}
	s.saidRules.Lock()
	warn := told != s.saidRules.sendsWarned
	s.saidRules.sendsWarned = told
	if sum != s.saidRules.sendsSum {
		s.saidRules.gen++ // what the pages show changes
	}
	s.saidRules.sends, s.saidRules.sendsAt, s.saidRules.sendsSum = g, s.now(), sum
	s.saidRules.Unlock()
	if warn && err == nil && told != "" {
		s.log.Warn(told)
	}
	if warn && err != nil {
		s.log.Warn("where Grafana sends its alerts can't be read: its rules are checked against its own notification templates only", "err", err)
	}
}

// grafanaSends is where Grafana sends its alerts, as asked last, and a
// line of what it was; the zero value, checked as before, when not known.
func (s *Server) grafanaSends() (source.GrafanaSends, string) {
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	return s.saidRules.sends, s.saidRules.sendsSum
}

// templateFiles are template files as source reads them, as the content
// check takes them.
func templateFiles(fs []source.TemplateFile) []content.TemplateFile {
	out := make([]content.TemplateFile, len(fs))
	for i, f := range fs {
		out[i] = content.TemplateFile(f)
	}
	return out
}

// alertmanager is what Alertmanager's notification templates show, as
// read last, and what they were read from; nil when not read.
func (s *Server) alertmanager() (*content.Notifications, string) {
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	return s.saidRules.am, s.saidRules.amSum
}

// grafanaNotifications reads Grafana's notifications; tests replace it.
var grafanaNotifications = source.GrafanaNotifications

// notifications are what Grafana's notification templates show, as read
// last, and what they were read from; nil when not read.
func (s *Server) notifications() (*content.Notifications, string) {
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	return s.saidRules.notify, s.saidRules.notifySum
}

// evaluationInterval is the evaluation_interval of the Prometheus whose
// rules API serve reads (--loaded-rules), as its configuration says; 0
// when serve doesn't read its rules so, or the configuration wasn't read
// or doesn't say it.
func (s *Server) evaluationInterval() time.Duration {
	if !s.cfg.Loaded {
		return 0
	}
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	return s.saidRules.evaluation
}

// scrapes are the intervals the range check counts with; a zero global
// when not known.
func (s *Server) scrapes() content.Scrapes {
	if s.cfg.ScrapeInterval > 0 {
		return content.Scrapes{Global: s.cfg.ScrapeInterval}
	}
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	return s.saidRules.scrape
}

// contentFindings are the problems with what each rule says, or how it is
// written, by the rule's name in the ledger, facts first; empty with
// --check-content=false.
func (s *Server) contentFindings(ctx context.Context) (map[string][]contentFinding, error) {
	st, err := s.content(ctx)
	if err != nil {
		return nil, err
	}
	return st.findings, nil
}

func (s *Server) content(ctx context.Context) (*contentState, error) {
	none := &contentState{findings: map[string][]contentFinding{}, says: map[string]rules.Says{}}
	if !s.cfg.CheckContent {
		return none, nil
	}
	_, rs, st, err := s.contentCached(ctx)
	if err != nil || st != nil {
		return st, err
	}
	if len(rs) == 0 {
		return none, nil
	}
	s.saidRules.work.Lock()
	defer s.saidRules.work.Unlock()
	key, rs, st, err := s.contentCached(ctx)
	if err != nil || st != nil {
		return st, err
	}
	if len(rs) == 0 {
		return none, nil
	}
	if st, err = s.checkContent(ctx, rs, s.scrapes()); err != nil {
		return nil, err
	}
	s.saidRules.Lock()
	s.saidRules.at, s.saidRules.found = key, st
	s.saidRules.checked++
	s.saidRules.Unlock()
	return st, nil
}

// contentCached is what the content check reads now, the rules as read
// last, and what it found, when it found it from the same.
func (s *Server) contentCached(ctx context.Context) (contentKey, []rules.Rule, *contentState, error) {
	scrape := s.scrapes()
	o, err := s.options(ctx)
	if err != nil {
		return contentKey{}, nil, nil, err
	}
	version, err := s.l.LatestID(ctx)
	if err != nil {
		return contentKey{}, nil, nil, err
	}
	_, notified := s.notifications()
	_, am := s.alertmanager()
	_, sends := s.grafanaSends()
	key := contentKey{version: version, firings: s.l.ChangedAny(), scrape: scrape.String(), notify: notified, am: am, sends: sends, noisyN: o.NoisyFirings, noisyP: o.NoisyPrecision, noisyBy: o.NoisyBy,
		hour: s.now().Unix() / 3600}
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	key.said = s.saidRules.gen
	if s.saidRules.found != nil && s.saidRules.at == key {
		return key, nil, s.saidRules.found, nil
	}
	return key, s.saidRules.rules, nil, nil
}

// checkContent checks the rules as read, under the names the ledger
// judges them by, with what the ledger measured.
func (s *Server) checkContent(ctx context.Context, rs []rules.Rule, scrape content.Scrapes) (*contentState, error) {
	named, err := s.sayNames(ctx, rs)
	if err != nil {
		return nil, err
	}
	// What was judged: the labels the alerts had over twelve weeks, and
	// which rules were noisy over four.
	seen, err := s.l.LabelNames(ctx, s.now().AddDate(0, 0, -7*weeks))
	if err != nil {
		return nil, err
	}
	t, err := s.tallies(ctx, 4)
	if err != nil {
		return nil, err
	}
	// The firings judged, and those that caught something: a week with no
	// record, its white ones alone.
	sums := map[int64][2]int{}
	for _, w := range t.weeks {
		for id, x := range t.by[w] {
			u := t.unjudged(w, id)
			c, judged := sums[id], x.Firings-(u.Firings-u.White)
			sums[id] = [2]int{c[0] + judged, c[1] + x.White}
		}
	}
	noisyRule := map[string]bool{}
	for id, c := range sums {
		if row, ok := t.rules[id]; ok && row.Source == "" && t.noisyOver(t.weeks, id, c[0], c[1]) {
			noisyRule[row.Name] = true
		}
	}
	notify, _ := s.notifications()
	am, _ := s.alertmanager()
	// Grafana sends to an external Alertmanager: its rules are checked
	// against the one given; to it alone, not against its own.
	sends, _ := s.grafanaSends()
	external := am != nil && sends.External()
	if external && !sends.Internal() {
		notify = nil
	}
	unchecked := map[string]string{}
	fs := content.Check(named, content.Options{Runbooks: s.cfg.RunbookAnnotations, Texts: s.cfg.TextAnnotations, SeverityLabels: s.cfg.Options.SeverityLabels, Severities: s.cfg.Severities, Scrape: scrape.Global, Jobs: scrape.Jobs, Notify: notify,
		Alertmanager: am, GrafanaExternal: external, JobsOf: s.jobsOf(),
		// Routing the rules to Grafana's contact points has a budget of its
		// own, and a time: the check holds what pages and /metrics wait on.
		NotifyBy:  time.Now().Add(notifyTime),
		Unchecked: func(rule, why string) { unchecked[rule] = why },
		Seen: func(rule string) (map[string]bool, bool) {
			m, ok := seen[rule]
			return m, ok
		},
		Noisy:  func(rule string) bool { return noisyRule[rule] },
		Failed: s.contentFailed})
	if len(unchecked) > 0 {
		whys := map[string]int{}
		for _, why := range unchecked {
			whys[why]++
		}
		s.log.Warn("some rules' notification templates weren't checked", "rules", len(unchecked), "why", whys)
	}
	st := &contentState{findings: map[string][]contentFinding{}, says: map[string]rules.Says{}, unchecked: unchecked}
	for i, r := range named {
		st.says[r.Name] = r.Says
		// What a for one event can't outlast means, asked of the rule once,
		// and only of one found so.
		var outlasts *verdict.Outlast
		if slices.ContainsFunc(fs[i], func(f content.Finding) bool { return f.Check == content.ForOutlasts }) {
			if h, ok := r.ForOutlasts(); ok {
				outlasts = &verdict.Outlast{For: r.For, Window: h.Longest, Query: h.Queried}
			}
		}
		for _, f := range fs[i] {
			cf := contentFinding{Kind: f.Check, Class: f.Class, Key: content.Message(f.Check), Detail: f.Detail}
			if f.Check == content.ForOutlasts {
				cf.Outlasts = outlasts
			}
			if !slices.ContainsFunc(st.findings[r.Name], cf.same) { // a rule read twice, from two files
				st.findings[r.Name] = append(st.findings[r.Name], cf)
			}
		}
	}
	return st, nil
}

// contentFailed logs, once for each rule, that the content check failed on
// it: a fault of the check's, which leaves the rule with no findings.
func (s *Server) contentFailed(rule string, err error) {
	s.saidRules.Lock()
	first := !s.saidRules.failed[rule]
	if first {
		if s.saidRules.failed == nil {
			s.saidRules.failed = map[string]bool{}
		}
		s.saidRules.failed[rule] = true
	}
	s.saidRules.Unlock()
	if first {
		s.log.Error("the content check failed on a rule: it has no findings", "rule", rule, "err", err)
	}
}

// sayNames gives the rules read the names the ledger judges them under, as
// the latest version has them: a rule keeps its name by its group, name,
// labels and uid, which a change to what it says leaves alone. One the
// ledger has no version with yet keeps its own.
func (s *Server) sayNames(ctx context.Context, rs []rules.Rule) ([]rules.Rule, error) {
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		return rs, err
	}
	all, names, err := s.named(ctx, latest.ID)
	if err != nil {
		return nil, err
	}
	had := map[string]string{}
	for i, r := range all {
		if names[i] != "" {
			had[identity(r)] = names[i]
		}
	}
	out := make([]rules.Rule, len(rs))
	for i, r := range rs {
		if n, ok := had[identity(r)]; ok && n != r.Name {
			r.Alert, r.Name = r.AlertName(), n
		}
		out[i] = r
	}
	return out, nil
}

// contentCount is how many problems of each kind a rule has.
type contentCount struct {
	Facts, Measured, Guesses int
}

func countOf(fs []contentFinding) contentCount {
	var c contentCount
	for _, f := range fs {
		switch f.Class {
		case content.Fact:
			c.Facts++
		case content.Measured:
			c.Measured++
		default:
			c.Guesses++
		}
	}
	return c
}

// CheckRunbookBase refuses a --runbook-base that isn't an https URL, or has
// a user name, a query or an anchor.
func CheckRunbookBase(base string) error { return content.CheckBase(base) }

// saysView is what a rule says, as its page shows it.
type saysView struct {
	// Unchecked is why its notification templates weren't checked, in
	// English; "" when they were, or it has none.
	Unchecked string
	rules.Says
	// RunbookLink is the runbook when it is a link to follow: an http or
	// https URL with no template in it.
	RunbookLink string
	// Problems are facts and what was measured; Guesses, heuristics.
	Problems, Guesses []contentFinding
}

// saysViewOf is what a rule says, its runbook read from the annotations
// runbooks names (content.RunbookAnnotations when nil), and a path in the
// rules' repository a link under base, when given.
func saysViewOf(says rules.Says, fs []contentFinding, runbooks, texts []string, base string) *saysView {
	// What it says in an annotation of texts alone is shown as its
	// description.
	if says.Summary == "" && says.Description == "" {
		says.Description = content.Text(says, texts)
	}
	says.Runbook = content.Runbook(says, runbooks)
	v := &saysView{Says: says, RunbookLink: content.Link(says)}
	if v.RunbookLink == "" {
		v.RunbookLink = content.RepoLink(base, says.Runbook)
	}
	for _, f := range fs {
		if f.Class == content.Heuristic {
			v.Guesses = append(v.Guesses, f)
		} else {
			v.Problems = append(v.Problems, f)
		}
	}
	return v
}
