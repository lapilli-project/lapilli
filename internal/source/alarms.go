package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"lapilli.dev/internal/cloud"
	"lapilli.dev/internal/datadog"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// Reading a cloud's own alarms through its API (docs/design/alarms.md):
// Amazon CloudWatch's alarms, Azure Monitor's alert rules, Google Cloud
// Monitoring's alerting policies and OCI Monitoring's alarms, one document
// an alarm, in the shape the cloud's CLI writes to a file, its state left
// out. --alarms SOURCE=URL names the alarms, and its URL's host says which
// cloud they are in.

// The clouds --alarms reads.
const (
	AlarmsAWS    = "aws"
	AlarmsAzure  = "azure"
	AlarmsGoogle = "google"
	AlarmsOCI    = "oci"
	// AlarmsDatadog is Datadog's metric monitors.
	AlarmsDatadog = "datadog"
)

// The API versions Azure's alert rules are read and written with.
var azureAlertAPI = map[string]string{
	"metricAlerts":        "2026-01-01",
	"scheduledQueryRules": "2026-03-01",
	"activityLogAlerts":   "2026-01-01",
}

// AzureAlertTypes are Azure's alert rule types, in the order they are read.
var AzureAlertTypes = []string{"metricAlerts", "scheduledQueryRules", "activityLogAlerts"}

var (
	googlePolicies = regexp.MustCompile(`^/v3/projects/([a-z0-9][-a-z0-9.:]{0,99})/alertPolicies/?$`)
	googlePolicy   = regexp.MustCompile(`^projects/([a-z0-9][-a-z0-9.:]{0,99})/alertPolicies/([0-9A-Za-z_-]{1,128})$`)
	// ociTelemetry is OCI Monitoring's host, telemetry.REGION.DOMAIN, in one
	// of Oracle's realms, as the notifications' host is.
	ociTelemetry  = regexp.MustCompile(`^telemetry\.[a-z]{2}(?:-[a-z]+){1,2}-[0-9]{1,2}\.(?:oraclecloud(?:[1-9][0-9]?)?\.com|oraclegovcloud\.(?:com|uk)|oraclecloud\.eu)$`)
	ociOCID       = regexp.MustCompile(`^ocid1\.([a-z]+)\.[a-z0-9]+\.[a-z0-9-]*(?:\.[a-z0-9-]*)?\.[a-z0-9]{1,200}$`)
	cloudwatchARN = regexp.MustCompile(`^` + cloud.ARNStart + `cloudwatch:([a-z0-9-]+):([0-9]{12}):alarm:(.{1,255})$`)
	azureAlertRes = regexp.MustCompile(`(?i)^/subscriptions/([0-9A-Za-z-]{1,64})/resourceGroups/([-\w.()]{1,90})/providers/Microsoft\.Insights/(metricAlerts|scheduledQueryRules|activityLogAlerts)/([^/]{1,260})$`)
)

// AlarmsKind says which cloud an --alarms URL is: CloudWatch in a region,
// Azure Resource Manager (a subscription, or a resource group in one), a
// Google Cloud project's alerting policies, OCI Monitoring's alarms in a
// compartment, a New Relic account's NRQL conditions, or a Datadog site's
// monitors.
func AlarmsKind(raw string) (string, error) {
	// New Relic's is NerdGraph's, with the account in its query.
	if u, err := url.Parse(raw); err == nil && slices.Contains(NewRelicHosts, strings.ToLower(u.Hostname())) {
		if _, err := NewRelicAccount(raw); err != nil {
			return "", fmt.Errorf("--alarms %s: %w", raw, err)
		}
		return AlarmsNewRelic, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Port() != "" {
		return "", fmt.Errorf("--alarms %s: want a cloud's API over https, such as https://monitoring.eu-west-1.amazonaws.com", raw)
	}
	host := strings.ToLower(u.Hostname())
	if datadogHost(host) {
		if _, err := datadog.Site(raw); err != nil {
			return "", fmt.Errorf("--alarms %s: %w", raw, err)
		}
		return AlarmsDatadog, nil
	}
	if service, _, ok := cloud.AWSHost(host); ok {
		if service != "monitoring" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
			return "", fmt.Errorf("--alarms %s: CloudWatch's alarms are read at https://monitoring.REGION.amazonaws.com", raw)
		}
		return AlarmsAWS, nil
	}
	if slices.Contains(cloud.AzureHosts, host) {
		if u.RawQuery != "" || !azurePath.MatchString(u.Path) {
			return "", fmt.Errorf("--alarms %s: want a subscription, https://management.azure.com/subscriptions/SUB, or a resource group in one, .../subscriptions/SUB/resourceGroups/RG", raw)
		}
		return AlarmsAzure, nil
	}
	if host == "monitoring.googleapis.com" {
		if u.RawQuery != "" || !googlePolicies.MatchString(u.Path) {
			return "", fmt.Errorf("--alarms %s: want a project's alerting policies, https://monitoring.googleapis.com/v3/projects/PROJECT/alertPolicies", raw)
		}
		return AlarmsGoogle, nil
	}
	if ociTelemetry.MatchString(host) {
		if _, _, err := ociScope(u); err != nil {
			return "", fmt.Errorf("--alarms %s: %w", raw, err)
		}
		return AlarmsOCI, nil
	}
	return "", fmt.Errorf("--alarms %s: not CloudWatch's, Azure Resource Manager's, Google Cloud Monitoring's or OCI Monitoring's API", raw)
}

