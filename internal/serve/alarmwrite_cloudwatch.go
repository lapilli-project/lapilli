package serve

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
)

// cloudWatchWriter writes CloudWatch's alarms.
type cloudWatchWriter struct{}

func (cloudWatchWriter) identity(c *Config) string { return c.ChangesAWSRole }

func (cloudWatchWriter) keptTags(m map[string]any) map[string]string {
	out := map[string]string{}
	alarm, _ := cwAlarmOf(m)
	for _, x := range list(alarm["Tags"]) {
		if tm, _ := x.(map[string]any); tm != nil {
			out[str(tm["Key"])] = str(tm["Value"])
		}
	}
	return out
}

func (cloudWatchWriter) offered(ctx context.Context, a *source.Alarms, m map[string]any, _ apiUnit, kind string) (string, error) {
	alarm, composite := cwAlarmOf(m)
	for _, k := range []string{"AlarmActions", "OKActions", "InsufficientDataActions"} {
		for _, x := range list(alarm[k]) {
			if s, _ := x.(string); !telling.MatchString(s) {
				return noPathAutomation, nil
			}
		}
	}
	rewrites := kind == ledger.KindFor || kind == ledger.KindThreshold || kind == ledger.KindSays
	switch {
	case composite && kind != ledger.KindDisable:
		return noPathComposite, nil
	case rewrites && alarm["WarmUpConfiguration"] != nil:
		return noPathWarmUp, nil
	case rewrites && unknownField(alarm, cloudWatchKnown) != "":
		return noPathUnknown, nil
	case kind == ledger.KindDelete && cwUnknown(alarm) != "":
		// Its deletion's undo couldn't make it again whole.
		return noPathUnknownGone, nil
	case kind == ledger.KindDelete:
		watched, err := cwWatched(ctx, a, alarm)
		if err != nil {
			return "", err
		}
		if watched {
			return noPathWatched, nil
		}
	}
	return "", nil
}

// notRemade: a field this Lapilli doesn't know would be lost.
func (cloudWatchWriter) notRemade(m map[string]any) string {
	if alarm, _ := cwAlarmOf(m); cwUnknown(alarm) != "" {
		return noPathUnknownGone
	}
	return ""
}

// saysFiring: the alarm as read says it (ALARM).
func (cloudWatchWriter) saysFiring() bool { return true }

func (cloudWatchWriter) request(ctx context.Context, t alarmTarget, a *source.Alarms, _ ledger.Proposal, u apiUnit, doc []byte, writes source.Creds) (alarmSend, error) {
	id := u.alarm.ID
	if why, err := t.awsAccount(ctx, a, id); err != nil {
		return alarmSend{}, err
	} else if why != "" {
		return alarmSend{}, refusal{why}
	}
	name := source.AlarmName(a.Kind, id)
	action, in, err := cwRequest(name, u, doc)
	if err != nil {
		return alarmSend{}, err
	}
	send := func(ctx context.Context) (int, []byte, error) {
		return a.AWSCall(ctx, action, in, writes, source.UnitLimit)
	}
	return alarmSend{send: send, ok: []int{http.StatusOK}, readAgain: true}, nil
}

