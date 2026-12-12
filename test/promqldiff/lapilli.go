package promqldiff

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"lapilli.dev/internal/rules"
)

// aggregators are the words Prometheus (3.x, with its experimental ones)
// reads as aggregations.
var aggregators = map[string]bool{
	"sum": true, "min": true, "max": true, "avg": true, "group": true, "stddev": true, "stdvar": true,
	"count": true, "count_values": true, "bottomk": true, "topk": true, "quantile": true,
	"limitk": true, "limit_ratio": true,
}

var binaryOps = map[string]bool{
	"+": true, "-": true, "*": true, "/": true, "%": true, "^": true, "atan2": true,
	"==": true, "!=": true, ">": true, "<": true, ">=": true, "<=": true,
	"and": true, "or": true, "unless": true,
}

// split cuts the form rules.ParsedExpr writes into its tokens: separated by
// one space, none with a space outside its quotes.
func split(form string) ([]string, error) {
	var out []string
	for i := 0; i < len(form); {
		j := i
		for j < len(form) && form[j] != ' ' {
			if form[j] == '"' {
				q, err := strconv.QuotedPrefix(form[j:])
				if err != nil {
					return nil, fmt.Errorf("a string in %q doesn't end", form[i:])
				}
				j += len(q)
				continue
			}
			j++
		}
		out = append(out, form[i:j])
		i = j + 1
	}
	return out, nil
}

// labelList reads a token written ("a","b").
func labelList(tok string) ([]string, bool) {
	if len(tok) < 2 || tok[0] != '(' || tok[len(tok)-1] != ')' {
		return nil, false
	}
	var out []string
	for s := tok[1 : len(tok)-1]; s != ""; {
		v, rest, ok := quoted(s)
		if !ok {
			return nil, false
		}
		out = append(out, v)
		s = rest
		if s != "" {
			if s[0] != ',' {
				return nil, false
			}
			s = s[1:]
		}
	}
	return out, true
}

// quoted reads a name written as the form does: "x" or q"x".
func quoted(s string) (name, rest string, ok bool) {
	s = strings.TrimPrefix(s, "q")
	q, err := strconv.QuotedPrefix(s)
	if err != nil {
		return "", "", false
	}
	v, err := strconv.Unquote(q)
	return v, s[len(q):], err == nil
}

// formMatchers reads a selector's token, {"a"="b",q"my.metric"}: a name
// alone is the metric's.
func formMatchers(tok string) ([]string, bool) {
	if len(tok) < 2 || tok[0] != '{' || tok[len(tok)-1] != '}' {
		return nil, false
	}
	var out []string
	for s := tok[1 : len(tok)-1]; s != ""; {
		name, rest, ok := quoted(s)
		if !ok {
			return nil, false
		}
		switch {
		case rest == "" || rest[0] == ',':
			out = append(out, matcher("__name__", "=", name))
		default:
			var op string
			for _, o := range []string{"=~", "!~", "!=", "="} {
				if strings.HasPrefix(rest, o) {
					op = o
					break
				}
			}
			if op == "" {
				return nil, false
			}
			v, r2, ok := quoted(rest[len(op):])
			if !ok {
				return nil, false
			}
			out = append(out, matcher(name, op, v))
			rest = r2
		}
		s = rest
		if s != "" {
			if s[0] != ',' {
				return nil, false
			}
			s = s[1:]
		}
	}
	return out, true
}

// number reads n:5 and n=0x10, which the form keeps as written.
func number(tok string) (float64, bool) {
	switch {
	case strings.HasPrefix(tok, "n:"):
		v, err := strconv.ParseFloat(tok[2:], 64)
		return v, err == nil
	case strings.HasPrefix(tok, "n="):
		if i, err := strconv.ParseInt(tok[2:], 0, 64); err == nil {
			return float64(i), true
		}
		v, err := strconv.ParseFloat(tok[2:], 64)
		return v, err == nil
	}
	return 0, false
}

// duration reads d:300000000000, in nanoseconds.
func duration(tok string) (string, bool) {
	if !strings.HasPrefix(tok, "d:") {
		return "", false
	}
	return durNS(tok[2:])
}

