package parsediff

import (
	"lapilli.dev/internal/rules"
)

// SameParsed says where a and b, which Lapilli's rule comparison reads as
// one (rules.ParsedExpr ok and equal), are read apart by a parser: it
// reads them as two ASTs, or reads one and refuses the other (a rule that
// errors on one side and evaluates on the other is a change Lapilli would
// skip). Nothing when Lapilli reads them apart or not at all, or a parser
// refuses both.
func SameParsed(a, b string) []string {
	pa, oka := rules.ParsedExpr(a)
	pb, okb := rules.ParsedExpr(b)
	if !oka || !okb || pa != pb {
		return nil
	}
	var out []string
	for _, s := range PromSettings[:2] {
		func() {
			defer s.Use()()
			ea, ok1 := ParseProm(a)
			eb, ok2 := ParseProm(b)
			if ok1 != ok2 {
				out = append(out, "Prometheus ("+s.Name+") reads one and refuses the other")
			} else if ok1 {
				if x, y := CanonProm(ea), CanonProm(eb); x != y {
					out = append(out, "Prometheus ("+s.Name+") reads them apart:\n  "+x+"\n  "+y)
				}
			}
		}()
	}
	ea, ok1 := ParseMetricsQL(a)
	eb, ok2 := ParseMetricsQL(b)
	if ok1 != ok2 {
		out = append(out, "MetricsQL reads one and refuses the other")
	} else if ok1 {
		if x, y := CanonMetricsQL(ea), CanonMetricsQL(eb); x != y {
			out = append(out, "MetricsQL reads them apart:\n  "+x+"\n  "+y)
		}
	}
	return out
}
