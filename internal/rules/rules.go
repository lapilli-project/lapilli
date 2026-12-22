// Package rules reads alert rules in a form that can be replayed against
// history: PromQL for a Prometheus rule, queries and expressions for a
// Grafana rule.
//
// It reads Prometheus rule files, PrometheusRule resources, Grafana alerting
// provisioning files, each cloud's managed Prometheus rule groups, Google
// Cloud Monitoring alerting policies, New Relic's NRQL conditions (with
// WithNewRelic), and ConfigMaps that hold any of them.
package rules

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/nrql"
	"lapilli.dev/internal/sse"
)

// Rule is one alert rule.
type Rule struct {
	Name string
	// Alert is the name its alerts carry (alertname) when Name was made
	// another, to tell it apart from rules of the same name; "" when it is
	// Name. AlertName gives it either way.
	Alert  string
	Group  string
	Source string // the file it came from
	// Address is, for a rule read from Terraform's JSON, the address of the
	// grafana_rule_group it is in (module path included), as Terraform
	// names it; "" for any other.
	Address string
	// Expr, for a Prometheus rule, returns a series while the condition
	// holds.
	Expr string
	// Graph, for a Grafana rule, is its queries and expressions.
	Graph *Graph
	// Monitor, for a Datadog metric monitor, is what it says; its Cloud is
	// CloudDatadog and its Expr is empty. Only read where a context asks
	// (WithMonitors).
	Monitor *Monitor
	// Points, for a Datadog monitor, is the interval --datadog-step asks
	// its metric at; 0 by its window. How the rule is replayed, not part of
	// the rule.
	Points time.Duration
	For    time.Duration
	// KeepFiringFor keeps an alert firing that long after its condition
	// stops holding.
	KeepFiringFor time.Duration
	// Interval is how often the rule's group is evaluated; zero when the
	// file doesn't say.
	Interval time.Duration
	// Placed is how often the rule's group runs when its file gives no
	// interval, as the history's rules API says (the global
	// evaluation_interval), for placing the group (Replaying.PlaceFiles)
	// and replaying it as often as the server runs it. Not the rule's own:
	// neither Key nor Whole has it. Zero otherwise.
	Placed time.Duration
	// QueryOffset is how long before each evaluation a Prometheus rule's
	// query is asked at: its group's query_offset.
	QueryOffset time.Duration
	// GroupLabels and Limit are its group's labels and limit, which
	// Prometheus 3 gives each of its rules: the labels under the rule's own
	// (AlertLabels); past the limit, as many alerts at once, it drops every
	// alert of the rule and marks it failed, which a replay doesn't
	// (UnseenLimit). Neither is in Key, which a rule's name, its version in
	// lapilli serve and a proposal's hash hang on, as they did before
	// Lapilli read them: Whole has them, for what a comparison compares.
	GroupLabels map[string]string
	Limit       int
	// Phase, for a rule read from an API that runs it, is where its group
	// is placed within its interval, as the group's last evaluation there
	// says, to the millisecond (Prometheus asks at the millisecond: states.md,
	// section 12), or as its hash does; vmalert's by its eval_offset and
	// alignment, to the second (FromAPI): it is evaluated at times Phase past a whole number of
	// intervals since the Unix epoch, as Prometheus places a group by a
	// hash of its name and file. Zero when not known.
	Phase time.Duration
	// AtSecond is set where another version of a Loki rule can't be asked
	// where its ruler asks it (Rule.CannotBack): every version is asked at its
	// Phase to the second, so that they are evaluated at one place
	// (OnePlace). How the rule is replayed, not part of the rule.
	AtSecond bool
	// Late is how long its metrics are taken to arrive after their time,
	// for a replay that sees only what had arrived (--late): each
	// evaluation reads the history as it stood Late before it, when that
	// is more than QueryOffset, or a Grafana query's own window end. It is
	// how the rule is replayed, not part of the rule.
	Late time.Duration
	// Scrape is how often the history's samples were scraped
	// (--scrape-interval), for the reduces a Grafana rule's replay asks the
	// server to work out (Ask.PromQL); 0 when not known. How the rule is
	// replayed, not part of the rule.
	Scrape time.Duration
	// Scrapes, of a Grafana rule without Scrape, are how often the history
	// each of its asks reads was scraped, by the ref of the ask, as
	// Prometheus's configuration says (Replaying.ScrapeOf).
	Scrapes map[string]time.Duration
	Labels  map[string]string
	// UID is a Grafana rule's uid, which stays the same when it is edited.
	UID string
	// Digest, for a Grafana rule, changes when anything in the rule does.
	Digest string
	// Exact, for a Grafana rule, is a hash of the rule as it is written,
	// with each value's type and every string quoted, so that two rules
	// written differently in any way differ (Digest, which is kept in a
	// Key, prints values as fmt does and cannot tell true from "true").
	// Exactly says whether a rule changed; it is not in Key or Whole.
	Exact string
	// Fingerprint, for a Grafana rule, changes when what Grafana starts
	// its alerts afresh on does: not, for one, its annotations.
	Fingerprint string
	// FingerprintFrom134 is Fingerprint as Grafana 13.4 and later work it
	// out, which it carries a rule's alerts across more changes on (a
	// threshold, for, the group, a recording rule's settings): what
	// UseFingerprint134 puts in Fingerprint for a Grafana known to be so.
	FingerprintFrom134 string
	// Unsupported says why the rule can't be replayed.
	Unsupported string
	// Failed, of a Grafana rule replayed, are its queries outside its
	// condition that failed (UnseenFailed): not the rule, whose condition
	// was worked out, but whether they returned anything isn't known.
	Failed []string
	// Errored, of a Grafana rule replayed, is how often its evaluation
	// ended in Grafana's own Error, which history shows, and why (a
	// condition that repeats labels, a math step past Grafana's memory
	// limit), and so did what its execErrState says; nil for never.
	Errored *Errored
	// OnSteps, of a Grafana rule replayed, is why a reduce of one kind's
	// range queries was worked out on the replay's steps, not on Grafana's
	// points, when it was (OnStepsBound); "" for never.
	OnSteps string
	// Vanished says, of a Datadog monitor replayed, that a group of it
	// stopped reporting while firing, and is held firing.
	Vanished bool
	// SearchedBare, of a rule replayed by searching, says it fired on a
	// window with no documents before its query was seen to hold any.
	SearchedBare bool
	// SearchedBy, of a rule replayed by searching, is the data source's
	// plugin and its version, as Grafana said.
	SearchedBy string
	// Cloud, for an alarm read from a cloud's or a monitoring tool's own
	// list (cloudwatch, google, newrelic), says so: such an alarm keeps no
	// series of what it fired, as Prometheus's ALERTS is, for a replay to
	// be set beside.
	Cloud string
	// NRQL, for a New Relic condition, is one priority of it; Expr is "",
	// so that nothing reading PromQL reads it (docs/design/newrelic.md).
	NRQL *nrql.Condition
	// KeptFrom, of a New Relic rule replayed, is the first day New Relic
	// still keeps the data it reads, when that is after the period starts
	// (2026-12-07); FacetsCut, that an answer held as many facets as one
	// holds. Both are said by Unseen.
	KeptFrom  string
	FacetsCut bool
	// Says is what the rule says when it fires, as its source has it. It
	// doesn't decide when it fires: Key leaves it out.
	Says Says
	// Namespace is where a ruler keeps the rule's group, for a rule read
	// with --ruler: a Mimir, Cortex or Amazon namespace, or an Azure rule
	// group's resource group; "" for every other rule
	// (docs/design/rulers.md).
	Namespace string
	// Folder and Receiver, for a Grafana rule, are its folder's title, its
	// alerts' grafana_folder, and the contact point it notifies itself
	// (notification_settings), "" when the notification policies route it
	// (docs/design/serveops.md). Neither decides when it fires.
	Folder, Receiver string
	// Notify is what else a Grafana rule that names its contact point says
	// of how it is notified (notification_settings): grouping, timings and
	// time intervals, which replace the notification policies' for it. Nil
	// when Receiver is "".
	Notify *NotifySettings
	// Logs says the rule's queries are LogQL, and which Loki they are
	// asked of (docs/design/loki.md): LokiRuler for a Loki ruler's rule,
	// asked of --loki; for a Grafana rule, the uid of the Loki data source
	// its condition reads. "" for PromQL.
	Logs string
	// Prometheus says the rule was read from Prometheus's own format: a
	// group of rules as a rule file, a PrometheusRule, a ConfigMap of one,
	// an Amazon namespace, a ruler, Google Cloud's ClusterRules and
	// GlobalRules or Prometheus's rules API write it; what promtool test
	// rules reads (docs/design/expectations.md, step 4). Not an Azure rule
	// group's, a Grafana rule, a cloud's alarm, nor a Rules of Google
	// Cloud's, whose expression is scoped to its namespace as Lapilli
	// replays it, not as its file writes it. Not in Key.
	Prometheus bool
	// LokiFile says a Loki ruler's rule was read from its rule files,
	// which Loki 3.7.9 runs without keep_firing_for and query_offset; not
	// from its API, which gives a rule as Loki holds it.
	LokiFile bool
	// Vmalert says the rule was read from vmalert's rules API, which says
	// its group's concurrency where Prometheus's doesn't
	// (app/vmalert/rule/web.go, v1.156.0): a group that gives no interval
	// runs at vmalert's -evaluationInterval, not at the evaluation_interval
	// of a Prometheus's configuration. Not in Key.
	Vmalert bool
	// unread is a Grafana rule that couldn't be read into a Graph, as
	// written, to read again once its data sources' types are known
	// (Replaying.Kinds): a SQL query has no expr to read.
	unread map[string]any
}

// GroupEvery is how often the rule's group runs, as far as is known: its
// Interval, or, where the file gives none, what the rules API said when the
// group was placed (Placed). Zero when neither.
func (r Rule) GroupEvery() time.Duration {
	if r.Monitor != nil {
		return r.Monitor.Frequency()
	}
	if r.Interval > 0 {
		return r.Interval
	}
	return r.Placed
}

// GrafanaUIDs are the data sources a Grafana rule's queries name, by uid,
// read into a Graph or not.
func (r Rule) GrafanaUIDs() []string {
	if r.Graph != nil {
		return r.Graph.UIDs()
	}
	if r.unread != nil {
		return (&Graph{src: r.unread}).UIDs()
	}
	return nil
}

// HistoryUIDs are the data sources, by uid and sorted, that the queries of
// the Grafana rules in rs name and the replay asks of the Prometheus
// history: not an expression's, not a query of a rule written in LogQL,
// nor one the replay doesn't ask (a rule that isn't replayed, or a query on
// a data source its condition doesn't read), nor one asked of a Loki beside
// the rule's own history (Graph.Aside). More than one means rules
// judged by one history that Grafana runs against several.
func HistoryUIDs(rs []Rule) []string {
	var out []string
	for _, r := range rs {
		if r.Graph == nil || r.Unsupported != "" || r.Graph.Logs != "" {
			continue
		}
		for ref, d := range r.Graph.Data {
			// A query asked of a Loki is not of this history.
			if r.Graph.Aside[ref] != "" {
				continue
			}
			if d.UID != "" && d.UID != "__expr__" && !slices.Contains(out, d.UID) {
				out = append(out, d.UID)
			}
		}
	}
	slices.Sort(out)
	return out
}

// LokiRuler is the Logs of a rule a Loki ruler runs, read from its rule
// files or its API: its queries are asked of --loki. It is also the Logs of
// a document read from a Loki ruler's API; LokiFile, of one read from its
// rule files.
const (
	LokiRuler = "loki"
	LokiFile  = "loki-file"
)

// Says is what a rule says when it fires: its summary, description and
// runbook, as its source has them, read so they can be checked
// (docs/design/content.md). Each is cut to maxSays bytes.
type Says struct {
	Summary     string `json:"summary,omitempty"`
	Description string `json:"description,omitempty"`
	Runbook     string `json:"runbook,omitempty"`
	// Template is the language Summary and Description are written in:
	// TemplatePrometheus, TemplateGrafana, TemplateGoogle, or "" for
	// plain text.
	Template string `json:"template,omitempty"`
	// Severity is the source's own severity field, apart from the label
	// severity, when it has one.
	Severity string `json:"severity,omitempty"`
	// NoSeverity says the source has no severity at all: CloudWatch's
	// alarms, Azure's activity log alerts. One missing there isn't a fault.
	NoSeverity bool `json:"no_severity,omitempty"`
	// TextUnknown says what the rule was read from doesn't carry its
	// description, nor so a runbook in it: OCI's alarm list has no body.
	// Neither is known, so neither missing is a fault.
	TextUnknown bool `json:"text_unknown,omitempty"`
	// Annotations are, for a rule whose text is in annotations, the others
	// it has, which a runbook can be read from (content.Runbook): 32 at
	// most, runbook_url, runbook, playbook_url and playbook first, then by
	// name, each cut as the rest; AnnotationsCut says some were left out.
	// Nil for one whose source has none, such as a cloud's alarm.
	Annotations    map[string]string `json:"-"`
	AnnotationsCut bool              `json:"-"`
}

// runbookFirst are the annotations kept first, past maxAnnotations.
var runbookFirst = []string{"runbook_url", "runbook", "playbook_url", "playbook"}

// maxAnnotations is how many annotations beside summary and description
// are kept.
const maxAnnotations = 32

// Equal reports whether two rules say the same, their other annotations
// too.
func (s Says) Equal(o Says) bool {
	return s.Summary == o.Summary && s.Description == o.Description && s.Runbook == o.Runbook && s.Template == o.Template &&
		s.Severity == o.Severity && s.NoSeverity == o.NoSeverity && s.TextUnknown == o.TextUnknown && maps.Equal(s.Annotations, o.Annotations) &&
		s.AnnotationsCut == o.AnnotationsCut
}

// The languages a rule's text is written in.
const (
	TemplatePrometheus = "prometheus" // Go templates with Prometheus's functions
	TemplateGrafana    = "grafana"    // Go templates with Grafana's
	TemplateGoogle     = "google"     // ${...} variables, as Cloud Monitoring documents them
)

// maxSays is how much of each text is kept: what a rule says comes from
// whoever writes the rules, and is shown on pages and to agents.
const maxSays = 4 << 10

// cut keeps the first maxSays bytes of a text, as valid UTF-8, as it shows
// (Shown).
func cut(s string) string {
	if len(s) <= maxSays {
		return Shown(s)
	}
	return Shown(strings.ToValidUTF8(s[:maxSays], ""))
}

// annotated reads what a rule says from its annotations, as Prometheus,
// Grafana and the managed services that run Prometheus's rules write them.
func annotated(v any, template string) Says {
	a := labels(v)
	runbook := a["runbook_url"]
	if runbook == "" {
		runbook = a["runbook"]
	}
	others, wasCut := map[string]string{}, false
	for _, k := range append(slices.Clone(runbookFirst), slices.Sorted(maps.Keys(a))...) {
		if _, kept := others[k]; kept || k == "summary" || k == "description" || a[k] == "" {
			continue
		}
		if len(others) == maxAnnotations {
			wasCut = true
			break
		}
		others[k] = cut(a[k])
	}
	return Says{Summary: cut(a["summary"]), Description: cut(a["description"]), Runbook: cut(runbook), Template: template, Annotations: others,
		AnnotationsCut: wasCut}
}

// urlIn is a link written into plain text.
var urlIn = regexp.MustCompile(`https?://[^\s<>"'()\[\]]+`)

// described reads what a cloud's alarm says: its name, its description, and
// the first link in it.
func described(name, description string) Says {
	return Says{Summary: cut(name), Description: cut(description), Runbook: cut(urlIn.FindString(description))}
}

// Paused is the Unsupported of a rule paused in Grafana, which fires
// nothing.
const Paused = "paused"

// Unfinished is the Unsupported of a rule whose replay the deadline cut
// short, or would have (a wait past it, prom.ErrPastDeadline).
// HistoryUnread begins that of one whose replay failed as the history
// couldn't be read: not reached, not let in, not found, turned away to the
// end (prom.Refused is false). QueryFailed begins that of one whose query
// the history refused as written, or answered so it can't be replayed
// (prom.Refused). HistoryUnread begins with QueryFailed: both are "query
// failed: ".
const (
	Unfinished    = "not finished before the timeout"
	QueryFailed   = "query failed: "
	HistoryUnread = QueryFailed + "the history couldn't be read: "
)

// TooWide begins the Unsupported of a rule whose replay was refused as its
// alerts would carry its labels on each of its series past what a range's
// samples are held to (--max-samples): a reason of the rule, as another
// run refuses it too, but not one a run passes over as it does a query
// refused as written: labels written so a rule can't be replayed would
// keep it out of a backtest unseen (Unreplayable).
const TooWide = "too many labels on its series to replay: "

// Unanswered says a rule with this Unsupported was replayed and the
// replay gave no answer: it didn't finish (Unfinished), its query failed
// (QueryFailed, HistoryUnread among them), or its labels on its series
// were too many (TooWide). Its firings as kept stand, and the run says it
// failed; a rule that can't be replayed (paused, a cloud's alarm in its own
// terms) isn't one.
func Unanswered(unsupported string) bool {
	return unsupported == Unfinished || strings.HasPrefix(unsupported, QueryFailed) || strings.HasPrefix(unsupported, TooWide)
}

// Unreplayable says a run should count a rule with this Unsupported as
// one it couldn't replay (--fail-unreplayed): its replay failed for a
// reason of the run (ReplayFailed), or its labels on its series were too
// many (TooWide).
func Unreplayable(unsupported string) bool {
	return ReplayFailed(unsupported) || strings.HasPrefix(unsupported, TooWide)
}

// ReplayFailed says a rule with this Unsupported was replayed and its replay
// failed for a reason of the run (the history couldn't be read, the time
// ran out), not one of the rule's: another run, or this one with its
// access mended or more time, may replay it. A query the history refused
// as written isn't such a reason: another run is refused too.
func ReplayFailed(unsupported string) bool {
	return unsupported == Unfinished || strings.HasPrefix(unsupported, HistoryUnread)
}

