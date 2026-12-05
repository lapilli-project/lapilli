package verdict

import (
	"fmt"
	"strings"
	"time"
)

// incidentChangePart is the section of a comparison's comment about the one
// incident it was asked about (--incident): how the change moves it, and the
// rules that caught it on each side, as the rules wrote it and nothing of
// what they read. The incident's title is there only when the view has one
// (serve leaves it blank unless the entry says titles).
func incidentChangePart(v *IncidentCompareView, loc *time.Location) mdPart {
	name := md(v.Incident.ID, 100, false)
	if v.Incident.Title != "" {
		name += " " + md(v.Incident.Title, 200, false)
	}
	say := func(s string) string { return md(s, 200, false) }
	head := fmt.Sprintf("#### %s with this change\n\nStarted %s. %s\n\n", name, v.Incident.Start.In(loc).Format("2006-01-02 15:04"), v.line(say))
	head += mdRow([]string{"", "Caught by"}) + mdRow([]string{"---", "---"})
	foot := "\n"
	switch v.LeftAlone {
	case LeftAloneJudged:
		foot = "\nThe rules left alone weren't replayed: their catches of this incident are as lapilli serve last judged them, on both sides.\n\n"
	case LeftAloneNotKnown:
		foot = "\nOnly the catches of the rules that differ are shown: what the rules left alone did about this incident isn't known.\n\n"
	}
	part := mdPart{head: head, foot: foot, noun: "sides of the incident"}
	for _, side := range []struct {
		name string
		s    IncidentSide
	}{{"Before the change", v.Before}, {"After the change", v.After}} {
		cell := sideMD(side.s, v.match)
		if v.ServeCaught {
			// Of a rule the change doesn't hold, only that one caught it.
			serve := "a rule lapilli serve runs caught it"
			if len(side.s.CaughtBy) > 0 {
				cell += "; " + serve
			} else {
				cell = serve
			}
		}
		part.rows = append(part.rows, mdRow([]string{side.name, cell}))
	}
	return part
}

// sideMD says what a side did about the incident in a cell: the rules that
// caught it, each how long from its start, or that nothing did.
func sideMD(s IncidentSide, match []string) string {
	var said []string
	switch {
	case len(s.CaughtBy) > 0:
		said = append(said, mdCatches(s.CaughtBy, match))
	case s.NotKnown:
		said = append(said, "? not known: nothing replayed caught it, and a rule couldn't be replayed")
	case len(s.FiredAfter) > 0:
		said = append(said, "✗ nothing in time")
	default:
		said = append(said, "✗ nothing fired")
	}
	return strings.Join(said, "; ")
}
