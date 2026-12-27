package rules

// Datadog's metric monitors (docs/design/datadog.md): read from the API's
// JSON and from Terraform's datadog_monitor, their queries of the plain
// form only, parsed by a small grammar of their own and never as PromQL.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// CloudDatadog is a Datadog monitor's Rule.Cloud.
const CloudDatadog = "datadog"

// The bounds on a monitor, and on how many a document may hold.
const (
	maxMonitorQuery = 4 << 10
	maxScope        = 1 << 10
	maxMetricName   = 200
	maxByKeys       = 32
	MaxMonitors     = 100_000
	maxDelay        = 24 * time.Hour
)

// MonitorDefinition is a monitor as the API answers it, cut down to what
// monitorRule reads. The rest is left out: who made it and who may edit it
// are personal data, and its state, its downtimes and when it was changed
// change by themselves, which would make each read a new version of the
// rules.
func MonitorDefinition(doc map[string]any) map[string]any {
	out := only(doc, "id", "name", "type", "query", "message", "tags", "priority", "multi", "draft_status")
	o, _ := doc["options"].(map[string]any)
	kept := only(o, "variables", "notify_by", "require_full_window", "evaluation_delay", "new_group_delay",
		"new_host_delay", "notify_no_data", "no_data_timeframe", "on_missing_data", "timeout_h")
	if th, ok := o["thresholds"].(map[string]any); ok {
		kept["thresholds"] = only(th, "critical", "warning", "critical_recovery", "warning_recovery", "critical_query", "critical_recovery_query")
	}
	if s, ok := o["scheduling_options"].(map[string]any); ok {
		if s = only(s, "custom_schedule", "evaluation_window"); len(s) > 0 {
			kept["scheduling_options"] = s
		}
	}
	out["options"] = kept
	return out
}

