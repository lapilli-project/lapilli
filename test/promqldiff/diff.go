package promqldiff

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/prometheus/prometheus/promql/parser"
)

// semantic matches the errors of Prometheus's parser that are not of its
// grammar but of its checks of types, arguments, names and numbers: what
// the history refuses of a rule that Lapilli reads by its grammar.
var semantic = regexp.MustCompile(`unknown function|expected type|argument\(s\)|is experimental|` +
	`bool modifier can only|comparisons between scalars|no grouping allowed|set operator|set operations|` +
	`must contain at least one non-empty matcher|binary expression must contain only|vector matching only|` +
	`filling in missing|binop fill|only \+ and - operators|unary expression only|subquery is only allowed|` +
	`ranges only allowed|offset modifier must be preceded|@ modifier must be preceded|` +
	`out of bounds for @|duration out of range|error parsing number|zero range|` +
	`may not be set multiple times|must not occur in ON and GROUP|metric name must not be set twice|` +
	`expected number literal or duration|duration must be greater|is not enabled|wrong number of arguments|no arguments for aggregate|invalid label name|invalid metric name|expression must have a valid|error parsing regexp`)

// scalarOps are the binary operators of e, as facts, that have a scalar
// for an operand: Prometheus reads no matching of them.
func scalarOps(e parser.Expr) map[string]bool {
	out := map[string]bool{}
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		if b, ok := n.(*parser.BinaryExpr); ok && (b.LHS.Type() == parser.ValueTypeScalar || b.RHS.Type() == parser.ValueTypeScalar) {
			f := "bin " + b.Op.String()
			if b.ReturnBool {
				f += " bool"
			}
			out[f] = true
		}
		return nil
	})
	return out
}

// dropMatching takes away the vector matching Lapilli keeps where
// Prometheus has none to keep: the on(...) of a comparison with a scalar,
// which Prometheus reads as no matching at all. Lapilli's reading is the
// finer one: two rules that differ only there are read apart.
func dropMatching(extra, missing []string, scalarOps map[string]bool) ([]string, []string) {
	strip := func(s string) string {
		for _, w := range []string{" on (", " ignoring (", " group_left (", " group_right ("} {
			if i := strings.Index(s, w); i >= 0 {
				s = s[:i]
			}
		}
		return s
	}
	for i := 0; i < len(extra); i++ {
		if !strings.HasPrefix(extra[i], "bin ") || strip(extra[i]) == extra[i] || !scalarOps[strip(extra[i])] {
			continue
		}
		if j := slices.Index(missing, strip(extra[i])); j >= 0 {
			missing = slices.Delete(missing, j, j+1)
			extra = slices.Delete(extra, i, i+1)
			i--
		}
	}
	return extra, missing
}

// A Diff is one way the two readings of an expression differ.
type Diff struct {
	// Kind: accept (Lapilli reads what Prometheus refuses), refuse
	// (Lapilli refuses what Prometheus reads), facts (both read it, as
	// different facts), or the reader that differs.
	Kind   string
	Expr   string
	Detail string
	// Class is what the difference is, when it is one the README lists:
	// "subset" (Lapilli refuses what it doesn't read, clearly) or
	// "harmless" (Lapilli reads it otherwise, or more, with no effect on
	// what a rule fires or what a backtest says). Empty is a finding: a
	// bug, or a difference not yet looked at. Why says which of the README's.
	Class string
	Why   string
}

func (d Diff) String() string {
	c := d.Class
	if c == "" {
		c = "FINDING"
	}
	return fmt.Sprintf("[%s %s] %s: %q: %s", c, d.Why, d.Kind, d.Expr, d.Detail)
}

// Findings are the differences of expr that are not classed.
func Findings(expr string) []Diff {
	var out []Diff
	for _, d := range Compare(expr) {
		if d.Class == "" {
			out = append(out, d)
		}
	}
	return out
}

// minus is what a holds that b doesn't, as multisets.
func minus(a, b Facts) []string {
	b = slices.Clone(b)
	var out []string
	for _, x := range a {
		if i := slices.Index(b, x); i >= 0 {
			b = slices.Delete(b, i, i+1)
		} else {
			out = append(out, x)
		}
	}
	return out
}

// Compare is every difference between Lapilli's readings of expr and
// Prometheus's.
func Compare(expr string) []Diff {
	var out []Diff
	pe, pok := ParseAny(expr)
	_, perr := Parse(Settings[0].Opts, expr)
	lf, lok, err := LapilliFacts(expr)
	if err != nil && pok {
		out = append(out, Diff{Kind: "harness", Expr: expr, Detail: err.Error()})
	}
	switch {
	case lok && !pok:
		d := Diff{Kind: "accept", Expr: expr, Detail: "Lapilli reads it, Prometheus refuses it: " + perr.Error()}
		switch {
		case semantic.MatchString(perr.Error()):
			d.Class, d.Why = "harmless", "types"
		case strings.Contains(perr.Error(), "in grouping opts"):
			d.Class, d.Why = "harmless", "keyword labels"
		}
		out = append(out, d)
	case !lok && pok:
		// A refusal never reads an expression as something else.
		out = append(out, Diff{Kind: "refuse", Expr: expr, Detail: "Prometheus reads it, Lapilli refuses it", Class: "subset", Why: "refused"})
	case lok && pok:
		pf := PromFacts(pe)
		extra, missing := minus(lf, pf), minus(pf, lf)
		extra, missing = dropMatching(extra, missing, scalarOps(pe))
		if len(extra)+len(missing) > 0 {
			var b strings.Builder
			for _, x := range extra {
				b.WriteString("\n    only Lapilli: " + x)
			}
			for _, x := range missing {
				b.WriteString("\n    only Prometheus: " + x)
			}
			out = append(out, Diff{Kind: "facts", Expr: expr, Detail: b.String()})
		}
	}
	out = append(out, compareReaders(expr, pe, pok)...)
	return out
}