// LapilliFacts are the facts in the form Lapilli reads expr as
// (rules.ParsedExpr): ok false when it doesn't read it. err is for a form
// this harness can't read, which is a finding of its own.
func LapilliFacts(expr string) (f Facts, ok bool, err error) {
	form, ok := rules.ParsedExpr(expr)
	if !ok {
		return nil, false, nil
	}
	toks, err := split(form)
	if err != nil {
		return nil, true, err
	}
	var out []string
	// ender: the last token ended an operand, so a + or - is a binary one.
	ender := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		next := func() string {
			if i+1 < len(toks) {
				return toks[i+1]
			}
			return ""
		}
		bad := func() (Facts, bool, error) { return nil, true, fmt.Errorf("form %q: unread %q", form, t) }
		wasEnder := ender
		ender = false
		switch {
		case t == "(" || t == ",":
		case t == ")":
			ender = true
		case strings.HasPrefix(t, "{"):
			ms, ok := formMatchers(t)
			if !ok {
				return bad()
			}
			out = append(out, selector(ms))
			ender = true
		case strings.HasPrefix(t, "n:") || strings.HasPrefix(t, "n="):
			v, ok := number(t)
			if !ok {
				return bad()
			}
			out = append(out, num(v))
			ender = true
		case strings.HasPrefix(t, `"`):
			v, err := strconv.Unquote(t)
			if err != nil {
				return bad()
			}
			out = append(out, "str "+strconv.Quote(v))
			ender = true
		case strings.HasPrefix(t, "[d:"):
			// A range, [d:R], or a subquery, [d:R:] or [d:R:d:S].
			in := strings.TrimSuffix(t[1:], "]")
			r, step, sub := strings.Cut(in[2:], ":")
			rd, ok := durNS(r)
			if !ok {
				return bad()
			}
			out = append(out, "range "+rd)
			switch {
			case !sub:
			case step == "":
				out = append(out, "nostep")
			case strings.HasPrefix(step, "d:"):
				sd, ok := durNS(step[2:])
				if !ok {
					return bad()
				}
				out = append(out, "step "+sd)
			default:
				return bad()
			}
			ender = true
		case t == "offset":
			d, ok := duration(next())
			if !ok {
				return bad()
			}
			out = append(out, "offset "+d)
			i++
			ender = true
		case t == "@":
			n := next()
			switch {
			case n == "start()" || n == "end()":
				out = append(out, "at "+n)
			default:
				v, ok := number(n)
				if !ok {
					return bad()
				}
				// Prometheus reads the seconds as milliseconds, rounded.
				out = append(out, "at "+strconv.FormatInt(int64(math.Round(v*1000)), 10))
			}
			i++
			ender = true
		case t == "bool":
			// Added to the operator before it, below.
		case t == "on" || t == "ignoring" || t == "group_left" || t == "group_right":
			// Handled with the operator.
			return bad()
		case binaryOps[t] && (wasEnder || (t != "+" && t != "-")):
			s := "bin " + t
			j := i + 1
			if j < len(toks) && toks[j] == "bool" {
				s += " bool"
				j++
			}
			if j+1 < len(toks) && (toks[j] == "on" || toks[j] == "ignoring") {
				ls, ok := labelList(toks[j+1])
				if !ok {
					return bad()
				}
				// ignoring () is none, as Prometheus prints it, but on () is
				// not.
				if toks[j] == "on" || len(ls) > 0 {
					s += " " + toks[j] + " " + list(ls)
				}
				j += 2
			}
			if j+1 < len(toks) && (toks[j] == "group_left" || toks[j] == "group_right") {
				ls, ok := labelList(toks[j+1])
				if !ok {
					return bad()
				}
				s += " " + toks[j] + " " + list(ls)
				j += 2
			}
			out = append(out, s)
			i = j - 1
		case t == "+" || t == "-":
			// A sign: Prometheus's unary minus, or a number's own.
		case t == "start()" || t == "end()":
			return bad()
		default:
			// A word: a function, an aggregation, or an aggregation's by and
			// without.
			n := next()
			switch {
			case n == "(":
				if aggregators[t] {
					out = append(out, "agg "+t)
				} else {
					out = append(out, "call "+t)
				}
			case (n == "by" || n == "without") && aggregators[t]:
				if i+2 >= len(toks) {
					return bad()
				}
				ls, ok := labelList(toks[i+2])
				if !ok {
					return bad()
				}
				s := "agg " + t
				if len(ls) > 0 || n == "without" {
					s += " " + n + " " + list(ls)
				}
				out = append(out, s)
				i += 2
			default:
				return bad()
			}
		}
	}
	return sorted(out), true, nil
}
