package rules

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// maxBack is the most an offset may reach once moved back (LogQLBack): a
// century, far past any look-back Loki keeps and far short of overflowing a
// time.Duration (about 292 years).
const maxBack = 100 * 365 * 24 * time.Hour

// LogQLBack is a LogQL metric expression with every range moved back by o:
// [r] becomes [r] offset o, and o is added to an offset a range has. A
// range aggregation at t with an offset o reads the lines in (t-o-r, t-o]
// (Loki 3.7.11, pkg/logql/range_vector.go: the iterator slides its window
// over start-offset to end-offset and stamps each point at the window's end
// plus the offset), which is what an instant query at t-o reads, so the
// answer's point at t is the evaluation at t-o (states.md, section 12).
// Nothing else in a metric query reads the time asked: vector(s) is s at
// any time.
//
// It is made of the text, not of what parsedLogQL reads of it, which is a
// form to compare and not LogQL: every [ outside a string, a # comment and
// a stream selector's braces is a range, and an offset follows its
// bracket. The expression has to be read as a metric query by parsedLogQL
// first, and what is made has to be read by it too, with every range's
// offset what it was and o more (so a form of range the rewrite doesn't know
// is refused, not guessed). The offset is written in milliseconds (15432ms),
// which Loki's lexer reads, so o and any offset it is added to must be whole
// milliseconds. why says what stopped it when it didn't, and expr is then
// as it was.
func LogQLBack(expr string, o time.Duration) (moved, why string) {
	switch {
	case o <= 0 || o%time.Millisecond != 0 || o > maxBack:
		return expr, "an offset that isn't a whole number of milliseconds, or isn't past zero"
	}
	if _, ok := parsedLogQL(expr); !ok {
		return expr, "an expression Lapilli doesn't read as LogQL"
	}
	text, ok := LogQLText(expr)
	if !ok {
		return expr, "a // or /* comment, or a ' outside a string"
	}
	var b strings.Builder
	var quote byte
	braces, last := 0, 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0 && c == '\\' && quote != '`':
			i++
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '{':
			braces++
		case c == '}':
			braces--
		case braces > 0:
		case c == '[':
			end := strings.IndexByte(text[i:], ']')
			if end < 0 {
				return expr, "an expression that doesn't read"
			}
			at := i + end + 1
			off, after, why := offsetAfter(text, at)
			if why != "" {
				return expr, why
			}
			if after > at && strings.ContainsAny(text[at:after], "+-") {
				return expr, "an offset with a sign"
			}
			total := off + o
			if total%time.Millisecond != 0 || total > maxBack {
				return expr, "an offset that isn't a whole number of milliseconds, or reaches past what is kept"
			}
			// What stands between the range and where its offset ends is
			// written again, with the offset: a comment in it goes.
			b.WriteString(expr[last:at])
			b.WriteString(" offset " + strconv.FormatInt(total.Milliseconds(), 10) + "ms")
			last = after
			i = after - 1
		}
	}
	b.WriteString(expr[last:])
	moved = b.String()
	// Read back: the same ranges, each with its offset and o more.
	if _, ok := parsedLogQL(moved); !ok {
		return expr, "an expression that isn't read once moved"
	}
	if want, got := rangeOffsets(expr), rangeOffsets(moved); len(want) != len(got) {
		return expr, fmt.Sprintf("%d ranges read, %d once moved", len(want), len(got))
	} else {
		for i := range want {
			if got[i] != want[i]+o {
				return expr, "a range whose offset isn't the one it had and o more"
			}
		}
	}
	return moved, ""
}

// LogQLBackable says why LogQLBack can't move expr back, whatever the offset
// (within a minute): "" when it can.
func LogQLBackable(expr string) string {
	_, why := LogQLBack(expr, time.Millisecond)
	return why
}

// rangeOffsets are the offsets of the ranges of a metric expression, in the
// order they are written, 0 for a range with none.
func rangeOffsets(expr string) []time.Duration {
	text, ok := LogQLText(expr)
	if !ok {
		return nil
	}
	var out []time.Duration
	var quote byte
	braces := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0 && c == '\\' && quote != '`':
			i++
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '{':
			braces++
		case c == '}':
			braces--
		case braces > 0:
		case c == '[':
			end := strings.IndexByte(text[i:], ']')
			if end < 0 {
				return nil
			}
			off, after, _ := offsetAfter(text, i+end+1)
			out = append(out, off)
			i = after - 1
		}
	}
	return out
}

// RangeOffsets is rangeOffsets, for test/parsediff, which compares it with
// the offsets Loki's parser reads.
func RangeOffsets(expr string) []time.Duration { return rangeOffsets(expr) }

// AskedPhase is where the replay evaluates the rule's group within its
// interval: Phase, except for a Loki rule whose expression can't be moved
// back by an offset (LogQLBack), which Loki can only be asked off its grid
// at the cost of a request a millisecond: it is asked, as before, at its
// place truncated to the second (states.md, section 12).
func (r Rule) AskedPhase() time.Duration {
	if r.Logs != "" && r.Graph == nil && r.Phase%time.Second != 0 && LogQLBackable(r.Expr) != "" {
		return r.Phase / time.Second * time.Second
	}
	return r.Phase
}
