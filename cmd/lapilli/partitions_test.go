package main

import "testing"

// A role's and a topic's ARN is taken in any partition of AWS's.
func TestARNPartitions(t *testing.T) {
	for p, want := range map[string]bool{"aws": true, "aws-cn": true, "aws-us-gov": true, "aws-eusc": true, "aws-other": false} {
		if got := iamRole.MatchString("arn:" + p + ":iam::123456789012:role/lapilli-rules"); got != want {
			t.Errorf("a role in %s: %v", p, got)
		}
		if got := snsTopic.MatchString("arn:" + p + ":sns:eu-west-1:123456789012:alerts"); got != want {
			t.Errorf("a topic in %s: %v", p, got)
		}
	}
}
