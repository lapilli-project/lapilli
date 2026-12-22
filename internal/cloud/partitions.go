package cloud

import (
	"regexp"
	"slices"
	"strings"
)

// Partition is one of AWS's partitions: the name its ARNs give it, and the
// endings of its endpoints' host names.
type Partition struct {
	ID              string
	DNSSuffix       string
	DualStackSuffix string
}

// Partitions are the partitions lapilli knows, with the values of the AWS
// SDK's partitions.json. The air-gapped ones (aws-iso, aws-iso-b, aws-iso-e
// and aws-iso-f) are left out: their hosts aren't reached from outside, and
// nothing here has been held to them. What tells AWS's hosts and ARNs apart
// from others reads this table, but for a load balancer's ARN (signin) and
// the hosts SNS signs from (serve), each held to its own list.
var Partitions = []Partition{
	{ID: "aws", DNSSuffix: "amazonaws.com", DualStackSuffix: "api.aws"},
	{ID: "aws-cn", DNSSuffix: "amazonaws.com.cn", DualStackSuffix: "api.amazonwebservices.com.cn"},
	{ID: "aws-us-gov", DNSSuffix: "amazonaws.com", DualStackSuffix: "api.aws"},
	{ID: "aws-eusc", DNSSuffix: "amazonaws.eu", DualStackSuffix: "api.amazonwebservices.eu"},
}

// ARNStart is a regular expression for how an ARN of one of the partitions
// starts, arn:PARTITION: with its colon. It captures nothing.
var ARNStart = `arn:` + oneOf(func(p Partition) []string { return []string{p.ID} }) + `:`

// DNSSuffixPattern is a regular expression for the DNS suffix of one of the
// partitions. It captures nothing.
var DNSSuffixPattern = oneOf(func(p Partition) []string { return []string{p.DNSSuffix} })

// endpointSuffixPattern is DNSSuffixPattern with the dual-stack suffixes too.
var endpointSuffixPattern = oneOf(func(p Partition) []string { return []string{p.DNSSuffix, p.DualStackSuffix} })

// oneOf is a group matching any one of what each partition gives, each
// quoted and said once.
func oneOf(of func(Partition) []string) string {
	var alt []string
	for _, p := range Partitions {
		for _, s := range of(p) {
			if q := regexp.QuoteMeta(s); !slices.Contains(alt, q) {
				alt = append(alt, q)
			}
		}
	}
	return `(?:` + strings.Join(alt, "|") + `)`
}

// UnderAWS reports whether a host name is a partition's DNS suffix or under
// it, in any letter case.
func UnderAWS(host string) bool {
	return slices.ContainsFunc(Partitions, func(p Partition) bool { return atOrUnder(host, p.DNSSuffix) })
}

// atOrUnder reports whether host is domain or a name under it, in any letter
// case.
func atOrUnder(host, domain string) bool {
	host = strings.ToLower(host)
	return host == domain || strings.HasSuffix(host, "."+domain)
}
