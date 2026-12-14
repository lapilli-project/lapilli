package rules

import (
	"slices"
	"strings"
)

// A group is what is inside the brackets of an operand of arithmetic.
type group struct{ lo, hi int }

// groups are, of a PromQL expression that is arithmetic (+, -, *, /, %, ^,
// atan2, or a sign) and compares nothing outside brackets, the operands that
// are brackets and nothing else, a sign before them or not: (a > 1) * 100,
// -(a > 1), (a > 1) * on (job) group_left (team) info. Arithmetic returns a
// series only where each vector under it has one, so the whole holds nowhere
// such an operand doesn't. Nil for any other expression, a function's
// argument among them: what a function or an aggregation makes of the series
// it is given isn't read here.
func groups(expr string) []group {
	var cuts [][2]int // each binary operator, from and to
	signed := false
	depth := 0
	operand := false // what came last is an operand, as setOps has it
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			for ; j < len(expr) && expr[j] != c; j++ {
				if expr[j] == '\\' && c != '`' {
					j++
				}
			}
			if j >= len(expr) {
				return nil
			}
			i, operand = j, true
		case c == '(' || c == '[' || c == '{':
			depth++
			operand = false
		case c == ')' || c == ']' || c == '}':
			if depth--; depth < 0 {
				return nil
			}
			operand = true
		case depth > 0:
		case c == '>' || c == '<' || c == '=' || c == '!':
			return nil
		case c == '*' || c == '/' || c == '%' || c == '^' || (c == '+' || c == '-') && operand:
			cuts = append(cuts, [2]int{i, i + 1})
			operand = false
		case c == '+' || c == '-':
			signed = true
		case isWordByte(c):
			j := i
			for j < len(expr) && isWordByte(expr[j]) {
				j++
			}
			word := strings.ToLower(expr[i:j])
			// 1e-3 and 2E+6 are one number.
			if c >= '0' && c <= '9' && strings.HasSuffix(word, "e") && j+1 < len(expr) && (expr[j] == '-' || expr[j] == '+') && expr[j+1] >= '0' && expr[j+1] <= '9' {
				for j++; j < len(expr) && isWordByte(expr[j]); j++ {
				}
			}
			switch {
			case word == "atan2" && operand:
				cuts = append(cuts, [2]int{i, j})
				operand = false
			default:
				operand = word != "offset" && word != "bool"
			}
			i = j - 1
		case c == '.':
		}
	}
	if depth != 0 || len(cuts) == 0 && !signed {
		return nil
	}
	var out []group
	start := 0
	for k := 0; k <= len(cuts); k++ {
		end := len(expr)
		if k < len(cuts) {
			end = cuts[k][0]
		}
		at := skipSpace(expr[:end], start)
		if k > 0 {
			at = skipMatching(expr[:end], at)
		}
		for at < end && (expr[at] == '+' || expr[at] == '-') {
			at = skipSpace(expr[:end], at+1)
		}
		// The bracket is matched from the operand, not from the expression's
		// start, which an operand a time would read over and over.
		if at < end && expr[at] == '(' {
			if shut := at + closing(expr[at:end], 0); shut > at && blank(expr[shut+1:end]) {
				out = append(out, group{at + 1, shut})
			}
		}
		if k < len(cuts) {
			start = cuts[k][1]
		}
	}
	return out
}

// skipMatching is where an operand starts after its operator's matching:
// on (...) or ignoring (...), then group_left or group_right, with labels or
// not.
func skipMatching(expr string, at int) int {
	for _, words := range [][]string{{"on", "ignoring"}, {"group_left", "group_right"}} {
		word, rest := leadingWord(expr[at:])
		if !slices.Contains(words, strings.ToLower(word)) {
			return at
		}
		next := skipSpace(expr, len(expr)-len(rest))
		if next < len(expr) && expr[next] == '(' {
			shut := closing(expr[next:], 0)
			if shut < 0 {
				return at
			}
			shut += next
			after := skipSpace(expr, shut+1)
			// group_left (x) is labels; group_left alone before an operand
			// in brackets is followed by that operand.
			if words[0] == "group_left" && after >= len(expr) {
				return next
			}
			next = after
		}
		at = next
	}
	return at
}

