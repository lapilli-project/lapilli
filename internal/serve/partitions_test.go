package serve

import (
	"maps"
	"testing"
)

// The actions and audiences of every partition of AWS's are told, and SNS's
// hosts are the ones they were.
func TestPartitions(t *testing.T) {
	for _, p := range []string{"aws", "aws-cn", "aws-us-gov", "aws-eusc"} {
		arn := "arn:" + p + ":sns:eu-west-1:123456789012:alerts"
		if !telling.MatchString(arn) || !tellsOnly.MatchString(arn) {
			t.Errorf("%s isn't an action that tells", arn)
		}
	}
	if telling.MatchString("arn:aws-other:sns:eu-west-1:123456789012:alerts") {
		t.Error("a partition lapilli doesn't know")
	}
	want := map[string]string{"aws": ".amazonaws.com", "aws-us-gov": ".amazonaws.com", "aws-cn": ".amazonaws.com.cn", "aws-eusc": ".amazonaws.eu"}
	if !maps.Equal(snsPartitions, want) {
		t.Errorf("%v", snsPartitions)
	}
	for _, aud := range []string{"sts.amazonaws.com", "https://lb-1.elb.eu-west-1.amazonaws.com", "https://sts.us-east-1.amazonaws.com/", "https://vpce-1.sts.eu-west-1.vpce.amazonaws.com/x", "sts.amazonaws.com.cn", "https://sts.eusc-de-east-1.amazonaws.eu/x", "https://STS.cn-north-1.amazonaws.com.cn:443"} {
		if got := defaultAudience(aud, "https://token.example.com"); got != "the audience AWS STS takes" {
			t.Errorf("%s: %q", aud, got)
		}
	}
	// Serve's own URL may be on AWS: what a trust file could say, it can.
	for _, aud := range []string{"https://evilamazonaws.eu", "https://amazonaws.eu.example.com", "https://sts.amazonaws.eu.example.com",
		"https://abc123.execute-api.eu-west-1.amazonaws.com/prod", "https://lb-1.elb.eu-west-1.amazonaws.com:8443", "https://lb-1.elb.eu-west-1.amazonaws.com/",
		"https://lb-1.elb.cn-north-1.amazonaws.com.cn", "https://hosts.eusc-de-east-1.amazonaws.eu"} {
		if got := defaultAudience(aud, "https://token.example.com"); got != "" {
			t.Errorf("%s: %q", aud, got)
		}
	}
}