// FromHistory reports whether r is a Grafana rule that can't be replayed
// for a reason of its own: its condition reads a data source that is
// neither PromQL nor LogQL (SQL, Elasticsearch, TestData), or is written
// in a way the replay doesn't take. Read from a Grafana, such a rule is
// judged from what Grafana's own alert state history says it fired
// (docs/design/grafanajudged.md). Not one paused, which fires nothing,
// nor one a replay gave no answer for (Unanswered), which another run may
// replay.
func (r Rule) FromHistory() bool {
	return r.UID != "" && r.Unsupported != "" && r.Unsupported != Paused && !Unanswered(r.Unsupported)
}

// KeepSettable reports whether a keep_firing_for could be set on the rule,
// and so whether a replay with another is a change someone could make. It
// is not for a rule that is
//
//   - unsupported (Unsupported): it isn't replayed;
//   - a Loki ruler's, from its files or its API (Logs LokiRuler, LokiFile):
//     Loki runs it without keep_firing_for;
//   - a Datadog monitor (Monitor) or a New Relic condition (NRQL): neither
//     has one, their windows are in their queries;
//   - a Google Cloud alerting policy (Cloud "google"): when an alert closes
//     there follows from the evaluation interval (googleClose), not from a
//     setting;
//   - resolved by hand (KeepFiringFor of never, Azure's autoResolved:
//     false): no time after which it resolves.
//
// A Prometheus, Mimir, Thanos or VictoriaMetrics rule, a Grafana rule, an
// Azure rule with a time to resolve and an Amazon PromQL alarm (its recovery
// period) are.
func (r Rule) KeepSettable() bool {
	switch {
	case r.Unsupported != "", r.Monitor != nil, r.NRQL != nil:
		return false
	case r.Logs == LokiRuler, r.LokiFile, r.Cloud == "google":
		return false
	}
	return r.KeepFiringFor < never
}

// KeepByHand says the rule is resolved by hand: it has a keep_firing_for of
// never, or no time after which it resolves.
func (r Rule) KeepByHand() bool { return r.KeepFiringFor >= never }

// AlertName is the name the rule's alerts carry, alertname: its name as
// written, before any to tell it apart.
func (r Rule) AlertName() string {
	if r.Alert != "" {
		return r.Alert
	}
	return r.Name
}

// Key is a rule as lapilli serve knows it: what its versions, names and
// proposals hang on. It is all of a rule that decides when it fires and how
// it is counted but its group's labels and limit, which came later, and
// which Whole adds: two rules with the same key fire alike but for those,
// whichever file they came from. A rule's namespace and its group's
// query_offset are in it only when it has them, so every rule read
// otherwise keeps the key it had.
func (r Rule) Key() string {
	k := fmt.Sprintf("%q %q %q %d %d %d %q %q %q %q", r.Name, r.Group, r.Expr, r.For, r.KeepFiringFor, r.Interval,
		sse.LabelKey(r.Labels), r.UID, r.Digest, r.Unsupported)
	if r.Namespace != "" {
		k += fmt.Sprintf(" %q", r.Namespace)
	}
	if r.QueryOffset != 0 {
		k += fmt.Sprintf(" offset %d", r.QueryOffset)
	}
	// A Loki ruler's rule is LogQL; the same text in Prometheus is another
	// rule. A Grafana rule's digest already says which data source it
	// reads.
	if r.Logs != "" && r.Graph == nil {
		k += fmt.Sprintf(" logs %q", r.Logs)
	}
	return k
}

// Whole is all of a rule that decides when it fires and how it is counted:
// Key, with the labels its alerts carry, its group's under its own, and its
// group's limit. Two rules with the same whole fire alike, whether read
// from a file, which gives its group's labels apart, or from an API, which
// gives them in the rule's.
func (r Rule) Whole() string {
	if len(r.GroupLabels) == 0 && r.Limit == 0 {
		return r.Key()
	}
	w := r
	w.Labels, w.GroupLabels = r.AlertLabels(), nil
	return w.Key() + fmt.Sprintf(" limit %d", r.Limit)
}

// Exactly is Whole and, for a Grafana rule, Exact: what tells a rule that
// changed from the same one. Whole stays what a ledger keeps, so that no
// history is split by it; this is what decides whether a rule is to be
// backtested, or is a new version, because it is not the one before.
func (r Rule) Exactly() string {
	k := r.Whole() + oddLabels(r.AlertLabels())
	if r.Exact == "" {
		return k
	}
	return k + "\x00exact " + r.Exact
}

// oddLabels is "" for labels whose LabelKey cannot be the same as another
// set's, and otherwise an escaped form of them (sse.PairKey): LabelKey
// writes name=value and a NUL unescaped, so a NUL, or a "=" in a name, lets
// two sets of labels pass for one (severity: "page=no" for "severity=page":
// "no"). Labels with none keep the Key and Exactly they always had.
func oddLabels(l map[string]string) string {
	for k, v := range l {
		if strings.ContainsAny(k, "=\x00") || strings.Contains(v, "\x00") {
			return "\x00labels " + sse.PairKey(l)
		}
	}
	return ""
}

// Exactly is Key and, for a Grafana rule, Exact (with escaped labels where
// they need it), as Rule.Exactly is for a rule: what tells a recording rule
// that changed from the same one. Nothing keeps it, so it may change.
func (r Recording) Exactly() string {
	k := r.Key() + oddLabels(r.Labels)
	if r.Exact == "" {
		return k
	}
	return k + "\x00exact " + r.Exact
}

// canonical writes v as bytes that differ for any two values that differ in
// type or content: a map's keys in order, every string quoted, every other
// value with its type.
func canonical(v any, b []byte) []byte {
	switch x := v.(type) {
	case nil:
		return append(b, "null;"...)
	case string:
		return strconv.AppendQuote(append(b, 's'), x)
	case bool:
		return fmt.Appendf(b, "b%t;", x)
	case map[string]any:
		b = fmt.Appendf(b, "m%d{", len(x))
		for _, k := range slices.Sorted(maps.Keys(x)) {
			b = canonical(x[k], strconv.AppendQuote(b, k))
		}
		return append(b, '}')
	case map[any]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[fmt.Sprintf("%T:%v", k, k)] = e
		}
		return canonical(m, b)
	case []any:
		b = fmt.Appendf(b, "l%d[", len(x))
		for _, e := range x {
			b = canonical(e, b)
		}
		return append(b, ']')
	default:
		return fmt.Appendf(b, "%T:%q;", x, fmt.Sprint(x))
	}
}

// AlertLabels are the labels a rule's alerts carry: its group's, which its
// own override, as Prometheus 3 adds them. Labels when its group has none.
func (r Rule) AlertLabels() map[string]string {
	if len(r.GroupLabels) == 0 {
		return r.Labels
	}
	l := maps.Clone(r.GroupLabels)
	maps.Copy(l, r.Labels)
	return l
}

// What a replay of a rule can't see, as Unseen says.
const (
	// UnseenLate is a rule on a cloud's own monitoring, replayed without
	// --late: a cloud's metrics often arrive minutes after their time, and
	// the replay reads them as filled in since.
	UnseenLate = "late"
	// UnseenOther is a Grafana rule with a query on a data source its
	// condition doesn't read (Graph.Other), which isn't asked: Grafana
	// takes the rule as having no data whenever it returns nothing.
	UnseenOther = "other-source"
	// UnseenFailed is a Grafana rule a query of which, outside its
	// condition, failed when it was replayed (Failed): whether it returned
	// anything, which Grafana's no data hangs on, isn't known then.
	UnseenFailed = "query-failed"
	// UnseenLimit is a Prometheus rule in a group with a limit, which a
	// replay doesn't hold it to: past as many alerts at once, Prometheus
	// drops them all.
	UnseenLimit = "limit"
	// UnseenPoints is a Datadog monitor, replayed on the points the replay
	// asks, which Datadog doesn't document its own evaluation reading.
	UnseenPoints = "points"
	// UnseenHostDelay is a Datadog monitor whose new_host_delay is applied
	// as a delay of new host groups.
	UnseenHostDelay = "host-delay"
	// UnseenVanished is a Datadog monitor with a group that stopped
	// reporting while firing, which the replay holds firing.
	UnseenVanished = "vanished"
	// UnseenRecoveries is a Datadog monitor with both a critical and a
	// warning recovery, whose state between them isn't documented.
	UnseenRecoveries = "recoveries"
	// UnseenDelay is a Datadog monitor whose evaluation delay is rounded to
	// the points the replay asks.
	UnseenDelay = "delay-rounded"
	// UnseenSearch is a Grafana rule replayed by searching Elasticsearch or
	// OpenSearch: what the index holds now is read, not what it held when
	// Grafana asked.
	UnseenSearch = "search"
	// UnseenSearchBare is such a rule that fired on a window with no
	// documents before its query was seen to hold any: no data or no
	// history can't be told apart.
	UnseenSearchBare = "search-no-history"
	// UnseenArrival is every New Relic condition: replayed by each point's
	// own time, on what New Relic keeps now.
	UnseenArrival = "arrival"
	// UnseenSignalLoss is a New Relic condition that opens or closes on
	// loss of signal, which New Relic times by when data arrives.
	UnseenSignalLoss = "signal-loss"
	// UnseenFacets is a New Relic condition with more facets than one
	// answer holds (FacetsCut).
	UnseenFacets = "facet-limit"
	// UnseenRetention, followed by ":" and a day, is a New Relic condition
	// whose data New Relic no longer keeps from before that day (KeptFrom).
	UnseenRetention = "retention"
)

// OnStepsBound is why a rule's reduces of one kind's range queries were
// worked out on the replay's steps: Grafana's points passed the bound on
// one evaluation's math at some evaluation, or a batch's answers passed
// --max-samples.
const OnStepsBound = "Grafana's points passed the bound on one evaluation's math (a tenth of --max-samples, at least 100,000 items) or on a batch's answers (--max-samples), so its reduces over one kind's range queries were worked out on the replay's steps, as before 0.76; raise --max-samples to replay it on Grafana's points (a longer --step doesn't change what a batch asks)"

// Errored is how many evaluations of a Grafana rule ended in Grafana's
// Error, and why the first did.
type Errored struct {
	Count int
	Why   string
}

// Unseen is what a replay of the rule can't see, which may have made it
// fire otherwise than it did: UnseenLate. A Grafana rule's query errors
// aren't replayed either, but nearly every Grafana rule fires on them
// (execErrState Alerting by default), so saying so of each would say
// nothing: the check of the replay counts them where they happened.
func (r Rule) Unseen() []string {
	var out []string
	if r.Cloud != "" && r.NRQL == nil && r.Late == 0 && r.Unsupported == "" {
		out = append(out, UnseenLate)
	}
	if c := r.NRQL; c != nil && r.Unsupported == "" {
		out = append(out, UnseenArrival)
		if c.Expiration > 0 && (c.OpenOnExpiration || c.CloseOnExpiration) {
			out = append(out, UnseenSignalLoss)
		}
		if r.FacetsCut {
			out = append(out, UnseenFacets)
		}
		if r.KeptFrom != "" {
			out = append(out, UnseenRetention+":"+r.KeptFrom)
		}
	}
	if r.Graph != nil && len(r.Graph.Other) > 0 && r.Unsupported == "" {
		out = append(out, UnseenOther)
	}
	if len(r.Failed) > 0 && r.Unsupported == "" {
		out = append(out, UnseenFailed)
	}
	if r.Limit > 0 && r.Unsupported == "" {
		out = append(out, UnseenLimit)
	}
	if r.Graph != nil && len(r.Graph.Searched) > 0 && r.Unsupported == "" {
		out = append(out, UnseenSearch)
		if r.SearchedBare {
			out = append(out, UnseenSearchBare)
		}
	}
	if m := r.Monitor; m != nil && r.Unsupported == "" {
		out = append(out, UnseenPoints)
		if m.HostDelayed() {
			out = append(out, UnseenHostDelay)
		}
		if m.CriticalRecovery != nil && m.WarningRecovery != nil {
			out = append(out, UnseenRecoveries)
		}
		if _, rounded := m.Delay(r.Late, r.Points); rounded {
			out = append(out, UnseenDelay)
		}
		if r.Vanished {
			out = append(out, UnseenVanished)
		}
	}
	return out
}

// ScrapeOf is how often the history a Grafana rule's ask ref reads was
// scraped: Scrape, or else as Prometheus's configuration says; 0 when not
// known.
func (r Rule) ScrapeOf(ref string) time.Duration {
	if r.Scrape > 0 {
		return r.Scrape
	}
	return r.Scrapes[ref]
}

// AskStep is the step a Grafana rule's ask ref is asked at: as often as
// the history it reads was scraped (ScrapeOf), cut to the greatest step
// that also divides the rule's interval and the ask's window, so each of
// the rule's evaluations, and its window's start, are steps of the
// subquery. A sample is then seen at the first evaluation after it, as
// Grafana's 1s points see it, not up to a scrape interval later, the
// server's steps being on the epoch's grid, not the scrapes'. 0 when the
// scrape interval isn't known.
func (r Rule) AskStep(ref string) time.Duration {
	s := r.ScrapeOf(ref)
	if s <= 0 || r.Graph == nil {
		return s
	}
	if r.Interval > 0 {
		s = gcd(s, r.Interval)
	}
	if a, ok := r.Graph.Asks[ref]; ok && a.Window > 0 {
		s = gcd(s, a.Window)
	}
	return s
}

// gcd is the greatest duration, in whole milliseconds, that divides both.
func gcd(a, b time.Duration) time.Duration {
	x, y := int64(a/time.Millisecond), int64(b/time.Millisecond)
	for y != 0 {
		x, y = y, x%y
	}
	if x <= 0 {
		return a
	}
	return time.Duration(x) * time.Millisecond
}

// Lag is how long before an evaluation a Prometheus rule's query reads the
// history: its query_offset, or how late its metrics arrive, whichever is
// longer.
func (r Rule) Lag() time.Duration {
	if r.Monitor != nil {
		d, _ := r.Monitor.Delay(r.Late, r.Points)
		return d
	}
	return max(r.QueryOffset, r.Late)
}

// Slowest is how long, at the most, before an evaluation the history a
// rule's condition reads ends: its Lag, or a Grafana query's own time
// range ending before now (Graph.Shift), whichever is longer.
func (r Rule) Slowest() time.Duration {
	d := r.Lag()
	if r.Graph != nil {
		for _, s := range r.Graph.Shift {
			d = max(d, s)
		}
	}
	return d
}

// ErrNoneInDir is a directory with no file of alert rules in it.
var ErrNoneInDir = errors.New("no file in it holds alert rules")

// errNoRules is a document with no alert rules in it.
var errNoRules = errors.New("no alert rules: want a Prometheus rule file, a PrometheusRule, a Grafana alerting provisioning file, Terraform's JSON of grafana_rule_group (terraform show -json), a cloud's rule groups or alerting policies, or a ConfigMap holding one")

// Load reads every alert rule in a file, or in the files of a directory and
// those below it, such as a ConfigMap mounted in a pod. In a directory,
// hidden files and directories, files without alert rules, and files below
// the top that don't parse are passed over; links are followed to files but
// not to directories below. A file below the top in the shape of rules that
// Lapilli's own reader refuses, which Prometheus may load, or that makes
// past what the directory may (MadeError), is an error, as at the top.
func Load(path string) ([]Rule, error) {
	rs, _, err := Read(path)
	return rs, err
}

// Doc is a document alert rules were read from, kept so they can be read
// again, as they were, with FromDocs.
type Doc struct {
	Source string `json:"source"`
	// API says Data is an answer from GET /api/v1/rules, not a file.
	API  bool   `json:"api,omitempty"`
	Data []byte `json:"data"`
	// Namespace is the ruler's namespace, or the Azure rule group's
	// resource group, the document is: each rule read from it has it.
	Namespace string `json:"namespace,omitempty"`
	// Logs, for a Loki ruler's document, is LokiRuler, read from its API,
	// or LokiFile, from its rule files: each rule read from it has Logs
	// LokiRuler, and its queries are LogQL.
	Logs string `json:"logs,omitempty"`
}

// FromDocs reads the rules in documents kept from Read, FromAPI or a
// Grafana's export, each rule's Source being its document's.
func FromDocs(docs []Doc) ([]Rule, error) { return FromDocsContext(context.Background(), docs) }

// FromDocsContext is FromDocs, given up when ctx ends: between documents,
// and between the YAML documents of one. Documents are read in the inputs
// they were read in (OneInput): each a ruler's namespace or an alarm's (a
// Namespace) on its own, and the rest, by the source they came from (a
// Loki's, an API's, files'), together; each input what it may make beyond
// its text (madeLimit), and all of them MaxMade at most (Together), as a
// version of the rules kept in the ledger, read again, was read. Aliases
// are refused where ctx's input refuses them (NoAliases). A rule file a
// ConfigMap holds that Lapilli can't read, or that makes past its bound, is
// an error, not passed over as one that doesn't read may be.
func FromDocsContext(ctx context.Context, docs []Doc) ([]Rule, error) {
	return FromDocsRecorded(ctx, docs, nil)
}

// FromDocsRecorded is FromDocsContext, adding to rec, when not nil, the
// recording rules the documents' files hold, each with its document's
// Source; an API's answer gives none.
func FromDocsRecorded(ctx context.Context, docs []Doc, rec *[]Recording) ([]Rule, error) {
	ctx = Together(ctx)
	none := false
	if b, ok := ctx.Value(inputKey{}).(*input); ok {
		none = b.none
	}
	inputs := map[string]context.Context{}
	var out []Rule
	for _, d := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		unit := fmt.Sprintf("%t %q", d.API, d.Logs)
		if d.Namespace != "" {
			unit += fmt.Sprintf(" %q %q", d.Namespace, d.Source)
		}
		in, ok := inputs[unit]
		if !ok {
			// A namespace's input is named by its document, as what the
			// inputs together made names the one that made most.
			name := ""
			if d.Namespace != "" {
				name = d.Source
			}
			in = context.WithValue(ctx, inputKey{}, &input{none: none, total: totalOf(ctx), name: name})
			inputs[unit] = in
		}
		var rs []Rule
		var err error
		had := 0
		if rec != nil {
			had = len(*rec)
		}
		if d.API {
			rs, err = fromAPI(in, d.Data)
		} else {
			rs, err = parseContext(in, d.Data, rec)
		}
		if rec != nil {
			for i := had; i < len(*rec); i++ {
				(*rec)[i].Source = d.Source
				if d.Logs != "" && (*rec)[i].From == RecordedPromQL {
					(*rec)[i].From = RecordedLogQL
				}
			}
		}
		if err == nil && d.Namespace != "" {
			// Each rule's, in its key and on its pages.
			err = inputOf(in).charge(len(d.Namespace)*len(rs), func() string {
				return fmt.Sprintf("its namespace, %d bytes, on each of its %d rules", len(d.Namespace), len(rs))
			})
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Source, err)
		}
		for i := range rs {
			rs[i].Source, rs[i].Namespace = d.Source, d.Namespace
			if d.Logs != "" && rs[i].Graph == nil {
				rs[i].Logs = LokiRuler
			}
			if d.Logs == LokiFile && rs[i].Graph == nil {
				// Loki 3.7.9 drops a rule file's query_offset and
				// keep_firing_for when it reads it, and runs the rule
				// without them; what its API gives is as Loki holds it
				// (docs/design/loki.md).
				rs[i].KeepFiringFor, rs[i].QueryOffset, rs[i].LokiFile = 0, 0, true
			}
		}
		out = append(out, rs...)
	}
	return out, nil
}

