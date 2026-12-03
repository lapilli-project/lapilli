package parsediff

import (
	"fmt"
	"time"

	"github.com/grafana/loki/v3/pkg/logql/syntax"
	"github.com/prometheus/prometheus/model/labels"
	"lapilli.dev/internal/rules"
)

// TakenLogQL says whether the backtest port's checks of a rule's LogQL take
// expr with most to read back, in the order serve's checkLogQL has them:
// comments in # alone, a metric query, every stream selector a label
// matched with = to a value, ranges and offsets within the reach.
func TakenLogQL(expr string, most time.Duration) bool {
	text, ok := rules.LogQLText(expr)
	if !ok {
		return false
	}
	if rules.LogQuery(text) {
		return false
	}
	if _, wide := rules.LogQLWide(text); wide {
		return false
	}
	return rules.LogQLReach(text, most) == ""
}

// LokiBreaches is what Loki's AST of expr holds that a taken expression
// promises it doesn't: a log query (not a metric one), a stream selector
// none of whose matchers is a label = to a value that isn't empty (every
// selector: those of each side of a binary operation, of a label_replace
// and of every range), and a node the gate doesn't know. It also gives how
// far back the furthest read goes: a range with its offset, which is
// checked by the caller against most. The tree is walked here by its types,
// not by Loki's Walk, so that a Walk that skips a node does not hide one.
func LokiBreaches(e syntax.Expr) ([]string, time.Duration) {
	var c breaches
	lokiWalk(&c, e)
	return c.list, c.reach
}

func lokiStreams(c *breaches, ms []*labels.Matcher) {
	for _, m := range ms {
		if m != nil && m.Type == labels.MatchEqual && m.Value != "" {
			return
		}
	}
	c.add(fmt.Sprintf("a stream selector with no label matched with = to a value (%d matchers)", len(ms)))
}

func lokiWalk(c *breaches, e syntax.Expr) {
	switch n := e.(type) {
	case *syntax.RangeAggregationExpr:
		if n.Left == nil {
			c.add("a range aggregation with no range")
			return
		}
		lokiRange(c, n.Left)
	case *syntax.VectorAggregationExpr:
		lokiWalk(c, n.Left)
	case *syntax.BinOpExpr:
		lokiWalk(c, n.SampleExpr)
		lokiWalk(c, n.RHS)
	case *syntax.LabelReplaceExpr:
		lokiWalk(c, n.Left)
	case *syntax.LiteralExpr, *syntax.VectorExpr:
	case *syntax.MatchersExpr, *syntax.PipelineExpr:
		c.add(fmt.Sprintf("a log query, %T", e))
	case nil:
		c.add("no expression")
	default:
		c.add(fmt.Sprintf("a %T, which the gate doesn't know", e))
	}
}

func lokiRange(c *breaches, r *syntax.LogRangeExpr) {
	switch l := r.Left.(type) {
	case *syntax.MatchersExpr:
		lokiStreams(c, l.Mts)
	case *syntax.PipelineExpr:
		if l.Left == nil {
			c.add("a pipeline with no stream selector")
		} else {
			lokiStreams(c, l.Left.Mts)
		}
	default:
		c.add(fmt.Sprintf("a range over a %T, which the gate doesn't know", r.Left))
	}
	c.read(plus(r.Interval, abs(r.Offset)))
}

// LogQLPortGate is what Loki reads of expr past what the port's checks
// promised, at each of the Reaches the checks take it with; nothing where
// they take it at none, or Loki refuses it (the history would answer an
// error).
func LogQLPortGate(expr string) []string {
	var taken []time.Duration
	for _, m := range Reaches {
		if TakenLogQL(expr, m) {
			taken = append(taken, m)
		}
	}
	if len(taken) == 0 {
		return nil
	}
	e, ok := ParseLoki(expr)
	if !ok {
		return nil
	}
	var out []string
	b, reach := LokiBreaches(e)
	for _, x := range b {
		out = append(out, "Loki reads "+x+", taken")
	}
	for _, m := range taken {
		if reach > m {
			out = append(out, fmt.Sprintf("Loki reads %v back, taken with %v", reach, m))
		}
	}
	return out
}
