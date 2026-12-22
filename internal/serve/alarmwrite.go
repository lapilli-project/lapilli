package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"lapilli.dev/internal/cloud"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
)

// Changing a cloud's own alarm through its API (docs/design/alarms.md):
// CloudWatch's alarms, Azure Monitor's alert rules, Google Cloud
// Monitoring's alerting policies and OCI Monitoring's alarms, read with
// --alarms SOURCE=URL, changed only where --changes-in names them as
// SOURCE:NAME, with the write identity given for the cloud.

// Why a cloud's alarm is for a person to change: shown on its proposal's
// page.
const (
	noPathAlarmFile   = "it was read from a file: read it with --alarms to change it through the cloud"
	noPathAlarmIn     = "it isn't one --changes-in names: name it there as SOURCE:NAME"
	noPathAlarmName   = "the cloud names it so that Lapilli doesn't write to it"
	noPathAlarmCFN    = "CloudFormation keeps it, as its tag aws:cloudformation:stack-id says: change it in the stack's template"
	noPathCNRM        = "Config Connector keeps it, as its label managed-by-cnrm says: change it where its resource is kept"
	noPathTerraform   = "Terraform keeps it, as its label goog-terraform-provisioned says: change it in its configuration"
	noPathAutomation  = "its actions do more than tell (Auto Scaling, EC2): it is automation, changed where that is kept"
	noPathWarmUp      = "it has a warm-up, which rewriting it would start again, quieting it: change it in the console"
	noPathComposite   = "a composite alarm is turned off and on here, nothing more: change it in the console"
	noPathWatched     = "a composite alarm watches it: delete it in the console, the composite alarm with it"
	noPathUnknown     = "CloudWatch gave a field this Lapilli doesn't know, which writing the alarm back would lose: change it in the console, or upgrade"
	noPathUnknownGone = "CloudWatch gave a field this Lapilli doesn't know, which making the alarm again to undo its deletion would lose: delete it in the console, or upgrade"
	noPathAzureFields = "Azure gave a field this Lapilli doesn't know, which writing the alert rule back would lose: change it in the portal, or upgrade"
	noPathConditions  = "its policy has several conditions: its alert text, its off and deleting it are the policy's, changed in the console"
	noPathSummary     = "its summary is its name: rename it in the console"
	noPathAlarmEdit   = "the change can't be written into the alarm as the cloud has it"
)

var alarmNoPaths = []string{noPathAlarmFile, noPathAlarmIn, noPathAlarmName, noPathAlarmCFN, noPathCNRM, noPathTerraform,
	noPathAutomation, noPathWarmUp, noPathComposite, noPathWatched, noPathUnknown, noPathUnknownGone, noPathAzureFields, noPathConditions,
	noPathSummary, noPathAlarmEdit}

// errMovedSince is an alarm written to by someone else between its read
// and Lapilli's write: it is read and checked again, once.
var errMovedSince = errors.New("the alarm changed in the cloud a moment before the change was sent")

// alarmTarget is --alarms's.
type alarmTarget struct{ s *Server }

func (t alarmTarget) path() string     { return ledger.PathAlarm }
func (t alarmTarget) where() string    { return "the cloud" }
func (t alarmTarget) gone() string     { return "the alarm is gone from the cloud" }
func (t alarmTarget) cantEdit() string { return noPathAlarmEdit }
func (t alarmTarget) again() string {
	return "an alarm of its name is in the cloud again, which making it again would overwrite: undo it in the console"
}

func (t alarmTarget) goneUndo() string {
	return "the alarm is gone from the cloud: undo it in the console"
}
func (t alarmTarget) notThere() string { return notThereAlarm }

// lag: a cloud may be read a moment behind a write it took.
func (t alarmTarget) lag() (time.Duration, string) { return readBackWithin, readBehind }

// oneUnit: the same alarm, or Google policy.
func (t alarmTarget) oneUnit(q ledger.Proposal, _ rules.Edit, p ledger.Proposal, _ rules.Edit) bool {
	return strings.EqualFold(q.Source, p.Source)
}

