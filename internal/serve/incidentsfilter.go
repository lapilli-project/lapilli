package serve

import "strconv"

// incidentFilters is what the incidents list is picked by, in the one
// filter pattern (docs/design/ui.md): a chip for each filter in effect,
// and the few values it is read by as links, each the list picked by that
// value alone with the others kept.
func (s *Server) incidentFilters(c pageCtx, v *incidentsView) {
	wk, wkn := "", strconv.Itoa(v.Weeks)
	if v.Week != "" {
		wk, wkn = v.Week, ""
		if c.Weeks != 0 {
			wkn = strconv.Itoa(c.Weeks)
		}
	}
	href := func(source, signal, state string) string {
		return c.Link("/incidents", "weeks", wkn, "week", wk, "source", source, "signal", signal, "state", state)
	}
	src := facet{Param: "source", Name: "Of", Instant: true, Links: []facetLink{
		{Label: "all", Href: href("", "", v.State), Current: v.Source == "", Count: -1},
		{Label: "written down", Href: href("written", "", v.State), Current: v.Source == "written", Count: -1},
		{Label: "user impact", Href: href("impact", "", v.State), Current: v.Source == "impact", Count: -1}}}
	v.Facets = append(v.Facets, src)
	if v.Source == "impact" && len(v.Signals) > 0 {
		sig := facet{Param: "signal", Name: "Signal", Instant: true, Links: []facetLink{{Label: "all", Href: href("impact", "", v.State), Current: v.Signal == "", Count: -1}}}
		for _, x := range v.Signals {
			sig.Links = append(sig.Links, facetLink{Label: x, Raw: true, Href: href("impact", x, v.State), Current: v.Signal == x, Count: -1})
		}
		v.Facets = append(v.Facets, sig)
	}
	var stateText string
	if j := v.Judged; j.Total > 0 {
		st := facet{Param: "state", Name: "How they were caught", Instant: true, Links: []facetLink{
			{Label: "all", Href: href(v.Source, v.Signal, ""), Current: v.State == "", Count: j.Total},
			{Label: "✓ caught", Href: href(v.Source, v.Signal, "caught"), Current: v.State == "caught", Count: j.Caught},
			{Label: "◐ only noisy rules caught it", Href: href(v.Source, v.Signal, "noisy"), Current: v.State == "noisy", Count: j.NoisyOnly},
			{Label: "✕ missed", Href: href(v.Source, v.Signal, "missed"), Current: v.State == "missed", Count: j.Missed}}}
		if j.Unreplayed > 0 {
			st.Links = append(st.Links, facetLink{Label: "? before what was backtested", Href: href(v.Source, v.Signal, "unreplayed"), Current: v.State == "unreplayed", Count: j.Unreplayed})
		}
		v.Facets = append(v.Facets, st)
		for _, l := range st.Links {
			if l.Current && v.State != "" {
				stateText = l.Label
			}
		}
	}
	if v.Week != "" {
		v.Chips = append(v.Chips, chip{Group: "Week of", Value: v.Week, Raw: true, Href: c.Link("/incidents", "source", v.Source, "signal", v.Signal, "state", v.State)})
	}
	if v.Source != "" {
		label := map[string]string{"written": "written down", "impact": "user impact"}[v.Source]
		v.Chips = append(v.Chips, chip{Group: "Of", Value: label, Href: href("", "", v.State)})
	}
	if v.Signal != "" {
		v.Chips = append(v.Chips, chip{Group: "Signal", Value: v.Signal, Raw: true, Href: href("impact", "", v.State)})
	}
	if stateText != "" {
		v.Chips = append(v.Chips, chip{Group: "How they were caught", Value: stateText, Href: href(v.Source, v.Signal, "")})
	}
	v.Clear = href("", "", "")
	if v.Week != "" {
		// The week is a filter too: clearing all takes it away.
		v.Clear = c.Link("/incidents", "weeks", wkn, "week", "", "source", "", "signal", "", "state", "")
	}
}
