// Package nrql reads New Relic's NRQL alert conditions and works out, from
// the answers of their own query asked over the past, when they would have
// opened and closed incidents (docs/design/newrelic.md). Everything here
// follows New Relic's documentation; nothing was checked against an
// account.
package nrql

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxQuery is how long a condition's query, and the query asked of its
// history, may be.
const MaxQuery = 4 << 10

type kind int

const (
	word   kind = iota // a keyword, a name or a number
	text               // a string in single quotes
	quoted             // a name in backticks
	punct              // one character of an operator
)

type token struct {
	kind kind
	s    string // as written, quotes included
	// space says white space or a comment came before it: what keeps the
	// query rebuilt from the tokens reading as it did.
	space bool
}

// is reports whether the token is the word kw, without regard to case.
func (t token) is(kw string) bool { return t.kind == word && strings.EqualFold(t.s, kw) }

// name is a word's text, or a backticked name's without its backticks.
func (t token) name() string {
	if t.kind == quoted {
		return t.s[1 : len(t.s)-1]
	}
	return t.s
}

const puncts = "()[],=!<>+-*/%:."

// lex reads a query into its tokens, comments dropped. What it doesn't
// read, an unfinished string or comment among it, is an error: a query is
// read whole or not at all.
func lex(q string) ([]token, error) {
	if len(q) > MaxQuery {
		return nil, fmt.Errorf("its query is longer than %d bytes", MaxQuery)
	}
	if !utf8.ValidString(q) {
		return nil, errors.New("its query isn't UTF-8")
	}
	var out []token
	space := false
	add := func(k kind, s string) {
		out = append(out, token{k, s, space})
		space = false
	}
	wordRune := func(r rune) bool { return r == '_' || r == '.' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i := 0; i < len(q); {
		c := q[i]
		rest := q[i:]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
			space = true
		case strings.HasPrefix(rest, "--") || strings.HasPrefix(rest, "//"):
			j := strings.IndexByte(rest, '\n')
			if j < 0 {
				j = len(rest)
			}
			i += j
			space = true
		case strings.HasPrefix(rest, "/*"):
			j := strings.Index(rest[2:], "*/")
			if j < 0 {
				return nil, errors.New("its query has a comment that doesn't end")
			}
			i += j + 4
			space = true
		case c == '\'':
			j := 1
			for j < len(rest) && rest[j] != '\'' {
				if rest[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(rest) {
				return nil, errors.New("its query has a string that doesn't end")
			}
			if strings.ContainsFunc(rest[:j+1], unprinted) {
				return nil, errors.New("its query has a character that doesn't show in a string")
			}
			add(text, rest[:j+1])
			i += j + 1
		case c == '`':
			j := strings.IndexByte(rest[1:], '`')
			if j < 0 {
				return nil, errors.New("its query has a name in backticks that doesn't end")
			}
			if j == 0 || strings.ContainsFunc(rest[:j+2], unprinted) {
				return nil, errors.New("its query has a name in backticks that is empty or doesn't show")
			}
			add(quoted, rest[:j+2])
			i += j + 2
		case c == '"':
			return nil, errors.New(`its query has a string in double quotes, which Lapilli doesn't read`)
		case strings.IndexByte(puncts, c) >= 0 && !(c == '.' && len(rest) > 1 && rest[1] >= '0' && rest[1] <= '9'):
			add(punct, rest[:1])
			i++
		default:
			j := 0
			for j < len(rest) {
				r, n := utf8.DecodeRuneInString(rest[j:])
				if !wordRune(r) {
					break
				}
				j += n
			}
			if j == 0 {
				r, _ := utf8.DecodeRuneInString(rest)
				return nil, fmt.Errorf("its query has %q, which Lapilli doesn't read", r)
			}
			// A letter or a digit outside ASCII may fold to one inside it
			// ("ſINCE"), and the clauses are told apart in ASCII.
			if i := strings.IndexFunc(rest[:j], func(r rune) bool { return r >= utf8.RuneSelf }); i >= 0 {
				r, _ := utf8.DecodeRuneInString(rest[i:])
				return nil, fmt.Errorf("its query has %q outside a string or backticks, which Lapilli doesn't read", r)
			}
			add(word, rest[:j])
			i += j
		}
	}
	return out, nil
}

// unprinted is a character that doesn't show: a control or format
// character, or a line or paragraph separator.
func unprinted(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// join writes tokens as they were: a space where white space or a comment
// came between two, and none where none did, so no new comment can start.
func join(ts []token) string {
	var b strings.Builder
	for i, t := range ts {
		if i > 0 && t.space {
			b.WriteByte(' ')
		}
		b.WriteString(t.s)
	}
	return b.String()
}