// condOf is the name of the Google condition the rule a proposal's hash
// names is in a unit, "" for a change to the policy or another cloud's.
func (t alarmTarget) condOf(u apiUnit, p ledger.Proposal, hash string, e rules.Edit) string {
	a := t.s.alarmsOf(u.ns)
	if a == nil {
		return ""
	}
	w, byCondition := alarmWriters[a.Kind].(alarmConditions)
	if !byCondition || e.Delete || e.Pause || e.Annotation != "" {
		return ""
	}
	rs, _ := t.rules(u)
	for _, r := range rs {
		if hashOf(p, r) == hash {
			r.Namespace, r.Source = "", ""
			return w.conditionName(u.Raw, r)
		}
	}
	return ""
}

// goneAllowed: an alarm made again is asked of as it was kept: its name,
// for --changes-in, its tags or labels, for another tool's, and, on
// CloudWatch, a field this Lapilli doesn't know, which making it again
// would lose.
func (t alarmTarget) goneAllowed(p ledger.Proposal, e rules.Edit) string {
	a := t.s.alarmsOf(e.Namespace)
	if a == nil {
		return noPathAlarmFile
	}
	if !t.s.changesInAlarm(a.Source, rules.AlarmName([]byte(p.Backup), source.AlarmsRulesCloud(a.Kind)), a.Kind) {
		return noPathAlarmIn
	}
	if w, ok := alarmWriters[a.Kind].(alarmRemaking); ok {
		if m, err := decodeTree([]byte(p.Backup)); err == nil {
			if why := w.notRemade(m); why != "" {
				return why
			}
		}
	}
	return t.managed(apiUnit{alarm: source.AlarmUnit{Tags: keptTags([]byte(p.Backup), a.Kind)}})
}

// keptTags are an alarm's tags or labels as its document kept them:
// CloudWatch's (kept with it for this), Azure's, Google's user labels,
// OCI's freeform and defined tags.
func keptTags(raw []byte, kind string) map[string]string {
	m, err := decodeTree(raw)
	if err != nil {
		return nil
	}
	if w := alarmWriters[kind]; w != nil {
		return w.keptTags(m)
	}
	return map[string]string{}
}

// leftAsChanged: the fields the change wrote read now as it left them.
func (t alarmTarget) leftAsChanged(orig ledger.Proposal, u apiUnit, p ledger.Proposal, e rules.Edit) bool {
	a := t.s.alarmsOf(u.ns)
	if a == nil {
		return false
	}
	cond := t.condOf(u, p, p.BeforeHash, e)
	left, ok1 := rules.AlarmFields([]byte(orig.Document), source.AlarmsRulesCloud(a.Kind), cond, e)
	now, ok2 := rules.AlarmFields(u.Raw, source.AlarmsRulesCloud(a.Kind), cond, e)
	return ok1 && ok2 && reflect.DeepEqual(left, now)
}

// onlyRule: the fields the change wrote put back, and nothing else; a
// deleted alarm made again whole.
func (t alarmTarget) onlyRule(u apiUnit, out []byte, p ledger.Proposal, e rules.Edit) bool {
	a := t.s.alarmsOf(u.ns)
	if a == nil {
		return false
	}
	if u.Gone {
		return e.Delete
	}
	return rules.AlarmOnly(u.Raw, out, source.AlarmsRulesCloud(a.Kind), t.condOf(u, p, p.BeforeHash, e), e)
}

// alarmKept reports whether a rule was read through --alarms: changed
// through its cloud's API, where --changes-in lets it be.
func (s *Server) alarmKept(f found) bool {
	return f.rule.Cloud != "" && f.doc.Namespace != "" && f.rule.Namespace == f.doc.Namespace && s.alarmsOf(f.doc.Namespace) != nil
}

// alarmsEntry reports whether an entry of --changes-in is an --alarms
// source's: SOURCE:PATTERN.
func (s *Server) alarmsEntry(pat string) bool {
	src, _, ok := strings.Cut(pat, ":")
	return ok && s.alarmsOf(src) != nil
}

func (t alarmTarget) unitName(src string, e rules.Edit) string {
	if a := t.s.alarmsOf(e.Namespace); a != nil {
		if d, ok := a.Doc(src); ok {
			return e.Namespace + "/" + rules.AlarmName(d.Data, source.AlarmsRulesCloud(a.Kind))
		}
	}
	return e.Namespace + "/" + e.Name
}

// changesInAlarm reports whether --changes-in names an alarm: SOURCE:NAME
// or SOURCE:PREFIX*, the name its cloud's: CloudWatch's alarm name,
// Azure's RG/NAME in any letter case, Google's policy's display name,
// OCI's display name.
func (s *Server) changesInAlarm(src, name string, kind string) bool {
	for _, pat := range s.cfg.ChangesIn {
		x, p, ok := strings.Cut(pat, ":")
		if ok && x == src && namedBy(p, name, source.AlarmsFoldNames(kind)) {
			return true
		}
	}
	return false
}

