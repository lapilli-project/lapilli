package rules

import "reflect"

// SameGraph reports whether two Grafana rules' graphs are alike in all they
// were read as (queries, steps, states, data sources), whatever the source
// text they were read from: that holds the rule's "for" and each number as
// written, which two rules that differ in a number or a "for" alone leave
// to differ.
func SameGraph(a, b *Graph) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.src, y.src = nil, nil
	return reflect.DeepEqual(x, y)
}
