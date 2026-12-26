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
	// negative of the last value, "zero" for 0 where it has none
	// (default_zero()), "top" for the last value where its group is among the
	// first N by How, the least first with Asc (top()), or +, -, * or / of the
	// last two.
	Op  string  `json:"op"`
	Of  int     `json:"of,omitempty"`
	N   float64 `json:"n,omitempty"`
	How string  `json:"how,omitempty"`
	Asc bool    `json:"asc,omitempty"`
	// Ago is of a top() how long before the time shift around it reads it, which
	// its metric's is too.
	Ago time.Duration `json:"ago,omitempty"`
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
	if _, _, ok := countOf(p.rest); ok {
		return p.measured()
	}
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
	case strings.HasPrefix(p.rest, defaultZero):
		p.rest = p.rest[len(defaultZero):]
		if err := p.sum(depth + 1); err != nil {
			return err
		}
		if p.next() != ')' {
			return errNotPlain
		}
		p.rest = p.rest[1:]
		p.steps = append(p.steps, MathStep{Op: "zero"})
		return nil
	case monitorTop.MatchString(p.rest):
		return p.topped(depth)
	case monitorCall.MatchString(p.rest):
		return p.shifted(depth)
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

const defaultZero = "default_zero("

// befores are the time shifts that name how long before; a month is documented
// as 28 days.
var befores = map[string]time.Duration{
	"hour_before":  time.Hour,
	"day_before":   24 * time.Hour,
	"week_before":  7 * 24 * time.Hour,
	"month_before": 28 * 24 * time.Hour,
}

var errLongAgo = errors.New("it reads what was more than 31 days before")

// shifts reports whether a function has what is in it read as it was before.
func shifts(function string) bool {
	return befores[function] > 0 || function == "timeshift" || function == "calendar_shift"
}

var (
	monitorCall  = regexp.MustCompile(`^([a-z_][a-z_0-9]*)\(`)
	shiftSeconds = regexp.MustCompile(`^,[ \t\n]*(-?[0-9]{1,9})[ \t\n]*\)`)
	shiftDays    = regexp.MustCompile(`^,[ \t\n]*(?:'-([0-9]{1,3})(d|w|mo)'|"-([0-9]{1,3})(d|w|mo)")[ \t\n]*,[ \t\n]*(?:'([A-Za-z0-9_+/-]{1,64})'|"([A-Za-z0-9_+/-]{1,64})")[ \t\n]*\)`)
)

// shifted reads a timeshift(..., -3600), an hour_before(...) and such, or a
// calendar_shift(..., "-7d", "UTC"): every metric in it is of so long before,
// and of one in another they add up.
func (p *mathParser) shifted(depth int) error {
	name := monitorCall.FindStringSubmatch(p.rest)[1]
	if !shifts(name) {
		return fmt.Errorf("the function %.40s isn't replayed", name)
	}
	p.rest = p.rest[len(name)+1:]
	first := len(p.steps)
	// How long before is said after what is in it.
	of := p.of
	p.of = nil
	err := p.sum(depth + 1)
	in := p.of
	p.of = of
	if err != nil {
		return err
	}
	p.next()
	ago := befores[name]
	switch name {
	case "timeshift":
		a := shiftSeconds.FindStringSubmatch(p.rest)
		if a == nil {
			return errors.New("its timeshift isn't of the form timeshift(..., -3600), in seconds")
		}
		p.rest = p.rest[len(a[0]):]
		n, _ := strconv.Atoi(a[1])
		ago = -time.Duration(n) * time.Second
	case "calendar_shift":
		a := shiftDays.FindStringSubmatch(p.rest)
		if a == nil {
			return errors.New(`its calendar_shift isn't of the form calendar_shift(..., "-7d", "UTC")`)
		}
		p.rest = p.rest[len(a[0]):]
		n, _ := strconv.Atoi(a[1] + a[3])
		switch a[2] + a[4] {
		case "d":
			ago = time.Duration(n) * 24 * time.Hour
		case "w":
			ago = time.Duration(n) * 7 * 24 * time.Hour
		default:
			return errors.New("its calendar_shift is of months, whose length isn't known: write it in days or weeks")
		}
	default:
		if !strings.HasPrefix(p.rest, ")") {
			return errNotPlain
		}
		p.rest = p.rest[1:]
	}
	switch {
	case ago < 0:
		return errors.New("its timeshift reads what comes after")
	case ago%Finest != 0:
		return fmt.Errorf("its timeshift of %d seconds isn't a whole number of 10 seconds", ago/time.Second)
	}
	at := make([]int, len(in))
	for i, m := range in {
		m.Ago += ago
		if m.Ago > maxAgo {
			return errLongAgo
		}
		if at[i], err = p.metric(m); err != nil {
			return err
		}
	}
	for i := range p.steps[first:] {
		switch s := &p.steps[first+i]; s.Op {
		case "of":
			s.Of = at[s.Of]
		case "top":
			s.Ago += ago
		}
	}
	return nil
}

