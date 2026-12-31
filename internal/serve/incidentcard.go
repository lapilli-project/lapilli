package serve

import "html/template"

// An incident's one card (docs/design/one-scale.md, "An incident").

// incidentSays is what happened to an incident, as the sentence its card
// opens with, the rule it speaks of linked.
func incidentSays(p page, v incidentView) template.HTML {
	l := p.Lang
	rule := func(name string) template.HTML {
		return template.HTML(`<a href="` + template.HTMLEscapeString(p.Rule(name)) + `">` + template.HTMLEscapeString(name) + `</a>`)
	}
	switch v.Status {
	case "missed":
		if len(v.Nearly) == 0 {
			if v.Retro && v.Looked && len(v.Afters) == 0 {
				return trBDI(l, "No alert came. None of the rules looked at came near it.")
			}
			return trBDI(l, "Nothing fired in time.")
		}
		none := trBDI(l, "No alert came.")
		if len(v.Afters) > 0 && len(v.Catches) == 0 {
			none = trBDI(l, "No alert came in time.")
		}
		n := v.Nearly[0]
		would := `With "for" at %[1]s, %[2]s would have fired %[3]s.`
		if n.ByValue {
			would = "With the condition at %[1]s, %[2]s would have fired %[3]s."
		}
		return none + " " + trBDI(l, would, n.To, rule(n.Rule), n.At)
	case "caught", "noisy":
		says := "%[1]s caught it first, %[2]s."
		switch {
		case v.Status == "noisy":
			says = "Only noisy rules caught it: %[1]s first, %[2]s."
		case v.Barely:
			says = "%[1]s caught it first, %[2]s, with little room to spare."
		}
		return trBDI(l, says, rule(v.FirstRule), sinceStart(l, -v.lead))
	}
	return trBDI(l, "Not judged")
}
