package rules

// SameGraph reports whether two Grafana rules' graphs fire alike, whatever
// the source text they were read from: it holds each as Parsed holds a rule
// (its queries, steps and states, and what Grafana's evaluation has from
// the nodes that the Graph folds away: unloadEvaluator, hide, format,
// queryType, a range's relativeTimeRange), leaving out the rule's own
// name, labels, interval and "for", which a graph doesn't hold. Two rules
// that differ in a number or a "for" alone leave to differ. A graph that
// Parsed can't hold is the same as no other but itself.
func SameGraph(a, b *Graph) bool {
	if a == nil || b == nil || a == b {
		return a == b
	}
	pa, oka := Rule{Graph: a}.parsedGrafana()
	pb, okb := Rule{Graph: b}.parsedGrafana()
	return oka && okb && pa == pb
}
