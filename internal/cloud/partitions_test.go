package cloud

import (
	"context"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every partition's hosts are told as AWS's, with the service, the region
// and the suffix; a host that only looks like one isn't.
func TestAWSHostPartitions(t *testing.T) {
	for host, want := range map[string]struct{ service, region, suffix string }{
		"monitoring.eu-west-1.amazonaws.com":                            {"monitoring", "eu-west-1", "amazonaws.com"},
		"aps-workspaces.eu-west-1.api.aws":                              {"aps-workspaces", "eu-west-1", "api.aws"},
		"aps.us-gov-west-1.amazonaws.com":                               {"aps", "us-gov-west-1", "amazonaws.com"},
		"monitoring-fips.us-gov-east-1.api.aws":                         {"monitoring", "us-gov-east-1", "api.aws"},
		"monitoring.cn-north-1.amazonaws.com.cn":                        {"monitoring", "cn-north-1", "amazonaws.com.cn"},
		"monitoring.cn-north-1.api.amazonwebservices.com.cn":            {"monitoring", "cn-north-1", "api.amazonwebservices.com.cn"},
		"vpce-1-2.aps.cn-north-1.vpce.amazonaws.com.cn":                 {"aps", "cn-north-1", "amazonaws.com.cn"},
		"monitoring.eusc-de-east-1.amazonaws.eu":                        {"monitoring", "eusc-de-east-1", "amazonaws.eu"},
		"Monitoring.EUSC-de-east-1.AmazonAWS.eu":                        {"monitoring", "eusc-de-east-1", "amazonaws.eu"},
		"aps-workspaces.eusc-de-east-1.api.amazonwebservices.eu":        {"aps-workspaces", "eusc-de-east-1", "api.amazonwebservices.eu"},
		"monitoring-fips.eusc-de-east-1.amazonaws.eu":                   {"monitoring", "eusc-de-east-1", "amazonaws.eu"},
		"vpce-1-2.monitoring.eusc-de-east-1.vpce.amazonaws.eu":          {"monitoring", "eusc-de-east-1", "amazonaws.eu"},
		"monitoring.eu-west-1.amazonaws.eu.example.com":                 {},
		"monitoring.x.amazonaws.com.eu":                                 {},
		"monitoring.eusc-de-east-1.evilamazonaws.eu":                    {},
		"evilamazonaws.eu":                                              {},
		"monitoring.eusc-de-east-1.api.amazonwebservices.eu.example.io": {},
	} {
		service, region, ok := AWSHost(host)
		if service != want.service || region != want.region || ok != (want.service != "") || AWSSuffix(host) != want.suffix {
			t.Errorf("%s: %q %q %v, suffix %q, want %+v", host, service, region, ok, AWSSuffix(host), want)
		}
	}
	for host, want := range map[string]bool{
		"amazonaws.com": true, "sts.amazonaws.com.cn": true, "STS.eusc-de-east-1.amazonaws.EU": true,
		"evilamazonaws.eu": false, "amazonaws.eu.example.com": false, "amazonaws.com.eu": false,
	} {
		if got := UnderAWS(host); got != want {
			t.Errorf("UnderAWS(%s) = %v", host, got)
		}
	}
}

// ARNStart takes the partitions' names and no other.
func TestARNStart(t *testing.T) {
	re := regexp.MustCompile(`^` + ARNStart + `sns:`)
	if re.NumSubexp() != 0 {
		t.Errorf("%d groups", re.NumSubexp())
	}
	for arn, want := range map[string]bool{
		"arn:aws:sns:": true, "arn:aws-cn:sns:": true, "arn:aws-us-gov:sns:": true, "arn:aws-eusc:sns:": true,
		"arn:aws-iso:sns:": false, "arn:aws-:sns:": false, "arn:awsx:sns:": false, "arn:aws-eusc-x:sns:": false,
	} {
		if re.MatchString(arn) != want {
			t.Errorf("%s: %v", arn, !want)
		}
	}
}

// A request to CloudWatch in the European Sovereign Cloud is signed for
// monitoring in its region.
func TestSovereignCloudSigning(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDEXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_SESSION_TOKEN", "session")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	const endpoint = "https://monitoring.eusc-de-east-1.amazonaws.eu"
	if service, region := awsService(endpoint), awsRegionOf(endpoint); service != "monitoring" || region != "eusc-de-east-1" {
		t.Errorf("%q %q", service, region)
	}
	sign, err := Request(context.Background(), "aws", endpoint, "")
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := sign(req); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("Authorization"); !strings.Contains(got, "/eusc-de-east-1/monitoring/aws4_request,") {
		t.Errorf("Authorization %q", got)
	}
}

// A query endpoint's token is of the cloud its host is in.
func TestAzureScopeClouds(t *testing.T) {
	const public = "https://prometheus.monitor.azure.com/.default"
	for endpoint, want := range map[string]string{
		"https://ws-1.koreacentral.prometheus.monitor.azure.com":   public,
		"https://ws-1.chinaeast2.prometheus.monitor.azure.cn":      "https://prometheus.monitor.azure.cn/.default",
		"https://ws-1.chinaeast2.PROMETHEUS.monitor.Azure.CN:443":  "https://prometheus.monitor.azure.cn/.default",
		"https://prometheus.monitor.azure.cn":                      "https://prometheus.monitor.azure.cn/.default",
		"https://ws-1.usgovvirginia.prometheus.monitor.azure.us/x": "https://prometheus.monitor.azure.us/.default",
		"https://ws-1.prometheus.monitor.azure.cn.example.com":     public,
		"https://ws-1.evilprometheus.monitor.azure.us":             public,
		"https://prometheus.internal.example.com":                  public,
		"https://management.chinacloudapi.cn/subscriptions/sub-1":  "https://management.chinacloudapi.cn/.default",
	} {
		if got := AzureScope(endpoint); got != want {
			t.Errorf("%s: %s, want %s", endpoint, got, want)
		}
	}
}
