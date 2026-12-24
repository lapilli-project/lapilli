package rules

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Datadog's composite monitors: other monitors' states brought together
// (docs/design/datadog.md, "Composites").

// Composite is what a composite monitor is built of.
type Composite struct {
	// Steps are its query in postfix order.
	Steps []StateStep `json:"steps"`
	// IDs are the monitors it names, each once, in the order it first names
	// them, and Of those monitors, once the rules read together are known
	// (LinkMonitors); Digests are Of's, so that a composite changes when one of
	// them does.
	IDs     []int64  `json:"ids"`
	Digests []string `json:"digests,omitempty"`
	Of      []Rule   `json:"-"`
	// whole says nothing refuses it but, maybe, the monitors it names.
	whole bool
}

// StateStep is one step of a composite's query: "of" for the state of the
// monitor at Of, "not" of the last state, or "and" or "or" of the last two.
type StateStep struct {
	Op string `json:"op"`
	Of int    `json:"of,omitempty"`
}

// The bounds on a composite's query. Datadog documents 10 monitors, and takes
// more.
const (
	maxComposed       = 32
	maxCompositeSteps = 256
)

// CompositeEvery is how often a composite is evaluated, whatever its monitors'
// windows, and CompositeLag how long after a monitor's state it goes by it. On an
// account it read each state as it was 60 seconds before. A monitor and a
// composite each run at a second of their own within the minute their
// evaluations are taken to be at, so that is one to three minutes after the
// monitor's minute, two on the average.
const (
	CompositeEvery = time.Minute
	CompositeLag   = 2 * time.Minute
)

var (
	// errNotLinked is of a composite read by itself.
	errNotLinked    = errors.New("it is built of monitors that aren't among those read")
	errNotComposite = errors.New("its query isn't of monitors' IDs with &&, ||, ! and parentheses")
)

type compositeParser struct {
	rest string
	c    *Composite
}

func (p *compositeParser) take(s string) bool {
	p.rest = strings.TrimLeft(p.rest, " \t\n")
	if !strings.HasPrefix(p.rest, s) {
		return false
	}
	p.rest = p.rest[len(s):]
	return true
}

func (p *compositeParser) step(s StateStep) error {
	if p.c.Steps = append(p.c.Steps, s); len(p.c.Steps) > maxCompositeSteps {
		return errors.New("its query is too long")
	}
	return nil
}

func (p *compositeParser) or(depth int) error { return p.chain(depth, "||", "or", p.and) }

func (p *compositeParser) and(depth int) error { return p.chain(depth, "&&", "and", p.state) }

func (p *compositeParser) chain(depth int, sign, op string, operand func(int) error) error {
	if err := operand(depth); err != nil {
		return err
	}
	for p.take(sign) {
		if err := operand(depth); err != nil {
			return err
		}
		if err := p.step(StateStep{Op: op}); err != nil {
			return err
		}
	}
	return nil
}

func (p *compositeParser) state(depth int) error {
	if depth > maxMathDepth {
		return errors.New("its query is nested too deep")
	}
	switch {
	case p.take("!"):
		if err := p.state(depth + 1); err != nil {
			return err
		}
		return p.step(StateStep{Op: "not"})
	case p.take("("):
		if err := p.or(depth + 1); err != nil {
			return err
		}
		if !p.take(")") {
			return errNotComposite
		}
		return nil
	}
	n := 0
	for n < len(p.rest) && '0' <= p.rest[n] && p.rest[n] <= '9' {
		n++
	}
	id, err := strconv.ParseInt(p.rest[:n], 10, 64)
	if err != nil || id <= 0 {
		return errNotComposite
	}
	p.rest = p.rest[n:]
	i := slices.Index(p.c.IDs, id)
	if i < 0 {
		if i = len(p.c.IDs); i == maxComposed {
			return fmt.Errorf("it is built of more than %d monitors", maxComposed)
		}
		p.c.IDs = append(p.c.IDs, id)
	}
	return p.step(StateStep{Op: "of", Of: i})
}

// parseComposite reads a composite monitor's query.
func parseComposite(s string) (*Composite, error) {
	if len(s) > maxMonitorQuery {
		return nil, fmt.Errorf("its query is over %d bytes", maxMonitorQuery)
	}
	p := &compositeParser{rest: s, c: &Composite{}}
	if err := p.or(0); err != nil {
		return nil, err
	}
	if p.take(""); p.rest != "" {
		return nil, errNotComposite
	}
	return p.c, nil
}

// LinkMonitors gives each composite among rs, the rules read together, the
// monitors it is built of. One of a monitor that isn't among them, or isn't
// replayed, isn't replayed. What reads them a document at a time links them
// again once all are read.
func LinkMonitors(rs []Rule) { LinkMonitorsTo(rs, rs) }