// Read is Load, and the documents the rules came from, each as it is.
func Read(path string) ([]Rule, []Doc, error) {
	rs, docs, _, err := ReadPicked(path, Picking{})
	return rs, docs, err
}

// Parse reads every alert rule in a document, which may hold several YAML
// documents.
func Parse(b []byte) ([]Rule, error) { return parse(b, nil) }

// parse is Parse, adding the recording rules it reads to rec, when not
// nil.
func parse(b []byte, rec *[]Recording) ([]Rule, error) {
	return parseContext(context.Background(), b, rec)
}

// parseContext is parse, given up when ctx ends, between YAML documents.
// Each is decoded to its nodes, then to Go values (YAMLValue): yaml.v3
// decoding a mapping straight to Go values takes time that grows with the
// square of its keys. What aliases expand to, and what the rules make
// beyond their text (madeLimit), is counted for them all, and the rule
// files a ConfigMap or an Amazon namespace holds, as of one input
// (OneInput), its size counted once (counted).
func parseContext(ctx context.Context, b []byte, rec *[]Recording) ([]Rule, error) {
	if err := Nodes(b); err != nil {
		return nil, unread{err, textShaped(b)}
	}
	ctx = keysAsText(counted(OneInput(ctx), len(b)))
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var out []Rule
	found := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var node yaml.Node
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, notYAML{err}
		}
		doc, err := YAMLValueContext(ctx, &node)
		if err != nil {
			return nil, unreadAs(err, &node, b)
		}
		// A list of documents, as a cloud's CLI lists resources.
		docs := []any{doc}
		if l, ok := doc.([]any); ok {
			docs = l
		}
		for _, d := range docs {
			m, _ := d.(map[string]any)
			rs, ok, err := parseDocRec(ctx, m, rec)
			if err != nil {
				return nil, err
			}
			found = found || ok
			out = append(out, rs...)
		}
	}
	if !found {
		return nil, errNoRules
	}
	if err := monitorsWithin(out); err != nil {
		return nil, err
	}
	return shownRules(out), nil
}

// unreadAs is what YAMLValue refusing a document's node, err, is as the
// rules readers take it: a key given twice in a document in the shape of
// rules, which yaml.v3 refuses too, a rule file that doesn't read, as it
// is; any other refusal unread, saying whether it is in the shape of rules,
// which is said, never passed over. The shape is the document's
// (rulesShaped) or, as the refused document need not be the one of rules,
// the whole input's, b, by its text (textShaped): a Deployment's tagged key
// in a stream with a PrometheusRule refuses the stream, whose rules
// mustn't be left out unsaid where a file that doesn't read would be.
func unreadAs(err error, n *yaml.Node, b []byte) error {
	var dk dupKey
	switch shaped := rulesShaped(n) || textShaped(b); {
	case errors.As(err, &dk) && shaped:
		return err
	default:
		return unread{err, shaped}
	}
}

// decodeRules is DecodeYAML as parseContext reads a document, its keys as
// text (keysAsText) and what it refuses told apart as there: what yaml.v3
// can't decode isn't YAML (notYAML), and what Lapilli's own reader refuses
// is unread, in the shape of rules or not (unreadAs), so that where a
// stream is picked, one in the shape of rules is said, not passed over.
func decodeRules(ctx context.Context, data []byte) ([]any, error) {
	if err := Nodes(data); err != nil {
		return nil, unread{err, textShaped(data)}
	}
	ctx = keysAsText(counted(OneInput(ctx), len(data)))
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var out []any
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var n yaml.Node
		err := dec.Decode(&n)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, notYAML{err}
		}
		v, err := YAMLValueContext(ctx, &n)
		if err != nil {
			return nil, unreadAs(err, &n, data)
		}
		out = append(out, v)
	}
}

// policyCharged charges what a Google Cloud alerting policy's rules make
// of its name, each of its conditions' rules having it as its group, and
// as its name, but for its own (googlePolicy).
func policyCharged(ctx context.Context, doc map[string]any) error {
	display := str(doc["displayName"])
	if display == "" {
		display = str(doc["name"])
	}
	n := len(list(doc["conditions"]))
	return inputOf(ctx).charge(2*len(display)*n, func() string {
		return fmt.Sprintf("alerting policy %.80q puts its name, %d bytes, on each of its %d conditions", display, len(display), n)
	})
}

// groupCharged charges a group's name, n bytes, on a rule of it: each
// rule's, in its key, on its pages and in what a replay carries alerts over
// by (Key, Whole); what says it worked out once for the group.
func groupCharged(in *input, group string, n int) func() error {
	by := func() string {
		return fmt.Sprintf("group %.80q puts its name, %d bytes, on each of its rules", group, n)
	}
	return func() error { return in.charge(n, by) }
}

func parseDoc(doc map[string]any) ([]Rule, bool, error) {
	return parseDocRec(context.Background(), doc, nil)
}

// parseDocRec is parseDoc, adding the recording rules it reads to rec, when
// not nil: those of Prometheus's form, wherever they are.
func parseDocRec(ctx context.Context, doc map[string]any, rec *[]Recording) ([]Rule, bool, error) {
	switch {
	case doc == nil:
		return nil, false, nil
	case isList(doc):
		// kubectl get -o yaml, or the API's own ConfigMapList.
		var out []Rule
		found := false
		for _, it := range list(doc["items"]) {
			m, _ := it.(map[string]any)
			rs, ok, err := parseDocRec(ctx, m, rec)
			if err != nil {
				return nil, true, err
			}
			found = found || ok
			out = append(out, rs...)
		}
		return out, found, nil
	case isObject(doc) && !ruleKinds[str(doc["kind"])]:
		// A Kubernetes object of any other kind holds no rules, whatever
		// else it has: a Secret with a top-level groups is a Secret.
		return nil, false, nil
	case doc["kind"] == "ConfigMap":
		rs, found, _, err := configMapRules(ctx, doc, rec)
		if err != nil {
			return nil, true, err
		}
		return rs, found, nil
	case doc["kind"] == "PrometheusRule":
		spec, _ := doc["spec"].(map[string]any)
		rs, err := prometheus(ctx, spec, rec)
		return rs, true, err
	case strings.HasPrefix(str(doc["apiVersion"]), "monitoring.googleapis.com/") &&
		(doc["kind"] == "Rules" || doc["kind"] == "ClusterRules" || doc["kind"] == "GlobalRules"):
		// Google Cloud Managed Service for Prometheus: spec.groups as
		// Prometheus writes them. Rules see only their namespace's data.
		spec, _ := doc["spec"].(map[string]any)
		first := 0
		if rec != nil {
			first = len(*rec)
		}
		rs, err := prometheus(ctx, spec, rec)
		if err != nil {
			return nil, true, err
		}
		meta, _ := doc["metadata"].(map[string]any)
		if ns := str(meta["namespace"]); doc["kind"] == "Rules" && ns != "" {
			s := scoping{in: inputOf(ctx), matchers: matchersOf(map[string]string{"namespace": ns}), what: "namespace", value: ns}
			if rec != nil {
				// The operator scopes a recording rule's selectors as an
				// alert's, and sets the namespace on what it records, even
				// when the query aggregates it away.
				for i := first; i < len(*rec); i++ {
					x := &(*rec)[i]
					scoped, err := s.scope(x.Expr)
					switch {
					case refused(err):
						return nil, true, err
					case err != nil:
						x.Unwritable = whyUnreadable
					default:
						x.Expr = scoped
					}
					labels := make(map[string]string, len(x.Labels)+1)
					maps.Copy(labels, x.Labels)
					labels["namespace"] = ns
					x.Labels = labels
				}
			}
			for i := range rs {
				// Its expression is no longer as its file writes it.
				rs[i].Prometheus = false
				var err error
				if rs[i].Expr, err = s.scope(rs[i].Expr); refused(err) {
					return nil, true, err
				} else if err != nil {
					rs[i].Unsupported = err.Error()
				}
			}
		}
		return rs, true, nil
	case strings.EqualFold(str(doc["type"]), azureRuleGroup):
		rs, err := azure(ctx, doc, rec)
		return rs, true, err
	case azureAlertKinds[strings.ToLower(str(doc["type"]))] != "":
		// az monitor metrics alert list, scheduled-query list,
		// activity-log alert list: one alert rule each.
		rule, ok := azureAlert(doc)
		if !ok {
			return nil, true, nil // no name: nothing to tie its firings to
		}
		return []Rule{rule}, true, nil
	case isOCIAlarms(doc):
		// oci monitoring alarm list
		return ociAlarms(doc), true, nil
	case doc["resources"] != nil && slices.ContainsFunc(list(doc["resources"]), func(r any) bool {
		m, _ := r.(map[string]any)
		return strings.EqualFold(str(m["type"]), azureRuleGroup)
	}):
		// An ARM template holding rule groups.
		var out []Rule
		for _, r := range list(doc["resources"]) {
			m, _ := r.(map[string]any)
			if strings.EqualFold(str(m["type"]), azureRuleGroup) {
				rs, err := azure(ctx, m, rec)
				if err != nil {
					return nil, true, err
				}
				out = append(out, rs...)
			}
		}
		return out, true, nil
	case doc["alertPolicies"] != nil && doc["conditions"] == nil:
		// projects.alertPolicies.list's answer.
		var out []Rule
		for _, p := range list(doc["alertPolicies"]) {
			m, _ := p.(map[string]any)
			if err := policyCharged(ctx, m); err != nil {
				return nil, true, err
			}
			out = append(out, googlePolicy(m)...)
		}
		return out, true, nil
	case isGooglePolicy(doc) && doc["groups"] == nil:
		if err := policyCharged(ctx, doc); err != nil {
			return nil, true, err
		}
		return googlePolicy(doc), true, nil
	case (doc["MetricAlarms"] != nil || doc["CompositeAlarms"] != nil) && doc["groups"] == nil:
		// aws cloudwatch describe-alarms
		rs, err := cloudWatch(doc)
		return rs, true, err
	case isNewRelicAnswer(ctx, doc):
		account, _ := newRelicOf(ctx)
		search, _ := newRelicSearch(doc)
		rs, err := newRelicConditions(doc, search, account)
		return rs, true, err
	case doc["ruleGroupsNamespace"] != nil:
		// Amazon Managed Service for Prometheus: the rule file a rule
		// groups namespace holds, base64 in the AWS CLI's answer.
		ns, _ := doc["ruleGroupsNamespace"].(map[string]any)
		if inputOf(ctx).broughtIn(str(ns["data"])) {
			// Decoded and read into rules again for each namespace that
			// aliases it; the AWS CLI writes none.
			return nil, true, fmt.Errorf("rule groups namespace %q: %w", str(ns["name"]), unread{errAliased, true})
		}
		b, err := base64.StdEncoding.DecodeString(str(ns["data"]))
		if err != nil {
			return nil, true, fmt.Errorf("rule groups namespace %q: %w", str(ns["name"]), err)
		}
		rs, err := parseContext(ctx, b, rec)
		if err != nil {
			return nil, true, fmt.Errorf("rule groups namespace %q: %w", str(ns["name"]), err)
		}
		return rs, true, nil
	case isTerraform(doc):
		// terraform show -json, of a plan or a state: the rule groups the
		// Grafana provider manages, with a New Relic its NRQL conditions,
		// and, where asked (WithMonitors), the monitors the Datadog
		// provider does.
		return terraformRules(ctx, doc, rec)
	case readsMonitors(ctx) && isMonitor(doc):
		// A monitor, as GET /api/v1/monitor lists or answers it.
		return []Rule{monitorRule(doc, "", nil)}, true, nil
	case doc["apiVersion"] != nil && hasGrafanaRules(doc):
		rs, err := grafana(ctx, doc, rec)
		return rs, true, err
	case doc["groups"] != nil:
		rs, err := prometheus(ctx, doc, rec)
		return rs, true, err
	}
	return nil, false, nil
}

// prometheus reads groups of Prometheus rules: each alert rule with its
// group's labels and limit (GroupLabels, Limit). Recording rules are added
// to rec, when not nil, with their group's labels under their own, as
// Prometheus 3 records them; otherwise passed over. A group's labels are
// charged to the input (ctx) on each of its rules, before any is made: an
// alert rule's alerts carry them, worked out for each rule wherever it is
// judged, shown or hashed, and a recording rule has a copy of its own.
func prometheus(ctx context.Context, doc map[string]any, rec *[]Recording) ([]Rule, error) {
	in := inputOf(ctx)
	var out []Rule
	for _, g := range list(doc["groups"]) {
		gm, _ := g.(map[string]any)
		group := str(gm["name"])
		interval, err := duration(gm["interval"])
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", group, err)
		}
		offset, err := duration(gm["query_offset"])
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", group, err)
		}
		limit := 0
		if v, ok := toFloat(gm["limit"]); ok && v >= 1 && v < math.MaxInt32 {
			limit = int(v)
		}
		groupLabels := labels(gm["labels"])
		if len(groupLabels) == 0 {
			groupLabels = nil
		}
		// What its labels are on each rule, worked out once for the group.
		each := 0
		if groupLabels != nil {
			each = labelsCost(groupLabels)
		}
		by := func(what string) func() string {
			return func() string {
				return fmt.Sprintf("group %.80q puts its %d labels, %d bytes with what holds them, on each of its %s", group, len(groupLabels), each, what)
			}
		}
		byAlerts, byRecordings := by("alert rules"), by("recording rules")
		named := groupCharged(in, group, len(group))
		withGroup := func(own map[string]string) (map[string]string, error) {
			if groupLabels == nil {
				return own, nil
			}
			if err := in.charge(each+labelEntry*len(own), byRecordings); err != nil {
				return nil, err
			}
			l := maps.Clone(groupLabels)
			maps.Copy(l, own)
			return l, nil
		}
		for _, r := range list(gm["rules"]) {
			rm, _ := r.(map[string]any)
			name := str(rm["alert"])
			if name == "" {
				if record, _ := rm["record"].(string); record != "" && rec != nil {
					if err := named(); err != nil {
						return nil, err
					}
					l, err := withGroup(labels(rm["labels"]))
					if err != nil {
						return nil, err
					}
					*rec = append(*rec, Recording{Record: record, Group: group, Expr: strings.TrimSpace(str(rm["expr"])),
						Labels: l, Interval: interval, QueryOffset: offset, Limit: limit})
				}
				continue
			}
			if err := named(); err != nil {
				return nil, err
			}
			if groupLabels != nil {
				if err := in.charge(each, byAlerts); err != nil {
					return nil, err
				}
			}
			rule := Rule{Name: name, Group: group, Expr: strings.TrimSpace(str(rm["expr"])), Labels: labels(rm["labels"]), GroupLabels: groupLabels,
				Interval: interval, QueryOffset: offset, Limit: limit, Says: annotated(rm["annotations"], TemplatePrometheus), Prometheus: true}
			if rule.For, err = duration(rm["for"]); err != nil {
				return nil, fmt.Errorf("rule %q: %w", name, err)
			}
			if rule.KeepFiringFor, err = duration(rm["keep_firing_for"]); err != nil {
				return nil, fmt.Errorf("rule %q: %w", name, err)
			}
			out = append(out, rule)
		}
	}
	return out, nil
}

// Recording is a recording rule: a series it records, from what. A replay
// reads what it recorded, from the history: a change to one changes what
// the alerts that read it see from then on, which no replay shows. Read
// from Prometheus's groups wherever they are (a file, a PrometheusRule, a
// ConfigMap, Google Cloud's Rules, an Amazon rule groups namespace, a
// Mimir, Cortex or Loki ruler's file), an Azure rule group, and a Grafana
// provisioning file; a cloud's own alarms record nothing.
type Recording struct {
	Record string
	Group  string
	Source string // the file it came from
	// Expr is what it records: its query; for a Grafana rule, a digest of
	// its queries and what it records from them.
	Expr   string
	Labels map[string]string
	// Interval, QueryOffset and Limit are its group's, as for a Rule.
	Interval, QueryOffset time.Duration
	Limit                 int
	// Off is a recording rule turned off: in Azure, not enabled; in
	// Grafana, paused. It records nothing.
	Off bool
	// Exact, for a Grafana rule, is a hash of the rule's queries and what
	// it records, as they are written, with every value's type and every
	// string quoted (Expr prints them as fmt does, and cannot tell true
	// from "true"). Exactly says whether a rule changed; it is not in Key.
	Exact string
	// From is the language it is written in, or where it is kept, when
	// that isn't PromQL in a Prometheus rule group: RecordedLogQL,
	// RecordedGrafana. It isn't in Key.
	From string
	// Unwritable is why what it records can't be written into the queries
	// that read it ("" when it can): what its cloud does to it when it
	// records isn't known well enough. It isn't in Key.
	Unwritable string
}

// What a Recording.From says: a recording rule in PromQL, in LogQL (a Loki
// ruler's), or kept in Grafana, whose Expr is a digest of its queries.
const (
	RecordedPromQL  = ""
	RecordedLogQL   = "logql"
	RecordedGrafana = "grafana"
)

// Key is all of a recording rule that decides what it records.
func (r Recording) Key() string {
	return fmt.Sprintf("%q %q %q %q %d %d %d %t", r.Record, r.Group, r.Expr, sse.LabelKey(r.Labels), r.Interval, r.QueryOffset, r.Limit, r.Off)
}