// measured reads one metric: space_aggr:metric{scope} [by {keys}]
// [.as_count()|.as_rate()] [.rollup(...)] [.fill(...)], the last three any way
// round. Of several .fill()s an account went by the last.
func (p *mathParser) measured() error {
	var m Measured
	rest := p.rest
	if agg, n, ok := countOf(rest); ok {
		m.SpaceAgg, rest = agg, rest[n:]
	} else if sp := monitorSpace.FindStringSubmatch(rest); sp != nil {
		m.SpaceAgg, rest = sp[1], rest[len(sp[0]):]
	} else {
		return errNotPlain
	}
	m.Own = m.distributed()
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
		if fill := monitorFill.FindStringSubmatch(rest); fill != nil {
			f, err := fillOf(fill[1])
			if err != nil {
				return err
			}
			m.Fill = f
			rest = rest[len(fill[0]):]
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
		if m.counts() && m.SpaceAgg != "count" {
			r.How = "sum" // whichever it says
		}
		m.Roll = r
		rest = rest[len(roll[0]):]
	}
	p.rest = rest
	i, err := p.metric(m)
	if err != nil {
		return err
	}
	p.steps = append(p.steps, MathStep{Op: "of", Of: i})
	return nil
}

// metric is where m is among the metrics read: one written twice is read once.
func (p *mathParser) metric(m Measured) (int, error) {
	i := slices.IndexFunc(p.of, func(o Measured) bool { return o.Ago == m.Ago && o.query() == m.query() })
	if i < 0 {
		if i = len(p.of); i == maxMeasured {
			return 0, fmt.Errorf("its arithmetic is of more than %d metrics", maxMeasured)
		}
		p.of = append(p.of, m)
	}
	return i, nil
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
	if m.Fill != nil {
		// Before the .rollup(), where OwnPoints' comes after it.
		s += ".fill(" + m.Fill.How + ", " + strconv.Itoa(int(m.Fill.For/time.Second)) + ")"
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

var (
	monitorFill = regexp.MustCompile(`^\.fill\(([^()]*)\)`)
	fillArgs    = regexp.MustCompile(`^(zero|null|last|linear)(?:, ?([0-9]{1,4}))?$`)
)

// maxFill is the longest Datadog documents a .fill() for.
const maxFill = 10 * time.Minute

// fillOf reads a .fill()'s arguments: how, and for how many seconds.
func fillOf(args string) (*Fill, error) {
	a := fillArgs.FindStringSubmatch(args)
	if a == nil {
		return nil, errors.New("its fill isn't of the form .fill(last, 60), with zero, null, last or linear and a limit in seconds")
	}
	f := &Fill{How: a[1], For: FillFor}
	if a[2] != "" {
		n, _ := strconv.Atoi(a[2])
		f.For = time.Duration(n) * time.Second
	}
	if f.For > maxFill {
		return nil, fmt.Errorf("its fill's limit of %s seconds is past the 600 Datadog documents", a[2])
	}
	return f, nil
}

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
		if m.Mod == "as_count" && q.TimeAgg != "sum" && (len(steps) == 1 || tops(steps)) {
			return errors.New("Datadog takes as_count with the time aggregation sum alone")
		}
		if len(m.By) > len(most.By) {
			most = m
		}
	}
	if err := q.percentiles(of, steps); err != nil {
		return err
	}
	q.SpaceAgg, q.Metric, q.Scope, q.Mod, q.By, q.Own = of[0].SpaceAgg, of[0].Metric, of[0].Scope, of[0].Mod, most.By, of[0].Own
	if q.Ranked() {
		return nil // its .rollup() changes nothing: the window's values are what it is of
	}
	if len(steps) == 1 && of[0].Roll == nil && of[0].Fill == nil && of[0].Ago == 0 && q.Change == nil {
		return nil
	}
	if err := q.topped(of, steps); err != nil {
		return err
	}
	if err := q.zeroed(of, steps); err != nil {
		return err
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
		x.SpaceAgg, x.Metric, x.Scope, x.By, x.Mod, x.Roll, x.Fill, x.Ago, x.Own = m.SpaceAgg, m.Metric, m.Scope, m.By, m.Mod, m.Roll, m.Fill, m.Ago, m.Own
		out[i] = x
	}
	if q.Change != nil {
		for _, x := range out[:len(q.Of):len(q.Of)] {
			x.Ago += q.Change.Ago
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

// zeroed reports why arithmetic with a default_zero() in it isn't replayed.
func (q *MonitorQuery) zeroed(of []Measured, steps []MathStep) error {
	if !slices.ContainsFunc(steps, func(s MathStep) bool { return s.Op == "zero" }) {
		return nil
	}
	counts := 0
	for _, m := range of {
		if m.Mod == "as_count" {
			counts++
		}
	}
	switch {
	case counts == len(of):
		return nil
	case counts > 0:
		return errors.New("its default_zero() is beside both a metric with .as_count() and one without")
	}
	for _, m := range of {
		if m.Roll != nil && (m.Ago%m.Roll.Every != 0 || q.Change != nil && q.Change.Ago%m.Roll.Every != 0) {
			return errors.New("its default_zero() is of a rollup compared with a time that isn't a whole number of its intervals before")
		}
	}
	g := zeroGrid(q.Window, of, steps)
	if g == 0 || g < 0 && q.TimeAgg == "sum" {
		return errors.New("its default_zero() has a value at every interval Datadog picks for the window, and what it comes to goes by that of this one, which isn't known")
	}
	return nil
}

// Grid is the interval a query with a default_zero() has a value at, as an
// account had it: that of a .rollup() or a rate where all of it is, and else one
// by the window. Of a window whose own isn't known it is Finest, where no value
// goes by it.
func (q MonitorQuery) Grid() time.Duration {
	if g := zeroGrid(q.Window, q.Of, q.Math); g > 0 {
		return g
	}
	return Finest
}

// zeroGrid is Grid, 0 where it isn't known, and less where it isn't but only a
// sum goes by it.
func zeroGrid(window time.Duration, of []Measured, steps []MathStep) time.Duration {
	rates, rolls, apart := 0, 0, false
	for _, m := range of {
		if m.Roll != nil {
			rolls++
		} else if m.Mod == "as_rate" {
			rates++
		}
		apart = apart || m.Fill != nil // has a value at some of the intervals
	}
	switch {
	case rolls == len(of):
		for _, m := range of {
			if m.Roll.Every != of[0].Roll.Every {
				return 0
			}
		}
		return of[0].Roll.Every
	case rates == len(of):
		return Finest
	case rates+rolls == len(of):
		return 0
	}
	switch m := time.Minute; {
	case window <= 4*m:
		return time.Second
	case 5*m <= window && window <= 12*m:
		return 2 * time.Second
	case 15*m <= window && window <= 20*m:
		return 5 * time.Second
	case 25*m <= window && window <= 4*time.Hour:
		return 10 * time.Second
	}
	// The average of values on a line is the same at any interval, but not of
	// what isn't one.
	if apart || rates+rolls > 0 || slices.ContainsFunc(steps, func(s MathStep) bool { return s.Op == "/" || s.Op == "*" }) {
		return 0
	}
	return -1
}