// LinkMonitorsTo is LinkMonitors with the monitors looked for among all, which
// may be more than rs: a selection's composites are of monitors left out of it.
func LinkMonitorsTo(rs, all []Rule) {
	var by map[int64]int
	for i := range rs {
		r := &rs[i]
		if r.Monitor == nil || r.Monitor.Composite == nil || !r.Monitor.Composite.whole {
			continue
		}
		if by == nil {
			by = map[int64]int{}
			for j := range all {
				if m := all[j].Monitor; m != nil && m.ID != 0 {
					if k, ok := by[m.ID]; ok && (k < 0 || all[k].Digest != all[j].Digest) {
						by[m.ID] = -1 // read twice, and not alike
						continue
					}
					by[m.ID] = j
				}
			}
		}
		m := *r.Monitor
		c := *m.Composite
		c.Of, c.Digests = make([]Rule, len(c.IDs)), make([]string, len(c.IDs))
		why := ""
		for k, id := range c.IDs {
			j, ok := by[id]
			switch {
			case !ok:
				why = fmt.Sprintf("it is built of monitor %d, which isn't among those read", id)
			case j < 0:
				why = fmt.Sprintf("it is built of monitor %d, which is read twice and not alike", id)
			case all[j].Monitor.Composite != nil:
				why = fmt.Sprintf("it is built of monitor %d, a composite too, which Datadog doesn't take", id)
			case all[j].Unsupported != "":
				why = fmt.Sprintf("it is built of monitor %d, which isn't replayed", id)
			default:
				c.Of[k], c.Digests[k] = all[j], all[j].Digest
			}
			if why != "" {
				break
			}
		}
		if why == "" {
			why = c.unmatched()
		}
		if why != "" {
			c.Of, c.Digests = nil, nil
		}
		m.Composite, r.Unsupported = &c, why
		r.Monitor = &m
		r.Digest = m.digest()
	}
}

// NameParts calls the monitors each composite among rs is built of as they are
// called in rs, once rules that share a name are told apart there: what fired
// before is kept under those names.
func NameParts(rs []Rule) {
	var by map[int64]*Rule
	for i := range rs {
		r := &rs[i]
		if r.Monitor == nil || r.Monitor.Composite == nil || len(r.Monitor.Composite.Of) == 0 {
			continue
		}
		if by == nil {
			by = map[int64]*Rule{}
			for j := range rs {
				if m := rs[j].Monitor; m != nil && m.ID != 0 {
					by[m.ID] = &rs[j]
				}
			}
		}
		m, c := *r.Monitor, *r.Monitor.Composite
		c.Of = slices.Clone(c.Of)
		for k := range c.Of {
			if p := by[c.Of[k].Monitor.ID]; p != nil {
				c.Of[k].Name, c.Of[k].Alert = p.Name, p.Alert
			}
		}
		m.Composite, r.Monitor = &c, &m
	}
}

// unmatched is why the groups of the monitors of a composite can't be brought
// together. Datadog brings two of them together at a time, as the query is read:
// the groups are the left one's, or the right one's where the left has none.
func (c *Composite) unmatched() string {
	type side struct{ keys, of int }
	var stack []side
	for _, s := range c.Steps {
		switch s.Op {
		case "of":
			stack = append(stack, side{len(c.Of[s.Of].Monitor.Query.By), s.Of})
		case "and", "or":
			a, b := stack[len(stack)-2], stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch {
			case a.keys == 0:
				stack[len(stack)-1] = b
			case a.keys == 1 && b.keys == 0:
				return fmt.Sprintf("Datadog matches none of its groups, and it never alerts: monitor %d, which has no groups, has to come before monitor %d in its query", c.IDs[b.of], c.IDs[a.of])
			case b.keys > a.keys:
				return fmt.Sprintf("monitor %d is grouped by more keys than monitor %d, which comes before it in its query, and which of its groups Datadog goes by isn't known", c.IDs[b.of], c.IDs[a.of])
			}
		}
	}
	return ""
}

// Parts are the monitors whose metrics a replay reads: the monitor's own rule,
// or those a composite is built of.
func (r Rule) Parts() []Rule {
	if r.Monitor != nil && r.Monitor.Composite != nil {
		return r.Monitor.Composite.Of
	}
	return []Rule{r}
}

// Metrics are the metrics the replay of a monitor reads.
func (r Rule) Metrics() []string {
	var out []string
	for _, p := range r.Parts() {
		if p.Monitor == nil {
			continue
		}
		for _, q := range p.Monitor.Query.Metrics() {
			if !slices.Contains(out, q.Metric) {
				out = append(out, q.Metric)
			}
		}
	}
	return out
}