// only is the keys of m, of those m has and that say something.
func only(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

// Monitor is a Datadog metric monitor as a replay reads it.
type Monitor struct {
	// Query is its query, parsed; zero when it couldn't be (the rule is
	// Unsupported then).
	Query MonitorQuery `json:"query"`
	// ID is the monitor's ID, what its history is tied by; 0 for one
	// planned in Terraform and not yet made.
	ID   int64  `json:"id,omitempty"`
	Type string `json:"type"`
	// Priority is 1 to 5, or 0 for none.
	Priority int `json:"priority,omitempty"`
	// Critical is required of a monitor replayed; Warning and the recovery
	// thresholds are nil when it has none.
	Critical         float64  `json:"critical"`
	Warning          *float64 `json:"warning,omitempty"`
	CriticalRecovery *float64 `json:"criticalRecovery,omitempty"`
	WarningRecovery  *float64 `json:"warningRecovery,omitempty"`
	// RequireFullWindow cancels an evaluation whose window isn't full.
	RequireFullWindow bool          `json:"requireFullWindow,omitempty"`
	EvaluationDelay   time.Duration `json:"evaluationDelay,omitempty"`
	// NewGroupDelay is how long a new group isn't evaluated; HostDelay is
	// the deprecated new_host_delay, applied to groups keyed by host
	// (approximated), when the monitor gives no new_group_delay.
	NewGroupDelay time.Duration `json:"newGroupDelay,omitempty"`
	HostDelay     time.Duration `json:"hostDelay,omitempty"`
	// NoData is how long a group with no points goes to No Data; 0 when it
	// never does (notify_no_data false).
	NoData time.Duration `json:"noData,omitempty"`
	// OnMissing is on_missing_data, what an evaluation with no point does to a
	// group: "resolve", "show_no_data" (that which notifies of it is alike
	// here), "default", which has a count's come to zero, or "" where the
	// monitor doesn't say, whose groups keep their last state, as
	// "default" has a gauge's. With default_zero() one that says nothing
	// of no data resolves.
	OnMissing string `json:"onMissing,omitempty"`
	// Timeout is how long without data before a firing group resolves
	// (timeout_h); 0 for never.
	Timeout time.Duration `json:"timeout,omitempty"`
	// NotifyBy are the keys, fewer than the query's, whose groups notify, or
	// "*" alone for the monitor as one (notify_by); none when each of the
	// query's groups does.
	NotifyBy []string `json:"notifyBy,omitempty"`
	// Composite is, of a composite monitor, what it is built of; nothing else
	// but its ID, Type and Priority is then set.
	Composite *Composite `json:"composite,omitempty"`
}

// MonitorQuery is time_aggr(window):space_aggr:metric{scope} [by {keys}]
// [.as_count()|.as_rate()] operator threshold.
type MonitorQuery struct {
	TimeAgg string        `json:"timeAgg"`
	Window  time.Duration `json:"window"`
	// Unit is the window's as written: m, h, d or w.
	Unit     string `json:"unit"`
	SpaceAgg string `json:"spaceAgg"`
	Metric   string `json:"metric"`
	// Scope is what was between the braces, kept as it is and sent to
	// Datadog as it is: never evaluated here.
	Scope     string   `json:"scope"`
	By        []string `json:"by,omitempty"`
	Op        string   `json:"op"`
	Threshold float64  `json:"threshold"`
	// Mod is as_count or as_rate, or "" for neither.
	Mod string `json:"mod,omitempty"`
	// Math is, of arithmetic or a metric with a .rollup(), how its metrics (Of)
	// come to one value; none for any other query of one metric. SpaceAgg,
	// Metric, Scope and Mod are then the first metric's, and By the keys of the
	// one grouped by the most.
	Math []MathStep `json:"math,omitempty"`
	Of   []Measured `json:"of,omitempty"`
	// Change is, of change() or pct_change(), what the window is compared with;
	// Math and Of are then set, of one metric alone too.
	Change *Change `json:"change,omitempty"`
	// Roll is the .rollup() of one of Metrics, and Ago how long before the
	// window it is read: a timeshift()'s, and a change's, whose metrics are read
	// twice.
	Roll *Rollup       `json:"roll,omitempty"`
	Ago  time.Duration `json:"-"`
	// Fill is the .fill() of one of Metrics.
	Fill *Fill `json:"-"`
	// Own says the metric is a distribution, and Over what its .as_rate() is
	// divided by, as Measured's do.
	Own  bool          `json:"-"`
	Over time.Duration `json:"-"`
}

// Change is a comparison with the same window so long before.
type Change struct {
	Ago time.Duration `json:"ago"`
	// Percent says it is a percentage of what it was, pct_change().
	Percent bool `json:"percent,omitempty"`
}

// Measured is one metric of a query's arithmetic.
type Measured struct {
	SpaceAgg string   `json:"spaceAgg"`
	Metric   string   `json:"metric"`
	Scope    string   `json:"scope"`
	By       []string `json:"by,omitempty"`
	Mod      string   `json:"mod,omitempty"`
	Roll     *Rollup  `json:"roll,omitempty"`
	Fill     *Fill    `json:"fill,omitempty"`
	// Ago is how long before it is read, by the timeshift() and such around it.
	Ago time.Duration `json:"ago,omitempty"`
	// Own says it is a distribution, whose groups have their own points alone:
	// Datadog fills none in for one, with a .fill(linear) either. Of a
	// percentile it is known from the query, and of any other metric once
	// Datadog says its type (OfKinds).
	Own bool `json:"-"`
	// Over is what Datadog divides its .as_rate() by, once its type is known.
	Over time.Duration `json:"-"`
}

// Fill is a metric's .fill(How, For): what a group has where others have a
// point and it has none, for so long after its own last. With none it is linear,
// for FillFor.
type Fill struct {
	How string        `json:"how"`
	For time.Duration `json:"for"`
}

// FillFor is how long after a group's own point Datadog fills in for it, where
// a .fill() doesn't say.
const FillFor = 5 * time.Minute

// Rollup is a metric's .rollup(How, Every): each source's points of each
// interval, on the clock, come to one.
type Rollup struct {
	How   string        `json:"how"`
	Every time.Duration `json:"every"`
	// Picked says the query has none, and Every is what Datadog picks for its
	// window: a group is filled in wherever any metric beside it has a point.
	Picked bool `json:"-"`
}

// Finest is the interval a gauge's points are read at before the window's
// aggregator, and what every interval asked is a multiple of: the finest
// Datadog keeps. At a shorter one it fills in between, and a sum doubles.
const Finest = 10 * time.Second

// Inner is the query without its window and threshold, rolled up by the
// window's own aggregator at every: what the history is asked. Datadog
// brings a group's sources together first, point by point, and only then
// aggregates the window, so the rollup is of the query as a whole, over its
// points at the finest interval: a plain .rollup(max, 60) would take each
// source's own maximum first, and two that peak in turn would come to more
// than the monitor ever saw. Datadog fills the intervals between a slower
// source's points, as its evaluation does: a sum counts them. Of arithmetic
// each metric is asked by itself (Metrics).
func (q MonitorQuery) Inner(every time.Duration) string {
	if q.Roll != nil {
		// Asked as the monitor does, each interval of it once.
		inner := q.first().query()
		if q.Unfilled() {
			inner = OwnPoints(inner)
		}
		return inner
	}
	if q.Unfilled() {
		return q.rolled(ownFill, q.TimeAgg, every)
	}
	return q.rolled("", q.TimeAgg, every)
}

// Unfilled reports whether a group has its own points alone: Datadog fills
// nothing in for .as_count() and .as_rate(), as it does for any other query,
// a count's among them. A .fill() says otherwise of either.
func (q MonitorQuery) Unfilled() bool {
	if len(q.Math) > 0 {
		return !slices.ContainsFunc(q.Of, func(m Measured) bool { return !m.unfilled() })
	}
	return q.first().unfilled()
}

func (m Measured) unfilled() bool {
	if m.Own {
		return true
	}
	if m.Fill == nil {
		return m.Mod != ""
	}
	// An account put no zeros in an average over a group's sources, whatever
	// the metric's type.
	return m.Fill.How == "null" || m.Fill.How == "zero" && m.SpaceAgg == "avg"
}

// Filled is how a group is filled in, and for how long after its own last point,
// of a query that isn't Unfilled.
func (q MonitorQuery) Filled() (how string, after time.Duration) {
	if q.Fill == nil {
		return "linear", FillFor
	}
	return q.Fill.How, q.Fill.For
}

// Zeroed reports whether default_zero() is in the query.
func (q MonitorQuery) Zeroed() bool {
	return slices.ContainsFunc(q.Math, func(s MathStep) bool { return s.Op == "zero" })
}

// Counted reports whether the query is evaluated as counts, .as_count(): of
// arithmetic with one of them in it, each metric's window is aggregated
// first, and the arithmetic is of what they come to.
func (q MonitorQuery) Counted() bool {
	if len(q.Math) > 0 {
		return slices.ContainsFunc(q.Of, func(m Measured) bool { return m.Mod == "as_count" })
	}
	return q.Mod == "as_count"
}

// OwnCounts is how many of the finest intervals each group had a point of its
// own in, by each: how often it reports.
func (q MonitorQuery) OwnCounts(each time.Duration) string {
	return q.rolled(ownFill, "count", each)
}

// ownFill has Datadog fill nothing in.
const ownFill = ".fill(null)"

// rolledFinest brings a group's sources together at the finest interval;
// countedFinest does counts'.
var (
	rolledFinest  = fmt.Sprintf(".rollup(avg, %d)", Finest/time.Second)
	countedFinest = fmt.Sprintf(".rollup(sum, %d)", Finest/time.Second)
)

func (q MonitorQuery) rolled(fill, agg string, every time.Duration) string {
	return fmt.Sprintf("rollup(%s, '%s', %d)", q.first().finest(fill), agg, every/time.Second)
}

// first is the query's metric, of one with no arithmetic.
func (q MonitorQuery) first() Measured {
	return Measured{SpaceAgg: q.SpaceAgg, Metric: q.Metric, Scope: q.Scope, By: q.By, Mod: q.Mod, Roll: q.Roll, Fill: q.Fill, Own: q.Own, Over: q.Over}
}

// finest is the metric at the finest interval, its group's sources brought
// together, filled in as fill says.
func (m Measured) finest(fill string) string {
	if m.Mod == "as_count" {
		return m.query() + fill + countedFinest
	}
	return m.query() + fill + rolledFinest
}

// OwnPoints is an Inner asked for each group's own points alone. Without it
// Datadog gives each group a value wherever any has a point, up to five
// minutes after its own last. A group's sources aren't brought together then,
// so it says where the points are, and not what they come to.
func OwnPoints(inner string) string {
	if strings.Contains(inner, rolledFinest+",") {
		return strings.Replace(inner, rolledFinest, ownFill+rolledFinest, 1)
	}
	i := strings.LastIndex(inner, ".rollup(") // the query's own
	return inner[:i] + ownFill + inner[i:]
}

// Within is, of a metric with a .rollup(), what an interval that isn't over is
// worked out of: what it would be of intervals of step, where each group has
// a point of its own. A group's sources are brought together at each of them, so
// one that reports between another's points has to be filled in there: level is
// the query that has it so, and "" where nothing is to be, as a sum adds up what
// there is, and so does a count.
func (q MonitorQuery) Within(step time.Duration) (own, level string) {
	q.Roll = &Rollup{How: q.Roll.How, Every: step}
	all := q.first().query()
	if how := q.Roll.How; q.Unfilled() || how == q.SpaceAgg || how == "sum" || how == "count" {
		return OwnPoints(all), ""
	}
	return OwnPoints(all), all
}

// Ungrouped is an Inner without its groups: one series where it had one
// each. A scope holds no brace, so its first is its end.
func Ungrouped(inner string) string {
	head, tail, ok := strings.Cut(inner, "} by {")
	if !ok {
		return inner
	}
	_, tail, _ = strings.Cut(tail, "}")
	return head + "}" + tail
}

// Notified are the tags the monitor's notifications name of a group's: those of
// notify_by, or all.
func (m *Monitor) Notified(group map[string]string) map[string]string {
	if len(m.NotifyBy) == 0 {
		return group
	}
	out := map[string]string{}
	for _, k := range m.NotifyBy {
		if v, ok := group[k]; ok {
			out[k] = v
		}
	}
	return out
}

// Frequency is how often Datadog evaluates a monitor of this window.
func (m *Monitor) Frequency() time.Duration {
	if m.Composite != nil {
		return CompositeEvery
	}
	switch w := m.Query.Window; {
	case w < 24*time.Hour:
		return time.Minute
	case w < 48*time.Hour:
		return 10 * time.Minute
	}
	return 30 * time.Minute
}

// Bucket is the bucket a full window is counted in, by how long the window is: one of
// 60 minutes is counted as one of an hour.
func (m *Monitor) Bucket() time.Duration {
	switch w := m.Query.Window; {
	case w >= 24*time.Hour:
		return time.Hour
	case w >= time.Hour:
		return 10 * time.Minute
	}
	return time.Minute
}

// Delay is how long before an evaluation its window ends, with metrics
// taken to arrive late late: the longer of the two, down to a whole number
// of Finest (rounded, when that changes it).
func (m *Monitor) Delay(late time.Duration) (delay time.Duration, rounded bool) {
	if c := m.Composite; c != nil {
		for _, r := range c.Of {
			d, round := r.Monitor.Delay(late)
			delay, rounded = max(delay, d), rounded || round
		}
		return delay, rounded
	}
	delay = max(m.EvaluationDelay, late)
	return delay / Finest * Finest, delay%Finest != 0
}

// baseStep is the interval the metric's points are asked at: fine when
// given, else a minute under a day's window and ten minutes from a day on. An
// average with nothing filled in is asked at the finest: its intervals don't
// hold as many points each, and are not to weigh alike.
func (m *Monitor) baseStep(fine time.Duration) time.Duration {
	switch {
	case m.Query.Unfilled() && m.Query.TimeAgg == "avg":
		return Finest
	case len(m.Query.Math) > 0 && !(m.Query.Counted() && m.Query.Unfilled()):
		// Worked out at each time there is a point.
		return Finest
	case fine > 0:
		return fine
	case m.Query.Window < 24*time.Hour:
		return time.Minute
	}
	return 10 * time.Minute
}

// Points is the interval the metric is asked at (I): baseStep, cut so that
// the window, the full window's buckets, the delay and how far a change looks
// back are whole numbers of it.
func (m *Monitor) Points(late, fine time.Duration) time.Duration {
	step := gcd(m.baseStep(fine), m.Query.Window)
	if m.RequireFullWindow {
		step = gcd(step, m.Bucket())
	}
	if delay, _ := m.Delay(late); delay > 0 {
		step = gcd(step, delay)
	}
	if c := m.Query.Change; c != nil {
		step = gcd(step, c.Ago)
	}
	for _, of := range m.Query.Of {
		if of.Ago > 0 {
			step = gcd(step, of.Ago)
		}
	}
	return max(step, Finest)
}

// HostDelayed reports whether the deprecated new_host_delay applies to the
// monitor's groups.
func (m *Monitor) HostDelayed() bool {
	if c := m.Composite; c != nil {
		return slices.ContainsFunc(c.Of, func(r Rule) bool { return r.Monitor.HostDelayed() })
	}
	return m.HostDelay > 0 && slices.Contains(m.Query.By, "host")
}

// Start is the threshold a firing starts at, and whether it is the warning
// one.
func (m *Monitor) Start() (v float64, warning bool) {
	if m.Warning != nil {
		return *m.Warning, true
	}
	return m.Critical, false
}

// Identity is what tells a monitor apart: its ID, or else the address it
// has in Terraform's plan.
func (r Rule) Identity() string {
	switch {
	case r.Monitor == nil:
		return ""
	case r.Monitor.ID != 0:
		return "datadog\x00" + strconv.FormatInt(r.Monitor.ID, 10)
	case r.Address != "":
		return "datadog\x00" + r.Address
	}
	return "datadog\x00name\x00" + r.AlertName()
}

// FiringLabels are the labels a monitor's firing carries of a group's tags:
// the severity its priority gives, the group's tags, then the monitor's own
// where the group's don't say, bounded as datadog.jq bounds them.
func (r Rule) FiringLabels(group map[string]string) map[string]string {
	out := map[string]string{}
	size := 0
	add := func(k, v string) {
		if MonitorLabel(out, &size, k, v) {
			out[k] = v
		}
	}
	if r.Monitor != nil && r.Monitor.Priority > 0 {
		add("severity", "P"+strconv.Itoa(r.Monitor.Priority))
	}
	for _, k := range slices.Sorted(maps.Keys(group)) {
		if k == "alarm_id" {
			continue // the recipe's own, the monitor's ID
		}
		add(k, group[k])
	}
	for _, k := range slices.Sorted(maps.Keys(r.Labels)) {
		add(k, r.Labels[k])
	}
	return out
}

type monitorsKey struct{}

// WithMonitors reads Datadog's monitors too, from a context: without it a
// file of them holds no rules, and Terraform's datadog_monitor resources
// are passed over, as before Lapilli read them.
func WithMonitors(ctx context.Context) context.Context {
	return context.WithValue(ctx, monitorsKey{}, true)
}

func readsMonitors(ctx context.Context) bool {
	on, _ := ctx.Value(monitorsKey{}).(bool)
	return on
}

// monitorsWithin refuses more monitors than a document may hold.
func monitorsWithin(rs []Rule) error {
	n := 0
	for i := range rs {
		if rs[i].Monitor != nil {
			n++
		}
	}
	if n > MaxMonitors {
		return fmt.Errorf("more than %d Datadog monitors", MaxMonitors)
	}
	return nil
}

// monitorTypes are the API's monitor types, and, for those not replayed,
// why.
var monitorTypes = map[string]string{
	"metric alert":              "",
	"query alert":               "",
	"composite":                 "",
	"slo alert":                 "an SLO alert is built on an SLO's budget, not on metric history",
	"service check":             otherEngine,
	"process alert":             otherEngine,
	"event alert":               otherEngine,
	"event-v2 alert":            otherEngine,
	"log alert":                 otherEngine,
	"trace-analytics alert":     otherEngine,
	"rum alert":                 otherEngine,
	"audit alert":               otherEngine,
	"ci-pipelines alert":        otherEngine,
	"ci-tests alert":            otherEngine,
	"error-tracking alert":      otherEngine,
	"database-monitoring alert": otherEngine,
	"network-performance alert": otherEngine,
	"network-path alert":        otherEngine,
	"synthetics alert":          otherEngine,
	"cost alert":                otherEngine,
	"data-quality alert":        otherEngine,
	"data-jobs alert":           otherEngine,
	"llm-observability alert":   otherEngine,
}

const otherEngine = "it queries another of Datadog's products, not metric history"

// IsMonitor reports whether a document is read as a monitor.
func IsMonitor(doc map[string]any) bool { return isMonitor(doc) }

// isMonitor reports whether a document is a monitor as the API answers it.
func isMonitor(doc map[string]any) bool {
	typ, _ := doc["type"].(string)
	_, known := monitorTypes[typ]
	q, _ := doc["query"].(string)
	_, named := doc["name"].(string)
	return known && q != "" && named && doc["kind"] == nil && doc["apiVersion"] == nil && doc["groups"] == nil
}

// monitorRule is a monitor, as the API writes one, as a rule. What isn't
// replayed says so in Unsupported; nothing is guessed.
func monitorRule(doc map[string]any, address string, unknown []string) Rule {
	options, _ := doc["options"].(map[string]any)
	m := &Monitor{Type: str(doc["type"])}
	var why []string
	refuse := func(format string, args ...any) {
		why = append(why, fmt.Sprintf(format, args...))
	}
	if id, ok := monitorInt(doc["id"]); ok && id > 0 {
		m.ID = id
	}
	name := monitorName(str(doc["name"]))
	if name == "" {
		switch {
		case m.ID != 0:
			name = "monitor " + strconv.FormatInt(m.ID, 10)
		case address != "":
			name = monitorName(address)
		default:
			name = "monitor"
		}
	}
	r := Rule{Name: name, Cloud: CloudDatadog, Address: address, Monitor: m}
	if v, ok := monitorInt(doc["priority"]); ok && v >= 1 && v <= 5 {
		m.Priority = int(v)
	}
	r.Labels = monitorLabels(m.Priority, list(doc["tags"]))
	message, _ := doc["message"].(string)
	r.Says = described(name, message)

	if t := monitorTypes[m.Type]; t != "" {
		refuse("%s", t)
	}
	if str(doc["draft_status"]) == "draft" {
		refuse("it is a draft, which doesn't notify")
	}
	for _, k := range unknown {
		refuse("Terraform's plan doesn't know its %s until it is applied", k)
	}
	query, _ := doc["query"].(string)
	if m.Type == "composite" {
		if !slices.Contains(unknown, "query") {
			c, err := parseComposite(query)
			if m.Composite = c; err != nil {
				refuse("%v", err)
			}
		}
		if o, _ := doc["options"].(map[string]any); o != nil {
			if h, set := o["timeout_h"]; set && h != nil && fmt.Sprint(h) != "0" {
				refuse("a composite's timeout_h isn't replayed")
			}
		}
		if m.Composite != nil && len(why) == 0 {
			m.Composite.whole = true
			refuse("%v", errNotLinked) // until LinkMonitors
		}
		r.Unsupported = strings.Join(why, "; ")
		r.Digest = m.digest()
		return r
	}
	q, err := parseMonitorQuery(query)
	switch {
	case monitorTypes[m.Type] != "" || slices.Contains(unknown, "query"):
		// Said already: its query is of another kind.
	case err != nil:
		refuse("%v", err)
	default:
		m.Query = q
	}
	if len(why) == 0 {
		monitorOptions(m, doc, options, refuse)
	}
	if len(why) > 0 {
		r.Unsupported = strings.Join(why, "; ")
	}
	r.Digest = m.digest()
	return r
}

// digest is a hash of everything of a monitor a replay reads, so that a
// rule edited is another (Key).
func (m *Monitor) digest() string {
	b, _ := json.Marshal(m)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// withMonitorStart is the rule with the threshold its firings start at set
// to v, its recovery threshold moved as far, which keeps the gap a person
// set; a critical one moves the query's number with it.
func (r Rule) withMonitorStart(v float64) Rule {
	m := *r.Monitor
	old, warning := m.Start()
	move := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		x := *p + (v - old)
		return &x
	}
	if warning {
		m.Warning, m.WarningRecovery = &v, move(m.WarningRecovery)
	} else {
		m.Critical, m.Query.Threshold, m.CriticalRecovery = v, v, move(m.CriticalRecovery)
	}
	r.Monitor = &m
	r.Digest = m.digest()
	return r
}

// monitorOptions reads the options step 1 reads, of a monitor whose query
// it parsed.
func monitorOptions(m *Monitor, doc, o map[string]any, refuse func(string, ...any)) {
	th, _ := o["thresholds"].(map[string]any)
	number := func(k string) *float64 {
		switch v := th[k]; v {
		case nil, "":
			return nil
		default:
			f, ok := toNumber(v)
			if !ok {
				refuse("its %s threshold isn't a number", k)
				return nil
			}
			return &f
		}
	}
	critical := number("critical")
	switch {
	case critical == nil:
		refuse("it has no critical threshold")
		return
	case *critical != m.Query.Threshold:
		refuse("its critical threshold %v isn't the query's %v, and Datadog doesn't document which wins", *critical, m.Query.Threshold)
		return
	}
	m.Critical = *critical
	m.Warning, m.CriticalRecovery, m.WarningRecovery = number("warning"), number("critical_recovery"), number("warning_recovery")
	for _, k := range []string{"critical_query", "critical_recovery_query"} {
		if v := th[k]; v != nil && v != "" {
			refuse("a threshold computed by a query (%s) isn't replayed", k)
		}
	}
	if (m.Query.Op == "==" || m.Query.Op == "!=") && (m.CriticalRecovery != nil || m.WarningRecovery != nil) {
		refuse("Datadog documents no recovery threshold for %s", m.Query.Op)
	}
	if l := list(o["variables"]); len(l) > 0 {
		refuse("a formula query (variables) isn't replayed")
	}
	sched, _ := o["scheduling_options"].(map[string]any)
	if sched == nil {
		sched = first(o["scheduling_options"])
	}
	for _, k := range []string{"custom_schedule", "evaluation_window"} {
		if v := sched[k]; !emptyValue(v) {
			refuse("scheduling_options.%s isn't replayed: it evaluates on a calendar", k)
		}
	}
	if by := list(o["notify_by"]); len(by) > 0 {
		keys := make([]string, len(by))
		for i, v := range by {
			keys[i] = str(v)
		}
		slices.Sort(keys)
		keys = slices.Compact(keys)
		all := len(keys) == 1 && keys[0] == "*"
		switch {
		case !all && slices.ContainsFunc(keys, func(k string) bool { return !slices.Contains(m.Query.By, k) }):
			refuse("notify_by has a key that isn't one the query is grouped by")
		case len(m.Query.By) == 0 || len(keys) == len(m.Query.By) && !all:
			// Every group notifies, or there is only one.
		case m.Query.Op == "==" || m.Query.Op == "!=":
			refuse("notify_by with %s isn't replayed: the value that stands for several groups isn't known", m.Query.Op)
		default:
			m.NotifyBy = keys
		}
	}
	if v, ok := doc["multi"].(bool); ok && v != (len(m.Query.By) > 0) {
		refuse("its multi field disagrees with its query")
	}

	flag := func(k string) bool { b, _ := o[k].(bool); return b }
	m.RequireFullWindow = flag("require_full_window")
	if m.RequireFullWindow && m.Query.Unit == "w" {
		refuse("Datadog doesn't document the buckets of a full window written in weeks")
	}
	// seconds reads an option of so many of unit, 0 to most.
	span := func(k string, unit, most time.Duration) (time.Duration, bool) {
		v := o[k]
		if v == nil || v == "" {
			return 0, false
		}
		n, ok := monitorInt(v)
		if !ok || n < 0 || n > int64(most/unit) {
			refuse("its %s isn't a number from 0 to %d", k, int64(most/unit))
			return 0, false
		}
		return time.Duration(n) * unit, true
	}
	m.EvaluationDelay, _ = span("evaluation_delay", time.Second, maxDelay)
	group, given := span("new_group_delay", time.Second, maxDelay)
	host, hostGiven := span("new_host_delay", time.Second, maxDelay)
	if len(m.Query.By) > 0 {
		if given {
			m.NewGroupDelay = group
		} else {
			// No delay but the deprecated one of hosts, 300 seconds: the
			// documented default of 60 didn't hold for monitors made through
			// the API without one, which alerted on a new group at once.
			if !hostGiven {
				host = 300 * time.Second
			}
			if slices.Contains(m.Query.By, "host") {
				m.HostDelay = host
			}
		}
	}
	timeframe, _ := span("no_data_timeframe", time.Minute, 30*24*time.Hour)
	if flag("notify_no_data") {
		if timeframe <= 0 {
			timeframe = 2 * m.Query.Window
		}
		m.NoData = timeframe
	}
	switch v := o["on_missing_data"]; v {
	case nil, "":
		if m.Query.Zeroed() && m.NoData == 0 {
			m.OnMissing = "resolve" // as an account had it
		}
	case "default", "resolve", "show_no_data":
		m.OnMissing = str(v)
	case "show_and_notify_no_data":
		m.OnMissing = "show_no_data"
	default:
		refuse("its on_missing_data isn't one Lapilli knows")
	}
	m.Timeout, _ = span("timeout_h", time.Hour, 24*time.Hour)
}

// emptyValue reports whether v is nothing: nil, an empty list, map or
// string.
func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// toNumber is a finite number, written as one or as a string, as
// Terraform writes thresholds.
func toNumber(v any) (float64, bool) {
	var f float64
	switch x := v.(type) {
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case uint64:
		f = float64(x)
	case float64:
		f = x
	case json.Number:
		n, err := x.Float64()
		if err != nil {
			return 0, false
		}
		f = n
	case string:
		if !monitorNumber.MatchString(x) {
			return 0, false
		}
		n, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return 0, false
		}
		f = n
	default:
		return 0, false
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}

// monitorInt is a whole number, written as one or as a string.
func monitorInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case uint64:
		return int64(x), x <= math.MaxInt64
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	}
	f, ok := toNumber(v)
	if !ok || f != math.Trunc(f) || math.Abs(f) >= 1<<53 {
		return 0, false
	}
	return int64(f), true
}

