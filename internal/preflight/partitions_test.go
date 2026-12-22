package preflight

import (
	"context"
	"strings"
	"testing"
)

// STS's hosts in every partition are asked for credentials, and in the
// European Sovereign Cloud, where IAM's endpoint isn't confirmed, what the
// role may write is said not to be known.
func TestPartitions(t *testing.T) {
	for host, want := range map[string]bool{
		"https://sts.amazonaws.com": true, "https://sts.cn-north-1.amazonaws.com.cn": true,
		"https://sts.eusc-de-east-1.amazonaws.eu": true, "https://sts.eusc-de-east-1.amazonaws.eu.example.com": false,
		"https://sts.evilamazonaws.eu": false,
	} {
		if got := stsHost.MatchString(host); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
	if !cloudwatchARN.MatchString("arn:aws-eusc:cloudwatch:eusc-de-east-1:123456789012:alarm:Disk") {
		t.Error("an alarm's ARN isn't read")
	}
	c := writesConfig(t)
	c.Serve.ChangesAWSRole = "arn:aws-eusc:iam::123456789012:role/example-writer"
	p := guarded(t, c)
	it := p.awsWrites(context.Background(), writer{id: "changes.aws", flag: "--changes-aws-role", who: c.Serve.ChangesAWSRole})
	if it.State != Unknown || !strings.Contains(it.What, "partition aws-eusc isn't confirmed") {
		t.Errorf("%+v", it)
	}
}