// azureRuleGroup is the Azure resource type of a group of Prometheus rules.
const azureRuleGroup = "Microsoft.AlertsManagement/prometheusRuleGroups"

// azure reads an Azure Monitor managed service for Prometheus rule group.
// A rule's severity, 0 to 4, becomes the label severity=Sev0 to Sev4 unless
// it has one; its resolve configuration's timeToResolve is taken as how
// long it stays firing once its condition stops holding.
func azure(ctx context.Context, doc map[string]any, rec *[]Recording) ([]Rule, error) {
	props, _ := doc["properties"].(map[string]any)
	group := str(doc["name"])
	interval, err := isoDuration(props["interval"])
	if err != nil {
		return nil, fmt.Errorf("rule group %q: %w", group, err)
	}
	groupOff := props["enabled"] == false
	cluster := str(props["clusterName"])
	s := scoping{in: inputOf(ctx), matchers: matchersOf(map[string]string{"cluster": cluster}), what: "cluster", value: cluster}
	named := groupCharged(inputOf(ctx), group, len(group))
	var out []Rule
	for _, r := range list(props["rules"]) {
		rm, _ := r.(map[string]any)
		if err := named(); err != nil {
			return nil, err
		}
		name := str(rm["alert"])
		if name == "" {
			if record, _ := rm["record"].(string); record != "" && rec != nil {
				x := Recording{Record: record, Group: group, Expr: strings.TrimSpace(str(rm["expression"])), Labels: labels(rm["labels"]),
					Interval: interval, Off: groupOff || rm["enabled"] == false}
				if cluster != "" {
					// What Azure puts on what it records, of a rule scoped by
					// its cluster, isn't known: it isn't written.
					x.Unwritable = whyClusterScope
					scoped, err := s.scope(x.Expr)
					switch {
					case refused(err):
						return nil, err
					case err == nil:
						x.Expr = scoped
					}
				}
				*rec = append(*rec, x)
			}
			continue
		}
		rule := Rule{Name: name, Group: group, Expr: strings.TrimSpace(str(rm["expression"])), Labels: labels(rm["labels"]), Interval: interval,
			Says: annotated(rm["annotations"], TemplatePrometheus)}
		if rule.For, err = isoDuration(rm["for"]); err != nil {
			return nil, fmt.Errorf("rule %q: %w", name, err)
		}
		if rc, ok := rm["resolveConfiguration"].(map[string]any); ok {
			if rule.KeepFiringFor, err = isoDuration(rc["timeToResolve"]); err != nil {
				return nil, fmt.Errorf("rule %q: %w", name, err)
			}
			if rc["autoResolved"] == false {
				rule.KeepFiringFor = never // resolved by hand, if at all
			}
		}
		if cluster != "" && rule.Unsupported == "" {
			if rule.Expr, err = s.scope(rule.Expr); refused(err) {
				return nil, err
			} else if err != nil {
				rule.Unsupported = err.Error()
			}
		}
		if sev := azureSeverity(rm["severity"]); sev != "" && rule.Labels["severity"] == "" {
			rule.Labels["severity"] = sev
		}
		if groupOff || rm["enabled"] == false {
			rule.Unsupported = Disabled
		}
		out = append(out, rule)
	}
	return out, nil
}

// azureAlertKinds are Azure Monitor's own alert rules, by resource type, in
// words: written in Azure Monitor's terms, not PromQL, so listed, not
// replayed, their firings judged from their history (recipes/firings).
var azureAlertKinds = map[string]string{
	"microsoft.insights/metricalerts":        "metric alert",
	"microsoft.insights/scheduledqueryrules": "log search alert",
	"microsoft.insights/activitylogalerts":   "activity log alert",
}

// azureSeverity is Azure Monitor's severity, 0 to 4, as Sev0 to Sev4; ""
// for anything else, which Azure doesn't give.
func azureSeverity(v any) string {
	f, ok := toFloat(v)
	if !ok || f != math.Trunc(f) || f < 0 || f > 4 {
		return ""
	}
	return fmt.Sprintf("Sev%d", int(f))
}

// azureAlert reads one of Azure Monitor's own alert rules, as the Azure
// CLI lists it (flat) or the API answers (under properties). Its name is
// the resource's, as recipes/firings/azure-monitor.jq names its firings'
// rule; its severity, 0 to 4, the label severity=Sev0 to Sev4. ok is false
// for one with no name, which is passed over, as every source's is.
func azureAlert(doc map[string]any) (rule Rule, ok bool) {
	props, ok := doc["properties"].(map[string]any)
	if !ok {
		props = doc
	}
	kind := azureAlertKinds[strings.ToLower(str(doc["type"]))]
	name := str(doc["name"])
	if name == "" {
		return Rule{}, false
	}
	summary := str(props["displayName"])
	if summary == "" {
		summary = name
	}
	// The resource group as the document has it: the Azure CLI writes it,
	// and --alarms writes it into what it reads, in lower case; a saved
	// API answer has none, and keeps the key it had.
	rule = Rule{Name: name, Group: str(doc["resourceGroup"]), Labels: map[string]string{}, Cloud: "azure",
		Unsupported: "an Azure Monitor " + kind + " isn't PromQL", Says: described(summary, str(props["description"]))}
	if kind == "metric alert" {
		azurePromQL(&rule, props)
	}
	if sev := azureSeverity(props["severity"]); sev != "" && kind != "activity log alert" {
		rule.Labels["severity"], rule.Says.Severity = sev, sev
	}
	rule.Says.NoSeverity = kind == "activity log alert"
	if props["enabled"] == false {
		rule.Unsupported = Disabled
	}
	return rule, true
}

// azureAlertID is an Azure alert rule's resource ID, and its resource
// group.
var azureAlertID = regexp.MustCompile(`(?i)^/subscriptions/[^/]+/resourceGroups/([^/]+)/providers/Microsoft\.Insights/(?:metricAlerts|scheduledQueryRules|activityLogAlerts)/[^/]+$`)

// AzurePromQL is the odata.type of a metric alert's criteria in PromQL.
const AzurePromQL = "Microsoft.Azure.Monitor.PromQLCriteria"

// azurePromQL reads a metric alert whose criteria is PromQL, with one
// static criterion (the API's 2026-01-01): a rule like a Prometheus one,
// its query, failingPeriods.for as its for, evaluationFrequency as its
// interval, and its resolve configuration as for Azure's rule groups. A
// dynamic threshold, or several criteria (all must hold, over queries that
// can't be joined), is listed, with why.
func azurePromQL(rule *Rule, props map[string]any) {
	crit, _ := props["criteria"].(map[string]any)
	if str(crit["odata.type"]) != AzurePromQL {
		return
	}
	all := list(crit["allOf"])
	c, _ := firstOf(all).(map[string]any)
	switch {
	case len(all) != 1:
		rule.Unsupported = "an Azure Monitor metric alert in PromQL with several criteria, all of which must hold, isn't replayed"
		return
	case str(c["criterionType"]) != "StaticThresholdCriterion":
		rule.Unsupported = "an Azure Monitor metric alert in PromQL with a dynamic threshold isn't replayed"
		return
	}
	rule.Unsupported, rule.Expr = "", strings.TrimSpace(str(c["query"]))
	fp, _ := crit["failingPeriods"].(map[string]any)
	var err error
	if rule.For, err = isoDuration(fp["for"]); err != nil {
		rule.Unsupported = err.Error()
	}
	if rule.Interval, err = isoDuration(props["evaluationFrequency"]); err != nil {
		rule.Unsupported = err.Error()
	}
	if rc, ok := props["resolveConfiguration"].(map[string]any); ok {
		if rule.KeepFiringFor, err = isoDuration(rc["timeToResolve"]); err != nil {
			rule.Unsupported = err.Error()
		}
		if rc["autoResolved"] == false {
			rule.KeepFiringFor = never // resolved by hand, if at all
		}
	}
	if rule.Expr == "" {
		rule.Unsupported = NoQuery
	}
}

func firstOf(l []any) any {
	if len(l) == 0 {
		return nil
	}
	return l[0]
}

// isOCIAlarms reports whether a document is OCI Monitoring's alarms, as the
// OCI CLI's alarm list answers.
func isOCIAlarms(doc map[string]any) bool {
	data := list(doc["data"])
	if len(data) == 0 {
		return false
	}
	m, _ := data[0].(map[string]any)
	return strings.HasPrefix(str(m["id"]), "ocid1.alarm.")
}

// ociAlarms reads OCI Monitoring's alarms: written in MQL, not PromQL, so
// listed, not replayed. An alarm's name is its display name, as
// recipes/firings/oci.jq names its firings' rule; its severity (critical,
// error, warning, info), the label severity; its body, what it says. The
// list oci monitoring alarm list gives has no body: what such an alarm says
// isn't known, and nothing is faulted for it.
func ociAlarms(doc map[string]any) []Rule {
	camel := func(k string) string {
		// The CLI writes keys with dashes, the API in camel case.
		parts := strings.Split(k, "-")
		for i := 1; i < len(parts); i++ {
			if parts[i] != "" {
				parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
			}
		}
		return strings.Join(parts, "")
	}
	field := func(m map[string]any, k string) string {
		if v := str(m[k]); v != "" {
			return v
		}
		return str(m[camel(k)])
	}
	var out []Rule
	for _, a := range list(doc["data"]) {
		m, _ := a.(map[string]any)
		name := field(m, "display-name")
		if name == "" {
			continue
		}
		rule := Rule{Name: name, Group: field(m, "namespace"), Labels: map[string]string{}, Cloud: "oci",
			Unsupported: "an OCI alarm is written in MQL, not PromQL", Says: described(name, field(m, "body"))}
		_, hasBody := m["body"]
		rule.Says.TextUnknown = !hasBody
		if sev := strings.ToLower(field(m, "severity")); sev != "" {
			rule.Labels["severity"], rule.Says.Severity = sev, sev
		}
		if m["is-enabled"] == false || m["isEnabled"] == false {
			rule.Unsupported = Disabled
		}
		out = append(out, rule)
	}
	return out
}

// Disabled is the Unsupported of a rule turned off, which fires nothing.
const Disabled = "disabled"

// NoQuery is the Unsupported of a rule with no query to replay.
const NoQuery = "no query"

// CantFire reports whether unsupported, a rule's Unsupported, marks a rule
// that fires nothing, replayed or not: it is disabled, paused or has no
// query.
func CantFire(unsupported string) bool {
	return unsupported == Disabled || unsupported == Paused || unsupported == NoQuery
}

// cloudWatch reads Amazon CloudWatch alarms as the AWS CLI's
// describe-alarms answers. A PromQL alarm is a rule like a Prometheus one:
// its query, its pending period as "for", its recovery period as
// keep_firing_for (CloudWatch's own words for both), and its evaluation
// interval. Other alarms watch CloudWatch metrics in CloudWatch's own terms,
// or other alarms, and can't be replayed; they are listed, with why.
func cloudWatch(doc map[string]any) ([]Rule, error) {
	var out []Rule
	for _, a := range list(doc["MetricAlarms"]) {
		m, _ := a.(map[string]any)
		name := str(m["AlarmName"])
		if name == "" {
			continue
		}
		rule := Rule{Name: name, Labels: map[string]string{}, Cloud: "cloudwatch", Says: described(name, str(m["AlarmDescription"]))}
		rule.Says.NoSeverity = true
		crit, _ := m["EvaluationCriteria"].(map[string]any)
		pq, ok := crit["PromQLCriteria"].(map[string]any)
		if !ok {
			rule.Unsupported = "a CloudWatch metric alarm isn't PromQL"
			actionsOff(&rule, m)
			out = append(out, rule)
			continue
		}
		rule.Expr = strings.TrimSpace(str(pq["Query"]))
		var err error
		for _, f := range []struct {
			to *time.Duration
			v  any
		}{{&rule.For, pq["PendingPeriod"]}, {&rule.KeepFiringFor, pq["RecoveryPeriod"]}, {&rule.Interval, m["EvaluationInterval"]}} {
			if *f.to, err = seconds(f.v); err != nil {
				return nil, fmt.Errorf("alarm %q: %w", name, err)
			}
		}
		if rule.Expr == "" {
			rule.Unsupported = NoQuery
		}
		actionsOff(&rule, m)
		out = append(out, rule)
	}
	for _, a := range list(doc["CompositeAlarms"]) {
		m, _ := a.(map[string]any)
		if name := str(m["AlarmName"]); name != "" {
			says := described(name, str(m["AlarmDescription"]))
			says.NoSeverity = true
			rule := Rule{Name: name, Labels: map[string]string{}, Unsupported: "a CloudWatch composite alarm watches other alarms, not a query",
				Cloud: "cloudwatch", Says: says}
			actionsOff(&rule, m)
			out = append(out, rule)
		}
	}
	return out, nil
}

// actionsOff reads a CloudWatch alarm whose actions are off as off, as an
// Azure alert rule with enabled false is: it is still evaluated, and tells
// no one.
func actionsOff(rule *Rule, m map[string]any) {
	if m["ActionsEnabled"] == false {
		rule.Unsupported = Disabled
	}
}

// seconds reads a number of seconds, as AWS writes periods.
func seconds(v any) (time.Duration, error) {
	if v == nil {
		return 0, nil
	}
	f, ok := toFloat(v)
	if !ok || !(f >= 0) || f > never.Seconds() { // NaN too
		return 0, fmt.Errorf("unreadable number of seconds %v", v)
	}
	return time.Duration(f * float64(time.Second)), nil
}

// googleInterval is how often Google Cloud evaluates a PromQL condition
// that doesn't say.
const googleInterval = 30 * time.Second

// googleClose is when Google Cloud closes an alert from a PromQL condition:
// the larger of 270 seconds and twice the evaluation interval after the
// condition last held, whatever the policy's autoclose says. As
// keep_firing_for, that is less one evaluation, after which the alert would
// have resolved anyway.
func googleClose(interval time.Duration) time.Duration {
	return max(270*time.Second, 2*interval) - interval
}

// googleConditions are the kinds of condition a Google Cloud Monitoring
// alerting policy can hold.
var googleConditions = []string{"conditionPrometheusQueryLanguage", "conditionThreshold", "conditionAbsent",
	"conditionMatchedLog", "conditionMonitoringQueryLanguage", "conditionSql"}

// isGooglePolicy reports whether a document is a Google Cloud Monitoring
// alerting policy, as the API and gcloud write one.
func isGooglePolicy(doc map[string]any) bool {
	for _, c := range list(doc["conditions"]) {
		m, _ := c.(map[string]any)
		for _, k := range googleConditions {
			if m[k] != nil {
				return true
			}
		}
	}
	return false
}

// googlePolicy reads a Google Cloud Monitoring alerting policy. A condition
// in PromQL is a rule like a Prometheus one: its query, its duration as
// "for", its evaluation interval, its labels; the policy's severity becomes
// the label severity unless it has one. Other conditions are written in
// Cloud Monitoring's own terms and can't be replayed; they are listed, with
// why.
func googlePolicy(doc map[string]any) []Rule {
	display := str(doc["displayName"])
	if display == "" {
		display = str(doc["name"])
	}
	sev := strings.ToLower(str(doc["severity"]))
	if sev == "severity_unspecified" {
		sev = ""
	}
	// What the policy says: its documentation's subject and content, and its
	// first link, or else a link in the content.
	documentation, _ := doc["documentation"].(map[string]any)
	says := Says{Summary: cut(str(documentation["subject"])), Description: cut(str(documentation["content"])), Template: TemplateGoogle, Severity: sev}
	for _, l := range list(documentation["links"]) {
		if lm, _ := l.(map[string]any); str(lm["url"]) != "" {
			says.Runbook = cut(str(lm["url"]))
			break
		}
	}
	if says.Runbook == "" {
		says.Runbook = cut(urlIn.FindString(says.Description))
	}
	var out []Rule
	for _, c := range list(doc["conditions"]) {
		cm, _ := c.(map[string]any)
		pq, ok := cm["conditionPrometheusQueryLanguage"].(map[string]any)
		if !ok {
			kind := "unknown"
			for _, k := range googleConditions {
				if cm[k] != nil {
					kind = k
					break
				}
			}
			name := display
			if d := str(cm["displayName"]); d != "" && d != display {
				name = display + ": " + d
			}
			rule := Rule{Name: name, Group: display, Labels: map[string]string{},
				Unsupported: "a Google Cloud " + kind + " isn't PromQL", Cloud: "google", Says: says}
			if doc["enabled"] == false {
				rule.Unsupported = Disabled
			}
			out = append(out, rule)
			continue
		}
		rule := Rule{Name: str(pq["alertRule"]), Group: str(pq["ruleGroup"]), Expr: strings.TrimSpace(str(pq["query"])),
			Labels: labels(pq["labels"]), Interval: googleInterval, Cloud: "google", Says: says}
		if rule.Name == "" {
			rule.Name = display
		}
		if rule.Group == "" {
			rule.Group = display
		}
		var err error
		if rule.For, err = duration(pq["duration"]); err != nil {
			rule.Unsupported = err.Error()
		}
		if v := pq["evaluationInterval"]; v != nil {
			if rule.Interval, err = duration(v); err != nil || rule.Interval <= 0 {
				rule.Interval = googleInterval
				if err != nil {
					rule.Unsupported = err.Error()
				}
			}
		}
		rule.KeepFiringFor = googleClose(rule.Interval)
		if sev != "" && rule.Labels["severity"] == "" {
			rule.Labels["severity"] = sev
		}
		switch {
		case rule.Expr == "":
			rule.Unsupported = NoQuery
		case doc["enabled"] == false:
			rule.Unsupported = Disabled
		}
		out = append(out, rule)
	}
	return out
}

// never is how long an alert that never resolves on its own keeps firing,
// and the longest duration read: a hundred years, which nothing waits out.
const never = 100 * 365 * 24 * time.Hour

var isoDur = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)

// isoDuration reads an ISO 8601 duration of days, hours, minutes and
// seconds, as Azure writes them (PT5M, P1DT2H), or a Prometheus one.
// ISODurationOf reads an ISO 8601 duration, such as PT5M.
func ISODurationOf(s string) (time.Duration, error) { return isoDuration(s) }