// Alarms reads the alarms an --alarms URL names, and is where they are
// written through.
type Alarms struct {
	// Source names the alarms: the name their history is copied in under.
	Source string
	URL    string
	Kind   string
	Agent  string
	// Reads are the credentials the alarms are read with.
	Reads Creds
	// NerdGraph, for New Relic's conditions, is what they are read with.
	NerdGraph *NerdGraph
	// Datadog, for Datadog's monitors, is what they are read with.
	Datadog *datadog.Client
	// Transport carries the requests; nil for the default.
	Transport http.RoundTripper
	// Now is the time, for when OCI's alarms are all got again; nil for
	// the clock's.
	Now func() time.Time

	mu sync.Mutex
	// docs are the alarms as last read, and when, for Docs.
	docs []rules.Doc
	read time.Time
	// Warn, when set, is told of an alarm a read passes over; warned are
	// those it was told of last.
	Warn   func(string)
	warned map[string]bool
	// oci are OCI's alarms as last got, by OCID: one listed alike isn't
	// got again until all are, once an hour.
	oci    map[string]ociSeen
	ociAll time.Time
}

type ociSeen struct {
	listed string
	doc    []byte
}

// NewAlarms is a reader for the alarms at an --alarms URL, named source.
func NewAlarms(source, raw, agent string) (*Alarms, error) {
	if !ledger.ValidSource(source) {
		return nil, fmt.Errorf("--alarms %s=...: a source is lowercase letters, digits and dashes, 40 at most, such as cloudwatch-prod", source)
	}
	kind, err := AlarmsKind(raw)
	if err != nil {
		return nil, err
	}
	if !alarmKinds[kind].urlAsGiven {
		raw = strings.TrimRight(raw, "/")
	}
	return &Alarms{Source: source, URL: raw, Kind: kind, Agent: agent}, nil
}

func (a *Alarms) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Call asks the cloud, and nowhere else: the URL must be on --alarms's
// host, and a redirect isn't followed. The answer's status, headers and
// body, read up to limit bytes.
func (a *Alarms) Call(ctx context.Context, method, target string, body []byte, header http.Header, c Creds, limit int64) (int, http.Header, []byte, error) {
	h := http.Header{"Accept": {"application/json"}}
	for k, vs := range header {
		h[k] = vs
	}
	if body != nil && h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json")
	}
	e := endpoint{base: a.URL, what: "the cloud", flag: "--alarms", agent: a.Agent, transport: a.Transport}
	return e.call(ctx, method, target, body, h, c, limit)
}

// CloudFailed is an answer from a cloud that isn't what was asked for.
func CloudFailed(code int, body []byte) error {
	return CloudError{Code: code, msg: answered(body, 300)}
}

// CloudError is a cloud's answer of an HTTP status that isn't what was
// asked for.
type CloudError struct {
	Code int
	msg  string
}

func (e CloudError) Error() string { return fmt.Sprintf("the cloud: HTTP %d: %s", e.Code, e.msg) }

// HTTPError is Grafana's or a ruler's answer of an HTTP status that isn't
// what was asked for.
type HTTPError struct {
	Code int
	Msg  string // what is said of it, the status in it
}

func (e HTTPError) Error() string { return e.Msg }