// nothing is an expression that returns no series, written in the place of a
// value that would hold a condition whatever its numbers.
const nothing = "(vector(0) > vector(1))"

// A narrowing is what narrowed finds beside what it writes.
type narrowing struct {
	// stood are where, in the whole expression, the comparisons are that a
	// value taken out can stand in for.
	stood [][2]int
	// refused is that a value would be taken out under an or with on or
	// ignoring, wherever it is: nothing can be said of the whole then.
	refused bool
}

// narrowed is a PromQL expression, at off in the whole, as it holds by its
// comparisons alone: each value under or that would hold it written as
// nothing, so that it returns no label set the expression doesn't. free is
// that it can hold with no comparison holding. ok is false when no
// comparison holds it: a value alone, or unless with nothing compared on its
// left. A value taken out under an or with on or ignoring can let through a
// label set the expression doesn't have: that is refused.
func (n *narrowing) narrowed(expr string, off, depth int) (out string, free, ok bool) {
	lo, hi, fine := trimmed(expr)
	if !fine || lo >= hi || depth > maxDepth {
		return expr, true, false
	}
	// part is narrowed of the text from a to b.
	part := func(a, b int) (string, bool, bool) { return n.narrowed(expr[a:b], off+a, depth+1) }
	if expr[lo] == '(' && closing(expr, lo) == hi-1 {
		in, free, ok := part(lo+1, hi-1)
		return expr[:lo+1] + in + expr[hi-1:], free, ok
	}
	ops, fine := setOps(expr)
	if !fine {
		return expr, true, false
	}
	// Each operand, and what it is written as.
	var b strings.Builder
	at := 0
	changed := false
	write := func(from, to int, text string) {
		b.WriteString(expr[at:from])
		b.WriteString(text)
		changed = changed || text != expr[from:to]
		at = to
	}
	done := func() string { return b.String() + expr[at:] }
	if len(ops) == 0 {
		if _, ok := compared(expr); ok {
			return expr, false, true
		}
		free = true
		for _, g := range groups(expr) {
			// A value under arithmetic holds back only, as under and.
			if in, f, held := part(g.lo, g.hi); held {
				write(g.lo, g.hi, in)
				free, ok = free && f, true
			}
		}
		return done(), free, ok
	}
	spans := [][2]int{{0, ops[0].at}}
	for i, o := range ops {
		end := len(expr)
		if i+1 < len(ops) {
			end = ops[i+1].at
		}
		spans = append(spans, [2]int{o.end, end})
	}
	for _, s := range spans {
		if lo, hi, _ := trimmed(expr[s[0]:s[1]]); lo >= hi {
			return expr, true, false
		}
	}
	if slices.ContainsFunc(ops, func(o setOp) bool { return o.word == "or" }) {
		start, matched := 0, false
		var sides, compares [][2]int
		for _, o := range ops {
			if o.word == "or" {
				sides = append(sides, [2]int{start, o.at})
				matched = matched || o.end > o.at+len("or")
				start = o.end
			}
		}
		for _, s := range append(sides, [2]int{start, len(expr)}) {
			in, f, held := part(s[0], s[1])
			if held {
				compares = append(compares, [2]int{off + s[0], off + s[1]})
			} else {
				in, f = " "+nothing+" ", true
			}
			write(s[0], s[1], in)
			free, ok = free || f, ok || held
		}
		if free {
			n.stood = append(n.stood, compares...)
		}
		n.refused = n.refused || ok && matched && changed
		return done(), free, ok
	}
	free = true
	for i, s := range spans {
		if i > 0 && ops[i-1].word == "unless" {
			continue // what holds it back, as it is
		}
		if in, f, held := part(s[0], s[1]); held {
			write(s[0], s[1], in)
			free, ok = free && f, true
		}
	}
	return done(), free, ok
}