func isoDuration(v any) (time.Duration, error) {
	s := strings.ToUpper(str(v))
	if !strings.HasPrefix(s, "P") {
		return duration(v)
	}
	m := isoDur.FindStringSubmatch(s)
	if m == nil || s == "P" || s == "PT" {
		return 0, fmt.Errorf("unreadable duration %q", str(v))
	}
	var d float64
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
		if m[i+1] != "" {
			n, _ := strconv.ParseFloat(m[i+1], 64)
			d += n * float64(unit)
		}
	}
	if d > float64(never) {
		return 0, fmt.Errorf("duration %q out of range", str(v))
	}
	return time.Duration(d), nil
}

// FromAPI reads the alert rules a Prometheus-compatible API has loaded, as
// GET /api/v1/rules answers: Prometheus, Thanos, Mimir, VictoriaMetrics'
// vmalert, Amazon Managed Service for Prometheus.
func FromAPI(b []byte) ([]Rule, error) {
	return fromAPI(context.Background(), b)
}

// fromAPI is FromAPI, a group's name on each of its rules charged to the
// input ctx says it is of (OneInput), the answer its size.
func fromAPI(ctx context.Context, b []byte) ([]Rule, error) {
	ctx = counted(OneInput(ctx), len(b))
	in := inputOf(ctx)
	var r struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Groups []struct {
				Name           string    `json:"name"`
				Interval       float64   `json:"interval"`
				Limit          float64   `json:"limit"`
				LastEvaluation time.Time `json:"lastEvaluation"`
				// vmalert's alone (app/vmalert/rule/web.go): its groups say
				// their concurrency, and eval_offset when they have one.
				Concurrency *float64 `json:"concurrency"`
				EvalOffset  float64  `json:"eval_offset"`
				Rules       []struct {
					Type          string  `json:"type"`
					Name          string  `json:"name"`
					Query         string  `json:"query"`
					Duration      float64 `json:"duration"`
					KeepFiringFor float64 `json:"keepFiringFor"`
					// vmalert's name for it (app/vmalert/rule/web.go).
					KeepFiringForVM float64           `json:"keep_firing_for"`
					Labels          map[string]string `json:"labels"`
					Annotations     map[string]string `json:"annotations"`
				} `json:"rules"`
			} `json:"groups"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("not a rules API answer: %w", err)
	}
	if r.Status != "success" {
		msg := strings.Map(func(c rune) rune {
			if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
				return -1
			}
			return c
		}, r.Error)
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, fmt.Errorf("rules API: %s", msg)
	}
	secs := func(f float64) time.Duration {
		if !(f > 0) { // NaN too
			return 0
		}
		return time.Duration(min(f, never.Seconds()) * float64(time.Second))
	}
	var out []Rule
	for _, g := range r.Data.Groups {
		charge := groupCharged(in, g.Name, len(g.Name))
		// Where the group falls in its interval, from when it last ran: an
		// evaluation starts just after its time, so this is that to the
		// millisecond below. Before its first evaluation, Prometheus
		// says year 1.
		phase := phaseOf(secs(g.Interval), g.LastEvaluation, g.Concurrency != nil, g.EvalOffset)
		for _, x := range g.Rules {
			if x.Type != "alerting" {
				continue
			}
			if err := charge(); err != nil {
				return nil, err
			}
			l := x.Labels
			if l == nil {
				l = map[string]string{}
			}
			a := map[string]any{}
			for k, v := range x.Annotations {
				a[k] = v
			}
			// Its labels are its group's and its own already, as Prometheus 3
			// answers: as AlertLabels gives a rule read from its file. Its
			// group's limit, as there.
			limit := 0
			if g.Limit >= 1 && g.Limit < math.MaxInt32 {
				limit = int(g.Limit)
			}
			out = append(out, Rule{Name: x.Name, Group: g.Name, Source: "api", Expr: strings.TrimSpace(x.Query), For: secs(x.Duration),
				KeepFiringFor: secs(max(x.KeepFiringFor, x.KeepFiringForVM)), Interval: secs(g.Interval), Limit: limit, Phase: phase, Labels: l,
				Says: annotated(a, TemplatePrometheus), Prometheus: true, Vmalert: g.Concurrency != nil})
		}
	}
	return shownRules(out), nil
}

// phaseOf is where a group of the given interval is placed within it, from
// when it last ran (the year 1 before its first evaluation), to the
// millisecond: 0 when that isn't known. vmalert's groups, which say their concurrency
// (vm), are placed by their eval_offset and alignment instead.
func phaseOf(interval time.Duration, last time.Time, vm bool, evalOffset float64) time.Duration {
	iv := int64(interval / time.Second)
	switch {
	case iv < 1:
	case vm:
		// vmalert starts a group a while into its interval, and its
		// lastEvaluation says when; but it asks each rule, and stamps
		// what fires, at a time of its own (app/vmalert/rule/group.go,
		// v1.156.0): eval_offset past a multiple of the interval, or else
		// the time less eval_delay truncated to one (eval_alignment, on
		// unless the group's file turns it off, which the API doesn't
		// say). Go's Truncate counts the multiples from the zero time, in
		// the year 1, not from 1970.
		off := int64(0)
		if !math.IsNaN(evalOffset) && math.Abs(evalOffset) < float64(iv) {
			off = int64(math.Floor(evalOffset))
		}
		return time.Duration(((time.Time{}.Unix()%iv+off)%iv+iv)%iv) * time.Second
	case last.Year() > 1970:
		// The whole seconds, and the fraction on to them floored to the
		// millisecond, which is what Prometheus asks at (timestamp.FromTime,
		// UnixMilli; states.md, section 12): nanoseconds since 1970
		// overflow past 2262, so the two are not taken together.
		return time.Duration((last.Unix()%iv+iv)%iv)*time.Second + time.Duration(last.Nanosecond()/int(time.Millisecond))*time.Millisecond
	}
	return 0
}

func hasGrafanaRules(doc map[string]any) bool {
	for _, g := range list(doc["groups"]) {
		gm, _ := g.(map[string]any)
		for _, r := range list(gm["rules"]) {
			if rm, _ := r.(map[string]any); rm["data"] != nil && (rm["condition"] != nil || grafanaRecord(rm) != nil) {
				return true
			}
		}
	}
	return false
}

// grafanaRecord is what a Grafana recording rule records, its record (the
// metric, the query it is from, and where it is written), or nil for an
// alert rule.
func grafanaRecord(rm map[string]any) map[string]any {
	m, _ := rm["record"].(map[string]any)
	return m
}

// grafana reads a Grafana alerting provisioning file: its alert rules, and
// its recording rules into rec, when not nil, which are no alert rules.
func grafana(ctx context.Context, doc map[string]any, rec *[]Recording) ([]Rule, error) {
	in := inputOf(ctx)
	var out []Rule
	for _, g := range list(doc["groups"]) {
		gm, _ := g.(map[string]any)
		name := provisioned(gm["name"])
		group := name
		folder := provisioned(gm["folder"])
		if folder != "" {
			group = folder + "/" + group
		}
		// Each rule's group and folder, worked out once for the group, as
		// what its fingerprint is of.
		named := groupCharged(in, group, len(group)+len(folder))
		place := fmt.Sprintf("%x", sha256.Sum256([]byte(name+"\x00"+folder)))
		interval, err := duration(provisioned(gm["interval"]))
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", group, err)
		}
		for _, r := range list(gm["rules"]) {
			written, _ := r.(map[string]any)
			if err := named(); err != nil {
				return nil, err
			}
			rm := provisionedRule(written)
			if record := grafanaRecord(written); record != nil {
				if rec != nil {
					// What it records is its queries, and which of them as
					// what metric, where: fmt prints maps in key order.
					what := fmt.Sprint(map[string]any{"data": written["data"], "record": record})
					paused, _ := rm["isPaused"].(bool)
					*rec = append(*rec, Recording{Record: provisioned(record["metric"]), Group: group, Labels: labels(rm["labels"]),
						Expr: fmt.Sprintf("%x", sha256.Sum256([]byte(what))), Interval: interval, Off: paused, From: RecordedGrafana,
						Exact: fmt.Sprintf("%x", sha256.Sum256(canonical(map[string]any{"data": written["data"], "record": record}, nil)))})
				}
				continue
			}
			ns, _ := rm["notification_settings"].(map[string]any)
			rule := Rule{
				Name: str(rm["title"]), Group: group, Labels: labels(rm["labels"]), UID: str(rm["uid"]), Interval: interval,
				Says: annotated(rm["annotations"], TemplateGrafana), Folder: folder, Receiver: str(ns["receiver"]), Notify: notifySettings(ns),
				// fmt prints maps in key order, so this is the same for the same rule.
				Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(written)))),
				Exact:  fmt.Sprintf("%x", sha256.Sum256(canonical(written, nil))),
			}
			if rule.Name == "" {
				rule.Name = str(rm["uid"])
			}
			if rule.For, err = duration(rm["for"]); err != nil {
				return nil, fmt.Errorf("rule %q: %w", rule.Name, err)
			}
			rule.Fingerprint = fingerprint(rm, place, rule.For)
			rule.FingerprintFrom134 = fingerprintFrom134(rm, folder)
			if rule.KeepFiringFor, err = duration(rm["keepFiringFor"]); err != nil {
				return nil, fmt.Errorf("rule %q: %w", rule.Name, err)
			}
			if paused, _ := rm["isPaused"].(bool); paused {
				rule.Unsupported = Paused
			} else if rule.Graph, err = buildGraph(rm, nil, nil, nil, nil); err != nil {
				rule.Unsupported, rule.unread = err.Error(), rm
			} else {
				rule.Logs = rule.Graph.Logs
			}
			out = append(out, rule)
		}
	}
	return out, nil
}

// fingerprint is what Grafana starts a rule's alerts afresh on when it
// changes, as Grafana 13.3 works out a rule's fingerprint
// (pkg/services/ngalert/schedule/registry.go): its uid, title, folder,
// group, labels, condition, queries, pause, notification settings, for,
// dashboard and panel, and no data and error states; not its
// annotations, keepFiringFor, missing_series_evals_to_resolve or its
// group's interval, which it carries its alerts across. place is a hash of
// its group's name and folder, worked out once for the group: printed for
// each rule, a long name was copied for each.
func fingerprint(rm map[string]any, place string, forDur time.Duration) string {
	keep := map[string]any{"place": place, "for": forDur}
	for _, k := range []string{"uid", "title", "labels", "condition", "data", "isPaused", "notification_settings", "dashboardUid", "panelId", "noDataState", "execErrState", "record"} {
		if v, ok := rm[k]; ok {
			keep[k] = v
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(keep))))
}

// fingerprintFrom134 is fingerprint as Grafana 13.4 works it out
// (pkg/services/ngalert/schedule/registry.go at v13.4.0, which took out
// Grafana pull request 136385's threshold evaluators): its uid, title,
// folder, labels, condition, no data and error states, queries, pause,
// notification settings, dashboard and panel. Of the query that is the
// condition, when it is a threshold expression (its type, as Grafana
// spells it, "threshold"), only the refId it reads (its expression) is in
// it, not its model: a threshold's number or evaluator doesn't restart
// the alerts. Its for, group and record are not in it.
func fingerprintFrom134(rm map[string]any, folder string) string {
	keep := map[string]any{"folder": folder}
	for _, k := range []string{"uid", "title", "labels", "condition", "isPaused", "notification_settings", "dashboardUid", "panelId", "noDataState", "execErrState"} {
		if v, ok := rm[k]; ok {
			keep[k] = v
		}
	}
	cond := str(rm["condition"])
	var data []any
	for _, d := range list(rm["data"]) {
		dm, ok := d.(map[string]any)
		if !ok || str(dm["refId"]) != cond {
			data = append(data, d)
			continue
		}
		model, _ := dm["model"].(map[string]any)
		uid := str(dm["datasourceUid"])
		if t, _ := model["type"].(string); (uid == "__expr__" || uid == "-100") && t == "threshold" {
			if e, ok := model["expression"].(string); ok {
				dm = maps.Clone(dm)
				dm["model"] = map[string]any{"expression": e}
			}
		}
		data = append(data, dm)
	}
	if data != nil {
		keep["data"] = data
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(keep))))
}

// UseFingerprint134 returns the rules with the fingerprint of Grafana 13.4
// and later in Fingerprint, for rules read from a Grafana of that version
// (a rule that has none is as it was).
func UseFingerprint134(rs []Rule) []Rule {
	out := slices.Clone(rs)
	for i := range out {
		if out[i].FingerprintFrom134 != "" {
			out[i].Fingerprint = out[i].FingerprintFrom134
		}
	}
	return out
}

// provisioned is a value of a Grafana provisioning file as Grafana reads
// it: its file provisioning takes $$ for a $ (and its export writes every
// $ so), in the fields it interpolates. Grafana also puts environment
// variables in those fields ($VAR, ${VAR}, $__env{VAR}); Lapilli doesn't,
// as it doesn't have Grafana's environment: such a value is read as
// written.
func provisioned(v any) string { return strings.ReplaceAll(str(v), "$$", "$") }

// provisionedRule is a rule of a Grafana provisioning file with $$ read as
// $ where Grafana's file provisioning reads it so (Grafana 13.3,
// pkg/services/provisioning/alerting/rules_types.go): its title, uid,
// condition, durations, states, labels and notification settings (its
// receiver, as the content check routes it), and each query's refId and
// data source; not its annotations nor a query's model, which Grafana takes
// as written, and so doesn't escape when it exports them.
func provisionedRule(rm map[string]any) map[string]any {
	out := maps.Clone(rm)
	for _, k := range []string{"title", "uid", "condition", "for", "keepFiringFor", "noDataState", "execErrState"} {
		if v, ok := rm[k].(string); ok {
			out[k] = provisioned(v)
		}
	}
	if l, ok := rm["labels"].(map[string]any); ok {
		ls := map[string]any{}
		for k, v := range l {
			ls[k] = provisioned(v)
		}
		out["labels"] = ls
	}
	// Its notification settings: the receiver, and each of group_by and the
	// other lists.
	if ns, ok := rm["notification_settings"].(map[string]any); ok {
		set := map[string]any{}
		for k, v := range ns {
			switch v := v.(type) {
			case string:
				set[k] = provisioned(v)
			case []any:
				l := make([]any, len(v))
				for i, x := range v {
					if s, ok := x.(string); ok {
						l[i] = provisioned(s)
					} else {
						l[i] = x
					}
				}
				set[k] = l
			default:
				set[k] = v
			}
		}
		out["notification_settings"] = set
	}
	var data []any
	for _, d := range list(rm["data"]) {
		dm, ok := d.(map[string]any)
		if !ok {
			data = append(data, d)
			continue
		}
		dm = maps.Clone(dm)
		for _, k := range []string{"refId", "datasourceUid", "queryType"} {
			if v, ok := dm[k].(string); ok {
				dm[k] = provisioned(v)
			}
		}
		data = append(data, dm)
	}
	if data != nil {
		out["data"] = data
	}
	return out
}

// Graph is a Grafana rule's queries and expressions, to be evaluated
// together at each step the way Grafana evaluates them.
type Graph struct {
	// Queries maps a refId to PromQL giving that node's value at each
	// step; a reduce over a range query is folded into its PromQL.
	Queries map[string]string
	Steps   map[string]Step // refId to a threshold or math expression
	Cond    string          // the refId whose result decides firing
	// Asks is what the replay asks for besides the rule's queries, by refs
	// of their own (what a classic condition reduces each series to), and
	// in place of a reduce folded into Queries, written once the scrape
	// interval is known. They aren't the rule's, and aren't shown as its
	// queries.
	Asks map[string]Ask
	// Shift is, for a ref of Queries or Asks, how long before each
	// evaluation its query is asked at: the end of its query's
	// relativeTimeRange (to), which Grafana asks up to.
	Shift map[string]time.Duration
	// Data are the rule's data source queries by refId: the ref of Queries
	// or Asks that returns a series wherever the query returned one, and
	// its data source's uid. One that returns nothing makes the whole
	// evaluation NoData, as Grafana has it.
	Data map[string]Source
	// NoData and ExecErr are what Grafana does when a query returns nothing
	// (noDataState: NoData, Alerting, OK or KeepLast) and when one fails
	// (execErrState: Error, Alerting, OK or KeepLast), as read.
	NoData, ExecErr string
	// MissingToResolve is how many evaluations an alert whose series has
	// gone stays as it was before it resolves
	// (missing_series_evals_to_resolve, 2 when not set).
	MissingToResolve int
	// scraped are the scrape intervals of the data sources the rule's
	// queries put in, as read; nil when none is put in. src is the rule it
	// was read from, to read again with others (withSources), and kinds
	// the data sources' types it was read with, by uid.
	scraped DataSources
	src     map[string]any
	kinds   map[string]string
	// promQL are the types, beside promKinds, it was read with
	// (Replaying.PromQLTypes).
	promQL []string
	// Logs is the uid of the Loki data source the condition reads: its
	// queries are LogQL, asked of that Loki (docs/design/loki.md); "" when
	// they are PromQL.
	Logs string
	// Other are the rule's queries, by refId, on a data source its
	// condition doesn't read, with that data source's uid: a Loki query
	// whose values an annotation shows. They aren't asked, as the history
	// is the condition's data source's; Grafana takes one that returns
	// nothing as no data, which the replay can't see (UnseenOther).
	Other map[string]string
	// Aside are the refs of Queries and Asks that are asked of a Loki the
	// condition's history isn't: a Loki query beside a condition that reads
	// Prometheus, by the uid of its Loki data source, asked through
	// Grafana's data source proxy as a rule on Loki is. Such a query isn't
	// read by the condition; it is asked to know when it returned nothing,
	// which Grafana takes as the rule's no data (docs/design/loki.md). Both
	// the query's ref (in Queries) and, for a range query, the ref of what
	// says it has a point in its window (in Asks) are here.
	Aside map[string]string
	// Together says the condition reads Prometheus and Loki together: the
	// rule's own history is Prometheus, and the Loki queries it reads are
	// asked of their Loki, in Aside, as a query beside the condition is
	// (docs/design/loki.md).
	Together bool
	// Searched are the rule's queries on a data source that is searched
	// (Elasticsearch, OpenSearch), by refId, asked through Grafana's query
	// API: read only with Replaying.Searches
	// (docs/design/grafanadatasources.md).
	Searched map[string]Search
	// search is how those were read; nil when they weren't.
	search *searchOptions
	// Lokis are the Loki data sources the condition reads, by uid and
	// sorted, when it reads more than one: Logs, or none for Together, is
	// the history of the rule; the queries of each of the others are Aside
	// (docs/design/loki.md, "Two Loki data sources in one condition").
	Lokis []string
	// reads are, by ref of Queries, what each data query, PromQL or
	// LogQL, and each reduce folded into one reads, as read: what tells
	// whether the condition counts events (EventWindow).
	reads map[string]read
	// Points are, for a data query that is a range one (not Loki's), how
	// many points a series of it has in Grafana: its window over the step
	// Grafana asks at (Prometheus answers a point every step). Math over
	// such a query is series math to Grafana,
	// which estimates its memory by them (docs/design/states.md, section 6).
	Points map[string]int
}

// read is what a ref of a Grafana rule's Queries reads: a data query, as it
// is or by a reduce folded in (fn, Grafana's reducer); the query's range,
// nothing for an instant query.
type read struct {
	query, fn string
	window    time.Duration
	// res is how far apart a range query's points are, of a data query.
	res time.Duration
	// both is a data query that is an instant and a range query at once.
	both bool
}

// dataSources are the data sources a Grafana rule's condition reads, as
// the replay reads the history for them; and the expressions it doesn't
// work out, which read a query on another, and are left out, as the
// replay never evaluates them.
func dataSources(rm map[string]any, cond string) (replayed, tainted map[string]bool) {
	uses := map[string][]string{} // an expression's refs
	uid := map[string]string{}    // a data source query's data source
	for _, d := range list(rm["data"]) {
		dm, _ := d.(map[string]any)
		model, _ := dm["model"].(map[string]any)
		ref := str(dm["refId"])
		if str(dm["datasourceUid"]) != "__expr__" {
			uid[ref] = str(dm["datasourceUid"])
			continue
		}
		in := strings.TrimPrefix(strings.Trim(str(model["expression"]), "${}"), "$")
		switch str(model["type"]) {
		case "math":
			if e, err := sse.ParseMath(str(model["expression"])); err == nil {
				uses[ref] = e.Refs()
			}
		case "classic_conditions":
			for _, c := range list(model["conditions"]) {
				cm, _ := c.(map[string]any)
				qm, _ := cm["query"].(map[string]any)
				if ps := list(qm["params"]); len(ps) > 0 {
					uses[ref] = append(uses[ref], str(ps[0]))
				}
			}
		default:
			uses[ref] = []string{in}
		}
	}
	replayed = map[string]bool{}
	seen := map[string]bool{}
	var walk func(string)
	walk = func(ref string) {
		if seen[ref] {
			return
		}
		seen[ref] = true
		if u, ok := uid[ref]; ok {
			replayed[u] = true
		}
		for _, x := range uses[ref] {
			walk(x)
		}
	}
	walk(cond)
	// An expression is left out when it reads, through others or not, a
	// query on a data source not replayed.
	tainted = map[string]bool{}
	state := map[string]int{}
	var bad func(string) bool
	bad = func(ref string) bool {
		if u, ok := uid[ref]; ok {
			return !replayed[u]
		}
		if state[ref] != 0 {
			return state[ref] == 2
		}
		state[ref] = 1 // a loop is told of later, as the rule's error
		for _, x := range uses[ref] {
			if bad(x) {
				state[ref] = 2
				tainted[ref] = true
				return true
			}
		}
		state[ref] = 3
		return false
	}
	for ref := range uses {
		if !seen[ref] {
			bad(ref)
		}
	}
	return replayed, tainted
}

// Source is one of a Grafana rule's data source queries: the ref that says
// whether it returned anything, and its data source's uid.
type Source struct {
	Present string
	UID     string
}

// Expr is the PromQL the replay asks for a ref of Queries or Asks, for
// history scraped every scrape (0 when not known).
func (g *Graph) Expr(ref string, scrape time.Duration) (string, bool) {
	if a, ok := g.Asks[ref]; ok && a.Searched {
		return "", true // searched, not asked as an expression
	}
	if a, ok := g.Asks[ref]; ok && a.Logs {
		return a.Expr, true
	}
	if a, ok := g.Asks[ref]; ok {
		return a.PromQL(scrape), true
	}
	q, ok := g.Queries[ref]
	return q, ok
}

// What Grafana does on no data and on an error.
const (
	StateNoData   = "NoData"
	StateAlerting = "Alerting"
	StateOK       = "OK"
	StateKeepLast = "KeepLast"
	StateError    = "Error"
)

// states reads what Grafana does when a query returns nothing or fails,
// with Grafana's provisioning defaults: NoData, and Alerting.
func (g *Graph) states(rm map[string]any) error {
	g.NoData, g.ExecErr, g.MissingToResolve = StateNoData, StateAlerting, 2
	if v := strings.TrimSpace(str(rm["noDataState"])); v != "" {
		if !slices.Contains([]string{StateNoData, StateAlerting, StateOK, StateKeepLast}, v) {
			return fmt.Errorf("noDataState %q", v)
		}
		g.NoData = v
	}
	if v := strings.TrimSpace(str(rm["execErrState"])); v != "" {
		if !slices.Contains([]string{StateError, StateAlerting, StateOK, StateKeepLast}, v) {
			return fmt.Errorf("execErrState %q", v)
		}
		g.ExecErr = v
	}
	for _, k := range []string{"missing_series_evals_to_resolve", "missingSeriesEvalsToResolve"} {
		if v, ok := toFloat(rm[k]); ok {
			if v < 0 || v > 1e6 || v != math.Trunc(v) {
				return fmt.Errorf("%s %v", k, rm[k])
			}
			if v > 0 {
				g.MissingToResolve = int(v)
			}
		}
	}
	return nil
}

// Step is a threshold, a math expression, a reduce over an expression, or
// classic conditions.
type Step struct {
	Threshold *Threshold
	Math      sse.Expr
	Reduce    *Reduce
	Classic   *Classic
}

// Reduce collapses an expression's values over a trailing window into one
// per series. A reduce straight over a query is folded into its PromQL
// instead.
type Reduce struct {
	Input string
	Fn    string // last, mean, max, min, sum, count
	// Mode is its settings' mode, as read: "", strict, dropNN, or
	// replaceNN, which puts a number in place of NaN.
	Mode string
	// Replace is the number replaceNN puts in place of NaN and infinities
	// (replaceWithValue); 0 in any other mode.
	Replace float64
	// Window is the widest range query under Input; 0 when they are all
	// instant, and the reduce passes each value through.
	Window time.Duration
	// Paired are the range queries under Input, through math and
	// thresholds, worked out on Grafana's points, each at its own step
	// (docs/design/loki.md), sorted by ref: when they are of both
	// Prometheus and Loki, which Grafana pairs by time, and when they are
	// of one kind (OneKind). Nil for every other reduce.
	Paired []PairedSource
	// OneKind says Paired are of one kind alone: a reduce that has steps to
	// fall back to, unlike one over two kinds (Graph.OnSteps).
	OneKind bool
	// Folded, for a reduce straight over a Prometheus range query that is
	// worked out on its points (OneKind), is what it is on the replay's
	// steps: a subquery.
	Folded *Folded
}

// A Folded is a reduce straight over a Prometheus range query as it is on
// the replay's steps: PromQL over a subquery, an Ask.
type Folded struct {
	Ask   Ask
	Query string
	Shift time.Duration
	// In is the range query.
	In string
}

// A PairedSource is one range query a paired reduce reads: where it is
// asked and at what step, over what window, as Grafana asks it.
type PairedSource struct {
	Ref string
	// UID is its data source's.
	UID  string
	Loki bool
	// Step is how far apart its points are: a Prometheus query's
	// resolutionOf, a Loki's lokiStep.
	Step time.Duration
	// Window is from less to; End is how long before the evaluation it
	// ends (its to).
	Window, End time.Duration
	// Offset is a Prometheus query's utcOffsetSec, which its range's start
	// and end are aligned by; 0 for a Loki's.
	Offset time.Duration
}

// PairedReduce is the ref of a reduce over Prometheus and Loki points
// together, if the rule has one (not one over one kind's, OneKind).
func (g *Graph) PairedReduce() (string, bool) {
	if g == nil {
		return "", false
	}
	for _, ref := range slices.Sorted(maps.Keys(g.Steps)) {
		if r := g.Steps[ref].Reduce; r != nil && len(r.Paired) > 0 && !r.OneKind {
			return ref, true
		}
	}
	return "", false
}

// Uses lists the refs a step reads.
func (s Step) Uses() []string {
	switch {
	case s.Threshold != nil:
		return []string{s.Threshold.Input}
	case s.Reduce != nil:
		return []string{s.Reduce.Input}
	case s.Math != nil:
		return s.Math.Refs()
	case s.Classic != nil:
		return s.Classic.asks()
	}
	return nil
}

// Threshold compares its input with one or two values.
type Threshold struct {
	Input string
	Type  string // gt, lt, gte, lte, within_range, outside_range, and the _included forms
	A, B  float64
	// Unload is the threshold's unloadEvaluator, when it has one: it is
	// then a hysteresis command, which holds a value to the inverse of it
	// while its alert instance is Alerting or Pending (with no reason),
	// and to this threshold otherwise (pkg/expr/hysteresis.go). Its Input
	// is the threshold's; it is never changed once read.
	Unload *Threshold
}

// Pass reports whether v meets the threshold.
func (t Threshold) Pass(v float64) bool {
	switch t.Type {
	case "gt":
		return v > t.A
	case "lt":
		return v < t.A
	case "gte":
		return v >= t.A
	case "lte":
		return v <= t.A
	case "within_range":
		return v > t.A && v < t.B
	case "within_range_included":
		return v >= t.A && v <= t.B
	case "outside_range":
		return v < t.A || v > t.B
	case "outside_range_included":
		return v <= t.A || v >= t.B
	}
	return false
}

// Value is what the threshold gives for v as Grafana's ThresholdCommand does
// (pkg/expr/threshold.go, Execute): 1 when it holds, 0 when not, and a value
// of none (sse.None) for none, which the evaluator is never asked of. NaN
// fails every evaluator.
func (t Threshold) Value(v float64) float64 {
	if sse.IsNone(v) {
		return sse.None
	}
	if t.Pass(v) {
		return 1
	}
	return 0
}

// Inverse is Value of the evaluator run inverted, as an unloadEvaluator is
// for a value whose alert is loaded: none stays none, and NaN, which fails
// the evaluator, passes inverted.
func (t Threshold) Inverse(v float64) float64 {
	if sse.IsNone(v) {
		return sse.None
	}
	if t.Pass(v) {
		return 0
	}
	return 1
}

var reducers = map[string]string{
	"last": "last_over_time", "mean": "avg_over_time", "max": "max_over_time",
	"min": "min_over_time", "sum": "sum_over_time", "count": "count_over_time",
	"median": "quantile_over_time",
}

// readThreshold reads a threshold's evaluator, as the load one or, of an
// unloadEvaluator, the unload one.
func readThreshold(ref, in string, ev map[string]any) (*Threshold, error) {
	t := &Threshold{Input: in, Type: str(ev["type"])}
	n, ok := thresholdTypes[t.Type]
	if !ok {
		return nil, fmt.Errorf("threshold type %q", t.Type)
	}
	p := list(ev["params"])
	if len(p) < n {
		return nil, fmt.Errorf("threshold %s needs %d values", ref, n)
	}
	t.A, _ = toFloat(p[0])
	if n == 2 {
		t.B, _ = toFloat(p[1])
	}
	return t, nil
}

var thresholdTypes = map[string]int{ // how many values each takes
	"gt": 1, "lt": 1, "gte": 1, "lte": 1,
	"within_range": 2, "outside_range": 2, "within_range_included": 2, "outside_range_included": 2,
}

// grafanaGraph reads a rule's queries and expressions. It takes the shapes
// alert rules use: PromQL queries, reduce, threshold, math, and classic
// conditions.
// buildGraph is a Grafana rule's graph and states, its queries' macros put
// in with these data sources' own scrape intervals: Grafana's 15s for
// one not among them.
func buildGraph(rm map[string]any, ds DataSources, kinds map[string]string, search *searchOptions, promQL []string) (*Graph, error) {
	g, err := grafanaGraph(rm, ds, kinds, search, promQL)
	if err != nil {
		return nil, err
	}
	if err := g.states(rm); err != nil {
		return nil, err
	}
	return g, nil
}

// DataSources are Grafana data sources' own scrape intervals, as their
// jsonData.timeInterval says, by uid; 0 for one that says none. Grafana's
// Prometheus data source puts $__rate_interval in with it.
type DataSources map[string]time.Duration

// ScrapeSources are the uids of the data sources whose own scrape
// interval the rule's queries put in, as $__rate_interval.
func (g *Graph) ScrapeSources() []string {
	if g == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(g.scraped))
}

// withSources is g read again with these data sources' scrape intervals,
// for one not among them fallback, or Grafana's 15s; and with the types
// Grafana says its data sources are (kinds), where it says, and promQL the
// types taken as PromQL beside promKinds. It is g itself when they are
// those it was read with; err when the rule, read with them, can't be
// replayed.
func (g *Graph) withSources(ds DataSources, fallback time.Duration, kinds map[string]string, promQL []string) (*Graph, error) {
	if g == nil || g.src == nil {
		return g, nil
	}
	// A query of a type taken as PromQL only now is read again first, so
	// that its scrape interval is put in below as any other's.
	if !slices.Equal(g.promQL, promQL) && slices.ContainsFunc(list(g.src["data"]), func(d any) bool {
		dm, _ := d.(map[string]any)
		return slices.Contains(promQL, kindOf(dm, kinds))
	}) {
		use := maps.Clone(g.kinds)
		for uid, k := range kinds {
			if k != "" && slices.Contains(g.UIDs(), uid) {
				if use == nil {
					use = map[string]string{}
				}
				use[uid] = k
			}
		}
		read, err := buildGraph(g.src, ds, use, g.search, promQL)
		if err != nil {
			return nil, err
		}
		return read.withSources(ds, fallback, kinds, promQL)
	}
	at := DataSources{}
	changed := false
	for uid, was := range g.scraped {
		d, ok := ds[uid]
		switch {
		case ok && d > 0:
		case ok || fallback <= 0:
			d = grafanaScrape
		default:
			d = fallback
		}
		at[uid] = d
		changed = changed || d != was
	}
	use := maps.Clone(g.kinds)
	for _, uid := range g.UIDs() {
		if k := kinds[uid]; k != "" && k != g.kinds[uid] {
			if use == nil {
				use = map[string]string{}
			}
			use[uid] = k
			changed = true
		}
	}
	if !changed {
		return g, nil
	}
	return buildGraph(g.src, at, use, g.search, g.promQL)
}

// UIDs are the data sources the rule's queries name, by uid.
func (g *Graph) UIDs() []string {
	if g == nil {
		return nil
	}
	var out []string
	for _, d := range list(g.src["data"]) {
		dm, _ := d.(map[string]any)
		if u := str(dm["datasourceUid"]); u != "" && u != "__expr__" && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	slices.Sort(out)
	return out
}

// Nodes are how many of the rule's data, as written, are queries of data
// sources, and how many queries and expressions it has in all.
func (g *Graph) Nodes() (queries, all int) {
	if g == nil {
		return 0, 0
	}
	for _, d := range list(g.src["data"]) {
		dm, _ := d.(map[string]any)
		all++
		if str(dm["datasourceUid"]) != "__expr__" {
			queries++
		}
	}
	return queries, all
}

// Furthest is how far before each evaluation a query of the rule's asks
// from, at the most, as its relativeTimeRange's from says: its window and
// how long before the evaluation it ends, together.
func (g *Graph) Furthest() time.Duration {
	if g == nil {
		return 0
	}
	var most float64
	for _, d := range list(g.src["data"]) {
		dm, _ := d.(map[string]any)
		if rt, ok := dm["relativeTimeRange"].(map[string]any); ok {
			if f, ok := toFloat(rt["from"]); ok {
				most = max(most, f)
			}
		}
	}
	return time.Duration(most) * time.Second
}

// The types of Grafana's data sources whose queries are PromQL, asked of
// --prometheus: Prometheus's own (Prometheus, Thanos, Mimir, Cortex,
// Google Cloud's managed Prometheus), Amazon's and Azure's managed
// Prometheus, and VictoriaMetrics, under its plugin's id now and before
// v0.12.0. Loki's are LogQL; any other type isn't replayed
// (docs/design/loki.md).
var promKinds = []string{"prometheus", "grafana-amazonprometheus-datasource", "grafana-azureprometheus-datasource",
	"victoriametrics-metrics-datasource", "victoriametrics-datasource"} // VictoriaMetrics' plugin's id since v0.12.0, and before

// isPromQL reports whether a data source of this type is asked PromQL: one
// of promKinds, or one of promQL, the types named beside them
// (--grafana-promql-types).
func isPromQL(kind string, promQL []string) bool {
	return slices.Contains(promKinds, kind) || slices.Contains(promQL, kind)
}

// notPromQL are data sources' types, in Grafana's plugin ids, whose queries
// are known not to be PromQL: a rule left out for one says nothing of
// --grafana-promql-types.
var notPromQL = []string{"mysql", "mssql", "postgres", "grafana-postgresql-datasource", "grafana-bigquery-datasource",
	"grafana-clickhouse-datasource", "vertamedia-clickhouse-datasource", "grafana-athena-datasource", "grafana-redshift-datasource",
	"grafana-snowflake-datasource", "cloudwatch", "grafana-azure-monitor-datasource", "stackdriver", "influxdb", "graphite",
	"opentsdb", "tempo", "jaeger", "zipkin", "grafana-pyroscope-datasource", "parca", "alertmanager", "testdata",
	"grafana-testdata-datasource"}

// howToTake is what follows the reason a rule is left out for its data
// source's type: how to have its queries asked as PromQL, if they are.
func howToTake(kind string) string {
	if slices.Contains(notPromQL, kind) || CheckPromQLType(kind) != nil {
		return ""
	}
	return " (if its queries are PromQL, --grafana-promql-types " + kind + ")"
}

// CheckPromQLType says why a data source's type can't be named as one whose
// queries are PromQL (--grafana-promql-types), nil when it can: it is a
// plugin's id, and not one of those read another way. One of promKinds is
// taken too, and changes nothing.
func CheckPromQLType(t string) error {
	switch {
	case t == "" || len(t) > 100 || strings.Trim(t, pluginID) != "":
		return fmt.Errorf("%q isn't a data source's type: want a plugin's id, lower case letters, digits, -, _ and ., 100 at most", t)
	case t == KindLoki:
		return errors.New("loki's queries are LogQL, asked of Loki")
	case SearchKind(t):
		return fmt.Errorf("%s is searched (--grafana-searches), and its queries aren't PromQL", t)
	case slices.Contains(notDataSources, t):
		return fmt.Errorf("%s is Grafana's own, and no data source", t)
	}
	return nil
}

// pluginID are the characters of a Grafana plugin's id.
const pluginID = "abcdefghijklmnopqrstuvwxyz0123456789-_."

// KindLoki is the type of a Grafana data source that is Loki.
const KindLoki = "loki"

// The uids that name Grafana's own engines, not a data source: its
// expressions (by name and by the number they had), its machine learning,
// and its built-in data source.
var notDataSources = []string{"__expr__", "-100", "__ml__", "grafana"}

// kindOf is the type of the data source a query reads: as Grafana said,
// or else as the query's model says, as Grafana's editor writes it; ""
// when neither says.
func kindOf(dm map[string]any, kinds map[string]string) string {
	if k := kinds[str(dm["datasourceUid"])]; k != "" {
		return k
	}
	model, _ := dm["model"].(map[string]any)
	ds, _ := model["datasource"].(map[string]any)
	// A type is a plugin's id; it is shown when a rule isn't replayed.
	if t := str(ds["type"]); len(t) <= 100 && strings.Trim(t, pluginID) == "" {
		return t
	}
	return ""
}

func grafanaGraph(rm map[string]any, ds DataSources, kinds map[string]string, search *searchOptions, promQL []string) (*Graph, error) {
	queries := map[string]dataQuery{}
	exprs := map[string]map[string]any{}
	g := &Graph{Queries: map[string]string{}, Steps: map[string]Step{}, Cond: str(rm["condition"]),
		Asks: map[string]Ask{}, Shift: map[string]time.Duration{}, Data: map[string]Source{}, reads: map[string]read{}, Points: map[string]int{}, src: rm, promQL: promQL}
	replayed, tainted := dataSources(rm, g.Cond)
	// What the data sources the condition reads are: PromQL, and at most one
	// Loki.
	var loki, prom []string
	// The data sources the condition reads that are searched, with their
	// types.
	searched := map[string]string{}
	for _, d := range list(rm["data"]) {
		dm, _ := d.(map[string]any)
		uid := str(dm["datasourceUid"])
		if uid == "__expr__" || !replayed[uid] {
			continue
		}
		k := kindOf(dm, kinds)
		if k != "" {
			if g.kinds == nil {
				g.kinds = map[string]string{}
			}
			g.kinds[uid] = k
		}
		switch {
		case k == KindLoki:
			if !slices.Contains(loki, uid) {
				loki = append(loki, uid)
			}
		case k == "" || isPromQL(k, promQL):
			if !slices.Contains(prom, uid) {
				prom = append(prom, uid)
			}
		case search != nil && SearchKind(k):
			if !ValidUID(uid) {
				return nil, fmt.Errorf("its condition reads a %s data source whose uid Lapilli can't ask: only letters, digits, - and _", SearchName(k))
			}
			// The request is sent to the data source of this uid,
			// whatever type the rule says it is: only Grafana's word for
			// it counts, and never for Grafana's own engines.
			if slices.Contains(notDataSources, uid) {
				return nil, fmt.Errorf("its condition reads %s, which is Grafana's own and no data source: it isn't searched", uid)
			}
			if kinds[uid] == "" {
				return nil, fmt.Errorf("its condition reads a data source the rule says is %s and Grafana didn't list: it isn't searched", SearchName(k))
			}
			searched[uid] = k
		default:
			return nil, fmt.Errorf("its condition reads a %s data source: only PromQL and LogQL are replayed%s", k, howToTake(k))
		}
	}
	if len(searched) > 0 && len(loki)+len(prom) > 0 {
		return nil, fmt.Errorf("its condition reads Elasticsearch or OpenSearch and PromQL or LogQL together, which isn't replayed yet")
	}
	if len(searched) > 0 {
		g.search, g.Searched = search, map[string]Search{}
	}
	// A Loki condition with a PromQL query beside it (one it doesn't read,
	// whose nothing is Grafana's no data) is a rule on Prometheus too; a
	// query on a data source not known to be Prometheus (one deleted, or of
	// no type) isn't one.
	if len(loki) > 0 && len(prom) == 0 {
		for _, d := range list(rm["data"]) {
			dm, _ := d.(map[string]any)
			uid := str(dm["datasourceUid"])
			if k := kindOf(dm, kinds); uid != "__expr__" && !replayed[uid] && isPromQL(k, promQL) {
				replayed[uid] = true
				if g.kinds == nil {
					g.kinds = map[string]string{}
				}
				if k != "" {
					g.kinds[uid] = k
				}
				prom = append(prom, uid)
			}
		}
	}
	// The rule's own history is Prometheus when any of its queries is PromQL,
	// and a Loki only when every one is LogQL: the Loki of the first query
	// by refId. The Loki queries of a rule that has both, and those of each
	// other Loki the condition reads, are asked of their Loki, beside (Aside).
	if len(loki) > 0 {
		if len(prom) == 0 {
			var first string
			for _, d := range list(rm["data"]) {
				dm, _ := d.(map[string]any)
				if ref, uid := str(dm["refId"]), str(dm["datasourceUid"]); slices.Contains(loki, uid) && (first == "" || ref < first) {
					first, g.Logs = ref, uid
				}
			}
		} else {
			g.Together = true
		}
		if len(loki) > 1 {
			g.Lokis = slices.Sorted(slices.Values(loki))
		}
	}
	for _, d := range list(rm["data"]) {
		dm, _ := d.(map[string]any)
		model, _ := dm["model"].(map[string]any)
		ref := str(dm["refId"])
		if str(dm["datasourceUid"]) == "__expr__" {
			if !tainted[ref] {
				exprs[ref] = model
			}
			continue
		}
		uid := str(dm["datasourceUid"])
		if !replayed[uid] {
			if len(searched) == 0 && kindOf(dm, kinds) == KindLoki && g.asideLoki(ref, uid, dm, model) {
				if g.kinds == nil {
					g.kinds = map[string]string{}
				}
				g.kinds[uid] = KindLoki
				continue
			}
			if g.Other == nil {
				g.Other = map[string]string{}
			}
			g.Other[ref] = uid
			continue
		}
		if kind, ok := searched[uid]; ok {
			sq, err := searchQuery(ref, kind, uid, dm, model)
			if err != nil {
				return nil, err
			}
			sq.Batched = kind == KindElasticsearch && search.batched
			g.Searched[ref] = sq
			// Its window is in the search itself: nothing is shifted.
			queries[ref] = dataQuery{window: sq.From - sq.To}
			g.Data[ref] = Source{Present: ref, UID: uid}
			continue
		}
		q := dataQuery{expr: strings.TrimSpace(str(model["expr"]))}
		isLoki := slices.Contains(loki, uid)
		if q.expr == "" && isLoki {
			return nil, fmt.Errorf("query %s has no LogQL expr", ref)
		}
		if q.expr == "" {
			return nil, fmt.Errorf("query %s has no PromQL expr", ref)
		}
		var from, to float64
		if rt, ok := dm["relativeTimeRange"].(map[string]any); ok {
			from, _ = toFloat(rt["from"])
			to, _ = toFloat(rt["to"])
			if from < 0 || to < 0 || from > 1e9 || to > from {
				return nil, fmt.Errorf("query %s: relativeTimeRange from %v to %v", ref, rt["from"], rt["to"])
			}
			q.to = time.Duration(to) * time.Second
			if !truthy(model["instant"]) && !isLoki {
				q.window = time.Duration(from-to) * time.Second
			}
		}
		if isLoki {
			if q, err := lokiQuery(ref, q, dm, model, time.Duration(from-to)*time.Second); err != nil {
				return nil, err
			} else {
				queries[ref] = q
				g.Queries[ref] = q.expr
				g.Shift[ref] = q.to
				g.Data[ref] = Source{Present: ref, UID: uid}
				g.reads[ref] = read{query: ref, window: q.window, res: q.res}
				if g.Together || uid != g.Logs {
					g.aside(ref, uid)
				}
			}
			continue
		}
		scrape := grafanaScrape
		if d := ds[uid]; d > 0 {
			scrape = d
		}
		if usesScrape(q.expr, model) {
			if g.scraped == nil {
				g.scraped = DataSources{}
			}
			g.scraped[uid] = scrape
		}
		if _, err := intervalFactorOf(model); err != nil {
			return nil, fmt.Errorf("query %s: %w", ref, err)
		}
		q.res = resolutionOf(model, time.Duration(from-to)*time.Second, scrape)
		if q.res <= 0 {
			f, _ := intervalFactorOf(model)
			return nil, fmt.Errorf("query %s's step times its intervalFactor %d overflows a duration: Grafana's step wraps and Prometheus refuses the query, so Grafana's query fails and it isn't replayed", ref, f)
		}
		q.offset, q.offsetErr = utcOffsetOf(model)
		// Prometheus answers 11,000 steps a range at most
		// (web/api/v1/api.go:1102 and :1229, v3.16.0: `end.Sub(start)/step >
		// 11000`, a floor of two durations). Grafana asks it a range whose
		// ends are both rounded down to the step (AlignTimeRange,
		// grafana-prometheus-datasource v13.3.2, pkg/promlib/models/query.go
		// :325-326 and :510-514), so the range spans a whole number of
		// steps, ceil(window/step) at the evaluations (T, whole multiples
		// of Grafana's base interval) where (T - to + utcOffsetSec) mod step
		// is under the window mod step, and floor(window/step) at the others
		// (promReachesCeil). A window past 11,000 steps by its floor fails
		// at every evaluation, one past it by its ceiling at those. Grafana's
		// step for a window, rounded (gtime.RoundInterval), can be one too
		// fine. Grafana runs a range query whenever range is set or instant
		// isn't (promlib models/query.go:271-273), and a query with both set
		// runs both and fails when either does, so the range window is held
		// to the bound even where the replay asks the instant answer.
		if span := time.Duration(from-to) * time.Second; span > 0 && (truthy(model["range"]) || !truthy(model["instant"])) {
			lead := fmt.Sprintf("query %s asks Prometheus for a point every", ref)
			if truthy(model["instant"]) {
				lead = fmt.Sprintf("query %s is an instant and a range query both, which Grafana runs both of and fails when either fails, and its range query asks Prometheus for a point every", ref)
			}
			least, most := promSteps(span, q.res)
			switch {
			case least > promMaxPoints:
				return nil, fmt.Errorf("%s %s over %s, %d points, where Prometheus gives 11,000 at most: Grafana's query fails, so it isn't replayed", lead, q.res, span, least)
			case most > promMaxPoints && promReachesCeil(span, q.res, q.to, q.offset):
				return nil, fmt.Errorf("%s %s over %s, between %d and %d points, where Prometheus gives 11,000 at most: Grafana's query fails where its range, aligned to the step, spans 11,001 steps, which it does at some evaluations, so it isn't replayed", lead, q.res, span, least, most)
			}
		}
		q.expr = macros(q.expr, model, q.res, time.Duration(from-to)*time.Second, scrape)
		queries[ref] = q
		g.Queries[ref] = q.expr
		g.Shift[ref] = q.to
		g.Data[ref] = Source{Present: ref, UID: str(dm["datasourceUid"])}
		g.reads[ref] = read{query: ref, window: q.window, res: q.res, both: truthy(model["instant"]) && truthy(model["range"])}
		// Prometheus answers a range at every step a sample is within its
		// lookback of, so Grafana's frame has a point every step, however
		// seldom the series was scraped, and estimateBinaryMemory counts
		// them (seriesLen): the range's ends rounded down to the step, both
		// in, so a range spanning ceil(window/step) steps holds one point
		// more than that.
		if q.window > 0 && q.res > 0 {
			_, most := promSteps(q.window, q.res)
			g.Points[ref] = int(most) + 1
		}
	}
	// A data source query that returns nothing is told by what is asked
	// of it over its window: a reduce folded in, or a classic condition's
	// count, rather than its value at the evaluation alone.
	present := func(in, ref string) {
		if d := g.Data[in]; d.Present == in && queries[in].window > 0 {
			d.Present = ref
			g.Data[in] = d
		}
	}
	for _, ref := range slices.Sorted(maps.Keys(exprs)) {
		m := exprs[ref]
		in := strings.TrimPrefix(strings.Trim(str(m["expression"]), "${}"), "$")
		switch typ := str(m["type"]); typ {
		case "reduce":
			fn, ok := reducers[str(m["reducer"])]
			if !ok {
				return nil, fmt.Errorf("reducer %q", str(m["reducer"]))
			}
			set, _ := m["settings"].(map[string]any)
			q, ok := queries[in]
			if !ok {
				rd := &Reduce{Input: in, Fn: str(m["reducer"]), Mode: str(set["mode"])}
				if rd.Mode == "replaceNN" {
					rd.Replace, _ = jsonNumber(set["replaceWithValue"])
				}
				g.Steps[ref] = Step{Reduce: rd}
				continue
			}
			if _, ok := g.Searched[in]; ok {
				// The replay reduces each evaluation's own answer.
				ask := Ask{Fn: str(m["reducer"]), Searched: true, Of: in, Window: q.window, Mode: str(set["mode"])}
				if ask.Mode == "replaceNN" {
					ask.Replace, _ = jsonNumber(set["replaceWithValue"])
				}
				g.Asks[ref] = ask
				present(in, ref)
				continue
			}
			if q.window > 0 && g.LokiOf(in) && q.res < LokiLeastStep {
				return nil, fmt.Errorf("query %s asks Loki for a point every %s: a replay asks no finer than every %s (86,400 points a series a day), so it isn't replayed", in, q.res, LokiLeastStep)
			}
			if q.window > 0 && g.LokiOf(in) {
				// LogQL has no subqueries: the replay reduces the window's
				// points itself.
				ask := Ask{Fn: str(m["reducer"]), Expr: q.expr, Window: q.window, Res: q.res, Logs: true, Mode: str(set["mode"])}
				if ask.Mode == "replaceNN" {
					ask.Replace, _ = jsonNumber(set["replaceWithValue"])
				}
				g.Asks[ref] = ask
				g.Shift[ref] = q.to
				g.asideLike(ref, in)
				present(in, ref)
				if ask.Mode != "replaceNN" {
					g.reads[ref] = read{query: in, fn: str(m["reducer"]), window: q.window}
				}
				continue
			}
			// One that puts a number in place of NaN can fire on none.
			if str(set["mode"]) != "replaceNN" {
				g.reads[ref] = read{query: in, fn: str(m["reducer"]), window: q.window}
			}
			if q.window > 0 {
				a := Ask{Fn: fn, Expr: q.expr, Window: q.window, Res: q.res, Counts: fn == "count_over_time" || fn == "sum_over_time" || fn == "quantile_over_time",
					Weighs: fn == "avg_over_time", Direct: true, Mode: str(set["mode"])}
				if a.Mode == "replaceNN" {
					a.Replace, _ = jsonNumber(set["replaceWithValue"])
				}
				if fn == "last_over_time" {
					a.Fn = "last"
				}
				// A subquery's points are on multiples of its step since
				// the epoch; Grafana's, on its step's grid less the query's
				// utcOffsetSec (AlignTimeRange). Where the step doesn't
				// divide the offset they differ: the reduce is worked out on
				// the points, as a reduce over math is (pairedSources), and
				// is a subquery where that can't be (Folded).
				if q.offsetErr == "" && q.offset%q.res != 0 && q.res >= time.Second {
					rd := &Reduce{Input: in, Fn: str(m["reducer"]), Mode: str(set["mode"]),
						Folded: &Folded{Ask: a, Query: a.PromQL(0), Shift: q.to, In: in}}
					if rd.Mode == "replaceNN" {
						rd.Replace, _ = jsonNumber(set["replaceWithValue"])
					}
					g.Steps[ref] = Step{Reduce: rd}
					continue
				}
				g.Asks[ref] = a
				g.Queries[ref] = a.PromQL(0)
			} else {
				g.Queries[ref] = q.expr
			}
			g.Shift[ref] = q.to
			g.asideLike(ref, in)
			present(in, ref)
		case "threshold":
			conds := list(m["conditions"])
			if len(conds) != 1 {
				return nil, fmt.Errorf("threshold %s with %d conditions", ref, len(conds))
			}
			cm, _ := conds[0].(map[string]any)
			ev, _ := cm["evaluator"].(map[string]any)
			t, err := readThreshold(ref, in, ev)
			if err != nil {
				return nil, err
			}
			// A null unloadEvaluator is none (pkg/expr, threshold.go).
			if u, has := cm["unloadEvaluator"]; has && u != nil {
				um, _ := u.(map[string]any)
				if t.Unload, err = readThreshold(ref+"'s unloadEvaluator", in, um); err != nil {
					return nil, err
				}
				// pkg/services/ngalert/eval/eval.go: a hysteresis command
				// is allowed as the rule's condition alone, and every
				// evaluation of any other fails.
				if ref != g.Cond {
					return nil, fmt.Errorf("threshold %s has an unloadEvaluator and isn't the rule's condition (%s): Grafana fails every evaluation of such a rule with \"recovery threshold '%s' is only allowed to be the alert condition\", and errors aren't replayed", ref, g.Cond, ref)
				}
			}
			g.Steps[ref] = Step{Threshold: t}
		case "math":
			e, err := sse.ParseMath(str(m["expression"]))
			if err != nil {
				return nil, err
			}
			g.Steps[ref] = Step{Math: e}
		case "classic_conditions":
			c, err := classic(ref, m, queries, g)
			if err != nil {
				return nil, err
			}
			for _, cd := range c.Conds {
				present(cd.Query, cd.Present)
			}
			g.Steps[ref] = Step{Classic: c}
		case "":
			return nil, fmt.Errorf("expression %s has no type", ref)
		default:
			return nil, fmt.Errorf("%s expressions", typ)
		}
	}
	if err := g.searchReads(); err != nil {
		return nil, err
	}
	known := func(ref string) bool {
		_, q := g.Expr(ref, 0)
		_, s := g.Steps[ref]
		return q || s
	}
	if !known(g.Cond) {
		return nil, fmt.Errorf("condition %q is not one of the rule's queries", g.Cond)
	}
	for ref, st := range g.Steps {
		for _, u := range st.Uses() {
			if !known(u) {
				return nil, fmt.Errorf("%s refers to %q, which the rule doesn't have", ref, u)
			}
		}
	}
	// A step that comes back to itself, through others or not, could never
	// be worked out: the replay would recurse until the stack ran out.
	state := map[string]int{} // 1 while its inputs are walked, 2 after
	var visit func(ref string) error
	visit = func(ref string) error {
		switch state[ref] {
		case 1:
			return fmt.Errorf("%s refers back to itself", ref)
		case 2:
			return nil
		}
		state[ref] = 1
		for _, u := range g.Steps[ref].Uses() {
			if err := visit(u); err != nil {
				return err
			}
		}
		state[ref] = 2
		return nil
	}
	for _, ref := range slices.Sorted(maps.Keys(g.Steps)) {
		if err := visit(ref); err != nil {
			return nil, err
		}
	}
	// A reduce over an expression reduces over the widest range query
	// beneath it, down to a reduce or an instant query, whose output is a
	// number: a reduce over numbers has no window, and passes each through.
	for _, ref := range slices.Sorted(maps.Keys(g.Steps)) {
		st := g.Steps[ref]
		if st.Reduce == nil {
			continue
		}
		paired, oneKind, err := g.pairedSources(ref, st.Reduce, queries)
		if err != nil {
			return nil, err
		}
		st.Reduce.Paired, st.Reduce.OneKind = paired, oneKind && len(paired) > 0
		if len(paired) == 0 && st.Reduce.Folded != nil {
			// Not one to work out on points after all: a subquery.
			g.fold(ref, st.Reduce.Folded)
			continue
		}
		seen := map[string]bool{}
		var walk func(string)
		walk = func(r string) {
			if seen[r] {
				return
			}
			seen[r] = true
			if q, ok := queries[r]; ok {
				st.Reduce.Window = max(st.Reduce.Window, q.window)
			}
			// A reduce, or classic conditions, gives numbers: what is under
			// it is not its window (Grafana passes a number through a
			// reduce), and an instant query's value is one too.
			if s, ok := g.Steps[r]; ok && s.Reduce == nil && s.Classic == nil {
				for _, u := range s.Uses() {
					walk(u)
				}
			}
		}
		walk(st.Reduce.Input)
	}
	// A condition that is still a time series isn't alertable: Grafana's
	// evaluation errors.
	if ref, ok := g.seriesCondition(queries); ok {
		return nil, fmt.Errorf("its condition %s comes to query %s's time series, which Grafana can't alert on: its evaluation errors with \"looks like time series data, only reduced data can be alerted on\" whenever its queries return something (a reduce, or a classic condition, makes the series one number), and errors aren't replayed", g.Cond, ref)
	}
	return g, nil
}

