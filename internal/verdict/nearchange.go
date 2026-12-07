package verdict

// Change is what would have caught the incident, as the near misses table's
// CHANGE column says it: a longer or shorter "for" (for 1m → 0s), or a
// threshold moved (the rule's comparison, then the value it would take).
// The text is not cleaned: it holds a rule's own comparison.
func (nm NearMiss) Change() string {
	if nm.Value != nil {
		return nm.Value.Compared() + " → " + Number(nm.Value.New)
	}
	return "for " + Duration(nm.For) + " → " + Duration(nm.NewFor)
}