func (t alarmTarget) allowed(src string, e rules.Edit) string {
	a := t.s.alarmsOf(e.Namespace)
	switch {
	case a == nil:
		return noPathAlarmFile
	case a.OwnsID(src) != nil:
		return noPathAlarmName
	}
	// The name as last read, when it was: the alarm read again is asked
	// too (offered), so a restart before the first read refuses nothing.
	if d, ok := a.Doc(src); ok && !t.s.changesInAlarm(a.Source, rules.AlarmName(d.Data, source.AlarmsRulesCloud(a.Kind)), a.Kind) {
		return noPathAlarmIn
	}
	return ""
}

func (t alarmTarget) owns(src string, e rules.Edit) error {
	a := t.s.alarmsOf(e.Namespace)
	if a == nil {
		return source.ErrAlarmElsewhere
	}
	return a.OwnsID(src)
}

func (t alarmTarget) unit(ctx context.Context, src string, e rules.Edit) (apiUnit, error) {
	a := t.s.alarmsOf(e.Namespace)
	if a == nil {
		return apiUnit{}, source.ErrAlarmElsewhere
	}
	u, err := a.Unit(ctx, src, a.Reads)
	return apiUnit{Raw: u.Raw, Hash: u.Hash, Gone: u.Gone, alarm: u, ns: a.Source}, err
}

// managed is why another tool keeps an alarm, as its tags or labels say:
// CloudFormation's own tag, Config Connector's and Terraform's labels,
// and those --changes-managed names.
func (t alarmTarget) managed(u apiUnit) string {
	for k, v := range u.alarm.Tags {
		switch {
		case strings.EqualFold(k, "aws:cloudformation:stack-id"):
			return noPathAlarmCFN
		case k == "managed-by-cnrm" && v == "true":
			return noPathCNRM
		case k == "goog-terraform-provisioned" && v == "true":
			return noPathTerraform
		}
	}
	if managedBy(t.s.cfg.ChangesManaged, u.alarm.Tags) {
		return noPathManaged
	}
	return ""
}

// ready says the cloud's own state fires: turning it off, or deleting it,
// waits. CloudWatch's is on the alarm as read (its ALARM); every other
// cloud's is read apart: Azure's alerts, Google's open alerts, OCI's
// alarm status. A read throttled, or failed by the cloud, or timed out,
// waits too, uncounted; any other failure fails the change.
func (t alarmTarget) ready(ctx context.Context, u apiUnit, p ledger.Proposal) error {
	if p.Kind != ledger.KindDisable && p.Kind != ledger.KindDelete {
		return nil
	}
	if u.alarm.Firing {
		return errFires
	}
	a := t.s.alarmsOf(u.ns)
	if a == nil {
		return nil
	}
	if w := alarmWriters[a.Kind]; w != nil && w.saysFiring() {
		return nil
	}
	fires, err := a.Fires(ctx, u.alarm.ID, u.Raw)
	switch {
	case err != nil && source.Passing(err):
		// Throttled, or the cloud failing a while: asked again next round.
		t.s.log.Warn("whether an alarm fires isn't known yet: the change waits", "proposal", p.ID, "err", err)
		return errWaits
	case err != nil:
		return fmt.Errorf("whether it fires isn't known: %w", err)
	case fires:
		return errFires
	}
	return nil
}

// telling are the actions an alarm's are when they only tell: SNS topics,
// Lambda functions, Systems Manager's OpsItems and Incident Manager's
// response plans. An alarm with any other is automation, and isn't changed
// (offered).
var telling = regexp.MustCompile(`^` + cloud.ARNStart + `(?:sns|lambda|ssm|ssm-incidents):`)

// tellsOnly are the actions a rule added to CloudWatch may take, of those
// the alarms there take: an SNS topic, a Systems Manager OpsItem, an
// Incident Manager response plan, each as CloudWatch's documentation
// writes its ARN, and nothing else. A Lambda function or a Systems Manager
// automation is code the alarm runs, not someone told, so a rule added
// never takes one, whatever the alarms there take.
var tellsOnly = regexp.MustCompile(`^` + cloud.ARNStart + `(?:` +
	`sns:[a-z0-9-]+:[0-9]{12}:[A-Za-z0-9_-]{1,256}(?:\.fifo)?|` +
	`ssm:[a-z0-9-]+:[0-9]{12}:opsitem:[1-4](?:#CATEGORY=[A-Za-z]+)?|` +
	`ssm-incidents::[0-9]{12}:response-plan/[A-Za-z0-9_-]{1,200})$`)