// LokiOf reports whether a ref of the rule's queries (or the asks made of
// one) is LogQL, asked of a Loki: wherever the rule was asked, not only
// of a rule written wholly in LogQL (Logs).
func (g *Graph) LokiOf(ref string) bool {
	return g != nil && (g.Logs != "" || g.Aside[ref] != "")
}

// aside notes ref is asked of the Loki uid, beside the rule's own history.
func (g *Graph) aside(ref, uid string) {
	if g.Aside == nil {
		g.Aside = map[string]string{}
	}
	g.Aside[ref] = uid
}

// asideLike notes ref, an ask made of the query in, is asked of in's Loki,
// where that isn't the rule's own history's: Prometheus, or another Loki.
func (g *Graph) asideLike(ref, in string) {
	if g.Aside[in] != "" {
		g.aside(ref, g.Aside[in])
	}
}

// pairedSources lists the range queries a reduce over math or a threshold
// reads, for it to be worked out on their points, each at its own step
// (docs/design/loki.md): when they are of both Prometheus and Loki, which
// Grafana pairs by time; and when they are of one kind, where the reduce
// is of Grafana's points as it is, not of the replay's steps (oneKind).
// Nil for a reduce over none. For two kinds it refuses what a replay
// doesn't pair: a step under a second, and an offset Grafana fails the
// query on. For one kind such a reduce has the replay's steps to be worked
// out on, as before: nil, not refused. Every mode is worked out, dropNN's
// too: a series it empties is a result of none (sse.None), as Grafana's.
func (g *Graph) pairedSources(reduce string, rd *Reduce, queries map[string]dataQuery) (out []PairedSource, oneKind bool, err error) {
	var loki, prom []string
	seen := map[string]bool{}
	var walk func(string)
	walk = func(r string) {
		if seen[r] {
			return
		}
		seen[r] = true
		if q, ok := queries[r]; ok {
			switch {
			case q.window == 0:
			case g.LokiOf(r):
				loki = append(loki, r)
			default:
				prom = append(prom, r)
			}
			return
		}
		if st, ok := g.Steps[r]; ok && (st.Math != nil || st.Threshold != nil) {
			for _, u := range st.Uses() {
				walk(u)
			}
		}
	}
	walk(rd.Input)
	if len(loki) == 0 && len(prom) == 0 {
		return nil, false, nil
	}
	oneKind = len(loki) == 0 || len(prom) == 0
	slices.Sort(loki)
	slices.Sort(prom)
	both := fmt.Sprintf("reduce %s is over range queries of Prometheus (%s) and Loki (%s) together", reduce, strings.Join(prom, ", "), strings.Join(loki, ", "))
	for _, refs := range [][]string{prom, loki} {
		for _, ref := range refs {
			q := queries[ref]
			isLoki := g.LokiOf(ref)
			if q.res < time.Second {
				if oneKind {
					return nil, true, nil
				}
				kind := "Prometheus"
				if isLoki {
					kind = "Loki"
				}
				return nil, false, fmt.Errorf("%s: query %s asks %s for a point every %s, and a replay pairs no finer than every %s (86,400 points a series a day): Grafana's pairs at that step aren't replayed", both, ref, kind, q.res, time.Second)
			}
			if !isLoki && q.offsetErr != "" {
				if oneKind {
					return nil, true, nil
				}
				return nil, false, fmt.Errorf("%s: query %s: %s, so Grafana's query fails and isn't replayed", both, ref, q.offsetErr)
			}
			src := PairedSource{Ref: ref, UID: g.Data[ref].UID, Loki: isLoki, Step: q.res, Window: q.window, End: q.to}
			if !isLoki {
				src.Offset = q.offset
			}
			out = append(out, src)
		}
	}
	slices.SortFunc(out, func(a, b PairedSource) int { return strings.Compare(a.Ref, b.Ref) })
	return out, oneKind, nil
}

