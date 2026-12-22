package source

import (
	"strings"
	"testing"
)

// --alarms and --ruler are told apart the same way in every partition of
// AWS's, and what is suggested instead keeps the suffix of the URL given.
func TestKindsInEveryPartition(t *testing.T) {
	for _, x := range []struct{ region, suffix string }{
		{"eu-west-1", "amazonaws.com"},
		{"eu-west-1", "api.aws"},
		{"us-gov-west-1", "amazonaws.com"},
		{"cn-north-1", "amazonaws.com.cn"},
		{"cn-north-1", "api.amazonwebservices.com.cn"},
		{"eusc-de-east-1", "amazonaws.eu"},
		{"eusc-de-east-1", "api.amazonwebservices.eu"},
	} {
		at := x.region + "." + x.suffix
		for _, host := range []string{"monitoring." + at, "monitoring-fips." + at, "vpce-1-2.monitoring." + x.region + ".vpce." + x.suffix} {
			if got, err := AlarmsKind("https://" + host); got != AlarmsAWS || err != nil {
				t.Errorf("%s: %q %v", host, got, err)
			}
		}
		control := "https://aps." + at + "/workspaces/ws-1"
		if got, err := RulerKind(control); got != RulerAmazon || err != nil {
			t.Errorf("%s: %q %v", control, got, err)
		}
		for raw, says := range map[string]string{
			"https://aps-workspaces." + at + "/workspaces/ws-1": control,
			"https://aps." + at + "/workspaces":                 "https://aps." + at + "/workspaces/WORKSPACE_ID",
		} {
			if _, err := RulerKind(raw); err == nil || !strings.HasSuffix(err.Error(), says) {
				t.Errorf("%s: %v, want one saying %s", raw, err, says)
			}
		}
	}
	for _, raw := range []string{"https://monitoring.eu-west-1.amazonaws.eu.example.com", "https://monitoring.x.amazonaws.com.eu", "https://evilamazonaws.eu"} {
		if got, err := AlarmsKind(raw); err == nil {
			t.Errorf("%s: %q", raw, got)
		}
		if got, _ := RulerKind(raw); got != RulerConfig {
			t.Errorf("%s: %q", raw, got)
		}
	}
	for _, p := range []string{"aws", "aws-cn", "aws-us-gov", "aws-eusc"} {
		if !cloudwatchARN.MatchString("arn:"+p+":cloudwatch:eu-west-1:123456789012:alarm:Disk") ||
			!amazonARN.MatchString("arn:"+p+":aps:eu-west-1:123456789012:rulegroupsnamespace/ws-1/shop") {
			t.Errorf("%s: an ARN isn't read", p)
		}
	}
}
