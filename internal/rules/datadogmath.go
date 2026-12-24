package rules

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Arithmetic between the metrics of a Datadog monitor's query, and numbers
// (docs/design/datadog.md, "Arithmetic").

// MathStep is one step of arithmetic, in postfix order: a metric, a number,
// or an operation on what the steps before it left.
type MathStep struct {
	// Op is "of" for the metric at Of, "n" for the number N, "neg" for the
	// negative of the last value, or +, -, * or / of the last two.
	Op string  `json:"op"`
	Of int     `json:"of,omitempty"`
	N  float64 `json:"n,omitempty"`
}

// The bounds on a query's arithmetic.
const (
	maxMeasured  = 16
	maxMathDepth = 32
)

var mathNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]*)?([eE][+-]?[0-9]{1,3})?`)

// mathParser reads arithmetic from the start of rest, as far as it goes.
type mathParser struct {
	rest   string
	window time.Duration // the query's, which a .rollup()'s default is by
	of     []Measured
	steps  []MathStep
}

// next is the first character after spaces, or 0 at the end.
func (p *mathParser) next() byte {
	p.rest = strings.TrimLeft(p.rest, " \t\n")
	if p.rest == "" {
		return 0
	}
	return p.rest[0]
}

func (p *mathParser) sum(depth int) error {
	return p.chain(depth, "+-", p.product)
}

func (p *mathParser) product(depth int) error {
	return p.chain(depth, "*/", p.value)
}

// chain reads operands joined by any of ops, from the left.
func (p *mathParser) chain(depth int, ops string, operand func(int) error) error {
	if err := operand(depth); err != nil {
		return err
	}
	for {
		c := p.next()
		if c == 0 || strings.IndexByte(ops, c) < 0 {
			return nil
		}
		p.rest = p.rest[1:]
		if err := operand(depth); err != nil {
			return err
		}
		p.steps = append(p.steps, MathStep{Op: string(c)})
	}
}

func (p *mathParser) value(depth int) error {
	if depth > maxMathDepth {
		return errors.New("its arithmetic is nested too deep")
	}
	c := p.next()
	switch {
	case c == '-':
		p.rest = p.rest[1:]
		if err := p.value(depth + 1); err != nil {
			return err
		}
		p.steps = append(p.steps, MathStep{Op: "neg"})
		return nil
	case c == '(':
		p.rest = p.rest[1:]
		if err := p.sum(depth + 1); err != nil {
			return err
		}
		if p.next() != ')' {
			return errNotPlain
		}
		p.rest = p.rest[1:]
		return nil
	case '0' <= c && c <= '9':
		n := mathNumber.FindString(p.rest)
		v, ok := toNumber(n)
		if !ok {
			return fmt.Errorf("the number %.40q in its query isn't one", n)
		}
		p.rest = p.rest[len(n):]
		p.steps = append(p.steps, MathStep{Op: "n", N: v})
		return nil
	}
	return p.measured()
}

// measured reads one metric: space_aggr:metric{scope} [by {keys}]
// [.as_count()|.as_rate()] [.rollup(...)], the last two either way round.
func (p *mathParser) measured() error {
	var m Measured
	sp := monitorSpace.FindStringSubmatch(p.rest)
	if sp == nil {
		return errNotPlain
	}
	m.SpaceAgg = sp[1]
	rest := p.rest[len(sp[0]):]
	m.Metric = monitorMetric.FindString(rest)
	if m.Metric == "" || len(m.Metric) > maxMetricName {
		return errNotPlain
	}
	rest = rest[len(m.Metric):]
	if !strings.HasPrefix(rest, "{") {
		return errNotPlain
	}
	end := strings.IndexByte(rest, '}')
	if end < 0 {
		return errNotPlain
	}
	m.Scope = rest[1:end]
	if err := scopeOK(m.Scope); err != nil {
		return err
	}
	rest = rest[end+1:]
	if by := monitorBy.FindStringSubmatch(rest); by != nil {
		for _, k := range strings.Split(by[1], ",") {
			k = strings.TrimSpace(k)
			if !monitorByKey.MatchString(k) || len(k) > 128 || slices.Contains(m.By, k) {
				return errNotPlain
			}
			m.By = append(m.By, k)
		}
		if len(m.By) > maxByKeys {
			return fmt.Errorf("its query is grouped by more than %d keys", maxByKeys)
		}
		rest = rest[len(by[0]):]
	}
	for {
		if mod := monitorMod.FindStringSubmatch(rest); mod != nil && m.Mod == "" {
			m.Mod = mod[1]
			rest = rest[len(mod[0]):]
			continue
		}
		roll := monitorRoll.FindStringSubmatch(rest)
		if roll == nil || m.Roll != nil {
			break
		}
		r, err := rollupOf(roll[1])
		if err != nil {
			return err
		}
		if r.Every == 0 {
			if r.Every, err = rollupDefault(p.window); err != nil {
				return err
			}
		}
		m.Roll = r
		rest = rest[len(roll[0]):]
	}
	p.rest = rest
	// One metric written twice is read once.
	i := slices.IndexFunc(p.of, func(o Measured) bool { return o.query() == m.query() })
	if i < 0 {
		if i = len(p.of); i == maxMeasured {
			return fmt.Errorf("its arithmetic is of more than %d metrics", maxMeasured)
		}
		p.of = append(p.of, m)
	}
	p.steps = append(p.steps, MathStep{Op: "of", Of: i})
	return nil
}

// query is the metric's query, as Datadog reads it.
func (m Measured) query() string {
	s := m.SpaceAgg + ":" + m.Metric + "{" + m.Scope + "}"
	if len(m.By) > 0 {
		s += " by {" + strings.Join(m.By, ",") + "}"
	}
	if m.Mod != "" {
		s += "." + m.Mod + "()"
	}
	if m.Roll != nil {
		s += ".rollup(" + m.Roll.How + ", " + strconv.Itoa(int(m.Roll.Every/time.Second)) + ")"
	}
	return s
}

var (
	monitorRoll = regexp.MustCompile(`^\.rollup\(([^()]*)\)`)
	rollupArgs  = regexp.MustCompile(`^(?:(avg|sum|min|max|count)|'(avg|sum|min|max|count)')?(?:(^|, ?)([0-9]{1,6}))?$`)
)

// rollupDefaults are the intervals an account gave a .rollup() that names none,
// by the window they are of: other windows weren't measured.
var rollupDefaults = map[time.Duration]time.Duration{
	time.Hour:          20 * time.Second,
	2 * time.Hour:      30 * time.Second,
	4 * time.Hour:      time.Minute,
	12 * time.Hour:     2 * time.Minute,
	24 * time.Hour:     5 * time.Minute,
	7 * 24 * time.Hour: time.Hour,
}

func rollupDefault(window time.Duration) (time.Duration, error) {
	if window <= 30*time.Minute {
		return Finest, nil
	}
	if every := rollupDefaults[window]; every > 0 {
		return every, nil
	}
	return 0, errors.New("its rollup names no interval, and the one Datadog picks for this window isn't known: write it, as in .rollup(avg, 60)")
}

// rollupOf reads a .rollup()'s arguments: an aggregator, avg where there is
// none, and an interval in seconds, 0 where there is none.
func rollupOf(args string) (*Rollup, error) {
	a := rollupArgs.FindStringSubmatch(args)
	if a == nil || args == "" || a[1]+a[2] == "" && a[3] != "" || a[1]+a[2] != "" && a[4] != "" && a[3] == "" {
		return nil, errors.New("its rollup isn't of the form .rollup(avg, 60), with avg, sum, min, max or count and an interval in seconds")
	}
	how := cmp.Or(a[1], a[2], "avg")
	if a[4] == "" {
		return &Rollup{How: how}, nil
	}
	n, _ := strconv.Atoi(a[4])
	every := time.Duration(n) * time.Second
	if every < Finest || every%Finest != 0 || every > 24*time.Hour {
		return nil, fmt.Errorf("its rollup's interval of %d seconds isn't a whole number of 10 seconds, up to a day", n)
	}
	return &Rollup{How: how, Every: every}, nil
}

// measure is q of the arithmetic steps are of: of a metric alone, with no
// .rollup(), plain.
func (q *MonitorQuery) measure(of []Measured, steps []MathStep) error {
	if len(of) == 0 {
		return errors.New("its query is of numbers alone")
	}
	most := of[0]
	for _, m := range of {
		if m.Mod == "as_count" && q.TimeAgg != "sum" && len(steps) == 1 {
			return errors.New("Datadog takes as_count with the time aggregation sum alone")
		}
		if len(m.By) > len(most.By) {
			most = m
		}
	}
	q.SpaceAgg, q.Metric, q.Scope, q.Mod, q.By = of[0].SpaceAgg, of[0].Metric, of[0].Scope, of[0].Mod, most.By
	if len(steps) == 1 && of[0].Roll == nil && q.Change == nil {
		return nil
	}
	for _, m := range of {
		for _, k := range m.By {
			if !slices.Contains(most.By, k) {
				return fmt.Errorf("its metrics are grouped by keys (%.60s) that aren't among one another's", k)
			}
		}
	}
	q.Math, q.Of = steps, of
	return nil
}

// Metrics are the metrics the query is of, each a query of its own with the
// same window: itself alone for one with no arithmetic. A change's are there
// twice, as they are and then as they were (Ago).
func (q MonitorQuery) Metrics() []MonitorQuery {
	if len(q.Math) == 0 {
		return []MonitorQuery{q}
	}
	out := make([]MonitorQuery, len(q.Of), 2*len(q.Of))
	for i, m := range q.Of {
		x := q
		x.Math, x.Of, x.Change = nil, nil, nil
		x.SpaceAgg, x.Metric, x.Scope, x.By, x.Mod, x.Roll = m.SpaceAgg, m.Metric, m.Scope, m.By, m.Mod, m.Roll
		out[i] = x
	}
	if q.Change != nil {
		for _, x := range out[:len(q.Of):len(q.Of)] {
			x.Ago = q.Change.Ago
			out = append(out, x)
		}
	}
	return out
}

// Value is what the query comes to of its metrics' values, in Metrics' order.
// NaN or infinite, it is none: Datadog has none where it divides by zero.
func (q MonitorQuery) Value(of []float64) float64 {
	if q.Change == nil {
		return q.math(of)
	}
	is, was := q.math(of[:len(q.Of)]), q.math(of[len(q.Of):])
	if q.Change.Percent {
		return (is - was) / was * 100
	}
	return is - was
}

// math is what the arithmetic comes to.
func (q MonitorQuery) math(of []float64) float64 {
	var at [maxMathDepth]float64
	st := at[:0]
	for _, s := range q.Math {
		switch n := len(st); s.Op {
		case "of":
			st = append(st, of[s.Of])
		case "n":
			st = append(st, s.N)
		case "neg":
			st[n-1] = -st[n-1]
		case "+":
			st = append(st[:n-2], st[n-2]+st[n-1])
		case "-":
			st = append(st[:n-2], st[n-2]-st[n-1])
		case "*":
			st = append(st[:n-2], st[n-2]*st[n-1])
		case "/":
			st = append(st[:n-2], st[n-2]/st[n-1])
		}
	}
	return st[0]
}
