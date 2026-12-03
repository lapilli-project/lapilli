package parsediff

import (
	"lapilli.dev/internal/rules"
)

// SameParsedLogQL says where a and b, which Lapilli's comparison of Loki
// ruler rules reads as one (rules.ParsedLogQL ok and equal), are read apart
// by Loki: as two ASTs, or one read and the other refused (a rule that
// errors on one side and evaluates on the other is a change Lapilli would
// skip). Nothing when Lapilli reads them apart or not at all, or Loki
// refuses both.
func SameParsedLogQL(a, b string) []string {
	pa, oka := rules.ParsedLogQL(a)
	pb, okb := rules.ParsedLogQL(b)
	if !oka || !okb || pa != pb {
		return nil
	}
	ea, ok1 := ParseLoki(a)
	eb, ok2 := ParseLoki(b)
	switch {
	case ok1 != ok2:
		return []string{"Loki reads one and refuses the other"}
	case ok1:
		if x, y := CanonLoki(ea), CanonLoki(eb); x != y {
			return []string{"Loki reads them apart:\n  " + x + "\n  " + y}
		}
	}
	return nil
}