func (cloudWatchWriter) tells(m map[string]any) []string {
	var out []string
	alarm, composite := cwAlarmOf(m)
	if composite {
		return nil
	}
	for _, k := range []string{"AlarmActions", "OKActions", "InsufficientDataActions"} {
		for _, x := range list(alarm[k]) {
			if s, _ := x.(string); tellsOnly.MatchString(s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// offer: the account a rule added is made in is the one the alarms there
// are read in, when they are all in one.
func (cloudWatchWriter) offer(o *placeOffer, docs []rules.Doc) bool {
	for _, d := range docs {
		acct := ""
		if parts := strings.SplitN(d.Source, ":", 6); len(parts) == 6 {
			acct = parts[4]
		}
		if o.account != "" && o.account != acct {
			o.account = "?" // read in more than one: which isn't known
		} else if o.account == "" {
			o.account = acct
		}
	}
	return o.account != "" && o.account != "?"
}

// readsByName: CloudWatch names an alarm by the name its rule is added
// under.
func (cloudWatchWriter) readsByName() bool { return true }

// says: one description (a runbook a link in it); its summary is its name.
func (cloudWatchWriter) says() []string { return []string{"description", "runbook_url"} }

func (cloudWatchWriter) takesFor(a rules.Added) error {
	cloud := source.AlarmsRulesCloud(source.AlarmsAWS)
	if !rules.AlarmFor(cloud, a.For) || !rules.AlarmFor(cloud, a.KeepFiringFor) {
		return bad(errAlarmForCW)
	}
	return nil
}

func (cloudWatchWriter) document(ctx context.Context, a *source.Alarms, b *addBuilt) (map[string]any, error) {
	if len(b.added.Labels) > 0 {
		return nil, bad("a CloudWatch alarm carries no labels: leave them out")
	}
	b.source = cwARNLike(ctx, a, b.offer.account, b.added.Alert)
	if a.OwnsID(b.source) != nil {
		return nil, errNoPlace
	}
	desc := rules.WithRunbook(b.added.Annotations["description"], b.added.Annotations["runbook_url"], b.added.Annotations["runbook_url"] == "")
	alarm := map[string]any{"AlarmName": b.added.Alert, "ActionsEnabled": true,
		"EvaluationCriteria": map[string]any{"PromQLCriteria": map[string]any{"Query": b.added.Expr, "PendingPeriod": int64(b.added.For / time.Second),
			"RecoveryPeriod": int64(b.added.KeepFiringFor / time.Second)}},
		"EvaluationInterval": 60}
	if desc != "" {
		if len([]rune(desc)) > 1024 {
			return nil, bad("a CloudWatch alarm's description is 1,024 characters at most")
		}
		alarm["AlarmDescription"] = desc
	}
	if len(b.place.Tells) > 0 {
		alarm["AlarmActions"], alarm["OKActions"] = slices.Clone(b.place.Tells), slices.Clone(b.place.Tells)
	}
	return map[string]any{"MetricAlarms": []any{alarm}}, nil
}

// cwAlarmOf is the alarm in a CloudWatch alarm's document, and whether it is
// a composite alarm.
func cwAlarmOf(m map[string]any) (map[string]any, bool) {
	for _, k := range []string{"MetricAlarms", "CompositeAlarms"} {
		if l := list(m[k]); len(l) == 1 {
			a, _ := l[0].(map[string]any)
			return a, k == "CompositeAlarms"
		}
	}
	return map[string]any{}, false
}

// cwUnknown is the first field of a metric alarm this Lapilli doesn't
// know (cloudWatchKnown), but for the tags kept with it (backup).
func cwUnknown(alarm map[string]any) string {
	a := maps.Clone(alarm)
	delete(a, "Tags")
	return unknownField(a, cloudWatchKnown)
}

// cloudWatchKnown are the fields of a metric alarm, at any depth, in the
// cloudwatch model (2010-08-01) this Lapilli was built with: a test holds
// them to the model. An alarm with any other is written back without it,
// lost, so it isn't rewritten.
var cloudWatchKnown = setOf("AccountId", "ActionConfiguration", "ActionsEnabled", "AlarmActions", "AlarmArn",
	"AlarmConfigurationUpdatedTimestamp", "AlarmDescription", "AlarmName", "AlarmTagsPropagation", "ComparisonOperator",
	"DatapointsToAlarm", "Dimensions", "Enabled", "EvaluateLowSampleCountPercentile", "EvaluationCriteria", "EvaluationInterval",
	"EvaluationPeriods", "EvaluationState", "EvaluationWindow", "ExcludedTagKeys", "Expression", "ExtendedStatistic", "Id",
	"IncludedTagKeys", "InsufficientDataActions", "Label", "Metric", "MetricName", "MetricStat", "Metrics", "Name", "Namespace",
	"OKActions", "OnlyStartEvaluatingAfterWarmUpPeriodEnds", "PendingPeriod", "Period", "PromQLCriteria", "Query", "RecoveryPeriod",
	"ReturnData", "SlidingWindow", "Stat", "StateReason", "StateReasonData", "StateTransitionedTimestamp", "StateUpdatedTimestamp",
	"StateValue", "Statistic", "Threshold", "ThresholdMetricId", "Timezone", "TreatMissingData", "Unit", "Value", "WallClockWindow",
	"WarmUpConfiguration", "WarmUpPeriodDurationInMinutes")

// putMetricAlarmInput are the top-level fields PutMetricAlarm takes, in the
// model: of an alarm as read, those the answer has and the input doesn't
// (its ARN, its state) are left out.
var putMetricAlarmInput = setOf("ActionConfiguration", "ActionsEnabled", "AlarmActions", "AlarmDescription", "AlarmName",
	"ComparisonOperator", "DatapointsToAlarm", "Dimensions", "EvaluateLowSampleCountPercentile", "EvaluationCriteria",
	"EvaluationInterval", "EvaluationPeriods", "EvaluationWindow", "ExtendedStatistic", "InsufficientDataActions", "MetricName",
	"Metrics", "Namespace", "OKActions", "Period", "Statistic", "Tags", "Threshold", "ThresholdMetricId", "TreatMissingData",
	"Unit", "WarmUpConfiguration")

// cwRequest is the CloudWatch action that makes an alarm read as doc: a
// deletion, one alarm a request; its actions turned off or on alone; or
// PutMetricAlarm with the whole alarm, as read, with the change, since it
// overwrites every field, ActionsEnabled left out being true.
func cwRequest(name string, u apiUnit, doc []byte) (string, any, error) {
	names := map[string]any{"AlarmNames": []string{name}}
	if len(doc) == 0 {
		return "DeleteAlarms", names, nil
	}
	after, err := decodeTree(doc)
	if err != nil {
		return "", nil, refusal{"the alarm as it is to be isn't JSON"}
	}
	alarm, composite := cwAlarmOf(after)
	if !u.Gone {
		before, err := decodeTree(u.Raw)
		if err != nil {
			return "", nil, refusal{"the alarm as read isn't JSON"}
		}
		was, _ := cwAlarmOf(before)
		b, a := maps.Clone(was), maps.Clone(alarm)
		delete(b, "ActionsEnabled")
		delete(a, "ActionsEnabled")
		if reflect.DeepEqual(a, b) && was["ActionsEnabled"] != alarm["ActionsEnabled"] {
			if alarm["ActionsEnabled"] == false {
				return "DisableAlarmActions", names, nil
			}
			return "EnableAlarmActions", names, nil
		}
	}
	if composite {
		return "", nil, refusal{noPathComposite}
	}
	if f := cwUnknown(alarm); f != "" {
		return "", nil, refusal{noPathUnknown + ": " + f}
	}
	in := map[string]any{}
	for k, v := range alarm {
		if putMetricAlarmInput[k] && (k != "Tags" || u.Gone) {
			in[k] = v
		}
	}
	if str(in["AlarmName"]) != name {
		return "", nil, refusal{"the alarm as it is to be is named apart from the one read"}
	}
	return "PutMetricAlarm", in, nil
}

// cwWatched reports whether a composite alarm watches an alarm, so deleting
// it would leave one watching nothing: DescribeAlarms with
// ParentsOfAlarmName, which takes no other parameter but MaxRecords and
// NextToken, a page at a time. An error is the cloud's, not an answer.
func cwWatched(ctx context.Context, a *source.Alarms, alarm map[string]any) (bool, error) {
	token := ""
	for pages := 0; pages < 100; pages++ {
		in := map[string]any{"ParentsOfAlarmName": str(alarm["AlarmName"])}
		if token != "" {
			in["NextToken"] = token
		}
		code, body, err := a.AWSCall(ctx, "DescribeAlarms", in, a.Reads, source.UnitLimit)
		if err != nil {
			return false, err
		}
		if code != http.StatusOK {
			return false, source.CloudFailed(code, body)
		}
		page, err := source.ReadAWSAlarms(body)
		if err != nil {
			return false, err
		}
		if len(page.CompositeAlarms) > 0 {
			return true, nil
		}
		if page.NextToken == "" || page.NextToken == token {
			return false, nil
		}
		token = page.NextToken
	}
	return false, errors.New("DescribeAlarms gave more than a hundred pages of an alarm's parents")
}

// awsAccount is why a CloudWatch alarm isn't written: its ARN's account
// isn't the one its writes would be made in, --changes-aws-role's, or,
// without one, the pod's own (STS GetCallerIdentity). CloudWatch's writes
// name an alarm by its name alone, in the caller's account: a role of
// another account would write an alarm of that name there.
func (t alarmTarget) awsAccount(ctx context.Context, a *source.Alarms, id string) (string, error) {
	parts := strings.SplitN(id, ":", 6)
	if len(parts) != 6 {
		return "", fmt.Errorf("%s isn't a CloudWatch alarm's ARN", id)
	}
	var as string
	if role := t.s.cfg.ChangesAWSRole; role != "" {
		r := strings.SplitN(role, ":", 6)
		if len(r) != 6 || r[4] == "" {
			return "--changes-aws-role isn't a role's ARN, so the account its changes are written in isn't known", nil
		}
		as = r[4]
	} else {
		var err error
		if as, err = callerAccount(ctx, a.URL); err != nil {
			return "", fmt.Errorf("the account changes are written in isn't known: %w", err)
		}
	}
	if as != parts[4] {
		return fmt.Sprintf("the alarm is in account %s, and its changes would be written in %s, where an alarm of its name is another", parts[4], as), nil
	}
	return "", nil
}

// cwARNLike is a CloudWatch alarm's ARN in --alarms's partition and region,
// as an alarm read there is written.
func cwARNLike(ctx context.Context, a *source.Alarms, account, name string) string {
	part, region := "aws", ""
	if docs, err := a.Docs(ctx, time.Hour); err == nil {
		for _, d := range docs {
			if p := strings.SplitN(d.Source, ":", 6); len(p) == 6 {
				part, region = p[1], p[3]
				break
			}
		}
	}
	return fmt.Sprintf("arn:%s:cloudwatch:%s:%s:alarm:%s", part, region, account, name)
}