// offered says why a change of a kind isn't offered for an alarm, "" when
// it is: what CloudWatch's alarms that are automation, warm up or are
// composite allow; a Google policy of several conditions; a field
// CloudWatch gave that this Lapilli doesn't know.
func (t alarmTarget) offered(ctx context.Context, u apiUnit, r rules.Rule, kind string) (string, error) {
	a := t.s.alarmsOf(u.ns)
	if a == nil {
		return noPathAlarmFile, nil
	}
	m, err := decodeTree(u.Raw)
	if err != nil {
		return noPathAlarmEdit, nil
	}
	if !t.s.changesInAlarm(a.Source, rules.AlarmName(u.Raw, source.AlarmsRulesCloud(a.Kind)), a.Kind) {
		return noPathAlarmIn, nil // as it is named now
	}
	w := alarmWriters[a.Kind]
	if w == nil {
		return fmt.Sprintf("alarms of kind %q", a.Kind), nil
	}
	return w.offered(ctx, a, m, u, kind)
}

func (t alarmTarget) rules(u apiUnit) ([]rules.Rule, error) {
	if len(u.Raw) == 0 {
		return nil, nil
	}
	return rules.FromDocs([]rules.Doc{{Source: u.alarm.ID, Namespace: u.ns, Data: u.Raw}})
}

func (t alarmTarget) edit(u apiUnit, r rules.Rule, e rules.Edit, kind string, b rules.Bound, v float64) ([]byte, string) {
	if kind == ledger.KindSays && e.Annotation == "summary" && rules.OneDescription(r.Cloud) {
		return nil, noPathSummary
	}
	var out []byte
	var err error
	if kind == ledger.KindThreshold {
		out, err = rules.EditAlarmThreshold(u.Raw, r, e, b, v)
	} else {
		out, err = rules.EditAlarm(u.Raw, r, e)
	}
	if err != nil {
		return nil, noPathAlarmEdit
	}
	return out, ""
}

func (t alarmTarget) reads(before, after []byte, r, want rules.Rule, kind string) (*rules.Rule, bool) {
	if kind == ledger.KindDelete {
		return nil, len(after) == 0
	}
	return rulerTarget{s: t.s}.reads(before, after, r, want, kind)
}

// backup is what a write of an alarm keeps for undo: the alarm as it was,
// with CloudWatch's tags, which making a deleted alarm again needs.
func (t alarmTarget) backup(u apiUnit) []byte {
	if len(u.alarm.Tags) == 0 || !bytes.Contains(u.Raw, []byte(`"MetricAlarms"`)) {
		return u.Raw
	}
	m, err := decodeTree(u.Raw)
	if err != nil {
		return u.Raw
	}
	alarm, _ := cwAlarmOf(m)
	var tags []any
	for _, k := range slices.Sorted(maps.Keys(u.alarm.Tags)) {
		tags = append(tags, map[string]any{"Key": k, "Value": u.alarm.Tags[k]})
	}
	alarm["Tags"] = tags
	b, err := json.Marshal(m)
	if err != nil {
		return u.Raw
	}
	out, err := rules.CanonJSON(b)
	if err != nil {
		return u.Raw
	}
	return out
}

func (t alarmTarget) putBack(u apiUnit, p ledger.Proposal, e rules.Edit) ([]byte, error) {
	a := t.s.alarmsOf(u.ns)
	if a == nil {
		return nil, source.ErrAlarmElsewhere
	}
	return rules.PutBackAlarm(u.Raw, []byte(p.Backup), source.AlarmsRulesCloud(a.Kind), t.condOf(u, p, p.BeforeHash, e), e)
}

// undoGone: a deleted alarm is made again from what was kept.
func (t alarmTarget) undoGone(_ apiUnit, p ledger.Proposal) bool { return p.BeforeHash == "" }

func (t alarmTarget) settling(apiUnit) (string, string) { return "", "" }