// fold puts a reduce straight over a Prometheus range query back as a
// subquery of it: what it is on the replay's steps.
func (g *Graph) fold(ref string, f *Folded) {
	delete(g.Steps, ref)
	g.Asks[ref] = f.Ask
	g.Queries[ref] = f.Query
	g.Shift[ref] = f.Shift
	if d := g.Data[f.In]; d.Present == f.In {
		d.Present = ref
		g.Data[f.In] = d
	}
}

// OnSteps is g with the reduces over one kind's range queries that are
// worked out on Grafana's points (Reduce.OneKind) worked out on the replay's
// steps instead, as they were before 0.76: a reduce straight over a
// Prometheus range query a subquery again, one over math or a threshold
// at each step. A reduce over both kinds has no steps to be worked out on,
// and stays. A mean asked of the server (Ask.Weighs) stays at Grafana's
// step: what the points passed is the reduce's, not the mean's ask (see
// AtTheScrape for the option that moves it). g itself when it has none of
// these.
func (g *Graph) OnSteps() *Graph {
	if g == nil {
		return nil
	}
	has := false
	for _, st := range g.Steps {
		has = has || st.Reduce != nil && st.Reduce.OneKind
	}
	if !has {
		return g
	}
	c := *g
	c.Steps, c.Asks, c.Queries, c.Shift, c.Data = maps.Clone(g.Steps), maps.Clone(g.Asks), maps.Clone(g.Queries), maps.Clone(g.Shift), maps.Clone(g.Data)
	for _, ref := range slices.Sorted(maps.Keys(g.Steps)) {
		rd := g.Steps[ref].Reduce
		switch {
		case rd == nil || !rd.OneKind:
		case rd.Folded != nil:
			// What it falls back to is a subquery, asked at Grafana's step
			// for a mean as it is for the rest.
			c.fold(ref, rd.Folded)
		default:
			n := *rd
			n.Paired, n.OneKind = nil, false
			c.Steps[ref] = Step{Reduce: &n}
		}
	}
	return &c
}