// monitorName is a monitor's name as datadog.jq takes it, so that a replay
// and its history name one rule alike: the characters that don't show taken
// out, and 512 at most.
func monitorName(s string) string {
	s = strings.Map(func(r rune) rune {
		if hidden := unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp); hidden {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
	n := 0
	for i := range s {
		if n == 512 {
			return s[:i]
		}
		n++
	}
	return s
}

// monitorLabels are the labels a monitor's firings carry besides its
// group's, as datadog.jq bounds them: severity from its priority, then each
// key:value tag, the first of each name.
func monitorLabels(priority int, tags []any) map[string]string {
	out := map[string]string{}
	size := 0
	add := func(k, v string) {
		if !MonitorLabel(out, &size, k, v) {
			return
		}
		out[k] = v
	}
	if priority > 0 {
		add("severity", "P"+strconv.Itoa(priority))
	}
	for _, t := range tags {
		s, _ := t.(string)
		if k, v, ok := strings.Cut(s, ":"); ok && k != "alarm_id" {
			add(k, v)
		}
	}
	return out
}

// MonitorLabel reports whether a label k=v may join labels, whose size so
// far is *size, which it then adds to: no name or value of nothing, no
// character that doesn't show, a name of 128 bytes and a value of 256 at
// most, 32 labels and 4 KB of them at most, the first of each name.
func MonitorLabel(labels map[string]string, size *int, k, v string) bool {
	if k == "" || v == "" || len(labels) >= 32 || len(k) > 128 || len(v) > 256 || !utf8.ValidString(k) || !utf8.ValidString(v) {
		return false
	}
	if _, ok := labels[k]; ok {
		return false
	}
	hidden := func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) }
	if strings.IndexFunc(k, hidden) >= 0 || strings.IndexFunc(v, hidden) >= 0 {
		return false
	}
	n := len(k) + len(v) + 6
	if *size+n > 4096 {
		return false
	}
	*size += n
	return true
}

