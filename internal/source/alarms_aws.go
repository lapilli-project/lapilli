package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"lapilli.dev/internal/cloud"
	"lapilli.dev/internal/rules"
)

// awsAlarms is CloudWatch's alarms.
type awsAlarms struct{}

func (awsAlarms) read(ctx context.Context, a *Alarms) ([]rules.Doc, []string, error) {
	return a.readAWS(ctx)
}

func (awsAlarms) owns(a *Alarms, id string) bool {
	m := cloudwatchARN.FindStringSubmatch(id)
	return m != nil && m[1] == a.region() && nameOK(m[3], 255) == nil
}

func (awsAlarms) name(id string) string {
	if m := cloudwatchARN.FindStringSubmatch(id); m != nil {
		return m[3]
	}
	return ""
}

func (awsAlarms) unit(ctx context.Context, a *Alarms, id string, c Creds) (AlarmUnit, error) {
	u := AlarmUnit{ID: id}
	name := AlarmName(a.Kind, id)
	code, body, err := a.AWSCall(ctx, "DescribeAlarms", map[string]any{"AlarmNames": []string{name},
		"AlarmTypes": []string{"MetricAlarm", "CompositeAlarm"}}, c, UnitLimit)
	if err != nil {
		return u, err
	}
	if code != http.StatusOK {
		return u, CloudFailed(code, body)
	}
	page, err := ReadAWSAlarms(body)
	if err != nil {
		return u, err
	}
	var m map[string]any
	key := ""
	for _, x := range []struct {
		key string
		l   []map[string]any
	}{{"MetricAlarms", page.MetricAlarms}, {"CompositeAlarms", page.CompositeAlarms}} {
		for _, y := range x.l {
			if y["AlarmArn"] == id {
				m, key = y, x.key
			}
		}
	}
	if m == nil {
		u.Gone = true
		return u, nil
	}
	if err := namedAsARN(m, id); err != nil {
		return u, fmt.Errorf("%s: %w", clipURL(id), err)
	}
	u.Firing = m["StateValue"] == "ALARM"
	u.Version = fmt.Sprint(m["AlarmConfigurationUpdatedTimestamp"])
	def := map[string]any{key: []any{Definition(AlarmsAWS, m)}}
	code, body, err = a.AWSCall(ctx, "ListTagsForResource", map[string]any{"ResourceARN": id}, c, UnitLimit)
	if err != nil {
		return u, err
	}
	if code != http.StatusOK {
		return u, CloudFailed(code, body)
	}
	var tags struct{ Tags []struct{ Key, Value string } }
	if err := decode(body, &tags); err != nil {
		return u, fmt.Errorf("not ListTagsForResource's answer: %w", err)
	}
	u.Tags = map[string]string{}
	for _, t := range tags.Tags {
		u.Tags[t.Key] = t.Value
	}
	err = a.keep(&u, def)
	return u, err
}

func (awsAlarms) fires(context.Context, *Alarms, string, []byte) (bool, error) {
	return false, errors.New("whether a CloudWatch alarm fires is said by the alarm as read (AlarmUnit.Firing)")
}

// region is a CloudWatch --alarms URL's region.
func (a *Alarms) region() string {
	u, _ := url.Parse(a.URL)
	_, region, _ := cloud.AWSHost(u.Hostname())
	return region
}

// AWSCall asks CloudWatch for an action, in its JSON 1.0 protocol.
func (a *Alarms) AWSCall(ctx context.Context, action string, in any, c Creds, limit int64) (int, []byte, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return 0, nil, err
	}
	h := http.Header{"Content-Type": {"application/x-amz-json-1.0"}, "X-Amz-Target": {"GraniteServiceVersion20100801." + action}}
	code, _, out, err := a.Call(ctx, http.MethodPost, a.URL+"/", body, h, c, limit)
	return code, out, err
}

// AWSAlarms is DescribeAlarms's answer.
type AWSAlarms struct {
	MetricAlarms    []map[string]any `json:"MetricAlarms"`
	CompositeAlarms []map[string]any `json:"CompositeAlarms"`
	NextToken       string           `json:"NextToken"`
}

// ReadAWSAlarms reads a DescribeAlarms answer.
func ReadAWSAlarms(b []byte) (AWSAlarms, error) {
	var out AWSAlarms
	if err := decode(b, &out); err != nil {
		return out, fmt.Errorf("not DescribeAlarms's answer: %w", err)
	}
	return out, nil
}

// readAWS reads every CloudWatch alarm of --alarms's, a page at a time;
// passed, of those it passes over, why each is.
func (a *Alarms) readAWS(ctx context.Context) (docs []rules.Doc, passed []string, err error) {
	token := ""
	seen := map[string]bool{}
	for pages := 0; ; pages++ {
		if pages >= 1000 {
			return nil, nil, errors.New("DescribeAlarms gave more than a thousand pages")
		}
		in := map[string]any{"AlarmTypes": []string{"MetricAlarm", "CompositeAlarm"}, "MaxRecords": 100}
		if token != "" {
			in["NextToken"] = token
		}
		code, body, err := a.AWSCall(ctx, "DescribeAlarms", in, a.Reads, ListLimit)
		if err != nil {
			return nil, nil, err
		}
		if code != http.StatusOK {
			return nil, nil, CloudFailed(code, body)
		}
		page, err := ReadAWSAlarms(body)
		if err != nil {
			return nil, nil, err
		}
		for _, x := range []struct {
			key string
			l   []map[string]any
		}{{"MetricAlarms", page.MetricAlarms}, {"CompositeAlarms", page.CompositeAlarms}} {
			for _, m := range x.l {
				arn, _ := m["AlarmArn"].(string)
				if a.OwnsID(arn) != nil || seen[arn] {
					continue // not one of --alarms's: not read
				}
				seen[arn] = true
				if err := namedAsARN(m, arn); err != nil {
					passed = append(passed, fmt.Sprintf("--alarms %s: %s can't be read, and is passed over: %s", a.Source, arn, err))
					continue
				}
				d, err := a.doc(arn, map[string]any{x.key: []any{Definition(AlarmsAWS, m)}})
				if err != nil {
					return nil, nil, err
				}
				docs = append(docs, d)
			}
		}
		if page.NextToken == "" || page.NextToken == token {
			break
		}
		token = page.NextToken
	}
	return docs, passed, nil
}

// ErrNamedApart is a CloudWatch alarm whose AlarmName isn't the name its
// ARN ends in, which CloudWatch never answers. --changes-in is matched
// against the alarm's AlarmName, and its writes (DisableAlarmActions,
// EnableAlarmActions, DeleteAlarms) name it by the name its ARN ends in:
// one named apart would be checked as one alarm and written as another.
var ErrNamedApart = errors.New("CloudWatch answered with an alarm whose AlarmName isn't the name its ARN ends in: Lapilli neither reads it nor writes to it")

// namedAsARN checks a CloudWatch alarm as answered is named as its ARN
// ends (ErrNamedApart).
func namedAsARN(m map[string]any, arn string) error {
	if name, _ := m["AlarmName"].(string); name == "" || name != AlarmName(AlarmsAWS, arn) {
		return ErrNamedApart
	}
	return nil
}