// AtTheScrape is g with a mean asked of the server (Ask.Weighs: a classic
// condition's avg, a reduce's mean straight over a Prometheus range query,
// and the Folded ask such a reduce falls back to) asked at the scrape
// interval, as before 0.76: --grafana-points=false. It leaves where a
// reduce is worked out (OnSteps) alone, and a median at Grafana's step: at
// the scrape its even counts are averaged, which isn't Grafana's at any
// scrape. The text in Queries is the same either way (PromQL(0) asks at the
// step), so only the asks change. g itself when it has no mean.
func (g *Graph) AtTheScrape() *Graph {
	if g == nil {
		return nil
	}
	has := false
	for _, a := range g.Asks {
		has = has || a.Weighs
	}
	for _, st := range g.Steps {
		has = has || st.Reduce != nil && st.Reduce.Folded != nil && st.Reduce.Folded.Ask.Weighs
	}
	if !has {
		return g
	}
	c := *g
	c.Steps, c.Asks = maps.Clone(g.Steps), maps.Clone(g.Asks)
	for ref, a := range g.Asks {
		a.Weighs = false
		c.Asks[ref] = a
	}
	for ref, st := range g.Steps {
		if rd := st.Reduce; rd != nil && rd.Folded != nil && rd.Folded.Ask.Weighs {
			n, f := *rd, *rd.Folded
			f.Ask.Weighs = false
			n.Folded = &f
			c.Steps[ref] = Step{Reduce: &n}
		}
	}
	return &c
}

// seriesCondition reports whether the rule's condition comes to a time
// series, as Grafana's does (pkg/services/ngalert/eval, evaluateExecutionResult:
// a condition frame with a time field is an error), and the ref of the range
// query it comes from. A range query's result is a series (Prometheus's
// instant queries are numbers, Loki's too, measured); a threshold or math
// over one is a series still (pkg/expr, threshold.go and mathexp: each
// point); a reduce or classic conditions give numbers, and so does a math
// of numbers. A query with no window is an instant one.
func (g *Graph) seriesCondition(queries map[string]dataQuery) (string, bool) {
	seen := map[string]bool{}
	var walk func(ref string) (string, bool)
	walk = func(ref string) (string, bool) {
		if seen[ref] {
			return "", false
		}
		seen[ref] = true
		if q, ok := queries[ref]; ok {
			return ref, q.window > 0
		}
		st, ok := g.Steps[ref]
		if !ok || st.Reduce != nil || st.Classic != nil {
			return "", false
		}
		for _, u := range st.Uses() {
			if from, series := walk(u); series {
				return from, true
			}
		}
		return "", false
	}
	return walk(g.Cond)
}

// asideLoki reads a query on a Loki data source the condition doesn't
// read, as a Loki query beside it (Aside), asked as Grafana's Loki data
// source asks it; false when it can't be, and it is left as a query on
// another data source (Other): a log query, which returns lines; one Grafana
// can't run; a reduce's step finer than a replay asks.
func (g *Graph) asideLoki(ref, uid string, dm, model map[string]any) bool {
	expr := strings.TrimSpace(str(model["expr"]))
	if expr == "" || !ValidUID(uid) {
		return false
	}
	var from, to float64
	if rt, ok := dm["relativeTimeRange"].(map[string]any); ok {
		from, _ = toFloat(rt["from"])
		to, _ = toFloat(rt["to"])
		if from < 0 || to < 0 || from > 1e9 || to > from {
			return false
		}
	}
	q, err := lokiQuery(ref, dataQuery{expr: expr, to: time.Duration(to) * time.Second}, dm, model, time.Duration(from-to)*time.Second)
	if err != nil {
		return false
	}
	if q.window > 0 && q.res < LokiLeastStep {
		return false
	}
	if g.Aside == nil {
		g.Aside = map[string]string{}
	}
	g.Queries[ref] = q.expr
	g.Shift[ref] = q.to
	g.Aside[ref] = uid
	g.Data[ref] = Source{Present: ref, UID: uid}
	if q.window > 0 {
		// It returned something when it has a point in its window.
		in := ref + "\x00aside"
		g.Asks[in] = Ask{Fn: ClassicPresent, Expr: q.expr, Window: q.window, Res: q.res, Logs: true, Classic: true}
		g.Shift[in] = q.to
		g.Aside[in] = uid
		g.Data[ref] = Source{Present: in, UID: uid}
	}
	return true
}

// ValidUID reports whether a data source's uid is one Grafana makes, as it
// goes into the data source proxy's path.
func ValidUID(uid string) bool {
	if uid == "" || len(uid) > 40 {
		return false
	}
	return strings.Trim(uid, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") == ""
}

// AsideUIDs are the Loki data sources the rule's queries beside its
// condition are asked of, by uid.
func (g *Graph) AsideUIDs() []string {
	if g == nil {
		return nil
	}
	return slices.Compact(slices.Sorted(maps.Values(g.Aside)))
}

// LokiUID reports whether the data source uid is a Loki one of the rule's
// queries are asked of: the condition's, or one a query beside it is on.
func (g *Graph) LokiUID(uid string) bool {
	if g == nil {
		return false
	}
	return g.Logs != "" && uid == g.Logs || slices.Contains(g.AsideUIDs(), uid)
}

// AsOther is g with its Loki queries beside the condition (Aside) left as
// queries on another data source (Other), which aren't asked: for a rule
// with no way to the Loki they are on.
func (g *Graph) AsOther() *Graph {
	if g == nil || len(g.Aside) == 0 {
		return g
	}
	c := *g
	c.Queries, c.Asks, c.Shift, c.Data = maps.Clone(g.Queries), maps.Clone(g.Asks), maps.Clone(g.Shift), maps.Clone(g.Data)
	c.Other = maps.Clone(g.Other)
	if c.Other == nil {
		c.Other = map[string]string{}
	}
	for ref, uid := range g.Aside {
		delete(c.Queries, ref)
		delete(c.Asks, ref)
		delete(c.Shift, ref)
		if _, isData := g.Data[ref]; isData {
			delete(c.Data, ref)
			c.Other[ref] = uid
		}
	}
	c.Aside = nil
	return &c
}

// Duration is d as Lapilli writes it into a rule: 2h, 15m or 90s.
func Duration(d time.Duration) string { return promDuration(d) }

func promDuration(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return fmt.Sprintf("%ds", d/time.Second)
}

// promRange writes a subquery's range or resolution as PromQL takes it: 10m,
// 1h, 5m500ms.
func promRange(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	var b strings.Builder
	for _, u := range []struct {
		d    time.Duration
		name string
	}{{time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}, {time.Millisecond, "ms"}} {
		if n := d / u.d; n > 0 {
			fmt.Fprintf(&b, "%d%s", n, u.name)
			d -= n * u.d
		}
	}
	if b.Len() == 0 {
		return "1ms"
	}
	return b.String()
}

// duration reads a "for" value: Prometheus durations such as 5m or 1h30m,
// or a number of seconds.
func duration(v any) (time.Duration, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case int:
		if x < 0 || x > int(never/time.Second) {
			return 0, fmt.Errorf("duration %d out of range", x)
		}
		return time.Duration(x) * time.Second, nil
	case string:
		if x == "" || x == "0" {
			return 0, nil
		}
		if d, err := time.ParseDuration(x); err == nil {
			if d < 0 || d > never {
				return 0, fmt.Errorf("duration %q out of range", x)
			}
			return d, nil
		}
		// As Prometheus writes one (model.ParseDuration): years, weeks,
		// days, hours, minutes, seconds and milliseconds, in that order,
		// 1w or 1d12h, as PromQL writes a range (readRange).
		if d, ok := readRange(x); ok {
			if d > never {
				return 0, fmt.Errorf("duration %q out of range", x)
			}
			return d, nil
		}
		return 0, fmt.Errorf("unreadable duration %q", x)
	}
	return 0, fmt.Errorf("unreadable duration %v", v)
}

// NotifySettings are the notification settings of a Grafana rule that names
// its own contact point, other than the contact point (Rule.Receiver). A
// list left out is empty and a timing left out (or one that can't be read) is
// nil, which is the root policy's; a timing of 0s is zero.
type NotifySettings struct {
	GroupBy                                  []string
	GroupWait, GroupInterval, RepeatInterval *time.Duration
	MuteTimeIntervals, ActiveTimeIntervals   []string
}

// notifySettings reads a rule's notification_settings; nil when it names no
// contact point. A timing that can't be read is left out, as Grafana
// refuses such a rule and the policies' timings are the nearest.
func notifySettings(ns map[string]any) *NotifySettings {
	if str(ns["receiver"]) == "" {
		return nil
	}
	names := func(v any) []string {
		var out []string
		for _, x := range list(v) {
			if s := str(x); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	d := func(v any) *time.Duration {
		if v == nil {
			return nil
		}
		out, err := duration(v)
		if err != nil {
			return nil
		}
		return &out
	}
	return &NotifySettings{GroupBy: names(ns["group_by"]), GroupWait: d(ns["group_wait"]), GroupInterval: d(ns["group_interval"]),
		RepeatInterval: d(ns["repeat_interval"]), MuteTimeIntervals: names(ns["mute_time_intervals"]), ActiveTimeIntervals: names(ns["active_time_intervals"])}
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func labels(v any) map[string]string {
	m, _ := v.(map[string]any)
	out := map[string]string{}
	for k, x := range m {
		out[k] = str(x)
	}
	return out
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func truthy(v any) bool {
	b, _ := v.(bool)
	return b
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
