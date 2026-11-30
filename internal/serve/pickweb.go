package serve

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Facets with counts for the lists that aren't the rules (docs/design/ui.md):
// the proposals, the tasks. As the rules list has them: values of a facet
// ORed, facets ANDed, each value counted as the list would show it picked
// alone in its facet with what the others pick; a chip for each value in
// effect; one GET form, its result a URL to keep.

// pickFacet is a facet of such a list: its parameter, its name and its
// values with their labels (texts to translate). def are the values picked
// when the URL doesn't name the facet (the open ones, say); with def, "all"
// picks none, so that a form with none ticked is all of them, not def.
// aliases are values the URL may give for some of the values (open: the
// states not finished with), and raw, values the URL may give that the
// facet doesn't offer but its items have (a state of its own, from an
// older link), each offered as it is once picked. A value it doesn't know
// is left out, never shown; one named with none it knows is its default,
// or, with none, matches no item, as an older link to a state there is no
// such of did. A scope is no facet of its own: what it picks (ids, each a
// positive number) is picked by the database before the list is counted,
// as the team is; it has no checkboxes, but a chip a value, and its values
// are carried on every link and by the form. A flag is a scope of one
// value, 1 (stale=1), picked by the page rather than the database: no
// checkboxes, a chip that says its one label, and carried as a scope is.
type pickFacet struct {
	param, name       string
	values, labels    []string
	def               []string
	aliases           map[string][]string
	raw               []string
	none, scope, flag bool
	// instant says the list is read by a few values at once: drawn as
	// links, each the list picked by that value alone, with "all" before
	// them, and not as boxes in the form (docs/design/ui.md, "One filter
	// pattern for every list").
	instant bool
	// defLabel is the text of the link that picks def, when it is several
	// values: the open ones.
	defLabel string
}

// picksOf reads what a list's URL picks in each facet: values it offers,
// its aliases' values, and its raw values, each once, maxValues at most;
// def when the facet isn't named, and "all" none, so every item. What else
// it gives is left out, never shown: named with nothing else, the facet is
// its default, or, for one with none, matches no item.
func picksOf(q url.Values, fs []pickFacet) picks {
	p := picks{}
	for _, f := range fs {
		vs, named := q[f.param]
		if f.flag {
			if slices.Contains(vs, "1") {
				p[f.param] = []string{"1"}
			}
			continue
		}
		if f.scope {
			for _, v := range vs {
				if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
					if x := strconv.FormatInt(n, 10); !slices.Contains(p[f.param], x) && len(p[f.param]) < maxValues {
						p[f.param] = append(p[f.param], x)
					}
				}
			}
			continue
		}
		if !named && f.def != nil {
			p[f.param] = slices.Clone(f.def)
			continue
		}
		var got []string
		add := func(x string) {
			if !slices.Contains(got, x) && len(got) < maxValues {
				got = append(got, x)
			}
		}
		known, unknown := false, false
		for _, v := range vs {
			v = strings.ToLower(strings.TrimSpace(v))
			switch {
			case slices.Contains(f.values, v), slices.Contains(f.raw, v):
				add(v)
			case f.aliases[v] != nil:
				for _, x := range f.aliases[v] {
					add(x)
				}
			case v == "all" && f.def != nil:
			default:
				unknown = true
				continue
			}
			known = true
		}
		switch {
		case known || !unknown:
			p[f.param] = got
		case f.none:
			p[f.param], p[noneOf(f.param)] = nil, []string{"1"}
		default:
			p[f.param] = slices.Clone(f.def)
		}
	}
	return p
}

// noneOf is where picks says a facet matches no item.
func noneOf(param string) string { return "\x00none:" + param }

// none reports whether a facet picks no item: named in the URL with no
// value it knows, for a facet whose unknown values match none.
func (p picks) none(param string) bool { return p[noneOf(param)] != nil }

