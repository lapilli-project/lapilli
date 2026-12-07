package rules

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	if len(expr) > maxExpr {
		// Refused whatever the offset, and not kept: the cache's keys stay small.
		return logQLBack(expr, o)
	}
	k := moveKey{expr, o}
	if v, ok := moves.Load(k); ok {
		return v.(moveVal).moved, v.(moveVal).why
	}
	moved, why = logQLBack(expr, o)
	remember(&moves, k, moveVal{moved, why})
	return moved, why
}

func logQLBack(expr string, o time.Duration) (moved, why string) {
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
// (within a minute): "" when it can. It is worked out once for an expression:
// a replay asks it of a rule at every chunk, and a sweep at every number.
func LogQLBackable(expr string) string {
	if len(expr) > maxExpr {
		_, why := logQLBack(expr, time.Millisecond)
		return why
	}
	if v, ok := backable.Load(expr); ok {
		return v.(string)
	}
	_, why := logQLBack(expr, time.Millisecond)
	remember(&backable, expr, why)
	return why
}

// What LogQLBack and LogQLBackable worked out, by expression. Bounded: past
// cacheMax the memory is dropped and begins again.
var (
	backable, moves sync.Map
	cached          atomic.Int64
)

const cacheMax = 4096

type moveKey struct {
	expr string
	o    time.Duration
}

type moveVal struct{ moved, why string }

func remember(m *sync.Map, k, v any) {
	if cached.Add(1) > cacheMax {
		backable.Clear()
		moves.Clear()
		cached.Store(1)
	}
	m.Store(k, v)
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

// CannotBack says why a Loki rule placed to a fraction of a second can't be
// asked where its ruler asks it, on Loki's grid with its ranges moved back
// (replay's lokiBack), whatever the step it is replayed at: "" when it can,
// and for a rule that isn't a Loki ruler's or isn't placed to a fraction. It
// is its expression (LogQLBack), a lag or a place that isn't whole
// milliseconds, which Loki's offset can't say.
func (r Rule) CannotBack() string {
	if r.Logs == "" || r.Graph != nil || r.Phase%time.Second == 0 {
		return ""
	}
	switch {
	case r.Phase%time.Millisecond != 0:
		return "a place that isn't a whole number of milliseconds"
	case r.Lag()%time.Millisecond != 0:
		return "a lag that isn't a whole number of milliseconds"
	}
	return LogQLBackable(r.Expr)
}

// AskedPhase is where the replay at step evaluates the rule's group within
// its interval: Phase, except for a Loki rule that can't be asked off Loki's
// grid by moving its ranges back by an offset (states.md, section 12), which
// is asked, as before, at its place truncated to the second:
//   - its own expression, lag or place can't be moved (CannotBack);
//   - the step isn't whole milliseconds;
//   - another version of it can't be (AtSecond, set by AskInOnePlace), so that
//     the versions of a rule are asked at one place, and a difference
//     between them is the edit's.
func (r Rule) AskedPhase(step time.Duration) time.Duration {
	if r.Logs != "" && r.Graph == nil && r.Phase%time.Second != 0 && (r.AtSecond || step%time.Millisecond != 0 || r.CannotBack() != "") {
		return r.Phase / time.Second * time.Second
	}
	return r.Phase
}

// versionKey is what a rule's versions share across rule sets: the ruler's
// namespace, the group and the name: not the alert's labels, which an edit
// may change, and which the comparisons pair a rule by its name across.
func versionKey(r Rule) string {
	return r.Namespace + "\x00" + r.Group + "\x00" + r.Name
}

// OnePlace is what a set of versions of rules is asked at: the versions of
// one rule, in the sets given or the stints of one run, are asked at one
// place (AskedPhase). Where any version of a rule can't be moved back
// (CannotBack), every version is asked at its place to the second, and why
// says the first reason, by rule key.
type OnePlace map[string]string

// NewOnePlace finds, in the sets of rules given, the rules with a version
// that can't be moved back.
func NewOnePlace(sets ...[]Rule) OnePlace {
	var t OnePlace
	for _, rs := range sets {
		for _, r := range rs {
			if why := r.CannotBack(); why != "" && r.Logs != "" && r.Graph == nil {
				if t == nil {
					t = OnePlace{}
				}
				if _, ok := t[versionKey(r)]; !ok {
					t[versionKey(r)] = why
				}
			}
		}
	}
	return t
}

// Of is r, with AtSecond when one of its versions can't be moved back, and
// that version's reason ("" when AtSecond isn't set, or r can't be either).
func (t OnePlace) Of(r Rule) (Rule, string) {
	why, ok := t[versionKey(r)]
	if !ok || r.Logs == "" || r.Graph != nil {
		return r, ""
	}
	r.AtSecond = true
	return r, why
}

// AskInOnePlace has each rule of the sets that has a version in another set
// asked at one place (OnePlace), and says so, per group, in what the run
// says of the places (Unplaced) for a rule whose own expression could be
// moved but another version's can't.
func (p Replaying) AskInOnePlace(sets ...[]Rule) {
	t := NewOnePlace(sets...)
	if len(t) == 0 {
		return
	}
	for _, rs := range sets {
		for i := range rs {
			was := rs[i].CannotBack()
			var why string
			rs[i], why = t.Of(rs[i])
			if rs[i].Logs == "" || rs[i].Graph != nil || rs[i].Phase%time.Second == 0 {
				continue
			}
			// A rule whose own expression can't be moved back is said too:
			// one read from the ruler was placed (Apply) with nowhere to say it.
			switch {
			case was != "":
				p.Unplaced.addSecond(rs[i].Group, was)
			case why != "":
				p.Unplaced.addSecond(rs[i].Group, "another version of the rule: "+why)
			}
		}
	}
}
