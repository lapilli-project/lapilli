package serve

import (
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"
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
// or a for of a Grafana rule, on the git path.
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
	default:
		return nil
	}
	return c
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