// The parts of a monitor's query.
var (
	monitorHead   = regexp.MustCompile(`^([a-z_0-9]+)\(([^()]*)\):`)
	monitorChange = regexp.MustCompile(`^(change|pct_change)\(([a-z_0-9]+)\(([^()]*)\), ?([a-z_0-9]+)\):`)
	monitorAgo    = regexp.MustCompile(`^(?:last_([0-9]{1,6})([mhdw])|([0-9]{1,6})([mhdw])_ago)$`)
	monitorWindow = regexp.MustCompile(`^last_([0-9]{1,6})([mhdw])$`)
	monitorSpace  = regexp.MustCompile(`^(avg|sum|min|max|p[1-9][0-9]?(?:\.[0-9]{1,2})?):`)
	monitorMetric = regexp.MustCompile(`^[A-Za-z0-9_.]+`)
	monitorByKey  = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
	monitorBy     = regexp.MustCompile(`^ +by +\{([^{}]*)\}`)
	monitorMod    = regexp.MustCompile(`^\.(as_count|as_rate)\(\)`)
	monitorTail   = regexp.MustCompile(`^ *(<=|>=|==|!=|<|>) *([^ ]+) *$`)
	monitorNumber = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]{1,3})?$`)
	functionCall  = regexp.MustCompile(`(^|[:(, ])([a-z_0-9]+)\(`)
)

var errNotPlain = errors.New("its query isn't of the plain form time_aggr(last_N):space_aggr:metric{tags} [by {keys}] operator number, with .as_count(), .as_rate(), .rollup() or .fill() or none, or arithmetic, default_zero(), top() or a time shift such as week_before() of such metrics, or change() or pct_change() of one of these, which is all that is replayed")

// parseMonitorQuery parses the plain form of a metric monitor's query and
// nothing else (docs/design/datadog.md). Its error says why another query
// isn't replayed.
func parseMonitorQuery(s string) (MonitorQuery, error) {
	var q MonitorQuery
	if len(s) > maxMonitorQuery {
		return q, fmt.Errorf("its query is over %d bytes", maxMonitorQuery)
	}
	if !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool {
		return r != '\n' && r != '\t' && (turns(r) || unicode.IsControl(r))
	}) >= 0 {
		return q, errors.New("its query has characters that don't show")
	}
	rest := strings.TrimSpace(s)
	if why := unreplayed(rest); why != nil {
		return q, why
	}
	head := monitorHead.FindStringSubmatch(rest)
	if c := monitorChange.FindStringSubmatch(rest); c != nil {
		ago, err := changeAgo(c[4])
		if err != nil {
			return q, err
		}
		q.Change = &Change{Ago: ago, Percent: c[1] == "pct_change"}
		head = []string{c[0], c[2], c[3]}
	}
	if head == nil {
		return q, errNotPlain
	}
	switch head[1] {
	case "avg", "sum", "min", "max", ranked:
		q.TimeAgg = head[1]
	default:
		return q, fmt.Errorf("its time aggregation %s isn't one that is replayed (avg, sum, min, max, percentile)", head[1])
	}
	w := monitorWindow.FindStringSubmatch(head[2])
	if w == nil {
		return q, fmt.Errorf("its window %.40q isn't last_Nm, last_Nh, last_1d or last_1w", head[2])
	}
	n, _ := strconv.Atoi(w[1])
	q.Unit = w[2]
	most := map[string]int{"m": 10080, "h": 168, "d": 1, "w": 1}[w[2]]
	if n < 1 || n > most {
		return q, fmt.Errorf("its window %s is past what Datadog documents (last_1%s to last_%d%s)", head[2], w[2], most, w[2])
	}
	q.Window = time.Duration(n) * monitorUnits[w[2]]
	rest = rest[len(head[0]):]
	x := &mathParser{rest: rest, window: q.Window}
	if err := x.sum(0); err != nil {
		return q, err
	}
	if q.Change != nil && slices.ContainsFunc(x.of, func(m Measured) bool { return m.Ago+q.Change.Ago > maxAgo }) {
		return q, errLongAgo
	}
	if err := q.measure(x.of, x.steps); err != nil {
		return q, err
	}
	rest = x.rest
	tail := monitorTail.FindStringSubmatch(rest)
	if tail == nil {
		return q, errNotPlain
	}
	q.Op = tail[1]
	v, ok := toNumber(tail[2])
	if !ok {
		return q, fmt.Errorf("its threshold %.40q isn't a number", tail[2])
	}
	q.Threshold = v
	if q.Ranked() && (q.Op == "==" || q.Op == "!=") {
		return q, fmt.Errorf("percentile() with %s isn't replayed: whether a percentile is over a threshold is known, and not what it is", q.Op)
	}
	return q, nil
}

var monitorUnits = map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}

// maxAgo is how long before a change may compare with: Datadog's month.
const maxAgo = 31 * 24 * time.Hour

// changeAgo is how long before its window a change compares with, written
// last_1h or 1h_ago.
func changeAgo(s string) (time.Duration, error) {
	a := monitorAgo.FindStringSubmatch(s)
	if a == nil {
		return 0, fmt.Errorf("it compares with %.40q, which isn't minutes, hours, days or weeks before (as last_5m or 1h_ago)", s)
	}
	n, _ := strconv.Atoi(a[1] + a[3])
	ago := time.Duration(n) * monitorUnits[a[2]+a[4]]
	if n < 1 || ago > maxAgo {
		return 0, fmt.Errorf("it compares with %.40s, past the month Datadog documents", s)
	}
	return ago, nil
}

// unreplayed says why a query with one of the forms step 1 refuses isn't
// replayed, or nil. Only what is outside the braces of a scope is looked at:
// a tag's value may be anything.
func unreplayed(s string) error {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '{':
			depth++
			b.WriteRune(r)
		case r == '}':
			depth--
			b.WriteRune(r)
		case depth == 0:
			b.WriteRune(r)
		}
	}
	out := b.String()
	for _, f := range []string{"anomalies(", "outliers(", "forecast("} {
		if strings.Contains(out, f) {
			return fmt.Errorf("%s is Datadog's own model, which isn't replayed", strings.TrimSuffix(f, "("))
		}
	}
	switch {
	case strings.HasPrefix(out, "formula("):
		return errors.New("a formula query (variables) isn't replayed")
	}
	calls := functionCall.FindAllStringSubmatch(out, 8)
	for i, m := range calls {
		if i == 0 && strings.HasPrefix(out, m[2]+"(") {
			continue // the window's own aggregation
		}
		if m[2] != "by" && m[2] != "count" && m[2] != "default_zero" && !shifts(m[2]) && !monitorTop.MatchString(m[2]+"(") {
			return fmt.Errorf("the function %.40s isn't replayed", m[2])
		}
	}
	return nil
}

// scopeOK reports why a scope can't be sent back to Datadog as it is.
func scopeOK(s string) error {
	switch {
	case s == "":
		return errNotPlain
	case len(s) > maxScope:
		return fmt.Errorf("its scope is over %d bytes", maxScope)
	}
	depth := 0
	for _, r := range s {
		switch {
		case r == '{' || r == '}' || unicode.IsControl(r) || turns(r):
			return errors.New("its scope has braces or characters that don't show")
		case r == '(':
			depth++
		case r == ')':
			if depth--; depth < 0 {
				return errors.New("its scope's parentheses aren't balanced")
			}
		}
	}
	if depth != 0 {
		return errors.New("its scope's parentheses aren't balanced")
	}
	return nil
}
