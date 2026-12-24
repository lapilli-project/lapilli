package serve

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// A rule rendered from a template, by Helm or Kustomize, is written nowhere
// as it is read: the change recipe finds where its value is set, and says
// where it wrote (docs/design/rendered-changes.md). Lapilli gives it the
// rule and the one value, and keeps what it says.

// renderedChange is what a recipe needs to write a for or a threshold
// where the rule is rendered from.
type renderedChange struct {
	Group      string `json:"group"`
	Name       string `json:"name"`
	BeforeHash string `json:"before_hash"`
	AfterHash  string `json:"after_hash"`
	Field      string `json:"field"` // for or threshold
	Value      string `json:"value"`
	Bound      int    `json:"bound"`
}

// renderedOf is p's, nil for a change a recipe can't write into what a rule
// is rendered from: anything but a for or a threshold of a Prometheus rule,
// or a for of a Grafana rule, on the git path, or the undo of one.
func renderedOf(p ledger.Proposal) *renderedChange {
	ev := proposalEvidence(p)
	if p.Path != ledger.PathGit || !ev.Rendered || ev.Edit == nil || p.BeforeHash == "" || p.AfterHash == "" {
		return nil
	}
	c := &renderedChange{Group: ev.Edit.Group, Name: ev.Edit.Name, BeforeHash: p.BeforeHash, AfterHash: p.AfterHash}
	switch {
	case p.Kind == ledger.KindFor:
		c.Field, c.Value = "for", rules.Duration(ev.For)
	case p.Kind == ledger.KindThreshold && ev.Value != nil && ev.Bound != nil:
		c.Field, c.Value, c.Bound = "threshold", strconv.FormatFloat(*ev.Value, 'g', -1, 64), *ev.Bound
	case p.Kind == ledger.KindUndo && ev.Back != nil && ev.Back.For != nil:
		c.Field, c.Value = "for", rules.Duration(*ev.Back.For)
	case p.Kind == ledger.KindUndo && ev.Back != nil && ev.Back.Value != nil:
		c.Field, c.Value, c.Bound = "threshold", strconv.FormatFloat(*ev.Back.Value, 'g', -1, 64), ev.Back.Bound
	default:
		return nil
	}
	return c
}

// putBack is the one value the undo of a for or a threshold puts back:
// written as the change was, where the rule is rendered from, or in a file
// whose other lines changed since.
type putBack struct {
	For   *time.Duration `json:"for_ns,omitempty"`
	Bound int            `json:"bound,omitempty"`
	Value *float64       `json:"value,omitempty"`
}

// undoOf is the evidence of the undo of p, an applied change: with the
// value it puts back, for a for or a threshold on the git path, read from
// the rule in the file as it was.
func (s *Server) undoOf(p ledger.Proposal) evidence {
	ev := proposalEvidence(p)
	uev := evidence{Edit: ev.Edit}
	if p.Path != ledger.PathGit || p.BeforeHash == "" || p.Kind != ledger.KindFor && p.Kind != ledger.KindThreshold {
		return uev
	}
	was, err := s.parserOf("")([]byte(p.Backup))
	if err != nil {
		return uev
	}
	i := slices.IndexFunc(was, func(r rules.Rule) bool { return hashOf(p, r) == p.BeforeHash })
	if i < 0 {
		return uev
	}
	switch r := was[i]; {
	case p.Kind == ledger.KindFor:
		uev.Back = &putBack{For: &r.For}
	case ev.Bound != nil:
		if b, ok := boundAt(r, *ev.Bound); ok {
			uev.Back = &putBack{Bound: b.At, Value: &b.Value}
		}
	}
	uev.Rendered = ev.Rendered && uev.Back != nil
	return uev
}

func boundAt(r rules.Rule, at int) (rules.Bound, bool) {
	bs := r.Bounds()
	i := slices.IndexFunc(bs, func(b rules.Bound) bool { return b.At == at })
	if i < 0 {
		return rules.Bound{}, false
	}
	return bs[i], true
}

// in is the rule now with the value put back, and data, the document it is
// in, with it written. edit says which rule.
func (b putBack) in(data []byte, now rules.Rule, edit rules.Edit) (rules.Rule, []byte, error) {
	e := rules.Edit{Name: edit.Name, Group: edit.Group, UID: edit.UID}
	if b.For != nil {
		want := now
		want.For, e.For = *b.For, b.For
		out, err := rules.EditDoc(data, e)
		return want, out, err
	}
	at, ok := boundAt(now, b.Bound)
	if !ok || b.Value == nil {
		return now, nil, rules.ErrNotEditable
	}
	out, err := rules.EditThreshold(data, now, e, at, *b.Value)
	return now.WithBound(at, *b.Value), out, err
}

// writtenInto is where a recipe says it wrote a rendered rule's value: of a
// chart, the values key and the template that reads it; of Kustomize's
// files, the place in one (spec.groups[0].rules[1].for).
type writtenInto struct {
	File     string `json:"file"`
	Key      string `json:"key"`
	Template string `json:"template,omitempty"`
	Line     int    `json:"line,omitempty"`
	// Added says no values file set the key before.
	Added bool `json:"added,omitempty"`
	// Shared are the other environments it changes the rule in.
	Shared []string `json:"shared,omitempty"`
}

var envName = regexp.MustCompile(`^[0-9]{0,3}$`)

var writtenKey = regexp.MustCompile(`^[A-Za-z0-9_.\[\]-]{1,500}$`)

// repoPath reports whether s is a path inside a repository, of printable
// text.
func repoPath(s string) bool {
	printable := func(c rune) bool { return !unicode.IsControl(c) && !unicode.Is(unicode.Cf, c) }
	return s != "" && len(s) <= 500 && path.Clean(s) == s && !path.IsAbs(s) && s != ".." && !strings.HasPrefix(s, "../") &&
		strings.IndexFunc(s, func(c rune) bool { return !printable(c) }) < 0
}

// check refuses what a recipe can't have written.
func (w writtenInto) check() error {
	switch {
	case !repoPath(w.File) || !writtenKey.MatchString(w.Key):
		return bad("written says the file, as a path of the repository, and the key or place in it, such as alerts.checkout.for")
	case w.Template != "" && !repoPath(w.Template) || w.Line < 0 || w.Line > 10_000_000:
		return bad("written's template is a path of the repository, its line a number")
	case len(w.Shared) > 20:
		return bad("written's shared names 20 environments at most")
	}
	for _, e := range w.Shared {
		if !envName.MatchString(e) {
			return bad("written's shared names environments by their number")
		}
	}
	return nil
}

// withWritten is p's evidence with where it was written.
func withWritten(p ledger.Proposal, w writtenInto) (json.RawMessage, error) {
	ev := proposalEvidence(p)
	ev.Written = &w
	return json.Marshal(ev)
}