// Passing says whether a request failed in a way that passes: the server
// throttled it (429) or failed itself (5xx), it timed out, or the connection
// was refused, cut, or found no way there, as while a server restarts. Asked
// again later, it may be answered. A name that isn't found, a certificate
// that isn't trusted and a request turned away don't pass.
func Passing(err error) bool {
	var c CloudError
	var h HTTPError
	var n net.Error
	switch {
	case errors.As(err, &c):
		return c.Code == http.StatusTooManyRequests || c.Code >= 500
	case errors.As(err, &h):
		return h.Code == http.StatusTooManyRequests || h.Code >= 500
	case errors.As(err, &n) && n.Timeout(): // context.DeadlineExceeded's too
		return true
	}
	for _, x := range []error{io.EOF, io.ErrUnexpectedEOF, syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.EPIPE, syscall.EHOSTUNREACH, syscall.ENETUNREACH} {
		if errors.Is(err, x) {
			return true
		}
	}
	return false
}

// Docs are the alarms, read again when every has passed since they last
// were, or as last read: --alarms is read at an interval of its own, so
// the clouds' request quotas hold.
func (a *Alarms) Docs(ctx context.Context, every time.Duration) ([]rules.Doc, error) {
	a.mu.Lock()
	fresh := !a.read.IsZero() && a.now().Sub(a.read) < every
	docs := a.docs
	a.mu.Unlock()
	if fresh {
		return docs, nil
	}
	_, docs, err := a.Read(ctx)
	return docs, err
}

// Read reads every alarm, one document each, each rule's namespace the
// source.
func (a *Alarms) Read(ctx context.Context) ([]rules.Rule, []rules.Doc, error) {
	var docs []rules.Doc
	var passed []string
	var err error
	if k, ok := alarmKinds[a.Kind]; ok {
		docs, passed, err = k.api.read(ctx, a)
	} else {
		err = fmt.Errorf("alarms of kind %q", a.Kind)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("--alarms %s: %w", a.Source, err)
	}
	// One alarm that can't be read is passed over, and the rest read: it
	// mustn't blind Lapilli to every other. Each is told to Warn, once
	// while it lasts.
	var rs []rules.Rule
	kept := docs[:0]
	for _, d := range docs {
		// A cloud writes JSON, which holds no YAML alias.
		parse := rules.NoAliases(ctx)
		if a.NerdGraph != nil {
			parse = rules.WithNewRelic(parse, a.NerdGraph.Account)
		}
		x, err := rules.FromDocsContext(parse, []rules.Doc{d})
		if err != nil {
			passed = append(passed, fmt.Sprintf("--alarms %s: %s can't be read, and is passed over: %s", a.Source, d.Source, clipErr(err)))
			continue
		}
		rs = append(rs, x...)
		kept = append(kept, d)
	}
	// Each condition is a document of its own: those of one name are told
	// apart once all are read.
	rules.TellConditionsApart(rs)
	rules.LinkMonitors(rs)
	a.mu.Lock()
	a.docs, a.read = kept, a.now()
	now := map[string]bool{}
	for _, m := range passed {
		now[m] = true
		if !a.warned[m] && a.Warn != nil {
			a.Warn(m)
		}
	}
	a.warned = now
	a.mu.Unlock()
	return rs, kept, nil
}

// doc is an alarm as a document: its definition in its file's shape,
// written out as Lapilli keeps a JSON document, under its ID.
func (a *Alarms) doc(id string, v any) (rules.Doc, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return rules.Doc{}, err
	}
	c, err := rules.CanonJSON(b)
	if err != nil {
		return rules.Doc{}, err
	}
	return rules.Doc{Source: id, Namespace: a.Source, Data: c}, nil
}

// decode reads a JSON answer as a tree, its numbers as written.
func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

// AlarmState are what changes as an alarm runs, left out of its document:
// a version is then a change to an alarm, not to its state.
var AlarmState = map[string][]string{
	AlarmsAWS: {"StateValue", "StateReason", "StateReasonData", "StateUpdatedTimestamp", "StateTransitionedTimestamp",
		"EvaluationState", "AlarmConfigurationUpdatedTimestamp", "ActionsSuppressedBy", "ActionsSuppressedReason"},
	AlarmsAzure:  {"systemData", "etag"},
	AlarmsGoogle: {"mutationRecord"},
	AlarmsOCI:    {"timeUpdated", "lifecycleState"},
}

// Definition is an alarm as the cloud answers it, but for its state.
func Definition(kind string, m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	for _, k := range AlarmState[kind] {
		delete(out, k)
	}
	if k := alarmKinds[kind]; k.define != nil {
		k.define(out)
	}
	return out
}

func (a *Alarms) base() string {
	u, _ := url.Parse(a.URL)
	return u.Scheme + "://" + u.Host
}