// pickURL is a list's page, path, for what is picked, with the page
// context: a facet picking its default left out, one with a default
// picking none given as all.
func pickURL(path string, c pageCtx, fs []pickFacet, p picks) string {
	q := url.Values{}
	if c.TeamSet {
		q.Set("team", c.Team)
	}
	if c.Weeks != 0 {
		q.Set("weeks", strconv.Itoa(c.Weeks))
	}
	for _, f := range fs {
		vs := p[f.param]
		switch {
		case f.def != nil && sameSet(vs, f.def):
		case f.def != nil && len(vs) == 0:
			q.Set(f.param, "all")
		default:
			q[f.param] = slices.Clone(vs)
		}
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}

// pickView is what a list shows of its facets: each, counted; a chip for
// each value in effect; the form's hidden fields and where Clear goes.
type pickView struct {
	Action string
	Facets []facet
	Chips  []chip
	Hidden []field
	Clear  string
	// Active says a filter but the facets' defaults is in effect.
	Active bool
}

// pickItems works out a list's facets over its n items, values giving an
// item's values in a facet and weight how many items it stands for (a
// count of them, as the database groups them): the items shown, in their
// order, and the view of the facets, for the list at path with the page
// context c.
func pickItems(path string, c pageCtx, fs []pickFacet, p picks, n int, values func(i int, param string) []string, weight func(i int) int) ([]int, pickView) {
	in := func(i int, f pickFacet) bool {
		if f.scope || f.flag {
			return true // picked before
		}
		if p.none(f.param) {
			return false
		}
		want := p[f.param]
		return len(want) == 0 || slices.ContainsFunc(values(i, f.param), func(v string) bool { return slices.Contains(want, v) })
	}
	counts := map[string]map[string]int{}
	var shown []int
	for i := 0; i < n; i++ {
		all := true
		for _, f := range fs {
			all = all && in(i, f)
		}
		if all {
			shown = append(shown, i)
		}
		for _, f := range fs {
			if f.scope || f.flag {
				continue
			}
			but := true
			for _, g := range fs {
				if g.param != f.param && !in(i, g) {
					but = false
					break
				}
			}
			if !but {
				continue
			}
			if counts[f.param] == nil {
				counts[f.param] = map[string]int{}
			}
			vs := values(i, f.param)
			for k, v := range vs {
				if !slices.Contains(vs[:k], v) { // a value an item has twice counts once
					counts[f.param][v] += weight(i)
				}
			}
		}
	}
	return shown, facetView(path, c, fs, p, counts)
}

// facetView is a list's facets, each value with its count, counts[param]
// [value], and a chip for each value in effect; the form's hidden fields
// and where Clear goes, for the list at path with the page context c.
func facetView(path string, c pageCtx, fs []pickFacet, p picks, counts map[string]map[string]int) pickView {
	v := pickView{Action: path, Hidden: c.hidden()}
	for _, f := range fs {
		if f.scope || f.flag {
			for _, x := range p[f.param] {
				v.Hidden = append(v.Hidden, field{f.param, x})
			}
			continue
		}
		fc := facet{Param: f.param, Name: f.name, Instant: f.instant}
		values, labels := slices.Clone(f.values), slices.Clone(f.labels)
		// A raw value picked is offered as it is, so that it can be
		// unticked.
		for _, x := range p[f.param] {
			if !slices.Contains(values, x) {
				values, labels = append(values, x), append(labels, x)
			}
		}
		for i, x := range values {
			fc.Options = append(fc.Options, facetOption{Value: x, Label: labels[i], Count: counts[f.param][x], Checked: slices.Contains(p[f.param], x)})
		}
		if f.instant {
			// Not boxes in the form: what it picks is carried by it.
			fc.Links = instantLinks(path, c, fs, p, f, fc.Options)
			v.Facets = append(v.Facets, fc)
			if len(p[f.param]) == 0 && f.def != nil {
				v.Hidden = append(v.Hidden, field{f.param, "all"})
			}
			for _, x := range p[f.param] {
				v.Hidden = append(v.Hidden, field{f.param, x})
			}
			continue
		}
		v.Facets = append(v.Facets, fc)
		if f.def != nil {
			// A form with none ticked is all of them, not the default.
			v.Hidden = append(v.Hidden, field{f.param, "all"})
		}
	}
	// The team's chip gives all teams.
	if c.Team != "" {
		all := c
		all.Team, all.TeamSet = "", true
		v.Chips = append(v.Chips, chip{Group: "Team", Value: c.Team, Raw: true, Href: pickURL(path, all, fs, p)})
	}
	for _, f := range fs {
		if f.def != nil && sameSet(p[f.param], f.def) {
			continue // as the page is unless asked: no chip
		}
		for _, x := range p[f.param] {
			label := x
			if i := slices.Index(f.values, x); i >= 0 {
				label = f.labels[i]
			}
			switch {
			case f.scope:
				label = "#" + x
			case f.flag:
				label = f.labels[0]
			}
			q := picks{}
			for _, g := range fs {
				q[g.param] = p[g.param]
			}
			q[f.param] = slices.DeleteFunc(slices.Clone(p[f.param]), func(w string) bool { return w == x })
			v.Chips = append(v.Chips, chip{Group: f.name, Value: label, Raw: f.scope, Href: pickURL(path, c, fs, q)})
		}
	}
	v.Active = len(v.Chips) > 0 && !(len(v.Chips) == 1 && c.Team != "")
	// Clear: every facet picking all, the context kept.
	none := picks{}
	for _, f := range fs {
		none[f.param] = nil
	}
	v.Clear = pickURL(path, c, fs, none)
	return v
}

// instantLinks are an instant facet's links: all of them, then each value
// alone, the other facets' picks kept. The current one is the value the
// facet picks alone, or "all" when it picks none.
func instantLinks(path string, c pageCtx, fs []pickFacet, p picks, f pickFacet, opts []facetOption) []facetLink {
	with := func(vs []string) string {
		q := picks{}
		for _, g := range fs {
			q[g.param] = p[g.param]
		}
		q[f.param] = vs
		return pickURL(path, c, fs, q)
	}
	// All of them aren't counted: a value the list has and doesn't offer
	// would be left out of the sum.
	out := []facetLink{{Label: "all", Href: with(nil), Current: len(p[f.param]) == 0, Count: -1}}
	if len(f.def) > 1 && f.defLabel != "" {
		n := 0
		for _, o := range opts {
			if slices.Contains(f.def, o.Value) {
				n += o.Count
			}
		}
		out = append(out, facetLink{Label: f.defLabel, Href: with(f.def), Current: sameSet(p[f.param], f.def), Count: n})
	}
	for _, o := range opts {
		out = append(out, facetLink{Label: o.Label, Href: with([]string{o.Value}), Current: len(p[f.param]) == 1 && p[f.param][0] == o.Value, Count: o.Count})
	}
	return out
}
