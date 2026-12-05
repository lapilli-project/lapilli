package rules

// SameGraph reports whether two Grafana rules' graphs fire alike, whatever
// the source text they were read from: it holds each as Parsed holds a rule
// (its queries, steps and states, and what Grafana's evaluation has from
// the nodes that the Graph folds away: unloadEvaluator, hide, format,
// queryType, a range's relativeTimeRange), leaving out the rule's own
// name, labels, interval and "for", which a graph doesn't hold. Two rules
// that differ in a number or a "for" alone leave to differ. What Parsed
// can't read (a PromQL its parser doesn't, a node whose fields it can't
// tell) is compared as written, so a graph is always the same as itself,
// and as another only when each is written alike there.
func SameGraph(a, b *Graph) bool {
	if a == nil || b == nil || a == b {
		return a == b
	}
	pa, _ := Rule{Graph: a}.parsedGraph(true)
	pb, _ := Rule{Graph: b}.parsedGraph(true)
	return pa == pb
}