// OwnsID checks that an alarm's ID is of its cloud's form and under the
// URL's scope: an ARN of the URL's region; an Azure alert rule's id under
// the subscription or resource group, of one of the three types; a policy
// under the URL's project; an OCI alarm's OCID. A proposal is written
// where it was read.
func (a *Alarms) OwnsID(id string) error {
	if k, ok := alarmKinds[a.Kind]; ok && k.api.owns(a, id) {
		return nil
	}
	return ErrAlarmElsewhere
}

// ErrAlarmElsewhere is an alarm, or a proposal's source, that isn't one of
// --alarms's.
var ErrAlarmElsewhere = errors.New("the alarm was read from another account, region, subscription, project or compartment than --alarms names: propose it again")

// nameOK checks a name that goes into a request: not empty, . or .., no
// control character, n bytes at most.
func nameOK(name string, n int) error {
	switch {
	case name == "" || name == "." || name == ".." || len(name) > n:
		return errors.New("a name Lapilli doesn't write to")
	case strings.IndexFunc(name, func(c rune) bool { return unicode.IsControl(c) || c == unicode.ReplacementChar }) >= 0:
		return errors.New("a name with a control character in it, which Lapilli doesn't write to")
	}
	return nil
}

// AlarmUnit is what a write to a cloud's alarm replaces: the alarm (a
// Google policy), read from the cloud as it is now.
type AlarmUnit struct {
	// ID is the alarm's own: its ARN, its resource id, its policy's name,
	// its OCID.
	ID string
	// Raw is the alarm's document as Read gives it: its definition in its
	// file's shape; Hash what it hashes to.
	Raw  []byte
	Hash string
	Gone bool
	// Tags are its tags (CloudWatch, Azure; OCI's freeform tags, and its
	// defined tags as NAMESPACE.KEY), or its user labels (Google).
	Tags map[string]string
	// Version is what moves when it is written: CloudWatch's
	// AlarmConfigurationUpdatedTimestamp, Google's mutateTime, Azure's and
	// OCI's etag. Etag is the etag a write is sent with (if-match), where
	// the cloud has one.
	Version, Etag string
	// Firing says the cloud's own state is firing: CloudWatch's ALARM.
	Firing bool
}

// Doc is an alarm's document as last read, by its ID; ok is false for one
// not read.
func (a *Alarms) Doc(id string) (rules.Doc, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.docs {
		if d.Source == id {
			return d, true
		}
	}
	return rules.Doc{}, false
}

// AlarmName is the name an alarm's ID ends in.
func AlarmName(kind, id string) string {
	if k, ok := alarmKinds[kind]; ok {
		return k.api.name(id)
	}
	return ""
}

// Unit reads one alarm again from the cloud, with its state, its tags and
// its version.
func (a *Alarms) Unit(ctx context.Context, id string, c Creds) (AlarmUnit, error) {
	k := alarmKinds[a.Kind]
	if k.canon != nil {
		id = k.canon(id)
	}
	if k.onlyRead {
		return k.api.unit(ctx, a, id, c)
	}
	u := AlarmUnit{ID: id}
	if err := a.OwnsID(id); err != nil {
		return u, err
	}
	u, err := k.api.unit(ctx, a, id, c)
	if err != nil || u.Gone {
		return u, err
	}
	u.Hash, err = rules.TreeHash(u.Raw)
	return u, err
}

// keep gives a unit its document, def its definition.
func (a *Alarms) keep(u *AlarmUnit, def any) error {
	d, err := a.doc(u.ID, def)
	if err != nil {
		return err
	}
	u.Raw = d.Data
	return nil
}

func flatTags(m map[string]any, prefix string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[prefix+k] = fmt.Sprint(v)
	}
	return out
}

// Fires says whether the cloud has the alarm of id, its document doc as
// read, firing now, where the alarm as read doesn't say (CloudWatch's
// does: AlarmUnit.Firing): an Azure alert of the rule (AzureFired), in
// Alerts Management's last 30 days; an open alert of a Google policy; an
// OCI alarm whose status is FIRING. Each is read with the reader's
// identity, on --alarms's host. A kind with no way to say is an error,
// never "not firing": that is what lets an alarm be deleted.
func (a *Alarms) Fires(ctx context.Context, id string, doc []byte) (bool, error) {
	k, ok := alarmKinds[a.Kind]
	if !ok {
		return false, fmt.Errorf("alarms of kind %q", a.Kind)
	}
	return k.api.fires(ctx, a, id, doc)
}
