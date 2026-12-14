package rendered

import (
	"slices"
	"strconv"

	"lapilli.dev/internal/rules"
)

// Kustomize says nothing of where a line it builds came from, so the places
// of the named files that write the field are each tried, and the build
// says which sets it (docs/design/rendered-changes.md, step 2).

// Candidate is one place to try: a named file with the value written there.
type Candidate struct {
	File    string `json:"file"`
	Key     string `json:"key"`
	Line    int    `json:"line"`
	Content string `json:"content"`
}

// Candidates are what `lapilli rendered places` prints.
type Candidates struct {
	Candidates []Candidate `json:"candidates"`
}

// MakeCandidates finds the rule in what each environment builds, and lists
// the places of the named files of those environments that write its field.
func MakeCandidates(in Input) (Candidates, error) {
	var out Candidates
	if err := in.check(false); err != nil {
		return out, err
	}
	matches, err := find(in)
	if err != nil {
		return out, err
	}
	s := rules.Sought{Name: in.Change.Name, Group: in.Change.Group, Field: in.Change.Field, Value: in.Change.Value, Bound: in.Change.Bound}
	if s.Field == "threshold" {
		var ok bool
		for _, b := range matches[0].rule.Bounds() {
			if b.At == s.Bound {
				s.Before, ok = b.Value, true
			}
		}
		if !ok {
			return out, refuse("the rule as built has no number where the proposal changes one")
		}
	}
	var files []string
	for _, m := range matches {
		for _, f := range m.env.Values {
			if !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
	}
	size := 0
	for _, f := range files {
		data, err := repoFile(in.Repo, f, rules.MaxValuesFile)
		if err != nil {
			return out, refuse("the file %s of RENDER_PATCHES can't be read: %v", f, err)
		}
		places, err := rules.WritePlaces(data, s)
		if err != nil {
			return out, refuse("the file %s: %v", f, err)
		}
		for _, p := range places {
			size += len(p.Data)
			out.Candidates = append(out.Candidates, Candidate{File: f, Key: p.Key, Line: p.Line, Content: string(p.Data)})
			if len(out.Candidates) > rules.MaxWritePlaces || size > MaxOutput {
				return out, refuse("the files of RENDER_PATCHES write the rule's %s in more than %s places", s.Field, strconv.Itoa(rules.MaxWritePlaces))
			}
		}
	}
	if len(out.Candidates) == 0 {
		what := "for"
		if s.Field == "threshold" {
			what = "expr with that number"
		}
		return out, refuse("no file in RENDER_PATCHES writes the rule's %s: nothing is added, so write it where it belongs by hand", what)
	}
	return out, nil
}