// same reports whether an alarm read back holds what raw holds: its rules,
// each as it fires and says, and the rest alike, however the cloud writes
// it; none, when it is gone.
func (t alarmTarget) same(u apiUnit, raw []byte) bool {
	if len(raw) == 0 {
		return u.Gone
	}
	a := t.s.alarmsOf(u.ns)
	if u.Gone || a == nil {
		return false
	}
	x, err1 := rules.AlarmShape(u.Raw, source.AlarmsRulesCloud(a.Kind))
	y, err2 := rules.AlarmShape(raw, source.AlarmsRulesCloud(a.Kind))
	return err1 == nil && err2 == nil && x == y
}

// readBack reads back the alarm a change was sent to.
func (t alarmTarget) readBack(ctx context.Context, p ledger.Proposal, e rules.Edit) (apiUnit, error) {
	a := t.s.alarmsOf(e.Namespace)
	if a == nil {
		return apiUnit{}, source.ErrAlarmElsewhere
	}
	if w, ok := alarmWriters[a.Kind].(alarmReadBack); ok {
		return w.readBack(ctx, t, a, p, e)
	}
	return t.unit(ctx, p.Source, e)
}

// request is what is sent to the cloud, worked out from the alarm as just
// read and as it is to be: a deletion, an alarm made again, its off and on
// where the cloud has calls of their own (CloudWatch), or the fields
// changed; every request to the --alarms host. CloudWatch's and Google's
// alarms are read once more just before, as they have no version a write
// can be made over: one written meanwhile is checked again (errMovedSince).
func (t alarmTarget) request(ctx context.Context, p ledger.Proposal, u apiUnit, doc []byte) (func(context.Context, ledger.Proposal) error, error) {
	s := t.s
	a := s.alarmsOf(u.ns)
	if a == nil {
		return nil, refusal{"lapilli serve no longer reads the alarm's --alarms"}
	}
	w := alarmWriters[a.Kind]
	if w == nil {
		return nil, refusal{fmt.Sprintf("alarms of kind %q", a.Kind)}
	}
	q, err := w.request(ctx, t, a, p, u, doc, s.alarmWrites[a.Source])
	if err != nil {
		return nil, err
	}
	if !u.Gone && q.readAgain {
		again, err := a.Unit(ctx, u.alarm.ID, a.Reads)
		if err != nil {
			return nil, err
		}
		if again.Version != u.alarm.Version || again.Hash != u.Hash {
			return nil, errMovedSince
		}
	}
	return func(ctx context.Context, _ ledger.Proposal) error {
		code, out, err := q.send(ctx)
		switch {
		case err != nil:
			return err
		case !slices.Contains(q.ok, code):
			return source.CloudFailed(code, out)
		}
		return nil
	}, nil
}

// alarmApply applies an approved proposal to a cloud's alarm, read and
// checked again once more when it was written to meanwhile.
func (s *Server) alarmApply(ctx context.Context, p ledger.Proposal, step ledger.Step) error {
	tg := alarmTarget{s}
	err := s.apiApply(ctx, tg, p, step)
	if errors.Is(err, errMovedSince) {
		if err = s.apiApply(ctx, tg, p, step); errors.Is(err, errMovedSince) {
			return refusal{"the alarm changed in the cloud a moment before the change was sent, twice: propose it again"}
		}
	}
	return err
}

// ---- trees ----

// decodeTree reads a JSON document as a tree, its numbers as written.
func decodeTree(b []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("not a JSON object")
	}
	return m, nil
}

func list(v any) []any {
	l, _ := v.([]any)
	if len(l) == 0 {
		return []any{nil}[:0]
	}
	return l
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func setOf(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// unknownField is the first field, at any depth, a tree has that known
// hasn't, by its path; "" for none. A map of tags or properties, whose
// keys are anyone's, isn't read below.
func unknownField(m map[string]any, known map[string]bool) string {
	var walk func(v any, at string) string
	walk = func(v any, at string) string {
		switch x := v.(type) {
		case map[string]any:
			keys := slices.Collect(maps.Keys(x))
			sort.Strings(keys)
			for _, k := range keys {
				if !known[k] {
					return at + k
				}
				switch k {
				case "tags", "webhookProperties", "actionProperties":
					continue
				}
				if f := walk(x[k], at+k+"."); f != "" {
					return f
				}
			}
		case []any:
			for _, y := range x {
				if f := walk(y, at); f != "" {
					return f
				}
			}
		}
		return ""
	}
	return walk(m, "")
}
